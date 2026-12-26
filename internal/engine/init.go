package engine

import (
	"maps"
	"slices"
)

// initDiverges reports whether control does not reach the end of stmts.
func initDiverges(stmts []*stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	last := stmts[len(stmts)-1]
	return last.kind == stInstr && (last.ik == ikReturn || last.ik == ikGoto)
}

// initLeaves reports whether control does not go on to the statement after s.
func initLeaves(s *stmt) bool {
	if s.kind != stInstr {
		return false
	}
	switch s.ik {
	case ikReturn, ikBreak, ikContinue, ikGoto:
		return true
	}
	return false
}

// initHasComputedGoto reports whether body holds a jump whose target is not known.
func initHasComputedGoto(body []*stmt) bool {
	any := func(lists [][]*stmt) bool { return slices.ContainsFunc(lists, initHasComputedGoto) }
	for _, s := range body {
		found := false
		switch s.kind {
		case stInstr:
			found = s.ik == ikUnsupportedGoto
		case stIf:
			found = initHasComputedGoto(s.thenBody) || initHasComputedGoto(s.elseBody)
		case stLoop:
			found = initHasComputedGoto(s.loopBody)
		case stSwitch:
			found = any(s.cases)
		case stTry:
			found = initHasComputedGoto(s.tryBody) || any(s.handlers)
		}
		if found {
			return true
		}
	}
	return false
}

// initDropRepeats removes from found[caseStart:] what found[mark:caseStart] says already: a case
// that another one falls through into is analysed once for each.
func initDropRepeats(found []Finding, mark, caseStart int) []Finding {
	kept := found[:caseStart:caseStart]
	for _, d := range found[caseStart:] {
		if !slices.ContainsFunc(found[mark:caseStart], func(e Finding) bool {
			return e.Line == d.Line && e.Code == d.Code && e.Message == d.Message
		}) {
			kept = append(kept, d)
		}
	}
	return kept
}

func initInter(x, y set[string]) set[string] {
	both := make(set[string])
	for k := range x {
		if y[k] {
			both[k] = true
		}
	}
	return both
}

// analyzeInit reports every read of a local that is not assigned on every path that reaches it.
func analyzeInit(fn *function) []Finding {
	var found []Finding
	labelIn := make(map[string]set[string])
	computed := initHasComputedGoto(fn.body)
	var walk func(stmts []*stmt, asgn set[string]) set[string]
	walk = func(stmts []*stmt, start set[string]) set[string] {
		asgn := maps.Clone(start)
		gone := false
		for _, s := range stmts {
			if s.kind == stLabel {
				if computed {
					asgn = make(set[string])
				} else if in, ok := labelIn[s.labelName]; ok {
					if gone {
						asgn = maps.Clone(in)
					} else {
						asgn = initInter(asgn, in)
					}
				}
				gone = false
				continue
			}
			if initLeaves(s) {
				gone = true
			}
			switch s.kind {
			case stInstr:
				switch s.ik {
				case ikGoto:
					if in, ok := labelIn[s.a]; ok {
						labelIn[s.a] = initInter(in, asgn)
					} else {
						labelIn[s.a] = maps.Clone(asgn)
					}
				case ikInitWrite:
					asgn[s.aKey] = true
				case ikInitRead:
					if !asgn[s.aKey] {
						found = append(found, Finding{Line: s.line, Code: "USE_OF_UNINITIALIZED",
							Message: "'" + s.a + "' is read here but is not definitely assigned on every path " +
								"reaching this point — it may hold an indeterminate value (a wild pointer / " +
								"garbage int). Assign it on every branch before use, or initialise it at its " +
								"declaration."})
						asgn[s.aKey] = true
					}
				}
			case stIf:
				thenA, elseA := walk(s.thenBody, asgn), walk(s.elseBody, asgn)
				td, ed := initDiverges(s.thenBody), initDiverges(s.elseBody)
				switch {
				case td && !ed:
					asgn = elseA
				case ed && !td:
					asgn = thenA
				case !td && !ed:
					asgn = initInter(thenA, elseA)
				}
			case stLoop:
				walk(s.loopBody, asgn)
			case stSwitch:
				var acc set[string]
				mark := len(found)
				for _, c := range s.cases {
					caseStart := len(found)
					out := walk(c, asgn)
					found = initDropRepeats(found, mark, caseStart)
					if initDiverges(c) {
						continue
					}
					if acc == nil {
						acc = out
					} else {
						acc = initInter(acc, out)
					}
				}
				if s.hasDefault && acc != nil {
					asgn = acc
				}
			case stTry:
				acc := walk(s.tryBody, asgn)
				for _, h := range s.handlers {
					out := walk(h, asgn)
					if !initDiverges(h) {
						acc = initInter(acc, out)
					}
				}
				asgn = acc
			}
		}
		return asgn
	}
	for {
		before := maps.Clone(labelIn)
		found = nil
		walk(fn.body, make(set[string]))
		if maps.EqualFunc(labelIn, before, maps.Equal[set[string], set[string]]) {
			return found
		}
	}
}
