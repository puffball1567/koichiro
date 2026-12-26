package engine

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Names in a nullState that stand for the locals a jump back to a landing site leaves
// indeterminate, and for those changed since the site was set.
const (
	jmpChangedPrefix = "@jmp-changed:"
	jmpIndetPrefix   = "@jmp-indeterminate:"
)

// parts returns the statement lists inside a statement.
func (s *stmt) parts() [][]*stmt {
	switch s.kind {
	case stIf:
		return [][]*stmt{s.thenBody, s.elseBody}
	case stLoop:
		return [][]*stmt{s.loopBody}
	case stSwitch:
		return s.cases
	case stTry:
		return append([][]*stmt{s.tryBody}, s.handlers...)
	}
	return nil
}

func collectLandingLines(body []*stmt, lines map[int]int) {
	for _, s := range body {
		if s.kind == stTry {
			continue // no landing site in one is modelled
		}
		if s.landingId > 0 {
			lines[s.landingId] = s.line
		}
		if s.switchLandingId > 0 {
			lines[s.switchLandingId] = s.line
		}
		for _, p := range s.parts() {
			collectLandingLines(p, lines)
		}
	}
}

// modelledGotos returns the jumps that can be followed: forward, to a label of a block the goto
// stands in, by a name that occurs once. It is not ok where a label of the function occurs twice.
func modelledGotos(body []*stmt, noreturn []string) (ok bool, gotos set[*stmt]) {
	gotos = set[*stmt]{}
	top := set[string]{}
	for _, s := range body {
		if s.kind == stLabel {
			if top[s.labelName] {
				return false, gotos
			}
			top[s.labelName] = true
		}
	}
	occurs := map[string]int{}
	var count func([]*stmt)
	count = func(body []*stmt) {
		for _, s := range body {
			if s.kind == stLabel {
				occurs[s.labelName]++
			}
			for _, p := range s.parts() {
				count(p)
			}
		}
	}
	count(body)
	var scan func([]*stmt, set[string])
	scan = func(body []*stmt, ahead set[string]) {
		later := map[string]int{}
		for _, s := range body {
			if s.kind == stLabel {
				later[s.labelName]++
			}
		}
		reach := func(name string) bool { return ahead[name] || later[name] > 0 }
		for _, s := range body {
			switch s.kind {
			case stLabel:
				later[s.labelName]--
			case stInstr:
				if s.ik == ikGoto && !slices.Contains(noreturn, s.a) && reach(s.a) && occurs[s.a] == 1 {
					gotos[s] = true
				}
			default:
				inner := maps.Clone(ahead)
				for name, n := range later {
					if n > 0 {
						inner[name] = true
					}
				}
				for _, p := range s.parts() {
					scan(p, inner)
				}
			}
		}
	}
	scan(body, set[string]{})
	return true, gotos
}

func holdsLanding(s *stmt, id int) bool {
	if s.kind == stTry {
		return false
	}
	return s.landingId == id || s.switchLandingId == id || slices.ContainsFunc(s.parts(),
		func(p []*stmt) bool { return containsLanding(p, id) })
}

func containsLanding(body []*stmt, id int) bool {
	return slices.ContainsFunc(body, func(s *stmt) bool { return holdsLanding(s, id) })
}

// analyzeFrom follows the paths that enter body at a landing site inside it.
func (a *analyzer) analyzeFrom(body []*stmt, id int, f *flow) bool {
	i := slices.IndexFunc(body, func(s *stmt) bool { return holdsLanding(s, id) })
	if i < 0 {
		return true
	}
	s := body[i]
	gone := false
	switch s.kind {
	case stIf:
		if s.landingId == id {
			gone = a.analyzeBody(pick(s.landingThen, s.thenBody, s.elseBody), f)
		} else {
			gone = a.analyzeFrom(pick(containsLanding(s.thenBody, id), s.thenBody, s.elseBody), id, f)
		}
	case stSwitch:
		if s.switchLandingId == id {
			gone = a.analyzeBody([]*stmt{landingPart(s, s.caseLanding, s.landingNoMatch)}, f)
			break
		}
		k := len(s.cases) - 1
		for k >= 0 && !containsLanding(s.cases[k], id) {
			k--
		}
		savedBreak := a.breakStates
		a.breakStates = nil
		var exits []pathState
		if !a.analyzeFrom(s.cases[k], id, f) {
			exits = append(exits, a.currentPath(f.st, f.nst).settled())
		}
		for _, b := range a.breakStates {
			exits = append(exits, b.settled())
		}
		a.breakStates = savedBreak
		if len(exits) == 0 {
			gone = true
		} else {
			*f = a.enterJoin(exits)
		}
	case stLoop:
		gone = a.loopFrom(s, id, f)
	default:
		gone = true
	}
	return gone || a.analyzeBody(body[i+1:], f)
}

