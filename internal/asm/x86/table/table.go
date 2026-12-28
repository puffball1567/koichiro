// Package table gives the meaning of the instructions of x86-64.
//
// forms.go is written by tools/asmgen/x86 from the data files of Intel XED: which operands an
// instruction has, those it does not name included, how each is accessed, and the flags. What XED does
// not say is added by hand: names.go has the other spellings of a mnemonic, special.go the values that
// moves carry and the instructions whose effects do not follow from their operands.
//
// A line of forms is a list of operands, a bar and a list of properties. An operand is
//
//	[=|+] what : access [: bits] [* count]
//
// "=" marks an operand that is always the same, "+" one that the text does not have. what is
//
//	r8 r16 r32 r64       a general register
//	x y z mm k t st      a register of xmm, ymm, zmm, mmx, opmask, tile, x87
//	seg cr dr bnd        a segment, control, debug, bound register
//	rax, st0, mxcsr ...  this register
//	m64  m512/32         memory of so many bits; or, broadcast, an element of 32
//	mv32x                elements of memory at addresses made from an xmm register
//	m8@rdi  m64@0        memory at a register, or at the one that the first operand names
//	agen i rel 1         an address, an immediate, a target, the number 1
//
// access is made of r and w, after c where it depends on a value (rcw: only the write does). bits are
// those used of a register, and count the registers of a group that the operand is the first of.
//
// Effects follows these rules where asm.Effects leaves a choice:
//
//   - A write of a general register of 32 bits is one of all 64, and one of xmm or ymm by an
//     instruction with a VEX or EVEX prefix one of all 512, since the rest is cleared.
//   - Move.To is the part of the register that gets the low bits of From, and Stored the low bytes. To
//     may be less than what is in Writes, as for a register of 32 bits: the rest is then cleared, or for
//     movsx a copy of the sign.
//   - Stored with an access of Bytes 0, as for rep stos, is one element: whatever number of them is
//     written, each has this content. The access is Maybe, as the number may be 0. The content that
//     movs copies from memory is not named, and Stored is empty.
//   - Addresses are in terms of the registers before the instruction. A change of the stack pointer is
//     in Stack, in Writes and, as a value, in Moves: these are the same change.
//   - Addressing includes the stack pointer of push and pop and the registers that a string instruction
//     steps, though these change: what they change to is an address too.
//   - RIP is never in Reads: an address relative to it is constant.
//   - A call has the return address as an access and a Stack of 0, as the return takes it off again.
//   - Status that arithmetic leaves in mxcsr and the x87 status word is not listed; a write of their
//     control bits is one of reg.Other and System.
//   - WritesFlags includes the direction flag; setting it, or restoring it, is also System.
//   - Prefetches and other hints do not access memory; an instruction on a cache line accesses the
//     byte that is named.
package table

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

type kind uint8

const (
	general kind = iota + 1
	vector
	mmx
	opmask
	tile
	stack87
	segment
	control
	debug
	bounds
	fixed  // use, or name where there is no register for it
	memory // bits, element, at
	vectorMemory
	address
	immediate
	one
	target
)

type access uint8

const (
	read access = 1 << iota
	write
	maybe      // both, or the one there is
	maybeWrite // the write only
)

type operand struct {
	kind    kind
	hidden  bool
	access  access
	bits    int  // of the operand
	index   byte // of vectorMemory: x, y or z
	used    int  // of a register; 0 for all
	count   int
	element int    // of a broadcast
	name    string // of a fixed register
	use     asm.RegUse
	at      string // hidden memory: the base, with +al for an index
	data    bool   // hidden memory in the data segment
}

type form struct {
	operands []operand
	tags     map[string]bool
	size     int // the operand size, 0 where there is none
	push     int // bytes
	pop      int
}

type tables struct {
	forms []*form
	names map[string][]int
}

var parsed = sync.OnceValue(func() *tables {
	t := &tables{names: map[string][]int{}}
	for _, line := range strings.Split(forms, "\n") {
		t.forms = append(t.forms, parseForm(line))
	}
	for _, line := range strings.Split(names, "\n") {
		f := strings.Fields(line)
		for _, n := range f[1:] {
			t.names[f[0]] = append(t.names[f[0]], number(n))
		}
	}
	return t
})

// number reads a number of the generated tables. A wrong one is a mistake of the generator.
func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic("x86 table: " + err.Error())
	}
	return n
}

