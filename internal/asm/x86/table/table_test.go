package table

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// parse reads "prefix mnemonic operand, operand" with the destination first: registers, numbers, $symbol,
// >label, and dword[base+index*scale+disp] for memory, with {k1}, {z} and {1to} after an operand. A
// register %0r64 is one that is not known.
func parse(t *testing.T, d asm.Dialect, text string) asm.Form {
	t.Helper()
	f := asm.Form{Line: 1, Text: text, Dialect: d}
	head, rest, _ := strings.Cut(text, " ")
	for prefixes[strings.Trim(head, "{}")] {
		f.Prefixes = append(f.Prefixes, head)
		head, rest, _ = strings.Cut(rest, " ")
	}
	f.Mnemonic = head
	for _, s := range strings.Split(rest, ",") {
		if s = strings.TrimSpace(s); s != "" {
			f.Operands = append(f.Operands, parseText(t, s))
		}
	}
	return f
}

var prefixes = set("lock rep repe repne repz repnz nf data16 notrack fs {nf} {evex} {vex} bnd")

func registerOf(t *testing.T, s string) asm.RegUse {
	t.Helper()
	if n, size, ok := strings.Cut(strings.TrimPrefix(s, "%"), "r"); ok && s[0] == '%' {
		i, _ := strconv.Atoi(n)
		bits, _ := strconv.Atoi(size)
		return asm.RegUse{Reg: asm.BoundReg(i), Bits: bits}
	}
	if s == "rip" {
		return asm.RegUse{Reg: reg.RIP, Bits: 64}
	}
	if u, ok := lookup(s); ok {
		return u
	}
	for prefix, first := range map[string]asm.RegUse{"xmm": {Reg: reg.ZMM0, Bits: 128}, "ymm": {Reg: reg.ZMM0, Bits: 256},
		"zmm": {Reg: reg.ZMM0, Bits: 512}, "mm": {Reg: reg.ST0, Bits: 64}, "tmm": {Reg: reg.TMM0, Bits: tileBits}, "k": {Reg: reg.K0, Bits: 64}} {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, prefix)); err == nil && strings.HasPrefix(s, prefix) {
			first.Reg += asm.Reg(n)
			return first
		}
	}
	digits := strings.TrimRight(strings.TrimPrefix(s, "r"), "dwb")
	if n, err := strconv.Atoi(digits); err == nil && s[0] == 'r' && n >= 8 && n < 32 {
		return asm.RegUse{Reg: reg.R8 + asm.Reg(n-8), Bits: map[string]int{"": 64, "d": 32, "w": 16, "b": 8}[s[1+len(digits):]]}
	}
	t.Fatalf("no register %q", s)
	return asm.RegUse{}
}

func parseText(t *testing.T, s string) asm.Operand {
	t.Helper()
	s, rest, qualified := strings.Cut(s, "{")
	var o asm.Operand
	if qualified {
		if s == "" {
			return asm.Operand{Kind: asm.OperandOther, Name: "{" + rest}
		}
		for _, q := range strings.Split(rest, "{") {
			switch q = strings.TrimSuffix(q, "}"); q {
			case "z":
				o.Zeroing = true
			case "1to":
				o.Broadcast = true
			default:
				o.Mask = registerOf(t, q).Reg
			}
		}
	}
	word, address, isMemory := strings.Cut(strings.TrimSuffix(s, "]"), "[")
	switch {
	case isMemory:
		o.Kind = asm.OperandMem
		o.Bits = map[string]int{"byte": 8, "word": 16, "dword": 32, "qword": 64, "tbyte": 80, "xmmword": 128, "ymmword": 256, "zmmword": 512}[word]
		if segment, rest, ok := strings.Cut(address, ":"); ok {
			o.Mem.Segment, address = registerOf(t, segment).Reg, rest
		}
		for _, part := range strings.Split(strings.ReplaceAll(address, "-", "+-"), "+") {
			r, scale, scaled := strings.Cut(part, "*")
			if n, err := strconv.ParseInt(part, 10, 64); err == nil {
				o.Mem.Disp = n
			} else if scaled {
				o.Mem.Index = registerOf(t, r).Reg
				o.Mem.Scale, _ = strconv.Atoi(scale)
			} else {
				o.Mem.Base = registerOf(t, r).Reg
			}
		}
	case s[0] == '$':
		o.Kind, o.Symbol = asm.OperandImm, s[1:]
	case s[0] == '>':
		o.Kind, o.Dest = asm.OperandTarget, asm.Dest{Symbol: s[1:]}
	default:
		if n, err := strconv.ParseInt(s, 0, 64); err == nil {
			o.Kind, o.Imm = asm.OperandImm, n
			break
		}
		o.Kind, o.Name = asm.OperandReg, s
		switch s {
		case "cr0", "ds", "dr7":
			o.Reg = asm.RegUse{Reg: reg.Other, Bits: 64}
		default:
			o.Reg = registerOf(t, s)
		}
	}
	return o
}

