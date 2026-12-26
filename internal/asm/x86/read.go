// Package x86 reads the text of assembly for x86-64: that of the GNU assembler and LLVM in both of its
// syntaxes, and that of Microsoft.
//
// # What a Table is given
//
// The mnemonic is in lower case and as written. In AT&T syntax the suffix is still there, and so are
// the names that it uses for other instructions than the manual, such as fsub with st(i) as the
// destination, and movsbl.
//
// The operands are those of the manual, the destination first. A rounding word such as rn-sae is an
// OperandOther after the last register, and dfv=of,cf of APX one before all others. The operand of a jump
// or a call is an OperandTarget. In AT&T syntax memory has no size.
//
// A symbol relative to rip has the symbol alone. Mem.Unknown is true for addresses of 32 bits and for those
// made from a vector; Base, Index and Scale are filled all the same, for the registers that are read.
//
// A register that the compiler has yet to choose has the bits that are written; its Binding says what kind of
// register it is. Operands that share a place are all read as the one that Binding.Same leads to.
//
// A number that is not known is the Symbol asm.Placeholder(n, ""), or asm.Placeholder(n, "n") for its negative.
//
// The prefixes include vex, evex, nf and the like that are written in braces, and fs or gs written as a
// prefix, which are in the address too where an operand has one.
//
// Numeric labels get names that cannot be written, such as 1#2 for the second label 1.
package x86

import (
	"errors"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

type reader struct{ table asm.Table }

// New returns a Reader that takes the meaning of the instructions from table.
func New(table asm.Table) asm.Reader { return &reader{table} }

// The limits keep a short text from becoming an endless one through .rept.
const (
	maxText       = 16 << 20
	maxStatements = 1 << 17
	maxNesting    = 50
	maxScanned    = 1 << 24
)

// reader1 reads one Source.
type reader1 struct {
	table   asm.Table
	src     asm.Source
	dialect asm.Dialect
	percent bool // Intel syntax in which registers need a %
	now     statement
	steps   int
	scanned int // statements looked at to find the ends of blocks

	program  *asm.Program
	forms    []asm.Form
	prefixes []string // written as a statement of their own
	pending  statement

	consts   map[string]int64
	used     map[string]bool // names in expressions, so that no meaning is given to them later
	numbers  map[string]int  // how often a numeric label was defined
	heres    int
	labels   map[string]section // where each label is
	folded   map[string]bool    // the labels in lower case, for Microsoft
	targets  []target           // of jumps
	sought   []target           // numeric labels ahead
	foreign  []target           // names in data
	sections sections
}

type target struct {
	name string
	from statement
}

func (r *reader) Read(src asm.Source) (*asm.Program, error) {
	r1 := &reader1{
		table: r.table, src: src, dialect: src.Dialect,
		program: &asm.Program{Target: src.Target, Labels: map[string]int{}, Global: map[string]bool{}},
		consts:  map[string]int64{}, used: map[string]bool{}, numbers: map[string]int{},
		labels: map[string]section{}, folded: map[string]bool{}, sections: sections{current: section{code: true}, previous: section{code: true}},
	}
	whole := statement{line: src.Line, shown: "assembly"}
	switch {
	case src.Dialect != asm.ATT && src.Dialect != asm.Intel && src.Dialect != asm.MASM:
		return nil, whole.fail("not a syntax of x86")
	case src.Target.Arch != asm.X8664:
		return nil, whole.fail("not for x86-64")
	case len(src.Text) > maxText:
		return nil, whole.fail("text that is too long")
	}
	masm := src.Dialect == asm.MASM
	list, err := split(src.Text, src.Line, masm)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].text, err = r1.print(list[i].text); err != nil {
			return nil, list[i].fail(err.Error())
		}
	}
	if err := r1.block(peel(list, masm), 0); err != nil {
		return nil, err
	}
	if err := r1.finish(); err != nil {
		return nil, err
	}
	for _, f := range r1.forms {
		e, err := r.table.Effects(f)
		if err != nil {
			return nil, &asm.Error{Line: f.Line, Text: f.Text, Reason: err.Error()}
		}
		r1.program.Insts = append(r1.program.Insts, asm.Inst{Line: f.Line, Text: f.Text, Mnemonic: f.Mnemonic, Effects: e})
	}
	return r1.program, nil
}

