package main

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/puffball1567/koichiro/internal/asm"
	armreg "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Limits of the harness; see harness.h.
const (
	maxWindows = 4
	maxSmall   = 4
	maxTraced  = 40
	vectorID   = 100
)

// window is a place in memory that one address of an instruction points to.
type window struct {
	base, index asm.Reg
	scale       int
	lo, hi      int
	loose       bool
	readonly    bool
	accesses    []asm.Access
}

// plan is how the harness sets up an instruction.
type plan struct {
	windows  []window
	small    []asm.Reg
	traced   []asm.Reg
	mmx      bool
	x27, x28 bool
}

var (
	mmxText = regexp.MustCompile(`\bmm[0-7]\b|^f?emms\b`)
	x27Text = regexp.MustCompile(`\b[wx]27\b`)
	x28Text = regexp.MustCompile(`\b[wx]28\b`)
	x18Text = regexp.MustCompile(`\b[wx]18\b`)
)

func general(arch asm.Arch, r asm.Reg) bool {
	if arch == asm.X8664 {
		return r >= x86reg.RAX && r < x86reg.RAX+16
	}
	return r >= armreg.X0 && r <= armreg.SP
}

func vector(arch asm.Arch, r asm.Reg) (n int, ok bool) {
	first := x86reg.ZMM0
	if arch == asm.ARM64 {
		first = armreg.Z0
	}
	return int(r) - int(first), r >= first && r < first+32
}

// number is the register as the harness counts them.
func number(arch asm.Arch, r asm.Reg) (int, bool) {
	if n, ok := vector(arch, r); ok {
		return vectorID + n, true
	}
	return int(r) - 1, general(arch, r) // both architectures number them from 1 in the order of the state
}

func stackPointer(arch asm.Arch) asm.Reg {
	if arch == asm.X8664 {
		return x86reg.RSP
	}
	return armreg.SP
}

// index drops the register that is always zero.
func index(arch asm.Arch, m asm.Mem) asm.Reg {
	if arch == asm.ARM64 && m.Index == armreg.XZR {
		return asm.NoReg
	}
	return m.Index
}

