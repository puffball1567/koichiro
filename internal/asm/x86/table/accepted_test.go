package table

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// testdata/accepted.txt lists what GNU as and clang accept: every mnemonic that the assembler knows,
// tried on every list of operands below. Write it anew with
//
//	go test ./internal/asm/x86/table -run Accepted -record -timeout 60m
var record = flag.Bool("record", false, "ask the assemblers and write testdata/accepted.txt")

type atom struct {
	name, att, intel string
	operand          asm.Operand
}

func registerAtom(name, text string, r asm.Reg, bits int) atom {
	return atom{name, "%" + text, text, asm.Operand{Kind: asm.OperandReg, Name: text, Reg: asm.RegUse{Reg: r, Bits: bits}}}
}

var atoms = func() map[string]atom {
	m := map[string]atom{}
	for _, a := range []atom{
		registerAtom("r8", "bl", reg.RBX, 8), registerAtom("r16", "bx", reg.RBX, 16),
		registerAtom("r32", "ebx", reg.RBX, 32), registerAtom("r64", "rbx", reg.RBX, 64),
		registerAtom("al", "al", reg.RAX, 8), registerAtom("ax", "ax", reg.RAX, 16), registerAtom("eax", "eax", reg.RAX, 32),
		registerAtom("rax", "rax", reg.RAX, 64), registerAtom("cl", "cl", reg.RCX, 8), registerAtom("dx", "dx", reg.RDX, 16),
		registerAtom("x", "xmm1", reg.ZMM0+1, 128), registerAtom("y", "ymm1", reg.ZMM0+1, 256), registerAtom("z", "zmm1", reg.ZMM0+1, 512),
		registerAtom("mm", "mm1", reg.ST0+1, 64), registerAtom("k", "k1", reg.K0+1, 64), registerAtom("t1", "tmm1", reg.TMM0+1, tileBits),
		registerAtom("t2", "tmm2", reg.TMM0+2, tileBits), registerAtom("t3", "tmm3", reg.TMM0+3, tileBits),
		registerAtom("st", "st", reg.ST0, 80), registerAtom("st1", "st(1)", reg.ST0+1, 80),
		registerAtom("fs", "fs", reg.FS, 64), registerAtom("ds", "ds", reg.Other, 16),
		registerAtom("cr", "cr0", reg.Other, 64), registerAtom("dr", "dr0", reg.Other, 64),
		{"i", "$3", "3", asm.Operand{Kind: asm.OperandImm, Imm: 3}},
		{"rel", "foo", "foo", asm.Operand{Kind: asm.OperandTarget, Dest: asm.Dest{Symbol: "foo"}}},
		{"m", "(%rdi)", "", asm.Operand{Kind: asm.OperandMem, Mem: asm.Mem{Base: reg.RDI, Scale: 1}}},
	} {
		m[a.name] = a
	}
	for bits, word := range map[int]string{8: "byte", 16: "word", 32: "dword", 64: "qword", 80: "tbyte", 128: "xmmword", 256: "ymmword", 512: "zmmword"} {
		o := m["m"].operand
		o.Bits = bits
		n := "m" + strconv.Itoa(bits)
		m[n] = atom{n, "", word + " ptr [rdi]", o}
	}
	for _, v := range []string{"x", "y", "z"} { // with a mask, and with an index of a vector
		a := m[v]
		a.name, a.att, a.intel = v+"k", a.att+"{%k2}", a.intel+"{k2}"
		a.operand.Mask = reg.K0 + 2
		m[a.name] = a
		o := m["m"].operand
		o.Mem.Index = reg.ZMM0 + 3
		m["v"+v] = atom{"v" + v, "(%rdi,%" + v + "mm3)", "", o}
	}
	a := m["m"]
	a.name, a.att = "vxk", "(%rdi,%xmm3){%k2}"
	a.operand.Mem.Index, a.operand.Mask = reg.ZMM0+3, reg.K0+2
	m["vxk"] = a
	return m
}()

