package safety

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// protocolResult is what following the order of operations establishes.
type protocolResult struct {
	findings              []object
	assumptions           set
	unverified, violation bool

	borrowCapacity, accessCapacity, sourceAccesses, formations evidence
	borrowAlignment, accessAlignment                           evidence
	regions, registers, resources                              evidence
}

// evidence is a list of objects, none of them twice.
type evidence struct {
	items []object
	seen  set
}

func (e *evidence) add(o object) bool {
	key := o.key()
	if e.seen[key] {
		return false
	}
	if e.seen == nil {
		e.seen = make(set)
	}
	e.seen.add(key)
	e.items = append(e.items, o)
	return true
}

const (
	maxProtocolSteps = 10000
	maxProtocolPaths = 256
	maxProtocolChain = 32
)

// orderCheck follows every path through a function and what it calls.
type orderCheck struct {
	*checker
	protocolResult
	reported    evidence
	selected    []string // protocols
	checkMemory bool     // each memory access
	needsAccess bool     // what external functions access has to be known
	heapBudget  int64    // -1: none
	steps       int
}

// frame is a function that is being followed. Name tells its variables from those of other calls.
type frame struct {
	fn    *ir.EffectFunction
	name  string
	chain []string
}

// place is where something happens: a line of a function, with the calls that lead there.
type place struct {
	fn    *ir.EffectFunction
	line  int
	chain []string
}

func (f *frame) at(line int) place { return place{f.fn, line, f.chain} }
func (f *frame) start() place      { return f.at(f.fn.First) }

func (c *checker) checkProtocols(root string, selected []string, checkMemory bool,
	heapBudget int64) *protocolResult {
	o := &orderCheck{checker: c, selected: selected, checkMemory: checkMemory, heapBudget: heapBudget,
		needsAccess: checkMemory || c.requiresMemory()}
	o.assumptions = make(set)
	for _, id := range selected {
		for _, op := range c.protocols[id].operations {
			for _, t := range op.transitions {
				o.needsAccess = o.needsAccess || t.borrowArgument > 0
			}
		}
	}
	entry := root
	if owner := c.functions[root].BlockOf; owner != "" {
		entry = owner
	}
	start := newPath()
	for _, kind := range c.barrierKinds {
		start.unfenced.add("?" + kind)
	}
	o.invoke(&frame{c.functions[entry], entry, []string{entry}}, arguments{}, start)
	return &o.protocolResult
}

// boundaryCase is what a report about a function boundary adds.
type boundaryCase struct {
	returned string
	loan     any
	protocol string
	argument int
}

func (o *orderCheck) report(code, status, message string, at place, extra ...any) {
	o.publish(finding(code, status, message, site{at.fn.File, at.line}, at.chain), obj(extra...))
}

func (o *orderCheck) unproven(code, message string, at place, extra ...any) {
	o.report(code, "unverified", message, at, extra...)
}

func (o *orderCheck) violated(code, message string, at place, extra ...any) {
	o.report(code, "violation", message, at, extra...)
}

func (o *orderCheck) atBoundary(code, status, message string, at place, b boundaryCase) {
	f := finding(code, status, message, site{at.fn.File, at.line}, at.chain)
	if b.returned != "" {
		f = append(f, member{"returnResult", b.returned})
	}
	if b.loan != nil {
		f = append(f, member{"borrow", b.loan})
	}
	boundaries := o.boundaries[at.chain[len(at.chain)-1]]
	named := false
	for _, k := range boundaries {
		if len(boundaries) == 1 || k.protocol == b.protocol && k.argument == b.argument {
			named = true
			f = f.with("boundary", obj("symbol", k.symbol, "protocol", k.protocol, "source", k.origin,
				"argument", k.argument, "entry", k.entry.report(), "exit", k.exit.report(),
				"outcomes", k.outcomesReport()))
		}
	}
	if len(boundaries) > 0 && !named {
		f = append(f, member{"boundaries", boundariesReport(boundaries)})
	}
	o.publish(f, nil)
}

func (o *orderCheck) publish(f, extra object) {
	f = append(f, extra...)
	if o.reported.add(f) {
		o.findings = append(o.findings, f)
	}
	if f.get("status") == "violation" {
		o.violation = true
	} else {
		o.unverified = true
	}
}

