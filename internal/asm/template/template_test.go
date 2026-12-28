package template

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func in(inputs ...operand) []operand { return inputs }

// TestModifiers puts every letter before every kind of operand.
func TestModifiers(t *testing.T) {
	kinds := []struct {
		name     string
		input    operand // on x86 and, where it differs, on arm64
		arm      operand
		x86, gnu string // the letters that are read; "-" is no letter
	}{
		{"register", operand{"", "b", "l"}, operand{"", "r", "l"}, "-abhkqwzAV", "-awx"},
		{"vector", operand{"", "x", "d"}, operand{"", "w", "d"}, "-gtx", "-bdhqszZ"},
		{"memory", operand{"", "m", "*p"}, operand{}, "-bkqwzAHP", "-a"},
		{"constant", operand{"", "i", "5"}, operand{}, "-abcghknpqtwxP", "-cnwx"},
		{"zero", operand{"", "i", "0"}, operand{}, "-abcghknpqtwxP", "-cnwx"},
		{"symbol", operand{"", "i", "&g"}, operand{}, "-abcghkpqtwxP", "-c"},
	}
	letters := []string{"-"}
	for c := byte('A'); c <= 'z'; c++ {
		if isLetter(c) {
			letters = append(letters, string(c))
		}
	}
	var statements []statement
	read := map[string]bool{}
	for _, kind := range kinds {
		for _, letter := range letters {
			for _, arch := range []asm.Arch{asm.X8664, asm.ARM64} {
				input, reads := kind.input, kind.x86
				if arch == asm.ARM64 {
					reads = kind.gnu
					if kind.arm.constraint != "" {
						input = kind.arm
					}
				}
				s := statement{arch: arch, template: "%" + strings.TrimPrefix(letter, "-") + "0", inputs: in(input)}
				statements = append(statements, s)
				read[fmt.Sprint(arch, s)] = strings.Contains(reads, letter)
			}
		}
	}
	refused := func(c compiler, s statement) bool {
		if c.dialect == asm.Intel {
			switch s.template + s.inputs[0].constraint {
			case "%A0m", "%P0m", "%A0b", "%a0b": // clang and GCC differ
				return true
			}
		}
		return !read[fmt.Sprint(s.arch, s)]
	}
	newer := func(c compiler, s statement) bool { return s.template == "%Z0" && s.inputs[0].constraint == "w" } // GCC
	compare(t, "modifiers", statements, refused, newer)
}