func parseForm(line string) *form {
	left, right, _ := strings.Cut(line, "|")
	f := &form{tags: map[string]bool{}}
	for _, t := range strings.Fields(right) {
		if n, ok := strings.CutPrefix(t, "push"); ok {
			f.push = number(n)
		} else if n, ok := strings.CutPrefix(t, "pop"); ok {
			f.pop = number(n)
		} else if n, ok := strings.CutPrefix(t, "o"); ok {
			f.size = number(n)
		} else {
			f.tags[t] = true
		}
	}
	for _, s := range strings.Fields(left) {
		f.operands = append(f.operands, parseOperand(s))
	}
	return f
}

var classes = map[string]operand{
	"r8": {kind: general, bits: 8}, "r16": {kind: general, bits: 16}, "r32": {kind: general, bits: 32},
	"r64": {kind: general, bits: 64}, "x": {kind: vector, bits: 128}, "y": {kind: vector, bits: 256},
	"z": {kind: vector, bits: 512}, "mm": {kind: mmx, bits: 64}, "k": {kind: opmask, bits: 64},
	"t": {kind: tile, bits: tileBits}, "st": {kind: stack87, bits: 80}, "seg": {kind: segment}, "cr": {kind: control},
	"dr": {kind: debug}, "bnd": {kind: bounds}, "agen": {kind: address}, "i": {kind: immediate}, "1": {kind: one},
	"rel": {kind: target},
}

const tileBits = 8192

func parseOperand(s string) operand {
	mark := s[0]
	s = strings.TrimLeft(s, "=+")
	s, count, grouped := strings.Cut(s, "*")
	f := strings.Split(s, ":")
	what := f[0]
	o, ok := classes[what]
	if size, isMemory := strings.CutPrefix(what, "m"); !ok && isMemory && what != "mxcsr" && what != "msrs" {
		o.kind = memory
		if rest, ok := strings.CutPrefix(size, "v"); ok {
			o.kind, size, o.index = vectorMemory, rest[:len(rest)-1], rest[len(rest)-1]
		}
		size, o.at, _ = strings.Cut(size, "@")
		o.at, o.data = strings.CutSuffix(o.at, "@s")
		size, element, broadcast := strings.Cut(size, "/")
		o.bits = number(size)
		if broadcast {
			o.element = number(element)
		}
	} else if !ok {
		o = operand{kind: fixed, name: what}
		o.use, _ = lookup(what)
		o.bits = o.use.Bits
	}
	o.hidden = mark == '+'
	o.count = 1
	if grouped {
		o.count = number(count)
	}
	switch f[1] {
	case "r":
		o.access = read
	case "w":
		o.access = write
	case "rw":
		o.access = read | write
	case "cr":
		o.access = read | maybe
	case "cw":
		o.access = write | maybe
	case "crw":
		o.access = read | write | maybe
	case "rcw":
		o.access = read | write | maybeWrite
	default:
		panic("x86 table: access " + f[1])
	}
	if len(f) > 2 {
		o.used = number(f[2])
	}
	return o
}

var byName = func() map[string]asm.RegUse {
	m := map[string]asm.RegUse{"fs": {Reg: reg.FS, Bits: 64}, "gs": {Reg: reg.GS, Bits: 64},
		"fsbase": {Reg: reg.FS, Bits: 64}, "gsbase": {Reg: reg.GS, Bits: 64}}
	for i, n := range []string{"ax", "cx", "dx", "bx", "sp", "bp", "si", "di"} {
		r := reg.RAX + asm.Reg(i)
		m["r"+n], m["e"+n], m[n] = asm.RegUse{Reg: r, Bits: 64}, asm.RegUse{Reg: r, Bits: 32}, asm.RegUse{Reg: r, Bits: 16}
		if i < 4 {
			m[n[:1]+"l"], m[n[:1]+"h"] = asm.RegUse{Reg: r, Bits: 8}, asm.RegUse{Reg: r, Low: 8, Bits: 8}
		}
	}
	m["r11"] = asm.RegUse{Reg: reg.R8 + 3, Bits: 64}
	for i := range 8 {
		m[fmt.Sprintf("xmm%d", i)] = asm.RegUse{Reg: reg.ZMM0 + asm.Reg(i), Bits: 128}
		m[fmt.Sprintf("st%d", i)] = asm.RegUse{Reg: reg.ST0 + asm.Reg(i), Bits: 80}
	}
	return m
}()

func lookup(name string) (asm.RegUse, bool) {
	u, ok := byName[name]
	return u, ok
}

type table struct{}