// arguments are those of a call, one entry of each list for an argument.
type arguments struct {
	pointers []pointed
	values   []string
	lengths  []int64
}

func (p *path) arguments(call *ir.StepCall) arguments {
	var a arguments
	for _, arg := range call.Arguments {
		a.pointers = append(a.pointers, p.pointedBy(arg))
		length := int64(unknownLength)
		switch arg := arg.(type) {
		case ir.PointerNone:
			if arg.Constant != nil {
				length = *arg.Constant
			}
		case ir.PointerNull:
			length = 0
		}
		a.lengths = append(a.lengths, length)
	}
	for _, value := range call.ArgumentValues {
		a.values = append(a.values, p.valueOf(value))
	}
	return a
}

var permissionNames = [...]string{ir.Writable: "writable", ir.ReadOnly: "readonly",
	ir.UnknownPermission: "unknown"}

// declare gives a variable that is no pointer its storage.
func (p *path) declare(symbol, origin string, permission ir.Permission, alignment, bytes int64) {
	p.env["&"+symbol] = origin
	p.permissions[origin] = permissionNames[permission]
	p.extents["&"+symbol] = extent{alignment: alignment, size: bytes, known: bytes > 0}
	delete(p.dead, origin)
	delete(p.values, origin)
}

// invoke follows the body of a function from its call on.
func (o *orderCheck) invoke(f *frame, args arguments, input *path) []*path {
	fn := f.fn
	if fn.Order == nil {
		o.unproven("UNSUPPORTED_PROTOCOL_MODEL", "no ordered protocol facts", f.start())
		return nil
	}
	if len(f.chain) > maxProtocolChain {
		o.unproven("UNSUPPORTED_PROTOCOL_RECURSION", "protocol call depth exceeds 32", f.start())
		return nil
	}
	contract := o.contracts[fn.Symbol]
	if o.needsAccess && contract != nil && contract.accessesDeclared {
		o.unproven("MEMORY_CONTRACT_BODY_UNVERIFIED",
			"available body needs memory-contract refinement checking", f.start())
	}
	valid := true
	boundaries := o.boundaries[fn.Symbol]
	for i := range boundaries {
		b := &boundaries[i]
		if len(b.outcomes) > 0 && !fn.Order.ReturnsInt {
			o.atBoundary("UNSUPPORTED_BOUNDARY_RESULT", "unverified",
				"result-dependent boundary requires an int-returning implementation", f.start(),
				boundaryCase{protocol: b.protocol, argument: b.argument})
			valid = false
		}
		if !o.boundaryMatches(b, b.entry, args, input, f, "PRECONDITION", "") {
			valid = false
		}
	}
	if !valid {
		return nil
	}
	start := input.clone()
	for _, origin := range input.env {
		if origin != "" {
			start.outer.add(origin)
		}
	}
	start.env, start.null, start.extents = make(map[string]string), make(set), make(map[string]extent)
	start.flow, start.returnValue, start.lastResult = "", "unknown", "unknown"
	start.returned, start.last = pointed{}, pointed{}
	var origins []string // of the parameters
	for i, param := range fn.Order.Parameters {
		if param.Kind == ir.IntParameter || param.Kind == ir.ScalarParameter {
			origin := f.name + "|parameter|" + param.Symbol
			origins = append(origins, origin)
			start.declare(param.Symbol, origin, param.Permission, param.Alignment, param.Bytes)
			if param.Kind == ir.IntParameter && i < len(args.values) && args.values[i] != "unknown" {
				start.values[origin] = args.values[i]
			}
			continue
		}
		var to pointed
		if i < len(args.pointers) {
			to = args.pointers[i]
		}
		start.env[param.Symbol], start.extents[param.Symbol] = to.origin, to.extent
		if to.kind == "null" {
			start.null.add(param.Symbol)
		}
	}
	result := o.execute(&fn.Order.Body, []*path{start}, f)
	for _, p := range result {
		o.leave(p, input, f, args, origins)
	}
	return result
}

