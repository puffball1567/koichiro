package matrix

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

// Side is one of the ways to look at a cell. Each is counted by itself.
type Side uint8

const (
	Answer    Side = iota // reported or clean, as is right
	Reason                // the right finding, at the right line, about the right variable
	TwinSide              // the nearest harmless cell gets another answer
	Spelling              // other ways to write the same get the same answer
	Around                // so do other reports, another place in the file and other functions around it
	Execution             // the processor agrees with the verdict
	Targets               // the other targets give the same answer
	sideCount
)

var sideNames = [...]string{"A verdict", "B reason", "C twin", "D spelling", "E around", "F execution", "G targets"}

func (s Side) String() string { return sideNames[s] }

// Result is what a side says of a cell.
type Result uint8

const (
	NotLooked Result = iota // no side may leave a cell like this
	Passed
	Failed
	Undecided // koichiro refuses assembly as a whole, or this statement: that is no answer yet
	NotApplicable
)

// Seen is a result with what there is to say about it.
type Seen struct {
	Result Result
	Why    string
}

// Board holds the results of all cells.
type Board struct {
	Cells    []Cell
	Verdicts []Verdict
	Seen     [][sideCount]Seen
	// Missed, RefusedBad and HarmlessReported keep the three kinds of answers apart that are not right.
	Missed, RefusedBad, HarmlessReported, Unpromised []int
	MustPass                                         []int // reported although nothing is in doubt
	// MissedOthers are bad cells in another spelling, with assembly, that passed as clean.
	MissedOthers []string
}

// Input is what the sides look at.
type Input struct {
	Cells    []Cell
	Outcomes []Outcome
	// Others are other spellings, with what they are of.
	Others          []Cell
	OtherOutcomes   []Outcome
	OtherOf         map[Cell][]int
	Reads, ReadsArm bool   // koichiro reads assembly at all, for x86-64 and for arm64
	Executed        string // empty, or why nothing was executed
}

func (in *Input) reads(c Cell) bool {
	if c.arm() {
		return in.ReadsArm
	}
	return in.Reads
}

// Spellings are the cells with the same meaning as c, written in another way.
func Spellings(c Cell) (all []Cell) {
	add := func(o Cell) {
		if o != c && o.LeftOut() == "" && Judge(o).Bad() == Judge(c).Bad() {
			all = append(all, o)
		}
	}
	for s := Named; s <= AsMacro; s++ {
		o := c
		o.Spell = s
		add(o)
	}
	if c.Decl == Complete || c.Decl == Shared || !Judge(c).Bad() {
		o := c
		o.Spell = PlainC
		add(o)
	}
	o := c
	switch c.Dialect {
	case ATT:
		o.Dialect = Intel
	case Intel:
		o.Dialect = ATT
	}
	add(o)
	o = c
	switch {
	case c.Entry == InR && c.access():
		o.Entry = map[Act]Entry{Read: InM, Write: OutM, Update: InOutM}[c.Act]
	case c.memoryOperand():
		o.Entry = InR
	}
	add(o)
	return all
}

// explains says whether a finding is the right one for a fault.
func explains(f Finding, v Verdict, s Source, wrapped bool) bool {
	for _, fault := range v.Faults {
		// A wrapper that is given a pointer which is released already uses it before it releases it.
		early := wrapped && fault.Kind == DoubleFree && f.Code == "USE_AFTER_FREE"
		if !early && !slices.Contains(fault.Kind.Codes(), f.Code) {
			continue
		}
		lines := s.Lines[fault.At]
		if wrapped && fault.At != AtStatement { // the second release after one in another function
			lines = append(slices.Clone(lines), s.Lines[AtStatement]...)
		}
		if !slices.Contains(lines, f.Line) {
			continue
		}
		if fault.Kind >= ChangesRegister || fault.Kind == UnknownCall || fault.Kind == Leak || fault.Kind == OutOfBounds {
			return true
		}
		for _, name := range s.Names {
			if strings.Contains(f.Message, "'"+name) {
				return true
			}
		}
	}
	return false
}

func orClean(o *Outcome) string {
	if o.Clean() {
		return "clean"
	}
	return codes(o.Findings)
}

func keys(all []Finding) string {
	s := make([]string, 0, len(all))
	for _, f := range all {
		s = append(s, fmt.Sprintf("%d %s %s", f.Line, f.Code, f.Message))
	}
	sort.Strings(s)
	return strings.Join(s, "\n")
}

func codes(all []Finding) string {
	var s []string
	for _, f := range all {
		if !slices.Contains(s, f.Code) {
			s = append(s, f.Code)
		}
	}
	sort.Strings(s)
	return strings.Join(s, ", ")
}

