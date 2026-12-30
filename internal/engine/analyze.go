package engine

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// Input is a file to analyse: its description, or the reason there is none.
type Input struct {
	Path        string
	Description *ir.Description
	Err         error
	// The description was made from the C or C++ file at Path. Its findings then speak of
	// annotations, and it holds the facts of every check, also of those that are not to run.
	FromSource bool
}

// Run is the result for the files analysed together.
type Run struct {
	Files []*File
	// The functions defined elsewhere, as the files that use them declare them: those compared with
	// their definition, and those of which no definition was analysed.
	Matched, Unmatched int
}

// File is the result for one file.
type File struct {
	Path     string // the source file described, or the description where that is not known
	Err      error  // why nothing was analysed
	Findings []Finding
	Scope    Scope

	unit      *unit
	contracts []ir.DeclaredContract
	deepFrees []string
}

// Scope says which checks ran on which functions of a file.
type Scope struct {
	Functions int
	Axes      [numAxes]AxisScope
	Blocks    []ir.Block // checked for ownership inside functions that are not
}

// AxisScope says on which functions a check ran.
type AxisScope struct {
	Mode      string // "file", "functions" or "off"
	Checked   int
	Unchecked []string // given for the mode "functions"
}

// FileOf returns the file a finding is in.
func (f *File) FileOf(d Finding) string { return pick(d.File != "", d.File, f.Path) }

// Sources returns the files whose functions were analysed. A name can occur more than once.
func (f *File) Sources() []string {
	all := []string{f.Path}
	if f.unit != nil && f.unit.source != "" {
		for _, fn := range f.unit.funcs {
			if fn.file != "" {
				all = append(all, fn.file)
			}
		}
	}
	return all
}

// Analyze checks the files of a run, each with what the others declare about the functions they
// share, and then compares what they say about each other.
func Analyze(inputs []Input) *Run {
	known := sharedContracts(inputs)
	run := new(Run)
	for _, in := range inputs {
		run.Files = append(run.Files, analyzeFile(in, known))
	}
	run.sayOnce()
	run.compare()
	return run
}

// sayOnce takes out what was found in an included file and is reported for that file already.
func (r *Run) sayOnce() {
	type place struct {
		file string
		line int
	}
	said := map[place]bool{}
	outside := func(f *File, d Finding) (place, bool) {
		return place{filepath.Clean(f.FileOf(d)), d.Line}, f.unit != nil && slices.ContainsFunc(f.unit.unsupported, func(x ir.UnsupportedAt) bool {
			return d.Code == "UNSUPPORTED_CONSTRUCT" && x.Line == d.Line && x.File == d.File
		})
	}
	for _, f := range r.Files {
		f.Findings = slices.DeleteFunc(f.Findings, func(d Finding) bool {
			at, is := outside(f, d)
			if !is {
				return false
			}
			again := said[at]
			said[at] = true
			return again
		})
	}
}

// sharedContracts returns what the files of a run declare about the functions they share.
func sharedContracts(inputs []Input) callContracts {
	known := newCallContracts()
	for _, in := range inputs {
		if in.Err != nil {
			continue
		}
		// a file that is refused here is refused again, with its message, when it is analysed
		if p, err := lower(in, newCallContracts(), true); err == nil {
			known.gather(p)
		}
	}
	return known
}

func analyzeFile(in Input, known callContracts) *File {
	f := &File{Path: in.Path, Err: in.Err}
	if f.Err != nil {
		return f
	}
	prog, err := lower(in, known, false)
	if err != nil {
		f.Err = err
		return f
	}
	if !in.FromSource {
		for _, fn := range prog.funcs {
			if fn.file != "" {
				f.Path = fn.file
				break
			}
		}
	}
	f.Findings, f.unit = analyzeProgram(prog)
	f.Scope = scopeOf(prog)
	f.contracts, f.deepFrees = prog.Contracts, prog.DeepFrees
	return f
}

// units returns what the files that were analysed leave, and the file each is of.
func (r *Run) units() (units []*unit, files []*File) {
	for _, f := range r.Files {
		if f.Err == nil {
			units = append(units, f.unit)
			files = append(files, f)
		}
	}
	return units, files
}

// Coverage gives the figures of all files together.
func (r *Run) Coverage() Coverage {
	units, _ := r.units()
	return projectCoverage(units)
}

func (p *program) adopts(fn *function) bool { return p.allCovered || p.coveredFuncs[fn.name] }