// leave ends a call: it checks what is returned and brings back the variables of the caller.
func (o *orderCheck) leave(p, input *path, f *frame, args arguments, parameters []string) {
	for _, origin := range parameters {
		o.finish(p, origin, f.at(f.fn.Last))
	}
	if c := o.contracts[f.fn.Symbol]; c != nil && c.returns != nil {
		o.returnMatches(c.returns, p, f, args)
	}
	if o.checkMemory && p.returned.kind == "origin" && p.dead[p.returned.origin] {
		o.violated("EXPIRED_POINTER_RETURN", "returned pointer's storage expires before function return",
			f.at(p.returnedLine))
	} else if o.checkMemory && p.returned.kind == "unknown" {
		o.unproven("UNKNOWN_POINTER_RETURN", "returned pointer's origin and lifetime are not established",
			f.at(p.returnedLine))
	}
	p.dropLoans(parameters)
	boundaries := o.boundaries[f.fn.Symbol]
	for i := range boundaries {
		b := &boundaries[i]
		if len(b.outcomes) == 0 {
			o.boundaryMatches(b, b.exit, args, p, f, "POSTCONDITION", "")
			continue
		}
		if p.returnValue == "unknown" {
			o.atBoundary("UNKNOWN_BOUNDARY_RESULT", "unverified", "implementation return value is not "+
				"established; cannot select a boundary postcondition", f.start(),
				boundaryCase{protocol: b.protocol, argument: b.argument})
		}
		for _, outcome := range b.outcomes {
			if outcome.result == p.returnValue {
				o.boundaryMatches(b, outcome.exit, args, p, f, "POSTCONDITION", p.returnValue)
			}
		}
	}
	p.last, p.lastResult = p.returned, p.returnValue
	caller := input.clone()
	p.env, p.outer, p.null, p.extents = caller.env, caller.outer, caller.null, caller.extents
	p.returned, p.returnedLine, p.returnValue = input.returned, input.returnedLine, input.returnValue
	p.flow = ""
}

// dropLoans forgets the borrows held by resources that have been reported as they ended.
func (p *path) dropLoans(resources []string) {
	for key, l := range p.loans {
		if slices.Contains(resources, l.resource) {
			delete(p.loans, key)
		}
	}
}

// returnMatches checks that an implementation returns what its contract says.
func (o *orderCheck) returnMatches(want *returnedPointer, p *path, f *frame, args arguments) {
	const mismatch = "POINTER_RETURN_CONTRACT_MISMATCH"
	if !f.fn.Order.ReturnsPointer || want.argument > len(args.pointers) {
		o.unproven("POINTER_RETURN_ARGUMENT_MISMATCH",
			"returnPointer needs a pointer result and an available argument", f.start())
		return
	}
	argument := args.pointers[want.argument-1]
	expected := argument.extent.shifted(want.offset)
	switch got := p.returned; {
	case got.kind == "null":
		if !want.nullable {
			o.violated(mismatch, "implementation returns null despite a non-null returnPointer contract",
				f.start())
		}
	case argument.origin == "" || got.origin == "" || !argument.extent.known || !got.extent.known:
		o.unproven("UNKNOWN_POINTER_RETURN_CONTRACT",
			"returnPointer implementation needs established origins and positions", f.start())
	case got.origin != argument.origin || p.dead[got.origin] || got.extent.invalid || expected.invalid ||
		got.extent.offset != expected.offset:
		o.violated(mismatch, "implementation does not return the declared argument at the required live "+
			"position", f.start())
	}
}