func (a *analyzer) loopFrom(s *stmt, id int, f *flow) bool {
	savedBreak, savedContinue := a.breakStates, a.continueStates
	a.breakStates, a.continueStates = nil, nil
	var gone bool
	if s.headerAt > 0 && s.headerAt < len(s.loopBody) && containsLanding(s.loopBody[:s.headerAt], id) {
		gone = a.runLoopHeader(s, a.analyzeFrom(s.loopBody[:s.headerAt], id, f), f)
	} else {
		gone = a.analyzeFrom(s.loopBody, id, f)
	}
	var end, continues, exits []pathState
	if !gone {
		end = append(end, a.currentPath(f.st, f.nst).settled())
	}
	for _, c := range a.continueStates {
		continues = append(continues, c.settled())
	}
	for _, b := range a.breakStates {
		exits = append(exits, b.settled())
	}
	a.breakStates, a.continueStates = savedBreak, savedContinue
	heads := slices.Concat(end, continues)
	if s.noBackEdge {
		exits = append(exits, heads...)
	} else {
		if s.doWhile {
			exits = append(exits, end...)
			if s.contExits {
				exits = append(exits, continues...)
			}
		}
		if len(heads) > 0 {
			h := a.enterJoin(heads)
			if !a.analyzeBody([]*stmt{s}, &h) {
				exits = append(exits, a.currentPath(h.st, h.nst))
			}
		}
	}
	if len(exits) == 0 {
		return true
	}
	*f = a.enterJoin(exits)
	return false
}

// analyzeLandings follows the paths on which a call jumps back to a landing site of the function,
// until none brings a new state there.
func (a *analyzer) analyzeLandings(fn *function) {
	ids := sortedKeys(a.landingDeposits)
	if len(ids) == 0 {
		return
	}
	deposits := a.landingDeposits
	post := a.world.clone()
	run := func(id int) {
		a.world = post.clone()
		f := a.enterJoin(deposits[id])
		prefix := jmpChangedPrefix + strconv.Itoa(id) + ":"
		for _, k := range sortedKeys(f.nst) {
			if v, ok := strings.CutPrefix(k, prefix); ok {
				f.nst[jmpIndetPrefix+v] = nkMaybe
				a.clobberLine[v] = a.landingLines[id]
			}
		}
		a.landingDeposits = map[int][]pathState{}
		if !a.analyzeFrom(fn.body, id, &f) {
			a.scanLeaks(f.st)
		}
	}
	converged := false
	for pass := 0; !converged && pass < passLimit; pass++ {
		grown := false
		for k := 0; k < len(ids); k++ {
			savedSilent := a.silent
			a.silent = true
			run(ids[k])
			a.silent = savedSilent
			for _, id := range sortedKeys(a.landingDeposits) {
				if !has(deposits, id) {
					deposits[id] = nil
					ids = append(ids, id)
				}
				for _, d := range a.landingDeposits[id] {
					if !slices.ContainsFunc(deposits[id], func(p pathState) bool { return samePath(p, d) }) {
						deposits[id] = append(deposits[id], d)
						grown = true
					}
				}
			}
		}
		converged = !grown
	}
	if !converged && a.curCovered {
		a.addDiag(fn.line, "LOOP_FIXPOINT_LIMIT", "the paths a longjmp takes back into this "+
			"function's setjmp did not converge within "+strconv.Itoa(passLimit)+" iterations, so the findings on "+
			"them are incomplete. Hold fewer resources across the calls that may jump back.")
	}
	for _, id := range ids {
		run(id)
	}
	a.landingDeposits = map[int][]pathState{}
}