func show(e asm.Effects) string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	list := func(name string, uses []asm.RegUse) {
		var s []string
		for i := 0; i < len(uses); i++ {
			first := i
			for i+1 < len(uses) && uses[i+1].Reg == uses[i].Reg+1 && uses[i+1].Bits == uses[i].Bits && uses[i].Bits >= 80 {
				i++
			}
			if i < first+3 {
				i = first
			}
			if first < i {
				s = append(s, showUse(uses[first])+".."+showUse(uses[i]))
			} else {
				s = append(s, showUse(uses[i]))
			}
		}
		if s != nil {
			add("%s %s", name, strings.Join(s, " "))
		}
	}
	list("reads", e.Reads)
	if e.Addressing != nil {
		var s []string
		for _, r := range e.Addressing {
			s = append(s, registerName(r))
		}
		add("by %s", strings.Join(s, " "))
	}
	list("writes", e.Writes)
	for _, a := range e.Memory {
		s := map[[2]bool]string{{true, false}: "loads", {false, true}: "stores", {true, true}: "updates"}[[2]bool{a.Read, a.Write}]
		if a.Maybe {
			s = "maybe " + s
		}
		add("%s %d at %s", s, a.Bytes, showMem(a.Mem))
		for _, p := range a.Stored {
			out[len(out)-1] += fmt.Sprintf(" of %d from %s", p.Bytes, showExpr(p.From))
		}
	}
	for _, m := range e.Moves {
		s := ""
		if m.Maybe {
			s = " maybe"
		}
		add("%s =%s %s", showUse(m.To), s, showExpr(m.From))
	}
	if e.ReadsFlags {
		add("reads flags")
	}
	if e.WritesFlags {
		add("writes flags")
	}
	if e.Stack != 0 {
		add("stack %+d", e.Stack)
	}
	if e.Flow != asm.Next {
		add("%s", map[asm.Flow]string{asm.Jump: "jump", asm.Branch: "branch", asm.Call: "call", asm.Return: "return", asm.Stop: "stop", asm.Syscall: "syscall", asm.Transfer: "transfer"}[e.Flow])
	}
	if e.Dest.Symbol != "" {
		add("to %s", e.Dest.Symbol)
	}
	if e.Dest.Reg != asm.NoReg {
		add("to %s", registerName(e.Dest.Reg))
	}
	if e.Dest.Mem != nil {
		add("to what is at %s", showMem(*e.Dest.Mem))
	}
	if e.System {
		add("system")
	}
	return strings.Join(out, "; ")
}

func registerName(r asm.Reg) string {
	if n, ok := r.Bound(); ok {
		return fmt.Sprintf("%%%d", n)
	}
	switch {
	case between(r, reg.RAX, 8):
		return []string{"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi"}[r-reg.RAX]
	case between(r, reg.R8, 24):
		return fmt.Sprintf("r%d", 8+r-reg.R8)
	case between(r, reg.ZMM0, 32):
		return fmt.Sprintf("zmm%d", r-reg.ZMM0)
	case between(r, reg.K0, 8):
		return fmt.Sprintf("k%d", r-reg.K0)
	case between(r, reg.TMM0, 8):
		return fmt.Sprintf("tmm%d", r-reg.TMM0)
	case between(r, reg.ST0, 8):
		return fmt.Sprintf("st%d", r-reg.ST0)
	}
	return map[asm.Reg]string{reg.RIP: "rip", reg.FS: "fs", reg.GS: "gs", reg.Other: "other"}[r]
}

