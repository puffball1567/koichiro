package x86

import (
	"errors"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// section is a part of the object file. The one the text begins in has no name.
type section struct {
	name string
	code bool
	free bool // nothing that runs reads it
}

// sections follows where the assembler puts what it reads.
type sections struct {
	current, previous section
	stack             [][2]section
	home              section // where the instructions are
	entered           bool    // home is known
	left              bool    // back in the section of the beginning, after instructions elsewhere
}

// enter says that there is an instruction or a label at this place. All of them have to be in one section:
// what stands in another one is not run after what stands before it in the text.
func (s *sections) enter() error {
	if !s.entered {
		s.home, s.entered = s.current, true
	}
	if s.home.name != s.current.name {
		return errors.New("instructions in more than one section")
	}
	return nil
}

func (s *sections) set(to section) {
	s.previous, s.current = s.current, to
	s.arrived()
}

func (s *sections) arrived() {
	if s.entered && s.home.name != "" && s.current.name == "" {
		s.left = true
	}
}

func (s *sections) finish() error {
	switch {
	case len(s.stack) > 0:
		return errors.New(".pushsection without .popsection")
	case s.left:
		return errors.New("instructions in another section than the surrounding code")
	case s.entered && s.home.name == "" && s.current.name != "", !s.entered && !s.current.code:
		return errors.New("the text ends in another section than it began")
	}
	return nil
}

// sectionOf reads the arguments of .section.
func sectionOf(args string) (section, error) {
	parts, ok := splitOperands(args)
	if !ok || len(parts) == 0 {
		return section{}, errors.New("section that cannot be read")
	}
	name := strings.Trim(parts[0], `"`)
	s := section{name: name}
	if strings.HasPrefix(name, "__") && len(parts) > 1 && strings.HasPrefix(parts[1], "__") { // Mach-O
		s.name = name + "," + parts[1]
		s.code = parts[1] == "__text" || strings.Contains(args, "pure_instructions") || strings.Contains(args, "some_instructions")
	} else {
		s.code = name == ".text" || strings.HasPrefix(name, ".text.") || strings.HasPrefix(name, ".text$")
		if len(parts) > 1 && strings.HasPrefix(parts[1], `"`) {
			s.code = s.code || strings.Contains(parts[1], "x")
		}
	}
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.$-") != "" {
		return s, errors.New("section that cannot be read")
	}
	for _, p := range []string{".init", ".fini", ".preinit", ".ctors", ".dtors", ".CRT", "__DATA,__mod_", "__DATA_CONST,__mod_",
		"__TEXT,__init_offsets"} {
		if strings.HasPrefix(s.name, p) {
			return s, errors.New("section that runs before or after main")
		}
	}
	for _, p := range []string{".eh_frame", ".debug_", ".note", ".comment", ".smp_locks", ".discard.", ".gnu.", "__DWARF,"} {
		if strings.HasPrefix(s.name, p) && !s.code {
			s.free = true
		}
	}
	return s, nil
}

// plain are the sections that have a directive of their own.
var plain = map[string]section{
	".text": {name: ".text", code: true}, ".data": {name: ".data"}, ".bss": {name: ".bss"},
	".const": {name: ".const"}, ".cstring": {name: ".cstring"}, ".literal4": {name: ".literal4"},
	".literal8": {name: ".literal8"}, ".literal16": {name: ".literal16"},
}

// without are the directives that change nothing of what runs. Those that start with .cfi_ and .seh_ belong to them.
var without = set(`.loc .file .ident .size .hidden .protected .internal .local .private_extern .extern
	.addrsig .addrsig_sym .subsections_via_symbols .build_version .macosx_version_min .no_dead_strip
	.def .scl .endef .code64 .nops .line .loc_mark_labels .version .lto_discard`)

var padding = set(".align .balign .balignw .balignl .p2align .p2alignw .p2alignl")

var values = set(`.byte .2byte .4byte .8byte .short .hword .value .word .long .int .quad .octa .uleb128 .sleb128
	.skip .space .zero .fill .org .float .single .double .tfloat .ascii .asciz .string`)

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var errBytes = errors.New("bytes among the instructions, whose meaning is not visible")

