package flow

import (
	"math"
	"sort"

	"github.com/puffball1567/koichiro/internal/asm"
)

type analysis struct {
	prog   *asm.Program
	entry  asm.Entry
	conv   asm.Convention
	index  map[asm.Reg]int // of every register that is named anywhere
	regs   []asm.Reg
	width  []int // the bits of each that are named, at least 64
	result asm.Summary
	exit   *state
	// written: the bits of each register that change, from and to, and the chunks they are in.
	from, to []int
	written  [][chunks]bool
	bound    bool // the text names bound operands
	called   bool
	// Of the instruction that is reported.
	report       bool
	inst         *asm.Inst
	maybe, again bool
}

// Analyze follows the values of entry through p.
func Analyze(p *asm.Program, entry asm.Entry) asm.Summary {
	a := &analysis{prog: p, entry: entry, conv: entry.Convention, index: map[asm.Reg]int{}}
	a.result.Exit = map[asm.Reg]asm.Value{}
	switch {
	case p == nil:
		a.report = true
		a.refuse("there is no program")
		return a.result
	case a.conv.StackPointer == asm.NoReg:
		a.report = true
		a.refuse("the calling convention of the target is not known")
		return a.result
	}
	a.collect()
	g := newGraph(p)
	start := &state{slots: map[int64]slot{}, low: math.MaxInt64, gave: map[int64]bool{}, regs: make([]content, len(a.regs))}
	for i, r := range a.regs {
		for k := range start.regs[i] {
			start.regs[i][k] = val{kind: origin, reg: r, chunk: uint8(k), known: true}
		}
	}
	start.regs[a.index[a.conv.StackPointer]][0] = val{kind: frame, known: true}

	if len(p.Insts) == 0 {
		a.report = true
		a.end(start)
		a.finish()
		return a.result
	}
	in := make([]*state, len(g.blocks))
	in[0] = start
	// Every place can change only a few times. The limit is there so that an error ends in a refusal.
	rounds := 0
	for again := true; again && rounds < 1000; rounds++ {
		again = false
		for _, b := range g.order {
			if in[b] == nil || !g.blocks[b].dirty {
				continue
			}
			g.blocks[b].dirty = false
			s := in[b].clone()
			for i := g.blocks[b].from; i < g.blocks[b].to; i++ {
				a.step(s, i)
			}
			for _, t := range g.blocks[b].succ {
				if in[t] == nil {
					in[t] = s.clone()
				} else if !a.merge(in[t], s) {
					continue
				}
				g.blocks[t].dirty, again = true, true
			}
		}
	}

	a.report = true
	if rounds == 1000 {
		a.refuse("the values do not settle")
	}
	for _, b := range g.order {
		a.maybe, a.again = !g.blocks[b].always, g.blocks[b].loop
		s := in[b].clone()
		for i := g.blocks[b].from; i < g.blocks[b].to; i++ {
			a.step(s, i)
		}
		if g.blocks[b].ends {
			a.end(s)
		}
	}
	for _, b := range g.blocks {
		if !b.reached {
			a.unreached(b)
		}
	}
	if a.exit == nil && !a.leaves() && !a.stops() {
		a.inst, a.maybe, a.again = &p.Insts[len(p.Insts)-1], false, false
		a.event(asm.Event{Kind: asm.NeverReturns})
	}
	a.finish()
	return a.result
}

func (a *analysis) leaves() bool {
	for _, e := range a.result.Events {
		if e.Kind == asm.Leaves {
			return true
		}
	}
	return false
}

func (a *analysis) stops() bool {
	for _, e := range a.result.Events {
		if e.Kind == asm.NeverReturns && !e.Maybe {
			return true
		}
	}
	return false
}

// unreached refuses instructions that no way leads to, except padding.
func (a *analysis) unreached(b *block) {
	for i := b.from; i < b.to; i++ {
		e := &a.prog.Insts[i].Effects
		inert := len(e.Writes)+len(e.Moves)+len(e.Memory) == 0 && !e.System && !e.WritesFlags && e.Stack == 0
		if !inert || e.Flow != asm.Next && e.Flow != asm.Stop {
			a.inst = &a.prog.Insts[i]
			a.refuse("no way through the text leads here")
			return
		}
	}
}

