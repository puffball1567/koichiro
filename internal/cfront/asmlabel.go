package cfront

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// An asm label, `void name(int *p) __asm__("symbol");`, makes a declaration stand for the symbol and
// not for what its name says. Where koichiro knows the function of that symbol, the declaration is
// read as one of that function. Where it does not and it could matter, each use is reported.

const (
	ckAsmLabelAttr = 407
	tyVoid         = 2
	tyFirstInteger = 3 // bool; the last one is __int128
	tyLastInteger  = 20
	tyEnum         = clang.TyEnum
)

var asmKeywords = []string{"asm", "__asm", "__asm__"}

type asmLabel struct {
	usr, name string
	label     string // as written
	symbol    string // the C function or variable it names; empty: none
	decl      clang.CXCursor
	problem   string // why its uses are reported; empty: they are not
}

// hiddenByAssembly is what the configured checks have to refuse because of assembly outside of functions.
type hiddenByAssembly struct {
	outside []unsupported
	labels  map[string]*asmLabel
}

func isDefinedHere(c clang.CXCursor) bool {
	defined := clang.Clang_getCursorDefinition(c)
	return !clang.IsNull(defined) && (!isFuncLikeKind(clang.Clang_getCursorKind(c)) || isBody(bodyOf(defined)))
}

// collectLabels finds the declarations of the project whose label is not their own name.
func (ctx *fnCtx) collectLabels() {
	clear(clang.LinkNames)
	clear(clang.LinkUsrs)
	ctx.labels = map[string]*asmLabel{}
	underscore := symbolPrefix(ctx.tu)
	var mangled []*asmLabel
	var walk func(c clang.CXCursor)
	walk = func(c clang.CXCursor) {
		kids := collectChildren(c)
		if k := clang.Clang_getCursorKind(c); isFuncLikeKind(k) || k == clang.CkVarDecl {
			for _, attr := range kids {
				if attr.Kind != ckAsmLabelAttr {
					continue
				}
				if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(attr)) != 0 {
					break
				}
				l := &asmLabel{usr: clang.Clang_getCursorUSR(c), name: clang.Clang_getCursorSpelling(c),
					label: clang.Clang_getCursorSpelling(attr), decl: c}
				if k == clang.CkVarDecl && isRegisterVar(ctx.tu, c) {
					// a local one is storage of the function, and only assembly can tell the register
					if global := clang.Clang_getCursorSemanticParent(c); !isFuncLikeKind(clang.Clang_getCursorKind(global)) {
						l.problem = "'" + l.name + "' is the register " + l.label + ", which any code may change"
						ctx.labels[l.usr] = l
					}
					break
				}
				symbol, isC := strings.CutPrefix(strings.TrimPrefix(l.label, "\x01"), underscore)
				own := isC && hasCName(l)
				if own && (symbol == l.name || underscore != "" && strings.HasPrefix(symbol, l.name+"$")) {
					break // on Darwin a name$VARIANT is another version of the same function
				}
				if isC && isIdentifier(symbol) {
					l.symbol = symbol
				}
				if !hasCName(l) {
					mangled = append(mangled, l)
				}
				if !has(ctx.labels, l.usr) {
					ctx.labels[l.usr] = l
				}
				break
			}
		}
		for _, kid := range kids {
			walk(kid)
		}
	}
	for _, top := range collectChildren(clang.Clang_getTranslationUnitCursor(ctx.tu)) {
		if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(top)) == 0 {
			walk(top)
		}
	}
	if len(mangled) > 0 {
		own := ctx.ownSymbols(mangled)
		for _, l := range mangled {
			if s := own[l.usr]; s != "" && s == strings.TrimPrefix(l.label, "\x01") {
				delete(ctx.labels, l.usr)
			}
		}
	}
	for _, usr := range sortedKeys(ctx.labels) {
		l := ctx.labels[usr]
		if l.symbol != "" && isFuncLikeKind(l.decl.Kind) && plainArguments(l.decl) &&
			clang.Clang_Cursor_getStorageClass(l.decl) != clang.ScStatic {
			clang.LinkUsrs[usr] = cSymbol(l.symbol)
		}
	}
}

