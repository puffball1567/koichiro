package arm64

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

func source(text string, os asm.OS, bound ...asm.Binding) asm.Source {
	for n := len(bound) - 1; n >= 0; n-- {
		for _, modifier := range []string{"", "w", "x", "b", "h", "s", "d", "q", "z", "a", "c", "n", "P", "l", "H", "y"} {
			text = strings.ReplaceAll(text, fmt.Sprintf("%%%s%d", modifier, n), asm.Placeholder(n, modifier))
		}
	}
	return asm.Source{Text: text, Line: 1, Target: asm.Target{Arch: asm.ARM64, OS: os}, Dialect: asm.GNU, Bound: bound}
}

func read(t *testing.T, text string, os asm.OS, bound ...asm.Binding) *asm.Program {
	t.Helper()
	p, err := New(small{}).Read(source(text, os, bound...))
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return p
}

func mnemonics(p *asm.Program) string {
	var list []string
	for _, i := range p.Insts {
		list = append(list, i.Mnemonic)
	}
	return strings.Join(list, " ")
}

func TestStatements(t *testing.T) {
	for _, c := range []struct {
		text, want string
		os         asm.OS
	}{
		{"nop; wfe # x\nnop", "error", asm.Linux},
		{"nop; wfe // x ; ret\nnop", "nop wfe nop", asm.Linux},
		{"nop ; ret\nwfe %% isb", "nop wfe isb", asm.Darwin},
		{"# nop\n  # nop\n#nop\nwfe", "wfe", asm.Linux},
		{"no /* \n */ p", "error", asm.Linux},
		{"nop /* ; \n */ ; wfe", "nop wfe", asm.Linux},
		{"NOP\r\nwfe\n\n", "nop wfe", asm.Linux},
		{".ident \"a;b//c\\\"\"; nop", "nop", asm.Linux},
		{"mov x0, #';' ; nop", "mov nop", asm.Linux},
		{"mov x0, #'a'\nnop", "mov nop", asm.Linux},
		{"1: 2: nop; b 1b; b 2b", "nop b b", asm.Linux},
		{"", "", asm.Windows},
		{"/* nop", "error", asm.Linux}, {"\"nop", "error", asm.Linux}, {"nop \\", "error", asm.Linux}, {"nop %% nop", "error", asm.Linux},
	} {
		p, err := New(small{}).Read(source(c.text, c.os))
		if c.want == "error" {
			if err == nil {
				t.Errorf("%q is read", c.text)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.text, err)
		} else if got := mnemonics(p); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

func TestLines(t *testing.T) {
	s := source("nop\n/* \n */ nop\n\nfoo x0", asm.Linux)
	s.Line = 10
	_, err := New(small{}).Read(s)
	var e *asm.Error
	if !errors.As(err, &e) || e.Line != 14 || e.Text != "foo x0" {
		t.Error(err)
	}
	s.Text = "nop\nadd %w0, x1"
	s = source("nop\nadd %w0, x1", asm.Linux, asm.Binding{Class: asm.InRegister, Bits: 64})
	if _, err = New(small{}).Read(s); !errors.As(err, &e) || e.Line != 2 || e.Text != "add %w0, x1" {
		t.Error(err)
	}
}

func TestJumps(t *testing.T) {
	p := read(t, "1: nop\nb 1f\nb 1b\n01: cbz x0, .Lend\nb .\nbeq 1b\nbl free\nfoo:\n.Lend:\n.globl foo, bar", asm.Linux)
	want := map[string]int{"1.1": 0, "1.2": 3, "foo": 7, ".Lend": 7, ".@4": 4}
	if !reflect.DeepEqual(p.Labels, want) {
		t.Error(p.Labels)
	}
	var to []string
	for _, i := range p.Insts {
		to = append(to, i.Effects.Dest.Symbol)
	}
	if got := strings.Join(to, " "); got != " 1.2 1.1 .Lend .@4 1.2 free" {
		t.Error(got)
	}
	if !p.Global["foo"] || !p.Global["bar"] || len(p.Global) != 2 {
		t.Error(p.Global)
	}
}

func TestRefused(t *testing.T) {
	for _, text := range []string{
		"foo", "add x0", "add x0, x1", "add x0, x1, #1, #2", "add x0,, x1", "add x0, x1,", "b 1f", "b 1b", "b #8", "b 8", "b foo+4", "b . + 8", "b x0",
		"a: nop\na: nop", "mov x0, foo", "mov x0, #(1==1)", "mov x0, #1/0", "mov x0, #-8>>1", "mov x0, #1<<64", "mov x0, #.", "mov x0, #99999999999999999999",
		"mov x0, #(1", "mov x0, #1 2", "mov x0, x32", "mov x0, v0.3s", "mov v0.s[4], w0", "mov v0.s[-1], w0", "mov v0, v1", "add v0.4x, v0.4s, v0.4s",
		"ldr x0, [w1]", "ldr x0, [xzr]", "ldr x0, [x1", "ldr x0, [x1]!", "ldr x0, [x1, w2]", "ldr x0, [x1, x2, uxtw]", "ldr x0, [x1, w2, lsl #3]", "ldr x0, [x1, x2, lsl]",
		"ldr x0, [x1, x2, lsl #9]", "ldr x0, [x1, #8], #8", "ldr x0, [x1, x2]!", "ldr x0, [x1], w2", "ldr x0, [x1], xzr", "ldr x0, [x1], #8, #8", "ldr x0, [x1, foo]", "ldr x0, #8",
		"ldr w0, =foo", "ldr w0, =0x100000000", "ldr sp, =1", "ldr v0, =1", "ldr x0, =", "ldrsw x0, =1", "adr x0, #4", "adr x0, .",
		"ld1 {v0.16b, v1.8b}, [x0]", "ld1 {v0.16b-v7.16b}, [x0]", "ld1 {v0.16b, x1}, [x0]", "ld1 {v0.16b, [x0]", "ld1 {}, [x0]",
		"dmb foo", "msr 5, x0", "csel x0, x1, x2, foo", "b.foo a", "b.8b a", "add.4x v0, v1, v2", "add.4s v0.4s, v1.4s, v2.4s", "add.4s x0, x1, x2", "ptrue p0.b, vl9",
		".inst 0xd503201f", ".word 1", ".byte 1", ".long 1", ".ascii \"a\"", ".space 4", ".org 8", ".ltorg", ".incbin \"a\"", ".include \"a\"", ".foo", ".macro a", ".irp a, b", ".error \"a\"",
		".p2align 2, 0x1f", ".align foo", ".altmacro",
		".if 1\nnop", ".else", ".endif", ".if foo\n.endif", ".if 1\n.else\n.else\n.endif", ".ifdef foo\n.endif", "1: .if 1\n.endif", ".if 1 1\n.endif",
		".rept 2\nnop", ".rept -1\n.endr", ".rept 100000000\n.endr", ".rept foo\n.endr", ".endr", ".rept 60000\n.rept 60000\nnop\n.endr\n.endr",
		".set x0, 1", ".set eq, 1", "b foo\n.set foo, 1", "foo:\n.set foo, 1", ".set foo, bar", ".set foo, 1\nfoo:", ". = . + 4", ".set ., 4", "foo .req bar", "x1 .req x0", "lsl .req x0", "a .req x0\na .req x1",
		".popsection", ".pushsection .data", ".data\nnop", ".section .text.other,\"ax\"\nnop\n.previous", "nop\n.section .text.other,\"ax\"\nnop",
		"nop\n.pushsection .altinstr_replacement,\"ax\"\nnop\n.popsection", "nop\n.subsection 1\nnop\n.previous", "nop\n.data", "nop\n.pushsection a,\"ax\"\n.byte 1\n.popsection",
		"nop\n1: nop\n.pushsection __ex_table,\"a\"\n.long 1b - .\n.popsection", "nop\n.pushsection .init_array\n.quad foo\n.popsection", "nop\n.pushsection .d\n.long 1f\n.popsection\n1: nop",
		"nop\n.pushsection .d\nfoo: .long 1\n.popsection\nb foo", ".text\nb 1f\n1:\n.data",
		".section .debug_x,\"\",@progbits\n.set a, b-c\n.text\nmov x0, #a", "nop\n.section \"\"", "nop\n.section a,5",
		"adrp x0, sym@FOO", "ldr x0, [x0, :lo12:5]", "add x0, x0, :lo12", "nop x0", "mov x0, \"x", "mov x0, #'", "add x0, x1, x2, lsl", "add x0, x1, x2, mul #2", "add x0, x1, x2, lsl #64",
		"mov x0, x1!", "ptrue p0/x", "mov x0.b, x1", "mov x0, x1[0]", "cbz x0, #4", "tbz x0, 1f, foo\n1:", "b \"1.1\"", "\u27e80:\u27e9", "nop \u27e8", "nöp",
	} {
		if p, err := New(small{}).Read(source(text, asm.Linux)); err == nil {
			t.Errorf("%q is read: %+v", text, p.Insts)
		} else if e := new(asm.Error); !errors.As(err, &e) {
			t.Errorf("%q: %T", text, err)
		}
	}
	if _, err := New(small{}).Read(asm.Source{Text: "nop", Target: asm.Target{Arch: asm.X8664, OS: asm.Linux}, Dialect: asm.GNU}); err == nil {
		t.Error("another architecture is read")
	}
	if _, err := New(small{}).Read(asm.Source{Text: "nop", Target: asm.Target{Arch: asm.ARM64, OS: asm.Linux}, Dialect: asm.ATT}); err == nil {
		t.Error("another dialect is read")
	}
}

func TestDirectives(t *testing.T) {
	for text, want := range map[string]string{
		".text\n.globl f\n.type f, %function\n.p2align 2\nf:\n.cfi_startproc\nnop\nret\n.cfi_endproc\n.size f, .-f\n.section .note.GNU-stack,\"\",@progbits": "nop ret",
		"nop\n.pushsection .rodata\n1: .word 1, 2+3, 1b - .\n.asciz \"nop; b\"\n.float 1.5, -2e3\n.byte 'a', 0x1f\n.popsection\nwfe":                         "nop wfe",
		".if 1 == 1\nnop\n.else\n.foo\n.endif":                          "nop",
		".if 0\n.if 1\nfoo\n.else\nbar\n.endif\n.elseif 2\nwfe\n.endif": "wfe",
		".if 1\nwfe\n.elseif foo\nnop\n.endif":                          "wfe",
		".ifeq 2-2\nnop\n.endif":                                        "nop",
		".set n, 2\n.rept n\n.rept n\nnop\n.endr\nwfe\n.endr":           "nop nop wfe nop nop wfe",
		".rept 0\nfoo\n.endr\nn = 1\nn = n + 1\n.rept n\nnop\n.endr":    "nop nop",
		"p .req x3\nmov P, #1\n.unreq p":                                "mov",
		".arch armv8-a+crc\n.arch_extension lse\n.cpu cortex-a53\nnop":  "nop",
		".align 3\nnop\n.p2align 4,,15":                                 "nop",
	} {
		if got := mnemonics(read(t, text, asm.Linux)); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if got := mnemonics(read(t, ".section __TEXT,__text,regular,pure_instructions\n_f: ret\n.section __DATA,__data\n.long 1\n.subsections_via_symbols", asm.Darwin)); got != "ret" {
		t.Error(got)
	}
}

func operandsOf(t *testing.T, text string, os asm.OS) []asm.Operand {
	t.Helper()
	f, err := formOf(text, os)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return f.Operands
}

func TestOperands(t *testing.T) {
	x := func(n int) asm.Reg { return reg.X0 + asm.Reg(n) }
	z := func(n int) asm.Reg { return reg.Z0 + asm.Reg(n) }
	mem := func(m asm.Mem) asm.Operand { return asm.Operand{Kind: asm.OperandMem, Lane: -1, Mem: m} }
	with := func(o asm.Operand, change func(*asm.Operand)) asm.Operand { change(&o); return o }
	for text, want := range map[string]asm.Operand{
		"a lr":       {Kind: asm.OperandReg, Name: "x30", Reg: asm.RegUse{Reg: x(30), Bits: 64}, Lane: -1},
		"a WSP":      {Kind: asm.OperandReg, Name: "wsp", Reg: asm.RegUse{Reg: reg.SP, Bits: 32}, Lane: -1},
		"a v3.8h":    {Kind: asm.OperandReg, Name: "v3", Reg: asm.RegUse{Reg: z(3), Bits: 128}, Arrangement: "8h", Lane: -1},
		"a v3.2s":    {Kind: asm.OperandReg, Name: "v3", Reg: asm.RegUse{Reg: z(3), Bits: 64}, Arrangement: "2s", Lane: -1},
		"a v3.s[2]":  {Kind: asm.OperandReg, Name: "v3", Reg: asm.RegUse{Reg: z(3), Low: 64, Bits: 32}, Arrangement: "s", Lane: 2},
		"a v3.4b[3]": {Kind: asm.OperandReg, Name: "v3", Reg: asm.RegUse{Reg: z(3), Low: 96, Bits: 32}, Arrangement: "4b", Lane: 3},
		"a z3.s[2]":  {Kind: asm.OperandReg, Name: "z3", Reg: asm.RegUse{Reg: z(3), Bits: 2048}, Arrangement: "s", Lane: 2},
		"a p2/z":     {Kind: asm.OperandReg, Name: "p2", Reg: asm.RegUse{Reg: reg.P0 + 2, Bits: 256}, Mask: reg.P0 + 2, Zeroing: true, Lane: -1},
		"a pn9/m":    {Kind: asm.OperandReg, Name: "pn9", Reg: asm.RegUse{Reg: reg.P0 + 9, Bits: 256}, Mask: reg.P0 + 9, Lane: -1},
		"a zt0[1]":   {Kind: asm.OperandReg, Name: "zt0", Reg: asm.RegUse{Reg: reg.ZT0, Bits: 512}, Lane: 1},
		"a hi":       {Kind: asm.OperandOther, Name: "hi", Lane: -1},
		"a #-0.5":    {Kind: asm.OperandImm, Name: "-0.5", Imm: -4620693217682128896, Lane: -1},
		"a za.d[w8, 2:3, vgx2]": {Kind: asm.OperandReg, Name: "za", Reg: asm.RegUse{Reg: reg.ZA, Bits: arrayBits}, Arrangement: "d", Lane: -1,
			Mem: asm.Mem{Index: x(8), Disp: 2}, Amount: 2, Extend: "vgx2"},
		"a {v31.8b, v0.8b}": {Kind: asm.OperandList, Name: "v31", Arrangement: "8b", Lane: -1, List: []asm.RegUse{{Reg: z(31), Bits: 64}, {Reg: z(0), Bits: 64}}},
		"a {z0.d, z1.d}[1]": {Kind: asm.OperandList, Name: "z0", Arrangement: "d", Lane: 1, List: []asm.RegUse{{Reg: z(0), Bits: 2048}, {Reg: z(1), Bits: 2048}}},
		"a {v2.h}[7]":       {Kind: asm.OperandList, Name: "v2", Arrangement: "h", Lane: 7, List: []asm.RegUse{{Reg: z(2), Low: 112, Bits: 16}}},
		"a [x1]":            mem(asm.Mem{Base: x(1)}),
		"a [sp, #8]!":       with(mem(asm.Mem{Base: reg.SP, Disp: 8}), func(o *asm.Operand) { o.Update = asm.PreIndex }),
		"a [x1], #8":        with(mem(asm.Mem{Base: x(1)}), func(o *asm.Operand) { o.Update, o.Imm = asm.PostIndex, 8 }),
		"a [x1], x2": with(mem(asm.Mem{Base: x(1)}), func(o *asm.Operand) {
			o.Update, o.Reg, o.Name = asm.PostIndex, asm.RegUse{Reg: x(2), Bits: 64}, "x2"
		}),
		"a [x1, x2, lsl #3]":  with(mem(asm.Mem{Base: x(1), Index: x(2), Scale: 8}), func(o *asm.Operand) { o.Extend, o.Amount = "lsl", 3 }),
		"a [x1, w2, uxtw #2]": with(mem(asm.Mem{Base: x(1), Index: x(2), Scale: 4, Unknown: true}), func(o *asm.Operand) { o.Extend, o.Amount = "uxtw", 2 }),
		"a [x1, #2, mul vl]":  with(mem(asm.Mem{Base: x(1), Unknown: true}), func(o *asm.Operand) { o.Extend, o.Amount = "mul vl", 2 }),
		"a [z1.d, x2]":        with(mem(asm.Mem{Base: z(1), Index: x(2), Scale: 1, Unknown: true}), func(o *asm.Operand) { o.Arrangement = "d" }),
		"a [x1, :lo12:foo+4]": with(mem(asm.Mem{Base: x(1), Symbol: "foo", Disp: 4, Unknown: true}), func(o *asm.Operand) { o.Name = "lo12" }),
		"a [x1, foo@PAGEOFF]": with(mem(asm.Mem{Base: x(1), Symbol: "foo", Unknown: true}), func(o *asm.Operand) { o.Name = "pageoff" }),
		"a [x1, (2+3)*8]":     mem(asm.Mem{Base: x(1), Disp: 40}),
		"a #:got:foo":         {Kind: asm.OperandImm, Name: "got", Symbol: "foo", Lane: -1},
	} {
		if got := operandsOf(t, text, asm.Linux); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s:\n%+v, want\n%+v", text, got, want)
		}
	}
	got := operandsOf(t, "add ip0, x1, w2, sxtw #2", asm.Linux)
	if len(got) != 3 || got[0].Reg.Reg != x(16) || got[2].Extend != "sxtw" || got[2].Amount != 2 {
		t.Errorf("%+v", got)
	}
	if got := operandsOf(t, "add x0, x1, #1, lsl #12", asm.Linux); got[2].Imm != 4096 || got[2].Extend != "" {
		t.Errorf("%+v", got)
	}
	if got := operandsOf(t, "ldr x0, foo+8", asm.Linux); got[1].Kind != asm.OperandMem || got[1].Mem != (asm.Mem{Symbol: "foo", Disp: 8}) {
		t.Errorf("%+v", got)
	}
}

func TestPrecedence(t *testing.T) {
	for text, want := range map[string][2]int64{
		"1+2<<3": {17, 24}, "1|2+4": {7, 7}, "2*3+4": {10, 10}, "1<<2+1": {5, 8}, "7&3+8": {11, 3}, "10-2-3": {5, 5}, "~1&7": {6, 6}, "-(3-5)": {2, 2},
	} {
		for i, os := range []asm.OS{asm.Linux, asm.Darwin} {
			if got := operandsOf(t, "mov x0, #"+text, os); got[1].Imm != want[i] {
				t.Errorf("%s: %d, want %d", text, got[1].Imm, want[i])
			}
		}
	}
}

func TestBound(t *testing.T) {
	r := asm.Binding{Class: asm.InRegister, Bits: 64}
	wide := asm.Binding{Class: asm.InRegister, Bits: 128}
	open := asm.Binding{Class: asm.InRegister}
	fixed := asm.Binding{Class: asm.InRegister, Bits: 64, Reg: reg.X0 + 8}
	m := asm.Binding{Class: asm.InMemory, Bits: 64}
	five := asm.Binding{Class: asm.Immediate, Known: true, Value: 5}
	zero := asm.Binding{Class: asm.Immediate, Known: true}
	unknown := asm.Binding{Class: asm.Immediate}
	label := asm.Binding{Class: asm.JumpLabel}
	vec := asm.Binding{Class: asm.InRegister, Bits: 128, File: asm.Vector}
	scalable := asm.Binding{Class: asm.InRegister, File: asm.Vector}
	mask := asm.Binding{Class: asm.InRegister, File: asm.Mask}
	tied := asm.Binding{Class: asm.InRegister, Bits: 64, File: asm.General, Same: 1}
	form := func(text string, bound []asm.Binding) (string, error) {
		var last asm.Form
		p, err := New(tee{&last}).Read(source(text, asm.Linux, bound...))
		if err != nil {
			return "", err
		}
		_ = p
		var out []string
		for _, o := range last.Operands {
			switch {
			case o.Kind == asm.OperandMem && o.Mem.Bound > 0:
				out = append(out, fmt.Sprintf("m%d", o.Mem.Bound-1))
			case o.Kind == asm.OperandMem:
				s := "[" + reader{}.RegName(o.Mem.Base)
				if o.Mem.Index != 0 {
					s += "+" + reader{}.RegName(o.Mem.Index)
				}
				out = append(out, s+fmt.Sprintf("+%d]", o.Mem.Disp))
			case o.Kind == asm.OperandTarget:
				out = append(out, fmt.Sprintf(">%d%s", o.Dest.Bound-1, o.Dest.Symbol))
			case o.Kind == asm.OperandImm:
				out = append(out, fmt.Sprint(o.Imm))
			case o.Kind == asm.OperandList:
				out = append(out, fmt.Sprintf("{%s%d.%s}", o.Name, len(o.List), o.Arrangement))
			case o.Kind == asm.OperandReg:
				out = append(out, fmt.Sprintf("%s=%s:%d", o.Name, reader{}.RegName(o.Reg.Reg), o.Reg.Bits))
			}
		}
		return strings.Join(out, " "), nil
	}
	for _, c := range []struct {
		text, want string
		bound      []asm.Binding
	}{
		{"add %0, %1, %2", "x=%0:64 x=%1:64 x=%2:64", []asm.Binding{r, r, r}},
		{"add %w0, %w1, #%2", "w=%0:32 w=%1:32 5", []asm.Binding{r, r, five}},
		{"add %0, %1, #-%2", "x=%0:64 x=%1:64 -5", []asm.Binding{r, r, five}},
		{"add %0, %1, %c2", "x=%0:64 x=%1:64 5", []asm.Binding{r, r, five}},
		{"add %0, %1, #%n2", "x=%0:64 x=%1:64 -5", []asm.Binding{r, r, five}},
		{"add %0, %1, #%P2", "x=%0:64 x=%1:64 2", []asm.Binding{r, r, five}},
		{"mov %0, #1%1", "x=%0:64 15", []asm.Binding{r, five}},
		{"mov %0, x3", "x8=x8:64 x3=x3:64", []asm.Binding{fixed}},
		{"mov %w0, w3", "w8=x8:32 w3=x3:32", []asm.Binding{fixed}},
		{"stlxr %w0, %x1, %2", "w=%0:32 xzr=xzr:64 m2", []asm.Binding{r, zero, m}},
		{"ldr %0, %1", "x=%0:64 m1", []asm.Binding{r, m}},
		{"ldr %d0, [%1]", "d=%0:64 [%1+0]", []asm.Binding{r, r}},
		{"ldr %q0, %a1", "q=%0:128 [%1+0]", []asm.Binding{wide, r}},
		{"ldr %0, [%1, %2]", "x=%0:64 [%1+%2+0]", []asm.Binding{r, r, r}},
		{"ldr %0, [%1, %2]", "x=%0:64 [%1+5]", []asm.Binding{r, r, five}},
		{"ldr %0, [%x1, #%2]!", "x=%0:64 [%1+5]", []asm.Binding{r, r, five}},
		{"fadd %d0, %d1, %d2", "d=%0:64 d=%1:64 d=%2:64", []asm.Binding{r, r, r}},
		{"add %0.16b, %1.16b, %2.16b", "v=%0:128 v=%1:128 v=%2:128", []asm.Binding{wide, wide, wide}},
		{"add.4s %0, %1, %2", "v=%0:128 v=%1:128 v=%2:128", []asm.Binding{wide, wide, wide}},
		{"mov %w0, w1", "w=%0:32 w1=x1:32", []asm.Binding{r}},
		{"fmla %0.4s, %1.4s, %2.s[1]", "v=%0:128 v=%1:128 v=%2:32", []asm.Binding{wide, wide, wide}},
		{"fmla %0.s, %1/m, %2.s, %3.s", "z=%0:2048 p=%1:256 z=%2:2048 z=%3:2048", []asm.Binding{open, open, open, open}},
		{"ptrue %0.s", "p=%0:256", []asm.Binding{open}},
		{"ld1 {%0.16b, %1.16b}, [%2]", "{v2.16b} [%2+0]", []asm.Binding{wide, wide, r}},
		{"add %0.16b, %1.16b, %2.16b", "v=%0:128 v=%1:128 v=%0:128", []asm.Binding{vec, vec, {Class: asm.InRegister, Bits: 128, File: asm.Vector, Same: 1}}},
		{"add %0.4s, %1.4s, %2.4s", "v=%0:128 v=%1:128 v=%2:128", []asm.Binding{vec, vec, vec}},
		{"mov %0.s, %1.s", "z=%0:2048 z=%1:2048", []asm.Binding{scalable, scalable}},
		{"ldr %0, [%1]", "z=%0:2048 [%1+0]", []asm.Binding{scalable, r}},
		{"ldr %0, [%x1]", "p=%0:256 [%1+0]", []asm.Binding{mask, r}},
		{"mov %0, %1", "x=%0:64 x=%0:64", []asm.Binding{r, tied}},
		{"mov %0, %1", "x8=x8:64 x8=x8:64", []asm.Binding{fixed, tied}},
		{"ldr x0, %1", "x0=x0:64 m0", []asm.Binding{m, {Class: asm.InMemory, Same: 1}}},
		{"b %l0", ">0", []asm.Binding{label}},
		{"cbz %w0, %l1", "w=%0:32 >1", []asm.Binding{r, label}},
		{"foo%0: b foo5", ">-1foo5", []asm.Binding{five}},
		{".if %0 == 5\nmov %1, #1\n.endif", "x=%1:64 1", []asm.Binding{five, r}},
		{".pushsection .rodata\n.long %0\n.popsection\nmov x0, #1", "x0=x0:64 1", []asm.Binding{five}},
	} {
		if got, err := form(c.text, c.bound); err != nil || got != c.want {
			t.Errorf("%s: %s, want %s %v", c.text, got, c.want, err)
		}
	}
	for _, c := range []struct {
		text  string
		bound []asm.Binding
	}{
		{"add %0, %1, %2", []asm.Binding{r, r}}, {"add %0, %1, %2", []asm.Binding{r, r, unknown}}, {"mov %0, x1", []asm.Binding{wide}},
		{"mov x1, %H0", []asm.Binding{wide}}, {"ldr %0, [x1]", []asm.Binding{open}}, {"mov %0.s, %1.s", []asm.Binding{open, open}},
		{"ldr %0, [%1]", []asm.Binding{r, m}}, {"ldr %0, %1!", []asm.Binding{r, m}}, {"ldr %0, %1, #8", []asm.Binding{r, m}}, {"ldr %0, [%w1]", []asm.Binding{r, r}},
		{"ldr %0, [%1]", []asm.Binding{r, wide}}, {"b %0", []asm.Binding{r}}, {"bl %0", []asm.Binding{unknown}}, {"adr x0, %l0", []asm.Binding{label}},
		{"mov %y0, x1", []asm.Binding{r}}, {"mov %d0, x1", []asm.Binding{fixed}}, {"mov x%0, x1", []asm.Binding{r}}, {"mov %0foo, x1", []asm.Binding{r}},
		{"nop%0", []asm.Binding{unknown}}, {"%0", []asm.Binding{r}}, {"%0:", []asm.Binding{r}}, {"mov %w0, #1", []asm.Binding{five}},
		{"mov x0, %w0", []asm.Binding{unknown}}, {"nop\n.pushsection .d\n.quad %c0\n.popsection", []asm.Binding{unknown}},
		{"nop\n.pushsection .d\n.quad %l0\n.popsection", []asm.Binding{label}}, {".globl %0", []asm.Binding{five}},
		{"mov %0, x1", []asm.Binding{vec}}, {"mov %x0, x1", []asm.Binding{vec}}, {"fadd %d0, d1, d2", []asm.Binding{{Class: asm.InRegister, Bits: 64, File: asm.General}}},
		{"mov %0, x1", []asm.Binding{{Class: asm.InRegister, Bits: 64, File: asm.Tile}}}, {"mov %0, x1", []asm.Binding{{Class: asm.InRegister, Bits: 64, Same: 1}}},
		{"mov %0, x1", []asm.Binding{{Class: asm.InRegister, Bits: 64, Same: 9}}}, {"mov x1, %1", []asm.Binding{m, tied}}, {"mov x1, %1", []asm.Binding{vec, tied}},
	} {
		if got, err := form(c.text, c.bound); err == nil {
			t.Errorf("%s with %+v is read: %s", c.text, c.bound, got)
		}
	}
}

// tee is the small table, and keeps the last Form that it takes.
type tee struct{ last *asm.Form }

func (t tee) Effects(f asm.Form) (asm.Effects, error) {
	e, err := small{}.Effects(f)
	if err == nil {
		*t.last = f
	}
	return e, err
}

func TestAddressOfSymbol(t *testing.T) {
	x0 := asm.RegUse{Reg: reg.X0, Bits: 64}
	foo := asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: "foo"}}
	for _, c := range []struct {
		text string
		os   asm.OS
		want []asm.Move
	}{
		{"adrp x0, foo\nadd x0, x0, :lo12:foo", asm.Linux, []asm.Move{{To: x0, From: foo}}},
		{"adrp x1, foo@PAGE\nadd x0, x1, foo@PAGEOFF", asm.Darwin, []asm.Move{{To: x0, From: foo}}},
		{"adrp x1, :got:foo\nldr x0, [x1, #:got_lo12:foo]", asm.Linux, []asm.Move{{To: x0, From: foo}}},
		{"adr x0, foo", asm.Linux, []asm.Move{{To: x0, From: foo}}},
		{"ldr x0, =foo", asm.Linux, []asm.Move{{To: x0, From: foo}}},
		{"ldr x0, =-5", asm.Linux, []asm.Move{{To: x0, From: asm.Expr{Kind: asm.ExprConst, Const: -5}}}},
		{"ldr w0, =-5", asm.Linux, []asm.Move{{To: x0, From: asm.Expr{Kind: asm.ExprConst, Const: 1<<32 - 5}}}},
		{"adrp x0, foo", asm.Linux, nil},
		{"add x0, x0, :lo12:foo", asm.Linux, nil},
		{"adrp x0, foo\nadd x0, x0, :lo12:bar", asm.Linux, nil},
		{"adrp x0, foo\nmov x0, #1\nadd x0, x0, :lo12:foo", asm.Linux, nil},
		{"adrp x0, foo\n1: add x0, x0, :lo12:foo", asm.Linux, nil},
		{"adrp x0, foo\nbl bar\nadd x0, x0, :lo12:foo", asm.Linux, nil},
		{"adrp x0, :got:foo\nadd x0, x0, :lo12:foo", asm.Linux, nil},
	} {
		p := read(t, c.text, c.os)
		if got := p.Insts[len(p.Insts)-1].Effects.Moves; len(got)+len(c.want) > 0 && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.text, got, c.want)
		}
	}
	p := read(t, "adrp x1, foo+8\nldr x0, [x1, :lo12:foo+8]", asm.Linux)
	e := p.Insts[1].Effects
	if e.Memory[0].Mem != (asm.Mem{Symbol: "foo", Disp: 8}) || !reflect.DeepEqual(e.Reads, []asm.RegUse{{Reg: reg.X0 + 1, Bits: 64}}) {
		t.Errorf("%+v", e)
	}
	if p := read(t, "ldr x0, [x1, :lo12:foo]", asm.Linux); !p.Insts[0].Effects.Memory[0].Mem.Unknown {
		t.Error("the address is said to be known")
	}
}

