package cfront

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// The file-scope variables by name, and the `@set_once` / `@unshared` declarations.
func (ctx *fnCtx) resolveLockScope() {
	ctx.globalVars = map[string]string{}
	ctx.lockRecords = map[string]string{}
	ctx.lockSeen = set[string]{}
	ctx.asmSeen = set[string]{}
	ctx.lambdaOwn = set[string]{}
	var fields []tFileLineUsr
	var globals func(ctx *fnCtx, at clang.CXCursor)
	globals = func(ctx *fnCtx, at clang.CXCursor) {

		for _, ch := range collectChildren(at) {
			k := clang.Clang_getCursorKind(ch)
			if k == clang.CkVarDecl {
				put(&ctx.globalVars, clang.Spelling(ch), clang.Usr(ch))
			} else if int(k) == clang.CkNamespace || int(k) == clang.CkLinkageSpec || int(k) == clang.CkUnexposedDecl {
				globals(ctx, ch)
			}
		}
	}
	globals(ctx, clang.Clang_getTranslationUnitCursor(ctx.tu))
	ctx.unshared = map[string][]string{}
	var bodies []tFileFirstLast
	var collectBodies func(at clang.CXCursor)
	collectBodies = func(at clang.CXCursor) {

		for _, ch := range collectChildren(at) {
			if isFuncContainer(ch) {
				collectBodies(ch)
			} else {
				b := bodyOf(ch)
				if isBody(b) {
					bodies = append(bodies, tFileFirstLast{clang.FileOf(clang.Clang_getCursorLocation(ch)), clang.StartLine(b), clang.EndLine(b)})
				}
			}
		}
	}
	collectBodies(clang.Clang_getTranslationUnitCursor(ctx.tu))
	ctx.pairSections(bodies)
	for _, site := range ctx.unsharedSites {
		{
			found := false
			for _, it := range bodies {
				if it.file == site.file && site.line > it.first && site.line < it.last {
					found = true
					break
				}
			}
			if found {
				panic(&cFrontError{msg: site.file + ":" + strconv.Itoa(site.line) + ": @unshared is written on a function. Whether an object is shared at a statement is " + "followed, not declared"})
			}
		}
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		for _, n := range strings.Split(site.names, ",") {
			v1_ := ctx.unshared[fn]
			v1_ = append(v1_, strip(n))
			put(&ctx.unshared, fn, v1_)
		}
	}
	ctx.setOnceMember = set[string]{}
	ctx.confined = set[string]{}
	if len(ctx.setOnceSites) == 0 && len(ctx.confinedSites) == 0 {
		return
	}
	fv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if slices.Contains([]int{clang.CkFieldDecl, clang.CkVarDecl}, int(clang.Clang_getCursorKind(c))) {
			*client.(*[]tFileLineUsr) = append(*client.(*[]tFileLineUsr), tFileLineUsr{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Usr(c)})
		}
		return clang.CvrRecurse
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), fv, &fields)
	for _, site := range ctx.setOnceSites {
		bestLine := maxInt
		bestUsr := ""
		for _, f := range fields {
			if ctx.isBelow(f.file, f.line, site.file, site.line) && f.line < bestLine && len(f.usr) > 0 {
				bestLine = f.line
				bestUsr = f.usr
			}
		}
		if len(bestUsr) > 0 {
			incl(&ctx.setOnceMember, bestUsr)
		}
	}
	if len(ctx.confinedSites) == 0 {
		return
	}
	var decls []tFileLineUsr
	dv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if slices.Contains([]int{clang.CkStructDecl, clang.CkUnionDecl, clang.CkClassDecl, clang.CkClassTemplate, clang.CkVarDecl}, int(clang.Clang_getCursorKind(c))) {
			*client.(*[]tFileLineUsr) = append(*client.(*[]tFileLineUsr), tFileLineUsr{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Usr(c)})
		}
		return clang.CvrRecurse
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), dv, &decls)
	for _, site := range ctx.confinedSites {
		bestLine := maxInt
		bestUsr := ""
		for _, d := range decls {
			if ctx.isBelow(d.file, d.line, site.file, site.line) && d.line < bestLine && len(d.usr) > 0 {
				bestLine = d.line
				bestUsr = d.usr
			}
		}
		if len(bestUsr) > 0 {
			incl(&ctx.confined, bestUsr)
		}
	}
}

// Bind each single-arg `@guarded_by(lock)` (on a struct member) to that member's declaration
// USR, via the nearest field at/below the annotation. At an access `base->member`,
// scanGuardedAccess looks the member's decl USR up here and requires `base->lock` (the sibling)
// held — the per-instance, type-bound version of `@guarded_by(field: lock)`. Outside a
// `@threadsafe` scope it cannot gate, so it falls back to the GUARDED_BY advisory (prior behaviour).
func (ctx *fnCtx) resolveGuardedMembers() {
	ctx.guardedMember = map[string]string{}
	if len(ctx.guardedMemberSites) == 0 {
		return
	}
	if !(ctx.prog.concurrentAll || len(ctx.prog.concurrentFuncs) > 0) {
		for _, site := range ctx.guardedMemberSites {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: site.line, code: "GUARDED_BY", msg: "advisory: the annotated data must be accessed only while holding '" + site.lockName + "'. Reviewer: verify no read/write of it happens without that lock held. " + "(Mark the enclosing code `@threadsafe` to have koichiro verify this.)"})
		}
		return
	}
	// Collect every field declaration in the TU (records can nest, so recurse).
	var fields []tFileLineUsr
	fv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		if slices.Contains([]int{clang.CkFieldDecl, clang.CkVarDecl}, int(clang.Clang_getCursorKind(c))) {
			*client.(*[]tFileLineUsr) = append(*client.(*[]tFileLineUsr), tFileLineUsr{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Usr(c)})
		}
		return clang.CvrRecurse
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), fv, &fields)
	for _, site := range ctx.guardedMemberSites {
		bestLine := maxInt
		bestUsr := ""
		// the nearest field at/below the annotation
		for _, f := range fields {
			if ctx.isBelow(f.file, f.line, site.file, site.line) && f.line < bestLine && len(f.usr) > 0 {
				bestLine = f.line
				bestUsr = f.usr
			}
		}
		if len(bestUsr) > 0 {
			put(&ctx.guardedMember, bestUsr, site.lockName)
		}
	}
}

