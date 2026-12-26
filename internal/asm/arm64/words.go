package arm64

import (
	"regexp"
	"strings"
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// conditions maps every name of a condition to the one of the base architecture. The names that SVE
// adds mean the same encodings.
var conditions = map[string]string{
	"none": "eq", "any": "ne", "nlast": "hs", "last": "lo", "first": "mi", "nfrst": "pl",
	"pmore": "hi", "plast": "ls", "tcont": "ge", "tstop": "lt",
}

func init() {
	for name := range set("eq ne cs hs cc lo mi pl vs vc hi ls ge lt gt le al nv") {
		conditions[name] = name
	}
}

var (
	patterns = set("pow2 vl1 vl2 vl3 vl4 vl5 vl6 vl7 vl8 vl16 vl32 vl64 vl128 vl256 mul4 mul3 all vlx2 vlx4")
	barriers = set("sy st ld ish ishst ishld nsh nshst nshld osh oshst oshld " +
		"synxs oshnxs nshnxs ishnxs csync dsync")
	hints      = set("c j jc r keep strm")
	streaming  = set("sm za")
	prefetches = regexp.MustCompile(`^(?:p(?:ld|li|st)(?:l1|l2|l3|slc)(?:keep|strm)|pld(?:keep|strm)|pst(?:keep|strm))$`)
	systemName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// wordAt says whether operand i of an instruction is a word of its own kind, and whether this one is
// of that kind. The names of system registers and operations are not checked: all of them mean that
// the instruction touches the state of the machine.
func wordAt(mnemonic string, i int, word string) (expected, ok bool) {
	switch mnemonic {
	case "msr", "msrr", "dc", "ic", "at", "tlbi", "tlbip", "cfp", "cpp", "dvp", "cosp", "brb", "gic", "gsb", "trcit":
		return i == 0, systemName.MatchString(word)
	case "mrs", "gicr":
		return i == 1, systemName.MatchString(word)
	case "mrrs":
		return i == 2, systemName.MatchString(word)
	case "sys", "sysp":
		return i == 1 || i == 2, controlName(word)
	case "sysl":
		return i == 2 || i == 3, controlName(word)
	case "dsb", "dmb", "isb", "tsb", "psb", "gcsb":
		return i == 0, barriers[word]
	case "bti", "stshh":
		return i == 0, hints[word]
	case "smstart", "smstop":
		return i == 0, streaming[word]
	case "prfm", "prfum", "rprfm", "prfb", "prfh", "prfw", "prfd":
		return i == 0, prefetches.MatchString(word)
	}
	return false, false
}

func controlName(word string) bool {
	number, ok := strings.CutPrefix(word, "c")
	return ok && len(number) < 3 && number != "" && strings.Trim(number, "0123456789") == "" && (len(number) == 1 || number[0] == '1' && number < "16")
}

// targetAt is the place of the jump target among the operands of a direct branch, or -1.
func targetAt(mnemonic string) int {
	switch mnemonic {
	case "b", "bl":
		return 0
	case "cbz", "cbnz":
		return 1
	case "tbz", "tbnz":
		return 2
	}
	if condition(mnemonic) != "" {
		return 0
	}
	if rest, ok := strings.CutPrefix(mnemonic, "cb"); ok {
		if len(rest) == 3 && (rest[0] == 'b' || rest[0] == 'h') {
			rest = rest[1:]
		}
		if set("gt ge hi hs lt le lo ls eq ne")[rest] {
			return 2
		}
	}
	return -1
}

// condition is the condition in the mnemonic of a conditional branch.
func condition(mnemonic string) string {
	if c, ok := strings.CutPrefix(mnemonic, "b."); ok {
		return conditions[c]
	}
	if c, ok := strings.CutPrefix(mnemonic, "bc."); ok {
		return conditions[c]
	}
	return ""
}

// addressAt is the place of an operand that is the address of a symbol, or -1.
func addressAt(mnemonic string) int {
	switch mnemonic {
	case "adr", "adrp":
		return 1
	case "autiasppc", "autibsppc", "retaasppc", "retabsppc":
		return 0
	}
	return -1
}

// literalAt is the place of a symbol whose content is loaded, or -1.
func literalAt(mnemonic string) int {
	switch mnemonic {
	case "ldr", "ldrsw", "prfm":
		return 1
	}
	return -1
}

var relocations = set("page pageoff gotpage gotpageoff tlvppage tlvppageoff")
