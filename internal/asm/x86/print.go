package x86

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func itoa(n int) string { return strconv.Itoa(n) }

// What the compiler puts in the place of an operand is text, and may be glued to the text around it,
// as in %%xmm%c0 or thunk_%V1. So the operands are printed as the compiler does before anything is
// read. Only what is not known yet stays a Placeholder, with one of these in place of the modifier:
//
//	r<low>.<bits>  a register, in ATT syntax with the % before it
//	m<bits>        an operand in memory; 0 bits where the compiler prints no size
//	i, n           the value of an immediate without $ or offset, and its negative
//	l              a label
func (r *reader1) print(s string) (string, error) {
	if !strings.Contains(s, "\u27e8") {
		return s, nil
	}
	var b []byte
	for s != "" {
		n, modifier, rest, ok := asm.CutPlaceholder(s)
		if !ok {
			if strings.HasPrefix(s, "\u27e8") {
				return "", errors.New("operand of the compiler that cannot be read")
			}
			b = append(b, s[0])
			s = s[1:]
			continue
		}
		s = rest
		if n >= len(r.src.Bound) {
			return "", fmt.Errorf("operand %d does not exist", n)
		}
		percent := r.src.Dialect == asm.ATT && len(b) > 0 && b[len(b)-1] == '%'
		text, err := r.printOne(n, modifier, percent)
		if err != nil {
			return "", fmt.Errorf("operand %%%s%d: %w", modifier, n, err)
		}
		if percent {
			b = b[:len(b)-1]
		}
		b = append(b, text...)
	}
	return string(b), nil
}

var suffixes = map[int]string{8: "b", 16: "w", 32: "l", 64: "q"}

var widths = map[string]int{"b": 8, "w": 16, "k": 32, "q": 64, "x": 128, "t": 256, "g": 512}

// printOne prints operand n. percent: a % stands before it, which the result replaces.
func (r *reader1) printOne(n int, modifier string, percent bool) (string, error) {
	b, att := r.src.Bound[n], r.src.Dialect == asm.ATT
	unknown := errors.New("modifier that is not known for this kind of operand")
	if percent && (modifier != "V" || b.Class != asm.InRegister) {
		return "", errors.New("% before an operand that is no naked register")
	}
	switch modifier { // of the size of the operand, and nothing of its place
	case "z", "B", "W", "L", "Q", "S", "T":
		if !att {
			return "", nil
		}
		if modifier != "z" {
			return strings.ToLower(modifier), nil
		}
		integer := b.Class != asm.InRegister || fileOf(b) == asm.General || fileOf(b) == asm.AnyFile
		if s := suffixes[b.Bits]; s != "" && b.Class != asm.JumpLabel && integer {
			return s, nil
		}
		return "", fmt.Errorf("no suffix for a value of %d bits", b.Bits)
	}
	at, err := r.placeOf(n)
	if err != nil {
		return "", err
	}
	if n = at; b.Class == asm.InRegister {
		root := r.src.Bound[at]
		if b.Reg == asm.NoReg {
			b.Reg = root.Reg
		}
		if b.File == asm.AnyFile {
			b.File = root.File
		}
		if b.Reg != root.Reg || b.File != root.File && root.File != asm.AnyFile {
			return "", errors.New("operands that share a place are in different registers")
		}
	}
	own := func(kind string) string { return asm.Placeholder(n, kind) }
	switch b.Class {
	case asm.JumpLabel:
		if modifier == "" || modifier == "l" {
			return own("l"), nil
		}
	case asm.Immediate:
		value, bare := own("i"), true
		switch modifier {
		case "", "b", "w", "k", "q":
			bare = false
		case "c", "P", "p":
		case "n":
			value = own("n")
		case "a":
			if !att && b.Known {
				return "", errors.New("compilers disagree on whether it is an address")
			}
			if !att {
				return "[rip+" + value + "]", nil
			}
		default:
			return "", unknown
		}
		if b.Known {
			value = strconv.FormatInt(b.Value, 10)
			if modifier == "n" {
				value = strconv.FormatInt(-b.Value, 10)
			}
		}
		switch {
		case bare:
			return value, nil
		case att:
			return "$" + value, nil
		case b.Known:
			return value, nil
		}
		return "offset " + value, nil
	case asm.InMemory:
		bits, sized := widths[modifier]
		switch {
		case att && sized || modifier == "P":
			bits = 0
		case sized:
		case modifier == "" || modifier == "H" || modifier == "A":
			switch b.Bits {
			case 8, 16, 32, 64, 80, 128:
				bits = b.Bits
			}
			if att {
				bits = 0
			}
		default:
			return "", unknown
		}
		text := own("m" + itoa(bits))
		if modifier == "H" {
			text = "8+" + text
		}
		if modifier == "A" && att {
			text = "*" + text
		}
		return text, nil
	case asm.InRegister:
		return r.printRegister(n, b, modifier, percent)
	}
	return "", unknown
}

