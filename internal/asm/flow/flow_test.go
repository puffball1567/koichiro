package flow

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
)

// The registers of the tests: 1 to 6 general, 7 the stack pointer, 8 the link register, 9 a register of
// 128 bits, 10 a reserved one, 11 a vector register that is preserved in part.
const (
	sp, lr, vec, res, half asm.Reg = 7, 8, 9, 10, 11
)

type inst = asm.Inst

func part(r asm.Reg, low, bits int) asm.RegUse { return asm.RegUse{Reg: r, Low: low, Bits: bits} }
func at(r asm.Reg, disp int64) asm.Mem         { return asm.Mem{Base: r, Disp: disp} }

func does(text string, e asm.Effects) inst { return inst{Text: text, Effects: e} }

func addressOf(m asm.Mem) (r []asm.RegUse) {
	for _, x := range []asm.Reg{m.Base, m.Index} {
		if x != 0 {
			r = append(r, full(x))
		}
	}
	return r
}

// only is the registers of m that are not among data.
func only(m asm.Mem, data ...asm.Reg) (r []asm.Reg) {
	for _, u := range addressOf(m) {
		if !slices.Contains(data, u.Reg) {
			r = append(r, u.Reg)
		}
	}
	return r
}

func set(d asm.Reg, from asm.Expr, reads ...asm.Reg) inst {
	e := asm.Effects{Writes: []asm.RegUse{full(d)}, Moves: []asm.Move{{To: full(d), From: from}}}
	for _, r := range reads {
		e.Reads = append(e.Reads, full(r))
	}
	return does("set", e)
}

func mov(d, s asm.Reg) inst          { return add(d, s, 0) }
func add(d, s asm.Reg, n int64) inst { return set(d, asm.Expr{Kind: asm.ExprReg, Reg: s, Const: n}, s) }
func num(d asm.Reg, n int64) inst    { return set(d, asm.Expr{Kind: asm.ExprConst, Const: n}) }
func lea(d asm.Reg, m asm.Mem) inst {
	return set(d, asm.Expr{Kind: asm.ExprAddress, Mem: m}, m.Base, m.Index)
}
func shift(d asm.Reg) inst    { return op(d, d) }
func label(s string) asm.Dest { return asm.Dest{Symbol: s} }
func jump(d asm.Dest) inst    { return does("jump", asm.Effects{Flow: asm.Jump, Dest: d}) }
func branch(d asm.Dest) inst {
	return does("branch", asm.Effects{Flow: asm.Branch, Dest: d, ReadsFlags: true})
}
func stop() inst   { return does("stop", asm.Effects{Flow: asm.Stop}) }
func nop() inst    { return does("nop", asm.Effects{}) }
func system() inst { return does("syscall", asm.Effects{Flow: asm.Syscall}) }
func compare(a, b asm.Reg) inst {
	return does("cmp", asm.Effects{Reads: []asm.RegUse{full(a), full(b)}, WritesFlags: true})
}
func retLink() inst { return does("ret", asm.Effects{Flow: asm.Return, Reads: []asm.RegUse{full(lr)}}) }
func callLink(d asm.Dest) inst {
	return does("bl", asm.Effects{Flow: asm.Call, Dest: d, Writes: []asm.RegUse{full(lr)}})
}
func moveSP(n int64) inst {
	return does("sp", asm.Effects{Reads: []asm.RegUse{full(sp)}, Writes: []asm.RegUse{full(sp)}, Stack: n})
}

// op writes d with something made from the registers.
func op(d asm.Reg, from ...asm.Reg) inst {
	e := asm.Effects{Writes: []asm.RegUse{full(d)}}
	for _, r := range from {
		e.Reads = append(e.Reads, full(r))
	}
	return does("op", e)
}

func load(d asm.Reg, m asm.Mem, size int) inst {
	return does("load", asm.Effects{Reads: addressOf(m), Addressing: only(m), Writes: []asm.RegUse{full(d)},
		Moves:  []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprLoad, Mem: m}}},
		Memory: []asm.Access{{Mem: m, Bytes: size, Read: true}}})
}

func store(m asm.Mem, s asm.Reg, size int) inst {
	return does("store", asm.Effects{Reads: append(addressOf(m), part(s, 0, 8*size)), Addressing: only(m, s),
		Memory: []asm.Access{{Mem: m, Bytes: size, Write: true, Stored: holds(size, s)}}})
}

func pair(m asm.Mem, a, b asm.Reg) inst {
	return does("stp", asm.Effects{Reads: append(addressOf(m), full(b), full(a)), Addressing: only(m, a, b),
		Memory: []asm.Access{{Mem: m, Bytes: 16, Write: true, Stored: holds(8, a, b)}}})
}

func unpair(a, b asm.Reg, m asm.Mem) inst {
	second := m
	second.Disp += 8
	return does("ldp", asm.Effects{Reads: addressOf(m), Addressing: only(m), Writes: []asm.RegUse{full(a), full(b)},
		Moves:  []asm.Move{{To: full(a), From: asm.Expr{Kind: asm.ExprLoad, Mem: m}}, {To: full(b), From: asm.Expr{Kind: asm.ExprLoad, Mem: second}}},
		Memory: []asm.Access{{Mem: m, Bytes: 16, Read: true}}})
}

func ret() inst {
	return does("ret", asm.Effects{Flow: asm.Return, Reads: []asm.RegUse{full(sp)}, Writes: []asm.RegUse{full(sp)}, Stack: 8,
		Memory: []asm.Access{{Mem: at(sp, 0), Bytes: 8, Read: true}}})
}

func call(d asm.Dest) inst {
	return does("call", asm.Effects{Flow: asm.Call, Dest: d, Reads: []asm.RegUse{full(sp)}, Writes: []asm.RegUse{full(sp)}, Stack: -8,
		Memory: []asm.Access{{Mem: at(sp, -8), Bytes: 8, Write: true}}})
}

