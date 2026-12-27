package flow

import (
	"fmt"
	"math/bits"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
)

// A toy machine runs random programs. Every byte carries the set of what it was made from, and all that
// happens has to be covered by the Summary.

type taint uint32

const (
	fromStack taint = 1 << iota
	fromSymbol
	fromElsewhere
	given0        // << n
	loaded0 taint = given0 << 8
)

func givenBit(n int) taint  { return given0 << n }
func loadedBit(n int) taint { return loaded0 << n }

type word struct {
	n uint64
	t taint
}

type cell struct {
	b byte
	t taint
}

const (
	region    = 1 << 40
	stackBase = 100 * region
	symBase   = 50 * region
)

func small(n uint64) bool { return int64(n) < 1<<36 && int64(n) > -(1<<36) }

type happening struct {
	step  int
	inst  int
	held  bool // Stores: the frame held it when its address was given away
	kind  asm.EventKind
	on    word
	bytes int
	args  []word
	value taint // of Stores: one bit
	must  bool
	ids   []int
}

type machine struct {
	r       [16]word
	mem     map[uint64]cell
	flag    bool
	flagT   taint
	rnd     *rand.Rand
	prog    *toyProgram
	at      int
	step    int
	happens []happening
	escaped bool
	bad     string
	done    string
	written map[asm.Reg]bool
	touched map[uint64]bool // bytes of the frame that the text wrote
	gave    []uint64        // the addresses in the frame that others were given
	begin   [16]word
	kept    bool // a saved register was in the frame while others wrote to it
}

type toyProgram struct {
	asm.Program
	exec  []func(*machine)
	entry asm.Entry
}

func (m *machine) ownFrame(a uint64, size int) bool {
	low := uint64(stackBase - region/2)
	high := uint64(stackBase)
	if !m.prog.entry.Function {
		high -= uint64(m.prog.entry.Convention.RedZone)
	}
	return a >= low && a+uint64(size) <= high
}

func (m *machine) load(a word, size int) word {
	r := word{}
	def := fromElsewhere
	for n := 0; n < 8; n++ {
		if a.t&^(givenBit(n)|loadedBit(n)) == 0 && a.t != 0 {
			def = loadedBit(n)
		}
	}
	if a.t == 0 { // a number in place of a pointer
		def = 0
	}
	for i := 0; i < size; i++ {
		c, ok := m.mem[a.n+uint64(i)]
		if !ok {
			c = cell{b: 0, t: def}
			if (a.n+uint64(i))%8 < 2 { // a small number, or the address of something
				c.b = byte((a.n + uint64(i)) >> 3)
			} else if (a.n+uint64(i))%8 == 5 && (a.n>>4)%2 == 0 {
				c.b = 200
			}
			if def == fromElsewhere || a.n > stackBase-region/2 && a.n < stackBase+region/2 {
				c.t = fromElsewhere
			}
		}
		r.n |= uint64(c.b) << (8 * i)
		r.t |= c.t
	}
	return r
}

func (m *machine) use(a word, size int, kind asm.EventKind) {
	m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: kind, on: a, bytes: size,
		must: !m.ownFrame(a.n, size)})
}

// store: kept is what the place held already.
func (m *machine) store(a word, size int, v word, kept taint) {
	c := m.prog.entry.Convention
	if !m.prog.entry.Function && a.n < stackBase && a.n+uint64(size) > stackBase-uint64(c.RedZone) {
		m.bad = "writes to the red zone"
	}
	own := m.ownFrame(a.n, size)
	if own {
		for i := 0; i < size; i++ {
			m.touched[a.n+uint64(i)] = true
		}
	}
	for i := 0; i < size; i++ {
		m.mem[a.n+uint64(i)] = cell{byte(v.n >> (8 * i)), v.t}
	}
	if own && !m.escaped {
		return
	}
	for b := taint(1); b != 0; b <<= 1 {
		if v.t&b != 0 && kept&b == 0 {
			m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: asm.Stores, on: a, bytes: size, value: b, must: true})
		}
	}
	if v.t&fromStack != 0 {
		m.gave = append(m.gave, v.n)
		m.escape()
	}
}

func (m *machine) escape() {
	if m.escaped {
		return
	}
	m.escaped = true
	var all taint
	for a := range m.touched {
		if a >= m.r[7].n {
			all |= m.mem[a].t
		}
	}
	for b := taint(1); b != 0; b <<= 1 {
		if all&b != 0 {
			m.happens = append(m.happens, happening{step: m.step, inst: m.at, held: true, kind: asm.Stores, on: word{0, fromStack}, value: b, must: true})
		}
	}
}

func (m *machine) set(r asm.Reg, v word) {
	m.r[index(r)] = v
	m.written[r] = true
}

