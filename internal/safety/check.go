package safety

import (
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/puffball1567/koichiro/internal/ir"
)

// verdict is the status of the whole project as its parts are added.
type verdict struct {
	status   string
	accepted bool
}

func (v *verdict) add(status string) {
	rank := []string{"verified", "conditional", "unverified", "violation"}
	if slices.Index(rank, status) > slices.Index(rank, v.status) {
		v.status = status
	}
}

func (c *checker) check() object {
	byContract := make(map[string][]object)
	for _, symbol := range sorted(c.contracts) {
		contract := c.contracts[symbol]
		if found := c.contractFindings(symbol, contract); len(found) > 0 {
			byContract[symbol] = found
		}
	}
	depthEvidence, depthAssumptions := c.contractDepths(byContract)
	result := verdict{"verified", true}
	if len(depthAssumptions) > 0 {
		result.status = "conditional"
	}
	var findings []object
	for _, symbol := range sorted(byContract) {
		for _, f := range byContract[symbol] {
			findings = append(findings, f)
			result.accepted = false
			if status := f.get("status").(string); status != "conditional" {
				result.add(status)
			}
		}
	}
	var obligations []object
	for _, k := range c.checks {
		o := c.obligation(k)
		obligations = append(obligations, o)
		findings = append(findings, o.get("findings").([]object)...)
		result.accepted = result.accepted && o.get("accepted").(bool)
		result.add(o.get("status").(string))
	}
	return c.report(result, obligations, findings, depthEvidence, sorted(depthAssumptions))
}

// contractFindings compares a contract with the implementation or the stores that are in view.
func (c *checker) contractFindings(symbol string, contract *contract) []object {
	var found []object
	add := func(code, status, message string, at site, chain ...string) {
		found = append(found, finding(code, status, message, at, chain))
	}
	says := callEffects
	if contract.vocabulary >= 2 {
		says = extend(callEffects, externalEffects...)
	}
	fn := c.functions[symbol]
	switch {
	case heapPrimitives[symbol] && fn == nil:
		if !slices.Contains(contract.effects, "heap_allocate") {
			add("CONTRACT_EFFECT_MISMATCH", "violation",
				"known allocation primitive cannot be declared nonallocating", site{contract.origin, 0}, symbol)
		}
	case fn != nil:
		s := c.summarize(symbol, says, "", false)
		for _, effect := range sorted(s.effects) {
			if !slices.Contains(contract.effects, effect) && slices.Contains(says, effect) {
				add("CONTRACT_EFFECT_MISMATCH", "violation",
					"implementation may perform undeclared effect '"+effect+"'", c.start(symbol), symbol)
			}
		}
		if s.unverified {
			add("CONTRACT_BODY_UNVERIFIED", "unverified",
				"implementation effect contract could not be established", c.start(symbol), symbol)
		}
	default:
		for _, store := range c.cellStores[symbol] {
			at := site{store.File, store.Line}
			if store.Kind == ir.NullFunction {
				continue
			}
			if store.Kind != ir.NamedFunction {
				add("CONTRACT_STORE_UNKNOWN", "unverified", "what is stored here is not a function named "+
					"in the source, so the contract for "+symbol+" cannot be checked against it", at, symbol)
				continue
			}
			effects, unverified := make(set), false
			if c.functions[store.Symbol] != nil {
				s := c.summarize(store.Symbol, says, "", false)
				effects, unverified = s.effects, s.unverified
			} else if other := c.contracts[store.Symbol]; other != nil {
				effects.add(other.effects...)
			} else {
				unverified = true
			}
			for _, effect := range sorted(effects) {
				if !slices.Contains(contract.effects, effect) {
					add("CONTRACT_EFFECT_MISMATCH", "violation", "the function stored here may perform effect '"+
						effect+"', which the contract for "+symbol+" does not declare", at, symbol, store.Symbol)
				}
			}
			if unverified {
				add("CONTRACT_BODY_UNVERIFIED", "unverified", "the effects of the function stored here could "+
					"not be established, so the contract for "+symbol+" is not shown to cover it",
					at, symbol, store.Symbol)
			}
		}
	}
	if fn == nil {
		return found
	}
	for _, context := range contract.contexts {
		s := c.summarize(symbol, c.contexts[context], context, true)
		s.inContext(context)
		found = append(found, s.findings...)
		for _, effect := range c.contexts[context] {
			if s.effects[effect] {
				w := s.witnesses[effect]
				found = append(found, finding("CONTRACT_CONTEXT_MISMATCH", "violation",
					"implementation violates context '"+context+"': "+effect, w.site, w.chain).
					with("executionContext", context))
			}
		}
	}
	return found
}

