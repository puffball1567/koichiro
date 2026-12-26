package x86

import (
	"errors"
	"math"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// roundings are the words in braces that stand in the place of an operand.
var roundings = map[string]bool{"sae": true, "rn-sae": true, "rd-sae": true, "ru-sae": true, "rz-sae": true}

// operand reads one operand. target: it is where a jump or a call goes.
func (r *reader1) operand(s string, target bool) (asm.Operand, error) {
	if s == "" {
		return asm.Operand{}, errors.New("empty operand")
	}
	if strings.HasPrefix(s, "{") && strings.IndexByte(s, '}') == len(s)-1 {
		if name := strings.ToLower(strings.TrimSpace(s[1 : len(s)-1])); roundings[name] && !target {
			return asm.Operand{Kind: asm.OperandOther, Name: name, Lane: -1}, nil
		}
		return asm.Operand{}, errors.New("word in braces that is not known")
	}
	var marks []string
	for strings.HasSuffix(s, "}") {
		open := strings.LastIndexByte(s, '{')
		if open < 0 {
			return asm.Operand{}, errors.New("braces that do not match")
		}
		marks = append(marks, strings.TrimSpace(s[open+1:len(s)-1]))
		s = strings.TrimSpace(s[:open])
	}
	read := r.attOperand
	if r.dialect != asm.ATT {
		read = r.intelOperand
	}
	op, err := read(s, target)
	op.Lane = -1
	if err != nil || len(marks) == 0 {
		return op, err
	}
	if target {
		return op, errors.New("mask of a jump")
	}
	for i := len(marks) - 1; i >= 0; i-- {
		if err := r.mark(&op, marks[i]); err != nil {
			return op, err
		}
	}
	if op.Zeroing && op.Mask == asm.NoReg {
		return op, errors.New("{z} without a mask")
	}
	return op, nil
}

// mark reads what stands in braces after an operand.
func (r *reader1) mark(op *asm.Operand, m string) error {
	switch lower := strings.ToLower(m); lower {
	case "z":
		if op.Zeroing {
			break
		}
		op.Zeroing = true
		return nil
	case "1to2", "1to4", "1to8", "1to16", "1to32":
		if op.Kind != asm.OperandMem || op.Broadcast {
			break
		}
		op.Broadcast = true
		return nil
	default:
		use, _, err := r.register(m)
		if err != nil {
			return err
		}
		n, bound := use.Reg.Bound()
		if bound {
			if f := r.src.Bound[n].File; f != asm.Mask && f != asm.AnyFile {
				break
			}
		}
		if op.Mask != asm.NoReg || use.Reg == reg.K0 || !bound && (use.Reg < reg.K0 || use.Reg >= reg.TMM0) ||
			op.Kind != asm.OperandReg && op.Kind != asm.OperandMem {
			break
		}
		op.Mask = use.Reg
		return nil
	}
	return errors.New("{" + show(m) + "} that cannot be read")
}

// register reads s as the name of one register, with % where the syntax wants it.
func (r *reader1) register(s string) (asm.RegUse, string, error) {
	s = strings.TrimSpace(s)
	if p, rest, ok := cutPlace(s); ok && p.kind == 'r' && rest == "" {
		return asm.RegUse{Reg: asm.BoundReg(p.n), Low: p.low, Bits: p.bits}, "%" + itoa(p.n), nil
	}
	plain, percent := strings.CutPrefix(s, "%")
	if name, rest, ok := r.word(plain); ok && rest == "" && (percent || r.dialect != asm.ATT && !r.percent) {
		name = strings.ToLower(name)
		return names[name], name, nil
	}
	return asm.RegUse{}, "", errors.New("register that is not known: " + show(s))
}

// segment cuts the segment register before a colon off s. Only fs and gs move an address.
func (r *reader1) segment(s string) (seg asm.Reg, rest string, found bool, err error) {
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return 0, s, false, nil
	}
	if strings.Contains(s[:colon], "\u27e8") {
		if _, after, ok := cutPlace(s); !ok || !strings.HasPrefix(strings.TrimLeft(after, " "), ":") {
			return 0, s, false, nil
		}
		return 0, s, true, errors.New("segment that is not known")
	}
	_, name, err := r.register(s[:colon])
	if err != nil {
		return 0, s, false, nil
	}
	seg, err = segmentOf(name)
	return seg, strings.TrimSpace(s[colon+1:]), true, err
}

