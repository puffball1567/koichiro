package engine

import (
	"github.com/puffball1567/koichiro/internal/ir"
	"slices"
	"strconv"
	"strings"
)

// bindingInstrs give a variable a new value.
var bindingInstrs = setOf(ikAlloc, ikCopy, ikRealloc, ikInterior, ikLocalAddr, ikArenaAlloc, ikRaiiAlloc,
	ikRaiiMove, ikMaybeFreedResult, ikSetNull, ikReArm, ikOwnsOut)

// movedValueResource is the resource a value of a class type is entered under. Such a value can
// still be destroyed or assigned after a move.
const movedValueResource = "std value"

func firstRelease(r ir.Resource) string {
	if len(r.Free) == 0 {
		return ""
	}
	return r.Free[0]
}

// applyInstr applies an instruction that does not end the path.
func (a *analyzer) applyInstr(s *stmt, st stateMap, nst nullState) {
	if s.kind == stInstr && bindingInstrs[s.ik] && len(keyA(s)) > 0 {
		delete(a.unknownOrigin, keyA(s))
		delete(a.ambiguousHandles, keyA(s))
		delete(a.removedHandles, keyA(s))
	}
	switch s.ik {
	default:
		panic("internal error: the ownership check does not know operation " + strconv.Itoa(int(s.ik)))
	case ikNullable:
		nst[keyA(s)] = nkMaybe
	case ikNonNull:
		nst[keyA(s)] = nkNonNull
	case ikReturn:

	case ikOwnedReturn:
		a.checkOwnedReturn(s, st, nst)
	case ikFnAssign:
		if a.curCovered {
			code, msg := fnTargetFinding(s, a.cw("calls"))
			a.addDiag(s.line, code, msg)
		}
	case ikIndex, ikValidate, ikTaint, ikValueCopy, ikMaintainsCheck, ikEstablishCheck, ikLowBound, ikLowInvariantCheck, ikScalarStep, ikArgLowCheck, ikArgRelCheck, ikLockAcquire, ikLockRelease, ikGuardedAccess, ikRequiredLockCall, ikGuardedEscape, ikSharedUndeclared, ikSetOnceAccess, ikLockRebind, ikUnsharedStart, ikUnsharedEnd, ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall, ikLockUnknown, ikThreadStart, ikThreadJoin, ikLentUse, ikLentRound, ikPtrLoad, ikPtrUse, ikPtrTaken, ikIndirectCall, ikInitWrite, ikInitRead, ikVariantAccess, ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn, ikRefDistinct, ikCount:

	case ikMustUse:
		a.addDiag(s.line, "UNUSED_MUST_USE", "result of '"+s.a+"' is discarded but it is declared "+pick(a.prog.described, "as a result that has to be used", "`@must_use`"))
	case ikInvariantWrite:
		a.addDiag(s.line, "UNGUARDED_INVARIANT_WRITE", "'"+s.a+"' is declared under an @invariant, but this write does not say what it "+"does to it. Every write to a protected field must be accounted for, else the invariant "+"is not trustworthy. Declare `@maintains(<the relation>)` on this write (koichiro verifies "+"it preserves the invariant), or mark it @unsafe.")
	case ikFieldBaseEscape:
		a.baseEscaped[s.aKey] = true
	case ikEscape:
		a.baseEscaped[keyA(s)] = true
		if has(a.varOrigin, keyA(s)) {
			o := a.varOrigin[keyA(s)]
			st[o] = (st[o] &^ asOwned) | asEscaped
			if !has(a.borrowedOrigins, o) && !a.lines.escapes[s.line] {
				a.addDiag(s.line, "ESCAPE_UNCHECKED", pick(a.prog.described, "ownership of '"+s.a+"' is stored into a location that is not followed — from "+"here its release is unchecked. If another owner takes it, mark the store "+"`declared`; otherwise release it here.", "ownership of '"+s.a+"' is stored into a location koichiro cannot follow (a raw "+"field / `*p` / `arr[i]`) — from here its release is unchecked. If an external owner "+"takes it, declare `@escapes` on this line; otherwise free it here (or `@unsafe`)."))
			}
		}
	case ikObligation:
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.contractOrigins[o] = true
		if len(s.b) > 0 {
			a.contractKind[o] = s.b
		} else {
			delete(a.contractKind, o)
		}
		st[o] = asOwned
	case ikBorrow:
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		if len(s.b) > 0 {
			a.originRes[o] = s.b
		}
		a.borrowedOrigins[o] = true
		st[o] = asOwned
	case ikGoto, ikBreak, ikContinue, ikThrow, ikOwnsOut, ikMayLongjmp, ikNoReturn:

	case ikUnsupportedGoto:
		if a.curCovered {
			a.addDiag(s.line, "UNSTRUCTURED_GOTO", unstructuredGotoMsg)
		}
	case ikMaybeFreedResult:
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.maybeFreedBy[o] = maybeFreedAt{s.b, s.line}
		st[o] = (asOwned | asMaybeFreed)
	case ikRaiiMove:
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		if a.handleMoved(keyA(s)) {
			a.addDiag(s.line, "DOUBLE_MOVE", "double move of '"+s.a+"'")
			return
		}
		if a.interiorVar[keyA(s)] {
			a.addDiag(s.line, "MOVE_INTERIOR", "cannot move via interior pointer '"+s.a+"'")
			return
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "MOVE_AFTER_FREE", "move of '"+s.a+"' after free")
			return
		}
		if cur.has(asMoved) {
			a.addDiag(s.line, "DOUBLE_MOVE", "double move of '"+s.a+"'")
			return
		}
		if has(a.borrowedOrigins, o) {
			a.addDiag(s.line, "BORROW_MOVED", "moves '"+s.a+"' which is only borrowed ("+pick(a.prog.described, a.contractWord("borrows"), "a `&` owner parameter / `@borrows`")+") — the "+"caller still owns it, so taking its resource here steals it (the caller releases it too)")
			return
		}
		a.varOrigin[keyB(s)] = o
		a.interiorVar[keyB(s)] = false
		delete(a.movedHandles, keyB(s))
		a.movedHandles[keyA(s)] = o
	case ikSetNull:
		if has(a.varOrigin, keyA(s)) && st[a.varOrigin[keyA(s)]].has(asFreed) {
			a.nulledByRelease[keyA(s)] = true
		}
		if nst[keyA(s)] != nkNull && strings.Contains(keyA(s), "::") {
			a.fieldOverwriteLeak(keyA(s), st)
		}
		nst[keyA(s)] = nkNull
		delete(a.varOrigin, keyA(s))
	case ikRebind:
		if s.off == 1 {
			o, bound := a.varOrigin[keyA(s)]
			if !bound || !st[o].has(asFreed) && !st[o].has(asMoved) {
				return
			}
		}
		delete(a.varOrigin, keyA(s))
		delete(a.interiorVar, keyA(s))
		delete(a.movedHandles, keyA(s))
		a.unknownOrigin[keyA(s)] = true
		delete(a.ambiguousHandles, keyA(s))
		delete(nst, keyA(s))
		for _, k := range fieldsOf(a.varOrigin, keyA(s)) {
			delete(a.varOrigin, k)
			delete(a.interiorVar, k)
			a.unknownOrigin[k] = true
			delete(a.ambiguousHandles, k)
		}
	case ikLinkRead:
		bo := get(a.varOrigin, keyB(s), -1)
		declaresLink := bo >= 0 && a.originLink[bo] == s.cKey
		if !declaresLink {
			delete(a.varOrigin, keyA(s))
			delete(a.interiorVar, keyA(s))
			a.unknownOrigin[keyA(s)] = true
			delete(a.ambiguousHandles, keyA(s))
			delete(a.removedHandles, keyA(s))
			delete(nst, keyA(s))
			return
		}
		if n := len(a.diags); n > 0 && a.diags[n-1].Line == s.line && a.diags[n-1].Code == "USE_AFTER_FREE" {
			return // the read of the link was reported already
		}
		if has(a.removedHandles, keyB(s)) {
			a.addDiag(s.line, "USE_AFTER_FREE", "reads '"+s.b+"->"+s.cKey+"' after '"+s.b+"' was freed — save the next "+"element before releasing this one")
			return
		}
		if st[bo].has(asFreed) {
			a.addDiag(s.line, "USE_AFTER_FREE", "walks '"+s.b+"->"+s.cKey+"' after the collection was drained")
			return
		}
		delete(nst, keyA(s))
		a.varOrigin[keyA(s)] = bo
		a.interiorVar[keyA(s)] = a.interiorVar[keyB(s)]
		delete(a.unknownOrigin, keyA(s))
		delete(a.ambiguousHandles, keyA(s))
		delete(a.removedHandles, keyA(s))
	case ikListDrain:
		o := get(a.varOrigin, keyA(s), -1)
		if o < 0 || !has(a.listOrigins, o) {
			a.addDiag(s.line, "CONTRACT_NOT_HONORED", "`@drains("+s.a+")` names no intrusive collection: '"+s.a+"' does not hold a "+"resource declared with `link:` here. Declare the node resource's link field with "+"`@mem … { link: <field> }`, or drop the annotation.")
			return
		}
		if !has(a.listReleased, o) {
			a.addDiag(s.line, "CONTRACT_NOT_HONORED", "`@drains("+s.a+")` declares that this loop releases every element of the "+"collection, but no element is released in it. Release each element (the loop body's "+"`"+firstRelease(a.prog.resources[a.originRes[o]])+"`), or drop the annotation.")
			return
		}
		st[o] = asFreed
		for k, v := range a.varOrigin {
			if v == o {
				delete(a.removedHandles, k)
			}
		}
	case ikReArm:
		if has(a.varOrigin, keyA(s)) {
			o := a.varOrigin[keyA(s)]
			if !has(a.leakedOrigins, o) {
				st[o] = asOwned
			}
		}
	case ikNonVirtualDelete:
		if a.curCovered {
			if s.off == 1 {
				a.addDiag(s.line, "DELETE_NONVIRTUAL_BASE", "'"+s.a+"' is deleted through a pointer to '"+s.b+"', but the object is of a "+"class derived from it and '"+s.b+"' has no virtual destructor: this is undefined "+"behaviour, and the derived destructor — with whatever it releases — never runs. "+"Declare '"+s.b+"''s destructor virtual, or delete through the derived type.")
			} else {
				a.addDiag(s.line, "DELETE_NONVIRTUAL_BASE", "'"+s.a+"' is deleted through a pointer to '"+s.b+"', which other classes derive "+"from and which has no virtual destructor. If the object is of a derived class this is "+"undefined behaviour and the derived destructor never runs; koichiro cannot see which "+"class it is. Declare '"+s.b+"''s destructor virtual, or delete through the type the "+"object was created as.")
			}
		}
	case ikSetjmp:
		if a.curCovered {
			a.addDiag(s.line, "UNSUPPORTED_SETJMP", "a longjmp can return into this function here, and koichiro models that only for a setjmp "+"that is the whole condition of an `if` or a `switch` (`if (setjmp(b))`, "+"`if (!setjmp(b))`, `if (setjmp(b) == 0)`, `switch (setjmp(b))`), outside a `try` "+"block. Move it into one of those forms, or mark the line @unsafe if you take "+"responsibility.")
		}
	case ikUniqueCheck:
		a.distinctArguments(s)
	case ikUniqueEscape:
		if a.curCovered {
			borrow := s.off2 == 1
			code := pick(borrow, "BORROW_ESCAPES", "UNIQUE_ESCAPES")
			decl := pick(borrow, "`@borrows`", "`@unique`")
			what := "'" + s.a + "' is, or derives from, the " + decl + " parameter '" + s.b + "'"
			why := pick(borrow, "the caller may release the object as soon as this call returns, "+"and the copy would dangle", "the caller's exclusive access would end while the copy remains")
			if s.off == 0 {
				a.addDiag(s.line, code, what+", and is stored where it outlives the call: "+why+". Keep it in locals, "+"or drop "+decl+" from the parameter"+pick(borrow, " and declare what the function does take (`@moves` / `@adopts`).", "."))
			} else {
				callee := pick(len(s.cKey) > 0, "'"+s.cKey+"'", "the function called")
				param := pick(len(s.bKey) > 0, "its parameter '"+s.bKey+"'", "that parameter")
				a.addDiag(s.line, code, what+", and is passed to "+callee+", which "+pick(s.off == 2, "is declared to take it over", "does not declare that it gives it back")+": if the pointer is kept there, "+why+". "+pick(s.off == 2, "Pass a pointer this function owns, or drop "+decl+" from '"+s.b+"'.", "Declare "+param+" `@borrows` (or `@unique`) on "+callee+" — its body is then checked the same way — or drop "+decl+" from '"+s.b+"'."))
			}
		}
	case ikJmpLocalRead:
		k := jmpIndetPrefix + s.aKey
		if has(nst, k) {
			delete(nst, k)
			tag := s.aKey + ":" + strconv.Itoa(s.line)
			if a.curCovered && !a.silent && !has(a.clobberReported, tag) {
				a.clobberReported[tag] = true
				a.addDiag(s.line, "SETJMP_CLOBBERED", "'"+s.a+"' is changed after the setjmp on line "+strconv.Itoa(a.clobberLine[s.aKey])+" and is not volatile: "+"when a longjmp returns there, its value is indeterminate, so this use may not see what "+"was stored. Declare it volatile.")
			}
		}
	case ikJmpLocalWrite:
		if (s.off & 1) != 0 {
			delete(nst, jmpIndetPrefix+s.aKey)
		}
		if (s.off & 2) != 0 {
			for _, id := range sortedKeys(a.landingLines) {
				nst[jmpChangedPrefix+strconv.Itoa(id)+":"+s.aKey] = nkMaybe
			}
		}
	case ikLongjmpUnmodeled:
		if a.curCovered {
			a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "'"+s.a+"' may longjmp, but it is called where koichiro does not follow control flow "+"(for example inside a lambda handed to another function), so what the jump skips "+"cannot be checked. Call it from the function body directly, or mark the line @unsafe "+"if you take responsibility.")
		}
	case ikUnsupportedConstruct:
		if a.curCovered {
			construct, reason, _ := strings.Cut(s.a, ": ")
			if construct == "asm label" && reason != "" {
				a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "an asm label hides what is used here: "+reason+". Use the "+
					"function or variable by its own name, declare at the declaration with the label what is really called "+
					"(@frees, @borrows, @owns and the like), or mark the line @unsafe if you take responsibility.")
			} else if construct == "asm clobber" {
				a.addDiag(s.line, "ASM_UNDECLARED_CLOBBER", "this inline assembly changes "+reason+" without declaring it, so "+
					"the compiler may keep a value there across the statement and go on with a wrong one. Add it to the clobbers, "+
					"or make it an output.")
				return
			} else if construct == "asm memory" {
				a.addDiag(s.line, "ASM_UNDECLARED_CLOBBER", "this inline assembly reads memory through "+reason+" without declaring it, "+
					"so the compiler may not have stored there yet what was written before. Name what is read as an \"m\" "+
					"operand, or add \"memory\" to the clobbers.")
				return
			} else if construct == "asm order" {
				a.addDiag(s.line, "ASM_EARLY_CLOBBER", "this inline assembly uses "+reason+": the compiler expects that all "+
					"inputs are read before an output is written, and may put both in one register. Mark the output with &.")
				return
			} else if construct == "inline assembly" && reason != "" {
				a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "koichiro cannot follow this inline assembly: "+reason+". What it does to "+
					"the resources of this function is not known. Put it in a function of its own "+
					"with declared contracts, or mark the line @unsafe if you take responsibility.")
			} else if construct == "inline assembly" {
				a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "koichiro does not read inline assembly, so what this statement does to "+
					"the resources of this function is not known. Put it in a function of its own "+
					"with declared contracts, or mark the line @unsafe if you take responsibility.")
			} else if a.prog.described {
				a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "the front end could not describe this "+pick(len(s.a) > 0, s.a, "construct")+", so ownership cannot be tracked through it: what it allocates or releases is not "+"known, and ignoring it could hide a later double free or leak.")
			} else {
				a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT", "this "+pick(len(s.a) > 0, s.a, "construct")+" contains an allocation or a "+"release that koichiro does not model, so ownership cannot be tracked through it. Move the "+"allocation / release out of it (or mark the line @unsafe if you take responsibility) — "+"silently ignoring it could hide a later double-free or leak.")
			}
		}
		for _, o := range sortedKeys(st) {
			if st[o]&(asOwned|asMaybeFreed) != 0 {
				st[o] = asEscaped
			}
		}
	case ikMayThrow:
		if len(a.tryFrames) > 0 {
			a.throwTo(st, nst, "")
		} else {
			a.checkNothrow(s.line, "'"+s.a+"' may throw")
			a.scanThrowLeaks(s, st)
		}
	case ikUnaccountedFree:
		if nst[keyA(s)] == nkNull {
			return
		}
		if a.curCovered {
			if has(a.localAddrVars, keyA(s)) {
				a.addDiag(s.line, "FREE_NONHEAP", "frees '"+s.a+"' which points into stack / non-heap memory; only heap "+"allocations (malloc / calloc / realloc / new) may be freed. Allocate the "+"buffer on the heap, or do not free this pointer.")
			} else {
				a.untrackedRelease(s.line, s.a)
			}
		}
	case ikIncomingPtr:
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.undeclaredParams[o] = true
		st[o] = asOwned
	case ikArenaAlloc:
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.borrowedOrigins[o] = true
		a.arenaObjects[o] = true
		st[o] = asOwned
		if has(a.varOrigin, keyB(s)) {
			a.arenaOf[o] = a.varOrigin[keyB(s)]
		}
	case ikRaiiAlloc:
		delete(nst, keyA(s))
		o := a.nextOrigin
		a.nextOrigin++
		a.varOrigin[keyA(s)] = o
		delete(a.movedHandles, keyA(s))
		a.interiorVar[keyA(s)] = false
		a.interiorOff[keyA(s)] = 0
		a.originRes[o] = s.b
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.raiiOrigins[o] = true
		st[o] = asOwned
	case ikDeref:
		if a.reallocUnsettled(keyA(s), s.a, s.line, "dereferenced") {
			return
		}
		switch nst[keyA(s)] {
		case nkMaybe:
			a.addDiag(s.line, "NULL_DEREF", "dereference of possibly-null '"+s.a+"' (not null-checked)")
		case nkNull:
			a.addDiag(s.line, "NULL_DEREF", "dereference of '"+s.a+"', which is null here")
		case nkNonNull:

		}
		if has(a.varOrigin, keyA(s)) {
			o := a.varOrigin[keyA(s)]
			cur := st[o]
			if a.handleMoved(keyA(s)) {
				a.addDiag(s.line, "USE_AFTER_MOVE", "dereference of '"+s.a+"' after move")
			} else if has(a.conflatedOrigins, o) {
				if cur.has(asFreed) {
					a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "'"+s.a+"' may already have been freed: two allocations reach this point "+"through one variable, so koichiro cannot tell which object this dereference "+"touches. Give each allocation its own handle"+a.orUnsafe("use"))
				}
			} else if has(a.removedHandles, keyA(s)) {
				a.addDiag(s.line, "USE_AFTER_FREE", "dereference of '"+s.a+"' after its element was freed")
			} else if has(a.ambiguousHandles, keyA(s)) {
				if cur.has(asFreed) {
					a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "'"+s.a+"' may already have been freed: it is reassigned on one path and not "+"on another, so koichiro cannot tell which object this dereference touches. Give the "+"handle one identity (a separate variable per object)"+a.orUnsafe("use"))
				}
			} else if cur.has(asFreed) {
				a.addDiag(s.line, "USE_AFTER_FREE", "dereference of '"+s.a+"' after free")
			} else if cur.has(asMoved) {
				a.addDiag(s.line, "USE_AFTER_MOVE", "dereference of '"+s.a+"' after move")
			} else if a.arenaDead(o, st) {
				a.addDiag(s.line, "BORROW_OUTLIVES_OWNER", "dereference of '"+s.a+"' after its arena was destroyed")
			} else if st[o].has(asMaybeFreed) {
				mb := a.maybeFreedBy[o]
				a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "use-after-free risk: '"+s.a+"' may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but it declares no "+a.cw("frees")+" contract, so the ownership transfer is unverifiable). Declare "+a.cw("frees")+" there if it takes "+"ownership (then this use is a confirmed bug to fix), or "+a.cw("borrows")+" if it does not.")
			}
		}
	case ikAlloc:
		delete(a.staleAfterRealloc, keyA(s))
		delete(nst, keyA(s))
		o := a.nextOrigin
		a.nextOrigin += 2
		held := false
		for k, other := range a.varOrigin {
			if other == o && k != keyA(s) {
				held = true
			}
		}
		if !held && st[o].has(asOwned) && !has(a.leakedOrigins, o) && !has(a.fieldOrigins, o) {
			a.originRes[o] = s.b
			a.originDecl[o] = s.line
			a.leakOne(o, st, false)
		}
		if s.cKey == "" { // the elements of a list are one object
			a.newObject(o, keyA(s), st)
		}
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originRes[o] = s.b
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		st[o] = asOwned
		if len(s.cKey) > 0 {
			a.listOrigins[o] = true
			a.originLink[o] = s.cKey
		}
		a.undeclaredResource(s)
	case ikFieldAlloc:
		a.fieldOverwriteLeak(keyA(s), st)
		delete(nst, keyA(s))
		o := a.nextOrigin
		a.nextOrigin += 2
		a.newObject(o, keyA(s), st)
		a.varOrigin[keyA(s)] = o
		a.interiorVar[keyA(s)] = false
		a.originRes[o] = s.b
		a.originDecl[o] = s.line
		a.originDisp[o] = s.a
		a.fieldOrigins[o] = true
		if len(s.cKey) > 0 && s.off == 1 {
			a.fieldBase[o] = s.cKey
			a.storedOrigins[o] = true
		}
		st[o] = asOwned
		a.undeclaredResource(s)
	case ikFieldStore:
		if a.handleMoved(keyA(s)) && !a.lines.moves[s.line] {
			a.addDiag(s.line, "USE_AFTER_MOVE", "use of '"+s.a+"' after move")
		}
		a.baseEscaped[keyA(s)] = true
		if len(s.bKey) > 0 {
			a.fieldOverwriteLeak(s.bKey, st)
		}
		if has(a.varOrigin, keyA(s)) {
			o := a.varOrigin[keyA(s)]
			if len(s.cKey) > 0 && s.off == 1 && !a.fieldOrigins[o] {
				a.storedOrigins[o] = true
			}
			a.fieldOrigins[o] = true
			if len(s.cKey) > 0 && s.off == 1 {
				a.fieldBase[o] = s.cKey
			}
			if len(s.bKey) > 0 {
				// the member holds what the variable does, null or not
				if known, ok := nst[keyA(s)]; ok {
					nst[s.bKey] = known
				} else {
					delete(nst, s.bKey)
				}
				a.varOrigin[s.bKey] = o
				a.interiorVar[s.bKey] = a.interiorVar[keyA(s)]
			}
		}
	case ikCopy:
		if a.handleMoved(keyB(s)) && !a.lines.moves[s.line] {
			a.addDiag(s.line, "USE_AFTER_MOVE", "use of '"+s.b+"' after move")
		}
		delete(a.staleAfterRealloc, keyA(s))
		delete(nst, keyA(s))
		if nst[keyB(s)] == nkNull {
			nst[keyA(s)] = nkNull
			delete(a.varOrigin, keyA(s))
			return
		}
		if has(a.unknownOrigin, keyB(s)) {
			delete(a.varOrigin, keyA(s))
			delete(a.interiorVar, keyA(s))
			a.unknownOrigin[keyA(s)] = true
			return
		}
		if !has(a.varOrigin, keyB(s)) {
			a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '"+s.b+"' at this point, so nothing is checked here", Advisory)
			return
		}
		a.varOrigin[keyA(s)] = a.varOrigin[keyB(s)]
		a.interiorVar[keyA(s)] = a.interiorVar[keyB(s)]
		if has(nst, keyB(s)) {
			nst[keyA(s)] = nst[keyB(s)]
		}
		if has(a.staleAfterRealloc, keyB(s)) {
			a.staleAfterRealloc[keyA(s)] = true
		}
		if has(a.reallocTie, keyB(s)) {
			a.reallocTie[keyA(s)] = a.reallocTie[keyB(s)]
		}
	case ikRealloc:
		if len(keyB(s)) == 0 {
			if has(a.varOrigin, keyA(s)) {
				a.addDiag(s.line, "REALLOC_SELF_REASSIGN", "'"+s.a+"' is reallocated into itself (`"+s.a+" = realloc("+s.a+", …)`): if "+"realloc fails it returns NULL and overwrites the only handle to the original block, which "+"then leaks — and no later null-check can recover it (the handle is already gone). Assign "+"the result to a temporary and reconcile on success: `tmp = realloc("+s.a+", …); if "+"(tmp) "+s.a+" = tmp;` (or mark this @unsafe).")
			}
		} else {
			o := a.nextOrigin
			a.nextOrigin += 2 // also where nothing new is made, so that the numbers do not depend on it
			if a.reallocUnsettled(keyB(s), s.b, s.line, "resized again") {
				return
			}
			if !has(a.varOrigin, keyB(s)) && nst[keyB(s)] == nkNull && a.reallocated() != "" {
				// `realloc(NULL, n)` allocates
				a.newObject(o, keyA(s), st)
				delete(nst, keyA(s))
				delete(a.unknownOrigin, keyA(s))
				a.varOrigin[keyA(s)] = o
				a.interiorVar[keyA(s)] = false
				a.originRes[o] = a.reallocated()
				a.originDecl[o] = s.line
				a.originDisp[o] = s.a
				st[o] = asOwned
				return
			}
			if !has(a.varOrigin, keyB(s)) {
				a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '"+s.b+"' at this point, so nothing is checked here", Advisory)
				return
			}
			a.varOrigin[keyA(s)] = a.varOrigin[keyB(s)]
			a.interiorVar[keyA(s)] = a.interiorVar[keyB(s)]
			if has(nst, keyB(s)) {
				nst[keyA(s)] = nst[keyB(s)]
			}
			delete(a.staleAfterRealloc, keyA(s))
			if !a.lines.reallocs[s.line] {
				a.reallocTie[keyA(s)] = reallocLink{keyB(s), s.b, s.a, s.line, true}
				a.reallocTie[keyB(s)] = reallocLink{keyA(s), s.b, s.a, s.line, false}
				nst[keyA(s)] = nkMaybe
			}
		}
	case ikInterior:
		delete(nst, keyA(s))
		if nst[keyB(s)] == nkNull {
			nst[keyA(s)] = nkNull
			delete(a.varOrigin, keyA(s))
			return
		}
		if !has(a.varOrigin, keyB(s)) {
			a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '"+s.b+"' at this point, so nothing is checked here", Advisory)
			return
		}
		a.varOrigin[keyA(s)] = a.varOrigin[keyB(s)]
		a.interiorVar[keyA(s)] = true
		if keyA(s) == keyB(s) {
			prev := a.interiorOff[keyA(s)]
			a.interiorOff[keyA(s)] = pick(prev == offsetUnknown || s.off == offsetUnknown, offsetUnknown, prev+s.off)
		} else {
			a.interiorOff[keyA(s)] = offsetUnknown
		}
	case ikLocalAddr:
		a.localAddrVars[keyA(s)] = true
	case ikUse:
		if a.reallocUnsettled(keyA(s), s.a, s.line, "used") {
			return
		}
		if nst[keyA(s)] == nkNull {
			return
		}
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		if has(a.removedHandles, keyA(s)) {
			a.addDiag(s.line, "USE_AFTER_FREE", "use of '"+s.a+"' after its element was freed")
			return
		}
		if a.handleMoved(keyA(s)) {
			a.addDiag(s.line, "USE_AFTER_MOVE", "use of '"+s.a+"' after move")
			return
		}
		if has(a.conflatedOrigins, o) {
			if st[o].has(asFreed) {
				a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "'"+s.a+"' may already have been freed: two allocations reach this point through "+"one variable, so koichiro cannot tell which object this use touches. Give each "+"allocation its own handle"+a.orUnsafe("use"))
			}
			return
		}
		if has(a.ambiguousHandles, keyA(s)) {
			if st[o].has(asFreed) {
				a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "'"+s.a+"' may already have been freed: it is reassigned on one path and not "+"on another, so koichiro cannot tell which object this use touches. Give the handle "+"one identity (a separate variable per object)"+a.orUnsafe("use"))
			}
			return
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "USE_AFTER_FREE", "use of '"+s.a+"' after free")
		} else if cur.has(asMoved) {
			a.addDiag(s.line, "USE_AFTER_MOVE", "use of '"+s.a+"' after move")
		} else if a.arenaDead(o, st) {
			a.addDiag(s.line, "BORROW_OUTLIVES_OWNER", "use of '"+s.a+"' after its arena was destroyed")
		} else if st[o].has(asMaybeFreed) {
			mb := a.maybeFreedBy[o]
			a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "use-after-free risk of '"+s.a+"': it may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but has no "+a.cw("frees")+" contract, so the ownership transfer is unverifiable). Declare "+a.cw("frees")+" there if it takes "+"ownership (then this use is a confirmed bug to fix), or "+a.cw("borrows")+" if it does not.")
		}
	case ikEscapeCall, ikEscapeCallFrees:
		if a.reallocUnsettled(keyA(s), s.a, s.line, "passed on") {
			return
		}
		a.baseEscaped[keyA(s)] = true
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "USE_AFTER_FREE", "use of '"+s.a+"' after free")
			return
		} else if cur.has(asMoved) {
			a.addDiag(s.line, "USE_AFTER_MOVE", "use of '"+s.a+"' after move")
			return
		} else if a.arenaDead(o, st) {
			a.addDiag(s.line, "BORROW_OUTLIVES_OWNER", "use of '"+s.a+"' after its arena was destroyed")
			return
		}
		isOwnedResource := cur.has(asOwned) && has(a.originRes, o) && !has(a.borrowedOrigins, o) && !has(a.arenaObjects, o) && !(cur.has(asEscaped) && cur.has(asMaybeFreed)) && (!has(a.fieldOrigins, o) || has(a.fieldBase, o)) && !has(a.contractOrigins, o)
		if !isOwnedResource && cur.has(asMaybeFreed) {
			mb := a.maybeFreedBy[o]
			a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "use-after-free risk of '"+s.a+"': it may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but has no "+a.cw("frees")+" contract, so the ownership transfer is unverifiable). Declare "+a.cw("frees")+" there if it takes "+"ownership (then this use is a confirmed bug to fix), or "+a.cw("borrows")+" if it does not.")
			return
		}
		if isOwnedResource {
			callee := pick(len(s.b) > 0, "'"+s.b+"'", "an uncontracted function")
			paramShort := "that parameter"
			if s.bKey != "" {
				paramShort = "parameter '" + s.bKey + "'"
			} else if s.b != "" {
				paramShort = "argument " + strconv.Itoa(s.off+1)
			}
			param := pick(s.bKey == "" && s.b == "", "a parameter", paramShort) + " of " + callee
			if s.ik == ikEscapeCallFrees {
				a.addDiag(s.line, "UNCONTRACTED_ESCAPE", "'"+s.a+"' is owned here and "+callee+" appears to free "+paramShort+" (its body frees it) but declares no "+a.cw("frees")+" contract — "+"declare "+a.cw("frees")+" on "+paramShort+" so the ownership transfer is "+"explicit and koichiro can confirm any later double-free / use-after-free "+pick(a.prog.described, "(or `borrows` if it does not take ownership).", "(or @borrows / @moves / @arena / @unsafe)."))
				st[o] = st[o] | asMaybeFreed
				a.maybeFreedBy[o] = maybeFreedAt{s.b, s.line}
			} else {
				a.addDiag(s.line, "UNCONTRACTED_ESCAPE", "'"+s.a+"' is owned here but "+param+" has no ownership contract, "+"so koichiro cannot verify whether "+callee+" frees / borrows / stores it "+"— safety is undecidable at this boundary. Declare what "+callee+" does with it "+pick(a.prog.described, "(`frees` or `borrows` on "+paramShort+").", "(@frees / @borrows / @moves on "+paramShort+"); "+"or put '"+s.a+"' under an @arena region; or mark this call @unsafe."))
				st[o] = (st[o] &^ asOwned) | asEscaped
			}
		}
	case ikFree:
		if a.reallocUnsettled(keyA(s), s.a, s.line, "released") {
			return
		}
		if nst[keyA(s)] == nkNull {
			return
		}
		if has(a.unknownOrigin, keyA(s)) {
			if a.curCovered {
				a.untrackedRelease(s.line, s.a)
			}
			if has(a.varOrigin, keyA(s)) {
				st[a.varOrigin[keyA(s)]] = asFreed
			}
			return
		}
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		if has(a.contractOrigins, o) && len(s.b) > 0 {
			a.curReleases[s.b] = true
		}
		if has(a.listOrigins, o) && !st[o].has(asFreed) {
			if has(a.removedHandles, keyA(s)) {
				a.addDiag(s.line, "DOUBLE_FREE", "double free of '"+s.a+"': this element was already released and '"+s.a+"' has not moved to the next one")
			} else {
				a.removedHandles[keyA(s)] = true
				a.listReleased[o] = true
			}
			return
		}
		if a.handleMoved(keyA(s)) {
			a.addDiag(s.line, "FREE_AFTER_MOVE", "free of '"+s.a+"' after move")
			return
		}
		if has(a.conflatedOrigins, o) {
			if st[o].has(asFreed) {
				a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE", "'"+s.a+"' may already have been freed: two allocations reach this point through "+"one variable, so koichiro cannot tell which object this release frees. Give each "+"allocation its own handle"+a.orUnsafe("release"))
				delete(a.leftover, o)
			}
			st[o] = asFreed
			return
		}
		if has(a.ambiguousHandles, keyA(s)) {
			if st[o].has(asFreed) {
				a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE", "'"+s.a+"' may already have been freed: it is reassigned on one path and not "+"on another, so koichiro cannot tell which object this release frees. Give the handle "+"one identity (a separate variable per object, or release it before reassigning)"+a.orUnsafe("release"))
			}
			st[o] = asFreed
			return
		}
		if st[o].has(asAdopted) {
			a.addDiag(s.line, "DOUBLE_FREE", "double free of '"+s.a+"': it was handed to a consumer that took over its release "+pick(a.prog.described, "(an `adopt`)", "(a declared `@adopts`)")+", so releasing it here frees it a second time")
			return
		}
		if a.interiorVar[keyA(s)] && get(a.interiorOff, keyA(s), offsetUnknown) != 0 {
			a.addDiag(s.line, "FREE_INTERIOR", "cannot free interior pointer '"+s.a+"' (free the owner)")
			return
		}
		if has(a.undeclaredParams, o) {
			cur := st[o]
			if cur.has(asFreed) {
				a.addDiag(s.line, "DOUBLE_FREE", "double free of '"+s.a+"'")
			} else {
				if a.prog.described {
					a.addDiag(s.line, "UNCONTRACTED_RELEASE", "'"+s.a+"' is a parameter released here, but nothing is declared about it, so "+"koichiro cannot verify the release is sound (the caller may release it too, or "+"it may be borrowed). Declare it "+a.contractWord("frees")+" if this function "+"takes it over and releases it, or "+a.contractWord("borrows")+" if the "+"caller keeps it (then this release is the defect).")
				} else {
					a.addDiag(s.line, "UNCONTRACTED_RELEASE", "'"+s.a+"' is a pointer parameter freed here, but this function does not "+"declare it owns '"+s.a+"' — koichiro cannot verify the release is sound "+"(the caller may free it too, or '"+s.a+"' may be borrowed). Declare the "+"intake contract: @frees("+s.a+") if this function takes ownership and "+"releases it; or @borrows("+s.a+") if the caller owns it (then this free "+"is a BORROW_FREED bug to fix); or @moves("+s.a+"); or mark this release @unsafe.")
				}
			}
			st[o] = asFreed
			return
		}
		if has(a.borrowedOrigins, o) {
			if has(a.arenaObjects, o) {
				a.addDiag(s.line, "BORROW_FREED", "frees arena-managed '"+s.a+"' individually — its arena owns it (free the arena)")
			} else {
				a.addDiag(s.line, "BORROW_FREED", "frees '"+s.a+"' which is only borrowed ("+a.contractWord("borrows")+"); the owner frees it")
			}
			return
		}
		res := a.originRes[o]
		if has(a.prog.resources, res) {
			accepted := a.prog.resources[res].Free
			if len(accepted) > 0 && len(s.b) > 0 && !slices.Contains(accepted, s.b) {
				a.addDiag(s.line, "WRONG_DEALLOCATOR", "'"+s.a+"' freed with '"+s.b+"' but '"+res+"' declares free: "+strings.Join(accepted, " / "))
			}
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "DOUBLE_FREE", "double free of '"+s.a+"'")
		} else if cur.has(asMoved) {
			a.addDiag(s.line, "FREE_AFTER_MOVE", "free of '"+s.a+"' after move")
		} else if st[o].has(asMaybeFreed) {
			mb := a.maybeFreedBy[o]
			a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE", "double-free risk of '"+s.a+"': it may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but has no "+a.cw("frees")+" contract, so the ownership transfer is unverifiable). Declare "+a.cw("frees")+" there if it takes "+"ownership (then this free is a confirmed double free to fix), or "+a.cw("borrows")+" if it does not.")
		}
		st[o] = asFreed
		if !cur.has(asFreed) && !cur.has(asMoved) {
			a.freeBaseOrphansFields(keyA(s), s.a, st, s.b)
		}
	case ikMove:
		if nst[keyA(s)] == nkNull {
			return
		}
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		if a.handleMoved(keyA(s)) {
			a.addDiag(s.line, "DOUBLE_MOVE", "double move of '"+s.a+"'")
			return
		}
		if a.interiorVar[keyA(s)] {
			a.addDiag(s.line, "MOVE_INTERIOR", "cannot move via interior pointer '"+s.a+"'")
			return
		}
		if has(a.undeclaredParams, o) {
			cur := st[o]
			if cur.has(asMoved) {
				a.addDiag(s.line, "DOUBLE_MOVE", "double move of '"+s.a+"'")
			} else {
				a.addDiag(s.line, "UNCONTRACTED_MOVE", "'"+s.a+"' is a pointer parameter moved here (handed to a `@moves` sink), but "+"this function does not declare it owns '"+s.a+"' — koichiro cannot verify the "+"transfer is sound (the caller may still free it, or '"+s.a+"' may be borrowed). "+"Declare the intake contract: @frees("+s.a+") if this function takes ownership and "+"discharges it (by freeing it, or by handing it to a consumer as here); or @borrows("+s.a+") if the caller owns it (then this move is a BORROW_MOVED bug to fix); or mark "+"this move @unsafe.")
			}
			st[o] = asMoved
			return
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "MOVE_AFTER_FREE", "move of '"+s.a+"' after free")
		} else if cur.has(asMoved) {
			a.addDiag(s.line, "DOUBLE_MOVE", "double move of '"+s.a+"'")
		} else if a.arenaDead(o, st) {
			a.addDiag(s.line, "BORROW_OUTLIVES_OWNER", "move of '"+s.a+"' after its arena was destroyed")
		} else if has(a.borrowedOrigins, o) {
			if has(a.arenaObjects, o) {
				a.addDiag(s.line, "BORROW_MOVED", "moves arena-managed '"+s.a+"' individually — its arena owns it; region memory "+"cannot be handed to a `@moves` sink (which would release it)")
			} else if a.originRes[o] == movedValueResource {
				a.addDiag(s.line, "BORROW_MOVED", "moves '"+s.a+"', a value received by reference — the caller still holds it "+"and is left with a moved-from value it may go on to read")
			} else {
				a.addDiag(s.line, "BORROW_MOVED", "moves '"+s.a+"' which is only borrowed ("+a.contractWord("borrows")+") — the owner still holds it, "+"so handing ownership to a "+a.contractWord("moves")+" sink risks a double free (the owner frees it too)")
			}
			return
		} else if st[o].has(asMaybeFreed) {
			mb := a.maybeFreedBy[o]
			a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "use-after-free risk: '"+s.a+"' may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but declares no "+a.cw("frees")+" contract, so the ownership transfer is unverifiable) — moving it now hands a possibly-"+"freed pointer to the sink. Declare "+a.cw("frees")+" there if it takes ownership (then this is a "+"confirmed bug to fix), or "+a.cw("borrows")+" if it does not.")
		}
		st[o] = asMoved
	case ikAdopt:
		if nst[keyA(s)] == nkNull {
			return
		}
		o := a.originOf(keyA(s), s.a, s.line)
		if o < 0 {
			return
		}
		cur := st[o]
		if cur.has(asFreed) {
			a.addDiag(s.line, "USE_AFTER_FREE", "'"+s.a+"' is handed to a consumer that takes over its release, but it has already "+"been freed here")
			return
		}
		if cur.has(asAdopted) {
			a.addDiag(s.line, "DOUBLE_FREE", "'"+s.a+"' is handed to a second consumer that also takes over its release — two "+"owners will each free it")
			return
		}
		if has(a.borrowedOrigins, o) {
			a.addDiag(s.line, "BORROW_MOVED", "hands '"+s.a+"' to a consumer that takes over its release, but this function only "+"borrows it (`@borrows`) — the real owner frees it too")
			return
		}
		if has(a.undeclaredParams, o) {
			a.addDiag(s.line, "UNCONTRACTED_MOVE", "'"+s.a+"' is a pointer parameter handed here to a consumer that takes over its "+"release, but this function does not declare it owns '"+s.a+"' — koichiro cannot "+"verify the transfer is sound (the caller may free it too). Declare the intake "+"contract: @frees("+s.a+") if this function takes ownership and discharges it (by "+"handing it on as here); or @borrows("+s.a+") if the caller owns it (then this is a "+"bug to fix); or mark this @unsafe.")
			st[o] = (st[o] &^ asOwned) | asEscaped | asAdopted
			return
		}
		a.baseEscaped[keyA(s)] = true
		st[o] = (st[o] &^ asOwned) | asEscaped | asAdopted

	}
}
