package engine

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

const unstructuredGotoMsg = "control flow through `goto` here is not statically verifiable — a backward jump " +
	"(goto-loop), a jump into a nested block, or a computed goto, none of which koichiro " +
	"models. Such jumps are hard to follow for both analysis and review, so ownership " +
	"cannot be tracked across them. Restructure into structured control flow (a loop, " +
	"early returns, or a single forward cleanup ladder of labels) so the release / " +
	"lifetime of each pointer is checkable."

// passLimit is how many passes over a loop may settle its state.
const passLimit = 16

func mergeStateInto(dst, src stateMap) {
	for o, v := range src {
		if d, ok := dst[o]; !ok || d|v != d {
			dst[o] = d | v
		}
	}
}

func mergeNullInto(dst, src nullState) {
	for k, v := range src {
		switch d := dst[k]; {
		case v == d || d == nkMaybe:
		case v == nkMaybe || d == nkMaybe || v == nkNull || d == nkNull:
			dst[k] = nkMaybe
		default:
			dst[k] = nkNonNull
		}
	}
	for k, d := range dst {
		if d == nkNull && src[k] != nkNull {
			dst[k] = nkMaybe
		}
	}
}

func (f flow) merge(other flow) {
	mergeStateInto(f.st, other.st)
	mergeNullInto(f.nst, other.nst)
}

// dropOrphanedFreed removes the origins that are done and that no handle refers to.
func dropOrphanedFreed(st stateMap, varOrigin map[string]int) {
	done, top := 0, 0
	for o, s := range st {
		if !s.has(asOwned) && s.has(asFreed|asMoved) {
			done, top = done+1, max(top, o)
		}
	}
	if done == 0 {
		return
	}
	live := make([]bool, top+1)
	for _, o := range varOrigin {
		if o <= top {
			live[o] = true
		}
	}
	for o, s := range st {
		if !s.has(asOwned) && s.has(asFreed|asMoved) && !live[o] {
			delete(st, o)
		}
	}
}

// repeatsWhileNull drops what cannot be owned when a loop that repeats while a variable is null
// goes round again.
func repeatsWhileNull(s *stmt, st stateMap, varOrigin map[string]int) {
	if !s.doWhile {
		return
	}
	for _, p := range s.whileNull {
		if o, ok := varOrigin[p.key]; ok && st[o].has(asOwned) {
			st[o] = 0
		}
	}
}

func (a *analyzer) currentPath(st stateMap, nst nullState) pathState {
	return pathState{flow{st, nst}, a.bindings}.clone()
}

func (a *analyzer) throwTo(st stateMap, nst nullState, ty string) {
	top := len(a.tryFrames) - 1
	a.tryFrames[top] = append(a.tryFrames[top], deposit{flow{st, nst}.clone(), ty})
}

func (a *analyzer) sameOriginKind(o1, o2 int) bool {
	for _, s := range []set[int]{a.borrowedOrigins, a.arenaObjects, a.contractOrigins, a.raiiOrigins,
		a.undeclaredParams, a.fieldOrigins, a.throwReported, a.longjmpReported} {
		if s[o1] != s[o2] {
			return false
		}
	}
	return has(a.arenaOf, o1) == has(a.arenaOf, o2)
}