// contractDepths compares declared call depths with the implementations in view.
func (c *checker) contractDepths(byContract map[string][]object) (evidence []object, assumptions set) {
	assumptions = make(set)
	for _, symbol := range sorted(c.contracts) {
		contract := c.contracts[symbol]
		if c.functions[symbol] == nil || contract.maxCallDepth == 0 {
			continue
		}
		depth, w := c.callDepth(symbol)
		evidence = append(evidence, obj("symbol", symbol, "declaredMaximum", contract.maxCallDepth,
			"upperBound", orNil(depth.known, depth.amount), "assumptions", sorted(w.assumptions),
			"callChain", depth.tail, "unit", "source-call-frames"))
		assumptions.addAll(w.assumptions)
		found := append(byContract[symbol], w.findings...)
		if depth.known && depth.amount > int64(contract.maxCallDepth) {
			found = append(found, finding("CONTRACT_CALL_DEPTH_MISMATCH", "violation",
				"implementation call depth "+decimal(depth.amount)+" exceeds declared "+
					decimal(int64(contract.maxCallDepth)), depth.site, depth.tail))
		}
		if len(found) > 0 {
			byContract[symbol] = found
		}
	}
	for _, name := range sorted(assumptions) {
		if !slices.Contains(c.acceptedNames, name) {
			const group = "<depth-contracts>"
			byContract[group] = append(byContract[group], finding("UNACCEPTED_ASSUMPTION", "conditional",
				"depth contract proof depends on unaccepted external assumption: "+name, site{}, nil))
		}
	}
	return evidence, assumptions
}

// root returns the function that a check names.
func (c *checker) root(k check) string {
	var matches []string
	for symbol, fn := range c.functions {
		if fn.File == k.file && fn.Name == k.function && (k.symbol == "" || k.symbol == symbol) {
			matches = append(matches, symbol)
		}
	}
	if len(matches) != 1 {
		fail(k.file, ": check must identify exactly one definition of '", k.function, "'; got ",
			len(matches))
	}
	return matches[0]
}

// obligation checks one function against one profile.
func (c *checker) obligation(k check) object {
	root := c.root(k)
	fn := c.functions[root]
	context := c.profileContexts[k.profile]
	asked, forbidden := c.profiles[k.profile], c.profiles[k.profile]
	if context != "" {
		asked = extend(asked, c.contexts[context]...)
		forbidden = slices.Clone(forbidden)
		for _, effect := range c.contexts[context] {
			forbidden = addNew(forbidden, effect)
		}
	}
	s := c.summarize(root, asked, context, true)
	checkMemory := c.memoryProfiles[k.profile]
	selected := c.protocolProfiles[k.profile]
	heapBudget, limitsHeap := c.heapBudgets[k.profile]
	if !limitsHeap {
		heapBudget = -1
	}
	ordered := len(selected) > 0 || c.requiresMemory() || checkMemory || limitsHeap
	var scope any
	if ordered {
		scope = c.scope(fn, root, asked, context, s)
	}
	for _, symbol := range sorted(s.boundaries) {
		for _, b := range c.boundaries[symbol] {
			if !slices.Contains(selected, b.protocol) {
				s.unproven("MISSING_BOUNDARY_PROTOCOL", "called function boundary requires selected protocol '"+
					b.protocol+"'", s.boundaries[symbol].site, s.boundaries[symbol].chain)
			}
		}
	}
	order := new(protocolResult)
	if ordered {
		order = c.checkProtocols(root, selected, checkMemory, heapBudget)
		s.findings = append(s.findings, order.findings...)
		s.assumptions.addAll(order.assumptions)
		s.unverified = s.unverified || order.unverified
		s.violation = s.violation || order.violation
	}
	stack := c.stackEvidence(root, k.profile, s)
	timing := c.timingEvidence(root, k.profile, s)
	depth := c.depthEvidence(root, k.profile, s)

	status := "verified"
	if len(s.assumptions) > 0 {
		status = "conditional"
	}
	if s.unverified {
		status = "unverified"
	}
	for _, effect := range forbidden {
		if s.effects[effect] {
			s.violated("FORBIDDEN_EFFECT", "profile '"+k.profile+"' forbids possible source effect '"+
				effect+"' in this call closure", s.witnesses[effect].site, s.witnesses[effect].chain)
		}
	}
	s.inContext(context)
	if s.violation {
		status = "violation"
	}
	ok := status == "verified" || status == "conditional"
	assumptions := sorted(s.assumptions)
	for _, name := range assumptions {
		if !slices.Contains(c.acceptedNames, name) {
			ok = false
			s.findings = append(s.findings, finding("UNACCEPTED_ASSUMPTION", "conditional",
				"external assumption is not accepted by the project: "+name, c.start(root), []string{root}))
		}
	}
	return obj("file", fn.File, "function", fn.Name, "symbol", root, "firstLine", fn.First,
		"lastLine", fn.Last, "profile", k.profile, "forbid", forbidden, "executionContext", context,
		"protocolScope", scope, "protocols", selected, "effects", sorted(s.effects), "status", status,
		"accepted", ok, "callDepth", depth, "stackUsage", stack, "executionTime", timing,
		"borrowCapacity", order.borrowCapacity.items, "accessCapacity", order.accessCapacity.items,
		"accessAlignment", order.accessAlignment.items, "sourceMemoryAccess", checkMemory,
		"sourceAccesses", order.sourceAccesses.items, "pointerFormations", order.formations.items,
		"borrowAlignment", order.borrowAlignment.items, "borrowRegion", order.regions.items,
		"mmioAccesses", order.registers.items, "resourceLimits", order.resources.items,
		"assumptions", assumptions, "findings", s.findings)
}

