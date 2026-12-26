package template

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Lookup finds the part of a register that a name stands for, as asm.Reader does.
type Lookup func(name string) (asm.RegUse, bool)

// Constraint is what a constraint string allows. The compiler takes any one of Choices, and what is
// concluded about the statement has to hold for each of them.
type Constraint struct {
	Choices []Choice
	// Alternatives is the number of parts between commas. The compiler takes the same part for every
	// operand of a statement, and all have the same number of them.
	Alternatives int
	InOut        bool // +
	Early        bool // & in every alternative; Choice tells each
	Commutative  bool // %: the compiler may exchange this operand with the next
	Flag         string
}

// Choice is one place an operand may be in.
type Choice struct {
	Alternative int
	Class       asm.Class // 0 where Match or MatchName says the place
	File        asm.File  // of a register
	Reg         asm.Reg   // the register, where there is only one
	// Address: the operand is an address (p), in a register or a constant. Only %a0 writes it the same with
	// every compiler; for %0 clang 14 writes the place in memory where it keeps the address.
	Address bool
	// Early (&, which counts for the alternative it is in): the output is written before all inputs are
	// read. Without it the compiler may put an output and an input in one register: see MayShare.
	Early bool
	// Match is 1 + the number of the output whose place the input shares, and MatchName that output's name.
	Match     int
	MatchName string
}

var (
	general   = []Choice{{Class: asm.InRegister, File: asm.General}}
	vector    = []Choice{{Class: asm.InRegister, File: asm.Vector}}
	memory    = []Choice{{Class: asm.InMemory}}
	immediate = []Choice{{Class: asm.Immediate}}

	commonLetters = map[string][]Choice{
		"r": general,
		"m": memory, "o": memory, "V": memory, "<": memory, ">": memory,
		"i": immediate, "n": immediate, "s": immediate, "E": immediate, "F": immediate,
		"g": {{Class: asm.InRegister, File: asm.General}, {Class: asm.InMemory}, {Class: asm.Immediate}},
		"X": {{Class: asm.InRegister, File: asm.General}, {Class: asm.InRegister, File: asm.Vector}, {Class: asm.InRegister},
			{Class: asm.InMemory}, {Class: asm.Immediate}},
		"p": {{Class: asm.InRegister, File: asm.General, Address: true}, {Class: asm.Immediate, Address: true}},
	}
	// A is missing: a value of 128 bits is in rax and rdx, a smaller one in either, and the compilers write
	// it in different sizes.
	x86Letters = map[string][]Choice{
		"q": general, "Q": general, "R": general, "l": general, "U": general, "jr": general, "jR": general,
		"a": fixed(x86.RAX, asm.General), "b": fixed(x86.RBX, asm.General), "c": fixed(x86.RCX, asm.General),
		"d": fixed(x86.RDX, asm.General), "S": fixed(x86.RSI, asm.General), "D": fixed(x86.RDI, asm.General),
		"x": vector, "v": vector, "Yi": vector, "Yt": vector, "Y2": vector, "Yv": vector,
		"Yz": fixed(x86.ZMM0, asm.Vector),
		"k":  {{Class: asm.InRegister, File: asm.Mask}}, "Yk": {{Class: asm.InRegister, File: asm.Mask}},
		"f": {{Class: asm.InRegister, File: asm.X87}}, "t": fixed(x86.ST0, asm.X87), "u": fixed(x86.ST0+1, asm.X87),
		"y": {{Class: asm.InRegister, File: asm.MMX}}, "Ym": {{Class: asm.InRegister, File: asm.MMX}},
		"I": immediate, "J": immediate, "K": immediate, "L": immediate, "M": immediate, "N": immediate,
		"O": immediate, "e": immediate, "Z": immediate, "G": immediate, "C": immediate,
		"We": immediate, "Wz": immediate, "Wd": immediate, "Ws": immediate,
	}
	armLetters = map[string][]Choice{
		"k": fixed(arm.SP, asm.General), "Uci": general, "Ucj": general,
		"w": vector, "x": vector, "y": vector,
		"Upa": {{Class: asm.InRegister, File: asm.Mask}}, "Upl": {{Class: asm.InRegister, File: asm.Mask}},
		"Uph": {{Class: asm.InRegister, File: asm.Mask}},
		"p":   {{Class: asm.InRegister, File: asm.General, Address: true}},
		"Q":   memory, "Ump": memory,
		"I": immediate, "J": immediate, "K": immediate, "L": immediate, "M": immediate, "N": immediate,
		"S": immediate, "Y": immediate, "Z": immediate, "Usa": immediate, "Ush": immediate,
	}

	x86Conditions = strings.Fields("a ae b be c e g ge l le na nae nb nbe nc ne ng nge nl nle no np ns nz o p s z")
	armConditions = strings.Fields("eq ne cs hs cc lo mi pl vs vc hi ls ge lt gt le")
)

