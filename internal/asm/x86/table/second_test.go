package table

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// testdata/described.txt.gz has what LLVM says of every sample that it can assemble, and how objdump
// writes the machine code in both syntaxes. Neither comes from the data the tables are made of. To write
// it anew, with clang, the headers of LLVM 14 and objdump:
//
//	go test ./internal/asm/x86/table -run SecondOpinion -record
type described struct {
	text, opcode string
	operands     []string // d:, u: or du: and a register, or mem and its registers, or imm
	implicit     []string
	properties   string
	att, intel   string
}

func recordDescribed(t *testing.T, path string) {
	dir := t.TempDir()
	run := func(in string, name string, args ...string) string {
		c := exec.Command(name, args...)
		c.Stdin = strings.NewReader(in)
		var out, message bytes.Buffer
		c.Stdout, c.Stderr = &out, &message
		if err := c.Run(); err != nil {
			t.Fatalf("%s: %v\n%.2000s", name, err, message.String())
		}
		return out.String()
	}
	program := filepath.Join(dir, "describe")
	run("", "clang++", "-std=c++14", "-fno-rtti", "-O1", "-I/usr/lib/llvm-14/include", "../../../../tools/asmgen/x86/llvm/describe.cpp",
		"-o", program, "-L/usr/lib/llvm-14/lib", "-lLLVM-14")
	var in strings.Builder
	seen := map[string]bool{}
	dialects := map[string]string{}
	for _, s := range Samples() {
		if !seen[s.Text] {
			seen[s.Text] = true
			dialects[s.Text] = dialectName(s.Dialect)
			fmt.Fprintf(&in, "%s\t%s\n", dialects[s.Text], s.Text)
		}
	}
	lines := strings.Split(strings.TrimSpace(run(in.String(), program)), "\n")
	var source strings.Builder
	for _, l := range lines {
		text, _, _ := strings.Cut(l, "\t")
		syntax := ".att_syntax prefix"
		if dialects[text] == "intel" {
			syntax = ".intel_syntax noprefix"
		}
		source.WriteString(syntax + "\n" + text + "\nnop\n") // or fwait and the next would be one
	}
	object := filepath.Join(dir, "all.o")
	run(source.String(), "clang", "-c", "--target=x86_64-linux-gnu", "-Wa,-W", "-x", "assembler", "-", "-o", object)
	written := func(syntax string) []string {
		var out []string
		for _, l := range strings.Split(run("", "objdump", "-dw", "--no-show-raw-insn", "-M", syntax, object), "\n") {
			if at, rest, ok := strings.Cut(l, ":\t"); ok && strings.HasPrefix(at, " ") {
				out = append(out, strings.Join(strings.Fields(rest), " "))
			}
		}
		if len(out) != 2*len(lines) {
			t.Fatalf("%d instructions of %d", len(out), 2*len(lines))
		}
		var kept []string
		for i := 0; i < len(out); i += 2 {
			if out[i+1] != "nop" {
				t.Fatalf("%s after %s", out[i+1], out[i])
			}
			kept = append(kept, out[i])
		}
		return kept
	}
	att, intel := written("att"), written("intel")
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	for i, l := range lines {
		fmt.Fprintf(z, "%s\t%s\t%s\n", l, att[i], intel[i])
	}
	z.Close()
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readDescribed(t *testing.T) map[string]described {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "described.txt.gz"))
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if b, err = io.ReadAll(z); err != nil {
		t.Fatal(err)
	}
	out := map[string]described{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 7 {
			t.Fatalf("%d fields: %s", len(f), l)
		}
		out[f[0]] = described{f[0], f[1], strings.Fields(f[2]), strings.Fields(f[3]), f[4], f[5], f[6]}
	}
	return out
}

// numberOf gives the whole register of a name in any spelling; ok is false for one that is not a register.
func numberOf(name string) (r asm.Reg, ok bool) {
	u, ok := useOf(strings.ToLower(name))
	return u.Reg, ok
}

var registerWord = regexp.MustCompile(`^([xyzt]?mm|k|st|r)(\d+)([bwd]?)$`)

