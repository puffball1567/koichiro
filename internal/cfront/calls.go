package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// A call to `target`, or — where the compiler writes it — to what it calls in turn: the copy or
// move of every base and member.
func (ctx *fnCtx) addEdge(call clang.CXCursor, target clang.CXCursor, callee string, line int, kind callKind, depth int) {
	if clang.Clang_CXXMethod_isDefaulted(target) == 0 {
		ctx.callEdges = append(ctx.callEdges, callEdge{callee: callee, symbol: clang.Usr(target), line: line, kind: kind})
		ctx.wanted = append(ctx.wanted, target)
		return
	}
	cls := clang.Clang_getCursorSemanticParent(target)
	var parts []clang.CXCursor
	field := func(c clang.CXCursor, data any) int32 {

		*data.(*[]clang.CXCursor) = append(*data.(*[]clang.CXCursor), c)
		return 1
	}
	visitFields(clang.Clang_getCursorType(cls), field, &parts)
	tmpl := clang.Clang_getSpecializedCursorTemplate(cls)
	var t1_ clang.CXCursor
	if clang.Clang_Cursor_isNull(tmpl) != 0 {
		t1_ = cls
	} else {
		t1_ = tmpl
	}
	for _, b := range collectChildren(t1_) {
		if clang.Clang_getCursorKind(b) == clang.CkCXXBaseSpecifier {
			parts = append(parts, b)
		}
	}
	for _, p := range parts {
		t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(p))
		for t.Kind == clang.TyConstantArray {
			t = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(t))
		}
		if t.Kind != clang.TyRecord {
			// (a base that depends on the template's parameters has no record to look into)
			if clang.Clang_getCursorKind(p) == clang.CkCXXBaseSpecifier {
				ctx.callEdges = append(ctx.callEdges, callEdge{callee: callee + " (base " + clang.Spelling(p) + ")", line: line, kind: kind, unsettled: true})
			}
			continue
		}
		d := clang.Clang_getTypeDeclaration(t)
		if inStd(d) {
			continue
		}
		members := collectChildren(d)
		if depth > 8 || len(members) == 0 && clang.Clang_Cursor_isNull(clang.Clang_getSpecializedCursorTemplate(d)) == 0 {
			// an instance does not list its members: they are those of the template
			written := depth > 8
			for _, m := range transfersOf(clang.Clang_getSpecializedCursorTemplate(d), clang.Clang_getCursorKind(target) == clang.CkCXXMethod) {
				if clang.Clang_CXXMethod_isDefaulted(m) == 0 {
					written = true
				}
			}
			if written {
				ctx.callEdges = append(ctx.callEdges, callEdge{callee: clang.Spelling(d) + "::" + clang.Spelling(target), line: line, kind: kind, unsettled: true})
			}
			continue
		}
		for _, m := range transfersOf(d, clang.Clang_getCursorKind(target) == clang.CkCXXMethod) {
			ctx.addEdge(call, m, clang.Spelling(m), line, kind, depth+1)
		}
	}
}

// The ownership-flow edge of one call.
func (ctx *fnCtx) addCallEdge(call clang.CXCursor, callee string, line int, how callKind) {
	ind := indirectFnptr(call)
	if ind.isIndirect && how != ckUncontracted {
		// through a pointer with a declared `@calls` set every store of which keeps it: to each of them
		targets := ctx.trustedTargets(ind.usr)
		for _, t := range sortedKeys(targets) {
			ctx.callEdges = append(ctx.callEdges, callEdge{callee: t, line: line, kind: how})
		}
		if len(targets) > 0 {
			return
		}
	}
	target := calledDecl(call)
	if ind.isIndirect || clang.Clang_Cursor_isNull(target) != 0 || !isFuncLikeKind(clang.Clang_getCursorKind(target)) {
		var what string
		if len(callee) > 0 {
			what = callee
		} else if memberPointer(call).has {
			what = "call through a pointer to member (line " + strconv.Itoa(line) + ")"
		} else {
			what = "call whose function is not known (line " + strconv.Itoa(line) + ")"
		}
		ctx.callEdges = append(ctx.callEdges, callEdge{callee: what, line: line, kind: how, unsettled: true})
	} else if ctx.dispatchesElsewhere(call, target) {
		ctx.callEdges = append(ctx.callEdges, callEdge{callee: callee + " (virtual)", line: line, kind: how, unsettled: true})
	} else {
		ctx.addEdge(call, target, callee, line, how, 0)
	}
}

// The constructor an object built from what another one holds is built by (`Host h(std::move(p))`).
func (ctx *fnCtx) addOwnerEdge(init_ clang.CXCursor, line int) {
	e := unwrap(init_)
	if clang.Clang_getCursorKind(e) != clang.CkCallExpr {
		return
	}
	target := clang.Clang_getCursorReferenced(e)
	if clang.Clang_getCursorKind(target) == clang.CkConstructor && !inStd(target) {
		ctx.addCallEdge(e, clang.Spelling(e), line, ckContracted)
	}
}

// Does `e` hand its reader an object to release: an allocation, or a call declared `@owns`? An
// object returned by value releases itself, and `realloc` is about the block it is given.
func (ctx *fnCtx) ownedResult(e clang.CXCursor) (result tOwnedRes) {
	a := unwrap(e)
	k := clang.Clang_getCursorKind(a)
	if !(int(k) == clang.CkCallExpr || int(k) == clang.CkCXXNewExpr) {
		return result
	}
	line := clang.StartLine(a)
	if k == clang.CkCallExpr && (clang.Spelling(a) == "realloc" || has(ctx.customRealloc, clang.Spelling(a)) || clang.Clang_getCanonicalType(clang.Clang_getCursorType(a)).Kind == 105) {
		return result
	}
	al := ctx.allocatedResource(a, "", line)
	if al.allocates {
		return tOwnedRes{true, al.res}
	}
	if k == clang.CkCallExpr && has(ctx.returnContracts, clang.Spelling(a)) && ctx.returnContracts[clang.Spelling(a)].kind == rcOwned {
		return tOwnedRes{true, resourceFor(&ctx.declared, "", line, -1, "")}
	}
	return result
}

// An allocation no variable receives (`look(malloc(n))`, `make();`), lowered as if one did:
// it is owned here until something takes it. Empty when `e` allocates nothing. `lowered`: the
// call itself has been.
func (ctx *fnCtx) lowerTemporary(e clang.CXCursor, outp *[]*stmt, lowered bool) (result tKeyDisp) {
	al := ctx.ownedResult(e)
	if !al.owned {
		return result
	}
	a := unwrap(e)
	k := clang.Clang_getCursorKind(a)
	line := clang.StartLine(a)
	if lowered {
	} else if k == clang.CkCallExpr {
		ctx.lowerCall(a, line, outp)
	} else {
		ctx.scanMayThrow(a, outp)
		for _, ch := range collectChildren(a) {
			ctx.lowerExprCalls(ch, outp)
		}
	}
	var t1_ string
	if k == clang.CkCallExpr {
		t1_ = clang.Spelling(a) + "(…)"
	} else {
		t1_ = "new …"
	}
	result = tKeyDisp{"temporary:" + strconv.Itoa(clang.StartOffset(a)), t1_}
	*outp = append(*outp, emit(ikAlloc, line, result.disp, al.res, 0, result.key, "", 0, "", 0))
	put(&ctx.tracked, result.key, true)
	return result
}

// The allocations whose result an expression uses up without keeping it: dropped as a statement
// of its own, tested (`if (malloc(n))`), read or written through (`*make() = 0`). The calls
// in it have been lowered.
func (ctx *fnCtx) lowerDiscarded(e clang.CXCursor, outp *[]*stmt) {
	c := unwrap(e)
	kids := collectChildren(c)
	switch clang.Clang_getCursorKind(c) {
	case clang.CkCallExpr, clang.CkCXXNewExpr:
		mc := memberCallOn(c)
		if mc.has && mc.meth == "release" && has(ctx.raiiVars, mc.key) && callsStd(c) {
			// `p.release();` gives the object up to nobody, unless its raw pointer went somewhere before
			if !has(ctx.rawHandedOut, mc.key) {
				ctx.ensureReleasedResource()
				key := "temporary:" + strconv.Itoa(clang.StartOffset(c))
				*outp = append(*outp, emit(ikMove, clang.StartLine(c), mc.disp, "", 0, mc.key, "", 0, "", 0))
				*outp = append(*outp, emit(ikAlloc, clang.StartLine(c), mc.disp+".release()", releasedResName, 0, key, "", 0, "", 0))
				put(&ctx.tracked, key, true)
			}
			return
		}
		ctx.lowerTemporary(c, outp, true)
	case clang.CkUnaryOperator, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
		if ctx.firstTokenSpelling(c) != "&" && !clang.IsArrayType(c) {
			// an address in the object leads back to it: `&make()->n`, or a member that is an array
			for _, ch := range kids {
				ctx.lowerDiscarded(ch, outp)
			}
		}
	case clang.CkBinaryOperator:
		if len(kids) == 2 && slices.Contains([]string{"==", "!=", "&&", "||", "<", ">", "<=", ">="}, ctx.binOperator(c)) {
			for _, ch := range kids {
				ctx.lowerDiscarded(ch, outp)
			}
		}
	default:
	}
}