func (o *orderCheck) boundaryMatches(b *boundary, expected boundaryState, args arguments, p *path,
	f *frame, stage, returned string) bool {
	about := boundaryCase{returned: returned, protocol: b.protocol, argument: b.argument}
	unproven := func(code, message string) bool {
		o.atBoundary(code, "unverified", message, f.start(), about)
		return false
	}
	violated := func(message string) bool {
		o.atBoundary("BOUNDARY_"+stage+"_MISMATCH", "violation", message, f.start(), about)
		return false
	}
	if !slices.Contains(o.selected, b.protocol) {
		return unproven("MISSING_BOUNDARY_PROTOCOL",
			"function boundary requires selected protocol "+b.protocol)
	}
	if b.argument > len(args.pointers) || expected.bufferArgument > len(args.pointers) {
		return unproven("UNKNOWN_BOUNDARY_ARGUMENT", "boundary arguments are not established")
	}
	resource, buffer := args.pointers[b.argument-1].origin, ""
	borrows := expected.bufferArgument > 0
	if borrows {
		buffer = args.pointers[expected.bufferArgument-1].origin
	}
	if resource == "" || borrows && buffer == "" {
		return unproven("UNKNOWN_BOUNDARY_ARGUMENT", "boundary requires tracked pointer origins")
	}
	if p.dead[resource] || p.dead[buffer] {
		return violated("boundary origin has expired")
	}
	if o.state(p, b.protocol, resource) != expected.state {
		return violated("boundary requires state '" + expected.state + "'")
	}
	l, active := p.loans[pair(b.protocol, resource)]
	if !borrows && active {
		about.loan = l.report()
		return violated("boundary requires no active borrow")
	}
	if borrows && (!active || l.origin != buffer || l.mode != expected.mode) {
		return violated("boundary borrow does not match its origin and mode")
	}
	return true
}

func (o *orderCheck) state(p *path, protocol, resource string) string {
	if state, ok := p.states[pair(protocol, resource)]; ok {
		return state
	}
	return o.protocols[protocol].initial
}

// finish ends the lifetime of a storage.
func (o *orderCheck) finish(p *path, origin string, at place) {
	for _, key := range sorted(p.loans) {
		l := p.loans[key]
		if l.origin == origin {
			o.violated("BORROW_OUTLIVES_BUFFER",
				"buffer lifetime ends while an asynchronous borrow is active", at, "borrow", l.report())
		}
		if l.resource == origin {
			o.violated("BORROW_NOT_ENDED",
				"resource lifetime ends before its borrow-completion operation", at, "borrow", l.report())
		}
	}
	p.dead.add(origin)
	p.dropMarks(origin)
	// The origin may be used again when the block is entered again; pointers to it stay expired.
	expired := origin + "|expired-lifetime"
	for name, to := range p.env {
		if to == origin && !strings.HasPrefix(name, "&") {
			p.env[name] = expired
			p.dead.add(expired)
		}
	}
	delete(p.values, origin)
	for _, id := range o.selected {
		key := pair(id, origin)
		if state, ok := p.states[key]; ok {
			if !slices.Contains(o.protocols[id].terminal, state) {
				o.violated("PROTOCOL_EXIT_STATE", "resource leaves its lifetime in nonterminal state '"+
					state+"' of protocol '"+id+"'", at)
			}
			delete(p.states, key)
		}
	}
}

// allowed checks that no resource is in a state that forbids one of the effects.
func (o *orderCheck) allowed(p *path, effects []string, at place) bool {
	ok := true
	for _, id := range o.selected {
		guards := o.protocols[id].forbidWhile
		for _, key := range sorted(p.states) {
			resource, found := strings.CutPrefix(key, pair(id, ""))
			if !found {
				continue
			}
			state := p.states[key]
			for _, effect := range effects {
				if slices.Contains(guards[state], effect) {
					o.violated("STATE_FORBIDDEN_EFFECT", "effect '"+effect+"' is forbidden while protocol '"+
						id+"' is in state '"+state+"'", at, "stateRequirement", obj("protocol", id,
						"state", state, "resourceOrigin", resource, "effect", effect,
						"source", o.protocols[id].origin))
					ok = false
				}
			}
		}
	}
	return ok
}

