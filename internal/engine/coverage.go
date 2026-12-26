package engine

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// AxisNames are the names of the checks, in the order reports list them.
var AxisNames = [numAxes]string{"ownership", "bounds", "locks", "initialisation", "taggedUnions", "references"}

type axisSet [numAxes]bool

// AxisCount is, for one check, the number of functions it ran on, that held nothing for it, and
// that it did not run on.
type AxisCount struct{ Checked, Nothing, Unchecked int }

// Coverage is how much of the analysed code was checked.
type Coverage struct {
	Functions int // all of them; the figures up to Blocks count those that handle memory
	Axes      [numAxes]AxisCount
	Settled   int // functions on which every check ran or had nothing to look at

	Memory          int
	Adopted         int
	Green           int // adopted, no errors, every boundary declared
	Verified        int // green, and so is everything they hand a resource to
	Red             int
	Blocks          int
	TrustedFrontier []string // what green functions rely on without it being covered
	Packages        []ir.ContractPackage
	Vouches         []Vouch
	Flows           []Flow

	verified set[string]
}

// Vouch is a finding a line of the source declares to be unfounded.
type Vouch struct {
	Function string
	Line     int
	Code     string
}

// Flow is an adopted function no other adopted function calls, with everything it calls.
type Flow struct {
	Entry    string
	Verified bool
	Blockers []string // the calls that keep it from being verified
}

// outsideFunctions follows the name of the file in the Vouch of a line that is in no function.
const outsideFunctions = ", outside of functions"

type funcStatus struct{ adopted, green, vouched bool }

type reachedFunc struct {
	fn      *function
	status  funcStatus
	finding string // the first error in it
}

// unit is what the analysis of one file leaves for the comparison with the others.
type unit struct {
	funcs     []*function
	source    string
	imports   []importDecl
	status    map[string]funcStatus // by funcKey
	entries   []string
	reached   []reachedFunc
	resources map[string]ir.Resource
	sections  []ir.LockSection
	returned  map[string][]string // the resources a function returns
	releases  map[string][]string // what a function releases its parameters with
	coverage  Coverage            // without what follows from calls
	// what the file holds outside of functions that is not read
	unsupported []ir.UnsupportedAt
}

// anyInstr reports whether an instruction in stmts satisfies found.
func anyInstr(stmts []*stmt, found func(*stmt) bool) bool {
	within := func(stmts []*stmt) bool { return anyInstr(stmts, found) }
	return slices.ContainsFunc(stmts, func(s *stmt) bool {
		switch s.kind {
		case stInstr:
			return found(s)
		case stIf:
			return within(s.thenBody) || within(s.elseBody)
		case stLoop:
			return within(s.loopBody)
		case stSwitch:
			return slices.ContainsFunc(s.cases, within)
		case stTry:
			return within(s.tryBody) || slices.ContainsFunc(s.handlers, within)
		}
		return false
	})
}

var memoryInstrs = setOf(ikAlloc, ikFieldAlloc, ikArenaAlloc, ikRaiiAlloc, ikRaiiMove, ikRealloc, ikFree,
	ikMove, ikObligation, ikBorrow, ikEscapeCall, ikEscapeCallFrees, ikUnaccountedFree)

// memRelevant reports whether a function handles resources.
func memRelevant(fn *function) bool {
	return anyInstr(fn.body, func(s *stmt) bool { return memoryInstrs[s.ik] })
}

// axisSubjects are the instructions each check beside ownership looks at.
var axisSubjects = [numAxes]set[instrKind]{
	axBounds: setOf(ikIndex, ikArgRelCheck, ikArgLowCheck, ikMaintainsCheck, ikInvariantWrite,
		ikEstablishCheck, ikLowInvariantCheck),
	axLocks: setOf(ikLockAcquire, ikLockRelease, ikGuardedAccess, ikGuardedEscape, ikSharedUndeclared,
		ikSetOnceAccess, ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockUnknown, ikLentUse,
		ikThreadStart, ikPtrUse, ikRequiredLockCall, ikIndirectCall, ikFnAssign),
	axInit:   setOf(ikInitRead),
	axUnions: setOf(ikVariantAccess),
	axRefs:   setOf(ikRefDerive, ikRefUse, ikRefInvalidate),
}