// Bind each `@lock_class(X)` to the nearest lock DECLARATION at/below it, mapping that decl's USR
// to the class name (CHECKED: the mapping is derived from the decl, not trusted). Two decl kinds:
// a file-scope GLOBAL var -> `varClass` (keyed BY class, so the global's acquires/contracts use X
// directly; cross-file identity by class name); a struct FIELD -> `fieldClass` (the lock keys by
// INSTANCE and merely CARRIES X, so two instances of one class are the same-class pair stage 3
// requires a canonical order for). The class names also seed `lockClasses` so a contract operand
// naming a class (`@acquires(X)`) keys by it rather than being treated as a variable.
func (ctx *fnCtx) resolveLockClasses() {
	ctx.varClass = map[string]string{}
	ctx.fieldClass = map[string]string{}
	ctx.lockClasses = set[string]{}
	if len(ctx.lockClassSites) == 0 {
		return
	}
	for _, site := range ctx.lockClassSites {
		incl(&ctx.lockClasses, site.name)
	}
	var decls []tFileLineUsrIsField
	dv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if k == clang.CkVarDecl || k == clang.CkFieldDecl {
			*client.(*[]tFileLineUsrIsField) = append(*client.(*[]tFileLineUsrIsField), tFileLineUsrIsField{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Usr(c), k == clang.CkFieldDecl})
		}
		return clang.CvrRecurse
	}
	// recurse: fields nest inside records
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), dv, &decls)
	for _, site := range ctx.lockClassSites {
		bestLine := maxInt
		best := tUsrIsField{"", false}
		// the nearest decl (var OR field) at/below it
		for _, d := range decls {
			if ctx.isBelow(d.file, d.line, site.file, site.line) && d.line < bestLine && len(d.usr) > 0 {
				bestLine = d.line
				best = tUsrIsField{d.usr, d.isField}
			}
		}
		if len(best.usr) > 0 {
			if best.isField {
				put(&ctx.fieldClass, best.usr, site.name)
			} else {
				put(&ctx.varClass, best.usr, site.name)
			}
		}
	}
}

func (ctx *fnCtx) classOfAddrOf(e clang.CXCursor) string {
	// If `e` is `&<global>` where the global carries an `@lock_class`, the class name; else "".
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) == clang.CkUnaryOperator && ctx.firstTokenSpelling(u) == "&" {
		kids := collectChildren(u)
		if len(kids) >= 1 {
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr {
				ru := clang.ReferencedUsr(o)
				if has(ctx.varClass, ru) {
					return ctx.varClass[ru]
				}
			}
		}
	}
	return ""
}

// The TU walk for resolveLockAliases (split out so the recursive closure captures a non-var Ctx).
func (ctx *fnCtx) collectLockAliases() (result map[string]string) {
	// candidate local USR -> class of its &classed writes
	cls := map[string]string{}
	// locals disqualified from class membership
	poison := set[string]{}
	note := func(usr string, c string) {

		if len(usr) == 0 || has(poison, usr) {
			return
		}
		// a write to a non-classed value
		if len(c) == 0 {
			incl(&poison, usr)
			delete(cls, usr)
		} else if has(cls, usr) && cls[usr] != c {
			// two different classes
			incl(&poison, usr)
			delete(cls, usr)
		} else {
			put(&cls, usr, c)
		}
	}
	var walk func(n clang.CXCursor)
	walk = func(n clang.CXCursor) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkVarDecl {
			// an initializer is the last child, IF it is an expr
			kids := collectChildren(n)
			if len(kids) >= 1 && clang.Clang_getCursorKind(kids[len(kids)-1]) >= clang.CkUnexposedExpr {
				note(clang.Usr(n), ctx.classOfAddrOf(kids[len(kids)-1]))
			}
		} else if k == clang.CkBinaryOperator && ctx.binOperator(n) == "=" {
			kids := collectChildren(n)
			if len(kids) == 2 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
				note(clang.ReferencedUsr(unwrap(kids[0])), ctx.classOfAddrOf(kids[1]))
			}
		} else if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(n) == "&" {
			// `&p` of a tracked local: the address escapes -> poison
			kids := collectChildren(n)
			if len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
				ru := clang.ReferencedUsr(unwrap(kids[0]))
				if !has(ctx.varClass, ru) {
					// (don't poison the classed global itself)
					incl(&poison, ru)
					delete(cls, ru)
				}
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ch)
		}
	}
	walk(clang.Clang_getTranslationUnitCursor(ctx.tu))
	for _, usr := range sortedKeys(cls) {
		c := cls[usr]
		if !has(poison, usr) {
			put(&result, usr, c)
		}
	}
	return result
}

