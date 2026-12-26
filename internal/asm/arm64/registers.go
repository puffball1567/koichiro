package arm64

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/arm64/reg"
)

// The sizes in bits where the architecture leaves the length of a vector open: the largest allowed.
const (
	vectorBits    = 2048
	predicateBits = vectorBits / 8
	arrayBits     = vectorBits * vectorBits / 8
	tableBits     = 512 // zt0
)

// register is a register as the text names it: a family, such as w or v, and the whole register.
type register struct {
	family string // x w sp wsp xzr wzr b h s d q v z p pn za zt0
	reg    asm.Reg
	name   string
}

var scalarBits = map[string]int{"b": 8, "h": 16, "s": 32, "d": 64, "q": 128}

var tiles = map[string]int{"b": 1, "h": 2, "s": 4, "d": 8, "q": 16}

var fixedNames = map[string]register{
	"sp": {"sp", reg.SP, "sp"}, "wsp": {"wsp", reg.SP, "wsp"},
	"xzr": {"xzr", reg.XZR, "xzr"}, "wzr": {"wzr", reg.XZR, "wzr"},
	"fp": {"x", reg.X0 + 29, "x29"}, "lr": {"x", reg.X30, "x30"},
	"ip0": {"x", reg.X0 + 16, "x16"}, "ip1": {"x", reg.X0 + 17, "x17"},
	"za": {"za", reg.ZA, "za"}, "zt0": {"zt0", reg.ZT0, "zt0"},
}

// named reads the name of a register without an arrangement.
func named(name string) (register, bool) {
	name = strings.ToLower(name)
	if r, ok := fixedNames[name]; ok {
		return r, true
	}
	digits := strings.IndexAny(name, "0123456789")
	if digits <= 0 {
		return register{}, false
	}
	family, number := name[:digits], name[digits:]
	if family == "za" { // a tile, or its horizontal or vertical slices
		number = strings.TrimSuffix(strings.TrimSuffix(number, "h"), "v")
	}
	n, err := strconv.Atoi(number)
	if err != nil || strconv.Itoa(n) != number {
		return register{}, false
	}
	first, last := asm.NoReg, 31
	switch family {
	case "x", "w":
		first, last = reg.X0, 30
	case "b", "h", "s", "d", "q", "v", "z":
		first = reg.Z0
	case "p", "pn":
		first, last = reg.P0, 15
	case "za":
		if n > 15 {
			return register{}, false
		}
		return register{"za", reg.ZA, name}, true
	default:
		return register{}, false
	}
	if n > last {
		return register{}, false
	}
	return register{family, first + asm.Reg(n), name}, true
}

// use is the part of the register that the text names, for a register without lane.
func (r register) use(arrangement string) asm.RegUse {
	bits := scalarBits[r.family]
	switch r.family {
	case "x", "sp", "xzr":
		bits = 64
	case "w", "wsp", "wzr":
		bits = 32
	case "v":
		if bits = 128; len(arrangement) > 1 {
			bits = arrangementBits(arrangement)
		}
	case "z":
		bits = vectorBits
	case "p", "pn":
		bits = predicateBits
	case "za":
		bits = arrayBits
	case "zt0":
		bits = tableBits
	}
	return asm.RegUse{Reg: r.reg, Bits: bits}
}

// arrangementBits is the size of all elements together, such as 64 for 2s.
func arrangementBits(arrangement string) int {
	last := len(arrangement) - 1
	count, err := strconv.Atoi(arrangement[:last])
	if err != nil {
		count = 1
	}
	return count * scalarBits[arrangement[last:]]
}

// arranged says whether a family can have an arrangement. Those below 64 bits need a lane.
func (r register) arranged(arrangement string, lane bool) bool {
	switch arrangement {
	case "":
		return true
	case "8b", "16b", "4h", "8h", "2s", "4s", "1d", "2d", "1q":
		return r.family == "v" && !lane
	case "2h":
		return r.family == "v"
	case "2b", "4b":
		return r.family == "v" && lane
	case "b", "h", "s", "d", "q":
		switch r.family {
		case "v":
			return lane && arrangement != "q"
		case "z", "p", "pn":
			return true
		case "za":
			number := strings.TrimRight(strings.TrimPrefix(r.name, "za"), "hv")
			if number == "" {
				return true
			}
			n, err := strconv.Atoi(number)
			return err == nil && n < tiles[arrangement]
		}
	}
	return false
}

func (r reader) Lookup(name string) (asm.RegUse, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "ffr" {
		return asm.RegUse{Reg: reg.FFR, Bits: predicateBits}, true
	}
	base, arrangement, dotted := strings.Cut(name, ".")
	found, ok := named(base)
	if !ok || dotted && (arrangement == "" || !found.arranged(arrangement, false)) {
		return asm.RegUse{}, false
	}
	return found.use(arrangement), true
}

func (r reader) RegName(of asm.Reg) string {
	if n, ok := of.Bound(); ok {
		return fmt.Sprintf("%%%d", n)
	}
	switch {
	case of >= reg.X0 && of <= reg.X30:
		return fmt.Sprintf("x%d", of-reg.X0)
	case of >= reg.Z0 && of < reg.P0:
		return fmt.Sprintf("z%d", of-reg.Z0)
	case of >= reg.P0 && of < reg.FFR:
		return fmt.Sprintf("p%d", of-reg.P0)
	}
	switch of {
	case reg.SP:
		return "sp"
	case reg.XZR:
		return "xzr"
	case reg.FFR:
		return "ffr"
	case reg.ZA:
		return "za"
	case reg.ZT0:
		return "zt0"
	case reg.PC:
		return "pc"
	case reg.Other:
		return "the state of the processor"
	}
	return fmt.Sprintf("register %d", of)
}
