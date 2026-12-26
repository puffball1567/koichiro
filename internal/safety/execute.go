package safety

import (
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// execute follows one step on each of the paths and returns those that go on. A path on which
// something is reported ends there.
func (o *orderCheck) execute(s *ir.Step, inputs []*path, f *frame) []*path {
	if len(inputs) == 0 {
		return nil
	}
	const exceeded = "protocol path budget exceeded"
	o.steps += len(inputs)
	if o.steps > maxProtocolSteps || len(inputs) > maxProtocolPaths {
		o.unproven("PROTOCOL_ANALYSIS_LIMIT", exceeded, f.start())
		return nil
	}
	var result []*path
	for _, p := range inputs {
		if p.flow != "" {
			result = append(result, p)
		} else {
			result = append(result, o.step(s, p.clone(), f)...)
		}
	}
	if len(result) > maxProtocolPaths {
		o.unproven("PROTOCOL_ANALYSIS_LIMIT", exceeded, f.at(s.Line))
		return nil
	}
	return result
}

func (o *orderCheck) sequence(steps []ir.Step, paths []*path, f *frame) []*path {
	for i := range steps {
		paths = o.execute(&steps[i], paths, f)
	}
	return paths
}

// step follows one step on a path of its own.
func (o *orderCheck) step(s *ir.Step, p *path, f *frame) []*path {
	at := f.at(s.Line)
	goesOn := true
	switch do := s.Do.(type) {
	case ir.StepSequence:
		return o.sequence(do.Children, []*path{p}, f)
	case ir.StepScope:
		return o.scoped(do, p, f, at)
	case ir.StepDeclare:
		if do.Pointer {
			p.point(do.Symbol, do.Value)
		} else {
			p.declare(do.Symbol, f.name+"|"+do.Symbol, do.StoragePermission, do.StorageAlignment,
				do.StorageBytes)
		}
	case ir.StepPointerValue:
		if o.checkMemory && p.dead[p.resolve(do.Value)] {
			o.violated("EXPIRED_BORROW_ORIGIN", "pointer value reads an expired storage origin", at)
			goesOn = false
		}
	case ir.StepPointerComparison:
		goesOn = o.comparison(do, p, at)
	case ir.StepPointerDifference:
		goesOn = o.difference(do, p, at)
	case ir.StepPointerFormation:
		goesOn = o.formation(do.Value, p, at)
	case ir.StepMMIO:
		goesOn = o.mmio(do, p, at)
	case ir.StepScalarResult:
		p.lastResult = p.valueOf(do.Value)
	case ir.StepPointerResult:
		p.last = p.pointedBy(do.Value)
	case ir.StepPointerStore:
		if _, goesOn = p.env[do.Symbol]; goesOn {
			p.point(do.Symbol, do.Value)
		} else {
			o.unproven("UNKNOWN_POINTER_BINDING",
				"pointer assignment requires a tracked local or value parameter", at)
		}
	case ir.StepScalarStore:
		origin, value := p.env["&"+do.Symbol], p.valueOf(do.Value)
		goesOn = o.access(p, origin, "write", at, false, do.Initialization) &&
			o.touch(p, origin, "write", span{}, false, at)
		if goesOn {
			delete(p.values, origin)
			if value != "unknown" {
				p.values[origin] = value
			}
			o.wrote(p)
		}
	case ir.StepMemory:
		goesOn = o.memory(do, p, at)
	case ir.StepIf:
		var result []*path
		condition := p.condition(do.Condition, do.ConditionValue)
		if condition != ir.AlwaysFalse {
			result = o.execute(&do.Then, []*path{p}, f)
		}
		if condition != ir.AlwaysTrue {
			result = append(result, o.execute(&do.Else, []*path{p}, f)...)
		}
		return result
	case ir.StepWhile:
		return o.while(&do, p, f)
	case ir.StepDoWhile:
		return o.doWhile(&do, p, f)
	case ir.StepReturn:
		p.flow, p.returnValue = "return", p.valueOf(do.Value)
		if do.PointerReturn != nil {
			p.returned, p.returnedLine = p.pointedBy(do.PointerReturn), s.Line
		}
	case ir.StepBreak:
		p.flow = "break"
	case ir.StepContinue:
		p.flow = "continue"
	case ir.StepCall:
		return o.call(&do, p, f, s.Line)
	case ir.StepUnknown:
		reason := do.Reason
		if reason == "" {
			reason = "unmodeled protocol construct"
		}
		o.unproven("UNSUPPORTED_PROTOCOL_MODEL", reason, at)
		goesOn = false
	}
	if !goesOn {
		return nil
	}
	return []*path{p}
}

// point gives a pointer variable a value.
func (p *path) point(symbol string, value ir.Pointer) {
	to := p.pointedBy(value)
	p.setNull(symbol, to.kind == "null")
	p.extents[symbol], p.env[symbol] = to.extent, to.origin
}

// scoped follows a block and ends the lifetime of its variables.
func (o *orderCheck) scoped(s ir.StepScope, outer *path, f *frame, at place) []*path {
	paths := o.sequence(s.Children, []*path{outer}, f)
	for _, p := range paths {
		var origins, locals []string
		for name, origin := range p.env {
			if _, ok := outer.env[name]; !ok {
				locals = append(locals, name)
				if strings.HasPrefix(name, "&") {
					origins = append(origins, origin)
				}
			}
		}
		slices.Sort(origins)
		for _, origin := range origins {
			o.finish(p, origin, at)
		}
		p.dropLoans(origins)
		for _, name := range locals {
			delete(p.env, name)
			delete(p.null, name)
			delete(p.extents, name)
		}
	}
	return paths
}

// worklist holds the paths at the head of a loop. It gives out each only once.
type worklist struct {
	pending []*path
	seen    set
}

func (w *worklist) next() *path {
	for len(w.pending) > 0 {
		p := w.pending[len(w.pending)-1]
		w.pending = w.pending[:len(w.pending)-1]
		if key := p.signature(); !w.seen[key] {
			w.seen.add(key)
			return p
		}
	}
	return nil
}

func (o *orderCheck) while(s *ir.StepWhile, p *path, f *frame) []*path {
	var result []*path
	w := worklist{[]*path{p}, make(set)}
	for head := w.next(); head != nil; head = w.next() {
		for _, tested := range o.sequence(s.ConditionReads, []*path{head}, f) {
			condition := tested.condition(s.Condition, s.ConditionValue)
			if condition != ir.AlwaysTrue {
				result = append(result, tested)
			}
			if condition == ir.AlwaysFalse {
				continue
			}
			for _, end := range o.execute(&s.Body, []*path{tested}, f) {
				flow := end.flow
				if flow == "return" {
					result = append(result, end)
					continue
				}
				end.flow = ""
				if flow == "break" {
					result = append(result, end)
				} else if s.Increment != nil {
					w.pending = append(w.pending, o.execute(s.Increment, []*path{end}, f)...)
				} else {
					w.pending = append(w.pending, end)
				}
			}
		}
	}
	return result
}

func (o *orderCheck) doWhile(s *ir.StepDoWhile, p *path, f *frame) []*path {
	var result []*path
	w := worklist{[]*path{p}, make(set)}
	for head := w.next(); head != nil; head = w.next() {
		for _, end := range o.execute(&s.Body, []*path{head}, f) {
			flow := end.flow
			if flow == "return" {
				result = append(result, end)
				continue
			}
			end.flow = ""
			if flow == "break" {
				result = append(result, end)
				continue
			}
			for _, tested := range o.sequence(s.ConditionReads, []*path{end}, f) {
				condition := tested.condition(s.Condition, s.ConditionValue)
				if condition != ir.AlwaysTrue {
					result = append(result, tested)
				}
				if condition != ir.AlwaysFalse {
					w.pending = append(w.pending, tested)
				}
			}
		}
	}
	return result
}
