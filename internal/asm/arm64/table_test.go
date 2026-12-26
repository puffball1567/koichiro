package arm64

import (
	"errors"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

// small is a table of a few instructions, as far as the tests of the text need them.
type small struct{}

var errForm = errors.New("no form of the instruction has these operands")

// shape writes the kinds of the operands: a letter for the family of a register, [ for memory, # for a
// number, > for a target, c for a word and { for a list.
func shape(f asm.Form) string {
	var b strings.Builder
	for _, o := range f.Operands {
		switch o.Kind {
		case asm.OperandReg:
			b.WriteByte(o.Name[0])
		case asm.OperandMem:
			b.WriteByte('[')
		case asm.OperandImm:
			b.WriteByte('#')
		case asm.OperandTarget:
			b.WriteByte('>')
		case asm.OperandOther:
			b.WriteByte('c')
		case asm.OperandList:
			b.WriteByte('{')
		}
	}
	return b.String()
}

var shapes = map[string]string{
	"nop": " ", "ret": " ", "wfe": " ", "isb": "  c", "dmb": "c", "dsb": "c", "svc": "#", "brk": "#",
	"mov": "xx x# ww w# xs sx wx vv vw vx zz pp zpw", "add": "xx# xxx xxw ww# www sx# xs# ss# vvv zzz", "sub": "xx# xxx ss#",
	"cmp": "xx x# ww w#", "csel": "xxxc wwwc", "adr": "x#", "adrp": "x#",
	"ldr": "x[ w[ d[ q[ z[ p[", "str": "x[ w[ d[ q[ z[ p[", "ldp": "xx[ ww[", "stp": "xx[ ww[",
	"ld1": "{[", "st1": "{[", "ldxr": "x[ w[", "stlxr": "wx[ ww[", "prfm": "c[",
	"b": ">", "bl": ">", "b.eq": ">", "b.ne": ">", "cbz": "x> w>", "cbnz": "x> w>", "tbz": "x#> w#>", "br": "x", "blr": "x",
	"mrs": "xc", "msr": "cx", "ptrue": "pc p", "fmla": "vvv zpzz", "fadd": "ddd vvv", "movk": "x#", "cpyp": "[[x",
}

func (small) Effects(f asm.Form) (asm.Effects, error) {
	var e asm.Effects
	known, ok := shapes[f.Mnemonic]
	if !ok {
		return e, errors.New("the instruction is not known")
	}
	s := shape(f)
	if s == "" {
		if strings.HasPrefix(known, " ") || strings.Contains(known, "  ") {
			if f.Mnemonic == "ret" {
				e.Flow = asm.Return
			}
			return e, nil
		}
		return e, errForm
	}
	if !slices.Contains(strings.Fields(known), s) {
		return e, errForm
	}
	size, loads := 0, strings.HasPrefix(f.Mnemonic, "ld")
	stores := strings.HasPrefix(f.Mnemonic, "st")
	for i, o := range f.Operands {
		switch o.Kind {
		case asm.OperandReg:
			size += o.Reg.Bits / 8
			if i == 0 && !stores && f.Mnemonic != "cmp" && !strings.HasPrefix(f.Mnemonic, "cb") && f.Mnemonic != "tbz" && !strings.HasPrefix(f.Mnemonic, "br") && f.Mnemonic != "blr" ||
				i == 1 && f.Mnemonic == "ldp" {
				e.Writes = append(e.Writes, o.Reg)
			} else {
				e.Reads = append(e.Reads, o.Reg)
			}
		case asm.OperandTarget:
			e.Dest, e.Flow = o.Dest, asm.Branch
			switch f.Mnemonic {
			case "b":
				e.Flow = asm.Jump
			case "bl":
				e.Flow = asm.Call
			}
		case asm.OperandMem:
			for _, r := range []asm.Reg{o.Mem.Base, o.Mem.Index} {
				if r != asm.NoReg {
					e.Reads = append(e.Reads, asm.RegUse{Reg: r, Bits: 64})
				}
			}
			if f.Mnemonic == "stlxr" {
				size -= 4
			}
			e.Memory = append(e.Memory, asm.Access{Mem: o.Mem, Bytes: size, Read: loads, Write: stores})
			step := o.Imm
			if o.Update == asm.PreIndex {
				step = o.Mem.Disp
			}
			switch {
			case o.Update == asm.NoUpdate:
			case o.Mem.Base == reg.SP:
				e.Stack = step
			default:
				base := asm.RegUse{Reg: o.Mem.Base, Bits: 64}
				e.Writes = append(e.Writes, base)
				if o.Reg.Reg == asm.NoReg {
					e.Moves = append(e.Moves, asm.Move{To: base, From: asm.Expr{Kind: asm.ExprReg, Reg: base.Reg, Const: step}})
				} else {
					e.Reads = append(e.Reads, o.Reg)
				}
			}
		}
	}
	if len(f.Operands) > 1 && f.Operands[0].Kind == asm.OperandReg && f.Operands[0].Reg.Bits == 64 && len(e.Writes) > 0 {
		to, last := e.Writes[0], f.Operands[len(f.Operands)-1]
		switch {
		case f.Mnemonic == "mov" && last.Kind == asm.OperandReg:
			e.Moves = append(e.Moves, asm.Move{To: to, From: asm.Expr{Kind: asm.ExprReg, Reg: last.Reg.Reg}})
		case f.Mnemonic == "mov":
			e.Moves = append(e.Moves, asm.Move{To: to, From: asm.Expr{Kind: asm.ExprConst, Const: last.Imm}})
		case f.Mnemonic == "add" && last.Kind == asm.OperandImm:
			e.Moves = append(e.Moves, asm.Move{To: to, From: asm.Expr{Kind: asm.ExprReg, Reg: f.Operands[1].Reg.Reg, Const: last.Imm}})
		case last.Kind == asm.OperandImm && last.Symbol != "":
			e.Moves = append(e.Moves, asm.Move{To: to, From: asm.Expr{Kind: asm.ExprAddress, Mem: asm.Mem{Symbol: last.Symbol, Disp: last.Imm}}})
		}
	}
	return e, nil
}