// STAGE 2 (v3): a local pointer that is a VERIFIED alias of a classed lock JOINS that lock's
// class, so an acquire/release through the pointer (`pthread_mutex_lock(p)` where `p = &a`) keys
// by the class — cross-function order / double-lock now work THROUGH pointers, not just direct
// globals. The alias is CHECKED, not trusted: a pointer joins a class only if EVERY write to it
// is `&<classed-lock>` of the SAME class and its address is never taken (`&p`) — an unambiguous,
// single-class definition (the design's "p is class X because p = &g_lock", made falsifiable).
// Any other write (a different class, a non-classed value, an escaping `&p`) POISONS the pointer:
// it keeps the existing USR keying — sound for the BALANCE checks (a leaked/double-unlocked `p`
// is still caught by its own USR), and the cross-name identity it cannot pin stays exactly the
// documented pointer-aliasing residual, no WORSE than before. So stage 2 strictly ADDS hazard
// detection (verified aliases) and introduces no new false GREEN. Reuses no inference — only the
// declared `@lock_class` identity. Function-local USRs don't collide, so one TU-wide pass suffices.
func (ctx *fnCtx) resolveLockAliases() {
	ctx.lockAliasClass = map[string]string{}
	if len(ctx.varClass) == 0 {
		return
	}
	ctx.lockAliasClass = ctx.collectLockAliases()
}

// STAGE 4 (v3): bind each `@calls(f, g, ...)` to the nearest function-pointer DECLARATION at/below
// it (a var, param, or struct field), mapping that decl's USR to the declared target-name set. An
// indirect call resolves through it; assignments and calls are then CHECKED against the set
// (declare-don't-infer: the implementer names the callable targets, koichiro verifies conformance).
func (ctx *fnCtx) resolveFnptrTargets() {
	ctx.fnptrTargets = map[string]set[string]{}
	if len(ctx.fnCallsSites) == 0 {
		return
	}
	var decls []tFileLineUsrName
	dv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if k == clang.CkVarDecl || k == clang.CkParmDecl || k == clang.CkFieldDecl {
			*client.(*[]tFileLineUsrName) = append(*client.(*[]tFileLineUsrName), tFileLineUsrName{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Usr(c), clang.Spelling(c)})
		}
		return clang.CvrRecurse
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), dv, &decls)
	for _, site := range ctx.fnCallsSites {
		bestLine := maxInt
		bestUsr := ""
		// the nearest fnptr decl at/below the annotation
		for _, d := range decls {
			if ctx.isBelow(d.file, d.line, site.file, site.line) && d.line < bestLine && len(d.usr) > 0 {
				bestLine = d.line
				bestUsr = d.usr
				put(&ctx.fnptrNames, d.usr, d.name)
			}
		}
		if len(bestUsr) > 0 {
			targets := set[string]{}
			// `@calls(f, g)` — a comma-separated name list
			for _, t := range strings.Split(site.spec, ",") {
				n := strip(t)
				if len(n) > 0 {
					incl(&targets, n)
				}
			}
			if len(targets) > 0 {
				put(&ctx.fnptrTargets, bestUsr, maps.Clone(targets))
			}
		}
	}
}