// joinBindings joins the bindings of another path into the current ones. Where a handle refers to
// two origins, their states are joined, and the origins become one if they are of the same kind.
func (a *analyzer) joinBindings(st stateMap, other bindings) {
	unify := map[int]int{}
	for k, o := range other.movedHandles {
		if !a.handleMoved(k) && get(other.varOrigin, k, -1) == o {
			a.movedHandles[k] = o
		}
	}
	for k, interior := range other.interiorVar {
		if interior {
			a.interiorVar[k] = true
		}
	}
	for k, mine := range a.interiorOff {
		if theirs, ok := other.interiorOff[k]; !ok || theirs != mine {
			a.interiorOff[k] = offsetUnknown
		}
	}
	for k := range other.interiorOff {
		if !has(a.interiorOff, k) {
			a.interiorOff[k] = offsetUnknown
		}
	}
	for k, v := range other.reallocTie {
		if !has(a.reallocTie, k) {
			a.reallocTie[k] = v
		}
	}
	maps.Copy(a.staleAfterRealloc, other.staleAfterRealloc)
	var differ []string // mostly few of the handles
	for k, o := range other.varOrigin {
		if mine, bound := a.varOrigin[k]; !bound || mine != o {
			differ = append(differ, k)
		}
	}
	slices.Sort(differ)
	for _, k := range differ {
		o1 := other.varOrigin[k]
		o2, bound := a.varOrigin[k]
		if !bound {
			a.varOrigin[k] = o1
			if !a.interiorVar[k] {
				a.interiorVar[k] = other.interiorVar[k]
			}
			continue
		}
		if o2 == o1 || !has(st, o1) {
			continue
		}
		bothOwned := st[o2] == asOwned && st[o1] == asOwned
		st[o2] |= st[o1]
		if !a.sameOriginKind(o1, o2) {
			continue
		}
		unify[o1] = o2
		if bothOwned && !a.borrowedOrigins[o2] && !a.arenaObjects[o2] && !a.undeclaredParams[o2] &&
			!a.raiiOrigins[o2] && !a.fieldOrigins[o2] && !a.listOrigins[o2] && !a.listOrigins[o1] {
			behind := -1
			for kk, oo := range other.varOrigin {
				if kk != k && oo == o2 {
					behind = o2
				}
			}
			for kk, oo := range a.varOrigin {
				if kk != k && oo == o1 {
					behind = o1
				}
			}
			if behind >= 0 {
				a.leftover[o2] = a.originDecl[behind]
			}
		}
		for kk, oo := range a.varOrigin {
			if kk != k && oo == o2 {
				a.conflatedOrigins[o2] = true
			}
		}
		for kk, oo := range other.varOrigin {
			if kk != k && oo == o1 {
				a.conflatedOrigins[o2] = true
			}
		}
	}
	for k, o := range a.varOrigin {
		if to, ok := unify[o]; ok {
			a.varOrigin[k] = to
		}
	}
	for k, o := range a.movedHandles {
		if to, ok := unify[o]; ok {
			a.movedHandles[k] = to
		}
	}
	for o1 := range unify {
		delete(st, o1)
	}
	maps.Copy(a.ambiguousHandles, other.ambiguousHandles)
	a.addUnknown(other.unknownOrigin)
	for k := range a.unknownOrigin {
		if o, ok := other.varOrigin[k]; ok {
			delete(a.unknownOrigin, k)
			a.ambiguousHandles[k] = true
			a.varOrigin[k] = o
			a.interiorVar[k] = other.interiorVar[k]
		}
	}
	for k := range a.unknownOrigin {
		delete(a.varOrigin, k)
		delete(a.interiorVar, k)
	}
}

// addUnknown adds handles that are not followed on another path: one that is bound here is
// ambiguous from then on.
func (a *analyzer) addUnknown(unknown set[string]) {
	for k := range unknown {
		if has(a.varOrigin, k) {
			a.ambiguousHandles[k] = true
		} else {
			a.unknownOrigin[k] = true
		}
	}
}

// enterJoin makes the join of paths the current state and returns its flow.
func (a *analyzer) enterJoin(paths []pathState) flow {
	first := paths[0].clone()
	a.bindings = first.bindings
	for _, p := range paths[1:] {
		first.merge(p.flow)
		a.joinBindings(first.st, p.bindings)
	}
	return first.flow
}

func (a *analyzer) predSays(key string) (known, nonZero bool) {
	f, ok := a.predFacts[key]
	if key == "" || !ok {
		return false, false
	}
	return true, !f.exact || f.val != 0
}

func dropJmpChanged(nst nullState, id int) {
	prefix := jmpChangedPrefix + strconv.Itoa(id) + ":"
	for k := range nst {
		if strings.HasPrefix(k, prefix) {
			delete(nst, k)
		}
	}
}

// landingPart is the switch over a landing site with the cases one kind of return enters.
func landingPart(s *stmt, mask []bool, noMatch bool) *stmt {
	part := &stmt{line: s.line, kind: stSwitch, hasDefault: !noMatch}
	for i, c := range s.cases {
		if i < len(mask) && mask[i] {
			part.cases = append(part.cases, c)
			value := noCaseValue
			if i < len(s.caseValues) {
				value = s.caseValues[i]
			}
			part.caseValues = append(part.caseValues, value)
		}
	}
	return part
}

// analyzeBody follows the statements from the state in f, which it changes, and reports whether
// no path reaches the end.
func (a *analyzer) analyzeBody(body []*stmt, f *flow) bool {
	gone := false
	for _, s := range body {
		if s.kind == stLabel {
			if slices.Contains(a.prog.NoreturnLabels, s.labelName) {
				gone = true
				continue
			}
			if slices.Contains(a.prog.FinallyLabels, s.labelName) {
				a.passedFinally = true
			}
			if a.gotoMode {
				var incoming []pathState
				if !gone {
					a.leakOrphans(f.st)
					incoming = append(incoming, a.currentPath(f.st, f.nst).settled())
				}
				for _, p := range a.pendingLabels[s.labelName] {
					incoming = append(incoming, p.settled())
				}
				delete(a.pendingLabels, s.labelName)
				if len(incoming) > 0 {
					*f = a.enterJoin(incoming)
					gone = false
				}
			}
			continue
		}
		if gone {
			continue
		}
		switch s.kind {
		case stInstr:
			gone = a.instruction(s, f)
		case stIf:
			gone = a.branch(s, f)
		case stTry:
			gone = a.try(s, f)
		case stLoop:
			a.loop(s, f)
		case stSwitch:
			gone = a.switchCases(s, f)
		}
	}
	return gone
}

