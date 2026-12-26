package abi

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

var record = flag.Bool("record", false, "run clang and rewrite its output in testdata")

var triples = []string{
	"x86_64-linux-gnu", "x86_64-apple-macosx11", "x86_64-pc-windows-msvc",
	"aarch64-linux-gnu", "arm64-apple-macosx11", "aarch64-pc-windows-msvc",
}

func names(arch asm.Arch) map[string]asm.Reg {
	m := map[string]asm.Reg{}
	if arch == asm.X8664 {
		for i, n := range []string{"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi"} {
			m[n] = x86.RAX + asm.Reg(i)
			m["e"+n[1:]] = x86.RAX + asm.Reg(i)
		}
		for i := range 8 {
			m[fmt.Sprintf("r%d", 8+i)] = x86.R8 + asm.Reg(i)
			m[fmt.Sprintf("r%dd", 8+i)] = x86.R8 + asm.Reg(i)
		}
		for i := range 16 {
			m[fmt.Sprintf("xmm%d", i)] = x86.ZMM0 + asm.Reg(i)
		}
		return m
	}
	for i := range 31 {
		m[fmt.Sprintf("x%d", i)] = arm.X0 + asm.Reg(i)
		m[fmt.Sprintf("w%d", i)] = arm.X0 + asm.Reg(i)
	}
	for i := range 32 {
		m[fmt.Sprintf("v%d", i)] = arm.Z0 + asm.Reg(i)
		m[fmt.Sprintf("d%d", i)] = arm.Z0 + asm.Reg(i)
	}
	return m
}

var function = regexp.MustCompile(`^_?([a-z]+\d*):`)

// bodies returns the instructions of each function, without comments, and the lines "result X".
func bodies(text string) map[string][]string {
	funcs, name := map[string][]string{}, ""
	for line := range strings.Lines(text) {
		if m := function.FindStringSubmatch(line); m != nil {
			name = m[1]
			continue
		}
		if _, result, ok := strings.Cut(line, "result "); ok {
			result, _, _ = strings.Cut(result, "*/")
			funcs[name] = append(funcs[name], "result "+strings.Trim(result, " %\t\n"))
			continue
		}
		for _, comment := range []string{"##", "#APP", "#NO_APP", "//", ";", "# "} {
			line, _, _ = strings.Cut(line, comment)
		}
		if line = strings.Join(strings.Fields(line), " "); line != "" && line[0] != '.' && line[0] != 'L' {
			funcs[name] = append(funcs[name], line)
		}
	}
	return funcs
}

func TestCompilers(t *testing.T) {
	for _, triple := range triples {
		t.Run(triple, func(t *testing.T) {
			path := filepath.Join("testdata", triple+".s")
			if *record {
				cmd := exec.Command("clang", "--target="+triple, "-O1", "-fomit-frame-pointer", "-fno-ident",
					"-fno-asynchronous-unwind-tables", "-fno-stack-protector", "-S", "-o", "-", "testdata/calls.c")
				var warnings bytes.Buffer
				cmd.Stderr = &warnings
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err, warnings.String())
				}
				if err := os.WriteFile(path, out, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			target, _ := asm.TargetOf(triple)
			c, ok := Of(target)
			if !ok || c.Target != target {
				t.Fatal("no convention")
			}
			check(t, c, string(text))
		})
	}
}