// notOwnershipSubject are the instructions that hold nothing for the ownership check. Every other
// one does, so that an instruction missing here is counted as unchecked rather than as harmless.
var notOwnershipSubject = setOf(ikReturn, ikBreak, ikContinue, ikGoto, ikValidate, ikTaint, ikScalarStep,
	ikLowBound, ikValueCopy, ikInitWrite, ikInitRead, ikIndex, ikArgRelCheck, ikArgLowCheck,
	ikMaintainsCheck, ikInvariantWrite, ikEstablishCheck, ikLowInvariantCheck, ikLockAcquire,
	ikLockRelease, ikGuardedAccess, ikGuardedEscape, ikSharedUndeclared, ikSetOnceAccess, ikLockRebind,
	ikUnsharedStart, ikUnsharedEnd, ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall,
	ikLockUnknown, ikThreadStart, ikThreadJoin, ikLentUse, ikLentRound, ikPtrLoad, ikPtrUse, ikPtrTaken,
	ikRequiredLockCall, ikVariantAccess, ikRefDerive, ikRefUse, ikRefInvalidate)

func holdsSubject(fn *function, ax axis) bool {
	return anyInstr(fn.body, func(s *stmt) bool {
		if ax == axOwnership {
			return !notOwnershipSubject[s.ik] && !(s.ik == ikOwnedReturn && s.off == 3)
		}
		return axisSubjects[ax][s.ik]
	})
}

// countAxes adds a function to the figures of each check. A description says which checks it carries
// the facts of, so for the others the absence of instructions proves nothing.
func (c *Coverage) countAxes(fn *function, ran axisSet, described bool) {
	// what a construct does that is not followed is not known to any check
	settled := !anyInstr(fn.body, func(s *stmt) bool { return s.ik == ikUnsupportedConstruct })
	for ax := range numAxes {
		n := &c.Axes[ax]
		switch {
		case described && ax != axOwnership && !ran[ax]:
			n.Unchecked++
			settled = false
		case !holdsSubject(fn, ax):
			n.Nothing++
		case ran[ax]:
			n.Checked++
		default:
			n.Unchecked++
			settled = false
		}
	}
	if settled {
		c.Settled++
	}
}

func inFile(fn *function, id string) string {
	if fn.IsStatic && fn.file != "" {
		return fn.file + "::" + id
	}
	return id
}

// funcKey identifies a function in all files of a run.
func funcKey(fn *function) string {
	return inFile(fn, pick(fn.Symbol != "", fn.Symbol, fn.name))
}

type callTo struct {
	key   string // empty: which function runs is not known
	shown string
	kind  ir.CallKind
}

type callNode struct {
	shown  string
	status funcStatus
	calls  []callTo
}

type callGraph map[string]*callNode

func reachedKey(unit int, symbol string) string { return "#" + strconv.Itoa(unit) + "#" + symbol }

func newCallGraph(units []*unit) callGraph {
	g := callGraph{}
	byName := map[string][]string{}
	for i, u := range units {
		for _, fn := range u.funcs {
			key, name := funcKey(fn), inFile(fn, fn.name)
			g[key] = &callNode{shown: fn.name, status: u.status[key]}
			if !slices.Contains(byName[name], key) {
				byName[name] = append(byName[name], key)
			}
		}
		for _, r := range u.reached {
			shown := r.fn.name
			if r.finding != "" {
				shown += " (" + r.finding + ")"
			}
			g[reachedKey(i, r.fn.Symbol)] = &callNode{shown: shown, status: r.status}
		}
	}
	resolve := func(unit int, caller *function, e ir.CallEdge) string {
		if e.Unsettled {
			return ""
		}
		if e.Symbol != "" {
			for _, key := range []string{reachedKey(unit, e.Symbol), caller.file + "::" + e.Symbol, e.Symbol} {
				if has(g, key) {
					return key
				}
			}
		}
		for _, name := range []string{caller.file + "::" + e.Callee, e.Callee} {
			keys := byName[name]
			if e.Symbol != "" { // of another symbol: not the function called
				keys = slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return key != name })
			}
			if len(keys) == 1 {
				return keys[0]
			}
			if len(keys) > 1 {
				return ""
			}
		}
		return ""
	}
	connect := func(unit int, key string, fn *function) {
		for _, e := range fn.calls {
			if e.Kind == ir.KnownCall {
				continue
			}
			callee := resolve(unit, fn, e)
			shown := e.Callee
			if callee != "" {
				shown = g[callee].shown
			} else if shown == "" {
				shown = "call whose function is not known (line " + strconv.Itoa(e.Line) + ")"
			}
			g[key].calls = append(g[key].calls, callTo{callee, shown, e.Kind})
		}
	}
	for i, u := range units {
		for _, fn := range u.funcs {
			connect(i, funcKey(fn), fn)
		}
		for _, r := range u.reached {
			connect(i, reachedKey(i, r.fn.Symbol), r.fn)
		}
	}
	return g
}

func (g callGraph) covered(key string) bool {
	st := g[key].status
	return st.adopted && st.green && !st.vouched
}