// instruction applies one instruction and reports whether the path ends there.
func (a *analyzer) instruction(s *stmt, f *flow) bool {
	switch s.ik {
	case ikReturn:
		a.checkReturn(s, f.st, f.nst)
		a.scanLeaks(f.st)
		return true
	case ikThrow:
		if len(a.tryFrames) > 0 {
			a.throwTo(f.st, f.nst, s.b)
		} else {
			a.checkNothrow(s.line, "it throws")
			a.scanLeaks(f.st)
		}
		return true
	case ikNoReturn:
		if s.off == 0 {
			return true
		}
		if a.curCovered {
			a.addDiag(s.line, "CONTRACT_NOT_HONORED", "the label '"+s.a+"' is declared "+
				a.cw("goto_noreturn")+", so what is still owned there counts as gone with the "+
				"program, but "+s.b+". End the program there on every path, or remove "+
				a.cw("goto_noreturn")+" from the label.")
		}
	case ikMayLongjmp:
		a.scanLongjmp(s, f.st, f.nst)
		return s.off&1 != 0
	case ikBreak:
		a.leakOrphans(f.st)
		a.breakStates = append(a.breakStates, a.currentPath(f.st, f.nst))
		return true
	case ikContinue:
		a.leakOrphans(f.st)
		a.continueStates = append(a.continueStates, a.currentPath(f.st, f.nst))
		return true
	case ikGoto:
		if slices.Contains(a.prog.NoreturnLabels, s.a) {
			return true
		}
		if a.gotoMode && a.modelledGotos[s] {
			a.leakOrphans(f.st)
			a.pendingLabels[s.a] = append(a.pendingLabels[s.a], a.currentPath(f.st, f.nst))
			return true
		}
		if a.curCovered {
			a.addDiag(s.line, "UNSTRUCTURED_GOTO", unstructuredGotoMsg)
		}
	default:
		a.applyInstr(s, f.st, f.nst)
	}
	return false
}

func (a *analyzer) branch(s *stmt, f *flow) bool {
	if s.landingId > 0 {
		dropJmpChanged(f.nst, s.landingId)
		return a.analyzeBody(pick(s.landingThen, s.elseBody, s.thenBody), f)
	}
	if known, nonZero := a.predSays(s.predKey); known {
		return a.analyzeBody(pick(nonZero == s.predThenNonZero, s.thenBody, s.elseBody), f)
	}
	// what a branch establishes on its side
	enter := func(f flow, isThen bool) {
		if s.predKey != "" {
			a.predFacts[s.predKey] = predFact{exact: s.predThenNonZero != isThen}
		}
		for _, v := range pick(isThen, s.nonNullThen, s.nonNullElse) {
			f.nst[v.key] = nkNonNull
			a.settleRealloc(v.key, true, f.nst)
		}
		if s.condKey != "" {
			if s.condThenNonNull == isThen {
				f.nst[s.condKey] = nkNonNull
				a.settleRealloc(s.condKey, true, f.nst)
			} else {
				a.dischargeNull(s.condKey, f.st)
				a.settleRealloc(s.condKey, false, f.nst)
			}
		}
	}
	bind0, pred0, escaped0 := a.bindings.clone(), maps.Clone(a.predFacts), maps.Clone(a.baseEscaped)

	thenF := f.clone()
	enter(thenF, true)
	thenGone := a.analyzeBody(s.thenBody, &thenF)
	if !thenGone {
		a.leakOrphans(thenF.st)
	}
	bind1, pred1, escaped1 := a.bindings, a.predFacts, a.baseEscaped
	dropOrphanedFreed(thenF.st, bind1.varOrigin)

	a.bindings, a.predFacts, a.baseEscaped = bind0, pred0, escaped0
	elseF := *f // what is known before the branch is not needed again
	enter(elseF, false)
	elseGone := a.analyzeBody(s.elseBody, &elseF)
	if !elseGone {
		a.leakOrphans(elseF.st)
	}
	dropOrphanedFreed(elseF.st, a.varOrigin)

	switch {
	case thenGone && elseGone:
		return true
	case thenGone:
		*f = elseF
	case elseGone:
		*f = thenF
		a.bindings, a.predFacts, a.baseEscaped = bind1, pred1, escaped1
	default:
		*f = thenF
		f.merge(elseF)
		for k, v := range a.predFacts {
			if other, ok := pred1[k]; !ok || other != v {
				delete(a.predFacts, k)
			}
		}
		for k := range a.baseEscaped {
			if !escaped1[k] {
				delete(a.baseEscaped, k)
			}
		}
		a.joinBindings(f.st, bind1)
	}
	return false
}