func push(r asm.Reg) inst {
	i := store(at(sp, -8), r, 8)
	i.Text, i.Effects.Stack, i.Effects.Writes = "push", -8, []asm.RegUse{full(sp)}
	return i
}

func pop(r asm.Reg) inst {
	i := load(r, at(sp, 0), 8)
	i.Text, i.Effects.Stack = "pop", 8
	i.Effects.Writes = append(i.Effects.Writes, full(sp))
	return i
}

// text numbers the instructions; a string is the label of the next one.
func text(parts ...any) *asm.Program {
	p := &asm.Program{Labels: map[string]int{}, Global: map[string]bool{}}
	for _, x := range parts {
		switch x := x.(type) {
		case string:
			p.Labels[x] = len(p.Insts)
		case inst:
			x.Line = len(p.Insts) + 1
			p.Insts = append(p.Insts, x)
		}
	}
	return p
}

func input(n int) asm.Value { return asm.Value{Kind: asm.Given, Input: n, OffsetKnown: true} }

// fragment has given 0 in register 1, given 1 in 2, and a number in 3.
func fragment() asm.Entry {
	return asm.Entry{
		Registers: map[asm.Reg]asm.Value{1: input(0), 2: input(1), 3: {Kind: asm.Number}},
		Convention: asm.Convention{Target: asm.Target{OS: asm.Linux}, Ints: []asm.Reg{1, 2}, Results: []asm.Reg{1}, StackPointer: sp,
			Preserved: []asm.RegUse{full(5), full(6), full(half)}, Reserved: []asm.Reg{res},
			Syscall: asm.SyscallConvention{Number: 1, Args: []asm.Reg{2, 3}, Result: 1, Changed: []asm.Reg{4}}},
	}
}

func function() asm.Entry {
	e := fragment()
	e.Function = true
	return e
}

// linked returns through a register.
func linked() asm.Entry {
	e := function()
	e.Convention.ReturnReg = lr
	return e
}

func redZone(e asm.Entry) asm.Entry {
	e.Convention.RedZone = 128
	return e
}

func shadow(e asm.Entry) asm.Entry {
	e.Convention.ShadowSpace = 32
	return e
}

func show(v asm.Value) string {
	s := map[asm.ValueKind]string{asm.Unknown: "?", asm.Number: "n", asm.Given: fmt.Sprint("p", v.Input), asm.Address: v.Symbol,
		asm.Frame: "sp", asm.Loaded: fmt.Sprintf("*p%d", v.Input)}[v.Kind]
	switch {
	case v.Kind == asm.Unknown || v.Kind == asm.Loaded:
		return s
	case v.Kind == asm.Number && v.OffsetKnown:
		return fmt.Sprint(v.Offset)
	case !v.OffsetKnown:
		return s + "+?"
	case v.Offset != 0:
		return fmt.Sprintf("%s%+d", s, v.Offset)
	}
	return s
}

func showEvent(e asm.Event) string {
	s := ""
	switch e.Kind {
	case asm.Uses:
		s = map[bool]string{true: "r"}[e.Read] + map[bool]string{true: "w"}[e.Write] + fmt.Sprint(e.Bytes, " ") + show(e.On)
	case asm.Stores:
		s = "put " + show(e.Stored) + " " + show(e.On)
	case asm.Calls, asm.EntersKernel:
		s = "call " + e.Callee
		if e.Callee == "" {
			s += show(e.On)
		}
		if e.Kind == asm.EntersKernel {
			s = "kernel " + show(e.Number)
		}
		for _, v := range e.Args {
			s += " " + show(v)
		}
	case asm.Leaves:
		s = fmt.Sprint("leave ", e.Label)
	case asm.NeverReturns:
		s = "never"
	}
	if e.Maybe {
		s += " maybe"
	}
	if e.Again {
		s += " again"
	}
	return s
}

type want struct {
	name   string
	entry  asm.Entry
	text   *asm.Program
	events string // separated by ", "
	exit   string // of register 4, if not empty
	refuse string // a part of a reason
}

func (w want) run(t *testing.T) {
	t.Helper()
	s := Analyze(w.text, w.entry)
	if w.refuse != "" {
		if !slices.ContainsFunc(s.Refusals, func(r asm.Refusal) bool { return strings.Contains(r.Reason, w.refuse) }) {
			t.Errorf("%s: not refused for %q: %v", w.name, w.refuse, s.Refusals)
		}
		return
	}
	if len(s.Refusals) > 0 {
		t.Errorf("%s: refused: %v", w.name, s.Refusals)
	}
	var events []string
	for _, e := range s.Events {
		events = append(events, showEvent(e))
	}
	if got := strings.Join(events, ", "); got != w.events {
		t.Errorf("%s: events\n%s\nwant\n%s", w.name, got, w.events)
	}
	if v, ok := s.Exit[4]; w.exit != "" && (!ok || show(v) != w.exit) {
		t.Errorf("%s: exit %s, want %s", w.name, show(v), w.exit)
	}
}