// call follows a call of a protocol operation, of a function in view, or of any other.
func (o *orderCheck) call(call *ir.StepCall, p *path, f *frame, line int) []*path {
	symbol := call.Symbol
	fn, contract := o.functions[symbol], o.contracts[symbol]
	p.lastResult = "unknown"
	p.last = pointed{kind: "unknown"}
	args := p.arguments(call)
	at := place{f.fn, line, extend(f.chain, symbol)}
	if fn == nil && call.PointerResultUsed &&
		(contract == nil || contract.returns == nil && contract.allocates == nil) {
		o.unproven("UNSUPPORTED_POINTER_RESULT_CONTRACT",
			"external pointer results need an origin and lifetime contract", at)
		return nil
	}
	if fn == nil {
		var effects []string
		if contract != nil {
			effects = contract.effects
		}
		if heapPrimitives[symbol] {
			effects = addNew(slices.Clip(effects), "heap_allocate")
		}
		if !o.allowed(p, effects, at) {
			return nil
		}
		if o.heapBudget >= 0 && slices.Contains(effects, "heap_allocate") &&
			(contract == nil || contract.allocates == nil) {
			o.unproven("UNKNOWN_HEAP_USAGE",
				symbol+" may allocate storage that no allocation contract sizes", at)
			return nil
		}
	}
	var result []*path
	matched := false
	for _, id := range o.selected {
		for i := range o.protocols[id].operations {
			op := &o.protocols[id].operations[i]
			if op.symbol != symbol {
				continue
			}
			matched = true
			for j := range op.transitions {
				if q := p.clone(); o.operate(q, id, op, &op.transitions[j], call, args, at) {
					result = append(result, q)
				}
			}
		}
	}
	switch {
	case matched:
		return result
	case fn != nil && slices.Contains(f.chain, symbol):
		o.allowed(p, []string{"recurse"}, at)
		o.unproven("UNSUPPORTED_PROTOCOL_RECURSION", "recursive protocol call", at)
		return nil
	case fn != nil:
		name := f.name + "/" + symbol + "@" + strconv.Itoa(line)
		return o.invoke(&frame{fn, name, at.chain}, args, p)
	case o.boundaries[symbol] != nil:
		o.atBoundary("BOUNDARY_BODY_UNAVAILABLE", "unverified",
			"function boundary cannot replace an unavailable implementation", at, boundaryCase{})
		return nil
	}
	return o.external(p, call, contract, args, f, at)
}

// external follows a call of a function that is not in view.
func (o *orderCheck) external(p *path, call *ir.StepCall, contract *contract, args arguments,
	f *frame, at place) []*path {
	if !o.externalAccesses(p, call.Symbol, args, at) {
		return nil
	}
	o.fence(p, contract)
	if contract == nil {
		if len(o.selected) == 0 {
			return []*path{p}
		}
		o.missingProtocolContract(at)
		return nil
	}
	if r := contract.returns; r != nil {
		if !call.ReturnsPointer || r.argument > len(args.pointers) {
			o.unproven("POINTER_RETURN_ARGUMENT_MISMATCH",
				"returnPointer needs a pointer result and an available argument", at)
			return nil
		}
		to := args.pointers[r.argument-1]
		to.kind, to.extent = "origin", to.extent.shifted(r.offset)
		switch {
		case to.origin == "" || !to.extent.known:
			o.unproven("UNKNOWN_POINTER_RETURN_CONTRACT",
				"returnPointer argument origin and position are not established", at)
			return nil
		case p.dead[to.origin]:
			o.violated("EXPIRED_BORROW_ORIGIN", "returnPointer argument has expired", at)
			return nil
		case to.extent.invalid:
			o.violated("MEMORY_POINTER_RANGE",
				"returnPointer argument or returned position leaves its storage range", at)
			return nil
		}
		p.last = to
	}
	withinLimits, null := true, p // null is the path on which the result is null
	if a := contract.allocates; a != nil {
		if !call.ReturnsPointer || a.sizeArgument > len(args.pointers) ||
			a.countArgument > len(args.pointers) {
			o.unproven("ALLOCATION_ARGUMENT_MISMATCH",
				"allocates needs a pointer result and its size arguments", at)
			return nil
		}
		null = p.clone()
		bytes := args.lengths[a.sizeArgument-1]
		if a.countArgument > 0 {
			bytes = product(bytes, args.lengths[a.countArgument-1])
		}
		origin := p.allocate(f.name + "|heap@" + decimal(call.Site))
		p.allocators[origin], p.allocated[origin] = call.Symbol, bytes
		p.last = pointed{origin, "origin",
			extent{size: max(bytes, 0), alignment: a.alignment, known: bytes >= 0, atStart: true}}
		withinLimits = o.withinLimits(p, call.Symbol, a, at)
	}
	if len(o.selected) > 0 && !contract.preservesProtocols {
		o.missingProtocolContract(at)
		return nil
	}
	var result []*path
	if withinLimits {
		result = append(result, p)
	}
	if contract.returns != nil && contract.returns.nullable ||
		contract.allocates != nil && contract.allocates.nullable {
		null = null.clone()
		null.last = pointed{kind: "null"}
		result = append(result, null)
	}
	return result
}