// statement reads everything that is not a label nor a block.
func (r *reader1) statement(s statement, word, rest string) error {
	if r.src.Dialect == asm.MASM {
		if done, err := r.microsoft(s.text, word, rest); done || err != nil {
			return err
		}
		return r.instruction(s.text)
	}
	if strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") && word != "" {
		return r.assign(s.text[:len(word)], rest[1:])
	}
	if !strings.HasPrefix(word, ".") {
		if err := r.checkPlaces(s.text); err != nil {
			return err
		}
		return r.instruction(s.text)
	}
	if len(r.prefixes) > 0 {
		return errors.New("directive between a prefix and its instruction")
	}
	sec := &r.sections
	switch {
	case without[word], strings.HasPrefix(word, ".cfi_"), strings.HasPrefix(word, ".seh_"):
		return nil
	case padding[word]:
		return r.pad(rest)
	case values[word]:
		if sec.current.code {
			return errBytes
		}
		return r.data(word, rest)
	case word == ".type":
		if strings.Contains(strings.ToLower(rest), "indirect") {
			return errors.New("function that is chosen when the program is loaded")
		}
		return nil
	case word == ".globl", word == ".global", word == ".weak":
		return r.global(rest)
	case word == ".comm", word == ".lcomm":
		name, _, _ := strings.Cut(rest, ",")
		return r.reserve(strings.TrimSpace(name))
	case word == ".set", word == ".equ", word == ".equiv":
		name, v, ok := strings.Cut(rest, ",")
		if !ok {
			return errors.New("value missing")
		}
		return r.assign(strings.TrimSpace(name), v)
	case word == ".section", word == ".pushsection":
		to, err := sectionOf(rest)
		if err != nil {
			return err
		}
		if word == ".pushsection" {
			if len(sec.stack) > maxNesting {
				return errors.New("nested too deeply")
			}
			sec.stack = append(sec.stack, [2]section{sec.current, sec.previous})
		}
		sec.set(to)
		return nil
	case word == ".popsection":
		if len(sec.stack) == 0 {
			return errors.New(".popsection without .pushsection")
		}
		top := sec.stack[len(sec.stack)-1]
		sec.stack = sec.stack[:len(sec.stack)-1]
		sec.current, sec.previous = top[0], top[1]
		sec.arrived()
		return nil
	case word == ".previous":
		sec.set(sec.previous)
		return nil
	case word == ".subsection", plain[word].name != "":
		to := plain[word]
		if word == ".subsection" {
			to = sec.current
			to.name, _, _ = strings.Cut(to.name, "#")
		}
		if rest != "" {
			n, err := r.constant(rest)
			if err != nil {
				return err
			}
			if n != 0 {
				to.name += "#" + itoa(int(n))
			}
		}
		sec.set(to)
		return nil
	case word == ".intel_syntax", word == ".att_syntax":
		return r.syntax(word, strings.ToLower(rest))
	}
	return errors.New("directive that is not supported")
}

func (r *reader1) syntax(word, how string) error {
	switch {
	case word == ".intel_syntax" && how == "noprefix":
		r.dialect, r.percent = asm.Intel, false
	case word == ".intel_syntax" && (how == "" || how == "prefix"):
		r.dialect, r.percent = asm.Intel, true
	case word == ".att_syntax" && (how == "" || how == "prefix"):
		r.dialect, r.percent = asm.ATT, false
	default:
		return errors.New("syntax that is not supported")
	}
	return nil
}

// checkPlaces refuses operands that the compiler writes in another syntax than the one in force.
func (r *reader1) checkPlaces(s string) error {
	if r.dialect == r.src.Dialect && !r.percent {
		return nil
	}
	for {
		i := strings.Index(s, "\u27e8")
		if i < 0 {
			return nil
		}
		p, rest, ok := cutPlace(s[i:])
		if !ok {
			return errors.New("operand of the compiler that cannot be read")
		}
		if p.kind == 'm' || p.kind == 'r' && r.src.Dialect != asm.ATT {
			return errors.New("operand that the compiler writes in the other syntax")
		}
		s = rest
	}
}

// assign gives a name a number. A name that was used before is refused: the assemblers go back to it.
func (r *reader1) assign(name, v string) error {
	if name == "" || strings.ContainsAny(name, "\u27e8@\" ") || isDigit(name[0]) || name == "." {
		return errors.New("name that cannot be given a value")
	}
	if _, isLabel := r.labels[name]; isLabel || r.used[name] || r.program.Global[name] {
		return errors.New("name with two meanings")
	}
	if _, isReg := names[strings.ToLower(name)]; isReg || reserved(name) {
		return errors.New("value for a word of the assembler")
	}
	n, err := r.eval(v)
	if err != nil {
		return err
	}
	if !n.constant() || n.truth {
		return errors.New("name for something that is no number")
	}
	r.consts[name] = n.c
	return nil
}

func reserved(name string) bool {
	_, ok := words[strings.ToLower(name)]
	return ok
}

func (r *reader1) global(list string) error {
	for _, name := range strings.Split(list, ",") {
		name = strings.Trim(strings.TrimSpace(name), `"`)
		if _, isConst := r.consts[name]; name == "" || isConst || strings.Contains(name, "\u27e8") {
			return errors.New("name that cannot be read")
		}
		r.program.Global[name] = true
	}
	return nil
}

// reserve is for a name of data that is somewhere else.
func (r *reader1) reserve(name string) error {
	if _, isConst := r.consts[name]; isConst || name == "" {
		return errors.New("name with two meanings")
	}
	if _, isLabel := r.labels[name]; isLabel {
		return errors.New("label that is there twice")
	}
	r.labels[name] = section{name: ".bss"}
	return nil
}

