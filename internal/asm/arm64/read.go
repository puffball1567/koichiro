// Package arm64 reads the assembly of arm64 as GNU as and clang do.
//
// It turns an instruction into an asm.Form for the Table. What asm.Form leaves open is filled in so:
//
//   - Names of registers are the plain ones, x30 for lr. That of a bound operand is only the letters
//     of its kind, such as w, v or p.
//   - The mnemonic of a conditional branch includes its condition: b.eq. An arrangement that is written
//     behind the mnemonic, as in add.4s, goes to the operands.
//   - Reg covers what the text names: the lane of a v register, but all of a z register even with a
//     lane, since such an operand takes that lane of every segment. A z register has 2048 bits and a
//     predicate 256, the most there can be.
//   - A predicate that governs is an operand of its own with Mask set to itself; Zeroing is /z, and /m
//     otherwise.
//   - The index of a slice of za, or of a predicate, is Mem.Index + Mem.Disp of an OperandReg or
//     OperandList. Amount is the number of slices in a range, Extend is vgx2 or vgx4.
//   - With PostIndex, Mem is the place that is accessed. What is added afterwards is Imm, or Reg.
//   - An address that Mem cannot say is Unknown, with Base and Index set as far as there are any: an
//     index of 32 bits (Extend is uxtw or sxtw), a vector (Arrangement), a multiple of the length of a
//     vector (Extend is mul vl, the factor is Amount), a part of the address of a symbol (Name).
//   - A floating constant is an OperandImm with the text as Name and the bits of the float64 as Imm.
//   - An OperandImm with Symbol and Name is a part of the address of the symbol, and Name says which,
//     such as lo12 or page. Without Name it is the address.
package arm64

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

type reader struct {
	table asm.Table
}

// New returns a Reader that takes the meaning of instructions from table.
func New(table asm.Table) asm.Reader { return reader{table} }

const (
	maxText       = 4 << 20
	maxStatements = 200_000 // after repetition
	maxNesting    = 16
	maxChoices    = 256
)

type reference struct {
	from statement
	name string
}

// around is the section that the text is put into, as long as it names none itself.
var around = section{"the section around the text", true}

type parser struct {
	table   asm.Table
	source  asm.Source
	program *asm.Program
	now     statement
	count   int

	constants map[string]int64
	aliases   map[string]register
	mentioned map[string]bool // symbols that were used
	numbers   map[string]int  // how often a label such as 1 was defined
	opaque    map[string]bool // constants whose value was not read
	elsewhere map[string]bool // labels in sections that are not executed here
	jumps     []reference
	named     []reference // by data
	numeric   []reference
	pages     map[asm.Reg]page

	home, current, previous section
	stack                   [][2]section
	started                 bool // an instruction or a label was read
}

func (r reader) Read(source asm.Source) (*asm.Program, error) {
	p := &parser{
		table: r.table, source: source,
		program:   &asm.Program{Target: source.Target, Labels: map[string]int{}, Global: map[string]bool{}},
		constants: map[string]int64{}, aliases: map[string]register{}, mentioned: map[string]bool{},
		numbers: map[string]int{}, elsewhere: map[string]bool{}, opaque: map[string]bool{}, pages: map[asm.Reg]page{},
	}
	p.now = statement{line: source.Line}
	switch {
	case source.Target.Arch != asm.ARM64:
		return nil, p.fail(errors.New("the target is not arm64"))
	case source.Dialect != asm.GNU:
		return nil, p.fail(errors.New("the dialect is not one of arm64"))
	case len(source.Text) > maxText:
		return nil, p.fail(errors.New("the text is too long"))
	}
	p.home = around
	p.current, p.previous = p.home, p.home
	text, err := p.paste(source.Text)
	if err != nil {
		return nil, p.fail(err)
	}
	statements, err := split(text, source.Line, source.Target.OS)
	if err != nil {
		return nil, err
	}
	if err := p.run(statements, 0); err != nil {
		return nil, err
	}
	if err := p.finish(); err != nil {
		return nil, err
	}
	return p.program, nil
}