func check(t *testing.T, c asm.Convention, text string) {
	x := c.Target.Arch == asm.X8664
	regs, funcs := names(c.Target.Arch), bodies(text)
	name := func(r asm.Reg) string {
		var found []string
		for n, reg := range regs {
			if reg == r && !strings.HasPrefix(n, "e") && !strings.HasSuffix(n, "d") && n[0] != 'w' && n[0] != 'd' {
				found = append(found, n)
			}
		}
		if len(found) != 1 {
			t.Fatalf("register %d: %v", r, found)
		}
		return found[0]
	}
	expect := func(f string, want ...string) {
		t.Helper()
		if !slices.Equal(funcs[f], want) {
			t.Errorf("%s: %q, want %q", f, funcs[f], want)
		}
	}
	// place is where argument n is that has no register, when a function is entered.
	place := func(onStack int) string {
		offset := 8*onStack + c.ShadowSpace
		if x {
			return fmt.Sprintf("%d(%%rsp)", offset+8) // above the return address
		}
		if offset == 0 {
			return "[sp]"
		}
		return fmt.Sprintf("[sp, #%d]", offset)
	}
	integer := func(f string, index, onStack int) {
		t.Helper()
		result := name(c.Results[0])
		switch {
		case index < len(c.Ints) && x:
			expect(f, "movq %"+name(c.Ints[index])+", %"+result, "retq")
		case index < len(c.Ints) && c.Ints[index] == c.Results[0]:
			expect(f, "ret")
		case index < len(c.Ints):
			expect(f, "mov "+result+", "+name(c.Ints[index]), "ret")
		case x:
			expect(f, "movq "+place(onStack)+", %"+result, "retq")
		default:
			expect(f, "ldr "+result+", "+place(onStack), "ret")
		}
	}
	vector := func(f string, index, onStack int) {
		t.Helper()
		switch {
		case index < len(c.Vectors) && x:
			expect(f, "result "+name(c.Vectors[index]), "retq")
		case index < len(c.Vectors):
			expect(f, "result "+name(c.Vectors[index]), "ret")
		case x:
			expect(f, "movsd "+place(onStack)+", %xmm0", "result xmm0", "retq")
		default:
			expect(f, "ldr d0, "+place(onStack), "result v0", "ret")
		}
	}
	for i := range 10 {
		integer("int"+strconv.Itoa(i), i, i-len(c.Ints))
		vector("vec"+strconv.Itoa(i), i, i-len(c.Vectors))
	}
	for i := range 8 {
		index, f := i/2, "mix"+strconv.Itoa(i)
		if c.Shared {
			index = i
		}
		if i%2 == 0 {
			integer(f, index, index-len(c.Ints))
		} else {
			vector(f, index, index-len(c.Vectors))
		}
	}

	// Two results, or a hidden pointer that comes back as the only one.
	pair := strings.Join(funcs["pair"], "\n")
	switch {
	case len(c.Results) == 2 && x:
		expect("pair", "movl $11, %eax", "movl $22, %edx", "retq")
	case len(c.Results) == 2:
		expect("pair", "mov w0, #11", "mov w1, #22", "ret")
	case !strings.Contains(pair, "movq %rcx, %rax") || !strings.Contains(pair, ", (%rcx)"):
		t.Errorf("pair: %q", pair)
	}

	// The unnamed arguments of a variadic function.
	unnamed, double := strings.Join(funcs["unnamed"], "\n"), strings.Join(funcs["unnameddouble"], "\n")
	var wants, wantDouble []string
	switch {
	case c.VariadicOnStack:
		wants, wantDouble = []string{"stp x9, x8, [sp]"}, []string{"str d0, [sp]"}
	case c.Target.OS == asm.Windows && x:
		wants, wantDouble = []string{"$8, %edx", "$9, %r8d"}, []string{"%xmm0, %xmm1", "%xmm0, %rdx"}
	case x:
		wants, wantDouble = []string{"$8, %esi", "$9, %edx"}, []string{"movb $1, %al"}
	case c.Target.OS == asm.Windows:
		wants, wantDouble = []string{"mov w1, #8", "mov w2, #9"}, []string{"fmov x1, d0"}
	default:
		wants = []string{"mov w1, #8", "mov w2, #9"}
		if strings.Contains(double, "d0") {
			t.Errorf("unnameddouble: %q", double) // it stays in v0
		}
	}
	for _, w := range wants {
		if !strings.Contains(unnamed, w) {
			t.Errorf("unnamed: %q has no %q", unnamed, w)
		}
	}
	for _, w := range wantDouble {
		if !strings.Contains(double, w) {
			t.Errorf("unnameddouble: %q has no %q", double, w)
		}
	}

	// The red zone: how far below the stack pointer a function goes. The compiler makes no use of the one
	// of arm64, so there only a use where the table has none can fail.
	deepest := 0
	for _, f := range []string{"small", "large"} {
		for _, m := range regexp.MustCompile(`-(\d+)\(%rsp|\[sp, #-(\d+)\](?:[^!]|$)`).FindAllStringSubmatch(strings.Join(funcs[f], "\n"), -1) {
			n, _ := strconv.Atoi(m[1] + m[2])
			deepest = max(deepest, n)
		}
	}
	if deepest > c.RedZone || x && deepest != c.RedZone {
		t.Errorf("red zone: %d, want %d", deepest, c.RedZone)
	}

	// What a function saves that changes everything is what it has to preserve.
	var saved []asm.RegUse
	add := func(n string) {
		r, ok := regs[n]
		if !ok {
			t.Fatalf("no register %q", n)
		}
		use := asm.RegUse{Reg: r, Bits: 64}
		if strings.HasPrefix(n, "xmm") {
			use.Bits = 128
		}
		if n != "x30" { // the return address
			saved = append(saved, use)
		}
	}
	for _, line := range funcs["changes"] {
		op, rest, _ := strings.Cut(line, " ")
		operands := strings.Split(rest, ", ")
		switch op {
		case "pushq", "movaps":
			if operands[0] != "%rax" && operands[0][0] == '%' {
				add(operands[0][1:])
			}
		case "stp":
			add(operands[0])
			add(operands[1])
		case "str":
			add(operands[0])
		}
	}
	var want []asm.RegUse
	for _, use := range c.Preserved {
		if !x || use.Reg != x86.R31 && use.Reg != x86.R31-1 { // the compiler knows no APX
			want = append(want, use)
		}
	}
	for _, list := range [][]asm.RegUse{saved, want} {
		sort.Slice(list, func(i, j int) bool { return list[i].Reg < list[j].Reg })
	}
	if !slices.Equal(saved, want) {
		t.Errorf("preserved: %v, want %v", saved, want)
	}

	if !x {
		reserved := !strings.Contains(strings.Join(funcs["platform"], "\n"), "x18")
		if reserved != slices.Contains(c.Reserved, arm.X0+18) {
			t.Errorf("x18 reserved: %v", reserved)
		}
	}
}