var templates = []statement{
	// Escapes and alternatives.
	{template: "a %% b"}, {template: "%%rax"}, {template: "%{ %}"}, {template: "%|"}, {template: ".L%=: .L%="}, {template: "1000 %="},
	{template: "%"}, {template: "% 0"}, {template: "%*%0", inputs: in(operand{"", "r", "l"})}, {template: "x%;y%+z%^w%!v"},
	{template: "%&"}, {template: "%~"}, {template: "%@"}, {template: "%-"}, {template: "%("},
	{template: "{a|b}"}, {template: "{a}"}, {template: "{a|b|c}"}, {template: "{|b}"}, {template: "{a|}z"}, {template: "{}z"},
	{template: "{a%|b|c%}d}"}, {template: "{%%|%=}"}, {template: "{a|b"}, {template: "{a{b}|c}"}, {template: "}"}, {template: "|"},
	{template: "x|y}"}, {template: "a\nb\n\tc"}, {template: "{a\nb|c}d"}, {template: "x{a\nb|c}d"}, {template: "{a\n\t|b\n\t}c"}, {template: "x\n{a\nb|c\nd}\ny"}, {template: "x {a|c\n}, y"}, {template: "{v0.16b}, [x0]"},
	{template: "$$ $5"}, {template: "é"},
	{template: "{%0|%k0}", inputs: in(operand{"", "r", "l"})}, {template: "{movq %1, %0|mov %0, %1}", outputs: in(operand{"", "=r", "l"}), inputs: in(operand{"", "m", "*q"})},
	// Numbers and names.
	{template: "%0"}, {template: "%1", inputs: in(operand{"", "r", "l"})}, {template: "%00 %0x", inputs: in(operand{"", "r", "l"})},
	{template: "%99999999999999999999", inputs: in(operand{"", "r", "l"})}, {template: "%k", inputs: in(operand{"", "r", "l"})},
	{template: "%[n] %0 %w[n]", inputs: in(operand{"n", "r", "l"})}, {template: "%[m]", inputs: in(operand{"n", "r", "l"})},
	{template: "%[ n]", inputs: in(operand{"n", "r", "l"})}, {template: "%[n", inputs: in(operand{"n", "r", "l"})}, {template: "%[]", inputs: in(operand{"n", "r", "l"})},
	{template: "%[n]", inputs: in(operand{"n", "r", "l"}, operand{"n", "r", "l"})},
	{template: "%cc0", inputs: in(operand{"", "i", "5"})},
	// Sizes.
	{template: "%0 %b0 %w0 %k0 %q0 %z0", inputs: in(operand{"", "r", "c"})}, {template: "%0 %z0", inputs: in(operand{"", "r", "s"})},
	{template: "add%z0 %1, %0", outputs: in(operand{"", "+m", "*p"}), inputs: in(operand{"", "r", "i"})},
	{template: "add%z0 %1, %0", outputs: in(operand{"", "+m", "*b"}), inputs: in(operand{"", "r", "c"})},
	{template: "add%z0 %1, %0", outputs: in(operand{"", "+m", "*q"}), inputs: in(operand{"", "r", "l"})},
	{template: "fild%z0 %0", inputs: in(operand{"", "m", "*h"})}, {arch: asm.X8664, template: "x%z0", inputs: in(operand{"", "x", "e"})}, {template: "x%z0", inputs: in(operand{"", "m", "e"})},
	{template: "%0", inputs: in(operand{"", "r", "s"})}, {template: "%0 %1", inputs: in(operand{"", "r", "c"}, operand{"", "m", "*h"})},
	{arch: asm.X8664, template: "%0", inputs: in(operand{"", "x", "e"})}, {arch: asm.ARM64, template: "%0", inputs: in(operand{"", "w", "e"})},
	{template: "%a0", inputs: in(operand{"", "p", "p"})}, {template: "%a0", inputs: in(operand{"", "p", "&g"})}, {template: "%0", inputs: in(operand{"", "p", "p"})},
	// Order: outputs, inputs, the unnamed inputs of +, labels.
	{template: "%0 %1 %2 %3 %4", outputs: in(operand{"", "+r", "i"}, operand{"", "=r", "j"}), inputs: in(operand{"", "r", "l"}, operand{"", "m", "*q"})},
	{template: "%0 %1 %2 %3 %4 %5", outputs: in(operand{"", "+r", "l"}, operand{"", "+m", "*p"}, operand{"", "=r", "i"}), inputs: in(operand{"", "r", "j"})},
	{template: "%0 %1 %2 %3 %4 %5 %6", outputs: in(operand{"", "+r", "l"}, operand{"", "+m", "*p"}, operand{"", "=r", "i"}), inputs: in(operand{"", "r", "j"})},
	{template: "%0 %1 %2 %3", outputs: in(operand{"", "=r", "l"}, operand{"x", "=r", "i"}), inputs: in(operand{"", "0", "l"}, operand{"", "[x]", "j"})},
	{template: "%0 %1", outputs: in(operand{"", "=r", "l"}), inputs: in(operand{"", "0", "i"})}, {template: "%0 %1", outputs: in(operand{"", "=a", "i"}), inputs: in(operand{"", "0", "c"})},
	{template: "%0 %1 %2", outputs: in(operand{"", "=@ccz", "i"}, operand{"", "=r", "l"}), inputs: in(operand{"", "r", "j"})}, {template: "%1 %2", outputs: in(operand{"", "=@ccz", "i"}, operand{"", "=r", "l"}), inputs: in(operand{"", "1", "l"})},
	{template: "%1 %2", outputs: in(operand{"", "=@cceq", "i"}, operand{"", "=r", "l"}), inputs: in(operand{"", "1", "l"})},
	// Labels.
	{template: "%l0 %l1 %l[two] %l[one]", labels: []string{"one", "two"}}, {template: "%l2", labels: []string{"one", "two"}},
	{template: "%0 %l1 %l[one]", inputs: in(operand{"", "r", "l"}), labels: []string{"one"}}, {template: "%l0", inputs: in(operand{"", "r", "l"}), labels: []string{"one"}},
	{template: "%0", labels: []string{"one"}}, {template: "%[one]", labels: []string{"one"}},
	{template: "%0 %1 %2 %3 %l4 %l5 %l[one] %l[two]", outputs: in(operand{"", "+r", "l"}, operand{"", "=r", "i"}), inputs: in(operand{"", "r", "l"}), labels: []string{"one", "two"}},
	{template: "%l3", outputs: in(operand{"", "+r", "l"}, operand{"", "=r", "i"}), inputs: in(operand{"", "r", "l"}), labels: []string{"one", "two"}},
	{template: "%0 %1 %2 %3 %4 %5 %l6 %l7", outputs: in(operand{"", "+r", "l"}, operand{"", "+m", "*p"}), inputs: in(operand{"", "r", "l"}, operand{"", "i", "7"}), labels: []string{"one", "two"}},
	{template: "%l[n]", inputs: in(operand{"n", "r", "l"}), labels: []string{"n"}},
	// Without operand lists nothing is special.
	{basic: true, template: "%% %0 %rax %"}, {basic: true, template: "{a|b} %{ } |"}, {basic: true, template: "a\n\tb"}, {basic: true, template: "$5"},
}