func TestValues(t *testing.T) {
	low32 := does("mov32", asm.Effects{Reads: []asm.RegUse{part(1, 0, 32)}, Writes: []asm.RegUse{full(4)},
		Moves: []asm.Move{{To: part(4, 0, 32), From: asm.Expr{Kind: asm.ExprReg, Reg: 1}}}})
	low8 := func(from asm.Reg) inst {
		return does("mov8", asm.Effects{Reads: []asm.RegUse{part(from, 0, 8)}, Writes: []asm.RegUse{part(4, 0, 8)},
			Moves: []asm.Move{{To: part(4, 0, 8), From: asm.Expr{Kind: asm.ExprReg, Reg: from}}}})
	}
	const32 := does("mov32", asm.Effects{Writes: []asm.RegUse{full(4)},
		Moves: []asm.Move{{To: part(4, 0, 32), From: asm.Expr{Kind: asm.ExprConst, Const: 60}}}})
	negative := does("mov32", asm.Effects{Writes: []asm.RegUse{full(4)},
		Moves: []asm.Move{{To: part(4, 0, 32), From: asm.Expr{Kind: asm.ExprConst, Const: -1}}}})
	cmov := does("cmov", asm.Effects{Reads: []asm.RegUse{full(1), full(4)}, Writes: []asm.RegUse{full(4)}, ReadsFlags: true,
		Moves: []asm.Move{{To: full(4), From: asm.Expr{Kind: asm.ExprReg, Reg: 1}, Maybe: true}}})
	carry := does("adc", asm.Effects{Reads: []asm.RegUse{full(3), full(4)}, Writes: []asm.RegUse{full(4)}, ReadsFlags: true})
	condition := does("set", asm.Effects{Writes: []asm.RegUse{full(4)}, ReadsFlags: true})
	wrmsr := does("wrmsr", asm.Effects{Reads: []asm.RegUse{full(1)}, System: true})
	for _, w := range []want{
		{name: "copy", text: text(mov(4, 1)), exit: "p0"},
		{name: "constant added", text: text(add(4, 1, 8), add(4, 4, -4)), exit: "p0+4"},
		{name: "number added", text: text(lea(4, asm.Mem{Base: 1, Index: 3, Scale: 8, Disp: 4})), exit: "p0+?"},
		{name: "constants added", text: text(num(3, 5), lea(4, asm.Mem{Base: 1, Index: 3, Scale: 8, Disp: 4})), exit: "p0+44"},
		{name: "pointer as index", text: text(lea(4, asm.Mem{Base: 3, Index: 2, Scale: 1})), exit: "p1+?"},
		{name: "scaled pointer", text: text(lea(4, asm.Mem{Index: 2, Scale: 2})), exit: "?"},
		{name: "two pointers", text: text(lea(4, asm.Mem{Base: 1, Index: 2, Scale: 1})), exit: "?"},
		{name: "symbol", text: text(lea(4, asm.Mem{Symbol: "x", Disp: 4})), exit: "x+4"},
		{name: "symbol and number", text: text(lea(4, asm.Mem{Symbol: "x", Index: 3, Scale: 8})), exit: "x+?"},
		{name: "arithmetic on numbers", text: text(op(4, 3)), exit: "n+?"},
		{name: "arithmetic on a pointer", text: text(op(4, 1, 3)), exit: "?"},
		{name: "not given", text: text(mov(4, 5)), exit: "?"},
		{name: "32 bits", text: text(low32), exit: "p0+?"},
		{name: "32 bits added to a pointer", text: text(low32, lea(4, asm.Mem{Base: 2, Index: 4, Scale: 1})), exit: "p1+?"},
		{name: "32 bits of a constant", text: text(const32), exit: "60"},
		{name: "32 bits of a negative constant", text: text(negative), exit: "n+?"},
		{name: "low bits set to a number", text: text(mov(4, 1), low8(3)), exit: "p0+?"},
		{name: "low bits of another pointer", text: text(mov(4, 1), low8(2)), exit: "?"},
		{name: "low bits of a pointer in a number", text: text(num(4, 0), low8(2)), exit: "p1+?"},
		{name: "null or a pointer", text: text(num(4, 0), cmov), exit: "p0+?"},
		{name: "a part of one added to null or another", text: text(num(4, 0), cmov, load(6, at(2, 0), 4), lea(4, asm.Mem{Base: 4, Index: 6, Scale: 1})),
			events: "r4 p1", exit: "?"},
		{name: "one pointer or another", text: text(mov(4, 2), cmov), exit: "?"},
		{name: "the same in both", text: text(mov(4, 1), cmov), exit: "p0"},
		{name: "carry of numbers", text: text(compare(3, 3), num(4, 0), carry), exit: "n+?"},
		{name: "carry of pointers", text: text(compare(1, 2), num(4, 0), carry), exit: "?"},
		{name: "condition on pointers", text: text(compare(1, 2), condition), exit: "n+?"},
		{name: "from the system", text: text(wrmsr, op(4)), exit: "?"},
	} {
		w.entry = fragment()
		w.run(t)
	}
}

