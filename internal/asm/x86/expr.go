package x86

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

type tokenKind uint8

const (
	tokNumber tokenKind = iota + 1
	tokName
	tokReg
	tokPlace
	tokOp
)

type token struct {
	kind  tokenKind
	text  string // of an operator, the spelling of C
	value int64
	use   asm.RegUse
	place place
}

// words are the operators and the reserved words of Intel syntax. The empty ones are not supported.
var words = map[string]string{
	"shl": "<<", "shr": ">>", "and": "&", "or": "|", "xor": "^", "mod": "%", "not": "not",
	"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">=", "offset": "offset",
	"ptr": "", "bcst": "", "short": "", "near": "", "far": "", "flat": "flat", "type": "", "size": "", "length": "",
	"sizeof": "", "lengthof": "", "this": "", "high": "", "low": "", "highword": "", "lowword": "",
	"high32": "", "low32": "", "opattr": "", "seg": "", "dup": "", "imagerel": "", "sectionrel": "",
	"byte": "", "word": "", "dword": "", "fword": "", "qword": "", "tbyte": "", "oword": "", "mmword": "",
	"xmmword": "", "ymmword": "", "zmmword": "", "sbyte": "", "sword": "", "sdword": "", "sqword": "",
	"real4": "", "real8": "", "real10": "",
}

func operand(t []token) bool {
	if len(t) == 0 {
		return false
	}
	last := t[len(t)-1]
	return last.kind != tokOp || last.text == ")" || last.text == "]"
}