// others is what a callee or the system does to memory.
func (m *machine) others(args []word) {
	for _, a := range args {
		if a.t&fromStack != 0 {
			m.gave = append(m.gave, a.n)
			m.escape()
		}
	}
	if m.escaped {
		for a := range m.touched {
			if a >= m.r[7].n && m.saves(a) {
				m.kept = true
			} else if m.rnd.Intn(2) == 0 {
				m.mem[a] = cell{byte(m.rnd.Int()), fromElsewhere}
			}
		}
		for _, a := range args {
			if a.t&^fromStack != 0 && !small(a.n-stackBase) {
				for i := uint64(0); i < 8; i++ {
					m.mem[a.n+i] = cell{byte(m.r[7].n >> (8 * i)), fromStack | fromElsewhere}
				}
			}
		}
	}
}

// saves says whether the byte is of a register that was saved, and not of anything given away.
func (m *machine) saves(a uint64) bool {
	at := a - (a-stackBase)%8
	for _, g := range m.gave {
		if at <= g && g < at+8 {
			return false
		}
	}
	for _, r := range []int{5, 6, 8} {
		same := true
		for i := uint64(0); i < 8; i++ {
			c, ok := m.mem[at+i]
			same = same && ok && c == cell{byte(m.begin[r].n >> (8 * i)), m.begin[r].t}
		}
		if same {
			return true
		}
	}
	return false
}

// toy makes random instructions.
type toy struct {
	rnd   *rand.Rand
	saved bool // registers 5 and 6 may be written
	link  bool // register 8 holds the return address
	calls bool // it is saved
	prog  *toyProgram
}

func full(r asm.Reg) asm.RegUse { return asm.RegUse{Reg: r, Bits: 64} }

func (t *toy) add(text string, e asm.Effects, f func(*machine)) {
	n := len(t.prog.Insts) + 1
	t.prog.Insts = append(t.prog.Insts, asm.Inst{Line: n, Text: text, Effects: e})
	t.prog.exec = append(t.prog.exec, f)
}

func (t *toy) src() asm.Reg {
	if t.rnd.Intn(12) == 0 {
		return 7
	}
	switch t.rnd.Intn(20) {
	case 0:
		return 8
	case 1, 2: // a bound register: given 3 or a number
		return bound(1 + t.rnd.Intn(2))
	}
	return asm.Reg(1 + t.rnd.Intn(6))
}

const boundAt = 9 // where the machine has the bound operands

func bound(n int) asm.Reg { return asm.BoundReg(n) }

// index is the place of a register in the machine.
func index(r asm.Reg) int {
	if n, ok := r.Bound(); ok {
		return boundAt + n
	}
	return int(r)
}

func (t *toy) dst() asm.Reg {
	if t.rnd.Intn(25) == 0 {
		return bound(1 + t.rnd.Intn(2))
	}
	if t.saved || t.rnd.Intn(30) == 0 {
		return asm.Reg(1 + t.rnd.Intn(6))
	}
	return asm.Reg(1 + t.rnd.Intn(4))
}

type operand struct {
	mem  asm.Mem
	uses []asm.RegUse
	at   func(*machine) word
}

func sumWords(parts ...word) word {
	r := word{}
	whole := false
	for _, p := range parts {
		whole = whole || p.t != 0 && !small(p.n)
	}
	for _, p := range parts {
		r.n += p.n
		if !whole || !small(p.n) {
			r.t |= p.t
		}
	}
	return r
}

func (t *toy) mem() operand {
	m := asm.Mem{Base: t.src(), Disp: int64(t.rnd.Intn(8)) * 4}
	if t.rnd.Intn(3) == 0 {
		m.Base = 7
	}
	if m.Base == 7 && t.rnd.Intn(3) > 0 {
		m.Disp = int64(t.rnd.Intn(4)) * 8
	}
	o := operand{mem: m, uses: []asm.RegUse{full(m.Base)}}
	if t.rnd.Intn(5) == 0 && m.Base != 7 {
		o.mem.Index, o.mem.Scale = asm.Reg(1+t.rnd.Intn(6)), 1<<t.rnd.Intn(4)
		o.uses = append(o.uses, full(o.mem.Index))
	}
	if t.rnd.Intn(15) == 0 {
		o.mem.Base, o.mem.Symbol, o.uses = 0, "table", o.uses[1:]
	}
	if !t.prog.entry.Function && t.rnd.Intn(8) == 0 && (!t.saved && t.prog.entry.Convention.RedZone == 0 || t.rnd.Intn(40) == 0) {
		o = operand{mem: asm.Mem{Bound: 1, Disp: int64(t.rnd.Intn(4)) * 8}}
	}
	k := o.mem
	o.at = func(m *machine) word {
		parts := []word{{uint64(k.Disp), 0}}
		if k.Bound > 0 {
			if m.r[7].n != stackBase {
				m.bad = "memory operand after the stack pointer has moved"
			}
			parts = append(parts, m.r[boundAt])
		}
		if k.Base != 0 {
			parts = append(parts, m.r[index(k.Base)])
		}
		if k.Symbol != "" {
			parts = append(parts, word{symBase, fromSymbol})
		}
		if k.Index != 0 {
			v := m.r[index(k.Index)]
			parts = append(parts, word{v.n * uint64(k.Scale), v.t})
		}
		return sumWords(parts...)
	}
	return o
}