func TestMemory(t *testing.T) {
	xadd := does("xadd", asm.Effects{Addressing: []asm.Reg{1}, Reads: []asm.RegUse{full(1), full(4)}, Writes: []asm.RegUse{full(4)},
		Moves:  []asm.Move{{To: full(4), From: asm.Expr{Kind: asm.ExprLoad, Mem: at(1, 0)}}},
		Memory: []asm.Access{{Mem: at(1, 0), Bytes: 8, Read: true, Write: true}}})
	zero := does("zero", asm.Effects{Reads: []asm.RegUse{full(1)}, Memory: []asm.Access{{Mem: at(1, 0), Bytes: 4, Write: true}}})
	null := does("zero", asm.Effects{Reads: []asm.RegUse{full(1)}, Addressing: []asm.Reg{1}, Memory: []asm.Access{{Mem: at(1, 0), Bytes: 4, Write: true,
		Stored: []asm.Stored{{Bytes: 4, From: asm.Expr{Kind: asm.ExprConst}}}}}})
	masked := store(at(1, 0), 2, 8)
	masked.Effects.Memory[0].Maybe = true
	swapped := store(at(1, 0), 2, 8)
	swapped.Effects.Memory[0].Stored = nil
	short := store(at(1, 0), 2, 8)
	short.Effects.Memory[0].Bytes = 16
	sum := does("add", asm.Effects{Reads: []asm.RegUse{full(1), full(4)}, Addressing: []asm.Reg{1}, Writes: []asm.RegUse{full(4)},
		Memory: []asm.Access{{Mem: at(1, 0), Bytes: 8, Read: true}}})
	gather := does("gather", asm.Effects{Reads: []asm.RegUse{full(3)}, Memory: []asm.Access{{Mem: asm.Mem{Unknown: true}, Read: true}}})
	copies := does("movs", asm.Effects{Addressing: []asm.Reg{1, 2}, Reads: []asm.RegUse{full(1), full(2), full(3)}, Writes: []asm.RegUse{full(1), full(2), full(3)},
		Memory: []asm.Access{{Mem: at(1, 0), Read: true, Maybe: true}, {Mem: at(2, 0), Write: true, Maybe: true}}})
	thread := asm.Mem{Segment: 12, Disp: 40}
	hint := does("prefetch", asm.Effects{Reads: []asm.RegUse{full(1)}, Memory: []asm.Access{{Mem: at(1, 0), Bytes: 64}}})
	for _, w := range []want{
		{name: "read", text: text(load(4, at(1, 8), 4)), events: "r4 p0+8", exit: "*p0"},
		{name: "read of a read", text: text(load(4, at(1, 8), 8), load(4, at(4, 0), 8)), events: "r8 p0+8, r8 *p0", exit: "*p0"},
		{name: "read of a number", text: text(load(4, at(3, 0), 8)), events: "r8 n+?", exit: "?"},
		{name: "read of a symbol", text: text(load(4, asm.Mem{Symbol: "x"}, 8)), events: "r8 x", exit: "?"},
		{name: "read of what is not known", text: text(load(4, at(5, 0), 8)), events: "r8 ?", exit: "?"},
		{name: "thread memory", text: text(load(4, thread, 8)), events: "r8 ?", exit: "?"},
		{name: "store", text: text(store(at(1, 8), 2, 8)), events: "w8 p0+8, put p1 p0+8"},
		{name: "store of a number", text: text(store(at(1, 8), 3, 8)), events: "w8 p0+8"},
		{name: "store of a part", text: text(store(at(1, 0), 2, 4)), events: "w4 p0, put p1+? p0"},
		{name: "store of a register not given", text: text(store(at(1, 0), 5, 8)), events: "w8 p0, put ? p0"},
		{name: "stored and read back", text: text(store(at(1, 0), 2, 8), load(4, at(1, 0), 8)), events: "w8 p0, put p1 p0, r8 p0", exit: "?"},
		{name: "a number stored and read back", text: text(store(at(1, 0), 3, 8), load(4, at(1, 0), 8)), events: "w8 p0, r8 p0", exit: "*p0"},
		{name: "nothing but the address", text: text(zero), events: "w4 p0, put p0 p0 maybe"},
		{name: "exchange", text: text(mov(4, 2), xadd), events: "rw8 p0, put p1 p0 maybe", exit: "*p0"},
		{name: "mask", text: text(masked), events: "w8 p0 maybe, put p1 p0 maybe"},
		{name: "gather", text: text(gather), events: "r0 ?"},
		{name: "copy of memory", text: text(copies), events: "r0 p0 maybe, w0 p1 maybe, put *p0 p1 maybe"},
		{name: "pair", text: text(pair(at(3, 0), 1, 2)), events: "w16 n+?, put p0 n+?, put p1 n+?"},
		{name: "pair with the address", text: text(pair(at(1, 0), 2, 1)), events: "w16 p0, put p1 p0, put p0 p0+8"},
		{name: "constant", text: text(null), events: "w4 p0"},
		{name: "changed on the way", text: text(swapped), events: "w8 p0, put p1 p0 maybe"},
		{name: "changed on the way and read back", text: text(swapped, load(4, at(1, 0), 8)), events: "w8 p0, put p1 p0 maybe, r8 p0", exit: "?"},
		{name: "sizes that do not agree", text: text(short), events: "w16 p0, put p1 p0 maybe, put ? p0 maybe"},
		{name: "number added from memory", text: text(num(4, 0), sum), events: "r8 p0", exit: "*p0"},
		{name: "prefetch", text: text(hint)},
	} {
		w.entry = fragment()
		w.run(t)
	}
	bound := fragment()
	bound.Registers[asm.BoundReg(2)] = input(3)
	m := asm.Mem{Bound: 3, Disp: 4}
	want{name: "memory operand", entry: bound, text: text(load(4, m, 4)), events: "r4 p3+4", exit: "*p3"}.run(t)
	want{name: "memory operand after a push", entry: bound, text: text(push(5), load(4, m, 4), pop(5)), refuse: "memory operand"}.run(t)
	want{name: "memory operand after push and pop", entry: bound, text: text(push(5), pop(5), load(4, m, 4)), events: "r4 p3+4"}.run(t)
	want{name: "memory operand not given", entry: fragment(), text: text(load(4, m, 4)), events: "r4 ?"}.run(t)
}