func (a *analyzer) try(s *stmt, f *flow) bool {
	a.tryFrames = append(a.tryFrames, nil)
	bodyF := *f // what is known before the body is not needed again
	bodyGone := a.analyzeBody(s.tryBody, &bodyF)
	top := len(a.tryFrames) - 1
	deposits := a.tryFrames[top]
	a.tryFrames = a.tryFrames[:top]
	var exits []flow
	if !bodyGone {
		exits = append(exits, bodyF)
	}
	var unknown, unmatched []deposit
	for _, d := range deposits {
		if d.ty != "" {
			unmatched = append(unmatched, d)
		} else {
			unknown = append(unknown, d)
		}
	}
	for i, h := range s.handlers {
		ty := ""
		if i < len(s.handlerTypes) {
			ty = s.handlerTypes[i]
		}
		var entry []deposit
		if ty == "..." {
			entry = slices.Concat(unknown, unmatched)
			unknown, unmatched = nil, nil
		} else {
			entry = slices.Clone(unknown)
			var rest []deposit
			for _, d := range unmatched {
				if d.ty == ty {
					entry = append(entry, d)
				} else {
					rest = append(rest, d)
				}
			}
			unmatched = rest
		}
		if len(entry) == 0 {
			continue
		}
		handled := entry[0].clone()
		for _, d := range entry[1:] {
			handled.merge(d.flow)
		}
		if !a.analyzeBody(h, &handled) {
			exits = append(exits, handled)
		}
		if ty == "..." {
			break
		}
	}
	if propagating := slices.Concat(unknown, unmatched); len(propagating) > 0 {
		if len(a.tryFrames) > 0 {
			top := len(a.tryFrames) - 1
			a.tryFrames[top] = append(a.tryFrames[top], propagating...)
		} else {
			st := maps.Clone(propagating[0].st)
			for _, d := range propagating[1:] {
				mergeStateInto(st, d.st)
			}
			a.checkNothrow(s.line, "an exception gets past the handlers of this `try`")
			a.scanLeaks(st)
		}
	}
	if len(exits) == 0 {
		return true
	}
	*f = exits[0]
	for _, e := range exits[1:] {
		f.merge(e)
	}
	return false
}

// loopHead is the state at the head of a loop.
type loopHead struct {
	flow
	varOrigin   map[string]int
	interiorVar map[string]bool
	interiorOff map[string]int
	unknown     set[string]
	ambiguous   set[string]
	moved       map[string]int
}

// enterHead starts a pass over a loop from its head.
func (a *analyzer) enterHead(base world, head loopHead) flow {
	a.world = base.clone()
	a.varOrigin = maps.Clone(head.varOrigin)
	a.interiorVar = maps.Clone(head.interiorVar)
	a.interiorOff = maps.Clone(head.interiorOff)
	a.movedHandles = maps.Clone(head.moved)
	maps.Copy(a.ambiguousHandles, head.ambiguous)
	a.addUnknown(head.unknown)
	a.breakStates, a.continueStates = nil, nil
	return head.flow.clone()
}

// objectFacts is what is known about the objects made in a loop, for its next turn.
type objectFacts struct {
	res, disp, base map[int]string
	decl            map[int]int
	stored, field   set[int]
}

func (a *analyzer) objectFacts() objectFacts {
	return objectFacts{maps.Clone(a.originRes), maps.Clone(a.originDisp), maps.Clone(a.fieldBase),
		maps.Clone(a.originDecl), maps.Clone(a.storedOrigins), maps.Clone(a.fieldOrigins)}
}

func (a *analyzer) recall(k objectFacts) {
	maps.Copy(a.originRes, k.res)
	maps.Copy(a.originDisp, k.disp)
	maps.Copy(a.fieldBase, k.base)
	maps.Copy(a.originDecl, k.decl)
	maps.Copy(a.storedOrigins, k.stored)
	maps.Copy(a.fieldOrigins, k.field)
}

// newObject makes room for an object that `key` is about to name. In the next turn of a loop the
// number `o` still stands for the object of the turn before: what holds that one gets it as `o+1`.
func (a *analyzer) newObject(o int, key string, st stateMap) {
	old := o + 1
	held, older := false, false
	for k, other := range a.varOrigin {
		held = held || k != key && other == o
		older = older || k != key && other == old
	}
	if held {
		for k, other := range a.varOrigin {
			if k != key && other == o {
				a.varOrigin[k] = old
				if a.movedHandles[k] == o && has(a.movedHandles, k) {
					a.movedHandles[k] = old
				}
			}
		}
		if older {
			st[old] |= st[o]
			a.conflatedOrigins[old] = true
		} else {
			st[old] = st[o]
		}
		a.earlier[old] = true
		a.renumber(o, old)
	}
	delete(st, o)
	delete(a.fieldBase, o)
	delete(a.storedOrigins, o)
	delete(a.fieldOrigins, o)
}