// A member call resolves its contracts by the CLASS::method the object dispatches to: the
// class it was locally constructed as when known (dynType — a virtual call through a base
// pointer / reference devirtualised by the construction in view), else the static class of
// the referenced method. Used only when such a qualified contract exists; the plain name
// keeps the deallocator / lock / libc vocabulary working.
func (ctx *fnCtx) lowerCallCore(call clang.CXCursor, line int, outp *[]*stmt) {
	var callee string
	{
		r := calledDecl(call)
		q := ""
		if clang.Clang_getCursorKind(r) == clang.CkCXXMethod {
			cls := clang.Spelling(clang.Clang_getCursorSemanticParent(r))
			mc := memberCallOn(call)
			if mc.has && has(ctx.dynType, mc.key) {
				cls = ctx.dynType[mc.key]
			}
			q = cls + "::" + clang.Spelling(r)
		} else if clang.Clang_getCursorKind(r) == clang.CkConstructor {
			// a constructor's contracts live under `Class::Class`
			q = clang.Spelling(clang.Clang_getCursorSemanticParent(r)) + "::" + clang.Spelling(r)
		}
		if len(q) > 0 && (has(ctx.argContracts, q) || has(ctx.bodyContracts, q) || has(ctx.returnContracts, q) || has(ctx.nothrowFuncs, q) || has(ctx.ownsOut, q)) {
			callee = q
		} else if len(clang.Spelling(call)) == 0 && memberPointer(call).has {
			callee = clang.Spelling(r)
		} else {
			callee = ctx.effectiveCallee(call)
		}
	}
	// Assignment to a CLASS-typed owner (`y = std::move(x)` / `y = T(...)`) is not a BinaryOperator
	// in C++ — it is a call to `operator=`, which libclang reports as a CallExpr spelled
	// "operator=" whose first child is the LHS and last child the RHS. Lowered as a plain call, the LHS
	// owner looked like an escape into an uncontracted callee. Instead: the RHS's moved-from
	// variables are moved out (later use = USE_AFTER_MOVE), and the LHS owner takes ownership
	// afresh — its previous resource is released by the move-assignment / destructor (never a
	// leak), which is exactly the RAII guarantee `@raii` / unique_ptr declare.
	{
		if clang.Spelling(call) == "operator()" {
			// `v()` on a local bound to a lambda, or an immediately-invoked `[..]{..}()`: THIS is where
			// the body runs. Lowering it at the definition instead (the old behaviour) both invented a
			// release that had not happened and hid a real one — calling a cleanup lambda twice reported
			// nothing at all. Splice the stored body here; each call runs it again.
			ok := collectChildren(call)
			if len(ok) >= 1 {
				obj := unwrap(ok[0])
				if clang.Clang_getCursorKind(obj) == clang.CkDeclRefExpr && has(ctx.lambdaBodies, clang.ReferencedUsr(obj)) {
					for _, st := range withoutRefEvents(ctx.lambdaBodies[clang.ReferencedUsr(obj)]) {
						*outp = append(*outp, relined(st, line))
					}
					return
				}
				if clang.Clang_getCursorKind(obj) == clang.CkLambdaExpr {
					lb := collectChildren(obj)
					if len(lb) >= 1 {
						ctx.lambdaSpans = append(ctx.lambdaSpans, tFirstLast{clang.StartOffset(obj), clang.EndOffset(obj)})
						for _, st := range withoutRefEvents(ctx.lowerBody([]clang.CXCursor{lb[len(lb)-1]})) {
							*outp = append(*outp, st)
						}
					}
					return
				}
			}
		}
	}
	if callee == "operator=" {
		ok := collectChildren(call)
		if len(ok) >= 2 {
			// children: [LHS, (callee ref — present for a library class such as unique_ptr,
			// absent for a defaulted user move-assignment), RHS] — the object FIRST, the value LAST.
			lhs := ownerRef(ok[0])
			if lhs.has && has(ctx.raiiVars, lhs.key) {
				mvs := ctx.ownedOperandsIn(ok[len(ok)-1])
				if len(mvs) > 0 && !inStd(calledDecl(call)) {
					ctx.addCallEdge(call, clang.Spelling(call), line, ckContracted)
				}
				if len(mvs) == 1 && ctx.raiiVars[mvs[0].key] == ctx.raiiVars[lhs.key] {
					// `y = std::move(x)` between owners of the same class: y takes x's resource (its own
					// previous one is released by the move-assignment); only the handle x is moved-from.
					*outp = append(*outp, emit(ikRaiiMove, line, mvs[0].disp, lhs.disp, 0, mvs[0].key, lhs.key, 0, "", 0))
					return
				}
				for _, mv := range mvs {
					ctx.moveOwner(mv.key, mv.disp, line, outp)
				}
				*outp = append(*outp, emit(ikRaiiAlloc, line, lhs.disp, ctx.raiiVars[lhs.key], 0, lhs.key, "", 0, "", 0))
				// a raw handle the owner took: now a borrow of the owner (see lowerStmt)
				for _, mv := range mvs {
					if !has(ctx.raiiVars, mv.key) && !has(ctx.structOwnerVars, mv.key) && ctx.tracked[mv.key] {
						*outp = append(*outp, emit(ikInterior, line, mv.disp, lhs.disp, 0, mv.key, lhs.key, 0, "", 0))
					}
				}
				return
			}
			if lhs.has && has(ctx.structOwnerVars, lhs.key) {
				// whole-struct assignment `g = std::move(h)`: every owner field of the source moves out
				// and every OWNED field of the target is owned afresh (its old resource is released by
				// the move-assignment / destructor). Borrowed fields (a `Holder&` parameter) stay borrows.
				mvs := ctx.ownedOperandsIn(ok[len(ok)-1])
				if len(mvs) > 0 && !inStd(calledDecl(call)) {
					ctx.addCallEdge(call, clang.Spelling(call), line, ckContracted)
				}
				dst := slices.Clone(ctx.structOwnerVars[lhs.key])
				if len(mvs) == 1 && has(ctx.structOwnerVars, mvs[0].key) && len(ctx.structOwnerVars[mvs[0].key]) == len(dst) {
					// `g = std::move(h)`: field-wise handle move into g's OWNED fields; a borrowed field
					// (a `Holder&` parameter) just sees the source moved out, as before.
					src := slices.Clone(ctx.structOwnerVars[mvs[0].key])
					for i, f := range dst {
						if has(ctx.raiiVars, f.key) {
							*outp = append(*outp, emit(ikRaiiMove, line, src[i].disp, f.disp, 0, src[i].key, f.key, 0, "", 0))
						} else {
							ctx.moveOwner(src[i].key, src[i].disp, line, outp)
						}
					}
					return
				}
				for _, mv := range mvs {
					ctx.moveOwner(mv.key, mv.disp, line, outp)
				}
				for _, f := range dst {
					if has(ctx.raiiVars, f.key) {
						*outp = append(*outp, emit(ikRaiiAlloc, line, f.disp, ctx.raiiVars[f.key], 0, f.key, "", 0, "", 0))
					}
				}
				return
			}
		}
	}
	// A DEREFERENCING member operator on an owner — `*up` / `up->f` / `up[i]` — is a CallExpr
	// spelled "operator*" / "operator->" / "operator[]" whose children are the OBJECT and the
	// operator ref (object FIRST, unlike a normal call). Lowered as a call, the object read as a
	// function-pointer variable (ikIndirectCall — inert for the temporal engine), so dereferencing
	// a moved-from unique_ptr was never a USE. It is one. Only the dereferencing operators count:
	// `operator bool` / `==` / `!=` on a moved-from owner are well-defined C++ (it is null), so
	// treating them as uses would be a false RED.
	if callee == "operator*" || callee == "operator->" || callee == "operator[]" {
		for _, ch := range collectChildren(call) {
			obj := ownerRef(ch)
			if obj.has && ctx.tracked[obj.key] {
				valueRead(outp, obj.disp, obj.key, line)
				return
			}
		}
	}
	isMove := slices.Contains(ctx.moveLines, line)
	// CONCURRENCY (v3 stage 4): a call THROUGH a function pointer. Resolve it against the pointer's
	// declared `@calls(...)` targets so the lock-balance pass can gate it — an undeclared pointer held
	// while locked is refused; declared targets contribute their `@acquires` locks to the order check.
	ind := indirectFnptr(call)
	if ind.isIndirect {
		targets := ctx.trustedTargets(ind.usr)
		if has(ctx.fnptrBroken, ind.usr) {
			broken := ctx.fnptrBroken[ind.usr]
			*outp = append(*outp, emit(ikFnAssign, line, ind.disp, "line "+strconv.Itoa(broken.line)+" stores "+broken.what, 2, "", "", 0, "", 0))
		}
		// the locks the declared targets are to acquire
		var acqDisps []string
		for _, t := range sortedKeys(targets) {
			for _, e := range get(ctx.acquiresExprs, t, []string{}) {
				acqDisps = append(acqDisps, e)
			}
		}
		var t2_ string
		if len(targets) > 0 {
			t2_ = "T"
		} else {
			t2_ = ""
		}
		*outp = append(*outp, emit(ikIndirectCall, line, ind.disp, strings.Join(acqDisps, ";"), 0, t2_, "", 0, "", 0))
	}
	// CONCURRENCY: a recognised lock acquire / release (`pthread_mutex_lock(&m)` / unlock)
	// toggles the lock named by its first argument in the flow-sensitive held-set.
	if slices.Contains(lockAcquirers, callee) || slices.Contains(lockReleasers, callee) {
		lkids := collectChildren(call)
		if len(lkids) >= 2 {
			// lkids[0] = callee ref, lkids[1] = &lock
			tmpTuple := ctx.lockKeyOf(lkids[1])
			lk := tmpTuple.key
			ld := tmpTuple.disp
			lc := tmpTuple.cls
			lb := tmpTuple.base
			if len(lk) > 0 {
				// b = the lock's @lock_class (field-instance only), bKey = its base var — the same-class
				// canonical-order inputs; empty for class-keyed globals / aliases.
				var t3_ instrKind
				if slices.Contains(lockAcquirers, callee) {
					t3_ = ikLockAcquire
				} else {
					t3_ = ikLockRelease
				}
				*outp = append(*outp, emit(t3_, line, ld, lc, 0, lk, lb, 0, "", 0))
			} else {
				*outp = append(*outp, emit(ikLockUnknown, line, "", callee, 0, "", "", 0, "", 0))
			}
		}
	}
	// CONCURRENCY precondition: a call to a callee declared `@requires_lock(m)` — the lock-balance
	// pass verifies `m` is held here. Global locks match by display; `param->field` locks resolve
	// through this call's argument to a key in the caller's held-set (struct-based locking).
	for _, reqLock := range get(ctx.requiresLockByCallee, callee, []string{}) {
		tmpTuple := ctx.requiredLockSink(call, reqLock)
		disp := tmpTuple.disp
		key := tmpTuple.key
		*outp = append(*outp, emit(ikRequiredLockCall, line, callee, disp, 0, "", key, 0, "", 0))
	}
	// CONCURRENCY cross-function lock flow: a callee declared `@acquires(C)` leaves C held in the
	// CALLER after the call; `@releases(C)` requires C held at entry and drops it. Modelling that in
	// the caller's held-set makes the within-function lock-order / double-lock / unlock checks span
	// the call boundary — cross-function AB-BA falls out of the existing LOCK_ORDER_VIOLATION, with
	// no new check. `param->field` locks resolve to the SAME key direct acquires use (struct-based
	// locking); a global (empty key) is skipped here — its direct acquire keys by USR, so emitting a
	// display-keyed sink would mismatch (the global key-unification is a separate follow-up).
	for _, acq := range get(ctx.acquiresExprs, callee, []string{}) {
		tmpTuple := ctx.requiredLockSink(call, acq)
		disp := tmpTuple.disp
		key := tmpTuple.key
		// `@acquires(X)` class
		if len(key) == 0 && has(ctx.lockClasses, acq) {
			tmpTupleAsgn := tF0F16{acq, acq}
			disp = tmpTupleAsgn.f0
			key = tmpTupleAsgn.f1
		}
		if len(key) > 0 {
			*outp = append(*outp, emit(ikLockAcquire, line, disp, "", 0, key, "", 0, "", 0))
		}
	}
	for _, rel := range get(ctx.releasesExprs, callee, []string{}) {
		tmpTuple := ctx.requiredLockSink(call, rel)
		disp := tmpTuple.disp
		key := tmpTuple.key
		if len(key) == 0 && has(ctx.lockClasses, rel) {
			tmpTupleAsgn := tF0F16{rel, rel}
			disp = tmpTupleAsgn.f0
			key = tmpTupleAsgn.f1
		}
		if len(key) > 0 {
			*outp = append(*outp, emit(ikLockRelease, line, disp, "", 0, key, "", 0, "", 0))
		}
	}
	ctx.emitUniqueChecks(call, callee, line, outp)
	ctx.emitDistinctChecks(call, callee, line, outp)
	// INVARIANT at the call: a callee's `@invariant(param >= K)` is what its body assumes of that
	// parameter, so each call must establish it for the argument it passes.
	for _, lo := range get(ctx.lowInvariants, callee, []tFieldExprLowConst{}) {
		decl := clang.Clang_getCursorReferenced(call)
		np := int(clang.Clang_Cursor_getNumArguments(decl))
		na := int(clang.Clang_Cursor_getNumArguments(call))
		for pi := range min(np, na) {
			if clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(pi))) != lo.fieldExpr {
				continue
			}
			arg := clang.Clang_Cursor_getArgument(call, uint32(pi))
			uns := clang.IsUnsignedInteger(unwrap(arg))
			// `>= 0` by type
			if uns && lo.lowConst <= 0 {
				continue
			}
			lin := ctx.parseLinear(arg)
			if lin.ok && len(lin.key) == 0 {
				if lin.off < lo.lowConst {
					*outp = append(*outp, emit(ikArgLowCheck, line, strconv.Itoa(lin.off), callee, lo.lowConst, "", lo.fieldExpr, 0, "@const", 0))
				}
			} else if lin.ok {
				var t4_ string
				if clang.IsUnsignedInteger(unwrap(arg)) && lin.off >= 0 {
					t4_ = "u"
				} else {
					t4_ = ""
				}
				*outp = append(*outp, emit(ikArgLowCheck, line, lin.disp, callee, lo.lowConst, lin.key, lo.fieldExpr, lin.off, t4_, 0))
			} else {
				*outp = append(*outp, emit(ikArgLowCheck, line, strings.Join(ctx.cursorTokens(unwrap(arg)), ""), callee, lo.lowConst, "", lo.fieldExpr, 0, "@opaque", 0))
			}
		}
	}
	for _, inv := range get(ctx.invariants, callee, []tLhsExprRelRhsExpr{}) {
		// `@invariant(p REL q)` between two parameters: the call must establish it for the
		// arguments. (An invariant naming a field is a property of the object, kept by its writers.)
		decl := clang.Clang_getCursorReferenced(call)
		np := min(int(clang.Clang_Cursor_getNumArguments(decl)), int(clang.Clang_Cursor_getNumArguments(call)))
		li := -1
		ri := -1
		for pi := range np {
			pn := clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(pi)))
			if pn == inv.lhsExpr {
				li = pi
			}
			if pn == inv.rhsExpr {
				ri = pi
			}
		}
		if li < 0 || ri < 0 {
			continue
		}
		la := clang.Clang_Cursor_getArgument(call, uint32(li))
		ra := clang.Clang_Cursor_getArgument(call, uint32(ri))
		ll := ctx.parseLinear(la)
		rl := ctx.parseLinear(ra)
		tag := callee + "|" + inv.lhsExpr + " " + inv.rel + " " + inv.rhsExpr
		var t5_ int
		if inv.rel == "<=" {
			t5_ = 1
		} else {
			t5_ = 0
		}
		var t6_ int
		if clang.IsUnsignedInteger(unwrap(ra)) {
			t6_ = 2
		} else {
			t6_ = 0
		}
		relBits := t5_ | t6_
		if ll.ok && rl.ok {
			*outp = append(*outp, emit(ikArgRelCheck, line, ll.disp, rl.disp, ll.off, ll.key, rl.key, rl.off, tag, relBits))
		} else {
			*outp = append(*outp, emit(ikArgRelCheck, line, "@opaque", "", 0, "", "", 0, tag, relBits))
		}
	}
	// SPATIAL size sink: if this callee takes a length argument and it is an untrusted
	// scalar parameter with no bound on the path, that is a buffer-overflow risk.
	if has(sizeArgPos, callee) {
		kids := collectChildren(call)
		// +1: kids[0] is the callee reference
		pos := sizeArgPos[callee] + 1
		if pos < len(kids) {
			// the length, possibly `len ± k`
			lin := ctx.parseLinear(kids[pos])
			lenConst := false
			if lin.ok && len(lin.key) == 0 {
				// a CONSTANT length: carried by a value of its own, bounded to exactly that constant,
				// so it is checked against a fixed-size destination / source like any other length
				lenConst = true
				lin.key = "@size:" + strconv.Itoa(line) + ":" + strconv.Itoa(len(*outp))
				lin.disp = strings.Join(ctx.cursorTokens(unwrap(kids[pos])), "")
				if lin.off != maxInt {
					*outp = append(*outp, emit(ikValidate, line, lin.disp, "", lin.off+1, lin.key, "", 0, "", 0))
				}
				*outp = append(*outp, emit(ikLowBound, line, lin.disp, "", lin.off, lin.key, "", 0, "", 0))
				lin.off = 0
			} else if !lin.ok {
				// a length koichiro cannot read as `variable ± constant`: no bound check can be matched
				// to it, so the sink carries no key and is reported
				lin = tOkKeyDispOff{true, "", strings.Join(ctx.cursorTokens(unwrap(kids[pos])), ""), 0}
			}
			{
				// the destination buffer's size, if a fixed array
				sz := -1
				// or its symbolic allocation count, if malloc'd
				bsym := ""
				// +1: kids[0] is the callee ref
				bp := get(bufArgPos, callee, -1) + 1
				if bp >= 1 && bp < len(kids) {
					bufc := unwrap(kids[bp])
					if clang.Clang_getCursorKind(bufc) == clang.CkDeclRefExpr {
						sz = clang.FixedArraySize(bufc)
						if sz < 0 {
							bsym = ctx.bufSizeSym[clang.ReferencedUsr(bufc)].symKey
						}
					} else if clang.Clang_getCursorKind(bufc) == clang.CkMemberRefExpr {
						// a fixed-size array member `memcpy(s->buf, …)`
						sz = clang.FixedArraySize(bufc)
					}
				}
				// unsigned length: >= 0 by type
				uns := clang.IsUnsignedInteger(unwrap(kids[pos]))
				// a constant needs a known size to check
				if !lenConst || sz >= 0 || len(bsym) > 0 {
					var t7_ string
					if uns {
						t7_ = "u"
					} else {
						t7_ = ""
					}
					*outp = append(*outp, emit(ikIndex, line, lin.disp, "size", sz, lin.key, bsym, lin.off, t7_, 0))
				}
				// SPATIAL source-read sink: the copy also READS `len` bytes from the source buffer. When
				// the source's size is DECLARED, check the read stays within it (the memcpy SOURCE
				// over-read — Heartbleed). Only for a known source size; an unsized source is not flagged.
				sp := get(srcArgPos, callee, -1) + 1
				if sp >= 1 && sp < len(kids) {
					ssz := -1
					ssym := ""
					srcc := unwrap(kids[sp])
					if clang.Clang_getCursorKind(srcc) == clang.CkDeclRefExpr {
						ssz = clang.FixedArraySize(srcc)
						if ssz < 0 {
							ssym = ctx.bufSizeSym[clang.ReferencedUsr(srcc)].symKey
						}
					} else if clang.Clang_getCursorKind(srcc) == clang.CkMemberRefExpr {
						ssz = clang.FixedArraySize(srcc)
					}
					if (ssz >= 0 || len(ssym) > 0) && len(lin.key) > 0 {
						// rsize = a READ length
						var t8_ string
						if uns {
							t8_ = "u"
						} else {
							t8_ = ""
						}
						*outp = append(*outp, emit(ikIndex, line, lin.disp, "rsize", ssz, lin.key, ssym, lin.off, t8_, 0))
					}
				}
			}
		}
	}
	// SPATIAL fixed-width read/write sink: `get_u32(buf + idx)` accesses `width` bytes at
	// `buf + idx`. The highest byte is `idx + width - 1`, which must be within the buffer —
	// emitted as an ikIndex on `idx` with that offset so the bound check requires it < size.
	if has(readWidthFn, callee) {
		kids := collectChildren(call)
		if len(kids) >= 2 {
			width := readWidthFn[callee]
			sp := ctx.splitBufOff(unwrap(kids[1]), 0)
			if sp.ok && len(sp.idxKey) > 0 {
				// the buffer's fixed size, if known
				sz := -1
				// or its symbolic allocation count / @counted_by size
				bsym := ""
				bsymOff := 0
				if clang.Clang_getCursorKind(sp.base) == clang.CkDeclRefExpr {
					sz = clang.FixedArraySize(sp.base)
					if sz < 0 {
						s := ctx.bufSizeSym[clang.ReferencedUsr(sp.base)]
						bsym = s.symKey
						bsymOff = s.off
					}
				} else if clang.Clang_getCursorKind(sp.base) == clang.CkMemberRefExpr {
					sz = clang.FixedArraySize(sp.base)
					if sz < 0 {
						tmpTuple := fieldPath(sp.base)
						fk := tmpTuple.key
						if len(fk) > 0 {
							s := ctx.bufSizeSym[fk]
							bsym = s.symKey
							bsymOff = s.off
						}
					}
				}
				uns := clang.IsUnsignedInteger(sp.idx)
				var t9_ string
				if uns {
					t9_ = "u"
				} else {
					t9_ = ""
				}
				*outp = append(*outp, emit(ikIndex, line, sp.idxDisp, "", sz, sp.idxKey, bsym, sp.idxOff+width-1, t9_, bsymOff))
			}
		}
	}
	// Track how this call participates in the ownership flow (for the per-flow /
	// trusted-frontier coverage views). Recorded once per call, taking the strongest
	// kind seen across its tracked pointer args (uncontracted > contracted > known).
	edgeKind := ckKnown
	edgeSeen := false
	note := func(k callKind) {

		edgeSeen = true
		if int(k) > int(edgeKind) {
			edgeKind = k
		}
	}
	// GLOBAL free effect (`@frees(g)` on the callee, g a file-scope global): this call releases the
	// global's origin. Emit a free of the global HERE when it currently carries an obligation in this
	// function (`g = data` aliased it) — so `free(data); g = data; sink()` is a DOUBLE_FREE across the
	// static-global channel (Juliet _45), modularly. Guarded by ctx.tracked so a call where the global
	// holds nothing here emits nothing (no spurious UNKNOWN_VAR).
	for _, g := range get(ctx.funcFreesGlobal, callee, []tUsrName{}) {
		if ctx.tracked[g.usr] {
			*outp = append(*outp, emit(ikFree, line, g.name, "", 0, g.usr, "", 0, "", 0))
			note(ckContracted)
		}
	}
	// A member call `obj.method(...)` is a CallExpr whose callee child is a MemberRefExpr on
	// `obj` — so `obj` is NOT an argument and was never a USE. For a tracked owner (an `@raii`
	// local) that hid every use-after-move (`l0.read()` after `std::move(l0)`). Emit the use.
	{
		mp := memberPointer(call)
		// `(obj.*m)(…)`: the same on the object
		if mp.has {
			obj := ownerRef(mp.obj)
			if obj.has && ctx.tracked[obj.key] {
				*outp = append(*outp, emit(ikUse, line, obj.disp, "", 0, obj.key, "", 0, "", 0))
			}
		}
		mk := collectChildren(call)
		if len(mk) >= 1 && clang.Clang_getCursorKind(unwrap(mk[0])) == clang.CkMemberRefExpr {
			mkids := collectChildren(unwrap(mk[0]))
			if len(mkids) >= 1 {
				obj := ownerRef(mkids[0])
				if obj.has && ctx.raiiVars[obj.key] == movedValueType && has(movedValueResets, clang.Spelling(call)) && strings.Contains(clang.ReferencedUsr(call), "@N@std@") {
					// `s.clear()` / `s.assign(..)` on a followed value: it holds a known value again
					*outp = append(*outp, emit(ikRaiiAlloc, line, obj.disp, movedValueType, 0, obj.key, "", 0, "", 0))
				} else if obj.has && ctx.tracked[obj.key] {
					*outp = append(*outp, emit(ikUse, line, obj.disp, "", 0, obj.key, "", 0, "", 0))
				}
			}
		}
	}
	// `up.reset(p)`: the owner TAKES a tracked raw p (its obligation is discharged into the owner,
	// whose destructor releases it) — freeing p afterwards is FREE_AFTER_MOVE. Handled here in
	// full so the positional arg loop does not also read p as passed to an uncontracted "reset".
	{
		mc := memberCallOn(call)
		if mc.has && mc.meth == "reset" && has(ctx.raiiVars, mc.key) {
			// `up.reset(p)` / `up.reset()`: the owner RELEASES its current resource (a borrow taken
			// from it — `q = up.get()` — dangles: its use is USE_AFTER_FREE) and, with an argument,
			// takes p — moved out of its own origin and re-pointed as a borrow of the owner.
			*outp = append(*outp, emit(ikUse, line, mc.disp, "", 0, mc.key, "", 0, "", 0))
			*outp = append(*outp, emit(ikFree, line, mc.disp, "", 0, mc.key, "", 0, "", 0))
			*outp = append(*outp, emit(ikRaiiAlloc, line, mc.disp, ctx.raiiVars[mc.key], 0, mc.key, "", 0, "", 0))
			rk := collectChildren(call)
			for ai, end_ := 1, len(rk); ai < end_; ai++ {
				arg := ownerRef(rk[ai])
				if !arg.has {
					continue
				}
				ctx.moveOwner(arg.key, arg.disp, line, outp)
				if !has(ctx.raiiVars, arg.key) && !has(ctx.structOwnerVars, arg.key) && ctx.tracked[arg.key] {
					*outp = append(*outp, emit(ikInterior, line, arg.disp, mc.disp, 0, arg.key, mc.key, 0, "", 0))
				}
			}
			return
		}
	}
	{
		if has(containerAdders, clang.Spelling(call)) {
			// `v.push_back(p)` / `v.insert(it, n, p)` on a STANDARD container: the container now holds
			// the owned pointer — its obligation moves to the container's element slot. A container of
			// raw pointers frees nothing when it dies, so a local one still holding it at scope exit is
			// a LEAK; passing the container on carries the element across that boundary (the struct
			// channel), and reading an element back aliases the slot.
			mk := collectChildren(call)
			if len(mk) >= 1 && clang.Clang_getCursorKind(unwrap(mk[0])) == clang.CkMemberRefExpr {
				objs := collectChildren(unwrap(mk[0]))
				if len(objs) >= 1 {
					slot := ctx.containerSlot(objs[0])
					base := ownerRef(objs[0])
					if slot.has {
						stored := false
						for ai, end_ := 1, len(mk); ai < end_; ai++ {
							a := unwrap(mk[ai])
							if clang.Clang_getCursorKind(a) != clang.CkDeclRefExpr {
								continue
							}
							k := clang.ReferencedUsr(a)
							if !ctx.tracked[k] || ctx.isCopied(k) {
								continue
							}
							isLocal := has(ctx.localVars, base.key)
							var t10_ int
							if isLocal {
								t10_ = 1
							} else {
								t10_ = 0
							}
							*outp = append(*outp, emit(ikFieldStore, line, clang.Spelling(a), slot.disp, t10_, k, slot.key, 0, base.key, 0))
							put(&ctx.tracked, slot.key, true)
							put(&ctx.slotRes, slot.key, resourceFor(&ctx.declared, clang.Spelling(a), line, -1, ""))
							if isLocal {
								incl(&ctx.fieldBaseVars, base.key)
							}
							stored = true
						}
						if stored {
							return
						}
					}
				}
			}
		}
	}
