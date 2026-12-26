package engine

import (
	"slices"
	"strings"
)

func newAnalyzer(prog *program) *analyzer {
	return &analyzer{world: newWorld(), prog: prog, contractKind: map[int]string{},
		lines: lineFacts{setOf(prog.Quarantined...), setOf(prog.EscapesLines...),
			setOf(prog.ReallocLines...), setOf(prog.DeclaredMoves...)}}
}

// analyzeFunc runs the ownership check on a function. One that is not covered keeps only the
// findings in the blocks that are.
func (a *analyzer) analyzeFunc(fn *function, covered bool) {
	kinds := a.contractKind
	*a = analyzer{world: newWorld(), prog: a.prog, diags: a.diags, contractKind: kinds, lines: a.lines,
		curCovered: covered, curNothrow: fn.Nothrow, curReturned: set[string]{}, curReleases: set[string]{},
		landingDeposits: map[int][]pathState{}, landingLines: map[int]int{}, skippedReported: set[string]{},
		clobberLine: map[string]int{}, clobberReported: set[string]{}}
	a.gotoMode, a.modelledGotos = modelledGotos(fn.body, a.prog.NoreturnLabels)
	for _, s := range fn.body {
		if s.kind == stLabel && slices.Contains(a.prog.FinallyLabels, s.labelName) {
			a.hasFinally = true
			if a.finallyName == "" {
				a.finallyName = s.labelName
			}
		}
	}
	mark := len(a.diags)
	a.copyControl(fn)
	f := flow{stateMap{}, nullState{}}
	collectLandingLines(fn.body, a.landingLines)
	if !a.analyzeBody(fn.body, &f) {
		a.scanLeaks(f.st)
	}
	a.analyzeLandings(fn)
	if !covered {
		kept := a.diags[:mark]
		for _, d := range a.diags[mark:] {
			for _, b := range a.prog.CoveredBlocks {
				if b.File == fn.file && d.Line >= b.First && d.Line <= b.Last {
					kept = append(kept, d)
					break
				}
			}
		}
		a.diags = kept
	}
}

// copyControl reports the copies and assignments of owning classes that release a resource twice.
func (a *analyzer) copyControl(fn *function) {
	for _, g := range fn.CopyGaps {
		if g.What == "SELF" {
			a.addDiag(g.Line, "SELF_ASSIGN_UNSAFE",
				"this assigns a '"+g.Cls+"' to itself, and '"+g.Cls+"::operator=' releases a "+
					"member before it reads its source — so this assignment reads memory it just freed. "+
					"Guard the operator (`if (&other != this)`), or build the new value before releasing "+
					"the old one.")
		} else if strings.HasPrefix(g.What, "NO_DESTRUCTOR") {
			_, field, _ := strings.Cut(g.What, " ")
			a.addDiag(g.Line, "LEAK",
				"'"+g.Cls+"' is declared @raii and "+
					pick(strings.HasPrefix(g.What, "NO_DESTRUCTOR_INIT "), "its default member initializer allocates into '",
						"this constructor allocates into '")+field+
					"', but the class declares no destructor of its own (none, or `= default`) — the one "+
					"the compiler generates releases nothing, so every instance leaks it. Write a "+
					"destructor that releases '"+field+"'.")
		} else if elsewhere, ok := strings.CutPrefix(g.What, "CTOR_ELSEWHERE "); ok {
			a.addDiag(g.Line, "RAII_CONSTRUCTOR_ELSEWHERE",
				"this destructor of the @raii class '"+g.Cls+"' cannot be checked here: its "+
					"constructor "+elsewhere+" is defined in another file, so "+
					"what the destructor has to release is not known in this one. Define the constructors "+
					"and the destructor in the same file.")
		} else {
			a.addDiag(g.Line, "MISSING_COPY_CONTROL",
				"this copies '"+g.Cls+"', which owns a resource its destructor releases and declares "+
					"no "+g.What+" — the compiler-generated one copies the pointer, so both objects "+
					"release the same memory (double free). Write a "+g.What+" that copies the resource, "+
					"or declare it `= delete` if instances must not be copied.")
		}
	}
	if fn.SelfAssignCls != "" {
		a.addDiag(fn.line, "SELF_ASSIGN_UNSAFE",
			"'"+fn.SelfAssignCls+"::operator=' releases a member and then reads the source "+
				"object — on `x = x` the source IS this object, so that read is of memory just freed. "+
				"Guard the assignment (`if (&other != this)`), or build the new value before releasing "+
				"the old one (copy-and-swap).")
	}
}
