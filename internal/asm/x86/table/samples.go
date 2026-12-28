package table

import (
	"fmt"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Samples returns an instruction for every form of the tables, and a second one for a broadcast,
// always in the same order. Text is what an assembler reads; the rest is as a reader fills it in.
func Samples() []asm.Form {
	var out []asm.Form
	eachSample(func(_ string, _ *form, first asm.Form, _ choice) { out = append(out, first) })
	return out
}

// Variants returns for each of Samples the same form with other operands: with the registers that
// instructions use unnamed, with high bytes, with one register for several operands, and with the
// immediates where the behaviour may change.
func Variants() [][]asm.Form {
	var out [][]asm.Form
	eachSample(func(name string, f *form, first asm.Form, c choice) { out = append(out, variants(name, f, first, c)) })
	return out
}

// choice is which operands a sample has.
type choice struct {
	broadcast, indexed bool
	registers          byte  // 0; 'l' from rax on, 'h' high bytes, 's' the same for all, 'b' the base first
	twice              bool  // the base is the index too
	imm                int64 // 0 for the usual
	zero               bool  // the immediate is 0
	unmasked           bool  // no mask where there may be one
}

func eachSample(yield func(string, *form, asm.Form, choice)) {
	var order []string
	for n := range parsed().names {
		order = append(order, n)
	}
	slices.Sort(order)
	n := 0
	for _, name := range order {
		for _, i := range parsed().names[name] {
			f := parsed().forms[i]
			broadcasts := []bool{false}
			if slices.ContainsFunc(f.operands, func(o operand) bool { return o.element != 0 }) {
				broadcasts = append(broadcasts, true)
			}
			for _, b := range broadcasts {
				c := choice{broadcast: b, indexed: n%3 == 0} // every third address has an index and a displacement
				yield(name, f, sample(name, f, c), c)
				n++
			}
		}
	}
}

func variants(name string, f *form, first asm.Form, c choice) []asm.Form {
	if f.tags["apx"] {
		return nil
	}
	var out []asm.Form
	seen := map[string]bool{first.Text: true}
	add := func(change func(*choice)) {
		c := c
		change(&c)
		if v := sample(name, f, c); !seen[v.Text] {
			seen[v.Text] = true
			out = append(out, v)
		}
	}
	for _, r := range "lhsb" {
		add(func(c *choice) { c.registers = byte(r) })
	}
	add(func(c *choice) { c.unmasked = true })
	add(func(c *choice) { c.indexed = !c.indexed })
	add(func(c *choice) { c.indexed, c.twice = true, true })
	if slices.ContainsFunc(f.operands, func(o operand) bool { return o.kind == immediate }) {
		bits := int64(max(f.size, 8))
		for _, n := range []int64{1, bits - 1, bits, bits + 1, 127, 128, 255, -1} {
			add(func(c *choice) { c.imm = n })
		}
		add(func(c *choice) { c.zero = true })
	}
	return out
}

// spelling is how a name of the tables is written where it is not a mnemonic itself.
var spelling = pairs(`ret_far retf  call_far lcall  jmp_far ljmp  pushf pushfw  popf popfw  fdisi8087 fdisi
	feni8087 feni  pcmpistri64 pcmpistri  fsetpm287 fsetpm  pcmpestri64 pcmpestriq  pcmpestrm64 pcmpestrmq  vpcmpestri64 vpcmpestriq
	vpcmpestrm64 vpcmpestrmq`)

var memoryWords = map[int]string{8: "byte", 16: "word", 32: "dword", 48: "fword", 64: "qword", 80: "tbyte", 128: "xmmword",
	256: "ymmword", 512: "zmmword"}

// sample writes a form with a different register for each operand, none of them one that an
// instruction uses without naming it.
func sample(name string, f *form, c choice) asm.Form {
	out := asm.Form{Line: 1, Dialect: asm.Intel, Mnemonic: name}
	for _, p := range []string{"rep", "repe", "repne"} {
		if rest, ok := strings.CutPrefix(name, p+"_"); ok {
			out.Prefixes, out.Mnemonic = []string{p}, rest
		}
	}
	if n, ok := spelling[name]; ok {
		out.Mnemonic = n
	}
	if f.tags["nf"] && !strings.HasPrefix(name, "cfcmov") {
		out.Prefixes = append(out.Prefixes, "{nf}")
	}
	mask := f.tags["k!"] || f.tags["k"] && !c.unmasked
	var words []string
	for i, o := range f.operands {
		if o.hidden || o.kind == fixed && o.name == "st0" && leavesOutST(name, f) {
			continue
		}
		n := asm.Reg(i)
		t := asm.Operand{Kind: asm.OperandReg, Reg: asm.RegUse{Bits: o.bits}}
		switch o.kind {
		case general:
			first := 9
			if f.tags["apx"] {
				first = 17 // only these need the encoding
			}
			t = generalRegister(first, i, o.bits, c)
		case vector:
			first := 3
			if o.count > 1 {
				first = 8 - i // the first of a group
			} else {
				first = place(first, i, c)
			}
			t.Reg.Reg = reg.ZMM0 + asm.Reg(first) + n
			t.Name = fmt.Sprintf("%smm%d", map[int]string{128: "x", 256: "y", 512: "z"}[o.bits], first+i)
		case mmx:
			first := place(1, i, c)
			t.Reg.Reg, t.Name = reg.ST0+asm.Reg(first)+n, fmt.Sprintf("mm%d", first+i)
		case opmask:
			first := 2
			t.Reg.Reg, t.Name = reg.K0+asm.Reg(first)+n, fmt.Sprintf("k%d", first+i)
		case tile:
			t.Reg.Reg, t.Name = reg.TMM0+2+n, fmt.Sprintf("tmm%d", 2+i)
		case stack87:
			t.Reg.Reg, t.Name = reg.ST0+1+n, fmt.Sprintf("st(%d)", 1+i)
		case segment, control, debug, bounds:
			t.Reg.Reg = reg.Other
			t.Name = map[kind]string{segment: "ds", control: "cr4", debug: "dr7", bounds: "bnd1"}[o.kind]
		case fixed:
			t.Reg, t.Name = o.use, o.name
			if o.use.Reg == asm.NoReg {
				t.Reg.Reg = reg.Other
			}
			if o.name == "st0" {
				t.Name = "st"
			}
		case memory, vectorMemory, address:
			base, index := asm.RegUse{Reg: reg.R8 + 6}, asm.RegUse{Reg: reg.R8 + 7}
			baseName, indexName, scale := "r14", "r15", 2
			if c.registers == 'l' || c.registers == 'h' {
				base.Reg, index.Reg, baseName, indexName = reg.RDI, reg.RBP, "rdi", "rbp"
			}
			if c.twice {
				index, indexName, scale = base, baseName, 1
			}
			t = asm.Operand{Kind: asm.OperandMem, Bits: o.bits, Mem: asm.Mem{Base: base.Reg}}
			at := "[" + baseName
			switch {
			case o.kind == vectorMemory:
				t.Mem.Index, t.Mem.Scale, t.Mem.Unknown = reg.ZMM0+9, 4, true
				at += "+" + string(o.index) + "mm9*4"
			case c.indexed || o.kind == address || o.bits == 0:
				t.Mem.Index, t.Mem.Scale, t.Mem.Disp = index.Reg, scale, 64
				at += fmt.Sprintf("+%s*%d+64", indexName, scale)
			}
			t.Name = at + "]"
			if c.broadcast {
				t.Broadcast, t.Bits = true, o.element
				t.Name += fmt.Sprintf("{1to%d}", o.bits/o.element)
			}
			if w := memoryWords[t.Bits]; w != "" && o.kind != address && !sizeless[name] && !f.tags["hint"] {
				t.Name = w + " ptr " + t.Name
			}
		case immediate:
			t = asm.Operand{Kind: asm.OperandImm, Imm: 3, Name: "3"}
			if c.imm != 0 || c.zero {
				t.Imm, t.Name = c.imm, fmt.Sprint(c.imm)
			}
			if name == "enter" {
				t.Imm, t.Name = 32*int64(1-i), fmt.Sprint(32*(1-i))
			}
		case one:
			t = asm.Operand{Kind: asm.OperandImm, Imm: 1, Name: "1"}
		case target:
			t = asm.Operand{Kind: asm.OperandTarget, Dest: asm.Dest{Symbol: "there"}, Name: "there"}
		}
		word := t.Name
		if t.Kind != asm.OperandReg {
			t.Name = ""
		}
		if mask && len(out.Operands) == 0 {
			t.Mask = reg.K0 + 1
			word += "{k1}"
		}
		words = append(words, word)
		out.Operands = append(out.Operands, t)
	}
	if f.tags["round"] || f.tags["sae"] {
		w := "sae"
		if f.tags["round"] {
			w = "rn-sae"
		}
		// The word stands after the last register, before an immediate.
		at := len(words)
		for at > 0 && out.Operands[at-1].Kind == asm.OperandImm {
			at--
		}
		place := at
		if strings.HasPrefix(name, "vcvtsi2") || strings.HasPrefix(name, "vcvtusi2") {
			place-- // written before the general register
		}
		words = slices.Insert(words, place, "{"+w+"}")
		out.Operands = slices.Insert(out.Operands, at, asm.Operand{Kind: asm.OperandOther, Name: w})
	}
	if f.size == 16 && (f.push|f.pop) != 0 && !slices.ContainsFunc(f.operands, func(o operand) bool { return o.kind == general || o.kind == memory }) &&
		len(out.Operands) > 0 {
		out = inATT(out, f)
		out.Mnemonic += "w" // the only way to write the size
		out.Text = strings.Replace(out.Text, name, name+"w", 1)
		return out
	}
	if f.tags["apx"] || c.broadcast && strings.HasPrefix(name, "vgf2p8affine") ||
		slices.ContainsFunc(f.operands, func(o operand) bool { return o.kind == vectorMemory }) {
		return inATT(out, f)
	}
	out.Text = strings.TrimSpace(strings.Join(append(slices.Clone(out.Prefixes), out.Mnemonic), " ") + " " + strings.Join(words, ", "))
	return out
}

// place moves the number of a register so that place+i is the one that is asked for.
func place(first, i int, c choice) int {
	switch c.registers {
	case 'l', 'h':
		return 0
	case 's':
		return first - i
	}
	return first
}

// generalRegister is the operand i in a general register, r9 for the first if first is 9.
func generalRegister(first, i, bits int, c choice) asm.Operand {
	n, low := first+i, 0
	switch c.registers {
	case 'l', 'h':
		n = i // rax, rcx, rdx, rbx, and rsi for what is a fifth
		if n >= 4 {
			n = 6
		}
		if c.registers == 'h' && bits == 8 && n < 4 {
			low = 8
		}
	case 's':
		n = first
	case 'b':
		if n = 14; i > 0 {
			n = 9 + i
		}
	}
	name := fmt.Sprintf("r%d%s", n, map[int]string{8: "b", 16: "w", 32: "d"}[bits])
	if n < 8 {
		two := []string{"ax", "cx", "dx", "bx", "sp", "bp", "si", "di"}[n]
		switch {
		case low == 8:
			name = two[:1] + "h"
		case bits == 8:
			name = strings.TrimSuffix(two, "x") + "l"
		default:
			name = map[int]string{16: "", 32: "e", 64: "r"}[bits] + two
		}
	}
	return asm.Operand{Kind: asm.OperandReg, Name: name, Reg: asm.RegUse{Reg: reg.RAX + asm.Reg(n), Low: low, Bits: bits}}
}

// leavesOutST: the instruction is written without st, though the tables have it.
func leavesOutST(name string, f *form) bool {
	return oneStack[name] || slices.ContainsFunc(f.operands, func(o operand) bool { return o.kind == memory })
}

var oneStack = set("fcom fcomp fld fst fstp fucom fucomp fxch")

// inATT writes a sample in AT&T syntax. The registers that came with APX need it: in the other syntax
// an assembler that does not know them takes their names for symbols.
func inATT(out asm.Form, f *form) asm.Form {
	out.Dialect = asm.ATT
	var words []string
	memory, register, index, ratio := 0, false, byte(0), 0
	for _, o := range f.operands {
		if o.kind == vectorMemory {
			index = o.index
		}
		if o.element != 0 {
			ratio = o.bits / o.element
		}
	}
	for i, o := range out.Operands {
		word := "$" + fmt.Sprint(o.Imm)
		switch o.Kind {
		case asm.OperandReg:
			word = "%" + o.Name
			register = register || between(o.Reg.Reg, reg.R8, 24)
		case asm.OperandMem:
			base := map[asm.Reg]string{reg.RDI: "rdi", reg.R8 + 6: "r14"}[o.Mem.Base]
			word = "(%" + base + ")"
			switch {
			case o.Mem.Unknown:
				word = fmt.Sprintf("(%%%s,%%%cmm9,4)", base, index)
			case o.Mem.Index != asm.NoReg:
				at := map[asm.Reg]string{reg.RBP: "rbp", reg.R8 + 7: "r15", o.Mem.Base: base}[o.Mem.Index]
				word = fmt.Sprintf("%d(%%%s,%%%s,%d)", o.Mem.Disp, base, at, o.Mem.Scale)
			}
			memory = o.Bits
			out.Operands[i].Bits = 0
		case asm.OperandTarget:
			word = o.Dest.Symbol
		case asm.OperandOther:
			word = "{" + o.Name + "}"
		}
		if o.Broadcast {
			word += fmt.Sprintf("{1to%d}", ratio)
		}
		if o.Mask != asm.NoReg {
			word += "{%k1}"
		}
		words = append([]string{word}, words...)
	}
	if letter := map[int]string{8: "b", 16: "w", 32: "l", 64: "q"}[memory]; memory != 0 && f.tags["apx"] && (!register || out.Mnemonic == "crc32") {
		out.Mnemonic += letter
	}
	out.Text = strings.TrimSpace(strings.Join(append(slices.Clone(out.Prefixes), out.Mnemonic), " ") + " " + strings.Join(words, ", "))
	return out
}
