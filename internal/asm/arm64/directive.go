package arm64

import (
	"errors"
	"regexp"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// passed lists the directives that change nothing about what is executed.
var passed = set(`.loc .file .ident .type .size .hidden .local .protected .internal .extern .no_dead_strip
	.subsections_via_symbols .build_version .macosx_version_min .ios_version_min .addrsig .addrsig_sym
	.arch .arch_extension .cpu .variant_pcs .title .comm .lcomm .def .scl .endef .alt_entry .desc
	.data_region .end_data_region .tlsdesccall .aeabi_subsection .aeabi_attribute .zerofill .loh`)

var data = set(`.byte .2byte .4byte .8byte .hword .short .half .word .long .int .quad .xword .dword .octa .ascii
	.asciz .string .zero .space .skip .fill .float .double .single .uleb128 .sleb128
	.secrel32 .secidx .symidx .rva`)

// dataSections are the directives that name a section themselves. None of them is for code.
var dataSections = set(".data .bss .rodata .const .const_data .cstring .literal4 .literal8 .literal16")

// debugging says whether a section is only for debuggers, so that it may name anything.
func (s section) debugging() bool {
	return strings.HasPrefix(s.name, ".debug_") || strings.HasPrefix(s.name, ".debug$") || strings.HasPrefix(s.name, "__DWARF,")
}

type section struct {
	name string
	code bool // may hold instructions
}

func (p *parser) directive(name string, s *scanner) error {
	switch {
	case passed[name], strings.HasPrefix(name, ".cfi_"), strings.HasPrefix(name, ".seh_"), strings.HasPrefix(name, ".cv_"):
		return nil
	case data[name]:
		return p.data(s)
	case dataSections[name]:
		p.enter(section{name: name})
		return nil
	}
	if first := strings.TrimSpace(s.rest); p.source.Target.OS == asm.Windows && strings.HasPrefix(first, "@feat.00") {
		return nil // tells the linker which checks the file was built for
	}
	switch name {
	case ".globl", ".global", ".weak", ".weak_definition", ".private_extern":
		for {
			symbol, err := p.symbolName(s)
			if err != nil {
				return err
			}
			p.program.Global[symbol] = true
			if s.peek() == 0 {
				return nil
			}
			if !s.take(",") {
				return s.unread()
			}
		}
	case ".align", ".p2align", ".balign":
		if _, err := p.constant(s); err != nil {
			return err
		}
		if s.take(",") && s.peek() != ',' && s.peek() != 0 && p.current.code {
			return errors.New("fills the code with something that is not known")
		}
		return nil
	case ".text":
		p.enter(section{strings.TrimSpace(".text " + s.rest), true})
		return nil
	case ".section", ".pushsection":
		if name == ".pushsection" {
			p.stack = append(p.stack, [2]section{p.current, p.previous})
		}
		to, err := sectionOf(s.rest)
		if err != nil {
			return err
		}
		p.enter(to)
		return nil
	case ".subsection":
		p.enter(section{p.current.name + " subsection " + strings.TrimSpace(s.rest), p.current.code})
		return nil
	case ".previous":
		p.current, p.previous = p.previous, p.current
		return nil
	case ".popsection":
		if len(p.stack) == 0 {
			return errors.New("there is no section to go back to")
		}
		last := p.stack[len(p.stack)-1]
		p.stack, p.current, p.previous = p.stack[:len(p.stack)-1], last[0], last[1]
		return nil
	case ".set", ".equ", ".equiv":
		symbol, err := p.symbolName(s)
		if err != nil {
			return err
		}
		if !s.take(",") {
			return s.unread()
		}
		return p.assign(symbol, s)
	case ".unreq":
		delete(p.aliases, strings.ToLower(s.word()))
		return s.end()
	case ".inst":
		return errors.New("an instruction written as a number")
	}
	return errors.New("the directive is not known")
}

func (s *scanner) end() error {
	if s.peek() != 0 {
		return s.unread()
	}
	return nil
}

func (p *parser) assign(symbol string, s *scanner) error {
	word := strings.ToLower(symbol)
	_, isRegister := p.register(symbol)
	_, isLabel := p.program.Labels[symbol]
	switch {
	case symbol == ".":
		return errors.New("moves the place where instructions are put")
	case isRegister || conditions[word] != "" || patterns[word] || shifts[word] || extends[word]:
		return errors.New("a constant with the name of something else")
	case p.mentioned[symbol] || isLabel || p.elsewhere[symbol]:
		return errors.New("a constant that is set after its name was used")
	}
	if _, known := p.constants[symbol]; p.current.debugging() && !known {
		p.opaque[symbol] = true
		return nil
	}
	n, err := p.constant(s)
	if err != nil {
		return err
	}
	delete(p.opaque, symbol)
	p.constants[symbol] = n
	return s.end()
}

// enter goes to another section. The first one with code is where the instructions are.
func (p *parser) enter(to section) {
	if to.code && !p.started && len(p.stack) == 0 {
		p.home = to
	}
	p.previous, p.current = p.current, to
}

var executed = regexp.MustCompile(`^(?:\.text|\.init|\.fini|\.plt)(?:\.|$)`)

func sectionOf(text string) (section, error) {
	name, rest, _ := strings.Cut(text, ",")
	name = strings.Trim(strings.TrimSpace(name), `"`)
	if name == "" || strings.ContainsAny(name, "\"\u27e8") {
		return section{}, errors.New("a section without a name")
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(name, "__") && rest != "" && rest[0] != '"' { // segment, section, type, attributes
		second, attributes, _ := strings.Cut(rest, ",")
		second = strings.TrimSpace(second)
		code := name == "__TEXT" && (strings.HasPrefix(second, "__text") || strings.HasPrefix(second, "__stub")) ||
			strings.Contains(attributes, "instructions")
		return section{name + "," + second, code}, nil
	}
	if rest == "" {
		return section{name, executed.MatchString(name)}, nil
	}
	flags, found := strings.CutPrefix(rest, `"`)
	flags, _, closed := strings.Cut(flags, `"`)
	if !found || !closed {
		return section{}, errors.New("a section whose flags cannot be read")
	}
	return section{name, strings.Contains(flags, "x") || executed.MatchString(name)}, nil
}

var dataNumber = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]+|[0-9]+[fb]|[0-9]*\.?[0-9]+(?:[eE][-+]?[0-9]+)?)`)

// data reads what is put into a section that is not executed. It may name no code: a table of places in
// the code, or of functions, is an instruction to somebody else to go there.
func (p *parser) data(s *scanner) error {
	if p.current.code {
		return errors.New("data between instructions, which may be an instruction itself")
	}
	if p.current.debugging() {
		return nil
	}
	for s.peek() != 0 {
		if s.rest[0] == '"' {
			end := 1
			for end < len(s.rest) && s.rest[end] != '"' {
				if s.rest[end] == '\\' {
					end++
				}
				end++
			}
			s.rest = s.rest[min(end+1, len(s.rest)):]
			continue
		}
		if s.rest[0] == '\'' {
			if _, err := character(s); err != nil {
				return err
			}
			continue
		}
		if text := dataNumber.FindString(s.rest); text != "" {
			s.rest = s.rest[len(text):]
			if last := text[len(text)-1]; (last == 'f' || last == 'b') && !strings.HasPrefix(strings.ToLower(text), "0x") {
				if s.rest != "" && (letter(s.rest[0]) || digit(s.rest[0])) {
					return s.unread()
				}
				name, err := p.numbered(text[:len(text)-1], last == 'f')
				if err != nil {
					return err
				}
				p.named = append(p.named, reference{p.now, name})
			} else if s.rest != "" && letter(s.rest[0]) {
				return s.unread()
			}
			continue
		}
		if name := s.word(); name != "" {
			if p.current.name == ".rdata$.refptr."+name {
				continue // the place that holds the address of a variable of another file
			}
			if _, ok := p.constants[name]; !ok && name != "." {
				p.mentioned[name] = true
				p.named = append(p.named, reference{p.now, name})
			}
			continue
		}
		if n, _, rest, ok := asm.CutPlaceholder(s.rest); ok {
			b, err := p.binding(n)
			if err != nil {
				return err
			}
			if b.Class != asm.Immediate || !b.Known {
				return errors.New("data made from an operand that is not a known number")
			}
			s.rest = rest
			continue
		}
		if !strings.ContainsRune(",+-*/%()<>|&^~!=", rune(s.rest[0])) {
			return s.unread()
		}
		s.rest = s.rest[1:]
	}
	return nil
}