func showUse(u asm.RegUse) string {
	s := registerName(u.Reg)
	if u == whole(u.Reg) {
		return s
	}
	if u.Low != 0 {
		return fmt.Sprintf("%s<%d+%d>", s, u.Low, u.Bits)
	}
	return fmt.Sprintf("%s<%d>", s, u.Bits)
}

func showMem(m asm.Mem) string {
	var s []string
	if m.Symbol != "" {
		s = append(s, m.Symbol)
	}
	if m.Base != asm.NoReg {
		s = append(s, registerName(m.Base))
	}
	if m.Index != asm.NoReg {
		s = append(s, fmt.Sprintf("%s*%d", registerName(m.Index), m.Scale))
	}
	if m.Disp != 0 {
		s = append(s, strconv.FormatInt(m.Disp, 10))
	}
	out := "[" + strings.Join(s, "+") + "]"
	if m.Segment != asm.NoReg {
		out = registerName(m.Segment) + ":" + out
	}
	if m.Unknown {
		out = "about " + out
	}
	return out
}

func showExpr(e asm.Expr) string {
	switch e.Kind {
	case asm.ExprConst:
		return strconv.FormatInt(e.Const, 10)
	case asm.ExprReg:
		if e.Const != 0 {
			return fmt.Sprintf("%s%+d", registerName(e.Reg), e.Const)
		}
		return registerName(e.Reg)
	case asm.ExprAddress:
		return "address " + showMem(e.Mem)
	case asm.ExprLoad:
		return "what is at " + showMem(e.Mem)
	}
	return "?"
}