// New returns the instructions of x86-64.
func New() asm.Table { return table{} }

// request is a Form that has been made regular: hints are taken out and prefixes read.
type request struct {
	asm.Form
	repeat   string  // rep, repe or repne
	segment  asm.Reg // of a prefix
	noFlags  bool    // {nf}
	rounding bool    // {sae} or {rn-sae}
	mask     asm.Reg
	zeroing  bool
}

func refuse(f asm.Form, format string, args ...any) error {
	return &asm.Error{Line: f.Line, Text: f.Text, Reason: fmt.Sprintf(format, args...)}
}

// match is a form that fits, with the operand of the text for each of its own; -1 for one not there.
type match struct {
	name string
	form *form
	text []int
	rank int // the lower the better
}

func (table) Effects(f asm.Form) (asm.Effects, error) {
	q, err := regular(f)
	if err != nil {
		return asm.Effects{}, err
	}
	if e, ok, err := stringInstruction(q); ok || err != nil {
		return e, err
	}
	fits, err := find(q)
	if err != nil {
		return asm.Effects{}, err
	}
	var out *asm.Effects
	for _, m := range fits {
		e, err := effects(q, m)
		if err != nil {
			return asm.Effects{}, err
		}
		if out != nil && !merge(&e, *out) {
			return asm.Effects{}, refuse(f, "the text leaves open which form of the instruction it is")
		}
		out = &e
	}
	return *out, nil
}

// find returns the forms that fit best: at least one if there is no error.
func find(q *request) ([]match, error) {
	t := parsed()
	var fits []match
	known := false
	may := candidates(q.Mnemonic, q.Dialect)
	if len(may) == 0 && q.repeat != "" { // the name may only exist with the prefix
		may = append(may, candidate{name: q.Mnemonic})
	}
	if arithmetic[q.Mnemonic] && len(q.Operands) == 0 {
		may = candidates(q.Mnemonic+"p", q.Dialect) // fadd alone is faddp
	}
	for _, c := range may {
		if q.repeat != "" {
			var err error
			if c.name, err = repeated(q, c.name); err != nil {
				return nil, err
			}
		}
		for _, i := range t.names[c.name] {
			known = true
			fits = append(fits, fit(q, c, t.forms[i])...)
		}
	}
	if !known {
		return nil, refuse(q.Form, "unknown instruction")
	}
	if len(fits) == 0 {
		return nil, refuse(q.Form, "no form of the instruction has these operands")
	}
	fits, err := oneSize(q, fits)
	if err != nil {
		return nil, err
	}
	best := fits[0].rank
	for _, m := range fits {
		best = min(best, m.rank)
	}
	return slices.DeleteFunc(fits, func(m match) bool { return m.rank != best }), nil
}