func useOf(name string) (asm.RegUse, bool) {
	if u, ok := lookup(name); ok {
		return u, true
	}
	switch name {
	case "rip", "eip":
		return asm.RegUse{Reg: reg.RIP, Bits: 64}, true
	case "st":
		return asm.RegUse{Reg: reg.ST0, Bits: 80}, true
	}
	name = strings.NewReplacer("(", "", ")", "").Replace(name)
	f := registerWord.FindStringSubmatch(name)
	if f == nil {
		return asm.RegUse{}, false
	}
	n, _ := strconv.Atoi(f[2])
	first := map[string]asm.RegUse{"xmm": {Reg: reg.ZMM0, Bits: 128}, "ymm": {Reg: reg.ZMM0, Bits: 256}, "zmm": {Reg: reg.ZMM0, Bits: 512},
		"mm": {Reg: reg.ST0, Bits: 64}, "tmm": {Reg: reg.TMM0, Bits: tileBits}, "k": {Reg: reg.K0, Bits: 64}, "st": {Reg: reg.ST0, Bits: 80},
		"r": {Reg: reg.RAX, Bits: map[string]int{"": 64, "d": 32, "w": 16, "b": 8}[f[3]]}}[f[1]]
	first.Reg += asm.Reg(n)
	return first, true
}

// difference is what one side says and the other does not: "read by LLVM alone" and a register.
type difference struct{ kind, what string }

func compare(e asm.Effects, d described) []difference {
	var out []difference
	defs, uses := map[asm.Reg]bool{}, map[asm.Reg]bool{}
	flagsDef, flagsUse, control := false, false, false
	for _, o := range slices.Concat(d.operands, d.implicit) {
		how, names, _ := strings.Cut(o, ":")
		for _, n := range strings.Split(names, ",") {
			def, use := strings.Contains(how, "d"), strings.Contains(how, "u")
			if n == "EFLAGS" {
				flagsDef, flagsUse = flagsDef || def, flagsUse || use
			}
			control = control || use && (n == "MXCSR" || n == "FPCW")
			// Registers of control and of the segments have no number to compare.
			if r, ok := numberOf(n); ok && r != reg.Other && r != reg.RIP {
				defs[r], uses[r] = defs[r] || def, uses[r] || use
			}
		}
	}
	add := func(what string, mine, theirs bool, register string) {
		switch {
		case mine && !theirs:
			out = append(out, difference{what + " by the table alone", register})
		case !mine && theirs:
			out = append(out, difference{what + " by LLVM alone", register})
		}
	}
	for _, side := range []struct {
		what   string
		mine   []asm.RegUse
		theirs map[asm.Reg]bool
	}{{"read", e.Reads, uses}, {"written", e.Writes, defs}} {
		mine := map[asm.Reg]bool{}
		for _, u := range side.mine {
			mine[u.Reg] = u.Reg != reg.Other
		}
		for r := reg.RAX; r < reg.Other; r++ {
			if mine[r] != side.theirs[r] {
				add(side.what, mine[r], side.theirs[r], registerName(r))
			}
		}
	}
	other := slices.ContainsFunc(e.Reads, func(u asm.RegUse) bool { return u.Reg == reg.Other })
	add("control read", other, control, "")
	var load, store bool
	for _, a := range e.Memory {
		load, store = load || a.Read, store || a.Write
	}
	add("flags written", e.WritesFlags, flagsDef, "")
	add("flags read", e.ReadsFlags, flagsUse, "")
	add("memory read", load, strings.Contains(d.properties, "load"), "")
	add("memory written", store, strings.Contains(d.properties, "store"), "")
	return out
}