func low(v word, size int) word {
	if size < 8 {
		v.n &= 1<<(8*size) - 1
	}
	return v
}

func holds(size int, regs ...asm.Reg) (r []asm.Stored) {
	for _, x := range regs {
		r = append(r, asm.Stored{Bytes: size, From: asm.Expr{Kind: asm.ExprReg, Reg: x}})
	}
	return r
}

// pair stores two registers, and unpair loads them.
func (t *toy) pair(o operand, a, b asm.Reg) {
	t.add(fmt.Sprintf("stp r%d, r%d, %+v", a, b, o.mem), asm.Effects{Reads: append(slices.Clone(o.uses), full(b), full(a)), Addressing: o.only(a, b),
		Memory: []asm.Access{{Mem: o.mem, Bytes: 16, Write: true, Stored: holds(8, a, b)}}}, func(m *machine) {
		at, v, w := o.at(m), m.r[index(a)], m.r[index(b)]
		m.use(at, 16, asm.Uses)
		m.store(at, 8, v, 0)
		m.store(word{at.n + 8, at.t}, 8, w, 0)
	})
}

func (t *toy) unpair(o operand, a, b asm.Reg) {
	second := o.mem
	second.Disp += 8
	t.add(fmt.Sprintf("ldp r%d, r%d, %+v", a, b, o.mem), asm.Effects{Reads: o.uses, Addressing: o.only(), Writes: []asm.RegUse{full(a), full(b)},
		Moves:  []asm.Move{{To: full(a), From: asm.Expr{Kind: asm.ExprLoad, Mem: o.mem}}, {To: full(b), From: asm.Expr{Kind: asm.ExprLoad, Mem: second}}},
		Memory: []asm.Access{{Mem: o.mem, Bytes: 16, Read: true}}}, func(m *machine) {
		at := o.at(m)
		m.use(at, 16, asm.Uses)
		v, w := m.load(at, 8), m.load(word{at.n + 8, at.t}, 8)
		m.set(a, v)
		m.set(b, w)
	})
}

// only is the registers of the address that are not among those used for something else too.
func (o operand) only(data ...asm.Reg) (r []asm.Reg) {
	for _, u := range o.uses {
		if !slices.Contains(data, u.Reg) {
			r = append(r, u.Reg)
		}
	}
	return r
}

func frameAt(disp int64) operand {
	return operand{mem: asm.Mem{Base: 7, Disp: disp}, uses: []asm.RegUse{full(7)},
		at: func(m *machine) word { return word{m.r[7].n + uint64(disp), m.r[7].t} }}
}

func (t *toy) push(r asm.Reg) {
	t.add(fmt.Sprintf("push r%d", r), asm.Effects{Reads: []asm.RegUse{full(7), full(r)}, Writes: []asm.RegUse{full(7)}, Stack: -8,
		Memory: []asm.Access{{Mem: asm.Mem{Base: 7, Disp: -8}, Bytes: 8, Write: true, Stored: holds(8, r)}}}, func(m *machine) {
		v := m.r[index(r)]
		m.r[7].n -= 8
		m.use(m.r[7], 8, asm.Uses)
		m.store(m.r[7], 8, v, 0)
	})
}

func (t *toy) pop(r asm.Reg) {
	at := asm.Mem{Base: 7}
	t.add(fmt.Sprintf("pop r%d", r), asm.Effects{Reads: []asm.RegUse{full(7)}, Writes: []asm.RegUse{full(7), full(r)}, Stack: 8,
		Moves:  []asm.Move{{To: full(r), From: asm.Expr{Kind: asm.ExprLoad, Mem: at}}},
		Memory: []asm.Access{{Mem: at, Bytes: 8, Read: true}}}, func(m *machine) {
		m.use(m.r[7], 8, asm.Uses)
		v := m.load(m.r[7], 8)
		m.r[7].n += 8
		m.set(r, v)
	})
}

func (t *toy) moveStack(n int64) {
	t.add(fmt.Sprintf("add sp, %d", n), asm.Effects{Reads: []asm.RegUse{full(7)}, Writes: []asm.RegUse{full(7)}, Stack: n, WritesFlags: true},
		func(m *machine) { m.r[7].n += uint64(n); m.flag, m.flagT = false, fromStack })
}

