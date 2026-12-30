package cfront

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

func contractVisitor(c clang.CXCursor, parent clang.CXCursor, client any) clang.CXChildVisitResult {
	// Pass 1: register each function's signature contract by name so callsites
	// (which may precede the definition) can apply it.
	// descend into namespace / extern "C" / class
	if isFuncContainer(c) {
		return clang.CvrRecurse
	}
	if isFuncLikeKind(clang.Clang_getCursorKind(c)) {
		ctx := client.(*fnCtx)
		// every function decl (incl. header prototypes) is recorded with its file and
		// ordered params so the generic resolver can bind cross-file contracts (e.g. a
		// `@arena_alloc` or `@moves` on a header prototype) to it by file + line window.
		ctx.funcSigs = append(ctx.funcSigs, funcSig{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.Spelling(c), clang.StartLine(c), funcParams(c), funcHasBody(c), qualName(c), clang.Clang_Cursor_getStorageClass(c) == clang.ScStatic, clang.Usr(c), clang.EndLine(c)})
	}
	return clang.CvrContinue
}

// The TU's provably-constant `static` integer variables and constant-returning `static`
// functions (see foldCond). A variable qualifies only if it is initialised to a constant and
// NOTHING in the TU assigns it, increments / decrements it, or takes its address; a function
// only if its whole body is a single `return <constant>;`.
func (ctx *fnCtx) scanFoldableStatics() {
	ctx.foldedStatics = map[string]int64{}
	ctx.foldedFns = map[string]int64{}
	cands := map[string]int64{}
	var funcs []clang.CXCursor
	top := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if k == clang.CkNamespace || k == clang.CkLinkageSpec || k == clang.CkUnexposedDecl {
			return clang.CvrRecurse
		}
		if k == clang.CkVarDecl && clang.Clang_Cursor_getStorageClass(c) == clang.ScStatic && clang.IsIntegerType(c) {
			kids := collectChildren(c)
			if len(kids) > 0 {
				v := constIntValue(kids[len(kids)-1])
				if v.known {
					put(client.(*map[string]int64), clang.Usr(c), v.value)
				}
			}
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), top, &cands)
	fv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if isFuncContainer(c) {
			return clang.CvrRecurse
		}
		if isMainFunc(c) && isBody(bodyOf(c)) {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), fv, &funcs)
	var written set[string]
	var walk func(ctx *fnCtx, n clang.CXCursor, written *set[string])
	walk = func(ctx *fnCtx, n clang.CXCursor, written *set[string]) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkBinaryOperator || k == clang.CkCompoundAssign {
			kids := collectChildren(n)
			if len(kids) == 2 && (k == clang.CkCompoundAssign || ctx.binOperator(n) == "=") {
				lhs := unwrap(kids[0])
				if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr {
					incl(written, clang.ReferencedUsr(lhs))
				}
			}
		} else if k == clang.CkUnaryOperator {
			toks := ctx.cursorTokens(n)
			if len(toks) > 0 && (slices.Contains([]string{"&", "++", "--"}, toks[0]) || slices.Contains([]string{"++", "--"}, toks[len(toks)-1])) {
				kids := collectChildren(n)
				if len(kids) == 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
					incl(written, clang.ReferencedUsr(unwrap(kids[0])))
				}
			}
		}
		for _, key := range asmVariables(n) {
			incl(written, key)
		}
		for _, ch := range collectChildren(n) {
			walk(ctx, ch, written)
		}
	}
	for _, fn := range funcs {
		walk(ctx, bodyOf(fn), &written)
		// a `static` function whose body is exactly `return <const>;`
		if clang.Clang_Cursor_getStorageClass(fn) == clang.ScStatic {
			stmts := collectChildren(bodyOf(fn))
			if len(stmts) == 1 && clang.Clang_getCursorKind(stmts[0]) == clang.CkReturnStmt {
				rk := collectChildren(stmts[0])
				if len(rk) == 1 {
					v := constIntValue(rk[0])
					if v.known {
						put(&ctx.foldedFns, clang.Usr(fn), v.value)
					}
				}
			}
		}
	}
	for _, k := range sortedKeys(cands) {
		v := cands[k]
		if !has(written, k) {
			put(&ctx.foldedStatics, k, v)
		}
	}
}

// Every CONSTRUCTOR body's raw-member allocations: `data = malloc(...)` / `data = new T`
// where `data` is a member of the class (implicit or explicit `this`). An `@raii` class
// promises its destructor releases what its instances own — so the destructor's body is
// analysed entering with each such member owned (fnVisitor), and a destructor that does not
// release it leaks it: the declared RAII promise, verified against the implementation.
func (ctx *fnCtx) scanCtorAllocs() {
	ctx.ctorAllocs = map[string][]tFieldLineFreedFile{}
	ctx.ctorAllocSites = map[string][]tCtorFound{}
	var ctors []clang.CXCursor
	cv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if isFuncContainer(c) {
			return clang.CvrRecurse
		}
		if clang.Clang_getCursorKind(c) == clang.CkConstructor && isBody(bodyOf(c)) {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), cv, &ctors)
	for _, ctor := range ctors {
		cls := clang.Spelling(clang.Clang_getCursorSemanticParent(ctor))
		if len(cls) == 0 {
			continue
		}
		var found []tFieldLineFreedFile
		var walk func(ctx *fnCtx, n clang.CXCursor, found *[]tFieldLineFreedFile)
		walk = func(ctx *fnCtx, n clang.CXCursor, found *[]tFieldLineFreedFile) {

			k := clang.Clang_getCursorKind(n)
			if k == clang.CkBinaryOperator && ctx.binOperator(n) == "=" {
				kids := collectChildren(n)
				if len(kids) == 2 {
					lhs := unwrap(kids[0])
					tmpTuple := fieldPath(lhs)
					fk := tmpTuple.key
					if strings.HasPrefix(fk, "this::") {
						rhs := unwrap(kids[1])
						rk := clang.Clang_getCursorKind(rhs)
						if rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(rhs)) || has(ctx.customAllocRes, clang.Spelling(rhs))) {
							*found = append(*found, tFieldLineFreedFile{fk[6:], clang.StartLine(n), false, clang.FileOf(clang.Clang_getCursorLocation(n))})
						}
					}
				}
			} else if k == clang.CkCallExpr && has(ctx.deallocators, clang.Spelling(n)) || k == clang.CkCXXDeleteExpr {
				// the constructor RELEASES the member it allocated (`free(data)` / `delete data`
				// after the allocation): the destructor then enters with it already freed
				for _, arg := range collectChildren(n) {
					tmpTuple := fieldPath(unwrap(arg))
					fk := tmpTuple.key
					if strings.HasPrefix(fk, "this::") {
						for i := range len(*found) {
							if (*found)[i].field == fk[6:] {
								(*found)[i].freed = true
							}
						}
					}
				}
			}
			for _, kk := range collectChildren(n) {
				walk(ctx, kk, found)
			}
		}
		// the member initializer list (`A() : data(new char[10])`): a MemberRef followed by the
		// expression it is initialized with, both children of the constructor
		inits := collectChildren(ctor)
		for i := range len(inits) - 1 {
			if clang.Clang_getCursorKind(inits[i]) == clang.CkMemberRef && clang.IsPointerType(clang.Clang_getCursorReferenced(inits[i])) {
				// a smart pointer releases its own
				rhs := unwrap(inits[i+1])
				rk := clang.Clang_getCursorKind(rhs)
				if rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(rhs)) || has(ctx.customAllocRes, clang.Spelling(rhs))) {
					found = append(found, tFieldLineFreedFile{clang.Spelling(inits[i]), clang.StartLine(inits[i]), false, clang.FileOf(clang.Clang_getCursorLocation(inits[i]))})
				}
			}
		}
		walk(ctx, bodyOf(ctor), &found)
		if len(found) > 0 {
			v1_ := ctx.ctorAllocSites[cls]
			v1_ = append(v1_, tCtorFound{clang.Usr(ctor), slices.Clone(found)})
			put(&ctx.ctorAllocSites, cls, v1_)
			for _, f := range found {
				dup := false
				for _, g := range get(ctx.ctorAllocs, cls, []tFieldLineFreedFile{}) {
					if g.field == f.field {
						dup = true
					}
				}
				if !dup {
					v2_ := ctx.ctorAllocs[cls]
					v2_ = append(v2_, f)
					put(&ctx.ctorAllocs, cls, v2_)
				}
			}
		}
	}
	// a DEFAULT MEMBER INITIALIZER (`char *data = new char[10];` in the class) allocates in every
	// constructor that does not initialize the member itself, the compiler-generated one included
	var classes []clang.CXCursor
	kv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if int(k) == clang.CkNamespace || int(k) == clang.CkLinkageSpec || int(k) == clang.CkUnexposedDecl {
			return clang.CvrRecurse
		}
		if (int(k) == clang.CkClassDecl || int(k) == clang.CkStructDecl || int(k) == clang.CkClassTemplate) && clang.Clang_isCursorDefinition(c) != 0 {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), kv, &classes)
	for _, cls := range classes {
		name := clang.Spelling(cls)
		if len(name) == 0 {
			continue
		}
		var found []tFieldLineFreedFile
		for _, m := range collectChildren(cls) {
			if clang.Clang_getCursorKind(m) != clang.CkFieldDecl || !clang.IsPointerType(m) {
				continue
			}
			kids := collectChildren(m)
			if len(kids) == 0 {
				continue
			}
			rhs := unwrap(kids[len(kids)-1])
			rk := clang.Clang_getCursorKind(rhs)
			if rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(rhs)) || has(ctx.customAllocRes, clang.Spelling(rhs))) {
				found = append(found, tFieldLineFreedFile{clang.Spelling(m), clang.StartLine(m), false, clang.FileOf(clang.Clang_getCursorLocation(m))})
				al := ctx.allocatedResource(rhs, clang.Spelling(m), clang.StartLine(m))
				if !has(ctx.prog.resources, al.res) && clang.InSubjectFile(clang.Clang_getCursorLocation(m)) {
					// it runs in every constructor, so it belongs to none: asked for in its own right
					ctx.prog.funcs = append(ctx.prog.funcs, func_{name: name + "::" + clang.Spelling(m), line: clang.StartLine(m), file: clang.FileOf(clang.Clang_getCursorLocation(m)), body: []*stmt{emit(ikFieldAlloc, clang.StartLine(m), "this->"+clang.Spelling(m), al.res, 0, "this::"+clang.Spelling(m), "", 0, "this", 0)}})
				}
			}
		}
		if len(found) == 0 {
			continue
		}
		for _, f := range found {
			found := false
			for _, it := range get(ctx.ctorAllocs, name, []tFieldLineFreedFile{}) {
				if it.field == f.field {
					found = true
					break
				}
			}
			if !found {
				v3_ := ctx.ctorAllocs[name]
				v3_ = append(v3_, f)
				put(&ctx.ctorAllocs, name, v3_)
			}
		}
		v4_ := ctx.ctorAllocSites[name]
		v4_ = append(v4_, tCtorFound{"", slices.Clone(found)})
		put(&ctx.ctorAllocSites, name, v4_)
	}
}