// collect numbers the registers that are named anywhere: no other one can matter.
func (a *analysis) collect() {
	add := func(r asm.Reg, bits int) {
		if r == asm.NoReg {
			return
		}
		i, ok := a.index[r]
		if !ok {
			i = len(a.regs)
			a.index[r] = i
			a.regs = append(a.regs, r)
			a.width = append(a.width, 64)
		}
		a.width[i] = max(a.width[i], bits)
		if _, ok := r.Bound(); ok {
			a.bound = true
		}
	}
	mem := func(m *asm.Mem) {
		add(m.Base, 64)
		add(m.Index, 64)
		add(m.Segment, 64)
		a.bound = a.bound || m.Bound > 0
	}
	c := &a.conv
	add(c.StackPointer, 64)
	for i := range a.prog.Insts {
		e := &a.prog.Insts[i].Effects
		for _, u := range e.Reads {
			add(u.Reg, u.Low+u.Bits)
		}
		for _, u := range e.Writes {
			add(u.Reg, u.Low+u.Bits)
		}
		for _, m := range e.Moves {
			add(m.To.Reg, m.To.Low+m.To.Bits)
			add(m.From.Reg, 64)
			mem(&m.From.Mem)
		}
		for _, m := range e.Memory {
			mem(&m.Mem)
			for _, x := range m.Stored {
				if x.From.Kind == asm.ExprReg {
					add(x.From.Reg, 8*x.Bytes)
				}
				mem(&x.From.Mem)
			}
		}
		add(e.Dest.Reg, 64)
		if e.Dest.Mem != nil {
			mem(e.Dest.Mem)
		}
	}
	bound := a.bound // what follows does not come from the text
	for _, l := range [][]asm.Reg{c.Ints, c.Vectors, c.Results, c.Reserved, {c.ReturnReg, c.Syscall.Number, c.Syscall.Result},
		c.Syscall.Args, c.Syscall.Changed} {
		for _, r := range l {
			add(r, 64)
		}
	}
	for _, u := range c.Preserved {
		add(u.Reg, u.Low+u.Bits)
	}
	given := make([]asm.Reg, 0, len(a.entry.Registers))
	for r := range a.entry.Registers {
		given = append(given, r)
	}
	sort.Slice(given, func(i, j int) bool { return given[i] < given[j] })
	for _, r := range given {
		add(r, 64)
	}
	a.bound = bound
	a.from, a.to = make([]int, len(a.regs)), make([]int, len(a.regs))
	a.written = make([][chunks]bool, len(a.regs))
}

func (a *analysis) refuse(reason string) {
	if !a.report {
		return
	}
	r := asm.Refusal{Reason: reason}
	if a.inst != nil {
		r.Line, r.Text = a.inst.Line, a.inst.Text
	}
	for _, x := range a.result.Refusals {
		if x == r {
			return
		}
	}
	a.result.Refusals = append(a.result.Refusals, r)
}

func (a *analysis) event(e asm.Event) {
	if !a.report {
		return
	}
	if a.inst != nil {
		e.Line = a.inst.Line
	}
	e.Maybe = e.Maybe || a.maybe
	e.Again = a.again
	a.result.Events = append(a.result.Events, e)
}

// changes notes that bits of a register change.
func (a *analysis) changes(i, low, bits int) {
	if bits <= 0 {
		return
	}
	if a.to[i] == 0 {
		a.from[i], a.to[i] = low, low+bits
	}
	a.from[i], a.to[i] = min(a.from[i], low), max(a.to[i], low+bits)
	for k := range a.written[i] {
		if lo, hi := a.chunkBits(i, k); low < hi && lo < low+bits {
			a.written[i][k] = true
		}
	}
}

func (a *analysis) chunkBits(i, k int) (lo, hi int) {
	if k == chunks-1 {
		return 64 * k, max(64*k, a.width[i])
	}
	return 64 * k, max(64*k, min(64*(k+1), a.width[i]))
}

func (a *analysis) sp(s *state) val { return s.regs[a.index[a.conv.StackPointer]][0] }

// end is running past the last instruction.
func (a *analysis) end(s *state) {
	if a.entry.Function {
		a.refuse("the function runs past its last instruction")
		return
	}
	a.leave(s)
}

// leave checks what has to hold on every way out, and keeps the registers.
func (a *analysis) leave(s *state) {
	if !a.report {
		return
	}
	if v := a.sp(s); v != (val{kind: frame, known: true}) {
		a.refuse("the stack pointer is not what it was at the start")
	}
	if a.entry.Function {
		for _, u := range a.conv.Preserved {
			if u.Reg == a.conv.StackPointer {
				continue
			}
			i := a.index[u.Reg]
			for k, v := range s.regs[i] {
				lo, hi := a.chunkBits(i, k)
				if u.Low < hi && lo < u.Low+u.Bits && v != (val{kind: origin, reg: u.Reg, chunk: uint8(k), known: true}) {
					a.refuse("a register that a function has to preserve is not what it was at the start")
					break
				}
			}
		}
	}
	if a.exit == nil {
		a.exit = s.clone()
	} else {
		a.merge(a.exit, s)
	}
}

func (a *analysis) finish() {
	order := make([]int, len(a.regs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return a.regs[order[i]] < a.regs[order[j]] })
	for _, i := range order {
		r := a.regs[i]
		if a.to[i] == 0 {
			continue
		}
		restored := a.exit != nil
		if a.exit != nil {
			v := val{}
			for k, w := range a.written[i] {
				if w {
					x := a.exit.regs[i][k]
					v = a.join(v, a.resolve(x))
					restored = restored && x == val{kind: origin, reg: r, chunk: uint8(k), known: true}
				}
			}
			a.result.Exit[r] = a.out(v)
		}
		// A register that is saved and restored without being declared may be the one of a bound operand.
		if r != a.conv.StackPointer && (!restored || a.bound) {
			a.result.Changed = append(a.result.Changed, asm.RegUse{Reg: r, Low: a.from[i], Bits: a.to[i] - a.from[i]})
		}
	}
	if a.called {
		a.result.Changed = append(a.result.Changed, AnyLost)
	}
}