// block reads statements, and those between .rept or .if and its end as often as they count.
func (r *reader1) block(list []statement, depth int) error {
	for i := 0; i < len(list); i++ {
		s := list[i]
		r.now = s
		if r.steps++; r.steps > maxStatements {
			return s.fail("too many instructions")
		}
		if s.label {
			if err := r.label(s.text, false); err != nil {
				return s.fail(err.Error())
			}
			continue
		}
		word, rest := cutWord(s.text)
		if r.src.Dialect == asm.MASM || word != ".rept" && word != ".if" {
			if err := r.statement(s, word, rest); err != nil {
				return s.fail(err.Error())
			}
			continue
		}
		if depth > maxNesting {
			return s.fail("nested too deeply")
		}
		end, parts, err := matching(list, i)
		if err != nil {
			return s.fail(err.Error())
		}
		if r.scanned += end - i; r.scanned > maxScanned {
			return s.fail("too many instructions")
		}
		if word == ".rept" {
			n, err := r.constant(rest)
			if err != nil {
				return s.fail(err.Error())
			}
			if n < 0 || n > maxStatements {
				return s.fail("count that is out of range")
			}
			for ; n > 0; n-- {
				if r.steps++; r.steps > maxStatements {
					return s.fail("too many instructions")
				}
				if err := r.block(list[i+1:end], depth+1); err != nil {
					return err
				}
			}
			i = end
			continue
		}
		for k, at := range parts { // of .if, .elseif and .else
			word, rest := cutWord(list[at].text)
			holds := word == ".else"
			if !holds {
				n, err := r.constant(rest)
				if err != nil {
					return list[at].fail(err.Error())
				}
				holds = n != 0
			} else if k != len(parts)-1 || rest != "" {
				return list[at].fail(".else that is not the last")
			}
			if holds {
				stop := end
				if k+1 < len(parts) {
					stop = parts[k+1]
				}
				if err := r.block(list[at+1:stop], depth+1); err != nil {
					return err
				}
				break
			}
		}
		i = end
	}
	return nil
}

// matching finds the end of the block that list[at] opens, and the parts of an .if.
func matching(list []statement, at int) (end int, parts []int, err error) {
	var open []string
	for i := at; i < len(list); i++ {
		if list[i].label {
			continue
		}
		word, _ := cutWord(list[i].text)
		switch {
		case word == ".rept", word == ".irp", word == ".irpc", word == ".rep":
			open = append(open, ".endr")
		case word == ".macro":
			open = append(open, ".endm")
		case strings.HasPrefix(word, ".if"):
			open = append(open, ".endif")
		case word == ".else", strings.HasPrefix(word, ".elseif"):
			if len(open) == 1 && open[0] == ".endif" {
				if word != ".else" && word != ".elseif" {
					return 0, nil, errors.New("condition that is not supported: " + word)
				}
				parts = append(parts, i)
			}
		case word == ".endr", word == ".endif", word == ".endm":
			if open[len(open)-1] != word {
				return 0, nil, errors.New("blocks that overlap")
			}
			if open = open[:len(open)-1]; len(open) == 0 {
				return i, append([]int{at}, parts...), nil
			}
		}
	}
	return 0, nil, errors.New("block without an end")
}

// constant evaluates a number that a directive needs at once. The result of a comparison is 1.
func (r *reader1) constant(s string) (int64, error) {
	v, err := r.eval(s)
	if err == nil && !v.constant() {
		err = errors.New("value that is not known here")
	}
	return v.c, err
}