// reasons says why the two may differ: the kind of difference, the mnemonics and the registers. LLVM
// alone is the side that could be an omission of the tables, so the names are given in full there.
var reasons = []struct{ kind, mnemonics, registers, why string }{
	// By LLVM alone.
	{"(read|written) by LLVM alone", "getsec|vmrun|skinit|lcall", ".*", "Transfer says that any register may be used"},
	{"flags read by LLVM alone", "clc|stc|cli|sti", "", "a change of one flag counts as a use of the others"},
	{"flags written by LLVM alone", "clac|stac|cli|sti", "", "no condition flag but AC or IF changes"},
	{"written by LLVM alone", "cwd|cdq|cqo", "rax", "rax stays as it is"},
	{"written by LLVM alone", "vmwrite", "r9", "the first operand is only read"},
	{"read by LLVM alone", "movss|movsd", "zmm3", "the upper part that stays; Writes has the lower alone"},
	{"read by LLVM alone", "fst", "st1", "the destination is only written"},
	{"read by LLVM alone", "nop|ud1", ".*", "an operand that is not used"},
	{"memory (read|written) by LLVM alone", "cldemote|prefetch.*|vgatherpf.*|vscatterpf.*", "", "a hint"},
	{"memory (read|written) by LLVM alone", "clui|emms|femms|int3?|lfence|mfence|sfence|loadiwkey|mwait|pause|ptwrite|rdfsbase|rdgsbase|" +
		"wrfsbase|wrgsbase|serialize|stui|tilerelease|ud1|ud2|wbinvd|wbnoinvd|xabort|xend|xresldtrk|xsusldtrk|xsetbv", "",
		"what LLVM says of everything it has no pattern for, or to keep the order"},
	{"memory (read|written) by LLVM alone", "incssp.|rdssp.|saveprevssp|setssbsy|senduipi", "", "the shadow stack and tables of the system, which no program writes"},
	{"memory read by LLVM alone", "fxsave(64)?|xsave[cs](64)?|maskmov(q|dqu)|vmaskmovdqu|v(p)?maskmov(ps|pd|d|q)|movdiri|movntq|sttilecfg|wru?ss[dq]", "",
		"a store without a pattern counts as a load"},
	{"memory written by LLVM alone", "clflush(opt)?|clwb|v?ldmxcsr|ldtilecfg|fxrstor(64)?|xrstors?(64)?|umonitor", "",
		"a load without a pattern counts as a store"},
	// By the table alone.
	{"(read|written) by the table alone", "f.*|emms", "st.", "LLVM does not name the registers of the x87 stack"},
	{"control read by the table alone", "(cmps|movs|scas|stos|lods|ins|outs).|rep.*|f(abs|bld|chs|cmov.*|decstp|incstp|freep?|ldcw|ldenv|nclex|ninit|nop|nstsw|rstor|wait|xam)|" +
		"v?ldmxcsr|v?stmxcsr|xsave(c|opt|s)?(64)?|xrstors?(64)?", "", "the direction flag, and the state that these are about"},
	{"control read by the table alone", "incssp.|rdssp.|saveprevssp|mov|popf.|pushf.|rd(msr|pid|pmc|tscp?)|s[gil]dt|smsw|str|swapgs|testui|xgetbv", "",
		"a register of the system that LLVM does not name"},
	{"control read by the table alone", "v?cvt[sp]i2.d|vfrcz..", "", "the data files have mxcsr as read"},
	{"flags read by the table alone", "fcmov.*|loopn?e|(cmps|scas).", "", "LLVM leaves out the flags"},
	{"flags written by the table alone", "cld|std|lar|lsl|verr|verw|inv(ept|vpid)|psmash|vm(clear|ptrld|ptrst|read|write|xoff|xon)", "", "LLVM leaves out the flags"},
	{"(flags|memory) (read|written) by the table alone", "u?iret.?|rsm|seam.*|sysret|syscall|vmcall|vmlaunch|vmresume", "", "LLVM leaves out what a transfer does"},
	{"(read|written) by the table alone", "syscall", "rcx|r11", "LLVM leaves out what a transfer does"},
	{"(read|written) by the table alone", "((cmps|movs|scas|stos|lods|ins|outs).|loop(n?e)?)", "rcx|rax", "the count of rep and loop, and rax where it is 0"},
	{"(read|written) by the table alone", "(push|pop)w?|ret|enter|call", "rsp|rbp|fs|gs", "LLVM leaves out the stack pointer of some forms"},
	{"(read|written) by the table alone", "l[fg]s|(rd|wr)[fg]sbase|swapgs", "[fg]s", "LLVM leaves out the base of the segment"},
	{"(read|written) by the table alone", "fx(save|rstor)(64)?|xsave(c|opt|s)?(64)?|xrstors?(64)?", ".*", "LLVM leaves out the state that is saved"},
	{"read by the table alone", "bs[fr]|lar|lsl|sldt|smsw|str|mov|rdssp.", "r9", "the register may stay as it is"},
	{"read by the table alone", "cmpxchg", "r9", "LLVM only has the destination as written"},
	{"read by the table alone", "pf2i[dw]|pfrcp|pfrsqrt|pi2f[dw]|pswapd", "st1", "the data files have the destination as read too"},
	{"read by the table alone", "v4f.*|vp4dp.*", "zmm.*", "LLVM names the first of four registers"},
	{"written by the table alone", "vp2intersect.|mwaitx|psmash|invlpgb", "k.|rax", "LLVM leaves out a register"},
	{"written by the table alone", "v(gather|scatter)pf.*", "k1", "the data files have the mask as written"},
	{"(read|written) by the table alone", "xabort|xbegin|vmfunc|invlpgb|vmwrite", "rax|rcx|r9", "LLVM leaves out a register"},
	{"memory read by the table alone", "(cmps|lods|movs|outs|scas).|popw?|ret|rc[lr].?|l[dfgi][sd]t?|lss|monitorx?|enqcmds?|inv(ept|vpid|pcid|lpg)|vm(clear|ptrld|xon)", "", "LLVM leaves out the load"},
	{"memory written by the table alone", "(ins|movs|stos).|call|pushw?|enter|clzero|enqcmds?|s[gi]dt|smsw|vmptrst", "", "LLVM leaves out the store"},
}

