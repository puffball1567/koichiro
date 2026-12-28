package x86

import (
	"bufio"
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// These tests compare what is read with what the assemblers and compilers of the machine make of the same
// // text. They are skipped where the tools are missing or are for another processor, as they are on arm64.

const noprefix = ".intel_syntax noprefix\n"

func need(t *testing.T, tool string) {
	missing := func(why string) {
		if os.Getenv("CI") != "" && runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	if _, err := exec.LookPath(tool); err != nil {
		missing(tool + " is not installed")
	}
	switch tool {
	case "as":
		if _, err := assemble(t, tool, "movq %rax, %rbx\n"); err != nil {
			missing("as is not for x86-64")
		}
	case "objdump":
		if out, _ := exec.Command(tool, "--version").Output(); !bytes.Contains(out, []byte("GNU")) {
			missing("objdump is not that of GNU")
		}
		if out, _ := exec.Command(tool, "-i").Output(); !bytes.Contains(out, []byte("x86-64")) {
			missing("objdump is not for x86-64")
		}
	}
}

func assemble(t *testing.T, tool, text string) (object string, err error) {
	dir := t.TempDir()
	object = filepath.Join(dir, "a.o")
	in := filepath.Join(dir, "a.s")
	if err := os.WriteFile(in, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{in, "-o", object}
	if tool != "as" {
		args = append([]string{"-c", "--target=x86_64-linux-gnu"}, args...)
	}
	out, err := exec.Command(tool, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %v\n%.2000s", tool, err, out)
	}
	return object, nil
}

var (
	instLine = regexp.MustCompile(`^ *[0-9a-f]+:\t(.*?) *$`)
	// GNU objdump 2.38 writes the rounding as an operand of its own, which is what every assembler reads, and
	// newer ones write it behind the last operand.
	attached = regexp.MustCompile(`([0-9])(\{(?:r[nduz]-)?sae\})`)
)

// disassemble returns the instructions of an object file, and with relocs what the linker will put into them.
func disassemble(t *testing.T, object, syntax string, relocs bool, each func(string)) {
	args := []string{"-d", "--no-show-raw-insn", "-M", syntax}
	if relocs {
		args = append(args, "-r")
	}
	cmd := exec.Command("objdump", append(args, object)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if m := instLine.FindStringSubmatch(lines.Text()); m != nil {
			text := m[1]
			if syntax == "intel" {
				text = attached.ReplaceAllString(text, "$1,$2")
			}
			each(text)
		} else if relocs && strings.Contains(lines.Text(), "R_X86_64") {
			each(strings.Join(strings.Fields(lines.Text()), " "))
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func all(t *testing.T, object, syntax string, relocs bool) (out []string) {
	disassemble(t, object, syntax, relocs, func(s string) { out = append(out, s) })
	return out
}

// unpadded leaves out the nops with which an assembler for Windows fills up a section behind n instructions.
func unpadded(lines []string, n int) []string {
	for len(lines) > n && lines[len(lines)-1] == "nop" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// plainForm is a form without what the two syntaxes write differently.
func plainForm(f asm.Form) string {
	ops := append([]asm.Operand(nil), f.Operands...)
	for i := range ops {
		if n, ok := strings.CutPrefix(ops[i].Name, "db"); ok {
			ops[i].Name = "dr" + n
		}
	}
	width := 64
	for _, o := range ops {
		if o.Kind == asm.OperandReg && o.Reg.Bits < width {
			width = o.Reg.Bits
		}
	}
	mem := func(m *asm.Mem) {
		if m.Scale == 1 && (m.Base == 0 || m.Base > m.Index && !isVector(m.Index)) && m.Base != reg.RSP {
			m.Base, m.Index = m.Index, m.Base
			if m.Index == 0 {
				m.Scale = 0
			}
		}
	}
	for i := range ops {
		o := &ops[i]
		o.Bits = 0
		mem(&o.Mem)
		if o.Dest.Mem != nil {
			m := *o.Dest.Mem
			mem(&m)
			o.Dest.Mem = &m
		}
		if o.Kind == asm.OperandImm && width < 32 {
			o.Imm &= 1<<width - 1
		} else if o.Imm == int64(uint32(o.Imm)) {
			o.Imm = int64(int32(o.Imm)) // the disassembler writes the numbers of 32 bits without a sign
		}
	}
	return str(ops)
}

func one(text string, d asm.Dialect, bound ...asm.Binding) (string, error) {
	f, _, err := readForms(text, d, bound...)
	if err != nil {
		return "", err
	}
	if len(f) != 1 {
		return "", fmt.Errorf("%d instructions", len(f))
	}
	return plainForm(f[0]), nil
}

// Both spellings have to assemble to the same bytes and read as the same operands.
func TestPairs(t *testing.T) {
	need(t, "as")
	need(t, "objdump")
	tools := []string{"as"}
	if _, err := exec.LookPath("clang"); err == nil {
		tools = append(tools, "clang")
	}
	for _, p := range [][2]string{
		{"movl foo, %eax", "mov eax, dword ptr foo"},
		{"movl foo+4(%rip), %eax", "mov eax, dword ptr foo[rip+4]"},
		{"movl foo+4(%rip), %eax", "mov eax, dword ptr [rip+foo+4]"},
		{"movl foo-4(,%rax,8), %eax", "mov eax, foo[rax*8-4]"},
		{"movl foo+8(%rbx,%rax,8), %eax", "mov eax, foo[rbx+rax*8+8]"},
		{"movq $foo+4, %rax", "mov rax, offset foo+4"},
		{"movq foo@GOTPCREL(%rip), %rax", "mov rax, qword ptr foo@GOTPCREL[rip]"},
		{"movq foo@GOTPCREL(%rip), %rax", "mov rax, qword ptr [rip+foo@GOTPCREL]"},
		{"movl %fs:foo@tpoff, %eax", "mov eax, dword ptr fs:foo@tpoff"},
		{"movl %fs:foo@tpoff(%rbx), %eax", "mov eax, dword ptr fs:[rbx+foo@tpoff]"},
		{"movq %fs:0, %rax", "mov rax, qword ptr fs:0"},
		{"call foo@PLT", "call foo@PLT"},
		{"call *foo(%rip)", "call qword ptr [rip+foo]"},
		{"call *foo@GOTPCREL(%rip)", "call [qword ptr foo@GOTPCREL+rip]"},
		{"jmp *8(%rax,%rbx,8)", "jmp qword ptr [rax+rbx*8+8]"},
		{"jmp *%r11", "jmp r11"},
		{"jne foo", "jne foo"},
		{"leaq (%rax,%rax,4), %rcx", "lea rcx, [rax*5]"},
		{"leaq 24(%rax,%rbx,2), %rcx", "lea rcx, [2*rbx+rax+3*8]"},
		{"leaq (%rsp,%rbx), %rcx", "lea rcx, [rbx+rsp]"},
		{"leaq 12(%rax,%rbx,2), %rcx", "lea rcx, 8[rax][rbx*2+4]"},
		{"movb $'a', %al", "mov al, 'a'"},
		{"movl $1|6&3, %eax", "mov eax, 1 or 6 and 3"},
		{"movl $(1+2)<<3, %eax", "mov eax, (1+2) shl 3"},
		{"movl $~5&0xff, %eax", "mov eax, not 5 and 0xff"},
		{"movl $017+0b11, %eax", "mov eax, 017+0b11"},
		{"movl $100/7*3-9, %eax", "mov eax, 100/7*3-9"},
		{"enter $16, $1", "enter 16, 1"},
		{"monitor", "monitor"},
		{"vaddps {ru-sae}, %zmm1, %zmm2, %zmm3{%k1}{z}", "vaddps zmm3{k1}{z}, zmm2, zmm1, {ru-sae}"},
		{"vcmpps $5, {sae}, %zmm1, %zmm2, %k3{%k1}", "vcmpps k3{k1}, zmm2, zmm1, {sae}, 5"},
		{"vaddps 4(%rax){1to16}, %zmm2, %zmm3", "vaddps zmm3, zmm2, dword ptr [rax+4]{1to16}"},
		{"fsub %st, %st(3)", "fsubr st(3), st"},
		{"movl $5, %gs:(%eax,%ebx,2)", "mov dword ptr gs:[eax+ebx*2], 5"},
	} {
		a, err := one(p[0], asm.ATT)
		if err != nil {
			t.Error(p[0], err)
			continue
		}
		b, intelErr := one(p[1], asm.Intel)
		if strings.Contains(p[1], "[qword") { // read by one assembler only
			if intelErr == nil {
				t.Error(p[1], "is not refused")
			}
			continue
		}
		if intelErr != nil || a != b {
			t.Errorf("%s: %s\n%s: %s %v", p[0], a, p[1], b, intelErr)
		}
		for _, tool := range tools {
			x, err1 := assemble(t, tool, p[0]+"\n")
			y, err2 := assemble(t, tool, noprefix+p[1]+"\n")
			if err1 != nil || err2 != nil {
				t.Logf("%s does not know %q or %q", tool, p[0], p[1])
				continue
			}
			if x, y := all(t, x, "att", true), all(t, y, "att", true); strings.Join(x, "\n") != strings.Join(y, "\n") {
				t.Errorf("%s: %q is %q, %q is %q", tool, p[0], x, p[1], y)
			}
		}
	}
}

// generator writes instructions in AT&T syntax.
type generator struct{ *rand.Rand }

func (g generator) pick(s ...string) string { return s[g.Intn(len(s))] }

func (g generator) general(bits int) string {
	if bits == 8 && g.Intn(4) == 0 {
		return g.pick("%ah", "%bh", "%ch", "%dh")
	}
	return "%" + spelled[part{reg.RAX + asm.Reg(g.Intn(16)), 0, bits}]
}

func (g generator) number() string {
	n := []int{0, 1, 5, 8, 100, 127, 128, 4096, 1 << 20, 1<<31 - 1}[g.Intn(10)]
	return g.pick(fmt.Sprint(n), fmt.Sprintf("0x%x", n), fmt.Sprintf("0%o", n), fmt.Sprintf("0b%b", n), fmt.Sprintf("-%d", n),
		fmt.Sprintf("(%d-1)*1", n), fmt.Sprintf("%d|3", n), fmt.Sprintf("%d>>1+0", n), fmt.Sprintf("~%d", n), fmt.Sprintf("%d%%7+2*3", n))
}

func (g generator) memory(vector string) string {
	seg := g.pick("", "", "", "", "%fs:", "%gs:")
	disp := g.pick("", g.number())
	bits := 64
	if g.Intn(8) == 0 {
		bits = 32
	}
	base, index := g.general(bits), g.general(bits)
	for strings.HasSuffix(index, "sp") {
		index = g.general(bits)
	}
	scale := g.pick("1", "2", "4", "8")
	if vector != "" {
		return seg + disp + "(" + base + "," + vector + "," + scale + ")"
	}
	switch g.Intn(6) {
	case 0:
		return seg + disp + "(" + base + ")"
	case 1:
		return seg + disp + "(" + base + "," + index + ")"
	case 2:
		return seg + disp + "(," + index + "," + scale + ")"
	case 3:
		return seg + g.number()
	case 4:
		return seg + disp + " ( " + base + " , " + index + " , " + scale + " ) "
	}
	return seg + disp + "(" + base + "," + index + "," + scale + ")"
}

func (g generator) vector(kind string) string { return fmt.Sprintf("%%%s%d", kind, g.Intn(32)) }

func (g generator) instruction() string {
	size := g.Intn(4)
	bits, s := 8<<size, "bwlq"[size:size+1]
	rm := func() string {
		if g.Intn(2) == 0 {
			return g.general(bits)
		}
		return g.memory("")
	}
	noREX := func(a, b string) bool { // ah with a register that needs a prefix does not exist
		return strings.Contains("%ah%bh%ch%dh", a) || strings.Contains("%ah%bh%ch%dh", b)
	}
	mask := func() string { return g.pick("", "", fmt.Sprintf("{%%k%d}", 1+g.Intn(7))) }
	zero := func() string {
		if m := mask(); m != "" {
			return m + g.pick("", "{z}")
		}
		return ""
	}
	switch g.Intn(14) {
	case 0, 1:
		a, b := g.general(bits), rm()
		if noREX(a, b) {
			a, b = "%al", "%bl"
			if bits != 8 {
				return "nop"
			}
		}
		if g.Intn(2) == 0 && !strings.HasPrefix(b, "%") {
			a, b = b, a
		}
		return g.pick("mov", "add", "sub", "xor", "cmp", "and") + s + " " + a + ", " + b
	case 2:
		return g.pick("add", "mov", "test") + "l $" + g.number() + ", " + strings.ReplaceAll(g.memory(""), "%es:", "")
	case 3:
		return "lea " + g.memory("") + ", " + g.general(64)
	case 4:
		return g.pick("push", "pop") + "q " + g.pick(g.general(64), g.memory(""))
	case 5:
		return g.pick("movzbl ", "movsbl ") + g.memory("") + ", " + g.general(32)
	case 6:
		k := g.pick("xmm", "ymm", "zmm")
		// no addition: newer versions of clang swap its operands where that is shorter
		return "vsubps " + g.pick(g.vector(k), g.memory("")) + ", " + g.vector(k) + ", " + g.vector(k) + zero()
	case 7:
		return "vaddpd " + g.memory("") + "{1to8}, " + g.vector("zmm") + ", " + g.vector("zmm") + zero()
	case 8:
		return "vaddps {" + g.pick("rn", "rd", "ru", "rz") + "-sae}, " + g.vector("zmm") + ", " + g.vector("zmm") + ", " + g.vector("zmm") + zero()
	case 9:
		return fmt.Sprintf("vpgatherdd %s, %%zmm%d{%%k%d}", g.memory(fmt.Sprintf("%%zmm%d", g.Intn(15))), 16+g.Intn(16), 1+g.Intn(7))
	case 10:
		return g.pick("call", "jmp") + " *" + g.pick(g.general(64), g.memory(""))
	case 11:
		return g.pick("fadd", "fmul") + fmt.Sprintf(" %%st, %%st(%d)", 1+g.Intn(7))
	case 12:
		return "imul" + " $" + g.number() + ", " + g.memory("") + ", " + g.general(64)
	}
	return "vmovups " + g.vector("zmm") + ", " + g.memory("") + mask()
}

// What is read from generated text is compared with what is read from the disassembly in the other syntax.
func TestAgainstAssemblers(t *testing.T) {
	need(t, "as")
	need(t, "objdump")
	g := generator{rand.New(rand.NewSource(1))}
	var lines []string
	for len(lines) < 6000 {
		lines = append(lines, g.instruction())
	}
	for _, tool := range []string{"as", "clang"} {
		if _, err := exec.LookPath(tool); err != nil {
			continue
		}
		object, err := assemble(t, tool, strings.Join(lines, "\n")+"\n")
		if err != nil {
			t.Fatal(err)
		}
		intel := unpadded(all(t, object, "intel", false), len(lines))
		if len(intel) != len(lines) {
			t.Fatalf("%s: %d instructions of %d", tool, len(intel), len(lines))
		}
		bad := 0
		check := func(a string, da asm.Dialect, b string, db asm.Dialect) {
			x, err1 := one(a, da)
			y, err2 := one(b, db)
			if err1 != nil || err2 != nil || x != y {
				if bad++; bad < 20 {
					t.Errorf("%s:\n%s\n  %s %v\n%s\n  %s %v", tool, a, x, err1, b, y, err2)
				}
			}
		}
		for i := range lines {
			check(lines[i], asm.ATT, intel[i], asm.Intel)
		}
		// Back again: the text of the disassembler through the assembler.
		text := strings.Join(intel, "\n")
		if tool == "clang" { // which has another size for the memory of a gather
			text = regexp.MustCompile(`(vpgather.*)DWORD PTR `).ReplaceAllString(text, "$1")
		}
		again, err := assemble(t, tool, noprefix+text+"\n")
		if err != nil {
			t.Logf("Intel syntax: %v", err)
			continue
		}
		att := unpadded(all(t, again, "att", false), len(intel))
		if len(att) != len(intel) {
			t.Fatalf("%s: %d instructions of %d", tool, len(att), len(intel))
		}
		for i := range intel {
			check(intel[i], asm.Intel, att[i], asm.ATT)
		}
		t.Logf("%s: %d instructions there and %d back, %d different", tool, len(lines), len(att), bad)
	}
}

var (
	symbolic   = regexp.MustCompile(` <[^>]*>|\s*#.*`)
	shiftByOne = regexp.MustCompile(`^(\S+ )*(sh|sa|ro|rc)[lr] .*,1$`)
	nearJump   = regexp.MustCompile(`^(\S+ )*(j[a-z]+|call|loop[a-z]*|xbegin)([lqw]?)(,p[nt])? +[0-9a-f]+$`)
)

func oneOperand(s string) bool {
	i := strings.IndexByte(s, ' ')
	if i < 0 {
		return false
	}
	ops, _ := splitOperands(s[i:])
	return len(ops) == 1
}

// The two disassemblies of a library have to read the same. KOICHIRO_ASM_BINARIES names more files, separated by colons.
func TestLibraries(t *testing.T) {
	need(t, "objdump")
	files, limit := filepath.SplitList(os.Getenv("KOICHIRO_ASM_BINARIES")), 1<<62
	if len(files) == 0 {
		files, limit = []string{"/lib/x86_64-linux-gnu/libm.so.6"}, 60000
	}
	for _, file := range files {
		if _, err := os.Stat(file); err != nil {
			t.Skip(file + " is not here")
		}
		att, intel := make(chan string, 1024), make(chan string, 1024)
		go func() { disassemble(t, file, "att", false, func(s string) { att <- s }); close(att) }()
		go func() { disassemble(t, file, "intel", false, func(s string) { intel <- s }); close(intel) }()
		read, direct, odd, bad := 0, 0, 0, 0
		for a := range att {
			b, ok := <-intel
			if !ok {
				t.Fatal("different numbers of instructions")
			}
			if read >= limit {
				continue
			}
			a, b = symbolic.ReplaceAllString(a, ""), symbolic.ReplaceAllString(b, "")
			switch {
			case nearJump.MatchString(a):
				direct++
				continue
			case strings.Contains(a, "(bad)"), strings.Contains(a, "rex"), strings.Contains(a, "?"), strings.Contains(a, "87 only)"), strings.HasPrefix(a, ".byte"), a == "":
				odd++
				continue
			}
			read++
			if shiftByOne.MatchString(b) && oneOperand(a) {
				b = strings.TrimSuffix(b, ",1")
			}
			x, err1 := one(a, asm.ATT)
			y, err2 := one(b, asm.Intel)
			if err1 != nil || err2 != nil || x != y {
				if bad++; bad < 20 {
					t.Errorf("%s\n  %s %v\n%s\n  %s %v", a, x, err1, b, y, err2)
				}
			}
		}
		t.Logf("%s: %d instructions, %d different; left out: %d direct jumps, %d without a spelling", file, read, bad, direct, odd)
	}
}

// What is read from a template has to be what is read from the text that the compiler makes of it.
func TestCompilers(t *testing.T) {
	const (
		general = iota // of 32 bits, in rax
		pointer        // in rdi
		vector         // in xmm3
		memory         // of 32 bits, at 16(%rsi)
		number         // -7
		address        // of the function outside
		scale          // 4
		label
	)
	bound := []asm.Binding{
		general: {Class: asm.InRegister, Bits: 32, Reg: reg.RAX},
		pointer: {Class: asm.InRegister, Bits: 64, Reg: reg.RDI},
		vector:  {Class: asm.InRegister, Bits: 64, Reg: reg.ZMM0 + 3},
		memory:  {Class: asm.InMemory, Bits: 32},
		number:  {Class: asm.Immediate, Bits: 32, Known: true, Value: -7},
		address: {Class: asm.Immediate, Bits: 64},
		scale:   {Class: asm.Immediate, Bits: 32, Known: true, Value: 4},
		label:   {Class: asm.JumpLabel},
	}
	free := append([]asm.Binding(nil), bound...)
	free[general].Reg, free[pointer].Reg, free[vector].Reg = 0, 0, 0
	free[vector].Bits = 128
	names := strings.NewReplacer("%0", "rax", "%1", "rdi", "%2", "zmm3")
	resolve := func(s string, loose bool) string {
		s = strings.ReplaceAll(s, "[%3", "[rsi+16")
		s = regexp.MustCompile(`\[rsi\+16([^\]]*?)\+(\d+)\]`).ReplaceAllStringFunc(s, func(m string) string {
			var rest string
			var n int
			i := strings.LastIndexByte(m, '+')
			rest = m[len("[rsi+16"):i]
			fmt.Sscan(m[i+1:], &n)
			return fmt.Sprintf("[rsi%s+%d]", rest, n+16)
		})
		s = strings.ReplaceAll(s, "%5", "outside")
		if loose {
			s = regexp.MustCompile(`%([012]):(\d+)\+(\d+)`).ReplaceAllStringFunc(s, func(m string) string {
				var n, low, bits int
				fmt.Sscanf(m, "%%%d:%d+%d", &n, &low, &bits)
				return spelled[part{[]asm.Reg{reg.RAX, reg.RDI, reg.ZMM0 + 3}[n], low, bits}]
			})
			s = names.Replace(s)
		}
		return s
	}
	for _, c := range []struct {
		dialect   asm.Dialect
		templates []string
	}{
		{asm.ATT, []string{
			"movl %0, %3", "movb %b0, %3", "movb %h0, %3", "movw %w0, %3", "movq %q0, %3", "mov %k0, 4+%3", "movl %k1, %0",
			"mov %%%V0, %%rbx", "movq (%1), %q0", "movq %c4(%1,%q0,%c6), %%rbx", "movq %a1, %%rbx", "movups %2, (%1)",
			"vmovups %t2, (%1)", "vmovups %g2, (%1)", "vaddps %x2, %x2, %x2", "movl %4, %0", "movl $%c4, %0", "movl $%n4, %0",
			"movl $%c4+%c6*2, %0", "movq %5, %1", "movq %a5, %1", "movq %c5(%%rip), %1", "call %P5", "call %c5", "call *%1", "call *%q0",
			"call *%3", "call %A1", "movl %H3, %0", "movl %P3, %0", "movl %%fs:%3, %0", "jmp %l7", "addl%z0 %0, %0", "add%z3 %0, %3",
			"add%z1 %1, %1", "movaps %%xmm%c6, %2", "vmovups %g2, (%1)%{%%k%c6%}", "movl %4, %%fs:%c6(%1)", "fadd %%st(%c6), %%st",
		}},
		{asm.Intel, []string{
			"mov %3, %0", "mov %3, %b0", "mov %b3, %b0", "mov %b3, %h0", "mov %0, dword ptr %P3", "mov rbx, %V0", "mov %q0, [%1]",
			"mov rbx, [%1+%q0*%c6+%c4]", "movups [%1], %2", "vmovups [%1], %t2", "mov %0, %4", "mov %0, %c4", "mov %0, %n4",
			"mov %1, %5", "mov %1, qword ptr %c5[rip]", "mov %1, [rip+%c5]", "call %P5", "call %c5", "call %1", "jmp %l7",
			"mov %0, %c4+%c6*2", "vmovups [%1]%{k%c6%}, %g2",
		}},
	} {
		for _, compiler := range []string{"gcc", "clang"} {
			if _, err := exec.LookPath(compiler); err != nil {
				t.Log(compiler + " is not installed")
				continue
			}
			syntax := map[asm.Dialect]string{asm.ATT: "att", asm.Intel: "intel"}[c.dialect]
			compared, unknown := 0, 0
			for _, tmpl := range c.templates {
				var src bytes.Buffer
				fmt.Fprintf(&src, `extern void outside(void);
void f(int g, void *p, double d, int *m) {
	register int r0 __asm__("eax") = g; register void *r1 __asm__("rdi") = p;
	register double r2 __asm__("xmm3") = d;
	__asm__ goto ("#BASE %%3 #BEGIN\n\t%s\n\t#END" :: "r"(r0), "r"(r1), "x"(r2), "m"(m[4]), "i"(-7), "i"(outside), "i"(4) : "memory" : out);
out:;
}
`, tmpl)
				cmd := exec.Command(compiler, "-O1", "-fno-pic", "-mavx512f", "-S", "-masm="+syntax, "-x", "c", "-", "-o", "-")
				cmd.Stdin = &src
				out, err := cmd.Output()
				_, printed, found := strings.Cut(string(out), "#BASE")
				place, printed, _ := strings.Cut(printed, "#BEGIN")
				base := strings.TrimPrefix(regexp.MustCompile(`r[a-z0-9]+`).FindString(place), "%") // of operand 3
				printed, _, _ = strings.Cut(printed, "#END")
				if err != nil || !found {
					unknown++
					continue
				}
				want, err := one(printed, c.dialect)
				if err != nil {
					t.Errorf("%s, %s: %s", compiler, syntax, err)
					continue
				}
				want = strings.ReplaceAll(want, "["+base+"+", "[rsi+")
				want = regexp.MustCompile(`->\.L\w+`).ReplaceAllString(want, "->%l7")
				for loose, b := range map[bool][]asm.Binding{false: bound, true: free} {
					got, err := one(template(tmpl), c.dialect, b...)
					if got := resolve(got, loose); err != nil || got != resolve(want, false) {
						t.Errorf("%s, %s, %q:\n got %s %v\nwant %s", compiler, syntax, tmpl, got, err, want)
					}
				}
				compared++
			}
			t.Logf("%s, %s: %d templates compared, %d not accepted by the compiler", compiler, syntax, compared, unknown)
		}
	}
}

func (g generator) expression(depth int, binary, unary []string) string {
	if depth == 0 || g.Intn(5) == 0 {
		n := g.Intn(40)
		return g.pick(fmt.Sprint(n), fmt.Sprintf("0x%x", n), fmt.Sprintf("0%o", n), "'a'")
	}
	switch g.Intn(6) {
	case 0:
		return "(" + g.expression(depth-1, binary, unary) + ")"
	case 1:
		if unary == nil {
			break
		}
		return g.pick(unary...) + g.expression(depth-1, binary, unary)
	}
	return g.expression(depth-1, binary, unary) + g.pick(binary...) + g.expression(depth-1, binary, unary)
}

// Expressions that are read have the value that the assemblers give them.
func TestExpressions(t *testing.T) {
	need(t, "as")
	need(t, "objdump")
	g := generator{rand.New(rand.NewSource(2))}
	for _, c := range []struct {
		dialect       asm.Dialect
		syntax        string
		binary, unary []string
	}{
		{asm.ATT, "", []string{"+", "-", "*", "/", " % ", "<<", ">>", "|", "&", "^", "&&", "||"}, []string{"-", "~", "!", "+"}},
		{asm.Intel, noprefix, []string{"+", "-", "*", "/", " mod ", " shl ", " shr ", " or ", " and ", " xor ", "<<", ">>", "|", "&", "^"},
			nil},
	} {
		var text strings.Builder
		var lines []string
		var want []int64
		refused := 0
		text.WriteString(c.syntax)
		for len(lines) < 4000 {
			e := g.expression(1+g.Intn(4), c.binary, c.unary)
			line := "movabsq $" + e + ", %rax"
			if c.dialect == asm.Intel { // LLVM fails on two operators in a row
				line = "movabs rax, " + g.pick("", "", "-", "not ") + e
			}
			f, _, err := readForms(line, c.dialect)
			if err != nil {
				refused++
				continue
			}
			for _, o := range f[0].Operands {
				if o.Kind == asm.OperandImm {
					want = append(want, o.Imm)
				}
			}
			lines = append(lines, line)
			text.WriteString(line + "\n")
		}
		for _, tool := range []string{"as", "clang"} {
			if _, err := exec.LookPath(tool); err != nil {
				continue
			}
			object, err := assemble(t, tool, text.String())
			if err != nil {
				t.Errorf("%v", err)
				continue
			}
			got := unpadded(all(t, object, "att", false), len(lines))
			if len(got) != len(lines) || len(want) != len(lines) {
				t.Fatalf("%s: %d instructions of %d", tool, len(got), len(lines))
			}
			bad := 0
			for i := range got {
				var v uint64
				if _, err := fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(got[i], "movabs")), "$0x%x", &v); err != nil || v != uint64(want[i]) {
					if bad++; bad < 10 {
						t.Errorf("%s: %s: read %#x, is %s", tool, lines[i], uint64(want[i]), got[i])
					}
				}
			}
			t.Logf("%s, dialect %d: %d expressions, %d different, %d not read", tool, c.dialect, len(lines), bad, refused)
		}
	}
}