func (t *toy) random(labels int) {
	d, a, b := t.dst(), t.src(), t.src()
	ia, ib, id := index(a), index(b), index(d)
	switch t.rnd.Intn(30) {
	case 0, 1:
		t.add(fmt.Sprintf("mov r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{full(a)}, Writes: []asm.RegUse{full(d)},
			Moves: []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprReg, Reg: a}}}}, func(m *machine) { m.set(d, m.r[ia]) })
	case 2: // 32 bits, the rest zero
		to := asm.RegUse{Reg: d, Bits: 32}
		t.add(fmt.Sprintf("mov32 r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{{Reg: a, Bits: 32}}, Writes: []asm.RegUse{full(d)},
			Moves: []asm.Move{{To: to, From: asm.Expr{Kind: asm.ExprReg, Reg: a}}}}, func(m *machine) { m.set(d, low(m.r[ia], 4)) })
	case 3:
		n := int64(t.rnd.Intn(64))
		width := 32 + 32*t.rnd.Intn(2)
		t.add(fmt.Sprintf("mov r%d, %d", d, n), asm.Effects{Writes: []asm.RegUse{full(d)},
			Moves: []asm.Move{{To: asm.RegUse{Reg: d, Bits: width}, From: asm.Expr{Kind: asm.ExprConst, Const: n}}}},
			func(m *machine) { m.set(d, word{uint64(n), 0}) })
	case 4, 5:
		n := int64(t.rnd.Intn(8)-4) * 4
		t.add(fmt.Sprintf("lea r%d, r%d%+d", d, a, n), asm.Effects{Reads: []asm.RegUse{full(a)}, Writes: []asm.RegUse{full(d)},
			Moves: []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprReg, Reg: a, Const: n}}}},
			func(m *machine) { m.set(d, word{m.r[ia].n + uint64(n), m.r[ia].t}) })
	case 6, 7:
		o := t.mem()
		t.add(fmt.Sprintf("lea r%d, %+v", d, o.mem), asm.Effects{Reads: o.uses, Writes: []asm.RegUse{full(d)},
			Moves: []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprAddress, Mem: o.mem}}}},
			func(m *machine) { m.set(d, o.at(m)) })
	case 8:
		t.add(fmt.Sprintf("xor r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{full(a), full(d)}, Writes: []asm.RegUse{full(d)}, WritesFlags: true},
			func(m *machine) {
				v := word{m.r[id].n ^ m.r[ia].n, m.r[id].t | m.r[ia].t}
				m.set(d, v)
				m.flag, m.flagT = v.n&1 == 0, v.t
			})
	case 9, 10, 11:
		o, size := t.mem(), []int{8, 8, 8, 4, 1}[t.rnd.Intn(5)]
		width := 64
		if size < 8 && t.rnd.Intn(2) == 0 {
			width = 8 * size
		}
		t.add(fmt.Sprintf("load%d r%d, %+v", size, d, o.mem), asm.Effects{Reads: o.uses, Addressing: o.only(), Writes: []asm.RegUse{full(d)},
			Moves:  []asm.Move{{To: asm.RegUse{Reg: d, Bits: width}, From: asm.Expr{Kind: asm.ExprLoad, Mem: o.mem}}},
			Memory: []asm.Access{{Mem: o.mem, Bytes: size, Read: true}}}, func(m *machine) {
			at := o.at(m)
			m.use(at, size, asm.Uses)
			m.set(d, m.load(at, size))
		})
	case 12: // the low byte alone
		to := asm.RegUse{Reg: d, Bits: 8}
		t.add(fmt.Sprintf("mov8 r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{{Reg: a, Bits: 8}}, Writes: []asm.RegUse{to},
			Moves: []asm.Move{{To: to, From: asm.Expr{Kind: asm.ExprReg, Reg: a}}}}, func(m *machine) {
			m.set(d, word{m.r[id].n&^255 | m.r[ia].n&255, m.r[id].t | m.r[ia].t})
		})
	case 13, 14, 15:
		o, size := t.mem(), []int{8, 8, 8, 4, 1}[t.rnd.Intn(5)]
		maybe := t.rnd.Intn(5) == 0
		e := asm.Effects{Reads: append(slices.Clone(o.uses), asm.RegUse{Reg: a, Bits: 8 * size}),
			Memory: []asm.Access{{Mem: o.mem, Bytes: size, Write: true, Maybe: maybe, Stored: holds(size, a)}}, Addressing: o.only(a), ReadsFlags: maybe}
		swapped := t.rnd.Intn(5) == 0
		if swapped {
			e.Memory[0].Stored = nil
		}
		t.add(fmt.Sprintf("store%d r%d, %+v maybe=%v swapped=%v", size, a, o.mem, maybe, swapped), e, func(m *machine) {
			if at := o.at(m); !maybe || m.flag {
				m.use(at, size, asm.Uses)
				v := low(m.r[ia], size)
				if swapped {
					v.n = bits.ReverseBytes64(v.n) >> (64 - 8*size)
				}
				m.store(at, size, v, 0)
			}
		})
	case 16:
		o := t.mem()
		t.add(fmt.Sprintf("store0 %+v", o.mem), asm.Effects{Reads: o.uses, Addressing: o.only(),
			Memory: []asm.Access{{Mem: o.mem, Bytes: 8, Write: true, Stored: []asm.Stored{{Bytes: 8, From: asm.Expr{Kind: asm.ExprConst}}}}}},
			func(m *machine) {
				at := o.at(m)
				m.use(at, 8, asm.Uses)
				m.store(at, 8, word{}, 0)
			})
	case 17: // adds to memory, and gives what it held
		o := t.mem()
		t.add(fmt.Sprintf("xadd r%d, %+v", d, o.mem), asm.Effects{Reads: append(slices.Clone(o.uses), full(d)), Addressing: o.only(d), Writes: []asm.RegUse{full(d)}, WritesFlags: true,
			Moves:  []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprLoad, Mem: o.mem}}},
			Memory: []asm.Access{{Mem: o.mem, Bytes: 8, Read: true, Write: true}}}, func(m *machine) {
			at := o.at(m)
			m.use(at, 8, asm.Uses)
			was := m.load(at, 8)
			m.store(at, 8, word{was.n + m.r[id].n, was.t | m.r[id].t}, was.t)
			m.set(d, was)
			m.flag, m.flagT = was.n&1 == 0, was.t
		})
	case 18:
		t.add(fmt.Sprintf("cmp r%d, r%d", a, b), asm.Effects{Reads: []asm.RegUse{full(a), full(b)}, WritesFlags: true},
			func(m *machine) { m.flag, m.flagT = m.r[ia].n&15 < m.r[ib].n&15, m.r[ia].t|m.r[ib].t })
	case 19:
		t.add(fmt.Sprintf("adc r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{full(a), full(d)}, Writes: []asm.RegUse{full(d)}, ReadsFlags: true},
			func(m *machine) {
				v := word{m.r[id].n + m.r[ia].n, m.r[id].t | m.r[ia].t | m.flagT}
				if m.flag {
					v.n++
				}
				m.set(d, v)
			})
	case 20:
		t.add(fmt.Sprintf("cmov r%d, r%d", d, a), asm.Effects{Reads: []asm.RegUse{full(a), full(d)}, Writes: []asm.RegUse{full(d)}, ReadsFlags: true,
			Moves: []asm.Move{{To: full(d), From: asm.Expr{Kind: asm.ExprReg, Reg: a}, Maybe: true}}}, func(m *machine) {
			if m.flag {
				m.set(d, m.r[ia])
			}
			m.written[d] = true
		})
	case 21:
		if t.rnd.Intn(2) == 0 {
			t.add("syscall", asm.Effects{Flow: asm.Syscall}, func(m *machine) {
				args := []word{m.r[2], m.r[3]}
				m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: asm.EntersKernel, args: args, must: true})
				m.others(args)
				m.set(1, word{m.rnd.Uint64(), fromElsewhere})
				m.set(4, word{m.rnd.Uint64(), fromElsewhere})
			})
			return
		}
		if t.link {
			if !t.calls && t.rnd.Intn(8) > 0 {
				return
			}
			t.add("bl f", asm.Effects{Flow: asm.Call, Dest: asm.Dest{Symbol: "f"}, Writes: []asm.RegUse{full(8)}}, callee)
			return
		}
		t.add("call f", asm.Effects{Flow: asm.Call, Dest: asm.Dest{Symbol: "f"}, Reads: []asm.RegUse{full(7)}, Writes: []asm.RegUse{full(7)}, Stack: -8,
			Memory: []asm.Access{{Mem: asm.Mem{Base: 7, Disp: -8}, Bytes: 8, Write: true}}}, callee)
	case 27:
		if t.rnd.Intn(2) == 0 {
			t.unpair(t.mem(), d, asm.Reg(1+(d+1)%4))
			return
		}
		t.pair(t.mem(), a, b)
	case 28:
		o := t.mem()
		t.add(fmt.Sprintf("addm r%d, %+v", d, o.mem), asm.Effects{Reads: append(slices.Clone(o.uses), full(d)), Addressing: o.only(d), Writes: []asm.RegUse{full(d)},
			Memory: []asm.Access{{Mem: o.mem, Bytes: 8, Read: true}}}, func(m *machine) {
			at := o.at(m)
			m.use(at, 8, asm.Uses)
			v := m.load(at, 8)
			m.set(d, word{v.n + m.r[id].n, v.t | m.r[id].t})
		})
	case 29: // the address of a local variable, as an argument
		o := frameAt(int64(t.rnd.Intn(4)) * 8)
		to := asm.Reg(1 + t.rnd.Intn(2))
		t.add(fmt.Sprintf("lea r%d, %+v", to, o.mem), asm.Effects{Reads: o.uses, Writes: []asm.RegUse{full(to)},
			Moves: []asm.Move{{To: full(to), From: asm.Expr{Kind: asm.ExprAddress, Mem: o.mem}}}}, func(m *machine) { m.set(to, o.at(m)) })
	case 22, 23, 24, 25:
		to := fmt.Sprintf("L%d", t.rnd.Intn(labels))
		if t.rnd.Intn(6) == 0 {
			t.add("jmp "+to, asm.Effects{Flow: asm.Jump, Dest: asm.Dest{Symbol: to}}, func(m *machine) { m.at = m.prog.Labels[to] - 1 })
			return
		}
		t.add("jcc "+to, asm.Effects{Flow: asm.Branch, ReadsFlags: true, Dest: asm.Dest{Symbol: to}}, func(m *machine) {
			if m.flag != (m.rnd.Intn(3) == 0) { // the conditions differ
				m.at = m.prog.Labels[to] - 1
			}
		})
	case 26:
		switch {
		case t.rnd.Intn(3) == 0:
			t.add("stop", asm.Effects{Flow: asm.Stop}, func(m *machine) {
				m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: asm.NeverReturns, must: true})
				m.done = "stop"
			})
		case !t.prog.entry.Function:
			t.add("jcc bound", asm.Effects{Flow: asm.Branch, ReadsFlags: true, Dest: asm.Dest{Bound: 3}}, func(m *machine) {
				if m.flag {
					m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: asm.Leaves, must: true})
					m.done = "leave"
				}
			})
		default:
			t.push(a)
			t.pop(d)
		}
	}
}

