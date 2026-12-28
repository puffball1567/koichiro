package table

import (
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

var (
	// Instructions that go to a place the text does not say, or that hand control to a monitor,
	// an enclave or a debugger that may change any register before it returns.
	transfers = set(`call_far jmp_far ret_far iret iretd iretq sysret sysexit sysenter erets eretu uiret rsm
		vmcall vmmcall vmlaunch vmresume vmrun skinit getsec tdcall seamcall seamret seamops enclu encls enclv`)
	stops = set("ud0 ud1 ud2 udb")
	// Instructions that may leave a register, or its upper half, as it was: without an answer, without
	// the feature, where the system carries them out itself, or repeated no times.
	keeps = set("bsf bsr lar lsl rdsspd rdsspq sldt smsw str rep_lodsd rep_lodsq rep_lodsw rep_lodsb")
	// Instructions that reach memory which neither their operands nor the data files say.
	outside = set(`bndldx bndstx llwpcb slwpcb lwpins lwpval pconfig pbndkb vmsave vmload
		rep_xcryptcbc rep_xcryptcfb rep_xcryptctr rep_xcryptecb rep_xcryptofb rep_xsha1 rep_xsha256 rep_xstore xstore`)
	// Instructions that change the machine without an operand that shows it.
	system = set(`int1 int3 vmfunc wrpkru invlpgb tlbsync saveprevssp setssbsy rstorssp clrssbsy stgi clgi mcommit
		loadiwkey hreset senduipi psmash pvalidate rmpadjust rmpupdate ptwrite xabort uwrmsr rdmsrlist wrmsrlist
		invept invvpid bsrinit clui stui xresldtrk xsusldtrk ldtilecfg tilerelease fninit fldenv frstor
		fxrstor fxrstor64 xrstor xrstor64 xrstors xrstors64 fnsave
		in out insb insw insd outsb outsw outsd rep_insb rep_insw rep_insd rep_outsb rep_outsw rep_outsd`)
	// Instructions of the system that only read its state.
	readsSystem = set("rdmsr vmread rdpmc urdmsr sttilecfg")
	lines       = set("clflush clflushopt clwb")
	sizeless    = set(`fxsave fxsave64 fxrstor fxrstor64 fnstenv fldenv fnsave frstor clflush clflushopt clwb cldemote
		invlpg enqcmd enqcmds movdir64b cmpxchg8b cmpxchg16b ldtilecfg sttilecfg lgdt lidt sgdt sidt`)
	wider = set(`extractps movmskpd movmskps pextrb pextrw pinsrb pinsrw pmovmskb vextractps vmovmskpd vmovmskps
		vpextrb vpextrw vpinsrb vpinsrw vpmovmskb vmovw lsl lar mov verr verw lldt ltr lmsw vpbroadcastb vpbroadcastw`)
	zeroes = set(`xor sub pxor xorps xorpd vpxor vxorps vxorpd vpxord vpxorq psubb psubw psubd psubq
		vpsubb vpsubw vpsubd vpsubq kxorb kxorw kxord kxorq`)
	// The data files give the size of what is used of a register, not that it is the upper half.
	// These use that of the last operand, and those of upperFirst that of the first.
	upperLast  = set(`movhlps vmovhlps unpckhps unpckhpd punpckhbw punpckhwd punpckhdq punpckhqdq`)
	upperFirst = set(`movhps movhpd movlhps`)
	stores     = set(`movnti movntdq movntps movntpd movntq movntss movntsd movdiri vmovntdq vmovntps vmovntpd`)
	wholeMoves = set(`mov movq movd vmovq vmovd movaps movapd movups movupd movdqa movdqu lddqu movntdqa
		vmovaps vmovapd vmovups vmovupd vmovdqa vmovdqu vlddqu vmovntdqa vmovdqa32 vmovdqa64 vmovdqu8 vmovdqu16
		vmovdqu32 vmovdqu64 movss movsd vmovss vmovsd movlps movlpd kmovb kmovw kmovd kmovq movzx movrs`)
)

// anySize: the size in the text says nothing about the access, as compilers write what they like.
func anySize(name string, bits int) bool {
	return sizeless[name] || strings.HasPrefix(name, "prefetch") || strings.HasPrefix(name, "xsave") ||
		strings.HasPrefix(name, "xrstor") || name == "nop"
}

// widens: assemblers accept the register of 64 bits, or of 32 for a source of 16, for the same
// instruction: the result is extended to it, and only the low part of a source is used.
func widens(name string, f *form, at int) bool {
	o := f.operands[at]
	if (name == "lar" || name == "lsl") && at == 0 {
		return false
	}
	if name == "mov" && f.operands[0].kind != segment && f.operands[len(f.operands)-1].kind != segment {
		return false
	}
	return wider[name] && o.bits >= 16
}

// lowest is the first bit that is used of an operand of which only a half is.
func lowest(name string, f *form, i int) int {
	o, last := f.operands[i], i == len(f.operands)-1
	stored := f.operands[0].kind == memory
	switch {
	case o.used == 0 || o.used != o.bits/2:
		return 0
	case upperLast[name] && last, upperFirst[name] && i == 0,
		strings.Contains(name, "movhp") && stored && last,
		(name == "vmovlps" || name == "vmovlpd") && i == 1 && len(f.operands) == 3:
		return o.used
	}
	return 0
}

func lockable(q *request) bool {
	memory := false
	for _, o := range q.Operands {
		memory = memory || o.Kind == asm.OperandMem
	}
	for _, c := range candidates(q.Mnemonic, q.Dialect) {
		switch c.name {
		case "adc", "add", "and", "btc", "btr", "bts", "cmpxchg", "cmpxchg8b", "cmpxchg16b", "dec", "inc", "neg", "not",
			"or", "sbb", "sub", "xadd", "xchg", "xor":
			return memory
		}
	}
	return false
}

// known returns the value of an immediate that is a number.
func known(o asm.Operand) (int64, bool) { return o.Imm, o.Kind == asm.OperandImm && o.Symbol == "" }

// special adds what does not follow from the operands: flow, the stack, the values that registers
// get, and what the data files leave out.
func special(q *request, m match, b *building) error {
	ops, name := q.Operands, m.name
	sp := func(add int64) asm.Mem { return asm.Mem{Base: reg.RSP, Disp: add} }
	move := func(to asm.RegUse, from asm.Expr) { b.Moves = append(b.Moves, asm.Move{To: to, From: from}) }
	full := func(r asm.Reg) asm.RegUse { return asm.RegUse{Reg: r, Bits: 64} }
	// The change of the stack pointer: once as a use of the register, and once as a value.
	stack := func(add int64) {
		b.Stack = add
		b.address(sp(0))
		b.writes(full(reg.RSP))
		move(full(reg.RSP), asm.Expr{Kind: asm.ExprReg, Reg: reg.RSP, Const: add})
	}
	switch {
	case outside[name]:
		return refuse(q.Form, "it reaches memory that its operands do not say")
	case transfers[name]:
		b.Flow, b.System, b.Reads, b.Writes = asm.Transfer, true, nil, nil
		return nil
	case stops[name]:
		b.Flow, b.Reads, b.addresses, b.Memory = asm.Stop, nil, nil, nil
		return nil
	case system[name]:
		b.System = true
	case readsSystem[name]:
		b.System = false
	case strings.HasPrefix(name, "vgf2p8affine") && slices.ContainsFunc(ops, func(o asm.Operand) bool { return o.Broadcast && o.Mem.Disp != 0 }):
		// LLVM writes the displacement as if the memory had one byte, and the processor takes it times 8
		return refuse(q.Form, "assemblers differ in the address; put it into a register, without a displacement")
	case name == "rdpru":
		b.reads(full(reg.RCX)) // the manual names ecx, but processors look at all of it
	case lines[name]:
		b.Memory[0].Bytes = 1
	case (strings.HasPrefix(name, "ccmp") || strings.HasPrefix(name, "ctest")) && !strings.HasSuffix(name, "tt"):
		b.ReadsFlags = true
	}
	if mov := name == "mov" && len(ops) == 2 && m.form.tags["ring0"]; mov {
		b.System = ops[1].Reg.Reg != reg.Other && !numbered(ops[1].Name, "cr") && !numbered(ops[1].Name, "dr") && !numbered(ops[1].Name, "db")
	}

	if name == "mov" && len(ops) == 2 && m.form.operands[1].kind == segment && ops[0].Kind == asm.OperandReg && ops[0].Reg.Bits == 16 {
		// Some assemblers leave out the prefix for 16 bits, and then the whole register is written.
		b.reads(full(ops[0].Reg.Reg))
		b.writes(full(ops[0].Reg.Reg))
	}

	if keeps[name] {
		for _, u := range b.Writes {
			if between(u.Reg, reg.RAX, 32) || isBound(u.Reg) {
				b.reads(full(u.Reg))
			}
		}
	}

	switch name {
	case "call":
		b.Flow = asm.Call
		b.access(sp(-8), 64, write)
		return destination(q, b)
	case "jmp", "jmpabs":
		b.Flow = asm.Jump
		return destination(q, b)
	case "ret":
		b.Flow = asm.Return
		n := int64(8)
		if len(ops) == 1 {
			size, ok := known(ops[0])
			if !ok || size < 0 || size > 0xffff {
				return refuse(q.Form, "a number of bytes that is not known")
			}
			n += size
		}
		b.access(sp(0), 64, read)
		stack(n)
		return nil
	case "loop", "loope", "loopne":
		move(full(reg.RCX), asm.Expr{Kind: asm.ExprReg, Reg: reg.RCX, Const: -1})
		b.Flow = asm.Branch
		return destination(q, b)
	case "jecxz", "jrcxz", "xbegin":
		b.Flow = asm.Branch
		return destination(q, b)
	case "syscall":
		b.Flow, b.System = asm.Syscall, false
		return nil
	case "int":
		n, ok := known(ops[0])
		switch {
		case ok && n == 3:
			b.System = true
		case ok && n == 0x29: // the fast failure of Windows
			b.Flow = asm.Stop
		default:
			b.Flow, b.System = asm.Transfer, true
		}
		return nil
	case "extrq", "insertq":
		b.reads(asm.RegUse{Reg: ops[0].Reg.Reg, Bits: 64})
		if len(ops) == 2 { // insertq has the place and the length in the upper half
			b.reads(asm.RegUse{Reg: ops[1].Reg.Reg, Bits: 128})
		}
		for i := range b.Writes {
			b.Writes[i].Bits = 128 // the upper half is undefined, not kept
		}
	case "enter":
		size, ok := known(ops[0])
		level, ok2 := known(ops[1])
		if !ok || !ok2 || level != 0 || size < 0 || size > 0xffff || m.form.size != 64 {
			return refuse(q.Form, "a stack frame that is not known")
		}
		b.access(sp(-8), 64, write)
		b.stores(asm.Expr{Kind: asm.ExprReg, Reg: reg.RBP})
		b.access(sp(-8-size), 64, write|maybe) // the processor tests that the new top can be written
		stack(-8 - size)
		move(full(reg.RBP), asm.Expr{Kind: asm.ExprReg, Reg: reg.RSP, Const: -8})
		return nil
	case "leave":
		if m.form.size != 64 {
			return refuse(q.Form, "a stack frame of 16 bits")
		}
		move(full(reg.RSP), asm.Expr{Kind: asm.ExprReg, Reg: reg.RBP, Const: 8})
		move(full(reg.RBP), asm.Expr{Kind: asm.ExprLoad, Mem: asm.Mem{Base: reg.RBP}})
		return nil
	case "vfpclassph", "vfpclasssh": // as those of other sizes
		b.reads(whole(reg.Other))
	case "cld":
		b.System = false
	case "std":
		b.System = true
	case "bt", "btc", "btr", "bts":
		// The number of a bit in a register may be larger than the operand and moves the address.
		if len(b.Memory) == 1 && ops[1].Kind == asm.OperandReg {
			b.Memory[0].Mem.Unknown = true
		}
		return nil
	case "clzero": // the line that the address is in
		b.pointer = append(b.pointer, reg.RAX)
		b.access(asm.Mem{Base: reg.RAX, Unknown: true}, 512, write)
	case "monitor", "monitorx":
		b.pointer = append(b.pointer, reg.RAX)
		b.access(asm.Mem{Base: reg.RAX}, 8, read)
	case "mwaitx":
		b.reads(asm.RegUse{Reg: reg.RBX, Bits: 32})
	case "umonitor":
		b.pointer = append(b.pointer, ops[0].Reg.Reg)
		b.access(asm.Mem{Base: ops[0].Reg.Reg}, 8, read)
	case "enqcmd", "enqcmds":
		b.pointer = append(b.pointer, ops[0].Reg.Reg)
		b.access(asm.Mem{Base: ops[0].Reg.Reg}, 512, write)
	case "rdmsrlist", "wrmsrlist":
		b.pointer = append(b.pointer, reg.RSI, reg.RDI)
		b.access(asm.Mem{Base: reg.RSI}, 0, read|maybe)
		b.access(asm.Mem{Base: reg.RDI}, 0, map[string]access{"rdmsrlist": write, "wrmsrlist": read}[name]|maybe)
	case "vzeroall", "vzeroupper": // of the first 16 registers, whatever others there are
		b.Writes = nil
		for i := range asm.Reg(16) {
			if name == "vzeroupper" {
				b.writes(asm.RegUse{Reg: reg.ZMM0 + i, Low: 128, Bits: 384})
				continue
			}
			b.writes(whole(reg.ZMM0 + i))
			move(whole(reg.ZMM0+i), asm.Expr{Kind: asm.ExprConst})
		}
	case "fxsave", "fxsave64", "fxrstor", "fxrstor64":
		for _, list := range [][]asm.RegUse{b.Reads, b.Writes} {
			for i := range list {
				list[i].Bits = min(list[i].Bits, 128)
			}
		}
	case "ldtilecfg", "tilerelease":
		b.state(reg.TMM0, 8, write)
		b.other(write)
	case "bsrinit":
		b.other(write)
	case "fninit":
		b.state(reg.ST0, 8, read|write) // the registers stay, but get other numbers
	case "fldenv", "frstor", "fnsave", "fnclex":
		switch name {
		case "frstor":
			b.state(reg.ST0, 8, write)
		case "fldenv":
			b.state(reg.ST0, 8, read|write)
		}
		b.writes(whole(reg.Other))
	case "fincstp", "fdecstp":
		b.state(reg.ST0, 8, read|write)
	case "ffree", "ffreep":
		b.System = false
		b.Writes = nil
		b.state(reg.ST0, 8, read|write)
	case "emms", "femms": // only what is said of the registers changes, not what they hold
		b.state(reg.ST0, 8, read)
	case "swapgs":
		b.reads(whole(reg.Other))
		b.writes(whole(reg.Other))
	}
	switch {
	case strings.HasPrefix(name, "xsave"):
		b.state(reg.TMM0, 8, read)
		b.state(reg.K0, 8, read)
		b.reads(whole(reg.Other))
	case strings.HasPrefix(name, "xrstor"):
		b.state(reg.ZMM0, 32, read) // what is not asked for stays
		b.state(reg.ST0, 8, read)
		b.state(reg.TMM0, 8, read|write)
		b.state(reg.K0, 8, read|write)
		b.writes(whole(reg.Other))
	case strings.HasPrefix(name, "fxrstor"):
		b.writes(whole(reg.Other))
	case strings.HasPrefix(name, "j") && m.form.tags["rf"]:
		b.Flow = asm.Branch
		return destination(q, b)
	}

	if m.form.push != 0 || m.form.pop != 0 {
		return pushOrPop(q, m, b, stack)
	}
	if ops := q.Operands; len(ops) == 2 && len(b.Memory) == 1 && q.mask == asm.NoReg {
		from, ok := asm.Expr{}, false
		switch {
		case (wholeMoves[name] || stores[name]) && ops[0].Kind == asm.OperandMem:
			from, ok = plain(ops[1])
		case name == "xchg" && ops[0].Kind == asm.OperandMem:
			from, ok = plain(ops[1])
		case name == "xchg":
			from, ok = plain(ops[0])
		}
		if ok {
			b.stores(from)
		}
	}
	moves(q, m, b)
	return nil
}

// stores says what the last access puts into memory: one value of its whole size.
func (b *building) stores(from asm.Expr) {
	a := &b.Memory[len(b.Memory)-1]
	a.Stored = []asm.Stored{{Bytes: a.Bytes, From: from}}
}

// plain is the value of a register whose low bits are used, or of an immediate.
func plain(o asm.Operand) (asm.Expr, bool) {
	switch {
	case o.Kind == asm.OperandReg:
		return asm.Expr{Kind: asm.ExprReg, Reg: o.Reg.Reg}, o.Reg.Low == 0 && !between(o.Reg.Reg, reg.RIP, 4)
	case o.Kind == asm.OperandImm && o.Symbol == "":
		return asm.Expr{Kind: asm.ExprConst, Const: o.Imm}, true
	case o.Kind == asm.OperandImm && !openSymbol(o):
		return asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: o.Symbol, Disp: o.Imm}}, true
	}
	return asm.Expr{}, false
}

