package flow

import (
	"maps"
	"slices"
	"sort"

	"github.com/puffball1567/koichiro/internal/asm"
)

type kind uint8

const (
	none kind = iota // no value yet
	number
	given
	address
	frame
	loaded
	origin // what the register held at entry, off added
	top
)

// val is a Value with what the analysis needs beside it. off is 0 where known is false.
type val struct {
	kind  kind
	known bool
	part  bool // less than a whole pointer
	stack bool // top: may be any address in the frame
	lent  bool // top: may be an address in what others were given of the frame
	plain bool // may be a number with nothing of the pointer in it; always so of loaded and top
	chunk uint8
	reg   asm.Reg
	input int
	sym   string
	off   int64
}

var someNumber = val{kind: number}

func (v val) isNumber() bool   { return v.kind == number || v.kind == none }
func (v val) mayBeStack() bool { return v.kind == frame || v.stack || v.lent }

// unsure gives top the ways in which any of the values may be an address in the frame.
func unsure(vs ...val) val {
	r := val{kind: top}
	for _, v := range vs {
		r.stack = r.stack || v.stack || v.kind == frame
		r.lent = r.lent || v.lent
	}
	return r
}

func (v val) loose() val {
	v.known, v.off = false, 0
	return v
}

func (v val) plus(n int64) val {
	if v.known {
		v.off += n
	}
	return v
}

func fromValue(v asm.Value) val {
	r := val{input: v.Input, sym: v.Symbol, off: v.Offset, known: v.OffsetKnown}
	switch v.Kind {
	case asm.Number:
		r.kind, r.input, r.sym = number, 0, ""
	case asm.Given:
		r.kind, r.sym = given, ""
	case asm.Address:
		r.kind, r.input = address, 0
	case asm.Frame:
		r.kind, r.input, r.sym = frame, 0, ""
	case asm.Loaded:
		return val{kind: loaded, input: v.Input}
	default: // Unknown
		return val{kind: top}
	}
	if !r.known {
		r.off = 0
		r.plain = r.kind != number
	}
	return r
}

// out is v as the surrounding code sees it.
func (a *analysis) out(v val) asm.Value {
	v = a.resolve(v)
	r := asm.Value{Input: v.input, Symbol: v.sym, Offset: v.off, OffsetKnown: v.known}
	switch v.kind {
	case number:
		r.Kind = asm.Number
	case given:
		r.Kind = asm.Given
	case address:
		r.Kind = asm.Address
	case frame:
		r.Kind = asm.Frame
	case loaded:
		r.Kind = asm.Loaded
	default:
		return asm.Value{}
	}
	return r
}

// resolve replaces the content of a register at entry by what the entry says of it.
func (a *analysis) resolve(v val) val {
	if v.kind != origin {
		return v
	}
	e, ok := a.entry.Registers[v.reg]
	if !ok {
		return val{kind: top}
	}
	r := fromValue(e)
	if v.chunk > 0 { // an entry speaks of the first 64 bits, unless there is no pointer at all
		if r.kind == number {
			return someNumber
		}
		return val{kind: top}
	}
	return r.plus(v.off)
}

// cut is a part of v.
func (a *analysis) cut(v val) val {
	v = a.resolve(v).loose()
	v.part = !v.isNumber()
	return v
}

func (a *analysis) join(x, y val) val {
	switch {
	case x == y || y.kind == none:
		return x
	case x.kind == none:
		return y
	}
	x, y = a.resolve(x), a.resolve(y)
	if x == y {
		return x
	}
	if x.kind == number {
		x, y = y, x
	}
	if y.kind == number || x.kind == y.kind && x.input == y.input && x.sym == y.sym {
		r := x.loose()
		r.part = x.part && (y.part || y.kind == number)
		r.stack, r.lent = x.stack || y.stack, x.lent || y.lent
		r.plain = r.kind != top && r.kind != loaded && (x.plain || y.plain || y.kind == number)
		return r
	}
	r := unsure(x, y)
	r.part = x.part && y.part
	return r
}

// combine is the result of any function of the values.
func (a *analysis) combine(vs ...val) val {
	r := someNumber
	for _, v := range vs {
		v = a.resolve(v)
		switch {
		case v.isNumber():
		case v.kind == loaded && (r.kind == number || r.kind == loaded && r.input == v.input):
			r = val{kind: loaded, input: v.input}
		default:
			r = unsure(r, v)
		}
	}
	return r
}

type term struct {
	v     val
	scale int
}

func (a *analysis) sum(terms []term, disp int64) val {
	known := true
	var others []term
	for _, t := range terms {
		v := t.v
		if v.kind == origin && a.resolve(v).kind == number {
			v = a.resolve(v)
		}
		if v.kind == number {
			known = known && v.known
			disp += v.off * int64(t.scale)
			continue
		}
		others = append(others, term{v, t.scale})
	}
	if len(others) == 0 {
		return val{kind: number, known: known, off: disp}.normal()
	}
	whole := others
	if len(others) > 1 {
		whole = nil
		for _, t := range others {
			if !a.resolve(t.v).part || t.scale > 256 {
				whole = append(whole, t)
			}
		}
		known = false
	}
	// A part of a pointer cannot make another one into something else, but a number can become it.
	sure := func(v val) bool { v = a.resolve(v); return !v.plain && v.kind != loaded }
	if len(whole) == 1 && whole[0].scale == 1 && (len(others) == 1 || sure(whole[0].v)) {
		if known {
			return whole[0].v.plus(disp)
		}
		return a.resolve(whole[0].v).loose()
	}
	vs := make([]val, len(others))
	for i, t := range others {
		vs[i] = t.v
	}
	return a.combine(vs...)
}

