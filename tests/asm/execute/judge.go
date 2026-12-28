package main

import (
	"encoding/hex"
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	armreg "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Kind is what a claim is wrong about.
type Kind string

const (
	RegisterWritten Kind = "a register changes that is not claimed"
	RegisterRead    Kind = "a register is read that is not claimed"
	FlagsWritten    Kind = "the flags change"
	FlagsRead       Kind = "the flags are read"
	ControlWritten  Kind = "control state changes"
	MemoryWritten   Kind = "memory changes that is not claimed"
	MemoryRead      Kind = "memory is read that is not claimed"
	MemoryTouched   Kind = "memory is touched that is not claimed"
	StackPointer    Kind = "the stack pointer"
	MoveValue       Kind = "a move gives another value"
	Broke           Kind = "it cannot be contained"
)

// Finding is a difference between a claim and the processor.
type Finding struct {
	Kind Kind
	Text string
}

// mask is a set of bits of a register, the lowest first.
type mask [64]byte

func (m *mask) add(low, n int) {
	for b := max(low, 0); b < low+n && b < 512; b++ {
		m[b/8] |= 1 << (b % 8)
	}
}

func (m mask) without(o mask) mask {
	for i := range m {
		m[i] &^= o[i]
	}
	return m
}

func (m mask) and(o mask) mask {
	for i := range m {
		m[i] &= o[i]
	}
	return m
}

func (m mask) or(o mask) mask {
	for i := range m {
		m[i] |= o[i]
	}
	return m
}

func (m mask) empty() bool { return m == mask{} }

// String names the bits from the first to the last.
func (m mask) String() string {
	first, last := -1, 0
	for i, b := range m {
		if b == 0 {
			continue
		}
		if first < 0 {
			first = 8*i + bits.TrailingZeros8(b)
		}
		last = 8*i + 7 - bits.LeadingZeros8(b)
	}
	return fmt.Sprintf("bits %d to %d", first, last)
}

func claimed(uses []asm.RegUse) map[asm.Reg]mask {
	m := map[asm.Reg]mask{}
	for _, u := range uses {
		one := m[u.Reg]
		one.add(u.Low, u.Bits)
		m[u.Reg] = one
	}
	return m
}

// The registers as the harness names them.
func registerNames(arch asm.Arch) map[string]asm.Reg {
	names := map[string]asm.Reg{}
	numbered := func(name string, first asm.Reg, from, n int) {
		for i := from; i < n; i++ {
			names[name+strconv.Itoa(i)] = first + asm.Reg(i-from)
		}
	}
	if arch == asm.X8664 {
		for i, n := range []string{"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi"} {
			names[n] = x86reg.RAX + asm.Reg(i)
		}
		numbered("r", x86reg.R8, 8, 16)
		numbered("zmm", x86reg.ZMM0, 0, 32)
		numbered("k", x86reg.K0, 0, 8)
		numbered("st", x86reg.ST0, 0, 8)
		return names
	}
	numbered("x", armreg.X0, 0, 31)
	names["sp"] = armreg.SP
	numbered("z", armreg.Z0, 0, 32)
	numbered("p", armreg.P0, 0, 16)
	names["ffr"] = armreg.FFR
	return names
}

func registerName(arch asm.Arch, r asm.Reg) string {
	for name, reg := range registerNames(arch) {
		if reg == r {
			return name
		}
	}
	return fmt.Sprintf("register %d", r)
}

func decode(s string) (m mask) {
	data, _ := hex.DecodeString(s)
	copy(m[:], data)
	return m
}

func sortedNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// judge compares what was seen with the claims. What the claims have beyond it is only noted: no
// number of runs shows that something never happens.
func judge(r *Result, c Case, p plan, o observation, target asm.Target, machine Machine) {
	e, arch := c.Effects, target.Arch
	r.States = o.Completed
	seen := map[Finding]bool{}
	find := func(k Kind, format string, args ...any) {
		f := Finding{k, fmt.Sprintf(format, args...)}
		if !seen[f] {
			seen[f] = true
			r.Findings = append(r.Findings, f)
		}
	}
	note := func(format string, args ...any) { r.Notes = append(r.Notes, fmt.Sprintf(format, args...)) }

	if o.Illegal > 0 {
		r.Status = NotSupported
		return
	}
	for _, a := range o.Access {
		switch {
		case a.Window >= len(p.windows):
			find(MemoryTouched, "somewhere else")
		case a.Window >= 0:
			w := p.windows[a.Window]
			if w.readonly && a.Offset >= int64(w.lo) && a.Offset < int64(w.hi) {
				find(MemoryTouched, "%s%+d is written, not only read", address(arch, w), a.Offset)
			} else {
				find(MemoryTouched, "%s%+d", address(arch, w), a.Offset)
			}
		case a.Window == -1:
			n := (a.Offset + 0x10000) >> 17 // each register points to a place of its own
			find(MemoryTouched, "%s%+d", registerName(arch, asm.Reg(n+1)), a.Offset-n<<17)
		case a.Window == -3:
			find(MemoryTouched, "the stack pointer%+d", a.Offset)
		default:
			find(MemoryTouched, "address 0x%s", a.Address)
		}
	}
	if o.Elsewhere {
		find(Broke, "it goes to another place")
	}
	if o.Completed == 0 && len(r.Findings) == 0 {
		r.Status = NotRun
		switch {
		case o.Impossible:
			r.Reason = "its memory does not fit in a page"
		case o.Protection > 0:
			r.Reason = "it always ends in a protection fault"
		case o.Alignment > 0:
			r.Reason = "it always ends in an alignment fault"
		case o.Arithmetic > 0:
			r.Reason = "it always ends in an arithmetic fault"
		default:
			r.Reason = "it always ends in a fault"
		}
		return
	}

	names := registerNames(arch)
	reads, writes := claimed(e.Reads), claimed(e.Writes)
	other := x86reg.Other
	if arch == asm.ARM64 {
		other = armreg.Other
	}
	_, writesOther := writes[other]
	control := writesOther || e.System
	sp := stackPointer(arch)

	for _, name := range sortedNames(o.Changed) {
		bitsSeen := decode(o.Changed[name])
		switch name {
		case "flags", "nzcv":
			conditions := mask{0xd5, 0x08}
			if arch == asm.ARM64 {
				conditions = mask{0, 0, 0, 0xf0}
			}
			if !e.WritesFlags && !bitsSeen.and(conditions).empty() {
				find(FlagsWritten, "%s", bitsSeen)
			}
			if rest := bitsSeen.without(conditions); !rest.empty() && !control && !e.WritesFlags {
				find(ControlWritten, "%s of the flags, which are no conditions", rest)
			}
		case "fcw", "fpcr":
			if !control {
				find(ControlWritten, "%s", name)
			}
		case "mxcsr":
			if status := (mask{0x3f}); !bitsSeen.without(status).empty() && !control {
				find(ControlWritten, "%s", name)
			} else if !control {
				note("sets the exception flags in %s", name)
			}
		case "fsw", "ftw", "fpsr":
			if !control {
				note("changes the status in %s", name)
			}
		default:
			reg, ok := names[name]
			if !ok {
				find(RegisterWritten, "%s, which has no number", name)
				continue
			}
			if reg == sp && e.Stack != 0 {
				continue
			}
			if rest := bitsSeen.without(writes[reg]); !rest.empty() {
				if reg == sp {
					find(StackPointer, "changes and is not claimed")
				} else {
					find(RegisterWritten, "%s, %s", name, rest)
				}
			}
		}
	}
	if e.Stack != 0 {
		for _, d := range o.Stack {
			if d != e.Stack {
				find(StackPointer, "moves by %d, not by %d", d, e.Stack)
			}
		}
	}

	for _, name := range sortedNames(o.Depends) {
		if name == "flags" || name == "nzcv" {
			if !e.ReadsFlags {
				find(FlagsRead, "%s", decode(o.Depends[name]))
			}
			continue
		}
		have := reads[names[name]]
		var missing mask
		for _, piece := range pieces(decode(o.Depends[name])) {
			// A part of a register is varied as a whole: one claimed bit in it explains the difference.
			if piece.and(have).empty() {
				missing = missing.or(piece)
			}
		}
		if !missing.empty() {
			find(RegisterRead, "%s, %s", name, missing)
		}
	}
	for _, name := range sortedNames(o.Kept) {
		reg, ok := names[name]
		if !ok {
			continue
		}
		stays := decode(o.Kept[name]).and(writes[reg]).without(reads[reg])
		if !stays.empty() && reg != sp {
			note("%s can keep its old value in %s, which is not claimed as read", name, stays)
		}
	}

	judgeMemory(o, p, arch, find, note)
	judgeMoves(e.Moves, o, p, arch, find, note)
	judgeStored(e.Memory, o, p, arch, find, note)

	for _, u := range e.Writes {
		name := registerName(arch, u.Reg)
		var all mask
		all.add(u.Low, min(u.Bits, 8*machine.VectorBytes))
		if _, ok := names[name]; ok && decode(o.Changed[name]).and(all).empty() {
			note("%s was never seen to change", name)
		}
	}
	if e.WritesFlags && o.Changed["flags"] == "" && o.Changed["nzcv"] == "" {
		note("the flags were never seen to change")
	}
	if len(o.Unsteady) > 0 {
		note("the result is not the same each time in %s", strings.Join(sortedNames(o.Unsteady), ", "))
	}
	r.Status = Agrees
	if len(r.Findings) > 0 {
		r.Status = Fails
	}
}

// pieces cuts a mask where the harness cuts the registers it varies.
func pieces(m mask) (list []mask) {
	cuts := []int{0, 1, 2, 4, 8, 12, 16, 32, 64}
	for i := 0; i+1 < len(cuts); i++ {
		var one mask
		copy(one[cuts[i]:cuts[i+1]], m[cuts[i]:cuts[i+1]])
		if !one.empty() {
			list = append(list, one)
		}
	}
	return list
}

func address(arch asm.Arch, w window) string {
	s := registerName(arch, w.base)
	if w.index != asm.NoReg {
		s += fmt.Sprintf("+%s*%d", registerName(arch, w.index), w.scale)
	}
	return s
}

func judgeMemory(o observation, p plan, arch asm.Arch, find func(Kind, string, ...any), note func(string, ...any)) {
	// covered says whether each byte of a range is in an access that does what is asked for.
	uncovered := func(w window, from, to int, does func(asm.Access) bool) (int, bool) {
		for at := from; at < to; at++ {
			ok := false
			for _, a := range w.accesses {
				if does(a) && (a.Bytes == 0 || a.Mem.Unknown || at >= int(a.Mem.Disp) && at < int(a.Mem.Disp)+a.Bytes) {
					ok = true
				}
			}
			if !ok {
				return at, true
			}
		}
		return 0, false
	}
	check := func(ranges [][3]int, kind Kind, does func(asm.Access) bool) {
		for _, r := range ranges {
			if r[0] < 0 {
				find(kind, "%d bytes at the stack pointer%+d", r[2]-r[1], r[1])
				continue
			}
			w := p.windows[r[0]]
			if at, bad := uncovered(w, r[1], r[2], does); bad {
				find(kind, "%s%+d", address(arch, w), at)
			}
		}
	}
	check(o.MemoryChanged, MemoryWritten, func(a asm.Access) bool { return a.Write })
	check(o.MemoryDepends, MemoryRead, func(a asm.Access) bool { return a.Read })
	for i, w := range p.windows {
		size := func(ranges [][3]int) (lo, hi int) {
			lo, hi = 1<<30, -1<<30
			for _, r := range ranges {
				if r[0] == i {
					lo, hi = min(lo, r[1]), max(hi, r[2])
				}
			}
			return lo, hi
		}
		for _, a := range w.accesses {
			if a.Bytes == 0 || a.Mem.Unknown {
				continue
			}
			from, to := int(a.Mem.Disp), int(a.Mem.Disp)+a.Bytes
			if lo, hi := size(o.MemoryChanged); a.Write && (lo > from || hi < to) {
				note("%s: not all of the %d bytes were seen to change", address(arch, w), a.Bytes)
			}
			if lo, hi := size(o.MemoryDepends); a.Read && (lo > from || hi < to) {
				note("%s: the result does not depend on all of the %d bytes", address(arch, w), a.Bytes)
			}
		}
	}
}

// judgeMoves computes the values that the moves claim, for every state that was written out.
func judgeMoves(moves []asm.Move, o observation, p plan, arch asm.Arch, find func(Kind, string, ...any), note func(string, ...any)) {
	place := map[asm.Reg]int{}
	for i, r := range p.traced {
		place[r] = i
	}
	for _, m := range moves {
		checked := false
		for _, t := range o.Trace {
			value := func(list []string, r asm.Reg) (mask, bool) {
				if r == asm.NoReg || arch == asm.ARM64 && r == armreg.XZR {
					return mask{}, true
				}
				i, ok := place[r]
				if !ok || i >= len(list) {
					return mask{}, false
				}
				return decode(list[i]), true
			}
			want, ok := evaluate(m.From, p, t.Memory, func(r asm.Reg) (uint64, bool) {
				v, ok := value(t.In, r)
				return part(v, 0), ok
			})
			got, ok2 := value(t.Out, m.To.Reg)
			if !ok || !ok2 || arch == asm.ARM64 && m.To.Reg == armreg.XZR {
				continue
			}
			checked = true
			keep := ^uint64(0)
			if m.To.Bits < 64 {
				keep = 1<<m.To.Bits - 1
			}
			result := part(got, m.To.Low) & keep
			if result == want&keep {
				continue
			}
			before, _ := value(t.In, m.To.Reg)
			if m.Maybe && result == part(before, m.To.Low)&keep {
				continue
			}
			find(MoveValue, "%s", registerName(arch, m.To.Reg))
		}
		if !checked {
			note("the move to %s could not be compared", registerName(arch, m.To.Reg))
		}
	}
}

// part is 64 bits of a register from bit low on.
func part(m mask, low int) (v uint64) {
	for b := 0; b < 64 && low+b < 512; b++ {
		if m[(low+b)/8]>>((low+b)%8)&1 != 0 {
			v |= 1 << b
		}
	}
	return v
}

func evaluate(x asm.Expr, p plan, memory []string, reg func(asm.Reg) (uint64, bool)) (uint64, bool) {
	switch x.Kind {
	case asm.ExprConst:
		return uint64(x.Const), true
	case asm.ExprReg:
		v, ok := reg(x.Reg)
		return v + uint64(x.Const), ok
	case asm.ExprAddress:
		m := x.Mem
		if m.Symbol != "" || m.Segment != asm.NoReg || m.Bound != 0 || m.Unknown {
			return 0, false
		}
		base, ok := reg(m.Base)
		i, ok2 := reg(m.Index)
		return base + i*uint64(m.Scale) + uint64(m.Disp), ok && ok2
	case asm.ExprLoad:
		for n, w := range p.windows {
			if x.Mem.Base != w.base || (x.Mem.Index != w.index && w.index != asm.NoReg) || n >= len(memory) {
				continue
			}
			data, err := hex.DecodeString(memory[n])
			at, size := int(x.Mem.Disp)-w.lo, 0
			for _, a := range w.accesses {
				if a.Mem.Disp == x.Mem.Disp {
					size = max(size, a.Bytes)
				}
			}
			if err != nil || at < 0 || size == 0 || at+min(size, 8) > len(data) {
				return 0, false
			}
			var v uint64
			for b := 0; b < min(size, 8); b++ {
				v |= uint64(data[at+b]) << (8 * b)
			}
			return v, true
		}
	}
	return 0, false
}
