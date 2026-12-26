package safety

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/ir"
)

const (
	maxBoundSteps = 10000
	maxBoundChain = 128
)

// bound is an upper bound on what a function needs, itself and through everything it calls.
type bound struct {
	amount int64
	known  bool
	tail   []string // the calls that need the most
	site   site     // where the last of them is
}

// boundWalk is what the walks for call depth and stack use have in common.
type boundWalk struct {
	*checker
	memo        map[string]bound
	active      set
	assumptions set
	findings    []object
	steps       int
}

func (c *checker) newBoundWalk() boundWalk {
	return boundWalk{checker: c, memo: make(map[string]bound), active: make(set), assumptions: make(set)}
}

func (w *boundWalk) issue(code, message string, at site, chain []string) {
	w.findings = append(w.findings, finding(code, "unverified", message, at, chain))
}

func (w *boundWalk) unmodeled(fn *ir.EffectFunction) bool {
	return len(fn.Unsupported) > 0 || len(w.unitIssues[fn.Symbol]) > 0
}

type depthWalk struct{ boundWalk }

// callDepth bounds the number of source functions active at once below root, root included.
func (c *checker) callDepth(root string) (bound, *boundWalk) {
	w := &depthWalk{c.newBoundWalk()}
	return w.walk(root, c.start(root), []string{root}), &w.boundWalk
}

func (w *depthWalk) walk(symbol string, at site, chain []string) (result bound) {
	result = bound{1, true, []string{symbol}, at}
	w.steps++
	if w.steps > maxBoundSteps || len(chain) > maxBoundChain {
		if w.steps == maxBoundSteps+1 || len(chain) > maxBoundChain {
			w.issue("CALL_DEPTH_ANALYSIS_LIMIT", "call-depth analysis budget exceeded", at, chain)
		}
		result.known = false
		return result
	}
	if w.active[symbol] {
		w.issue("RECURSIVE_CALL_DEPTH", "finite depth of a recursive call graph is not established",
			at, chain)
		result.known = false
		return result
	}
	if known, ok := w.memo[symbol]; ok {
		if len(known.tail) == 1 {
			known.site = at
		}
		return known
	}
	w.active.add(symbol)
	defer delete(w.active, symbol)
	fn, contract := w.functions[symbol], w.contracts[symbol]
	switch {
	case fn != nil:
		if w.unmodeled(fn) {
			w.issue("UNSUPPORTED_CALL_DEPTH", "implicit/unmodeled calls prevent a depth bound", at, chain)
			result.known = false
		}
		for i := range fn.Calls {
			call := &fn.Calls[i]
			at, next := site{call.File, call.Line}, extend(chain, calleeName(call))
			if call.Indirect || call.Symbol == "" {
				w.issue("UNRESOLVED_CALL_DEPTH", "unresolved callee has no established depth bound", at, next)
				result.known = false
				continue
			}
			child := w.walk(call.Symbol, at, next)
			result.known = result.known && child.known
			if child.amount+1 > result.amount {
				result.amount = child.amount + 1
				result.tail = extend([]string{symbol}, child.tail...)
				result.site = child.site
			}
		}
	case contract != nil && contract.maxCallDepth > 0:
		w.assumptions.add(contract.assumption)
		result.amount = int64(contract.maxCallDepth)
	default:
		w.issue("MISSING_CALL_DEPTH_CONTRACT",
			"external callee requires an explicit maximum call depth", at, chain)
		result.known = false
	}
	if result.known {
		w.memo[symbol] = result
	}
	return result
}

type stackWalk struct {
	boundWalk
	frames []object
}

// stackUsage bounds the stack that root needs, in bytes.
func (c *checker) stackUsage(root string) (bound, *stackWalk) {
	if c.functions[root] == nil {
		fail("key not found: ", root)
	}
	w := &stackWalk{boundWalk: c.newBoundWalk()}
	return w.walk(root, c.start(root), []string{root}), w
}

// sum adds two sizes. A sum too large for the type stays larger than any limit.
func sum(a, b int64) int64 {
	if a > maxInt64-b {
		return maxInt64
	}
	return a + b
}

func (w *stackWalk) walk(symbol string, at site, chain []string) (result bound) {
	result = bound{known: true, tail: []string{symbol}}
	w.steps++
	if w.steps > maxBoundSteps || len(chain) > maxBoundChain {
		w.issue("STACK_ANALYSIS_LIMIT", "stack-usage analysis budget exceeded", at, chain)
		result.known = false
		return result
	}
	if w.active[symbol] {
		w.issue("RECURSIVE_STACK_USAGE", "a recursive call graph has no established stack bound", at, chain)
		result.known = false
		return result
	}
	if known, ok := w.memo[symbol]; ok {
		return known
	}
	w.active.add(symbol)
	defer delete(w.active, symbol)
	fn, contract := w.functions[symbol], w.contracts[symbol]
	switch {
	case fn != nil:
		if w.unmodeled(fn) {
			w.issue("UNSUPPORTED_STACK_USAGE", "implicit or unmodeled calls prevent a stack bound", at, chain)
			result.known = false
		}
		if !w.frame(fn, chain, &result) {
			result.known = false
		}
		var deepest int64
		for i := range fn.Calls {
			call := &fn.Calls[i]
			at, next := site{call.File, call.Line}, extend(chain, calleeName(call))
			if call.Indirect || call.Symbol == "" {
				w.issue("UNRESOLVED_STACK_USAGE", "unresolved callee has no established stack bound", at, next)
				result.known = false
				continue
			}
			child := w.walk(call.Symbol, at, next)
			result.known = result.known && child.known
			if child.amount > deepest {
				deepest = child.amount
				result.tail = extend([]string{symbol}, child.tail...)
			}
		}
		result.amount = sum(result.amount, deepest)
	case contract != nil && contract.maxStackBytes >= 0:
		w.assumptions.add(contract.assumption)
		result.amount = contract.maxStackBytes
	default:
		w.issue("MISSING_STACK_CONTRACT", "external callee requires a declared maxStackBytes", at, chain)
		result.known = false
	}
	if result.known {
		w.memo[symbol] = result
	}
	return result
}

// frame adds what the compiler reports for fn itself, and says whether that is a bound.
func (w *stackWalk) frame(fn *ir.EffectFunction, chain []string, result *bound) bool {
	at := site{fn.File, fn.First}
	if report, ok := w.staleStackSources[fn.File]; ok {
		w.issue("STALE_STACK_EVIDENCE", "the stack-usage report "+report+
			" was produced from a different version of "+fn.File, at, chain)
		return false
	}
	f, ok := w.stackFrames[stackKey{fn.File, fn.NameLine, fn.Name}]
	if !ok {
		w.issue("MISSING_STACK_EVIDENCE", "no stack-usage report entry for "+fn.Name+" at "+fn.File+":"+
			decimal(int64(fn.NameLine)), at, chain)
		return false
	}
	w.assumptions.add(f.assumption)
	w.frames = addObject(w.frames, obj("symbol", fn.Symbol, "frameBytes", f.bytes,
		"perCallBytes", f.perCallBytes, "bounded", f.bounded, "report", f.report))
	if !f.bounded {
		w.issue("DYNAMIC_STACK_FRAME", "the compiler reports a dynamic, unbounded frame for "+fn.Name,
			at, chain)
	}
	result.amount = sum(f.bytes, f.perCallBytes)
	return f.bounded
}

func addObject(list []object, o object) []object {
	key := o.key()
	if slices.ContainsFunc(list, func(other object) bool { return other.key() == key }) {
		return list
	}
	return append(list, o)
}