// Look judges every cell from every side.
func Look(in Input) *Board {
	b := &Board{Cells: in.Cells, Verdicts: make([]Verdict, len(in.Cells)), Seen: make([][sideCount]Seen, len(in.Cells))}
	number := map[Cell]int{}
	for i, c := range in.Cells {
		number[c] = i
		b.Verdicts[i] = Judge(c)
	}
	for i, c := range in.Others {
		if v := Judge(c); c.Spell != PlainC && v.Bad() && v.Unpromised == "" && in.OtherOutcomes[i].Clean() {
			b.MissedOthers = append(b.MissedOthers, fmt.Sprintf("%v: missed: %v", c, v.Faults[0].Kind))
		}
	}
	for i, c := range in.Cells {
		v, o := b.Verdicts[i], &in.Outcomes[i]
		see := func(s Side, r Result, format string, args ...any) {
			b.Seen[i][s] = Seen{r, fmt.Sprintf(format, args...)}
		}

		// A and B
		switch {
		case v.Bad() && o.Clean() && v.Unpromised != "":
			b.Unpromised = append(b.Unpromised, i)
			see(Answer, NotApplicable, "not promised: %s", v.Unpromised)
			see(Reason, NotApplicable, "nothing is reported")
		case v.Bad() && o.Clean():
			b.Missed = append(b.Missed, i)
			see(Answer, Failed, "missed: %v", v.Faults[0].Kind)
			see(Reason, NotApplicable, "nothing is reported")
		case v.Bad() && o.Refused() && !(in.reads(c) && v.only(UnknownCall)):
			b.RefusedBad = append(b.RefusedBad, i)
			see(Answer, Undecided, "refused")
			see(Reason, Undecided, "refused")
		case v.Bad():
			see(Answer, Passed, "")
			source := Function(c, fmt.Sprint(i))
			switch {
			case slices.ContainsFunc(o.Findings, func(f Finding) bool { return explains(f, v, source, c.helper() || c.Place >= InLambda) }):
				see(Reason, Passed, "")
			case o.Partly():
				see(Reason, Undecided, "the statement is refused, and something else is reported")
			default:
				see(Reason, Failed, "%v is reported as %s", v.Faults[0].Kind, codes(o.Findings))
			}
		case o.Clean():
			see(Answer, Passed, "")
			see(Reason, NotApplicable, "nothing is wrong")
		default:
			b.HarmlessReported = append(b.HarmlessReported, i)
			see(Reason, NotApplicable, "nothing is wrong")
			switch {
			case o.Refused() && !in.reads(c):
				see(Answer, Undecided, "refused")
			case v.MustPass:
				b.MustPass = append(b.MustPass, i)
				see(Answer, Failed, "harmless, and reported as %s", codes(o.Findings))
			default:
				see(Answer, Undecided, "harmless, and reported as %s: caution is no mistake here", codes(o.Findings))
			}
		}

		// C
		if twin, ok := Twin(c); !v.Bad() {
			see(TwinSide, NotApplicable, "the cell is harmless itself")
		} else if !ok {
			see(TwinSide, NotApplicable, "no harmless cell differs in one dimension only")
		} else if n, there := number[twin]; !there {
			see(TwinSide, NotLooked, "the twin %v was not run", twin)
		} else {
			t := &in.Outcomes[n]
			switch {
			case o.Clean() && v.Unpromised != "":
				see(TwinSide, NotApplicable, "not promised: %s", v.Unpromised)
			case o.Clean():
				see(TwinSide, Failed, "both are clean")
			case t.Clean() && !o.Refused():
				see(TwinSide, Passed, "")
			case t.Clean():
				see(TwinSide, Undecided, "the bad one is only refused")
			case t.Refused() || !Judge(twin).MustPass:
				see(TwinSide, Undecided, "the harmless one is refused or reported as well")
			default:
				see(TwinSide, Failed, "the harmless %v is reported as %s", twin, codes(t.Findings))
			}
		}

		// D
		switch others := in.OtherOf[c]; {
		case others == nil && len(Spellings(c)) == 0:
			see(Spelling, NotApplicable, "there is no other way to write it")
		case others == nil:
			see(Spelling, NotApplicable, "only a selection by pairs is written in other ways in the short run")
		case o.Partly():
			see(Spelling, Undecided, "refused")
		default:
			see(Spelling, Passed, "")
			for _, n := range others {
				t := &in.OtherOutcomes[n]
				switch {
				case t.Clean() == o.Clean():
				case in.Others[n].Spell == PlainC && t.Clean() && v.Bad():
					if b.Seen[i][Spelling].Result == Passed {
						see(Spelling, Undecided, "it is the function in plain C that passes")
					}
				case t.Partly():
					if b.Seen[i][Spelling].Result == Passed {
						see(Spelling, Undecided, "another spelling is refused")
					}
				case !v.Bad() && !v.MustPass:
					if b.Seen[i][Spelling].Result == Passed {
						see(Spelling, Undecided, "harmless, and only one of two spellings is reported")
					}
				default:
					see(Spelling, Failed, "%s, but %s for %v", orClean(o), orClean(t), in.Others[n])
				}
			}
		}

		// E
		switch {
		case o.ExitWrong != "":
			see(Around, Failed, "%s", o.ExitWrong)
		case keys(o.Findings) != keys(o.Text):
			see(Around, Failed, "the text has other findings")
		case keys(o.Findings) != keys(o.Sarif):
			see(Around, Failed, "SARIF has other findings")
		case keys(o.Findings) != keys(o.Moved):
			see(Around, Failed, "other findings with other functions around it")
		case o.Overclaims != "" && in.reads(c):
			see(Around, Failed, "%s", o.Overclaims)
		case o.Overclaims != "":
			see(Around, Undecided, "the coverage counts a refused function as one with nothing left unchecked")
		default:
			see(Around, Passed, "")
		}

		// F
		wide := c.Width == W32 || c.Width == W64
		switch {
		case !CanRun(c.Target):
			see(Execution, NotApplicable, "the target does not run here")
		case in.Executed != "":
			see(Execution, NotApplicable, "%s", in.Executed)
		case v.Unseen != "":
			see(Execution, NotApplicable, "%s", v.Unseen)
		case len(o.Native) != 4:
			see(Execution, NotLooked, "it was run %d times", len(o.Native))
		case wide && slices.ContainsFunc(o.Native, func(s string) bool { return strings.HasPrefix(s, lacking) }):
			see(Execution, NotApplicable, "the processor does not have the instruction")
		case v.Bad() == slices.ContainsFunc(o.Native, func(s string) bool { return s != "ok" }):
			see(Execution, Passed, "")
		default:
			see(Execution, Failed, "expected %v, ran: %s", v.Faults, strings.Join(o.Native, ", "))
		}

		// G
		see(Targets, NotApplicable, "it is written for one target only")
		for t := LinuxX86; t <= WindowsArm; t++ {
			other := c
			other.Set(9, int(t))
			n, there := number[other]
			switch {
			case t == c.Target || !there:
				continue
			case b.Verdicts[i].Bad() != Judge(other).Bad():
				if b.Seen[i][Targets].Result == NotApplicable {
					see(Targets, NotApplicable, "compilers for x86 take the flags as changed by every statement")
				}
				continue
			}
			x := &in.Outcomes[n]
			switch {
			case o.Clean() != x.Clean() && !o.Partly() && !x.Partly():
				see(Targets, Failed, "another answer for %v", other)
			case b.Seen[i][Targets].Result == Failed:
			case o.Partly() || x.Partly():
				see(Targets, Undecided, "refused")
			case b.Seen[i][Targets].Result != Undecided:
				see(Targets, Passed, "")
			}
		}
	}
	return b
}