func TestStack(t *testing.T) {
	index := asm.Mem{Base: sp, Index: 3, Scale: 8, Disp: -64}
	zero := does("zero", asm.Effects{Reads: []asm.RegUse{full(sp)}, Memory: []asm.Access{{Mem: at(sp, 0), Bytes: 8, Write: true}}})
	masked := store(at(sp, 0), 3, 8)
	masked.Effects.Memory[0].Maybe = true
	contradiction := moveSP(-8)
	contradiction.Effects.Moves = []asm.Move{{To: full(sp), From: asm.Expr{Kind: asm.ExprReg, Reg: sp, Const: -16}}}
	exchange := does("exchange", asm.Effects{Reads: []asm.RegUse{full(sp), full(1)}, Writes: []asm.RegUse{full(sp), full(1)},
		Moves: []asm.Move{{To: full(sp), From: asm.Expr{Kind: asm.ExprReg, Reg: 1}}, {To: full(1), From: asm.Expr{Kind: asm.ExprReg, Reg: sp}}}})
	for _, w := range []want{
		{name: "saved and read back", text: text(push(1), num(1, 0), pop(4)), exit: "p0"},
		{name: "exchanged by the stack", text: text(push(1), push(2), pop(4), pop(1)), exit: "p1"},
		{name: "the low half", text: text(push(1), load(4, at(sp, 0), 4), moveSP(8)), exit: "p0+?"},
		{name: "the high half", text: text(push(1), load(4, at(sp, 4), 4), moveSP(8)), exit: "p0+?"},
		{name: "two halves", text: text(moveSP(-8), store(at(sp, 0), 1, 4), store(at(sp, 4), 2, 4), pop(4)), exit: "?"},
		{name: "two halves of numbers", text: text(moveSP(-8), store(at(sp, 0), 3, 4), store(at(sp, 4), 3, 4), pop(4)), exit: "n+?"},
		{name: "written over in part", text: text(push(1), store(at(sp, 2), 3, 1), pop(4)), exit: "?"},
		{name: "written over", text: text(push(1), zero, pop(4)), exit: "?"},
		{name: "perhaps written over", text: text(push(1), masked, pop(4)), exit: "p0+?"},
		{name: "held on one way", text: text(branch(label("x")), push(1), jump(label("y")), "x", moveSP(-8), "y", store(at(2, 0), sp, 8), moveSP(8)),
			events: "w8 p1, put sp-8 p1, put p0 sp+? maybe"},
		{name: "never written", text: text(moveSP(-8), pop(4)), exit: "?"},
		{name: "read at an unknown place", text: text(push(1), load(4, index, 8), moveSP(8)), events: "r8 sp+?", exit: "?"},
		{name: "write at an unknown place", text: text(push(1), store(index, 3, 8), moveSP(8)), refuse: "not known"},
		{name: "a variable of the function", text: text(load(4, at(sp, 16), 8)), events: "r8 sp+16", exit: "?"},
		{name: "store to a variable of the function", text: text(store(at(sp, 16), 1, 8)), events: "w8 sp+16, put p0 sp+16"},
		{name: "address of the frame given away", text: text(push(1), store(at(2, 0), sp, 8), moveSP(8)),
			events: "w8 p1, put sp-8 p1, put p0 sp-8"},
		{name: "what is left when it is given away", text: text(push(1), store(at(sp, 2), 3, 1), store(at(2, 0), sp, 8), moveSP(8)),
			events: "w8 p1, put sp-8 p1, put p0+? sp+? maybe"},
		{name: "a pointer that came back", text: text(moveSP(-8), mov(5, 2), mov(1, sp), num(2, 0), callLink(label("f")), num(3, 0), store(at(sp, 0), 3, 8),
			load(4, at(5, 0), 8), store(at(4, 0), 3, 8), load(4, at(sp, 0), 8), moveSP(8)),
			events: "call f sp-8 0, r8 p1, w8 ?", exit: "?"},
		{name: "stored after the address is given away", text: text(moveSP(-8), store(at(2, 0), sp, 8), store(at(sp, 0), 1, 8), moveSP(8)),
			events: "w8 p1, put sp-8 p1, put p0 sp-8"},
		{name: "not restored", text: text(push(1)), refuse: "stack pointer"},
		{name: "not restored on one way", text: text(branch(label("x")), push(1), "x", nop()), refuse: "stack pointer"},
		{name: "below the stack pointer", text: text(store(at(sp, -16), 3, 8)), refuse: "below the stack pointer"},
		{name: "after the stack pointer has passed", text: text(push(1), pop(3), load(4, at(sp, -8), 8)), refuse: "below the stack pointer"},
		{name: "contradiction", text: text(contradiction, moveSP(8)), refuse: "contradicts"},
		{name: "another stack", text: text(exchange), refuse: "stack pointer"},
		{name: "another stack and back", text: text(exchange, exchange, mov(4, 1)), exit: "p0"},
		{name: "red zone", entry: redZone(fragment()), text: text(push(3), pop(4)), refuse: "keep its variables"},
		{name: "past the red zone", entry: redZone(fragment()), text: text(moveSP(-128), push(3), pop(4), moveSP(128)), exit: "n+?"},
		{name: "call in the red zone", entry: redZone(fragment()), text: text(callLink(label("f"))), refuse: "keep its variables"},
		{name: "red zone of a leaf", entry: redZone(function()), text: text(store(at(sp, -16), 1, 8), load(4, at(sp, -16), 8), ret()), exit: "p0"},
		{name: "red zone after a call", entry: redZone(function()), text: text(store(at(sp, -16), 2, 8), num(1, 0), num(2, 0), call(label("f")),
			load(4, at(sp, -16), 8), ret()), events: "call f 0 0", exit: "?"},
	} {
		if w.entry.Registers == nil {
			w.entry = fragment()
		}
		w.run(t)
	}
}