func (r *reader1) printRegister(n int, b asm.Binding, modifier string, percent bool) (string, error) {
	att := r.src.Dialect == asm.ATT
	low, bits := 0, widths[modifier]
	file := fileOf(b)
	wanted := asm.General
	switch modifier {
	case "h":
		low, bits = 8, 8
	case "V":
		bits = 64
	case "x", "t", "g":
		wanted = asm.Vector
	case "", "a", "A", "P":
		if wanted = file; modifier != "" && wanted != asm.AnyFile {
			wanted = asm.General
		}
		if b.Bits <= 0 {
			return "", errors.New("the size of the value is not known")
		}
		switch file {
		case asm.Vector:
			bits = roundUp(128, b.Bits)
		case asm.Mask, asm.MMX:
			bits = 64
		case asm.X87:
			bits = 80
		case asm.Tile:
			bits = 8192
		case asm.General:
			bits = min(roundUp(8, b.Bits), 64) // of a pair, the first
		default:
			bits = roundUp(8, b.Bits)
		}
	default:
		if bits == 0 {
			return "", errors.New("modifier that is not known for this kind of operand")
		}
	}
	if file != wanted && file != asm.AnyFile {
		return "", errors.New("modifier for another kind of register")
	}
	text := asm.Placeholder(n, fmt.Sprintf("r%d.%d", low, bits))
	if b.Reg != asm.NoReg {
		name := spelled[part{b.Reg, low, bits}]
		if name == "" {
			return "", errors.New("the register has no part of this size")
		}
		text = name
		if att && (modifier != "V" || percent) {
			text = "%" + name
		}
	} else if modifier == "V" && att && !percent {
		return "", errors.New("the name of a register that is not chosen yet")
	}
	switch {
	case modifier == "a" && att:
		text = "(" + text + ")"
	case modifier == "a":
		return "", errors.New("compilers disagree on whether it is an address")
	case modifier == "A" && att:
		text = "*" + text
	}
	return text, nil
}

// roundUp is the first of bits, 2*bits and so on that n fits in.
func roundUp(bits, n int) int {
	for bits < n && bits < 1<<20 {
		bits *= 2
	}
	return bits
}

// fileOf is the kind of register that a bound operand is in.
func fileOf(b asm.Binding) asm.File {
	switch r := b.Reg; {
	case b.File != asm.AnyFile:
		return b.File
	case isGeneral(r):
		return asm.General
	case isVector(r):
		return asm.Vector
	case r >= reg.K0 && r < reg.TMM0:
		return asm.Mask
	case r >= reg.TMM0 && r < reg.ST0:
		return asm.Tile
	case r >= reg.ST0 && r < reg.RIP:
		return asm.X87
	}
	return asm.AnyFile
}

// placeOf finds the operand whose place operand n shares, which may be n itself.
func (r *reader1) placeOf(n int) (int, error) {
	at := n
	for range r.src.Bound {
		same := r.src.Bound[at].Same
		if same == 0 {
			return at, nil
		}
		if same < 0 || same > len(r.src.Bound) || r.src.Bound[same-1].Class != r.src.Bound[n].Class {
			break
		}
		at = same - 1
	}
	return n, errors.New("operand that shares its place with no other")
}

// isGeneral and isVector tell what a register is, or may be where that is not said.
func (r *reader1) isGeneral(u asm.RegUse) bool {
	n, bound := u.Reg.Bound()
	if !bound {
		return isGeneral(u.Reg)
	}
	f := r.src.Bound[n].File
	return f == asm.General || f == asm.AnyFile && u.Bits <= 64
}

func (r *reader1) isVector(u asm.RegUse) bool {
	n, bound := u.Reg.Bound()
	if !bound {
		return isVector(u.Reg)
	}
	f := r.src.Bound[n].File
	return f == asm.Vector || f == asm.AnyFile && u.Bits > 64
}

// place is what is left of a bound operand after print.
type place struct {
	n         int
	kind      byte
	low, bits int
}

func cutPlace(s string) (p place, rest string, ok bool) {
	n, m, rest, ok := asm.CutPlaceholder(s)
	if !ok || m == "" {
		return place{}, s, false
	}
	p = place{n: n, kind: m[0]}
	switch p.kind {
	case 'r':
		_, err := fmt.Sscanf(m, "r%d.%d", &p.low, &p.bits)
		ok = err == nil
	case 'm':
		_, err := fmt.Sscanf(m, "m%d", &p.bits)
		ok = err == nil
	}
	return p, rest, ok
}