func callee(m *machine) {
	args := []word{m.r[1], m.r[2]}
	m.happens = append(m.happens, happening{step: m.step, inst: m.at, kind: asm.Calls, args: args, must: true})
	m.others(args)
	for a := range m.touched {
		if a < m.r[7].n {
			m.mem[a] = cell{byte(m.rnd.Int()), fromElsewhere}
		}
	}
	for _, r := range []asm.Reg{1, 2, 3, 4, 8} {
		m.set(r, word{m.rnd.Uint64(), fromElsewhere})
	}
	m.flag, m.flagT = m.rnd.Intn(2) == 0, fromElsewhere
}

func newToy(seed int64) *toyProgram {
	rnd := rand.New(rand.NewSource(seed))
	p := &toyProgram{entry: asm.Entry{Function: rnd.Intn(2) == 0, Registers: map[asm.Reg]asm.Value{
		1: {Kind: asm.Given, OffsetKnown: true}, 2: {Kind: asm.Given, Input: 1, OffsetKnown: true}, 3: {Kind: asm.Number},
	}}}
	p.entry.Convention = asm.Convention{Target: asm.Target{OS: asm.Linux}, Ints: []asm.Reg{1, 2}, Results: []asm.Reg{1}, StackPointer: 7,
		Preserved: []asm.RegUse{full(5), full(6)}, RedZone: 32 * rnd.Intn(2),
		Syscall: asm.SyscallConvention{Number: 1, Args: []asm.Reg{2, 3}, Result: 1, Changed: []asm.Reg{4}}}
	if rnd.Intn(2) == 0 {
		p.entry.Registers[5] = asm.Value{Kind: asm.Given, Input: 2, OffsetKnown: true}
	}
	for n, v := range []asm.Value{{Kind: asm.Given, Input: 4, OffsetKnown: true}, {Kind: asm.Given, Input: 3, OffsetKnown: true}, {Kind: asm.Number}} {
		p.entry.Registers[bound(n)] = v
	}
	t := &toy{rnd: rnd, prog: p, saved: rnd.Intn(2) == 0, link: rnd.Intn(2) == 0}
	if t.link {
		p.entry.Convention.ReturnReg = 8
		t.calls = rnd.Intn(2) == 0
	}
	other := asm.Reg(4) // beside register 8 in a pair
	room := int64(rnd.Intn(4)) * 8
	if !p.entry.Function {
		room += int64(p.entry.Convention.RedZone)
	}
	if room > 0 {
		t.moveStack(-room)
	}
	if t.saved {
		t.push(5)
		t.push(6)
	}
	if t.calls {
		t.moveStack(-16)
		t.pair(frameAt(0), other, 8)
	}
	n := 2 + rnd.Intn(12)
	labels := 1 + rnd.Intn(4)
	p.Labels = map[string]int{}
	first := len(p.Insts)
	for i := 0; i < n; i++ {
		t.random(labels)
	}
	last := len(p.Insts)
	for i := 0; i < labels; i++ {
		p.Labels[fmt.Sprintf("L%d", i)] = first + rnd.Intn(last-first+1)
	}
	if t.calls {
		t.unpair(frameAt(0), other, 8)
		t.moveStack(16)
	}
	if t.saved {
		t.pop(6)
		t.pop(5)
	}
	if room > 0 {
		t.moveStack(room)
	}
	if p.entry.Function && t.link {
		t.add("ret r8", asm.Effects{Flow: asm.Return, Dest: asm.Dest{Reg: 8}, Reads: []asm.RegUse{full(8)}}, func(m *machine) {
			if m.r[8] != m.begin[8] {
				m.bad = "return address overwritten"
			}
			m.done = "end"
		})
	} else if p.entry.Function {
		t.add("ret", asm.Effects{Flow: asm.Return, Reads: []asm.RegUse{full(7)}, Writes: []asm.RegUse{full(7)}, Stack: 8,
			Memory: []asm.Access{{Mem: asm.Mem{Base: 7}, Bytes: 8, Read: true}}}, func(m *machine) {
			if m.load(m.r[7], 8).n != 0x1234567890 {
				m.bad = "return address overwritten"
			}
			m.done = "end"
		})
	}
	return p
}