// symbolPrefix is what the target puts before the name of a C function to make its symbol.
func symbolPrefix(tu clang.CXTranslationUnit) string {
	triple := targetTriple(tu)
	arch, _, _ := strings.Cut(triple, "-")
	for _, os := range []string{"darwin", "macos", "ios", "tvos", "watchos", "xros"} {
		if strings.Contains(triple, os) {
			return "_"
		}
	}
	if strings.Contains(triple, "windows") && len(arch) == 4 && arch[0] == 'i' {
		return "_"
	}
	return ""
}

func targetTriple(tu clang.CXTranslationUnit) string {
	info := clang.Clang_getTranslationUnitTargetInfo(tu)
	if info == nil {
		return ""
	}
	defer clang.Clang_TargetInfo_dispose(info)
	return clang.Clang_TargetInfo_getTriple(info)
}

// hasCName reports whether the symbol of a declaration without a label is its name.
func hasCName(l *asmLabel) bool {
	return l.usr == cSymbol(l.name) || l.usr == "c:@"+l.name
}

func isIdentifier(s string) bool {
	for i := range len(s) {
		if s[i] != '_' && !isAlphaNumeric(s[i]) || i == 0 && isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

func isRegisterVar(tu clang.CXTranslationUnit, c clang.CXCursor) bool {
	return slices.Contains(tokens(tu, c), "register")
}

// plainArguments reports whether the parameters of a function are passed as those of any function
// with integers and pointers at the same positions.
func plainArguments(c clang.CXCursor) bool {
	if clang.Clang_getCursorKind(c) != clang.CkFunctionDecl {
		return false
	}
	for _, p := range collectChildren(c) {
		if clang.Clang_getCursorKind(p) != clang.CkParmDecl {
			continue
		}
		t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(p))
		integer := t.Kind >= tyFirstInteger && t.Kind <= tyLastInteger || t.Kind == tyEnum
		if integer && clang.Clang_Type_getSizeOf(t) > 8 {
			return false
		}
		if !integer && !isPointerKind(t) {
			return false
		}
	}
	return true
}

func isPointerKind(t clang.CXType) bool {
	switch t.Kind {
	case clang.TyPointer, clang.TyLValueReference, clang.TyRValueReference, clang.TyConstantArray,
		clang.TyIncompleteArray, clang.TyVariableArray, clang.TyDependentSizedArray:
		return true
	}
	return false
}

// handlesPointers reports whether a function is given or returns something that can hold a pointer.
func handlesPointers(c clang.CXCursor) bool {
	plain := func(t clang.CXType) bool {
		k := clang.Clang_getCanonicalType(t).Kind
		return k >= tyVoid && k <= 23 || k == tyEnum // 21 to 23 are the floating types
	}
	if clang.Clang_getCursorKind(c) != clang.CkFunctionDecl || !plain(clang.Clang_getCursorResultType(c)) {
		return true
	}
	for _, p := range collectChildren(c) {
		if clang.Clang_getCursorKind(p) == clang.CkParmDecl && !plain(clang.Clang_getCursorType(p)) {
			return true
		}
	}
	spelling := clang.Clang_getTypeSpelling(clang.Clang_getCursorType(c))
	return strings.HasSuffix(spelling, "...)") || strings.HasSuffix(spelling, "()") && !ctxIsCpp(c)
}

func ctxIsCpp(c clang.CXCursor) bool { return clang.Clang_getCursorLanguage(c) == 3 }

// ownSymbols gives the symbols that C++ functions have without their labels. libclang gives only the
// one with the label, so the files are read again with the labels blanked out.
func (ctx *fnCtx) ownSymbols(labels []*asmLabel) map[string]string {
	texts := map[string]string{}
	for _, l := range labels {
		for _, attr := range collectChildren(l.decl) {
			if attr.Kind != ckAsmLabelAttr {
				continue
			}
			file := clang.FileOf(clang.Clang_getCursorLocation(attr))
			if !has(texts, file) {
				var size uint64
				if f := clang.Clang_getFile(ctx.tu, file); f != nil {
					texts[file] = clang.Clang_getFileContents(ctx.tu, f, &size)
				}
			}
			texts[file] = blankLabel(texts[file], clang.StartOffset(attr))
		}
	}
	var files []clang.CXUnsavedFile
	for _, name := range sortedKeys(texts) {
		files = append(files, clang.CXUnsavedFile{Filename: name, Contents: texts[name]})
	}
	index := clang.Clang_createIndex(0, 0)
	defer clang.Clang_disposeIndex(index)
	tu := clang.Clang_parseTranslationUnit(index, ctx.path, ctx.args, files, 0)
	if tu == nil {
		return nil
	}
	defer clang.Clang_disposeTranslationUnit(tu)
	wanted, own := set[string]{}, map[string]string{}
	for _, l := range labels {
		wanted[l.usr] = true
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(tu), func(c, _ clang.CXCursor, _ any) clang.CXChildVisitResult {
		if k := clang.Clang_getCursorKind(c); isFuncLikeKind(k) || k == clang.CkVarDecl {
			if usr := clang.Clang_getCursorUSR(c); wanted[usr] {
				own[usr] = clang.Clang_Cursor_getMangling(c)
			}
		}
		return clang.CvrRecurse
	}, nil)
	return own
}

// blankLabel replaces the label whose text starts at an offset by spaces. What does not look like
// `asm("...")` stays, and the label then counts as another name.
func blankLabel(text string, at int) string {
	if at <= 0 || at >= len(text) || text[at] != '"' {
		return text
	}
	from := strings.TrimRight(text[:at], spaces)
	from, ok := strings.CutSuffix(from, "(")
	if !ok {
		return text
	}
	from = strings.TrimRight(from, spaces)
	start := len(strings.TrimRight(from, "_asm"))
	end := strings.IndexByte(text[at:], ')')
	if !slices.Contains(asmKeywords, from[start:]) || end < 0 {
		return text
	}
	blanked := []byte(text)
	for i := start; i <= at+end; i++ {
		if blanked[i] != '\n' {
			blanked[i] = ' '
		}
	}
	return string(blanked)
}

// contractsOf gives what is known of a function by its name, one word for each effect.
func (ctx *fnCtx) contractsOf(name string) (known []string) {
	add := func(s string) {
		if !slices.Contains(known, s) {
			known = append(known, s)
		}
	}
	for _, a := range ctx.argContracts[name] {
		add(instrKindNames[a.instr] + " " + strconv.Itoa(a.idx) + " " + a.accessor)
	}
	if ctx.deallocators[name] && !ctx.customRealloc[name] {
		add(instrKindNames[ikFree] + " 0 ")
	}
	if r, ok := ctx.returnContracts[name]; ok {
		add(r.kind.String())
	}
	if name == "realloc" || name == "reallocarray" || ctx.customRealloc[name] {
		add("realloc")
	} else if slices.Contains(allocators, name) || has(ctx.customAllocRes, name) {
		add(rcOwned.String())
	}
	for _, g := range ctx.funcFreesGlobal[name] {
		add("frees " + g.usr)
	}
	for _, special := range [][]string{setjmpCallees, longjmpCallees, lockAcquirers, lockReleasers,
		lockTryAcquirers, threadStarters} {
		if slices.Contains(special, name) {
			add(name)
		}
	}
	if has(ctx.arenaCreate, name) || ctx.arenaAlloc[name] {
		add("arena " + name)
	}
	slices.Sort(known)
	return known
}

func (ctx *fnCtx) inherentlyKnown(name string) bool {
	return knownBorrowFns[name] || slices.Contains(allocators, name) || name == "free" ||
		slices.Contains(cLibraryNothrow, name) || len(ctx.contractsOf(name)) > 0
}

// settleLabels decides, once the contracts are bound, what each label means.
func (ctx *fnCtx) settleLabels() {
	declared, variables := set[string]{}, set[string]{}
	for _, fn := range ctx.funcSigs {
		if fn.usr == cSymbol(fn.name) || fn.isStatic {
			declared[fn.name] = true
		}
	}
	for name := range collectFileScopeVars(ctx.tu) {
		variables[name] = true
	}
	for _, usr := range sortedKeys(ctx.labels) {
		l := ctx.labels[usr]
		if l.problem != "" {
			continue
		}
		other := "'" + l.name + "' is the symbol '" + l.label + "'"
		if !isFuncLikeKind(clang.Clang_getCursorKind(l.decl)) {
			if !isDefinedHere(l.decl) || variables[l.symbol] {
				l.problem = other + ", another variable than its name says"
			}
			continue
		}
		own, theirs := ctx.contractsOf(l.name), []string(nil)
		known := false
		if l.symbol != "" {
			theirs = ctx.contractsOf(l.symbol)
			known = declared[l.symbol] || ctx.inherentlyKnown(l.symbol)
		}
		switch {
		case len(own) > 0 && len(theirs) > 0 && !slices.Equal(own, theirs):
			l.problem = other + ", and what is declared about '" + l.name + "' contradicts what is known of '" + l.symbol + "'"
		case len(own) > 0 && !ctx.inherentlyKnown(l.symbol) && !isLibraryName(l.name):
			// what is declared is said of the function that is called
		case isDefinedHere(l.decl):
			// the function is here, whatever others call it
		case known && plainArguments(l.decl):
			clang.LinkNames[usr] = l.symbol
		case len(own) > 0 && len(theirs) > 0:
			// both say the same
		case known:
			l.problem = other + ", which may take its arguments in another way"
		case isLibraryName(l.name) || handlesPointers(l.decl):
			l.problem = other + ", and nothing is declared about that"
		}
	}
}

func isLibraryName(name string) bool {
	return name == "free" || knownBorrowFns[name] || slices.Contains(allocators, name) ||
		slices.Contains(cLibraryNothrow, name) || slices.Contains(setjmpCallees, name) ||
		slices.Contains(longjmpCallees, name)
}

// labelUses reports the uses of declarations that a label makes something unknown.
func (ctx *fnCtx) labelUses(c clang.CXCursor, outp *[]*stmt) {
	seen := set[string]{}
	var walk func(c clang.CXCursor)
	walk = func(c clang.CXCursor) {
		at := clang.StartOffset(c)
		for _, dead := range ctx.deadRanges {
			if at >= dead.first && at < dead.last {
				return
			}
		}
		if k := clang.Clang_getCursorKind(c); k == clang.CkDeclRefExpr || k == clang.CkMemberRefExpr {
			l := ctx.labels[clang.Clang_getCursorUSR(clang.Clang_getCursorReferenced(c))]
			if l != nil && l.problem != "" && !containsOrIncl(&seen, l.usr+"|"+strconv.Itoa(clang.StartLine(c))) {
				*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(c), asmLabelled+": "+l.problem,
					"", 0, "", "", 0, "", 0))
			}
		}
		for _, kid := range collectChildren(c) {
			walk(kid)
		}
	}
	if slices.ContainsFunc(sortedKeys(ctx.labels), func(usr string) bool { return ctx.labels[usr].problem != "" }) {
		walk(c)
	}
}

