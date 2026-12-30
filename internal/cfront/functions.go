package cfront

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

func fnVisitor(c clang.CXCursor, parent clang.CXCursor, client any) clang.CXChildVisitResult {
	// Pass 2: every function definition of the file.
	// descend into namespace / extern "C" / class
	if isFuncContainer(c) {
		return clang.CvrRecurse
	}
	if isMainFunc(c) && isBody(bodyOf(c)) {
		ctx := client.(*fnCtx)
		fn := lowerFunction(ctx, c)
		ctx.prog.funcs = append(ctx.prog.funcs, cloneFunc(fn))
	}
	return clang.CvrContinue
}

// For a function DEFINITION, record which of its pointer parameters its visible
// body frees (via `free` / a declared deallocator, directly by name). This is a
// *possibility* scan (not all-paths): even a conditional free counts, because it
// only feeds the advisory "this callee may free the arg — declare @frees". It
// never asserts; confirmation is the @frees annotation.
//
// The scan also records whether the body RETURNS something it released (`returnsFreed`),
// which is a fact about the result, not about any parameter — so a parameterless factory
// that frees the pointer it hands back is scanned too. (An early `params.len == 0` exit
// had skipped those entirely: `int *f(void) { int *q = new int; delete q; return q; }`
// handed out a dangling pointer that no caller was warned about.)
func (ctx *fnCtx) paramFreeScan(c clang.CXCursor) {
	body := bodyOf(c)
	if !isBody(body) {
		return
	}
	params := funcParams(c)
	idxByKey := map[string]int{}
	for i, p := range params {
		put(&idxByKey, p.key, i)
	}
	// local copy: a closure cannot capture `var ctx`
	deallocs := maps.Clone(ctx.deallocators)
	// releases DECLARED to hand back NULL
	nullRet := maps.Clone(ctx.freeReturnsNull)
	freed := set[int]{}
	// a closure cannot capture `var ctx`
	tu := ctx.tu
	binOp := func(n clang.CXCursor) string {

		var toks []clang.CXToken
		var cnt uint32
		tokenize(tu, clang.Clang_getCursorExtent(n), &toks, &cnt)
		defer disposeTokens(tu, toks, cnt)
		arr := toks
		for i := range int(cnt) {
			if clang.Clang_getTokenKind(arr[i]) == clang.TkPunctuation {
				t := clang.Clang_getTokenSpelling(tu, arr[i])
				if t == "=" {
					return t
				}
				if t == "==" || t == "!=" || t == "<=" || t == ">=" || t == "+=" || t == "-=" {
					return t
				}
			}
		}
		return ""
	}
	// every variable the body visibly frees OUTRIGHT
	var freedKeys set[string]
	// every variable the body returns
	var returnedKeys set[string]
	// `x = release(x)` — x is the release's RESULT after
	var assignBack set[string]
	var walk func(n clang.CXCursor)
	walk = func(n clang.CXCursor) {
		// `x = release(x)` hands x whatever the release returns (NULL, by the usual convention):
		// x is not a dangling pointer afterwards, so returning it is not handing one out. Recorded
		// separately from an outright `release(x)`.
		if clang.Clang_getCursorKind(n) == clang.CkBinaryOperator && binOp(n) == "=" {
			bk := collectChildren(n)
			if len(bk) == 2 && clang.Clang_getCursorKind(unwrap(bk[0])) == clang.CkDeclRefExpr {
				lhsKey := clang.ReferencedUsr(unwrap(bk[0]))
				rhs := unwrap(bk[1])
				if clang.Clang_getCursorKind(rhs) == clang.CkCallExpr && has(deallocs, clang.Spelling(rhs)) {
					for ai, end_ := 1, len(collectChildren(rhs)); ai < end_; ai++ {
						a := unwrap(collectChildren(rhs)[ai])
						if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && clang.ReferencedUsr(a) == lhsKey {
							incl(&assignBack, lhsKey)
						}
					}
				}
			}
		}
		if clang.Clang_getCursorKind(n) == clang.CkCallExpr && has(deallocs, clang.Spelling(n)) {
			kids := collectChildren(n)
			for ai, end_ := 1, len(kids); ai < end_; ai++ {
				a := unwrap(kids[ai])
				if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
					k := clang.ReferencedUsr(a)
					if has(idxByKey, k) {
						incl(&freed, idxByKey[k])
					}
					incl(&freedKeys, k)
				}
			}
		} else if clang.Clang_getCursorKind(n) == clang.CkCXXDeleteExpr {
			// `delete p` releases just as `free(p)` does, but it is an EXPRESSION, not a call — so a
			// scan that only looked for calls saw a C++ body that releases as a body that releases
			// nothing. Its callers then learned neither that it takes their pointer nor that what it
			// returns is dangling, and a second release at the caller was silent: the whole
			// new/delete half of a source-frees/sink-frees flow went unreported while the identical
			// malloc/free code was caught.
			for _, k := range collectChildren(n) {
				a := unwrap(k)
				if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
					key := clang.ReferencedUsr(a)
					if has(idxByKey, key) {
						incl(&freed, idxByKey[key])
					}
					incl(&freedKeys, key)
				}
			}
		} else if clang.Clang_getCursorKind(n) == clang.CkReturnStmt {
			kids := collectChildren(n)
			if len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
				incl(&returnedKeys, clang.ReferencedUsr(unwrap(kids[0])))
			} else if len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkCallExpr && has(nullRet, clang.Spelling(unwrap(kids[0]))) {
				// `return release(x);` where the release is DECLARED to hand back NULL: the error path
				// returns NULL, not the pointer it just released — the same reasoning as the
				// `x = release(x); return x;` assign-back one shape over, and licensed by the same
				// declaration rather than assumed. Without it a function with `return(Destroy(k));` on
				// its error paths and `return(k);` on its good ones looked like it hands out what it
				// freed, and every caller's use of the result became a use-after-free risk: 62 findings
				// in ImageMagick's morphology.c from one function.
				rc := collectChildren(unwrap(kids[0]))
				for ai, end_ := 1, len(rc); ai < end_; ai++ {
					a := unwrap(rc[ai])
					if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
						incl(&assignBack, clang.ReferencedUsr(a))
					}
				}
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ch)
		}
	}
	walk(body)
	if len(freed) > 0 {
		put(&ctx.bodyFreesParam, clang.Spelling(c), maps.Clone(freed))
	}
	// a function that visibly frees a variable it also returns hands out a dangling pointer:
	// its callers' results are maybe-freed handles (ikMaybeFreedResult)
	for _, k := range sortedKeys(freedKeys) {
		// ... so a value that is only ever released through the assign-back idiom is NOT a
		// dangling result: the release handed it its own return value (NULL) before it left.
		if has(returnedKeys, k) && !has(assignBack, k) {
			incl(&ctx.returnsFreed, clang.Spelling(c))
		}
	}
}