// Every store into a function pointer with a declared `@calls` set, wherever it is written:
// an assignment, the initialiser of the declaration, a member of an initialiser list or of a
// constructor's, an argument passed for such a parameter, and taking its address. Each value
// stored is a function of the set, null, or another pointer whose own kept set lies within it.
// Anything else breaks the set (a function outside it), or leaves it unproven (a value whose
// targets are not known). The ownership and the lock checks both rely on the set, so both
// report what breaks it, and a call through a broken set relies on nothing.
func (ctx *fnCtx) checkFnptrStores() {
	ctx.fnptrBroken = map[string]tLineWhat{}
	ctx.fnptrStores = []tFileOffsetLineHow{}
	if len(ctx.fnptrTargets) == 0 {
		return
	}
	var stores []tFileOffsetLineTarget
	refUsr := func(c clang.CXCursor) string {

		u := unwrap(c)
		switch clang.Clang_getCursorKind(u) {
		case clang.CkDeclRefExpr, clang.CkMemberRefExpr, clang.CkMemberRef:
			return clang.ReferencedUsr(u)
		default:
			return ""
		}
	}
	isExpr := func(c clang.CXCursor) bool {

		k := int(clang.Clang_getCursorKind(c))
		return k >= 100 && k < 200
	}
	fieldsOf := func(t clang.CXType) (result []string) {

		d := clang.Clang_getCursorDefinition(clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(t)))
		if clang.Clang_Cursor_isNull(d) != 0 {
			return result
		}
		for _, f := range collectChildren(d) {
			if clang.Clang_getCursorKind(f) == clang.CkFieldDecl {
				result = append(result, clang.Usr(f))
			}
		}
		return result
	}
	type walkState struct {
		ctx    *fnCtx
		stores *[]tFileOffsetLineTarget
	}
	visit := func(c clang.CXCursor, parent clang.CXCursor, client any) clang.CXChildVisitResult {

		w := client.(*walkState)
		ctx := w.ctx
		if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(c)) != 0 {
			return clang.CvrContinue
		}
		kids := collectChildren(c)
		switch clang.Clang_getCursorKind(c) {
		case clang.CkBinaryOperator:
			if len(kids) == 2 && ctx.binOperator(c) == "=" {
				if has(ctx.fnptrTargets, refUsr(kids[0])) {
					*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), refUsr(kids[0]), kids[1], false})
				}
			}
		case clang.CkVarDecl, clang.CkFieldDecl:
			if len(kids) > 0 && isExpr(kids[len(kids)-1]) && clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) != clang.CkInitListExpr {
				if has(ctx.fnptrTargets, clang.Usr(c)) {
					*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), clang.Usr(c), kids[len(kids)-1], false})
				}
			}
		case clang.CkUnaryOperator:
			if len(kids) == 1 && ctx.firstTokenSpelling(c) == "&" {
				if has(ctx.fnptrTargets, refUsr(kids[0])) {
					*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), refUsr(kids[0]), kids[0], true})
				}
			}
		case clang.CkCallExpr:
			callee := clang.Clang_getCursorReferenced(c)
			def := clang.Clang_getCursorDefinition(callee)
			var decl clang.CXCursor
			if clang.Clang_Cursor_isNull(def) == 0 {
				decl = def
			} else {
				decl = callee
			}
			n := clang.Clang_Cursor_getNumArguments(c)
			if n > 0 && clang.Clang_Cursor_isNull(decl) == 0 {
				for i, end_ := int32(0), n; i < end_; i++ {
					p := clang.Clang_Cursor_getArgument(decl, uint32(i))
					if clang.Clang_Cursor_isNull(p) == 0 {
						if has(ctx.fnptrTargets, clang.Usr(p)) {
							*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), clang.Usr(p), clang.Clang_Cursor_getArgument(c, uint32(i)), false})
						}
					}
				}
			}
		case clang.CkInitListExpr:
			// positional members follow the record's fields; `.f = v` names one and goes on after it
			fields := fieldsOf(clang.Clang_getCursorType(c))
			at := 0
			for _, k := range kids {
				parts := collectChildren(k)
				if len(parts) == 2 && clang.Clang_getCursorKind(parts[0]) == clang.CkMemberRef {
					f := refUsr(parts[0])
					if has(ctx.fnptrTargets, f) {
						*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), f, parts[1], false})
					}
					at = slices.Index(fields, f) + 1
					if at == 0 {
						at = len(fields)
					}
				} else {
					if at < len(fields) {
						if has(ctx.fnptrTargets, fields[at]) {
							*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), fields[at], k, false})
						}
					}
					at++
				}
			}
		default:
		}
		// a constructor's member initialisers: `cb(f)` is the member, then its value
		for i := range len(kids) - 1 {
			if clang.Clang_getCursorKind(kids[i]) == clang.CkMemberRef && clang.Clang_getCursorKind(c) != clang.CkInitListExpr && isExpr(kids[i+1]) && !(int(clang.Clang_getCursorKind(c)) >= 100 && int(clang.Clang_getCursorKind(c)) <= 199) {
				if has(ctx.fnptrTargets, refUsr(kids[i])) {
					*w.stores = append(*w.stores, tFileOffsetLineTarget{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartOffset(c), clang.StartLine(c), refUsr(kids[i]), kids[i+1], false})
				}
			}
		}
		return clang.CvrRecurse
	}
	walk := walkState{ctx: ctx, stores: &stores}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), visit, &walk)
	// A pointer copied from another relies on that one's set: settle them together.
	outcome := make([]tHowWhat, len(stores))
	changed := true
	for changed {
		changed = false
		for i, st := range stores {
			set_ := maps.Clone(ctx.fnptrTargets[st.target])
			res := tHowWhat{-1, ""}
			if st.address {
				res = tHowWhat{1, "its address, through which anything may be stored"}
			} else {
				v := unwrap(st.value)
				text := strings.Join(ctx.cursorTokens(v), "")
				var judge func(ctx *fnCtx, v clang.CXCursor, text string) tHowWhat
				judge = func(ctx *fnCtx, v clang.CXCursor, text string) tHowWhat {

					f := ctx.assignedFnName(v)
					if len(f) > 0 {
						if has(set_, f) {
							return tHowWhat{-1, ""}
						} else {
							return tHowWhat{0, f}
						}
					}
					z := constIntValue(v)
					if z.known && z.value == 0 || (text == "NULL" || text == "nullptr" || text == "0" || text == "((void*)0)") {
						return tHowWhat{-1, ""}
					}
					k := clang.Clang_getCursorKind(v)
					if k == clang.CkConditionalOperator {
						parts := collectChildren(v)
						if len(parts) == 3 {
							a := judge(ctx, unwrap(parts[1]), strings.Join(ctx.cursorTokens(parts[1]), ""))
							if a.how >= 0 {
								return a
							}
							return judge(ctx, unwrap(parts[2]), strings.Join(ctx.cursorTokens(parts[2]), ""))
						}
					}
					source := refUsr(v)
					if len(source) > 0 && has(ctx.fnptrTargets, source) && !has(ctx.fnptrBroken, source) {
						for _, t := range sortedKeys(ctx.fnptrTargets[source]) {
							if !has(set_, t) {
								return tHowWhat{0, t}
							}
						}
						return tHowWhat{-1, ""}
					}
					return tHowWhat{1, "'" + text + "', whose target koichiro cannot tell"}
				}
				res = judge(ctx, v, text)
			}
			outcome[i] = res
			if res.how >= 0 && !has(ctx.fnptrBroken, st.target) {
				var t2_ string
				if res.how == 0 {
					t2_ = "'" + res.what + "'"
				} else {
					t2_ = res.what
				}
				put(&ctx.fnptrBroken, st.target, tLineWhat{st.line, t2_})
				changed = true
			}
		}
	}
	for i, st := range stores {
		if outcome[i].how >= 0 {
			ctx.fnptrStores = append(ctx.fnptrStores, tFileOffsetLineHow{st.file, st.offset, st.line, outcome[i].how, get(ctx.fnptrNames, st.target, "the pointer"), outcome[i].what})
		}
	}
}