func (p *parser) fail(err error) error {
	var known *asm.Error
	if errors.As(err, &known) {
		return err
	}
	return &asm.Error{Line: p.now.line, Text: display(p.now.text), Reason: err.Error()}
}

// paste writes numbers that touch a name or another number into the text, since the assembler reads
// both as one.
func (p *parser) paste(text string) (string, error) {
	var b strings.Builder
	touches := false
	for text != "" {
		n, modifier, rest, ok := asm.CutPlaceholder(text)
		if !ok {
			touches = letter(text[0]) || digit(text[0])
			b.WriteByte(text[0])
			text = text[1:]
			continue
		}
		if n >= len(p.source.Bound) {
			return "", errors.New("there is no operand " + quote(text[:len(text)-len(rest)]))
		}
		bound := p.source.Bound[n]
		if bound.Class == asm.Immediate && (touches || rest != "" && (letter(rest[0]) || digit(rest[0]))) {
			v, err := immediateValue(bound, modifier)
			if err != nil || v < 0 {
				return "", errors.New("a name made with an operand that is not a known positive number")
			}
			fmt.Fprint(&b, v)
			touches = true
		} else {
			b.WriteString(text[:len(text)-len(rest)])
			touches = false
		}
		text = rest
	}
	return b.String(), nil
}

// opening is what a statement begins with: its labels and its first word.
type opening struct {
	labels []string
	word   string // lower case for a directive
	rest   scanner
}

func (p *parser) open(st statement) (opening, error) {
	s := scanner{st.text}
	var o opening
	for {
		ahead := s
		name := ""
		if digit(ahead.peek()) {
			end := 0
			for end < len(ahead.rest) && digit(ahead.rest[end]) {
				end++
			}
			name, ahead.rest = ahead.rest[:end], ahead.rest[end:]
		} else if letter(ahead.peek()) || ahead.peek() == '"' {
			var err error
			if name, err = p.symbolName(&ahead); err != nil {
				return o, err
			}
		}
		if name == "" || !ahead.take(":") {
			break
		}
		o.labels = append(o.labels, name)
		s = ahead
	}
	if s.peek() == 0 {
		return o, nil
	}
	if o.word = s.word(); o.word == "" {
		return o, s.unread()
	}
	if s.rest != "" && !strings.ContainsRune(" \t=", rune(s.rest[0])) && !(o.word[0] == '.' && s.rest[0] == '"') {
		return o, s.unread()
	}
	if o.word[0] == '.' {
		o.word = strings.ToLower(o.word)
	}
	o.rest = s
	return o, nil
}

// condState is an .if that has been opened.
type condState struct {
	active bool // the statements are read now
	done   bool // a part of it was chosen, or none can be
	last   bool // .else was seen
}