// follow passes visit each call made from root, and those made from the functions called where visit
// returns true.
func (g callGraph) follow(root string, visit func(callTo) bool) {
	seen, stack := setOf(root), []string{root}
	for len(stack) > 0 {
		node := g[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		for _, e := range node.calls {
			if visit(e) && !seen[e.key] {
				seen[e.key] = true
				stack = append(stack, e.key)
			}
		}
	}
}

// addFlows fills in the figures that depend on what functions call.
func (c *Coverage) addFlows(units []*unit) {
	g := newCallGraph(units)
	c.verified = set[string]{}
	frontier := set[string]{}
	reachesCovered := func(e callTo) bool { return e.key != "" && g.covered(e.key) }
	var roots []string
	for _, u := range units {
		for _, fn := range u.funcs {
			if st := g[funcKey(fn)].status; st.adopted && st.green && memRelevant(fn) {
				roots = append(roots, funcKey(fn))
			}
		}
	}
	// what the roots reach through covered functions, and which of those rely on something else
	callers, seen, unproven := map[string][]string{}, setOf(roots...), set[string]{}
	for stack := slices.Clone(roots); len(stack) > 0; {
		key := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, e := range g[key].calls {
			if e.kind != ir.ContractedCall {
				continue
			}
			if reachesCovered(e) {
				callers[e.key] = append(callers[e.key], key)
				if !seen[e.key] {
					seen[e.key] = true
					stack = append(stack, e.key)
				}
				continue
			}
			unproven[key] = true
			if e.key == "" || !g[e.key].status.adopted {
				shown := e.shown
				if at := strings.LastIndex(shown, "::"); at >= 0 {
					shown = shown[at+2:]
				}
				frontier[shown] = true
			}
		}
	}
	for stack := sortedKeys(unproven); len(stack) > 0; {
		key := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, caller := range callers[key] {
			if !unproven[caller] {
				unproven[caller] = true
				stack = append(stack, caller)
			}
		}
	}
	for _, root := range roots {
		if !unproven[root] && !g[root].status.vouched {
			c.Verified++
			c.verified[root] = true
		}
	}
	c.TrustedFrontier = sortedKeys(frontier)
	for _, u := range units {
		for _, entry := range u.entries {
			blockers := set[string]{}
			g.follow(entry, func(e callTo) bool {
				trusted := e.kind != ir.UncontractedCall && reachesCovered(e)
				if !trusted {
					blockers[e.shown] = true
				}
				return trusted
			})
			c.Flows = append(c.Flows, Flow{Entry: g[entry].shown,
				Verified: g.covered(entry) && len(blockers) == 0, Blockers: sortedKeys(blockers)})
		}
	}
	slices.SortStableFunc(c.Flows, func(x, y Flow) int { return cmp.Compare(x.Entry, y.Entry) })
}

// entryPoints returns the adopted functions of a file that handle resources and that no adopted
// function of the file calls.
func entryPoints(u *unit) []string {
	g := newCallGraph([]*unit{u})
	called := set[string]{}
	for _, node := range g {
		if node.status.adopted {
			for _, e := range node.calls {
				if e.key != "" {
					called[e.key] = true
				}
			}
		}
	}
	var entries []string
	for _, fn := range u.funcs {
		if key := funcKey(fn); g[key].status.adopted && memRelevant(fn) && !called[key] {
			entries = append(entries, key)
		}
	}
	return entries
}

// projectCoverage gives the figures of several files together.
func projectCoverage(units []*unit) Coverage {
	var c Coverage
	for _, u := range units {
		one := &u.coverage
		for _, fn := range u.funcs {
			if !memRelevant(fn) {
				continue
			}
			c.Memory++
			if st := u.status[funcKey(fn)]; st.adopted {
				c.Adopted++
				if st.green {
					c.Green++
				} else {
					c.Red++
				}
			}
		}
		for _, v := range one.Vouches {
			// a line of a header is seen by every file that includes it
			if !strings.HasSuffix(v.Function, outsideFunctions) || !slices.Contains(c.Vouches, v) {
				c.Vouches = append(c.Vouches, v)
			}
		}
		c.Blocks += one.Blocks
		c.Functions += one.Functions
		c.Settled += one.Settled
		for ax := range numAxes {
			c.Axes[ax].Checked += one.Axes[ax].Checked
			c.Axes[ax].Nothing += one.Axes[ax].Nothing
			c.Axes[ax].Unchecked += one.Axes[ax].Unchecked
		}
		for _, p := range one.Packages {
			if !slices.ContainsFunc(c.Packages, func(q ir.ContractPackage) bool {
				return q.Name == p.Name && q.File == p.File && q.Line == p.Line
			}) {
				c.Packages = append(c.Packages, p)
			}
		}
	}
	c.addFlows(units)
	return c
}