// turnEnds gives an object of an earlier turn its first number back where no newer one has it. Else
// the two numbers would change places in every turn, and the passes over a loop never agree.
func (a *analyzer) turnEnds(st stateMap, moved map[string]int) {
	for _, old := range sortedKeys(a.earlier) {
		o := old - 1
		if !has(st, old) || has(st, o) {
			continue
		}
		bound := false
		for _, other := range a.varOrigin {
			bound = bound || other == o
		}
		if bound {
			continue
		}
		for k, other := range a.varOrigin {
			if other == old {
				a.varOrigin[k] = o
			}
		}
		for _, handles := range []map[string]int{a.movedHandles, moved} {
			for k, other := range handles {
				if other == old {
					handles[k] = o
				}
			}
		}
		st[o] = st[old]
		delete(st, old)
		a.renumber(old, o)
	}
}

// align gives the objects a turn of a loop ends with the numbers they have at the head of the loop,
// going by the handles that name them: after `prev = cur; cur = malloc(n)` the two are two objects as
// before, and not one. An object keeps its number where the handles do not agree on another one, and
// where the two are not of the same kind.
func (a *analyzer) align(st stateMap, b bindings, head map[string]int) {
	to, from := map[int]int{}, map[int]int{}
	refused, taken := set[int]{}, set[int]{}
	for k, o := range b.varOrigin {
		h, bound := head[k]
		if !bound {
			continue
		}
		if was, ok := to[o]; ok && was != h {
			refused[o] = true
		}
		if was, ok := from[h]; ok && was != o {
			taken[h] = true
		}
		to[o], from[h] = h, o
	}
	plain := func(o int) bool {
		return !a.borrowedOrigins[o] && !a.arenaObjects[o] && !a.contractOrigins[o] && !a.raiiOrigins[o] &&
			!a.undeclaredParams[o] && !a.listOrigins[o] && !has(a.arenaOf, o)
	}
	maps.DeleteFunc(to, func(o, h int) bool {
		return refused[o] || taken[h] || o != h && (!plain(o) || !plain(h) || !a.sameOriginKind(o, h) ||
			!a.releasedAlike(a.originRes[o], a.originRes[h]) || a.fieldBase[o] != a.fieldBase[h])
	})
	source := map[int]int{}
	for o, h := range to {
		source[h] = o
	}
	for _, o := range sortedKeys(to) { // who has a number that goes to another object gets the one that becomes free
		h := to[o]
		if _, moves := to[h]; moves || o == h {
			continue
		}
		free := o
		for next, ok := source[free]; ok; next, ok = source[free] {
			free = next
		}
		to[h], source[free] = free, h
	}
	old := maps.Clone(st)
	for o := range to {
		delete(st, o)
	}
	for o, h := range to {
		if s, ok := old[o]; ok {
			st[h] = s
		}
	}
	for _, handles := range []map[string]int{b.varOrigin, b.movedHandles} {
		for k, o := range handles {
			if h, ok := to[o]; ok {
				handles[k] = h
			}
		}
	}
}

// releasedAlike tells whether the same functions release two resources.
func (a *analyzer) releasedAlike(r, q string) bool {
	return r == q || r != "" && q != "" && slices.Equal(a.prog.resources[r].Free, a.prog.resources[q].Free)
}

// reallocated names the resource that `realloc` allocates: the one that `free` releases.
func (a *analyzer) reallocated() string {
	for _, name := range sortedKeys(a.prog.resources) {
		if slices.Contains(a.prog.resources[name].Free, "free") {
			return name
		}
	}
	return ""
}

func (a *analyzer) renumber(from, to int) {
	move(a.originRes, from, to)
	move(a.originDisp, from, to)
	move(a.fieldBase, from, to)
	move(a.originDecl, from, to)
	move(a.storedOrigins, from, to)
	move(a.fieldOrigins, from, to)
}

func move[V any](m map[int]V, from, to int) {
	if v, ok := m[from]; ok {
		m[to] = v
	} else {
		delete(m, to)
	}
}