func (p *parser) run(list []statement, depth int) error {
	if depth > maxNesting {
		return p.fail(errors.New("nested too deep"))
	}
	var conds []condState
	for i := 0; i < len(list); i++ {
		p.now = list[i]
		if p.count++; p.count > maxStatements {
			return p.fail(errors.New("too many statements"))
		}
		skipping := len(conds) > 0 && !conds[len(conds)-1].active
		o, err := p.open(p.now)
		if err != nil {
			if skipping {
				continue
			}
			return p.fail(err)
		}
		structure := strings.HasPrefix(o.word, ".if") || o.word == ".else" || o.word == ".elseif" ||
			o.word == ".endif" || o.word == ".endc" || o.word == ".rept"
		if structure && len(o.labels) > 0 {
			return p.fail(errors.New("a label before a directive that opens or closes a part of the text"))
		}
		switch {
		case strings.HasPrefix(o.word, ".if"):
			c := condState{done: true}
			if !skipping {
				is, err := p.decide(o.word, &o.rest)
				if err != nil {
					return p.fail(err)
				}
				c = condState{active: is, done: is}
			}
			conds = append(conds, c)
			continue
		case o.word == ".else", o.word == ".elseif", o.word == ".endif", o.word == ".endc":
			if len(conds) == 0 {
				return p.fail(errors.New("there is no .if before it"))
			}
			c := &conds[len(conds)-1]
			if o.word[2] == 'n' {
				conds = conds[:len(conds)-1]
				continue
			}
			if c.last {
				return p.fail(errors.New("follows an .else"))
			}
			c.active = false
			if !c.done {
				c.active = true
				if o.word == ".elseif" {
					if c.active, err = p.decide(".if", &o.rest); err != nil {
						return p.fail(err)
					}
				}
				c.done = c.active
			}
			c.last = o.word == ".else"
			continue
		}
		if skipping {
			continue
		}
		if o.word == ".rept" {
			n, err := p.constant(&o.rest)
			if err == nil {
				err = o.rest.end()
			}
			if err == nil && (n < 0 || n > maxStatements) {
				err = errors.New("repeats too often")
			}
			if err != nil {
				return p.fail(err)
			}
			end, err := p.endOfRepetition(list, i)
			if err != nil {
				return p.fail(err)
			}
			p.count += end - i // the search for the end takes time as well
			for range n {
				// An empty body costs nothing, but counts.
				if p.count++; p.count > maxStatements {
					return p.fail(errors.New("too many statements"))
				}
				if err := p.run(list[i+1:end], depth+1); err != nil {
					return err
				}
			}
			i = end
			continue
		}
		if err := p.statement(o); err != nil {
			return p.fail(err)
		}
	}
	if len(conds) > 0 {
		return p.fail(errors.New("an .if without its end"))
	}
	return nil
}

func (p *parser) decide(word string, s *scanner) (bool, error) {
	v, err := p.expression(s)
	if err != nil {
		return false, err
	}
	if v.symbol != "" {
		return false, errors.New("the value of " + quote(v.symbol) + " is not known")
	}
	if err := s.end(); err != nil {
		return false, err
	}
	switch word {
	case ".if", ".ifne":
		return v.number != 0, nil
	case ".ifeq":
		return v.number == 0, nil
	}
	return false, errors.New("the condition is not known")
}

func (p *parser) endOfRepetition(list []statement, at int) (int, error) {
	open := 0
	for i := at; i < len(list); i++ {
		o, err := p.open(list[i])
		if err != nil {
			continue
		}
		switch o.word {
		case ".rept", ".irp", ".irpc":
			open++
		case ".endr":
			if len(o.labels) > 0 {
				return 0, errors.New("a label before the end of the repetition")
			}
			if open--; open == 0 {
				return i, nil
			}
		}
	}
	return 0, errors.New("a repetition without its end")
}

func (p *parser) statement(o opening) error {
	for _, name := range o.labels {
		if err := p.label(name); err != nil {
			return err
		}
	}
	s := o.rest
	switch {
	case o.word == "":
		return nil
	case s.peek() == '=':
		if !s.take("==") {
			s.take("=")
		}
		// The word of a directive is in lower case, that of a symbol as written.
		if len(o.labels) > 0 {
			return errors.New("a label before a constant")
		}
		first := scanner{p.now.text}
		return p.assign(first.word(), &s)
	}
	if s.next() == ".req" {
		s.word()
		word := s.word()
		r, ok := p.register(word)
		_, known := named(o.word)
		if !ok || known || shifts[o.word] || extends[o.word] || conditions[o.word] != "" || patterns[o.word] {
			return errors.New("a name for something that is no register")
		}
		name := strings.ToLower(o.word)
		if old, ok := p.aliases[name]; ok && old != r {
			return errors.New("the name stands for another register already")
		}
		p.aliases[name] = r
		return s.end()
	}
	if o.word[0] == '.' {
		return p.directive(o.word, &s)
	}
	return p.instruction(strings.ToLower(o.word), &s)
}