// axesOf returns the checks that run on a function.
func axesOf(p *program, fn *function) axisSet {
	ran := axisSet{axOwnership: p.adopts(fn) || !p.marker}
	for ax := axOwnership + 1; ax < numAxes; ax++ {
		ran[ax] = p.all[ax] || p.some[ax][fn.name]
	}
	return ran
}

func scopeOf(p *program) Scope {
	var names []string
	axes := map[string]axisSet{}
	for _, fn := range p.funcs {
		if fn.name == "" {
			continue
		}
		ran, seen := axes[fn.name]
		if !seen {
			names = append(names, fn.name)
		}
		for ax, on := range axesOf(p, fn) {
			ran[ax] = ran[ax] || on
		}
		axes[fn.name] = ran
	}
	s := Scope{Functions: len(names), Blocks: p.CoveredBlocks}
	for ax := range numAxes {
		a := &s.Axes[ax]
		var unchecked []string
		for _, name := range names {
			if axes[name][ax] {
				a.Checked++
			} else {
				unchecked = append(unchecked, name)
			}
		}
		switch {
		case len(names) == 0:
			a.Mode = pick(ax == axOwnership, "file", "off")
		case a.Checked == len(names):
			a.Mode = "file"
		case a.Checked == 0:
			a.Mode = "off"
		default:
			a.Mode, a.Unchecked = "functions", unchecked
		}
	}
	return s
}

// runChecks runs the checks of axes on a function.
func (a *analyzer) runChecks(fn *function, axes axisSet) {
	a.analyzeFunc(fn, axes[axOwnership])
	add := func(found []Finding) { a.diags = append(a.diags, found...) }
	if axes[axBounds] {
		add(analyzeSpatial(fn))
	}
	if axes[axLocks] || fn.CallsUnshared {
		for _, d := range analyzeLocks(fn, a.prog.LockOrder, a.lines.vouched) {
			if axes[axLocks] {
				// the ownership check has said this already
				if axes[axOwnership] && slices.Contains(fnTargetCodes, d.Code) {
					continue
				}
			} else if d.Code != "NOT_UNSHARED" {
				continue
			}
			a.diags = append(a.diags, d)
		}
	}
	if axes[axInit] {
		add(analyzeInit(fn))
	}
	if axes[axUnions] {
		add(analyzeTypeConfusion(fn))
	}
	add(analyzeRefs(fn, axes[axRefs]))
	if axes[axOwnership] && len(a.prog.Counted) > 0 {
		add(analyzeCounts(a.prog, fn))
	}
}

// verdicts analyses functions that are not of the file in their own right: whether they can be
// relied on is of interest, their findings are not.
func (a *analyzer) verdicts(funcs []*function) []reachedFunc {
	p, vouched := a.prog, a.lines.vouched
	var all []reachedFunc
	own := a.diags
	defer func() { a.diags = own }()
	for _, fn := range funcs {
		a.diags = nil
		a.runChecks(fn, axesOf(p, fn))
		r := reachedFunc{fn: fn}
		for _, d := range a.diags {
			if d.Severity != Error {
				continue
			}
			if vouched[d.Line] {
				r.status.vouched = true
			} else if r.finding == "" {
				r.finding = d.Code + " at " + filepath.Base(fn.file) + ":" + strconv.Itoa(d.Line)
			}
		}
		r.status.adopted = p.adopts(fn)
		r.status.green = r.status.adopted && r.finding == ""
		all = append(all, r)
	}
	return all
}