// Record every `base->fld` whose member has an UNSIGNED integer type, keyed by the same
// field-path key its writes / bounds use, so the INVARIANT establish check can tell that a
// size operand that is a field (e.g. `toknext`) is >= 0. A reference reveals the member's
// type, so any one use of the field across the TU is enough.
func (ctx *fnCtx) fieldUnsignedScan(c clang.CXCursor) {
	// collect locally: a closure cannot capture `var ctx`
	var found []string
	var walk func(n clang.CXCursor)
	walk = func(n clang.CXCursor) {

		if clang.Clang_getCursorKind(n) == clang.CkMemberRefExpr && clang.IsUnsignedInteger(n) {
			tmpTuple := fieldPath(n)
			fk := tmpTuple.key
			if len(fk) > 0 {
				found = append(found, fk)
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ch)
		}
	}
	walk(c)
	for _, fk := range found {
		incl(&ctx.fieldUnsigned, fk)
	}
}

func freeSummaryVisitor(c clang.CXCursor, parent clang.CXCursor, client any) clang.CXChildVisitResult {
	// Pass 1.5: scan each main-file function definition for params it frees, so an
	// uncontracted callsite can tell whether its callee *visibly* frees the arg; and collect
	// unsigned-field signedness for the invariant establish check.
	// descend into namespace / extern "C" / class
	if isFuncContainer(c) {
		return clang.CvrRecurse
	}
	if isMainFunc(c) {
		client.(*fnCtx).paramFreeScan(c)
		client.(*fnCtx).fieldUnsignedScan(c)
	}
	return clang.CvrContinue
}