func (p *parser) label(name string) error {
	if digit(name[0]) {
		if name = strings.TrimLeft(name, "0"); name == "" {
			name = "0"
		}
		p.numbers[name]++
		name = numberedName(name, p.numbers[name])
	}
	_, defined := p.program.Labels[name]
	_, constant := p.constants[name]
	if defined || constant || p.opaque[name] || p.elsewhere[name] || name == "." {
		return errors.New("the label " + quote(name) + " is there twice")
	}
	if p.current != p.home {
		p.elsewhere[name] = true
		return nil
	}
	p.started = true
	p.program.Labels[name] = len(p.program.Insts)
	clear(p.pages)
	return nil
}

// numberedName is the name in Program.Labels of a label that is a number: 1.2 is the second 1.
func numberedName(number string, n int) string { return fmt.Sprintf("%s.%d", number, n) }

func (p *parser) numbered(number string, forward bool) (string, error) {
	if number = strings.TrimLeft(number, "0"); number == "" {
		number = "0"
	}
	n := p.numbers[number]
	if forward {
		name := numberedName(number, n+1)
		p.numeric = append(p.numeric, reference{p.now, name})
		return name, nil
	}
	if n == 0 {
		return "", errors.New("there is no label " + number + " before it")
	}
	return numberedName(number, n), nil
}

// here is a label for the next instruction.
func (p *parser) here() string {
	name := fmt.Sprintf(".@%d", len(p.program.Insts))
	p.program.Labels[name] = len(p.program.Insts)
	return name
}

// finish checks what can only be known at the end of the text.
func (p *parser) finish() error {
	for _, r := range p.numeric {
		if p.now = r.from; !p.elsewhere[r.name] {
			if _, ok := p.program.Labels[r.name]; !ok {
				return p.fail(errors.New("there is no label " + r.name[:strings.IndexByte(r.name, '.')] + " after it"))
			}
		}
	}
	for _, r := range p.jumps {
		if p.now = r.from; p.elsewhere[r.name] {
			return p.fail(errors.New("a jump into another section"))
		}
	}
	for _, r := range p.named {
		if p.now = r.from; !p.elsewhere[r.name] {
			return p.fail(errors.New("data that names code or a symbol from outside, which others may use"))
		}
	}
	if len(p.stack) > 0 {
		return p.fail(errors.New("the section around the text is not restored"))
	}
	if n := len(p.program.Insts); p.current != p.home && p.started {
		runsOn := n == 0 || p.current == around
		if !runsOn {
			switch p.program.Insts[n-1].Effects.Flow {
			case asm.Jump, asm.Return, asm.Stop, asm.Transfer:
			default:
				runsOn = true
			}
		}
		for _, r := range slices.Concat(p.jumps, p.numeric) {
			p.mentioned[r.name] = true
		}
		for name, at := range p.program.Labels {
			runsOn = runsOn || at == n && p.mentioned[name]
		}
		if runsOn {
			return p.fail(errors.New("runs on into another section"))
		}
	}
	return nil
}

var branchAliases = map[string]string{}

func init() {
	for c := range set("eq ne cs hs cc lo mi pl vs vc hi ls ge lt gt le al") {
		branchAliases["b"+c] = "b." + c
	}
}

