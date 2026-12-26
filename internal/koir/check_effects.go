package koir

import (
	"encoding/hex"

	"github.com/puffball1567/koichiro/internal/ir"
)

func checkEffects(e *ir.Effects, p *path) error {
	if len(e.Inputs) == 0 {
		return p.errorf("'inputs' must name at least one file the facts were taken from")
	}
	for i, input := range e.Inputs {
		if sum, err := hex.DecodeString(input.Sha1); err != nil || len(sum) != 20 {
			return p.member("inputs").entry(i).errorf("'sha1' must be 40 hexadecimal digits")
		}
	}
	if e.Target != nil && e.Target.PointerWidth <= 0 {
		return p.member("target").errorf("'pointerWidth' must be positive")
	}
	for i, s := range e.CellStores {
		if err := notNegative(p.member("cellStores").entry(i), "line", int64(s.Line)); err != nil {
			return err
		}
	}
	for i := range e.Functions {
		if err := checkEffectFunction(&e.Functions[i], p.member("functions").entry(i)); err != nil {
			return err
		}
	}
	return nil
}

func notNegative(p *path, name string, x int64) error {
	if x < 0 {
		return p.errorf("'%s' must not be negative", name)
	}
	return nil
}

func checkEffectFunction(f *ir.EffectFunction, p *path) error {
	if err := notNegative(p, "first", int64(f.First)); err != nil {
		return err
	}
	if err := notNegative(p, "nameLine", int64(f.NameLine)); err != nil {
		return err
	}
	if f.Last < f.First {
		return p.errorf("'last' is before 'first'")
	}
	for i, u := range f.Unsupported {
		if err := notNegative(p.member("unsupported").entry(i), "line", int64(u.Line)); err != nil {
			return err
		}
	}
	for i := range f.Calls {
		if err := checkEffectCall(&f.Calls[i], p.member("calls").entry(i)); err != nil {
			return err
		}
	}
	if f.Order == nil {
		return nil
	}
	for i, param := range f.Order.Parameters {
		at := p.member("order").member("parameters").entry(i)
		if err := notNegative(at, "alignment", param.Alignment); err != nil {
			return err
		}
		if err := notNegative(at, "bytes", param.Bytes); err != nil {
			return err
		}
	}
	return checkStep(&f.Order.Body, p.member("order").member("body"), false)
}

func checkEffectCall(call *ir.EffectCall, p *path) error {
	if err := notNegative(p, "line", int64(call.Line)); err != nil {
		return err
	}
	if call.Symbol == "" && !call.Indirect {
		return p.errorf("a call names its callee with 'symbol', or is marked 'indirect'")
	}
	for i, a := range call.FunctionArguments {
		if err := notNegative(p.member("functionArguments").entry(i), "position", int64(a.Position)); err != nil {
			return err
		}
	}
	for i, a := range call.ConstantArguments {
		at := p.member("constantArguments").entry(i)
		if err := notNegative(at, "position", int64(a.Position)); err != nil {
			return err
		}
		given := 0
		for _, is := range []bool{a.String != nil, a.Integer != nil, a.Variable != ""} {
			if is {
				given++
			}
		}
		if given != 1 {
			return at.errorf("one of 'string', 'integer' and 'variable' says what it is")
		}
	}
	return nil
}

func checkSteps(steps []ir.Step, p *path, inLoop bool) error {
	for i := range steps {
		if err := checkStep(&steps[i], p.entry(i), inLoop); err != nil {
			return err
		}
	}
	return nil
}

func checkStep(s *ir.Step, p *path, inLoop bool) error {
	switch do := s.Do.(type) {
	case ir.StepSequence:
		return checkSteps(do.Children, p.member("children"), inLoop)
	case ir.StepScope:
		return checkSteps(do.Children, p.member("children"), inLoop)
	case ir.StepDeclare:
		if err := notNegative(p, "storageAlignment", do.StorageAlignment); err != nil {
			return err
		}
		return notNegative(p, "storageBytes", do.StorageBytes)
	case ir.StepCall:
		if len(do.Arguments) != len(do.ArgumentValues) {
			return p.errorf("'arguments' and 'argumentValues' must have the same length")
		}
	case ir.StepMemory:
		if err := notNegative(p, "accessBytes", do.AccessBytes); err != nil {
			return err
		}
		return notNegative(p, "accessAlignment", do.AccessAlignment)
	case ir.StepMMIO:
		return notNegative(p, "width", do.Width)
	case ir.StepIf:
		if err := checkStep(&do.Then, p.member("then"), inLoop); err != nil {
			return err
		}
		return checkStep(&do.Else, p.member("else"), inLoop)
	case ir.StepWhile:
		if err := checkSteps(do.ConditionReads, p.member("conditionReads"), false); err != nil {
			return err
		}
		if do.Increment != nil {
			if err := checkStep(do.Increment, p.member("increment"), false); err != nil {
				return err
			}
		}
		return checkStep(&do.Body, p.member("body"), true)
	case ir.StepDoWhile:
		if err := checkSteps(do.ConditionReads, p.member("conditionReads"), false); err != nil {
			return err
		}
		return checkStep(&do.Body, p.member("body"), true)
	case ir.StepBreak, ir.StepContinue:
		if !inLoop {
			return p.errorf("no loop encloses it")
		}
	}
	return nil
}