ownerSwapBlock375:
	for {
		// `p.swap(q)` / `std::swap(p, q)`: each owner holds what the other did, and both still release.
		// Not where a raw pointer into one was handed on, which now leads into the other.
		if clang.Spelling(call) != "swap" || !callsStd(call) {
			break ownerSwapBlock375
		}
		parts := collectChildren(call)
		var both []tKeyDisp
		mc := memberCallOn(call)
		if mc.has {
			both = append(both, tKeyDisp{mc.key, mc.disp})
		}
		for i, end_ := 1, len(parts); i < end_; i++ {
			r := ownerRef(parts[i])
			if r.has {
				both = append(both, tKeyDisp{r.key, r.disp})
			}
		}
		if len(both) != 2 {
			break ownerSwapBlock375
		}
		for _, o := range both {
			if !slices.Contains([]string{"unique_ptr", "shared_ptr"}, ctx.raiiVars[o.key]) || has(ctx.rawHandedOut, o.key) {
				break ownerSwapBlock375
			}
		}
		for _, o := range both {
			*outp = append(*outp, emit(ikUse, line, o.disp, "", 0, o.key, "", 0, "", 0))
		}
		return
	}
	// children: [callee-ref, arg0, arg1, ...] — index args positionally so an
	// `@frees(N)` contract maps to the right argument even past non-pointer args. A constructor
	// call has no callee child: every child is an argument, so a place is kept for the callee and
	// the first argument is looked at like any other (it was skipped, and an owned pointer handed
	// to a constructor crossed the boundary unseen).
	kids := collectChildren(call)
	ctorCall := clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(call)) == clang.CkConstructor
	if ctorCall {
		kids = slices.Insert(kids, 0, clang.Clang_getNullCursor())
	}
	// The first child is the callee for an ordinary call, but it is an OPERAND where the call is
	// written with an operator or on an object: the left operand of an overloaded operator
	// (`std::cout << *a << "\n"` — the outer `<<` has `std::cout << *a` there) and the object of a
	// member call (`make(p).run()`). A call inside it runs before this one and is lowered like any
	// other; a plain callee reference holds none.
	if len(kids) > 0 && !ctorCall {
		// (a constructor call has no callee child at all — `std::string t = s` is a call whose only
		// child is `s`.) The object a member function is called on directly is handled above.
		first := unwrap(kids[0])
		onObject := clang.Clang_getCursorKind(first) == clang.CkMemberRefExpr && func() bool {
			{
				inner := collectChildren(first)
				return len(inner) >= 1 && clang.Clang_getCursorKind(unwrap(inner[0])) == clang.CkDeclRefExpr
			}
		}()
		if !onObject {
			ctx.lowerExprCalls(kids[0], outp)
			if clang.Clang_getCursorKind(first) == clang.CkMemberRefExpr {
				ctx.lowerDiscarded(first, outp)
			}
		}
	}
	wasFilling := ctx.fillingContainer
	if !ctorCall {
		ctx.fillingContainer = has(containerAdders, clang.Spelling(call)) && callsStd(call)
	}
	defer func() {
		ctx.fillingContainer = wasFilling
	}()
	// The owned `nm` is argument `ai`: what the callee declares about that parameter happens to it.
	// the callee's signature declares it frees this argument (b="" => the
	// deallocator-name check is skipped: the free happens inside the callee)
	// `@moves`: the callee takes ownership (channel send / thread handoff) —
	// the arg is moved out, so using it afterwards is use-after-move.
	// `@adopts`: a consumer takes over the RELEASE while the object stays valid — the
	// container hand-off. Reading the value afterwards is ordinary C, so this is not a move.
	// `@borrows`: the callee declares it only borrows this arg — a safe use that
	// neither takes ownership nor escapes (so it is not an UNCONTRACTED_ESCAPE).
	// a declared deallocator (or builtin free); carry the callee so the engine
	// can check it matches the resource's declared `free:`.
	// a known-safe libc borrow (read / write / format) — a plain use.
	// a standard-library constructor that only reads what it is given (`std::string(p)` copies
	// the characters): a plain use, the caller still owns it
	// an UNCONTRACTED boundary: this callee declares no @frees / @borrows /
	// @moves contract and is not a known-safe borrow. Don't silently infer a
	// borrow — if the arg is owned here, the engine reports UNCONTRACTED_ESCAPE
	// (default-red) so the developer declares the contract / region / @unsafe.
	// Still carries the use semantics (use-after-free etc.) via ikEscapeCall.
	// bKey carries the callee's parameter name (which param needs a contract),
	// off carries its 0-based position, for a precise "where / what" message.
	// If the callee's VISIBLE body frees this arg, use ikEscapeCallFrees so the
	// engine can hint at a possible later double-free (still uncontracted = red).