func start(p *toyProgram, rnd *rand.Rand) *machine {
	m := &machine{mem: map[uint64]cell{}, rnd: rnd, prog: p, written: map[asm.Reg]bool{}, touched: map[uint64]bool{}}
	for _, reg := range []asm.Reg{1, 2, 3, 4, 5, 6, 8, bound(0), bound(1), bound(2)} {
		r := index(reg)
		m.r[r] = word{uint64(60+r) * region, fromElsewhere}
		if v, ok := p.entry.Registers[reg]; ok {
			m.r[r] = word{uint64(v.Input+1) * region, givenBit(v.Input)}
			if v.Kind == asm.Number {
				m.r[r] = word{uint64(rnd.Intn(16)), 0}
			}
		}
	}
	m.r[7] = word{stackBase, fromStack}
	for i := 0; i < 8; i++ {
		m.mem[stackBase+uint64(i)] = cell{byte(uint64(0x1234567890) >> (8 * i)), fromElsewhere}
	}
	m.begin = m.r
	return m
}

func covers(v asm.Value, w word) bool {
	base, may := uint64(0), taint(0)
	switch v.Kind {
	case asm.Number:
	case asm.Given:
		base, may = uint64(v.Input+1)*region, givenBit(v.Input)
	case asm.Address:
		base, may = symBase, fromSymbol
	case asm.Frame:
		base, may = stackBase, fromStack
	case asm.Loaded:
		return w.t&^loadedBit(v.Input) == 0
	default:
		return true
	}
	if v.OffsetKnown {
		return w.n == base+uint64(v.Offset)
	}
	return w.t&^may == 0
}