func TestTemplates(t *testing.T) {
	refused := func(c compiler, s statement) bool {
		switch s.template {
		case "%~", "{a{b}|c}", "{a|b": // each depends on the compiler or on its options
			return c.target.Arch == asm.X8664
		case "$$ $5", "$5":
			return c.dialect == asm.Intel
		case "fild%z0 %0", "x%z0":
			return true
		case "%0", "%[one]":
			return len(s.labels) > 0 || s.inputs[0].constraint == "p"
		case "%a0":
			return c.dialect == asm.Intel
		case "%0 %1 %2": // clang writes the register that it takes the condition into
			return s.outputs[0].constraint == "=@ccz"
		case "x{a\nb|c}d":
			return c.dialect == asm.Intel
		case "x {a|c\n}, y":
			return c.dialect == asm.ATT
		}
		return false
	}
	newer := func(c compiler, s statement) bool {
		return s.template == "%cc0" || len(s.outputs) > 0 && s.outputs[0].constraint == "=@cceq" ||
			c.dialect == asm.GNU && s.template == "%0 %1" // clang wants inputs of the size of the output, GCC does not
	}
	compare(t, "templates", templates, refused, newer)
}

// TestConstraints compares the places a constraint allows with the one the compilers take.
func TestConstraints(t *testing.T) {
	var statements []statement
	for _, constraint := range []string{
		"r", "l", "R", "q", "Q", "U", "a", "b", "c", "d", "S", "D", "A", "f", "t", "u", "y", "x", "v", "w", "k", "Yk", "Yi", "Yt", "Y2", "Yv",
		"Ym", "Yz", "I", "J", "K", "L", "M", "N", "O", "e", "Z", "G", "C", "We", "Wz", "Wd", "Ws", "Upa", "Upl", "Ump", "Usa", "Ush", "Uci",
		"m", "o", "V", "<", ">", "i", "n", "s", "E", "F", "g", "p", "X", "rm", "ri", "rmi", "Nd", "rZ", "r,m", "%r", "*r", "r#m", "!r", "?r",
		"", " r", "r ", "&r", "=r", "+r", "0", "1", "[x]", "@ccz", "P", "H", "T", "B", "W", "Y", "j", "h", ",", "r,", "{", "{zz}", "{rax}",
	} {
		for _, expr := range []string{"l", "d", "s", "1", "&g"} {
			s := statement{template: "%0", inputs: in(operand{"", constraint, expr})}
			if len(constraint) == 3 && constraint[0] == 'U' {
				s.arch = asm.ARM64 // on x86 these are three letters
			}
			statements = append(statements, s)
		}
	}
	for _, constraint := range []string{
		"=r", "+r", "=&r", "r", "r=", "=g", "=ri", "=i", "=X", "=0", "=r,m", "=rm", "=m", "+m", "+rm", "=a", "=a,d", "==r", "=+r", "=", "=%r",
		"=@ccz", "=@ccnae", "=@ccnbe", "=@ccq", "=@ccpe", "=@cceq", "=@cchs", "=@ccal", "=@ccZ", "+@ccz", "=@ccz,r", "=@cc",
	} {
		statements = append(statements, statement{template: "", outputs: in(operand{"", constraint, "i"})})
	}
	outdated := strings.Fields("{rax} We Ws Wz Ump Usa Ush Uci Upa Upl Yk k Yv C =@cceq =@cchs G s E F L K Z Wd U Y jr <") // no value above fits, or a later version
	refused := func(c compiler, s statement) bool {
		if len(s.outputs) > 0 {
			return s.outputs[0].constraint == "r=" || s.outputs[0].constraint == "+@ccz"
		}
		switch s.inputs[0].constraint {
		case "", "r,", "p":
			return true
		case "A":
			return c.target.Arch == asm.X8664
		}
		return false
	}
	newer := func(c compiler, s statement) bool {
		operands := append(slices.Clone(s.outputs), s.inputs...)
		// A constraint that is right can still be wrong for the value, such as 1 in memory.
		_, err := ParseConstraint(c.target, operands[0].constraint, len(s.outputs) > 0, fakeLookup(c.target.Arch))
		if err != nil {
			return false
		}
		if slices.Contains(outdated, operands[0].constraint) {
			return true
		}
		return len(s.inputs) > 0 // TestConstraintErrors has the ones that are wrong for every value
	}
	compare(t, "constraints", statements, refused, newer)
}