func blankParallelPragmas(src string) tTextCount {
	// OpenMP / OpenACC directives are the one construct whose BODY libclang hides. With
	// `-fopenmp` in the compile args — which is how these projects actually build — the parser
	// attaches the loop to an `OMPParallelForDirective` cursor whose only children are the
	// captured variable references, so the statement walk never reaches the loop: every
	// allocation and release inside a `#pragma omp parallel for` body vanished from the IR and a
	// double free across iterations came back GREEN. The construct cannot be reached through the
	// cursor API at all, so the directive is removed BEFORE the parse: its text is replaced by
	// spaces, byte for byte, so every offset, line and column in the AST still points at the
	// untouched file on disk. The loop then lowers as an ordinary loop — the right reading for
	// ownership, since a release that conflicts across iterations conflicts whether those
	// iterations run in sequence or at once. (Races on shared state are the `@threadsafe` axis'
	// subject; the pragma declares no lock discipline for it to verify.) Blanking happens whether
	// or not `-fopenmp` reached us, so a file reads the same under either compile line.
	// A trailing comment on the directive line is left in place (it may carry an annotation), and
	// so is a comment delimiter, so a `#pragma` quoted inside a block comment cannot lose its
	// terminator.
	outp := src
	count := 0
	m := len(src)
	i := 0
	for i < m {
		// `# pragma omp …` — spaces are allowed both before the `#` and after it.
		j := i
		for j < m && slices.Contains([]byte{' ', '\t'}, src[j]) {
			j++
		}
		isDirective := false
		if j < m && src[j] == '#' {
			j++
			for j < m && slices.Contains([]byte{' ', '\t'}, src[j]) {
				j++
			}
			if continuesWith(src, "pragma", j) {
				j += 6
				for j < m && slices.Contains([]byte{' ', '\t'}, src[j]) {
					j++
				}
				for _, w := range []string{"omp", "acc"} {
					if continuesWith(src, w, j) && (j+len(w) >= m || !(func(c byte) bool {
						return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
					}(src[j+len(w)]))) {
						isDirective = true
					}
				}
			}
		}
		// the logical line: physical lines joined by a trailing backslash
		e := i
		lineStart := i
		for {
			le := lineStart
			for le < m && src[le] != '\n' {
				le++
			}
			t := le - 1
			for t >= lineStart && slices.Contains([]byte{' ', '\t', '\r'}, src[t]) {
				t--
			}
			if t >= lineStart && src[t] == '\\' && le < m {
				lineStart = le + 1
				continue
			}
			e = le
			break
		}
		if isDirective {
			count++
			// do not blank into a comment
			stop := e
			for _, mark := range []string{"//", "/*", "*/"} {
				at := findFrom(src, mark, i)
				if at >= 0 && at < stop {
					stop = at
				}
			}
			for p, end_ := i, stop; p < end_; p++ {
				if outp[p] != '\n' {
					setByte(&outp, p, ' ')
				}
			}
		}
		if e < m {
			i = e + 1
		} else {
			i = m
		}
	}
	return tTextCount{outp, count}
}