// fileScopeAssembly finds the assembly outside of functions, in the file and in the headers of the
// project. Where only some functions are checked, it matters if it names something they use.
func (ctx *fnCtx) fileScopeAssembly() {
	prog := &ctx.prog
	everywhere := prog.allCovered || len(prog.coveredFuncs) == 0 && len(prog.coveredBlocks) == 0
	var used set[string]
	mainFile := func(path string) bool { // asked of the file: what a macro makes is in none
		f := clang.Clang_getFile(ctx.tu, path)
		return f != nil && clang.Clang_Location_isFromMainFile(clang.Clang_getLocationForOffset(ctx.tu, f, 0)) != 0
	}
	matters := func(words []string, all bool) bool {
		if everywhere || all {
			return true
		}
		if used == nil {
			used = ctx.namesInCovered()
		}
		return slices.ContainsFunc(words, func(w string) bool { return used[w] || used[strings.TrimPrefix(w, "_")] })
	}
	var walk func(c clang.CXCursor)
	walk = func(c clang.CXCursor) {
		if !isFuncContainer(c) || clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(c)) != 0 {
			return
		}
		kids := collectChildren(c)
		if clang.Clang_getCursorKind(c) != clang.CkUnexposedDecl || len(kids) > 0 {
			for _, kid := range kids {
				walk(kid)
			}
			return
		}
		is, harmless, words, unread := ctx.readTopLevel(c)
		if !is || harmless {
			return
		}
		u := unsupported{line: clang.StartLine(c), what: "assembly outside of functions"}
		if file := clang.FileOf(clang.Clang_getCursorLocation(c)); !mainFile(file) {
			u.file = file
			u.vouched = ctx.vouchedElsewhere[u.file][u.line]
		}
		if !slices.Contains(ctx.outside, u) {
			ctx.outside = append(ctx.outside, u)
		}
		if matters(words, unread) && !slices.Contains(prog.unsupported, u) {
			prog.unsupported = append(prog.unsupported, u)
		}
	}
	for _, top := range collectChildren(clang.Clang_getTranslationUnitCursor(ctx.tu)) {
		walk(top)
	}
	slices.SortFunc(prog.unsupported, func(a, b unsupported) int {
		return cmp.Or(cmp.Compare(a.file, b.file), cmp.Compare(a.line, b.line))
	})
}