func TestClobbers(t *testing.T) {
	var statements []statement
	for _, name := range strings.Fields(`cc memory flags eflags rflags dirflag fpsr fpcr mxcsr redzone unwind rax %rax #rax $rax eax al ah 0 RAX
		st st(0) st(3) mm0 xmm0 ymm3 zmm17 xmm31 k1 r8 r8d r8b x0 w0 %x0 v3 q3 d3 s3 z3 p3 nzcv sp x30 x31 r0 none % # %%rax %cc %memory`) {
		statements = append(statements, statement{clobbers: []string{name}})
	}
	statements = append(statements, statement{clobbers: []string{""}}, statement{clobbers: []string{"cc", "memory", "cc"}})
	refused := func(c compiler, s statement) bool {
		if c.target.Arch == asm.ARM64 && slices.Contains([]string{"r0", "r8", "x31"}, s.clobbers[0]) {
			return true
		}
		return s.clobbers[0] == "0" || s.clobbers[0] == "unwind" || s.clobbers[0] == ""
	}
	newer := func(c compiler, s statement) bool {
		// redzone is of GCC 15; the others are names of the fake lookup.
		return slices.Contains([]string{"redzone", "q3", "sp", "z3", "p3", "st(0)", "%cc", "%memory"}, s.clobbers[0])
	}
	compare(t, "clobbers", statements, refused, newer)

	got, err := ParseClobbers(x86Linux, []string{"%eax", "rax", "xmm1", "k2", "cc", "memory", "redzone", "dirflag", "fpsr", "dirflag"}, fakeLookup(asm.X8664))
	want := Clobbers{
		Regs:  []asm.RegUse{{Reg: x86.RAX, Bits: 64}, {Reg: x86.ZMM0 + 1, Bits: 512}, {Reg: x86.K0 + 2, Bits: 64}},
		Flags: true, Memory: true, RedZone: true, State: []string{"dirflag", "fpsr"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v, want %+v", got, err, want)
	}
	if _, err := ParseClobbers(x86Linux, []string{"rax"}, nil); err == nil {
		t.Error("a register without a lookup")
	}
}
