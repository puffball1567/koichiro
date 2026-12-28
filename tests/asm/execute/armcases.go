package main

import (
	"github.com/puffball1567/koichiro/internal/asm"
	armreg "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

func armCases() []Case {
	const sp = armreg.SP
	i := func(text string, e ...effect) Case { return claim(asm.GNU, text, e...) }
	r := func(n int) asm.Reg { return armreg.X0 + asm.Reg(n) }
	x := func(n int) asm.RegUse { return use(r(n), 64) }
	w := func(n int) asm.RegUse { return use(r(n), 32) }
	s := use(sp, 64)
	v := func(n, bits int) asm.RegUse { return use(armreg.Z0+asm.Reg(n), bits) }
	all := func(n int) asm.RegUse { return v(n, 2048) } // a write to part of a vector clears the rest
	p := func(n int) asm.RegUse { return use(armreg.P0+asm.Reg(n), 256) }
	other := use(armreg.Other, 64)

	right := []Case{
		i("mov x0, x1", reads(x(1)), writes(x(0)), move(x(0), fromReg(r(1), 0))),
		i("mov w0, w1", reads(w(1)), writes(x(0)), move(w(0), fromReg(r(1), 0))),
		i("mov x0, sp", reads(s), writes(x(0)), move(x(0), fromReg(sp, 0))),
		i("movz x0, #5", writes(x(0)), move(x(0), number64(5))),
		i("movk x0, #5, lsl #16", reads(x(0)), writes(x(0))),
		i("add x0, x1, #16", reads(x(1)), writes(x(0)), move(x(0), fromReg(r(1), 16))),
		i("add x0, x1, w2, uxtw #2", reads(x(1), w(2)), writes(x(0))),
		i("adds x0, x1, x2", reads(x(1), x(2)), writes(x(0)), writesFlags),
		i("adc x0, x1, x2", reads(x(1), x(2)), writes(x(0)), readsFlags),
		i("sub sp, sp, #32", reads(s), writes(s), stack(-32)),
		i("cmp x1, x2", reads(x(1), x(2)), writesFlags),
		i("ccmp x1, x2, #0, eq", reads(x(1), x(2)), readsFlags, writesFlags),
		i("csel x0, x1, x2, ne", reads(x(1), x(2)), writes(x(0)), readsFlags),
		i("madd x0, x1, x2, x3", reads(x(1), x(2), x(3)), writes(x(0))),
		i("umulh x0, x1, x2", reads(x(1), x(2)), writes(x(0))),
		i("udiv x0, x1, x2", reads(x(1), x(2)), writes(x(0))),
		i("lsl x0, x1, x2", reads(x(1), b8(r(2))), writes(x(0))),
		i("bfi x0, x1, #8, #8", reads(x(0), b8(r(1))), writes(x(0))),
		i("ubfx x0, x1, #8, #8", reads(asm.RegUse{Reg: r(1), Low: 8, Bits: 8}), writes(x(0))),
		i("rbit x0, x1", reads(x(1)), writes(x(0))),
		i("clz w0, w1", reads(w(1)), writes(x(0))),
		i("crc32cx w0, w1, x2", reads(w(1), x(2)), writes(x(0))),
		i("ldr x0, [x1, #8]", reads(x(1)), writes(x(0)), loads(at(r(1), 8), 8), move(x(0), fromMem(at(r(1), 8)))),
		i("ldr w0, [x1, x2, lsl #2]", reads(x(1), x(2)), writes(x(0)), loads(indexed(r(1), r(2), 4, 0), 4)),
		i("ldrsb x0, [x1]", reads(x(1)), writes(x(0)), loads(at(r(1), 0), 1)),
		i("ldr x0, [x1], #16", reads(x(1)), writes(x(0), x(1)), loads(at(r(1), 0), 8), move(x(1), fromReg(r(1), 16))),
		i("str x0, [x1, #-16]!", reads(x(0), x(1)), writes(x(1)), stores(at(r(1), -16), 8), move(x(1), fromReg(r(1), -16))),
		i("strb w0, [x1, #3]", reads(b8(r(0)), x(1)), stores(at(r(1), 3), 1)),
		i("ldp x0, x2, [x1, #16]", reads(x(1)), writes(x(0), x(2)), loads(at(r(1), 16), 16)),
		i("stp x29, x30, [sp, #-32]!", reads(x(29), x(30), s), writes(s), stores(at(sp, -32), 16), stack(-32)),
		i("ldp x29, x30, [sp], #32", reads(s), writes(x(29), x(30), s), loads(at(sp, 0), 16), stack(32)),
		i("ldpsw x0, x2, [x1]", reads(x(1)), writes(x(0), x(2)), loads(at(r(1), 0), 8)),
		i("ldar x0, [x1]", reads(x(1)), writes(x(0)), loads(at(r(1), 0), 8)),
		i("stlr w0, [x1]", reads(w(0), x(1)), stores(at(r(1), 0), 4)),
		i("ldxr x0, [x1]", reads(x(1)), writes(x(0)), loads(at(r(1), 0), 8)),
		i("stxr w0, x2, [x1]", reads(x(1), x(2)), writes(x(0)), access(at(r(1), 0), 8, false, true, true)),
		i("ldadd x0, x2, [x1]", reads(x(0), x(1)), writes(x(2)), updates(at(r(1), 0), 8)),
		i("swpal w0, w2, [x1]", reads(w(0), x(1)), writes(x(2)), updates(at(r(1), 0), 4)),
		i("cas x0, x2, [x1]", reads(x(0), x(1), x(2)), writes(x(0)), updates(at(r(1), 0), 8)),
		i("casp x0, x1, x2, x3, [x4]", reads(x(0), x(1), x(2), x(3), x(4)), writes(x(0), x(1)), updates(at(r(4), 0), 16)),
		i("prfm pldl1keep, [x1]", reads(x(1))),
		i("mrs x0, nzcv", readsFlags, writes(x(0))).option("x0"),
		i("msr nzcv, x0", reads(x(0)), writesFlags).option("nzcv"),
		i("mrs x0, cntvct_el0", reads(other), writes(x(0))),
		i("dmb ish"),
		i("nop"),
		i("fmov d0, x1", reads(x(1)), writes(all(0)), move(v(0, 64), fromReg(r(1), 0))),
		i("fmov x0, d1", reads(v(1, 64)), writes(x(0)), move(x(0), fromReg(armreg.Z0+1, 0))),
		i("fadd s0, s1, s2", reads(v(1, 32), v(2, 32)), writes(all(0))),
		i("fcmp d0, d1", reads(v(0, 64), v(1, 64)), writesFlags),
		i("scvtf d0, x1", reads(x(1)), writes(all(0))),
		i("add v0.16b, v1.16b, v2.16b", reads(v(1, 128), v(2, 128)), writes(all(0))),
		i("add v0.8b, v1.8b, v2.8b", reads(v(1, 64), v(2, 64)), writes(all(0))),
		i("mla v0.4s, v1.4s, v2.4s", reads(v(0, 128), v(1, 128), v(2, 128)), writes(all(0))),
		i("ins v0.s[2], w1", reads(v(0, 128), w(1)), writes(all(0))),
		i("tbl v0.16b, {v1.16b, v2.16b}, v3.16b", reads(v(1, 128), v(2, 128), v(3, 128)), writes(all(0))),
		i("ldr q0, [x1]", reads(x(1)), writes(all(0)), loads(at(r(1), 0), 16)),
		i("ld4 {v0.16b, v1.16b, v2.16b, v3.16b}, [x1], #64", reads(x(1)), writes(all(0), all(1), all(2), all(3), x(1)),
			loads(at(r(1), 0), 64), move(x(1), fromReg(r(1), 64))),
		i("st1 {v0.s}[1], [x1]", reads(v(0, 64), x(1)), stores(at(r(1), 0), 4)),
		i("aese v0.16b, v1.16b", reads(v(0, 128), v(1, 128)), writes(all(0))),
		i("sha256h q0, q1, v2.4s", reads(v(0, 128), v(1, 128), v(2, 128)), writes(all(0))),
		i("dc zva, x1", reads(x(1)), stores(at(r(1), 0), 64)).option("zva"),
		i("add z0.s, z1.s, z2.s", reads(all(1), all(2)), writes(all(0))),
		i("add z0.s, p1/m, z0.s, z2.s", reads(all(0), all(2), p(1)), writes(all(0))),
		i("whilelo p0.s, x1, x2", reads(x(1), x(2)), writes(p(0)), writesFlags),
		i("ld1w {z0.s}, p1/z, [x1]", reads(x(1), p(1)), writes(all(0)), access(at(r(1), 0), 0, true, false, true)),
		i("cntb x0", writes(x(0))),
		i("svc #0", system),
	}
	wrong := []Case{
		i("mov w3, w1", reads(w(1)), writes(w(3))).wrong(RegisterWritten), // the upper half becomes zero
		i("fadd s3, s1, s2", reads(v(1, 32), v(2, 32)), writes(v(3, 32))).wrong(RegisterWritten),
		i("ldr x3, [x1], #8", reads(x(1)), writes(x(3)), loads(at(r(1), 0), 8)).wrong(RegisterWritten),
		i("stxr w3, x2, [x1]", reads(x(1), x(2)), access(at(r(1), 0), 8, false, true, true)).wrong(RegisterWritten),
		i("subs x3, x1, x2", reads(x(1), x(2)), writes(x(3))).wrong(FlagsWritten),
		i("cset x3, eq", writes(x(3))).wrong(FlagsRead),
		i("eor x3, x3, x1", reads(x(1)), writes(x(3))).wrong(RegisterRead),
		i("madd x4, x1, x2, x3", reads(x(1), x(2)), writes(x(4))).wrong(RegisterRead),
		i("mla v4.4s, v1.4s, v2.4s", reads(v(1, 128), v(2, 128)), writes(all(4))).wrong(RegisterRead),
		i("ldr x3, [x1]", reads(x(1)), writes(x(3))).wrong(MemoryTouched),
		i("str x3, [x1]", reads(x(1), x(3))).wrong(MemoryTouched),
		i("ldp x3, x4, [x1]", reads(x(1)), writes(x(3), x(4)), loads(at(r(1), 0), 8)).wrong(MemoryTouched),
		i("ldur x3, [x1, #-8]", reads(x(1)), writes(x(3)), loads(at(r(1), 0), 8)).wrong(MemoryTouched),
		i("ldadd x3, x2, [x1]", reads(x(3), x(1)), writes(x(2)), loads(at(r(1), 0), 8)).wrong(MemoryTouched),
		i("ldadd w3, w2, [x1]", reads(w(3), x(1)), writes(x(2)), stores(at(r(1), 0), 4)).wrong(MemoryRead),
		i("str x3, [sp, #-16]!", reads(x(3), s), writes(s), stack(-16)).wrong(MemoryWritten),
		i("sub sp, sp, #48", reads(s), writes(s), stack(-32)).wrong(StackPointer),
		i("add x3, x1, x2, lsl #3", reads(x(1), x(2)), writes(x(3)), move(x(3), addressOf(indexed(r(1), r(2), 4, 0)))).wrong(MoveValue),
		i("sxtw x3, w1", reads(w(1)), writes(x(3)), move(x(3), fromReg(r(1), 0))).wrong(MoveValue),
		i("msr fpcr, x3", reads(x(3))).option("fpcr").wrong(ControlWritten),
		i("add z3.s, p1/m, z3.s, z2.s", reads(all(3), all(2)), writes(all(3))).wrong(RegisterRead),
	}
	return append(right, wrong...)
}

func b8(r asm.Reg) asm.RegUse { return use(r, 8) }