// wrong is a table that says something else about the step of an address than the text.
type wrong struct{ effects asm.Effects }

func (w wrong) Effects(asm.Form) (asm.Effects, error) { return w.effects, nil }

func TestStepOfTheTable(t *testing.T) {
	x1 := asm.RegUse{Reg: reg.X0 + 1, Bits: 64}
	step := func(n, disp int64) asm.Effects {
		return asm.Effects{Writes: []asm.RegUse{x1}, Moves: []asm.Move{{To: x1, From: asm.Expr{Kind: asm.ExprReg, Reg: x1.Reg, Const: n}}},
			Memory: []asm.Access{{Mem: asm.Mem{Base: x1.Reg, Disp: disp}, Bytes: 8, Read: true}}}
	}
	for _, c := range []struct {
		text    string
		effects asm.Effects
		ok      bool
	}{
		{"ldr x0, [x1], #8", step(8, 0), true}, {"ldr x0, [x1], #8", step(8, 8), false}, {"ldr x0, [x1], #8", step(0, 0), false},
		{"ldr x0, [x1, #8]!", step(8, 8), true}, {"ldr x0, [x1, #8]!", step(8, 0), false}, {"ldr x0, [x1], #8", asm.Effects{}, false},
		{"ldr x0, [x1], x2", step(0, 0), false}, {"ldr x0, [x1], x2", asm.Effects{Writes: []asm.RegUse{x1}}, true},
		{"ldr x0, [sp], #16", asm.Effects{Stack: 16}, true}, {"ldr x0, [sp], #16", asm.Effects{Stack: -16}, false}, {"ldr x0, [sp], #16", asm.Effects{}, false},
	} {
		if _, err := New(wrong{c.effects}).Read(source(c.text, asm.Linux)); (err == nil) != c.ok {
			t.Errorf("%s with %+v: %v", c.text, c.effects, err)
		}
	}
}