func (o *orderCheck) missingProtocolContract(at place) {
	o.unproven("MISSING_PROTOCOL_CONTRACT",
		"external call does not establish preservation or transitions of selected protocols", at)
}

// product returns -1 if the size is not known or too large.
func product(size, count int64) int64 {
	if size < 0 || count < 0 || count > 0 && size > maxInt64/count {
		return -1
	}
	return size * count
}

// withinLimits checks the capacity of an allocator and the heap budget after an allocation.
func (o *orderCheck) withinLimits(p *path, symbol string, a *allocator, at place) bool {
	objects, bytes, sized := 0, int64(0), !p.untracked
	for origin, owner := range p.allocators {
		if p.dead[origin] {
			continue
		}
		if owner == symbol {
			objects++
		}
		size := p.allocated[origin]
		if size < 0 || bytes > maxInt64-size {
			sized = false
		} else {
			bytes += size
		}
	}
	status := func(known, exceeded bool) string {
		if !known {
			return "unverified"
		}
		if exceeded {
			return "violation"
		}
		return "verified"
	}
	if a.capacity > 0 {
		s := status(!p.untracked, objects > a.capacity)
		o.resources.add(obj("kind", "allocatorCapacity", "allocator", symbol, "capacity", a.capacity,
			"liveObjects", orNil(!p.untracked, objects), "file", at.fn.File, "line", at.line,
			"callChain", at.chain, "status", s))
		switch s {
		case "unverified":
			o.unproven("UNKNOWN_ALLOCATION_CAPACITY", "live objects of "+symbol+
				" cannot be counted: an earlier allocation from this site may still be live", at)
			return false
		case "violation":
			o.violated("ALLOCATION_CAPACITY", strconv.Itoa(objects)+" live objects of "+symbol+
				" exceed its declared capacity of "+strconv.Itoa(a.capacity), at)
			return false
		}
	}
	if o.heapBudget >= 0 {
		s := status(sized, bytes > o.heapBudget)
		o.resources.add(obj("kind", "heapBudget", "maxLiveHeapBytes", o.heapBudget,
			"liveBytes", orNil(sized, bytes), "file", at.fn.File, "line", at.line, "callChain", at.chain,
			"status", s))
		switch s {
		case "unverified":
			why := "an allocation size is not a constant"
			if p.untracked {
				why = "an earlier allocation from a repeated site may still be live"
			}
			o.unproven("UNKNOWN_HEAP_USAGE", "live allocated bytes are not established: "+why, at)
			return false
		case "violation":
			o.violated("HEAP_BUDGET_EXCEEDED", decimal(bytes)+
				" live allocated bytes exceed the profile's maxLiveHeapBytes of "+decimal(o.heapBudget), at)
			return false
		}
	}
	return true
}

// operate moves a resource from one state of a protocol to the next.
func (o *orderCheck) operate(p *path, id string, op *operation, t *transition, call *ir.StepCall,
	args arguments, at place) bool {
	spec := o.protocols[id]
	switch {
	case o.functions[op.symbol] != nil:
		o.unproven("PROTOCOL_IMPLEMENTATION_UNVERIFIED",
			"an available operation implementation needs protocol refinement checking", at)
		return false
	case t.result == "" && !call.Void || t.result != "" && !call.ReturnsInt:
		o.unproven("UNSUPPORTED_PROTOCOL_RESULT", "result-dependent operations require int returns; "+
			"other non-void operations need explicit outcomes", at)
		return false
	case op.argument > len(args.pointers):
		o.unproven("PROTOCOL_ARGUMENT_MISMATCH", "resource argument is absent", at)
		return false
	case args.pointers[op.argument-1].origin == "":
		o.unproven("UNKNOWN_PROTOCOL_RESOURCE", "resource identity or entry state is not established", at)
		return false
	}
	resource := args.pointers[op.argument-1].origin
	if !o.access(p, resource, "write", at, true, false) {
		return false
	}
	delete(p.values, resource)
	key := pair(id, resource)
	if before := o.state(p, id, resource); !slices.Contains(op.sources, before) {
		o.violated("PROTOCOL_PRECONDITION", "operation requires "+listed(op.sources)+
			"; resource may be '"+before+"' in protocol '"+id+"'", at)
		return false
	}
	if !o.externalAccesses(p, op.symbol, args, at) {
		return false
	}
	o.fence(p, o.contracts[op.symbol])
	if t.releaseBorrow {
		ended, ok := p.loans[key]
		if !ok {
			o.violated("BORROW_NOT_ACTIVE", "completion operation has no active borrow", at)
			return false
		}
		delete(p.loans, key)
		for _, name := range ended.marksOnRelease {
			p.setMark(ended.origin, name, ended.bytes, ended.bytesKnown)
		}
	}
	if t.borrowArgument > 0 && !o.borrow(p, spec, resource, t, args, at) {
		return false
	}
	p.states[key] = t.target
	if t.result != "" {
		p.lastResult = t.result
	}
	return true
}