func segmentOf(name string) (asm.Reg, error) {
	switch name {
	case "fs":
		return reg.FS, nil
	case "gs":
		return reg.GS, nil
	case "cs", "ds", "es", "ss":
		return asm.NoReg, nil
	}
	return 0, errors.New(name + " is no segment register")
}

func (r *reader1) attOperand(s string, target bool) (asm.Operand, error) {
	var op asm.Operand
	if target {
		rest, indirect := strings.CutPrefix(s, "*")
		if !indirect {
			return r.direct(s)
		}
		op, err := r.attOperand(strings.TrimSpace(rest), false)
		if err != nil {
			return op, err
		}
		return r.indirectly(op)
	}
	if rest, ok := strings.CutPrefix(s, "$"); ok {
		v, err := r.eval(rest)
		if err != nil {
			return op, err
		}
		return immediate(v)
	}
	seg, s, found, err := r.segment(s)
	if err != nil {
		return op, err
	}
	if !found {
		if use, name, err := r.register(s); err == nil {
			return asm.Operand{Kind: asm.OperandReg, Reg: use, Name: name}, nil
		}
		if strings.HasPrefix(s, "%") {
			return op, errors.New("register that is not known: " + show(s))
		}
	}
	if strings.EqualFold(strings.ReplaceAll(s, " ", ""), "(%dx)") && !found { // the port of in and out
		return asm.Operand{Kind: asm.OperandReg, Reg: names["dx"], Name: "dx"}, nil
	}
	op.Kind = asm.OperandMem
	disp, inner := s, ""
	if strings.HasSuffix(s, ")") {
		depth := 0
		for i := len(s) - 1; i >= 0; i-- {
			if s[i] == ')' {
				depth++
			} else if s[i] == '(' {
				if depth--; depth == 0 {
					in := strings.TrimSpace(s[i+1 : len(s)-1])
					p, _, isPlace := cutPlace(in)
					if strings.HasPrefix(in, "%") || strings.HasPrefix(in, ",") || isPlace && p.kind == 'r' {
						disp, inner = strings.TrimSpace(s[:i]), in
					}
					break
				}
			}
		}
	}
	var v value
	if disp != "" {
		if v, err = r.eval(disp); err != nil {
			return op, err
		}
		if v.truth || v.first && v.bound > 0 {
			return op, errors.New("address that cannot be read")
		}
	}
	if inner == "" {
		op.Mem, err = r.address(v, nil, nil)
		op.Mem.Segment = seg
		return op, err
	}
	if v.bound > 0 {
		return op, errors.New("registers after an operand in memory")
	}
	parts := strings.Split(inner, ",")
	if len(parts) > 3 {
		return op, errors.New("address that cannot be read")
	}
	var base, index *term
	for i := 0; i < len(parts) && i < 2; i++ {
		text := strings.TrimSpace(parts[i])
		if text == "" {
			continue
		}
		if i == 1 && (text == "%riz" || text == "%eiz") {
			continue // no index, written out
		}
		use, name, err := r.register(text)
		if err != nil {
			return op, err
		}
		t := &term{use, name, 1}
		if i == 0 {
			base = t
		} else {
			index = t
		}
	}
	if len(parts) == 3 {
		scale := int64(1)
		if text := strings.TrimSpace(parts[2]); text != "" {
			n, err := r.eval(text)
			if err != nil {
				return op, err
			}
			if !n.constant() || n.truth {
				return op, errors.New("scale that is not known")
			}
			scale = n.c
		}
		if index != nil {
			index.scale = scale
		} else if scale != 1 && scale != 2 && scale != 4 && scale != 8 {
			return op, errors.New("scale that does not exist")
		}
	}
	op.Mem, err = r.address(v, base, index)
	op.Mem.Segment = seg
	return op, err
}