// openSymbol: the immediate is an operand of a value that is not known.
func openSymbol(o asm.Operand) bool { return strings.Contains(o.Symbol, "\u27e8") }

func destination(q *request, b *building) error {
	o := q.Operands[0]
	switch o.Kind {
	case asm.OperandTarget:
		b.Dest = o.Dest
	case asm.OperandImm:
		b.Dest = asm.Dest{Symbol: o.Symbol}
	case asm.OperandReg:
		b.Dest = asm.Dest{Reg: o.Reg.Reg}
	case asm.OperandMem:
		mem := o.Mem
		b.Dest = asm.Dest{Mem: &mem}
	}
	if b.Dest == (asm.Dest{}) {
		return refuse(q.Form, "a target that is not known")
	}
	return nil
}

func pushOrPop(q *request, m match, b *building, stack func(int64)) error {
	ops := q.Operands
	if len(ops) == 1 && ops[0].Kind == asm.OperandReg && (ops[0].Reg.Reg == reg.FS || ops[0].Reg.Reg == reg.GS) &&
		(q.Mnemonic == "push" || q.Mnemonic == "pop") {
		// GNU as and older versions of LLVM take 8 bytes, LLVM 18 takes 2
		return refuse(q.Form, "assemblers differ in the size; pushq and popq say it")
	}
	if n := m.form.push; n != 0 {
		b.access(asm.Mem{Base: reg.RSP, Disp: -int64(n)}, n*8, write)
		if len(ops) == 1 {
			if from, ok := plain(ops[0]); ok {
				b.stores(from)
			}
		}
		stack(-int64(n))
		return nil
	}
	n := m.form.pop
	// The address of a destination in memory is taken after the stack pointer has moved.
	for i := range b.Memory {
		if b.Memory[i].Mem.Base == reg.RSP {
			b.Memory[i].Mem.Disp += int64(n)
		}
	}
	b.Memory = append([]asm.Access{{Mem: asm.Mem{Base: reg.RSP}, Bytes: n, Read: true}}, b.Memory...)
	for _, o := range ops {
		if o.Kind == asm.OperandReg && o.Reg.Reg == reg.RSP { // the value read stays, not the sum
			b.reads(whole(reg.RSP))
			if len(ops) == 1 && n == 8 {
				b.Moves = append(b.Moves, asm.Move{To: whole(reg.RSP), From: asm.Expr{Kind: asm.ExprLoad, Mem: asm.Mem{Base: reg.RSP}}})
				return nil
			}
			return refuse(q.Form, "a part of the stack pointer")
		}
	}
	stack(int64(n))
	if len(ops) == 1 && ops[0].Kind == asm.OperandReg && (between(ops[0].Reg.Reg, reg.RAX, 32) || isBound(ops[0].Reg.Reg)) {
		b.Moves = append(b.Moves, asm.Move{To: ops[0].Reg, From: asm.Expr{Kind: asm.ExprLoad, Mem: asm.Mem{Base: reg.RSP}}})
	}
	return nil
}

