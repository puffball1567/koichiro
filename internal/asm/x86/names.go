package x86

import (
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// names holds every register by the name it is written with, in lower case and without %.
var names = map[string]asm.RegUse{}

type part struct {
	reg       asm.Reg
	low, bits int
}

// spelled is the name of a part of a register, the inverse of names.
var spelled = map[part]string{}

func define(name string, r asm.Reg, low, bits int) {
	names[name] = asm.RegUse{Reg: r, Low: low, Bits: bits}
	if _, ok := spelled[part{r, low, bits}]; !ok && r != reg.Other {
		spelled[part{r, low, bits}] = name
	}
}

func init() {
	for i, n := range []string{"ax", "cx", "dx", "bx", "sp", "bp", "si", "di"} {
		r := reg.RAX + asm.Reg(i)
		define("r"+n, r, 0, 64)
		define("e"+n, r, 0, 32)
		define(n, r, 0, 16)
		if i < 4 {
			define(n[:1]+"l", r, 0, 8)
			define(n[:1]+"h", r, 8, 8)
		} else {
			define(n+"l", r, 0, 8)
		}
	}
	for i := 8; i <= 31; i++ {
		n, r := "r"+strconv.Itoa(i), reg.R8+asm.Reg(i-8)
		define(n, r, 0, 64)
		define(n+"d", r, 0, 32)
		define(n+"w", r, 0, 16)
		define(n+"b", r, 0, 8)
	}
	for i := 0; i < 32; i++ {
		n := strconv.Itoa(i)
		define("zmm"+n, reg.ZMM0+asm.Reg(i), 0, 512)
		define("ymm"+n, reg.ZMM0+asm.Reg(i), 0, 256)
		define("xmm"+n, reg.ZMM0+asm.Reg(i), 0, 128)
	}
	define("st", reg.ST0, 0, 80)
	for i := 0; i < 8; i++ {
		n := strconv.Itoa(i)
		define("k"+n, reg.K0+asm.Reg(i), 0, 64)
		define("tmm"+n, reg.TMM0+asm.Reg(i), 0, 8192)
		define("st("+n+")", reg.ST0+asm.Reg(i), 0, 80)
		define("mm"+n, reg.ST0+asm.Reg(i), 0, 64)
	}
	define("rip", reg.RIP, 0, 64)
	define("eip", reg.RIP, 0, 32)
	define("fs", reg.FS, 0, 16)
	define("gs", reg.GS, 0, 16)
	for _, n := range []string{"cs", "ds", "es", "ss"} {
		define(n, reg.Other, 0, 16)
	}
	for i := 0; i < 16; i++ {
		define("cr"+strconv.Itoa(i), reg.Other, 0, 64)
		define("dr"+strconv.Itoa(i), reg.Other, 0, 64)
		define("db"+strconv.Itoa(i), reg.Other, 0, 64) // the same in AT&T syntax
	}
	for i := 0; i < 4; i++ {
		define("bnd"+strconv.Itoa(i), reg.Other, 0, 128)
	}
}

// Lookup reads the name of a register in any case, with or without %. The registers that have no
// number of their own, such as cr0 or ds, are parts of reg.Other.
func (*reader) Lookup(name string) (asm.RegUse, bool) {
	u, ok := names[strings.ToLower(strings.TrimPrefix(name, "%"))]
	return u, ok
}

func (*reader) RegName(r asm.Reg) string {
	if n, ok := r.Bound(); ok {
		return "%" + strconv.Itoa(n)
	}
	switch {
	case r >= reg.RAX && r <= reg.R31, r == reg.RIP:
		return spelled[part{r, 0, 64}]
	case r >= reg.ZMM0 && r < reg.K0:
		return spelled[part{r, 0, 512}]
	case r >= reg.K0 && r < reg.TMM0:
		return spelled[part{r, 0, 64}]
	case r >= reg.TMM0 && r < reg.ST0:
		return spelled[part{r, 0, 8192}]
	case r >= reg.ST0 && r < reg.RIP:
		return "st(" + strconv.Itoa(int(r-reg.ST0)) + ")"
	case r == reg.FS:
		return "fs"
	case r == reg.GS:
		return "gs"
	case r == reg.Other:
		return "other"
	}
	return ""
}

func isGeneral(r asm.Reg) bool { return r >= reg.RAX && r <= reg.R31 }
func isVector(r asm.Reg) bool  { return r >= reg.ZMM0 && r < reg.K0 }