// Bind each `@acquires(lock)` / `@releases(lock)` to the function below it. Inside a
// `@threadsafe` scope it is a VERIFIED lock-balance contract — the raw operand is stored
// for key resolution in fnVisitor (cross-file, like @guarded_by). OUTSIDE one it stays an
// advisory (the engine doesn't run the lock-balance pass there), preserving the old behaviour
// for sparse-style contracts on bare prototypes.
func (ctx *fnCtx) resolveLockContracts() {
	ctx.acquiresExprs = map[string][]string{}
	ctx.releasesExprs = map[string][]string{}
	covered := func(ctx *fnCtx, fn string) bool {

		return len(fn) > 0 && (ctx.prog.concurrentAll || has(ctx.prog.concurrentFuncs, fn))
	}
	for _, site := range ctx.acquireSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if covered(ctx, fn) {
			v1_ := ctx.acquiresExprs[fn]
			v1_ = append(v1_, site.expr)
			put(&ctx.acquiresExprs, fn, v1_)
		} else {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: site.line, code: "ACQUIRES", msg: "advisory: this acquires '" + site.expr + "'. Reviewer: verify it is released on " + "every path (including early returns / errors) and not re-acquired while held. " + "(Mark the function `@threadsafe` to have koichiro verify this.)"})
		}
	}
	for _, site := range ctx.releaseSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if covered(ctx, fn) {
			v2_ := ctx.releasesExprs[fn]
			v2_ = append(v2_, site.expr)
			put(&ctx.releasesExprs, fn, v2_)
		} else {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: site.line, code: "RELEASES", msg: "advisory: this releases '" + site.expr + "'. Reviewer: verify the lock was held on " + "entry and is not used after release. (Mark the function `@threadsafe` to verify this.)"})
		}
	}
}

// Bind each `@requires_lock(m)` to the callee below it by NAME and store the required lock's
// DISPLAY. lowerCall then emits an ikRequiredLockCall sink at every call to that callee, and
// the lock-balance pass (in a `@threadsafe` caller) verifies the lock is held. Display matching
// is exact for global / file-scope locks (the standard "hold the big lock first" precondition);
// field-lock preconditions need callee-param→call-arg resolution (a follow-up).
func (ctx *fnCtx) resolveRequiresLock() {
	ctx.requiresLockByCallee = map[string][]string{}
	for _, site := range ctx.requiresLockSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		v1_ := ctx.requiresLockByCallee[fn]
		v1_ = append(v1_, site.expr)
		put(&ctx.requiresLockByCallee, fn, v1_)
	}
}

// Bind each `@variant(member : tag == value)` to the function below it by NAME and store the
// raw operand exprs; fnVisitor resolves them against the defining function's params (cross-file).
func (ctx *fnCtx) resolveVariants() {
	ctx.variants = map[string][]tMemberExprTagExprValue{}
	for _, site := range ctx.variantSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		colon := strings.IndexByte(site.spec, ':')
		if colon < 0 {
			continue
		}
		memberExpr := strip(site.spec[:colon])
		// `n->tag == 0`
		cond := strip(site.spec[colon+1:])
		eq := strings.Index(cond, "==")
		if eq < 0 {
			continue
		}
		tagExpr := strip(cond[:eq])
		var value int
		if !tried(func() {
			value = parseInt(strip(cond[eq+2:]))
		}) {
			continue
		}
		v1_ := ctx.variants[fn]
		v1_ = append(v1_, tMemberExprTagExprValue{memberExpr, tagExpr, value})
		put(&ctx.variants, fn, v1_)
	}
}

func splitConstOffset(expr string) tBaseOff {
	// Split a trailing `+ k` / `- k` constant offset off an operand (`buffer_mask + 1`).
	// The `-` of a `->` arrow is not an offset operator, so only split on a top-level
	// `+`/`-` that is followed by an integer literal. Returns (whole-expr, 0) if none.
	for i := len(expr) - 1; i >= 1; i-- {
		ch := expr[i]
		if ch != '+' && ch != '-' {
			continue
		}
		// part of `->` / `++` etc
		if expr[i-1] == '-' || expr[i-1] == '+' {
			continue
		}
		lhs := strip(expr[:i])
		rhs := strip(expr[i+1:])
		if len(lhs) == 0 {
			continue
		}
		var result tBaseOff
		if tried(func() {
			k := parseInt(rhs)
			var t1_ int
			if ch == '+' {
				t1_ = k
			} else {
				t1_ = -k
			}
			result = tBaseOff{lhs, t1_}
		}) {
			return result
		}
	}
	return tBaseOff{strip(expr), 0}
}