func TestSecondOpinion(t *testing.T) {
	path := filepath.Join("testdata", "described.txt.gz")
	if *record {
		recordDescribed(t, path)
	}
	all := readDescribed(t)
	type rule struct{ kind, mnemonics, registers *regexp.Regexp }
	var rules []rule
	whole := func(s string) *regexp.Regexp { return regexp.MustCompile("^(" + s + ")$") }
	for _, r := range reasons {
		rules = append(rules, rule{whole(r.kind), whole(r.mnemonics), whole(r.registers)})
	}
	used := make([]int, len(reasons))
	compared, agree, explained := 0, 0, 0
	for _, s := range Samples() {
		d, ok := all[s.Text]
		if !ok {
			continue
		}
		e, err := New().Effects(s)
		if err != nil {
			continue
		}
		compared++
		differences, bad := compare(e, d), false
		for _, x := range differences {
			i := slices.IndexFunc(rules, func(r rule) bool {
				return r.kind.MatchString(x.kind) && r.mnemonics.MatchString(s.Mnemonic) && r.registers.MatchString(x.what)
			})
			if i < 0 {
				bad = true
				t.Errorf("%s (%s): %s: %s", s.Text, d.opcode, x.kind, x.what)
				continue
			}
			used[i]++
		}
		agree += bit(len(differences) == 0)
		explained += bit(len(differences) != 0 && !bad)
	}
	for i, n := range used {
		if n == 0 {
			t.Errorf("no difference needs the reason %+v", reasons[i])
		}
	}
	t.Logf("%d of %d samples are described; %d agree in all, %d differ for a reason that is given", compared, len(Samples()), agree, explained)
}

// disassembled reads an instruction as objdump writes it. ok is false for what is not read here.
func disassembled(d asm.Dialect, text string) (f asm.Form, ok bool) {
	f = asm.Form{Line: 1, Text: text, Dialect: d}
	words := strings.Fields(text)
	for len(words) > 1 && prefixes[words[0]] {
		f.Prefixes, words = append(f.Prefixes, words[0]), words[1:]
	}
	if len(words) > 1 && strings.HasPrefix(words[0], "rex") {
		words = words[1:]
	}
	if len(words) == 0 {
		return f, false
	}
	f.Mnemonic = words[0]
	jump := f.Mnemonic[0] == 'j' || strings.HasPrefix(f.Mnemonic, "call") || strings.HasPrefix(f.Mnemonic, "loop") || strings.HasPrefix(f.Mnemonic, "xbegin")
	rest := strings.Join(words[1:], " ")
	if at := strings.Index(rest, " #"); at >= 0 {
		rest = rest[:at]
	}
	for _, s := range splitOperands(rest) {
		o, ok := disassembledOperand(d, s, jump)
		if !ok {
			return f, false
		}
		f.Operands = append(f.Operands, o)
	}
	if d == asm.ATT && !sameOrder.MatchString(f.Mnemonic) {
		slices.Reverse(f.Operands)
	}
	return f, true
}

// sameOrder are the instructions whose operands AT&T syntax writes in the order of the manual.
var sameOrder = regexp.MustCompile("^(enter|monitor|mwait|invlpg|rmp|bound|pvalidate|tpause|umwait)")

func splitOperands(s string) []string {
	var out []string
	depth, from := 0, 0
	for i, r := range s + "," {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				if from < i {
					out = append(out, strings.TrimSpace(s[from:i]))
				}
				from = i + 1
			}
		}
	}
	return out
}