// unnamed: nothing but a call changes register 8, and neither the text nor the convention names it.
func unnamed(p *toyProgram, r asm.Reg) bool {
	return r == 8 && p.entry.Convention.ReturnReg == asm.NoReg && !slices.ContainsFunc(p.Insts, func(i asm.Inst) bool {
		return slices.ContainsFunc(append(slices.Clone(i.Effects.Reads), i.Effects.Writes...), func(u asm.RegUse) bool { return u.Reg == 8 })
	})
}

func coversTaint(v asm.Value, t taint) bool {
	v.OffsetKnown = false
	return covers(v, word{0, t})
}

// check runs p and returns what the summary misses.
func check(p *toyProgram, s asm.Summary, rnd *rand.Rand) (string, *machine) {
	m := start(p, rnd)
	begin := m.r
	for m.step = 0; m.step < 80 && m.done == "" && m.bad == ""; m.step++ {
		if m.at == len(p.Insts) {
			m.done = "end"
			break
		}
		p.exec[m.at](m)
		m.at++
	}
	if m.done == "end" || m.done == "leave" {
		if m.r[7] != begin[7] {
			m.bad = "stack pointer"
		}
		if p.entry.Function && (m.r[5] != begin[5] || m.r[6] != begin[6]) {
			m.bad = "preserved register"
		}
		for r := range m.written {
			if unnamed(p, r) && slices.Contains(s.Changed, AnyLost) {
				continue
			}
			if v, ok := s.Exit[r]; !ok || !covers(v, m.r[index(r)]) {
				return fmt.Sprintf("exit of r%d is %+v, not %x", r, v, m.r[index(r)]), m
			}
		}
	}
	if m.bad != "" {
		return "not refused: " + m.bad, m
	}
	for r := range m.written {
		if unnamed(p, r) && slices.Contains(s.Changed, AnyLost) {
			continue
		}
		found := m.done == "" || m.done == "stop" || m.r[index(r)] == begin[index(r)]
		for _, u := range s.Changed {
			found = found || u.Reg == r
		}
		if !found {
			return fmt.Sprintf("r%d changed", r), m
		}
	}
	happened := map[int]bool{}
	turns := map[int]map[int]bool{}
	for i := range m.happens {
		h := &m.happens[i]
		for id, e := range s.Events {
			if e.Kind != h.kind || e.Line != h.inst+1 {
				continue
			}
			switch e.Kind {
			case asm.Uses:
				if e.Bytes != h.bytes || !covers(e.On, h.on) {
					continue
				}
			case asm.Stores:
				if h.held && e.On.Kind != asm.Frame || !h.held && !covers(e.On, h.on) || !coversTaint(e.Stored, h.value) {
					continue
				}
			}
			ok := len(h.args) <= len(e.Args)
			for k := 0; ok && k < len(h.args); k++ {
				ok = covers(e.Args[k], h.args[k])
			}
			if ok {
				h.ids = append(h.ids, id)
				happened[id] = true
				if turns[id] == nil {
					turns[id] = map[int]bool{}
				}
				turns[id][h.step] = true
			}
		}
		if h.must && len(h.ids) == 0 {
			return fmt.Sprintf("nothing covers %+v", *h), m
		}
		if h.must && h.kind != asm.NeverReturns && h.kind != asm.Leaves && (!s.ReadsMemory && !s.WritesMemory) {
			return "memory is not declared", m
		}
	}
	first, last := map[int]int{}, map[int]int{}
	marked := append([]asm.Event(nil), s.Events...)
	for i := range marked {
		marked[i].Label = i
	}
	for at, e := range InOrder(marked) {
		if _, ok := first[e.Label]; !ok {
			first[e.Label] = at
		}
		last[e.Label] = at
	}
	for i, x := range m.happens {
		for _, y := range m.happens[i+1:] {
			if x.step == y.step || len(x.ids) == 0 || len(y.ids) == 0 {
				continue
			}
			ok := false
			for _, a := range x.ids {
				for _, b := range y.ids {
					ok = ok || first[a] < last[b]
				}
			}
			if !ok {
				return fmt.Sprintf("%+v is listed after %+v", x, y), m
			}
		}
	}
	for id, e := range s.Events {
		if m.done != "" && !e.Maybe && !happened[id] && e.Kind != asm.Stores {
			return fmt.Sprintf("did not happen: %+v", e), m
		}
		if !e.Again && len(turns[id]) > 1 {
			return fmt.Sprintf("happened again: %+v", e), m
		}
	}
	return "", m
}

