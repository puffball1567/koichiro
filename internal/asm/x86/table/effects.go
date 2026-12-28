package table

import (
	"reflect"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// merge adds to e what b reads, if they agree in everything else: two encodings of one instruction
// may be described with different parts of a register read. Reading more than is used does no harm.
func merge(e *asm.Effects, b asm.Effects) bool {
	registers := func(uses []asm.RegUse) []asm.Reg {
		var out []asm.Reg
		for _, u := range uses {
			if u.Reg != reg.Other {
				out = append(out, u.Reg)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	if !slices.Equal(registers(e.Reads), registers(b.Reads)) {
		return false
	}
	reads := slices.Clone(e.Reads)
	for _, u := range b.Reads {
		i := slices.IndexFunc(reads, func(r asm.RegUse) bool { return r.Reg == u.Reg && r.Low == u.Low })
		if i < 0 {
			reads = append(reads, u)
		} else {
			reads[i].Bits = max(reads[i].Bits, u.Bits)
		}
	}
	e.Reads, b.Reads = reads, reads
	return reflect.DeepEqual(*e, b)
}

// building collects Effects. The registers of addresses are kept apart to come after the values.
type building struct {
	asm.Effects
	addresses []asm.RegUse
	pointer   []asm.Reg // operands that are the address of an access, and what a string instruction steps
}

func (b *building) reads(u ...asm.RegUse)  { b.Reads = append(b.Reads, u...) }
func (b *building) writes(u ...asm.RegUse) { b.Writes = append(b.Writes, u...) }

func whole(r asm.Reg) asm.RegUse {
	u := asm.RegUse{Reg: r, Bits: 64}
	switch {
	case between(r, reg.ZMM0, 32):
		u.Bits = 512
	case between(r, reg.TMM0, 8):
		u.Bits = tileBits
	case between(r, reg.ST0, 8):
		u.Bits = 80
	}
	return u
}

func (b *building) address(m asm.Mem) {
	for _, r := range []asm.Reg{m.Base, m.Index, m.Segment} {
		if r != asm.NoReg && r != reg.RIP {
			b.addresses = append(b.addresses, whole(r))
		}
	}
}

func (b *building) access(m asm.Mem, bits int, a access) {
	b.address(m)
	b.Memory = append(b.Memory, asm.Access{Mem: m, Bytes: bits / 8, Read: a&read != 0, Write: a&write != 0, Maybe: a&maybe != 0})
}

func (b *building) state(first asm.Reg, n int, a access) {
	for i := range n {
		if a&read != 0 {
			b.reads(whole(first + asm.Reg(i)))
		}
		if a&write != 0 {
			b.writes(whole(first + asm.Reg(i)))
		}
	}
}

// other is the use of a register that has no number of its own.
func (b *building) other(a access) {
	if a&read != 0 {
		b.reads(whole(reg.Other))
	}
	if a&write != 0 {
		b.writes(whole(reg.Other))
		b.System = true
	}
}

// written is the part of a register that a write to u changes.
func (f *form) written(o operand, u asm.RegUse, first bool) asm.RegUse {
	if o.kind == fixed && f.tags["vex"] && between(u.Reg, reg.ZMM0, 32) {
		u.Low, u.Bits = 0, 512
	}
	switch o.kind {
	case general, fixed:
		if between(u.Reg, reg.RAX, 32) || isBound(u.Reg) {
			if u.Low == 0 && (u.Bits == 32 || first && f.tags["nd"]) {
				u.Bits = 64
			}
			return u
		}
	}
	switch {
	case o.kind == vector && f.tags["vex"]:
		u.Low, u.Bits = 0, 512
	case o.kind == mmx:
		u.Low, u.Bits = 0, 80 // the rest of the x87 register is set
	}
	return u
}

// finish puts the registers of addresses after the others, and tells which are used for nothing else.
func (b *building) finish() asm.Effects {
	var reads []asm.RegUse
	add := func(u asm.RegUse) {
		if !slices.Contains(reads, u) {
			reads = append(reads, u)
		}
	}
	values := map[asm.Reg]bool{}
	for _, u := range b.Reads {
		values[u.Reg] = !slices.Contains(b.pointer, u.Reg)
		add(u)
	}
	for _, u := range b.addresses {
		add(u)
	}
	b.Reads = reads
	for _, a := range b.Memory {
		for _, r := range []asm.Reg{a.Mem.Base, a.Mem.Index, a.Mem.Segment} {
			if r != asm.NoReg && r != reg.RIP && !values[r] && !slices.Contains(b.Addressing, r) {
				b.Addressing = append(b.Addressing, r)
			}
		}
	}
	return b.Effects
}

// effects puts together what a form does with the operands of the text.
func effects(q *request, m match) (asm.Effects, error) {
	b, f := &building{}, m.form
	masked := q.mask != asm.NoReg
	hint := f.tags["hint"] || f.tags["nop"] || strings.Contains(m.name, "erpf0") || strings.Contains(m.name, "erpf1")
	for i, o := range f.operands {
		var t asm.Operand
		if m.text[i] >= 0 {
			t = q.Operands[m.text[i]]
		}
		switch o.kind {
		case general, vector, mmx, opmask, tile, stack87:
			if m.text[i] < 0 { // only x87 leaves out a register: the second of the stack
				t.Reg = asm.RegUse{Reg: reg.ST0 + 1, Bits: 80}
			}
			if f.tags["nop"] {
				continue
			}
			u := t.Reg
			if o.kind != general {
				u = asm.RegUse{Reg: t.Reg.Reg, Bits: o.bits}
				if o.used != 0 {
					u.Bits, u.Low = o.used, lowest(m.name, f, i)
				}
			}
			if o.count > 1 && isBound(u.Reg) {
				return asm.Effects{}, refuse(q.Form, "a group of registers that is not known")
			}
			for n := range o.count {
				u := u
				if o.count > 1 {
					first := map[kind]asm.Reg{vector: reg.ZMM0, opmask: reg.K0, tile: reg.TMM0}[o.kind]
					u.Reg = first + (u.Reg-first)/asm.Reg(o.count)*asm.Reg(o.count) + asm.Reg(n)
				}
				merges := masked && !q.zeroing && !f.tags["select"] && m.text[i] == 0 && o.access&write != 0 &&
					o.kind != opmask // a comparison clears what is not selected
				if o.access&(read|maybe) != 0 || merges {
					r := u
					if o.access&maybeWrite != 0 && r.Bits == 32 && r.Low == 0 && o.kind == general {
						r.Bits = 64 // the upper half stays too where nothing is written
					}
					b.reads(r)
				}
				if o.access&write != 0 {
					b.writes(f.written(o, u, m.text[i] == 0))
				}
			}
		case segment, control, debug, bounds, fixed:
			name := o.name
			if o.kind != fixed {
				name = t.Name
			}
			b.named(f, o, name)
		case memory, vectorMemory:
			mem, a := t.Mem, o.access
			if o.hidden {
				mem = hiddenMemory(q, o)
				b.pointer = append(b.pointer, mem.Base)
			}
			if hint {
				b.address(mem)
				continue
			}
			bits := o.bits
			if t.Broadcast {
				bits = o.element
			}
			if masked && (f.tags["fault"] || a&write != 0) || f.tags["maskop"] || f.tags["gather"] ||
				f.tags["fault"] && strings.HasPrefix(m.name, "cfcmov") {
				a |= maybe
			}
			if o.kind == vectorMemory {
				mem.Unknown, bits = true, 0
			}
			if strings.HasPrefix(m.name, "xsave") || strings.HasPrefix(m.name, "xrstor") {
				bits = 0 // by the state that is enabled and asked for
			}
			if o.bits == 0 {
				mem.Unknown = true // the rows of a tile, at a distance that the index gives
			}
			b.access(mem, bits, a)
		case address: // a value here, not an access
			for _, r := range []asm.Reg{t.Mem.Base, t.Mem.Index, t.Mem.Segment} {
				if r != asm.NoReg && r != reg.RIP {
					b.reads(whole(r))
				}
			}
		}
	}
	if masked {
		b.reads(whole(q.mask))
		if f.tags["kw"] {
			b.writes(whole(q.mask))
		}
	}
	if f.tags["rf"] {
		b.ReadsFlags = true
	}
	if f.tags["wf"] || f.tags["wd"] {
		b.WritesFlags = true
	}
	if f.tags["mxcsr"] || f.tags["x87"] || f.tags["rd"] {
		b.reads(whole(reg.Other))
	}
	if f.tags["ring0"] || f.tags["wsys"] {
		b.System = true
	}
	for _, s := range []struct {
		tag   string
		first asm.Reg
		n     int
		a     access
	}{
		{"sr", reg.ZMM0, 32, read}, {"sw", reg.ZMM0, 32, write}, {"fr", reg.ST0, 8, read}, {"fw", reg.ST0, 8, write},
	} {
		if f.tags[s.tag] {
			b.state(s.first, s.n, s.a)
		}
	}
	if err := special(q, m, b); err != nil {
		return asm.Effects{}, err
	}
	return b.finish(), nil
}

// named adds the use of a register that the form names.
func (b *building) named(f *form, o operand, name string) {
	switch name {
	case "rip", "eip", "rflags", "eflags", "flags": // Flow, and ReadsFlags and WritesFlags
		if name[0] != 'e' && name != "rip" && o.access&read != 0 {
			b.reads(whole(reg.Other)) // the flags of the system too
		}
		return
	case "x87status":
		if o.access&read != 0 {
			b.reads(whole(reg.Other))
		}
		return
	case "x87push", "x87pop", "x87pop2": // every register gets another number
		b.state(reg.ST0, 8, read|write)
		return
	}
	use, ok := lookup(name)
	if !ok {
		b.other(o.access)
		return
	}
	if use.Reg == reg.FS || use.Reg == reg.GS {
		b.System = b.System || o.access&write != 0
	}
	if o.access&(read|maybe) != 0 {
		r := use
		if o.access&maybeWrite != 0 && r.Bits == 32 {
			r.Bits = 64
		}
		b.reads(r)
	}
	if o.access&write != 0 {
		b.writes(f.written(o, use, false))
	}
}

func hiddenMemory(q *request, o operand) asm.Mem {
	if o.at == "0" {
		return asm.Mem{Base: q.Operands[0].Reg.Reg}
	}
	base, _, indexed := strings.Cut(o.at, "+")
	use, _ := lookup(base)
	return asm.Mem{Base: use.Reg, Unknown: indexed}
}
