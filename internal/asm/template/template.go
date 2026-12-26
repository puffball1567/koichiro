// Package template reads what the asm statements of C-like languages say: the template, the constraints
// of the operands and the clobbers. It follows the manual of GCC ("How to Use Inline Assembly Language in
// C Code") and what clang does.
//
// The way of a statement is
//
//	ParseConstraint   a constraint -> the places an operand may be in
//	MayShare          which operands an output may destroy when it is written early
//	ExpandOperands    the template and the operands, each with its place -> asm.Source
//	ParseClobbers     the clobbers -> registers and flags
//
// and Basic for a statement that has no operand lists.
//
// Where GCC and clang read a text differently, or only one of them documents it, it is an error unless
// the comments here say otherwise.
package template

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Operand is an operand of a statement, in the place chosen for it.
type Operand struct {
	Name    string      // of %[name], or the name of a label; may be empty
	Binding asm.Binding // Same is left to Number
	Float   bool        // the value has a floating point type
	Address bool        // as in Choice
	// InOut is an output with the constraint modifier +.
	InOut bool
	Early bool // of an output, as in Choice
	// Match is 1 + the number of the output that a matching constraint puts an input in; 0 for none.
	Match int
	// Flag is an output that is a condition ("=@ccz"): it has a number but cannot be written in a template.
	Flag bool
}

// Number puts the operands in the order of their numbers: the outputs, the inputs, for each output with
// + an input without a name, and the labels. GCC counts this way ("Goto Labels" in its
// manual); clang does since version 14, and counted the labels before the unnamed inputs until then.
//
// An input that shares the place of an output, by + or by a matching constraint, has Same set to it, and
// Expand writes it as that output: what it holds at the start is what the output's register holds then.
func Number(outputs, inputs, labels []Operand) (names []string, bound []asm.Binding, err error) {
	add := func(o Operand, match int) {
		o.Binding.Same = match
		names = append(names, o.Name)
		bound = append(bound, o.Binding)
	}
	for i, o := range outputs {
		switch {
		case o.Match != 0:
			return nil, nil, fmt.Errorf("output %d has a matching constraint", i)
		case o.Flag && o.InOut:
			return nil, nil, fmt.Errorf("output %d is a flag and an input", i)
		case o.Flag:
			o.Binding = asm.Binding{}
		case o.Binding.Class != asm.InRegister && o.Binding.Class != asm.InMemory:
			return nil, nil, fmt.Errorf("output %d is neither in a register nor in memory", i)
		}
		add(o, 0)
	}
	for i, o := range inputs {
		if o.InOut || o.Flag || o.Binding.Class == asm.JumpLabel || o.Binding.Class == 0 {
			return nil, nil, fmt.Errorf("input %d is not an input", i)
		}
		if o.Match < 0 || o.Match > len(outputs) || o.Match > 0 && outputs[o.Match-1].Flag {
			return nil, nil, fmt.Errorf("input %d matches no output", i)
		}
		if o.Match > 0 && outputs[o.Match-1].Binding.Class != o.Binding.Class {
			return nil, nil, fmt.Errorf("input %d is not where the output it matches is", i)
		}
		add(o, o.Match)
	}
	for i, o := range outputs {
		if o.InOut {
			o.Name = ""
			add(o, i+1)
		}
	}
	for i, o := range labels {
		if o.Binding.Class != asm.JumpLabel || o.InOut || o.Flag || o.Match != 0 {
			return nil, nil, fmt.Errorf("label %d is not a label", i)
		}
		add(o, 0)
	}
	return names, bound, nil
}

type expander struct {
	arch    asm.Arch
	dialect asm.Dialect
	names   []string
	bound   []asm.Binding
	// float and address: what an Operand says and a Binding does not. Either may be nil.
	float, address []bool
	unique         string // the number of %=
	out            strings.Builder
	// newLine: an alternative left out had a line end that was not between two instructions.
	newLine bool
}

// ExpandOperands numbers the operands and expands the template. It knows more of them than Expand does, and
// refuses %z of a floating point value, and every form of an address that compilers print differently.
func ExpandOperands(template string, target asm.Target, dialect asm.Dialect, outputs, inputs, labels []Operand, line int) (asm.Source, error) {
	names, bound, err := Number(outputs, inputs, labels)
	if err != nil {
		return asm.Source{}, &asm.Error{Line: line, Text: strings.TrimSpace(template), Reason: err.Error()}
	}
	e := expander{float: make([]bool, len(bound)), address: make([]bool, len(bound))}
	n := 0
	for _, list := range [][]Operand{outputs, inputs} {
		for _, o := range list {
			e.float[n], e.address[n] = o.Float, o.Address
			n++
		}
	}
	for _, o := range outputs {
		if o.InOut {
			e.float[n] = o.Float
			n++
		}
	}
	return e.expand(template, target, dialect, names, bound, line)
}