func TestFunctions(t *testing.T) {
	retN := ret()
	retN.Effects.Stack = 16
	align := op(sp, sp)
	through := does("ret", asm.Effects{Flow: asm.Return, Dest: asm.Dest{Reg: 4}, Reads: []asm.RegUse{full(4)}})
	swapped := push(5)
	swapped.Effects.Memory[0].Stored = nil
	// The address of a local variable is given to a callee while 5 and lr are saved.
	local := func(saved, given int64) *asm.Program {
		return text(moveSP(-32), pair(at(sp, saved), 5, lr), store(at(sp, 0), 2, 8), lea(1, at(sp, given)), num(2, 0), callLink(label("f")),
			store(at(1, 0), 3, 8), callLink(label("g")), load(4, at(sp, 0), 8), unpair(5, lr, at(sp, saved)), moveSP(32), retLink())
	}
	for _, w := range []want{
		{name: "saved in a pair", entry: linked(), text: text(moveSP(-16), pair(at(sp, 0), 5, lr), mov(5, 1), callLink(label("f")), load(4, at(5, 0), 8),
			unpair(5, lr, at(sp, 0)), moveSP(16), retLink()), events: "call f p0 p1, r8 p0"},
		{name: "restored in the wrong order", entry: linked(), text: text(moveSP(-16), pair(at(sp, 0), 5, lr), unpair(lr, 5, at(sp, 0)), moveSP(16), retLink()),
			refuse: "return address"},
		{name: "saved with its bytes changed", text: text(swapped, pop(5), ret()), refuse: "preserve"},
		{name: "signed return address", entry: linked(), text: text(mov(lr, lr), push(lr), callLink(label("f")), pop(lr), mov(lr, lr), retLink()), events: "call f p0 p1"},
		{name: "returns through a copy", entry: linked(), text: text(mov(4, lr), num(lr, 0), through)},
		{name: "returns through another value", entry: linked(), text: text(mov(4, 1), through), refuse: "return address"},
		{name: "return address on the stack where there is none", entry: linked(), text: text(ret()), refuse: "returns to a place"},
		{name: "callee writes a local variable", entry: linked(), text: local(16, 0), exit: "?",
			events: "put p1 sp-32, put ? sp-16, put ? sp-8, call f sp-32 0, w8 ?, put ? ?, call g ? ?"},
		{name: "address in what is saved", entry: linked(), text: local(16, 24), refuse: "return address"},
		{name: "address in what is saved on one way", text: text(push(5), branch(label("x")), store(at(2, 0), sp, 8), "x", call(label("f")), pop(5), ret()),
			refuse: "preserve"},
		{name: "not saved as it was", text: text(add(5, 5, 8), push(5), moveSP(-8), mov(1, sp), call(label("f")), moveSP(8), pop(5), add(5, 5, -8), ret()),
			refuse: "preserve"},
		{name: "address with an unknown offset", text: text(push(5), lea(1, asm.Mem{Base: sp, Index: 3, Scale: 1}), call(label("f")), pop(5), ret()), refuse: "preserve"},
		{name: "aligned stack", text: text(push(5), mov(5, sp), align, call(label("f")), mov(sp, 5), pop(5), ret()), refuse: "preserve"},
		{name: "across the start of the frame", entry: linked(), text: text(push(5), store(at(sp, 4), 3, 8), pop(5), retLink()), refuse: "preserve"},
		{name: "nothing", text: text(ret())},
		{name: "saved and restored", text: text(push(5), mov(5, 1), load(4, at(5, 0), 8), pop(5), ret()), events: "r8 p0"},
		{name: "not saved", text: text(mov(5, 1), ret()), refuse: "preserve"},
		{name: "restored the wrong way round", text: text(push(5), push(6), pop(5), pop(6), ret()), refuse: "preserve"},
		{name: "changed and changed back", text: text(add(5, 5, 8), add(5, 5, -8), ret())},
		{name: "not restored on one way", text: text(push(5), branch(label("x")), num(5, 0), "x", moveSP(8), ret()), refuse: "preserve"},
		{name: "kept across a call", text: text(push(5), mov(5, 1), call(label("f")), load(4, at(5, 0), 8), pop(5), ret()),
			events: "call f p0 p1, r8 p0"},
		{name: "two calls", text: text(push(5), call(label("f")), call(label("g")), pop(5), ret()), events: "call f p0 p1, call g ? ?"},
		{name: "address of a variable to a callee", text: text(moveSP(-8), mov(1, sp), call(label("f")), pop(4), ret()),
			events: "call f sp-8 p1", exit: "?"},
		{name: "a callee may change what it is given", text: text(push(5), mov(1, sp), call(label("f")), pop(5), ret()), refuse: "preserve"},
		{name: "address of the return address to a callee", text: text(mov(1, sp), call(label("f")), ret()), refuse: "return address"},
		{name: "return address", text: text(store(at(sp, 0), 1, 8), ret()), refuse: "return address"},
		{name: "above the return address", text: text(store(at(sp, 8), 1, 8), ret()), events: "w8 sp+8, put p0 sp+8"},
		{name: "stack pointer at the return", text: text(moveSP(-8), ret()), refuse: "stack pointer"},
		{name: "arguments removed", text: text(retN), refuse: "stack pointer"},
		{name: "no end", text: text(mov(4, 1)), refuse: "past its last"},
		{name: "no end on one way", text: text(branch(label("x")), ret(), "x"), refuse: "past its last"},
		{name: "link register", entry: linked(), text: text(retLink())},
		{name: "link register lost", entry: linked(), text: text(callLink(label("f")), retLink()), refuse: "return address"},
		{name: "link register saved", entry: linked(), text: text(push(lr), callLink(label("f")), pop(lr), retLink()), events: "call f p0 p1"},
		{name: "tail jump", text: text(jump(label("f"))), events: "call f p0 p1"},
		{name: "tail jump on a condition", text: text(branch(label("f")), load(4, at(1, 0), 8), ret()), events: "call f p0 p1 maybe, r8 p0 maybe"},
		{name: "tail jump with a frame", text: text(push(5), jump(label("f"))), refuse: "stack pointer"},
		{name: "tail jump with a lost register", text: text(num(5, 0), jump(label("f"))), refuse: "preserve"},
		{name: "tail jump with a lost return address", entry: linked(), text: text(num(lr, 0), jump(label("f"))), refuse: "return address"},
		{name: "space of the callee", entry: shadow(function()), text: text(store(at(sp, 8), 5, 8), mov(5, 1), load(5, at(sp, 8), 8), ret())},
		{name: "no space for the callee", entry: shadow(function()), text: text(call(label("f")), ret()), refuse: "return address"},
		{name: "space for the callee", entry: shadow(function()), text: text(moveSP(-40), call(label("f")), moveSP(40), ret()), events: "call f p0 p1"},
		{name: "a callee loses its space", entry: shadow(function()), text: text(moveSP(-40), store(at(sp, 0), 5, 8), call(label("f")),
			load(5, at(sp, 0), 8), moveSP(40), ret()), refuse: "preserve"},
		{name: "label of other code", text: text(branch(asm.Dest{Bound: 1}), ret()), refuse: "other code"},
		{name: "empty", text: text(), refuse: "past its last"},
	} {
		if w.entry.Registers == nil {
			w.entry = function()
		}
		w.run(t)
	}
	p := text("f", call(label("f")), ret())
	want{name: "local callee", entry: function(), text: p, refuse: "text itself"}.run(t)
	p.Global["f"] = true
	want{name: "global callee", entry: function(), text: p, events: "call f p0 p1"}.run(t)
}

