package safety

import (
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

type site struct {
	file string
	line int
}

// witness is where something was found and the calls that lead there.
type witness struct {
	site
	chain []string
}

func finding(code, status, message string, at site, chain []string) object {
	return obj("code", code, "status", status, "message", message,
		"file", at.file, "line", at.line, "callChain", chain)
}

// summary is what a function does, itself and through everything it calls.
type summary struct {
	effects               set
	assumptions           set
	findings              []object
	witnesses             map[string]witness // by effect
	boundaries            map[string]witness // by function
	unverified, violation bool
}

func (s *summary) unproven(code, message string, at site, chain []string) {
	s.unverified = true
	s.findings = append(s.findings, finding(code, "unverified", message, at, chain))
}

func (s *summary) violated(code, message string, at site, chain []string) {
	s.violation = true
	s.findings = append(s.findings, finding(code, "violation", message, at, chain))
}

func (s *summary) effect(name string, at site, chain []string) {
	s.effects.add(name)
	s.witnesses[name] = witness{at, chain}
}

// contract adds what is stated about a function that is not in view.
func (s *summary) contract(c *contract, at site, chain []string) {
	s.assumptions.add(c.assumption)
	for _, effect := range c.effects {
		s.effect(effect, at, chain)
	}
}

// held is what a function pointer may hold: functions, and symbols whose value is not known.
type held struct{ targets, origins set }

func (h held) key() string {
	var parts []string
	for t := range h.targets {
		parts = append(parts, "t"+t)
	}
	for o := range h.origins {
		parts = append(parts, "o"+o)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

type summarizer struct {
	*checker
	summary
	wanted       []string
	wantsCalls   bool
	context      string
	checkContext bool
	visited      set
	active       set
}

func (c *checker) start(symbol string) site {
	return site{c.functions[symbol].File, c.functions[symbol].First}
}

// summarize follows the calls of root. The effects in wanted are those that have to be settled.
func (c *checker) summarize(root string, wanted []string, context string, checkContext bool) *summary {
	s := &summarizer{
		checker: c,
		summary: summary{effects: make(set), assumptions: make(set),
			witnesses: make(map[string]witness), boundaries: make(map[string]witness)},
		wanted: wanted,
		wantsCalls: len(wanted) == 0 || slices.ContainsFunc(wanted, func(e string) bool {
			return slices.Contains(callEffects, e)
		}),
		context: context, checkContext: checkContext, visited: make(set), active: make(set),
	}
	s.walk(root, c.start(root), []string{root}, nil, nil)
	if checkContext {
		s.inContext(context)
	}
	return &s.summary
}

func (s *summary) inContext(context string) {
	if context != "" {
		for i := range s.findings {
			s.findings[i] = s.findings[i].with("executionContext", context)
		}
	}
}

func takesFunction(fn *ir.EffectFunction, symbol string) bool {
	return slices.Contains(fn.Params, ir.EffectParam{Symbol: symbol, Function: true})
}

func (s *summarizer) walk(symbol string, at site, chain []string, bound map[string]held,
	constants []ir.ConstantArgument) {
	if s.active[symbol] {
		s.effect("recurse", at, chain)
		return
	}
	fn := s.functions[symbol]
	seen := symbol
	if fn != nil {
		for _, p := range fn.Params {
			if h, ok := bound[p.Symbol]; ok && p.Function {
				seen += "\x1f" + p.Symbol + "=" + h.key()
			}
		}
	} else {
		for _, c := range constants {
			seen += constantKey(c)
		}
	}
	if s.visited[seen] {
		return
	}
	s.visited.add(seen)
	s.active.add(symbol)
	defer delete(s.active, symbol)
	if s.checker.boundaries[symbol] != nil {
		s.summary.boundaries[symbol] = witness{at, chain}
	}
	contract := s.contracts[symbol]
	if s.checkContext {
		s.permitted(symbol, contract, at, chain)
	}
	if fn != nil {
		s.body(fn, chain, bound)
		return
	}
	model := modelOf(symbol, constants)
	s.external(symbol, model, contract, at, chain)
	switch {
	case heapPrimitives[symbol]:
		s.effect("heap_allocate", at, chain)
		if contract != nil {
			s.contract(contract, at, chain)
		} else if s.wantsCalls {
			s.unproven("INCOMPLETE_EFFECT_CONTRACT", "allocation is known, but blocking/wait effects "+
				"need an external contract for "+symbol, at, chain)
		}
	case contract != nil:
		s.contract(contract, at, chain)
	case !model.known || s.wantsCalls:
		s.unproven("MISSING_EFFECT_CONTRACT", "no analyzed body or external effect contract for "+symbol,
			at, chain)
	}
}

// permitted checks that symbol may be called in the execution context.
func (s *summarizer) permitted(symbol string, contract *contract, at site, chain []string) {
	switch {
	case contract != nil && contract.contextsDeclared:
		if s.context == "" {
			s.unproven("MISSING_EXECUTION_CONTEXT",
				"API requires an explicit execution context: "+symbol, at, chain)
		} else if !slices.Contains(contract.contexts, s.context) {
			s.violated("FORBIDDEN_CONTEXT_CALL",
				"API is not permitted in execution context '"+s.context+"'", at, chain)
		}
	case s.context != "" && s.functions[symbol] == nil:
		s.unproven("MISSING_CONTEXT_CONTRACT",
			"external API has no execution-context contract: "+symbol, at, chain)
	}
}

// external adds what is known about a function of the C library.
func (s *summarizer) external(symbol string, model modelled, contract *contract, at site,
	chain []string) {
	for _, effect := range model.does {
		s.effect(effect, at, chain)
	}
	if contract != nil && contract.vocabulary >= 2 {
		return
	}
	for _, effect := range externalEffects {
		if !slices.Contains(s.wanted, effect) || slices.Contains(model.does, effect) {
			continue
		}
		if slices.Contains(model.may, effect) {
			s.unproven("UNSETTLED_EFFECT", "the call of "+symbol+" may have the effect '"+effect+"': "+
				model.open, at, chain)
		} else if !model.known && contract != nil {
			s.unproven("UNSTATED_EFFECT", "the contract for "+symbol+
				" does not say whether it has the effect '"+effect+
				"': its document was written without \"effectVocabulary\": 2", at, chain)
		}
	}
}

func (s *summarizer) body(fn *ir.EffectFunction, chain []string, bound map[string]held) {
	for _, issue := range s.unitIssues[fn.Symbol] {
		s.unproven("UNSUPPORTED_EFFECT_MODEL", issue, site{fn.File, fn.First}, chain)
	}
	for _, issue := range fn.Unsupported {
		s.unproven("UNSUPPORTED_EFFECT_MODEL", issue.Reason, site{fn.File, issue.Line}, chain)
	}
	for i := range fn.Calls {
		call := &fn.Calls[i]
		at := site{call.File, call.Line}
		next := extend(chain, calleeName(call))
		pointer := s.contracts[call.Pointer]
		switch passed := takesFunction(fn, call.Pointer); {
		case call.Indirect && call.Pointer != "" && pointer != nil && !passed:
			s.contract(pointer, at, next)
		case call.Indirect && passed:
			s.throughParameter(fn, call, chain, bound)
		case call.Indirect || call.Symbol == "":
			message := "cannot establish effects of an indirect/unresolved call"
			if call.Pointer != "" {
				message = "cannot establish effects of a call through the function pointer " +
					call.Pointer + "; an effect contract for that symbol covers every function it may hold"
			}
			s.unproven("UNRESOLVED_EFFECT_CALL", message, at, next)
		default:
			s.walk(call.Symbol, at, next, s.passed(call, bound), call.ConstantArguments)
		}
	}
}

func calleeName(call *ir.EffectCall) string {
	if call.Indirect {
		return "<indirect>"
	}
	return call.Symbol
}

// passed returns what the function-pointer parameters of the callee hold.
func (s *summarizer) passed(call *ir.EffectCall, bound map[string]held) map[string]held {
	callee := s.functions[call.Symbol]
	if callee == nil {
		return nil
	}
	result := make(map[string]held)
	for _, a := range call.FunctionArguments {
		if a.Position >= len(callee.Params) || !callee.Params[a.Position].Function {
			continue
		}
		p := callee.Params[a.Position].Symbol
		h := held{make(set), make(set)}
		switch a.Kind {
		case ir.NamedFunction:
			h.targets.add(a.Symbol)
		case ir.NullFunction:
		case ir.FunctionParameter:
			if known, ok := bound[a.Symbol]; ok {
				h = known
			} else {
				h.origins.add(a.Symbol)
			}
		default:
			h.origins.add(p)
		}
		result[p] = h
	}
	return result
}

// throughParameter follows a call of what a parameter of fn holds.
func (s *summarizer) throughParameter(fn *ir.EffectFunction, call *ir.EffectCall, chain []string,
	bound map[string]held) {
	known := held{make(set), make(set)}
	include := func(symbol string) {
		if h, ok := bound[symbol]; ok {
			known.targets.addAll(h.targets)
			known.origins.addAll(h.origins)
		} else {
			known.origins.add(symbol)
		}
	}
	include(call.Pointer)
	for _, store := range fn.PointerStores {
		if store.Target != call.Pointer {
			continue
		}
		switch store.Kind {
		case ir.NamedFunction:
			known.targets.add(store.Symbol)
		case ir.NullFunction:
		case ir.FunctionParameter:
			include(store.Symbol)
		default:
			known.origins.add(call.Pointer)
		}
	}
	at := site{call.File, call.Line}
	for _, target := range sorted(known.targets) {
		s.walk(target, at, extend(chain, target), nil, nil)
	}
	next := extend(chain, calleeName(call))
	for _, origin := range sorted(known.origins) {
		if c := s.contracts[origin]; c != nil {
			s.contract(c, at, next)
			continue
		}
		s.unproven("UNRESOLVED_EFFECT_CALL", "cannot establish effects of a call through the function "+
			"pointer "+call.Pointer+": what is passed for "+origin+" is not known here; an effect "+
			"contract for that symbol covers every function it may hold", at, next)
	}
}
