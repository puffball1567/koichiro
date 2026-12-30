package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// A `@owns(*p)` out-parameter that the body never stores into, and never passes to a function
// declared to store into it, hands nothing out: the caller is told to release what it holds.
func (ctx *fnCtx) outParamsHandedOut(body clang.CXCursor, line int, params []tNameKey, outp *[]*stmt) {
	visit := func(c clang.CXCursor, parent clang.CXCursor, client any) clang.CXChildVisitResult {

		w := client.(*tCtxKeyPassedTo)
		if clang.Clang_getCursorKind(c) == clang.CkCallExpr {
			callee := clang.Spelling(c)
			for i := range int(clang.Clang_Cursor_getNumArguments(c)) {
				a := unwrap(clang.Clang_Cursor_getArgument(c, uint32(i)))
				if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && clang.ReferencedUsr(a) == w.key {
					declared_ := false
					for _, el1_ := range get(w.ctx.ownsOut, callee, []tIdxAccessor{}) {
						idx := el1_.idx
						if idx == i {
							declared_ = true
						}
					}
					if declared_ {
						w.passed = true
					} else if len(w.to) == 0 {
						w.to = callee
					}
				}
			}
		}
		return clang.CvrRecurse
	}
	for _, key := range sortedKeys(ctx.ownsOutParams) {
		acc := ctx.ownsOutParams[key]
		if has(ctx.outStored, key) {
			continue
		}
		w := tCtxKeyPassedTo{ctx, key, false, ""}
		visitChildren(body, visit, &w)
		if w.passed {
			continue
		}
		disp := key
		for _, p := range params {
			if p.key == key {
				if acc == "*" {
					disp = "*" + p.name
				} else {
					disp = p.name
				}
			}
		}
		if len(w.to) > 0 {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "it is passed to '"+w.to+"', which declares nothing about storing into it", 2, "", "", 0, disp, 0))
		} else {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "nothing (no path of the function stores into it)", 1, "", "", 0, disp, 0))
		}
	}
}

// outParamsAtEnd uses what `@owns(*p)` out-parameters hold where the function ends: the caller gets it,
// so it must not be released then.
func (ctx *fnCtx) outParamsAtEnd(line int, outp *[]*stmt) {
	for _, key := range sortedKeys(ctx.ownsOutParams) {
		if slot := key + "::*"; ctx.ownsOutParams[key] == "*" && has(ctx.outStored, key) && ctx.tracked[slot] {
			*outp = append(*outp, emit(ikUse, line, "*"+ctx.outNames[key], "", 0, slot, "", 0, "", 0))
		}
	}
}

// The braces in the initialiser of `holder` whose values become its members.
func (ctx *fnCtx) placeInitLists(init_ clang.CXCursor, holder string) {
	u := unwrap(init_)
	if clang.Clang_getCursorKind(u) != clang.CkInitListExpr {
		return
	}
	put(&ctx.initListOf, clang.StartOffset(u), holder)
	for _, ch := range collectChildren(u) {
		ctx.placeInitLists(ch, holder)
	}
}

// Every followed owner an expression dereferences (`*up`, `up->f`, `up[i]`), wherever in it
// that is: under an assignment, in an argument, in an initialiser. `unordered` — the owner is
// also moved into a parameter of the same call, `f(up->n, std::move(up))`: the arguments of a
// call are evaluated in no given order, so the move may come first. (A parameter that is a
// reference takes nothing until the call runs, and a braced list goes from left to right.)
func (ctx *fnCtx) ownerDerefs(c clang.CXCursor, acc *[]ownerDeref) {
	k := clang.Clang_getCursorKind(c)
	if k == clang.CkLambdaExpr {
		return
	}
	kids := collectChildren(c)
	if k != clang.CkCallExpr {
		for _, ch := range kids {
			ctx.ownerDerefs(ch, acc)
		}
		return
	}
	if slices.Contains([]string{"operator*", "operator->", "operator[]"}, clang.Spelling(c)) {
		for _, ch := range kids {
			o := ownerRef(ch)
			if o.has && ctx.tracked[o.key] {
				*acc = append(*acc, ownerDeref{o.key, o.disp, clang.StartLine(c), false})
				break
			}
		}
	}
	var moved []tAtKey
	var found []tAtFirstLast
	for i, ch := range kids {
		first := len(*acc)
		ctx.ownerDerefs(ch, acc)
		found = append(found, tAtFirstLast{i, first, len(*acc)})
		e := unwrap(ch)
		if clang.Clang_getCursorKind(e) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(e)) == clang.CkConstructor {
			for _, arg := range collectChildren(e) {
				sm := stdMoveOperand(arg)
				if sm.has {
					moved = append(moved, tAtKey{i, sm.key})
				}
			}
		}
	}
	if len(moved) > 0 && ctx.cursorTokens(c)[len(ctx.cursorTokens(c))-1] != "}" {
		for _, m := range moved {
			for _, f := range found {
				if f.at == m.at {
					continue
				}
				for i, end_ := f.first, f.last; i < end_; i++ {
					if (*acc)[i].key == m.key {
						(*acc)[i].unordered = true
					}
				}
			}
		}
	}
}

// The owners `c` dereferences are used by the statements from `mark` on, which are what `c` was
// lowered to. Those the lowering has not recorded are entered here.
func (ctx *fnCtx) addOwnerDerefs(c clang.CXCursor, mark int, outp *[]*stmt) {
	var found []ownerDeref
	ctx.ownerDerefs(c, &found)
	for _, d := range found {
		at := mark
		seen := false
		for i, end_ := mark, len(*outp); i < end_; i++ {
			if (*outp)[i].kind != stInstr || (*outp)[i].aKey != d.key {
				continue
			}
			if (*outp)[i].ik == ikUse {
				seen = true
			}
			if slices.Contains([]instrKind{ikMove, ikRaiiMove}, (*outp)[i].ik) {
				if d.unordered {
					at = i + 1
				}
				if d.unordered {
					seen = false
				}
			}
		}
		if !seen {
			*outp = slices.Insert(*outp, at, emit(ikUse, d.line, d.disp, "", 0, d.key, "", 0, "", 0))
		}
	}
}