// shapes returns the lists of operands, the destination first.
func shapes(d asm.Dialect) []string {
	list := func(s string) []string { return strings.Fields(s) }
	mem := "m"
	if d == asm.Intel {
		mem = "m8 m16 m32 m64 m80 m128 m256 m512"
	}
	out := []string{""}
	product := func(sets ...string) {
		rows := []string{""}
		for _, s := range sets {
			var next []string
			for _, r := range rows {
				for _, a := range list(s) {
					next = append(next, strings.TrimPrefix(r+","+a, ","))
				}
			}
			rows = next
		}
		out = append(out, rows...)
	}
	all := "r8 r16 r32 r64 x y z mm k st st1 i " + mem
	product(all + " al ax eax rax cl dx fs ds t1 rel")
	product(all, all)
	product("al ax eax rax", "dx i "+mem)
	product("dx i", "al ax eax rax")
	product("r8 r16 r32 r64 "+mem, "cl fs ds cr dr")
	product("fs ds cr dr", "r16 r32 r64 "+mem)
	product("t1", mem)
	product(mem, "t1")
	product("x y z k r32 r64 mm "+mem, "x y z k r32 r64 mm", "x y z k r32 r64 mm i "+mem)
	product("r16", "r16 "+mem, "i")
	product("r32 r64", mem, "i r32 r64")
	product("x y z k", mem, "i")
	product("r16 r32 r64 "+mem, "r16 r32 r64", "cl i")
	product("x y z k", "x y z", "x y z r32 r64 "+mem, "i x y z")
	product("xk yk zk", "x y z "+mem)
	product("xk yk zk", "x y z", "x y z i "+mem)
	product("t1", "t2", "t3")
	if d == asm.ATT {
		product("x y xk yk zk", "vx vy vz")
		product("x y", "vx vy", "x y")
		product("vxk", "x y z")
	}
	sort.Strings(out)
	return slices.Compact(out)
}

func shapeOperands(shape string) []asm.Operand {
	var out []asm.Operand
	for _, a := range strings.Split(shape, ",") {
		if a != "" {
			out = append(out, atoms[a].operand)
		}
	}
	return out
}

func shapeText(mnemonic, shape string, d asm.Dialect) string {
	var out []string
	for _, a := range strings.Split(shape, ",") {
		if a == "" {
			continue
		}
		if d == asm.ATT {
			out = append([]string{atoms[a].att}, out...)
		} else {
			out = append(out, atoms[a].intel)
		}
	}
	return mnemonic + " " + strings.Join(out, ", ")
}

func dialectName(d asm.Dialect) string {
	return map[asm.Dialect]string{asm.ATT: "att", asm.Intel: "intel"}[d]
}

func TestAcceptedByAssemblers(t *testing.T) {
	path := filepath.Join("testdata", "accepted.txt")
	if *record {
		recordAccepted(t, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	table := New()
	names, namesFound, total, found := map[string]bool{}, map[string]bool{}, 0, 0
	missing, excused := map[string][]string{}, map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line) // dialect, assemblers, mnemonic, shapes
		d := map[string]asm.Dialect{"att": asm.ATT, "intel": asm.Intel}[f[0]]
		key := f[0] + " " + f[1] + " " + f[2]
		names[key] = true
		for _, s := range f[3:] {
			s = strings.TrimPrefix(s, "-")
			total++
			operands := shapeOperands(s)
			_, err := table.Effects(asm.Form{Line: 1, Text: shapeText(f[2], s, d), Mnemonic: f[2], Dialect: d, Operands: operands})
			if err != nil && s == "rel" { // foo alone is a place in memory for most instructions
				operands[0] = asm.Operand{Kind: asm.OperandMem, Mem: asm.Mem{Symbol: "foo"}}
				_, err = table.Effects(asm.Form{Line: 1, Text: shapeText(f[2], s, d), Mnemonic: f[2], Dialect: d, Operands: operands})
			}
			if err == nil || strings.Contains(err.Error(), "its operands do not say") {
				found++
				namesFound[key] = true
				continue
			}
			if why := expected(f[2], s, err.(*asm.Error).Reason); why != "" {
				excused[why]++
				continue
			}
			missing[key] = append(missing[key], s+" ("+err.(*asm.Error).Reason+")")
		}
	}
	t.Logf("%d of %d mnemonics, %d of %d lists of operands", len(namesFound), len(names), found, total)
	for why, n := range excused {
		t.Logf("refused: %5d %s", n, why)
	}
	var keys []string
	for k := range missing {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Errorf("%s: %s", k, strings.Join(missing[k][:min(6, len(missing[k]))], "; "))
	}
}

