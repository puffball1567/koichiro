package arm64

import (
	"errors"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

// choice is what one operand can be. There is more than one possibility only for a bound operand whose
// text leaves the kind of its register open.
type choice []asm.Operand

const noLane = -1

func one(o asm.Operand) choice { return choice{o} }

// register reads a name from the text, those given with .req included.
func (p *parser) register(name string) (register, bool) {
	name = strings.ToLower(name)
	if r, ok := p.aliases[name]; ok {
		return r, true
	}
	switch name {
	case "x31", "w31":
		return named(name[:1] + "zr")
	}
	return named(name)
}

func (p *parser) binding(n int) (asm.Binding, error) {
	if n >= len(p.source.Bound) {
		return asm.Binding{}, errors.New("there is no operand " + quote(asm.Placeholder(n, "")))
	}
	return p.source.Bound[n], nil
}

// place is the operand whose place operand n is in: itself, or the one it is tied to.
func (p *parser) place(n int) (int, error) {
	for range p.source.Bound {
		b, err := p.binding(n)
		if err != nil {
			return n, err
		}
		if b.Same == 0 {
			return n, nil
		}
		to, err := p.binding(b.Same - 1)
		if err != nil {
			return n, err
		}
		if b.Same < 0 || to.Class != b.Class {
			break
		}
		n = b.Same - 1
	}
	return n, errors.New("the operand is tied to one that it cannot share a place with")
}

// registerAt reads a register and its arrangement. The result has an entry for every kind of register
// it can be, and is empty where no register comes next.
func (p *parser) registerAt(s *scanner) (found []register, arrangement string, err error) {
	s.space()
	ahead := *s
	if n, modifier, rest, ok := asm.CutPlaceholder(s.rest); ok {
		b, err := p.binding(n)
		if err != nil || b.Class != asm.InRegister && (b.Class != asm.Immediate || modifier != "w" && modifier != "x") {
			return nil, "", err
		}
		if b.Class == asm.Immediate {
			if !b.Known {
				return nil, "", errors.New("an operand whose value is not known")
			}
			if b.Value != 0 {
				return nil, "", nil
			}
			ahead.rest = rest
			found = append(found, fixedNames[modifier+"zr"])
		} else {
			if modifier == "a" {
				return nil, "", nil
			}
			ahead.rest = rest
			if found, err = p.boundRegister(n, b, modifier); err != nil {
				return nil, "", err
			}
			if found == nil {
				return nil, "", errors.New("the modifier of " + quote(asm.Placeholder(n, modifier)) + " is not known for this register")
			}
		}
		if ahead.rest != "" && ahead.rest[0] == '.' {
			ahead.rest = ahead.rest[1:]
			// An arrangement begins with a digit, where a name cannot.
			end := 0
			for end < len(ahead.rest) && (letter(ahead.rest[end]) || digit(ahead.rest[end])) {
				end++
			}
			if arrangement, ahead.rest = strings.ToLower(ahead.rest[:end]), ahead.rest[end:]; arrangement == "" {
				return nil, "", ahead.unread()
			}
		} else if ahead.rest != "" && (letter(ahead.rest[0]) || digit(ahead.rest[0])) {
			return nil, "", ahead.unread()
		}
	} else {
		name, dotted, isDotted := strings.Cut(ahead.word(), ".")
		r, ok := p.register(name)
		if !ok {
			return nil, "", nil
		}
		if arrangement = strings.ToLower(dotted); isDotted && dotted == "" {
			return nil, "", errors.New("a register with an empty arrangement")
		}
		found = append(found, r)
	}
	*s = ahead
	return found, arrangement, nil
}

// boundRegister lists what the register of a bound operand can be, or nil for a modifier that does not
// fit it.
func (p *parser) boundRegister(n int, b asm.Binding, modifier string) ([]register, error) {
	at, err := p.place(n)
	if err != nil {
		return nil, err
	}
	whole := asm.BoundReg(at)
	if at != n {
		if file := p.source.Bound[at].File; b.File == asm.AnyFile {
			b.File = file
		} else if file != asm.AnyFile && file != b.File {
			return nil, errors.New("the operand is tied to one in another kind of register")
		}
		if fixed := p.source.Bound[at].Reg; b.Reg == asm.NoReg {
			b.Reg = fixed
		} else if b.Reg != fixed {
			return nil, errors.New("the operand is tied to one in another register")
		}
	}
	general, vector, predicate := true, true, true
	switch b.File {
	case asm.AnyFile:
	case asm.General:
		vector, predicate = false, false
	case asm.Vector:
		general, predicate = false, false
	case asm.Mask:
		general, vector = false, false
	default:
		return nil, errors.New("a kind of register that arm64 does not have")
	}
	if b.Reg != asm.NoReg {
		whole = b.Reg
		general = general && whole >= reg.X0 && whole <= reg.SP
		vector = vector && whole >= reg.Z0 && whole < reg.P0
		predicate = predicate && whole >= reg.P0 && whole < reg.FFR
	}
	as := func(family string) []register {
		if whole == reg.SP {
			family = map[string]string{"x": "sp", "w": "wsp"}[family]
		}
		r := register{family, whole, family}
		if b.Reg != asm.NoReg && whole != reg.SP {
			first := reg.X0
			if vector {
				first = reg.Z0
			} else if predicate {
				first = reg.P0
			}
			r.name = reader{}.RegName(reg.X0 + whole - first)
			r.name = family + r.name[1:]
		}
		return []register{r}
	}
	switch modifier {
	case "x", "w":
		if general {
			return as(modifier), nil
		}
	case "b", "h", "s", "d", "q", "z":
		if vector {
			return as(modifier), nil
		}
	case "H": // the second register of a pair
		if general && b.Reg != asm.NoReg && whole < reg.X30 {
			whole++
			return as("x"), nil
		}
	case "":
		var found []register
		if general {
			found = append(found, as("x")...)
		}
		if vector {
			found = append(found, as("v")...)
			if b.File == asm.AnyFile || b.Bits == 0 || b.Bits > 128 { // otherwise no vector of SVE
				found = append(found, as("z")...)
			}
		}
		if predicate {
			found = append(found, as("p")...)
		}
		return found, nil
	}
	return nil, nil
}

// plain keeps, of the registers a bound operand without arrangement can be, those that fit its size: a
// value of 64 bits or less is in a general register, since a compiler writes the others as v0, which
// no instruction takes without an arrangement.
func (p *parser) plain(found []register, short bool) []register {
	if len(found) == 1 || !slices.ContainsFunc(found, func(r register) bool { return r.family == "x" }) {
		return found
	}
	var keep []register
	for _, r := range found {
		small := false
		if n, ok := r.reg.Bound(); ok {
			small = p.source.Bound[n].Bits > 0 && p.source.Bound[n].Bits <= 64
		}
		if r.family == "x" || r.family == "v" && short || !small && !short && r.family != "v" {
			keep = append(keep, r)
		}
	}
	return keep
}

// general takes the one general register among the possibilities.
func general(found []register, families ...string) (register, bool) {
	for _, r := range found {
		if slices.Contains(families, r.family) {
			return r, true
		}
	}
	return register{}, false
}

func operandOf(r register, arrangement string, lane int) (asm.Operand, error) {
	o := asm.Operand{Kind: asm.OperandReg, Reg: r.use(arrangement), Name: r.name, Arrangement: arrangement, Lane: lane}
	if lane == noLane {
		return o, nil
	}
	if arrangement == "" {
		return o, nil
	}
	size := arrangementBits(arrangement)
	limit := 128
	if r.family != "v" {
		limit = 512
	}
	if lane < 0 || lane >= limit/size {
		return o, errors.New("a lane that the vector does not have")
	}
	if r.family == "v" {
		o.Reg.Low, o.Reg.Bits = lane*size, size
	}
	return o, nil
}

// operands reads all operands of an instruction. suffix is the arrangement that the mnemonic carries.
func (p *parser) operands(mnemonic, suffix string, s *scanner) ([]choice, error) {
	var list []choice
	if s.peek() == 0 {
		return nil, nil
	}
	for {
		if done, err := p.extension(list, s); err != nil {
			return nil, err
		} else if !done {
			c, err := p.operand(mnemonic, len(list), suffix != "", s)
			if err != nil {
				return nil, err
			}
			list = append(list, c)
		}
		if s.peek() == 0 {
			return list, nil
		}
		if !s.take(",") {
			return nil, s.unread()
		}
	}
}

var shifts = set("lsl lsr asr ror msl mul")
var extends = set("uxtb uxth uxtw uxtx sxtb sxth sxtw sxtx")

// extension reads the shift or extension of the operand before it, if that is what comes next.
func (p *parser) extension(list []choice, s *scanner) (bool, error) {
	word := s.next()
	if len(list) == 0 || !shifts[word] && !extends[word] || p.isConstant(s) {
		return false, nil
	}
	s.word()
	last := list[len(list)-1]
	fits := false
	switch last[0].Kind {
	case asm.OperandReg:
		fits = word != "msl" && word != "mul"
	case asm.OperandImm:
		fits = word == "lsl" || word == "msl" || word == "mul"
	case asm.OperandOther:
		fits = word == "mul" && patterns[last[0].Name]
	}
	if last[0].Extend != "" || !fits {
		return false, errors.New("a shift of something that has none")
	}
	amount, err := p.amount(word, s)
	if err != nil {
		return false, err
	}
	if word == "mul" && amount == 1 {
		return true, nil
	}
	for i := range last {
		last[i].Extend, last[i].Amount = word, amount
	}
	return true, nil
}

func (p *parser) isConstant(s *scanner) bool {
	ahead := *s
	_, ok := p.constants[ahead.word()]
	return ok
}

// amount reads how far word shifts. An extension without a number does not shift.
func (p *parser) amount(word string, s *scanner) (int64, error) {
	if c := s.peek(); extends[word] && (c == 0 || c == ',' || c == ']') {
		return 0, nil
	}
	s.take("#")
	n, err := p.constant(s)
	if err == nil && (n < 0 || n > 63) {
		err = errors.New("a shift by an amount that is not possible")
	}
	return n, err
}

func (p *parser) operand(mnemonic string, i int, short bool, s *scanner) (choice, error) {
	if i == targetAt(mnemonic) {
		return p.target(s)
	}
	word := s.next()
	if expected, ok := wordAt(mnemonic, i, word); expected && word != "" {
		if !ok {
			return nil, errors.New("the name " + quote(word) + " is not known here")
		}
		s.word()
		return one(asm.Operand{Kind: asm.OperandOther, Name: word, Lane: noLane}), nil
	}
	switch s.peek() {
	case 0, ',':
		return nil, errors.New("an operand is missing")
	case '[':
		return p.memory(mnemonic, s)
	case '{':
		return p.list(mnemonic, short, s)
	case '=':
		return nil, errors.New("a literal that is not loaded into one register")
	}
	if n, modifier, rest, ok := asm.CutPlaceholder(s.rest); ok {
		b, err := p.binding(n)
		if err != nil {
			return nil, err
		}
		o := asm.Operand{Kind: asm.OperandMem, Lane: noLane}
		switch {
		case b.Class == asm.InMemory && (modifier == "" || modifier == "a"):
			at, err := p.place(n)
			if err != nil {
				return nil, err
			}
			o.Mem.Bound = at + 1
		case b.Class == asm.InRegister && modifier == "a":
			found, err := p.boundRegister(n, b, "")
			if err != nil {
				return nil, err
			}
			r, ok := general(found, "x", "sp")
			if !ok {
				return nil, errors.New("an address in a register that cannot hold one")
			}
			o.Mem.Base = r.reg
		case b.Class == asm.InRegister || b.Class == asm.Immediate:
			o.Kind = 0
		default:
			return nil, errors.New("the operand " + quote(asm.Placeholder(n, modifier)) + " cannot stand here")
		}
		if o.Kind != 0 {
			if s.rest = rest; s.peek() != 0 {
				return nil, errors.New("something follows an operand in memory")
			}
			return one(o), nil
		}
	}
	if c, err := p.registerOperand(mnemonic, short, s); c != nil || err != nil {
		return c, err
	}
	if word != "" && !p.isConstant(s) {
		if c, ok := conditions[word]; ok || patterns[word] {
			s.word()
			if !ok {
				c = word
			}
			return one(asm.Operand{Kind: asm.OperandOther, Name: c, Lane: noLane}), nil
		}
	}
	o, err := p.immediate(s)
	if err != nil {
		return nil, err
	}
	place := i == addressAt(mnemonic) || i == literalAt(mnemonic)
	switch {
	case place && o.Symbol == "":
		return nil, errors.New("an address relative to the instruction")
	case place && i == literalAt(mnemonic):
		if o.Name != "" {
			return nil, errors.New("a relocation that cannot stand here")
		}
		o = asm.Operand{Kind: asm.OperandMem, Lane: noLane, Mem: asm.Mem{Symbol: o.Symbol, Disp: o.Imm}}
	case !place && o.Symbol != "" && o.Name == "":
		return nil, errors.New("the name " + quote(o.Symbol) + " is not known here")
	}
	return one(o), nil
}

// immediate reads a number, or an address with the relocation that says which part of it is meant.
func (p *parser) immediate(s *scanner) (asm.Operand, error) {
	o := asm.Operand{Kind: asm.OperandImm, Lane: noLane}
	s.take("#")
	if text, bits, ok := float(s); ok {
		o.Name, o.Imm = text, bits
		return o, nil
	}
	if s.take(":") {
		name := strings.ToLower(s.word())
		if name == "" || !s.take(":") {
			return o, s.unread()
		}
		v, err := p.expression(s)
		if err == nil && v.symbol == "" {
			err = errors.New("a relocation without a symbol")
		}
		o.Name, o.Symbol, o.Imm = name, v.symbol, v.number
		return o, err
	}
	v, err := p.expression(s)
	if err != nil {
		return o, err
	}
	if v.truth {
		return o, errors.New("the result of a comparison is used as a number")
	}
	o.Symbol, o.Imm = v.symbol, v.number
	if v.symbol != "" && s.take("@") {
		if o.Name = strings.ToLower(s.word()); !relocations[o.Name] {
			return o, errors.New("the relocation " + quote("@"+o.Name) + " is not known")
		}
		if c := s.peek(); c == '+' || c == '-' {
			n, err := p.constant(s)
			if err != nil {
				return o, err
			}
			o.Imm += n
		}
	}
	return o, nil
}

// target reads where a jump goes.
func (p *parser) target(s *scanner) (choice, error) {
	o := asm.Operand{Kind: asm.OperandTarget, Lane: noLane}
	s.space()
	if n, modifier, rest, ok := asm.CutPlaceholder(s.rest); ok {
		b, err := p.binding(n)
		if err != nil {
			return nil, err
		}
		if b.Class != asm.JumpLabel || modifier != "" && modifier != "l" {
			return nil, errors.New("a jump to an operand that is no label")
		}
		s.rest = rest
		o.Dest.Bound = n + 1
		return one(o), nil
	}
	if ahead := *s; ahead.word() == "." && ahead.peek() == 0 {
		*s = ahead
		o.Dest.Symbol = p.here()
		return one(o), nil
	}
	v, err := p.expression(s)
	if err != nil {
		return nil, err
	}
	if v.symbol == "" || v.number != 0 {
		return nil, errors.New("a jump to a place that has no label")
	}
	p.jumps = append(p.jumps, reference{p.now, v.symbol})
	o.Dest.Symbol = v.symbol
	return one(o), nil
}

// registerOperand reads a register with its lane, its slice or its qualifier.
func (p *parser) registerOperand(mnemonic string, short bool, s *scanner) (choice, error) {
	found, arrangement, err := p.registerAt(s)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	family := found[0].family
	switch {
	case s.take("!"):
		r, ok := general(found, "x", "xzr")
		if !ok || arrangement != "" || !writesBack(mnemonic) {
			return nil, errors.New("a register that cannot be written back")
		}
		o, err := operandOf(r, "", noLane)
		o.Update = asm.PreIndex
		return one(o), err
	case s.take("/"):
		mode := strings.ToLower(s.word())
		r, ok := general(found, "p", "pn")
		if !ok || arrangement != "" || mode != "z" && mode != "m" {
			return nil, errors.New("a qualifier that is not known")
		}
		o, err := operandOf(r, "", noLane)
		o.Mask, o.Zeroing = r.reg, mode == "z"
		return one(o), err
	case s.peek() == '[' && (family == "za" || len(found) == 1 && family == "p"):
		if !found[0].arranged(arrangement, false) {
			return nil, errors.New("the arrangement " + quote(arrangement) + " does not fit the register")
		}
		o, err := operandOf(found[0], arrangement, noLane)
		if err == nil {
			err = p.slice(&o, s)
		}
		return one(o), err
	}
	lane := noLane
	if s.peek() == '[' {
		if lane, err = p.lane(s); err != nil {
			return nil, err
		}
	} else if arrangement == "" {
		found = p.plain(found, short)
	}
	var c choice
	for _, r := range found {
		if !r.arranged(arrangement, lane != noLane) {
			continue
		}
		if arrangement == "" && (lane != noLane && r.family != "z" && r.family != "pn" && r.family != "zt0" && (r.family != "v" || !short)) {
			continue
		}
		if arrangement == "" && r.family == "v" && !short {
			continue
		}
		o, err := operandOf(r, arrangement, lane)
		if err != nil {
			return nil, err
		}
		c = append(c, o)
	}
	if c == nil {
		return nil, errors.New("the arrangement or lane does not fit the register")
	}
	// A list of one register may be written without braces in SVE.
	if load := strings.HasPrefix(mnemonic, "ld") || strings.HasPrefix(mnemonic, "st"); load && family == "z" && arrangement != "" && lane == noLane {
		c[0].Kind, c[0].List, c[0].Reg = asm.OperandList, []asm.RegUse{c[0].Reg}, asm.RegUse{}
	}
	return c, nil
}

// writesBack: the instructions that copy and set memory step their registers without a constant.
func writesBack(mnemonic string) bool {
	return strings.HasPrefix(mnemonic, "cpy") || strings.HasPrefix(mnemonic, "set")
}

func (p *parser) lane(s *scanner) (int, error) {
	s.take("[")
	s.take("#")
	n, err := p.constant(s)
	if err != nil {
		return 0, err
	}
	if !s.take("]") {
		return 0, s.unread()
	}
	if n < 0 || n > 63 {
		return 0, errors.New("a lane that no vector has")
	}
	return int(n), nil
}

// slice reads the index of a part of za or of a predicate: a register, a first number and perhaps a
// last one, and the number of vectors.
func (p *parser) slice(o *asm.Operand, s *scanner) error {
	s.take("[")
	found, arrangement, err := p.registerAt(s)
	if err != nil {
		return err
	}
	index, ok := general(found, "w")
	if !ok || arrangement != "" {
		return errors.New("a slice without a register of 32 bits as index")
	}
	o.Mem.Index = index.reg
	if s.take(",") {
		s.take("#")
		if o.Mem.Disp, err = p.constant(s); err != nil {
			return err
		}
		if s.take(":") {
			last, err := p.constant(s)
			if err != nil {
				return err
			}
			if last <= o.Mem.Disp || last > o.Mem.Disp+3 || o.Mem.Disp < 0 {
				return errors.New("a range of slices that is not possible")
			}
			o.Amount = last - o.Mem.Disp + 1
		}
		if s.take(",") {
			if o.Extend = strings.ToLower(s.word()); o.Extend != "vgx2" && o.Extend != "vgx4" {
				return errors.New("a slice that cannot be read")
			}
		}
	}
	if !s.take("]") {
		return s.unread()
	}
	return nil
}

type element struct {
	found       []register
	arrangement string
}

func (p *parser) list(mnemonic string, short bool, s *scanner) (choice, error) {
	s.take("{")
	if mnemonic == "zero" && s.take("}") {
		return one(asm.Operand{Kind: asm.OperandList, Name: "za", Lane: noLane}), nil
	}
	var all []element
	base := asm.Operand{Kind: asm.OperandList, Lane: noLane}
	for {
		found, arrangement, err := p.registerAt(s)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, s.unread()
		}
		if found[0].family == "za" && s.peek() == '[' {
			if err := p.slice(&base, s); err != nil {
				return nil, err
			}
		}
		if s.take("-") {
			last, second, err := p.registerAt(s)
			if err != nil {
				return nil, err
			}
			if len(all) > 0 || len(found) != 1 && found[0].reg >= asm.FirstBound || len(last) == 0 || second != arrangement {
				return nil, errors.New("a range of registers that cannot be read")
			}
			if all, err = between(found, last, arrangement); err != nil {
				return nil, err
			}
			break
		}
		all = append(all, element{found, arrangement})
		if !s.take(",") {
			break
		}
	}
	if !s.take("}") {
		return nil, s.unread()
	}
	if len(all) > 8 || base.Mem.Index != asm.NoReg && len(all) > 1 {
		return nil, errors.New("a list of registers that is too long")
	}
	lane := noLane
	if s.peek() == '[' {
		var err error
		if lane, err = p.lane(s); err != nil {
			return nil, err
		}
	}
	var c choice
next:
	for _, first := range all[0].found {
		o := base
		o.Name, o.Arrangement, o.Lane = first.name, all[0].arrangement, lane
		for _, e := range all {
			r, ok := general(e.found, first.family)
			if !ok || e.arrangement != o.Arrangement || !r.arranged(e.arrangement, lane != noLane) {
				continue next
			}
			switch r.family {
			case "v", "z", "p", "pn":
				if e.arrangement == "" && (r.family != "v" || !short) {
					continue next
				}
			case "za", "zt0":
				if lane != noLane {
					continue next
				}
			default:
				continue next
			}
			part, err := operandOf(r, e.arrangement, lane)
			if err != nil {
				return nil, err
			}
			o.List = append(o.List, part.Reg)
		}
		c = append(c, o)
	}
	if c == nil {
		return nil, errors.New("a list of registers that do not belong together")
	}
	return c, nil
}