var (
	marks      = regexp.MustCompile(`\{([^}]*)\}`)
	attPlace   = regexp.MustCompile(`^(?:%(\w\w):)?(-?0x[0-9a-f]+|)\((%\w+)?(?:,(%\w+),([1248]))?\)$`)
	intelPlace = regexp.MustCompile(`^(?:(\w+) (?:PTR|BCST) )?(?:(\w\w):)?\[(.*)\]$`)
)

func disassembledOperand(d asm.Dialect, s string, jump bool) (o asm.Operand, ok bool) {
	if d == asm.ATT && strings.HasPrefix(s, "{") || d == asm.Intel && strings.HasPrefix(s, "{") {
		return asm.Operand{Kind: asm.OperandOther, Name: strings.Trim(s, "{}")}, true
	}
	s = strings.TrimPrefix(s, "*")
	for _, m := range marks.FindAllStringSubmatch(s, -1) {
		switch w := strings.TrimPrefix(m[1], "%"); {
		case w == "z":
			o.Zeroing = true
		case strings.HasPrefix(w, "1to"):
			o.Broadcast = true
		default:
			if o.Mask, ok = numberOf(w); !ok {
				return o, false
			}
		}
	}
	s = marks.ReplaceAllString(s, "")
	number := func(s string) int64 {
		n, err := strconv.ParseInt(s, 0, 64)
		if err != nil {
			u, _ := strconv.ParseUint(s, 0, 64)
			n = int64(u)
		}
		return n
	}
	at := func(segment, base, index string, scale int, disp int64) bool {
		m := asm.Mem{Disp: disp}
		if segment == "fs" || segment == "gs" {
			m.Segment, _ = numberOf(segment)
		}
		var good bool
		if m.Base, good = numberOf(strings.TrimPrefix(base, "%")); !good && base != "" {
			return false
		}
		if index != "" {
			if m.Index, good = numberOf(strings.TrimPrefix(index, "%")); !good {
				return false
			}
			m.Scale = scale
			m.Unknown = strings.Contains(index, "mm")
		}
		o.Kind, o.Mem = asm.OperandMem, m
		return true
	}
	if d == asm.ATT {
		if f := attPlace.FindStringSubmatch(s); f != nil {
			scale, _ := strconv.Atoi(f[5])
			ok = at(f[1], f[3], f[4], scale, number("0"+f[2]))
			if f[2] == "" {
				o.Mem.Disp = 0
			} else {
				o.Mem.Disp = number(f[2])
			}
			return asTarget(o, jump), ok
		}
		if n, found := strings.CutPrefix(s, "$"); found {
			o.Kind, o.Imm = asm.OperandImm, number(n)
			return o, true
		}
	} else if f := intelPlace.FindStringSubmatch(s); f != nil {
		var base, index string
		var disp int64
		scale := 1
		for _, part := range strings.Split(strings.ReplaceAll(f[3], "-", "+-"), "+") {
			name, times, scaled := strings.Cut(part, "*")
			switch _, register := numberOf(name); {
			case scaled:
				index = name
				scale, _ = strconv.Atoi(times)
			case register && base == "":
				base = name
			case register:
				index = name
			case part != "":
				disp = number(part)
			}
		}
		ok = at(f[2], base, index, scale, disp)
		words := map[string]int{"BYTE": 8, "WORD": 16, "DWORD": 32, "FWORD": 48, "QWORD": 64, "TBYTE": 80, "XMMWORD": 128, "YMMWORD": 256, "ZMMWORD": 512}
		o.Bits = words[f[1]]
		return asTarget(o, jump), ok
	}
	name := strings.TrimPrefix(s, "%")
	if u, found := useOf(name); found {
		o.Kind, o.Reg, o.Name = asm.OperandReg, u, name
		return asTarget(o, jump), true
	}
	if len(name) == 2 && name[1] == 's' || numbered(name, "cr") || numbered(name, "dr") || numbered(name, "db") || numbered(name, "bnd") {
		o.Kind, o.Reg, o.Name = asm.OperandReg, asm.RegUse{Reg: reg.Other}, name
		return o, true
	}
	if jump {
		return asm.Operand{Kind: asm.OperandTarget, Dest: asm.Dest{Symbol: "there"}}, true
	}
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		o.Kind, o.Imm = asm.OperandImm, n
		return o, true
	}
	if _, err := strconv.ParseUint(s, 0, 64); err == nil {
		o.Kind, o.Imm = asm.OperandImm, number(s)
		return o, true
	}
	return o, false
}