// oneSize keeps the forms of one size of memory, or refuses if the text allows several.
func oneSize(q *request, fits []match) ([]match, error) {
	sizes := map[int]bool{}
	size := func(m match) int {
		if m.form.tags["nop"] || m.form.tags["hint"] {
			return 0
		}
		for i, o := range m.form.operands {
			if o.kind == memory && m.text[i] >= 0 {
				if q.Operands[m.text[i]].Broadcast {
					return o.element
				}
				return o.bits
			}
		}
		if m.form.push != 0 || m.form.pop != 0 || m.name == "leave" {
			return m.form.size
		}
		return 0
	}
	stack := true
	for _, m := range fits {
		sizes[size(m)] = true
		stack = stack && (m.form.push != 0 || m.form.pop != 0 || m.name == "leave")
	}
	if len(sizes) == 1 {
		return fits, nil
	}
	if !stack {
		return nil, refuse(q.Form, "the text leaves the size of the access open")
	}
	var out []match // the stack works in 64 bits unless the text says otherwise
	for _, m := range fits {
		if size(m) == 64 {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil, refuse(q.Form, "the text leaves the size of the access open")
	}
	return out, nil
}

// regular reads the prefixes, and takes out of the operands what only qualifies the instruction.
func regular(f asm.Form) (*request, error) {
	q := &request{Form: f}
	q.Operands = nil
	lock := false
	for _, p := range f.Prefixes {
		p = strings.Trim(strings.ToLower(p), "{}")
		switch {
		case p == "lock":
			lock = true
		case p == "rep", p == "repe", p == "repne":
			q.repeat = p
		case p == "repz":
			q.repeat = "repe"
		case p == "repnz":
			q.repeat = "repne"
		case p == "nf":
			q.noFlags = true
		case strings.HasPrefix(p, "dfv="):
		case p == "xacquire", p == "xrelease", p == "bnd", p == "notrack", p == "cs", p == "ds", p == "es", p == "ss",
			p == "evex", p == "vex", p == "vex2", p == "vex3", p == "rex", p == "rex2", p == "load", p == "store",
			p == "disp8", p == "disp16", p == "disp32", p == "nooptimize", p == "pt", p == "pn":
			// The encoding, or a hint: no segment but fs and gs has a base.
		case p == "fs":
			q.segment = reg.FS
		case p == "gs":
			q.segment = reg.GS
		case (p == "data16" || p == "rex.w" || p == "rex64") && f.Mnemonic == "nop":
		default:
			return nil, refuse(f, "unknown prefix %s", p)
		}
	}
	for i, o := range f.Operands {
		if o.Kind == asm.OperandOther {
			word := strings.Trim(strings.ToLower(o.Name), "{}")
			switch {
			case word == "sae", strings.HasSuffix(word, "-sae"):
				q.rounding = true
				continue
			case strings.HasPrefix(word, "dfv="):
				continue
			}
			return nil, refuse(f, "unknown operand %s", o.Name)
		}
		if o.Kind == asm.OperandTarget {
			switch {
			case o.Dest.Mem != nil:
				if (o.Bits == 48 || o.Bits == 80) && (q.Mnemonic == "call" || q.Mnemonic == "jmp") {
					q.Mnemonic = "l" + q.Mnemonic // with a segment
				}
				o = asm.Operand{Kind: asm.OperandMem, Mem: *o.Dest.Mem, Bits: o.Bits + 64*bit(o.Bits == 0)}
			case o.Dest.Reg != asm.NoReg:
				o = asm.Operand{Kind: asm.OperandReg, Reg: asm.RegUse{Reg: o.Dest.Reg, Bits: o.Reg.Bits + 64*bit(o.Reg.Bits == 0)}}
			}
		}
		if o.Mask != asm.NoReg || o.Zeroing {
			// A comparison masks its result, an opmask, and a store its memory: always the first operand.
			if i != 0 || o.Mask == asm.NoReg || o.Mask == reg.K0 {
				return nil, refuse(f, "a mask that cannot be read")
			}
			q.mask, q.zeroing = o.Mask, o.Zeroing
		}
		q.Operands = append(q.Operands, o)
	}
	if n := len(q.Operands); q.Mnemonic == "mwaitx" && n == 3 && q.Operands[2].Reg.Reg == reg.RBX {
		q.Operands = q.Operands[:2] // special has it
	}
	if q.segment != asm.NoReg && !stringNames.MatchString(q.Mnemonic) &&
		!slices.ContainsFunc(q.Operands, func(o asm.Operand) bool { return o.Kind == asm.OperandMem && o.Mem.Segment == q.segment }) {
		return nil, refuse(f, "a segment prefix without memory that it is for")
	}
	if lock && !lockable(q) {
		return nil, refuse(f, "a lock prefix on an instruction that does not allow it")
	}
	return q, nil
}

func isBound(r asm.Reg) bool { _, ok := r.Bound(); return ok }

func between(r, first asm.Reg, n int) bool { return r >= first && r < first+asm.Reg(n) }

// accepts tells whether an operand of the text can be one of a form. The rank is above 0 where the
// text only fits because it leaves the register open.
func (o operand) accepts(q *request, name string, t asm.Operand) (rank int, ok bool) {
	r := t.Reg
	const open = 20
	switch o.kind {
	case general:
		return 0, t.Kind == asm.OperandReg && r.Bits == o.bits && (between(r.Reg, reg.RAX, 32) || isBound(r.Reg))
	case vector:
		if t.Kind != asm.OperandReg {
			return 0, false
		}
		if isBound(r.Reg) {
			// The register of a value of 64 bits or less may be a vector register.
			return open, r.Low == 0 && (r.Bits == o.bits || o.bits == 128 && r.Bits < 128 && r.Bits >= 16)
		}
		return 0, r.Bits == o.bits && between(r.Reg, reg.ZMM0, 32)
	case mmx:
		return open * bit(isBound(r.Reg)), t.Kind == asm.OperandReg && r.Bits == 64 && (between(r.Reg, reg.ST0, 8) || isBound(r.Reg))
	case opmask:
		return open * bit(isBound(r.Reg)), t.Kind == asm.OperandReg && (between(r.Reg, reg.K0, 8) || isBound(r.Reg) && r.Bits <= 64)
	case tile:
		return 0, t.Kind == asm.OperandReg && between(r.Reg, reg.TMM0, 8)
	case stack87:
		return open * bit(isBound(r.Reg)), t.Kind == asm.OperandReg &&
			(between(r.Reg, reg.ST0, 8) && !strings.HasPrefix(t.Name, "mm") && r.Bits != 64 || isBound(r.Reg) && r.Bits >= 32 && r.Bits <= 128)
	case segment:
		return 0, t.Kind == asm.OperandReg && len(t.Name) == 2 && strings.Contains("es cs ss ds fs gs", t.Name)
	case control:
		return 0, t.Kind == asm.OperandReg && numbered(t.Name, "cr")
	case debug:
		return 0, t.Kind == asm.OperandReg && (numbered(t.Name, "dr") || numbered(t.Name, "db"))
	case bounds:
		return 0, t.Kind == asm.OperandReg && numbered(t.Name, "bnd")
	case fixed:
		if t.Kind != asm.OperandReg {
			// AT&T syntax writes the port as (%dx).
			return 0, t.Kind == asm.OperandMem && o.name == "dx" && t.Mem == asm.Mem{Base: reg.RDX, Scale: t.Mem.Scale}
		}
		if o.name == "fs" || o.name == "gs" || o.use.Reg == asm.NoReg {
			return 0, t.Name == o.name
		}
		return 0, r == o.use
	case memory:
		if t.Kind != asm.OperandMem || between(t.Mem.Index, reg.ZMM0, 32) || t.Broadcast && o.element == 0 {
			return 0, false
		}
		bits := o.bits
		if t.Broadcast {
			bits = o.element
		}
		return 0, q.Dialect == asm.ATT || t.Bits == 0 || t.Bits == bits || anySize(name, o.bits)
	case vectorMemory:
		return 0, t.Kind == asm.OperandMem && !t.Broadcast && (between(t.Mem.Index, reg.ZMM0, 32) || isBound(t.Mem.Index))
	case address:
		return 0, t.Kind == asm.OperandMem && !between(t.Mem.Index, reg.ZMM0, 32)
	case immediate:
		return 0, t.Kind == asm.OperandImm
	case one:
		return 0, t.Kind == asm.OperandImm && t.Symbol == "" && t.Imm == 1
	case target:
		return 0, t.Kind == asm.OperandTarget || t.Kind == asm.OperandImm && t.Symbol != "" && t.Imm == 0 && !openSymbol(t)
	}
	return 0, false
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

func numbered(name, prefix string) bool {
	n, ok := strings.CutPrefix(name, prefix)
	_, err := strconv.ParseUint(n, 10, 8)
	return ok && err == nil
}

// fit tries the operands of the text on a form, with each of the ways to write it.
func fit(q *request, c candidate, f *form) []match {
	if f.tags["nf"] != q.noFlags && !strings.HasPrefix(c.name, "cfcmov") || q.rounding && !f.tags["sae"] && !f.tags["round"] ||
		q.mask != asm.NoReg && !f.tags["k"] && !f.tags["k!"] || q.mask == asm.NoReg && f.tags["k!"] ||
		q.zeroing && !f.tags["z"] {
		return nil
	}
	if q.mask != asm.NoReg && q.zeroing && len(q.Operands) > 0 && q.Operands[0].Kind != asm.OperandReg {
		return nil
	}
	var out []match
	for n, way := range ways(q, c, f) {
		m := match{name: c.name, form: f, text: way, rank: 5 * bit(n > 0 || len(q.Operands) != count(f.operands))}
		ok := true
		for at, i := range way {
			if i < 0 {
				continue
			}
			o := f.operands[at]
			if bits := q.Operands[i].Reg.Bits; o.kind == general && (bits > o.bits || (c.name == "lar" || c.name == "lsl") && at == 1 && bits == 16) && widens(c.name, f, at) {
				o.bits = bits
				m.rank += 3
			}
			rank, fits := o.accepts(q, c.name, q.Operands[i])
			if ok = fits; !ok {
				break
			}
			m.rank += rank
		}
		if !ok || c.accept != nil && !c.accept(q, m) {
			continue
		}
		// The same without a prefix for masks or extended registers reads no more than it needs.
		m.rank += bit(q.mask == asm.NoReg && f.tags["k"]) + bit(f.tags["apx"])
		out = append(out, m)
	}
	return out
}

// secondOfStack are the instructions that stand for st(1) where they have no operand.
var secondOfStack = set("fcom fcomp fucom fucomp fxch fcomi fcomip fucomi fucomip")

// arithmetic instructions of the x87 stack have a form for each of two destinations.
var arithmetic = set("fadd fmul fsub fsubr fdiv fdivr")

// count returns how many operands the manual writes.
func count(operands []operand) int {
	n := 0
	for _, o := range operands {
		n += bit(!o.hidden)
	}
	return n
}

// ways returns which operand of the text each operand of the form is, for each way to write it. The
// first is that of the manual.
func ways(q *request, c candidate, f *form) [][]int {
	var visible, hidden []int
	for i, o := range f.operands {
		if o.hidden {
			hidden = append(hidden, i)
		} else {
			visible = append(visible, i)
		}
	}
	var out [][]int
	try := func(order []int) {
		if len(order) != len(q.Operands) {
			return
		}
		way := make([]int, len(f.operands))
		for i := range way {
			way[i] = -1
		}
		for text, at := range order {
			way[at] = text
		}
		out = append(out, way)
	}
	without := func(order []int, drop func(operand) bool) []int {
		return slices.DeleteFunc(slices.Clone(order), func(i int) bool { return drop(f.operands[i]) })
	}
	if c.predicate {
		if n := len(visible) - 1; n >= 0 && f.operands[visible[n]].kind == immediate {
			try(visible[:n])
		}
		return out
	}
	try(visible)
	if len(q.Operands) < len(visible) {
		try(without(visible, func(o operand) bool { return o.kind == one }))
		switch {
		case f.tags["x87"] && c.name != "fnstsw" && !strings.HasPrefix(c.name, "fcmov"):
			if !arithmetic[c.name] || f.operands[visible[0]].name == "st0" { // fadd st(1) is fadd st, st(1)
				try(without(visible, func(o operand) bool { return o.name == "st0" }))
			}
			if len(q.Operands) == 0 && (secondOfStack[c.name] || arithmetic[strings.TrimSuffix(c.name, "p")]) {
				try(without(visible, func(o operand) bool { return o.name == "st0" || o.kind == stack87 }))
			}
		case c.name == "vmrun", c.name == "vmload", c.name == "skinit", c.name == "invlpga", c.name == "fnstsw",
			c.name == "psmash", c.name == "pvalidate", c.name == "rmpadjust", c.name == "rmpupdate",
			c.name == "shld", c.name == "shrd": // ax, rax and the like, and cl
			try(without(visible, func(o operand) bool { return o.kind == fixed }))
		case c.name == "in", c.name == "out":
			try(without(visible, func(o operand) bool { return o.name != "dx" && o.kind == fixed }))
		case c.name == "imul" && len(visible) == 3 && len(q.Operands) == 2 && q.Operands[0].Kind == asm.OperandReg &&
			f.operands[2].kind == immediate && !f.tags["apx"]:
			out = append(out, []int{0, 0, 1})
		}
	}
	if (c.name == "test" || c.name == "xchg" || arithmetic[strings.TrimSuffix(c.name, "p")] && c.name[len(c.name)-1] == 'p') && len(visible) == 2 {
		try([]int{visible[1], visible[0]})
	}
	if extra := spelledOut(c.name, f, hidden); len(extra) > 0 {
		if c.name == "div" || c.name == "idiv" {
			try(append(extra, visible...))
		} else {
			try(append(slices.Clone(visible), extra...))
		}
	}
	return out
}

// spelledOut returns the hidden operands that may be written all the same.
func spelledOut(name string, f *form, hidden []int) []int {
	pick := func(names ...string) []int {
		var out []int
		for _, n := range names {
			for _, i := range hidden {
				if f.operands[i].name == n {
					out = append(out, i)
				}
			}
		}
		return out
	}
	switch name {
	case "blendvps", "blendvpd", "pblendvb", "sha256rnds2":
		return pick("xmm0")
	case "monitor", "monitorx":
		return pick("rax", "rcx", "rdx", "ecx", "edx")
	case "mwait":
		return pick("rax", "eax", "rcx", "ecx")
	case "mwaitx":
		return pick("rax", "eax", "rcx", "ecx", "rbx", "ebx")
	case "clzero", "vmsave":
		return pick("rax")
	case "tpause", "umwait":
		return pick("edx", "eax")
	case "div", "idiv":
		if f.operands[0].bits > 8 {
			return pick("ax", "eax", "rax")
		}
	}
	return nil
}