func (v val) normal() val {
	if !v.known {
		v.off = 0
	}
	return v
}

// A register is followed in three chunks: bits 0 to 63, 64 to 127 and the rest.
const chunks = 3

type content [chunks]val

type slot struct {
	size int64
	v    val
}

type state struct {
	regs    []content
	slots   map[int64]slot // the own part of the frame, by offset from the stack pointer at entry
	rest    val            // what may be in the frame at places that slots does not have
	mem     val            // what the text put into other memory
	low     int64          // the lowest write that reached the stack pointer at entry or above
	flags   val            // what the flags were made from
	system  val            // what was put into the other state of the machine
	escaped bool           // others may hold an address in the frame
	told    bool           // others hold one on every way that leads here
	// gave: the offsets of the addresses that others were given. wild: also one that is not known.
	gave map[int64]bool
	wild bool
}

func (s *state) clone() *state {
	c := *s
	c.regs = append([]content(nil), s.regs...)
	c.slots = make(map[int64]slot, len(s.slots))
	for k, v := range s.slots {
		c.slots[k] = v
	}
	c.gave = maps.Clone(s.gave)
	return &c
}

// merge joins t into s and says whether s changed.
func (a *analysis) merge(s, t *state) bool {
	changed := false
	set := func(p *val, v val) {
		if v = a.join(*p, v); v != *p {
			*p, changed = v, true
		}
	}
	for i := range s.regs {
		for k := range s.regs[i] {
			set(&s.regs[i][k], t.regs[i][k])
		}
	}
	for off, x := range s.slots {
		y, ok := t.slots[off]
		if !ok || y.size != x.size {
			set(&s.rest, a.resolve(x.v))
			delete(s.slots, off)
			changed = true
			continue
		}
		if v := a.join(x.v, y.v); v != x.v {
			s.slots[off], changed = slot{x.size, v}, true
		}
	}
	for off, y := range t.slots {
		if _, ok := s.slots[off]; !ok {
			set(&s.rest, a.resolve(y.v))
		}
	}
	set(&s.rest, t.rest)
	set(&s.mem, t.mem)
	if t.low < s.low {
		s.low, changed = t.low, true
	}
	set(&s.flags, t.flags)
	set(&s.system, t.system)
	if t.escaped && !s.escaped {
		s.escaped, changed = true, true
	}
	if t.wild && !s.wild {
		s.wild, changed = true, true
	}
	for off := range t.gave {
		if !s.gave[off] {
			s.gave[off], changed = true, true
		}
	}
	if s.told && !t.told {
		s.told, changed = false, true
	}
	return changed
}

func (s *state) offsets() []int64 {
	r := make([]int64, 0, len(s.slots))
	for off := range s.slots {
		r = append(r, off)
	}
	sort.Slice(r, func(i, j int) bool { return r[i] < r[j] })
	return r
}

// forget moves the slots that lie in part below limit to rest.
func (a *analysis) forget(s *state, limit int64) {
	for off, x := range s.slots {
		if off < limit {
			s.rest = a.join(s.rest, a.resolve(x.v))
			delete(s.slots, off)
		}
	}
}

// held is what others may have put anywhere they can write.
func (s *state) held() val { return val{kind: top, lent: s.escaped, stack: s.wild} }

// spoil is a write of v to any place in the frame that others were given. Where the text saved a register
// is not one of them, unless an address in it was given away.
func (a *analysis) spoil(s *state, v val) {
	for off, x := range s.slots {
		if s.wild || !a.saved(x) || slices.ContainsFunc(slices.Collect(maps.Keys(s.gave)), func(n int64) bool {
			return off <= n && n < off+x.size
		}) {
			s.rest = a.join(s.rest, a.resolve(x.v))
			delete(s.slots, off)
		}
	}
	s.rest = a.join(s.rest, a.join(v, s.held()))
}

// saved says whether x is a register as it was at entry, that is to be given back.
func (a *analysis) saved(x slot) bool {
	v := x.v
	if v.kind != origin || v.off != 0 || x.size != 8 {
		return false
	}
	return v.reg == a.conv.ReturnReg || int(v.chunk) < chunks-1 && keptBits(a.conv, v.reg) >= 64*(int(v.chunk)+1)
}

func (a *analysis) putSlot(s *state, off, size int64, v val) {
	for o, x := range s.slots {
		if o >= off+size || off >= o+x.size {
			continue
		}
		if o < off || o+x.size > off+size {
			s.rest = a.join(s.rest, a.cut(x.v))
		}
		delete(s.slots, o)
	}
	s.slots[off] = slot{size, v}
}

func (a *analysis) getSlot(s *state, off, size int64) val {
	if x, ok := s.slots[off]; ok && x.size == size {
		return x.v
	}
	in := []val{}
	covered := int64(0)
	for o, x := range s.slots {
		if o <= off && off+size <= o+x.size {
			return a.cut(x.v)
		}
		if from, to := max(o, off), min(o+x.size, off+size); from < to {
			covered += to - from
			in = append(in, a.resolve(x.v))
		}
	}
	if covered == size {
		return a.combine(in...)
	}
	return unsure(append(in, s.rest)...)
}

// anywhere is what may be read from a place that is not known.
func (a *analysis) anywhere(s *state) val {
	vs := []val{s.rest, s.mem}
	for _, x := range s.slots {
		vs = append(vs, a.resolve(x.v))
	}
	return unsure(vs...)
}