// asTarget makes the operand of a jump what a reader makes of it.
func asTarget(o asm.Operand, jump bool) asm.Operand {
	if !jump {
		return o
	}
	if o.Kind == asm.OperandReg {
		return asm.Operand{Kind: asm.OperandTarget, Reg: asm.RegUse{Bits: o.Reg.Bits}, Dest: asm.Dest{Reg: o.Reg.Reg}}
	}
	m := o.Mem
	return asm.Operand{Kind: asm.OperandTarget, Bits: o.Bits, Dest: asm.Dest{Mem: &m}}
}

// ordered puts what has no order in one, to compare.
func ordered(e asm.Effects) string {
	words := func(list []string) string { slices.Sort(list); return strings.Join(slices.Compact(list), " ") }
	var reads, writes, by, memory, moves []string
	for _, u := range e.Reads {
		reads = append(reads, showUse(u))
	}
	for _, u := range e.Writes {
		writes = append(writes, showUse(u))
	}
	for _, r := range e.Addressing {
		by = append(by, registerName(r))
	}
	for _, a := range e.Memory {
		memory = append(memory, fmt.Sprintf("%s:%d:%v:%v:%v:%v", showMem(a.Mem), a.Bytes, a.Read, a.Write, a.Maybe, a.Stored))
	}
	for _, m := range e.Moves {
		moves = append(moves, fmt.Sprintf("%s=%s:%v", showUse(m.To), showExpr(m.From), m.Maybe))
	}
	return fmt.Sprintf("reads %s; writes %s; by %s; memory %s; moves %s; flags %v %v; system %v; flow %v; stack %d",
		words(reads), words(writes), words(by), words(memory), words(moves), e.ReadsFlags, e.WritesFlags, e.System, e.Flow, e.Stack)
}

// What objdump writes for a sample, and why it does not have the effects of it.
var otherwise = []struct{ text, written, why string }{
	{"l(call|jmp) .*", "(rex.* )?l(call|jmp) .*", "without the size of the pointer in memory; it is refused"},
	{"(lcall|ljmp) .*", ".* FWORD.*", "always written with 48 bits"},
	{"l[fgs]s r9, tbyte.*", ".*FWORD.*", "written with 48 bits for 80; it is refused"},
	{"(lar|lsl) r9d?, r10d?", ".*r10w.*", "the part of the source that is used"},
	{"mov r9w, ds", "mov .*r9d.*", "assembled without the prefix for 16 bits"},
	{"vgf2p8affine.*1to.*", ".*0x200.*", "clang encodes another displacement than is written"},
}

// The machine code of a sample, as objdump writes it in either syntax, has the effects of the sample.
func TestDisassembled(t *testing.T) {
	all := readDescribed(t)
	same, total := map[asm.Dialect]int{}, 0
	used := make([]bool, len(otherwise))
	var patterns [][2]*regexp.Regexp
	for _, o := range otherwise {
		patterns = append(patterns, [2]*regexp.Regexp{regexp.MustCompile("^(" + o.text + ")$"), regexp.MustCompile("^(" + o.written + ")$")})
	}
	differs := func(s, written string) bool {
		for i, p := range patterns {
			if p[0].MatchString(s) && p[1].MatchString(written) {
				used[i] = true
				return true
			}
		}
		return false
	}
	for _, s := range Samples() {
		d, ok := all[s.Text]
		if !ok {
			continue
		}
		want, err := New().Effects(s)
		if err != nil {
			continue
		}
		total++
		for dialect, text := range map[asm.Dialect]string{asm.ATT: d.att, asm.Intel: d.intel} {
			f, ok := disassembled(dialect, text)
			if !ok {
				t.Errorf("%s: cannot read %q", s.Text, text)
				continue
			}
			got, err := New().Effects(f)
			if (err != nil || ordered(got) != ordered(want)) && differs(s.Text, text) {
				continue
			}
			if err != nil {
				t.Errorf("%s: %q: %v", s.Text, text, err)
				continue
			}
			if g, w := ordered(got), ordered(want); g != w {
				t.Errorf("%s: %q:\n got %s\nwant %s", s.Text, text, g, w)
				continue
			}
			same[dialect]++
		}
	}
	for i, u := range used {
		if !u {
			t.Errorf("nothing is written otherwise as in %+v", otherwise[i])
		}
	}
	t.Logf("%d samples; the same effects from AT&T syntax for %d and from Intel syntax for %d", total, same[asm.ATT], same[asm.Intel])
}
