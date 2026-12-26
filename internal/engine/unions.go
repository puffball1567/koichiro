package engine

import (
	"maps"
	"strconv"
)

// unionTags holds the value each tag is known to have.
type unionTags = map[string]int

func unionInter(x, y unionTags) unionTags {
	both := make(unionTags)
	for k, v := range x {
		if w, ok := y[k]; (ok && w == v) || (!ok && v == noCaseValue) {
			both[k] = v
		}
	}
	return both
}

// analyzeTypeConfusion reports every access to a member of a tagged union on a path where the tag
// is not known to have the value that member goes with.
func analyzeTypeConfusion(fn *function) []Finding {
	var found []Finding
	labelIn := make(map[string]unionTags)
	computed := initHasComputedGoto(fn.body)
	var walk func(stmts []*stmt, start unionTags) unionTags
	walk = func(stmts []*stmt, start unionTags) unionTags {
		known := maps.Clone(start)
		gone := false
		for _, s := range stmts {
			if s.kind == stLabel {
				if computed {
					known = make(unionTags)
				} else if in, ok := labelIn[s.labelName]; ok {
					if gone {
						known = maps.Clone(in)
					} else {
						known = unionInter(known, in)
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
						labelIn[s.a] = unionInter(in, known)
					} else {
						labelIn[s.a] = maps.Clone(known)
					}
				case ikVariantAccess:
					value, ok := known[s.bKey]
					if !ok {
						value = noCaseValue
					}
					if value != s.off {
						is := s.b + " == " + strconv.Itoa(s.off)
						found = append(found, Finding{Line: s.line, Code: "TYPE_CONFUSION",
							Message: "'" + s.a + "' is the `@variant` active only when '" + is +
								"', but that discriminant is not proven on this path — reading it here may " +
								"interpret the wrong union member (type confusion). Guard the access with " +
								"if (" + is + ") …, or mark it @unsafe."})
					}
				}
			case stIf:
				thenK, elseK := maps.Clone(known), maps.Clone(known)
				for _, f := range s.tagFacts {
					if f.OnThen {
						thenK[string(f.Key)] = int(f.Value)
					} else {
						elseK[string(f.Key)] = int(f.Value)
					}
				}
				thenK, elseK = walk(s.thenBody, thenK), walk(s.elseBody, elseK)
				td, ed := initDiverges(s.thenBody), initDiverges(s.elseBody)
				switch {
				case td && !ed:
					known = elseK
				case ed && !td:
					known = thenK
				case !td && !ed:
					known = unionInter(thenK, elseK)
				}
			case stLoop:
				walk(s.loopBody, known)
			case stSwitch:
				mark := len(found)
				for i, c := range s.cases {
					in := maps.Clone(known)
					if s.switchKey != "" && i < len(s.caseValues) && s.caseValues[i] != noCaseValue {
						in[s.switchKey] = s.caseValues[i]
					}
					caseStart := len(found)
					walk(c, in)
					found = initDropRepeats(found, mark, caseStart)
				}
			case stTry:
				walk(s.tryBody, known)
				for _, h := range s.handlers {
					walk(h, known)
				}
			}
		}
		return known
	}
	for {
		before := maps.Clone(labelIn)
		found = nil
		walk(fn.body, make(unionTags))
		if maps.EqualFunc(labelIn, before, maps.Equal[unionTags, unionTags]) {
			return found
		}
	}
}