// between lists the registers from one to another. The one after the last is the first.
func between(from, to []register, arrangement string) ([]element, error) {
	var all []element
	for _, r := range from {
		last, ok := general(to, r.family)
		if !ok {
			continue
		}
		first, count := reg.Z0, asm.Reg(32)
		switch r.family {
		case "v", "z":
		case "p", "pn":
			first, count = reg.P0, 16
		default:
			continue
		}
		if r.reg >= asm.FirstBound || last.reg >= asm.FirstBound {
			break
		}
		n := (last.reg - r.reg + count) % count
		if n == 0 || n > 3 {
			break
		}
		for i := range n + 1 {
			each := r
			each.reg = first + (r.reg-first+i)%count
			if i > 0 {
				each.name = r.family
			}
			if int(i) == len(all) {
				all = append(all, element{arrangement: arrangement})
			}
			all[i].found = append(all[i].found, each)
		}
	}
	if all == nil {
		return nil, errors.New("a range of registers that cannot be read")
	}
	return all, nil
}

// memory reads an address in brackets and what follows it to change its base.
func (p *parser) memory(mnemonic string, s *scanner) (choice, error) {
	o := asm.Operand{Kind: asm.OperandMem, Lane: noLane}
	s.take("[")
	found, arrangement, err := p.registerAt(s)
	if err != nil {
		return nil, err
	}
	base, ok := addressRegister(found, arrangement)
	if !ok || base.family == "xzr" {
		return nil, errors.New("an address whose base cannot be read")
	}
	o.Mem.Base = base.reg
	if arrangement != "" {
		o.Mem.Unknown, o.Arrangement = true, arrangement
	}
	stepped := s.take(",")
	if stepped {
		if err := p.offset(&o, s); err != nil {
			return nil, err
		}
	}
	if !s.take("]") {
		return nil, s.unread()
	}
	constant := o.Mem.Index == asm.NoReg && !o.Mem.Unknown && o.Extend == ""
	if s.take("!") {
		if !constant || o.Mem.Symbol != "" || stepped == writesBack(mnemonic) {
			return nil, errors.New("an address that cannot be written back")
		}
		o.Update = asm.PreIndex
		return one(o), nil
	}
	ahead := *s
	if !ahead.take(",") {
		return one(o), nil
	}
	if !constant || o.Mem.Disp != 0 || o.Mem.Symbol != "" {
		return nil, errors.New("something follows an address that is already complete")
	}
	*s = ahead
	o.Update = asm.PostIndex
	found, arrangement, err = p.registerAt(s)
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		step, ok := general(found, "x")
		if !ok || arrangement != "" {
			return nil, errors.New("a step that cannot be read")
		}
		o.Reg, o.Name = step.use(""), step.name
		return one(o), nil
	}
	s.take("#")
	o.Imm, err = p.constant(s)
	return one(o), err
}

