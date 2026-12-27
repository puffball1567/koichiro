package cfront

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/koir"
)

func TestReadAsmStatement(t *testing.T) {
	macros := map[string]string{"LOAD": ` "mov "`, "BOTH": ` "a", "b"`, "SELF": " SELF"}
	macro := func(name string) (string, error) {
		if name == "TWICE" {
			return "", errors.New("two definitions")
		}
		if s, ok := macros[name]; ok {
			return s, nil
		}
		return "", errNoMacro
	}
	for _, c := range []struct {
		text string
		want asmStatement
	}{
		{`asm("nop"); more`, asmStatement{template: "nop"}},
		{`__asm__ __volatile__ ("" ::: "memory", "cc")`, asmStatement{extended: true, clobbers: []string{"memory", "cc"}}},
		{`asm(LOAD "%1, %0\n\t" /* " */ "\x41\101\\" // )
			: [to] "=r" (a[f(1, ")")]) : "r"(c ? ')' : b), [n]"i"(3))`, asmStatement{template: "mov %1, %0\n\tAA\\", extended: true,
			outputs: []asmWritten{{"to", "=r"}}, inputs: []asmWritten{{"", "r"}, {"n", "i"}}}},
		{`asm(R"x(a)"\n)x" : : : BOTH)`, asmStatement{template: `a)"\n`, extended: true, clobbers: []string{"a", "b"}}},
		{`asm goto("jmp %l0" :::: out, on)`, asmStatement{template: "jmp %l0", extended: true, isGoto: true, labels: []string{"out", "on"}}},
		{"asm(\"a\" \\\n \"b\")", asmStatement{template: "ab"}},
	} {
		if got, err := readAsmStatement(c.text, macro); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s\nread as %+v, %v", c.text, got, err)
		}
	}
	for _, text := range []string{
		`ASM("nop")`, `asm(nop)`, `asm(NAME)`, `asm(TWICE)`, `asm(SELF)`, `asm(#x)`, `asm("a" #x)`, `asm(L"a")`, `asm("a`, `asm("a" : "=r"(x`,
		"asm(\"a\"\n#if X\n\"b\"\n#endif\n)", `asm("\q")`, `asm("a" : "=r" x)`, `asm("a" : "=r"(x),)`, `asm("a" :::: out)`,
		`asm goto("a" ::::)`, `asm("a" ::: "b" "c" d)`, `asm("\x100")`, `asm("a" : [1]"=r"(x))`,
	} {
		if got, err := readAsmStatement(text, macro); err == nil {
			t.Errorf("%s\nread as %+v", text, got)
		}
	}
}

// fakeAssembly knows no assembly: what a statement does is what a test says.
type fakeAssembly struct{ says asm.Summary }

const (
	fakeAX asm.Reg = iota + 1
	fakeDI
)

func (fakeAssembly) reads(asm.Arch) bool { return true }

func (fakeAssembly) convention(t asm.Target) (asm.Convention, bool) {
	return asm.Convention{Target: t, Ints: []asm.Reg{fakeDI}}, true
}

func (fakeAssembly) constraint(_ asm.Target, s string, output bool) (asmConstraint, error) {
	c := asmConstraint{alternatives: 1}
	for _, letter := range s {
		x := asmChoice{class: asm.InRegister, file: asm.General}
		switch letter {
		case '=':
			continue
		case '+':
			c.inOut = true
			continue
		case 'm':
			x = asmChoice{class: asm.InMemory}
		case 'a':
			x.reg = fakeAX
		case 'r':
		case '0':
			x = asmChoice{match: 1}
		default:
			return c, errors.New("no such letter")
		}
		c.choices = append(c.choices, x)
	}
	return c, nil
}

func (fakeAssembly) clobbers(_ asm.Target, names []string) (c asmClobbers, _ error) {
	for _, name := range names {
		if name == "rax" {
			c.regs = append(c.regs, asm.RegUse{Reg: fakeAX, Bits: 64})
		}
		c.memory = c.memory || name == "memory"
	}
	return c, nil
}

func (fakeAssembly) source(text string, _ asm.Target, _ asm.Dialect, _, _ []asmPlace, _ []string, _ int) (asm.Source, error) {
	return asm.Source{Text: text}, nil
}

func (fakeAssembly) basic(text string, _ asm.Target, _ asm.Dialect, _ int) (asm.Source, error) {
	return asm.Source{Text: text}, nil
}

func (fakeAssembly) program(s asm.Source) (*asm.Program, error) {
	if s.Text == "unknown" {
		return nil, &asm.Error{Line: 1, Text: "unknown", Reason: "no such instruction"}
	}
	return &asm.Program{}, nil
}