// readTopLevel tells the assembly among the declarations that libclang has no kind for. words are the
// names in it; unread says that they are not all in the source at this place.
func (ctx *fnCtx) readTopLevel(c clang.CXCursor) (is, harmless bool, words []string, unread bool) {
	text := ctx.cursorTokens(c)
	if len(text) == 0 {
		return true, false, nil, true // made by a macro
	}
	if !slices.Contains(asmKeywords, text[0]) {
		return false, false, nil, false
	}
	if ctx.fromMacro(c) || len(text) < 3 {
		return true, false, nil, true
	}
	harmless = true
	for _, t := range text[1:] {
		switch {
		case t == "(" || t == ")" || t == `""` || t == `"nop"` || t == "volatile" || t == "__volatile__":
		case strings.HasSuffix(t, `"`):
			harmless = false
			words = append(words, strings.FieldsFunc(unescaped(t), func(r rune) bool {
				return r != '_' && (r > 0x7f || !isAlphaNumeric(byte(r)))
			})...)
		default:
			harmless, unread = false, true
		}
	}
	return true, harmless, words, unread
}

// unescaped replaces the escapes for white space, which would otherwise run into the words after them.
func unescaped(s string) string {
	return strings.NewReplacer(`\\`, " ", `\n`, " ", `\t`, " ", `\r`, " ").Replace(s)
}