// addressRegister takes the register that can be a part of an address.
func addressRegister(found []register, arrangement string) (register, bool) {
	if arrangement == "" {
		return general(found, "x", "sp", "xzr")
	}
	if arrangement != "s" && arrangement != "d" {
		return register{}, false
	}
	return general(found, "z")
}

// offset reads what an address adds to its base.
func (p *parser) offset(o *asm.Operand, s *scanner) error {
	found, arrangement, err := p.registerAt(s)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return p.displacement(o, s)
	}
	index, ok := addressRegister(found, arrangement)
	narrow := false
	if !ok && arrangement == "" {
		index, narrow = general(found, "w", "wzr")
	}
	if !ok && !narrow || index.family == "sp" {
		return errors.New("an index that cannot be read")
	}
	o.Mem.Index, o.Mem.Scale = index.reg, 1
	if arrangement != "" {
		o.Mem.Unknown = true
		if o.Arrangement == "" {
			o.Arrangement = arrangement
		}
	}
	if s.take(",") {
		word := strings.ToLower(s.word())
		switch {
		case word == "lsl", word == "sxtx" && arrangement == "" && !narrow:
		case (word == "uxtw" || word == "sxtw") && (narrow || arrangement != ""):
			o.Mem.Unknown = true // the index is only a part of the register
		default:
			return errors.New("the extension " + quote(word) + " does not fit the index")
		}
		if o.Amount, err = p.amount(word, s); err != nil {
			return err
		}
		if o.Extend = word; o.Amount > 4 {
			return errors.New("a shift by an amount that is not possible")
		}
		o.Mem.Scale = 1 << o.Amount
	}
	if narrow && o.Extend != "uxtw" && o.Extend != "sxtw" {
		return errors.New("an index of 32 bits without its extension")
	}
	if index.reg == reg.XZR {
		o.Mem.Index, o.Mem.Scale, o.Extend, o.Amount = asm.NoReg, 0, "", 0
	}
	return nil
}

func (p *parser) displacement(o *asm.Operand, s *scanner) error {
	d, err := p.immediate(s)
	if err != nil {
		return err
	}
	switch {
	case d.Symbol != "" && d.Name == "":
		return errors.New("the name " + quote(d.Symbol) + " is not known here")
	case d.Symbol != "": // only a part of the address of the symbol
		o.Mem.Unknown, o.Mem.Symbol, o.Name = true, d.Symbol, d.Name
	case d.Name != "":
		return errors.New("an address with a fraction")
	}
	o.Mem.Disp = d.Imm
	if s.take(",") {
		if strings.ToLower(s.word()) != "mul" || strings.ToLower(s.word()) != "vl" || d.Symbol != "" {
			return errors.New("an address that cannot be read")
		}
		if o.Mem.Disp = 0; d.Imm != 0 {
			o.Mem.Unknown, o.Extend, o.Amount = true, "mul vl", d.Imm
		}
	}
	return nil
}
