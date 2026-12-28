package arm64

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
)

// features are those of the assembler of LLVM 14 that add instructions.
const features = "+v9a,+sme,+sme-f64,+sme-i64,+sve2-aes,+sve2-sm4,+sve2-sha3,+sve2-bitperm,+mte,+bf16,+i8mm,+f32mm,+f64mm," +
	"+dotprod,+fp16fml,+fullfp16,+aes,+sha2,+sha3,+sm4,+mops,+hbc,+ls64,+tme,+rand,+pauth,+brbe,+spe,+ete,+rcpc-immo,+wfxt"

// llvmMC runs the assembler or disassembler, or skips the test where there is none.
func llvmMC(t *testing.T, input string, args ...string) (string, string) {
	t.Helper()
	path := ""
	for _, name := range []string{"llvm-mc-14", "llvm-mc"} {
		if found, err := exec.LookPath(name); err == nil {
			path = found
			break
		}
	}
	if path == "" {
		t.Skip("there is no llvm-mc")
	}
	cmd := exec.Command(path, append([]string{"--mattr=" + features}, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var out, messages bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &messages
	_ = cmd.Run() // it fails where a single line has an error
	return out.String(), messages.String()
}

// recorder is a table that takes everything and keeps the last Form.
type recorder struct{ form *asm.Form }

func (r recorder) Effects(f asm.Form) (asm.Effects, error) {
	*r.form = f
	var e asm.Effects
	switch f.Mnemonic {
	case "b", "br":
		e.Flow = asm.Jump
	case "ret":
		e.Flow = asm.Return
	}
	for _, o := range f.Operands {
		if o.Update != asm.NoUpdate {
			e.Writes = append(e.Writes, asm.RegUse{Reg: o.Mem.Base, Bits: 64})
		}
	}
	return e, nil
}

func formOf(text string, os asm.OS) (asm.Form, error) {
	var f asm.Form
	_, err := New(recorder{&f}).Read(asm.Source{Text: text, Line: 1, Target: asm.Target{Arch: asm.ARM64, OS: os}, Dialect: asm.GNU})
	return f, err
}

var encoding = regexp.MustCompile(`encoding: \[([^\]]*)\]`)

// relative are the instructions whose operand is a distance, which text has to give as a label.
var relative = regexp.MustCompile(`^(?:b|bl|b\.\w+|bc\.\w+|cbn?z|tbn?z|adrp?|(?:ldr|ldrsw|prfm)\s+#?\w+,\s*#)(?:\s|-|\d|$)`)

var distance = regexp.MustCompile(`#-?\d+$`)

// normal takes away what differs between the ways to write the same instruction.
func normal(f asm.Form) asm.Form {
	f.Text, f.Line = "", 0
	f.Operands = slices.Clone(f.Operands)
	if strings.HasPrefix(f.Mnemonic, "b.") || strings.HasPrefix(f.Mnemonic, "bc.") {
		f.Mnemonic = strings.NewReplacer(".cs", ".hs", ".cc", ".lo").Replace(f.Mnemonic)
	}
	for i := range f.Operands {
		o := &f.Operands[i]
		if o.Kind == asm.OperandOther {
			if o.Name == "cs" {
				o.Name = "hs"
			} else if o.Name == "cc" {
				o.Name = "lo"
			}
		}
		if o.Kind == asm.OperandList {
			o.Name = strings.TrimRight(o.Name, "0123456789")
		}
	}
	return f
}

func lines(s string) []string {
	var list []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, ".") {
			list = append(list, l)
		}
	}
	return list
}

// disassemble turns the bytes of each instruction, as in "0x00,0x01,0x02,0x03", into text.
func disassemble(t *testing.T, codes []string, args ...string) []string {
	input := strings.ReplaceAll(strings.Join(codes, "\n"), ",", " ") + "\n"
	out, _ := llvmMC(t, input, append([]string{"--disassemble"}, args...)...)
	return lines(out)
}

func cutComment(line string) string {
	line, _, _ = strings.Cut(line, "//")
	line, _, _ = strings.Cut(line, ";")
	return strings.TrimSpace(line)
}

