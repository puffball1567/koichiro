//go:build asmwire

package cfront

import (
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/abi"
	"github.com/puffball1567/koichiro/internal/asm/arm64"
	armreg "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	armtable "github.com/puffball1567/koichiro/internal/asm/arm64/table"
	"github.com/puffball1567/koichiro/internal/asm/flow"
	"github.com/puffball1567/koichiro/internal/asm/template"
	"github.com/puffball1567/koichiro/internal/asm/x86"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
	x86table "github.com/puffball1567/koichiro/internal/asm/x86/table"
)

func init() {
	readAssembly = assembly{x86.New(x86table.New()), arm64.New(armtable.New())}
}

type assembly struct{ x86, arm64 asm.Reader }

func (a assembly) reader(t asm.Target) asm.Reader {
	if t.Arch == asm.ARM64 {
		return a.arm64
	}
	return a.x86
}

func (a assembly) convention(t asm.Target) (asm.Convention, bool) { return abi.Of(t) }

func (a assembly) constraint(t asm.Target, text string, output bool) (asmConstraint, error) {
	c, err := template.ParseConstraint(t, text, output, a.reader(t).Lookup)
	r := asmConstraint{alternatives: c.Alternatives, inOut: c.InOut, commutative: c.Commutative, flag: c.Flag != ""}
	for _, x := range c.Choices {
		r.choices = append(r.choices, asmChoice{alternative: x.Alternative, class: x.Class, file: x.File, reg: x.Reg,
			address: x.Address, early: x.Early, match: x.Match, matchName: x.MatchName})
	}
	return r, err
}

func (a assembly) clobbers(t asm.Target, names []string) (asmClobbers, error) {
	c, err := template.ParseClobbers(t, names, a.reader(t).Lookup)
	return asmClobbers{regs: c.Regs, flags: c.Flags, memory: c.Memory}, err
}

func operandsOf(places []asmPlace) (all []template.Operand) {
	for _, p := range places {
		b := p.binding
		b.Same = 0
		all = append(all, template.Operand{Name: p.name, Binding: b, Float: p.float, Address: p.address,
			InOut: p.inOut, Early: p.early, Match: p.match, Flag: p.flag})
	}
	return all
}

func (a assembly) source(text string, t asm.Target, d asm.Dialect, outputs, inputs []asmPlace, labels []string, line int) (asm.Source, error) {
	var to []template.Operand
	for _, name := range labels {
		to = append(to, template.Operand{Name: name, Binding: asm.Binding{Class: asm.JumpLabel}})
	}
	return template.ExpandOperands(text, t, d, operandsOf(outputs), operandsOf(inputs), to, line)
}

func (a assembly) basic(text string, t asm.Target, d asm.Dialect, line int) (asm.Source, error) {
	return template.Basic(text, t, d, line)
}

func (a assembly) program(s asm.Source) (*asm.Program, error) { return a.reader(s.Target).Read(s) }

func (a assembly) summary(p *asm.Program, entry asm.Entry) asm.Summary {
	s := flow.Analyze(p, entry)
	s.Events = flow.InOrder(s.Events)
	return s
}

func (a assembly) mayShare(outputs, inputs []asmPlace) (all []asmShared) {
	for _, s := range template.MayShare(operandsOf(outputs), operandsOf(inputs)) {
		all = append(all, asmShared{output: s.Output, with: s.With, always: s.Always})
	}
	return all
}

func (a assembly) systemCallLoses(t asm.Target) ([]asm.RegUse, bool) { return abi.SystemCallLoses(t) }

// lost counts the registers that every processor of the architecture has.
func (a assembly) lost(t asm.Target) []asm.RegUse {
	var all []asm.RegUse
	add := func(first asm.Reg, n, bits int) {
		for i := range n {
			all = append(all, asm.RegUse{Reg: first + asm.Reg(i), Bits: bits})
		}
	}
	if t.Arch == asm.ARM64 {
		add(armreg.X0, 31, 64)
		add(armreg.Z0, 32, 128)
	} else {
		add(x86reg.RAX, 16, 64)
		add(x86reg.ZMM0, 16, 128)
	}
	c, _ := abi.Of(t)
	return flow.Lost(c, all)
}

func (a assembly) lookup(t asm.Target, name string) (asm.RegUse, bool) {
	return a.reader(t).Lookup(name)
}

// name is how the register is written in the clobbers.
func (a assembly) name(t asm.Target, r asm.Reg) string {
	name := a.reader(t).RegName(r)
	if n, ok := strings.CutPrefix(name, "zmm"); ok {
		return "xmm" + n
	}
	if n, ok := strings.CutPrefix(name, "z"); ok && t.Arch == asm.ARM64 {
		return "v" + n
	}
	return name
}
