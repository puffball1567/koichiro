package main

import (
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// The lists of this package are written by hand. They test the harness, not the tables: most claims
// are right, and those with Wrong have a mistake that must be found.

type effect func(*asm.Effects)

func reads(u ...asm.RegUse) effect { return func(e *asm.Effects) { e.Reads = append(e.Reads, u...) } }
func writes(u ...asm.RegUse) effect {
	return func(e *asm.Effects) { e.Writes = append(e.Writes, u...) }
}
func readsFlags(e *asm.Effects)  { e.ReadsFlags = true }
func writesFlags(e *asm.Effects) { e.WritesFlags = true }
func system(e *asm.Effects)      { e.System = true }
func stack(n int64) effect       { return func(e *asm.Effects) { e.Stack = n } }

func move(to asm.RegUse, from asm.Expr) effect {
	return func(e *asm.Effects) { e.Moves = append(e.Moves, asm.Move{To: to, From: from}) }
}

func maybeMove(to asm.RegUse, from asm.Expr) effect {
	return func(e *asm.Effects) { e.Moves = append(e.Moves, asm.Move{To: to, From: from, Maybe: true}) }
}

func fromReg(r asm.Reg, add int64) asm.Expr { return asm.Expr{Kind: asm.ExprReg, Reg: r, Const: add} }
func fromMem(m asm.Mem) asm.Expr            { return asm.Expr{Kind: asm.ExprLoad, Mem: m} }
func addressOf(m asm.Mem) asm.Expr          { return asm.Expr{Kind: asm.ExprAddress, Mem: m} }
func number64(n int64) asm.Expr             { return asm.Expr{Kind: asm.ExprConst, Const: n} }

func at(base asm.Reg, disp int64) asm.Mem { return asm.Mem{Base: base, Disp: disp} }

func indexed(base, index asm.Reg, scale int, disp int64) asm.Mem {
	return asm.Mem{Base: base, Index: index, Scale: scale, Disp: disp}
}

func access(m asm.Mem, bytes int, read, write, maybe bool) effect {
	return func(e *asm.Effects) {
		e.Memory = append(e.Memory, asm.Access{Mem: m, Bytes: bytes, Read: read, Write: write, Maybe: maybe})
	}
}

func loads(m asm.Mem, bytes int) effect   { return access(m, bytes, true, false, false) }
func stores(m asm.Mem, bytes int) effect  { return access(m, bytes, false, true, false) }
func updates(m asm.Mem, bytes int) effect { return access(m, bytes, true, true, false) }

func claim(dialect asm.Dialect, text string, effects ...effect) Case {
	c := Case{Form: asm.Form{Text: text, Dialect: dialect}}
	words := strings.Fields(text)
	for len(words) > 1 && (strings.HasPrefix(words[0], "rep") || words[0] == "lock") {
		c.Form.Prefixes = append(c.Form.Prefixes, words[0])
		words = words[1:]
	}
	c.Form.Mnemonic = words[0]
	for _, e := range effects {
		e(&c.Effects)
	}
	return c
}

func (c Case) wrong(k Kind) Case {
	c.Wrong = k
	return c
}

// with adds an operand in memory whose address the claims leave open.
func (c Case) with(m asm.Mem) Case {
	c.Form.Operands = append(c.Form.Operands, asm.Operand{Kind: asm.OperandMem, Mem: m})
	return c
}

func (c Case) option(name string) Case {
	c.Form.Operands = append(c.Form.Operands, asm.Operand{Kind: asm.OperandOther, Name: name})
	return c
}

func ownCases(arch asm.Arch) []Case {
	if arch == asm.ARM64 {
		return armCases()
	}
	return x86Cases()
}

func use(r asm.Reg, bits int) asm.RegUse { return asm.RegUse{Reg: r, Bits: bits} }

func x86Cases() []Case {
	const (
		rax, rcx, rdx, rbx = x86reg.RAX, x86reg.RCX, x86reg.RDX, x86reg.RBX
		rsp, rbp, rsi, rdi = x86reg.RSP, x86reg.RBP, x86reg.RSI, x86reg.RDI
		k1                 = x86reg.K0 + 1
	)
	i := func(text string, e ...effect) Case { return claim(asm.Intel, text, e...) }
	q := func(r asm.Reg) asm.RegUse { return use(r, 64) }
	d := func(r asm.Reg) asm.RegUse { return use(r, 32) }
	b := func(r asm.Reg) asm.RegUse { return use(r, 8) }
	high := func(r asm.Reg) asm.RegUse { return asm.RegUse{Reg: r, Low: 8, Bits: 8} }
	x := func(n int) asm.RegUse { return use(x86reg.ZMM0+asm.Reg(n), 128) }
	y := func(n int) asm.RegUse { return use(x86reg.ZMM0+asm.Reg(n), 256) }
	z := func(n int) asm.RegUse { return use(x86reg.ZMM0+asm.Reg(n), 512) }
	scalar := func(n, bits int) asm.RegUse { return use(x86reg.ZMM0+asm.Reg(n), bits) }
	mm := func(n int) asm.RegUse { return use(x86reg.ST0+asm.Reg(n), 64) }
	other := use(x86reg.Other, 64)
	x87 := func(e *asm.Effects) { // all of the x87 stack, whose names move with its top
		for n := asm.Reg(0); n < 8; n++ {
			e.Reads = append(e.Reads, use(x86reg.ST0+n, 80))
			e.Writes = append(e.Writes, use(x86reg.ST0+n, 80))
		}
	}
	allVectors := func(e *asm.Effects) {
		for n := 0; n < 16; n++ {
			e.Writes = append(e.Writes, asm.RegUse{Reg: x86reg.ZMM0 + asm.Reg(n), Low: 128, Bits: 384})
		}
	}
	unknown := func(bytes int, read, write bool) effect {
		return access(asm.Mem{Unknown: true}, bytes, read, write, true)
	}

	right := []Case{
		claim(asm.ATT, "movq %rbx, %rax", reads(q(rbx)), writes(q(rax)), move(q(rax), fromReg(rbx, 0))),
		claim(asm.ATT, "addl $1, 4(%rbx,%rcx,4)", reads(q(rbx), q(rcx)), updates(indexed(rbx, rcx, 4, 4), 4), writesFlags),
		i("mov eax, ebx", reads(d(rbx)), writes(q(rax)), move(d(rax), fromReg(rbx, 0))),
		i("mov ax, bx", reads(use(rbx, 16)), writes(use(rax, 16))),
		i("mov ah, bl", reads(b(rbx)), writes(high(rax))),
		i("mov eax, -1", writes(q(rax)), move(q(rax), number64(0xffffffff))),
		i("mov rax, -1", writes(q(rax)), move(q(rax), number64(-1))),
		i("mov rax, [rbx+rcx*4+8]", reads(q(rbx), q(rcx)), writes(q(rax)), loads(indexed(rbx, rcx, 4, 8), 8),
			move(q(rax), fromMem(indexed(rbx, rcx, 4, 8)))),
		i("mov [rbx-3], al", reads(q(rbx), b(rax)), stores(at(rbx, -3), 1)),
		i("movzx eax, byte ptr [rbx]", reads(q(rbx)), writes(q(rax)), loads(at(rbx, 0), 1), move(q(rax), fromMem(at(rbx, 0)))),
		i("movsxd rax, ebx", reads(d(rbx)), writes(q(rax))),
		i("movbe rax, [rbx]", reads(q(rbx)), writes(q(rax)), loads(at(rbx, 0), 8)),
		i("lea rax, [rbx+rcx*8-5]", reads(q(rbx), q(rcx)), writes(q(rax)), move(q(rax), addressOf(indexed(rbx, rcx, 8, -5)))),
		i("lea eax, [rbx+4]", reads(d(rbx)), writes(q(rax)), move(d(rax), fromReg(rbx, 4))),
		i("xchg rax, rbx", reads(q(rax), q(rbx)), writes(q(rax), q(rbx)), move(q(rax), fromReg(rbx, 0)), move(q(rbx), fromReg(rax, 0))),
		i("lock xadd [rbx], rax", reads(q(rax), q(rbx)), writes(q(rax)), updates(at(rbx, 0), 8), writesFlags,
			move(q(rax), fromMem(at(rbx, 0)))),
		i("lock cmpxchg [rbx], rcx", reads(q(rax), q(rbx), q(rcx)), writes(q(rax)), updates(at(rbx, 0), 8), writesFlags),
		i("cmpxchg ecx, edx", reads(d(rax), d(rcx), d(rdx)), writes(q(rax), q(rcx)), writesFlags),
		i("cmpxchg16b [rdi]", reads(q(rax), q(rbx), q(rcx), q(rdx), q(rdi)), writes(q(rax), q(rdx)), updates(at(rdi, 0), 16), writesFlags),
		i("add rax, rbx", reads(q(rax), q(rbx)), writes(q(rax)), writesFlags),
		i("add rax, 16", reads(q(rax)), writes(q(rax)), writesFlags, move(q(rax), fromReg(rax, 16))),
		i("adc rax, 1", reads(q(rax)), writes(q(rax)), readsFlags, writesFlags),
		i("adcx rax, rbx", reads(q(rax), q(rbx)), writes(q(rax)), readsFlags, writesFlags),
		i("inc ecx", reads(d(rcx)), writes(q(rcx)), writesFlags),
		i("not rax", reads(q(rax)), writes(q(rax))),
		i("imul rax, rbx, 7", reads(q(rbx)), writes(q(rax)), writesFlags),
		i("mul rbx", reads(q(rax), q(rbx)), writes(q(rax), q(rdx)), writesFlags),
		i("mulx rax, rcx, rbx", reads(q(rbx), q(rdx)), writes(q(rax), q(rcx))),
		i("div rbx", reads(q(rax), q(rbx), q(rdx)), writes(q(rax), q(rdx)), writesFlags),
		i("cqo", reads(q(rax)), writes(q(rdx))),
		i("shl eax, cl", reads(d(rax), b(rcx)), writes(q(rax)), writesFlags, readsFlags),
		i("shl rax, 3", reads(q(rax)), writes(q(rax)), writesFlags),
		i("rol rax, 5", reads(q(rax)), writes(q(rax)), writesFlags),
		i("shld rax, rbx, 9", reads(q(rax), q(rbx)), writes(q(rax)), writesFlags),
		i("bt rax, rbx", reads(q(rax), b(rbx)), writesFlags),
		i("bts [rbx], rcx", reads(q(rbx), q(rcx)), unknown(8, true, true), writesFlags).with(at(rbx, 0)),
		i("bsf rax, rbx", reads(q(rbx), q(rax)), writes(q(rax)), writesFlags),
		i("tzcnt rax, rbx", reads(q(rbx)), writes(q(rax)), writesFlags),
		i("popcnt rax, rbx", reads(q(rbx)), writes(q(rax)), writesFlags),
		i("andn rax, rbx, rcx", reads(q(rbx), q(rcx)), writes(q(rax)), writesFlags),
		i("pdep rax, rbx, rcx", reads(q(rbx), q(rcx)), writes(q(rax))),
		i("crc32 rax, rbx", reads(d(rax), q(rbx)), writes(q(rax))),
		i("setc al", writes(b(rax)), readsFlags),
		i("cmovz eax, ebx", reads(d(rax), d(rbx)), writes(q(rax)), readsFlags, maybeMove(d(rax), fromReg(rbx, 0))),
		i("cmovz rax, rbx", reads(q(rax), q(rbx)), writes(q(rax)), readsFlags, maybeMove(q(rax), fromReg(rbx, 0))),
		i("push rax", reads(q(rax), q(rsp)), writes(q(rsp)), stores(at(rsp, -8), 8), stack(-8)),
		i("pop rcx", reads(q(rsp)), writes(q(rsp), q(rcx)), loads(at(rsp, 0), 8), stack(8), move(q(rcx), fromMem(at(rsp, 0)))),
		i("push qword ptr [rbx]", reads(q(rbx), q(rsp)), writes(q(rsp)), loads(at(rbx, 0), 8), stores(at(rsp, -8), 8), stack(-8)),
		i("leave", reads(q(rbp)), writes(q(rsp), q(rbp)), loads(at(rbp, 0), 8), move(q(rsp), fromReg(rbp, 8)), move(q(rbp), fromMem(at(rbp, 0)))),
		// enter also tries a write to the new top of the stack, which changes nothing.
		i("enter 16, 0", reads(q(rsp), q(rbp)), writes(q(rsp), q(rbp)), stores(at(rsp, -8), 8), access(at(rsp, -24), 8, true, true, true),
			stack(-24), move(q(rbp), fromReg(rsp, -8))),
		i("pushfq", reads(q(rsp)), writes(q(rsp)), readsFlags, stores(at(rsp, -8), 8), stack(-8)),
		i("lahf", readsFlags, writes(high(rax))),
		i("sahf", reads(high(rax)), writesFlags),
		i("cmc", readsFlags, writesFlags),
		i("std", writes(other)),
		i("rep movsb", reads(q(rcx), q(rsi), q(rdi)), writes(q(rcx), q(rsi), q(rdi)),
			access(at(rsi, 0), 0, true, false, true), access(at(rdi, 0), 0, false, true, true)),
		i("rep stosq", reads(q(rcx), q(rax), q(rdi)), writes(q(rcx), q(rdi)), access(at(rdi, 0), 0, false, true, true)),
		i("lodsb", reads(q(rsi)), writes(b(rax), q(rsi)), loads(at(rsi, 0), 1), move(q(rsi), fromReg(rsi, 1))),
		i("cmpsb", reads(q(rsi), q(rdi)), writes(q(rsi), q(rdi)), loads(at(rsi, 0), 1), loads(at(rdi, 0), 1), writesFlags),
		i("repne scasb", reads(q(rcx), b(rax), q(rdi)), writes(q(rcx), q(rdi)), access(at(rdi, 0), 0, true, false, true), writesFlags),
		i("cpuid", reads(d(rax), d(rcx)), writes(q(rax), q(rbx), q(rcx), q(rdx))),
		i("rdtsc", writes(q(rax), q(rdx))),
		i("rdrand rax", writes(q(rax)), writesFlags),
		i("nop"),
		i("mfence"),
		i("prefetcht0 [rbx]", reads(q(rbx))),
		i("clflush [rbx]", reads(q(rbx)), loads(at(rbx, 0), 1)),
		i("movaps xmm0, xmm1", reads(x(1)), writes(x(0))),
		i("movss xmm0, xmm1", reads(scalar(1, 32)), writes(scalar(0, 32))),
		i("movss xmm0, dword ptr [rbx]", reads(q(rbx)), writes(x(0)), loads(at(rbx, 0), 4)),
		i("movq xmm0, rax", reads(q(rax)), writes(x(0)), move(scalar(0, 64), fromReg(rax, 0))),
		i("addps xmm0, xmm1", reads(x(0), x(1)), writes(x(0))),
		i("addss xmm0, xmm1", reads(scalar(0, 32), scalar(1, 32)), writes(scalar(0, 32))),
		i("pshufb xmm0, xmm1", reads(x(0), x(1)), writes(x(0))),
		i("pxor xmm0, xmm0", writes(x(0))),
		i("cvtsi2sd xmm0, rax", reads(q(rax)), writes(scalar(0, 64))),
		i("ucomisd xmm0, xmm1", reads(scalar(0, 64), scalar(1, 64)), writesFlags),
		i("pmovmskb eax, xmm1", reads(x(1)), writes(q(rax))),
		i("maskmovdqu xmm0, xmm1", reads(x(0), x(1), q(rdi)), access(at(rdi, 0), 16, false, true, true)),
		i("movntdq [rbx], xmm0", reads(x(0), q(rbx)), stores(at(rbx, 0), 16)),
		i("stmxcsr [rbx]", reads(q(rbx), other), stores(at(rbx, 0), 4)),
		i("ldmxcsr [rbx]", reads(q(rbx)), writes(other), loads(at(rbx, 0), 4)),
		i("pcmpistri xmm0, xmm1, 0", reads(x(0), x(1)), writes(q(rcx)), writesFlags),
		i("aesenc xmm0, xmm1", reads(x(0), x(1)), writes(x(0))),
		i("sha256rnds2 xmm1, xmm2", reads(scalar(0, 64), x(1), x(2)), writes(x(1))),
		i("vaddps xmm0, xmm1, xmm2", reads(x(1), x(2)), writes(z(0))),
		i("vaddps ymm0, ymm1, [rbx]", reads(y(1), q(rbx)), writes(z(0)), loads(at(rbx, 0), 32)),
		i("vmaskmovps [rbx], ymm1, ymm2", reads(y(1), y(2), q(rbx)), access(at(rbx, 0), 32, false, true, true)),
		i("vpgatherdd xmm0, [rbx+xmm1*4], xmm2", reads(x(0), x(1), x(2), q(rbx)), writes(z(0), z(2)), unknown(4, true, false)).
			with(indexed(rbx, x86reg.ZMM0+1, 4, 0)),
		i("vzeroupper", allVectors),
		i("paddb mm0, mm1", reads(mm(0), mm(1)), writes(use(x86reg.ST0, 80))),
		i("movq2dq xmm0, mm1", reads(mm(1)), writes(x(0))),
		i("emms", writes(other)),
		i("fld qword ptr [rbx]", reads(q(rbx)), x87, writes(other), loads(at(rbx, 0), 8)),
		i("fstp tbyte ptr [rbx]", reads(q(rbx)), x87, writes(other), stores(at(rbx, 0), 10)),
		i("fnstsw ax", reads(other), writes(use(rax, 16))),
		i("fldcw [rbx]", reads(q(rbx)), writes(other), loads(at(rbx, 0), 2)),
		i("vpaddd zmm0 {k1}, zmm1, zmm2", reads(z(0), z(1), z(2), use(k1, 16)), writes(z(0))),
		i("vmovdqu32 [rbx] {k1}, zmm1", reads(z(1), q(rbx), use(k1, 16)), access(at(rbx, 0), 64, false, true, true)),
		i("kmovw k1, eax", reads(use(rax, 16)), writes(use(k1, 64))),
		i("hlt"),
		i("syscall", system),
	}
	wrong := []Case{
		i("mov eax, ecx", reads(d(rcx)), writes(d(rax))).wrong(RegisterWritten), // the upper half becomes zero
		i("mul rcx", reads(q(rax), q(rcx)), writes(q(rax)), writesFlags).wrong(RegisterWritten),
		i("cpuid", reads(d(rax), d(rcx)), writes(q(rax), q(rcx), q(rdx))).wrong(RegisterWritten),
		i("vaddps xmm3, xmm1, xmm2", reads(x(1), x(2)), writes(x(3))).wrong(RegisterWritten), // so do the upper lanes
		i("movss xmm3, dword ptr [rbx]", reads(q(rbx)), writes(scalar(3, 32)), loads(at(rbx, 0), 4)).wrong(RegisterWritten),
		i("paddb mm2, mm3", reads(mm(2), mm(3)), writes(mm(2))).wrong(RegisterWritten), // bits 64 to 79 of the x87 register
		i("sbb rax, rax", writes(q(rax)), writesFlags).wrong(FlagsRead),
		i("cmp rax, rbx", reads(q(rax), q(rbx))).wrong(FlagsWritten),
		i("add rcx, rbx", reads(q(rcx)), writes(q(rcx)), writesFlags).wrong(RegisterRead),
		i("shl rbx, cl", reads(q(rbx)), writes(q(rbx)), readsFlags, writesFlags).wrong(RegisterRead),
		i("sha256rnds2 xmm3, xmm2", reads(x(3), x(2)), writes(x(3))).wrong(RegisterRead), // xmm0 is not written down
		i("pshufb xmm4, xmm1", reads(x(4)), writes(x(4))).wrong(RegisterRead),
		i("mov rcx, [rbx]", reads(q(rbx)), writes(q(rcx))).wrong(MemoryTouched),
		i("mov [rdi], rax", reads(q(rax), q(rdi))).wrong(MemoryTouched),
		i("mov rdx, [rbx+4]", reads(q(rbx)), writes(q(rdx)), loads(at(rbx, 4), 4)).wrong(MemoryTouched), // 8 bytes
		i("mov rdx, [rbx-4]", reads(q(rbx)), writes(q(rdx)), loads(at(rbx, 0), 4)).wrong(MemoryTouched), // below
		i("fxsave [rbx]", reads(q(rbx), other), x87, stores(at(rbx, 0), 256)).wrong(MemoryTouched),
		i("add [rbx], rcx", reads(q(rbx), q(rcx)), loads(at(rbx, 0), 8), writesFlags).wrong(MemoryTouched),
		i("lock cmpxchg [rdi], ecx", reads(d(rax), q(rdi), d(rcx)), writes(q(rax)), loads(at(rdi, 0), 4), writesFlags).wrong(MemoryTouched),
		i("add [rbx], rdx", reads(q(rbx), q(rdx)), stores(at(rbx, 0), 8), writesFlags).wrong(MemoryRead),
		i("push rcx", reads(q(rcx), q(rsp)), writes(q(rsp)), stack(-8)).wrong(MemoryWritten),
		i("push cx", reads(use(rcx, 16), q(rsp)), writes(q(rsp)), stores(at(rsp, -8), 8), stack(-8)).wrong(StackPointer),
		i(".byte 0xc3", reads(q(rsp)), writes(q(rsp)), loads(at(rsp, 0), 8), stack(8)).wrong(Broke), // ret
		i("lea rcx, [rbx+rdx*2]", reads(q(rbx), q(rdx)), writes(q(rcx)), move(q(rcx), addressOf(indexed(rbx, rdx, 4, 0)))).wrong(MoveValue),
		i("movsxd rcx, ebx", reads(d(rbx)), writes(q(rcx)), move(q(rcx), fromReg(rbx, 0))).wrong(MoveValue),
		i("cmovz ecx, ebx", reads(d(rcx), d(rbx)), writes(d(rcx)), readsFlags).wrong(RegisterWritten), // the upper half becomes zero either way
		i("rdtscp", writes(q(rax), q(rdx))).wrong(RegisterWritten),
		i("cbw", reads(b(rax)), writes(b(rax))).wrong(RegisterWritten),
		i("bextr rax, rbx, rcx", reads(q(rbx), b(rcx)), writes(q(rax)), writesFlags).wrong(RegisterRead),
		i("vpgatherdd xmm0, [rbx+xmm1*4], xmm2", reads(x(0), x(1), x(2), q(rbx)), writes(z(0)), unknown(4, true, false)).
			with(indexed(rbx, x86reg.ZMM0+1, 4, 0)).wrong(RegisterWritten), // the mask becomes zero
		i("fxsave [rdi]", reads(q(rdi), other), x87, stores(at(rdi, 0), 416)).wrong(MemoryTouched), // the unused end as well
		i("ldmxcsr [rdi]", reads(q(rdi)), loads(at(rdi, 0), 4)).wrong(ControlWritten),
		i("std").wrong(ControlWritten),
	}
	return append(right, wrong...)
}