func (ctx *fnCtx) declaresDeleted(c clang.CXCursor) bool {
	// Is this member declared `= delete`? libclang before 16 has no `clang_CXXMethod_isDeleted`,
	// so the declaration's own tokens answer it: `= delete` can only appear as the definition of
	// the member being declared.
	var toks []clang.CXToken
	var cnt uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &cnt)
	defer disposeTokens(ctx.tu, toks, cnt)
	arr := toks
	sawEq := false
	for i := range int(cnt) {
		t := clang.Clang_getTokenSpelling(ctx.tu, arr[i])
		if t == "=" {
			sawEq = true
		} else if sawEq && t == "delete" {
			return true
		} else if t != "delete" {
			sawEq = sawEq && t == "="
		}
	}
	return false
}

// THE RULE OF THREE, checked. A class declared `@raii` owns a resource its destructor
// releases. If the compiler is still allowed to copy it member-wise — no copy constructor,
// or no copy assignment operator, and neither deleted — then a copy hands two objects the
// same pointer and the second destructor releases it again. That is a double free the class
// carries with it to every caller, including ones in other translation units, so it is
// reported where the promise is made rather than at some copy site that may not exist yet.
//
// `= default` counts as NOT having one: a defaulted copy IS the member-wise copy. `= delete`
// resolves it — a class that cannot be copied cannot be copied wrongly.
//
// The finding is attached to the DESTRUCTOR, so the ordinary coverage gate and `@unsafe`
// apply to it exactly as to any other finding.
func (ctx *fnCtx) scanRaiiCopySafety() {
	if len(ctx.raiiTypes) == 0 {
		return
	}
	ctx.copyGapClasses = map[string][]string{}
	ctx.copyGaps = map[string][]tClsWhatLine{}
	var classes []clang.CXCursor
	cv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if int(k) == clang.CkNamespace || int(k) == clang.CkLinkageSpec || int(k) == clang.CkUnexposedDecl {
			return clang.CvrRecurse
		}
		if int(k) == clang.CkClassDecl || int(k) == clang.CkStructDecl {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), cv, &classes)
	for _, cls := range classes {
		name := clang.Spelling(cls)
		if !has(ctx.raiiTypes, name) {
			continue
		}
		dtor := ""
		hasCopyCtor := false
		hasCopyAssign := false
		copyCtorBlocked := false
		copyAssignBlocked := false
		for _, m := range collectChildren(cls) {
			switch clang.Clang_getCursorKind(m) {
			case clang.CkDestructor:
				dtor = clang.Spelling(m)
			case clang.CkConstructor:
				if clang.Clang_CXXConstructor_isCopyConstructor(m) != 0 {
					if ctx.declaresDeleted(m) {
						copyCtorBlocked = true
					} else if clang.Clang_CXXMethod_isDefaulted(m) == 0 {
						hasCopyCtor = true
					}
				}
			case clang.CkCXXMethod:
				if clang.Spelling(m) == "operator=" && len(funcParams(m)) == 1 {
					if ctx.declaresDeleted(m) {
						copyAssignBlocked = true
					} else if clang.Clang_CXXMethod_isDefaulted(m) == 0 {
						hasCopyAssign = true
					}
				}
			default:
			}
		}
		// no destructor: nothing here releases, nothing to double
		if len(dtor) == 0 {
			continue
		}
		if !hasCopyCtor && !copyCtorBlocked {
			v1_ := ctx.copyGapClasses[name]
			v1_ = append(v1_, "copy constructor")
			put(&ctx.copyGapClasses, name, v1_)
		}
		if !hasCopyAssign && !copyAssignBlocked {
			v2_ := ctx.copyGapClasses[name]
			v2_ = append(v2_, "copy assignment operator")
			put(&ctx.copyGapClasses, name, v2_)
		}
	}
}