// Check each `@contracts_for` package's `requires:` against the compile line koichiro was
// given. A requirement the build CONTRADICTS means the contracts may not describe this build
// at all; one the compile line does not settle (the macro comes from a config header, say) is
// recorded as unverified — never as satisfied. `version:` is not checkable from source and is
// carried as declared.
func (ctx *fnCtx) checkContractPackages(args []string) {
	defined := map[string]string{}
	for _, a := range args {
		if !strings.HasPrefix(a, "-D") {
			continue
		}
		body := a[2:]
		eq := strings.IndexByte(body, '=')
		if eq > 0 {
			put(&defined, body[:eq], body[eq+1:])
		} else if len(body) > 0 {
			// `-DNAME` defines it as 1
			put(&defined, body, "1")
		}
	}
	for i := range len(ctx.prog.contractPackages) {
		for _, req := range ctx.prog.contractPackages[i].requires {
			if !has(defined, req.name) {
				ctx.prog.contractPackages[i].unverified = append(ctx.prog.contractPackages[i].unverified, req.name)
			} else if len(req.value) > 0 && defined[req.name] != req.value {
				ctx.prog.contractPackages[i].mismatched = append(ctx.prog.contractPackages[i].mismatched, req.name+": contracts assume "+req.value+", this build has "+defined[req.name])
			}
		}
	}
}