// fromMacro reports whether a cursor starts in the expansion of a macro.
func (ctx *fnCtx) fromMacro(c clang.CXCursor) bool {
	var size uint64
	f := clang.Clang_getFile(ctx.tu, clang.FileOf(clang.Clang_getCursorLocation(c)))
	if f == nil {
		return true
	}
	text := clang.Clang_getFileContents(ctx.tu, f, &size)
	at := clang.StartOffset(c)
	if at > len(text) {
		return true
	}
	word := text[at:]
	if end := strings.IndexFunc(word, func(r rune) bool { return r != '_' && (r > 0x7f || !isAlphaNumeric(byte(r))) }); end >= 0 {
		word = word[:end]
	}
	return !slices.Contains(asmKeywords, word)
}

// namesInCovered gives the names that the functions under koichiro use, and their own.
func (ctx *fnCtx) namesInCovered() set[string] {
	names := set[string]{}
	var walk func(c clang.CXCursor)
	walk = func(c clang.CXCursor) {
		if k := clang.Clang_getCursorKind(c); k == clang.CkDeclRefExpr || k == clang.CkMemberRefExpr {
			names[clang.Clang_getCursorSpelling(c)] = true
			if l := ctx.labels[clang.Clang_getCursorUSR(clang.Clang_getCursorReferenced(c))]; l != nil {
				names[l.symbol] = true
			}
		}
		for _, kid := range collectChildren(c) {
			walk(kid)
		}
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), func(c, _ clang.CXCursor, _ any) clang.CXChildVisitResult {
		if isFuncContainer(c) {
			return clang.CvrRecurse
		}
		if isMainFunc(c) && (ctx.prog.coveredFuncs[clang.Clang_getCursorSpelling(c)] || len(ctx.prog.coveredBlocks) > 0) {
			names[clang.Clang_getCursorSpelling(c)] = true
			walk(c)
		}
		return clang.CvrContinue
	}, nil)
	return names
}