func (a *analyzer) loop(s *stmt, f *flow) {
	base := a.world.clone()
	made := a.objectFacts()
	savedBreak, savedContinue := a.breakStates, a.continueStates
	entry := a.bindings.clone()
	head := loopHead{f.clone(), entry.varOrigin, entry.interiorVar, entry.interiorOff,
		entry.unknownOrigin, entry.ambiguousHandles, entry.movedHandles}
	converged := s.noBackEdge
	for pass := 0; !converged && pass < passLimit; pass++ {
		body := a.enterHead(base, head)
		a.recall(made)
		savedSilent := a.silent
		a.silent = true
		bodyGone := a.analyzeIteration(s, &body)
		a.silent = savedSilent

		next := loopHead{flow: head.flow.clone(), moved: maps.Clone(head.moved)}
		if !bodyGone {
			dropOrphanedFreed(body.st, a.varOrigin)
			a.turnEnds(body.st, nil)
			a.align(body.st, a.bindings, head.varOrigin)
			repeatsWhileNull(s, body.st, a.varOrigin)
			maps.Copy(next.moved, a.movedHandles)
			next.merge(body)
		}
		for i, c := range a.continueStates {
			back := c.settled()
			a.align(back.st, back.bindings, head.varOrigin)
			a.continueStates[i] = back
			repeatsWhileNull(s, back.st, back.varOrigin)
			next.merge(back.flow)
		}
		if !bodyGone {
			// what the passes leave open about a realloc or a move is not carried round
			a.joinBindings(next.st, bindings{varOrigin: head.varOrigin, interiorVar: head.interiorVar,
				interiorOff: head.interiorOff, unknownOrigin: head.unknown, ambiguousHandles: head.ambiguous})
		} else {
			a.varOrigin = maps.Clone(head.varOrigin)
			a.interiorVar = maps.Clone(head.interiorVar)
			a.interiorOff = maps.Clone(head.interiorOff)
			a.unknownOrigin = maps.Clone(head.unknown)
			a.ambiguousHandles = maps.Clone(head.ambiguous)
		}
		for _, c := range a.continueStates {
			a.joinBindings(next.st, c.bindings)
		}
		a.turnEnds(next.st, next.moved) // the join can have kept the number of the earlier turn
		made = a.objectFacts()
		now := a.bindings.clone()
		next.varOrigin, next.interiorVar, next.interiorOff = now.varOrigin, now.interiorVar, now.interiorOff
		next.unknown, next.ambiguous = now.unknownOrigin, now.ambiguousHandles
		if next.equal(head) {
			converged = true
		} else {
			head = next
		}
	}
	if !converged && a.curCovered {
		a.addDiag(s.line, "LOOP_FIXPOINT_LIMIT", "the analysis of this loop did not converge within "+
			strconv.Itoa(passLimit)+" iterations, so states a later iteration reaches may be missing and the "+
			"findings here are incomplete. Split the loop body, or reduce how many variables hand "+
			"ownership on per iteration.")
	}
	last := a.enterHead(base, head)
	a.recall(made)
	lastGone := a.analyzeIteration(s, &last)
	var ranOnce []pathState
	if s.doWhile {
		if !lastGone {
			ranOnce = append(ranOnce, a.currentPath(last.st, last.nst))
		}
		ranOnce = append(ranOnce, a.breakStates...)
		if s.contExits {
			ranOnce = append(ranOnce, a.continueStates...)
		}
	}
	if len(ranOnce) > 0 {
		*f = ranOnce[0].flow.clone()
		for _, p := range ranOnce[1:] {
			f.merge(p.flow)
		}
		for _, p := range ranOnce {
			a.joinBindings(f.st, p.bindings)
		}
	} else {
		a.align(last.st, a.bindings, head.varOrigin)
		*f = head.flow.clone()
		for _, b := range a.breakStates {
			b = b.settled()
			a.align(b.st, b.bindings, head.varOrigin)
			f.merge(b.flow)
			a.joinBindings(f.st, b.bindings)
		}
		before := base.bindings
		before.movedHandles = head.moved
		a.joinBindings(f.st, before)
		for _, c := range a.continueStates {
			a.joinBindings(f.st, c.bindings)
		}
	}
	a.breakStates, a.continueStates = savedBreak, savedContinue
}

func (h loopHead) equal(other loopHead) bool {
	return maps.Equal(h.st, other.st) && maps.Equal(h.nst, other.nst) &&
		maps.Equal(h.varOrigin, other.varOrigin) && maps.Equal(h.interiorVar, other.interiorVar) &&
		maps.Equal(h.interiorOff, other.interiorOff) && maps.Equal(h.unknown, other.unknown) &&
		maps.Equal(h.ambiguous, other.ambiguous) && maps.Equal(h.moved, other.moved)
}