loop380:
	for ai, end_ := 1, len(kids); ai < end_; ai++ {
		a := unwrap(kids[ai])
		// a share of a `@refcounted` object
		if ctx.rcSkipsArgument(kids[ai]) {
			continue
		}
		{
			// a followed class-type value handed to a call is READ by it — by reference or as
			// a copy; nothing of it passes to the callee unless the argument is `std::move(v)`
			r := ownerRef(kids[ai])
			if r.has && (ctx.raiiVars[r.key] == movedValueType || ctx.isCopied(r.key) && callsStd(call)) {
				*outp = append(*outp, emit(ikUse, line, r.disp, "", 0, r.key, "", 0, "", 0))
				continue loop380
			}
		}
		if clang.Clang_getCursorKind(a) != clang.CkDeclRefExpr && len(ctx.lambdaMemOp) > 0 {
			// A closure converted on its way in - to a `std::function` parameter, say. How the
			// conversion is spelled in the AST is the standard library's business; what matters is
			// that the closure is inside it.
			var namesClosure func(ctx *fnCtx, c clang.CXCursor) bool
			namesClosure = func(ctx *fnCtx, c clang.CXCursor) bool {

				if clang.Clang_getCursorKind(c) == clang.CkLambdaExpr {
					return false
				}
				if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr && has(ctx.lambdaMemOp, clang.ReferencedUsr(c)) {
					return true
				}
				for _, k := range collectChildren(c) {
					if namesClosure(ctx, k) {
						return true
					}
				}
				return false
			}
			if namesClosure(ctx, kids[ai]) {
				*outp = append(*outp, emit(ikUnsupportedConstruct, line, "lambda handed to '"+callee+"'", "", 0, "", "", 0, "", 0))
				continue
			}
		}
		// declared arg effect, if any — through a function pointer, the effect its declared
		// `@calls` targets unanimously give (the pointer's own name has no contract)
		var ci tHasInstrAccessor
		if ind.isIndirect {
			ci = ctx.indirectArgContract(ind.usr, ai-1)
		} else {
			ci = ctx.argContract(callee, ai-1)
		}
		// `std::move(v)` passed directly: `v` is moved out here (later use = USE_AFTER_MOVE, a
		// second move = DOUBLE_MOVE). Only a tracked (e.g. `@raii`) operand is moved.
		{
			sm := stdMoveOperand(a)
			if sm.has && (has(ctx.structOwnerVars, sm.key) || ctx.tracked[sm.key]) {
				ctx.moveOwner(sm.key, sm.disp, line, outp)
				note(ckContracted)
				continue loop380
			}
		}
		if clang.Clang_getCursorKind(a) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(a)) == clang.CkConstructor {
			// A by-value class argument materialised from an rvalue — `consume(std::move(l0))` — is
			// wrapped in a move-CONSTRUCTOR call. libclang reports it as a CallExpr spelled with the
			// class name whose children are ALL arguments (no callee-ref child), so the positional
			// loop, which skips child 0 as the callee, never saw its only argument: the `std::move`
			// inside stayed invisible and the owner read as still "owned" after the move. Look through
			// the wrapper: each `std::move(v)` argument moves `v` out here.
			moved := false
			for _, ck := range collectChildren(a) {
				sm := stdMoveOperand(ck)
				if sm.has && (has(ctx.structOwnerVars, sm.key) || ctx.tracked[sm.key]) {
					ctx.moveOwner(sm.key, sm.disp, line, outp)
					note(ckContracted)
					moved = true
				}
			}
			if moved {
				continue
			}
			// A by-value COPY of an object (`sink(v)` where the parameter is `std::vector<T> v`) is the
			// same wrapper around a plain lvalue: the contract on that parameter applies to the object
			// copied from — its element slot / owner fields cross the boundary, exactly as for a
			// by-value struct argument. Look through to it and let the ordinary handling below run.
			ctorArgs := collectChildren(a)
			if len(ctorArgs) == 1 {
				inner := unwrap(ctorArgs[0])
				// an argument of another type is CONVERTED by the constructor (`submit(p)` building the
				// parameter's `Host` from a `char *`): it is handed to that constructor, as when written
				// `submit(Host(p))`, not copied
				if clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(inner))) != clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(a))) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(inner)).Kind == clang.TyPointer {
					ctx.lowerCall(a, clang.StartLine(a), outp)
					continue
				}
				if clang.Clang_getCursorKind(inner) == clang.CkDeclRefExpr || clang.Clang_getCursorKind(inner) == clang.CkMemberRefExpr {
					a = inner
				}
			}
		}
		// Every ACCESSOR contract on this argument beyond the one the ladder applies (a destructor
		// that declares the node AND its owned fields). Each binds the caller's matching slot, so the
		// release the callee performs discharges the obligation here rather than leaving it to read
		// as a leak at the call that satisfies it.
		if !ind.isIndirect && clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
			argKey := clang.ReferencedUsr(a)
			for _, el12_ := range ctx.extraAccessorContracts(callee, ai-1) {
				instr := el12_.instr
				accessor := el12_.accessor
				slotKey := argKey + "::" + accessor
				if !ctx.tracked[slotKey] {
					continue
				}
				var t13_ string
				if accessor == "*" {
					t13_ = ""
				} else {
					if strings.HasPrefix(accessor, "[") {
						t13_ = ""
					} else {
						t13_ = "->"
					}
				}
				slotDisp := clang.Spelling(a) + t13_ + accessor
				var t14_ string
				if accessor == "*" {
					t14_ = "*" + clang.Spelling(a)
				} else {
					t14_ = slotDisp
				}
				*outp = append(*outp, emit(instr, line, t14_, "", 0, slotKey, "", 0, "", 0))
			}
		}
		// LIBRARY SEAM as an argument. `f(up.get())` passes a BORROW: an interior alias of the owner —
		// a callee that frees it frees what the owner still releases (FREE_INTERIOR), anything else
		// is a use. `f(up.release())` passes OWNERSHIP: the owner relinquishes and the raw resource
		// needs a receiver that frees / moves it — a borrower leaves it unowned (LEAK), an
		// uncontracted callee is the usual default-red boundary. Both use a synthetic key for the
		// temporary, so the ordinary contract dispatch applies unchanged.
		{
			mc := memberCallOn(a)
			if mc.has && has(ctx.raiiVars, mc.key) {
				ok := mc.key
				od := mc.disp
				// the seam USES the handle (moved = UAM)
				*outp = append(*outp, emit(ikUse, line, od, "", 0, ok, "", 0, "", 0))
				if mc.meth == "get" {
					incl(&ctx.rawHandedOut, ok)
					syn := ok + "::get()"
					*outp = append(*outp, emit(ikInterior, line, od+".get()", od, 0, syn, ok, 0, "", 0))
					if ci.has && ci.instr == ikFree || has(ctx.deallocators, callee) {
						*outp = append(*outp, emit(ikFree, line, od+".get()", "", 0, syn, "", 0, "", 0))
						note(ckContracted)
					} else {
						note(ckKnown)
					}
					continue loop380
				}
				if mc.meth == "release" {
					*outp = append(*outp, emit(ikMove, line, od, "", 0, ok, "", 0, "", 0))
					syn := ok + "::release()"
					disp := od + ".release()"
					ctx.ensureReleasedResource()
					*outp = append(*outp, emit(ikAlloc, line, disp, releasedResName, 0, syn, "", 0, "", 0))
					if ctorCall && has(ctx.raiiTypes, clang.Spelling(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(call)))) {
						// `P(p.release())`: another owner takes it
						*outp = append(*outp, emit(ikMove, line, disp, "", 0, syn, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikFree {
						*outp = append(*outp, emit(ikFree, line, disp, "", 0, syn, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikMove {
						*outp = append(*outp, emit(ikMove, line, disp, "", 0, syn, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikUse {
						*outp = append(*outp, emit(ikUse, line, disp, "", 0, syn, "", 0, "", 0))
						note(ckContracted)
					} else if has(ctx.deallocators, callee) {
						*outp = append(*outp, emit(ikFree, line, disp, callee, 0, syn, "", 0, "", 0))
						note(ckKnown)
					} else {
						*outp = append(*outp, emit(ikEscapeCall, line, disp, callee, ai-1, syn, ctx.calleeParamName(callee, ai-1), 0, "", 0))
						note(ckUncontracted)
					}
					continue loop380
				}
			}
		}
		if clang.Clang_getCursorKind(a) == clang.CkConditionalOperator {
			// `take(c ? p : q)` is `if (c) take(p); else take(q);`
			taken := ctorCall && has(ctx.raiiTypes, clang.Spelling(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(call))))
			var eachSide func(ctx *fnCtx, e clang.CXCursor, outp *[]*stmt)
			eachSide = func(ctx *fnCtx, e clang.CXCursor, outp *[]*stmt) {

				v := unwrap(e)
				parts := collectChildren(v)
				if clang.Clang_getCursorKind(v) == clang.CkConditionalOperator && len(parts) == 3 {
					ctx.lowerExprCalls(parts[0], outp)
					s := &stmt{line: clang.StartLine(v), kind: stIf}
					ctx.parseNullCond(parts[0], s)
					ctx.parsePredCond(parts[0], s)
					eachSide(ctx, parts[1], &s.thenBody)
					eachSide(ctx, parts[2], &s.elseBody)
					if len(s.thenBody)+len(s.elseBody) > 0 {
						*outp = append(*outp, s)
					}
					return
				}
				t := ctx.lowerTemporary(v, outp, false)
				if len(t.key) == 0 {
					r := ownerRef(v)
					isPointer := clang.Clang_getCanonicalType(clang.Clang_getCursorType(v)).Kind == clang.TyPointer
					if r.has && isPointer && ctx.tracked[r.key] {
						t = tKeyDisp{r.key, r.disp}
					}
				}
				if len(t.key) == 0 {
					ctx.lowerExprCalls(v, outp)
				} else if taken {
					*outp = append(*outp, emit(ikMove, line, t.disp, "", 0, t.key, "", 0, "", 0))
				} else {
					if ci.has && ci.instr == ikFree {
						*outp = append(*outp, emit(ikFree, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikMove {
						*outp = append(*outp, emit(ikMove, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikAdopt {
						*outp = append(*outp, emit(ikAdopt, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckContracted)
					} else if ci.has && ci.instr == ikUse {
						*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckContracted)
					} else if has(ctx.deallocators, callee) {
						*outp = append(*outp, emit(ikFree, line, t.disp, callee, 0, t.key, "", 0, "", 0))
						note(ckKnown)
					} else if isMove {
						*outp = append(*outp, emit(ikMove, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckKnown)
					} else if has(knownBorrowFns, callee) {
						*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckKnown)
					} else if ctorCall && stdReads(clang.Clang_getCursorReferenced(call), ai-1) {
						*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
						note(ckKnown)
					} else {
						visiblyFrees := has(ctx.bodyFreesParam[callee], ai-1)
						var t15_ instrKind
						if visiblyFrees {
							t15_ = ikEscapeCallFrees
						} else {
							t15_ = ikEscapeCall
						}
						*outp = append(*outp, emit(t15_, line, t.disp, callee, ai-1, t.key, ctx.calleeParamName(callee, ai-1), 0, "", 0))
						note(ckUncontracted)
					}
				}
			}
			eachSide(ctx, a, outp)
			continue
		}
		if ctorCall && !ci.has && clang.Clang_getCanonicalType(clang.Clang_getCursorType(a)).Kind == clang.TyPointer && has(ctx.raiiTypes, clang.Spelling(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(call)))) {
			// `P(q)`: the owner built here takes the object `q` points to. In a container it lives on,
			// and `q` still leads to it; anywhere else it is gone once the expression is done with it.
			r := ownerRef(a)
			if r.has && ctx.tracked[r.key] {
				var t16_ instrKind
				if ctx.fillingContainer {
					t16_ = ikAdopt
				} else {
					t16_ = ikMove
				}
				*outp = append(*outp, emit(t16_, line, r.disp, "", 0, r.key, "", 0, "", 0))
				note(ckContracted)
				continue
			}
		}
	temporaryBlock387:
		for {
			// `look(malloc(n))`: nothing names the block but this argument, and it is handed over like
			// one held in a variable. An owner class built from it takes it.
			if ctorCall && has(ctx.raiiTypes, clang.Spelling(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(call)))) {
				break temporaryBlock387
			}
			t := ctx.lowerTemporary(a, outp, false)
			if len(t.key) == 0 && clang.Clang_getCursorKind(a) == clang.CkCallExpr && slices.Contains(returnFirstArg, clang.Spelling(a)) {
				// `keep(strcpy(p, s))` hands over p
				ctx.lowerCall(a, clang.StartLine(a), outp)
				t = ctx.handedBack(a)
				if len(t.key) == 0 {
					continue loop380
				}
			}
			if len(t.key) == 0 {
				break temporaryBlock387
			}
			if ci.has && ci.instr == ikFree {
				*outp = append(*outp, emit(ikFree, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckContracted)
			} else if ci.has && ci.instr == ikMove {
				*outp = append(*outp, emit(ikMove, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckContracted)
			} else if ci.has && ci.instr == ikAdopt {
				*outp = append(*outp, emit(ikAdopt, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckContracted)
			} else if ci.has && ci.instr == ikUse {
				*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckContracted)
			} else if has(ctx.deallocators, callee) {
				*outp = append(*outp, emit(ikFree, line, t.disp, callee, 0, t.key, "", 0, "", 0))
				note(ckKnown)
			} else if isMove {
				*outp = append(*outp, emit(ikMove, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckKnown)
			} else if has(knownBorrowFns, callee) {
				*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckKnown)
			} else if ctorCall && stdReads(clang.Clang_getCursorReferenced(call), ai-1) {
				*outp = append(*outp, emit(ikUse, line, t.disp, "", 0, t.key, "", 0, "", 0))
				note(ckKnown)
			} else {
				visiblyFrees := has(ctx.bodyFreesParam[callee], ai-1)
				var t17_ instrKind
				if visiblyFrees {
					t17_ = ikEscapeCallFrees
				} else {
					t17_ = ikEscapeCall
				}
				*outp = append(*outp, emit(t17_, line, t.disp, callee, ai-1, t.key, ctx.calleeParamName(callee, ai-1), 0, "", 0))
				note(ckUncontracted)
			}
			continue loop380
		}
		if clang.Clang_getCursorKind(a) == clang.CkCallExpr {
			// a nested call argument, e.g. `print(eval(e))` — analyze it too, so the
			// inner call's own argument uses / contracts aren't lost.
			ctx.lowerCall(a, clang.StartLine(a), outp)
			continue
		}
		if int(clang.Clang_getCursorKind(a)) == 128 || clang.Clang_getCursorKind(a) == clang.CkInitListExpr {
			// a temporary built for the parameter, `submit(Host(p))` / `submit({p})`: what it is
			// built from is handed to its constructor, a call like any other
			ctx.lowerExprCalls(a, outp)
			continue
		}
		if clang.Clang_getCursorKind(a) == clang.CkMemberRefExpr || clang.Clang_getCursorKind(a) == clang.CkArraySubscriptExpr && ctx.tracked[fieldPath(a).key] {
			// a one-level field path `base->field` (or a tracked constant element `arr[2]`) argument: free / move / use it through
			// the tracked field path (double-free / UAF detection through the field).
			tmpTuple := fieldPath(a)
			fk := tmpTuple.key
			fd := tmpTuple.disp
			if len(fk) > 0 && ctx.tracked[fk] {
				if ci.has && ci.instr == ikFree {
					*outp = append(*outp, emit(ikFree, line, fd, "", 0, fk, "", 0, "", 0))
				} else if has(ctx.deallocators, callee) {
					*outp = append(*outp, emit(ikFree, line, fd, callee, 0, fk, "", 0, "", 0))
				} else if ci.has && ci.instr == ikMove {
					*outp = append(*outp, emit(ikMove, line, fd, "", 0, fk, "", 0, "", 0))
				} else if ci.has && ci.instr == ikAdopt {
					*outp = append(*outp, emit(ikAdopt, line, fd, "", 0, fk, "", 0, "", 0))
				} else {
					*outp = append(*outp, emit(ikUse, line, fd, "", 0, fk, "", 0, "", 0))
				}
			} else if ci.has && ci.instr == ikFree || has(ctx.deallocators, callee) && len(kids) == 2 {
				// A RELEASE through a field path nothing here owns — `free(p->buf)` on a parameter, the
				// field form of UNCONTRACTED_RELEASE. It used to fall out of this branch silently, so a
				// function that frees part of a struct it was handed said nothing at all. Declaring
				// `@frees(p.buf)` seeds the slot above and makes the release checkable.
				//
				// Which ARGUMENT a release frees is only known from a `@frees` contract or from the
				// one-argument shape (`free(x)`, `DestroyFoo(x)`). A multi-argument deallocator —
				// zlib's `zfree(opaque, address)` — also passes a context pointer that it does NOT
				// free, and the field path of one of those is not a release to report. Those stay on
				// the tracked-origin path above, which tells the two apart by what the caller owns.
				*outp = append(*outp, emit(ikUnaccountedFree, line, fd, "", 0, "", "", 0, "", 0))
				note(ckKnown)
			}
			continue
		}
		var co tHasAccessor
		if ind.isIndirect {
			co = tHasAccessor{false, ""}
		} else {
			co = ctx.argContractOf(callee, ai-1, ikOwnsOut)
		}
		if co.has {
			// `source(&data)` with `@owns(*p)`, or `source(data)` with `@owns(p)` on a `T*&` reference
			// parameter: the callee allocates a fresh owned object INTO the argument — the caller now
			// owns `data`, as if it had called the allocator itself (a declared resource via `@mem`
			// above the call, else default-red UNKNOWN_RESOURCE). The out-parameter SOURCE form.
			target := a
			shape_ := false
			if co.accessor == "*" {
				if clang.Clang_getCursorKind(a) == clang.CkUnaryOperator && ctx.firstTokenSpelling(a) == "&" {
					inner := collectChildren(a)
					if len(inner) >= 1 {
						target = unwrap(inner[0])
						shape_ = true
					}
				} else if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && has(ctx.addrOf, clang.ReferencedUsr(a)) {
					// `source(pp)` where `pp = &data` (addrOf): the pointee is `data` (Juliet 64: `void *`)
					at := ctx.addrOf[clang.ReferencedUsr(a)]
					*outp = append(*outp, emit(ikAlloc, line, at.disp, resourceFor(&ctx.declared, at.disp, line, -1, ""), 0, at.key, "", 0, "", 0))
					put(&ctx.tracked, at.key, true)
					if ctx.argContractOf(callee, ai-1, ikFree).has && ctx.argContractOf(callee, ai-1, ikFree).accessor == "*" {
						*outp = append(*outp, emit(ikFree, line, at.disp, "", 0, at.key, "", 0, "", 0))
					}
					note(ckContracted)
					continue
				}
			} else if len(co.accessor) == 0 {
				shape_ = true
			}
			if shape_ && clang.Clang_getCursorKind(target) == clang.CkDeclRefExpr {
				tk := clang.ReferencedUsr(target)
				// a throwing source assigns nothing: its unwinding exit precedes the new obligation
				if !ctx.throwEmitted && ctx.mayThrow(call) {
					*outp = append(*outp, emit(ikMayThrow, line, clang.Spelling(call), "", 0, "", "", 0, "", 0))
					ctx.throwEmitted = true
				}
				ctx.emitLongjmp(call, line, outp)
				*outp = append(*outp, emit(ikAlloc, line, clang.Spelling(target), resourceFor(&ctx.declared, clang.Spelling(target), line, -1, ""), 0, tk, "", 0, "", 0))
				put(&ctx.tracked, tk, true)
				// ... and ALSO declared `@frees` on the same parameter: the source releases what it
				// handed out before returning — the caller receives a dangling pointer (a use of it
				// is USE_AFTER_FREE, a free DOUBLE_FREE).
				if ctx.argContractOf(callee, ai-1, ikFree).accessor == co.accessor && ctx.argContractOf(callee, ai-1, ikFree).has {
					*outp = append(*outp, emit(ikFree, line, clang.Spelling(target), "", 0, tk, "", 0, "", 0))
				}
				note(ckContracted)
				continue
			}
		}
		if ci.has && slices.Contains([]instrKind{ikFree, ikMove, ikUse}, ci.instr) && ci.accessor == "*" && clang.Clang_getCursorKind(a) == clang.CkUnaryOperator && ctx.firstTokenSpelling(a) == "&" {
			// `sink(&data)` where `sink` declares `@frees(*p)` / `@moves(*p)` / `@borrows(*p)`: the
			// callee acts on the POINTEE, so the `&data` argument frees / moves / USES `data` ITSELF
			// (the cross-file `T**` source/sink form). A later/earlier free of `data` is then a
			// DOUBLE_FREE, a read through a `@borrows(*p)` reader after `free(data)` is
			// USE_AFTER_FREE — modular detection across the boundary, no whole-program pass. Only
			// fires for `&<tracked var>`; anything else falls through.
			inner := collectChildren(a)
			if len(inner) >= 1 && clang.Clang_getCursorKind(unwrap(inner[0])) == clang.CkDeclRefExpr {
				iv := unwrap(inner[0])
				vk := clang.ReferencedUsr(iv)
				if ctx.tracked[vk] {
					*outp = append(*outp, emit(ci.instr, line, clang.Spelling(iv), "", 0, vk, "", 0, "", 0))
					note(ckContracted)
					continue
				}
			}
		}
		if ci.has && slices.Contains([]instrKind{ikFree, ikMove, ikUse}, ci.instr) && ci.accessor == "*" && clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && has(ctx.addrOf, clang.ReferencedUsr(a)) {
			// `sink(pp)` where `pp = &data` was recorded (addrOf) — the same pointee form through a
			// pointer VARIABLE (Juliet 64: `void *dataVoidPtr = &data; sink(dataVoidPtr)`)
			at := ctx.addrOf[clang.ReferencedUsr(a)]
			if ctx.tracked[at.key] {
				*outp = append(*outp, emit(ci.instr, line, at.disp, "", 0, at.key, "", 0, "", 0))
				note(ckContracted)
				continue
			}
		}
		if ci.has && ci.instr == ikFree && len(ci.accessor) > 0 && ci.accessor != "*" && clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
			// `sink(myStruct)` where `sink` declares `@frees(p.f)`: the callee frees the FIELD `p.f`, so
			// the struct-var argument transfers ownership of `arg.f`. Free the caller's field path
			// (`<argUSR>::f`) — which `myStruct.f = data` aliased to data's origin (#2) — for modular
			// cross-file struct source/sink detection. Fires only when that field path is tracked here.
			fk := clang.ReferencedUsr(a) + "::" + ci.accessor
			if ctx.tracked[fk] {
				var t19_ string
				if strings.HasPrefix(ci.accessor, "[") {
					t19_ = ""
				} else {
					t19_ = "."
				}
				*outp = append(*outp, emit(ikFree, line, clang.Spelling(a)+t19_+ci.accessor, "", 0, fk, "", 0, "", 0))
				note(ckContracted)
				continue
			}
		}
		{
			// `sink(*dataPtr)` with `dataPtr = &data`: the arg is `data`
			at := ctx.addrStoreTarget(a)
			if at.has && ctx.tracked[at.key] {
				if ci.has && ci.instr == ikFree || has(ctx.deallocators, callee) {
					*outp = append(*outp, emit(ikFree, line, at.disp, "", 0, at.key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikMove {
					*outp = append(*outp, emit(ikMove, line, at.disp, "", 0, at.key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikAdopt {
					*outp = append(*outp, emit(ikAdopt, line, at.disp, "", 0, at.key, "", 0, "", 0))
					note(ckContracted)
				} else {
					*outp = append(*outp, emit(ikUse, line, at.disp, "", 0, at.key, "", 0, "", 0))
					note(ckKnown)
				}
				continue loop380
			}
		}
		{
			// `free(*dataPtr)` / `use(*dataPtr)` where the pointee slot carries a contract: the
			// release the `@frees(*dataPtr)` sink declares, written directly.
			ps := ctx.pointeeSlot(a)
			if len(ps.key) > 0 && ctx.tracked[ps.key] {
				if ci.has && ci.instr == ikFree || has(ctx.deallocators, callee) {
					*outp = append(*outp, emit(ikFree, line, ps.disp, "", 0, ps.key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikMove {
					*outp = append(*outp, emit(ikMove, line, ps.disp, "", 0, ps.key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikAdopt {
					*outp = append(*outp, emit(ikAdopt, line, ps.disp, "", 0, ps.key, "", 0, "", 0))
					note(ckContracted)
				} else {
					*outp = append(*outp, emit(ikUse, line, ps.disp, "", 0, ps.key, "", 0, "", 0))
					note(ckKnown)
				}
				continue loop380
			}
		}
		if clang.Clang_getCursorKind(a) != clang.CkDeclRefExpr {
			// The freed argument is not a plain variable: `free(*dataPtr)` (release through
			// an out-parameter) / `free(arr[i])`. koichiro cannot bind it to a tracked origin,
			// so in covered scope it is an unaccounted release (default-red). A `free(NULL)`
			// / `free(0)` literal is NOT a release of a pointer we lost track of, so only an
			// actual deref / subscript fires (never a literal).
			isRelease := ci.has && ci.instr == ikFree || has(ctx.deallocators, callee)
			isDeref := clang.Clang_getCursorKind(a) == clang.CkUnaryOperator && ctx.firstTokenSpelling(a) == "*"
			isSubscript := clang.Clang_getCursorKind(a) == clang.CkArraySubscriptExpr
			if isRelease && (isDeref || isSubscript) {
				disp := "the freed expression"
				inner := collectChildren(a)
				if len(inner) >= 1 && clang.Clang_getCursorKind(unwrap(inner[0])) == clang.CkDeclRefExpr {
					var t20_ string
					if isDeref {
						t20_ = "*"
					} else {
						t20_ = ""
					}
					disp = t20_ + clang.Spelling(unwrap(inner[0]))
				}
				*outp = append(*outp, emit(ikUnaccountedFree, line, disp, "", 0, "", "", 0, "", 0))
				note(ckKnown)
			}
			continue
		}
		nm := clang.Spelling(a)
		key := clang.ReferencedUsr(a)
		if has(ctx.lambdaMemOp, key) {
			// the callee decides when (and how often) this lambda runs — its allocation / release
			// cannot be placed on any path here
			*outp = append(*outp, emit(ikUnsupportedConstruct, line, "lambda handed to '"+callee+"'", "", 0, "", "", 0, "", 0))
			continue
		}
		if !ctx.tracked[key] && has(ctx.fieldBaseVars, key) {
			// A STRUCT passed BY VALUE whose tracked field paths carry owned origins (`s.buf = data;
			// sink(s)` — the struct channel): every such field crosses the boundary. The contract on
			// the struct parameter applies to each — `@borrows(s)` a read, `@moves(s)` a move,
			// `@frees(s)` a release (`@frees(s.f)` for one field was handled above) — and NO contract
			// is the usual UNCONTRACTED_ESCAPE per field: the callee may take it (default-red, never a
			// silent hand-off of an owned field).
			handled := false
			for _, fk := range sortedKeys(ctx.tracked) {
				tr := ctx.tracked[fk]
				if !tr || !strings.HasPrefix(fk, key+"::") {
					continue
				}
				member := fk[len(key)+2:]
				var t21_ string
				if strings.HasPrefix(member, "[") {
					t21_ = ""
				} else {
					t21_ = "."
				}
				fd := nm + t21_ + member
				if ci.has && ci.instr == ikUse {
					*outp = append(*outp, emit(ikUse, line, fd, "", 0, fk, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikMove {
					*outp = append(*outp, emit(ikMove, line, fd, "", 0, fk, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikAdopt {
					*outp = append(*outp, emit(ikAdopt, line, fd, "", 0, fk, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikFree {
					*outp = append(*outp, emit(ikFree, line, fd, "", 0, fk, "", 0, "", 0))
					note(ckContracted)
				} else {
					*outp = append(*outp, emit(ikEscapeCall, line, fd, callee, ai-1, fk, ctx.calleeParamName(callee, ai-1), 0, "", 0))
					note(ckUncontracted)
				}
				handled = true
			}
			if handled {
				continue
			}
		}
		if !ctx.tracked[key] {
			// A non-tracked pointer being released. Two kinds, both default-red in covered
			// scope: an undeclared incoming parameter (UNCONTRACTED_RELEASE naming @frees /
			// @borrows), or an untracked LOCAL whose provenance koichiro cannot account for
			// (assigned from `*outparam` / a non-@owns factory) -> ikUnaccountedFree. Using /
			// passing either emits nothing (no ownership claim), so a pure reader/forwarder
			// stays non-memory-relevant; only the RELEASE is recorded.
			isRelease := ci.has && ci.instr == ikFree || has(ctx.deallocators, callee)
			if has(ctx.incomingPtrs, key) {
				if ci.has && ci.instr == ikFree {
					*outp = append(*outp, emit(ikFree, line, nm, "", 0, key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikMove {
					// a `@moves` sink takes ownership of this uncontracted param and will release it —
					// NOT a benign forward (that is only `@borrows` / a plain use). This function never
					// declared it owns the param, so handing it to a consumer is an unverifiable ownership
					// transfer: default-red UNCONTRACTED_MOVE (the engine's intake ladder, symmetric to
					// UNCONTRACTED_RELEASE on a free). Records it as an ownership edge so it is coverage-
					// relevant, like the free case.
					*outp = append(*outp, emit(ikMove, line, nm, "", 0, key, "", 0, "", 0))
					note(ckContracted)
				} else if ci.has && ci.instr == ikAdopt {
					*outp = append(*outp, emit(ikAdopt, line, nm, "", 0, key, "", 0, "", 0))
					note(ckContracted)
				} else if has(ctx.deallocators, callee) {
					*outp = append(*outp, emit(ikFree, line, nm, callee, 0, key, "", 0, "", 0))
					note(ckKnown)
				}
			} else if isRelease {
				*outp = append(*outp, emit(ikUnaccountedFree, line, nm, "", 0, key, "", 0, "", 0))
				note(ckKnown)
			}
			continue
		}
		if ci.has && ci.instr == ikFree {
			*outp = append(*outp, emit(ikFree, line, nm, "", 0, key, "", 0, "", 0))
			note(ckContracted)
		} else if ci.has && ci.instr == ikMove {
			*outp = append(*outp, emit(ikMove, line, nm, "", 0, key, "", 0, "", 0))
			note(ckContracted)
		} else if ci.has && ci.instr == ikAdopt {
			*outp = append(*outp, emit(ikAdopt, line, nm, "", 0, key, "", 0, "", 0))
			note(ckContracted)
		} else if ci.has && ci.instr == ikUse {
			*outp = append(*outp, emit(ikUse, line, nm, "", 0, key, "", 0, "", 0))
			note(ckContracted)
		} else if has(ctx.deallocators, callee) {
			*outp = append(*outp, emit(ikFree, line, nm, callee, 0, key, "", 0, "", 0))
			note(ckKnown)
		} else if isMove {
			*outp = append(*outp, emit(ikMove, line, nm, "", 0, key, "", 0, "", 0))
			note(ckKnown)
		} else if has(knownBorrowFns, callee) {
			*outp = append(*outp, emit(ikUse, line, nm, "", 0, key, "", 0, "", 0))
			note(ckKnown)
		} else if ctorCall && stdReads(clang.Clang_getCursorReferenced(call), ai-1) {
			*outp = append(*outp, emit(ikUse, line, nm, "", 0, key, "", 0, "", 0))
			note(ckKnown)
		} else {
			visiblyFrees := has(ctx.bodyFreesParam[callee], ai-1)
			var t22_ instrKind
			if visiblyFrees {
				t22_ = ikEscapeCallFrees
			} else {
				t22_ = ikEscapeCall
			}
			*outp = append(*outp, emit(t22_, line, nm, callee, ai-1, key, ctx.calleeParamName(callee, ai-1), 0, "", 0))
			note(ckUncontracted)
		}
	}
	// Record one ownership-flow edge per call (only if it passed a tracked pointer). A standard-
	// library constructor is the library's own vocabulary, like a libc call: not a body to cover.
	// So is any other function of it that works on its own types only (`s = std::move(t)`).
	if edgeSeen {
		target := calledDecl(call)
		if edgeKind != ckUncontracted && inStd(target) && (ctorCall || ofStdOnly(clang.Usr(target))) {
			edgeKind = ckKnown
		}
		ctx.addCallEdge(call, callee, line, edgeKind)
	}
}

// --- null safety: deref detection + null-condition parsing ------------------

// Does this member access use `->` (a pointer deref) rather than `.`?
func (ctx *fnCtx) hasArrow(c clang.CXCursor) (result bool) {
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	arr := toks
	for i := range int(n) {
		if clang.Clang_getTokenSpelling(ctx.tu, arr[i]) == "->" {
			result = true
			break
		}
	}
	disposeTokens(ctx.tu, toks, n)
	return result
}

func (ctx *fnCtx) derefVar(base clang.CXCursor, line int, outp *[]*stmt) {
	b := unwrap(base)
	if clang.Clang_getCursorKind(b) == clang.CkDeclRefExpr {
		*outp = append(*outp, emit(ikDeref, line, clang.Spelling(b), "", 0, clang.ReferencedUsr(b), "", 0, "", 0))
	}
}

// Flatten a left-associative `A && B && C` into its conjuncts [A, B, C] (in evaluation
// order). A non-`&&` node is itself one conjunct. Used to model `&&` SHORT-CIRCUIT: a
// conjunct's index sinks are only reached when every conjunct to its LEFT held.
func (ctx *fnCtx) flattenAnd(c clang.CXCursor, acc *[]clang.CXCursor) {
	cu := unwrap(c)
	if clang.Clang_getCursorKind(cu) == clang.CkBinaryOperator && ctx.binOperator(cu) == "&&" {
		kids := collectChildren(cu)
		if len(kids) == 2 {
			ctx.flattenAnd(kids[0], acc)
			ctx.flattenAnd(kids[1], acc)
			return
		}
	}
	*acc = append(*acc, c)
}

// A guard conjunct `field != c` (or `c != field`) where `field` carries a declared
// `@invariant(field >= c)`: combined, `field >= c ∧ field != c ⟹ field >= c+1`. Returns
// the lift so a SHORT-CIRCUIT `&&` conjunct evaluated after it sees `field >= c+1`. The
// `!= c` asserts nothing on its own (sound: it only tightens an EXISTING declared bound).
func (ctx *fnCtx) condLowerLift(c clang.CXCursor) (result tHasKeyLifted) {
	cu := unwrap(c)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator || ctx.binOperator(cu) != "!=" {
		return result
	}
	kids := collectChildren(cu)
	if len(kids) != 2 {
		return result
	}
	ll := ctx.parseLinear(kids[0])
	rr := ctx.parseLinear(kids[1])
	var vLin tOkKeyDispOff
	var cLin tOkKeyDispOff
	if ll.ok && len(ll.key) > 0 && rr.ok && len(rr.key) == 0 {
		vLin = ll
		cLin = rr
	} else if rr.ok && len(rr.key) > 0 && ll.ok && len(ll.key) == 0 {
		vLin = rr
		cLin = ll
	} else {
		return result
	}
	// `value + vOff != cConst` -> `value != cConst-vOff`
	neqConst := cLin.off - vLin.off
	if has(ctx.curProtectedLow, vLin.key) && ctx.curProtectedLow[vLin.key].lowConst == neqConst {
		return tHasKeyLifted{true, vLin.key, neqConst + 1}
	}
	return result
}

// Every call: its declared effects (lowerCallCore), THEN — C++ with exceptions on — the
// unwinding exit a callee without a nothrow guarantee may take (ikMayThrow). After the
// effects, so a `@frees` / `@moves` argument is already the callee's (its fate on a throw
// is the callee's own body to answer for) and what the caller still holds is exactly what
// that path loses.
func (ctx *fnCtx) lowerCall(call clang.CXCursor, line int, outp *[]*stmt) {
	ctx.throwEmitted = false
	ctx.lowerCallCore(call, line, outp)
	if !ctx.throwEmitted && ctx.mayThrow(call) {
		*outp = append(*outp, emit(ikMayThrow, line, clang.Spelling(call), "", 0, "", "", 0, "", 0))
	}
	ctx.throwEmitted = false
	// after the effects, as for unwinding
	ctx.emitLongjmp(call, line, outp)
}
