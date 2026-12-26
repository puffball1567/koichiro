package template

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

var record = flag.Bool("record", false, "run gcc and clang and rewrite their output in testdata")

// A compiler is a way to turn C into assembly. Its output for every statement is in testdata/NAME.txt.
type compiler struct {
	name    string
	target  asm.Target
	dialect asm.Dialect
	command []string
}

var (
	x86Linux = asm.Target{Arch: asm.X8664, OS: asm.Linux}
	armLinux = asm.Target{Arch: asm.ARM64, OS: asm.Linux}

	compilers = []compiler{
		{"gcc-att", x86Linux, asm.ATT, []string{"gcc", "-mavx512f"}},
		{"gcc-intel", x86Linux, asm.Intel, []string{"gcc", "-mavx512f", "-masm=intel"}},
		{"clang-att", x86Linux, asm.ATT, []string{"clang", "--target=x86_64-linux-gnu", "-no-integrated-as", "-mavx512f"}},
		{"clang-intel", x86Linux, asm.Intel, []string{"clang", "--target=x86_64-linux-gnu", "-no-integrated-as", "-mavx512f", "-masm=intel"}},
		{"clang-arm64", armLinux, asm.GNU, []string{"clang", "--target=aarch64-linux-gnu", "-no-integrated-as"}},
	}
)

type operand struct{ name, constraint, expr string }

type statement struct {
	arch     asm.Arch // only for this one; 0 for both
	template string
	basic    bool
	outputs  []operand
	inputs   []operand
	labels   []string
	clobbers []string
}

// The names an expression can use, and the size of each.
const declarations = "extern int g; int f(char c, short s, int i, int j, long long l, double d, float e, int *p, long long *q, char *b, short *h)"

func sizeOf(expr string) (bits int, float bool) {
	switch expr {
	case "c", "*b":
		return 8, false
	case "s", "*h":
		return 16, false
	case "l", "*q", "q[1]", "&g", "p":
		return 64, false
	case "d":
		return 64, true
	case "e":
		return 32, true
	}
	return 32, false
}

func (s statement) fits(arch asm.Arch) bool { return s.arch == 0 || s.arch == arch }