// Bind each `@counted_by(buf: size, …)` to the function below it and resolve the operands
// to keys, so lowering can seed the buffer's symbolic size. Relates a pointer to its length
// (the `(ptr, len)` C idiom) — without it a bound `pos < len` cannot be matched to the
// buffer `js`. Both operands may be a parameter name OR a one-level struct field path
// (`buffer->buffer: buffer->buffer_mask + 1`, the mask-based ring-buffer idiom), and the
// size may carry a constant `+ k` offset (the buffer holds `size + k` elements).
func (ctx *fnCtx) resolveCountedBy() {
	ctx.countedBy = map[string][]tBufExprSizeExprOff{}
	for _, site := range ctx.countedBySites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		for _, pair := range strings.Split(site.spec, ",") {
			kv := strings.Split(pair, ":")
			if len(kv) != 2 {
				continue
			}
			tmpTuple := splitConstOffset(strip(kv[1]))
			sizeBase := tmpTuple.base
			sizeOff := tmpTuple.off
			v1_ := ctx.countedBy[fn]
			v1_ = append(v1_, tBufExprSizeExprOff{strip(kv[0]), sizeBase, sizeOff})
			put(&ctx.countedBy, fn, v1_)
		}
	}
}

func splitRel(spec string) tOkLhsRelRhs {
	// Split `lvalue REL rvalue` at its relational operator, returning the trimmed operands
	// and the operator. Recognises `<`, `<=` (UPPER invariant) and `>`, `>=` (LOWER). The
	// `>` inside a `->` field arrow is skipped so `parser->toksuper >= -1` splits at the real
	// `>=` (and `parser->toksuper > c` at the real `>`). Longer operators are tried first.
	for _, rel := range []string{"<=", ">=", "<", ">"} {
		start := 0
		for {
			idx := findFrom(spec, rel, start)
			if idx < 0 {
				break
			}
			// the `>` of a `->` arrow, not a rel
			if rel == ">" && idx > 0 && spec[idx-1] == '-' {
				start = idx + 1
				continue
			}
			return tOkLhsRelRhs{true, strip(spec[:idx]), rel, strip(spec[idx+len(rel):])}
		}
	}
	return tOkLhsRelRhs{false, "", "", ""}
}

// Bind each `@invariant(lvalue rel size)` to the function below it and resolve its
// operands. UPPER (`<` / `<=`): both operands are lvalues — the PROTECTED field/var
// (`parser->toknext` -> a field path key, the same key its writes use) and the SIZE
// operand it is bounded by (which may itself be a PROTECTED FIELD — slice 6 — letting the
// spatial pass chain MULTI-HOP). LOWER (`>=` / `>`, C2): the lvalue is bounded below by a
// CONSTANT (`@invariant(toksuper >= -1)`); `> c` normalises to `>= c+1`. A field may carry
// both (toksuper: `< toknext` AND `>= -1`).
func (ctx *fnCtx) resolveInvariants() {
	ctx.invariants = map[string][]tLhsExprRelRhsExpr{}
	ctx.lowInvariants = map[string][]tFieldExprLowConst{}
	for _, site := range ctx.invariantSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		parts := splitRel(site.spec)
		if !parts.ok {
			continue
		}
		// UPPER: store both operand exprs + rel
		if slices.Contains([]string{"<", "<="}, parts.rel) {
			v1_ := ctx.invariants[fn]
			v1_ = append(v1_, tLhsExprRelRhsExpr{parts.lhs, parts.rel, parts.rhs})
			put(&ctx.invariants, fn, v1_)
		} else {
			// `>=` / `>`: LOWER bound by a constant
			var c int
			if !tried(func() {
				c = parseInt(parts.rhs)
			}) {
				// a non-constant lower bound: not tracked
				continue
			}
			// `field > c` == `field >= c+1`
			if parts.rel == ">" {
				c++
			}
			v2_ := ctx.lowInvariants[fn]
			v2_ = append(v2_, tFieldExprLowConst{parts.lhs, c})
			put(&ctx.lowInvariants, fn, v2_)
		}
	}
}

// Bind each `@unique(p, q)` to the function below it.
func (ctx *fnCtx) resolveUnique() {
	ctx.uniqueParams = map[string][]string{}
	for _, site := range ctx.uniqueSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		for _, name := range strings.Split(site.spec, ",") {
			if len(strip(name)) > 0 {
				v1_ := ctx.uniqueParams[fn]
				v1_ = append(v1_, strip(name))
				put(&ctx.uniqueParams, fn, v1_)
			}
		}
	}
}