func (a *analyzer) switchCases(s *stmt, f *flow) bool {
	if s.switchLandingId > 0 {
		dropJmpChanged(f.nst, s.switchLandingId)
		return a.analyzeBody([]*stmt{landingPart(s, s.caseFirst, s.firstNoMatch)}, f)
	}
	savedBreak := a.breakStates
	a.breakStates = nil
	merged := stateMap{}
	if !s.hasDefault {
		merged = maps.Clone(f.st)
	}
	anyReach := !s.hasDefault
	entry := a.bindings.clone()
	var reached []bindings
	mark := len(a.diags)
	for _, body := range s.cases {
		caseStart := len(a.diags)
		a.bindings = entry.clone()
		c := f.clone()
		breaks := len(a.breakStates)
		gone := a.analyzeBody(body, &c)
		if !gone {
			a.leakOrphans(c.st)
		}
		a.dropRepeats(mark, caseStart)
		dropOrphanedFreed(c.st, a.varOrigin)
		if !gone {
			anyReach = true
			mergeStateInto(merged, c.st)
		}
		if !gone || len(a.breakStates) > breaks {
			end := a.bindings.clone()
			for _, b := range a.breakStates[breaks:] {
				maps.Copy(end.movedHandles, b.movedHandles)
			}
			reached = append(reached, end)
		}
	}
	for _, b := range a.breakStates {
		anyReach = true
		mergeStateInto(merged, b.settled().st)
	}
	a.breakStates = savedBreak
	if !s.hasDefault {
		reached = append(reached, entry)
	}
	if s.hasDefault && !anyReach {
		return true
	}
	if len(reached) > 0 {
		a.bindings = reached[0]
		for _, r := range reached[1:] {
			a.joinBindings(merged, r)
		}
	}
	f.st = merged
	return false
}

// dropRepeats removes the findings from caseStart on that a case before it drew as well.
func (a *analyzer) dropRepeats(mark, caseStart int) {
	before := a.diags[mark:caseStart]
	kept := a.diags[:caseStart]
	for _, d := range a.diags[caseStart:] {
		if !slices.ContainsFunc(before, func(b Finding) bool {
			return b.Line == d.Line && b.Code == d.Code && b.Message == d.Message
		}) {
			kept = append(kept, d)
		}
	}
	a.diags = kept
}

// runLoopHeader runs the loop's own statements after the body: apart for the paths a continue
// brings there, which it leaves behind as the continue states.
func (a *analyzer) runLoopHeader(s *stmt, gone bool, f *flow) bool {
	header := s.loopBody[s.headerAt:]
	continues := a.continueStates
	a.continueStates = nil
	var after []pathState
	mark := len(a.diags)
	if len(continues) > 0 {
		here := a.currentPath(f.st, f.nst)
		c := a.enterJoin(continues)
		if !a.analyzeBody(header, &c) {
			after = append(after, a.currentPath(c.st, c.nst))
		}
		*f = a.enterJoin([]pathState{here})
	}
	viaContinue := len(a.diags)
	gone = gone || a.analyzeBody(header, f)
	before := a.diags[mark:viaContinue]
	kept := a.diags[:viaContinue]
	for _, d := range a.diags[viaContinue:] {
		if !slices.ContainsFunc(before, func(b Finding) bool { return b.Line == d.Line && b.Code == d.Code }) {
			kept = append(kept, d)
		}
	}
	a.diags = kept
	a.continueStates = append(a.continueStates, after...)
	return gone
}

func (a *analyzer) analyzeIteration(s *stmt, f *flow) bool {
	if !s.doWhile {
		for _, p := range s.whileNull {
			a.dischargeNull(p.key, f.st)
			f.nst[p.key] = nkNull
		}
	}
	var gone bool
	if s.headerAt < 0 || s.headerAt >= len(s.loopBody) {
		gone = a.analyzeBody(s.loopBody, f)
	} else {
		gone = a.analyzeBody(s.loopBody[:s.headerAt], f)
		gone = a.runLoopHeader(s, gone, f)
	}
	if !gone {
		a.leakOrphans(f.st)
	}
	return gone
}

func (a *analyzer) checkOwnedReturn(s *stmt, st stateMap, nst nullState) {
	if !a.curCovered {
		return
	}
	declared, gives, taken := a.cw("owns"), "returns", "its result"
	if s.cKey != "" {
		declared, gives, taken = a.cw("owns")+"("+s.cKey+")", "hands out through '"+s.cKey+"'", "what it receives there"
	}
	broken := func(what string) {
		handed := "returns " + what
		if s.cKey != "" {
			handed = "hands out " + what + " through '" + s.cKey + "'"
		}
		a.addDiag(s.line, "CONTRACT_NOT_HONORED", "this function is declared "+declared+
			", so the caller releases "+taken+", but it "+handed+". Hand out an "+
			"object allocated for the caller, or remove "+declared+" from the function.")
	}
	unproven := func(what string) {
		a.addDiag(s.line, "OWNED_RETURN_UNPROVEN", "this function is declared "+declared+
			", so the caller releases "+taken+", but koichiro cannot tell that it owns what it "+
			gives+": "+what+a.orUnsafe("return"))
	}
	switch s.off {
	case 1:
		broken(s.b)
		return
	case 2:
		unproven(s.b)
		return
	case 3:
		return
	}
	key := keyA(s)
	if nst[key] == nkNull || a.localAddrVars[key] {
		return
	}
	o, bound := a.varOrigin[key]
	if !bound || a.unknownOrigin[key] || a.ambiguousHandles[key] {
		unproven("nothing here says where '" + s.a + "' comes from. If it is the result of a " +
			"function, declare that function " + a.cw("owns"))
		return
	}
	cur := st[o]
	switch {
	case a.interiorVar[key]:
		broken("'" + s.a + "', which points into the middle of a block that has to be released " +
			"from its start")
	case a.arenaObjects[o] || has(a.arenaOf, o):
		broken("'" + s.a + "', which belongs to an arena and is released with it")
	case a.borrowedOrigins[o]:
		broken("'" + s.a + "', which this function only borrows: whoever owns it releases it too")
	case a.raiiOrigins[o]:
		broken("'" + s.a + "', which a destructor here releases")
	case a.undeclaredParams[o]:
		unproven("'" + s.a + "' is a parameter about which nothing is declared. " + a.cw("frees") +
			" on it says that the function takes it over")
	case s.cKey != "" && cur.has(asFreed|asMoved):
		broken("'" + s.a + "', which was released or handed over before")
	case cur.has(asFreed | asMoved | asMaybeFreed):
	case cur.has(asEscaped):
		unproven("'" + s.a + "' was also stored where another owner may release it")
	case has(a.fieldBase, o):
	default:
		for k, at := range a.varOrigin {
			if at == o && k != key && strings.Contains(k, "::") {
				unproven("'" + s.a + "' is also held by a member of an object that outlives the call")
				return
			}
		}
		if strings.Contains(key, "::") {
			unproven("'" + s.a + "' stays in its object, which still holds it. Take it out first " +
				"(set the member to null)")
		}
	}
}