func TestEffects(t *testing.T) {
	for _, c := range []struct {
		dialect asm.Dialect
		text    string
		want    string
	}{
		// Moves of whole registers, parts and constants.
		{asm.Intel, "mov rax, rbx", "reads rbx; writes rax; rax = rbx"},
		{asm.Intel, "mov eax, ebx", "reads rbx<32>; writes rax; rax<32> = rbx"},
		{asm.Intel, "mov ax, bx", "reads rbx<16>; writes rax<16>; rax<16> = rbx"},
		{asm.Intel, "mov ah, bl", "reads rbx<8>; writes rax<8+8>; rax<8+8> = rbx"},
		{asm.Intel, "mov bl, ah", "reads rax<8+8>; writes rbx<8>"},
		{asm.Intel, "mov rax, -1", "writes rax; rax = -1"},
		{asm.ATT, "movl eax, -1", "writes rax; rax<32> = 4294967295"},
		{asm.ATT, "movabs rax, $table", "writes rax; rax = address [table]"},
		{asm.ATT, "movabs rax, $\u27e80:\u27e9", "writes rax"},
		{asm.ATT, "mov [rdi+8], rsi", "reads rsi rdi; by rdi; stores 8 at [rdi+8] of 8 from rsi"},
		{asm.ATT, "mov [rdi], rdi", "reads rdi; stores 8 at [rdi] of 8 from rdi"},
		{asm.ATT, "movb [rdi], 0", "reads rdi; by rdi; stores 1 at [rdi] of 1 from 0"},
		{asm.ATT, "mov rax, [fs:40]", "reads fs; by fs; writes rax; loads 8 at fs:[40]; rax = what is at fs:[40]"},
		{asm.Intel, "mov eax, dword[rdi+rsi*4]", "reads rdi rsi; by rdi rsi; writes rax; loads 4 at [rdi+rsi*4]; rax<32> = what is at [rdi+rsi*4]"},
		{asm.ATT, "movzbl eax, [rdi]", "reads rdi; by rdi; writes rax; loads 1 at [rdi]; rax<8> = what is at [rdi]"},
		{asm.ATT, "movzwl eax, bx", "reads rbx<16>; writes rax; rax<16> = rbx"},
		{asm.ATT, "movslq rax, ebx", "reads rbx<32>; writes rax; rax<32> = rbx"},
		{asm.ATT, "movsbw ax, [rdi]", "reads rdi; by rdi; writes rax<16>; loads 1 at [rdi]; rax<8> = what is at [rdi]"},
		{asm.ATT, "movq %0r64, %1r64", "reads %1; writes %0; %0 = %1"},
		{asm.ATT, "mov %0r64, [%1r64+8]", "reads %1; by %1; writes %0; loads 8 at [%1+8]; %0 = what is at [%1+8]"},
		{asm.Intel, "lea rax, [rdi+rsi*8-1]", "reads rdi rsi; writes rax; rax = address [rdi+rsi*8+-1]"},
		{asm.Intel, "xchg rax, rbx", "reads rax rbx; writes rax rbx; rax = rbx; rbx = rax"},
		{asm.ATT, "xchg [rdi], rax", "reads rax rdi; by rdi; writes rax; updates 8 at [rdi] of 8 from rax; rax = what is at [rdi]"},
		{asm.Intel, "cmovne rax, rbx", "reads rax rbx; writes rax; rax = maybe rbx; reads flags"},
		{asm.ATT, "cmovzl eax, [rdi]", "reads rax<32> rdi; by rdi; writes rax; loads 4 at [rdi]; rax<32> = maybe what is at [rdi]; reads flags"},
		// Arithmetic with a constant, and the idiom for zero.
		{asm.ATT, "addq rdi, 8", "reads rdi; writes rdi; rdi = rdi+8; writes flags"},
		{asm.ATT, "sub rdi, rsi", "reads rdi rsi; writes rdi; writes flags"},
		{asm.ATT, "dec rcx", "reads rcx; writes rcx; rcx = rcx-1; writes flags"},
		{asm.ATT, "add ecx, 1", "reads rcx<32>; writes rcx; writes flags"},
		{asm.ATT, "xor eax, eax", "writes rax; rax<32> = 0; writes flags"},
		{asm.ATT, "pxor xmm1, xmm1", "writes zmm1<128>; zmm1<128> = 0"},
		{asm.ATT, "vpxor xmm1, xmm2, xmm2", "writes zmm1; zmm1 = 0"},
		{asm.ATT, "sbb eax, eax", "reads rax<32>; writes rax; reads flags; writes flags"},
		{asm.ATT, "nf add rax, rbx, 8", "reads rbx; writes rax; rax = rbx+8"},
		{asm.ATT, "add ax, bx, cx", "reads rbx<16> rcx<16>; writes rax; writes flags"},
		{asm.ATT, "shl eax", "reads rax<32>; writes rax; writes flags"},
		{asm.ATT, "imul eax, 5", "reads rax<32>; writes rax; writes flags"},
		{asm.ATT, "divl ecx", "reads rcx<32> rax<32> rdx<32>; writes rax rdx; writes flags"},
		{asm.ATT, "lock cmpxchgq [rdi], rsi", "reads rsi rax rdi; by rdi; writes rax; updates 8 at [rdi]; rax = maybe what is at [rdi]; writes flags"},
		{asm.ATT, "lock xadd [rdi], eax", "reads rax<32> rdi; by rdi; writes rax; updates 4 at [rdi]; rax<32> = what is at [rdi]; writes flags"},
		{asm.ATT, "btsq [rdi], rsi", "reads rsi rdi; by rdi; updates 8 at about [rdi]; writes flags"},
		{asm.ATT, "btsq [rdi], 3", "reads rdi; by rdi; updates 8 at [rdi]; writes flags"},
		// The stack.
		{asm.ATT, "push rbx", "reads rbx rsp; by rsp; writes rsp; stores 8 at [rsp+-8] of 8 from rbx; rsp = rsp-8; stack -8"},
		{asm.ATT, "pushq 1", "reads rsp; by rsp; writes rsp; stores 8 at [rsp+-8] of 8 from 1; rsp = rsp-8; stack -8"},
		{asm.ATT, "pop rbx", "reads rsp; by rsp; writes rbx rsp; loads 8 at [rsp]; rsp = rsp+8; rbx = what is at [rsp]; stack +8"},
		{asm.ATT, "pop [rsp+8]", "reads rsp; by rsp; writes rsp; loads 8 at [rsp]; stores 8 at [rsp+16]; rsp = rsp+8; stack +8"},
		{asm.ATT, "pop rsp", "reads rsp; writes rsp; loads 8 at [rsp]; rsp = what is at [rsp]"},
		{asm.ATT, "subq rsp, 24", "reads rsp; writes rsp; rsp = rsp-24; writes flags; stack -24"},
		{asm.ATT, "leave", "reads rbp rsp; by rbp; writes rbp rsp; loads 8 at [rbp]; rsp = rbp+8; rbp = what is at [rbp]"},
		{asm.ATT, "enter 16, 0", "reads rbp rsp; by rsp; writes rbp rsp; stores 8 at [rsp+-8] of 8 from rbp; maybe stores 8 at [rsp+-24]; rsp = rsp-24; rbp = rsp-8; stack -24"},
		// Flow.
		{asm.ATT, "call >free", "reads rsp; by rsp; stores 8 at [rsp+-8]; call; to free"},
		{asm.ATT, "call rax", "reads rax rsp; by rsp; stores 8 at [rsp+-8]; call; to rax"},
		{asm.ATT, "jmp [rax+8]", "reads rax; by rax; loads 8 at [rax+8]; jump; to what is at [rax+8]"},
		{asm.ATT, "jnae >1", "reads flags; branch; to 1"},
		{asm.ATT, "loop >1", "reads rcx; writes rcx; rcx = rcx-1; branch; to 1"},
		{asm.ATT, "rep ret", "reads rsp; by rsp; writes rsp; loads 8 at [rsp]; rsp = rsp+8; stack +8; return"},
		{asm.ATT, "ud2", "stop"},
		{asm.ATT, "syscall", "writes rcx r11; writes flags; syscall"},
		{asm.ATT, "iretq", "writes flags; transfer; system"},
		{asm.ATT, "vmcall", "writes flags; transfer; system"},
		{asm.ATT, "int 128", "transfer; system"},
		// Strings.
		{asm.ATT, "stosb", "reads rdi rax<8> other; by rdi; writes rdi; stores 1 at [rdi] of 1 from rax"},
		{asm.ATT, "fs lodsb", "reads rsi other fs; by rsi fs; writes rax<8> rsi; loads 1 at fs:[rsi]; rax<8> = what is at fs:[rsi]"},
		{asm.ATT, "lodsq", "reads rsi other; by rsi; writes rax rsi; loads 8 at [rsi]; rax = what is at [rsi]"},
		{asm.ATT, "movntiq [rdi], rax", "reads rax rdi; by rdi; stores 8 at [rdi] of 8 from rax"},
		{asm.ATT, "movbe [rdi], rax", "reads rax rdi; by rdi; stores 8 at [rdi]"},
		{asm.ATT, "movb [rdi], ah", "reads rax<8+8> rdi; by rdi; stores 1 at [rdi]"},
		{asm.ATT, "movups [rdi], xmm1", "reads zmm1<128> rdi; by rdi; stores 16 at [rdi] of 16 from zmm1"},
		{asm.ATT, "mov rax, [rip+8]", "writes rax; loads 8 at [rip+8]; rax = what is at [rip+8]"},
		{asm.ATT, "movsb", "reads rdi rsi other; by rdi rsi; writes rdi rsi; stores 1 at [rdi]; loads 1 at [rsi]"},
		{asm.ATT, "rep stosq", "reads rdi rax rcx other; by rdi; writes rdi rcx; maybe stores 0 at [rdi] of 8 from rax"},
		{asm.Intel, "rep movs dword[rdi], dword[rsi]", "reads rdi rsi rcx other; by rdi rsi; writes rdi rsi rcx; maybe stores 0 at [rdi]; maybe loads 0 at [rsi]"},
		{asm.ATT, "repne scasb", "reads rax<8> rdi rcx other; by rdi; writes rdi rcx; maybe loads 0 at [rdi]; reads flags; writes flags"},
		// Vectors.
		{asm.ATT, "movq xmm0, rax", "reads rax; writes zmm0<128>; zmm0<64> = rax"},
		{asm.ATT, "movq rax, xmm0", "reads zmm0<64>; writes rax; rax = zmm0"},
		{asm.ATT, "movups xmm0, [rdi]", "reads rdi; by rdi; writes zmm0<128>; loads 16 at [rdi]; zmm0<128> = what is at [rdi]"},
		{asm.ATT, "vmovdqu ymm0, [rdi]", "reads rdi; by rdi; writes zmm0; loads 32 at [rdi]; zmm0<256> = what is at [rdi]"},
		{asm.ATT, "movss xmm0, xmm1", "reads zmm1<32>; writes zmm0<32>; zmm0<32> = zmm1"},
		{asm.ATT, "vmovdqu64 [rdi]{k1}, zmm0", "reads zmm0 k1 rdi; by rdi; maybe stores 64 at [rdi]"},
		{asm.ATT, "vaddps zmm0{k1}, zmm1, [rdi]", "reads zmm0 zmm1 k1 other rdi; by rdi; writes zmm0; maybe loads 64 at [rdi]"},
		{asm.ATT, "vaddps zmm0{k1}{z}, zmm1, [rdi]{1to}", "reads zmm1 k1 other rdi; by rdi; writes zmm0; maybe loads 4 at [rdi]"},
		{asm.ATT, "vaddps zmm0, zmm1, zmm2, {rn-sae}", "reads zmm1 zmm2 other; writes zmm0"},
		{asm.ATT, "vpgatherdd zmm0{k1}, [rdi+zmm3*4]", "reads zmm0 k1 rdi zmm3; by rdi zmm3; writes zmm0 k1; maybe loads 0 at about [rdi+zmm3*4]"},
		{asm.ATT, "vpgatherdd xmm0, [rdi+xmm3*4], xmm2", "reads zmm0<128> zmm2<128> rdi zmm3; by rdi zmm3; writes zmm0 zmm2; maybe loads 0 at about [rdi+zmm3*4]"},
		{asm.ATT, "vscatterdpd [rdi+ymm3*8]{k1}, zmm0", "reads zmm0 k1 rdi zmm3; by rdi zmm3; writes k1; maybe stores 0 at about [rdi+zmm3*8]"},
		{asm.ATT, "vcvtpd2psy xmm0, [rdi]", "reads other rdi; by rdi; writes zmm0; loads 32 at [rdi]"},
		{asm.ATT, "maskmovdqu xmm0, xmm1", "reads zmm0<128> zmm1<128> rdi; by rdi; maybe stores 16 at [rdi]"},
		{asm.ATT, "vp4dpwssd zmm0, zmm5, [rdi]", "reads zmm0 zmm4..zmm7 rdi; by rdi; writes zmm0; loads 16 at [rdi]"},
		{asm.ATT, "vp2intersectd k3, zmm0, zmm1", "reads zmm0 zmm1; writes k2 k3"},
		{asm.ATT, "kmovb eax, k1", "reads k1; writes rax; rax<8> = k1"},
		{asm.ATT, "tileloadd tmm0, [rdi+rsi*1]", "reads rdi rsi; by rdi rsi; writes tmm0; loads 0 at about [rdi+rsi*1]"},
		{asm.ATT, "cmpneqps xmm0, xmm1", "reads zmm0<128> zmm1<128> other; writes zmm0<128>"},
		{asm.ATT, "addsd %0r64, %1r64", "reads %0 %1 other; writes %0"},
		// x87.
		{asm.ATT, "fldl [rdi]", "reads st0..st7 other rdi; by rdi; writes st0 st0..st7; loads 8 at [rdi]"},
		{asm.ATT, "fistpll [rdi]", "reads st0..st7 other rdi; by rdi; writes st0..st7; stores 8 at [rdi]"},
		{asm.ATT, "faddp", "reads st1 st0 st2..st7 other; writes st1 st0..st7"},
		{asm.ATT, "fldcw [rdi]", "reads other rdi; by rdi; writes other; loads 2 at [rdi]; system"},
		// Caches, hints and state.
		{asm.ATT, "prefetcht0 [rdi]", "reads rdi"},
		{asm.ATT, "nopw [rax+rax*1]", "reads rax"},
		{asm.ATT, "clflush [rdi]", "reads rdi; by rdi; loads 1 at [rdi]"},
		{asm.ATT, "clzero", "reads rax; by rax; stores 64 at about [rax]"},
		{asm.ATT, "movdir64b rdi, [rsi]", "reads rdi rsi; by rsi rdi; loads 64 at [rsi]; stores 64 at [rdi]"},
		{asm.ATT, "enqcmd rdi, [rsi]", "reads rdi rsi; by rsi rdi; loads 64 at [rsi]; stores 64 at [rdi]; writes flags"},
		{asm.ATT, "cpuid", "reads rax<32> rcx<32>; writes rax rbx rcx rdx"},
		{asm.ATT, "rdtsc", "reads other; writes rax rdx"},
		{asm.ATT, "wrmsr", "reads rax<32> rdx<32> rcx<32>; writes other; system"},
		{asm.ATT, "mov cr0, rax", "reads rax; writes other; system"},
		{asm.ATT, "mov rax, cr0", "reads other; writes rax"},
		{asm.ATT, "std", "writes flags; system"},
		{asm.ATT, "cld", "writes flags"},
		{asm.ATT, "ldmxcsr [rdi]", "reads other rdi; by rdi; writes other; loads 4 at [rdi]; system"},
		{asm.ATT, "wrfsbase rax", "reads rax; writes fs; system"},
		{asm.ATT, "mfence", ""},
		{asm.ATT, "endbr64", ""},
	} {
		e, err := New().Effects(parse(t, c.dialect, c.text))
		if err != nil {
			t.Errorf("%v", err)
		} else if got := show(e); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.text, got, c.want)
		}
	}
}