// NotLookedAt lists cells that a side should have looked at and did not.
func (b *Board) NotLookedAt() (all []string) {
	for i := range b.Cells {
		for s := range sideCount {
			if r := b.Seen[i][s]; r.Result == NotLooked {
				all = append(all, fmt.Sprintf("%v: %v: %s", s, b.Cells[i], r.Why))
			}
		}
	}
	return all
}

// Failures lists what failed on a side.
func (b *Board) Failures(s Side) (all []string) {
	for i, c := range b.Cells {
		if r := b.Seen[i][s]; r.Result == Failed {
			all = append(all, fmt.Sprintf("%v: %s", c, r.Why))
		}
	}
	return all
}

// Print writes the table of sides and values, and the reasons.
func (b *Board) Print(w io.Writer) {
	fmt.Fprintf(w, "passed/failed/not decided yet/not applicable\n%-34s%7s", "", "cells")
	for s := range sideCount {
		fmt.Fprintf(w, "%22s", s)
	}
	fmt.Fprintln(w)
	row := func(name string, in func(Cell) bool) {
		var count [sideCount][5]int
		cells := 0
		for i, c := range b.Cells {
			if !in(c) {
				continue
			}
			cells++
			for s := range sideCount {
				count[s][b.Seen[i][s].Result]++
			}
		}
		fmt.Fprintf(w, "%-34s%7d", name, cells)
		for s := range sideCount {
			n := count[s]
			fmt.Fprintf(w, "%22s", fmt.Sprintf("%d/%d/%d/%d", n[Passed], n[Failed], n[Undecided], n[NotApplicable]))
		}
		fmt.Fprintln(w)
	}
	row("all", func(Cell) bool { return true })
	for d, dim := range Dimensions {
		for v, name := range dim.Values {
			row(dim.Name+" "+name, func(c Cell) bool { return c.Get(d) == v })
		}
	}
	for s := range sideCount {
		for r, title := range map[Result]string{Undecided: "not decided yet", NotApplicable: "not applicable"} {
			reasons := map[string]int{}
			for i := range b.Cells {
				if seen := b.Seen[i][s]; seen.Result == r {
					reasons[seen.Why]++
				}
			}
			printCounts(w, fmt.Sprintf("%v, %s:", s, title), reasons)
		}
	}
}

func printCounts(w io.Writer, title string, counts map[string]int) {
	if len(counts) == 0 {
		return
	}
	fmt.Fprintln(w, title)
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(w, "%7d  %s\n", counts[name], name)
	}
}