// Expand reads a template of a statement with operand lists, also empty ones, and gives the text of the
// alternative that is for the dialect. The operands become the Placeholders of bound, in the simplest
// spelling that the compilers print the same: %q[p], %w1 and so on keep their modifier, %b1 of a
// constant or of memory in AT&T syntax has none, %a0 of a register becomes the address (%q0) or [%x0].
// The number of %= is made up; it is one that is not in the template.
//
// names has the name of each operand, or nothing where there are none. Number makes both lists. For
// operands with Float or Address it is not enough: only ExpandOperands can tell them.
//
// A Line in the text counts from line; an alternative that is left out and has line ends moves the
// lines after it up.
func Expand(template string, target asm.Target, dialect asm.Dialect, names []string, bound []asm.Binding, line int) (asm.Source, error) {
	return new(expander).expand(template, target, dialect, names, bound, line)
}

func (e *expander) expand(template string, target asm.Target, dialect asm.Dialect, names []string, bound []asm.Binding, line int) (asm.Source, error) {
	fail := func(err error) (asm.Source, error) {
		return asm.Source{}, &asm.Error{Line: line, Text: strings.TrimSpace(template), Reason: err.Error()}
	}
	if err := checkText(template, target, dialect); err != nil {
		return fail(err)
	}
	if len(names) != 0 && len(names) != len(bound) {
		return fail(fmt.Errorf("%d names for %d operands", len(names), len(bound)))
	}
	e.arch, e.dialect, e.names, e.bound = target.Arch, dialect, names, bound
	for i, b := range bound {
		if b.Same < 0 || b.Same > len(bound) || b.Same > 0 && (bound[b.Same-1].Same != 0 || bound[b.Same-1].Class != b.Class) {
			return fail(fmt.Errorf("operand %d shares the place of no other", i))
		}
	}
	for i, name := range names {
		if name != "" && slices.Contains(names[:i], name) {
			return fail(fmt.Errorf("two operands are named %q", name))
		}
	}
	for n := 1000; ; n++ {
		if e.unique = strconv.Itoa(n); !strings.Contains(template, e.unique) {
			break
		}
	}
	if err := e.run(template); err != nil {
		return fail(err)
	}
	return asm.Source{Text: e.out.String(), Line: line, Target: target, Dialect: dialect, Bound: bound}, nil
}

// Basic gives the Source of a statement without operand lists. Nothing in its text is special: % and
// the braces stand for themselves.
func Basic(text string, target asm.Target, dialect asm.Dialect, line int) (asm.Source, error) {
	if err := checkText(text, target, dialect); err != nil {
		return asm.Source{}, &asm.Error{Line: line, Text: strings.TrimSpace(text), Reason: err.Error()}
	}
	return asm.Source{Text: text, Line: line, Target: target, Dialect: dialect}, nil
}

func checkText(text string, target asm.Target, dialect asm.Dialect) error {
	switch {
	case target.Arch == asm.X8664 && (dialect == asm.ATT || dialect == asm.Intel):
	case target.Arch == asm.ARM64 && dialect == asm.GNU:
	default:
		return errors.New("no templates are written in this dialect for this target")
	}
	switch {
	case !utf8.ValidString(text):
		return errors.New("the text is not UTF-8")
	case strings.Contains(text, "\x00"):
		return errors.New("the text has a zero byte")
	case strings.ContainsAny(text, asm.Placeholder(0, "")[:3]+asm.Placeholder(0, "")[5:]):
		return errors.New("the text has a character that marks operands")
	case dialect == asm.Intel && strings.Contains(text, "$"):
		// clang leaves the character out, GCC does not.
		return errors.New("$ in Intel syntax")
	}
	return nil
}

// run copies the template. On x86 { begins alternatives, | parts them and } ends them; | and } mean
// nothing elsewhere.
func (e *expander) run(template string) error {
	wanted := 0
	if e.dialect == asm.Intel {
		wanted = 1
	}
	alternative := -1 // -1: outside of braces
	s := template
	for s != "" {
		c := s[0]
		if e.arch == asm.X8664 {
			switch {
			case c == '{' && alternative >= 0:
				return errors.New("alternatives inside of alternatives")
			case c == '{':
				alternative = 0
				s = s[1:]
				continue
			case c == '|' && alternative >= 0:
				alternative++
				s = s[1:]
				continue
			case c == '}' && alternative >= 0:
				alternative = -1
				s = s[1:]
				continue
			}
		}
		if c != '%' {
			if alternative < 0 || alternative == wanted {
				if err := e.write(s[:1]); err != nil {
					return err
				}
			} else if c == '\n' && !e.between() {
				e.newLine = true
			}
			s = s[1:]
			continue
		}
		// What is wrong in an alternative left out is an error as well: clang reads all of them.
		text, rest, err := e.escape(s[1:])
		if err != nil {
			return err
		}
		if alternative < 0 || alternative == wanted {
			if err := e.write(text); err != nil {
				return err
			}
		}
		s = rest
	}
	if alternative >= 0 {
		return errors.New("alternatives without an end")
	}
	return nil
}