// pad reads the arguments of .align and the like. Without a value the assembler fills with instructions that do nothing.
func (r *reader1) pad(rest string) error {
	args := strings.Split(rest, ",")
	if len(args) < 2 || strings.TrimSpace(args[1]) == "" || !r.sections.current.code {
		return nil
	}
	if n, err := r.constant(args[1]); err != nil || n != 0x90 {
		return errBytes
	}
	return nil
}

// data looks at what is put into another section. An address of code there is a way to run it or to change it
// that nobody sees here, as in the tables of alternatives and exceptions of a kernel.
func (r *reader1) data(word, rest string) error {
	if r.sections.current.code {
		return errBytes
	}
	rest, isText := withoutStrings(rest)
	switch word {
	case ".ascii", ".asciz", ".string":
		if strings.Trim(rest, ", ") != "" {
			return errors.New("string that cannot be read")
		}
		return nil
	case ".float", ".single", ".double", ".tfloat":
		if strings.Trim(rest, "0123456789abcdefABCDEFxXpPinINtTyY+-., ") != "" {
			return errors.New("number that cannot be read")
		}
		return nil
	}
	if isText {
		return errors.New("string as a number")
	}
	parts, ok := splitOperands(rest)
	if !ok {
		return errors.New("brackets that do not match")
	}
	for _, p := range parts {
		toks, err := r.tokens(p)
		if err != nil {
			return err
		}
		for _, t := range toks {
			switch {
			case t.kind == tokReg, t.kind == tokPlace && !r.sections.current.free:
				return errors.New("data that holds an operand")
			case t.kind == tokName && t.text != ".":
				r.refer(t.text)
			}
		}
	}
	return nil
}

func (r *reader1) refer(name string) {
	name, _, _ = strings.Cut(name, "@")
	if _, isConst := r.consts[name]; isConst {
		return
	}
	r.used[name] = true
	if !r.sections.current.free {
		r.foreign = append(r.foreign, target{name, r.now})
	}
}

func withoutStrings(s string) (rest string, found bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '"' {
			b.WriteByte(s[i])
			continue
		}
		found = true
		for i++; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' {
				i++
			}
		}
	}
	return b.String(), found
}

var masmValues = set(`db dw dd dq dt df byte word dword fword qword tbyte oword sbyte sword sdword sqword
	real4 real8 real10 xmmword ymmword mmword`)

// microsoft reads the directives of Microsoft that are more than an instruction.
func (r *reader1) microsoft(s, word, rest string) (done bool, err error) {
	second, after := cutWord(rest)
	code := r.sections.current.code
	fail := func(reason string) (bool, error) { return true, errors.New(reason) }
	switch {
	case len(r.prefixes) > 0 && (strings.HasPrefix(word, ".") || second == "proc" || second == "endp"):
		return fail("directive between a prefix and its instruction")
	case word == "_emit", masmValues[word] && code:
		return true, errBytes
	case word == "align", word == "even":
		return true, nil
	case word == "public":
		return true, r.global(rest)
	case word == "extern", word == "extrn", word == "externdef", word == "end" && rest == "":
		return true, nil
	case word == ".code":
		r.sections.set(plain[".text"])
		return rest == "", errorIf(rest != "", "section that cannot be read")
	case word == ".data", word == ".const", word == ".data?":
		r.sections.set(section{name: word})
		return true, nil
	case word == ".allocstack", word == ".pushreg", word == ".savereg", word == ".savexmm128", word == ".setframe",
		word == ".endprolog", word == ".pushframe":
		return true, nil
	case strings.HasPrefix(word, "."):
		return fail("directive that is not supported")
	case second == "proc":
		for _, how := range strings.Fields(strings.ToLower(after)) {
			if how != "frame" && how != "public" && how != "private" && how != "near" {
				return fail("procedure that is more than a label")
			}
		}
		if !code {
			return fail("procedure in a section of data")
		}
		return true, r.label(s[:len(word)], !strings.Contains(strings.ToLower(after), "private"))
	case second == "endp" && after == "":
		return true, nil
	case !code:
		values := after
		if masmValues[word] {
			values = rest
		} else if masmValues[second] {
			if err := r.label(s[:len(word)], false); err != nil {
				return true, err
			}
		} else {
			return false, nil
		}
		values = masmStrings(values)
		for _, w := range strings.FieldsFunc(values, func(c rune) bool { return c > 0x7f || !isWord(byte(c)) }) {
			if l := strings.ToLower(w); !isDigit(w[0]) && l != "?" && l != "dup" && l != "ptr" {
				r.refer(w)
			}
		}
		return true, errorIf(strings.Contains(values, "\u27e8"), "data that holds an operand")
	}
	return false, nil
}

func masmStrings(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c == '"' || c == '\'' {
			for i++; i < len(s) && s[i] != c; i++ {
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func errorIf(bad bool, reason string) error {
	if bad {
		return errors.New(reason)
	}
	return nil
}
