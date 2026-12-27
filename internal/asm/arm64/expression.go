package arm64

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// value is the value of an expression: a number, or a symbol and a number.
type value struct {
	symbol string
	number int64
	// truth: the result of a comparison. Assemblers do not agree whether true is 1 or -1.
	truth bool
}

const maxDepth = 64

type operator struct {
	text string
	gnu  int // precedence, higher binds tighter
	mach int
}

// Longer operators come before those they begin with.
var operators = []operator{
	{"||", 1, 1}, {"&&", 2, 1},
	{"==", 3, 3}, {"!=", 3, 3}, {"<>", 3, 3}, {"<=", 3, 3}, {">=", 3, 3},
	{"<<", 6, 4}, {">>", 6, 4}, {"<", 3, 3}, {">", 3, 3},
	{"+", 4, 5}, {"-", 4, 5},
	{"|", 5, 2}, {"^", 5, 2}, {"&", 5, 2}, {"!", 5, 0},
	{"*", 6, 6}, {"/", 6, 6}, {"%", 6, 6},
}

// expression reads a constant expression, or a symbol to which a constant is added.
func (p *parser) expression(s *scanner) (value, error) { return p.binary(s, 1, 0) }

// constant reads an expression that must be a number.
func (p *parser) constant(s *scanner) (int64, error) {
	v, err := p.expression(s)
	if err != nil {
		return 0, err
	}
	if v.symbol != "" {
		return 0, errors.New("the value of " + quote(v.symbol) + " is not known")
	}
	if v.truth {
		return 0, errors.New("the result of a comparison is used as a number")
	}
	return v.number, nil
}

func (p *parser) binary(s *scanner, least, depth int) (value, error) {
	left, err := p.unary(s, depth)
	if err != nil {
		return left, err
	}
	for {
		s.space()
		var op operator
		precedence := 0
		for _, o := range operators {
			if strings.HasPrefix(s.rest, o.text) {
				if op, precedence = o, o.gnu; p.source.Target.OS == asm.Darwin {
					precedence = o.mach
				}
				break
			}
		}
		if precedence < least || precedence == 0 {
			return left, nil
		}
		s.rest = s.rest[len(op.text):]
		right, err := p.binary(s, precedence+1, depth+1)
		if err != nil {
			return left, err
		}
		if left, err = calculate(op.text, left, right); err != nil {
			return left, err
		}
	}
}

func calculate(op string, l, r value) (value, error) {
	a, b := l.number, r.number
	if op == "&&" || op == "||" {
		if l.symbol != "" || r.symbol != "" {
			return l, errors.New("the value of a symbol is not known")
		}
		if op == "&&" {
			return truth(a != 0 && b != 0), nil
		}
		return truth(a != 0 || b != 0), nil
	}
	if l.truth || r.truth {
		return l, errors.New("the result of a comparison is used as a number")
	}
	switch {
	case op == "+" && (l.symbol == "" || r.symbol == ""):
		return value{symbol: l.symbol + r.symbol, number: a + b}, nil
	case op == "-" && r.symbol == "":
		return value{symbol: l.symbol, number: a - b}, nil
	case l.symbol != "" || r.symbol != "":
		return l, errors.New("the value of a symbol is not known")
	}
	switch op {
	case "==":
		return truth(a == b), nil
	case "!=", "<>":
		return truth(a != b), nil
	case "<":
		return truth(a < b), nil
	case "<=":
		return truth(a <= b), nil
	case ">":
		return truth(a > b), nil
	case ">=":
		return truth(a >= b), nil
	case "|":
		return value{number: a | b}, nil
	case "!":
		return value{number: a | ^b}, nil
	case "^":
		return value{number: a ^ b}, nil
	case "&":
		return value{number: a & b}, nil
	case "*":
		return value{number: a * b}, nil
	}
	// Assemblers differ in what these mean for negative numbers.
	if b < 0 || a < 0 && op != "<<" {
		return l, errors.New("`" + op + "` with a negative number")
	}
	switch op {
	case "<<", ">>":
		if b > 63 {
			return l, errors.New("a shift by more than 63")
		}
		if op == "<<" {
			return value{number: a << b}, nil
		}
		return value{number: a >> b}, nil
	}
	if b == 0 {
		return l, errors.New("a division by zero")
	}
	if op == "/" {
		return value{number: a / b}, nil
	}
	return value{number: a % b}, nil
}

func truth(is bool) value {
	if is {
		return value{number: 1, truth: true}
	}
	return value{truth: true}
}