// tokens reads the parts of an expression in the syntax of the reader.
func (r *reader1) tokens(s string) ([]token, error) {
	var out []token
	intel := r.dialect != asm.ATT
	for {
		s = strings.TrimLeft(s, " ")
		if s == "" {
			return out, nil
		}
		c := s[0]
		switch {
		case strings.HasPrefix(s, "\u27e8"):
			p, rest, ok := cutPlace(s)
			if !ok || rest != "" && (isWord(rest[0]) || rest[0] == 0xe2) {
				return nil, errors.New("operand of the compiler glued to other text")
			}
			out = append(out, token{kind: tokPlace, place: p})
			s = rest
		case isDigit(c):
			n := 0
			for n < len(s) && isWord(s[n]) {
				n++
			}
			t, err := r.number(s[:n])
			if err != nil {
				return nil, err
			}
			out = append(out, t)
			s = s[n:]
		case isWord(c):
			name, rest, isReg := r.word(s)
			lower := strings.ToLower(name)
			if op, reserved := words[lower]; intel && reserved {
				if op == "" {
					return nil, errors.New("unexpected word " + name)
				}
				out = append(out, token{kind: tokOp, text: op})
			} else if isReg {
				if !intel || r.percent {
					return nil, errors.New("register " + name + " without %")
				}
				out = append(out, token{kind: tokReg, text: lower, use: names[lower]})
			} else if intel && (lower == "riz" || lower == "eiz") {
				out = append(out, token{kind: tokReg, text: lower})
			} else if r.dialect == asm.MASM && (lower == "@f" || lower == "@b") {
				label, err := r.numericLabel("@@", lower == "@f")
				if err != nil {
					return nil, err
				}
				out = append(out, token{kind: tokName, text: label})
			} else {
				if c == '$' || c == '?' && r.dialect != asm.MASM || c == '@' && r.dialect != asm.MASM ||
					r.dialect == asm.MASM && strings.Contains(name, ".") {
					return nil, errors.New("name that cannot be read: " + name)
				}
				out = append(out, token{kind: tokName, text: name})
			}
			s = rest
		case c == '"' && r.dialect != asm.MASM:
			end := strings.IndexByte(s[1:], '"')
			if end < 1 || strings.Contains(s[:end+1], `\`) {
				return nil, errors.New("name in quotes that cannot be read")
			}
			out = append(out, token{kind: tokName, text: s[1 : end+1]})
			s = s[end+2:]
		case c == '\'':
			v, rest, err := character(s, r.dialect == asm.MASM)
			if err != nil {
				return nil, err
			}
			out = append(out, token{kind: tokNumber, value: v})
			s = rest
		case c == '%' && intel && !operand(out):
			name, rest, isReg := r.word(s[1:])
			if !isReg {
				return nil, errors.New("register that is not known")
			}
			name = strings.ToLower(name)
			out = append(out, token{kind: tokReg, text: name, use: names[name]})
			s = rest
		default:
			op := s[:1]
			if len(s) > 1 {
				switch s[:2] {
				case "<<", ">>", "==", "!=", "<>", "<=", ">=", "&&", "||":
					op = s[:2]
				}
			}
			if strings.TrimLeft(op, "+-*/%&|^!~<>=()[]:") != "" {
				return nil, errors.New("unexpected character " + strconv.QuoteToASCII(op))
			}
			s = s[len(op):]
			if op == "<>" {
				op = "!="
			}
			out = append(out, token{kind: tokOp, text: op})
		}
	}
}

// word cuts a name off s. The registers of the x87 stack have a number in parentheses.
func (r *reader1) word(s string) (name, rest string, isReg bool) {
	n := 0
	for n < len(s) && isWord(s[n]) {
		n++
	}
	name, rest = s[:n], s[n:]
	if strings.EqualFold(name, "st") {
		if after := strings.TrimLeft(rest, " "); strings.HasPrefix(after, "(") {
			if end := strings.IndexByte(after, ')'); end > 0 {
				full := "st(" + strings.TrimSpace(after[1:end]) + ")"
				if _, ok := names[full]; ok {
					return full, after[end+1:], true
				}
			}
			return name, rest, false
		}
	}
	_, isReg = names[strings.ToLower(name)]
	return name, rest, isReg
}

func character(s string, masm bool) (int64, string, error) {
	bad := errors.New("character that cannot be read")
	if masm {
		if len(s) < 3 || s[2] != '\'' || s[1] == '\\' {
			return 0, "", bad
		}
		return int64(s[1]), s[3:], nil
	}
	if len(s) < 2 || s[1] >= 0x80 {
		return 0, "", bad
	}
	v, rest := int64(s[1]), s[2:]
	if s[1] == '\\' {
		if len(s) < 3 {
			return 0, "", bad
		}
		i := strings.IndexByte(`nrtbf\'"`, s[2])
		if i < 0 {
			return 0, "", bad
		}
		v, rest = int64("\n\r\t\b\f\\'\""[i]), s[3:]
	}
	return v, strings.TrimPrefix(rest, "'"), nil
}

// number reads a constant or, as in 1b and 2f, the name of a numeric label.
func (r *reader1) number(s string) (token, error) {
	bad := errors.New("number that cannot be read: " + s)
	parse := func(digits string, base int) (token, error) {
		v, err := strconv.ParseUint(digits, base, 64)
		if err != nil || strings.ContainsAny(digits, "_+-") {
			return token{}, bad
		}
		return token{kind: tokNumber, value: int64(v)}, nil
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "0x") {
		return parse(lower[2:], 16)
	}
	last := lower[len(lower)-1]
	if r.dialect == asm.MASM {
		body := lower[:len(lower)-1]
		switch last {
		case 'h':
			return parse(body, 16)
		case 'b', 'y':
			return parse(body, 2)
		case 'o', 'q':
			return parse(body, 8)
		case 'd', 't':
			return parse(body, 10)
		}
		// A leading zero means octal to a compiler and nothing to an assembler.
		if len(lower) > 1 && lower[0] == '0' {
			t, err := parse(lower, 10)
			if err != nil || t.value > 7 {
				return token{}, errors.New("number with a leading zero: " + s)
			}
			return t, nil
		}
		return parse(lower, 10)
	}
	if last == 'b' || last == 'f' {
		name, err := r.numericLabel(s[:len(s)-1], last == 'f')
		return token{kind: tokName, text: name}, err
	}
	switch {
	case strings.HasPrefix(lower, "0b"):
		return parse(lower[2:], 2)
	case len(lower) > 1 && lower[0] == '0':
		return parse(lower[1:], 8)
	}
	return parse(lower, 10)
}

// term is a register times scale.
type term struct {
	use   asm.RegUse
	name  string
	scale int64
}

// value is what an expression stands for: the sum of c, sym, regs and a bound operand in memory.
type value struct {
	c      int64
	sym    string
	regs   []term
	bound  int // 1 + n
	bits   int // the size that comes with bound
	mem    bool
	offset bool // sym is written so that it cannot be a place in memory
	vague  bool // sym is an immediate of the compiler written as a bare name or number
	truth  bool // of a comparison: true is 1 for some assemblers and -1 for others
	bare   bool // regs are outside brackets
	first  bool // bound is not the last thing that was written
}

func (v value) constant() bool {
	return v.sym == "" && len(v.regs) == 0 && v.bound == 0 && !v.mem
}

// grammar is the binding of the operators of an assembler.
type grammar struct {
	level map[string]int
	not   int // the weakest operator within the operand of the word not
}

func levels(groups ...string) map[string]int {
	m := map[string]int{}
	for i, g := range groups {
		for _, op := range strings.Fields(g) {
			m[op] = i + 2
		}
	}
	return m
}

const compare = " == != < <= > >= "

// The assemblers do not agree on what binds stronger. Where more than one may read the text, all of
// them have to come to the same value.
var (
	gnu         = grammar{level: levels("||", "&&", compare, "+ -", "| & ^", "* / % << >>"), not: 9}
	darwinATT   = grammar{level: levels("|| &&", "| & ^", compare, "<< >>", "+ -", "* / %")}
	microsoft   = grammar{level: levels("| ^", "&", compare, "+ -", "* / % << >>"), not: 3}
	llvmIntel   = grammar{level: levels("|", "^", "&", compare, "<< >>", "+ -", "* / %"), not: 9}
	attOnly     = []grammar{gnu}
	attDarwin   = []grammar{darwinATT}
	intelBoth   = []grammar{gnu, llvmIntel}
	masmOnly    = []grammar{microsoft}
	errOverflow = errors.New("number that is too large")
)

func (r *reader1) eval(s string) (value, error) {
	toks, err := r.tokens(s)
	if err != nil {
		return value{}, err
	}
	return r.evalTokens(toks)
}

func (r *reader1) evalTokens(toks []token) (value, error) {
	grammars := intelBoth
	switch {
	case r.dialect == asm.MASM:
		grammars = masmOnly
	case r.dialect == asm.ATT && r.src.Target.OS == asm.Darwin:
		grammars = attDarwin
	case r.dialect == asm.ATT:
		grammars = attOnly
	}
	var result value
	for i, g := range grammars {
		p := parser{r: r, toks: toks, g: g}
		v, err := p.index()
		if err != nil {
			return value{}, err
		}
		if p.i != len(toks) {
			return value{}, errors.New("text after the end of the expression")
		}
		if i > 0 && !same(v, result) {
			return value{}, errors.New("assemblers disagree on the order of the operators; parentheses are needed")
		}
		result = v
	}
	return result, nil
}

func same(a, b value) bool {
	if len(a.regs) != len(b.regs) {
		return false
	}
	for i := range a.regs {
		if a.regs[i] != b.regs[i] {
			return false
		}
	}
	return a.c == b.c && a.sym == b.sym && a.bound == b.bound && a.mem == b.mem && a.offset == b.offset &&
		a.truth == b.truth
}

type parser struct {
	r     *reader1
	toks  []token
	i     int
	g     grammar
	depth int // of nesting
	inMem int // of brackets
}

func (p *parser) peek(op string) bool {
	return p.i < len(p.toks) && p.toks[p.i].kind == tokOp && p.toks[p.i].text == op
}

// index reads a sum written as a[b], in which [b] may follow at any place.
func (p *parser) index() (value, error) {
	var v value
	var err error
	if !p.peek("[") {
		if v, err = p.binary(1); err != nil {
			return v, err
		}
	}
	for p.peek("[") && p.r.dialect != asm.ATT {
		if v.bare {
			return v, errors.New("register outside brackets")
		}
		w, err := p.binary(1)
		if err != nil {
			return v, err
		}
		if v, err = add(v, w); err != nil {
			return v, err
		}
	}
	return v, nil
}

func (p *parser) binary(min int) (value, error) {
	v, err := p.unary()
	for err == nil && p.i < len(p.toks) && p.toks[p.i].kind == tokOp {
		op := p.toks[p.i].text
		level := p.g.level[op]
		if level == 0 || level < min {
			break
		}
		p.i++
		var w value
		if w, err = p.binary(level + 1); err == nil {
			v, err = apply(op, v, w)
		}
	}
	return v, err
}

func (p *parser) unary() (value, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 100 {
		return value{}, errors.New("expression nested too deeply")
	}
	if p.i == len(p.toks) {
		return value{}, errors.New("value missing")
	}
	t := p.toks[p.i]
	p.i++
	switch t.kind {
	case tokNumber:
		return value{c: t.value}, nil
	case tokName:
		if t.text == "." {
			return value{}, errors.New("the place of an instruction as a value")
		}
		if v, ok := p.r.consts[t.text]; ok {
			return value{c: v}, nil
		}
		p.r.used[strings.SplitN(t.text, "@", 2)[0]] = true
		return value{sym: t.text}, nil
	case tokReg:
		if t.use.Reg == asm.NoReg { // riz: no index, written out
			return value{}, errorIf(p.inMem == 0, "register outside brackets")
		}
		return value{regs: []term{{t.use, t.text, 1}}, bare: p.inMem == 0}, nil
	case tokPlace:
		switch t.place.kind {
		case 'r':
			use := asm.RegUse{Reg: asm.BoundReg(t.place.n), Low: t.place.low, Bits: t.place.bits}
			return value{regs: []term{{use, "%" + itoa(t.place.n), 1}}, bare: p.inMem == 0}, nil
		case 'm':
			if p.inMem > 0 && p.r.dialect != asm.MASM {
				return value{}, errors.New("operand in memory within an address")
			}
			return value{bound: 1 + t.place.n, bits: t.place.bits, mem: true}, nil
		case 'i':
			return value{sym: asm.Placeholder(t.place.n, ""), vague: true}, nil
		case 'n':
			return value{sym: asm.Placeholder(t.place.n, "n"), vague: true}, nil
		}
		return value{}, errors.New("label of the surrounding code as a value")
	}
	switch t.text {
	case "(", "[":
		if t.text == "[" {
			if p.r.dialect == asm.ATT {
				return value{}, errors.New("unexpected [")
			}
			p.inMem++
			defer func() { p.inMem-- }()
		}
		v, err := p.index()
		if err != nil {
			return v, err
		}
		if !p.peek(map[string]string{"(": ")", "[": "]"}[t.text]) {
			return v, errors.New("bracket without an end")
		}
		p.i++
		if p.r.dialect == asm.ATT && v.bound > 0 {
			return v, errors.New("operand in memory within parentheses")
		}
		if t.text == "[" {
			v.mem = true
		}
		return v, nil
	case "+":
		return p.unary()
	case "offset":
		if p.i+1 < len(p.toks) && p.peek("flat") && p.toks[p.i+1].text == ":" {
			p.i += 2
		}
		v, err := p.unary()
		if err == nil && (v.sym == "" || v.mem || len(v.regs) > 0 || v.bound > 0) {
			err = errors.New("offset of something that is no name")
		}
		v.offset = true
		return v, err
	case "-", "~", "!", "not":
		var v value
		var err error
		if t.text == "not" {
			v, err = p.binary(p.g.not + 1)
		} else {
			v, err = p.unary()
		}
		if err != nil {
			return v, err
		}
		if !v.constant() || v.truth && t.text != "!" {
			return v, errors.New("operator " + t.text + " on something that is no number")
		}
		switch t.text {
		case "-":
			v.c = -v.c
		case "!":
			v = value{c: truth(v.c == 0)}
		default:
			v.c = ^v.c
		}
		return v, nil
	}
	return value{}, errors.New("unexpected " + t.text)
}

func truth(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func add(a, b value) (value, error) {
	if a.truth || b.truth {
		return a, errors.New("comparison as a number")
	}
	if a.sym != "" && b.sym != "" || a.bound > 0 && b.bound > 0 {
		return a, errors.New("sum of two addresses")
	}
	if len(a.regs) > 0 && len(b.regs) > 0 && (a.bare || b.bare) {
		return a, errors.New("register outside brackets")
	}
	v := value{c: a.c + b.c, sym: a.sym + b.sym, bound: a.bound + b.bound, bits: a.bits + b.bits,
		mem: a.mem || b.mem, offset: a.offset || b.offset, vague: a.vague || b.vague, bare: a.bare || b.bare,
		first: a.bound > 0 || a.first || b.first}
	v.regs = append(append(v.regs, a.regs...), b.regs...)
	if len(v.regs) > 8 {
		return v, errors.New("too many registers in an address")
	}
	return v, nil
}

func apply(op string, a, b value) (value, error) {
	switch op {
	case "+":
		return add(a, b)
	case "-":
		if !b.constant() || b.truth {
			return a, errors.New("difference of addresses")
		}
		b.c = -b.c
		return add(a, b)
	case "*":
		if b.constant() && !a.constant() {
			a, b = b, a
		}
		// LLVM loses part of the product where the other factor is a sum.
		if a.constant() && !a.truth && len(b.regs) == 1 && b.c == 0 && !b.mem && b.sym == "" && b.bound == 0 {
			t := b.regs[0]
			t.scale *= a.c
			b.regs = []term{t}
			return b, nil
		}
	}
	if !a.constant() || !b.constant() {
		return a, errors.New("operator " + op + " on something that is no number")
	}
	x, y := a.c, b.c
	switch op {
	case "&&":
		return value{c: truth(x != 0 && y != 0)}, nil
	case "||":
		return value{c: truth(x != 0 || y != 0)}, nil
	}
	if a.truth || b.truth {
		return a, errors.New("comparison as a number")
	}
	switch op {
	case "==":
		return value{c: truth(x == y), truth: true}, nil
	case "!=":
		return value{c: truth(x != y), truth: true}, nil
	case "<":
		return value{c: truth(x < y), truth: true}, nil
	case "<=":
		return value{c: truth(x <= y), truth: true}, nil
	case ">":
		return value{c: truth(x > y), truth: true}, nil
	case ">=":
		return value{c: truth(x >= y), truth: true}, nil
	case "*":
		return value{c: x * y}, nil
	case "/", "%":
		if y == 0 || x == math.MinInt64 {
			return a, errOverflow
		}
		if op == "/" {
			return value{c: x / y}, nil
		}
		return value{c: x % y}, nil
	case "<<", ">>":
		if y < 0 || y > 63 || op == ">>" && x < 0 {
			return a, errors.New("shift that assemblers do not agree on")
		}
		if op == "<<" {
			return value{c: x << y}, nil
		}
		return value{c: x >> y}, nil
	case "&":
		return value{c: x & y}, nil
	case "|":
		return value{c: x | y}, nil
	case "^":
		return value{c: x ^ y}, nil
	}
	return a, errors.New("operator that is not supported: " + op)
}