// Everything that has to be known before a function body of the subject file is lowered: what
// the annotations declare and what it applies to.
func (ctx *fnCtx) prepare(args []string, isCpp bool, collectEffects bool) {
	ctx.nothrowFuncs = set[string]{}
	ctx.longjmpFuncs = set[string]{}
	ctx.longjmpTargets = map[string]string{}
	ctx.ownsOut = map[string][]tIdxAccessor{}
	ctx.addrOf = map[string]tKeyDisp{}
	ctx.addrFirst = map[string]string{}
	ctx.addrVaries = set[string]{}
	ctx.pointeeAlias = map[string]string{}
	ctx.dynType = map[string]string{}
	ctx.newClass = map[string]string{}
	ctx.baseClasses = set[string]{}
	bv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if clang.Clang_getCursorKind(c) == clang.CkCXXBaseSpecifier {
			b := clang.Clang_getCursorDefinition(clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c))))
			if clang.Clang_Cursor_isNull(b) == 0 {
				incl(client.(*set[string]), clang.Usr(b))
			}
		}
		return clang.CvrRecurse
	}
	if isCpp {
		visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), bv, &ctx.baseClasses)
	}
	ctx.slotRes = map[string]string{}
	ctx.lambdaBodies = map[string][]*stmt{}
	ctx.lambdaMemOp = set[string]{}
	ctx.prog.resources = map[string]resource{}
	ctx.ownerRes = map[string]string{}
	ctx.tracked = map[string]bool{}
	ctx.fieldBaseVars = set[string]{}
	ctx.bufSizeSym = map[string]tSymKeySymDispOff{}
	ctx.copyLines = map[int]string{}
	ctx.namedContracts = []tFnKwParam{}
	ctx.drainLines = map[int]string{}
	ctx.linkFields = set[string]{}
	ctx.listTypes = map[string]string{}
	ctx.varKeys = map[string]string{}
	ctx.varTypes = map[string]string{}
	ctx.localVars = set[string]{}
	ctx.uninitLocals = set[string]{}
	ctx.initAddrTaken = map[string]string{}
	ctx.fieldUnsigned = set[string]{}
	ctx.localArrayVars = set[string]{}
	ctx.localAddrVars = set[string]{}
	ctx.arenaCreate = map[string]string{}
	ctx.arenaAlloc = set[string]{}
	ctx.prog.quarantined = set[int]{}
	ctx.prog.escapesLines = set[int]{}
	ctx.prog.reallocLines = set[int]{}
	// These must be initialised BEFORE the comment scan: `@allocator` registers its family
	// (and its release functions) while parsing, and a later init would wipe what it stored.
	ctx.customAllocRes = map[string]string{}
	ctx.customRealloc = set[string]{}
	ctx.freeReturnsNull = set[string]{}
	ctx.deallocators = setOf[string]("free")
	ctx.collectAnnotations()
	if len(clang.SubjectFile) > 0 {
		// an included file's functions are under the checks that file opts into
		pos := 0
		for i := range len(ctx.koichiroSites) {
			it := ctx.koichiroSites[i]
			if it.file == clang.SubjectFile {
				if pos != i {
					ctx.koichiroSites[pos] = ctx.koichiroSites[i]
				}
				pos++
			}
		}
		ctx.koichiroSites = ctx.koichiroSites[:pos]
		pos2 := 0
		for i := range len(ctx.spatialSites) {
			it := ctx.spatialSites[i]
			if it.file == clang.SubjectFile {
				if pos2 != i {
					ctx.spatialSites[pos2] = ctx.spatialSites[i]
				}
				pos2++
			}
		}
		ctx.spatialSites = ctx.spatialSites[:pos2]
		pos3 := 0
		for i := range len(ctx.concurrentSites) {
			it := ctx.concurrentSites[i]
			if it.file == clang.SubjectFile {
				if pos3 != i {
					ctx.concurrentSites[pos3] = ctx.concurrentSites[i]
				}
				pos3++
			}
		}
		ctx.concurrentSites = ctx.concurrentSites[:pos3]
		pos4 := 0
		for i := range len(ctx.initSites) {
			it := ctx.initSites[i]
			if it.file == clang.SubjectFile {
				if pos4 != i {
					ctx.initSites[pos4] = ctx.initSites[i]
				}
				pos4++
			}
		}
		ctx.initSites = ctx.initSites[:pos4]
		pos5 := 0
		for i := range len(ctx.typecheckSites) {
			it := ctx.typecheckSites[i]
			if it.file == clang.SubjectFile {
				if pos5 != i {
					ctx.typecheckSites[pos5] = ctx.typecheckSites[i]
				}
				pos5++
			}
		}
		ctx.typecheckSites = ctx.typecheckSites[:pos5]
		pos6 := 0
		for i := range len(ctx.refSites) {
			it := ctx.refSites[i]
			if it.file == clang.SubjectFile {
				if pos6 != i {
					ctx.refSites[pos6] = ctx.refSites[i]
				}
				pos6++
			}
		}
		ctx.refSites = ctx.refSites[:pos6]
	}
	if !collectEffects && len(ctx.prog.effectMarkers) > 0 {
		panic(&cFrontError{msg: "@verify requires a --safety project; it cannot be ignored in ordinary analysis"})
	}
	// do the shipped contracts describe THIS build?
	ctx.checkContractPackages(args)
	detectLockOrderConflicts(&ctx.declared)
	// recognise every declared `free:` deallocator (plus builtin free) as a release
	for _, k1_ := range sortedKeys(ctx.prog.resources) {
		r := ctx.prog.resources[k1_]
		if len(r.freeId) > 0 {
			incl(&ctx.deallocators, r.freeId)
		}
		for _, fid := range r.freeIds {
			incl(&ctx.deallocators, fid)
		}
		// …and every declared `link:` field, so a walk along it lowers as a walk (ikLinkRead)
		if len(r.linkId) > 0 {
			incl(&ctx.linkFields, r.linkId)
		}
	}
	for _, k2_ := range sortedKeys(ctx.listTypes) {
		f := ctx.listTypes[k2_]
		incl(&ctx.linkFields, f)
	}
	root := clang.Clang_getTranslationUnitCursor(ctx.tu)
	ctx.collectLabels()
	// pass 1: collect contracts
	visitChildren(root, contractVisitor, ctx)
	// bind ownership contracts (generic)
	ctx.resolveContracts()
	// `@contract F { … }` — by NAME
	ctx.resolveNamedContracts()
	// what other files declare
	ctx.bindSharedContracts()
	// what an asm label makes of a declaration
	ctx.settleLabels()
	// bind `@raii` owner classes
	ctx.resolveRaiiTypes()
	// raw members ctors allocate into
	ctx.scanCtorAllocs()
	// the rule of three, per @raii class
	ctx.scanRaiiCopySafety()
	// `x = x` must not read freed memory
	ctx.scanSelfAssignSafety()
	// ...and where either one is reached
	ctx.scanOwnerCopySites()
	// an @raii class with no destructor
	ctx.scanRaiiDestructors()
	// provably-constant statics / fns
	ctx.scanFoldableStatics()
	// bind `@koichiro` opt-in markers
	ctx.resolveKoichiroCoverage()
	// bind `@spatial` opt-in markers
	ctx.resolveSpatialCoverage()
	// bind `@threadsafe` opt-in markers
	ctx.resolveThreadsafeCoverage()
	// bind `@initcheck` opt-in markers
	ctx.resolveInitCoverage()
	// bind `@typecheck` opt-in markers
	ctx.resolveTypecheckCoverage()
	// bind `@variant(member: tag==v)`
	ctx.resolveVariants()
	// bind `@counted_by` (ptr,len) pairs
	ctx.resolveCountedBy()
	ctx.resolveUnique()
	// bind `@refcheck`, `@invalidates`, `@preserves`
	ctx.resolveRefs()
	// bind `@invariant` protected fields
	ctx.resolveInvariants()
	// bind `@guarded_by(field: lock)`
	ctx.resolveGuardedBy()
	// bind `@set_once`, `@unshared`
	ctx.resolveLockScope()
	// bind single-arg `@guarded_by(lock)`
	ctx.resolveGuardedMembers()
	// bind `@lock_class(X)` lock identity
	ctx.resolveLockClasses()
	// v3 stage 2: verified pointer-alias class
	ctx.resolveLockAliases()
	// v3 stage 4: `@calls` fnptr target sets
	ctx.resolveFnptrTargets()
	// ... and every store into them
	ctx.checkFnptrStores()
	// bind `@acquires` / `@releases`
	ctx.resolveLockContracts()
	// bind `@requires_lock` preconditions
	ctx.resolveRequiresLock()
	// which threads use a `@confined` variable
	ctx.checkConfinedVars()
	// what `@lock_start` .. `@lock_end` cover
	ctx.collectSectionData()
	// declared @lock_order pairs
	for _, lo := range ctx.lockOrders {
		ctx.prog.lockOrder = append(ctx.prog.lockOrder, tBeforeAfter{lo.a, lo.b})
	}
	ctx.bodyFreesParam = map[string]set[int]{}
	ctx.returnsFreed = set[string]{}
	// pass 1.5: visible-free summary
	visitChildren(root, freeSummaryVisitor, ctx)
}