func quote(s string) string {
	return `"` + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t").Replace(s) + `"`
}

func (s statement) c() string {
	list := func(operands []operand) string {
		var parts []string
		for _, o := range operands {
			part := quote(o.constraint) + "(" + o.expr + ")"
			if o.name != "" {
				part = "[" + o.name + "]" + part
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, ", ")
	}
	var b strings.Builder
	b.WriteString(declarations + " { __asm__ ")
	if len(s.labels) > 0 {
		b.WriteString("goto")
	} else {
		b.WriteString("volatile")
	}
	b.WriteString("(" + quote("BEGIN["+s.template+"]END"))
	if !s.basic {
		var clobbers []string
		for _, name := range s.clobbers {
			clobbers = append(clobbers, quote(name))
		}
		fmt.Fprintf(&b, " : %s : %s : %s", list(s.outputs), list(s.inputs), strings.Join(clobbers, ", "))
		if len(s.labels) > 0 {
			b.WriteString(" : " + strings.Join(s.labels, ", "))
		}
	}
	b.WriteString(");")
	for i, label := range s.labels {
		fmt.Fprintf(&b, " return %d; %s:", i, label)
	}
	b.WriteString(" return i + j + (int)l; }\n")
	return b.String()
}

const rejected = "rejected"

func (c compiler) run(source string) (string, error) {
	cmd := exec.Command(c.command[0], append(c.command[1:len(c.command):len(c.command)], "-w", "-O1", "-fno-pic", "-x", "c", "-S", "-o", "-", "-")...)
	cmd.Stdin = strings.NewReader(source)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return rejected, nil
	}
	if err != nil {
		return "", err
	}
	_, text, found := strings.Cut(string(out), "BEGIN[")
	text, _, ended := strings.Cut(text, "]END")
	if !found || !ended { // gcc takes %[n without an end for the rest of the template
		return rejected, nil
	}
	return text, nil
}

// results gives the output of a compiler for each statement: from testdata, or from the compiler itself.
func results(t *testing.T, set string, c compiler, statements []statement) map[string]string {
	t.Helper()
	statements = slices.DeleteFunc(slices.Clone(statements), func(s statement) bool { return !s.fits(c.target.Arch) })
	path := filepath.Join("testdata", set+"-"+c.name+".txt")
	if *record {
		var b strings.Builder
		b.WriteString("Each statement, and what the compiler makes of its template.\n")
		done := map[string]bool{}
		for _, s := range statements {
			source := s.c()
			if done[source] {
				t.Fatalf("twice: %s", source)
			}
			done[source] = true
			text, err := c.run(source)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString("----\n" + strings.TrimPrefix(source, declarations) + "=>\n" + text + "\n")
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, part := range strings.Split(string(data), "----\n")[1:] {
		source, text, ok := strings.Cut(part, "=>\n")
		if !ok {
			t.Fatalf("%s: %q", path, part)
		}
		m[declarations+source] = strings.TrimSuffix(text, "\n")
	}
	for _, s := range statements {
		if _, ok := m[s.c()]; !ok {
			t.Fatalf("%s has no result for %s", path, s.c())
		}
	}
	if len(m) != len(statements) {
		t.Errorf("%s has %d results for %d statements", path, len(m), len(statements))
	}
	return m
}

// expand gives a Source for each combination of places that the constraints allow, and shows
// the operands to visit.
func (s statement) expand(target asm.Target, dialect asm.Dialect, visit func(outputs, inputs []Operand)) ([]asm.Source, error) {
	if s.basic {
		source, err := Basic(s.template, target, dialect, 1)
		return []asm.Source{source}, err
	}
	if _, err := ParseClobbers(target, s.clobbers, fakeLookup(target.Arch)); err != nil {
		return nil, err
	}
	var outputs, inputs, labels []Operand
	var choices [][]Choice
	for i, o := range append(append([]operand(nil), s.outputs...), s.inputs...) {
		output := i < len(s.outputs)
		c, err := ParseConstraint(target, o.constraint, output, fakeLookup(target.Arch))
		if err != nil {
			return nil, err
		}
		result := Operand{Name: o.name, InOut: c.InOut, Flag: c.Flag != ""}
		result.Binding.Bits, result.Float = sizeOf(o.expr)
		if output {
			outputs = append(outputs, result)
		} else {
			inputs = append(inputs, result)
		}
		if c.Flag != "" {
			c.Choices = []Choice{{}}
		}
		choices = append(choices, c.Choices)
	}
	for _, name := range s.labels {
		labels = append(labels, Operand{Name: name, Binding: asm.Binding{Class: asm.JumpLabel}})
	}

	var sources []asm.Source
	var problem error
	var choose func(i int)
	choose = func(i int) {
		if i == len(choices) {
			source, err := ExpandOperands(s.template, target, dialect, outputs, inputs, labels, 1)
			sources = append(sources, source)
			if visit != nil {
				visit(outputs, inputs)
			}
			if err != nil {
				problem = err
			}
			return
		}
		o := (*Operand)(nil)
		expr := ""
		if i < len(outputs) {
			o, expr = &outputs[i], s.outputs[i].expr
		} else {
			o, expr = &inputs[i-len(outputs)], s.inputs[i-len(outputs)].expr
		}
		for _, choice := range choices[i] {
			if choice.MatchName != "" {
				for n, output := range outputs {
					if output.Name == choice.MatchName {
						choice.Match = 1 + n
					}
				}
				if choice.Match == 0 {
					problem = errors.New("no output of this name")
					return
				}
			}
			o.Binding.Class, o.Binding.File, o.Binding.Reg = choice.Class, choice.File, choice.Reg
			o.Address, o.Early = choice.Address, choice.Early
			if o.Match = choice.Match; o.Match > 0 && o.Match <= len(outputs) {
				to := outputs[o.Match-1]
				o.Binding.Class, o.Binding.File, o.Binding.Reg = to.Binding.Class, to.Binding.File, to.Binding.Reg
			}
			value, err := strconv.ParseInt(expr, 0, 64)
			o.Binding.Known, o.Binding.Value = false, 0
			if choice.Class == asm.Immediate {
				o.Binding.Known, o.Binding.Value = err == nil, value
			}
			choose(i + 1)
		}
	}
	choose(0)
	if problem != nil {
		return nil, problem
	}
	return sources, nil
}

// fakeLookup knows the registers the tests name.
func fakeLookup(arch asm.Arch) Lookup {
	return func(name string) (asm.RegUse, bool) {
		if arch == asm.ARM64 {
			if name == "sp" {
				return asm.RegUse{Reg: arm.SP, Bits: 64}, true
			}
			if len(name) < 2 {
				return asm.RegUse{}, false
			}
			n, err := strconv.Atoi(name[1:])
			if err != nil || n < 0 || n > 31 {
				return asm.RegUse{}, false
			}
			switch bits := map[byte]int{'b': 8, 'h': 16, 's': 32, 'd': 64, 'q': 128, 'v': 128, 'z': 2048}[name[0]]; {
			case bits > 0:
				return asm.RegUse{Reg: arm.Z0 + asm.Reg(n), Bits: bits}, true
			case name[0] == 'x' && n < 31:
				return asm.RegUse{Reg: arm.X0 + asm.Reg(n), Bits: 64}, true
			case name[0] == 'w' && n < 31:
				return asm.RegUse{Reg: arm.X0 + asm.Reg(n), Bits: 32}, true
			case name[0] == 'p' && n < 16:
				return asm.RegUse{Reg: arm.P0 + asm.Reg(n), Bits: 256}, true
			}
			return asm.RegUse{}, false
		}
		for i, letters := range []string{"a", "c", "d", "b", "sp", "bp", "si", "di"} {
			r := x86.RAX + asm.Reg(i)
			full, low := letters, letters+"l"
			if len(letters) == 1 {
				full += "x"
				if name == letters+"h" {
					return asm.RegUse{Reg: r, Low: 8, Bits: 8}, true
				}
			}
			for form, bits := range map[string]int{"r" + full: 64, "e" + full: 32, full: 16, low: 8} {
				if name == form {
					return asm.RegUse{Reg: r, Bits: bits}, true
				}
			}
		}
		for _, f := range []struct {
			prefix, suffix string
			first          asm.Reg
			n, bits        int
		}{
			{"r", "", x86.R8 - 8, 32, 64}, {"r", "d", x86.R8 - 8, 32, 32}, {"r", "w", x86.R8 - 8, 32, 16}, {"r", "b", x86.R8 - 8, 32, 8},
			{"xmm", "", x86.ZMM0, 32, 128}, {"ymm", "", x86.ZMM0, 32, 256}, {"zmm", "", x86.ZMM0, 32, 512},
			{"k", "", x86.K0, 8, 64}, {"mm", "", x86.ST0, 8, 64}, {"st(", ")", x86.ST0, 8, 80},
		} {
			number, ok := strings.CutPrefix(name, f.prefix)
			number, ends := strings.CutSuffix(number, f.suffix)
			n, err := strconv.Atoi(number)
			if ok && ends && err == nil && n >= 0 && n < f.n && (f.prefix != "r" || n >= 8) {
				return asm.RegUse{Reg: f.first + asm.Reg(n), Bits: f.bits}, true
			}
		}
		if name == "st" {
			return asm.RegUse{Reg: x86.ST0, Bits: 80}, true
		}
		return asm.RegUse{}, false
	}
}

func withoutEmptyLines(s string) string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimLeft(line, " \t"); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// matches compares the text of a compiler with a Source whose Placeholders stand for what the compiler
// chose: each has to be an operand of the right kind and size, and the same place every time.
func matches(source asm.Source, unique string, text string) error {
	// clang keeps the line ends of alternatives left out.
	source.Text, text = withoutEmptyLines(source.Text), withoutEmptyLines(text)
	lookup := fakeLookup(source.Target.Arch)
	arm64, att := source.Target.Arch == asm.ARM64, source.Dialect == asm.ATT
	type place struct {
		n        int
		modifier string
	}
	var pattern strings.Builder
	var places []place
	literal := func(s string) {
		s = regexp.QuoteMeta(s)
		if unique != "" {
			s = strings.ReplaceAll(s, unique, `\d+`)
		}
		pattern.WriteString(s)
	}
	pattern.WriteString(`(?s)^`)
	for s := source.Text; s != ""; {
		i := strings.Index(s, asm.Placeholder(0, "")[:3])
		if i < 0 {
			literal(s)
			break
		}
		literal(s[:i])
		n, modifier, rest, ok := asm.CutPlaceholder(s[i:])
		if !ok {
			return errors.New("not a placeholder: " + s[i:])
		}
		s = rest
		b := source.Bound[n]
		places = append(places, place{n, modifier})
		value := `[\w.]+`
		if b.Known {
			value = strconv.FormatInt(b.Value, 10)
			if modifier == "n" {
				value = strconv.FormatInt(-b.Value, 10)
			}
		} else if modifier == "n" {
			value = "-" + value
		}
		p := ""
		switch {
		case b.Class == asm.JumpLabel:
			p = `\.L\w+`
		case b.Class == asm.InRegister && att && modifier != "V":
			p = `%[a-z0-9()]+`
		case b.Class == asm.InRegister:
			p = `[a-z0-9()]+`
		case b.Class == asm.InMemory && arm64:
			p = `\[[^\]]+\]`
		case b.Class == asm.InMemory && att:
			p = `[\w.+-]*\([^)]+\)`
		case b.Class == asm.InMemory:
			p = `(?:[A-Z]+ PTR )?[\w.+-]*\[[^\]]+\]`
		case modifier == "a":
			p = `(?:ds:)?` + value + `(?:\(%rip\)|\[rip\])?`
		case modifier == "P":
			p = value + `(?:@PLT)?`
		case modifier == "c" || modifier == "n" || arm64:
			p = value
		case att:
			p = `\$` + value
		default:
			p = `(?:OFFSET FLAT:|offset )?` + value
		}
		pattern.WriteString("(" + p + ")")
	}
	pattern.WriteString("$")
	m := regexp.MustCompile(pattern.String()).FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("%q is not %s", text, pattern.String())
	}
	texts, regs := map[place]string{}, map[int]asm.Reg{}
	for i, got := range m[1:] {
		at := places[i]
		if before, ok := texts[at]; ok && before != got {
			return fmt.Errorf("operand %d is %s and %s", at.n, before, got)
		}
		texts[at] = got
		b := source.Bound[at.n]
		if b.Class != asm.InRegister {
			continue
		}
		use, ok := lookup(strings.TrimPrefix(got, "%"))
		if !ok {
			return fmt.Errorf("no register %q", got)
		}
		if before, ok := regs[at.n]; ok && before != use.Reg || b.Reg != asm.NoReg && b.Reg != use.Reg {
			return fmt.Errorf("operand %d is in %s, and not", at.n, got)
		}
		regs[at.n] = use.Reg
		want, low := b.Bits, 0
		switch at.modifier {
		case "":
			if arm64 {
				want = 64
				if fileOf(asm.ARM64, use.Reg) == asm.Vector {
					want = 128
				}
			} else if f := fileOf(asm.X8664, use.Reg); f != asm.General {
				if f == asm.Vector {
					return errors.New("a vector register without a size")
				}
				want = use.Bits
			}
		case "h":
			want, low = 8, 8
			if arm64 {
				want, low = 16, 0
			}
		default:
			sizes := map[string]int{"b": 8, "w": 16, "k": 32, "q": 64, "V": 64, "x": 128, "t": 256, "g": 512}
			if arm64 {
				sizes = map[string]int{"b": 8, "s": 32, "w": 32, "d": 64, "x": 64, "q": 128, "z": 2048}
			}
			want = sizes[at.modifier]
		}
		if use.Bits != want || use.Low != low {
			return fmt.Errorf("operand %d with %q is %s", at.n, at.modifier, got)
		}
	}
	return nil
}

func (s statement) String() string {
	return strings.TrimSpace(strings.TrimPrefix(s.c(), declarations))
}

// compare checks each statement with each compiler. What a compiler accepts has to be read as it reads
// it, unless refused says that it is an error here; what all compilers of a dialect reject has to be an
// error, unless newer says that only later versions of them know it.
func compare(t *testing.T, set string, statements []statement, refused, newer func(compiler, statement) bool) {
	accepted, equal, refusals := map[asm.Dialect]map[string]bool{}, 0, 0
	for _, c := range compilers {
		if accepted[c.dialect] == nil {
			accepted[c.dialect] = map[string]bool{}
		}
		results := results(t, set, c, statements)
		for _, s := range statements {
			if !s.fits(c.target.Arch) {
				continue
			}
			text := results[s.c()]
			if text == rejected {
				continue
			}
			accepted[c.dialect][s.c()] = true
			sources, err := s.expand(c.target, c.dialect, nil)
			if refused(c, s) {
				refusals++
				if err == nil {
					t.Errorf("%s: %s: expected an error", c.name, s)
				}
				continue
			}
			unique := ""
			if strings.Contains(s.template, "%=") {
				unique = "1000"
				if strings.Contains(s.template, unique) {
					unique = "1001"
				}
			}
			for _, source := range sources {
				if err = matches(source, unique, text); err == nil {
					break
				}
			}
			if err != nil {
				t.Errorf("%s: %s: %v", c.name, s, err)
				continue
			}
			equal++
		}
	}
	rejections := 0
	for dialect, accepted := range accepted {
		target := x86Linux
		if dialect == asm.GNU {
			target = armLinux
		}
		for _, s := range statements {
			if !s.fits(target.Arch) || accepted[s.c()] || newer(compiler{target: target, dialect: dialect}, s) {
				continue
			}
			rejections++
			if _, err := s.expand(target, dialect, nil); err == nil {
				t.Errorf("dialect %d: %s: no compiler accepts it", dialect, s)
			}
		}
	}
	t.Logf("%d statements: %d results equal, %d refused on purpose, %d rejected by all", len(statements), equal, refusals, rejections)
}
