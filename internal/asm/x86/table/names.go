package table

import (
	"regexp"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// candidate is a mnemonic of the tables that the text may stand for.
type candidate struct {
	name      string
	accept    func(*request, match) bool // what else the spelling demands; may be nil
	predicate bool                       // the last operand, a predicate, is part of the mnemonic
}

// aliases are other names of the same instruction that assemblers accept in every dialect.
var aliases = pairs(`
	sal shl   xlatb xlat   wait fwait   loopz loope   loopnz loopne   retn ret   retf ret_far   lret ret_far
	icebp int1   ud2a ud2   ud2b ud1   movabs mov   fucompi fucomip   fcompi fcomip
	fstcw fnstcw   fsave fnsave   fstenv fnstenv   fstsw fnstsw   finit fninit   fclex fnclex
	feni fnop   fneni fnop   fdisi fnop   fndisi fnop   fsetpm fnop   fnsetpm fnop
	fcmova fcmovnbe   fcmovae fcmovnb   fcmovna fcmovbe   fcmovnae fcmovb
	pclmullqlqdq pclmulqdq/   pclmulhqlqdq pclmulqdq/   pclmullqhqdq pclmulqdq/   pclmulhqhqdq pclmulqdq/
	vpclmullqlqdq vpclmulqdq/   vpclmulhqlqdq vpclmulqdq/   vpclmullqhqdq vpclmulqdq/   vpclmulhqhqdq vpclmulqdq/
	sysexitq sysexit   sysretq sysret   sysexitl sysexit   sysretl sysret   sysexitd sysexit   sysretd sysret   iretw iret   iretl iretd
	lretq ret_far   lretl ret_far   lretw ret_far   lcall call_far   ljmp jmp_far
	pcmpestril pcmpestri   pcmpestriq pcmpestri64   pcmpestrml pcmpestrm   pcmpestrmq pcmpestrm64
	vpcmpestril vpcmpestri   vpcmpestriq vpcmpestri64   vpcmpestrml vpcmpestrm   vpcmpestrmq vpcmpestrm64
	prefetchrst prefetchrst2   pushfw pushf   popfw popf   int03 int3
	fxsaveq fxsave64   fxrstorq fxrstor64   xsaveq xsave64   xrstorq xrstor64   xsavecq xsavec64   xsaveoptq xsaveopt64
	xsavesq xsaves64   xrstorsq xrstors64   lgdtq lgdt   lidtq lidt   sgdtq sgdt   sidtq sidt
	fsavel fnsave   fnsavel fnsave   frstorl frstor   fldenvl fldenv   fstenvl fnstenv   fnstenvl fnstenv
	frstpm fnop   vmgexit vmmcall   vmovqd vmovq   xstorerng xstore   xstore-rng xstore`)

// attNames are names of AT&T syntax that are not a mnemonic with the letter of a size.
var attNames = pairs(`
	cbtw cbw   cwtl cwde   cltq cdqe   cwtd cwd   cltd cdq   cqto cqo   movzb movzx   movzw movzx`)

func pairs(s string) map[string]string {
	m := map[string]string{}
	f := strings.Fields(s)
	for i := 0; i+1 < len(f); i += 2 {
		m[f[i]] = f[i+1]
	}
	return m
}

var conditions = pairs(`c b  nae b  na be  nge l  ng le  ae nb  nc nb  a nbe  ge nl  g nle  po np  ne nz  pe p  e z`)

var conditional = regexp.MustCompile(`^(j|setzu|set|cfcmov|cmov|ccmp|ctest|cmp)([a-z]{1,3})(xadd)?$`)

// condition gives the name of an instruction with the condition as the tables have it.
func condition(m string) (string, bool) {
	f := conditional.FindStringSubmatch(m)
	if f == nil || (f[1] == "cmp") != (f[3] != "") {
		return "", false
	}
	c, ok := conditions[f[2]]
	return f[1] + c + f[3], ok
}

var (
	// The predicates of the first instructions, and those that VEX added.
	predicates = `(eq|lt|le|unord|neq|nlt|nle|ord)`
	comparison = regexp.MustCompile(`^(cmp)` + predicates + `(ps|pd|ss|sd)$`)
	vectorComp = regexp.MustCompile(`^(vcmp)(eq|lt|le|unord|neq|nlt|nle|ord|eq_uq|nge|ngt|false|neq_oq|ge|gt|true|eq_os|lt_oq|le_oq|` +
		`unord_s|neq_us|nlt_uq|nle_uq|ord_s|eq_us|nge_uq|ngt_uq|false_os|neq_os|ge_oq|gt_oq|true_us|eq_oq|lt_os|le_os|` +
		`unord_q|neq_uq|nlt_us|nle_us|ord_q|nge_us|ngt_us|false_oq|ge_os|gt_os|true_uq)(ps|pd|ss|sd|ph|sh|bf16)$`)
	integerComp = regexp.MustCompile(`^(vpcmp)(eq|lt|le|neq|nlt|nle|ge|gt)(u?[bwdq])$`)
	xopComp     = regexp.MustCompile(`^(vpcom)(lt|le|gt|ge|eq|neq|false|true)(u?[bwdq])$`)
)

func exact(m string) []candidate {
	var out []candidate
	add := func(name string, predicate bool) {
		if _, ok := parsed().names[name]; ok {
			out = append(out, candidate{name: name, predicate: predicate})
		}
	}
	add(m, false)
	if n, ok := aliases[m]; ok {
		n, predicate := strings.CutSuffix(n, "/")
		add(n, predicate)
	}
	if n, ok := condition(m); ok {
		add(n, false)
	}
	for _, r := range []*regexp.Regexp{comparison, vectorComp, integerComp, xopComp} {
		if f := r.FindStringSubmatch(m); f != nil {
			add(f[1]+f[3], true)
		}
	}
	return out
}

// candidates returns what a mnemonic may stand for. All of them are tried, and have to agree.
func candidates(m string, d asm.Dialect) []candidate {
	switch m {
	case "pushf", "popf":
		if d == asm.MASM {
			return nil // of 16 or 64 bits
		}
		return exact(m + "q")
	}
	out := exact(m)
	switch m {
	case "movabs": // a mov with 64 bits of a number or of an address without a register
		for i := range out {
			out[i].accept = absolute
		}
	case "movd", "vmovd": // written for the register of 64 bits too
		for _, c := range exact(strings.TrimSuffix(m, "d") + "q") {
			c.accept = func(q *request, m match) bool {
				return m.generalBits(q, 64) || q.Dialect != asm.ATT && slices.ContainsFunc(q.Operands, func(o asm.Operand) bool { return o.Kind == asm.OperandMem && o.Bits == 64 })
			}
			out = append(out, c)
		}
	}
	if d == asm.MASM || d == asm.Intel && len(out) > 0 && m != "movq" {
		return out // GNU as takes the names with a size in the other syntax too
	}
	if n, ok := attNames[m]; ok {
		for _, c := range exact(n) {
			if n == "movzx" {
				c.accept = source(sizes[m[4]])
			}
			out = append(out, c)
		}
	}
	out = append(out, extension(m)...)
	for _, s := range []string{"ll", "b", "w", "l", "q", "s", "t", "x", "y", "z"} {
		base, ok := strings.CutSuffix(m, s)
		if !ok {
			continue
		}
		if base == "pushf" || base == "popf" || d == asm.Intel && (s == "l" || s == "ll" || s == "s" || s == "t") {
			continue
		}
		for _, c := range exact(base) {
			if c.accept = suffix(c.name, s); c.accept == nil {
				continue
			}
			if size := c.accept; base == "movabs" {
				c.accept = func(q *request, m match) bool { return size(q, m) && absolute(q, m) }
			}
			out = append(out, c)
		}
	}
	return out
}

// absolute demands what movabs is for: a number, or an address without a register.
func absolute(q *request, _ match) bool {
	return slices.ContainsFunc(q.Operands, func(o asm.Operand) bool {
		return o.Kind == asm.OperandImm || o.Kind == asm.OperandMem && o.Mem.Base == asm.NoReg && o.Mem.Index == asm.NoReg
	}) && slices.ContainsFunc(q.Operands, func(o asm.Operand) bool {
		return o.Kind == asm.OperandReg && (o.Reg.Bits == 64 || o.Reg.Reg == reg.RAX || isBound(o.Reg.Reg))
	})
}

var sizes = map[byte]int{'b': 8, 'w': 16, 'l': 32, 'q': 64}

var extensions = regexp.MustCompile(`^mov([sz])x?([bwl])([wlq]?)$`)

// extension reads movzbl, movslq and the like: the letters of the source and of the destination.
func extension(m string) []candidate {
	f := extensions.FindStringSubmatch(m)
	if f == nil {
		return nil
	}
	name := "mov" + f[1] + "x"
	from := sizes[f[2][0]]
	if from == 32 {
		if name += "d"; f[1] == "z" {
			return nil
		}
	}
	accept := source(from)
	if f[3] != "" {
		to := sizes[f[3][0]]
		accept = func(q *request, m match) bool { return source(from)(q, m) && q.Operands[0].Reg.Bits == to }
	}
	return []candidate{{name: name, accept: accept}}
}

// source demands a last operand of so many bits.
func source(bits int) func(*request, match) bool {
	return func(q *request, m match) bool { return m.form.operands[len(m.form.operands)-1].bits == bits }
}

// generalBits tells whether an operand is a general register of so many bits.
func (m match) generalBits(q *request, bits int) bool {
	for i, o := range m.form.operands {
		if o.kind == general && m.text[i] >= 0 && o.bits == bits {
			return true
		}
	}
	return false
}

var (
	floats   = set("fld fst fstp fadd fcom fcomp fsub fsubr fmul fdiv fdivr")
	integers = set("fild fist fistp fisttp fiadd fimul ficom ficomp fisub fisubr fidiv fidivr")
)

// suffix returns what the letters of a size after a mnemonic demand, or nil if it takes none.
func suffix(name, s string) func(*request, match) bool {
	inMemory := func(bits int) func(*request, match) bool {
		return func(_ *request, m match) bool {
			for i, o := range m.form.operands {
				if (o.kind == memory || o.kind == vectorMemory) && m.text[i] >= 0 {
					return o.bits == bits
				}
			}
			return false
		}
	}
	bits := 0
	switch {
	case floats[name]:
		bits = map[string]int{"s": 32, "l": 64, "t": 80}[s]
	case integers[name]:
		bits = map[string]int{"s": 16, "w": 16, "l": 32, "ll": 64, "q": 64}[s]
	case s == "x" || s == "y" || s == "z":
		// Only a conversion to a smaller register needs the size of its source.
		bits = map[string]int{"x": 128, "y": 256, "z": 512}[s]
		if name[0] == 'v' {
			return func(q *request, m match) bool {
				if inMemory(bits)(q, m) {
					return true
				}
				last := m.form.operands[len(m.form.operands)-1]
				return last.kind == vector && last.bits == bits
			}
		}
		return nil
	case len(s) == 1 && sizes[s[0]] != 0:
		bits = sizes[s[0]]
		if strings.HasPrefix(name, "loop") && s == "q" {
			return func(*request, match) bool { return true }
		}
		return func(q *request, m match) bool {
			// These take a register of another size than the form has: the letter is that of the text.
			if at := slices.IndexFunc(q.Operands, func(o asm.Operand) bool { return o.Kind == asm.OperandReg && between(o.Reg.Reg, reg.RAX, 32) }); at >= 0 &&
				(wider[name] && m.form.size == 0 || name == "mov" && slices.ContainsFunc(m.form.operands, func(o operand) bool { return o.kind == segment })) {
				return q.Operands[at].Reg.Bits == bits
			}
			return m.integerSize() == bits
		}
	}
	if bits == 0 {
		return nil
	}
	return inMemory(bits)
}

// integerSize is the size that the letter after a mnemonic of AT&T syntax gives, or 0.
func (m match) integerSize() int {
	if m.name == "movzx" || m.name == "movsx" || m.name == "movsxd" {
		return 0
	}
	integer := func(o operand) bool {
		return o.kind == general || o.kind == memory && o.bits <= 64 ||
			o.kind == fixed && (between(o.use.Reg, reg.RAX, 1)) && !o.hidden
	}
	if m.form.size != 0 && m.name != "crc32" {
		return m.form.size
	}
	if strings.HasSuffix(m.name, "2si") || strings.HasSuffix(m.name, "2usi") || strings.HasSuffix(m.name, "2sis") || strings.HasSuffix(m.name, "2usis") {
		return m.form.operands[0].bits // that of the result
	}
	for i := len(m.form.operands) - 1; i >= 0; i-- {
		if o := m.form.operands[i]; m.text[i] >= 0 && integer(o) {
			return o.bits
		}
	}
	for i := len(m.form.operands) - 1; i >= 0; i-- { // left out of the text, as in inb %dx
		if o := m.form.operands[i]; integer(o) && o.kind == fixed {
			return o.bits
		}
	}
	return 0
}

// repeated gives the name with a repeat prefix of an instruction that is not one on strings.
func repeated(q *request, name string) (string, error) {
	switch name {
	case "ret", "bsf", "bsr": // padding, or tzcnt and lzcnt where the processor has them
		return name, nil
	case "nop":
		if q.repeat != "repne" && len(q.Operands) == 0 {
			return "pause", nil
		}
	}
	if _, ok := parsed().names["rep_"+name]; ok && q.repeat != "repne" {
		return "rep_" + name, nil
	}
	return "", refuse(q.Form, "a %s prefix on an instruction that does not repeat", q.repeat)
}

var stringNames = regexp.MustCompile(`^(movs|cmps|stos|lods|scas|ins|outs)([bwdlq]?)$`)

// stringInstruction handles the instructions on strings. Their operands are always the same, and may
// be written or not. ok is false for any other instruction, also one of the same name.
func stringInstruction(q *request) (e asm.Effects, ok bool, err error) {
	if q.Mnemonic == "xlat" || q.Mnemonic == "xlatb" {
		if len(q.Operands) == 1 && q.Operands[0].Kind == asm.OperandMem && q.Operands[0].Mem == (asm.Mem{Base: reg.RBX, Scale: q.Operands[0].Mem.Scale}) {
			q.Operands = nil
		}
		return e, false, nil
	}
	f := stringNames.FindStringSubmatch(q.Mnemonic)
	if f == nil {
		return e, false, nil
	}
	letters := map[string]int{"b": 8, "w": 16, "d": 32, "l": 32, "q": 64}
	bits := letters[f[2]]
	if f[2] == "l" && q.Dialect != asm.ATT || f[2] == "d" && q.Dialect == asm.ATT {
		return e, false, nil
	}
	segment, different := q.segment, false
	for _, o := range q.Operands {
		size := 0
		switch {
		case o.Kind == asm.OperandMem && o.Mem == asm.Mem{Base: o.Mem.Base, Scale: o.Mem.Scale, Segment: o.Mem.Segment}:
			switch {
			case o.Mem.Base == reg.RDX && (f[1] == "ins" || f[1] == "outs"):
				continue
			case o.Mem.Base == reg.RDI && o.Mem.Segment == asm.NoReg && f[1] != "outs" && f[1] != "lods":
			case o.Mem.Base == reg.RSI && f[1] != "ins" && f[1] != "stos" && f[1] != "scas":
				if o.Mem.Segment != asm.NoReg {
					segment = o.Mem.Segment
				}
			default:
				return e, false, nil
			}
			if q.Dialect != asm.ATT {
				size = o.Bits
			}
		case o.Kind == asm.OperandReg && o.Reg == asm.RegUse{Reg: reg.RDX, Bits: 16} && (f[1] == "ins" || f[1] == "outs"):
			continue
		case o.Kind == asm.OperandReg && o.Reg == asm.RegUse{Reg: reg.RAX, Bits: o.Reg.Bits} && (f[1] == "stos" || f[1] == "lods" || f[1] == "scas"):
			size = o.Reg.Bits
		default:
			return e, false, nil
		}
		if bits == 0 {
			bits = size
		}
		different = different || size != 0 && size != bits
	}
	if different {
		return e, true, refuse(q.Form, "operands of different sizes")
	}
	name := f[1] + map[int]string{8: "b", 16: "w", 32: "d", 64: "q"}[bits]
	if q.repeat != "" {
		prefix := "rep"
		if f[1] == "cmps" || f[1] == "scas" {
			if prefix = "repe"; q.repeat == "repne" {
				prefix = "repne"
			}
		}
		name = prefix + "_" + name
	}
	for _, i := range parsed().names[name] {
		form := parsed().forms[i]
		if len(form.operands) == 0 || !form.operands[0].hidden { // cmpsd and movsd of vectors
			continue
		}
		m := match{name: name, form: form, text: make([]int, len(form.operands))}
		for i := range m.text {
			m.text[i] = -1
		}
		if e, err = effects(q, m); err != nil {
			return e, true, err
		}
		for i := range e.Memory {
			if q.repeat != "" {
				e.Memory[i].Bytes, e.Memory[i].Maybe = 0, true
			}
			if e.Memory[i].Mem.Base == reg.RSI && segment != asm.NoReg {
				e.Memory[i].Mem.Segment = segment
				e.Reads = append(e.Reads, whole(segment))
				e.Addressing = append(e.Addressing, segment)
			}
			a := asm.RegUse{Reg: reg.RAX, Bits: bits}
			switch {
			case f[1] == "stos":
				e.Memory[i].Stored = []asm.Stored{{Bytes: bits / 8, From: asm.Expr{Kind: asm.ExprReg, Reg: reg.RAX}}}
			case f[1] == "lods" && q.repeat == "":
				e.Moves = append(e.Moves, asm.Move{To: a, From: asm.Expr{Kind: asm.ExprLoad, Mem: e.Memory[i].Mem}})
			}
		}
		return e, true, nil
	}
	return e, true, refuse(q.Form, "the text leaves the size of the access open")
}