// scope returns the function whose order of operations is followed. For a block that is the
// function around it, whose effects then count as well.
func (c *checker) scope(fn *ir.EffectFunction, root string, asked []string, context string,
	s *summary) object {
	owner, kind := root, "function"
	if fn.BlockOf != "" {
		owner, kind = fn.BlockOf, "enclosing-function"
	}
	o := c.functions[owner]
	if o == nil {
		fail("missing enclosing protocol function: ", owner)
	}
	if fn.BlockOf != "" {
		outer := c.summarize(owner, asked, context, true)
		s.assumptions.addAll(outer.assumptions)
		s.findings = append(s.findings, outer.findings...)
		s.unverified = s.unverified || outer.unverified
		s.violation = s.violation || outer.violation
		for symbol, w := range outer.boundaries {
			s.boundaries[symbol] = w
		}
	}
	return obj("symbol", owner, "file", o.File, "firstLine", o.First, "lastLine", o.Last, "kind", kind)
}

func (c *checker) depthEvidence(root, profile string, s *summary) any {
	limit, ok := c.depthLimits[profile]
	if !ok {
		return nil
	}
	depth, w := c.callDepth(root)
	s.findings = append(s.findings, w.findings...)
	s.unverified = s.unverified || !depth.known
	s.assumptions.addAll(w.assumptions)
	if depth.known && depth.amount > int64(limit) {
		s.violated("CALL_DEPTH_LIMIT", "source call depth "+decimal(depth.amount)+" exceeds required "+
			decimal(int64(limit)), depth.site, depth.tail)
	}
	return obj("requiredMaximum", limit, "upperBound", orNil(depth.known, depth.amount),
		"callChain", depth.tail, "assumptions", sorted(w.assumptions), "unit", "source-call-frames")
}

func (c *checker) timingEvidence(root, profile string, s *summary) any {
	limit, ok := c.timeBudgets[profile]
	if !ok {
		return nil
	}
	fn := c.functions[root]
	bounds := c.timingBounds[timingKey{fn.File, fn.Name}]
	best := duration{-1, limit.unit}
	assumption := ""
	var used []object
	var reasons []string
	measured := len(bounds) > 0
	for _, b := range bounds {
		used = append(used, obj("value", b.value, "unit", b.unit, "method", b.method, "tool", b.tool,
			"source", b.origin, "stale", textOrNil(b.stale)))
		measured = measured && b.method == "measurement"
		switch {
		case b.method != "static-analysis":
			reasons = append(reasons, "a measurement is not an upper bound")
		case b.stale != "":
			reasons = append(reasons, b.stale)
		case b.unit != limit.unit:
			reasons = append(reasons, "the bound is in "+b.unit+", the limit in "+limit.unit)
		case best.value < 0 || b.value < best.value:
			best.value, assumption = b.value, b.assumption
		}
	}
	at, chain := c.start(root), []string{root}
	switch {
	case best.value > limit.value:
		s.violated("EXECUTION_TIME_EXCEEDED", "execution time bound "+decimal(best.value)+" "+limit.unit+
			" exceeds the profile's maxExecutionTime of "+decimal(limit.value)+" "+limit.unit, at, chain)
	case best.value >= 0:
	case len(bounds) == 0:
		s.unproven("MISSING_TIMING_EVIDENCE", "no timing evidence for "+fn.Name+" in "+fn.File, at, chain)
	default:
		code := "UNKNOWN_EXECUTION_TIME"
		if measured {
			code = "MEASUREMENT_IS_NOT_A_BOUND"
		}
		s.unproven(code, "no usable upper bound: "+strings.Join(reasons, "; "), at, chain)
	}
	if best.value >= 0 {
		s.assumptions.add(assumption)
	}
	report := func(d duration) object { return obj("value", d.value, "unit", d.unit) }
	return obj("maxExecutionTime", report(limit), "upperBound", orNil(best.value >= 0, report(best)),
		"evidence", used)
}