func (p *parser) instruction(mnemonic string, s *scanner) error {
	if p.current != p.home {
		return errors.New("an instruction in another section than the one around the text")
	}
	p.started = true
	if full, ok := branchAliases[mnemonic]; ok {
		mnemonic = full
	}
	mnemonic, suffix, err := cutSuffix(mnemonic)
	if err != nil {
		return err
	}
	if head, c, ok := strings.Cut(mnemonic, "."); ok {
		mnemonic = head + "." + conditions[c]
	}
	form := asm.Form{Line: p.now.line, Text: display(p.now.text), Mnemonic: mnemonic, Dialect: asm.GNU}
	if mnemonic == "ldr" && suffix == "" && strings.Contains(s.rest, "=") {
		effects, err := p.constantLoad(s)
		if err != nil {
			return err
		}
		p.add(form, effects)
		return nil
	}
	list, err := p.operands(mnemonic, suffix, s)
	if err != nil {
		return err
	}
	if suffix != "" {
		if err := spread(mnemonic, suffix, list); err != nil {
			return err
		}
	}
	effects, err := p.meaning(&form, list, suffix != "")
	if err != nil {
		return err
	}
	p.add(form, effects)
	return nil
}

func (p *parser) add(form asm.Form, effects asm.Effects) {
	p.trackPages(form, effects)
	p.program.Insts = append(p.program.Insts, asm.Inst{Line: form.Line, Text: form.Text, Mnemonic: form.Mnemonic, Effects: effects})
}

// meaning asks the table for every form the operands can have. Only one may have a meaning, or all
// that have one must mean the same.
func (p *parser) meaning(form *asm.Form, list []choice, short bool) (asm.Effects, error) {
	total := 1
	for _, c := range list {
		if total *= len(c); total > maxChoices {
			return asm.Effects{}, errors.New("too many operands whose kind of register is not known")
		}
	}
	var chosen []asm.Operand
	var result asm.Effects
	var first error
	for n := range total {
		operands := make([]asm.Operand, len(list))
		rest := n
		for i, c := range list {
			operands[i], rest = c[rest%len(c)], rest/len(c)
		}
		vector := func(o asm.Operand) bool { return strings.HasPrefix(o.Name, "v") }
		if !consistent(operands) || short && !slices.ContainsFunc(operands, vector) {
			continue
		}
		try := *form
		try.Operands = operands
		effects, err := p.effects(try)
		switch {
		case err != nil:
			if first == nil {
				first = err
			}
		case chosen == nil:
			chosen, result = operands, effects
		case !reflect.DeepEqual(result, effects):
			return result, errors.New("the kind of register of an operand is not known")
		}
	}
	if chosen == nil {
		if first == nil {
			first = errors.New("an operand is used as registers of different kinds")
		}
		return result, first
	}
	form.Operands = chosen
	for _, o := range chosen {
		if o.Name == "x" && p.isPair(o.Reg.Reg) || o.Arrangement == "" && (p.isPair(o.Mem.Base) || p.isPair(o.Mem.Index)) {
			return result, errors.New("an operand of more than 64 bits in general registers")
		}
	}
	return result, nil
}

func (p *parser) isPair(r asm.Reg) bool {
	n, ok := r.Bound()
	return ok && p.source.Bound[n].Bits > 64
}

// consistent: a bound operand is in one register, which is of one kind.
func consistent(operands []asm.Operand) bool {
	kinds := map[asm.Reg]byte{}
	same := func(r asm.Reg, k byte) bool {
		if _, ok := r.Bound(); !ok {
			return true
		}
		old, seen := kinds[r]
		kinds[r] = k
		return !seen || old == k
	}
	for _, o := range operands {
		if o.Name != "" && !same(o.Reg.Reg, kind(o.Name)) {
			return false
		}
		for _, part := range o.List {
			if !same(part.Reg, kind(o.Name)) {
				return false
			}
		}
		if o.Kind == asm.OperandMem && o.Arrangement == "" && (!same(o.Mem.Base, 'x') || !same(o.Mem.Index, 'x')) {
			return false
		}
	}
	return true
}