// write adds to the text. clang keeps the line ends of alternatives left out and GCC does not, which
// makes a difference where one is inside of an instruction.
func (e *expander) write(text string) error {
	if e.newLine && strings.Trim(text, " \t") != "" {
		if text[0] != '\n' && text[0] != ';' {
			return errors.New("the end of a line in an alternative parts an instruction")
		}
		e.newLine = false
	}
	e.out.WriteString(text)
	return nil
}

// between: the text so far ends between two instructions.
func (e *expander) between() bool {
	s := strings.TrimRight(e.out.String(), " \t")
	return s == "" || s[len(s)-1] == '\n' || s[len(s)-1] == ';'
}

// escape reads what follows a %.
func (e *expander) escape(s string) (text, rest string, err error) {
	if s == "" {
		return "", "", errors.New("% at the end")
	}
	x := e.arch == asm.X8664
	switch c := s[0]; {
	case c == '%', c == '{', c == '}', c == '|' && x:
		return s[:1], s[1:], nil
	case c == '=':
		return e.unique, s[1:], nil
	case c == '*' && x: // only GCC has this one and the next
		if e.dialect == asm.ATT {
			return "*", s[1:], nil
		}
		return "", s[1:], nil
	case strings.IndexByte(";+^!", c) >= 0 && x:
		// For the prefixes of instructions that the compiler makes itself; nothing in an asm statement.
		return "", s[1:], nil
	}

	modifier := ""
	if strings.HasPrefix(s, "cc") { // GCC 15
		modifier = "cc"
	} else if isLetter(s[0]) {
		modifier = s[:1]
	}
	s = s[len(modifier):]
	digits := 0
	for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
		digits++
	}
	n := -1
	switch {
	case digits > 0:
		n, err = strconv.Atoi(s[:digits])
		if err != nil || n >= len(e.bound) {
			return "", "", fmt.Errorf("there is no operand %s", s[:digits])
		}
		s = s[digits:]
	case s != "" && s[0] == '[':
		name, after, ok := strings.Cut(s[1:], "]")
		if !ok {
			return "", "", errors.New("%[ without ]")
		}
		if n = slices.Index(e.names, name); n < 0 || name == "" {
			return "", "", fmt.Errorf("there is no operand [%s]", name)
		}
		s = after
	case modifier != "":
		return "", "", fmt.Errorf("%%%s without an operand", modifier)
	default:
		r, _ := utf8.DecodeRuneInString(s)
		return "", "", fmt.Errorf("unknown escape %%%c", r)
	}
	text, ok := e.operand(n, modifier)
	if !ok {
		return "", "", fmt.Errorf("operand %d has no form %%%s", n, modifier)
	}
	return text, s, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// operand writes operand n with a modifier. ok is false where the modifier is not known, does not apply
