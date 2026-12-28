package main

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// A form is written as its operands, a bar and its properties; doc.go of the table has the grammar.

// expand returns the forms of a record in 64-bit mode, one for each operand size.
func (d *data) expand(r *record) ([]string, error) {
	for _, t := range []string{"mode16", "mode32", "not64", "eamode16"} {
		if r.has(t) {
			return nil, nil
		}
	}
	if r.Category == "X87_ALU" && r.has("66_prefix") {
		return nil, nil // the environment of 16-bit code, that no mnemonic stands for
	}
	if r.has("eamode32") && r.Class != "JECXZ" {
		return nil, nil // the same with addresses of 32 bits, that the text says in another way
	}
	var out []string
	for _, size := range operandSizes(r) {
		s, err := d.form(r, size)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %v", r.Where, r.Class, err)
		}
		for _, f := range s {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out, nil
}

// operandSizes returns the effective operand sizes, as the rules of xed-eOSZ.txt give them.
func operandSizes(r *record) []int {
	var out []int
	for _, prefix := range []bool{false, true} {
		for _, wide := range []bool{false, true} {
			if wide && (r.has("norexw_prefix") || r.has("W0")) || !wide && (r.has("rexw_prefix") || r.has("W1")) ||
				prefix && (r.has("no66_prefix") || r.has("no_refining_prefix") || r.has("VNP") || r.has("VF2") || r.has("VF3")) ||
				!prefix && (r.has("66_prefix") || r.has("osz_refining_prefix") || r.has("V66")) {
				continue
			}
			size := 32
			switch {
			case r.has("FORCE64()"), r.has("CR_WIDTH()"), r.has("IMMUNE66_LOOP64()"), wide && !r.has("IMMUNE_REXW()"):
				size = 64
			case r.has("IMMUNE_REXW()"):
				if prefix {
					size = 16
				}
			case r.has("IMMUNE66()"), r.has("REFINING66()"), r.has("IGNORE66()"), r.has("osz_refining_prefix"),
				r.has("V66") && !r.has("MAP4"):
			case prefix:
				size = 16
			case r.has("DF64()"):
				size = 64
			}
			if !slices.Contains(out, size) {
				out = append(out, size)
			}
		}
	}
	sort.Ints(out)
	return out
}

func vectorLength(r *record) int {
	for _, l := range []int{128, 256, 512} {
		if r.has(fmt.Sprintf("VL%d", l)) || r.has(fmt.Sprintf("FIX_ROUND_LEN%d()", l)) {
			return l
		}
	}
	return 0
}

var registerFunction = regexp.MustCompile(`^(V?GPR|A_GPR|XMM|YMM|ZMM|MMX|MASK|TMM|BND|CR|DR|SEG|X87)(8|16|32|64|v|y|z)?(NOT0)?(_[A-Z0-9]+)*(_NORSP|_ALIGN2)?\(\)$`)

var addressRegister = regexp.MustCompile(`^([AOS])([re])(AX|BX|CX|DX|SI|DI|SP|BP)\(\)$`)

// register names what a register operand may be. sized is true if the operand size decides.
func register(name string, size int) (what string, fixed, sized bool, err error) {
	if n, ok := strings.CutPrefix(name, "XED_REG_"); ok {
		return strings.ToLower(n), true, false, nil
	}
	if m := addressRegister.FindStringSubmatch(name); m != nil {
		n := strings.ToLower(m[3])
		if m[1] != "O" {
			return "r" + n, true, false, nil
		}
		if m[2] == "e" && size == 64 {
			size = 32
		}
		return map[int]string{16: "", 32: "e", 64: "r"}[size] + n, true, true, nil
	}
	switch name {
	case "rIP()":
		return "rip", true, false, nil
	case "FINAL_DSEG()", "FINAL_DSEG1()":
		return "segment", true, false, nil
	case "FINAL_ESEG()", "FINAL_ESEG1()", "FINAL_SSEG0()", "FINAL_SSEG1()":
		return "", true, false, nil // no base in 64-bit mode
	}
	m := registerFunction.FindStringSubmatch(name)
	if m == nil {
		return "", false, false, fmt.Errorf("unknown register %s", name)
	}
	switch m[1] {
	case "GPR", "VGPR":
		switch m[2] {
		case "8", "16", "32", "64":
			return "r" + m[2], false, false, nil
		case "v":
			return fmt.Sprintf("r%d", size), false, true, nil
		case "z":
			return fmt.Sprintf("r%d", min(size, 32)), false, true, nil
		case "y":
			return fmt.Sprintf("r%d", max(size, 32)), false, true, nil
		}
		return "", false, false, fmt.Errorf("unknown register %s", name)
	case "A_GPR":
		return "r64", false, false, nil
	}
	return map[string]string{"XMM": "x", "YMM": "y", "ZMM": "z", "MMX": "mm", "MASK": "k", "TMM": "t", "BND": "bnd",
		"CR": "cr", "DR": "dr", "SEG": "seg", "X87": "st"}[m[1]], false, false, nil
}

type operand struct {
	Name, Value string
	Action      string
	Width, Type string
	Hidden      bool // not in the text
	Implied     bool // in the text, but always the same
	Words       []string
}

func (d *data) operand(s string) (operand, error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return operand{}, fmt.Errorf("cannot read operand %q", s)
	}
	var o operand
	o.Name, o.Value, _ = strings.Cut(parts[0], "=")
	o.Action = parts[1]
	switch o.Action {
	case "r", "w", "rw", "cr", "cw", "crw", "rcw":
	default:
		return o, fmt.Errorf("unknown access in %q", s)
	}
	for _, p := range parts[2:] {
		_, isWidth := d.Widths[p]
		_, isType := d.Types[p]
		switch {
		case p == "SUPP":
			o.Hidden = true
		case p == "IMPL":
			o.Implied = true
		case p == "ECOND":
			o.Hidden = true
		case strings.HasPrefix(p, "TXT="), strings.HasPrefix(p, "MULTI"):
			o.Words = append(o.Words, p)
		case o.Width == "" && isWidth:
			o.Width = p
		case o.Type == "" && isType:
			o.Type = p
		default:
			return o, fmt.Errorf("unknown word %q in %q", p, s)
		}
	}
	return o, nil
}