// effects asks the table, and checks that both sides mean the same by a Form.
func (p *parser) effects(form asm.Form) (asm.Effects, error) {
	for i := range form.Operands {
		o := &form.Operands[i]
		if o.Kind == asm.OperandMem || o.Extend != "lsl" {
			continue
		}
		scalar := len(form.Operands) > 0 && slices.Contains([]string{"x", "w", "s"}, form.Operands[0].Name[:min(1, len(form.Operands[0].Name))])
		if o.Amount == 0 {
			o.Extend = ""
		} else if o.Kind == asm.OperandImm && o.Symbol == "" && o.Amount == 12 && scalar &&
			slices.Contains([]string{"add", "adds", "sub", "subs", "cmp", "cmn"}, form.Mnemonic) {
			o.Extend, o.Amount, o.Imm = "", 0, o.Imm<<12
		}
	}
	if form.Mnemonic == "adrp" && len(form.Operands) == 2 && form.Operands[1].Name == "" {
		form.Operands[1].Name = "page"
	}
	whole, base := p.wholeAddress(&form)
	effects, err := p.table.Effects(form)
	if err != nil {
		return effects, err
	}
	for _, o := range form.Operands {
		if o.Kind == asm.OperandImm && o.Symbol != "" && o.Name != "" {
			effects.Moves = nil // the result depends on where the symbol is
		}
		if o.Update != asm.NoUpdate && o.Kind == asm.OperandMem && !writesBack(form.Mnemonic) {
			if err := checkUpdate(o, effects); err != nil {
				return effects, err
			}
		}
	}
	if whole != nil {
		if base != asm.NoReg {
			if !slices.ContainsFunc(effects.Reads, func(r asm.RegUse) bool { return r.Reg == base }) {
				effects.Addressing = append(slices.Clone(effects.Addressing), base)
			}
			effects.Reads = append(slices.Clone(effects.Reads), asm.RegUse{Reg: base, Bits: 64})
		}
		if to := form.Operands[0]; whole.Kind == asm.ExprAddress && slices.Contains(effects.Writes, to.Reg) {
			effects.Moves = []asm.Move{{To: to.Reg, From: *whole}}
		}
	}
	return effects, nil
}

// checkUpdate refuses effects that do not step the base as the operand says.
func checkUpdate(o asm.Operand, effects asm.Effects) error {
	wrong := errors.New("the table does not step the address as the text says")
	base, step, constant := o.Mem.Base, o.Imm, o.Reg.Reg == asm.NoReg
	if o.Update == asm.PreIndex {
		step = o.Mem.Disp
	}
	written := base == reg.SP && constant && effects.Stack == step
	if base == reg.SP && !written && effects.Stack != 0 {
		return wrong
	}
	for _, w := range effects.Writes {
		written = written || w.Reg == base
	}
	if !written {
		return wrong
	}
	for _, m := range effects.Moves {
		if m.To.Reg == base && !m.Maybe && (!constant || m.From.Kind != asm.ExprReg || m.From.Reg != base || m.From.Const != step) {
			return wrong
		}
	}
	found, least := false, int64(0)
	for _, a := range effects.Memory {
		if a.Mem.Base == base && !a.Mem.Unknown && (!found || a.Mem.Disp < least) {
			found, least = true, a.Mem.Disp
		}
	}
	if found && least != o.Mem.Disp {
		return wrong
	}
	return nil
}

// page is what adrp puts into a register: the page of a symbol, or of the place that holds its address.
type page struct {
	symbol string
	offset int64
	got    bool
}

// trackPages remembers the registers that hold a page, on the way from one label to the next.
func (p *parser) trackPages(form asm.Form, effects asm.Effects) {
	if effects.Flow != asm.Next && effects.Flow != asm.Branch {
		clear(p.pages)
	}
	for _, w := range effects.Writes {
		delete(p.pages, w.Reg)
	}
	if form.Mnemonic != "adrp" || len(form.Operands) != 2 || form.Operands[0].Reg.Bits != 64 {
		return
	}
	to, from := form.Operands[0].Reg.Reg, form.Operands[1]
	switch from.Name {
	case "", "page", "got", "gotpage":
		p.pages[to] = page{from.Symbol, from.Imm, strings.HasPrefix(from.Name, "got")}
	}
}