func fixed(r asm.Reg, f asm.File) []Choice { return []Choice{{Class: asm.InRegister, File: f, Reg: r}} }

// ParseConstraint reads the constraint of an operand. lookup is for constraints that name a register,
// "{rax}"; without it they are errors. The register of a local register variable is not in the
// constraint: it takes the place of a Choice of the class InRegister.
//
// A constant that is only allowed in a range, as for I, is Immediate; a compiler refuses others or takes
// another Choice. A value wider than a register is in more than one, which a Choice does not say.
func ParseConstraint(target asm.Target, constraint string, output bool, lookup Lookup) (Constraint, error) {
	c, err := parseConstraint(target, constraint, output, lookup)
	if err != nil {
		return Constraint{}, fmt.Errorf("constraint %q: %w", constraint, err)
	}
	return c, nil
}

func parseConstraint(target asm.Target, s string, output bool, lookup Lookup) (c Constraint, err error) {
	letters, conditions := x86Letters, x86Conditions
	switch target.Arch {
	case asm.X8664:
	case asm.ARM64:
		letters, conditions = armLetters, armConditions
	default:
		return c, errors.New("unknown target")
	}
	c.Alternatives = 1
	if output {
		if s == "" || s[0] != '=' && s[0] != '+' {
			return c, errors.New("an output starts with = or +")
		}
		c.InOut = s[0] == '+'
		s = s[1:]
		if condition, ok := strings.CutPrefix(s, "@cc"); ok {
			if c.InOut || !slices.Contains(conditions, condition) {
				return c, errors.New("unknown condition")
			}
			c.Flag = condition
			return c, nil
		}
	}
	alternative := "" // the text of the one being read, without hints
	c.Early = output
	begin := func() {
		alternative, _, _ = strings.Cut(s, ",")
		alternative, _, _ = strings.Cut(alternative, "#")
		c.Early = c.Early && strings.Contains(alternative, "&")
	}
	begin()
	add := func(choices ...Choice) {
		for _, choice := range choices {
			if output && choice.Class == asm.Immediate {
				continue
			}
			choice.Alternative = c.Alternatives - 1
			choice.Early = strings.Contains(alternative, "&")
			if !slices.Contains(c.Choices, choice) {
				c.Choices = append(c.Choices, choice)
			}
		}
	}
	before := 0 // the number of Choices before this alternative
	for s != "" {
		ch := s[0]
		switch {
		case ch == ',':
			if len(c.Choices) == before {
				return c, errors.New("an alternative allows nothing")
			}
			before = len(c.Choices)
			c.Alternatives++
			s = s[1:]
			begin()
			continue
		case ch == '&' && output:
			s = s[1:]
			continue
		case ch == '%':
			c.Commutative = true
			s = s[1:]
			continue
		case strings.IndexByte("*?!^$", ch) >= 0: // the cost of a choice
			s = s[1:]
			continue
		case ch == '#': // the rest of the alternative is a hint
			if i := strings.IndexByte(s, ','); i >= 0 {
				s = s[i:]
			} else {
				s = ""
			}
			continue
		case ch >= '0' && ch <= '9' && !output:
			end := 1
			for end < len(s) && s[end] >= '0' && s[end] <= '9' {
				end++
			}
			n, err := strconv.Atoi(s[:end])
			if err != nil || n >= 1000 {
				return c, errors.New("no such operand")
			}
			add(Choice{Match: 1 + n})
			s = s[end:]
			continue
		case ch == '[' && !output:
			name, rest, ok := strings.Cut(s[1:], "]")
			if !ok || name == "" {
				return c, errors.New("[ without a name and ]")
			}
			add(Choice{MatchName: name})
			s = rest
			continue
		case ch == '{':
			name, rest, ok := strings.Cut(s[1:], "}")
			if !ok || lookup == nil {
				return c, errors.New("{ without a register")
			}
			use, ok := lookup(name)
			file := fileOf(target.Arch, use.Reg)
			if !ok || file == asm.AnyFile {
				return c, fmt.Errorf("unknown register %q", name)
			}
			if file == asm.X87 && strings.HasPrefix(name, "mm") {
				file = asm.MMX
			}
			add(fixed(use.Reg, file)...)
			s = rest
			continue
		}
		found := false
		for n := min(3, len(s)); n > 0 && !found; n-- {
			choices, ok := letters[s[:n]]
			if !ok {
				choices, ok = commonLetters[s[:n]]
			}
			if ok {
				add(choices...)
				s = s[n:]
				found = true
			}
		}
		if !found {
			return c, fmt.Errorf("unknown letter %q", s[:1])
		}
	}
	if len(c.Choices) == before {
		return c, errors.New("it allows nothing")
	}
	return c, nil
}