// An `@raii` class whose constructor allocates into a member but that declares no destructor,
// or declares it `= default`: the destructor the compiler generates releases nothing, so every
// instance leaks what its constructor allocated. Reported at the allocation: in the
// constructor, or for a default member initializer in the generated destructor. A destructor
// declared here and defined in another file is checked there.
func (ctx *fnCtx) scanRaiiDestructors() {
	if len(ctx.raiiTypes) == 0 {
		return
	}
	var classes []clang.CXCursor
	cv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if int(k) == clang.CkNamespace || int(k) == clang.CkLinkageSpec || int(k) == clang.CkUnexposedDecl {
			return clang.CvrRecurse
		}
		if (int(k) == clang.CkClassDecl || int(k) == clang.CkStructDecl || int(k) == clang.CkClassTemplate) && clang.Clang_isCursorDefinition(c) != 0 {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), cv, &classes)
	for _, cls := range classes {
		name := clang.Spelling(cls)
		if !has(ctx.raiiTypes, name) {
			continue
		}
		// a destructor with a body of its own (`= default` has none)
		written := false
		var dtor clang.CXCursor
		// constructors this file declares but does not define
		var elsewhere []string
		for _, m := range collectChildren(cls) {
			switch clang.Clang_getCursorKind(m) {
			case clang.CkDestructor:
				// `A::~A() = default;` out of the class is
				// a definition, checked as a destructor
				written = clang.Clang_CXXMethod_isDefaulted(m) == 0
				dtor = m
			case clang.CkConstructor:
				if clang.Clang_CXXMethod_isDefaulted(m) == 0 && !ctx.declaresDeleted(m) && clang.Clang_Cursor_isNull(clang.Clang_getCursorDefinition(m)) != 0 {
					elsewhere = append(elsewhere, "'"+clang.Spelling(m)+"' declared at line "+strconv.Itoa(clang.StartLine(m)))
				}
			default:
			}
		}
		if written {
			// the destructor is checked against what the constructors allocate: where one of them is
			// defined in another file, what this destructor has to release is not known here
			def := clang.Clang_getCursorDefinition(dtor)
			if len(elsewhere) > 0 && clang.Clang_Cursor_isNull(def) == 0 && clang.InSubjectFile(clang.Clang_getCursorLocation(def)) {
				k1_ := clang.Usr(dtor)
				v2_ := ctx.copyGaps[k1_]
				v2_ = append(v2_, tClsWhatLine{name, "CTOR_ELSEWHERE " + strings.Join(elsewhere, ", "), clang.StartLine(def)})
				put(&ctx.copyGaps, k1_, v2_)
			}
			continue
		}
		if !has(ctx.ctorAllocSites, name) {
			continue
		}
		// default member initializers
		var implicit []tClsWhatLine
		for _, el3_ := range ctx.ctorAllocSites[name] {
			ctor := el3_.ctor
			found := el3_.found
			for _, f := range found {
				if f.freed {
					continue
				}
				if len(ctor) > 0 {
					k4_ := ctor
					v5_ := ctx.copyGaps[k4_]
					v5_ = append(v5_, tClsWhatLine{name, "NO_DESTRUCTOR " + f.field, f.line})
					put(&ctx.copyGaps, k4_, v5_)
				} else {
					implicit = append(implicit, tClsWhatLine{name, "NO_DESTRUCTOR_INIT " + f.field, f.line})
				}
			}
		}
		if len(implicit) > 0 {
			// no constructor of this file is where the member is allocated: the finding belongs to the
			// destructor the compiler generates, which is what fails to release it
			ctx.prog.funcs = append(ctx.prog.funcs, func_{name: name + "::~" + name, line: clang.StartLine(cls), file: clang.FileOf(clang.Clang_getCursorLocation(cls)), copyGaps: slices.Clone(implicit)})
		}
	}
}

// Where an `@raii` class that is MISSING a copy operation is actually copied. The finding
// belongs here, at the copy, and not on the class: a class that can be copied wrongly but
// never is has no double free, and saying otherwise on every owning class would be noise
// rather than a finding. A class copied in another translation unit is caught there, by this
// same scan — the class's `@raii` declaration travels in the header that TU includes.
func (ctx *fnCtx) scanOwnerCopySites() {
	if len(ctx.copyGapClasses) == 0 && len(ctx.selfAssignClasses) == 0 {
		return
	}
	var fns []clang.CXCursor
	fv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if isFuncContainer(c) {
			return clang.CvrRecurse
		}
		if isBody(bodyOf(c)) {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), fv, &fns)
	for _, fn := range fns {
		var sites []tClsWhatLine
		var walk func(ctx *fnCtx, n clang.CXCursor, sites *[]tClsWhatLine)
		walk = func(ctx *fnCtx, n clang.CXCursor, sites *[]tClsWhatLine) {

			k := clang.Clang_getCursorKind(n)
			if k == clang.CkCallExpr {
				refd := clang.Clang_getCursorReferenced(n)
				rk := clang.Clang_getCursorKind(refd)
				if rk == clang.CkConstructor {
					// `X b(a);` / `X b = a;` — a construction of X taking an lvalue X: the copy
					// constructor. `std::move(a)` is a MOVE and never member-wise-copies.
					cls := raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(n)))
					if slices.Contains(get(ctx.copyGapClasses, cls, []string{}), "copy constructor") {
						for _, arg := range collectChildren(n) {
							if stdMoveOperand(arg).has {
								continue
							}
							if raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(unwrap(arg)))) == cls {
								*sites = append(*sites, tClsWhatLine{cls, "copy constructor", clang.StartLine(n)})
								break
							}
						}
					}
				} else if rk == clang.CkCXXMethod && clang.Spelling(refd) == "operator=" {
					kids := collectChildren(n)
					if len(kids) >= 1 {
						cls := raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(unwrap(kids[0]))))
						if slices.Contains(get(ctx.copyGapClasses, cls, []string{}), "copy assignment operator") {
							*sites = append(*sites, tClsWhatLine{cls, "copy assignment operator", clang.StartLine(n)})
						} else if has(ctx.selfAssignClasses, cls) && len(kids) >= 3 {
							// `x = x` written out, through an operator that releases before it reads its
							// source: not a latent hazard but this path, now. The operator is reported at
							// its own declaration too — that says where to fix it; this says what breaks.
							// the two operands name the same object. Resolved from the cursors directly:
							// this scan runs before lowering, so the owner tables are not populated yet.
							// an operator call's children are [object, callee-reference, argument...]:
							// the source is the LAST, not the second.
							l := unwrap(kids[0])
							r := unwrap(kids[len(kids)-1])
							if clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(r) == clang.CkDeclRefExpr && len(clang.ReferencedUsr(l)) > 0 && clang.ReferencedUsr(l) == clang.ReferencedUsr(r) {
								*sites = append(*sites, tClsWhatLine{cls, "SELF", clang.StartLine(n)})
							}
						}
					}
				}
			}
			for _, ch := range collectChildren(n) {
				walk(ctx, ch, sites)
			}
		}
		walk(ctx, bodyOf(fn), &sites)
		if len(sites) > 0 {
			put(&ctx.copyGaps, clang.Usr(fn), slices.Clone(sites))
		}
	}
}

// SELF-ASSIGNMENT SAFETY, checked the way koichiro checks anything: is the check on the path?
//
// `x = x` is legal C++ and the assignment operator must survive it. An operator that
// RELEASES a member and only afterwards reads the source's members has, on self-assignment,
// read memory it just freed. The two ways to be safe are both visible in the body:
// * guard the work with a comparison of `this` against the source (`if (&o != this)`), or
// * do the reading first and release only once the new value is in hand (copy-and-swap,
// allocate-then-release) — then the release is not followed by any read of the source.
// Neither present, and the operator is unsafe for a case the language allows.
//
// Scoped to `@raii` classes: the declaration that the class owns something its destructor
// releases is what makes the release here meaningful. Every `operator=` DEFINITION in the
// translation unit is scanned, inline or out of line.
func (ctx *fnCtx) scanSelfAssignSafety() {
	if len(ctx.raiiTypes) == 0 {
		return
	}
	ctx.selfAssign = map[string]string{}
	ctx.selfAssignClasses = set[string]{}
	var meths []clang.CXCursor
	mv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if isFuncContainer(c) {
			return clang.CvrRecurse
		}
		if clang.Clang_getCursorKind(c) == clang.CkCXXMethod && clang.Spelling(c) == "operator=" && isBody(bodyOf(c)) {
			*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), mv, &meths)
	for _, m := range meths {
		cls := clang.Spelling(clang.Clang_getCursorSemanticParent(m))
		if !has(ctx.raiiTypes, cls) {
			continue
		}
		ps := funcParams(m)
		if len(ps) != 1 {
			continue
		}
		pKey := ps[0].key
		body := bodyOf(m)
		guarded := false
		// SOURCE OFFSETS, not line numbers: an operator written on one line
		// (`{ delete[] d; d = new char[n]; copy(o.d); }`) has its release and its read of the source
		// on the same line, and a line comparison cannot order them.
		releaseAt := maxInt
		lastParamReadAt := -1
		var walk func(ctx *fnCtx, n clang.CXCursor)
		walk = func(ctx *fnCtx, n clang.CXCursor) {

			k := clang.Clang_getCursorKind(n)
			if k == clang.CkIfStmt {
				// a condition mentioning both `this` and the source is the self-assignment check
				kids := collectChildren(n)
				if len(kids) >= 1 {
					sawThis := false
					sawParam := false
					var cond func(ctx *fnCtx, q clang.CXCursor)
					cond = func(ctx *fnCtx, q clang.CXCursor) {

						if clang.Clang_getCursorKind(q) == clang.CkCXXThisExpr {
							sawThis = true
						}
						if clang.Clang_getCursorKind(q) == clang.CkDeclRefExpr && clang.ReferencedUsr(q) == pKey {
							sawParam = true
						}
						for _, ch := range collectChildren(q) {
							cond(ctx, ch)
						}
					}
					cond(ctx, kids[0])
					if sawThis && sawParam {
						guarded = true
					}
				}
			} else if k == clang.CkCallExpr && has(ctx.deallocators, clang.Spelling(n)) || k == clang.CkCXXDeleteExpr {
				for _, arg := range collectChildren(n) {
					tmpTuple := fieldPath(unwrap(arg))
					fk := tmpTuple.key
					if strings.HasPrefix(fk, "this::") {
						if clang.StartOffset(n) < releaseAt {
							releaseAt = clang.StartOffset(n)
						}
					}
				}
			} else if k == clang.CkDeclRefExpr && clang.ReferencedUsr(n) == pKey {
				lastParamReadAt = max(lastParamReadAt, clang.StartOffset(n))
			}
			for _, ch := range collectChildren(n) {
				walk(ctx, ch)
			}
		}
		walk(ctx, body)
		if !guarded && releaseAt < maxInt && lastParamReadAt > releaseAt {
			put(&ctx.selfAssign, clang.Usr(m), cls)
			incl(&ctx.selfAssignClasses, cls)
		}
	}
}