func isNumeric(s string) bool {
	if s == "@@" {
		return true
	}
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func numeric(s string) (string, error) {
	if s == "@@" {
		return s, nil
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return "", errors.New("label that is out of range")
	}
	return strconv.FormatInt(n, 10), nil
}

// numericLabel is the name of the numeric label s next to this place.
func (r *reader1) numericLabel(s string, forward bool) (string, error) {
	if !isNumeric(s) || len(s) > 1 && s[0] == '0' {
		return "", errors.New("number that cannot be read: " + s)
	}
	s, err := numeric(s)
	if err != nil {
		return "", err
	}
	n := r.numbers[s]
	if forward {
		n++
	}
	if n == 0 {
		return "", errors.New("no label " + s + " before this place")
	}
	name := s + "#" + itoa(n)
	if forward {
		r.sought = append(r.sought, target{name, r.now})
	}
	return name, nil
}

// label puts a label at this place.
func (r *reader1) label(name string, global bool) error {
	if len(r.prefixes) > 0 {
		return errors.New("label between a prefix and its instruction")
	}
	switch {
	case isNumeric(name):
		s, err := numeric(name)
		if err != nil {
			return err
		}
		r.numbers[s]++
		name = s + "#" + itoa(r.numbers[s])
	case isDigit(name[0]) || strings.ContainsAny(name, "@#\u27e8\\") && r.src.Dialect != asm.MASM || name == ".":
		return errors.New("label that cannot be read")
	}
	if _, ok := names[strings.ToLower(name)]; ok {
		return errors.New("label with the name of a register")
	}
	if _, ok := r.consts[name]; ok {
		return errors.New("name with two meanings")
	}
	if _, ok := r.labels[name]; ok {
		return errors.New("label that is there twice")
	}
	if r.src.Dialect == asm.MASM {
		lower := strings.ToLower(name)
		if r.folded[lower] {
			return errors.New("label that is there twice")
		}
		r.folded[lower] = true
	}
	if r.sections.current.code {
		if err := r.sections.enter(); err == nil {
			r.program.Labels[name] = len(r.forms)
		}
	}
	r.labels[name] = r.sections.current
	if global {
		r.program.Global[name] = true
	}
	return nil
}

// here is the name of a label before the instruction that is being read.
func (r *reader1) here() string {
	r.heres++
	name := ".#" + itoa(r.heres)
	r.program.Labels[name] = len(r.forms)
	r.labels[name] = r.sections.current
	return name
}

func (r *reader1) finish() error {
	if len(r.prefixes) > 0 {
		return r.pending.fail("prefix without an instruction")
	}
	for _, t := range r.sought {
		if _, ok := r.labels[t.name]; !ok {
			return t.from.fail("no label " + t.name[:strings.IndexByte(t.name, '#')] + " after this place")
		}
	}
	if r.src.Dialect == asm.MASM {
		r.fold()
	}
	for _, t := range r.targets {
		_, known := r.labels[t.name]
		if _, inCode := r.program.Labels[t.name]; known && !inCode {
			return t.from.fail("jump to another section")
		}
	}
	for _, t := range r.foreign {
		at, known := r.labels[t.name]
		if !known || at.code {
			return t.from.fail("data that holds the address of " + strings.SplitN(t.name, "#", 2)[0] +
				", through which something else may reach it")
		}
	}
	if err := r.sections.finish(); err != nil {
		return r.now.fail(err.Error())
	}
	return nil
}

// fold gives the targets of jumps the spelling of their labels, which Microsoft compares without case.
func (r *reader1) fold() {
	spelling := map[string]string{}
	for name := range r.labels {
		spelling[strings.ToLower(name)] = name
	}
	for i, t := range r.targets {
		if name, ok := spelling[strings.ToLower(t.name)]; ok {
			r.targets[i].name = name
		}
	}
	for i := range r.forms {
		for k := range r.forms[i].Operands {
			d := &r.forms[i].Operands[k].Dest
			if name, ok := spelling[strings.ToLower(d.Symbol)]; ok {
				d.Symbol = name
			}
		}
	}
}

// prefixWords are the prefixes that are written as words. Those with an empty value do nothing in 64 bit mode.
var prefixWords = map[string]string{
	"lock": "lock", "rep": "rep", "repe": "repe", "repz": "repz", "repne": "repne", "repnz": "repnz",
	"notrack": "notrack", "bnd": "bnd", "xacquire": "xacquire", "xrelease": "xrelease",
	"data16": "data16", "addr32": "addr32", "fs": "fs", "gs": "gs", "cs": "", "ds": "", "es": "", "ss": "",
}

// braceWords are the prefixes in braces.
var braceWords = map[string]bool{"vex": true, "vex2": true, "vex3": true, "evex": true, "rex": true, "rex2": true,
	"nf": true, "disp8": true, "disp16": true, "disp32": true, "load": true, "store": true, "nooptimize": true}

// isJump tells whether the operands of an instruction are places in the code.
func isJump(m string) bool {
	for _, p := range []string{"call", "loop", "lcall", "ljmp", "xbegin"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return m[0] == 'j' && m != "jmpabs"
}

// sameOrder tells whether AT&T syntax writes the operands in the order of the manual.
func sameOrder(m string, ops []asm.Operand) bool {
	if len(ops) == 2 && ops[0].Kind == asm.OperandImm && ops[1].Kind == asm.OperandImm {
		return true
	}
	for _, p := range []string{"invlpg", "monitor", "mwait", "rmp"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return m == "bound" || m == "pvalidate" || m == "tpause" || m == "umwait"
}

func (r *reader1) instruction(s string) error {
	if !r.sections.current.code {
		return errors.New("instruction in section " + r.sections.current.name + ", which something else may run")
	}
	if err := r.sections.enter(); err != nil {
		return err
	}
	prefixes := r.prefixes
	r.prefixes = nil
	mnemonic := ""
	for mnemonic == "" {
		if s == "" {
			r.prefixes, r.pending = prefixes, r.now
			return nil
		}
		if s[0] == '{' {
			end := strings.IndexByte(s, '}')
			if end < 0 {
				return errors.New("braces that do not match")
			}
			word := strings.ToLower(strings.TrimSpace(s[1:end]))
			if !braceWords[word] {
				return errors.New("prefix that is not known: {" + show(word) + "}")
			}
			prefixes = append(prefixes, word)
			s = strings.TrimSpace(s[end+1:])
			continue
		}
		word, rest := cutWord(s)
		if word == "" {
			return errors.New("no instruction")
		}
		if p, ok := prefixWords[word]; ok {
			if p != "" {
				prefixes = append(prefixes, p)
			}
			s = rest
			continue
		}
		mnemonic, s = word, rest
	}
	if len(prefixes) > 15 {
		return errors.New("too many prefixes")
	}
	if strings.Trim(mnemonic, "abcdefghijklmnopqrstuvwxyz0123456789_.") != "" || !isLetter(mnemonic[0]) {
		return errors.New("no instruction")
	}
	f := asm.Form{Line: r.now.line, Text: r.now.shown, Mnemonic: mnemonic, Prefixes: prefixes, Dialect: r.dialect}
	jump := isJump(mnemonic)
	if jump && strings.HasPrefix(s, ",") { // jne,pt: a hint
		hint, rest := cutWord(s[1:])
		if hint != "pt" && hint != "pn" {
			return errors.New("hint that is not known")
		}
		s = rest
	}
	flags, s, err := defaultFlags(s)
	if err != nil {
		return err
	}
	texts, ok := splitOperands(s)
	if !ok {
		return errors.New("brackets that do not match")
	}
	for _, t := range texts {
		op, err := r.operand(t, jump)
		if err != nil {
			return err
		}
		f.Operands = append(f.Operands, op)
	}
	if r.dialect == asm.ATT && !sameOrder(mnemonic, f.Operands) {
		for i, k := 0, len(f.Operands)-1; i < k; i, k = i+1, k-1 {
			f.Operands[i], f.Operands[k] = f.Operands[k], f.Operands[i]
		}
	}
	if flags != "" {
		f.Operands = append([]asm.Operand{{Kind: asm.OperandOther, Name: flags, Lane: -1}}, f.Operands...)
	}
	if err := applyPrefixes(&f); err != nil {
		return err
	}
	r.forms = append(r.forms, f)
	return nil
}

// defaultFlags cuts {dfv=...} of APX off s, which stands before the operands without a comma.
func defaultFlags(s string) (flags, rest string, err error) {
	end := strings.IndexByte(s, '}')
	if !strings.HasPrefix(s, "{") || end < 0 {
		return "", s, nil
	}
	word := strings.ToLower(strings.ReplaceAll(s[1:end], " ", ""))
	list, ok := strings.CutPrefix(word, "dfv=")
	if !ok {
		return "", s, nil
	}
	seen := map[string]bool{}
	for _, f := range strings.Split(list, ",") {
		if f == "" && list == "" {
			break
		}
		if f != "of" && f != "sf" && f != "zf" && f != "cf" || seen[f] {
			return "", s, errors.New("flags that cannot be read")
		}
		seen[f] = true
	}
	return word, strings.TrimPrefix(strings.TrimSpace(s[end+1:]), ","), nil
}

// applyPrefixes brings the prefixes that change an address into the operands.
func applyPrefixes(f *asm.Form) error {
	for _, p := range f.Prefixes {
		var seg asm.Reg
		switch p {
		case "fs", "gs":
			seg, _ = segmentOf(p)
		case "addr32":
		default:
			continue
		}
		for i := range f.Operands {
			op := &f.Operands[i]
			m := &op.Mem
			if op.Kind == asm.OperandTarget && op.Dest.Mem != nil {
				m = op.Dest.Mem
			} else if op.Kind != asm.OperandMem {
				continue
			}
			if p == "addr32" {
				m.Unknown = true
				continue
			}
			if m.Segment != asm.NoReg && m.Segment != seg {
				return errors.New("two segments")
			}
			m.Segment = seg
		}
	}
	return nil
}