func (ctx *fnCtx) lowerStmt(c clang.CXCursor, outp *[]*stmt) {
	k := clang.Clang_getCursorKind(c)
	if isExpression(c) && ctx.hasRun(c) {
		return
	}
	// SCOPE (C++, for longjmp): a declaration puts its objects in scope for the rest of the
	// enclosing block; every other statement — a block, a loop, an `if` with an init — ends the
	// scope of whatever was declared inside it.
	ctx.flushPendingLocals()
	scopeMark := len(ctx.liveLocals)
	// LONGJMP: what this statement uses and changes of the locals a jump can leave indeterminate
	var jmpPost []*stmt
	if len(ctx.jmpLocals) > 0 {
		ctx.jmpLocalStmtEvents(c, outp, &jmpPost)
	}
	// REFERENCES: what this statement uses, invalidates and binds of the locals that refer into
	// storage another object manages
	if ctx.refActive {
		ctx.refStmtEvents(c, outp, &jmpPost)
	}
	mark := len(*outp)
	defer func() {
		if ctx.isCpp && ((int(k) == clang.CkDeclStmt || int(k) == clang.CkReturnStmt) || k >= 100 && k < 200 && k != clang.CkConditionalOperator) {
			ctx.addOwnerDerefs(c, mark, outp)
		}
		*outp = append(*outp, jmpPost...)
		if k == clang.CkDeclStmt {
			ctx.flushPendingLocals()
		} else if (!(int(k) == clang.CkLabelStmt || int(k) == clang.CkCaseStmt || int(k) == clang.CkDefaultStmt)) && len(ctx.liveLocals) > scopeMark {
			ctx.pendingLocal = ctx.pendingLocal[:0]
			ctx.liveLocals = ctx.liveLocals[:scopeMark]
		}
	}()
	switch k {
	case clang.CkDeclStmt:
		for _, d := range collectChildren(c) {
			if clang.Clang_getCursorKind(d) == clang.CkVarDecl {
				// an object is in scope once its initializer has run (`T a = f();` — a jump out of f
				// skips nothing of a): the previous declarator of this statement is, this one is not yet
				ctx.flushPendingLocals()
				if clang.HasAutomaticStorage(d) {
					ty := ctx.destructibleType(d)
					if len(ty) > 0 {
						init_ := collectChildren(d)
						if len(init_) > 0 {
							ctx.scanLongjmpCalls(init_[len(init_)-1], outp)
						}
						ctx.pendingLocal = append(ctx.pendingLocal, tNameTypDispLine{clang.Spelling(d), ty, clang.Clang_getTypeSpelling(clang.Clang_getCursorType(d)), clang.StartLine(d)})
					}
				}
				// record stack locals so a later `&d` / `return d` escape is decidable.
				if clang.HasAutomaticStorage(d) {
					incl(&ctx.localVars, clang.Usr(d))
					if clang.IsArrayType(d) {
						incl(&ctx.localArrayVars, clang.Usr(d))
					}
					if clang.IsPointerType(d) {
						incl(&ctx.prog.localPtrVars, clang.Usr(d))
					}
				}
				if ctx.threadScope && ctx.isLocalVar(d) {
					r := recordOf(d)
					if r.found && !r.pointer {
						*outp = append(*outp, emit(ikUnsharedStart, clang.StartLine(d), "", "", 0, clang.Usr(d), "", 0, "", 0))
						init_ := collectChildren(d)
						if len(init_) > 0 {
							ctx.placeInitLists(init_[len(init_)-1], clang.Usr(d))
							if clang.Clang_getCursorKind(unwrap(init_[len(init_)-1])) == clang.CkDeclRefExpr && len(ctx.followed(init_[len(init_)-1])) > 0 {
								*outp = append(*outp, emit(ikUnsharedEnd, clang.StartLine(d), "", "", 2, ctx.followed(init_[len(init_)-1]), clang.Usr(d), 0, "", 0))
							}
						}
					}
					// `struct S d = c;`
					put(&ctx.curLockNames, clang.Spelling(d), clang.Usr(d))
				}
				for _, part := range ctx.trackedUnder(clang.Usr(d) + "::") {
					// a member that a loop releases holds nothing known yet
					*outp = append(*outp, emit(ikRebind, clang.StartLine(d), clang.Spelling(d), "", 0, part, "", 0, "", 0))
				}
				// so `@drains(head)` reaches this handle by name
				put(&ctx.varKeys, clang.Spelling(d), clang.Usr(d))
				// so `@list <Type>` reaches its allocations
				pn := pointeeRecordName(d)
				if len(pn) > 0 {
					put(&ctx.varTypes, clang.Usr(d), pn)
				}
				kids := collectChildren(d)
				if len(kids) > 0 && clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) != clang.CkDeclRefExpr {
					ctx.valueReadsOutsideCalls(kids[len(kids)-1], outp)
				}
				// `auto v = [..]{ ... }` — the body runs at each `v()`, not here: lower it into
				// lambdaBodies and emit nothing at the definition (see the lambdaCall block).
				if len(kids) > 0 && clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) == clang.CkLambdaExpr {
					lam := unwrap(kids[len(kids)-1])
					lb := collectChildren(lam)
					if len(lb) >= 1 {
						l := unwrap(kids[len(kids)-1])
						ctx.lambdaSpans = append(ctx.lambdaSpans, tFirstLast{clang.StartOffset(l), clang.EndOffset(l)})
						put(&ctx.lambdaBodies, clang.Usr(d), ctx.lowerBody([]clang.CXCursor{lb[len(lb)-1]}))
						if ctx.holdsMemoryOp(lam) {
							incl(&ctx.lambdaMemOp, clang.Usr(d))
						}
					}
					continue
				}
				// A C++ REFERENCE local bound to a variable (`char *&dataRef = data;`) IS that variable
				// for its whole lifetime (never reseated): its uses resolve to the referred variable's
				// key (keyAlias) — `dataRef = malloc()` allocates `data`, `q = dataRef` copies it.
				if len(kids) > 0 && strings.Contains(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(d)), "&") && clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) == clang.CkDeclRefExpr {
					put(&clang.KeyAlias, clang.Usr(d), clang.ReferencedUsr(unwrap(kids[len(kids)-1])))
					continue
				}
				// INIT (definite-assignment): a scalar/pointer local declared WITHOUT an initializer is
				// a candidate — its reads are checked until it is definitely assigned. (Its candidacy is
				// implicit: reads are instrumented only for uninitLocals, so no decl marker is needed.)
				if (clang.HasAutomaticStorage(d) && (clang.IsIntegerType(d) || clang.IsPointerType(d))) && !clang.IsArrayType(d) {
					hasInit := len(kids) > 0 && !slices.Contains([]int{clang.CkTypeRef, clang.CkParmDecl}, int(clang.Clang_getCursorKind(kids[len(kids)-1])))
					if !hasInit {
						incl(&ctx.uninitLocals, clang.Usr(d))
					}
				}
				// what the owner fields of `d` have taken over
				var movedIn set[string]
				// RAII (`@raii` class): constructing a local of a declared owner type creates an owned
				// origin its destructor releases at scope exit — the construction IS the allocation, so
				// the ordinary initializer lowering is skipped (ctor arguments are not a pointer store).
				if clang.HasAutomaticStorage(d) && len(ctx.raiiTypes) > 0 {
					tn := ctx.ownerTypeName(d).name
					if has(ctx.raiiTypes, tn) {
						// a throwing factory / `new`
						if len(kids) > 0 {
							ctx.scanMayThrow(kids[len(kids)-1], outp)
						}
						var mvs []tKeyDisp
						if len(kids) > 0 {
							mvs = ctx.ownedOperandsIn(kids[len(kids)-1])
						} else {
							mvs = []tKeyDisp{}
						}
						put(&ctx.tracked, clang.Usr(d), true)
						put(&ctx.raiiVars, clang.Usr(d), tn)
						if len(mvs) > 0 {
							ctx.addOwnerEdge(kids[len(kids)-1], clang.StartLine(d))
						} else if len(kids) > 0 {
							// what the calls in the initializer take
							init_ := unwrap(kids[len(kids)-1])
							if clang.Clang_getCursorKind(init_) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(init_)) == clang.CkConstructor {
								// not the copy itself
								for _, ch := range collectChildren(init_) {
									ctx.lowerExprCalls(ch, outp)
								}
							} else {
								ctx.lowerExprCalls(init_, outp)
							}
						}
						if len(mvs) == 1 && ctx.raiiVars[mvs[0].key] == tn {
							// `T y = std::move(x)` between owners of the same class: the resource stays in
							// view — y holds it now (a borrow taken from x stays valid); only the handle x is
							// moved-from. Not a fresh origin.
							*outp = append(*outp, emit(ikRaiiMove, clang.StartLine(d), mvs[0].disp, clang.Spelling(d), 0, mvs[0].key, clang.Usr(d), 0, "", 0))
							continue
						}
						// what the new owner takes: a RAW handle (`unique_ptr<T> up(p)`) is moved out of its
						// own origin and re-pointed as a BORROW of the new owner (`*p` stays valid; `free(p)`
						// is FREE_INTERIOR — the owner releases it); an owner of another class is moved out.
						for _, mv := range mvs {
							ctx.moveOwner(mv.key, mv.disp, clang.StartLine(d), outp)
						}
						*outp = append(*outp, emit(ikRaiiAlloc, clang.StartLine(d), clang.Spelling(d), tn, 0, clang.Usr(d), "", 0, "", 0))
						for _, mv := range mvs {
							if !has(ctx.raiiVars, mv.key) && !has(ctx.structOwnerVars, mv.key) && ctx.tracked[mv.key] {
								*outp = append(*outp, emit(ikInterior, clang.StartLine(d), mv.disp, clang.Spelling(d), 0, mv.key, clang.Usr(d), 0, "", 0))
							}
						}
						continue
					}
					if has(ctx.structOwnerFields, tn) {
						// a local STRUCT that holds owner fields: each owner field is its own RAII origin,
						// keyed as the field path (`h->p`) and released by the struct's destructor (never a
						// leak). A move-initialisation from another such struct moves every owner field of
						// the source first. The ordinary initializer lowering still runs for call arguments.
						var fields []tKeyDisp
						for _, f := range ctx.structOwnerFields[tn] {
							fk := clang.Usr(d) + "::" + f.name
							put(&ctx.tracked, fk, true)
							put(&ctx.raiiVars, fk, f.cls)
							fields = append(fields, tKeyDisp{fk, clang.Spelling(d) + "->" + f.name})
						}
						put(&ctx.structOwnerVars, clang.Usr(d), slices.Clone(fields))
						var mvs []tKeyDisp
						if len(kids) > 0 {
							mvs = ctx.ownedOperandsIn(kids[len(kids)-1])
						} else {
							mvs = []tKeyDisp{}
						}
						if len(mvs) > 0 {
							ctx.addOwnerEdge(kids[len(kids)-1], clang.StartLine(d))
						}
						if len(mvs) == 1 && has(ctx.structOwnerVars, mvs[0].key) && len(ctx.structOwnerVars[mvs[0].key]) == len(fields) {
							// `Holder g = std::move(h)`: each owner field of h moves into the same field of g —
							// the resources stay in view, only h's handles are moved-from.
							src := slices.Clone(ctx.structOwnerVars[mvs[0].key])
							for i, f := range fields {
								*outp = append(*outp, emit(ikRaiiMove, clang.StartLine(d), src[i].disp, f.disp, 0, src[i].key, f.key, 0, "", 0))
							}
							continue
						}
						from0 := len(*outp)
						for _, mv := range mvs {
							ctx.moveOwner(mv.key, mv.disp, clang.StartLine(d), outp)
						}
						for i, end_ := from0, len(*outp); i < end_; i++ {
							incl(&movedIn, (*outp)[i].aKey)
						}
						for _, f := range fields {
							*outp = append(*outp, emit(ikRaiiAlloc, clang.StartLine(d), f.disp, ctx.raiiVars[f.key], 0, f.key, "", 0, "", 0))
						}
					}
				}
				// initializer is the last expression child, if any
				if len(kids) > 0 {
					init_ := kids[len(kids)-1]
					ik := clang.Clang_getCursorKind(init_)
					if ik != clang.CkParmDecl {
						ctx.inOrder(init_, outp)
						ctx.scanDerefs(init_, outp)
						from0 := len(*outp)
						ctx.lowerAssign(clang.Spelling(d), clang.Usr(d), init_, clang.StartLine(d), outp)
						// what the initialiser moves into the owner fields of `d` was moved out above
						for i := len(*outp) - 1; i >= from0; i-- {
							if (*outp)[i].kind == stInstr && (*outp)[i].ik == ikMove && has(movedIn, (*outp)[i].aKey) {
								*outp = slices.Delete(*outp, i, i+1)
							}
						}
						ctx.lowerInitList(d, init_, outp)
						if slices.Contains([]int{clang.CkUnaryOperator, clang.CkBinaryOperator, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(unwrap(init_)))) {
							ctx.lowerDiscarded(init_, outp)
						}
						if isRecord(d) && !ctx.isCpp && ik != clang.CkInitListExpr {
							ctx.copyMembers(clang.Usr(d), clang.Spelling(d), true, init_, clang.StartLine(d), outp)
						}
						ctx.stepsAfter(init_, outp)
						ctx.scanInvariantWrites(init_, outp)
						if strings.Contains(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(d)), "thread") {
							ctx.threadVar = clang.Usr(d)
						} else {
							ctx.threadVar = ""
						}
						ctx.scanGuarded(init_, outp)
						ctx.threadVar = ""
						ctx.rebindOf(d, init_, true, true, clang.StartLine(d), outp)
						if pointsToData(d) {
							ctx.loadPointer(clang.Usr(d), clang.Spelling(d), init_, clang.StartLine(d), outp)
						}
						// reads of an uninit local in the initializer
						ctx.scanInit(init_, outp)
						ctx.scanVariant(init_, outp)
						if clang.IsIntegerType(d) {
							// SPATIAL: follow scalar-integer dataflow
							ctx.lowerScalarAssign(clang.Spelling(d), clang.Usr(d), init_, clang.StartLine(d), outp, !clang.IsUnsignedInteger(d))
						}
					}
				}
				// a decl-marker annotation (@nullable / @nonnull) on this line -> its IR
				dl := clang.StartLine(d)
				if has(ctx.declMarkers, dl) {
					*outp = append(*outp, emit(ctx.declMarkers[dl], dl, clang.Spelling(d), "", 0, clang.Usr(d), "", 0, "", 0))
				}
			}
		}
	case clang.CkBinaryOperator, clang.CkCompoundAssign:
		op := ctx.binOperator(c)
		// A PROTECTED field's spatial re-taint is DEFERRED until after the invariant maintains check
		// below reads the pre-write guard bound (`len = len + 1` under `if (len < cap)`): the taint
		// clears stale guard bounds, which must happen AFTER, not before, the maintains verification.
		ctx.partsInOrder(c, outp)
		if op != "," {
			ctx.scanDerefs(c, outp)
		}
		var deferFk string
		var deferFd string
		var deferRhs clang.CXCursor
		deferSigned := false
		if op == "=" {
			kids := collectChildren(c)
			if len(kids) == 2 {
				lhs := unwrap(kids[0])
				if isRecord(lhs) && !ctx.isCpp {
					ctx.assignRecord(lhs, kids[1], clang.StartLine(c), outp)
				}
				if len(ctx.ownsOutParams) > 0 {
					ctx.outParamStored(lhs, kids[1], clang.StartLine(c), outp)
				}
				if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr {
					ctx.lowerAssign(clang.Spelling(lhs), clang.ReferencedUsr(lhs), kids[1], clang.StartLine(c), outp)
					if get(ctx.ownsOutParams, clang.ReferencedUsr(lhs), "-") == "" {
						// `data = malloc(...)` on a `@owns(data)` reference parameter: the declared hand-out
						// to the caller — the obligation leaves through the parameter, not a leak here.
						incl(&ctx.prog.escapesLines, clang.StartLine(c))
						*outp = append(*outp, emit(ikEscape, clang.StartLine(c), clang.Spelling(lhs), "", 0, clang.ReferencedUsr(lhs), "", 0, "", 0))
					}
					if clang.IsIntegerType(lhs) {
						// SPATIAL: follow scalar-integer dataflow — AFTER the
						// statement's own sinks, which read the value from before the assignment
						// (`i = tab[i] % 8` indexes with the old `i`)
						deferFk = clang.ReferencedUsr(lhs)
						deferFd = clang.Spelling(lhs)
						deferRhs = kids[1]
						deferSigned = !clang.IsUnsignedInteger(lhs)
					}
				} else if ctx.containerStoreTarget(lhs).has {
					// `m[k] = p` on a STANDARD associative container: the container takes the owned
					// pointer into its element slot, exactly like `v.push_back(p)` (Juliet 74).
					tgt := ctx.containerStoreTarget(lhs)
					rhs := unwrap(kids[1])
					if clang.Clang_getCursorKind(rhs) == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(rhs)] && !ctx.isCopied(clang.ReferencedUsr(rhs)) {
						isLocal := has(ctx.localVars, tgt.baseKey)
						var t3_ int
						if isLocal {
							t3_ = 1
						} else {
							t3_ = 0
						}
						*outp = append(*outp, emit(ikFieldStore, clang.StartLine(c), clang.Spelling(rhs), tgt.slotDisp, t3_, clang.ReferencedUsr(rhs), tgt.slotKey, 0, tgt.baseKey, 0))
						put(&ctx.tracked, tgt.slotKey, true)
						put(&ctx.slotRes, tgt.slotKey, resourceFor(&ctx.declared, clang.Spelling(rhs), clang.StartLine(c), -1, ""))
						if isLocal {
							incl(&ctx.fieldBaseVars, tgt.baseKey)
						}
					} else {
						// `m[k] = new T`
						slot := ctx.lowerSlotAlloc(lhs, rhs, clang.StartLine(c), outp)
						if len(slot.key) > 0 {
							isLocal := has(ctx.localVars, tgt.baseKey)
							var t4_ int
							if isLocal {
								t4_ = 1
							} else {
								t4_ = 0
							}
							*outp = append(*outp, emit(ikFieldStore, clang.StartLine(c), slot.disp, tgt.slotDisp, t4_, slot.key, tgt.slotKey, 0, tgt.baseKey, 0))
							put(&ctx.tracked, tgt.slotKey, true)
							put(&ctx.slotRes, tgt.slotKey, (*outp)[len((*outp))-2].b)
							if isLocal {
								incl(&ctx.fieldBaseVars, tgt.baseKey)
							}
						}
					}
				} else if ctx.addrStoreTarget(lhs).has {
					// `*dataPtr = x` with `dataPtr = &data`: an assignment to the local `data` itself
					at := ctx.addrStoreTarget(lhs)
					ctx.lowerAssign(at.disp, at.key, kids[1], clang.StartLine(c), outp)
				} else {
					tmpTuple := ctx.fieldPath(lhs)
					if tmpTuple.key == "" && ctx.handsOut(lhs) {
						tmpTuple = ctx.pointeeSlot(lhs) // kept like a member of an object of the caller
					}
					fk := tmpTuple.key
					fd := tmpTuple.disp
					rhs := unwrap(kids[1])
					rk := clang.Clang_getCursorKind(rhs)
					// `base->field = realloc(base->field, n)` CONTINUES the field's obligation (realloc
					// extends or moves the SAME buffer) — it is NOT a fresh allocation, so it must not
					// overwrite-leak the field. Only a SELF-realloc is exempt; `field = realloc(other, n)`
					// genuinely orphans the old field buffer (a real leak) and falls through unchanged.
					reallocSelf := false
					// A project's OWN resize (`@allocator … { realloc: ResizeQuantumMemory }`) is a
					// realloc like the builtin — the plain-variable path already treats the two alike.
					// The field path checked the builtin NAME only, so `b->f = ResizeQuantumMemory(b->f,…)`
					// lowered as a FRESH allocation into a field that (per the flow-insensitive tracking)
					// already owned something, and the overwrite rule called the growth a leak of the old
					// buffer. Every hand-rolled grow-in-place on a struct field read that way.
					if len(fk) > 0 && rk == clang.CkCallExpr && (clang.Spelling(rhs) == "realloc" || has(ctx.customRealloc, clang.Spelling(rhs))) {
						rkids := collectChildren(rhs)
						if len(rkids) >= 2 {
							a := unwrap(rkids[1])
							var ak string
							if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
								ak = clang.ReferencedUsr(a)
							} else if clang.Clang_getCursorKind(a) == clang.CkMemberRefExpr {
								ak = ctx.fieldPath(a).key
							} else {
								ak = ""
							}
							reallocSelf = len(ak) > 0 && ak == fk
						}
					}
					if reallocSelf {
						if len(fk) > 0 && ctx.tracked[fk] {
							// `b->field = realloc(b->field, n)`: the field keeps its obligation across the in-place
							// realloc (success path), but the self-assignment hides the OOM failure path — on NULL
							// the only handle to the original field block is overwritten and it leaks. Flag it when
							// the field is tracked here (its origin is known); an untracked / caller-owned field
							// stays deferred (#2). REALLOC_SELF_REASSIGN, same as the plain-variable twin.
							*outp = append(*outp, emit(ikRealloc, clang.StartLine(c), fd, "", 0, fk, "", 0, "", 0))
						}
					} else if len(fk) > 0 && (rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(rhs)) || has(ctx.customAllocRes, clang.Spelling(rhs)))) {
						// `base->field = malloc(...)`: track the field path for double-free / UAF.
						bi := ctx.fieldBase(lhs)
						// ...unless the field IS the declared `link:` of the base's record type. Then this is
						// not a field the base owns, it is the NEXT ELEMENT of the intrusive collection the
						// base is already part of (`cur->next = Acquire(...); cur = cur->next;` — how every
						// hand-built C list grows). The collection's origin already stands for the whole
						// chain and is discharged by its declared `@drains` loop, so appending to it creates
						// no second obligation. Without this the append read as a field the local owned, and
						// every list-building loop leaked once per node.
						baseTy := ctx.varTypes[bi.key]
						isLinkAppend := len(baseTy) > 0 && ctx.listTypes[baseTy] == clang.Spelling(lhs)
						if isLinkAppend {
							// the link still reads as a handle into the collection
							put(&ctx.tracked, fk, true)
						} else {
							var t6_ string
							if rk == clang.CkCallExpr && has(ctx.customAllocRes, clang.Spelling(rhs)) {
								t6_ = ctx.customAllocRes[clang.Spelling(rhs)]
							} else {
								t6_ = resourceFor(&ctx.declared, clang.Spelling(lhs), clang.StartLine(c), -1, "")
							}
							var t7_ int
							if bi.isLocal {
								t7_ = 1
							} else {
								t7_ = 0
							}
							*outp = append(*outp, emit(ikFieldAlloc, clang.StartLine(c), fd, t6_, t7_, fk, "", 0, bi.key, 0))
							put(&ctx.tracked, fk, true)
							if bi.isLocal {
								incl(&ctx.fieldBaseVars, bi.key)
							}
						}
					} else if len(fk) == 0 && ctx.allocatedResource(rhs, "", clang.StartLine(c)).allocates {
						slot := ctx.lowerSlotAlloc(lhs, rhs, clang.StartLine(c), outp)
						if ctx.handsOut(lhs) {
							incl(&ctx.prog.escapesLines, clang.StartLine(c))
						}
						*outp = append(*outp, emit(ikEscape, clang.StartLine(c), slot.disp, "", 0, slot.key, "", 0, "", 0))
					} else if rk == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(rhs)] {
						if len(fk) > 0 {
							// `b->buf = p`: the FIELD takes ownership of the tracked pointer. Re-key the origin
							// to the field so double-free / use-after-free THROUGH `b->buf` is checked (like a
							// direct `b->buf = malloc`), instead of dropping tracking with an advisory.
							bi := ctx.fieldBase(lhs)
							var t8_ int
							if bi.isLocal {
								t8_ = 1
							} else {
								t8_ = 0
							}
							*outp = append(*outp, emit(ikFieldStore, clang.StartLine(c), clang.Spelling(rhs), fd, t8_, clang.ReferencedUsr(rhs), fk, 0, bi.key, 0))
							ctx.declaredMove(rhs, fd, fk, clang.StartLine(c), outp)
							put(&ctx.tracked, fk, true)
							if bi.isLocal {
								incl(&ctx.fieldBaseVars, bi.key)
							}
						} else {
							// stored into a non-field untracked location (`*p` / `arr[i]`) -> escape
							// (not a false leak; the obligation leaves our view -> advisory). Through the
							// pointee of a `@owns(*p)` out-parameter it is the DECLARED hand-out to the caller.
							if ctx.handsOut(lhs) {
								incl(&ctx.prog.escapesLines, clang.StartLine(c))
							}
							*outp = append(*outp, emit(ikEscape, clang.StartLine(c), clang.Spelling(rhs), "", 0, clang.ReferencedUsr(rhs), "", 0, "", 0))
						}
					} else if len(fk) > 0 && canonicalPointer(lhs) && ctx.storeMember(lhs, fk, fd, kids[1], clang.StartLine(c), outp) {
						// a pointer into a followed object, or one that is not followed
					} else if len(fk) > 0 && clang.IsIntegerType(lhs) {
						// SPATIAL: an integer field is reassigned
						// follow the field's scalar dataflow so a guard's validation does not persist
						// stale across `s->len = <untrusted>` (a re-tainted field stays default-red). For a
						// PROTECTED field, defer this until after the maintains check (see above) — UNLESS it
						// is a SELF inc/dec (`len = len ± k`), where the maintains check itself sets the new
						// bound (a re-taint would discard the tightened post-decrement `len < cap`).
						var selfMod bool
						{
							l := ctx.parseLinear(kids[1])
							selfMod = l.ok && l.key == fk
						}
						if (has(ctx.curProtected, fk) || has(ctx.curProtectedLow, fk)) && !selfMod {
							deferFk = fk
							deferFd = fd
							deferRhs = kids[1]
							deferSigned = !clang.IsUnsignedInteger(lhs)
						} else if !has(ctx.curProtected, fk) && !has(ctx.curProtectedLow, fk) {
							deferFk = fk
							deferFd = fd
							deferRhs = kids[1]
							deferSigned = !clang.IsUnsignedInteger(lhs)
						}
					}
				}
			}
		} else {
			// `p += n` / `p -= n` on a tracked pointer advances it -> interior pointer.
			// The step itself was written with the reads.
			if adv := ctx.advancesTrackedPointer(c); len(adv.key) == 0 {
				if clang.Clang_getCursorKind(c) == clang.CkCompoundAssign {
					// ...and a CALL on the right of a compound assignment still passes its arguments across
					// the boundary: `status &= AppendValueToLinkedList(cache, log_info);` hands the object to
					// the container exactly as the plain-statement form does. Without this the escape went
					// unreported and the pointer looked abandoned — a false LEAK, and worse, an ownership
					// hand-off koichiro never asked about (ImageMagick's log.c / locale.c build their caches
					// this way).
					// a REAL `&=` / `+=` …, by kind:
					// an unreadable operator inside a
					for _, kid := range collectChildren(c)[1:] {
						// macro must not land here
						ctx.lowerExprCalls(kid, outp)
					}
				} else if op == "," {
					// A comma at statement level is a sequence: each operand is evaluated, left to right,
					// as if it were a statement of its own (`free(p), p = NULL;`).
					for _, kid := range collectChildren(c) {
						ctx.lowerStmt(kid, outp)
					}
				} else if ctx.holdsMemoryOp(c) {
					// Any other operator at statement level — a comparison, or an operator koichiro could
					// not read — is not lowered here, so an allocation or a release inside it would vanish
					// with it. Refuse it instead.
					*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(c), "expression", "", 0, "", "", 0, "", 0))
				}
			}
		}
		// `*make() = 0;`, `n = make()->n;`
		for _, kid := range collectChildren(c) {
			if slices.Contains([]int{clang.CkUnaryOperator, clang.CkBinaryOperator, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(unwrap(kid)))) {
				ctx.lowerDiscarded(kid, outp)
			}
		}
		if op != "," {
			ctx.stepsAfter(c, outp)
		}
		ctx.scanInvariantWrites(c, outp)
		// the scalar assignment's effect, AFTER its sinks / maintains check
		if len(deferFk) > 0 {
			ctx.lowerScalarAssign(deferFd, deferFk, deferRhs, clang.StartLine(c), outp, deferSigned)
		}
		ctx.scanGuarded(c, outp)
		ctx.scanInit(c, outp)
		ctx.scanVariant(c, outp)
	case clang.CkCStyleCastExpr:
		// `(void) f(p);` — C's way of saying "I am deliberately discarding this result", used on
		// nearly every call in some codebases. The statement was DROPPED whole, so a declared
		// `@frees` on that call never applied and the release that followed read as the only one:
		// a missed double free. The call's effects are lowered exactly as a bare call's; the
		// discard is explicit here, so it is not an UNUSED_MUST_USE.
		inner := unwrap(c)
		ctx.inOrder(inner, outp)
		ctx.scanDerefs(c, outp)
		if clang.Clang_getCursorKind(inner) == clang.CkCallExpr {
			ctx.lowerCall(inner, clang.StartLine(c), outp)
		} else {
			ctx.lowerExprCalls(c, outp)
		}
		ctx.lowerDiscarded(inner, outp)
		ctx.stepsAfter(c, outp)
		ctx.scanInvariantWrites(c, outp)
		ctx.scanGuarded(c, outp)
		ctx.scanInit(c, outp)
		ctx.scanVariant(c, outp)
	case clang.CkCallExpr:
		// a call standing alone as a statement discards its result; if the callee is
		// declared `@must_use`, dropping it is the finding (ignored error code, leaked
		// allocation, …). Nested calls (assigned / returned / passed as args) reach
		// the front-end through lowerAssign / lowerCall, never here, so they're safe.
		if has(ctx.funcFlags, clang.Spelling(c)) {
			*outp = append(*outp, emit(ikMustUse, clang.StartLine(c), clang.Spelling(c), "", 0, "", "", 0, "", 0))
		}
		// the arguments are evaluated before the call takes a lock
		ctx.scanGuarded(c, outp)
		ctx.partsInOrder(c, outp)
		ctx.scanDerefs(c, outp)
		ctx.lowerCall(c, clang.StartLine(c), outp)
		ctx.lowerDiscarded(c, outp)
		ctx.stepsAfter(c, outp)
		ctx.scanInvariantWrites(c, outp)
		ctx.scanInit(c, outp)
		ctx.scanVariant(c, outp)
	case clang.CkReturnStmt:
		ctx.partsInOrder(c, outp)
		ctx.scanDerefs(c, outp)
		ctx.scanInvariantWrites(c, outp)
		ctx.scanGuarded(c, outp)
		if ctx.threadScope {
			for _, v := range collectChildren(c) {
				if pointsToData(unwrap(v)) {
					ctx.usePointer(v, 2, clang.StartLine(c), outp)
				}
				if clang.Clang_getCursorKind(unwrap(v)) == clang.CkDeclRefExpr && has(ctx.threadGiven, clang.ReferencedUsr(unwrap(v))) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(unwrap(v))).Kind == clang.TyPointer {
					*outp = append(*outp, emit(ikLentUse, clang.StartLine(c), clang.Spelling(unwrap(v)), "", 0, clang.ReferencedUsr(unwrap(v)), "", 0, "", 0))
				}
			}
		}
		// the caller gets it while it is lent
		ctx.scanInit(c, outp)
		ctx.scanVariant(c, outp)
		kids := collectChildren(c)
		// a call in the RETURN expression (`return take(p);`, `return check(use(p));`) lowers its
		// argument effects before the exit — otherwise an owned arg it moves/escapes is left owned
		// and FALSE-LEAKs at this very return. The returned VALUE itself is handled below.
		if len(kids) >= 1 {
			ctx.lowerExprCalls(kids[0], outp)
			if slices.Contains([]int{clang.CkUnaryOperator, clang.CkBinaryOperator, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(unwrap(kids[0])))) {
				// `return make()->n;`
				ctx.lowerDiscarded(kids[0], outp)
			}
			if clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkCXXNewExpr && ctx.newMayThrow(unwrap(kids[0])) {
				*outp = append(*outp, emit(ikMayThrow, clang.StartLine(c), "new", "", 0, "", "", 0, "", 0))
			}
		}
		if ctx.curOwnsReturn && len(kids) >= 1 {
			ctx.ownedReturn(kids[0], clang.StartLine(c), outp, "")
		}
		ctx.outParamsAtEnd(clang.StartLine(c), outp)
		if len(kids) >= 1 {
			r := unwrap(kids[0])
			if v, ok := ctx.valueOf(r); ok {
				r = unwrap(v)
			}
			local := ctx.pointsIntoLocal(r)
			if local.yes {
				// returning a pointer into a local: synthesise a localAddr temp and
				// return it so the engine reports DANGLING_RETURN at this line.
				tk := "$ret@" + strconv.Itoa(clang.StartLine(c))
				*outp = append(*outp, emit(ikLocalAddr, clang.StartLine(c), local.disp, "", 0, tk, "", 0, "", 0))
				*outp = append(*outp, emit(ikReturn, clang.StartLine(c), local.disp, "", 0, tk, "", 0, "", 0))
				return
			}
			mc := memberCallOn(r)
			if mc.has && mc.meth == "get" && ctx.raiiVars[mc.key] == "unique_ptr" && callsStd(r) && !ctx.curOwnsReturn && deletesItsObject(unwrap(containerObjectOf(r))) && ctx.ownsAtExit(unwrap(containerObjectOf(r)), c) {
				// `return p.get();` of an owner that ends with the function, and releases the object
				tk := "$ret@" + strconv.Itoa(clang.StartLine(c))
				*outp = append(*outp, emit(ikLocalAddr, clang.StartLine(c), mc.disp+".get()", "", 0, tk, "", 0, "", 0))
				*outp = append(*outp, emit(ikReturn, clang.StartLine(c), mc.disp+".get()", "", 0, tk, "", 0, "", 0))
				return
			}
			g := ctx.handedBack(r)
			// `return strcpy(p, s);` returns p
			if len(g.key) > 0 {
				*outp = append(*outp, emit(ikReturn, clang.StartLine(c), g.disp, "", 0, g.key, "", 0, "", 0))
				return
			}
			if clang.Clang_getCursorKind(r) == clang.CkDeclRefExpr {
				// returning a named tracked pointer: the engine checks it for a freed
				// (dangling) return and discharges the transferred owned obligation.
				key := clang.ReferencedUsr(r)
				if ctx.tracked[key] {
					*outp = append(*outp, emit(ikReturn, clang.StartLine(c), clang.Spelling(r), "", 0, key, "", 0, "", 0))
					return
				}
				if has(ctx.fieldBaseVars, key) {
					// `return b` of a whole struct that owns fields: a self-evident transfer — the
					// container carries its fields' obligations to the caller, so they don't leak (#2b).
					*outp = append(*outp, emit(ikFieldBaseEscape, clang.StartLine(c), clang.Spelling(r), "", 0, key, "", 0, "", 0))
					*outp = append(*outp, emit(ikReturn, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
					return
				}
			}
			if clang.Clang_getCursorKind(r) == clang.CkMemberRefExpr {
				// returning a field path `return b->buf`: the field VALUE transfers to the caller,
				// so discharge the field origin (else it would false-leak at scope exit, #2b). A
				// freed field returned is still a dangling return (checkReturn decides).
				tmpTuple := ctx.fieldPath(r)
				fk := tmpTuple.key
				fd := tmpTuple.disp
				if len(fk) > 0 && ctx.tracked[fk] {
					*outp = append(*outp, emit(ikReturn, clang.StartLine(c), fd, "", 0, fk, "", 0, "", 0))
					return
				}
			}
			if clang.Clang_getCursorKind(r) == clang.CkUnaryOperator && ctx.firstTokenSpelling(r) == "&" {
				// `return &b->member` / `return &b.member` where `b` is a tracked allocation: handing
				// out the address of a MEMBER is how C hands out a handle to the whole block — the
				// public view is the first member and the caller releases the object through that
				// pointer (ImageMagick's XMLTreeRoot behind XMLTreeInfo, GObject, every embedded-struct
				// "inheritance" in C). The block is reachable from what the caller now holds, so this
				// is the same transfer `return b` is, fields included; calling it a leak was wrong.
				kids2 := collectChildren(r)
				if len(kids2) >= 1 {
					m := unwrap(kids2[0])
					if clang.Clang_getCursorKind(m) == clang.CkMemberRefExpr {
						mk := collectChildren(m)
						if len(mk) >= 1 {
							base := unwrap(mk[0])
							if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr {
								bkey := clang.ReferencedUsr(base)
								if ctx.tracked[bkey] {
									// the container's own fields travel with it, exactly as for `return b`
									*outp = append(*outp, emit(ikFieldBaseEscape, clang.StartLine(c), clang.Spelling(base), "", 0, bkey, "", 0, "", 0))
									*outp = append(*outp, emit(ikReturn, clang.StartLine(c), clang.Spelling(base), "", 0, bkey, "", 0, "", 0))
									return
								}
							}
						}
					}
				}
			}
		}
		*outp = append(*outp, emit(ikReturn, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
	case clang.CkUnaryOperator, clang.CkArraySubscriptExpr, clang.CkMemberRefExpr:
		ctx.partsInOrder(c, outp)
		ctx.scanDerefs(c, outp)
		ctx.lowerExprCalls(c, outp)
		ctx.stepsAfter(c, outp)
		ctx.scanInvariantWrites(c, outp)
		ctx.scanGuarded(c, outp)
		ctx.scanInit(c, outp)
		ctx.scanVariant(c, outp)
	case clang.CkCXXDeleteExpr:
		// `delete p` / `delete[] p` -> free of the operand variable, or of a tracked field path
		// (`delete this->data` in a destructor, `delete s.p`, `delete arr[2]`)
		for _, k := range collectChildren(c) {
			a := unwrap(k)
			// Deleting an object through a pointer to a base class whose destructor is not virtual is
			// undefined behaviour: the derived destructor does not run, and whatever it releases leaks.
			// Definite when the object was constructed here as a derived class; when its dynamic type
			// is not in view, unverifiable if the class is a base of any class (default-red).
			cls := classDefOfPointee(a)
			if clang.Clang_Cursor_isNull(cls) == 0 && !hasVirtualDestructor(cls, 0) {
				var dyn string
				if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
					dyn = ctx.newClass[clang.ReferencedUsr(a)]
				} else {
					dyn = ""
				}
				var disp string
				if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
					disp = clang.Spelling(a)
				} else {
					disp = ctx.fieldPath(a).disp
				}
				if len(dyn) > 0 && dyn != clang.Usr(cls) {
					*outp = append(*outp, emit(ikNonVirtualDelete, clang.StartLine(c), disp, clang.Spelling(cls), 1, "", "", 0, "", 0))
				} else if len(dyn) == 0 && has(ctx.baseClasses, clang.Usr(cls)) {
					*outp = append(*outp, emit(ikNonVirtualDelete, clang.StartLine(c), disp, clang.Spelling(cls), 0, "", "", 0, "", 0))
				}
			}
			if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr {
				key := clang.ReferencedUsr(a)
				if ctx.tracked[key] {
					*outp = append(*outp, emit(ikFree, clang.StartLine(c), clang.Spelling(a), "delete", 0, key, "", 0, "", 0))
				} else if has(ctx.incomingPtrs, key) {
					// A release of something koichiro cannot account for is default-red whichever spelling it
					// has. `free(p)` on an untracked operand already lowered to the intake ladder — an
					// undeclared incoming parameter to UNCONTRACTED_RELEASE, any other untracked handle to
					// ikUnaccountedFree — but `delete p` emitted NOTHING, so the engine never saw a release
					// at all and the strongest guarantee in the checker did not apply to half of C++.
					*outp = append(*outp, emit(ikFree, clang.StartLine(c), clang.Spelling(a), "", 0, key, "", 0, "", 0))
				} else if len(key) > 0 {
					*outp = append(*outp, emit(ikUnaccountedFree, clang.StartLine(c), clang.Spelling(a), "", 0, key, "", 0, "", 0))
				}
			} else {
				tmpTuple := ctx.fieldPath(a)
				fk := tmpTuple.key
				fd := tmpTuple.disp
				if len(fk) > 0 && ctx.tracked[fk] {
					*outp = append(*outp, emit(ikFree, clang.StartLine(c), fd, "delete", 0, fk, "", 0, "", 0))
				}
			}
		}
	case clang.CkStmtExpr:
		for _, s := range statementsOf(c) {
			ctx.lowerStmt(s, outp)
		}
	case clang.CkUnexposedExpr, clang.CkParenExpr:
		u := unwrap(c)
		if clang.Clang_getCursorKind(u) != k {
			ctx.lowerStmt(u, outp)
		}
	case clang.CkIfStmt, clang.CkConditionalOperator:
		// `c ? free(p) : keep(p);`: the same three parts
		kids := collectChildren(c)
		// a landing site: its setjmp is modelled here, not refused as a call
		site := ctx.landingSiteAt(clang.StartOffset(c))
		if site >= 0 {
			incl(&ctx.longjmpEmitted, ctx.landingSites[site].callOff)
		} else if len(kids) >= 2 && isExpression(kids[0]) && !ctx.foldCond(kids[0]).known {
			var other *clang.CXCursor
			if len(kids) > 2 {
				other = &kids[2]
			}
			if ctx.splitBranch(kids[0], &kids[1], other, outp) {
				return
			}
		}
		// IfStmt children: [cond, then, (else)]
		if len(kids) >= 1 {
			// derefs in the condition run before the branch
			ctx.inOrder(kids[0], outp)
			ctx.scanDerefs(kids[0], outp)
			ctx.scanGuarded(kids[0], outp)
			// and any call in the condition escapes/contracts its args
			ctx.lowerExprCalls(kids[0], outp)
			ctx.lowerDiscarded(kids[0], outp)
			ctx.stepsAfter(kids[0], outp)
			if ctx.isCpp {
				ctx.addOwnerDerefs(kids[0], mark, outp)
			}
		}
		// Constant-condition fold: `if(1)` / `if(0)` / `if(5==5)` / a `const` flag has
		// a dead branch. Lower ONLY the live branch inline so the impossible path's
		// (non-)free is not analysed — otherwise `if(1){ free(p); }` looks like a leak
		// on the never-taken else path (a false positive on Juliet's flow variants).
		cond := ctx.foldCond(kids[0])
		if cond.known {
			var dead int
			if cond.value != 0 {
				dead = 2
			} else {
				dead = 1
			}
			if dead < len(kids) {
				ctx.deadRanges = append(ctx.deadRanges, tFirstLast{clang.StartOffset(kids[dead]), clang.EndOffset(kids[dead])})
			}
			if cond.value != 0 {
				if len(kids) >= 2 {
					for _, st := range ctx.lowerBody([]clang.CXCursor{kids[1]}) {
						*outp = append(*outp, st)
					}
				}
			} else if len(kids) >= 3 {
				for _, st := range ctx.lowerBody([]clang.CXCursor{kids[2]}) {
					*outp = append(*outp, st)
				}
			}
			return
		}
		s := &stmt{line: clang.StartLine(c), kind: stIf}
		if len(kids) >= 1 {
			ctx.parseNullCond(kids[0], s)
			// CORRELATED BRANCHES: a stable scalar this tests
			ctx.parsePredCond(kids[0], s)
			ctx.collectNonNullFacts(kids[0], s, false)
		}
		if len(kids) >= 1 {
			ctx.fillBounds(kids[0], s)
		}
		if len(kids) >= 1 {
			ctx.fillTagFacts(kids[0], s)
		}
		if len(kids) >= 1 {
			ctx.parseTrylockCond(kids[0], s)
		}
		if len(kids) >= 1 {
			ctx.parsePtrCmpCond(kids[0], s)
		}
		if len(kids) >= 2 {
			s.thenBody = ctx.lowerBody([]clang.CXCursor{kids[1]})
		}
		if len(kids) >= 3 {
			s.elseBody = ctx.lowerBody([]clang.CXCursor{kids[2]})
		}
		if site >= 0 {
			// LANDING SITE: one branch runs when the setjmp first returns, the other each time a
			// longjmp returns into it — lowered again once the whole body has been
			ls := cloneLandingSite(ctx.landingSites[site])
			s.landingId = ls.id
			s.landingThen = ls.thenLands
			var landIdx int
			if ls.thenLands {
				landIdx = 1
			} else {
				landIdx = 2
			}
			rec := landingRec{site: s, siteIdx: site, live: slices.Clone(ctx.liveLocals)}
			var t14_ []clang.CXCursor
			if landIdx < len(kids) {
				t14_ = []clang.CXCursor{kids[landIdx]}
			} else {
				t14_ = []clang.CXCursor{}
			}
			rec.parts = append(rec.parts, tStmtsCaseIdxDual{t14_, -1, false})
			ctx.landingRecs = append(ctx.landingRecs, cloneLandingRec(rec))
		}
		*outp = append(*outp, s)
	case clang.CkSwitchStmt:
		// SwitchStmt children: [cond, body(CompoundStmt)]. Group the body's statements
		// into per-case bodies (a CaseStmt's child begins a group; following siblings
		// append until the next label). Each case — a group and the groups it falls through
		// into — becomes an independent branch.
		kids := collectChildren(c)
		site := ctx.landingSiteAt(clang.StartOffset(c))
		if site >= 0 {
			incl(&ctx.longjmpEmitted, ctx.landingSites[site].callOff)
		}
		if len(kids) >= 1 {
			// derefs in the condition
			ctx.inOrder(kids[0], outp)
			ctx.scanDerefs(kids[0], outp)
			ctx.scanGuarded(kids[0], outp)
			// a call in `switch (f(p))` escapes/contracts its args
			ctx.lowerExprCalls(kids[0], outp)
			ctx.lowerDiscarded(kids[0], outp)
			if ctx.isCpp {
				ctx.addOwnerDerefs(kids[0], mark, outp)
			}
		}
		var bodyCur clang.CXCursor
		hasBody := false
		for _, ch := range kids {
			if clang.Clang_getCursorKind(ch) == clang.CkCompoundStmt {
				bodyCur = ch
				hasBody = true
			}
		}
		if hasBody {
			s := &stmt{line: clang.StartLine(c), kind: stSwitch}
			// TYPE-CONFUSION: the discriminant the switch is on (`switch (n->tag)`), so each
			// `case VALUE:` proves `n->tag == VALUE` in its body.
			if len(kids) >= 1 {
				condc := unwrap(kids[0])
				if clang.Clang_getCursorKind(condc) == clang.CkMemberRefExpr {
					tmpTuple := deepMemberKey(condc)
					k := tmpTuple.key
					d := tmpTuple.disp
					s.switchKey = k
					s.switchDisp = d
				}
				// CORRELATED BRANCHES: a switch on a STABLE scalar constrains every later switch on it.
				// ImageMagick's `AcquireKernelBuiltIn` has two `switch (type)` in a row, and analysing
				// the second without the first left an allocation live on a path that cannot reach it.
				s.switchPredKey = ctx.stablePredKey(condc)
			}
			var groups [][]clang.CXCursor
			var groupVals []int
			var groupIsDefault []bool
			var cur []clang.CXCursor
			// the single const value of the group accumulating
			pendingVal := minInt
			// the group accumulating carries a `default:` label
			pendingDefault := false
			// LANDING SITE: which groups a setjmp's 0 (first return) and non-zero (a longjmp's
			// return) can enter — a label that does not evaluate counts as either
			var groupZero []bool
			var groupOther []bool
			pendingZero := false
			pendingOther := false
			for _, child := range collectChildren(bodyCur) {
				ck := clang.Clang_getCursorKind(child)
				if ck == clang.CkCaseStmt || ck == clang.CkDefaultStmt {
					if ck == clang.CkDefaultStmt {
						s.hasDefault = true
					}
					if len(cur) > 0 {
						groups = append(groups, slices.Clone(cur))
						groupVals = append(groupVals, pendingVal)
						groupIsDefault = append(groupIsDefault, pendingDefault)
						groupZero = append(groupZero, pendingZero)
						groupOther = append(groupOther, pendingOther)
					}
					cur = []clang.CXCursor{}
					pendingDefault = ck == clang.CkDefaultStmt
					pendingZero = false
					pendingOther = false
					// unwrap (possibly nested) labels
					cs := child
					labelCount := 0
					caseVal := minInt
					for clang.Clang_getCursorKind(cs) == clang.CkCaseStmt || clang.Clang_getCursorKind(cs) == clang.CkDefaultStmt {
						if clang.Clang_getCursorKind(cs) == clang.CkCaseStmt {
							labelCount++
							lk := collectChildren(cs)
							if len(lk) >= 1 {
								v := constIntValue(unwrap(lk[0]))
								if v.known {
									caseVal = int(v.value)
								}
								if !v.known || v.value == 0 {
									pendingZero = true
								}
								if !v.known || v.value != 0 {
									pendingOther = true
								}
							}
						}
						cks := collectChildren(cs)
						if len(cks) == 0 {
							break
						}
						// the wrapped statement (value is first)
						cs = cks[len(cks)-1]
					}
					cur = append(cur, cs)
					// a single CONSTANT case label proves a single tag value; fall-through / default => none
					if ck == clang.CkCaseStmt && labelCount == 1 && caseVal != minInt {
						pendingVal = caseVal
					} else {
						pendingVal = minInt
					}
				} else {
					cur = append(cur, child)
				}
			}
			if len(cur) > 0 {
				groups = append(groups, slices.Clone(cur))
				groupVals = append(groupVals, pendingVal)
				groupIsDefault = append(groupIsDefault, pendingDefault)
				groupZero = append(groupZero, pendingZero)
				groupOther = append(groupOther, pendingOther)
			}
			// Constant-condition fold: `switch (6)` (a literal / `const` value) selects ONE group — the
			// case whose single constant label equals it, else the `default:` group, else none. Only
			// that group is live; lowering the others (as the join of every case does) analyses paths
			// the program cannot take (`case 7: /* no free */` next to `default: free(data)`) — a
			// false LEAK. The same fold `if (1)` already gets. Kept only when the selected group ends in
			// a `break` / `return` (no fall-through into a sibling), so no reachable code is dropped.
			var cv tKnownValue
			if len(kids) >= 1 {
				cv = ctx.foldCond(kids[0])
			} else {
				cv = tKnownValue{false, 0}
			}
			if cv.known && len(groups) > 0 {
				sel := -1
				for i, v := range groupVals {
					if v != minInt && v == int(cv.value) {
						sel = i
					}
				}
				if sel < 0 {
					for i, d := range groupIsDefault {
						if d {
							sel = i
						}
					}
				}
				if sel < 0 {
					ctx.deadRanges = append(ctx.deadRanges, tFirstLast{clang.StartOffset(bodyCur), clang.EndOffset(bodyCur)})
					// no case matches the constant: the body is dead
					return
				}
				lastKind := clang.Clang_getCursorKind(groups[sel][len(groups[sel])-1])
				if lastKind == clang.CkBreakStmt || lastKind == clang.CkReturnStmt {
					for i, g := range groups {
						if i != sel {
							ctx.deadRanges = append(ctx.deadRanges, tFirstLast{clang.StartOffset(g[0]), clang.EndOffset(g[len(g)-1])})
						}
					}
					s.cases = append(s.cases, ctx.lowerBody(groups[sel]))
					s.caseValues = []int{groupVals[sel]}
					// no no-match path: the constant selects this group
					s.hasDefault = true
					*outp = append(*outp, s)
					return
				}
			}
			// FALL-THROUGH: a group that may reach its end runs the next one, so the case entered at a
			// label is its group followed by every group it falls into, up to one that ends in a jump.
			var own [][]*stmt
			for _, g := range groups {
				own = append(own, ctx.lowerBody(g))
			}
			// group i may run on into group i + 1
			fallsInto := make([]bool, len(groups))
			for i := range len(groups) - 1 {
				fallsInto[i] = mayFallOff(own[i])
			}
			s.cases = make([][]*stmt, len(groups))
			for i := len(groups) - 1; i >= 0; i-- {
				if fallsInto[i] {
					s.cases[i] = slices.Concat(own[i], s.cases[i+1])
				} else {
					s.cases[i] = slices.Clone(own[i])
				}
			}
			s.caseValues = slices.Clone(groupVals)
			if site >= 0 {
				// LANDING SITE: 0 enters the group labelled 0, else `default:`, else none; a longjmp's
				// non-zero value any other labelled group or `default:`, else none. The groups it can
				// enter, with those they fall into, are lowered again once the whole body has been.
				anyZero := false
				for _, z := range groupZero {
					anyZero = anyZero || z
				}
				s.switchLandingId = ctx.landingSites[site].id
				s.firstNoMatch = !anyZero && !s.hasDefault
				s.landingNoMatch = !s.hasDefault
				rec := landingRec{site: s, siteIdx: site, live: slices.Clone(ctx.liveLocals)}
				for i := range len(groups) {
					first := groupZero[i] || groupIsDefault[i] && !anyZero
					lands := groupOther[i] || groupIsDefault[i]
					s.caseFirst = append(s.caseFirst, first)
					s.caseLanding = append(s.caseLanding, false)
					if lands {
						run := slices.Clone(groups[i])
						j := i
						for fallsInto[j] {
							j++
							run = append(run, groups[j]...)
						}
						rec.parts = append(rec.parts, tStmtsCaseIdxDual{slices.Clone(run), i, first})
					}
				}
				ctx.landingRecs = append(ctx.landingRecs, cloneLandingRec(rec))
			}
			*outp = append(*outp, s)
		}
	case clang.CkForStmt, clang.CkWhileStmt, clang.CkDoStmt:
		// Lower the loop body into a stLoop node. The for-init (a DeclStmt, run once
		// before the loop) is lowered into the enclosing scope. The cond/inc exprs are
		// lowered into the loop body (after it) so a pointer self-advance in the
		// increment (`for(...; data++)`) is modelled: it makes `data` interior, and the
		// loop's bounded fixpoint carries that to a post-loop free -> FREE_INTERIOR.
		kids := collectChildren(c)
		var bodyCur clang.CXCursor
		hasBody := false
		for _, ch := range kids {
			if clang.Clang_getCursorKind(ch) == clang.CkCompoundStmt {
				bodyCur = ch
				hasBody = true
			}
		}
		if !hasBody && len(kids) > 0 && k != clang.CkDoStmt {
			// brace-less for/while: body is last child
			bodyCur = kids[len(kids)-1]
			hasBody = true
		}
		// The for-init runs ONCE before the loop, so lower it into the enclosing scope (not
		// the body). A DeclStmt init, OR an assignment-form init `i = …` as the FIRST child
		// (a for whose loop variable is declared earlier — `for (i = n-1; i >= 0; i--)`): the
		// latter was previously lowered into the body, so a bound it establishes (`i < n` from
		// `i = n-1`) was unavailable at the body's accesses. Hoisting it fixes the reverse-loop
		// idiom. The cond/inc stay in the body.
		var initCur clang.CXCursor
		hasInit := false
		if len(kids) > 0 && (!hasBody || clang.Clang_equalCursors(kids[0], bodyCur) == 0) {
			k0 := clang.Clang_getCursorKind(kids[0])
			if k0 == clang.CkDeclStmt || k0 == clang.CkCompoundAssign || k0 == clang.CkBinaryOperator && ctx.binOperator(kids[0]) == "=" {
				initCur = kids[0]
				hasInit = true
			} else if k == clang.CkForStmt && isExpression(kids[0]) && ctx.beforeSemicolon(c, kids[0]) {
				initCur = kids[0]
				hasInit = true
			}
		}
		// for-init declarations run once, before
		for _, ch := range kids {
			if clang.Clang_getCursorKind(ch) == clang.CkDeclStmt {
				ctx.lowerStmt(ch, outp)
			}
		}
		if hasInit && clang.Clang_getCursorKind(initCur) != clang.CkDeclStmt {
			// assignment-form init: hoist it before the loop
			ctx.lowerStmt(initCur, outp)
		}
		// the test also runs before the first iteration,
		if k != clang.CkDoStmt {
			// with the locks held there
			for _, ch := range kids {
				if clang.Clang_getCursorKind(ch) == clang.CkDeclStmt {
					continue
				}
				if hasInit && clang.Clang_equalCursors(ch, initCur) != 0 {
					continue
				}
				if hasBody && clang.Clang_equalCursors(ch, bodyCur) != 0 {
					continue
				}
				if k == clang.CkForStmt && !isLoopTest(ch) {
					continue
				}
				ctx.scanGuarded(ch, outp)
			}
		}
		var head tIndexText
		if k == clang.CkForStmt && ctx.threadScope {
			head = ctx.wholeLoop(c, kids, bodyCur, hasBody)
		} else {
			head = tIndexText{"", ""}
		}
		loopId := strconv.Itoa(clang.StartOffset(c))
		if len(head.index) > 0 {
			ctx.loopHeads = append(ctx.loopHeads, tIndexTextId{head.index, head.text, loopId})
		}
		var lb []*stmt
		if hasBody {
			lb = ctx.lowerBody([]clang.CXCursor{bodyCur})
		}
		if len(head.index) > 0 {
			pop(&ctx.loopHeads)
			lb = slices.Insert(lb, 0, emit(ikLentRound, clang.StartLine(c), "", "", 0, "", loopId, 0, "", 0))
		}
		// where the header's own statements start
		headerAt := len(lb)
		// A test that releases, assigns or holds statements runs before each turn, also the first:
		// `for (;;) { if (test) { body } else break; step }`.
		test := ctx.orderedTest(c, k, kids, bodyCur, hasBody)
		exact := clang.Clang_Cursor_isNull(test) == 0
		if exact {
			var head []*stmt
			gate := &stmt{line: clang.StartLine(test), kind: stIf}
			ctx.condition(test, gate, &head)
			stop := []*stmt{emit(ikBreak, clang.StartLine(test), "", "", 0, "", "", 0, "", 0)}
			known := ctx.foldCond(test)
			switch {
			case k == clang.CkDoStmt && known.known && known.value == 0:
				lb = append(append(lb, head...), stop...)
				headerAt = len(lb)
			case k == clang.CkDoStmt:
				if !known.known {
					gate.elseBody = stop
					head = append(head, gate)
				}
				lb = append(lb, head...)
				headerAt = len(lb)
			case known.known && known.value == 0:
				lb = append(head, stop...)
				headerAt = len(lb)
			default:
				if known.known {
					lb = append(head, lb...)
				} else {
					gate.thenBody, gate.elseBody = lb, stop
					lb = append(head, gate)
				}
				headerAt = len(lb)
			}
		}
		// cond / increment header expressions
		for _, ch := range kids {
			// init: already lowered
			if clang.Clang_getCursorKind(ch) == clang.CkDeclStmt {
				continue
			}
			// hoisted init
			if hasInit && clang.Clang_equalCursors(ch, initCur) != 0 {
				continue
			}
			// the body itself
			if hasBody && clang.Clang_equalCursors(ch, bodyCur) != 0 {
				continue
			}
			if exact && clang.Clang_equalCursors(ch, test) != 0 {
				continue
			}
			ctx.lowerStmt(ch, &lb)
			// a call NESTED in a compound cond/inc (`while (step(p) != 0)`) is missed by lowerStmt
			// (which only lowers a BARE-call header via ckCallExpr) — descend for its arg escapes.
			hu := unwrap(ch)
			if hk := clang.Clang_getCursorKind(hu); hk == clang.CkBinaryOperator && ctx.binOperator(hu) != "=" && ctx.binOperator(hu) != "," || hk == clang.CkConditionalOperator {
				for _, gch := range collectChildren(hu) {
					ctx.lowerExprCalls(gch, &lb)
				}
				ctx.lowerDiscarded(hu, &lb)
			}
		}
		// SPATIAL: a loop condition `i < N` (or `<=`, a symbol, a `±k` offset) bounds `i` for
		// the whole body — the loop only enters/continues when the test holds. Validate it at
		// the body's TOP so `for (i=0;i<N;i++) a[i]` does not flag the (bounded) index. The cond
		// may be COMPOUND: `for (; i < len && s[i] != 0; i++)` is the canonical parser loop, so
		// each conjunct's when-true bound is collected (addThenBound recurses `&&`), exactly as
		// an if-guard would — without this the `i < len` bound is lost on every such loop.
		for _, ch := range kids {
			if clang.Clang_getCursorKind(ch) == clang.CkDeclStmt {
				continue
			}
			if hasBody && clang.Clang_equalCursors(ch, bodyCur) != 0 {
				continue
			}
			cu := unwrap(ch)
			if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator || exact && clang.Clang_equalCursors(ch, test) != 0 {
				continue
			}
			tmp := &stmt{line: clang.StartLine(c), kind: stIf}
			ctx.addThenBound(cu, tmp)
			// `while (p < end && end - p >= k)`
			tmp.condBounds = reconcileHeadroom(tmp.condBounds)
			for _, be := range tmp.condBounds {
				// OVERFLOW-SAFETY: a loop condition lowers to a plain `ikValidate`, which the sink
				// cannot wrap-gate (it has no access-offset / companion context there). So a wrap-prone
				// form (`i + k <REL> len`) or an underflow-prone limit (`i <= len - k`) as a LOOP bound
				// is dropped — the index stays unbounded (RED), sound. The overflow-safe forms
				// (`i < len`, and `len - i >= k` reconciled above) carry no hazard and are kept. (A
				// wrap-prone loop *condition* with an offset is near-nonexistent in real code — the
				// headroom check is an inner `if`, which the sink DOES wrap-gate.)
				if be.wrapVar || be.wrapLimNeed > 0 {
					continue
				}
				// `for (; i >= 0; …)` -> i >= 0 in the body
				var bs *stmt
				if be.isLower {
					bs = emit(ikLowBound, clang.StartLine(c), "", "", be.constLimit, be.key, "", 0, "", 0)
				} else if be.isConst {
					bs = emit(ikValidate, clang.StartLine(c), "", "", be.constLimit, be.key, "", 0, "", 0)
				} else {
					bs = emit(ikValidate, clang.StartLine(c), "", be.symDisp, be.symOff, be.key, be.symKey, 0, "", 0)
				}
				if k == clang.CkDoStmt {
					// a do-while tests AFTER the body: the first
					lb = append(lb, bs)
				} else {
					// iteration runs without the bound
					lb = slices.Insert(lb, 0, bs)
					headerAt++
				}
			}
		}
		trips := ctx.loopTripFacts(c, k, kids, bodyCur, hasBody)
		if exact && k != clang.CkDoStmt && !(hasBody && continues(bodyCur)) && ctx.refills(c, test) {
			// the end of the body leads to the test, not out of the loop
			lb = append(lb, emit(ikContinue, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
			headerAt = len(lb)
		}
		if exact {
			// it is left by the `break` of the test
			trips.atLeastOnce, trips.contExits = true, false
		}
		*outp = append(*outp, &stmt{line: clang.StartLine(c), kind: stLoop, loopBody: slices.Clone(lb), doWhile: trips.atLeastOnce, contExits: trips.contExits, noBackEdge: trips.atMostOnce, headerAt: headerAt})
		forTest := tFoundAbsentCur{}
		if k == clang.CkForStmt {
			forTest = ctx.forCondCursor(c, kids, bodyCur, hasBody)
		}
		for i, ch := range kids {
			if exact {
				break
			}
			if k == clang.CkWhileStmt && i == 0 || k == clang.CkDoStmt && i == len(kids)-1 || k == clang.CkForStmt && (forTest.found && clang.Clang_equalCursors(ch, forTest.cur) != 0 || !forTest.found && !forTest.absent && isLoopTest(ch)) {
				var conjuncts []clang.CXCursor
				ctx.flattenAnd(ch, &conjuncts)
				for _, part_ := range conjuncts {
					test := &stmt{kind: stIf}
					ctx.parseNullCond(part_, test)
					if len(test.condKey) > 0 && !test.condThenNonNull {
						(*outp)[len((*outp))-1].whileNull = append((*outp)[len((*outp))-1].whileNull, tKeyDisp{test.condKey, test.condDisp})
					}
				}
			}
		}
		if has(ctx.programEnds, clang.StartOffset(c)) {
			*outp = append(*outp, emit(ikNoReturn, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
		}
		if len(head.index) > 0 {
			for _, h := range ctx.joinedHandles(bodyCur, head) {
				*outp = append(*outp, emit(ikThreadJoin, clang.EndLine(c), "", "", 0, "", h, 0, "", 0))
			}
		}
		// `@drains(head)` on the loop's line (or the line above it): this loop releases every
		// element of the collection rooted at `head`. Emitted AFTER the loop — the collection is
		// discharged at the loop's exit, and every cursor on it dangles from there.
		dl := clang.StartLine(c)
		for _, probe := range []int{dl, dl - 1} {
			if has(ctx.drainLines, probe) {
				h := ctx.drainLines[probe]
				*outp = append(*outp, emit(ikListDrain, dl, h, "", 0, get(ctx.varKeys, h, h), "", 0, "", 0))
				break
			}
		}
	case clang.CkCompoundStmt:
		for _, child := range collectChildren(c) {
			ctx.lowerStmt(child, outp)
		}
	case clang.CkLabelStmt:
		// `label: stmt` — emit a join-point marker (stLabel) carrying the label name, then
		// lower the labeled statement so its body stays visible. The engine treats the
		// label as a join: it merges the fall-through state with every forward `goto` that
		// targets it (the cleanup-ladder idiom). A label nested below the function's top
		// level is not modelled — the engine then falls back to refusal for that function.
		lblLine := clang.StartLine(c)
		// `@goto_finally` on this line or the line just above marks the label. (`@goto_noreturn`:
		// checkNoreturnLabels.)
		if has(ctx.gotoFinallyLines, lblLine) || has(ctx.gotoFinallyLines, lblLine-1) {
			incl(&ctx.prog.finallyLabels, clang.Spelling(c))
		}
		*outp = append(*outp, &stmt{line: lblLine, kind: stLabel, labelName: clang.Spelling(c)})
		if has(ctx.noreturnBroken, clang.StartOffset(c)) {
			broken := ctx.noreturnBroken[clang.StartOffset(c)]
			*outp = append(*outp, emit(ikNoReturn, lblLine, clang.Spelling(c), broken.why, 1, "", "", 0, "", 0))
		}
		for _, child := range collectChildren(c) {
			ctx.lowerStmt(child, outp)
		}
	case clang.CkGotoStmt:
		// `goto <label>` — emit a forward-goto instruction carrying the target label name.
		// The engine models it via join-merge when the jump is a modelable forward one
		// (top-level target, no back-edge); otherwise the whole function falls back to
		// UNSTRUCTURED_GOTO (refusal). If the target can't be resolved, refuse outright.
		tgt := clang.Spelling(clang.Clang_getCursorReferenced(c))
		if len(tgt) > 0 {
			// a `@goto_backward`-marked goto carries the "@backward" tag in operand b so the
			// post-lowering pass can restructure its loop; an unmarked backward goto is refused.
			back := has(ctx.gotoBackwardLines, clang.StartLine(c))
			var t18_ string
			if back {
				t18_ = "@backward"
			} else {
				t18_ = ""
			}
			*outp = append(*outp, emit(ikGoto, clang.StartLine(c), tgt, t18_, 0, "", "", 0, "", 0))
		} else {
			*outp = append(*outp, emit(ikUnsupportedGoto, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
		}
	case clang.CkIndirectGotoStmt:
		// a computed / indirect goto (`goto *p`) has no static target — refuse (NOT a
		// silent drop): the engine reports UNSTRUCTURED_GOTO. Soundness by refusal.
		*outp = append(*outp, emit(ikUnsupportedGoto, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
	case clang.CkBreakStmt:
		// `break` leaves the innermost loop/switch — the engine routes its state to the
		// post-loop / post-switch join rather than the loop back edge (no silent drop,
		// which would erase a free/leak on the break path).
		*outp = append(*outp, emit(ikBreak, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
	case clang.CkContinueStmt:
		// `continue` jumps to the innermost loop head — routed to the loop back edge.
		*outp = append(*outp, emit(ikContinue, clang.StartLine(c), "", "", 0, "", "", 0, "", 0))
	case clang.CkCXXForRangeStmt:
		// `for (T x : range) { ... }` — children: [loop var decl, range expr, body]. Modelled as a
		// LOOP (0+ iterations, like a while): the body's effects and cross-iteration hazards are
		// analysed by the bounded fixpoint. Without this the whole body was DROPPED — a free inside
		// a range-for was invisible (a false GREEN).
		kids := collectChildren(c)
		if len(kids) >= 2 {
			// a call in the range expression
			ctx.lowerExprCalls(kids[len(kids)-2], outp)
			ctx.scanGuarded(kids[len(kids)-2], outp)
		}
		s := &stmt{line: clang.StartLine(c), kind: stLoop}
		// `for (auto q : v)` over a container that holds an owned element: each iteration yields ONE
		// element, which the loop variable names. Modelled as: the slot is re-armed at the top of the
		// body (a FRESH element per iteration — so releasing it every time is not a double free of
		// one object) and the loop variable aliases it (so `free(q)` discharges the container's
		// obligation: the idiomatic cleanup loop is clean, a read-only loop still leaks). The loop
		// runs at least once on this path — the slot is tracked precisely because something was put
		// in the container — so the state after it is the body's, not the never-ran entry state.
		var head []*stmt
		if len(kids) >= 3 && clang.Clang_getCursorKind(kids[0]) == clang.CkVarDecl {
			slot := ctx.containerSlot(kids[len(kids)-2])
			if slot.has && ctx.tracked[slot.key] {
				put(&ctx.tracked, clang.Usr(kids[0]), true)
				head = append(head, emit(ikReArm, clang.StartLine(c), slot.disp, "", 0, slot.key, "", 0, "", 0))
				head = append(head, emit(ikCopy, clang.StartLine(c), clang.Spelling(kids[0]), slot.disp, 0, clang.Usr(kids[0]), slot.key, 0, "", 0))
				s.doWhile = true
				// `continue` on the LAST element leaves the loop
				s.contExits = true
			}
		}
		if len(kids) >= 1 {
			s.loopBody = slices.Concat(head, ctx.refRangeBody(kids[len(kids)-1], ctx.lowerBody([]clang.CXCursor{kids[len(kids)-1]})))
		}
		// no header statements of its own
		s.headerAt = len(s.loopBody)
		*outp = append(*outp, s)
	case clang.CkCXXThrowExpr:
		// `throw e;` — control leaves by unwinding: a call in the operand lowers its effects first,
		// then the exit. Inside a `try` the engine lands it in the handlers; otherwise it is a
		// function exit carrying nothing — every raw owner still held is a LEAK /
		// CONTRACT_NOT_HONORED on this path (an RAII owner is released by the unwinding itself).
		ctx.scanDerefs(c, outp)
		ctx.scanGuarded(c, outp)
		for _, kid := range collectChildren(c) {
			ctx.lowerExprCalls(kid, outp)
		}
		// b = the thrown type
		*outp = append(*outp, emit(ikThrow, clang.StartLine(c), "", thrownType(c), 0, "", "", 0, "", 0))
	case clang.CkCXXTryStmt:
		// `try { B } catch (T1) { H1 } ... catch (...) { Hn }`: B is the try body, each handler's
		// compound an alternative entered from the join of B's unwinding exits; `catch (...)` (the
		// `...` token) means nothing propagates past the handlers. Children: [B, CXXCatchStmt...],
		// each catch: [exception decl?, CompoundStmt] — the body is always the last child.
		kids := collectChildren(c)
		s := &stmt{line: clang.StartLine(c), kind: stTry}
		if len(kids) >= 1 {
			s.tryBody = ctx.lowerBody([]clang.CXCursor{kids[0]})
		}
		for i, end_ := 1, len(kids); i < end_; i++ {
			if clang.Clang_getCursorKind(kids[i]) != clang.CkCXXCatchStmt {
				continue
			}
			hk := collectChildren(kids[i])
			var t19_ []*stmt
			if len(hk) > 0 {
				t19_ = ctx.lowerBody([]clang.CXCursor{hk[len(hk)-1]})
			} else {
				t19_ = []*stmt{}
			}
			s.handlers = append(s.handlers, t19_)
			s.handlerTypes = append(s.handlerTypes, ctx.catchType(kids[i]))
		}
		*outp = append(*outp, s)
	case ckGCCAsmStmt, ckMSAsmStmt:
		ctx.scanGuarded(c, outp)
		ctx.lowerAssembly(c, outp)
	default:
		// A statement kind koichiro does not model. Dropping its subtree silently would hide any
		// allocation / release inside it (the false-GREEN failure), so: inert constructs stay
		// quiet, but one that CONTAINS a memory operation is refused (UNSUPPORTED_CONSTRUCT).
		if k >= 100 && k < 200 {
			ctx.scanGuarded(c, outp)
		}
		if k >= 200 && ctx.holdsMemoryOp(c) {
			*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(c), "construct", "", 0, "", "", 0, "", 0))
		}
	}
}