// Clobbers is what a statement says that it changes besides its outputs.
type Clobbers struct {
	// Regs are whole registers: the compilers take "eax" for all of rax and "xmm0" for all of zmm0. Only the
	// stack of the x87 is as Lookup gives it.
	Regs    []asm.RegUse
	Flags   bool // cc
	Memory  bool
	RedZone bool // the bytes below the stack pointer
	// State is what has no register here, by its name: dirflag, fpsr, fpcr.
	State []string
}

// ParseClobbers reads the list of clobbers. A name that lookup does not find is an error; so is
// "unwind", by which clang lets a statement throw.
func ParseClobbers(target asm.Target, clobbers []string, lookup Lookup) (Clobbers, error) {
	var c Clobbers
	if target.Arch != asm.X8664 && target.Arch != asm.ARM64 {
		return Clobbers{}, errors.New("unknown target")
	}
	x := target.Arch == asm.X8664
	for _, written := range clobbers {
		name := written
		if name != "" && (name[0] == '%' || name[0] == '#') {
			name = name[1:]
		}
		switch {
		case name == "memory":
			c.Memory = true
			continue
		case written == "redzone": // GCC 15; ignored where there is no red zone
			c.RedZone = true
			continue
		case name == "cc", name == "flags" && x:
			c.Flags = true
			continue
		case x && (name == "dirflag" || name == "fpsr" || name == "fpcr"):
			if !slices.Contains(c.State, name) {
				c.State = append(c.State, name)
			}
			continue
		}
		var use asm.RegUse
		ok := false
		if name != "" && lookup != nil {
			use, ok = lookup(name)
		}
		if !ok || use.Reg == asm.NoReg {
			return Clobbers{}, fmt.Errorf("unknown clobber %q", written)
		}
		use = whole(target.Arch, use)
		if !slices.Contains(c.Regs, use) {
			c.Regs = append(c.Regs, use)
		}
	}
	return c, nil
}

// whole widens a part to the register it belongs to.
func whole(arch asm.Arch, use asm.RegUse) asm.RegUse {
	bits := 0
	switch fileOf(arch, use.Reg) {
	case asm.General:
		bits = 64
	case asm.Mask:
		bits = 64
		if arch == asm.ARM64 {
			bits = 256
		}
	case asm.Vector:
		bits = 512
		if arch == asm.ARM64 {
			bits = 2048 // the largest a scalable vector can be
		}
	case asm.Tile:
		bits = 8192
	}
	if bits == 0 {
		return use
	}
	return asm.RegUse{Reg: use.Reg, Bits: bits}
}