// to the operand, or gives a text that depends on what is not known here.
func (e *expander) operand(n int, modifier string) (text string, ok bool) {
	b, place := e.bound[n], n
	if b.Same > 0 {
		place = b.Same - 1
	}
	put := func(modifier string) (string, bool) { return asm.Placeholder(place, modifier), true }
	if b.Class == asm.JumpLabel || modifier == "l" {
		// Without the l GCC writes a constant, $.L1, and not a place to jump to.
		if b.Class != asm.JumpLabel || modifier != "l" {
			return "", false
		}
		return put("l")
	}
	if modifier == "cc" {
		modifier = "c"
	}
	if e.address != nil && e.address[n] && modifier != "a" && (b.Class != asm.Immediate || modifier != "c" && modifier != "P") {
		return "", false
	}
	file := b.File
	if known := fileOf(e.arch, b.Reg); known != asm.AnyFile {
		file = known
	}
	is := func(f asm.File) bool { return file == f || file == asm.AnyFile }
	if e.arch == asm.ARM64 {
		switch b.Class {
		case asm.InRegister:
			switch modifier {
			case "":
				return put("")
			case "w", "x":
				if is(asm.General) {
					return put(modifier)
				}
			case "b", "h", "s", "d", "q":
				if is(asm.Vector) {
					return put(modifier)
				}
			case "z", "Z": // of clang and of GCC
				if is(asm.Vector) {
					return put("z")
				}
			case "a":
				if is(asm.General) && b.Bits == 64 {
					address, _ := put("x")
					return "[" + address + "]", true
				}
			}
		case asm.InMemory:
			if modifier == "" || modifier == "a" {
				return put("")
			}
		case asm.Immediate:
			switch modifier {
			case "", "c":
				return put(modifier)
			case "n":
				if b.Known {
					return put("n")
				}
			case "w", "x":
				if b.Known && b.Value == 0 {
					return modifier + "zr", true
				}
				if b.Known {
					return put("")
				}
			}
		}
		return "", false
	}

	if modifier == "z" {
		// The suffix of an integer; GCC has others for floating point values and for x87 instructions.
		suffix := map[int]string{8: "b", 16: "w", 32: "l", 64: "q"}[b.Bits]
		if b.Class == asm.Immediate || e.float != nil && e.float[n] || suffix == "" || b.Class == asm.InRegister && !is(asm.General) || e.afterF() {
			return "", false
		}
		if e.dialect == asm.Intel {
			suffix = ""
		}
		return suffix, true
	}
	switch b.Class {
	case asm.InRegister:
		switch modifier {
		case "":
			return e.plain(place, b, file)
		case "b", "h", "w", "k", "q", "V":
			if is(asm.General) {
				return put(modifier)
			}
		case "x", "t", "g":
			if is(asm.Vector) {
				return put(modifier)
			}
		case "A":
			if is(asm.General) && e.dialect == asm.ATT { // clang writes the * in Intel syntax too
				text, ok := e.plain(place, b, file)
				return "*" + text, ok
			}
		case "a":
			if is(asm.General) && b.Bits == 64 && e.dialect == asm.ATT { // clang writes (rax) in Intel syntax
				address, _ := put("q")
				return "(" + address + ")", true
			}
		}
	case asm.InMemory:
		if b.Bits != e.bound[place].Bits {
			return "", false
		}
		switch modifier {
		case "", "H":
			return put(modifier)
		case "b", "w", "k", "q":
			if e.dialect == asm.ATT {
				return put("")
			}
			return put(modifier)
		case "A":
			if e.dialect == asm.ATT {
				text, _ := put("")
				return "*" + text, true
			}
		case "P":
			if e.dialect == asm.ATT { // in Intel syntax GCC leaves out the size
				return put("")
			}
		}
	case asm.Immediate:
		switch modifier {
		case "", "b", "h", "w", "k", "q", "x", "t", "g":
			return put("")
		case "c", "p":
			return put("c")
		case "a", "P":
			return put(modifier)
		case "n":
			if b.Known {
				return put("n")
			}
		}
	}
	return "", false
}

// plain writes a register of x86 without a modifier: by the size of the value, and by the size of the
// operand's own value where it shares the register of another.
func (e *expander) plain(place int, b asm.Binding, file asm.File) (string, bool) {
	modifier := ""
	switch {
	case file == asm.Vector:
		switch {
		case b.Bits > 512:
			return "", false
		case b.Bits > 256:
			modifier = "g"
		case b.Bits > 128:
			modifier = "t"
		default:
			modifier = "x"
		}
	case b.Bits != e.bound[place].Bits:
		if modifier = map[int]string{8: "b", 16: "w", 32: "k", 64: "q"}[b.Bits]; modifier == "" || file != asm.General {
			return "", false
		}
	}
	return asm.Placeholder(place, modifier), true
}

// afterF: the text so far ends in a word that starts with f, as x87 instructions do.
func (e *expander) afterF() bool {
	s := e.out.String()
	i := len(s)
	for i > 0 && (isLetter(s[i-1]) || s[i-1] >= '0' && s[i-1] <= '9') {
		i--
	}
	return i < len(s) && (s[i] == 'f' || s[i] == 'F')
}

func fileOf(arch asm.Arch, r asm.Reg) asm.File {
	in := func(first asm.Reg, n int) bool { return r >= first && r < first+asm.Reg(n) }
	switch {
	case arch == asm.X8664 && in(x86.RAX, 32), arch == asm.ARM64 && in(arm.X0, 33):
		return asm.General
	case arch == asm.X8664 && in(x86.ZMM0, 32), arch == asm.ARM64 && in(arm.Z0, 32):
		return asm.Vector
	case arch == asm.X8664 && in(x86.K0, 8):
		return asm.Mask
	case arch == asm.X8664 && in(x86.ST0, 8):
		return asm.X87 // or MMX, which no modifier tells apart
	case arch == asm.X8664 && in(x86.TMM0, 8):
		return asm.Tile
	case arch == asm.ARM64 && in(arm.P0, 16):
		return asm.Mask
	}
	return asm.AnyFile
}
