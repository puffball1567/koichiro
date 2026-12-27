package x86

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func TestRegisters(t *testing.T) {
	r := New(nil)
	for name, want := range map[string]asm.RegUse{
		"rax": {Reg: reg.RAX, Bits: 64}, "%EAX": {Reg: reg.RAX, Bits: 32}, "ah": {Reg: reg.RAX, Low: 8, Bits: 8},
		"spl": {Reg: reg.RSP, Bits: 8}, "bh": {Reg: reg.RBX, Low: 8, Bits: 8}, "di": {Reg: reg.RDI, Bits: 16},
		"r8b": {Reg: reg.R8, Bits: 8}, "r31d": {Reg: reg.R31, Bits: 32}, "xmm0": {Reg: reg.ZMM0, Bits: 128},
		"ymm31": {Reg: reg.ZMM0 + 31, Bits: 256}, "zmm15": {Reg: reg.ZMM0 + 15, Bits: 512}, "k7": {Reg: reg.K0 + 7, Bits: 64},
		"tmm7": {Reg: reg.TMM0 + 7, Bits: 8192}, "st": {Reg: reg.ST0, Bits: 80}, "st(3)": {Reg: reg.ST0 + 3, Bits: 80},
		"mm2": {Reg: reg.ST0 + 2, Bits: 64}, "fs": {Reg: reg.FS, Bits: 16}, "ds": {Reg: reg.Other, Bits: 16},
		"cr3": {Reg: reg.Other, Bits: 64}, "dr7": {Reg: reg.Other, Bits: 64}, "bnd3": {Reg: reg.Other, Bits: 128},
		"rip": {Reg: reg.RIP, Bits: 64},
	} {
		if got, ok := r.Lookup(name); !ok || got != want {
			t.Errorf("%s: %v %v, want %v", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "%", "memory", "cc", "r32", "xmm32", "r8l", "k8", "st(8)", "%%rax"} {
		if got, ok := r.Lookup(name); ok {
			t.Errorf("%q is no register: %v", name, got)
		}
	}
	seen := map[string]bool{}
	for i := asm.Reg(1); i <= reg.Last; i++ {
		name := r.RegName(i)
		if name == "" || seen[name] {
			t.Errorf("register %d: name %q", i, name)
		}
		seen[name] = true
		if u, ok := r.Lookup(name); i != reg.Other && (!ok || u.Reg != i || u.Low != 0) {
			t.Errorf("%s: %v %v", name, u, ok)
		}
	}
	if r.RegName(reg.Last+1) != "" || r.RegName(0) != "" || r.RegName(asm.BoundReg(3)) != "%3" {
		t.Error("names of what is no register")
	}
	if len(names) != 321 {
		t.Error("names of registers: ", len(names))
	}
}

// str writes operands in one spelling for all syntaxes.
func str(ops []asm.Operand) string {
	var out []string
	r := New(nil)
	name := func(u asm.RegUse) string {
		if n, ok := spelled[part{u.Reg, u.Low, u.Bits}]; ok {
			return n
		}
		return fmt.Sprintf("%s:%d+%d", r.RegName(u.Reg), u.Low, u.Bits)
	}
	mem := func(m asm.Mem) string {
		var s []string
		if m.Bound > 0 {
			s = append(s, fmt.Sprintf("%%%d", m.Bound-1))
		}
		if m.Symbol != "" {
			s = append(s, show(m.Symbol))
		}
		if m.Base != 0 {
			s = append(s, r.RegName(m.Base))
		}
		if m.Index != 0 {
			s = append(s, fmt.Sprintf("%s*%d", r.RegName(m.Index), m.Scale))
		}
		if m.Disp != 0 || len(s) == 0 {
			s = append(s, fmt.Sprint(m.Disp))
		}
		text := "[" + strings.Join(s, "+") + "]"
		if m.Segment != 0 {
			text = r.RegName(m.Segment) + ":" + text
		}
		if m.Unknown {
			text += "?"
		}
		return text
	}
	for _, o := range ops {
		s := ""
		switch o.Kind {
		case asm.OperandReg:
			s = name(o.Reg)
			if n, ok := spelled[part{o.Reg.Reg, o.Reg.Low, o.Reg.Bits}]; o.Name != n && ok && o.Name != "st(0)" {
				s += "=" + o.Name
			} else if o.Reg.Reg == reg.Other {
				s = o.Name
			}
		case asm.OperandMem:
			s = mem(o.Mem)
			if o.Bits != 0 {
				s = fmt.Sprintf("%d", o.Bits) + s
			}
		case asm.OperandImm:
			s = fmt.Sprintf("$%d", o.Imm)
			if o.Symbol != "" {
				s = fmt.Sprintf("$%s+%d", show(o.Symbol), o.Imm)
			}
		case asm.OperandTarget:
			switch {
			case o.Dest.Mem != nil:
				s = "->*" + mem(*o.Dest.Mem)
			case o.Dest.Reg != 0:
				s = "->*" + r.RegName(o.Dest.Reg)
			case o.Dest.Bound != 0:
				s = fmt.Sprintf("->%%l%d", o.Dest.Bound-1)
			default:
				s = "->" + show(o.Dest.Symbol)
			}
		case asm.OperandOther:
			s = "{" + o.Name + "}"
		}
		if o.Broadcast {
			s += "{1toN}"
		}
		if o.Mask != 0 {
			s += "{" + r.RegName(o.Mask) + "}"
		}
		if o.Zeroing {
			s += "{z}"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func strForm(f asm.Form) string {
	return strings.TrimSpace(strings.Join(append(append([]string(nil), f.Prefixes...), f.Mnemonic), " ") + " " + str(f.Operands))
}

var testBound = []asm.Binding{
	{Class: asm.InRegister, Bits: 64},
	{Class: asm.InMemory, Bits: 32},
	{Class: asm.Immediate, Bits: 32, Known: true, Value: -5},
	{Class: asm.Immediate, Bits: 64},
	{Class: asm.JumpLabel},
	{Class: asm.InRegister, Bits: 32, Reg: reg.RAX},
	{Class: asm.InRegister, Bits: 32, Reg: reg.ZMM0 + 4},
	{Class: asm.InRegister, Bits: 64, Reg: reg.K0 + 2},
	{Class: asm.InMemory, Bits: 640},
	{Class: asm.Immediate, Bits: 32, Known: true, Value: 4},
	{Class: asm.InRegister, Bits: 32, File: asm.General, Same: 1},
	{Class: asm.InMemory, Bits: 32, Same: 2},
	{Class: asm.InRegister, Bits: 64, File: asm.Vector},
}

func TestFiles(t *testing.T) {
	bound := []asm.Binding{
		{Class: asm.InRegister, Bits: 64, File: asm.General},
		{Class: asm.InRegister, Bits: 32, File: asm.Vector},
		{Class: asm.InRegister, Bits: 16, File: asm.Mask},
		{Class: asm.InRegister, Bits: 64, File: asm.X87},
		{Class: asm.InRegister, Bits: 64, File: asm.MMX},
		{Class: asm.InRegister, Bits: 32, File: asm.General, Same: 1},
		{Class: asm.InRegister, Bits: 32, Same: 8},
		{Class: asm.InRegister, Bits: 64, Reg: reg.RCX},
		{Class: asm.InMemory, Bits: 32},
		{Class: asm.InMemory, Bits: 32, Same: 9},
	}
	for _, c := range [][2]string{
		{"mov %5, %0", "mov %0:0+64, %0:0+32"},
		{"mov %6, %7", "mov rcx, ecx"},
		{"mov %5, %9", "mov [%8], %0:0+32"},
		{"mov (%q0), %0", "mov %0:0+64, [%0]"},
		{"vaddps %1, %t1, %g1%{%2%}", "vaddps %1:0+512{%2}, %1:0+256, %1:0+128"},
		{"vpgatherdd (%0,%x1,4), %x1", "vpgatherdd %1:0+128, [%0+%1*4]?"},
		{"fadd %3, %%st", "fadd st, %3:0+80"},
		{"movq %4, %0", "movq %0:0+64, %4:0+64"},
		{"mov %x0, %0", ""}, {"mov %k1, %0", ""}, {"mov (%1), %0", ""}, {"add%z1 $1, %1", ""},
		{"vaddps %1, %1, %1%{%0%}", ""}, {"call *%1", ""},
	} {
		got, err := formOf(template(c[0]), bound)
		if got != c[1] || (err == nil) != (c[1] != "") {
			t.Errorf("%s: %s %v, want %s", c[0], got, err, c[1])
		}
	}
	for _, same := range []int{-1, 1, 3, 2} { // out of range, itself, and another class
		b := []asm.Binding{{Class: asm.InRegister, Bits: 64, Same: same}, {Class: asm.InMemory, Bits: 64}}
		if _, err := formOf(template("push %0"), b); err == nil {
			t.Errorf("Same %d is read", same)
		}
	}
}

func formOf(text string, bound []asm.Binding) (string, error) {
	f, _, err := readForms(text, asm.ATT, bound...)
	if err != nil || len(f) != 1 {
		return "", err
	}
	return strForm(f[0]), nil
}

func TestOperands(t *testing.T) {
	for _, c := range []struct {
		d          asm.Dialect
		text, want string
	}{
		{asm.ATT, "movl $1, %eax", "movl eax, $1"},
		{asm.ATT, "MOVL $1, %EAX", "movl eax, $1"},
		{asm.ATT, "movq 8(%rax,%rbx,4), %rcx", "movq rcx, [rax+rbx*4+8]"},
		{asm.ATT, "movq -8(,%rbx,8), %rcx", "movq rcx, [rbx*8+-8]"},
		{asm.ATT, "mov foo+4(%rip), %eax", "mov eax, [foo+4]"},
		{asm.ATT, "mov 4(%rip), %eax", "mov eax, [rip+4]"},
		{asm.ATT, "mov foo@GOTPCREL(%rip), %rax", "mov rax, [foo@GOTPCREL]"},
		{asm.ATT, "mov %fs:0, %rax", "mov rax, fs:[0]"},
		{asm.ATT, "mov %fs:x@tpoff(%rbx), %rax", "mov rax, fs:[x@tpoff+rbx]"},
		{asm.ATT, "mov %ds:(%rbx), %rax", "mov rax, [rbx]"},
		{asm.ATT, "fs movl (%rbx), %eax", "fs movl eax, fs:[rbx]"},
		{asm.ATT, "mov (%ebx), %rax", "mov rax, [rbx]?"},
		{asm.ATT, "addr32 mov (%rbx), %rax", "addr32 mov rax, [rbx]?"},
		{asm.ATT, "vpgatherdd (%rax,%zmm1,4), %zmm2{%k1}", "vpgatherdd zmm2{k1}, [rax+zmm1*4]?"},
		{asm.ATT, "vaddps (%rax){1to16}, %zmm1, %zmm2{%k3}{z}", "vaddps zmm2{k3}{z}, zmm1, [rax]{1toN}"},
		{asm.ATT, "vaddps {rn-sae}, %zmm3, %zmm1, %zmm2", "vaddps zmm2, zmm1, zmm3, {rn-sae}"},
		{asm.ATT, "{evex} vaddps %xmm1, %xmm2, %xmm3", "evex vaddps xmm3, xmm2, xmm1"},
		{asm.ATT, "{nf} addq %rax, %rbx, %r31", "nf addq r31, rbx, rax"},
		{asm.ATT, "ccmpb {dfv=of, cf} %rdx, %rax", "ccmpb {dfv=of,cf}, rax, rdx"},
		{asm.ATT, "enter $16, $1", "enter $16, $1"},
		{asm.ATT, "lock; addl $1, (%rax)", "lock addl [rax], $1"},
		{asm.ATT, "rep movsb (%rsi), %es:(%rdi)", "rep movsb [rdi], [rsi]"},
		{asm.ATT, "call *%rax", "call ->*rax"},
		{asm.ATT, "call *8(%rax)", "call ->*[rax+8]"},
		{asm.ATT, "call free@PLT", "call ->free"},
		{asm.ATT, "jmp *foo@GOTPCREL(%rip)", "jmp ->*[foo@GOTPCREL]"},
		{asm.ATT, "jne,pt foo", "jne ->foo"},
		{asm.ATT, "notrack jmp *%rax", "notrack jmp ->*rax"},
		{asm.ATT, "fadd %st, %st(3)", "fadd st(3), st"},
		{asm.ATT, "mov %cr0, %rax", "mov rax, cr0"},
		{asm.ATT, "mov $foo+3, %rax", "mov rax, $foo+3"},
		{asm.ATT, "mov $'a', %al", "mov al, $97"},
		{asm.ATT, "mov $'\\n, %al", "mov al, $10"},
		{asm.ATT, "mov $';', %al # x", "mov al, $59"},
		{asm.ATT, "mov $0x10+010+0b11, %al", "mov al, $27"},
		{asm.ATT, "mov $0xffffffffffffffff, %rax", "mov rax, $-1"},
		{asm.ATT, "mov $1+2*3|4, %al", "mov al, $7"},
		{asm.ATT, "mov $~1&7, %al", "mov al, $6"},
		{asm.ATT, "mov $7 % 4, %al", "mov al, $3"},
		{asm.ATT, "mov (5+3)(%rax), %al", "mov al, [rax+8]"},
		{asm.ATT, "mov (foo), %al", "mov al, [foo]"},
		{asm.ATT, ".set N, 3; N2 = N*2; mov $N2, %al", "mov al, $6"},
		{asm.ATT, "xbegin foo", "xbegin ->foo"},

		{asm.ATT, "mov %0, %1", "mov [%1], %0:0+64"},
		{asm.ATT, "mov %b0, 4+%1", "mov [%1+4], %0:0+8"},
		{asm.ATT, "mov %h0, %H1", "mov [%1+8], %0:8+8"},
		{asm.ATT, "mov %%gs:%1, %%eax", "mov eax, gs:[%1]"},
		{asm.ATT, "mov 8(%0,%q5,%c9), %5", "mov eax, [%0+rax*4+8]"},
		{asm.ATT, "mov %a0, %k5", "mov eax, [%0]"},
		{asm.ATT, "mov %c2(%0), %h5", "mov ah, [%0+-5]"},
		{asm.ATT, "mov %c3(%0), %b5", "mov al, [%3+%0]"},
		{asm.ATT, "mov %a3, %b5", "mov al, [%3]"},
		{asm.ATT, "mov %2, %5", "mov eax, $-5"},
		{asm.ATT, "mov $%n2, %5", "mov eax, $5"},
		{asm.ATT, "mov $(%c2+1)*2, %5", "mov eax, $-8"},
		{asm.ATT, "mov %3, %5", "mov eax, $%3+0"},
		{asm.ATT, "mov $%n3, %5", "mov eax, $%n3+0"},
		{asm.ATT, "add%z1 $1, %1", "addl [%1], $1"},
		{asm.ATT, "vaddps %6, %t6, %g6%{%7%}", "vaddps zmm4{k2}, ymm4, xmm4"},
		{asm.ATT, "vaddps %x0, %t0, %g0%{%0%}", "vaddps %0:0+512{%0}, %0:0+256, %0:0+128"},
		{asm.ATT, "mov %%xmm%c9, %%%V5", "mov rax, xmm4"},
		{asm.ATT, "mov %%%V0, %%rax", "mov rax, %0:0+64"},
		{asm.ATT, "call thunk_%V5", "call ->thunk_rax"},
		{asm.ATT, "jmp %l4", "jmp ->%l4"},
		{asm.ATT, "call *%0", "call ->*%0"},
		{asm.ATT, "call %A0", "call ->*%0"},
		{asm.ATT, "call *%1", "call ->*[%1]"},
		{asm.ATT, "call %P3", "call ->%3"},
		{asm.ATT, "vpgatherdd (%0,%x0,4), %%xmm1", "vpgatherdd xmm1, [%0+%0*4]?"},
		{asm.ATT, ".intel_syntax noprefix; mov eax, [%0+4]; .att_syntax", "mov eax, [%0+4]"},
		{asm.ATT, ".intel_syntax; mov %%eax, [%%rbx]", "mov eax, [rbx]"},

		{asm.Intel, "mov eax, 1", "mov eax, $1"},
		{asm.Intel, "mov %rax, [%rbx]", "mov rax, [rbx]"},
		{asm.Intel, "mov rcx, QWORD PTR [rax+rbx*4+8]", "mov rcx, 64[rax+rbx*4+8]"},
		{asm.Intel, "mov rcx, [8+4*rbx+rax-16]", "mov rcx, [rax+rbx*4+-8]"},
		{asm.Intel, "mov rcx, 8[rax][rbx*2]", "mov rcx, [rax+rbx*2+8]"},
		{asm.Intel, "lea rcx, [rax+rax*4]", "lea rcx, [rax+rax*4]"},
		{asm.Intel, "lea rcx, [rax*5]", "lea rcx, [rax+rax*4]"},
		{asm.Intel, "lea rcx, [rax+rsp]", "lea rcx, [rsp+rax*1]"},
		{asm.Intel, "mov eax, foo", "mov eax, [foo]"},
		{asm.Intel, "mov eax, foo[rip+4]", "mov eax, [foo+4]"},
		{asm.Intel, "mov eax, [rip+foo]", "mov eax, [foo]"},
		{asm.Intel, "mov rax, offset foo+4", "mov rax, $foo+4"},
		{asm.Intel, "mov rax, OFFSET FLAT:foo", "mov rax, $foo+0"},
		{asm.Intel, "mov eax, fs:0", "mov eax, fs:[0]"},
		{asm.Intel, "mov eax, dword ptr gs:[rax]", "mov eax, 32gs:[rax]"},
		{asm.Intel, "mov eax, [fs:8]", "mov eax, fs:[8]"},
		{asm.Intel, "mov eax, ds:5", "mov eax, [5]"},
		{asm.Intel, "call [rax]", "call ->*[rax]"},
		{asm.Intel, "call rax", "call ->*rax"},
		{asm.Intel, "call foo", "call ->foo"},
		{asm.Intel, "jmp qword ptr foo[rip]", "jmp ->*[foo]"},
		{asm.Intel, "vaddpd zmm1{k1}{z}, zmm2, qword ptr [rax]{1to8}", "vaddpd zmm1{k1}{z}, zmm2, 64[rax]{1toN}"},
		{asm.Intel, "vaddpd zmm1, zmm2, QWORD BCST [rax]", "vaddpd zmm1, zmm2, 64[rax]{1toN}"},
		{asm.Intel, "vaddps zmm2, zmm1, zmm3, {rn-sae}", "vaddps zmm2, zmm1, zmm3, {rn-sae}"},
		{asm.Intel, "vpgatherdd zmm2{k1}, [zmm1*4+rax]", "vpgatherdd zmm2{k1}, [rax+zmm1*4]?"},
		{asm.Intel, "vpgatherdd zmm2{k1}, [rax+zmm1]", "vpgatherdd zmm2{k1}, [rax+zmm1*1]?"},
		{asm.Intel, "fadd st(1), st", "fadd st(1), st"},
		{asm.Intel, "mov eax, 1 or 6 and 3", "mov eax, $3"},
		{asm.Intel, "mov eax, not 1 and 7", "mov eax, $6"},
		{asm.Intel, "mov eax, %1", "mov eax, 32[%1]"},
		{asm.Intel, "mov rax, %q1", "mov rax, 64[%1]"},
		{asm.Intel, "inc qword ptr %1", "inc 64[%1]"},
		{asm.Intel, "mov rax, dword ptr %8", "mov rax, 32[%8]"},
		{asm.Intel, "mov rax, [%0+%q5*8+%c3]", "mov rax, [%3+%0+rax*8]"},
		{asm.Intel, "mov %5, %2", "mov eax, $-5"},
		{asm.Intel, "mov %5, %3", "mov eax, $%3+0"},
		{asm.Intel, "add%z1 %1, 1", "add 32[%1], $1"},
		{asm.Intel, "call %1", "call ->*[%1]"},
		{asm.Intel, "jmp %l4", "jmp ->%l4"},
		{asm.Intel, ".att_syntax; movl $5, (%%rax); .intel_syntax noprefix", "movl [rax], $5"},

		{asm.MASM, "__asm mov EAX, 0FFh", "mov eax, $255"},
		{asm.MASM, "mov eax, 101b ; comment", "mov eax, $5"},
		{asm.MASM, "mov eax, 'a' // comment", "mov eax, $97"},
		{asm.MASM, "mov eax, 0x1f", "mov eax, $31"},
		{asm.MASM, "mov eax, %1", "mov eax, 32[%1]"},
		{asm.MASM, "mov al, byte ptr %1[rcx+1]", "mov al, 8[%1+rcx+1]"},
		{asm.MASM, "mov al, [%1]", "mov al, 32[%1]"},
		{asm.MASM, "call %1", "call ->*[%1]"},
		{asm.MASM, "jmp short foo", "jmp ->foo"},
		{asm.MASM, "mov rax, gs:[30h]", "mov rax, gs:[48]"},
		{asm.MASM, "mov xmm0, xmmword ptr [rcx]", "mov xmm0, 128[rcx]"},
	} {
		text := c.text
		if c.d != asm.ATT || strings.Contains(text, "%0") && !strings.Contains(text, "%0:") || hasOperand(text) {
			if !strings.HasPrefix(text, "mov %rax") {
				text = template(text)
			}
		}
		f, _, err := readForms(text, c.d, testBound...)
		if err != nil || len(f) != 1 {
			t.Errorf("%s: %v (%d)", c.text, err, len(f))
			continue
		}
		if got := strForm(f[0]); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.text, got, c.want)
		}
	}
}

// hasOperand tells a template from plain text: a digit after %, or after one letter that starts no register name.
func hasOperand(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		if s[i+1] == '%' || isDigit(s[i+1]) || i+2 < len(s) && isLetter(s[i+1]) && isDigit(s[i+2]) && !strings.Contains("kr", s[i+1:i+2]) {
			return true
		}
	}
	return false
}

func TestRefused(t *testing.T) {
	for _, c := range []struct {
		d          asm.Dialect
		text, want string
	}{
		{asm.ATT, ".byte 0x90", "bytes"},
		{asm.ATT, "nop; .long 5", "bytes"},
		{asm.ATT, ".skip 5", "bytes"},
		{asm.ATT, ".balign 16, 0xcc", "bytes"},
		{asm.ATT, ".macro x; nop; .endm", "not supported"},
		{asm.ATT, ".irp x, 1; nop; .endr", "not supported"},
		{asm.ATT, ".include \"x\"", "not supported"},
		{asm.ATT, ".reloc 0, R_X86_64_NONE", "not supported"},
		{asm.ATT, ".code32", "not supported"},
		{asm.ATT, ".ifdef X; .endif", "not supported"},
		{asm.ATT, ".rept 3; nop", "without an end"},
		{asm.ATT, ".rept 100000; .rept 100000; nop; .endr; .endr", "too many"},
		{asm.ATT, ".rept 100000; .rept 100000; .endr; .endr", "too many"},
		{asm.ATT, "1: nop; .pushsection .altinstructions,\"a\"; .long 1b - .; .popsection", "address of 1"},
		{asm.ATT, ".pushsection .fixup,\"ax\"; 2: jmp 1f; .popsection; 1: nop", "more than one section"},
		{asm.ATT, "nop; .pushsection .altinstr_replacement,\"ax\"; nop; .popsection", "more than one section"},
		{asm.ATT, ".pushsection .text; f: ret; .popsection", "another section"},
		{asm.ATT, ".pushsection x,\"a\"; nop; .popsection", "instruction in section x"},
		{asm.ATT, ".pushsection x,\"a\"; .quad foo; .popsection", "address of foo"},
		{asm.ATT, "nop; .subsection 1; nop; .previous", "more than one section"},
		{asm.ATT, "nop; .data", "ends in another section"},
		{asm.ATT, ".popsection", "without"},
		{asm.ATT, ".pushsection .data; x: .long 1", "without"},
		{asm.ATT, ".section .init_array; .quad f; .text", "before or after main"},
		{asm.ATT, ".pushsection .data; x: .long 1; .popsection; jmp x", "jump to another section"},
		{asm.ATT, ".type f, @gnu_indirect_function", "chosen"},
		{asm.ATT, "lock", "prefix without"},
		{asm.ATT, "rep; 1: movsb", "between a prefix"},
		{asm.ATT, "jmp 1f", "no label 1"},
		{asm.ATT, "jmp 1b", "no label 1"},
		{asm.ATT, "a: a: nop", "twice"},
		{asm.ATT, "mov $x, %eax; .set x, 5", "two meanings"},
		{asm.ATT, "/* mov", "without an end"},
		{asm.ATT, "mov 4%1, %%eax", "glued|after the end"},
		{asm.ATT, "mov %1x, %%eax", "glued"},
		{asm.ATT, "mov %1(%%rax), %%eax", "after an operand"},
		{asm.ATT, "mov %1+4, %%eax", "cannot be read"},
		{asm.ATT, "mov %3+4(%%rax), %%eax", "without %"},
		{asm.ATT, "mov %0", ""},
		{asm.ATT, "mov %y0, %%eax", "modifier"},
		{asm.ATT, "mov %c0, %%eax", "modifier"},
		{asm.ATT, "mov %V0, %%eax", "not chosen"},
		{asm.ATT, "mov $%l4, %%eax", "label of the surrounding"},
		{asm.ATT, ".intel_syntax noprefix; mov eax, %1", "other syntax"},
		{asm.ATT, ".intel_syntax noprefix; mov eax, %2", "cannot be read"},
		{asm.ATT, "mov rax, %rbx", "without %"},
		{asm.ATT, "mov %rxx, %rbx", "not known"},
		{asm.ATT, "mov (%rax,%rsp), %rbx", "stack pointer"},
		{asm.ATT, "mov (%rax,%rbx,3), %rbx", "scale"},
		{asm.ATT, "mov (%ax), %rbx", "address from"},
		{asm.ATT, "mov (%rax,%ebx), %rbx", "different sizes"},
		{asm.ATT, "mov 0xfffffffff(%rax), %rbx", "32 bits"},
		{asm.ATT, "mov $a-b, %rbx", "difference"},
		{asm.ATT, "mov $1==1, %rbx", "immediate|comparison"},
		{asm.ATT, "mov $1<<64, %rbx", "shift"},
		{asm.ATT, "mov $5/0, %rbx", "large"},
		{asm.ATT, "mov $08, %rbx", "number"},
		{asm.ATT, "call foo+4", "no name"},
		{asm.ATT, "call 5", "no name"},
		{asm.ATT, "call %rax", "without %|unexpected"},
		{asm.ATT, "call *%eax", "64 bits"},
		{asm.ATT, "ljmp $1, $2", "unexpected|cannot"},
		{asm.ATT, "vaddps %xmm0{z}, %xmm1, %xmm2", "without a mask"},
		{asm.ATT, "vaddps %xmm0{%k0}, %xmm1, %xmm2", "cannot be read"},
		{asm.ATT, "vaddps {foo}, %xmm1, %xmm2", "not known"},
		{asm.ATT, "{foo} nop", "not known"},
		{asm.ATT, "mov ., %eax", "place of an instruction"},
		{asm.Intel, "mov eax, dword [rax]", "without ptr"},
		{asm.Intel, "mov eax, 1+2 shl 3", "disagree"},
		{asm.Intel, "mov eax, 0ffh", "number"},
		{asm.Intel, "mov eax, $5", "cannot be read"},
		{asm.Intel, "mov eax, (rbx)", "outside brackets"},
		{asm.Intel, "mov eax, rbx+4", "outside brackets"},
		{asm.Intel, "mov eax, rbx[4]", "outside brackets"},
		{asm.Intel, "mov eax, [rax+rbx+rcx]", "do not make"},
		{asm.Intel, "mov eax, [rax-rbx]", "difference"},
		{asm.Intel, "mov rcx, [2*(rax+4)]", "no number"},
		{asm.Intel, "mov eax, %c3", "does not say"},
		{asm.Intel, ".intel_syntax; mov eax, 5", "not supported|without %"},
		{asm.Intel, "mov eax, dword ptr 5", "not in memory"},
		{asm.Intel, "jmp far ptr foo", "size|unexpected"},
		{asm.MASM, "mov eax, [5]", "segment"},
		{asm.MASM, "mov eax, 010", "leading zero"},
		{asm.MASM, "mov eax, a.b", "name"},
		{asm.MASM, "_emit 90h", "bytes"},
		{asm.MASM, "db 90h", "bytes"},
		{asm.MASM, "f PROC USES rbx", "more than a label"},
		{asm.MASM, "A: nop\na: nop", "twice"},
	} {
		text := c.text
		if c.d != asm.ATT || hasOperand(text) {
			text = template(text)
		}
		_, _, err := readForms(text, c.d, testBound...)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.text, err)
			}
			continue
		}
		ok := false
		for _, w := range strings.Split(c.want, "|") {
			ok = ok || err != nil && strings.Contains(err.Error(), w)
		}
		if !ok {
			t.Errorf("%s: %v, want %q", c.text, err, c.want)
		}
	}
	_, err := New(&fakeTable{}).Read(asm.Source{Text: "nop\n\n frobnicate %eax", Line: 7, Target: linux, Dialect: asm.ATT})
	if want := "line 9: frobnicate %eax: instruction that is not known"; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
	if _, err := New(nil).Read(asm.Source{Target: asm.Target{Arch: asm.ARM64, OS: asm.Linux}, Dialect: asm.ATT}); err == nil {
		t.Error("text for another architecture")
	}
}