func TestNames(t *testing.T) {
	r := New(small{})
	for of := reg.X0; of <= reg.ZT0; of++ {
		name := r.RegName(of)
		if back, ok := r.Lookup(name); !ok || back.Reg != of || back.Low != 0 {
			t.Errorf("%d is %s, which is %+v", of, name, back)
		}
	}
	for name, want := range map[string]asm.RegUse{
		"W3": {Reg: reg.X0 + 3, Bits: 32}, "lr": {Reg: reg.X30, Bits: 64}, "fp": {Reg: reg.X0 + 29, Bits: 64}, "ip1": {Reg: reg.X0 + 17, Bits: 64},
		"b1": {Reg: reg.Z0 + 1, Bits: 8}, "h1": {Reg: reg.Z0 + 1, Bits: 16}, "s1": {Reg: reg.Z0 + 1, Bits: 32}, "d31": {Reg: reg.Z0 + 31, Bits: 64},
		"q1": {Reg: reg.Z0 + 1, Bits: 128}, "v1": {Reg: reg.Z0 + 1, Bits: 128}, "v1.8b": {Reg: reg.Z0 + 1, Bits: 64}, "pn8": {Reg: reg.P0 + 8, Bits: 256},
		"wzr": {Reg: reg.XZR, Bits: 32}, "wsp": {Reg: reg.SP, Bits: 32},
	} {
		if got, ok := r.Lookup(name); !ok || got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	for _, name := range []string{"", "x", "x31", "w31", "x01", "x-1", "v32", "p16", "za16", "cc", "memory", "x0.8b", "v0.", "v0.s", "rax", "zah", "za1hv.b"} {
		if got, ok := r.Lookup(name); ok {
			t.Errorf("%q is %+v", name, got)
		}
	}
}

// FuzzRead: no text makes the reader panic or run on, and what it returns fits together.
func FuzzRead(f *testing.F) {
	file, err := os.ReadFile("testdata/accepted.s")
	if err != nil {
		f.Fatal(err)
	}
	for _, line := range lines(string(file)) {
		f.Add(line, uint8(1))
	}
	for _, text := range []string{
		"1: ldxr %w0, %2\nadd %w0, %w0, %w1\nstlxr %w3, %w0, %2\ncbnz %w3, 1b", ".rept 3\n.if 1\nnop\n.endif\n.endr", "a = 1\n.set b, a+1\nmov x0, #b", "nop %% nop ; x",
		".pushsection .rodata\n1: .word 1b - .\n.popsection\nadr x0, 1b", ".macro a\n.endm", "add %0.4s, %1.4s, %2.s[1]", "ld1 {%0.16b-%1.16b}, [%2], #32", "b %l5", "mov x0, #%4%4",
	} {
		f.Add(text, uint8(2))
	}
	bound := []asm.Binding{{Class: asm.InRegister, Bits: 64}, {Class: asm.InRegister}, {Class: asm.InMemory, Bits: 32}, {Class: asm.InRegister, Bits: 32, Reg: reg.X0 + 3},
		{Class: asm.Immediate, Known: true, Value: 7}, {Class: asm.JumpLabel}, {Class: asm.Immediate}}
	f.Fuzz(func(t *testing.T, text string, os uint8) {
		s := source(text, asm.OS(os%3+1), bound...)
		for _, table := range []asm.Table{small{}, recorder{new(asm.Form)}} {
			p, err := New(table).Read(s)
			if err != nil {
				if e := new(asm.Error); !errors.As(err, &e) || p != nil {
					t.Fatalf("%T %v", err, p)
				}
				continue
			}
			for name, at := range p.Labels {
				if at < 0 || at > len(p.Insts) {
					t.Fatalf("label %s at %d of %d", name, at, len(p.Insts))
				}
			}
		}
	})
}