// Bind each `@invalidates(p, q)` / `@preserves(p)` to the function below it, take the same
// declarations made by name in a `@contract` block, and bind each `@refcheck` opt-in marker
// to the function it covers.
func (ctx *fnCtx) resolveRefs() {
	ctx.invalidatesParams = map[string][]string{}
	ctx.preservesParams = map[string][]string{}
	for _, el1_ := range []tF0F18{tF0F18{slices.Clone(ctx.invalidatesSites), true}, tF0F18{slices.Clone(ctx.preservesSites), false}} {
		sites := el1_.f0
		invalidates := el1_.f1
		for _, site := range sites {
			fn := ctx.siteFuncName(site.file, site.line)
			if len(fn) == 0 {
				continue
			}
			// the declaration exists even with nothing in it: `@invalidates()` says "nothing"
			if invalidates {
				ensure(&ctx.invalidatesParams, fn)
			} else {
				ensure(&ctx.preservesParams, fn)
			}
			for _, name := range strings.Split(site.spec, ",") {
				if len(strip(name)) == 0 {
					continue
				}
				if invalidates {
					v2_ := ctx.invalidatesParams[fn]
					v2_ = append(v2_, strip(name))
					put(&ctx.invalidatesParams, fn, v2_)
				} else {
					v3_ := ctx.preservesParams[fn]
					v3_ = append(v3_, strip(name))
					put(&ctx.preservesParams, fn, v3_)
				}
			}
		}
	}
	ctx.distinctSets = map[string][][]string{}
	if len(ctx.distinctSites) > 0 {
		ctx.globalUsrs = collectFileScopeVars(ctx.tu)
	}
	for _, site := range ctx.distinctSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		var names []string
		for _, name := range strings.Split(site.spec, ",") {
			if len(strip(name)) > 0 {
				names = append(names, strip(name))
			}
		}
		if len(names) >= 2 {
			v4_ := ctx.distinctSets[fn]
			v4_ = append(v4_, slices.Clone(names))
			put(&ctx.distinctSets, fn, v4_)
		}
	}
	ctx.returnsInto = map[string][]string{}
	for _, site := range ctx.returnsIntoSites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		// `@returns_into()`: into none
		ensure(&ctx.returnsInto, fn)
		for _, name := range strings.Split(site.spec, ",") {
			if len(strip(name)) > 0 {
				v5_ := ctx.returnsInto[fn]
				v5_ = append(v5_, strip(name))
				put(&ctx.returnsInto, fn, v5_)
			}
		}
	}
	for _, nc := range ctx.namedContracts {
		if nc.kw == "@invalidates" {
			ensure(&ctx.invalidatesParams, nc.fn)
			if len(nc.param) > 0 {
				k6_ := nc.fn
				v7_ := ctx.invalidatesParams[k6_]
				v7_ = append(v7_, nc.param)
				put(&ctx.invalidatesParams, k6_, v7_)
			}
		} else if nc.kw == "@preserves" {
			ensure(&ctx.preservesParams, nc.fn)
			if len(nc.param) > 0 {
				k8_ := nc.fn
				v9_ := ctx.preservesParams[k8_]
				v9_ = append(v9_, nc.param)
				put(&ctx.preservesParams, k8_, v9_)
			}
		} else if nc.kw == "@returns_into" {
			ensure(&ctx.returnsInto, nc.fn)
			if len(nc.param) > 0 {
				k10_ := nc.fn
				v11_ := ctx.returnsInto[k10_]
				v11_ = append(v11_, nc.param)
				put(&ctx.returnsInto, k10_, v11_)
			}
		}
	}
	ctx.prog.refFuncs = set[string]{}
	for _, site := range ctx.refSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			incl(&ctx.prog.refFuncs, ctx.funcSigs[best].name)
		} else {
			// file-level marker
			ctx.prog.refAll = true
		}
	}
}

// How many `@goto_backward`-tagged gotos (b == "@backward") the subtree holds.
func countMarkedBack(stmts []*stmt) (result int) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if s.ik == ikGoto && s.b == "@backward" {
				result++
			}
		case stIf:
			result += countMarkedBack(s.thenBody) + countMarkedBack(s.elseBody)
		case stLoop:
			result += countMarkedBack(s.loopBody)
		case stSwitch:
			for _, c := range s.cases {
				result += countMarkedBack(c)
			}
		case stTry:
			result += countMarkedBack(s.tryBody)
			for _, h := range s.handlers {
				result += countMarkedBack(h)
			}
		case stLabel:
		}
	}
	return result
}

// The target label of the first marked backward goto found (depth-first).
func firstMarkedBackHeader(stmts []*stmt) (result string) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if s.ik == ikGoto && s.b == "@backward" {
				return s.a
			}
		case stIf:
			result = firstMarkedBackHeader(s.thenBody)
			if len(result) > 0 {
				return result
			}
			result = firstMarkedBackHeader(s.elseBody)
			if len(result) > 0 {
				return result
			}
		case stLoop:
			result = firstMarkedBackHeader(s.loopBody)
			if len(result) > 0 {
				return result
			}
		case stTry:
			result = firstMarkedBackHeader(s.tryBody)
			if len(result) > 0 {
				return result
			}
			for _, h := range s.handlers {
				result = firstMarkedBackHeader(h)
				if len(result) > 0 {
					return result
				}
			}
		case stSwitch:
			for _, c := range s.cases {
				result = firstMarkedBackHeader(c)
				if len(result) > 0 {
					return result
				}
			}
		case stLabel:
		}
	}
	return result
}

// How many gotos (any kind) target `target` — used to ensure a candidate loop
// header is reached only by its single back-edge before we drop its label.
func countGotosTo(stmts []*stmt, target string) (result int) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if slices.Contains([]instrKind{ikGoto, ikUnsupportedGoto}, s.ik) && s.a == target {
				result++
			}
		case stIf:
			result += countGotosTo(s.thenBody, target) + countGotosTo(s.elseBody, target)
		case stLoop:
			result += countGotosTo(s.loopBody, target)
		case stSwitch:
			for _, c := range s.cases {
				result += countGotosTo(c, target)
			}
		case stTry:
			result += countGotosTo(s.tryBody, target)
			for _, h := range s.handlers {
				result += countGotosTo(h, target)
			}
		case stLabel:
		}
	}
	return result
}