func (ctx *fnCtx) mentionsUnshared(c clang.CXCursor) (result bool) {
	if slices.Contains([]int{clang.CkDeclRefExpr, clang.CkMemberRefExpr}, int(clang.Clang_getCursorKind(c))) {
		d := clang.Clang_getCursorReferenced(c)
		if has(ctx.unshared, clang.Spelling(d)) || has(ctx.unshared, qualName(d)) {
			return true
		}
	}
	for _, ch := range collectChildren(c) {
		if ctx.mentionsUnshared(ch) {
			return true
		}
	}
	return result
}

// The variables of this function whose storage some thread is given.
func (ctx *fnCtx) collectThreadGiven(c clang.CXCursor) {
	if clang.Clang_getCursorKind(c) == clang.CkCallExpr && slices.Contains(threadStarters, clang.Spelling(c)) {
		for _, v := range ctx.threadObjects(c) {
			incl(&ctx.threadGiven, v.key)
		}
	}
	for _, ch := range collectChildren(c) {
		ctx.collectThreadGiven(ch)
	}
}

// The pointer and integer variables whose address goes anywhere but into a call: what is
// written through it later cannot be seen at the variable. (A call given the address may change
// the variable then, which scanLockUse reports.)
func (ctx *fnCtx) collectKeptAddresses(c clang.CXCursor, argument_ bool) {
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(c) == "&" && len(kids) == 1 && !argument_ {
		o := unwrap(kids[0])
		if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr && !recordOf(o).found || clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr && recordOf(o).pointer {
			incl(&ctx.addressKept, clang.ReferencedUsr(o))
		}
	}
	for _, ch := range kids {
		ctx.collectKeptAddresses(ch, k == clang.CkCallExpr || argument_ && (int(k) == clang.CkUnexposedExpr || int(k) == clang.CkParenExpr || int(k) == clang.CkCStyleCastExpr))
	}
}

// The initialisers a constructor writes before its body: `A(char *p) : data(new char[n]), q(p)`
// is `data = new char[n]; q = p;` ahead of the first statement. They run in the order the class
// declares its bases and members, whatever order they are written in.
func (ctx *fnCtx) lowerMemberInits(ctor clang.CXCursor, outp *[]*stmt) {
	parts := collectChildren(ctor)
	var inits []tOrderMemberValue
	for i := range len(parts) - 1 {
		k := clang.Clang_getCursorKind(parts[i])
		if !(int(k) == clang.CkMemberRef || int(k) == clang.CkTypeRef) || clang.Clang_isExpression(clang.Clang_getCursorKind(parts[i+1])) == 0 {
			continue
		}
		var t1_ int
		if k == clang.CkMemberRef {
			t1_ = clang.StartOffset(clang.Clang_getCursorReferenced(parts[i]))
		} else {
			t1_ = -1
		}
		inits = append(inits, tOrderMemberValue{t1_, parts[i], parts[i+1]})
	}
	slices.SortStableFunc(inits, func(x tOrderMemberValue, y tOrderMemberValue) int {

		return cmp.Compare(x.order, y.order)
	})
	for _, el2_ := range inits {
		m := el2_.member
		value := el2_.value
		line := clang.StartLine(m)
		key := "this::" + clang.Spelling(m)
		disp := "this->" + clang.Spelling(m)
		v := unwrap(value)
		if clang.Clang_getCursorKind(v) == clang.CkInitListExpr && len(collectChildren(v)) == 1 && clang.IsPointerType(clang.Clang_getCursorReferenced(m)) {
			// `q{p}`
			v = unwrap(collectChildren(v)[0])
		}
		if ctx.refActive {
			ctx.refEvents(value, outp)
		}
		if clang.Clang_getCursorKind(m) == clang.CkMemberRef && clang.IsPointerType(clang.Clang_getCursorReferenced(m)) {
			al := ctx.allocatedResource(v, clang.Spelling(m), line)
			if al.allocates {
				for _, arg := range collectChildren(v) {
					ctx.lowerExprCalls(arg, outp)
				}
				put(&ctx.tracked, key, true)
				*outp = append(*outp, emit(ikFieldAlloc, line, disp, al.res, 0, key, "", 0, "this", 0))
			} else if clang.Clang_getCursorKind(v) == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(v)] {
				*outp = append(*outp, emit(ikFieldStore, line, clang.Spelling(v), disp, 0, clang.ReferencedUsr(v), key, 0, "", 0))
				ctx.declaredMove(v, disp, key, line, outp)
				put(&ctx.tracked, key, true)
			} else {
				ctx.lowerExprCalls(value, outp)
			}
		} else if clang.Clang_getCursorKind(m) == clang.CkMemberRef && has(ctx.raiiVars, key) {
			// an owner: it takes what it is built from, a raw pointer (`up(p)`) or another owner
			ctx.scanMayThrow(value, outp)
			mvs := ctx.ownedOperandsIn(value)
			if len(mvs) > 0 {
				ctx.addOwnerEdge(value, line)
			} else {
				ctx.lowerExprCalls(value, outp)
			}
			for _, mv := range mvs {
				ctx.moveOwner(mv.key, mv.disp, line, outp)
				if !has(ctx.raiiVars, mv.key) && !has(ctx.structOwnerVars, mv.key) && ctx.tracked[mv.key] {
					*outp = append(*outp, emit(ikInterior, line, mv.disp, disp, 0, mv.key, key, 0, "", 0))
				}
			}
		} else {
			ctx.lowerExprCalls(value, outp)
		}
		ctx.scanDerefs(value, outp)
		ctx.scanInvariantWrites(value, outp)
		ctx.scanGuarded(value, outp)
		ctx.scanInit(value, outp)
		ctx.scanVariant(value, outp)
	}
}

// Tell apart the parameters of `fn` that one pack expands to.
func placePackParams(fn clang.CXCursor) {
	clang.PackParams = []clang.CXCursor{}
	seen := set[string]{}
	var repeated []clang.CXCursor
	for _, p := range collectChildren(fn) {
		if clang.Clang_getCursorKind(p) == clang.CkParmDecl && containsOrIncl(&seen, clang.Usr(p)) {
			repeated = append(repeated, p)
		}
	}
	clang.PackParams = slices.Clone(repeated)
}