// wholeAddress finds the second half of an address that adrp began. An operand in memory becomes the
// symbol itself. For a register that gets the address of the symbol the expression is returned, and
// base is a register that is read though the operand does not say so any more.
func (p *parser) wholeAddress(form *asm.Form) (whole *asm.Expr, base asm.Reg) {
	for i := range form.Operands {
		o := &form.Operands[i]
		if o.Kind == asm.OperandMem && o.Mem.Symbol != "" && o.Mem.Base != asm.NoReg {
			from, ok := p.pages[o.Mem.Base]
			if !ok || from.symbol != o.Mem.Symbol || from.offset != o.Mem.Disp {
				return nil, asm.NoReg
			}
			base = o.Mem.Base
			switch {
			case !from.got && (o.Name == "lo12" || o.Name == "pageoff"):
				o.Mem, o.Name = asm.Mem{Symbol: from.symbol, Disp: from.offset}, ""
				return &asm.Expr{Kind: asm.ExprLoad}, base
			case from.got && (o.Name == "got_lo12" || o.Name == "gotpageoff") && form.Mnemonic == "ldr" && i == 1 &&
				form.Operands[0].Reg.Bits == 64 && kind(form.Operands[0].Name) == 'x' && from.offset == 0:
				o.Mem, o.Name = asm.Mem{Symbol: ":got:" + from.symbol}, ""
				return &asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: from.symbol}}, base
			}
			return nil, asm.NoReg
		}
	}
	if o := form.Operands; form.Mnemonic == "add" && len(o) == 3 && o[2].Kind == asm.OperandImm && o[2].Extend == "" &&
		(o[2].Name == "lo12" || o[2].Name == "pageoff") && o[2].Symbol != "" && o[1].Reg.Bits == 64 && o[0].Reg.Bits == 64 && o[0].Reg.Reg != reg.SP {
		if from, ok := p.pages[o[1].Reg.Reg]; ok && from == (page{o[2].Symbol, o[2].Imm, false}) {
			return &asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: from.symbol, Disp: from.offset}}, asm.NoReg
		}
	}
	return nil, asm.NoReg
}

// constantLoad reads ldr reg, =value, which the assembler turns into whatever puts the value there.
func (p *parser) constantLoad(s *scanner) (asm.Effects, error) {
	var none asm.Effects
	found, arrangement, err := p.registerAt(s)
	if err != nil {
		return none, err
	}
	if found = p.plain(found, false); len(found) != 1 || arrangement != "" || !s.take(",") || !s.take("=") {
		return none, errors.New("a literal that is not loaded into one register")
	}
	v, err := p.expression(s)
	if err == nil {
		err = s.end()
	}
	if err == nil && v.truth {
		err = errors.New("the result of a comparison is used as a number")
	}
	if err != nil {
		return none, err
	}
	to := asm.RegUse{Reg: found[0].reg, Bits: 64}
	if p.isPair(to.Reg) {
		return none, errors.New("an operand of more than 64 bits in general registers")
	}
	from := asm.Expr{Kind: asm.ExprConst, Const: v.number}
	switch found[0].family {
	case "x":
		if v.symbol != "" {
			from = asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: v.symbol, Disp: v.number}}
		}
	case "w":
		if v.symbol != "" || v.number < -1<<31 || v.number >= 1<<32 {
			return none, errors.New("a literal that does not fit the register")
		}
		from.Const = int64(uint32(v.number))
	case "s", "d", "q":
		if v.symbol != "" {
			return none, errors.New("a literal that does not fit the register")
		}
		return asm.Effects{Writes: []asm.RegUse{{Reg: to.Reg, Bits: vectorBits}}}, nil
	default:
		return none, errors.New("a literal cannot be loaded into this register")
	}
	return asm.Effects{Writes: []asm.RegUse{to}, Moves: []asm.Move{{To: to, From: from}}}, nil
}