func sizeIndex(size int) int { return map[int]int{16: 0, 32: 1, 64: 2}[size] }

var scalable = map[string]bool{"v": true, "z": true, "y": true, "s": true, "p": true, "p2": true,
	"spw": true, "spw2": true, "spw3": true, "spw5": true}

func (d *data) form(r *record, size int) ([]string, error) {
	var operands []operand
	memory := map[string]map[string]string{} // MEM0 -> BASE, SEG
	for _, s := range r.Operands {
		if strings.HasPrefix(s, "EMX_BROADCAST_") {
			continue // the operand of the source is in memory, and as wide as an element
		}
		o, err := d.operand(s)
		if err != nil {
			return nil, err
		}
		for _, part := range []string{"BASE", "SEG", "INDEX", "SCALE"} {
			if n, ok := strings.CutPrefix(o.Name, part); ok {
				key := "MEM" + n
				if n == "" {
					key = "MEM0"
				}
				if memory[key] == nil {
					memory[key] = map[string]string{}
				}
				if part != "SCALE" {
					what, _, _, err := register(o.Value, size)
					if err != nil {
						return nil, err
					}
					if strings.HasPrefix(o.Value, "A_GPR") {
						what = "0" // the first operand
					}
					memory[key][part] = what
				}
			}
		}
		operands = append(operands, o)
	}
	length := vectorLength(r)
	element := 0
	for _, t := range r.Pattern {
		if n, ok := strings.CutPrefix(t, "ESIZE_"); ok {
			fmt.Sscanf(n, "%d_", &element)
		}
	}
	var tokens, tags []string
	sized, gathers, broadcast := false, false, false
	stack := ""
	for _, a := range []string{"GATHER", "SCATTER"} {
		gathers = gathers || r.Attributes[a]
	}
	for _, o := range operands {
		mark := ""
		if o.Hidden {
			mark = "+"
		} else if o.Implied {
			mark = "="
		}
		bits := 0
		if w, ok := d.Widths[o.Width]; ok {
			bits = w.Bits[sizeIndex(size)]
			sized = sized || scalable[o.Width] && !strings.HasPrefix(o.Name, "IMM") && !strings.HasPrefix(o.Name, "RELBR")
		}
		switch {
		case strings.HasPrefix(o.Name, "MEM"):
			for _, t := range r.Pattern {
				f, ok := strings.CutPrefix(t, "NELEM_")
				if !ok {
					continue
				}
				n := 0
				for _, k := range [][2]int{{element, length}, {0, length}, {element, 0}, {0, 0}} {
					if n == 0 {
						n = d.Nelem[nelemKey{"NELEM_" + strings.TrimSuffix(f, "()"), k[0], k[1]}]
					}
				}
				if n == 0 {
					return nil, fmt.Errorf("no size for %s of %d bits in %d", t, element, length)
				}
				if bits != 0 && o.Width != "vv" {
					// Where they differ the elements only scale a displacement.
					if bits != n*element && !gathers && !r.Attributes["MASK_VARIABLE_MEMOP"] && t != "NELEM_MEM128()" {
						return nil, fmt.Errorf("%s is %d bits by its width and %d by %s", o.Name, bits, n*element, t)
					}
					break
				}
				bits = n * element
			}
			if bits == 0 && !variable[o.Width] {
				return nil, fmt.Errorf("%s has no size", o.Name)
			}
			what := fmt.Sprintf("m%d", bits)
			if gathers {
				what = fmt.Sprintf("mv%d", bits)
				for _, v := range []string{"X", "Y", "Z"} {
					if r.has("VMODRM_"+v+"MM()") || r.has("UISA_VMODRM_"+v+"MM()") {
						what += strings.ToLower(v)
					}
				}
			}
			if slices.Contains(o.Words, "TXT=BCASTSTR") {
				broadcast = true
				what += fmt.Sprintf("/%d", element)
			}
			at := memory[o.Name]
			if o.Hidden {
				if at["BASE"] == "" {
					return nil, fmt.Errorf("%s has no address", o.Name)
				}
				what += "@" + at["BASE"]
				if at["INDEX"] != "" {
					what += "+" + at["INDEX"]
				}
				if at["SEG"] == "segment" {
					what += "@s"
				}
			}
			tokens = append(tokens, mark+what+":"+o.Action)
		case o.Name == "AGEN":
			tokens = append(tokens, "agen:r")
		case strings.HasPrefix(o.Name, "IMM"):
			if slices.Contains(r.Pattern, "ONE()") {
				mark = "="
				tokens = append(tokens, "=1:r")
				break
			}
			tokens = append(tokens, "i:r")
		case o.Name == "RELBR", o.Name == "ABSBR":
			tokens = append(tokens, "rel:r")
		case strings.HasPrefix(o.Name, "SEG"), strings.HasPrefix(o.Name, "INDEX"), strings.HasPrefix(o.Name, "SCALE"):
		case strings.HasPrefix(o.Name, "BASE"):
			if strings.Contains(o.Action, "w") {
				what, _, _, err := register(o.Value, size)
				if err != nil {
					return nil, err
				}
				tokens = append(tokens, "+"+what+":"+o.Action)
			}
		case strings.HasPrefix(o.Name, "REG"):
			switch o.Value {
			case "XED_REG_STACKPUSH":
				stack = fmt.Sprintf("push%d", bits/8)
				continue
			case "XED_REG_STACKPOP":
				stack = fmt.Sprintf("pop%d", bits/8)
				continue
			case "XED_REG_INVALID":
				continue
			case "MASK1()", "MASKNOT0()":
				tag := "k"
				if o.Value == "MASKNOT0()" {
					tag = "k!"
				}
				tags = append(tags, tag)
				if slices.Contains(o.Words, "TXT=ZEROSTR") {
					tags = append(tags, "z")
				}
				if strings.Contains(o.Action, "w") {
					tags = append(tags, "kw")
				}
				continue
			}
			what, fixed, bySize, err := register(o.Value, size)
			if err != nil {
				return nil, err
			}
			sized = sized || bySize
			if fixed && mark == "" {
				mark = "="
			}
			token := mark + what + ":" + o.Action
			if full := vectorBits[what]; full != 0 && bits != 0 && bits != full {
				token += fmt.Sprintf(":%d", bits)
			}
			for _, w := range o.Words {
				switch w {
				case "MULTIDEST2", "MULTISOURCE2":
					token += "*2"
				case "MULTISOURCE4":
					token += "*4"
				case "TXT=ROUNDC":
					tags = append(tags, "round")
				case "TXT=SAESTR":
					tags = append(tags, "sae")
				}
			}
			tokens = append(tokens, token)
		default:
			return nil, fmt.Errorf("unknown operand %s", o.Name)
		}
	}
	if broadcast && element == 0 {
		return nil, fmt.Errorf("a broadcast without an element")
	}
	if sized {
		tags = append(tags, fmt.Sprintf("o%d", size))
	}
	if stack != "" {
		tags = append(tags, stack)
	}
	tags = append(tags, flagTags(r)...)
	for _, t := range [][2]string{
		{"RING0", "ring0"}, {"GATHER", "gather"}, {"SCATTER", "gather"}, {"MEMORY_FAULT_SUPPRESSION", "fault"},
		{"MASK_AS_CONTROL", "select"}, {"MASK_VARIABLE_MEMOP", "packed"}, {"MASKOP", "maskop"}, {"NOP", "nop"},
		{"XMM_STATE_R", "sr"}, {"XMM_STATE_W", "sw"}, {"XMM_STATE_CW", "sw"},
		{"X87_MMX_STATE_R", "fr"}, {"X87_MMX_STATE_W", "fw"}, {"X87_MMX_STATE_CW", "fw"},
		{"MXCSR", "mxcsr"}, {"MXCSR_RD", "mxcsr"},
	} {
		if r.Attributes[t[0]] {
			tags = append(tags, t[1])
		}
	}
	if r.has("VV1") || r.has("EVV") || r.has("XOPV") {
		tags = append(tags, "vex")
	}
	if r.has("NF=1") || r.has("NO_SCC_NF1") {
		tags = append(tags, "nf")
	}
	if r.has("ND=1") {
		tags = append(tags, "nd")
	}
	if r.has("MAP4") {
		tags = append(tags, "apx")
	}
	switch r.Category {
	case "PREFETCH", "PREFETCHWT1", "CLDEMOTE":
		tags = append(tags, "hint")
	case "X87_ALU", "FCMOV":
		tags = append(tags, "x87")
	}
	sort.Strings(tags)
	return []string{strings.Join(tokens, " ") + "|" + strings.Join(slices.Compact(tags), " ")}, nil
}