// A single `@goto_backward` to a top-level header, forming a simple do-while goto-loop,
// is restructured into an stLoop so the bounded fixpoint analyses it. The back-edge
// `if(cond) goto header;` becomes `if(cond) continue; else break;` (continue -> loop head,
// the not-taken exit -> break); a bare `goto header;` becomes `continue;` (an unconditional
// loop, exited via an inner break/return). Anything more complex is left unchanged — the
// marked backward goto then stays and the engine refuses it (UNSTRUCTURED_GOTO): sound.
func rewriteBackwardLoop(body []*stmt) (result []*stmt) {
	if countMarkedBack(body) != 1 {
		return slices.Clone(body)
	}
	header := firstMarkedBackHeader(body)
	if len(header) == 0 {
		return slices.Clone(body)
	}
	hi := -1
	for i, s := range body {
		if s.kind == stLabel && s.labelName == header {
			hi = i
		}
	}
	// header is not a top-level label
	if hi < 0 {
		return slices.Clone(body)
	}
	// header also reached by another goto
	if countGotosTo(body, header) != 1 {
		return slices.Clone(body)
	}
	// locate the back-goto's enclosing top-level statement (gi > hi): either a bare goto,
	// or `if(cond) goto header;` (then ends with the goto, no else).
	gi := -1
	conditional := false
	for i, end_ := hi+1, len(body); i < end_; i++ {
		s := body[i]
		if s.kind == stInstr && s.ik == ikGoto && s.b == "@backward" && s.a == header {
			gi = i
			conditional = false
			break
		}
		if s.kind == stIf && len(s.elseBody) == 0 && len(s.thenBody) >= 1 {
			t := s.thenBody[len(s.thenBody)-1]
			if t.kind == stInstr && t.ik == ikGoto && t.b == "@backward" && t.a == header {
				gi = i
				conditional = true
				break
			}
		}
	}
	// back-goto nested deeper than v1 handles
	if gi < 0 {
		return slices.Clone(body)
	}
	var loopBody []*stmt
	for i, end_ := hi+1, gi; i <= end_; i++ {
		loopBody = append(loopBody, body[i])
	}
	if conditional {
		// the `if(cond) goto header;`
		theIf := loopBody[len(loopBody)-1]
		theIf.thenBody[len(theIf.thenBody)-1] = &stmt{line: theIf.thenBody[len(theIf.thenBody)-1].line, kind: stInstr, ik: ikContinue}
		theIf.elseBody = []*stmt{&stmt{line: theIf.line, kind: stInstr, ik: ikBreak}}
	} else {
		loopBody[len(loopBody)-1] = &stmt{line: loopBody[len(loopBody)-1].line, kind: stInstr, ik: ikContinue}
	}
	result = []*stmt{}
	for i := range hi {
		result = append(result, body[i])
	}
	// a goto-loop runs its body at least once (the back-edge test follows the body), so the
	// synthetic loop is a do-while — its post-state must not include a 0-trip exit.
	result = append(result, &stmt{line: body[hi].line, kind: stLoop, loopBody: slices.Clone(loopBody), doWhile: true, headerAt: len(loopBody)})
	for i, end_ := gi+1, len(body); i < end_; i++ {
		result = append(result, body[i])
	}
	return result
}

func isFuncContainer(c clang.CXCursor) bool {
	// A declaration that NESTS function-like definitions as its children: a namespace, an
	// `extern "C" { }` linkage block, a class / struct / union (inline member definitions), or a
	// class template. The visitors must RECURSE into these — returning cvrContinue at the top
	// level never sees the functions inside (the namespace / extern "C" / method / template
	// silent-drop reproduced on real KIR-generated C++).
	// `extern "C" { }` is reported by libclang as ckUnexposedDecl (1), not ckLinkageSpec — both
	// are recursed into. Descending into an UnexposedDecl is safe: the visitors only ACT on
	// function-like kinds, so it can only ever surface nested functions, never mis-lower.
	k := clang.Clang_getCursorKind(c)
	return k == clang.CkNamespace || k == clang.CkLinkageSpec || k == clang.CkUnexposedDecl || k == clang.CkStructDecl || k == clang.CkClassDecl || k == clang.CkUnionDecl || k == clang.CkClassTemplate
}

func isMainFunc(c clang.CXCursor) bool {
	return isFuncLikeKind(clang.Clang_getCursorKind(c)) && clang.InSubjectFile(clang.Clang_getCursorLocation(c))
}

// The body of a function definition; a null cursor for a prototype. A body that is a `try`
// as a whole (`void f() try { … } catch (…) { … }`) is that statement.
func bodyOf(c clang.CXCursor) (result clang.CXCursor) {
	for _, k := range collectChildren(c) {
		if slices.Contains([]int{clang.CkCompoundStmt, clang.CkCXXTryStmt}, int(clang.Clang_getCursorKind(k))) {
			return k
		}
	}
	return result
}

func isBody(c clang.CXCursor) bool {
	return slices.Contains([]int{clang.CkCompoundStmt, clang.CkCXXTryStmt}, int(clang.Clang_getCursorKind(c)))
}

func bodyStmts(body clang.CXCursor) []clang.CXCursor {
	if clang.Clang_getCursorKind(body) == clang.CkCompoundStmt {
		return collectChildren(body)
	} else {
		return []clang.CXCursor{body}
	}
}

// True iff this function decl is a DEFINITION (has a body), not a bare
// prototype. Checked directly rather than via `bodyOf` because a prototype's `bodyOf`
// returns a default-constructed cursor that `clang_Cursor_isNull` does not treat as null.
func funcHasBody(c clang.CXCursor) (result bool) {
	for _, k := range collectChildren(c) {
		if isBody(k) {
			return true
		}
	}
	return result
}