func TestFlow(t *testing.T) {
	use := func(r asm.Reg) inst { return load(6, at(r, 0), 1) }
	b := asm.Dest{Bound: 2}
	for _, w := range []want{
		{name: "empty", text: text()},
		{name: "one way", text: text(branch(label("x")), use(1), "x", use(2)), events: "r1 p0 maybe, r1 p1"},
		{name: "two ways", text: text(branch(label("x")), use(1), jump(label("y")), "x", use(2), "y", use(1)),
			events: "r1 p0 maybe, r1 p1 maybe, r1 p0"},
		{name: "two values", text: text(mov(4, 1), branch(label("x")), add(4, 1, 8), "x", nop()), exit: "p0+?"},
		{name: "loop", text: text("x", use(1), add(1, 1, 1), branch(label("x")), use(2)), events: "r1 p0+? again, r1 p1"},
		{name: "loop that may not run", text: text("x", branch(label("y")), use(1), jump(label("x")), "y", use(2)), events: "r1 p0 maybe again, r1 p1"},
		{name: "release late in a loop", text: text("x", use(1), callLink(label("free")), branch(label("x"))),
			events: "r1 ? again, call free ? ? again"},
		// The way out is written before the body, which comes first.
		{name: "end before the body", text: text("top", branch(label("body")), jump(label("end")), "body", use(1), jump(label("top")), "end", use(2)),
			events: "r1 p0 maybe again, r1 p1"},
		{name: "loop entered at two places", text: text(branch(label("b")), "a", use(1), "b", use(2), branch(label("a")), use(3)),
			events: "r1 p1 again, r1 p0 maybe again, r1 n+?"},
		{name: "leaves", text: text(use(1), branch(b), use(2)), events: "r1 p0, leave 1 maybe, r1 p1 maybe"},
		{name: "leaves always", text: text(jump(b)), events: "leave 1"},
		{name: "leaves a loop", text: text("x", branch(b), use(1), jump(label("x"))), events: "leave 1 maybe again, r1 p0 maybe again"},
		{name: "leaves with the stack changed", text: text(push(1), branch(b), pop(1)), refuse: "stack pointer"},
		{name: "values where it leaves", text: text(mov(4, 1), branch(b), mov(4, 2)), events: "leave 1 maybe", exit: "?"},
		{name: "stops", text: text(use(1), stop()), events: "r1 p0, never"},
		{name: "stops on one way", text: text(branch(label("x")), stop(), "x", use(1)), events: "never maybe, r1 p0 maybe"},
		{name: "runs for ever", text: text(use(1), "x", jump(label("x"))), events: "r1 p0, never"},
		{name: "jump through a register", text: text(jump(asm.Dest{Reg: 4})), refuse: "not known"},
		{name: "jump through a table", text: text(jump(asm.Dest{Mem: &asm.Mem{Symbol: "x", Index: 3, Scale: 8}})), refuse: "not known"},
		{name: "jump to nothing", text: text(jump(asm.Dest{})), refuse: "not known"},
		{name: "jump out", text: text(jump(label("f"))), refuse: "out of the surrounding"},
		{name: "return", text: text(ret()), refuse: "returns from"},
		{name: "transfer", text: text(does("iret", asm.Effects{Flow: asm.Transfer})), refuse: "not known"},
		{name: "flow that has no name", text: text(does("x", asm.Effects{Flow: 99})), refuse: "not known"},
		{name: "not reached", text: text(jump(label("x")), use(1), "x", nop()), refuse: "no way"},
		{name: "padding", text: text(jump(label("x")), nop(), stop(), "x", nop())},
		{name: "reserved register", text: text(num(res, 0)), refuse: "reserved"},
	} {
		w.entry = fragment()
		w.run(t)
	}
}

func TestCalls(t *testing.T) {
	bound := fragment()
	bound.Registers[asm.BoundReg(0)] = input(2)
	noSystem := fragment()
	noSystem.Convention.Syscall = asm.SyscallConvention{}
	callMem := does("call", asm.Effects{Flow: asm.Call, Reads: []asm.RegUse{full(1)}, Dest: asm.Dest{Mem: &asm.Mem{Base: 1, Disp: 8}},
		Memory: []asm.Access{{Mem: at(1, 8), Bytes: 8, Read: true}}})
	for _, w := range []want{
		{name: "result", text: text(callLink(label("f")), mov(4, 1)), events: "call f p0 p1", exit: "?"},
		{name: "through a register", text: text(callLink(asm.Dest{Reg: 2})), events: "call p1 p0 p1"},
		{name: "through memory", text: text(callMem), events: "r8 p0+8, call *p0 p0 p1"},
		{name: "a bound register survives", entry: bound, text: text(callLink(label("f")), mov(4, asm.BoundReg(0))), events: "call f p0 p1", exit: "p2"},
		{name: "a preserved register survives", text: text(mov(5, 1), callLink(label("f")), mov(4, 5)), events: "call f p0 p1", exit: "p0"},
		{name: "another register does not", text: text(mov(4, 1), callLink(label("f"))), events: "call f p0 p1", exit: "?"},
		{name: "system", text: text(num(1, 60), system()), events: "kernel 60 p1 n+?", exit: "?"},
		{name: "system with a local", text: text(push(1), mov(2, sp), system(), pop(4)), events: "put p0 sp-8, kernel p0 sp-8 n+?", exit: "?"},
		{name: "system not known", entry: noSystem, text: text(system()), refuse: "system is called"},
		{name: "label of other code", text: text(callLink(asm.Dest{Bound: 1})), refuse: "text itself"},
		{name: "nothing", text: text(callLink(asm.Dest{})), refuse: "not known"},
	} {
		if w.entry.Registers == nil {
			w.entry = fragment()
		}
		w.run(t)
	}
}