// The locals a loop both releases and allocates into, declared before it
// (`p = NULL; while (…) { free(p); p = malloc(n); }`). What they hold at the top of the body is
// what the end of it stored, so they are followed from their declaration on and not from the
// allocation, which comes later in the source than what releases it on the next turn.
func (ctx *fnCtx) trackLoopOwners(body clang.CXCursor) {
	outerLocal := func(e clang.CXCursor, loopStart int) (result string) {

		v := unwrap(e)
		key := clang.ReferencedUsr(v)
		if root, _, arrow, ok := member(v); ok && !arrow { // a member or an element of one
			key = ctx.fieldPath(v).key
			v = root
		}
		if clang.Clang_getCursorKind(v) != clang.CkDeclRefExpr {
			return ""
		}
		d := clang.Clang_getCursorReferenced(v)
		if clang.Clang_getCursorKind(d) == clang.CkVarDecl && clang.HasAutomaticStorage(d) && clang.StartOffset(d) < loopStart {
			return key
		}
		return result
	}
	var walk func(ctx *fnCtx, n clang.CXCursor, loopStart int, held *tAllocatedReleased)
	walk = func(ctx *fnCtx, n clang.CXCursor, loopStart int, held *tAllocatedReleased) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkLambdaExpr {
			return
		}
		kids := collectChildren(n)
		if loopStart >= 0 {
			if k == clang.CkBinaryOperator && len(kids) == 2 {
				rhs := unwrap(kids[1])
				owned := clang.Clang_getCursorKind(rhs) == clang.CkCallExpr && has(ctx.returnContracts, clang.Spelling(rhs)) && ctx.returnContracts[clang.Spelling(rhs)].kind == rcOwned
				if (owned || ctx.allocatedResource(rhs, "", 0).allocates) && ctx.binOperator(n) == "=" {
					incl(&held.allocated, outerLocal(kids[0], loopStart))
					if to := unwrap(kids[0]); clang.Clang_getCursorKind(to) == clang.CkDeclRefExpr {
						incl(&held.made, clang.ReferencedUsr(to))
					}
				} else if clang.Clang_getCursorKind(rhs) == clang.CkDeclRefExpr && clang.IsPointerType(rhs) && ctx.binOperator(n) == "=" {
					if to := outerLocal(kids[0], loopStart); to != "" {
						held.given = append(held.given, [2]string{to, clang.ReferencedUsr(rhs)})
					}
				}
			} else if k == clang.CkVarDecl && len(kids) > 0 {
				if init := unwrap(kids[len(kids)-1]); ctx.ownedResult(init).owned || ctx.allocatedResource(init, "", 0).allocates {
					incl(&held.made, clang.Usr(n))
				}
			} else if k == clang.CkCXXDeleteExpr || k == clang.CkCallExpr && has(ctx.deallocators, clang.Spelling(n)) {
				for _, arg := range kids {
					incl(&held.released, outerLocal(arg, loopStart))
				}
			}
		}
		if loopStart < 0 && (int(k) == clang.CkForStmt || int(k) == clang.CkWhileStmt || int(k) == clang.CkDoStmt || int(k) == clang.CkCXXForRangeStmt) {
			var inside tAllocatedReleased
			for _, ch := range kids {
				walk(ctx, ch, clang.StartOffset(n), &inside)
			}
			for _, g := range inside.given { // `p = make(); …; q = p;`
				if has(inside.made, g[1]) {
					incl(&inside.allocated, g[0])
				}
			}
			for _, key := range sortedKeys(both(inside.allocated, inside.released)) {
				if len(key) > 0 {
					put(&ctx.tracked, key, true)
				}
				if base, _, part := strings.Cut(key, "::"); part {
					incl(&ctx.fieldBaseVars, base)
				}
			}
		} else {
			for _, ch := range kids {
				walk(ctx, ch, loopStart, held)
			}
		}
	}
	var none tAllocatedReleased
	walk(ctx, body, -1, &none)
}

