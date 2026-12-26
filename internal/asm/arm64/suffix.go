package arm64

import (
	"errors"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

var suffixes = set("8b 16b 4h 8h 2s 4s 1d 2d 1q b h s d")

// cutSuffix separates the arrangement that Apple's way of writing puts behind the mnemonic, as in
// add.4s v0, v1, v2.
func cutSuffix(mnemonic string) (head, suffix string, err error) {
	head, suffix, dotted := strings.Cut(mnemonic, ".")
	if !dotted || condition(mnemonic) != "" {
		return mnemonic, "", nil
	}
	if !suffixes[suffix] || head == "" {
		return "", "", errors.New("the ending of the mnemonic is not known")
	}
	return head, suffix, nil
}

// The instructions whose operands differ in arrangement. The suffix is that of the first one.
var (
	longer = set("saddl uaddl ssubl usubl sabal uabal sabdl uabdl smull umull smlal umlal smlsl umlsl " +
		"sqdmull sqdmlal sqdmlsl pmull sshll ushll sxtl uxtl shll")
	wider    = set("saddw uaddw ssubw usubw")
	narrower = set("xtn sqxtn uqxtn sqxtun shrn rshrn sqshrn uqshrn sqrshrn uqrshrn sqshrun sqrshrun " +
		"addhn subhn raddhn rsubhn")
	pairwise = set("saddlp uaddlp sadalp uadalp")

	halves     = map[string]string{"8h": "8b", "4s": "4h", "2d": "2s", "1q": "1d"}
	upper      = map[string]string{"8h": "16b", "4s": "8h", "2d": "4s", "1q": "2d"}
	doubles    = map[string]string{"8b": "8h", "16b": "8h", "4h": "4s", "8h": "4s", "2s": "2d", "4s": "2d"}
	twiceMany  = map[string]string{"4h": "8b", "8h": "16b", "2s": "4h", "4s": "8h", "1d": "2s", "2d": "4s"}
	unarranged = errors.New("the ending of the mnemonic does not fit the instruction")
)

// arrangementAt is the arrangement of operand i of an instruction that is written with a suffix.
func arrangementAt(mnemonic, suffix string, i int, list bool) string {
	base, second := strings.CutSuffix(mnemonic, "2")
	half := halves
	if second {
		half = upper
	}
	switch {
	case len(suffix) == 1:
		return suffix
	case longer[base] && i > 0, wider[base] && i > 1:
		return half[suffix]
	case narrower[base] && i > 0:
		return doubles[suffix]
	case pairwise[mnemonic] && i > 0:
		return twiceMany[suffix]
	case (mnemonic == "tbl" || mnemonic == "tbx") && list:
		return "16b"
	}
	return suffix
}

// spread gives the arrangement of the suffix to the vectors that have none.
func spread(mnemonic, suffix string, list []choice) error {
	used := false
	for i, c := range list {
		for k := range c {
			o := &c[k]
			if !strings.HasPrefix(o.Name, "v") || o.Kind != asm.OperandReg && o.Kind != asm.OperandList {
				continue
			}
			if o.Arrangement != "" {
				return unarranged
			}
			arrangement := arrangementAt(mnemonic, suffix, i, o.Kind == asm.OperandList)
			if arrangement == "" {
				return unarranged
			}
			if o.Lane != noLane {
				arrangement = arrangement[len(arrangement)-1:]
			}
			r := register{family: "v", name: o.Name}
			if !r.arranged(arrangement, o.Lane != noLane) {
				return unarranged
			}
			used = true
			o.Arrangement = arrangement
			if o.Kind == asm.OperandReg {
				r.reg = o.Reg.Reg
				part, err := operandOf(r, arrangement, o.Lane)
				if err != nil {
					return err
				}
				o.Reg = part.Reg
				continue
			}
			for n := range o.List {
				r.reg = o.List[n].Reg
				part, err := operandOf(r, arrangement, o.Lane)
				if err != nil {
					return err
				}
				o.List[n] = part.Reg
			}
		}
	}
	if !used {
		return unarranged
	}
	return nil
}

// kind is the file of registers a name belongs to.
func kind(name string) byte {
	switch name[0] {
	case 'x', 'w':
		return 'x'
	case 'p':
		return 'p'
	}
	return 'z'
}
