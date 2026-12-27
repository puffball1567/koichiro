package flow

import (
	"math"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

func (a *analysis) value(s *state, r asm.Reg, chunk int) val {
	i, ok := a.index[r]
	if !ok {
		return val{kind: top}
	}
	return s.regs[i][min(chunk, chunks-1)]
}

// used is the values in a part of a register.
func (a *analysis) used(s *state, u asm.RegUse) []val {
	var r []val
	i, ok := a.index[u.Reg]
	if !ok {
		return nil
	}
	for k, v := range s.regs[i] {
		lo, hi := a.chunkBits(i, k)
		if u.Low >= hi || lo >= u.Low+u.Bits {
			continue
		}
		if k < chunks-1 && (u.Low > lo || u.Low+u.Bits < hi) {
			v = a.cut(v)
		}
		r = append(r, v)
	}
	return r
}

func (a *analysis) address(s *state, m *asm.Mem, reads []asm.RegUse) val {
	if m.Bound > 0 && !a.entry.Function && a.sp(s) != (val{kind: frame, known: true}) {
		a.refuse("a memory operand is used after the stack pointer has moved")
	}
	if m.Unknown || m.Segment != asm.NoReg {
		var vs []val
		for _, u := range reads {
			vs = append(vs, a.used(s, u)...)
		}
		for _, r := range []asm.Reg{m.Base, m.Index} {
			if r != asm.NoReg {
				vs = append(vs, a.value(s, r, 0))
			}
		}
		for i := range vs {
			vs[i] = a.resolve(vs[i])
		}
		return unsure(vs...)
	}
	var terms []term
	if m.Bound > 0 {
		terms = append(terms, term{a.value(s, asm.BoundReg(m.Bound-1), 0), 1})
	}
	if m.Symbol != "" {
		terms = append(terms, term{val{kind: address, sym: m.Symbol, known: true}, 1})
	}
	if m.Base != asm.NoReg {
		terms = append(terms, term{a.value(s, m.Base, 0), 1})
	}
	if m.Index != asm.NoReg {
		terms = append(terms, term{a.value(s, m.Index, 0), max(m.Scale, 1)})
	}
	return a.sum(terms, m.Disp)
}

// own says whether a place in the frame belongs to the text alone.
func (a *analysis) own(off, size int64) bool {
	limit := -int64(a.conv.RedZone)
	if a.entry.Function {
		limit = 0
		if a.conv.ShadowSpace > 0 { // above the return address
			limit = 8 + int64(a.conv.ShadowSpace)
		}
	}
	return off+size <= limit
}

// load is what size bytes at an address hold; size is at most 8, or 0 for one not known.
func (a *analysis) load(s *state, at val, size int64) val {
	at = a.resolve(at)
	r := unsure(s.mem)
	switch {
	case at.kind == given || at.kind == loaded:
		r = a.join(val{kind: loaded, input: at.input}, s.mem)
	case at.kind == frame && at.known && size > 0 && a.own(at.off, size):
		return a.getSlot(s, at.off, size)
	case at.mayBeStack():
		r = a.anywhere(s)
	case at.kind == address: // a variable may hold any pointer
		r = val{kind: top}
	}
	if size > 0 && size < 8 {
		r = a.cut(r)
	}
	return r
}

// loads is what is read from size bytes, in pieces of up to 8.
func (a *analysis) loads(s *state, at val, size int64) []val {
	if size <= 0 {
		return []val{a.load(s, at, 0)}
	}
	var r []val
	for n := int64(0); n < size; n += 8 {
		if n >= 1<<12 { // no register is as large
			return append(r, val{kind: top, stack: true})
		}
		r = append(r, a.load(s, a.sum([]term{{at, 1}}, n), min(8, size-n)))
	}
	return r
}

// piece is a part of what an access writes, at some bytes from its start.
type piece struct {
	at, size int64
	v        val
}

// stored is what an access writes: the pieces where they are known, otherwise all that the bytes may be
// made from.
type stored struct {
	known bool
	exact []piece
	from  []val
}

func (w stored) values() []val {
	vs := slices.Clone(w.from)
	for _, p := range w.exact {
		vs = append(vs, p.v)
	}
	return vs
}

func (a *analysis) storedBy(s *state, e *asm.Effects, m *asm.Access, addr []val) stored {
	if e.Flow == asm.Call { // the return address
		return stored{from: []val{someNumber}}
	}
	if len(m.Stored) > 0 {
		return a.pieces(s, e, m)
	}
	r := stored{}
	for i := range e.Memory {
		if x := &e.Memory[i]; x.Read && x != m {
			r.from = append(r.from, a.loads(s, addr[i], int64(x.Bytes))...)
		}
	}
	for _, u := range e.Reads {
		if !slices.Contains(e.Addressing, u.Reg) {
			r.from = append(r.from, a.used(s, u)...)
		}
	}
	r.from = append(r.from, a.beside(s, e, len(r.from) > 0)...)
	return r
}

func (a *analysis) pieces(s *state, e *asm.Effects, m *asm.Access) stored {
	r := stored{known: true}
	at := int64(0)
	for i := range m.Stored {
		x := &m.Stored[i]
		if x.Bytes <= 0 || x.Bytes > 1<<12 {
			r.known = false
			r.from = append(r.from, val{kind: top, stack: true})
			continue
		}
		vs := a.source(s, e, &asm.Move{To: asm.RegUse{Bits: 8 * x.Bytes}, From: x.From})
		for k, v := range vs {
			size := min(8, int64(x.Bytes-8*k))
			if size < 8 {
				v = a.cut(v)
			}
			r.exact = append(r.exact, piece{at, size, v})
			at += size
		}
	}
	if at != int64(m.Bytes) || !r.known || m.Mem.Unknown { // the places are not known
		r = stored{from: r.values()}
		if m.Bytes > 0 && at < int64(m.Bytes) {
			r.from = append(r.from, val{kind: top, stack: true})
		}
	}
	return r
}

// beside is what a result may be made from that is neither a register nor memory. others says whether it is
// made from those too: a condition alone makes a number.
func (a *analysis) beside(s *state, e *asm.Effects, others bool) []val {
	var r []val
	if e.ReadsFlags && others && !s.flags.isNumber() {
		r = append(r, a.combine(s.flags, val{kind: top}))
	}
	if e.System {
		r = append(r, val{kind: top})
	}
	if !s.system.isNumber() {
		r = append(r, a.combine(s.system, val{kind: top}))
	}
	return r
}

func (a *analysis) storeEvents(on val, bytes int, vs []val, maybe bool) {
	if !a.report {
		return
	}
	var seen []val
	for _, v := range vs {
		v = a.resolve(v)
		if v.kind == top {
			v = val{kind: top}
		}
		if v.isNumber() || slices.Contains(seen, v) {
			continue
		}
		seen = append(seen, v)
		a.event(asm.Event{Kind: asm.Stores, On: a.out(on), Bytes: bytes, Write: true, Stored: a.out(v), Maybe: maybe})
	}
}

func (a *analysis) putEvents(at val, m *asm.Access, w stored) {
	for _, p := range w.exact {
		a.storeEvents(a.sum([]term{{at, 1}}, p.at), int(p.size), []val{p.v}, m.Maybe)
	}
	a.storeEvents(at, m.Bytes, w.from, true)
}

// escape: others get the values, and if one is an address in the frame, what the frame holds.
func (a *analysis) escape(s *state, vs []val, maybe bool) {
	may, sure := false, false
	for _, v := range vs {
		v = a.resolve(v)
		switch {
		case v.kind == frame && v.known:
			s.gave[v.off] = true
			if v.off >= 0 {
				s.low = min(s.low, v.off)
			}
			sure = sure || !maybe
		case v.kind == frame || v.stack:
			s.wild, s.low = true, math.MinInt64
		}
		may = may || v.mayBeStack()
	}
	if !may || s.told {
		return
	}
	s.escaped, s.told = true, sure
	for _, off := range s.offsets() {
		x := s.slots[off]
		a.storeEvents(val{kind: frame, known: true, off: off}, int(x.size), []val{x.v}, !sure)
	}
	a.storeEvents(val{kind: frame}, 0, []val{s.rest}, true)
}

// store writes to memory.
func (a *analysis) store(s *state, m *asm.Access, at val, w stored) {
	at = a.resolve(at)
	size := int64(m.Bytes)
	if at.kind == frame && at.known && len(w.exact) > 1 && !a.own(at.off, size) { // a part of it may be own
		for _, p := range w.exact {
			one := *m
			one.Bytes = int(p.size)
			a.store(s, &one, at.plus(p.at), stored{known: true, exact: []piece{{0, p.size, p.v}}})
		}
		return
	}
	vs := w.values()
	if at.kind == frame {
		if !at.known || size == 0 {
			a.refuse("writes to the stack at a place that is not known")
			a.forget(s, math.MaxInt64)
			s.rest, s.low = val{kind: top, stack: true}, math.MinInt64
			return
		}
		if !a.entry.Function && at.off < 0 && at.off+size > -int64(a.conv.RedZone) {
			a.refuse("writes below the stack pointer, where the surrounding function may keep its variables")
		}
		if at.off+size > 0 {
			s.low = min(s.low, at.off)
		}
		if a.own(at.off, size) {
			put := func(off, size int64, v val) {
				was := a.getSlot(s, off, size)
				if !w.known && m.Read {
					v = a.combine(v, was)
				}
				if m.Maybe {
					v = a.join(v, was)
				}
				a.putSlot(s, off, size, v)
			}
			for _, p := range w.exact {
				put(at.off+p.at, p.size, p.v)
			}
			for n := int64(0); !w.known && n < size; n += 8 {
				v := a.combine(vs...)
				if size-n < 8 {
					v = a.cut(v)
				}
				put(at.off+n, min(8, size-n), v)
			}
			if s.escaped {
				a.putEvents(at, m, w)
			}
			return
		}
		// What lies on both sides of the limit of the own part.
		a.putSlot(s, at.off, size, val{kind: top})
		delete(s.slots, at.off)
		s.rest = a.join(s.rest, a.combine(vs...))
	}
	a.putEvents(at, m, w)
	if !w.known {
		vs = append(vs[:len(vs):len(vs)], a.combine(vs...))
	}
	all := val{}
	for _, v := range vs {
		if v = a.resolve(v); v.kind == frame && v.known {
			v = val{kind: top, lent: true} // an address given away
		}
		all = a.join(all, v)
	}
	s.mem = a.join(s.mem, all)
	a.escape(s, vs, m.Maybe || !w.known)
	if at.stack {
		a.refuse("writes to memory that may be the stack, at a place that is not known")
		a.forget(s, math.MaxInt64)
		s.rest, s.low = val{kind: top, stack: true}, math.MinInt64
	} else if at.lent {
		a.spoil(s, all)
	}
}

// moved is what a Move puts into bits lo to hi of a chunk.
type moved struct {
	v      val
	lo, hi int
	maybe  bool
}

// source is the value of a Move for each chunk of its destination, counted from the first bit.
func (a *analysis) source(s *state, e *asm.Effects, m *asm.Move) []val {
	n := (m.To.Bits + 63) / 64
	r := make([]val, n)
	switch m.From.Kind {
	case asm.ExprConst:
		for i := range r {
			r[i] = someNumber
		}
		if n > 0 && m.To.Bits <= 64 {
			r[0] = val{kind: number, known: true, off: m.From.Const}
		}
	case asm.ExprReg:
		for i := range r {
			r[i] = a.value(s, m.From.Reg, i)
			if i >= chunks-1 {
				r[i] = a.resolve(r[i])
			}
		}
		if m.From.Const != 0 && n > 0 {
			r[0] = a.sum([]term{{r[0], 1}}, m.From.Const)
		}
	case asm.ExprAddress:
		for i := range r {
			r[i] = someNumber
		}
		if n > 0 {
			r[0] = a.address(s, &m.From.Mem, e.Reads)
		}
	case asm.ExprLoad:
		at := a.address(s, &m.From.Mem, e.Reads)
		size := int64(-1)
		for i := range e.Memory {
			x := &e.Memory[i]
			base := x.Mem
			base.Disp = m.From.Mem.Disp
			if d := m.From.Mem.Disp - x.Mem.Disp; x.Read && x.Bytes > 0 && base == m.From.Mem && d >= 0 && d < int64(x.Bytes) {
				size = max(size, int64(x.Bytes)-d)
			}
		}
		if size < 0 {
			for i := range r {
				r[i] = val{kind: top, stack: true}
			}
			return r
		}
		vs := a.loads(s, at, min(size, int64(m.To.Bits+7)/8))
		for i := range r {
			if i < len(vs) {
				r[i] = vs[i]
			} else { // zero, the sign or a repetition
				r[i] = a.join(someNumber, a.cut(a.combine(vs...)))
			}
		}
	default:
		for i := range r {
			r[i] = val{kind: top, stack: true}
		}
	}
	return r
}

// write gives the registers their new content. derived is what is written without a Move.
func (a *analysis) write(s, old *state, e *asm.Effects, derived val) {
	writes := e.Writes
	for i := range e.Moves {
		if to := e.Moves[i].To; !slices.Contains(writes, to) {
			writes = append(writes[:len(writes):len(writes)], to)
		}
	}
	var done []asm.Reg
	for _, w := range writes {
		if w.Reg == asm.NoReg || slices.Contains(done, w.Reg) {
			continue
		}
		done = append(done, w.Reg)
		if w.Reg == a.conv.StackPointer && e.Flow == asm.Call {
			continue
		}
		if slices.Contains(a.conv.Reserved, w.Reg) {
			a.refuse("changes a register that is reserved by the system")
		}
		i := a.index[w.Reg]
		var into [chunks][]moved
		rest := val{}
		for j := range e.Moves {
			m := &e.Moves[j]
			if m.To.Reg != w.Reg {
				continue
			}
			for n, v := range a.source(old, e, m) {
				rest = a.join(rest, a.join(someNumber, a.resolve(v)))
				from := m.To.Low + 64*n
				to := min(from+64, m.To.Low+m.To.Bits)
				for k := range into {
					lo, hi := a.chunkBits(i, k)
					if from < hi && lo < to {
						x := moved{v, max(from, lo) - lo, min(to, hi) - lo, m.Maybe}
						if x.hi-x.lo < 64 && (from != lo || to-from == 64) {
							x.v = a.cut(v)
						}
						into[k] = append(into[k], x)
					}
				}
			}
		}
		for k := range into {
			lo, hi := a.chunkBits(i, k)
			covered := cover(writes, w.Reg, lo, hi)
			if covered == 0 {
				continue
			}
			was := old.regs[i][k]
			var v val
			switch in := into[k]; {
			case len(in) == 0 && rest.kind == none && k == 0 && covered == 64 && a.fillsOrCopies():
				v = val{kind: number, known: true} // the count of rep ends at 0
				if a.advances(w.Reg) {
					v = a.resolve(was).loose()
				}
			case len(in) == 0 && rest.kind == none:
				v = derived
			case len(in) == 0:
				v = rest
			case len(in) == 1 && in[0].lo == 0 && k < chunks-1:
				v = in[0].v
				if bits := in[0].hi; bits < 64 {
					// A constant that is the same with zeros and with its sign above it.
					same := v.kind == number && v.known && covered == 64 && a.width[i] == 64 && v.off >= 0 && v.off < 1<<(bits-1)
					if !same {
						v = a.cut(v)
					}
				}
			case len(in) == 1 && k == chunks-1 && in[0].lo == 0 && in[0].hi == hi-lo:
				v = in[0].v
			default:
				vs := []val{rest}
				for _, x := range in {
					vs = append(vs, x.v)
				}
				v = a.combine(vs...)
			}
			for _, x := range into[k] {
				if x.maybe {
					v = a.join(v, was)
					if x.hi-x.lo < covered {
						v = a.join(v, a.cut(was))
					}
				}
			}
			if covered < hi-lo {
				v = a.insert(was, v)
			}
			s.regs[i][k] = v
		}
		if a.report {
			for _, u := range writes {
				if u.Reg == w.Reg {
					a.changes(i, u.Low, u.Bits)
				}
			}
		}
	}
}

// fillsOrCopies reports whether the instruction is stos or movs, with or without rep. The forms of movsx
// that are written movsb as well do not write to memory.
func (a *analysis) fillsOrCopies() bool {
	name := a.inst.Mnemonic
	return len(name) == 5 && (name[:4] == "movs" || name[:4] == "stos") && strings.Contains("bwldq", name[4:]) &&
		slices.ContainsFunc(a.inst.Effects.Memory, func(m asm.Access) bool { return m.Write })
}

// advances reports whether such an instruction accesses memory at the register, and so moves it on.
func (a *analysis) advances(r asm.Reg) bool {
	return slices.ContainsFunc(a.inst.Effects.Memory, func(m asm.Access) bool {
		return m.Mem.Base == r && m.Mem.Index == asm.NoReg && m.Mem.Disp == 0 && m.Mem.Symbol == ""
	})
}

// insert is old with a part replaced by v.
func (a *analysis) insert(old, v val) val {
	old, v = a.resolve(old), a.resolve(v)
	switch {
	case v.isNumber():
		return old.loose()
	case old.isNumber():
		return v.loose()
	}
	return a.combine(old, v)
}

// cover counts the bits from lo to hi that the parts of r in us have.
func cover(us []asm.RegUse, r asm.Reg, lo, hi int) int {
	n := 0
	for at := lo; at < hi; {
		next := at
		skip := hi
		for _, u := range us {
			if u.Reg != r || u.Bits <= 0 {
				continue
			}
			if u.Low <= at {
				next = max(next, min(hi, u.Low+u.Bits))
			} else {
				skip = min(skip, u.Low)
			}
		}
		n += next - at
		if next == at {
			next = skip
		}
		at = next
	}
	return n
}

// step runs instruction i on s, and reports it if a.report is set.
func (a *analysis) step(s *state, i int) {
	a.inst = &a.prog.Insts[i]
	e := &a.inst.Effects
	old := s.clone()
	sp := a.sp(old)

	addr := make([]val, len(e.Memory))
	for i := range e.Memory {
		addr[i] = a.address(old, &e.Memory[i].Mem, e.Reads)
	}
	var sources []val
	for _, u := range e.Reads {
		if !slices.Contains(e.Addressing, u.Reg) {
			sources = append(sources, a.used(old, u)...)
		}
	}
	for i := range e.Memory {
		if e.Memory[i].Read {
			sources = append(sources, a.loads(old, addr[i], int64(e.Memory[i].Bytes))...)
		}
	}
	sources = append(sources, a.beside(old, e, len(sources) > 0)...)
	derived := a.combine(sources...)

	writes := make([]stored, len(e.Memory))
	for i := range e.Memory {
		if m := &e.Memory[i]; m.Write {
			writes[i] = a.storedBy(old, e, m, addr)
		}
	}
	a.write(s, old, e, derived)
	a.moveStack(s, sp, e)
	limit := int64(math.MinInt64)
	if now := a.sp(s); sp.kind == frame && sp.known && now.kind == frame && now.known {
		limit = min(sp.off, now.off) - int64(a.conv.RedZone)
	}
	for i := range e.Memory {
		m := &e.Memory[i]
		at := a.resolve(addr[i])
		size := int64(m.Bytes)
		if at.kind == frame && at.known {
			if at.off < limit && e.Flow != asm.Call {
				a.refuse("uses memory below the stack pointer")
			}
			if size > 0 && a.own(at.off, size) || e.Flow == asm.Return {
				continue
			}
		}
		if !m.Read && !m.Write {
			continue // a hint, such as a prefetch
		}
		a.result.ReadsMemory = a.result.ReadsMemory || m.Read
		a.result.WritesMemory = a.result.WritesMemory || m.Write
		a.event(asm.Event{Kind: asm.Uses, On: a.out(at), Bytes: m.Bytes, Read: m.Read, Write: m.Write, Maybe: m.Maybe})
	}
	for i := range e.Memory {
		if m := &e.Memory[i]; m.Write {
			a.store(s, m, addr[i], writes[i])
		}
	}
	if e.WritesFlags {
		s.flags = a.join(s.flags, derived)
		a.result.ChangesFlags = true
	}
	if e.System {
		s.system = a.join(s.system, derived)
		a.result.ChangesSystem = true
	}
	if now := a.sp(s); now.kind == frame && now.known {
		a.forget(s, now.off-int64(a.conv.RedZone))
	} else {
		a.forget(s, math.MaxInt64)
	}

	switch e.Flow {
	case asm.Next:
	case asm.Jump, asm.Branch:
		a.jump(s, e)
	case asm.Call:
		a.call(s, old, e, false)
	case asm.Syscall:
		a.syscall(s, old)
	case asm.Return:
		a.returns(s, old, e, addr)
	case asm.Stop:
		a.event(asm.Event{Kind: asm.NeverReturns})
	default:
		a.refuse("goes to a place that is not known")
	}
}

func (a *analysis) moveStack(s *state, sp val, e *asm.Effects) {
	if e.Stack == 0 || e.Flow == asm.Call {
		return
	}
	want := sp.plus(e.Stack)
	if sp.kind != frame {
		want = a.sum([]term{{sp, 1}}, e.Stack)
	}
	p := &s.regs[a.index[a.conv.StackPointer]][0]
	for i := range e.Moves {
		if m := &e.Moves[i]; m.To.Reg == a.conv.StackPointer {
			if *p != want {
				a.refuse("what is said of the stack pointer contradicts itself")
			}
			return
		}
	}
	*p = want
}

func (a *analysis) jump(s *state, e *asm.Effects) {
	if _, ok := target(a.prog, &e.Dest); ok {
		return
	}
	d := &e.Dest
	maybe := e.Flow == asm.Branch
	switch {
	case d.Bound > 0:
		if a.entry.Function {
			a.refuse("a function goes to a label of other code")
			return
		}
		a.event(asm.Event{Kind: asm.Leaves, Label: d.Bound - 1, Maybe: maybe})
		a.leave(s)
	case d.Reg != asm.NoReg || d.Mem != nil || d.Symbol == "":
		a.refuse("jumps to a place that is not known")
	case !a.entry.Function:
		a.refuse("jumps out of the surrounding function")
	default:
		if !a.report {
			return // the way that goes on, if there is one, is not changed
		}
		if r := a.conv.ReturnReg; r == asm.NoReg && s.low < 8 || r != asm.NoReg && !a.isReturn(s, r) {
			a.refuse("the return address may have been overwritten")
		}
		t := s.clone()
		was := a.maybe
		a.maybe = was || maybe
		a.call(t, s, e, true)
		a.maybe = was
		a.leave(t)
	}
}

// isReturn says whether a register holds the address that the function has to return to.
func (a *analysis) isReturn(s *state, r asm.Reg) bool {
	return a.conv.ReturnReg != asm.NoReg && a.value(s, r, 0) == val{kind: origin, reg: a.conv.ReturnReg, known: true}
}

func (a *analysis) arguments(s *state, regs ...[]asm.Reg) (vs []val, out []asm.Value) {
	for _, l := range regs {
		for _, r := range l {
			i := a.index[r]
			v := s.regs[i][0]
			if a.width[i] > 64 {
				v = a.join(v, s.regs[i][1])
			}
			vs = append(vs, v)
			out = append(out, a.out(v))
		}
	}
	return vs, out
}

// gives: a callee or the system gets the values, and may change all memory it can find.
func (a *analysis) gives(s *state, vs []val) {
	a.escape(s, vs, false)
	if s.escaped {
		a.spoil(s, val{})
		s.mem = a.join(s.mem, s.held())
	}
	a.result.ReadsMemory, a.result.WritesMemory = true, true
}

func (a *analysis) call(s, old *state, e *asm.Effects, tail bool) {
	d := &e.Dest
	ev := asm.Event{Kind: asm.Calls, Callee: d.Symbol}
	switch _, inside := target(a.prog, d); {
	case d.Bound > 0, inside && !(a.entry.Function && a.prog.Global[d.Symbol]):
		a.refuse("calls into the text itself")
	case d.Symbol != "":
	case d.Reg != asm.NoReg:
		ev.On = a.out(a.value(old, d.Reg, 0))
	case d.Mem != nil:
		ev.On = a.out(a.load(old, a.address(old, d.Mem, e.Reads), 8))
	default:
		a.refuse("calls a place that is not known")
	}
	vs, out := a.arguments(old, a.conv.Ints, a.conv.Vectors)
	ev.Args = out

	sp := a.sp(s)
	exact := sp.kind == frame && sp.known
	if !tail {
		if red := int64(a.conv.RedZone); !a.entry.Function && red > 0 && (!exact || sp.off > -red) {
			a.refuse("calls where the surrounding function may keep its variables below the stack pointer")
		}
		if shadow := int64(a.conv.ShadowSpace); shadow > 0 && exact {
			if !a.own(sp.off, shadow) {
				a.refuse("calls without the space on the stack that belongs to the callee")
			}
			if sp.off+shadow > 0 {
				s.low = min(s.low, sp.off)
			}
			a.putSlot(s, sp.off, shadow, val{kind: top})
		}
	}
	a.gives(s, vs)
	a.event(ev)
	if exact {
		a.forget(s, sp.off)
	}
	for i, r := range a.regs {
		_, bound := r.Bound()
		if bound || r == a.conv.StackPointer || slices.Contains(a.conv.Reserved, r) {
			continue
		}
		kept := keptBits(a.conv, r)
		for k := range s.regs[i] {
			if lo, hi := a.chunkBits(i, k); lo < hi && kept < hi {
				a.lose(s, i, k)
			}
		}
	}
	s.flags = s.held()
	if a.report {
		a.called = true
		a.result.ChangesFlags = true
	}
}

// lose: a register holds something of a callee.
func (a *analysis) lose(s *state, i, k int) {
	s.regs[i][k] = s.held()
	if a.report {
		lo, hi := a.chunkBits(i, k)
		a.changes(i, lo, hi-lo)
	}
}

func (a *analysis) syscall(s, old *state) {
	c := &a.conv.Syscall
	if c.Number == asm.NoReg {
		a.refuse("how the system is called is not known")
		return
	}
	vs, out := a.arguments(old, c.Args)
	a.gives(s, vs)
	a.event(asm.Event{Kind: asm.EntersKernel, Args: out, Number: a.out(a.value(old, c.Number, 0))})
	for _, r := range c.Changed {
		if r != a.conv.StackPointer {
			a.lose(s, a.index[r], 0)
		}
	}
	if c.Result != asm.NoReg {
		a.lose(s, a.index[c.Result], 0)
	}
	if c.ChangesFlags {
		s.flags = s.held()
		a.result.ChangesFlags = true
	}
}

func (a *analysis) returns(s, old *state, e *asm.Effects, addr []val) {
	if !a.entry.Function {
		a.refuse("returns from the surrounding function")
		return
	}
	popped := int64(0)
	for i := range e.Memory {
		m := &e.Memory[i]
		if at := a.resolve(addr[i]); m.Write || at != a.sp(old) {
			a.refuse("returns to a place that is not known")
		}
		popped += int64(m.Bytes)
	}
	if popped > 0 && old.low < popped {
		a.refuse("the return address may have been overwritten")
	}
	if r := a.conv.ReturnReg; r != asm.NoReg && (popped > 0 || len(e.Reads) == 0) || r == asm.NoReg && popped == 0 {
		a.refuse("returns to a place that is not known")
	}
	if e.Stack != popped {
		a.refuse("returns with a stack pointer that the caller does not expect")
	}
	for _, u := range e.Reads {
		if u.Reg != a.conv.StackPointer && !a.isReturn(old, u.Reg) {
			a.refuse("the return address may have been overwritten")
		}
	}
	t := s.clone()
	t.regs[a.index[a.conv.StackPointer]][0] = a.sp(old)
	a.leave(t)
}