func lowerFunction(ctx *fnCtx, c clang.CXCursor) func_ {
	// Lower a function definition's body into its own Func, seeding any `@frees` parameter as an
	// incoming obligation so the body must discharge it.
	body := bodyOf(c)
	placePackParams(c)
	fn := func_{name: clang.Spelling(c), symbol: clang.Usr(c), line: clang.StartLine(c), file: clang.FileOf(clang.Clang_getCursorLocation(c)), isStatic: clang.Clang_Cursor_getStorageClass(c) == clang.ScStatic, copyGaps: slices.Clone(get(ctx.copyGaps, clang.Usr(c), []tClsWhatLine{})), selfAssignCls: ctx.selfAssign[clang.Usr(c)]}
	// what the function declares about its result, for comparison across files
	for _, rkey := range []string{clang.Spelling(c), qualName(c)} {
		if len(rkey) > 0 && has(ctx.returnContracts, rkey) && ctx.returnContracts[rkey].kind == rcOwned {
			fn.ownsReturn = true
		}
	}
	fn.nothrow = (has(ctx.nothrowFuncs, clang.Spelling(c)) || has(ctx.nothrowFuncs, qualName(c))) && !slices.Contains([]int{1, 4, 9}, int(clang.Clang_getCursorExceptionSpecificationType(c)))
	// the key this function's contracts live under: `Class::method` for a member function
	var fnKey string
	q := qualName(c)
	if len(q) > 0 && (has(ctx.bodyContracts, q) || has(ctx.ownsOut, q) || has(ctx.countedBy, q) || has(ctx.invariants, q) || has(ctx.guardedBy, q)) {
		fnKey = q
	} else {
		fnKey = clang.Spelling(c)
	}
	// accumulate this function's ownership-flow call edges
	ctx.callEdges = []callEdge{}
	// LONGJMP: what this function declares, whether it is a landing site, and the objects in
	// scope from the start — its by-value class parameters, whose destructors run on return.
	ctx.curOwnsReturn = fn.ownsReturn && clang.Clang_getCanonicalType(clang.Clang_getCursorResultType(c)).Kind == clang.TyPointer
	ctx.curFnLongjmps = has(ctx.longjmpFuncs, clang.Spelling(c)) || has(ctx.longjmpFuncs, qualName(c))
	ctx.landingRecs = []landingRec{}
	ctx.checkNoreturnLabels(body)
	ctx.resultOwns = !valueRefers(clang.Clang_getCursorResultType(c), 0)
	ctx.findLandingSites(body)
	ctx.collectJmpLocals(c, body)
	ctx.curUnique = set[string]{}
	// the `@distinct` sets of this function, its parameters by key and its globals by name
	ctx.curDistinct = [][]string{}
	{
		sets := cloneSSstring(get(ctx.distinctSets, clang.Spelling(c), [][]string{}))
		if len(qualName(c)) > 0 {
			sets = append(sets, cloneSSstring(get(ctx.distinctSets, qualName(c), [][]string{}))...)
		}
		for _, set_ := range sets {
			var members []string
			for _, name := range set_ {
				key := name
				for _, p := range collectChildren(c) {
					if clang.Clang_getCursorKind(p) == clang.CkParmDecl && clang.Spelling(p) == name {
						key = clang.Usr(p)
					}
				}
				members = append(members, key)
			}
			ctx.curDistinct = append(ctx.curDistinct, slices.Clone(members))
		}
	}
	ctx.collectUniqueFacts(c, body)
	ctx.collectRefFacts(c, body, fnKey)
	// the declared jump target, with `$N` written as this definition's own parameter names, so
	// the longjmps in the body can be checked against it
	ctx.curFnTarget = ""
	for _, key := range []string{clang.Spelling(c), qualName(c)} {
		if has(ctx.longjmpTargets, key) {
			var names []string
			for _, p := range collectChildren(c) {
				if clang.Clang_getCursorKind(p) == clang.CkParmDecl {
					names = append(names, clang.Spelling(p))
				}
			}
			t := ctx.longjmpTargets[key]
			i := 0
			for i < len(t) {
				if t[i] == '$' && i+1 < len(t) && isDigit(t[i+1]) {
					j := i + 1
					for j < len(t) && isDigit(t[j]) {
						j++
					}
					k := parseInt(t[i+1:j]) - 1
					var t2_ string
					if k >= 0 && k < len(names) {
						t2_ = names[k]
					} else {
						t2_ = t[i:j]
					}
					ctx.curFnTarget += t2_
					i = j
				} else if slices.Contains([]byte{' ', '\t', '\x0b', '\r', '\n', '\x0c'}, t[i]) {
					i++
				} else {
					ctx.curFnTarget += string(rune(t[i]))
					i++
				}
			}
			break
		}
	}
	ctx.longjmpEmitted = set[int]{}
	ctx.liveLocals = []tNameTypDispLine{}
	ctx.pendingLocal = []tNameTypDispLine{}
	for _, p := range collectChildren(c) {
		if clang.Clang_getCursorKind(p) == clang.CkParmDecl {
			ty := ctx.destructibleType(p)
			if len(ty) > 0 {
				ctx.liveLocals = append(ctx.liveLocals, tNameTypDispLine{clang.Spelling(p), ty, clang.Clang_getTypeSpelling(clang.Clang_getCursorType(p)), clang.StartLine(p)})
			}
		}
	}
	// body param seeds (generic): @frees -> ikObligation (must be discharged ->
	// CONTRACT_NOT_HONORED), @borrows -> ikBorrow (non-owning; a stray free is
	// BORROW_FREED). Tracking is enabled so the body's free(p) is recognised.
	params := funcParams(c)
	// The DEFINING function's param name -> key map. Declared contracts (@counted_by /
	// @invariant / @guarded_by) store their operands as raw exprs and are resolved HERE, against
	// THIS body's params — so a contract declared on a header prototype binds to its
	// implementation in another TU (cross-file: the operand `v->data` keys off THIS `v`).
	implByName := map[string]string{}
	for _, p := range params {
		put(&implByName, p.name, p.key)
	}
	// SPATIAL: seed declared `@counted_by` (ptr, len) pairs so a bound naming the size
	// parameter covers the buffer parameter (relates `js` to `len`, `tokens` to num_tokens).
	for _, pair := range get(ctx.countedBy, fnKey, []tBufExprSizeExprOff{}) {
		buf := resolveInvLValue(implByName, pair.bufExpr)
		size := resolveInvLValue(implByName, pair.sizeExpr)
		if buf.ok && size.ok {
			put(&ctx.bufSizeSym, buf.key, tSymKeySymDispOff{size.key, size.disp, pair.off})
		}
	}
	// INVARIANT: the protected fields of this function (write-barrier + @maintains targets).
	ctx.curProtected = map[string]tDispSizeKeySizeDispRel{}
	unsignedKeys := unsignedIntParamKeys(c)
	for _, inv := range get(ctx.invariants, fnKey, []tLhsExprRelRhsExpr{}) {
		lhs := resolveInvLValue(implByName, inv.lhsExpr)
		rhs := resolveInvLValue(implByName, inv.rhsExpr)
		if !lhs.ok || !rhs.ok {
			continue
		}
		put(&ctx.curProtected, lhs.key, tDispSizeKeySizeDispRel{lhs.disp, rhs.key, rhs.disp, inv.rel, has(unsignedKeys, rhs.key) || has(ctx.fieldUnsigned, rhs.key)})
		// carry the invariant to the engine so the spatial pass can CHAIN through it at an
		// index sink (`i < field` ∧ `field REL size` ⟹ `i < size`). symOff folds the
		// relation to a strict bound: `<=` is `field < size + 1`, `<` is `field < size`.
		var t3_ int
		if inv.rel == "<=" {
			t3_ = 1
		} else {
			t3_ = 0
		}
		fn.invariants = append(fn.invariants, tFieldKeySizeKeySizeDispSymOff{lhs.key, rhs.key, rhs.disp, t3_})
	}
	// INVARIANT (C2): the LOWER invariants — a protected field known `>= lowConst`. Drives
	// the lower write-barrier check and seeds the field's known lower bound at index sinks.
	ctx.curProtectedLow = map[string]tDispLowConst{}
	for _, lo := range get(ctx.lowInvariants, fnKey, []tFieldExprLowConst{}) {
		f := resolveInvLValue(implByName, lo.fieldExpr)
		if !f.ok {
			continue
		}
		put(&ctx.curProtectedLow, f.key, tDispLowConst{f.disp, lo.lowConst})
		fn.lowInvariants = append(fn.lowInvariants, tFieldKeyLowConst{f.key, lo.lowConst})
	}
	// CONCURRENCY: the `@guarded_by(field: lock)` fields of this function — every access to
	// one emits an ikGuardedAccess sink requiring its lock to be held.
	// a parameter hides a global of the same name
	lockNames := maps.Clone(ctx.globalVars)
	for _, p := range params {
		put(&lockNames, p.name, p.key)
	}
	ctx.curLockNames = maps.Clone(lockNames)
	fn.callsUnshared = len(ctx.unshared) > 0 && ctx.mentionsUnshared(body)
	ctx.threadScope = ctx.prog.concurrentAll || has(ctx.prog.concurrentFuncs, fn.name) || fn.callsUnshared
	ctx.threadGiven = set[string]{}
	if ctx.threadScope {
		ctx.collectThreadGiven(body)
		ctx.collectLambdaLocals(body)
	}
	ctx.loopHeads = []tIndexTextId{}
	ctx.addressKept = set[string]{}
	if ctx.threadScope {
		ctx.collectKeptAddresses(body, false)
	}
	ctx.deadRanges = []tFirstLast{}
	clear(ctx.lockSeen)
	clear(ctx.asmSeen)
	ctx.body = body
	ctx.curUnshared = set[string]{}
	unsharedNames := slices.Clone(get(ctx.unshared, fnKey, get(ctx.unshared, clang.Spelling(c), []string{})))
	for i := range len(unsharedNames) {
		name := unsharedNames[i]
		if has(implByName, name) {
			incl(&ctx.curUnshared, implByName[name])
		} else if name == "this" {
			incl(&ctx.curUnshared, "this")
		} else if has(ctx.globalVars, name) {
			incl(&ctx.curUnshared, ctx.globalVars[name])
		} else {
			continue
		}
		fn.unsharedKeys = append(fn.unsharedKeys, tKeyDisp{get(lockNames, name, name), name})
	}
	for _, key := range sortedKeys(ctx.curUnshared) {
		fn.body = append(fn.body, emit(ikUnsharedStart, clang.StartLine(c), "", "", 0, key, "", 0, "", 0))
	}
	// a struct passed by value is this call's own copy
	if ctx.threadScope {
		for i := range int(clang.Clang_Cursor_getNumArguments(c)) {
			p := clang.Clang_Cursor_getArgument(c, uint32(i))
			if clang.Clang_getCanonicalType(clang.Clang_getCursorType(p)).Kind == clang.TyRecord {
				fn.body = append(fn.body, emit(ikUnsharedStart, clang.StartLine(c), clang.Spelling(p), "", 0, clang.Usr(p), "", 0, "", 0))
			}
		}
	}
	for _, e := range get(ctx.requiresLockByCallee, fnKey, []string{}) {
		lk := resolveInvLValue(lockNames, e)
		if has(ctx.lockClasses, e) {
			fn.requiresLocks = append(fn.requiresLocks, tKeyDisp{e, e})
		} else if lk.ok {
			fn.requiresLocks = append(fn.requiresLocks, tKeyDisp{get(ctx.varClass, lk.key, lk.key), lk.disp})
		}
	}
	ctx.curGuarded = map[string]tDispLockKeyLockDisp{}
	for _, g := range get(ctx.guardedBy, fnKey, []tFieldExprLockExpr{}) {
		field := resolveInvLValue(lockNames, g.fieldExpr)
		lock := resolveInvLValue(lockNames, g.lockExpr)
		if has(ctx.lockClasses, g.lockExpr) {
			lock = tOkKeyDisp{true, g.lockExpr, g.lockExpr}
		} else if lock.ok && has(ctx.varClass, lock.key) {
			lock.key = ctx.varClass[lock.key]
		}
		if field.ok && lock.ok {
			put(&ctx.curGuarded, field.key, tDispLockKeyLockDisp{field.disp, lock.key, lock.disp})
		}
	}
	// CONCURRENCY (lock-balance): the `@acquires` / `@releases` lock contracts of this function,
	// resolved to held-set keys (the same key lockKeyOf produces at an acquire/release call).
	for _, e := range get(ctx.acquiresExprs, fnKey, []string{}) {
		lk := resolveInvLValue(implByName, e)
		if lk.ok {
			fn.acquiresLocks = append(fn.acquiresLocks, tKeyDisp{lk.key, lk.disp})
		} else if has(ctx.lockClasses, e) {
			// `@acquires(X)` names a lock class
			fn.acquiresLocks = append(fn.acquiresLocks, tKeyDisp{e, e})
		}
	}
	for _, e := range get(ctx.releasesExprs, fnKey, []string{}) {
		lk := resolveInvLValue(implByName, e)
		if lk.ok {
			fn.releasesLocks = append(fn.releasesLocks, tKeyDisp{lk.key, lk.disp})
		} else if has(ctx.lockClasses, e) {
			fn.releasesLocks = append(fn.releasesLocks, tKeyDisp{e, e})
		}
	}
	// TYPE-CONFUSION: the `@variant(member : tag == value)` members of this function.
	ctx.curVariants = map[string]tDispTagKeyTagDispValue{}
	for _, v := range get(ctx.variants, fnKey, []tMemberExprTagExprValue{}) {
		member := resolveFieldPathExpr(implByName, v.memberExpr)
		tag := resolveFieldPathExpr(implByName, v.tagExpr)
		if member.ok && tag.ok {
			put(&ctx.curVariants, member.key, tDispTagKeyTagDispValue{member.disp, tag.key, tag.disp, v.value})
		}
	}
	// INIT: per-function definite-assignment candidates
	ctx.uninitLocals = set[string]{}
	ctx.initAddrTaken = map[string]string{}
	// CORRELATED BRANCHES: what cannot change here
	ctx.scanStableScalars(c)
	ctx.rawHandedOut = set[string]{}
	ctx.lambdaSpans = []tFirstLast{}
	// param keys given an ownership-contract seed
	seeded := set[string]{}
	// `@owns(p)` / `@owns(*p)` out-params
	ctx.ownsOutParams = map[string]string{}
	ctx.outStored = set[string]{}
	ctx.outNames = map[string]string{}
	for _, el4_ := range get(ctx.ownsOut, fnKey, []tIdxAccessor{}) {
		idx := el4_.idx
		acc := el4_.accessor
		if idx < len(params) {
			put(&ctx.ownsOutParams, params[idx].key, acc)
			put(&ctx.outNames, params[idx].key, params[idx].name)
			if acc == "*" && !slices.ContainsFunc(get(ctx.bodyContracts, fnKey, []tIdxInstrAccessor{}), func(c tIdxInstrAccessor) bool { return c.idx == idx && c.accessor == "*" }) {
				// nothing is handed in through it
				fn.body = append(fn.body, emit(ikSetNull, clang.StartLine(c), "*"+params[idx].name, "", 0, params[idx].key+"::*", "", 0, "", 0))
			}
		}
	}
	for _, el5_ := range get(ctx.bodyContracts, fnKey, []tIdxInstrAccessor{}) {
		idx := el5_.idx
		instr := el5_.instr
		accessor := el5_.accessor
		if idx >= len(params) {
			continue
		}
		p := params[idx]
		// an `@owns(p)` out-param carries nothing IN
		if get(ctx.ownsOutParams, p.key, "-") == "" {
			continue
		}
		// An ACCESSOR contract binds the SLOT the contract names, not the parameter: `@frees(*p)`
		// owns the pointee, `@frees(p.f)` the field. Keyed like any other field path so the
		// existing read / release paths through `fieldPath` resolve it unchanged.
		var key string
		if len(accessor) == 0 {
			key = p.key
		} else {
			key = p.key + "::" + accessor
		}
		var disp string
		if len(accessor) == 0 {
			disp = p.name
		} else if accessor == "*" {
			disp = "*" + p.name
		} else if strings.HasPrefix(accessor, "[") {
			disp = p.name + accessor
		} else {
			disp = p.name + "->" + accessor
		}
		// The SAME contract declared in two places — the header prototype the file includes and
		// the definition, which is ordinary practice — must seed the parameter ONCE. Seeding it
		// twice created two obligations for one parameter, and the single `free(p)` discharged
		// only the second: a false CONTRACT_NOT_HONORED on a function that honours its contract.
		if has(seeded, key) {
			continue
		}
		if instr == ikObligation && len(accessor) == 0 {
			// taken by value: the parameter's destructor releases what it was given. A struct of the
			// program may hold a handle that is a plain number, so `@frees` on one is still checked.
			t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(clang.Clang_Cursor_getArgument(c, uint32(idx))))
			if t.Kind == clang.TyRecord && clang.Clang_isPODType(t) == 0 && releasesItself(t, ctx, 0) && (has(ctx.raiiTypes, raiiBaseName(clang.Clang_getTypeSpelling(t))) || strings.Contains(clang.Usr(clang.Clang_getTypeDeclaration(t)), "@N@std@") || len(ctx.takenBy[fnKey+"|"+strconv.Itoa(idx)+"|"+accessor]) > 0) {
				continue
			}
		}
		put(&ctx.tracked, key, true)
		incl(&seeded, key)
		taken := ctx.takenBy[fnKey+"|"+strconv.Itoa(idx)+"|"+accessor]
		fn.body = append(fn.body, emit(instr, clang.StartLine(c), disp, taken, 0, key, "", 0, "", 0))
		// what the boundary compares is `@frees`
		if len(taken) > 0 {
			continue
		}
		if instr == ikObligation {
			fn.freesParams = append(fn.freesParams, tKeyDisp{key, disp})
		}
		if len(accessor) == 0 && (instr == ikObligation || instr == ikBorrow) {
			var t8_ string
			if instr == ikObligation {
				t8_ = "frees"
			} else {
				t8_ = "borrows"
			}
			fn.paramContracts = append(fn.paramContracts, tIndexContract{idx, t8_})
		}
	}
	// Every OTHER pointer parameter enters as an undeclared incoming pointer. Using /
	// passing it stays inert (we don't claim ownership, so a pure reader/forwarder is
	// NOT memory-relevant); only RELEASING it is UNCONTRACTED_RELEASE (intake-side
	// default-red). It goes in `incomingPtrs`, NOT `tracked`, so lowerCall emits an
	// ikFree for it only on a deallocator / @frees call, not on a use / pass.
	for _, p := range pointerParams(c) {
		if has(seeded, p.key) {
			continue
		}
		incl(&ctx.incomingPtrs, p.key)
		fn.body = append(fn.body, emit(ikIncomingPtr, clang.StartLine(c), p.name, "", 0, p.key, "", 0, "", 0))
	}
	// `@raii` OWNER PARAMETERS — the binding form declares the contract (what KIR emits for
	// every sink): by value (`T v`, moved in at the callsite) or rvalue ref (`T&& v`) -> the
	// callee OWNS it, released by its destructor (ikRaiiAlloc: movable, never a leak); lvalue
	// ref (`T& v` / `const T& v`) -> a BORROW, the caller still owns it (ikBorrow: moving it
	// away is BORROW_MOVED). Tracked so std::move / member uses on the parameter are seen.
	ctx.collectMoveCandidates(c)
	if len(ctx.raiiTypes) > 0 {
		for _, parm := range collectChildren(c) {
			if clang.Clang_getCursorKind(parm) != clang.CkParmDecl {
				continue
			}
			pkey := clang.Usr(parm)
			if has(seeded, pkey) {
				continue
			}
			tmpTuple := ctx.ownerTypeName(parm)
			tn := tmpTuple.name
			rawTy := tmpTuple.raw
			owned := strings.Contains(rawTy, "&&") || !strings.Contains(rawTy, "&")
			if has(ctx.raiiTypes, tn) {
				put(&ctx.tracked, pkey, true)
				if owned {
					put(&ctx.raiiVars, pkey, tn)
					fn.body = append(fn.body, emit(ikRaiiAlloc, clang.StartLine(c), clang.Spelling(parm), tn, 0, pkey, "", 0, "", 0))
				} else {
					var t9_ string
					if tn == movedValueType {
						t9_ = movedValueType
					} else {
						t9_ = ""
					}
					fn.body = append(fn.body, emit(ikBorrow, clang.StartLine(c), clang.Spelling(parm), t9_, 0, pkey, "", 0, "", 0))
				}
			} else if has(ctx.structOwnerFields, tn) {
				// a struct parameter holding owner fields: by value / && the callee OWNS every field;
				// by lvalue reference every field is a BORROW (moving one away is BORROW_MOVED).
				var fields []tKeyDisp
				for _, f := range ctx.structOwnerFields[tn] {
					fk := pkey + "::" + f.name
					fd := clang.Spelling(parm) + "->" + f.name
					put(&ctx.tracked, fk, true)
					fields = append(fields, tKeyDisp{fk, fd})
					if owned {
						put(&ctx.raiiVars, fk, f.cls)
						fn.body = append(fn.body, emit(ikRaiiAlloc, clang.StartLine(c), fd, f.cls, 0, fk, "", 0, "", 0))
					} else {
						fn.body = append(fn.body, emit(ikBorrow, clang.StartLine(c), fd, "", 0, fk, "", 0, "", 0))
					}
				}
				put(&ctx.structOwnerVars, pkey, slices.Clone(fields))
			}
		}
		// A MEMBER FUNCTION of a struct holding owner fields (inline or out-of-line: the semantic
		// parent is the class either way) enters owning every such field through `this` — keyed
		// `this::field`, the identity ownerRef gives `this->p` and the implicit-this `p`. Owned
		// like a by-value struct parameter: movable, released by the destructor (never a leak).
		cls := clang.Spelling(clang.Clang_getCursorSemanticParent(c))
		if clang.Clang_getCursorKind(c) == clang.CkDestructor && has(ctx.raiiTypes, cls) && has(ctx.ctorAllocs, cls) {
			// the DESTRUCTOR of an `@raii` class enters owning every raw member a constructor
			// allocated (ctorAllocs): the class's declared promise is that it releases them here —
			// a member the body never frees is a LEAK, one it frees twice a DOUBLE_FREE.
			for _, f := range ctx.ctorAllocs[cls] {
				fk := "this::" + f.field
				put(&ctx.tracked, fk, true)
				fn.body = append(fn.body, emit(ikAlloc, clang.StartLine(c), "this->"+f.field, resourceFor(&ctx.declared, f.field, f.line, -1, f.file), 0, fk, "", 0, "", 0))
				// the constructor already released it: a destructor free is a DOUBLE_FREE
				if f.freed {
					fn.body = append(fn.body, emit(ikFree, clang.StartLine(c), "this->"+f.field, "", 0, fk, "", 0, "", 0))
				}
			}
		}
		if has(ctx.structOwnerFields, cls) {
			for _, f := range ctx.structOwnerFields[cls] {
				fk := "this::" + f.name
				put(&ctx.tracked, fk, true)
				put(&ctx.raiiVars, fk, f.cls)
				fn.body = append(fn.body, emit(ikRaiiAlloc, clang.StartLine(c), "this->"+f.name, f.cls, 0, fk, "", 0, "", 0))
			}
		}
	}
	var keptChecks func(outp *[]*stmt)
	var keptFound []*stmt
	{
		names := slices.Clone(get(ctx.uniqueParams, fnKey, []string{}))
		if len(names) == 0 {
			names = slices.Clone(get(ctx.uniqueParams, clang.Spelling(c), []string{}))
		}
		var borrowed []string
		var parts []tKeyDisp
		for _, el10_ := range get(ctx.bodyContracts, fnKey, []tIdxInstrAccessor{}) {
			idx := el10_.idx
			instr := el10_.instr
			accessor := el10_.accessor
			if instr != ikBorrow || idx >= len(params) {
				continue
			}
			if p := params[idx]; accessor == "" {
				borrowed = append(borrowed, p.name)
			} else if accessor == "*" {
				parts = append(parts, tKeyDisp{p.key + "::*", "*" + p.name})
			} else {
				sep := "->"
				if strings.HasPrefix(accessor, "[") {
					sep = ""
				}
				parts = append(parts, tKeyDisp{p.key + "::" + accessor, p.name + sep + accessor})
			}
		}
		ctx.asmKept = nil
		keptChecks = func(outp *[]*stmt) {
			ctx.keptEscapes(c, body, names, borrowed, parts, outp)
			ctx.keptPassedOn(body, outp)
		}
		keptChecks(&keptFound)
		fn.body = append(fn.body, keptFound...)
		if ctx.refActive {
			sets := cloneSSstring(get(ctx.distinctSets, clang.Spelling(c), [][]string{}))
			if len(qualName(c)) > 0 {
				sets = append(sets, cloneSSstring(get(ctx.distinctSets, qualName(c), [][]string{}))...)
			}
			for _, set_ := range sets {
				fn.body = append(fn.body, emit(ikRefDistinct, clang.StartLine(c), strings.Join(set_, ";"), "", 0, "", "", 0, "", 0))
			}
		}
	}
	ctx.rcLower(c, body, &fn)
	// stores into a `@calls` pointer that its set does not allow, written in this function (after
	// the parameters' instructions, which a description takes as its `params`)
	{
		first := clang.StartOffset(c)
		last := clang.EndOffset(c)
		file := clang.FileOf(clang.Clang_getCursorLocation(c))
		for _, st := range ctx.fnptrStores {
			if st.file == file && st.offset >= first && st.offset < last {
				fn.body = append(fn.body, emit(ikFnAssign, st.line, st.pointer, st.what, st.how, "", "", 0, "", 0))
			}
		}
	}
	ctx.trackLoopOwners(body)
	if clang.Clang_getCursorKind(c) == clang.CkConstructor {
		ctx.lowerMemberInits(c, &fn.body)
	}
	for _, child := range bodyStmts(body) {
		ctx.lowerStmt(child, &fn.body)
	}
	if len(ctx.asmKept) > 0 { // assembly has put such a pointer into more variables
		var all []*stmt
		keptChecks(&all)
		fn.body = append(slices.DeleteFunc(all, func(s *stmt) bool {
			return slices.ContainsFunc(keptFound, func(old *stmt) bool { return reflect.DeepEqual(s, old) })
		}), fn.body...)
	}
	if len(ctx.ownsOutParams) > 0 {
		var named []tNameKey
		for _, p := range params {
			named = append(named, tNameKey{p.name, p.key})
		}
		ctx.outParamsHandedOut(body, clang.StartLine(c), named, &fn.body)
	}
	// LANDING PARTS, lowered again now that the whole body has been: the code a longjmp returns
	// into runs after code that comes later in the source — `rows = malloc(…)` below the setjmp
	// is what its `free(rows)` releases, and a first lowering at the setjmp saw `rows` as
	// untracked. Scope is restored to what it was at the setjmp. A site nested in a landing
	// part adds its own record as that part is lowered again.
	ri := 0
	for ri < len(ctx.landingRecs) {
		rec := cloneLandingRec(ctx.landingRecs[ri])
		ri++
		for _, part_ := range rec.parts {
			var landBody []*stmt
			if len(part_.stmts) > 0 {
				first := clang.StartOffset(part_.stmts[0])
				last := clang.EndOffset(part_.stmts[len(part_.stmts)-1])
				keep := set[int]{}
				for _, o := range sortedKeys(ctx.longjmpEmitted) {
					if o < first || o >= last {
						incl(&keep, o)
					}
				}
				savedEmitted := maps.Clone(ctx.longjmpEmitted)
				savedLive := slices.Clone(ctx.liveLocals)
				ctx.longjmpEmitted = maps.Clone(keep)
				ctx.liveLocals = slices.Clone(rec.live)
				landBody = ctx.lowerBody(part_.stmts)
				for _, o := range sortedKeys(savedEmitted) {
					incl(&ctx.longjmpEmitted, o)
				}
				ctx.liveLocals = slices.Clone(savedLive)
			}
			if rec.site.kind == stIf {
				if rec.site.landingThen {
					rec.site.thenBody = slices.Clone(landBody)
				} else {
					rec.site.elseBody = slices.Clone(landBody)
				}
			} else if part_.dual {
				// entered on the first return too: keep that lowering, add this one for the landing
				rec.site.cases = append(rec.site.cases, slices.Clone(landBody))
				rec.site.caseValues = append(rec.site.caseValues, rec.site.caseValues[part_.caseIdx])
				rec.site.caseFirst = append(rec.site.caseFirst, false)
				rec.site.caseLanding = append(rec.site.caseLanding, true)
			} else {
				rec.site.cases[part_.caseIdx] = slices.Clone(landBody)
				rec.site.caseLanding[part_.caseIdx] = true
			}
		}
	}
	// a call that may longjmp in a position the lowering never reached is refused, not dropped
	var unlowered []tLineCallee
	unloweredSeen := set[int]{}
	ctx.unloweredLongjmps(body, &unlowered, &unloweredSeen)
	for i := len(unlowered) - 1; i >= 0; i-- {
		u := unlowered[i]
		var t11_ instrKind
		if slices.Contains(setjmpCallees, u.callee) {
			t11_ = ikSetjmp
		} else {
			t11_ = ikLongjmpUnmodeled
		}
		fn.body = slices.Insert(fn.body, 0, emit(t11_, u.line, u.callee, "", 0, "", "", 0, "", 0))
	}
	ctx.liveLocals = []tNameTypDispLine{}
	ctx.pendingLocal = []tNameTypDispLine{}
	var unplaced []*stmt
	ctx.unplacedLockUses(body, &unplaced)
	ctx.unplacedAssembly(body, &unplaced)
	ctx.labelUses(c, &unplaced)
	for i := len(unplaced) - 1; i >= 0; i-- {
		fn.body = slices.Insert(fn.body, 0, unplaced[i])
	}
	// declared goto-loops -> stLoop (fixpoint)
	fn.body = rewriteBackwardLoop(fn.body)
	// the shares of `@refcounted` types leave this view
	ctx.rcFinish(&fn)
	fn.calls = slices.Clone(ctx.callEdges)
	return fn
}
