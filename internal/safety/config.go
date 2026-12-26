package safety

// config is a project with everything its files declare.
type config struct {
	id            string
	sources       []string
	arguments     []string
	acceptedNames []string // of assumptions

	profiles         map[string][]string // forbidden effects
	contexts         map[string][]string // forbidden effects
	profileContexts  map[string]string
	depthLimits      map[string]int
	heapBudgets      map[string]int64
	stackBudgets     map[string]int64
	timeBudgets      map[string]duration
	memoryProfiles   set
	protocolProfiles map[string][]string
	checks           []check

	contracts    map[string]*contract
	protocols    map[string]*protocol
	boundaries   map[string][]boundary
	marks        map[string]mark
	regions      map[string]region
	registers    []register
	blocks       []registerBlock
	barrierKinds []string

	automaticRegion       string
	automaticRegionOrigin string

	stackFrames       map[stackKey]stackFrame
	staleStackSources map[string]string // the report for each
	timingBounds      map[timingKey][]timingBound

	interruptHandlers   []interruptHandler
	interruptNesting    string
	interruptEntryBytes int64
	interruptOrigin     string

	inputs              []input
	artifacts           []artifact
	compilationBindings []compilationBinding
	targetBindings      []targetBinding
}

type input struct{ path, digest string }

// check asks that a function keeps to a profile. Symbol is given where the name is not enough.
type check struct{ file, function, symbol, profile string }

type duration struct {
	value int64
	unit  string
}

type contract struct {
	symbol, assumption string
	pkg, version       string
	origin             string
	effects            []string
	vocabulary         int
	library            bool
	preservesProtocols bool
	contextsDeclared   bool
	contexts           []string
	accessesDeclared   bool
	accesses           []memoryAccess
	marks              []markEffect
	barrier            []string
	maxCallDepth       int   // 0: not given
	maxStackBytes      int64 // -1: not given
	returns            *returnedPointer
	allocates          *allocator
}

type memoryAccess struct {
	argument  int
	minBytes  int64
	alignment int64
	mode      string
}

type returnedPointer struct {
	argument int
	offset   int64
	nullable bool
}

type allocator struct {
	sizeArgument  int
	countArgument int // 0: not given
	alignment     int64
	nullable      bool
	releasedBy    []string
	region        string
	capacity      int // 0: not given
}

type markEffect struct {
	argument, lengthArgument int
	set, clear               []string
}

type mark struct {
	origin             string
	clearedBy, forbids []string
}

type region struct {
	origin     string
	properties []string
}

type register struct {
	id, origin, assumption       string
	address, width               int64
	access                       string
	reservedMask                 int64
	reservedWrite                string
	reservedReadsZero            bool
	writeOneToClear, readToClear int64
	requiresBarrier              string
}

type registerBlock struct {
	id, origin string
	base, size int64
}

type stackKey struct {
	source string
	line   int
	name   string
}

type stackFrame struct {
	bytes, perCallBytes int64
	bounded             bool
	report, assumption  string
}

type timingKey struct{ source, name string }

type timingBound struct {
	value                                  int64
	unit, method, tool, origin, assumption string
	stale                                  string // why it cannot be used
}

type interruptHandler struct {
	symbol   string
	priority int
}

type protocol struct {
	id, initial          string
	pkg, version, origin string
	states, terminal     []string
	forbidWhile          map[string][]string
	operations           []operation
}

// operation is a call that moves a resource from one of the states in sources. It has either one
// transition or, by its result, two.
type operation struct {
	symbol      string
	argument    int
	sources     []string
	transitions []transition
}

// byResult says whether the transition depends on the result of the call.
func (o *operation) byResult() bool { return o.transitions[0].result != "" }

type transition struct {
	result         string // "zero", "nonzero" or, for any, ""
	target         string
	borrowArgument int // 0: no borrow
	borrowMode     string
	minBytes       int64
	alignment      int64
	releaseBorrow  bool
	lengthArgument int
	requireMarks   []string
	requireRegion  []string
	marksOnRelease []string
}

type boundary struct {
	symbol, protocol, origin string
	argument                 int
	entry, exit              boundaryState
	outcomes                 []boundaryOutcome
}

type boundaryState struct {
	state, mode    string
	bufferArgument int
}

type boundaryOutcome struct {
	result string
	exit   boundaryState
}

func (s boundaryState) report() object {
	return obj("state", s.state, "mode", s.mode, "bufferArgument", s.bufferArgument)
}

func (b *boundary) outcomesReport() []object {
	var result []object
	for _, o := range b.outcomes {
		result = append(result, obj("result", o.result, "exit", o.exit.report()))
	}
	return result
}

func boundariesReport(boundaries []boundary) []object {
	var result []object
	for _, b := range boundaries {
		result = append(result, obj("symbol", b.symbol, "protocol", b.protocol, "origin", b.origin,
			"argument", b.argument, "entry", b.entry.report(), "exit", b.exit.report(),
			"outcomes", b.outcomesReport()))
	}
	return result
}

type artifact struct{ path, sha1, role, pkg, version, source string }

type compilationBinding struct {
	arguments                                     []string
	directory, clangVersion, pkg, version, source string
}

type targetBinding struct {
	triple, pkg, version, source string
	pointerWidth                 int
}

func (cfg *config) requiresAccess(what func(memoryAccess) int64) bool {
	for _, c := range cfg.contracts {
		for _, a := range c.accesses {
			if what(a) > 0 {
				return true
			}
		}
	}
	return false
}

func (cfg *config) requiresCapacity() bool {
	return cfg.requiresAccess(func(a memoryAccess) int64 { return a.minBytes })
}

func (cfg *config) requiresAlignment() bool {
	return cfg.requiresAccess(func(a memoryAccess) int64 { return a.alignment })
}

// requiresMemory says whether a contract can only be checked by following memory.
func (cfg *config) requiresMemory() bool {
	for _, c := range cfg.contracts {
		if c.returns != nil || c.allocates != nil {
			return true
		}
	}
	return cfg.requiresCapacity() || cfg.requiresAlignment()
}