func TestOf(t *testing.T) {
	for _, triple := range triples {
		target, _ := asm.TargetOf(triple)
		c, _ := Of(target)
		known := target.OS != asm.Windows
		if (c.Syscall.Number != asm.NoReg) != known || (len(c.Syscall.Args) > 0) != known {
			t.Errorf("%s: system call %v", triple, c.Syscall)
		}
		if want := map[asm.Arch]asm.Reg{asm.ARM64: arm.X30}[target.Arch]; c.ReturnReg != want {
			t.Errorf("%s: returns through %d", triple, c.ReturnReg)
		}
		if c.Syscall.ChangesFlags != (target.OS != asm.Linux) {
			t.Errorf("%s: flags of a system call", triple)
		}
		lost, ok := SystemCallLoses(target)
		if ok != known || (len(lost) == 0) != (!known || target == asm.Target{Arch: asm.X8664, OS: asm.Linux}) {
			t.Errorf("%s: a system call loses %v, %v", triple, lost, ok)
		}
		if target == (asm.Target{Arch: asm.ARM64, OS: asm.Linux}) {
			for _, use := range []asm.RegUse{{Reg: arm.Z0 + 31, Low: 128, Bits: 1920}, {Reg: arm.P0 + 15, Bits: 256}, {Reg: arm.FFR, Bits: 256}} {
				if !slices.Contains(lost, use) {
					t.Errorf("%s: %v is not lost", triple, use)
				}
			}
		}
		for _, r := range c.Reserved {
			for _, use := range c.Preserved {
				if use.Reg == r {
					t.Errorf("%s: %d is reserved and preserved", triple, r)
				}
			}
		}
		// Each call gives lists of its own.
		again, _ := Of(target)
		c.Ints[0], c.Preserved[0].Bits = 0, 0
		if third, _ := Of(target); !reflect.DeepEqual(again, third) {
			t.Errorf("%s: shared lists", triple)
		}
	}
	for _, target := range []asm.Target{{}, {Arch: asm.X8664}, {OS: asm.Linux}, {Arch: 9, OS: asm.Linux}} {
		if _, ok := Of(target); ok {
			t.Errorf("%v has a convention", target)
		}
	}
}