func (p *parser) unary(s *scanner, depth int) (value, error) {
	if depth > maxDepth {
		return value{}, errors.New("an expression that is nested too deep")
	}
	c := s.peek()
	switch c {
	case '+', '-', '~', '!':
		s.rest = s.rest[1:]
		v, err := p.unary(s, depth+1)
		if err != nil || c == '+' {
			return v, err
		}
		if v.symbol != "" {
			return v, errors.New("the value of a symbol is not known")
		}
		if c == '!' {
			return truth(v.number == 0), nil
		}
		if v.truth {
			return v, errors.New("the result of a comparison is used as a number")
		}
		if c == '-' {
			return value{number: -v.number}, nil
		}
		return value{number: ^v.number}, nil
	case '(':
		s.rest = s.rest[1:]
		v, err := p.binary(s, 1, depth+1)
		if err != nil {
			return v, err
		}
		if !s.take(")") {
			return v, s.unread()
		}
		return v, nil
	case '\'':
		return character(s)
	}
	if digit(c) {
		return p.number(s)
	}
	if letter(c) || c == '"' {
		name, err := p.symbolName(s)
		if err != nil {
			return value{}, err
		}
		if name == "." {
			return value{}, errors.New("the address of the instruction itself")
		}
		if n, ok := p.constants[name]; ok {
			return value{number: n}, nil
		}
		if p.opaque[name] {
			return value{}, errors.New("a constant of the debugging information")
		}
		if _, ok := p.register(name); ok {
			return value{}, errors.New("a register where a number is expected")
		}
		p.mentioned[name] = true
		return value{symbol: name}, nil
	}
	if n, modifier, rest, ok := asm.CutPlaceholder(s.rest); ok {
		b, err := p.binding(n)
		if err != nil {
			return value{}, err
		}
		if b.Class != asm.Immediate {
			return value{}, errors.New("operand " + quote(asm.Placeholder(n, modifier)) + " is not a number")
		}
		s.rest = rest
		v, err := immediateValue(b, modifier)
		return value{number: v}, err
	}
	return value{}, s.unread()
}

// immediateValue is the number that a compiler writes for a bound Immediate.
func immediateValue(b asm.Binding, modifier string) (int64, error) {
	if !b.Known {
		return 0, errors.New("an operand whose value is not known")
	}
	switch modifier {
	case "", "c", "w", "x":
		return b.Value, nil
	case "n":
		return -b.Value, nil
	case "P": // the number of bits that are set
		n := int64(0)
		for v := uint64(b.Value); v != 0; v &= v - 1 {
			n++
		}
		return n, nil
	}
	return 0, errors.New("the modifier " + modifier + " of a number is not known")
}

func character(s *scanner) (value, error) {
	if len(s.rest) < 2 || s.rest[1] == '\\' || s.rest[1] >= 0x80 {
		return value{}, errors.New("a character constant that cannot be read")
	}
	v := value{number: int64(s.rest[1])}
	s.rest = strings.TrimPrefix(s.rest[2:], "'")
	return v, nil
}

var numberText = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]+|0[bB][01]+|[0-9]+)`)

// number reads a number, or a reference to a label such as 1b or 2f.
func (p *parser) number(s *scanner) (value, error) {
	text := numberText.FindString(s.rest)
	rest := s.rest[len(text):]
	end := func(rest string) bool { return rest == "" || !letter(rest[0]) && !digit(rest[0]) }
	if rest != "" && (rest[0] == 'b' || rest[0] == 'f' || rest[0] == 'B' || rest[0] == 'F') && end(rest[1:]) {
		if strings.Trim(text, "0123456789") != "" {
			return value{}, s.unread()
		}
		name, err := p.numbered(text, rest[0]|0x20 == 'f')
		if err == nil {
			s.rest = rest[1:]
		}
		return value{symbol: name}, err
	}
	if rest = strings.TrimLeft(rest, "uUlL"); !end(rest) {
		return value{}, s.unread()
	}
	digits, base := strings.ToLower(text), 10
	switch {
	case strings.HasPrefix(digits, "0x"):
		digits, base = digits[2:], 16
	case strings.HasPrefix(digits, "0b"):
		digits, base = digits[2:], 2
	case len(digits) > 1 && digits[0] == '0':
		base = 8
	}
	n, err := strconv.ParseUint(digits, base, 64)
	if err != nil {
		return value{}, errors.New("a number that cannot be read: " + quote(text))
	}
	s.rest = rest
	return value{number: int64(n)}, nil
}

var floatText = regexp.MustCompile(`^[-+]?[ \t]*(?:[0-9]+\.[0-9]*(?:[eE][-+]?[0-9]+)?|\.[0-9]+(?:[eE][-+]?[0-9]+)?|[0-9]+[eE][-+]?[0-9]+)`)

// float reads a constant with a point or an exponent. ok is false where none comes next.
func float(s *scanner) (text string, bits int64, ok bool) {
	s.space()
	text = floatText.FindString(s.rest)
	after := s.rest[len(text):]
	if text == "" || after != "" && (letter(after[0]) || digit(after[0])) {
		return "", 0, false
	}
	plain := strings.ToLower(strings.NewReplacer(" ", "", "\t", "").Replace(text))
	f, err := strconv.ParseFloat(plain, 64)
	if err != nil {
		return "", 0, false
	}
	s.rest = after
	return plain, int64(math.Float64bits(f)), true
}

// symbolName reads the name of a symbol, which may be in quotes.
func (p *parser) symbolName(s *scanner) (string, error) {
	if s.peek() != '"' {
		if name := s.word(); name != "" {
			// The names of constants and of C++ on Windows.
			for p.source.Target.OS == asm.Windows && s.rest != "" && (s.rest[0] == '@' || s.rest[0] == '?' || letter(s.rest[0]) || digit(s.rest[0])) {
				name, s.rest = name+s.rest[:1], s.rest[1:]
			}
			return name, nil
		}
		return "", s.unread()
	}
	name, rest, ok := strings.Cut(s.rest[1:], `"`)
	if !ok || name == "" || digit(name[0]) || strings.HasPrefix(name, ".@") || strings.ContainsAny(name, "\\\u27e8") {
		return "", errors.New("a name that cannot be read")
	}
	s.rest = rest
	return name, nil
}