func TestVectors(t *testing.T) {
	wide := func(d, s asm.Reg) inst {
		return does("movv", asm.Effects{Reads: []asm.RegUse{part(s, 0, 128)}, Writes: []asm.RegUse{part(d, 0, 128)},
			Moves: []asm.Move{{To: part(d, 0, 128), From: asm.Expr{Kind: asm.ExprReg, Reg: s}}}})
	}
	insert := func(low int, s asm.Reg) inst {
		return does("ins", asm.Effects{Reads: []asm.RegUse{full(s)}, Writes: []asm.RegUse{part(vec, low, 64)},
			Moves: []asm.Move{{To: part(vec, low, 64), From: asm.Expr{Kind: asm.ExprReg, Reg: s}}}})
	}
	spill := does("str", asm.Effects{Reads: []asm.RegUse{full(sp), part(vec, 0, 128)}, Addressing: []asm.Reg{sp},
		Memory: []asm.Access{{Mem: at(sp, 0), Bytes: 16, Write: true, Stored: holds(16, vec)}}})
	for _, w := range []want{
		{name: "both halves", text: text(insert(0, 1), insert(64, 2), moveSP(-16), spill, load(4, at(sp, 8), 8), moveSP(16)), exit: "p1"},
		{name: "the first half", text: text(insert(0, 1), insert(64, 2), moveSP(-16), spill, load(4, at(sp, 0), 8), moveSP(16)), exit: "p0"},
		{name: "copy", text: text(insert(0, 1), insert(64, 3), wide(12, vec), mov(4, 12)), exit: "p0"},
	} {
		w.entry = fragment()
		w.run(t)
	}
	e := function()
	want{name: "the upper half is not preserved", entry: e, text: text(insert(0, 3), wide(half, half), ret())}.run(t)
	want{name: "the lower half is", entry: e, text: text(wide(half, vec), ret()), refuse: "preserve"}.run(t)
}

func TestDeclarations(t *testing.T) {
	s := Analyze(text(push(5), num(5, 0), pop(5), num(4, 0)), fragment())
	if want := []asm.RegUse{full(4)}; !reflect.DeepEqual(s.Changed, want) {
		t.Errorf("saved and restored: %v", s.Changed)
	}
	if s.ReadsMemory || s.WritesMemory || s.ChangesFlags || s.ChangesSystem {
		t.Errorf("nothing else is changed: %+v", s)
	}
	// The compiler may have put the bound operand into the register that is saved.
	s = Analyze(text(push(5), num(5, 0), mov(4, asm.BoundReg(0)), pop(5)), fragment())
	if want := []asm.RegUse{full(4), full(5)}; !reflect.DeepEqual(s.Changed, want) {
		t.Errorf("with a bound operand: %v", s.Changed)
	}
	s = Analyze(text(callLink(label("f"))), fragment())
	if !slices.Contains(s.Changed, AnyLost) || !s.ReadsMemory || !s.WritesMemory || !s.ChangesFlags {
		t.Errorf("call: %+v", s)
	}
	s = Analyze(text(does("low", asm.Effects{Writes: []asm.RegUse{part(4, 0, 8)}, System: true}), compare(1, 2)), fragment())
	if want := []asm.RegUse{part(4, 0, 8)}; !reflect.DeepEqual(s.Changed, want) || !s.ChangesFlags || !s.ChangesSystem {
		t.Errorf("low bits: %+v", s)
	}
	got := Lost(fragment().Convention, []asm.RegUse{full(4), full(5), full(sp), full(res), part(half, 0, 128), full(asm.BoundReg(1))})
	if want := []asm.RegUse{full(4), part(half, 64, 64)}; !reflect.DeepEqual(got, want) {
		t.Errorf("lost: %v", got)
	}
}

func TestNoProgram(t *testing.T) {
	if s := Analyze(nil, fragment()); len(s.Refusals) != 1 {
		t.Error(s)
	}
	if s := Analyze(text(), asm.Entry{}); len(s.Refusals) != 1 {
		t.Error(s)
	}
}

func TestInOrder(t *testing.T) {
	in := []asm.Event{{Line: 1}, {Line: 2, Again: true}, {Line: 3, Again: true}, {Line: 4}}
	want := []asm.Event{{Line: 1}, {Line: 2}, {Line: 3}, {Line: 2, Maybe: true}, {Line: 3, Maybe: true}, {Line: 4}}
	if got := InOrder(in); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestMayBe(t *testing.T) {
	for v, want := range map[asm.Value][2]bool{
		{}: {true, true}, input(1): {true, true}, input(0): {false, false}, {Kind: asm.Loaded, Input: 1}: {false, true},
		{Kind: asm.Number, Input: 1}: {false, false}, {Kind: asm.Frame, Input: 1}: {false, false},
	} {
		if got := [2]bool{MayBe(v, 1), MayReach(v, 1)}; got != want {
			t.Errorf("%s: %v", show(v), got)
		}
	}
}

func TestLongText(t *testing.T) {
	var parts []any
	for i := 0; i < 4000; i++ {
		parts = append(parts, fmt.Sprint("l", i), add(1, 1, 1), branch(label(fmt.Sprint("l", i*7919%4000))), push(1), pop(4))
	}
	p := text(parts...)
	if s := Analyze(p, fragment()); len(s.Refusals) > 0 {
		t.Error(s.Refusals)
	}
	if s := Analyze(p, fragment()); !reflect.DeepEqual(s, Analyze(p, fragment())) {
		t.Error("two runs differ")
	}
}