// The time grows with the text and not with its square.
func TestLongText(t *testing.T) {
	const n = 300000
	for name, text := range map[string]string{
		"spaces": strings.Repeat(" ", n), "braces": "{" + strings.Repeat("}", n), "labels": strings.Repeat("a:", n),
		"brackets": "mov $" + strings.Repeat("(", n), "sum": "mov $" + strings.Repeat("1+", n) + "1, %eax",
		"blocks":   ".rept 100000\n.rept 1\n" + strings.Repeat(".endr\n.rept 1\n", n/20) + ".endr\n.endr",
		"operands": strings.Repeat("%"+asm.Placeholder(0, "V"), n/10), "commas": "mov " + strings.Repeat(",", n),
	} {
		for _, d := range []asm.Dialect{asm.ATT, asm.Intel, asm.MASM} {
			start := time.Now()
			readForms(text, d, testBound...)
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("%s: %v", name, took)
			}
		}
	}
	var labels strings.Builder
	for i := 0; i < maxStatements-1; i++ {
		fmt.Fprintf(&labels, "a%d:\n", i)
	}
	if _, p, err := readForms(labels.String(), asm.MASM); err != nil || len(p.Labels) != maxStatements-1 {
		t.Error(err)
	}
}

func TestDarwin(t *testing.T) {
	for os, want := range map[asm.OS]int64{asm.Linux: 2, asm.Darwin: 3} {
		table := &fakeTable{any: true}
		_, err := New(table).Read(asm.Source{Text: "mov $1|1+1, %eax", Dialect: asm.ATT, Target: asm.Target{Arch: asm.X8664, OS: os}})
		if err != nil || table.forms[0].Operands[1].Imm != want {
			t.Errorf("system %d: %v %v", os, table.forms, err)
		}
	}
}