// TestAcceptedText reads what the assembler takes, and compares it with the text the disassembler
// makes from the result.
func TestAcceptedText(t *testing.T) {
	file, err := os.ReadFile("testdata/accepted.s")
	if err != nil {
		t.Fatal(err)
	}
	written := lines(string(file))
	out, messages := llvmMC(t, strings.Join(written, "\n"), "--triple=aarch64-linux-gnu", "--show-encoding")
	codes := encoding.FindAllStringSubmatch(out, -1)
	if len(codes) != len(written) {
		t.Fatalf("%d of %d lines are assembled: %s", len(codes), len(written), messages)
	}
	var code, source []string
	for i, line := range written {
		if _, err := formOf(line, asm.Linux); err != nil {
			t.Errorf("%s: %v", line, err)
		} else if !strings.ContainsAny(codes[i][1], "AB'") { // otherwise it depends on a symbol
			code, source = append(code, codes[i][1]), append(source, line)
		}
	}
	texts := disassemble(t, code, "--triple=aarch64-linux-gnu")
	plain := disassemble(t, code, "--triple=aarch64-linux-gnu", "-M", "no-aliases")
	if len(texts) != len(code) || len(plain) != len(code) {
		t.Fatalf("%d instructions, but %d and %d lines", len(code), len(texts), len(plain))
	}
	compared, aliased := 0, 0
	for i, line := range source {
		read, _ := formOf(line, asm.Linux)
		same := false
		for _, text := range []string{cutComment(texts[i]), cutComment(plain[i])} {
			back, err := formOf(text, asm.Linux)
			if err != nil {
				t.Errorf("%s, written as %s: %v", line, text, err)
			}
			same = same || reflect.DeepEqual(normal(read), normal(back))
		}
		if same {
			compared++
		} else if aliased++; !otherwise[line] {
			t.Errorf("%s is read differently from %s and %s", line, texts[i], plain[i])
		}
	}
	t.Logf("%d lines read, %d equal to the disassembly, %d written in another way there", len(written), compared, aliased)
}

// otherwise are the lines that the disassembler writes with another mnemonic or a name for a number.
var otherwise = map[string]bool{
	"fmov d0, #1.0": true, "fmov d0, #-1.5e0": true, "prfm #3, [x0]": true, "dsb #15": true,
	"sys #3, C7, C5, #1, x0": true, "sys 3, c7, c5, 1": true, "movz x0, 1, lsl 16": true,
}

// lossy: the disassembler leaves the arrangement or all operands out of some texts in Apple's way.
var lossy = regexp.MustCompile(`^[a-z0-9]+(?:$|\s.*\bv[0-9]+(?:\[|,|$))`)

// seed can be set to read other instructions than those of every run.
func seed() uint64 {
	n, _ := strconv.ParseUint(os.Getenv("ARM64_SEED"), 10, 64)
	return n
}

