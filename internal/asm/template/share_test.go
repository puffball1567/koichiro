package template

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func TestMayShare(t *testing.T) {
	general, vector := inRegister(64, asm.General), inRegister(64, asm.Vector)
	early := func(o Operand) Operand { o.Early = true; return o }
	inOut := func(o Operand) Operand { o.InOut = true; return o }
	in := func(r asm.Reg) Operand { o := general; o.Binding.Reg = r; return o }
	match := func(o Operand, n int) Operand { o.Match = n; return o }
	mmx, x87, any := inRegister(64, asm.MMX), inRegister(64, asm.X87), inRegister(64, asm.AnyFile)
	flag := Operand{Flag: true}
	for i, c := range []struct {
		outputs, inputs []Operand
		want            []Shared
	}{
		{[]Operand{general}, []Operand{general, vector, seven, inMemory}, []Shared{{With: 1}, {With: 4, Address: true}}},
		{[]Operand{early(general)}, []Operand{general, inMemory}, nil},
		{[]Operand{early(general)}, []Operand{match(general, 1), general}, []Shared{{With: 1, Always: true}}},
		{[]Operand{general}, []Operand{match(general, 1), general}, []Shared{{With: 1, Always: true}, {With: 2}}},
		{[]Operand{general, early(general)}, []Operand{match(general, 2)}, []Shared{{With: 2}, {Output: 1, With: 2, Always: true}}},
		{[]Operand{inOut(general)}, []Operand{general}, []Shared{{With: 1}}},
		{[]Operand{general, inOut(general), general}, nil, []Shared{{With: 1}, {Output: 2, With: 1}}},
		{[]Operand{general, inMemory, inOut(inMemory)}, nil, []Shared{{With: 1, Address: true}, {With: 2, Address: true}}},
		{[]Operand{vector}, []Operand{general, vector, inMemory}, []Shared{{With: 2}}},
		{[]Operand{in(x86.RAX)}, []Operand{in(x86.RAX), in(x86.RDX), general, inMemory}, []Shared{{With: 1, Always: true}, {With: 3}, {With: 4, Address: true}}},
		{[]Operand{early(in(x86.RAX))}, []Operand{in(x86.RAX), general}, []Shared{{With: 1, Always: true}}},
		{[]Operand{inMemory, flag}, []Operand{general}, nil},
		{[]Operand{mmx}, []Operand{x87, any, general}, []Shared{{With: 1}, {With: 2}}},
	} {
		if got := MayShare(c.outputs, c.inputs); !slices.Equal(got, c.want) {
			t.Errorf("case %d: %+v, want %+v", i, got, c.want)
		}
	}
}

// TestSharing looks for registers that the compilers give to two operands: MayShare has to list each.
func TestSharing(t *testing.T) {
	one := func(output string, inputs ...operand) statement {
		return statement{outputs: in(operand{"", output, "i"}), inputs: inputs}
	}
	statements := []statement{
		one("=r", operand{"", "r", "c"}), one("=&r", operand{"", "r", "c"}), one("+r", operand{"", "r", "i"}), one("+&r", operand{"", "r", "i"}),
		one("=r", operand{"", "m", "*p"}), one("=&r", operand{"", "m", "*p"}), one("=r", operand{"", "m", "*b"}, operand{"", "r", "s"}),
		one("=&r,r", operand{"", "r,r", "c"}), one("=r,&r", operand{"", "r,r", "c"}), one("=r", operand{"", "0", "j"}, operand{"", "r", "j"}),
		one("=&r", operand{"", "0", "j"}, operand{"", "r", "j"}), one("=r", operand{"", "r", "c"}, operand{"", "r", "s"}, operand{"", "r", "l"}),
		{outputs: in(operand{"", "=r", "i"}, operand{"", "+r", "c"})}, {outputs: in(operand{"", "+r", "c"}, operand{"", "=r", "i"})},
		{outputs: in(operand{"", "=&r", "i"}, operand{"", "+r", "c"})}, {outputs: in(operand{"", "=r", "i"}, operand{"", "+&r", "c"})},
		{outputs: in(operand{"", "=r", "i"}, operand{"", "+m", "*p"})}, {outputs: in(operand{"", "=r", "i"}, operand{"", "=m", "*b"})},
		{outputs: in(operand{"", "=r", "i"}, operand{"", "=r", "c"}), inputs: in(operand{"", "1", "c"}, operand{"", "r", "s"})},
		{arch: asm.X8664, outputs: in(operand{"", "=a", "i"}), inputs: in(operand{"", "a", "c"})},
		{arch: asm.X8664, outputs: in(operand{"", "=&a", "i"}), inputs: in(operand{"", "a", "c"})},
		{arch: asm.X8664, outputs: in(operand{"", "=a", "i"}), inputs: in(operand{"", "r", "g"}, operand{"", "d", "c"})},
		{arch: asm.X8664, outputs: in(operand{"", "=x", "d"}), inputs: in(operand{"", "x", "d"}, operand{"", "x", "e"}, operand{"", "r", "c"})},
		{arch: asm.X8664, outputs: in(operand{"", "=&x", "d"}), inputs: in(operand{"", "x", "d"}, operand{"", "m", "*p"})},
		{arch: asm.ARM64, outputs: in(operand{"", "=w", "d"}), inputs: in(operand{"", "w", "d"}, operand{"", "w", "e"}, operand{"", "r", "c"})},
	}
	for i := range statements {
		s := &statements[i]
		s.template = "%0"
		for n := 1; n < len(s.outputs)+len(s.inputs); n++ {
			s.template += fmt.Sprintf(" ; %%%d", n)
		}
	}
	register := regexp.MustCompile(`[a-z][a-z0-9]+`)
	found := 0
	for _, c := range compilers {
		lookup := fakeLookup(c.target.Arch)
		results := results(t, "sharing", c, statements)
		for _, s := range statements {
			text := results[s.c()]
			if !s.fits(c.target.Arch) || text == rejected {
				continue
			}
			var regs [][]asm.Reg
			for operand := range strings.SplitSeq(text, " ; ") {
				var list []asm.Reg
				for _, name := range register.FindAllString(operand, -1) {
					if use, ok := lookup(name); ok {
						list = append(list, use.Reg)
					}
				}
				regs = append(regs, list)
			}
			if len(regs) != len(s.outputs)+len(s.inputs) {
				t.Fatalf("%s: %q", s, text)
			}
			listed := map[[2]int]bool{}
			if _, err := s.expand(c.target, c.dialect, func(outputs, inputs []Operand) {
				for _, pair := range MayShare(outputs, inputs) {
					listed[[2]int{pair.Output, pair.With}] = true
				}
			}); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
			for n := range s.outputs {
				for with := range regs {
					if n == with || strings.Contains(s.outputs[n].constraint, "m") || len(regs[n]) != 1 || !slices.Contains(regs[with], regs[n][0]) {
						continue
					}
					found++
					// Of two outputs in one register, the one with + loses a value.
					if !listed[[2]int{n, with}] && !(with < len(s.outputs) && listed[[2]int{with, n}]) {
						t.Errorf("%s: %s: %q: operands %d and %d share a register", c.name, s, text, n, with)
					}
				}
			}
		}
	}
	if found == 0 {
		t.Error("no compiler shares a register")
	}
	t.Logf("%d statements: %d shared registers", len(statements), found)
}