func (f fakeAssembly) summary(*asm.Program, asm.Entry) asm.Summary { return f.says }
func (fakeAssembly) mayShare(_, _ []asmPlace) []asmShared          { return nil }
func (fakeAssembly) systemCallLoses(asm.Target) ([]asm.RegUse, bool) {
	return nil, true
}
func (fakeAssembly) lost(asm.Target) []asm.RegUse { return []asm.RegUse{{Reg: fakeAX, Bits: 64}} }
func (fakeAssembly) lookup(asm.Target, string) (asm.RegUse, bool) {
	return asm.RegUse{}, false
}
func (fakeAssembly) name(_ asm.Target, r asm.Reg) string {
	return map[asm.Reg]string{fakeAX: "ax", fakeDI: "di"}[r]
}

func TestInlineAssembly(t *testing.T) {
	if err := clang.Load(); err != nil {
		t.Skip(err)
	}
	defer func(was asmReading) { readAssembly = was }(readAssembly)
	given := func(n int) asm.Value { return asm.Value{Kind: asm.Given, Input: n, OffsetKnown: true} }
	exit := func(v asm.Value) asm.Summary { return asm.Summary{Exit: map[asm.Reg]asm.Value{asm.BoundReg(0): v}} }
	event := func(e ...asm.Event) asm.Summary { return asm.Summary{Events: e} }
	const refused, clobber = `"what":"inline assembly: `, `"what":"asm clobber: `
	for _, c := range []struct {
		name, statement string
		says            asm.Summary
		want            []string // parts of the description
		not             []string
	}{
		{"use", `__asm__("" : : "r"(p));`, event(asm.Event{Kind: asm.Uses, On: given(0), Bytes: 4, Read: true}),
			[]string{`"op":"deref"`}, []string{refused, clobber}},
		{"write", `__asm__("" : : "r"(p));`, event(asm.Event{Kind: asm.Uses, On: given(0), Bytes: 4, Write: true}),
			[]string{`"op":"deref"`, clobber + `memory`}, []string{refused}},
		{"copy", `__asm__("" : "=r"(q) : "r"(p));`, exit(given(0)), []string{`"op":"copy"`}, []string{refused, clobber}},
		{"nothing follows", `__asm__("" : "=r"(q) : "r"(p));`, exit(asm.Value{}), []string{refused + "what 'q' gets is not known"}, nil},
		{"never written", `__asm__("" : "=r"(q) : "r"(p));`, asm.Summary{}, []string{refused + "the output 'q' is never written"}, nil},
		{"release", `__asm__("" : : "r"(p) : "rax", "memory");`, event(asm.Event{Kind: asm.Calls, Callee: "free", Args: []asm.Value{given(0)}}),
			[]string{`"op":"free"`}, []string{refused, clobber}},
		{"release of something", `__asm__("" : : "r"(p) : "rax", "memory");`, event(asm.Event{Kind: asm.Calls, Callee: "free", Args: []asm.Value{{}}}),
			[]string{refused + "what it gives 'free' is not known"}, nil},
		{"not declared", `__asm__("" : : "r"(p) : "rax", "memory");`, event(asm.Event{Kind: asm.Calls, Callee: "gone", Args: []asm.Value{given(0)}}),
			[]string{refused + "it calls 'gone', which is not declared here"}, nil},
		{"on the stack", `__asm__("" : : "r"(p) : "rax", "memory");`, event(asm.Event{Kind: asm.Calls, Callee: "two", Args: []asm.Value{given(0)}}),
			[]string{refused + "it calls 'two', whose arguments are not all in registers"}, nil},
		{"variadic", `__asm__("" : : "r"(p) : "rax", "memory");`, event(asm.Event{Kind: asm.Calls, Callee: "any", Args: []asm.Value{given(0)}}),
			[]string{refused + "it calls 'any', whose arguments are not all in registers"}, nil},
		{"call that loses", `__asm__("" : : "r"(p) : "memory");`, asm.Summary{Changed: []asm.RegUse{{}}}, []string{clobber + "ax"}, []string{refused}},
		{"changed", `__asm__("" : : "a"(n));`, asm.Summary{Changed: []asm.RegUse{{Reg: fakeAX, Bits: 32}}}, []string{clobber + "ax"}, []string{refused}},
		{"changed output", `__asm__("" : "+a"(n));`, asm.Summary{Changed: []asm.RegUse{{Reg: fakeAX, Bits: 32}},
			Exit: map[asm.Reg]asm.Value{fakeAX: {Kind: asm.Number}}}, []string{`"op":"unbounded"`}, []string{refused, clobber}},
		{"escape", `__asm__("" : : "r"(s), "r"(p) : "memory");`, event(asm.Event{Kind: asm.Stores, On: given(0), Stored: given(1), Bytes: 8}),
			[]string{`"op":"store"`}, []string{refused, clobber}},
		{"label", `__asm__ goto("" : : : : out);`, event(asm.Event{Kind: asm.Leaves, Label: 0, Maybe: true}),
			[]string{`"op":"goto"`}, []string{refused, clobber}},
		{"label with output", `__asm__ goto("" : "=r"(n) : : : out);`, event(asm.Event{Kind: asm.Leaves, Label: 1}),
			[]string{refused + "it has outputs in registers and can go to a label"}, nil},
		{"system", `__asm__("" : : "r"(p) : "memory");`, event(asm.Event{Kind: asm.EntersKernel, Args: []asm.Value{given(0)}}),
			[]string{refused + "it calls the system with something that may be a pointer"}, nil},
		{"unknown address", `__asm__("" : : "r"(p) : "memory");`, event(asm.Event{Kind: asm.Uses, Bytes: 1, Read: true}),
			[]string{refused + "it uses memory at an address that is not followed"}, nil},
		{"refused", `__asm__("" : : "r"(p));`, asm.Summary{Refusals: []asm.Refusal{{Text: "x", Reason: "why"}}}, []string{refused + "'x': why"}, nil},
		{"state", `__asm__("" : : "r"(p));`, asm.Summary{ChangesSystem: true}, []string{refused + "it changes a state of the machine"}, nil},
		{"unread", `__asm__("unknown" : : "r"(p));`, asm.Summary{}, []string{refused + "'unknown': no such instruction"}, nil},
		{"constraint", `__asm__("" : : "g"(p));`, asm.Summary{}, []string{refused + "no such letter"}, nil},
		{"changes", `__asm__("" : : "r"(p++));`, asm.Summary{}, []string{refused + "an operand changes a variable"}, nil},
		{"outside", `__asm__("" : : "m"(n));`, event(asm.Event{Kind: asm.Uses, On: given(0), Bytes: 8, Read: true}),
			[]string{refused + "it uses memory outside of 'n'"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			readAssembly = fakeAssembly{c.says}
			file := filepath.Join(t.TempDir(), "a.c")
			text := "//\n// @koichiro file\n// @spatial file\n// @mem m { free: free }\nvoid free(void *);\nvoid *malloc(unsigned long);\n" +
				"void two(int *, int *);\nvoid any(int *, ...);\n" +
				"void f(int n, int **s) {\n int *q;\n int *p = malloc(4); // @owns(m)\n " + c.statement + "\n out: free(p);\n}\n"
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			d, err := Describe(file, []string{"--target=x86_64-linux-gnu"}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			var got bytes.Buffer
			if err := koir.Write(&got, d.Description); err != nil {
				t.Fatal(err)
			}
			// what follows the release at the end belongs to the program around the statement
			all := got.String()
			body, _, _ := strings.Cut(all, `"op":"label"`)
			for _, w := range c.want {
				if !strings.Contains(body, w) {
					t.Errorf("%s is not in the description\n%s", w, all)
				}
			}
			for _, n := range c.not {
				if strings.Contains(body, n) {
					t.Errorf("%s is in the description\n%s", n, all)
				}
			}
		})
	}
}

// What another check follows is not left to what the text of a statement is taken to do.
func TestInlineAssemblyBesideOtherChecks(t *testing.T) {
	if err := clang.Load(); err != nil {
		t.Skip(err)
	}
	defer func(was asmReading) { readAssembly = was }(readAssembly)
	readAssembly = fakeAssembly{}
	for _, c := range []struct{ name, bad, good, reason string }{
		{"locks", "// @threadsafe\nvoid f(int n) { ASM; }", "void f(int n) { ASM; }", "checked for data races"},
		{"longjmp", "typedef long jmp_buf[25];\nint setjmp(jmp_buf);\nvoid f(int n) { jmp_buf b; if (setjmp(b)) return; ASM; }",
			"typedef long jmp_buf[25];\nvoid f(int n) { jmp_buf b; ASM; }", "a longjmp returns into"},
		{"invariant", "// @invariant(p->count <= cap)\nvoid f(struct { int count; } *p, int cap, int n) { ASM; }",
			"void f(int n) { ASM; }", "declared invariants"},
		{"target", "void f(int n) { ASM; } // riscv64", "void f(int n) { ASM; }", "is not one whose assembly is read"},
	} {
		for _, bad := range []bool{true, false} {
			text := "// @koichiro file\n// @spatial file\n" + map[bool]string{true: c.bad, false: c.good}[bad] + "\n"
			text = strings.ReplaceAll(text, "ASM", `__asm__ volatile("" : : "r"(n))`)
			target := "--target=x86_64-linux-gnu"
			if strings.Contains(text, "riscv64") {
				target = "--target=riscv64-linux-gnu"
			}
			file := filepath.Join(t.TempDir(), "a.c")
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			d, err := Describe(file, []string{target}, Options{})
			if err != nil {
				t.Fatal(c.name, err)
			}
			var got bytes.Buffer
			if err := koir.Write(&got, d.Description); err != nil {
				t.Fatal(err)
			}
			if refused := strings.Contains(got.String(), c.reason); refused != bad || !bad && strings.Contains(got.String(), "inline assembly") {
				t.Errorf("%s: %q is refused: %v, want %v\n%s\n%s", c.name, c.reason, refused, bad, text, got.String())
			}
		}
	}
}