// TestDisassembly reads the text of random instructions in the ways of GNU and of Apple. Both, and
// the text without aliases where it has the same mnemonic, must give the same Form.
func TestDisassembly(t *testing.T) {
	count := 60_000
	if testing.Short() {
		count = 5_000
	}
	random := rand.New(rand.NewPCG(seed(), 14))
	var codes []string
	for range count {
		w := random.Uint32()
		if random.IntN(2) == 0 { // SVE and SME, which are a small part of all words
			w = w&^0x1e000000 | []uint32{0x04000000, 0}[random.IntN(2)]
		}
		codes = append(codes, fmt.Sprintf("0x%02x,0x%02x,0x%02x,0x%02x", w&0xff, w>>8&0xff, w>>16&0xff, w>>24))
	}
	// Keep the words that are instructions, so that the outputs have the same number of lines.
	_, messages := llvmMC(t, strings.ReplaceAll(strings.Join(codes, "\n"), ",", " ")+"\n", "--disassemble", "--triple=aarch64-linux-gnu")
	bad := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^<stdin>:(\d+):`).FindAllStringSubmatch(messages, -1) {
		bad[m[1]] = true
	}
	var good []string
	for i, c := range codes {
		if !bad[fmt.Sprint(i+1)] {
			good = append(good, c)
		}
	}
	gnu := disassemble(t, good, "--triple=aarch64-linux-gnu")
	plain := disassemble(t, good, "--triple=aarch64-linux-gnu", "-M", "no-aliases")
	apple := disassemble(t, good, "--triple=arm64-apple-macos", "--output-asm-variant=1")
	if len(gnu) != len(good) || len(plain) != len(good) || len(apple) != len(good) {
		t.Fatalf("%d instructions, but %d, %d and %d lines", len(good), len(gnu), len(plain), len(apple))
	}
	mnemonics := map[string]bool{}
	readings, failures, skipped := 0, 0, 0
	fail := func(format string, args ...any) {
		if failures++; failures <= 60 {
			t.Errorf(format, args...)
		}
	}
	for i := range good {
		var forms []asm.Form
		for k, text := range []string{gnu[i], plain[i], apple[i]} {
			text = strings.ReplaceAll(cutComment(text), "\t", " ")
			system := asm.Linux
			if k == 2 {
				system = asm.Darwin
			}
			if k == 2 && lossy.MatchString(text) && text != strings.ReplaceAll(cutComment(gnu[i]), "\t", " ") {
				skipped++
				continue
			}
			if relative.MatchString(text) {
				text = distance.ReplaceAllString(text, "target")
			}
			f, err := formOf(text, system)
			if err != nil {
				fail("%s: %v", text, err)
				continue
			}
			readings++
			mnemonics[f.Mnemonic] = true
			forms = append(forms, normal(f))
		}
		if len(forms) < 2 {
			continue
		}
		// A logical instruction of SVE has one encoding for several arrangements.
		oneOfMany := len(forms[0].Operands) > 0 && strings.HasPrefix(forms[0].Operands[0].Name, "z") &&
			slices.Contains([]string{"and", "orr", "eor", "dupm"}, forms[1].Mnemonic)
		// Without aliases an index that is not shifted is printed as if it were.
		for k, o := range forms[1].Operands {
			if o.Kind == asm.OperandMem && k < len(forms[0].Operands) && forms[0].Operands[k].Mem.Index != asm.NoReg &&
				forms[0].Operands[k].Extend == "" && o.Extend == "lsl" {
				forms[1].Operands[k] = forms[0].Operands[k]
			}
		}
		if !oneOfMany && forms[0].Mnemonic == forms[1].Mnemonic && len(forms[0].Operands) == len(forms[1].Operands) && !reflect.DeepEqual(forms[0], forms[1]) {
			fail("%s and %s:\n%+v\n%+v", gnu[i], plain[i], forms[0].Operands, forms[1].Operands)
		}
		if len(forms) == 3 && !reflect.DeepEqual(forms[0], forms[2]) {
			fail("%s and %s:\n%+v\n%+v", gnu[i], apple[i], forms[0], forms[2])
		}
	}
	t.Logf("%d instructions with %d mnemonics, %d texts read, %d without their arrangement left out, %d failures",
		len(good), len(mnemonics), readings, skipped, failures)
}

// TestCompilerOutput reads the whole file that a compiler writes, for each system.
func TestCompilerOutput(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("there is no clang")
	}
	read := 0
	for triple, system := range map[string]asm.OS{
		"aarch64-linux-gnu": asm.Linux, "arm64-apple-macos": asm.Darwin, "aarch64-pc-windows-msvc": asm.Windows, "aarch64-w64-windows-gnu": asm.Windows,
	} {
		for _, options := range []string{"-O0", "-O2", "-O2 -g", "-O3 -march=armv9-a"} {
			args := append(strings.Fields(options), "-w", "--target="+triple, "-S", "-o", "-", "testdata/sample.c")
			text, err := exec.Command(clang, args...).Output()
			if err != nil {
				t.Fatalf("clang %v: %v", args, err)
			}
			var last asm.Form
			p, err := New(recorder{&last}).Read(asm.Source{Text: string(text), Line: 1, Target: asm.Target{Arch: asm.ARM64, OS: system}, Dialect: asm.GNU})
			if err != nil {
				t.Errorf("%s %s: %v", triple, options, err)
				continue
			}
			// The assembler does not read the names that the compiler gives to constants on Windows.
			out, messages := llvmMC(t, strings.ReplaceAll(string(text), "__xmm@", "__xmm_"), "--triple="+triple, "--show-encoding")
			if want := strings.Count(out, "encoding: ["); len(p.Insts) != want || want == 0 {
				t.Errorf("%s %s: %d instructions, want %d %s", triple, options, len(p.Insts), want, messages)
			}
			read += len(p.Insts)
		}
	}
	t.Logf("%d instructions", read)
}