// distinctArguments checks a call that passes two pointers declared to be different objects.
func (a *analyzer) distinctArguments(s *stmt) {
	if !a.curCovered {
		return
	}
	const proven, same, unproven = -1, 1, 2
	bound := func(key string) int {
		if a.unknownOrigin[key] || a.ambiguousHandles[key] {
			return -1
		}
		return get(a.varOrigin, key, -1)
	}
	handedIn := func(o int) bool {
		return a.contractOrigins[o] || a.borrowedOrigins[o] || a.undeclaredParams[o]
	}
	fresh := func(o int) bool {
		return o >= 0 && !handedIn(o) && !a.fieldOrigins[o] && !a.conflatedOrigins[o] &&
			!a.listOrigins[o] && !a.arenaObjects[o]
	}
	verdict := s.off
	switch verdict {
	case 0:
		oa, ob := bound(s.aKey), bound(s.bKey)
		switch {
		case oa >= 0 && oa == ob:
			verdict = pick(a.conflatedOrigins[oa], unproven, same)
		case fresh(oa) && (fresh(ob) || handedIn(ob) || ob < 0 && s.off2&2 != 0),
			fresh(ob) && (handedIn(oa) || oa < 0 && s.off2&1 != 0):
			verdict = proven
		default:
			verdict = unproven
		}
	case 3:
		verdict = pick(fresh(bound(pick(s.off2&4 != 0, s.bKey, s.aKey))), proven, unproven)
	}
	f := strings.Split(s.cKey, "|")
	for len(f) < 2 {
		f = append(f, "")
	}
	switch {
	case len(f) >= 3 && verdict == same:
		a.addDiag(s.line, "DISTINCT_ALIASED",
			"'"+f[0]+"' declares '"+f[1]+"' and '"+f[2]+"' `@distinct`, but here '"+
				s.a+"' and '"+s.b+"' are the same object. Pass different objects, or a copy.")
	case len(f) >= 3 && verdict == unproven:
		a.addDiag(s.line, "DISTINCT_UNPROVEN",
			"'"+f[0]+"' declares '"+f[1]+"' and '"+f[2]+"' `@distinct`, and nothing "+
				"shows that '"+s.a+"' and '"+s.b+"' are different objects here. koichiro can "+
				"tell for distinct variables, distinct members of one struct, separate allocations "+
				"made in this function, a local nothing else has the address of, and what this "+
				"function itself declares `@distinct` or `@unique`.")
	case verdict == same:
		a.addDiag(s.line, "UNIQUE_ALIASED",
			"'"+f[0]+"' declares its parameter '"+f[1]+"' `@unique`, but this call passes '"+
				s.a+"' for it and '"+s.b+"' as another argument, and both point into the same "+
				"object. Pass a separate object, or a copy.")
	case verdict == unproven:
		a.addDiag(s.line, "UNIQUE_UNPROVEN",
			"'"+f[0]+"' declares its parameter '"+f[1]+"' `@unique`, and nothing shows that '"+
				s.a+"', passed for it, and '"+s.b+"', another argument of this call, point to "+
				"different objects. koichiro can tell for distinct variables, distinct members of one "+
				"struct, separate allocations made in this function, and a parameter this function "+
				"itself declares `@unique`.")
	}
}

// samePath reports whether two paths know the same.
func samePath(p, q pathState) bool { return reflect.DeepEqual(p, q) }