func (c *checker) stackEvidence(root, profile string, s *summary) any {
	limit, ok := c.stackBudgets[profile]
	if !ok {
		return nil
	}
	usage, w := c.stackUsage(root)
	s.findings = append(s.findings, w.findings...)
	s.assumptions.addAll(w.assumptions)
	known := usage.known
	frames := w.frames
	var preemption bound
	if c.interruptNesting != "" {
		preemption, known = c.preemption(root, s, &frames, known)
	}
	s.unverified = s.unverified || !known
	total := sum(usage.amount, preemption.amount)
	if known && total > limit {
		s.violated("STACK_LIMIT_EXCEEDED", "worst-case stack "+decimal(total)+" bytes ("+
			decimal(usage.amount)+" own, "+decimal(preemption.amount)+
			" for interrupts) exceeds the profile's maxStackBytes of "+decimal(limit),
			c.start(root), extend(usage.tail, preemption.tail...))
	}
	var interrupts any
	if c.interruptNesting != "" {
		interrupts = obj("nesting", c.interruptNesting, "entryBytes", c.interruptEntryBytes,
			"source", c.interruptOrigin, "preemptionBytes", orNil(known, preemption.amount),
			"preemptionChain", preemption.tail)
	}
	return obj("maxStackBytes", limit, "upperBound", orNil(known, total), "callChain", usage.tail,
		"frames", frames, "assumptions", sorted(w.assumptions), "unit", "bytes", "interrupts", interrupts)
}

// preemption bounds the stack of the interrupt handlers that can run on top of root.
func (c *checker) preemption(root string, s *summary, frames *[]object, known bool) (bound, bool) {
	own := -1
	for _, h := range c.interruptHandlers {
		if h.symbol == root {
			own = h.priority
		}
	}
	type candidate struct {
		interruptHandler
		bytes int64
	}
	var candidates []candidate
	for _, h := range c.interruptHandlers {
		if h.symbol == root || own >= 0 && (c.interruptNesting == "none" || h.priority <= own) {
			continue
		}
		contract := c.contracts[h.symbol]
		if c.functions[h.symbol] == nil && (contract == nil || contract.maxStackBytes < 0) {
			s.unproven("MISSING_STACK_EVIDENCE", "interrupt handler "+h.symbol+
				" has no analyzed body or declared maxStackBytes", c.start(root), []string{root, h.symbol})
			known = false
			continue
		}
		usage, w := c.stackUsage(h.symbol)
		s.findings = append(s.findings, w.findings...)
		s.assumptions.addAll(w.assumptions)
		for _, f := range w.frames {
			*frames = addObject(*frames, f)
		}
		if usage.known {
			candidates = append(candidates, candidate{h, sum(usage.amount, c.interruptEntryBytes)})
		} else {
			known = false
		}
	}
	var worst bound
	if !known {
		return worst, false
	}
	if c.interruptNesting == "none" {
		for _, h := range candidates {
			if h.bytes > worst.amount {
				worst = bound{amount: h.bytes, tail: []string{h.symbol}}
			}
		}
		return worst, true
	}
	// A handler is preempted only by those of a higher priority.
	slices.SortStableFunc(candidates, func(a, b candidate) int { return a.priority - b.priority })
	best := make([]bound, len(candidates))
	for i, h := range candidates {
		best[i] = bound{amount: h.bytes, tail: []string{h.symbol}}
		for j := range i {
			if below := sum(best[j].amount, h.bytes); candidates[j].priority < h.priority &&
				below > best[i].amount {
				best[i] = bound{amount: below, tail: extend(best[j].tail, h.symbol)}
			}
		}
		if best[i].amount > worst.amount {
			worst = best[i]
		}
	}
	return worst, true
}

// toolDigest identifies the program that made a report. It stays the same while the program runs.
var toolDigest = sync.OnceValue(func() string {
	name, err := os.Executable()
	if err != nil {
		fail("the program cannot find itself: ", err)
	}
	return digest(readFile(name))
})