// The verdict of a function rests on the functions it hands resources to. Those the file
// defines are checked with it; the others whose definition is in view are lowered here:
// * the instances of its templates, with the types they are called with. A template's own
// body leaves open which functions it calls;
// * the functions of an included file that is itself under `@koichiro`, checked under that
// file's annotations and lines. Where it is not, its functions stay unchecked, and the
// coverage says so.
func (ctx *fnCtx) lowerReached(args []string, isCpp bool, collectEffects bool) {
	done := set[string]{}
	for _, fn := range ctx.prog.funcs {
		incl(&done, fn.symbol)
	}
	var order []string
	headers := map[string]*fnCtx{}
	queue := slices.Clone(ctx.wanted)
	i := 0
	for i < len(queue) {
		def := clang.Clang_getCursorDefinition(queue[i])
		i++
		if clang.Clang_Cursor_isNull(def) != 0 || !isBody(bodyOf(def)) {
			continue
		}
		if containsOrIncl(&done, clang.Usr(def)) {
			continue
		}
		loc := clang.Clang_getCursorLocation(def)
		if clang.Clang_Location_isInSystemHeader(loc) != 0 {
			continue
		}
		if clang.InMainFile(loc) {
			clang.SubjectFile = ""
			ctx.wanted = []clang.CXCursor{}
			fn := lowerFunction(ctx, def)
			ctx.prog.reached = append(ctx.prog.reached, cloneFunc(fn))
			queue = append(queue, ctx.wanted...)
			continue
		}
		file := clang.FileOf(loc)
		found := false
		for _, it := range ctx.koichiroSites {
			if it.file == file {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		clang.SubjectFile = file
		if !has(headers, file) {
			h := new(fnCtx)
			h.tu = ctx.tu
			h.path, h.args = ctx.path, ctx.args
			h.shared = cloneSharedContracts(ctx.shared)
			h.exceptionsOn = ctx.exceptionsOn
			h.isCpp = isCpp
			h.prepare(args, isCpp, collectEffects)
			h.prog.funcs = []func_{}
			put(&headers, file, h)
			order = append(order, file)
		}
		h := headers[file]
		h.wanted = []clang.CXCursor{}
		fn := lowerFunction(h, def)
		h.prog.funcs = append(h.prog.funcs, cloneFunc(fn))
		queue = append(queue, h.wanted...)
	}
	clang.SubjectFile = ""
	clang.PackParams = []clang.CXCursor{}
	for _, file := range order {
		ctx.prog.headers = append(ctx.prog.headers, cloneProgram(headers[file].prog))
	}
}

// parseCFile reads and lowers a file. Into names, where it is given, goes what the file declares.
func parseCFile(path string, extraArgs []string, collectEffects bool, shared sharedContracts, names *Interface) program {
	idx := clang.Clang_createIndex(0, 0)
	if idx == nil {
		panic(&cFrontError{msg: "clang_createIndex failed"})
	}
	lower := strings.ToLower(path)
	isCpp := strings.HasSuffix(lower, ".cpp") || strings.HasSuffix(lower, ".cc") || strings.HasSuffix(lower, ".cxx") || strings.HasSuffix(lower, ".hpp") || strings.HasSuffix(lower, ".hh")
	var t1_ []string
	if isCpp {
		t1_ = []string{"-x", "c++", "-std=c++17"}
	} else {
		t1_ = []string{"-std=c11"}
	}
	args := slices.Concat(t1_, extraArgs)
	// Where the target is Windows, clang leaves the body of a template unparsed until it is used,
	// and a body that is not in the tree cannot be checked. Last, so that no build option undoes it.
	if isCpp {
		args = append(args, "-fno-delayed-template-parsing")
	}
	// what the project compiles with
	compileLine := slices.Clone(args)
	// clang's builtin headers, when the compile line does not say where they are: where they
	// are is a matter of this libclang's installation, not of the project
	namesResources := false
	for _, a := range args {
		if a == "-resource-dir" || strings.HasPrefix(a, "-resource-dir=") || a == "-nobuiltininc" || a == "-nostdinc" {
			namesResources = true
		}
	}
	if !namesResources {
		resources := clang.ClangResourceDir()
		if len(resources) > 0 {
			args = append(args, []string{"-resource-dir", resources}...)
		}
	}
	clang.WorkingDirectory = ""
	for i, a := range args {
		if strings.HasPrefix(a, "-working-directory=") {
			clang.WorkingDirectory = a[19:]
		} else if a == "-working-directory" && i+1 < len(args) {
			clang.WorkingDirectory = args[i+1]
		}
	}
	if len(clang.WorkingDirectory) > 0 {
		clang.WorkingDirectory = absolutePath(clang.WorkingDirectory)
	}
	cargs := args
	// A parallel directive hides the loop it wraps from the cursor API (blankParallelPragmas):
	// hand clang an in-memory copy with the directive spaced out, same length, same lines.
	srcText := ""
	originalText := ""
	var unsaved clang.CXUnsavedFile
	nUnsaved := uint32(0)
	if !tried(func() {
		originalText = readFile(path)
		tmpTuple := blankParallelPragmas(originalText)
		text := tmpTuple.text
		nPragma := tmpTuple.count
		if nPragma > 0 {
			srcText = text
			unsaved = clang.CXUnsavedFile{Filename: path, Contents: srcText}
			nUnsaved = 1
		}
	}) {
		// unreadable here is unreadable for clang too: let the parse report it
	}
	var t2_ *clang.CXUnsavedFile
	if nUnsaved > 0 {
		t2_ = &unsaved
	} else {
		t2_ = nil
	}
	tu := parseTranslationUnit(idx, path, cargs, int32(len(args)), t2_, nUnsaved, 0)
	if tu == nil {
		clang.Clang_disposeIndex(idx)
		panic(&cFrontError{msg: "failed to parse " + path})
	}
	defer func() {
		clang.Clang_disposeTranslationUnit(tu)
		clang.Clang_disposeIndex(idx)
	}()
	// A non-nil TU can still be a PARTIAL parse: libclang recovers from a missing include or a
	// type error and hands back an AST in which the affected functions simply never lower, so
	// the file then looks clean (nothing to check) and the gate passes it — a false pass. Read
	// the diagnostics and REFUSE: an error-severity diagnostic is a parse failure (PARSE_ERROR,
	// exit 2), never "ok". Sound by refusal: an AST we cannot trust is not analysed silently.
	nErr := 0
	firstErr := ""
	for i := range int(clang.Clang_getNumDiagnostics(tu)) {
		d := clang.Clang_getDiagnostic(tu, uint32(i))
		var t3_ int
		if collectEffects {
			t3_ = 2
		} else {
			t3_ = 3
		}
		if clang.Clang_getDiagnosticSeverity(d) >= int32(t3_) {
			// Mandatory effect mode also refuses compiler warnings, including ignored
			// attributes/options whose hidden effects cannot safely be assumed absent.
			nErr++
			if len(firstErr) == 0 {
				firstErr = clang.Clang_getDiagnosticSpelling(d)
			}
		}
		clang.Clang_disposeDiagnostic(d)
	}
	if nErr > 0 {
		panic(&cFrontError{msg: "parse of " + path + " produced " + strconv.Itoa(nErr) + " error diagnostic(s), so the AST is partial and cannot be treated as analysed; first: " + firstErr})
	}
	ctx := fnCtx{tu: tu, shared: cloneSharedContracts(shared), path: path, args: args}
	// C++ with exceptions on: a call without a nothrow guarantee is an unwinding exit
	// (ikMayThrow). C has none; `-fno-exceptions` in the compile args turns them off.
	ctx.exceptionsOn = isCpp && !slices.Contains(args, "-fno-exceptions")
	ctx.isCpp = isCpp
	clang.KeyAlias = map[string]string{}
	clang.SubjectFile = ""
	clang.PackParams = []clang.CXCursor{}
	ctx.prepare(args, isCpp, collectEffects)
	root := clang.Clang_getTranslationUnitCursor(tu)
	// pass 2: lower bodies
	visitChildren(root, fnVisitor, &ctx)
	ctx.fileScopeAssembly()
	ctx.lowerReached(args, isCpp, collectEffects)
	// what a longjmp would skip
	if isCpp {
		var t4_ string
		if nUnsaved > 0 {
			t4_ = srcText
		} else {
			t4_ = originalText
		}
		ctx.keepNontrivialLocals(idx, path, args, t4_)
	}
	if names != nil {
		*names = *collectInterface(tu)
	}
	if collectEffects {
		effectsCpp := isCpp
		for _, arg := range args {
			if strings.Contains(arg, "c++") {
				effectsCpp = true
			}
		}
		clear(clang.LinkNames)
		clear(clang.LinkUsrs)
		ctx.prog.effects = collectEffectFacts(tu, effectsCpp, compileLine, nUnsaved > 0, hiddenByAssembly{ctx.outside, ctx.labels}, ctx.prog.effectMarkers, tPathText{path, originalText})
	}
	return cloneProgram(ctx.prog)
}