func TestRefused(t *testing.T) {
	for _, c := range []struct {
		dialect asm.Dialect
		text    string
		reason  string
	}{
		{asm.ATT, "frobnicate rax", "unknown instruction"},
		{asm.ATT, "mov rax, eax", "no form"},
		{asm.ATT, "mov [rdi], 1", "size of the access"},
		{asm.Intel, "movzx eax, [rdi]", "size of the access"},
		{asm.Intel, "mov eax, qword[rdi]", "no form"},
		{asm.Intel, "stos", "size of the access"},
		{asm.ATT, "vcvtpd2ps xmm0, [rdi]", "size of the access"},
		{asm.ATT, "movd %0r32, %1r32", "leaves open"},
		{asm.ATT, "lock mov [rdi], eax", "lock"},
		{asm.ATT, "lock addl eax, 1", "lock"},
		{asm.ATT, "rep add eax, ebx", "does not repeat"},
		{asm.ATT, "fs mov eax, ebx", "segment prefix"},
		{asm.ATT, "vaddps xmm0{k0}, xmm1, xmm2", "mask"},
		{asm.ATT, "vmovdqu xmm0{k1}, xmm1", "no form"},
		{asm.ATT, "vmovdqu64 [rdi]{k1}{z}, zmm0", "no form"},
		{asm.ATT, "vpgatherdd zmm0, [rdi+zmm3*4]", "no form"},
		{asm.ATT, "vaddps xmm0, xmm1, [rdi+xmm2*4]", "no form"},
		{asm.ATT, "vaddps xmm0, xmm1, xmm2, {rn-sae}", "no form"},
		{asm.ATT, "enter 16, 1", "stack frame"},
		{asm.ATT, "ret $n", "bytes"},
		{asm.ATT, "nf mov eax, ebx", "no form"},
		{asm.MASM, "pushf", "unknown"},
		{asm.Intel, "push fs", "assemblers differ"},
		{asm.Intel, "pop gs", "assemblers differ"},
		{asm.ATT, "push fs", "assemblers differ"},
		{asm.Intel, "vgf2p8affineqb zmm3, zmm4, qword[rdi+64]{1to}, 3", "assemblers differ"},
		{asm.Intel, "vgf2p8affineinvqb ymm3, ymm4, qword[rdi+64]{1to}, 3", "assemblers differ"},
		{asm.Intel, "addl eax, ebx", "unknown"},
		{asm.ATT, "bndldx rax, [rdi]", "no form"},
		{asm.ATT, "lwpval eax, ebx, 1", "operands do not say"},
	} {
		e, err := New().Effects(parse(t, c.dialect, c.text))
		if err == nil {
			t.Errorf("%s: accepted: %s", c.text, show(e))
		} else if !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: %v, want %q", c.text, err, c.reason)
		}
	}
}