func makePlan(c Case, target asm.Target) (plan, error) {
	var p plan
	arch := target.Arch
	open := false // a size or an address depends on other registers
	add := func(m asm.Mem, a asm.Access, loose bool) error {
		if m.Symbol != "" || m.Segment != asm.NoReg || m.Bound != 0 {
			return errors.New("the address is not made of registers alone")
		}
		m.Index = index(arch, m)
		if !general(arch, m.Base) {
			return errors.New("the address has no general register as its base")
		}
		if _, ok := number(arch, m.Index); m.Index != asm.NoReg && !ok {
			return errors.New("the index is not a general or a vector register")
		}
		if m.Index == asm.NoReg {
			m.Scale = 0
		} else if m.Scale == 0 {
			m.Scale = 1
		}
		lo, hi := int(m.Disp), int(m.Disp)+a.Bytes
		if lo < -2048 || hi > 2048 {
			if loose || hi-lo > 4096 || lo < -(1<<24) || hi > 1<<24 {
				return errors.New("the address is too far from its base")
			}
		}
		for i := range p.windows {
			w := &p.windows[i]
			if w.base == m.Base && w.index == m.Index && w.scale == m.Scale {
				w.lo, w.hi = min(w.lo, lo), max(w.hi, hi)
				w.loose = w.loose || loose
				w.readonly = w.readonly && !a.Write
				w.accesses = append(w.accesses, a)
				return nil
			}
		}
		p.windows = append(p.windows, window{m.Base, m.Index, m.Scale, lo, hi, loose, !a.Write, []asm.Access{a}})
		return nil
	}
	for _, a := range c.Effects.Memory {
		if a.Bytes == 0 || a.Mem.Unknown {
			open = true
		}
		if !a.Mem.Unknown {
			if err := add(a.Mem, a, a.Bytes == 0); err != nil {
				return p, err
			}
			continue
		}
		found := false
		for _, o := range c.Form.Operands {
			if o.Kind != asm.OperandMem {
				continue
			}
			found = true
			if err := add(o.Mem, a, true); err != nil {
				return p, err
			}
		}
		if !found && general(arch, a.Mem.Base) {
			found = true
			if err := add(a.Mem, a, true); err != nil {
				return p, err
			}
		}
		if !found {
			return p, errors.New("the address is not known and no operand gives it")
		}
	}
	if len(p.windows) > maxWindows {
		return p, errors.New("too many places in memory")
	}
	used := map[asm.Reg]bool{}
	for _, w := range p.windows {
		for _, r := range []asm.Reg{w.base, w.index} {
			if r != asm.NoReg && used[r] && w.base != w.index {
				return p, errors.New("two addresses share a register")
			}
			used[r] = true
		}
	}
	small := func(r asm.Reg) {
		if general(arch, r) && r != stackPointer(arch) && !used[r] {
			used[r] = true
			p.small = append(p.small, r)
		}
	}
	if arch == asm.X8664 && len(c.Form.Prefixes) > 0 {
		for _, prefix := range c.Form.Prefixes {
			switch prefix {
			case "rep", "repe", "repz", "repne", "repnz":
				small(x86reg.RCX) // also where the claims forget it
			}
		}
	}
	if open {
		for _, u := range c.Effects.Reads {
			small(u.Reg)
		}
	}
	if len(p.small) > maxSmall {
		return p, errors.New("too many registers decide about the address")
	}

	seen := map[asm.Reg]bool{asm.NoReg: true}
	trace := func(r asm.Reg) {
		if _, ok := number(arch, r); ok && !seen[r] {
			seen[r] = true
			p.traced = append(p.traced, r)
		}
	}
	for _, a := range c.Effects.Memory {
		for _, s := range a.Stored {
			trace(s.From.Reg)
			trace(s.From.Mem.Base)
			trace(s.From.Mem.Index)
		}
	}
	for _, m := range c.Effects.Moves {
		trace(m.To.Reg)
		trace(m.From.Reg)
		trace(m.From.Mem.Base)
		trace(m.From.Mem.Index)
	}
	if len(p.traced) > maxTraced {
		return p, errors.New("too many registers in the moves")
	}

	if arch == asm.X8664 {
		p.mmx = mmxText.MatchString(c.Form.Text)
		return p, nil
	}
	p.x27, p.x28 = x27Text.MatchString(c.Form.Text), x28Text.MatchString(c.Form.Text)
	if p.x27 && p.x28 {
		return p, errors.New("it uses both x27 and x28, one of which the harness needs")
	}
	if target.OS != asm.Linux && x18Text.MatchString(c.Form.Text) {
		return p, errors.New("x18 belongs to the system")
	}
	return p, nil
}

// initializer is the plan as harness.h declares it.
func (p plan) initializer(arch asm.Arch, code, other string) string {
	id := func(r asm.Reg) int {
		if r == asm.NoReg {
			return -1
		}
		n, _ := number(arch, r)
		return n
	}
	list := func(regs []asm.Reg) string {
		s := "{0"
		for i, r := range regs {
			if i == 0 {
				s = "{"
			} else {
				s += ", "
			}
			s += fmt.Sprint(id(r))
		}
		return s + "}"
	}
	flag := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	windows := "{{0}}"
	for i, w := range p.windows {
		one := fmt.Sprintf("{%d, %d, %d, %d, %d, %d, %d}", id(w.base), id(w.index), w.scale, w.lo, w.hi, flag(w.loose), flag(w.readonly))
		if i == 0 {
			windows = "{" + one
		} else {
			windows += ", " + one
		}
	}
	if len(p.windows) > 0 {
		windows += "}"
	}
	return fmt.Sprintf("{%s, %s, %d, %s, %d, %s, %d, %s, %d, %d, %d}", code, other, len(p.windows), windows,
		len(p.small), list(p.small), len(p.traced), list(p.traced), flag(p.mmx), flag(p.x27), flag(p.x28))
}