func TestProgram(t *testing.T) {
	for _, c := range []struct {
		d      asm.Dialect
		text   string
		insts  []string // line:mnemonic>destination
		labels map[string]int
	}{
		{asm.ATT, "1: dec %eax\n jne 1b\n jmp 1f\n1:\n", []string{"1:dec", "2:jne>1#1", "3:jmp>1#2"}, map[string]int{"1#1": 0, "1#2": 3}},
		{asm.ATT, "a: .Lb: nop /* x\n y */; nop\n# c ; nop\n / c\n jmp .Lb // c\njmp .",
			[]string{"1:nop", "2:nop", "5:jmp>.Lb", "6:jmp>.#1"}, map[string]int{"a": 0, ".Lb": 0, ".#1": 3}},
		{asm.ATT, ".rept 2\n1: dec %eax; jne 1b\n.endr", []string{"2:dec", "2:jne>1#1", "2:dec", "2:jne>1#2"}, map[string]int{"1#1": 0, "1#2": 2}},
		{asm.ATT, ".if 2 > 1\nnop\n.if 0\nud2\n.else\nret\n.endif\n.elseif 1\nud2\n.endif", []string{"2:nop", "6:ret"}, nil},
		{asm.ATT, ".pushsection .smp_locks,\"a\"\n.balign 4\n.long 671f - .\n.popsection\n671:\n\tlock; incl (%rax)",
			[]string{"6:incl"}, map[string]int{"671#1": 0}},
		{asm.ATT, ".data\nmsg: .ascii \"a;#\\\"b\"\n.quad msg\n.text\n.globl f\n.type f,@function\nf: .cfi_startproc\n.p2align 4,,15\nlea msg(%rip), %rsi\nret\n.size f, .-f\n.section .note.GNU-stack,\"\",@progbits",
			[]string{"9:lea", "10:ret"}, map[string]int{"f": 0}},
		{asm.MASM, "__asm {\n mov eax, 1 ; one\n Top: dec eax\n jne TOP\n}", []string{"2:mov", "3:dec", "4:jne>Top"}, map[string]int{"Top": 1}},
		{asm.MASM, "__asm mov eax, 1 __asm inc eax", []string{"1:mov", "1:inc"}, nil},
		{asm.MASM, ".data\nx dd 1, 2 dup(?)\n.code\nf PROC\n@@: jmp @b\n ret\nf ENDP\nEND", []string{"5:jmp>@@#1", "6:ret"}, map[string]int{"f": 0, "@@#1": 0}},
	} {
		p, err := New(&fakeTable{}).Read(asm.Source{Text: c.text, Line: 1, Target: linux, Dialect: c.d})
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		var got []string
		for _, i := range p.Insts {
			s := fmt.Sprintf("%d:%s", i.Line, i.Mnemonic)
			if i.Effects.Dest.Symbol != "" {
				s += ">" + i.Effects.Dest.Symbol
			}
			got = append(got, s)
		}
		if !reflect.DeepEqual(got, c.insts) || c.labels != nil && !reflect.DeepEqual(p.Labels, c.labels) {
			t.Errorf("%s:\n%v %v", c.text, got, p.Labels)
		}
		if strings.Contains(c.text, "globl f") && !p.Global["f"] {
			t.Error("f is not global")
		}
	}
}