// address puts the parts of an address together.
func (r *reader1) address(v value, base, index *term) (asm.Mem, error) {
	m := asm.Mem{Disp: v.c, Symbol: v.sym, Bound: v.bound}
	bits := 0
	for i, t := range []*term{base, index} {
		if t == nil {
			continue
		}
		switch {
		case t.use.Low != 0:
			return m, errors.New("address from part of a register")
		case i == 0 && t.use.Reg == reg.RIP && index == nil:
			if t.use.Bits == 32 {
				m.Unknown = true
			}
			if v.sym == "" || m.Unknown {
				m.Base = reg.RIP
			}
			continue
		case i == 1 && r.isVector(t.use):
			m.Unknown = true // one address for each element
		case !r.isGeneral(t.use) || t.use.Bits < 32:
			return m, errors.New("address from " + t.name)
		case i == 1 && t.use.Reg == reg.RSP:
			return m, errors.New("the stack pointer as an index")
		default:
			if bits != 0 && bits != t.use.Bits {
				return m, errors.New("address from registers of different sizes")
			}
			bits = t.use.Bits
		}
		if i == 0 {
			m.Base = t.use.Reg
			continue
		}
		switch t.scale {
		case 1, 2, 4, 8:
		default:
			return m, errors.New("scale that does not exist")
		}
		m.Index, m.Scale = t.use.Reg, int(t.scale)
	}
	if bits == 32 {
		m.Unknown = true // the upper half of the sum is lost
	}
	if (m.Base != 0 || m.Index != 0) && (v.c > math.MaxInt32 || v.c < math.MinInt32) {
		return m, errors.New("displacement of more than 32 bits")
	}
	return m, nil
}

func immediate(v value) (asm.Operand, error) {
	if v.truth || v.mem || v.bound > 0 || len(v.regs) > 0 {
		return asm.Operand{}, errors.New("immediate that cannot be read")
	}
	return asm.Operand{Kind: asm.OperandImm, Imm: v.c, Symbol: v.sym}, nil
}

// indirectly makes the target of a jump of the operand that holds it.
func (r *reader1) indirectly(op asm.Operand) (asm.Operand, error) {
	t := asm.Operand{Kind: asm.OperandTarget, Name: op.Name, Bits: op.Bits}
	switch op.Kind {
	case asm.OperandReg:
		if op.Reg.Bits != 64 || !r.isGeneral(op.Reg) {
			return op, errors.New("jump to an address that is not of 64 bits")
		}
		t.Dest.Reg = op.Reg.Reg
	case asm.OperandMem:
		m := op.Mem
		t.Dest.Mem = &m
	default:
		return op, errors.New("indirect jump to an immediate")
	}
	return t, nil
}

// direct reads the name of a place in the code.
func (r *reader1) direct(s string) (asm.Operand, error) {
	op := asm.Operand{Kind: asm.OperandTarget}
	if s == "." {
		op.Dest.Symbol = r.here()
		return op, nil
	}
	if p, rest, ok := cutPlace(s); ok && rest == "" && p.kind == 'l' {
		op.Dest.Bound = 1 + p.n
		return op, nil
	}
	v, err := r.eval(s)
	if err != nil {
		return op, err
	}
	return r.named(v)
}

func (r *reader1) named(v value) (asm.Operand, error) {
	op := asm.Operand{Kind: asm.OperandTarget}
	if v.sym == "" || v.c != 0 || v.mem || len(v.regs) > 0 || v.bound > 0 {
		return op, errors.New("jump to something that is no name")
	}
	name, how, relocated := v.sym, "", false
	if !strings.Contains(name, "#") {
		name, how, relocated = strings.Cut(name, "@")
	}
	if relocated && !strings.EqualFold(how, "plt") {
		return op, errors.New("jump to something that is no name")
	}
	op.Dest.Symbol = name
	r.targets = append(r.targets, target{name, r.now})
	return op, nil
}

// sizes are the words before ptr and their number of bits.
var sizes = map[string]int{"byte": 8, "word": 16, "dword": 32, "fword": 48, "qword": 64, "mmword": 64, "tbyte": 80,
	"oword": 128, "xmmword": 128, "ymmword": 256, "zmmword": 512, "sbyte": 8, "sword": 16, "sdword": 32, "sqword": 64,
	"real4": 32, "real8": 64, "real10": 80, "near": 0, "short": 0}

