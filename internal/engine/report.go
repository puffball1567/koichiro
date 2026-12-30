package engine

import (
	"github.com/puffball1567/koichiro/internal/ir"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// contractWord is how the source at hand spells a contract.
func (a *analyzer) contractWord(name string) string {
	return "`" + pick(a.prog.described, "", "@") + name + "`"
}

func (a *analyzer) cw(name string) string {
	if a.prog.described {
		return "`" + name + "`"
	}
	return "@" + name
}

func (a *analyzer) orUnsafe(what string) string {
	return pick(a.prog.described, ".", ", or mark this "+what+" @unsafe.")
}

var fnTargetCodes = []string{"UNDECLARED_FN_TARGET", "FN_TARGET_UNPROVEN", "FN_TARGETS_NOT_KEPT"}

func fnTargetFinding(s *stmt, calls string) (code, msg string) {
	switch s.off {
	case 1:
		return "FN_TARGET_UNPROVEN", "'" + s.a + "' is declared " + calls + ", but what is stored " +
			"here is " + s.b + ". A call through it is then taken to reach only those functions " +
			"without it being known. Store a function of the set, or name its targets " + calls + "."
	case 2:
		return "FN_TARGETS_NOT_KEPT", "the call through '" + s.a + "' cannot rely on its " + calls +
			" set: " + s.b + ", which the set does not allow. Where this call goes, and what it " +
			"does to its arguments, is not known."
	}
	return "UNDECLARED_FN_TARGET", "'" + s.a + "' is declared " + calls + " but it is assigned '" +
		s.b + "', which is not in its declared target set — an indirect call through it could " +
		"then reach an unverified function. Add '" + s.b + "' to " + calls + ", or do not " +
		"assign it here."
}

func (a *analyzer) handleMoved(key string) bool {
	return has(a.movedHandles, key) && has(a.varOrigin, key) && a.movedHandles[key] == a.varOrigin[key]
}
func (a *analyzer) undeclaredResource(s *stmt) {
	if has(a.prog.resources, s.b) {
		return
	}
	if a.curCovered {
		a.addDiag(s.line, "UNKNOWN_RESOURCE", "allocation of undeclared resource '"+s.b+"' — declare it with @mem "+"(free / owner) so its intent is checkable")
	} else {
		a.addDiag(s.line, "UNKNOWN_RESOURCE", "resource '"+s.b+"' is not declared with @mem", Warning)
	}
}
func (a *analyzer) untrackedRelease(line int, disp string) {
	if a.prog.described {
		a.addDiag(line, "UNCONTRACTED_RELEASE", "'"+disp+"' is released here but nothing accounts for its ownership: it is not "+"allocated here, not the result of a function that hands ownership to its caller "+"(`ownsReturn`), and not a parameter with a contract. Describe where it comes from so "+"the release can be checked.")
		return
	}
	a.addDiag(line, "UNCONTRACTED_RELEASE", "'"+disp+"' is freed here but koichiro cannot account for its ownership — its "+"origin is not tracked (not allocated here, not a declared @owns result, not a "+"contracted parameter). Declare where it comes from so the release is checkable: "+"@mem if it is allocated here; @owns on the function that returns it; @frees / "+"@borrows if it is a parameter; or mark this release @unsafe.")
}
func (a *analyzer) originOf(key, disp string, line int) int {
	if !has(a.varOrigin, key) {
		if !has(a.unknownOrigin, key) {
			a.addDiag(line, "UNKNOWN_VAR", "koichiro has no origin recorded for '"+disp+"' at this point, so nothing is checked here", Advisory)
		}
		return -1
	}
	return a.varOrigin[key]
}
func (a *analyzer) fieldOrphanLeak(o int, st stateMap, dropped set[string], reason string) {
	if st[o] != asOwned {
		return
	}
	if !has(a.fieldOrigins, o) {
		return
	}
	if st[o].has(asEscaped) || has(a.leakedOrigins, o) {
		return
	}
	for k, v := range a.varOrigin {
		if v == o && !has(dropped, k) {
			return
		}
	}
	resName := a.originRes[o]
	if has(a.contractOrigins, o) {
		a.contractLeft(o)
	} else if has(a.prog.resources, resName) {
		a.leakedOrigins[o] = true
		a.addDiag(a.originDecl[o], "LEAK", "leak: '"+get(a.originDisp, o, "?")+"' still owns '"+resName+"' "+reason)
	}
}
func (a *analyzer) fieldOverwriteLeak(fieldKey string, st stateMap) {
	if !has(a.varOrigin, fieldKey) {
		return
	}
	a.fieldOrphanLeak(a.varOrigin[fieldKey], st, setOf(fieldKey), "when it is overwritten here — free it before reassigning")
}
func (a *analyzer) freeBaseOrphansFields(baseKey, baseDisp string, st stateMap, releasedBy string) {
	fields := fieldsOf(a.varOrigin, baseKey)
	if o, bound := a.varOrigin[baseKey]; bound {
		// the members written under another name of the same object
		for _, k := range sortedKeys(a.varOrigin) {
			if k != baseKey && a.varOrigin[k] == o {
				fields = append(fields, fieldsOf(a.varOrigin, k)...)
			}
		}
	}
	if len(fields) == 0 {
		return
	}
	if slices.Contains(a.prog.DeepFrees, releasedBy) {
		for _, fk := range fields {
			o := a.varOrigin[fk]
			if has(st, o) {
				st[o] = asFreed
			}
			delete(a.varOrigin, fk)
		}
		return
	}
	dropped := setOf(fields...)
	for _, fk := range fields {
		a.fieldOrphanLeak(a.varOrigin[fk], st, dropped, "when its container '"+baseDisp+"' is freed here — free the field before freeing the struct")
	}
}
func (a *analyzer) checkNothrow(line int, how string) {
	if !a.curNothrow || !a.curCovered {
		return
	}
	a.addDiag(line, "CONTRACT_NOT_HONORED", "this function is declared "+a.cw("nothrow")+", so its callers are checked as if no exception came out of it, but "+how+" here and "+"nothing in the function catches it. Catch it, declare "+a.cw("nothrow")+" on the callee "+"if it never throws, or remove "+a.cw("nothrow")+" from this function.")
}
func (a *analyzer) scanThrowLeaks(s *stmt, st stateMap) {
	for _, o := range st.owned(a.nextOrigin) {
		if !has(st, o) || !st[o].has(asOwned) {
			continue
		}
		if has(a.leakedOrigins, o) || has(a.throwReported, o) {
			continue
		}
		if has(a.borrowedOrigins, o) || st[o].has(asMaybeFreed) || has(a.undeclaredParams, o) || has(a.raiiOrigins, o) || has(a.fieldOrigins, o) || has(a.arenaObjects, o) {
			continue
		}
		disp := get(a.originDisp, o, "?")
		if has(a.contractOrigins, o) {
			a.throwReported[o] = true
			a.addDiag(s.line, "LEAK_ON_THROW", "'"+disp+"' is declared "+a.contractWord(get(a.contractKind, o, "frees"))+" but is still owned when '"+s.a+"' may throw — "+"on that path it is never freed and the contract is not honoured. Release it before "+"the call"+pick(a.prog.described, ".", ", or prove the callee cannot throw (`noexcept`, or vouch it `@nothrow`)."))
		} else {
			resName := a.originRes[o]
			if !has(a.prog.resources, resName) {
				continue
			}
			a.throwReported[o] = true
			a.addDiag(s.line, "LEAK_ON_THROW", "'"+resName+"' ("+disp+") is owned here but '"+s.a+"' may throw — on that "+"path it is never released. "+pick(a.prog.described, "Release it before the call.", "Hold it in an RAII owner (unique_ptr / an `@raii` class), "+"release it before the call, or prove the callee cannot throw (`noexcept`, or vouch "+"it `@nothrow`; `-fno-exceptions` turns the axis off for a no-exception build)."))
		}
	}
}
func (a *analyzer) scanLongjmp(s *stmt, st stateMap, nst nullState) {
	callee := s.a
	if (s.off & 4) != 0 {
		if (s.off&8) != 0 && a.curCovered {
			a.addDiag(s.line, "UNKNOWN_LONGJMP_TARGET", "'"+callee+"' may longjmp, but koichiro cannot tell whether it jumps back to this "+"function's setjmp or out of it. Declare where it jumps: `@longjmps_to(<jmp_buf>)` on "+"its declaration, or `longjmps: <jmp_buf>` in `@contract`.")
		}
		for _, cand := range strings.Split(s.bKey, ",") {
			f := strings.Split(cand, ":")
			if len(f) != 2 {
				continue
			}
			a.landingDeposits[atoi(f[0])] = append(a.landingDeposits[atoi(f[0])], a.currentPath(st, nst))
			a.reportSkippedDestructors(s, "'"+callee+"' may longjmp back to this function's setjmp", atoi(f[1]))
		}
		if (s.off & 32) == 0 {
			return
		}
	}
	always := (s.off & 1) != 0
	jumps := pick(always, "'"+callee+"' jumps out of this function", "'"+callee+"' may longjmp")
	if (s.off&16) != 0 && a.curCovered {
		t := strings.Split(s.cKey, "\t")
		a.addDiag(s.line, "LONGJMP_TARGET_MISMATCH", "this function is declared to longjmp to `"+t[0]+"`, but "+pick(always, "'"+callee+"' jumps", "'"+callee+"' may jump")+" to "+pick(len(t) > 1 && len(t[1]) > 0, "`"+t[1]+"`", "a target it does not declare")+". Correct the declaration, or the jump.")
	}
	if (s.off&2) == 0 && a.curCovered {
		a.addDiag(s.line, "UNDECLARED_LONGJMP", pick(always, "this function calls '"+callee+"'", jumps)+", so a call to this function may longjmp, but it is not declared `@longjmps`. Declare "+"it, so that every caller treats a call to it as a possible jump (or catch the jump here "+"with setjmp).")
	}
	for _, o := range st.owned(a.nextOrigin) {
		if !has(st, o) || !st[o].has(asOwned) {
			continue
		}
		if has(a.leakedOrigins, o) || has(a.longjmpReported, o) {
			continue
		}
		if has(a.borrowedOrigins, o) || st[o].has(asMaybeFreed) || has(a.undeclaredParams, o) || has(a.raiiOrigins, o) || has(a.fieldOrigins, o) || has(a.arenaObjects, o) {
			continue
		}
		disp := get(a.originDisp, o, "?")
		if has(a.contractOrigins, o) {
			a.longjmpReported[o] = true
			a.addDiag(s.line, "LEAK_ON_LONGJMP", "'"+disp+"' is declared "+a.contractWord(get(a.contractKind, o, "frees"))+" but is still owned when "+jumps+" — "+"on that path it is never freed and the contract is not honoured. Release it "+"before the call.")
		} else {
			resName := a.originRes[o]
			if !has(a.prog.resources, resName) {
				continue
			}
			a.longjmpReported[o] = true
			a.addDiag(s.line, "LEAK_ON_LONGJMP", "'"+resName+"' ("+disp+") is owned here but "+jumps+" — "+"on that path it is never released. Release it before the call.")
		}
	}
	a.reportSkippedDestructors(s, jumps, 0)
}
func (a *analyzer) reportSkippedDestructors(s *stmt, jumps string, afterLine int) {
	if !a.curCovered || a.silent {
		return
	}
	for _, entry := range strings.Split(s.b, "\n") {
		f := strings.Split(entry, "\t")
		if len(f) != 3 {
			continue
		}
		if atoi(f[2]) <= afterLine {
			continue
		}
		id := f[0] + "@" + f[2]
		if has(a.skippedReported, id) {
			continue
		}
		a.skippedReported[id] = true
		a.addDiag(s.line, "LONGJMP_SKIPS_DESTRUCTOR", "'"+f[0]+"' ("+f[1]+", line "+f[2]+") is in scope when "+jumps+": the jump skips its destructor, which C++ makes undefined behaviour. "+"Keep objects with a destructor out of the scopes a longjmp can leave, or report the "+"error with an exception instead.")
	}
}
func (a *analyzer) settleRealloc(key string, nonNull bool, nst nullState) {
	if !has(a.reallocTie, key) {
		return
	}
	t := a.reallocTie[key]
	if !t.isResult {
		return
	}
	delete(a.reallocTie, key)
	delete(a.reallocTie, t.other)
	nst[key] = pick(nonNull, nkNonNull, nkNull)
	if nonNull {
		a.staleAfterRealloc[t.other] = true
	}
}
func (a *analyzer) reallocUnsettled(key, disp string, line int, verb string) bool {
	if has(a.reallocTie, key) {
		t := a.reallocTie[key]
		res := t.resDisp
		src := t.srcDisp
		a.addDiag(line, "REALLOC_UNVERIFIED", "'"+disp+"' is one half of `"+res+" = realloc("+src+", …)` at line "+strconv.Itoa(t.line)+", whose result has not been null-checked: on OOM realloc returns NULL and the block is "+"still the one '"+src+"' holds, while on success the block is '"+res+"' and '"+src+"' is dangling. Which of them names it here is therefore not known. Reconcile first "+"— `if ("+res+") "+src+" = "+res+";` — before it is "+verb+", or mark this @unsafe.")
		return true
	}
	if has(a.staleAfterRealloc, key) {
		a.addDiag(line, "REALLOC_UNVERIFIED", "'"+disp+"' was resized by a realloc that succeeded, so the block may have moved and "+"'"+disp+"' is a dangling handle to the old one. Use the realloc result instead, or "+"re-bind '"+disp+"' to it (`"+disp+" = <result>;`) before it is "+verb+".")
		return true
	}
	return false
}

// outlives tells whether an object stays reachable for the caller: it was stored in something the
// function was given, or handed on under any of its names.
func (a *analyzer) outlives(o, depth int) bool {
	for k, v := range a.varOrigin {
		if v == o && a.baseEscaped[k] {
			return true
		}
	}
	if !has(a.fieldOrigins, o) || depth > 16 {
		return false
	}
	base := a.fieldBase[o]
	if base == "" || a.baseEscaped[base] {
		return true
	}
	bo, bound := a.varOrigin[base]
	return bound && bo != o && a.outlives(bo, depth+1)
}

func (a *analyzer) fieldExitLeak(o int, st stateMap) {
	baseKey := a.fieldBase[o]
	if len(baseKey) == 0 {
		return
	}
	if has(a.baseEscaped, baseKey) {
		return
	}
	baseDisp := ""
	if has(a.varOrigin, baseKey) {
		if st[a.varOrigin[baseKey]] != asOwned || a.outlives(a.varOrigin[baseKey], 0) {
			return
		}
		baseDisp = get(a.originDisp, a.varOrigin[baseKey], "?")
	} else {
		if slices.Contains(a.prog.LocalPtrVars, ir.ID(baseKey)) {
			return
		}
		fd := a.originDisp[o]
		arrow := strings.Index(fd, "->")
		if arrow <= 0 {
			arrow = strings.Index(fd, "[")
		}
		baseDisp = baseKey[strings.LastIndex(baseKey, "@")+1:]
		if arrow > 0 {
			baseDisp = fd[:arrow]
		}
	}
	dropped := set[string]{}
	for k := range a.varOrigin {
		dropped[k] = true
	}
	if has(a.storedOrigins, o) && st[o].has(asOwned) { // like a variable: one way on which it is owned is enough
		if owned := maps.Clone(st); !st[o].has(asEscaped) || st[o].has(asAdopted) {
			owned[o] = asOwned
			st = owned
		}
	}
	a.fieldOrphanLeak(o, st, dropped, "when its container '"+baseDisp+"' goes out of scope still owning it — free the field before the container is lost")
}
func (a *analyzer) scanLeftover(st stateMap) {
	for _, o := range sortedKeys(a.leftover) {
		line := a.leftover[o]
		if has(a.leakedOrigins, o) || !has(st, o) || st[o] == 0 || st[o]&^(asFreed|asMoved) != 0 {
			continue
		}
		a.leakedOrigins[o] = true
		resName := a.originRes[o]
		if has(a.contractOrigins, o) {
			a.addDiag(line, "CONTRACT_NOT_HONORED", "one variable names either this object or '"+get(a.originDisp, o, "?")+"', and only one of the two is freed")
		} else if has(a.prog.resources, resName) {
			a.addDiag(line, "LEAK", "leak: '"+resName+"' allocated here is one of two objects that "+"one variable may name, and only one of the two is released")
		}
	}
}

// contractLeft reports a parameter that the function declares to release and does not.
func (a *analyzer) contractLeft(o int) {
	a.leakedOrigins[o] = true
	kind := get(a.contractKind, o, "frees")
	a.addDiag(a.originDecl[o], "CONTRACT_NOT_HONORED", "'"+get(a.originDisp, o, "?")+"' is declared "+a.contractWord(kind)+pick(kind == "frees", " but is not freed", " but nothing here is shown to take it over: it is not released, handed on, "+"or stored where koichiro follows it, and the caller has given it up"))
}

func (a *analyzer) scanLeaks(st stateMap) {
	a.scanLeftover(st)
	for _, o := range st.owned(a.nextOrigin) {
		if has(st, o) && st[o].has(asOwned) && !has(a.leakedOrigins, o) {
			a.leakOne(o, st, true)
		}
	}
}
func (a *analyzer) leakOne(o int, st stateMap, atExit bool) {
	if has(a.borrowedOrigins, o) || st[o].has(asMaybeFreed) || has(a.undeclaredParams, o) || has(a.raiiOrigins, o) {

	} else if has(a.fieldOrigins, o) {
		a.fieldExitLeak(o, st)
	} else if has(a.contractOrigins, o) {
		a.contractLeft(o)
	} else if atExit && a.hasFinally && !a.passedFinally {
		a.leakedOrigins[o] = true
		a.addDiag(a.originDecl[o], "FINALLY_BYPASSED", "'"+get(a.originRes, o, "?")+"' is owned here but this path exits without "+"routing through the declared cleanup funnel '"+a.finallyName+"' — `goto "+a.finallyName+"` so the release happens at the funnel (declared `@goto_finally`).")
	} else {
		a.leakedOrigins[o] = true
		resName := a.originRes[o]
		if has(a.prog.resources, resName) {
			a.addDiag(a.originDecl[o], "LEAK", "leak: '"+resName+"' allocated here is never freed or moved")
		}
	}
}
func (a *analyzer) leakOrphans(st stateMap) {
	named := make([]bool, a.nextOrigin)
	for _, o := range a.varOrigin {
		if o < len(named) {
			named[o] = true
		}
	}
	for _, o := range st.owned(a.nextOrigin) {
		if named[o] || !st[o].has(asOwned) || has(a.fieldOrigins, o) || has(a.raiiOrigins, o) || has(a.borrowedOrigins, o) || has(a.undeclaredParams, o) {
			continue
		}
		if !has(a.leakedOrigins, o) {
			a.leakOne(o, st, false)
		}
		delete(st, o)
	}
}
func (a *analyzer) checkReturn(s *stmt, st stateMap, nst nullState) {
	key := keyA(s)
	if len(key) == 0 {
		return
	}
	if nst[key] == nkNull {
		return
	}
	if has(a.localAddrVars, key) {
		a.addDiag(s.line, "DANGLING_RETURN", "returns '"+s.a+"', a pointer into a local that does not outlive the return")
		return
	}
	if has(a.varOrigin, key) {
		if a.handleMoved(key) {
			a.addDiag(s.line, "DANGLING_RETURN", "returns '"+s.a+"' after its ownership was moved away (dangling pointer)")
			return
		}
		o := a.varOrigin[key]
		cur := st[o]
		if has(a.originRes, o) && len(a.originRes[o]) > 0 {
			a.curReturned[a.originRes[o]] = true
		}
		if cur.has(asFreed) && !has(a.nulledByRelease, key) {
			a.addDiag(s.line, "DANGLING_RETURN", "returns '"+s.a+"' after it has been freed (dangling pointer)")
		} else if cur.has(asFreed) {
			if cur.has(asOwned) {
				st[o] = asMoved
			}
		} else if cur.has(asMoved) {
			a.addDiag(s.line, "DANGLING_RETURN", "returns '"+s.a+"' after its ownership was moved away (dangling pointer)")
		} else if a.arenaDead(o, st) {
			a.addDiag(s.line, "BORROW_OUTLIVES_OWNER", "returns '"+s.a+"' after its arena was destroyed (dangling into a freed region)")
		} else if st[o].has(asMaybeFreed) {
			mb := a.maybeFreedBy[o]
			a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE", "use-after-free risk: returns '"+s.a+"' which may already have been freed by '"+mb.callee+"' at line "+strconv.Itoa(mb.line)+" (its body frees it, but declares no "+a.cw("frees")+" contract, so the transfer is unverifiable). Declare "+a.cw("frees")+" there if it takes ownership "+"(then this is a confirmed bug to fix), or "+a.cw("borrows")+" if it does not.")
			if cur.has(asOwned) {
				st[o] = asMoved
			}
		} else if cur.has(asOwned) {
			st[o] = asMoved
		}
	}
}
func (a *analyzer) dischargeNull(key string, st stateMap) {
	if has(a.reallocTie, key) && a.reallocTie[key].isResult {
		return
	}
	if has(a.varOrigin, key) {
		o := a.varOrigin[key]
		if has(st, o) && st[o].has(asOwned) {
			st[o] = 0
		}
	}
	prefix := key + "::"
	for k, o := range a.varOrigin {
		if strings.HasPrefix(k, prefix) && has(st, o) && st[o].has(asOwned) {
			st[o] = 0
		}
	}
}

func (a *analyzer) arenaDead(o int, st stateMap) bool {
	arena, ok := a.arenaOf[o]
	return ok && st[arena].has(asFreed)
}