func recordAccepted(t *testing.T, path string) {
	mnemonics := map[string]bool{}
	for n := range parsed().names {
		mnemonics[n] = true
	}
	for n := range aliases {
		mnemonics[n] = true
	}
	for n := range attNames {
		mnemonics[n] = true
	}
	words := regexp.MustCompile(`^[a-z][a-z0-9_]{1,19}$`)
	for _, pattern := range []string{"/usr/bin/x86_64-linux-gnu-as", "/usr/lib/x86_64-linux-gnu/libopcodes-*.so", "/usr/lib/llvm-14/lib/libLLVM-14.so"} {
		files, _ := filepath.Glob(pattern)
		if len(files) == 0 {
			t.Fatalf("no %s", pattern)
		}
		program, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(pattern, "LLVM") {
			// The names stand in one table there, each after a byte with its length.
			at := bytes.Index(program, []byte("\x03aaa\x03aad"))
			for at >= 0 && program[at] != 0 {
				w := program[at+1 : at+1+int(program[at])]
				if !words.Match(w) {
					break
				}
				mnemonics[string(w)] = true
				at += 1 + len(w)
			}
			continue
		}
		for _, w := range bytes.FieldsFunc(program, func(r rune) bool { return r < ' ' || r > '~' }) {
			if words.Match(w) {
				mnemonics[string(w)] = true
			}
		}
	}
	var order []string
	for n := range mnemonics {
		order = append(order, n)
		for _, s := range []string{"b", "w", "l", "q"} {
			if !mnemonics[n+s] && !strings.HasPrefix(n, "v") {
				order = append(order, n+s)
			}
		}
	}
	sort.Strings(order)
	version := func(name string) string {
		b, _ := exec.Command(name, "--version").Output()
		first, _, _ := strings.Cut(string(b), "\n")
		return first
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Written by accepted_test.go from:\n# as: %s\n# clang: %s\n", version("as"), version("clang"))
	out.WriteString("# dialect, assembler, mnemonic, lists of operands with the destination first; - for none\n")
	for _, d := range []asm.Dialect{asm.ATT, asm.Intel} {
		for _, tool := range []string{"as", "clang"} {
			accepted := map[string][]string{}
			var lines [][2]string
			flush := func() {
				good, _ := assemble(t, tool, d, lines)
				for _, l := range good {
					accepted[l[0]] = append(accepted[l[0]], l[1])
				}
				lines = lines[:0]
			}
			list := shapes(d)
			for _, n := range order {
				lines = append(lines, [2]string{n, ""})
			}
			_, unknown := assemble(t, tool, d, lines)
			lines = lines[:0]
			for _, n := range order {
				if unknown[n] {
					continue
				}
				for _, s := range list {
					lines = append(lines, [2]string{n, s})
				}
				if len(lines) > 200000 {
					flush()
				}
			}
			flush()
			t.Logf("%s %s: %d mnemonics", dialectName(d), tool, len(accepted))
			for _, n := range order {
				if len(accepted[n]) == 0 {
					continue
				}
				fmt.Fprintf(&out, "%s %s %s", dialectName(d), tool, n)
				for _, s := range accepted[n] {
					if s == "" {
						s = "-"
					}
					out.WriteString(" " + s)
				}
				out.WriteString("\n")
			}
		}
	}
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assemble returns the lines without an error, and the mnemonics that the assembler does not know.
func assemble(t *testing.T, tool string, d asm.Dialect, lines [][2]string) (good [][2]string, unknown map[string]bool) {
	dir := t.TempDir()
	var text bytes.Buffer
	if d == asm.Intel {
		text.WriteString(".intel_syntax noprefix\n")
	} else {
		text.WriteString("\n")
	}
	for _, l := range lines {
		text.WriteString(shapeText(l[0], l[1], d) + "\n")
	}
	file := filepath.Join(dir, "in.s")
	if err := os.WriteFile(file, text.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--64", "-o", os.DevNull, file}
	if tool == "clang" {
		args = []string{"-c", "--target=x86_64-linux-gnu", "-march=sapphirerapids", "-Wa,-W", "-o", os.DevNull, file}
	}
	message, _ := exec.Command(tool, args...).CombinedOutput()
	bad := map[int]bool{}
	unknown = map[string]bool{}
	for _, m := range bytes.Split(message, []byte("\n")) {
		_, rest, ok := bytes.Cut(m, []byte("in.s:"))
		number, text, _ := bytes.Cut(rest, []byte(":"))
		n, err := strconv.Atoi(string(number))
		if !ok || err != nil || !bytes.Contains(text, []byte("rror: ")) {
			continue
		}
		bad[n] = true
		if bytes.Contains(text, []byte("no such instruction")) || bytes.Contains(text, []byte("invalid instruction mnemonic")) {
			unknown[lines[n-2][0]] = true
		}
	}
	if len(bad) == 0 {
		t.Fatalf("%s: no errors at all: %.300s", tool, message)
	}
	for i, l := range lines {
		if !bad[i+2] {
			good = append(good, l)
		}
	}
	return good, unknown
}

var (
	prefixWords = regexp.MustCompile(`^(rex.*|rep(n?[ez])?|lock|addr32|adword|data16|[cdefgs]s|bnd|notrack|xacquire|xrelease|hnt|ht)$`)
	vectorIndex = regexp.MustCompile(`(^|,)v[xyz]k?(,|$)`)
	// Names that only GNU as has, and those of the instructions of VIA that the tables have with rep alone.
	rareNames = regexp.MustCompile(`^(clr[bwlq]?|s(cmp|lod|mov|sca|sto)[bwlq]?|ssca[bwlq]?|ssto[bwlq]?|montmul|xcrypt...|xsha1|xsha256|setssbsyb|clw)$`)
)

// expected gives the reason why the tables refuse what an assembler accepts, or nothing.
func expected(mnemonic, shape, reason string) string {
	if (mnemonic == "push" || mnemonic == "pop") && shape == "fs" && strings.Contains(reason, "assemblers differ") {
		return "a segment register without a size"
	}
	at := func(names, shapes string) bool {
		return slices.Contains(strings.Fields(names), mnemonic) && regexp.MustCompile("^("+shapes+")$").MatchString(shape)
	}
	base := strings.TrimRight(mnemonic, "bwlq")
	switch {
	case prefixWords.MatchString(mnemonic):
		return "a prefix"
	case rareNames.MatchString(mnemonic):
		return "a name that is not known"
	case strings.Contains(reason, "size of the access open"):
		return "an access whose size the text does not say"
	case mnemonic[0] == 'v' && strings.HasSuffix(shape, ",i") && !strings.Contains(shape, "m"):
		return "a rounding mode written as a number"
	case vectorIndex.MatchString(shape):
		return "a vector as index where the instruction has none"
	case strings.Contains(reason, "a stack frame"):
		return "a frame that is not known"
	case strings.HasPrefix(mnemonic, "ud"):
		return "operands of an instruction that only traps"
	case shape == "eax" || shape == "r32":
		return "an address of 32 bits"
	case strings.HasPrefix(mnemonic, "lods") || strings.HasPrefix(mnemonic, "xlat"):
		return "an address that the instruction does not use"
	case shape == "i" || strings.HasPrefix(shape, "m") && !strings.Contains(shape, ",") && (base == "ca" || base == "jmp" || base == "ljmp" || strings.HasPrefix(mnemonic, "lca")):
		return "a jump to a number, or through memory of a size that no pointer has"
	case at("call callw calll jmp jmpw cal lcallw ljmpw retw", ".*") || at("loopl loopel loopnel loopzl loopnzl", "rel"):
		return "a jump with a size of 16 or 32 bits"
	case at("enqcmd enqcmds movdir64b", "(eax|r32),.*"):
		return "an address of 32 bits"
	case strings.HasPrefix(mnemonic, "scas") || strings.HasPrefix(mnemonic, "stos") || at("cmpsd movsd", "m,m") || at("invlpg", ""):
		return "an address that the instruction does not use"
	case at("div divb idiv idivb", "al,.*") || at("pvalidate rmpadjust rmpupdate vmsave", "rax"):
		return "a register written out that the manual does not write"
	case at("in", "dx"):
		return "an access whose size the text does not say"
	case at("fldt fstpt inl outl", ".*"):
		return "a letter of AT&T syntax in the other"
	case at("fcoml fcompl fldl fstl fstpl", "st1?") || at("crc32q", "r64,(cl|r8)") || at("cvtsd2siq cvttsd2siq", "(eax|r32),m64") ||
		at("tpause umwait", "r64|rax") || at("movsx movsxd", ".*(r32|eax|m32)") || at("movl movw", "[df]s,.*") || at("lar larq lsl lslq", "(eax|rax|r32|r64),.*") || at("wait", ".s"):
		return "a letter or an operand of a size that the instruction does not have"
	case at("vmovss vmovsd vmovsh", "x[k]?,.*,x") || at("vcvttps2dq", ".*") || at("vlddqu vmaskmovpd vmaskmovps vmovntdq vmovntdqa vmovntpd vmovntps vpmaskmovd vpmaskmovq", ".*"):
		return "registers of the wrong kind or size, which GNU as does not notice"
	case at("mov", "(mm|x),m|m,(mm|x)") || at("vpand vpandn vpor vpxor", ".*,m.*") || strings.HasPrefix(mnemonic, "vph"):
		return "a name that stands for another instruction with clang alone"
	case regexp.MustCompile("^(aes(enc|dec)(wide)?(128|256)kl|clrssbsy|rstorssp|l[fgs]s|tileloaddt?1?|tilestored)$").MatchString(mnemonic) && strings.Contains(shape, "m"):
		return "memory of a size that the instruction does not have"
	case regexp.MustCompile("^fn?(save|stenv|rstor|ldenv)w$").MatchString(mnemonic) || at("frstorw fldenvw", ".*"):
		return "the x87 state of 16 bits"
	}
	return ""
}