func (p *toyProgram) String() string {
	var b strings.Builder
	for i, in := range p.Insts {
		for l, n := range p.Labels {
			if n == i {
				fmt.Fprintf(&b, "%s:\n", l)
			}
		}
		fmt.Fprintf(&b, "%3d  %s\n", in.Line, in.Text)
	}
	fmt.Fprintf(&b, "%v function=%v redzone=%d %v\n", p.Labels, p.entry.Function, p.entry.Convention.RedZone, p.entry.Registers)
	return b.String()
}

func TestRandomPrograms(t *testing.T) {
	programs := 30000
	if testing.Short() {
		programs = 5000
	}
	accepted, runs, ended, things := 0, 0, 0, 0
	kept, pairs, operands, linked := 0, 0, 0, 0 // of the runs to an end
	reasons := map[string]int{}
	for seed := 0; seed < programs; seed++ {
		p := newToy(int64(seed))
		s := Analyze(&p.Program, p.entry)
		if len(s.Refusals) > 0 {
			reasons[s.Refusals[0].Reason]++
			continue
		}
		accepted++
		for k := 0; k < 4; k++ {
			missing, m := check(p, s, rand.New(rand.NewSource(int64(k))))
			if missing != "" {
				t.Fatalf("seed %d run %d: %s\n%s\n%+v", seed, k, missing, p, s)
			}
			runs++
			things += len(m.happens)
			if m.done != "" {
				ended++
				if m.kept {
					kept++
				}
				if strings.Contains(p.String(), "stp") {
					pairs++
				}
				if strings.Contains(p.String(), "Bound:1") {
					operands++
				}
				if p.entry.Function && p.entry.Convention.ReturnReg != asm.NoReg {
					linked++
				}
			}
		}
	}
	if accepted < programs/10 {
		t.Errorf("only %d of %d programs are accepted", accepted, programs)
	}
	if kept == 0 || pairs == 0 || operands == 0 || linked == 0 {
		t.Error("the programs do not try everything")
	}
	t.Logf("%d runs with a saved register while a callee writes to the frame, %d with pairs, %d with memory operands, %d with a link register",
		kept, pairs, operands, linked)
	t.Logf("%d programs, %d accepted, %d runs, %d to an end, %d things happened", programs, accepted, runs, ended, things)
	for r, n := range reasons {
		t.Logf("%6d refused first for: %s", n, r)
	}
}