// borrow starts the borrow of a buffer that a transition asks for.
func (o *orderCheck) borrow(p *path, spec *protocol, resource string, t *transition, args arguments,
	at place) bool {
	key := pair(spec.id, resource)
	if _, ok := p.loans[key]; ok {
		o.violated("BORROW_ALREADY_ACTIVE", "resource already holds an asynchronous borrow", at)
		return false
	}
	if t.borrowArgument > len(args.pointers) {
		o.unproven("BORROW_ARGUMENT_MISMATCH", "borrowed buffer argument is absent", at)
		return false
	}
	buffer, e := args.pointers[t.borrowArgument-1].origin, args.pointers[t.borrowArgument-1].extent
	if !o.access(p, buffer, t.borrowMode, at, false, false) || !o.borrowFits(spec, t, e, at) {
		return false
	}
	resourceBuffer := buffer == resource
	for _, id := range o.selected {
		_, ok := p.states[pair(id, buffer)]
		resourceBuffer = resourceBuffer || ok
	}
	if resourceBuffer {
		o.unproven("UNSUPPORTED_RESOURCE_BORROW",
			"borrowing a protocol resource as buffer needs a refinement model", at)
		return false
	}
	if len(t.requireRegion) > 0 && !o.regionHolds(p, spec, t, buffer, at) {
		return false
	}
	length := int64(unknownLength)
	if t.lengthArgument == 0 {
		length = wholeStorage
	} else if t.lengthArgument <= len(args.lengths) {
		length = args.lengths[t.lengthArgument-1]
	}
	bytes, known := e.marked(length)
	if !o.marksHold(p, buffer, spec.id, t, bytes, known, at) {
		return false
	}
	if t.borrowMode == "write" {
		delete(p.values, buffer)
	}
	p.loans[key] = loan{origin: buffer, resource: resource, mode: t.borrowMode, protocol: spec.id,
		at: witness{site{at.fn.File, at.line}, at.chain}, bytes: bytes, bytesKnown: known,
		marksOnRelease: t.marksOnRelease}
	return true
}

// borrowFits checks the size and the alignment that a borrow asks for.
func (o *orderCheck) borrowFits(spec *protocol, t *transition, e extent, at place) bool {
	established := e.established()
	if t.minBytes > 0 {
		status := e.holds(t.minBytes)
		requirement := obj("protocol", spec.id, "source", spec.origin, "argument", t.borrowArgument,
			"requiredMinimumBytes", t.minBytes, "file", at.fn.File, "line", at.line, "callChain", at.chain,
			"resultCase", t.result, "status", status, "storageBytes", orNil(established, e.size),
			"byteOffset", orNil(established, e.offset), "availableBytes", orNil(established, e.size-e.offset),
			"unit", "c-sizeof-bytes")
		o.borrowCapacity.add(requirement)
		code, message := "BORROW_CAPACITY_REQUIREMENT", "buffer is smaller than the required borrow capacity"
		if e.invalid {
			code, message = "BORROW_POINTER_RANGE", "borrow pointer arithmetic leaves its storage range"
		} else if !established {
			code, message = "UNKNOWN_BORROW_CAPACITY", "buffer capacity is not established"
		}
		if status != "verified" {
			o.report(code, status, message, at, "capacityRequirement", requirement)
			return false
		}
	}
	if t.alignment > 0 {
		status := e.aligned(t.alignment)
		requirement := obj("protocol", spec.id, "source", spec.origin, "argument", t.borrowArgument,
			"requiredAlignment", t.alignment, "baseAlignment", orNil(e.alignment > 0, e.alignment),
			"byteOffset", orNil(established, e.offset), "file", at.fn.File, "line", at.line,
			"callChain", at.chain, "resultCase", t.result, "status", status, "unit", "c-sizeof-bytes")
		o.borrowAlignment.add(requirement)
		if status != "verified" {
			o.report(alignmentCode(e, status, "BORROW"), status,
				"borrow pointer alignment requirement is not satisfied or established", at,
				"alignmentRequirement", requirement)
			return false
		}
	}
	return true
}