// analyzeProgram runs the checks on each function of a file.
func analyzeProgram(p *program) ([]Finding, *unit) {
	a := newAnalyzer(p)
	vouched := setOf(p.Quarantined...)
	u := &unit{funcs: p.funcs, resources: p.resources, status: map[string]funcStatus{},
		returned: map[string][]string{}, releases: map[string][]string{}}
	u.unsupported = p.Unsupported
	c := &u.coverage
	for _, fn := range p.funcs {
		axes, adopted := axesOf(p, fn), p.adopts(fn)
		mark := len(a.diags)
		a.runChecks(fn, axes)
		// one expression can touch an object in several ways: within a function, once for a line is enough
		own := a.diags[:mark]
		for _, d := range a.diags[mark:] {
			if !slices.Contains(own[mark:], d) {
				own = append(own, d)
			}
		}
		a.diags = own
		if len(a.curReturned) > 0 {
			u.returned[fn.name] = sortedKeys(a.curReturned)
		}
		if len(a.curReleases) > 0 {
			u.releases[fn.name] = sortedKeys(a.curReleases)
		}
		elsewhere := p.source != "" && fn.file != "" && fn.file != p.source
		status := funcStatus{adopted: adopted, green: adopted}
		for i := mark; i < len(a.diags); i++ {
			d := &a.diags[i]
			if elsewhere {
				d.File = fn.file
			}
			if d.Severity != Error {
				continue
			}
			if vouched[d.Line] && !elsewhere {
				status.vouched = true
				c.Vouches = append(c.Vouches, Vouch{fn.name, d.Line, d.Code})
			} else {
				status.green = false
			}
		}
		if fn.name != "" {
			u.status[funcKey(fn)] = status
		}
		c.Functions++
		c.countAxes(fn, axes, p.described)
	}
	if len(p.funcs) > 0 {
		u.reached = a.verdicts(p.reached)
		for _, h := range p.headers {
			u.reached = append(u.reached, newAnalyzer(h).verdicts(h.funcs)...)
		}
		u.entries = entryPoints(u)
		c.Blocks = len(p.CoveredBlocks)
		c.Packages = p.ContractPackages
		u.imports, u.source, u.sections = p.imports, p.source, p.LockSections
	}
	for _, x := range p.Unsupported {
		if x.File == "" && vouched[x.Line] || x.File != "" && x.Vouched {
			at := filepath.Base(pick(x.File != "", x.File, p.file))
			c.Vouches = append(c.Vouches, Vouch{at + outsideFunctions, x.Line, "UNSUPPORTED_CONSTRUCT"})
			if x.File != "" {
				continue
			}
		}
		a.diags = append(a.diags, Finding{File: x.File, Line: x.Line, Code: "UNSUPPORTED_CONSTRUCT",
			Message: "koichiro does not read " + pick(x.What != "", x.What, "a construct outside of functions") + ", which can " +
				"define functions, give others another meaning and release what this file holds. Put it into a file of its " +
				"own and declare contracts on the functions it defines, or mark the line @unsafe if you take responsibility."})
	}
	return settle(a.diags, p), u
}

// settle takes out the findings a line vouches for, adds what is to be said about the file as a
// whole, and puts everything in order.
func settle(found []Finding, p *program) []Finding {
	vouched, used := setOf(p.Quarantined...), set[int]{}
	var all []Finding
	for _, d := range found {
		if vouched[d.Line] && d.File == "" {
			used[d.Line] = true
		} else {
			all = append(all, d)
		}
	}
	for _, line := range sortedKeys(vouched) {
		if !used[line] {
			all = append(all, Finding{Line: line, Code: "STALE_UNSAFE",
				Message: "`@unsafe` here suppresses nothing", Severity: Warning})
		}
	}
	for _, pkg := range p.ContractPackages {
		at := pkg.File + ":" + strconv.Itoa(pkg.Line) + "."
		for _, m := range pkg.Mismatched {
			all = append(all, Finding{Code: "CONTRACT_PACKAGE_MISMATCH",
				Message: "the contracts for '" + pkg.Name + "'" +
					pick(pkg.Version != "", " (version "+pkg.Version+")", "") +
					" declare a build condition this build contradicts — " + m +
					". They were written for a different build, so the contracts they make may not " +
					"hold here. Declared in " + at})
		}
		for _, name := range pkg.Unverified {
			all = append(all, Finding{Code: "CONTRACT_PACKAGE_UNVERIFIED",
				Message: "the contracts for '" + pkg.Name + "' require '" + name + "', which this compile " +
					"line does not settle — koichiro cannot confirm they describe this build. Pass it " +
					"on the compile line (`-D" + name + "=…`) to have the assumption checked. Declared " +
					"in " + at, Severity: Advisory})
		}
	}
	for _, adv := range p.Advisories {
		all = append(all, Finding{Line: adv.Line, Code: adv.Code, Message: adv.Msg, Severity: Advisory})
	}
	if p.described { // the @ belongs to annotations in C, and the source may be in another language
		for i := range all {
			all[i].Message = strings.ReplaceAll(all[i].Message, "@", "")
		}
	}
	slices.SortStableFunc(all, func(x, y Finding) int {
		return cmp.Or(cmp.Compare(x.File, y.File), cmp.Compare(x.Line, y.Line), cmp.Compare(x.Code, y.Code))
	})
	return all
}