// variable: widths of memory whose size the instruction takes from elsewhere.
var variable = map[string]bool{"ptr": true, "pmmsz16": true, "pmmsz32": true, "tv": true, "tmemcol": true, "tmemrow": true}

var vectorBits = map[string]int{"x": 128, "y": 256, "z": 512, "mm": 64, "st": 80}

func flagTags(r *record) []string {
	var out []string
	for _, f := range r.Flags {
		name, action, _ := strings.Cut(f, "-")
		switch name {
		case "cf", "pf", "af", "zf", "sf", "of":
			if action == "tst" {
				out = append(out, "rf")
			} else {
				out = append(out, "wf")
			}
		case "df":
			if action == "tst" {
				out = append(out, "rd")
			} else {
				out = append(out, "wd")
			}
		case "if", "iopl", "nt", "tf", "ac", "vif", "vip", "id", "rf", "vm":
			if action != "tst" {
				out = append(out, "wsys")
			}
		case "fc0", "fc1", "fc2", "fc3":
		}
	}
	return out
}

// name is the mnemonic of the manual that a record belongs to.
func name(r *record) string {
	n := strings.ToLower(r.Class)
	switch {
	case strings.HasPrefix(n, "rep_"), strings.HasPrefix(n, "repe_"), strings.HasPrefix(n, "repne_"),
		strings.HasSuffix(n, "_far"), strings.HasSuffix(n, "stri64"), strings.HasSuffix(n, "strm64"):
		return n
	}
	if r.Disasm != "" {
		return r.Disasm
	}
	for _, s := range []string{"_xmm", "_near", "_sse4", "_xop", "_c5", "_nop", "_lock", "_amd", "_reserved", "_exclusive"} {
		n = strings.TrimSuffix(n, s)
	}
	if rest, ok := strings.CutPrefix(n, "nop"); ok && len(rest) == 1 {
		return "nop"
	}
	return n
}