// alignmentCode returns the code for an unmet alignment of a "BORROW" or a "MEMORY" access.
func alignmentCode(e extent, status, what string) string {
	switch {
	case e.invalid:
		return what + "_POINTER_RANGE"
	case status == "violation":
		return what + "_ALIGNMENT_REQUIREMENT"
	}
	return "UNKNOWN_" + what + "_ALIGNMENT"
}

// holds returns the status of the requirement that so many bytes follow the pointer.
func (e extent) holds(bytes int64) string {
	switch {
	case e.invalid:
		return "violation"
	case !e.known:
		return "unverified"
	case e.size-e.offset < bytes:
		return "violation"
	}
	return "verified"
}

// regionHolds checks that the region of a buffer has the properties a borrow asks for.
func (o *orderCheck) regionHolds(p *path, spec *protocol, t *transition, buffer string, at place) bool {
	symbol := p.allocators[buffer]
	name, placement, storage := o.automaticRegion, o.automaticRegionOrigin, "automatic"
	if symbol != "" {
		c := o.contracts[symbol]
		name, placement, storage = c.allocates.region, c.origin, "allocation"
	}
	missing := []string{}
	status := "unverified"
	if name != "" {
		status = "verified"
		for _, property := range t.requireRegion {
			if !slices.Contains(o.checker.regions[name].properties, property) {
				missing = append(missing, property)
				status = "violation"
			}
		}
	}
	requirement := obj("protocol", spec.id, "source", spec.origin, "argument", t.borrowArgument,
		"requiredProperties", t.requireRegion, "storage", storage, "allocator", textOrNil(symbol),
		"region", textOrNil(name), "regionSource", orNil(name != "", o.checker.regions[name].origin),
		"placementSource", orNil(symbol != "" || name != "", placement), "missingProperties", missing,
		"file", at.fn.File, "line", at.line, "callChain", at.chain, "resultCase", t.result,
		"status", status)
	o.protocolResult.regions.add(requirement)
	switch status {
	case "unverified":
		o.unproven("UNKNOWN_BORROW_REGION", "the region holding the borrowed storage is not declared", at,
			"regionRequirement", requirement)
	case "violation":
		o.violated("BORROW_REGION_REQUIREMENT", "borrowed storage lies in region '"+name+
			"', which lacks "+listed(missing), at, "regionRequirement", requirement)
	}
	return status == "verified"
}

// marksHold checks that the borrowed bytes carry the marks a borrow asks for.
func (o *orderCheck) marksHold(p *path, buffer, protocol string, t *transition, bytes span, known bool,
	at place) bool {
	for _, name := range t.requireMarks {
		m := p.marks[pair(buffer, name)]
		status := "unverified"
		if known && m.definite.covers(bytes) {
			continue
		}
		code, lack := "UNKNOWN_BORROW_MARK", "may lack"
		if !m.possibleAll && (known && !m.possible.covers(bytes) || !known && len(m.possible) == 0) {
			status, code, lack = "violation", "BORROW_MARK_REQUIRED", "lack"
		}
		o.report(code, status, "borrowed bytes "+lack+" required mark '"+name+"'", at,
			"markRequirement", obj("mark", name, "source", o.checker.marks[name].origin,
				"protocol", protocol, "argument", t.borrowArgument,
				"byteRange", orNil(known, []any{bytes.lo, bytes.hi}), "markedBytes", m.definite.report(),
				"status", status))
		return false
	}
	return true
}