// moves adds the values that registers get where they can be said.
func moves(q *request, m match, b *building) {
	ops, name := q.Operands, m.name
	if len(ops) == 0 || ops[0].Kind != asm.OperandReg && name != "xadd" && name != "xchg" && name != "cmpxchg" {
		return
	}
	if q.mask != asm.NoReg || strings.HasPrefix(name, "cfcmov") {
		return
	}
	numberedRegister := func(u asm.RegUse) bool { return u.Reg != asm.NoReg && !between(u.Reg, reg.RIP, 4) }
	for _, o := range ops {
		if o.Kind == asm.OperandReg && !numberedRegister(o.Reg) {
			return
		}
	}
	add := func(to asm.RegUse, from asm.Expr, maybe bool) {
		b.Moves = append(b.Moves, asm.Move{To: to, From: from, Maybe: maybe})
	}
	// value is what an operand holds, if its low bits are the first of a register or of memory.
	value := func(o asm.Operand) (asm.Expr, bool) {
		switch o.Kind {
		case asm.OperandReg:
			return asm.Expr{Kind: asm.ExprReg, Reg: o.Reg.Reg}, o.Reg.Low == 0
		case asm.OperandMem:
			return asm.Expr{Kind: asm.ExprLoad, Mem: o.Mem}, !o.Broadcast
		}
		return asm.Expr{}, false
	}
	last := ops[len(ops)-1]
	to := ops[0].Reg

	switch {
	case zeroes[name] && len(ops) >= 2 && last.Kind == asm.OperandReg && ops[len(ops)-2].Reg == last.Reg && ops[len(ops)-2].Kind == asm.OperandReg:
		b.Reads = nil // the value read does not matter
		if m.form.operands[0].kind != general {
			to = b.Writes[0]
		}
		add(to, asm.Expr{Kind: asm.ExprConst}, false)
	case name == "mov" && last.Kind == asm.OperandImm:
		n, ok := known(last)
		switch {
		case ok:
			if to.Bits < 64 {
				n &= 1<<to.Bits - 1
			}
			add(to, asm.Expr{Kind: asm.ExprConst, Const: n}, false)
		case !openSymbol(last):
			add(to, asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: last.Symbol, Disp: last.Imm}}, false)
		}
	case name == "lea":
		add(to, asm.Expr{Kind: asm.ExprAddress, Mem: last.Mem}, false)
	case name == "xchg":
		for i := range ops {
			if from, ok := value(ops[1-i]); ok && ops[i].Kind == asm.OperandReg {
				add(ops[i].Reg, from, false)
			}
		}
	case name == "xadd":
		if from, ok := value(ops[0]); ok && ops[0].Reg != ops[1].Reg {
			add(ops[1].Reg, from, false)
		}
	case name == "cmpxchg":
		bits := m.form.size
		if bits == 0 {
			bits = 8
		}
		if from, ok := value(ops[0]); ok && from.Reg != reg.RAX { // rax compared with itself gets the new value
			add(asm.RegUse{Reg: reg.RAX, Bits: bits}, from, true)
		}
	case (name == "add" || name == "sub" || name == "inc" || name == "dec") && to.Bits == 64:
		n, ok := int64(1), true
		source := ops[0]
		if name == "add" || name == "sub" {
			n, ok = known(last)
			source = ops[len(ops)-2]
		} else {
			source = last
		}
		if name == "sub" || name == "dec" {
			n = -n
		}
		if ok && source.Kind == asm.OperandReg {
			add(to, asm.Expr{Kind: asm.ExprReg, Reg: source.Reg.Reg, Const: n}, false)
			if to.Reg == reg.RSP && source.Reg.Reg == reg.RSP {
				b.Stack = n
			}
		}
	case strings.HasPrefix(name, "cmov") && len(ops) == 2:
		if from, ok := value(last); ok {
			add(to, from, true)
		}
	case (wholeMoves[name] || name == "movsx" || name == "movsxd") && len(ops) == 2:
		from, ok := value(last)
		if !ok {
			return
		}
		bits := min(to.Bits, m.form.operands[len(m.form.operands)-1].bits)
		if used := m.form.operands[len(m.form.operands)-1].used; used != 0 {
			bits = min(bits, used)
		}
		if n, ok := map[string]int{"kmovb": 8, "kmovw": 16, "kmovd": 32, "vmovd": 32, "vmovq": 64}[name]; ok {
			bits = n
		}
		if name == "mov" && last.Kind == asm.OperandReg && last.Reg.Bits != to.Bits {
			return
		}
		add(asm.RegUse{Reg: to.Reg, Low: to.Low, Bits: bits}, from, false)
	}
}