func (r *reader1) intelOperand(s string, target bool) (asm.Operand, error) {
	op := asm.Operand{}
	sized, broadcast, bits := false, false, 0
	first, rest := cutWord(s)
	if n, ok := sizes[first]; ok {
		ptr, after := cutWord(rest)
		switch {
		case first == "short" && target:
			s = rest
		case ptr == "ptr" && first == "near" && target:
			s = after
		case ptr == "ptr" && n > 0:
			s, bits, sized = after, n, true
		case ptr == "bcst" && n > 0:
			s, bits, sized, broadcast = after, n, true, true
		default:
			return op, errors.New("size without ptr")
		}
	}
	seg, s, found, err := r.segment(s)
	if err != nil {
		return op, err
	}
	if !found && strings.HasPrefix(s, "[") && strings.IndexByte(s, ':') > 0 { // [fs:...]
		inner := strings.TrimSpace(s[1:])
		if seg, rest, found, err = r.segment(inner); err != nil {
			return op, err
		}
		if found {
			s = "[" + rest
		}
	}
	if target && !found && !sized {
		if p, rest, ok := cutPlace(s); s == "." || ok && rest == "" && p.kind == 'l' {
			return r.direct(s)
		}
	}
	v, err := r.eval(s)
	if err != nil {
		return op, err
	}
	if v.truth {
		return op, errors.New("comparison as a number")
	}
	if len(v.regs) == 1 && v.bare && !v.mem && v.c == 0 && v.sym == "" && v.regs[0].scale == 1 && !found && !sized &&
		strings.IndexAny(s, "+-*(") != 0 && isWhole(s) {
		op = asm.Operand{Kind: asm.OperandReg, Reg: v.regs[0].use, Name: v.regs[0].name}
		if target {
			return r.indirectly(op)
		}
		return op, nil
	}
	if v.bare {
		return op, errors.New("register outside brackets")
	}
	if target && !v.mem && !found && !sized {
		return r.named(v)
	}
	if !v.mem && !found && (v.sym == "" || v.offset) {
		if sized {
			return op, errors.New("size of something that is not in memory")
		}
		return immediate(v)
	}
	if !v.mem && !found && v.vague {
		return op, errors.New("number or place in memory: the operand of the compiler does not say which")
	}
	if !v.mem && v.offset {
		return op, errors.New("offset as an address")
	}
	if r.dialect == asm.MASM && !found && v.sym == "" && v.bound == 0 && len(v.regs) == 0 {
		return op, errors.New("a number in brackets is no address; a segment is needed")
	}
	if v.bound > 0 && !sized { // a size that is written goes before that of the operand
		bits = v.bits
	}
	op = asm.Operand{Kind: asm.OperandMem, Bits: bits, Broadcast: broadcast}
	base, index, err := r.split2(v.regs)
	if err != nil {
		return op, err
	}
	op.Mem, err = r.address(v, base, index)
	op.Mem.Segment = seg
	if err == nil && target {
		return r.indirectly(op)
	}
	return op, err
}

// isWhole tells whether s is the name of a register and nothing around it.
func isWhole(s string) bool {
	if _, rest, ok := cutPlace(s); ok {
		return rest == ""
	}
	s = strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(s, "%"), " ", ""))
	_, ok := names[s]
	return ok
}

// cutWord cuts a word in lower case off s.
func cutWord(s string) (word, rest string) {
	n := 0
	for n < len(s) && isWord(s[n]) {
		n++
	}
	return strings.ToLower(s[:n]), strings.TrimLeft(s[n:], " ")
}

// split2 finds the base and the index in a sum of registers.
func (r *reader1) split2(regs []term) (base, index *term, err error) {
	var sum []term
	for _, t := range regs {
		if len(regs) == 2 && regs[0].scale == 1 && regs[1].scale == 1 {
			sum = regs // as written
			break
		}
		known := false
		for i := range sum {
			if sum[i].use == t.use {
				sum[i].scale += t.scale
				known = true
			}
		}
		if !known {
			sum = append(sum, t)
		}
	}
	tooMany := errors.New("registers that do not make an address")
	vector := func(t term) bool { return r.isVector(t.use) }
	switch len(sum) {
	case 0:
		return nil, nil, nil
	case 1:
		t := sum[0]
		if vector(t) {
			return nil, &t, nil
		}
		switch t.scale {
		case 1:
			return &t, nil, nil
		case 3, 5, 9:
			b := t
			b.scale = 1
			t.scale--
			return &b, &t, nil
		}
		return nil, &t, nil
	case 2:
		b, x := sum[0], sum[1]
		if b.scale != 1 || vector(b) || x.scale == 1 && x.use.Reg == reg.RSP {
			b, x = x, b
		}
		if b.scale != 1 || vector(b) {
			return nil, nil, tooMany
		}
		return &b, &x, nil
	}
	return nil, nil, tooMany
}
