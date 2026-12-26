package template

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func inRegister(bits int, f asm.File) Operand {
	return Operand{Binding: asm.Binding{Class: asm.InRegister, Bits: bits, File: f}}
}

func named(name string, o Operand) Operand {
	o.Name = name
	return o
}

var (
	inMemory = Operand{Binding: asm.Binding{Class: asm.InMemory, Bits: 32}}
	label    = Operand{Name: "out", Binding: asm.Binding{Class: asm.JumpLabel}}
	seven    = Operand{Binding: asm.Binding{Class: asm.Immediate, Bits: 32, Known: true, Value: 7}}
	nothing  = Operand{Binding: asm.Binding{Class: asm.Immediate, Bits: 32, Known: true}}
)

// TestExpand gives the exact text, with <n:m> for the Placeholders.
func TestExpand(t *testing.T) {
	general, vector := inRegister(64, asm.General), inRegister(32, asm.Vector)
	inOut := named("v", inRegister(32, asm.General))
	inOut.InOut = true
	matching := inRegister(8, asm.General)
	matching.Match = 1
	flag := Operand{Flag: true}
	for _, c := range []struct {
		dialect                 asm.Dialect
		outputs, inputs, labels []Operand
		template, want          string // want is empty for an error
	}{
		{asm.ATT, nil, []Operand{general}, nil, "mov (%0), %%eax", "mov (<0:>), %eax"},
		{asm.Intel, nil, []Operand{general, inMemory}, nil, "{mov %0, %1|mov %k1, %k0}", "mov <1:k>, <0:k>"},
		{asm.ATT, nil, []Operand{general, inMemory}, nil, "call %A0; mov %w1, %a0; notq %H1", "call *<0:>; mov <1:>, (<0:q>); notq <1:H>"},
		{asm.GNU, nil, []Operand{general, inMemory}, nil, "ldr %w0, %1; prfm pldl1keep, %a0; ldr x1, %a1", "ldr <0:w>, <1:>; prfm pldl1keep, [<0:x>]; ldr x1, <1:>"},
		{asm.GNU, nil, []Operand{vector, seven, nothing}, nil, "%0.4s %s0 %Z0 %1 %w1 %w2 %x2 %cc1", "<0:>.4s <0:s> <0:z> <1:> <1:> wzr xzr <1:c>"},
		{asm.ATT, nil, []Operand{vector, inRegister(256, asm.Vector), inRegister(512, asm.Vector)}, nil, "%0 %1 %2 %t0", "<0:x> <1:t> <2:g> <0:t>"},
		{asm.ATT, nil, []Operand{seven}, nil, "%0 %b0 %c0 %cc0 %p0 %n0 %P0", "<0:> <0:> <0:c> <0:c> <0:c> <0:n> <0:P>"},
		// 0 v+, 1 flag, 2 the match of 0, 3 memory, 4 the input of 0, 5 the label.
		{asm.ATT, []Operand{inOut, flag}, []Operand{matching, inMemory}, []Operand{label}, "%0 %2 %3 %4 %l5 %l[out] %[v]", "<0:> <0:b> <3:> <0:> <5:l> <5:l> <0:>"},
		{asm.ATT, []Operand{inOut, flag}, []Operand{matching, inMemory}, []Operand{label}, "%1", ""},
		{asm.ATT, []Operand{inOut, flag}, []Operand{matching, inMemory}, []Operand{label}, "%l4", ""},
		{asm.ATT, []Operand{inOut, flag}, []Operand{matching, inMemory}, []Operand{label}, "%6", ""},
		{asm.ATT, nil, []Operand{general}, nil, "f%z0", ""},
		{asm.ATT, nil, []Operand{general}, nil, "add%z0 {l%k0|}", "addq l<0:k>"},
		{asm.Intel, nil, []Operand{general}, nil, "mov eax, $5", ""},
		{asm.ATT, nil, []Operand{general}, nil, "\u27e80:\u27e9", ""},
		{asm.ATT, nil, []Operand{general}, nil, "a\x00", ""},
		{asm.ATT, nil, []Operand{general}, nil, "a\xff", ""},
		{asm.ATT, nil, []Operand{vector}, nil, "%k0", ""},
		{asm.GNU, nil, []Operand{vector}, nil, "%w0", ""},
		{asm.GNU, nil, []Operand{inRegister(32, asm.General)}, nil, "%a0", ""},
		{asm.MASM, nil, []Operand{general}, nil, "nop", ""},
	} {
		arch := asm.X8664
		if c.dialect == asm.GNU {
			arch = asm.ARM64
		}
		want := strings.NewReplacer("<", "\u27e8", ">", "\u27e9").Replace(c.want)
		for _, os := range []asm.OS{asm.Linux, asm.Darwin, asm.Windows} {
			target := asm.Target{Arch: arch, OS: os}
			source, err := ExpandOperands(c.template, target, c.dialect, c.outputs, c.inputs, c.labels, 12)
			if c.want == "" {
				if e, ok := err.(*asm.Error); !ok || e.Line != 12 {
					t.Errorf("%q: %q, %v, want an error", c.template, source.Text, err)
				}
				continue
			}
			if err != nil || source.Text != want || source.Line != 12 || source.Target != target || source.Dialect != c.dialect {
				t.Errorf("%q: %+v, %v, want %q", c.template, source, err, want)
			}
		}
	}

	// Plain names, and none.
	bound := []asm.Binding{general.Binding, inMemory.Binding}
	if s, err := Expand("%[b] %w[a]", x86Linux, asm.ATT, []string{"a", "b"}, bound, 1); err != nil || s.Text != asm.Placeholder(1, "")+" "+asm.Placeholder(0, "w") {
		t.Errorf("%q %v", s.Text, err)
	}
	if _, err := Expand("%0", x86Linux, asm.ATT, nil, bound, 1); err != nil {
		t.Error(err)
	}
	for _, same := range []int{-1, 1, 2, 3} { // none, one of another class, itself, none
		wrong := slices.Clone(bound)
		wrong[1].Same = same
		if _, err := Expand("nop", x86Linux, asm.ATT, nil, wrong, 1); err == nil {
			t.Errorf("same as %d", same)
		}
	}
	for _, names := range [][]string{{"a"}, {"a", "a"}} {
		if _, err := Expand("nop", x86Linux, asm.ATT, names, bound, 1); err == nil {
			t.Errorf("names %q", names)
		}
	}
	if _, err := Basic("nop", x86Linux, asm.GNU, 1); err == nil {
		t.Error("a dialect of another target")
	}
}

func TestNumberErrors(t *testing.T) {
	register, flag := inRegister(64, asm.General), Operand{Flag: true}
	match := func(o Operand, n int) Operand { o.Match = n; return o }
	inOut := func(o Operand) Operand { o.InOut = true; return o }
	for i, c := range [][3][]Operand{
		{{seven}}, {{label}}, {{{}}}, {{match(register, 1)}}, {{inOut(flag)}},
		{nil, {inOut(register)}}, {nil, {flag}}, {nil, {label}}, {nil, {{}}}, {nil, {match(register, 1)}},
		{{register}, {match(register, 2)}}, {{register}, {match(register, -1)}}, {{register}, {match(inMemory, 1)}}, {{flag}, {match(register, 1)}},
		{nil, nil, {register}},
	} {
		if _, _, err := Number(c[0], c[1], c[2]); err == nil {
			t.Errorf("case %d is no error", i)
		}
	}
}

func TestParseConstraint(t *testing.T) {
	register, mem, imm := Choice{Class: asm.InRegister, File: asm.General}, Choice{Class: asm.InMemory}, Choice{Class: asm.Immediate}
	in := func(r asm.Reg, f asm.File) Choice { return Choice{Class: asm.InRegister, File: f, Reg: r} }
	early := func(c Choice) Choice { c.Early = true; return c }
	second := func(c Choice) Choice { c.Alternative = 1; return c }
	for _, c := range []struct {
		arch       asm.Arch
		constraint string
		output     bool
		want       Constraint
	}{
		{asm.X8664, "rm", false, Constraint{Choices: []Choice{register, mem}, Alternatives: 1}},
		{asm.X8664, "=&a", true, Constraint{Choices: []Choice{early(in(x86.RAX, asm.General))}, Alternatives: 1, Early: true}},
		{asm.X8664, "=&r,m", true, Constraint{Choices: []Choice{early(register), second(mem)}, Alternatives: 2}},
		{asm.X8664, "=r&m,&r", true, Constraint{Choices: []Choice{early(register), early(mem), second(early(register))}, Alternatives: 2, Early: true}},
		{asm.X8664, "+g", true, Constraint{Choices: []Choice{register, mem}, Alternatives: 1, InOut: true}},
		{asm.X8664, "%0", false, Constraint{Choices: []Choice{{Match: 1}}, Alternatives: 1, Commutative: true}},
		{asm.X8664, "12", false, Constraint{Choices: []Choice{{Match: 13}}, Alternatives: 1}},
		{asm.X8664, "[old]", false, Constraint{Choices: []Choice{{MatchName: "old"}}, Alternatives: 1}},
		{asm.X8664, "0r", false, Constraint{Choices: []Choice{{Match: 1}, register}, Alternatives: 1}},
		{asm.X8664, "r,mi", false, Constraint{Choices: []Choice{register, second(mem), second(imm)}, Alternatives: 2}},
		{asm.X8664, "r#m,*?!m", false, Constraint{Choices: []Choice{register, second(mem)}, Alternatives: 2}},
		{asm.X8664, "cJ", false, Constraint{Choices: []Choice{in(x86.RCX, asm.General), imm}, Alternatives: 1}},
		{asm.X8664, "{r10}", false, Constraint{Choices: []Choice{in(x86.R8+2, asm.General)}, Alternatives: 1}},
		{asm.X8664, "={xmm3}", true, Constraint{Choices: []Choice{in(x86.ZMM0+3, asm.Vector)}, Alternatives: 1}},
		{asm.X8664, "Yz", false, Constraint{Choices: []Choice{in(x86.ZMM0, asm.Vector)}, Alternatives: 1}},
		{asm.X8664, "=@ccz", true, Constraint{Alternatives: 1, Flag: "z"}},
		{asm.X8664, "=t", true, Constraint{Choices: []Choice{in(x86.ST0, asm.X87)}, Alternatives: 1}},
		{asm.ARM64, "=@cchs", true, Constraint{Alternatives: 1, Flag: "hs"}},
		{asm.ARM64, "rZ", false, Constraint{Choices: []Choice{register, imm}, Alternatives: 1}},
		{asm.ARM64, "+Q", true, Constraint{Choices: []Choice{mem}, Alternatives: 1, InOut: true}},
		{asm.ARM64, "Ump", false, Constraint{Choices: []Choice{mem}, Alternatives: 1}},
		{asm.ARM64, "x", false, Constraint{Choices: []Choice{{Class: asm.InRegister, File: asm.Vector}}, Alternatives: 1}},
		{asm.ARM64, "k", false, Constraint{Choices: []Choice{in(arm.SP, asm.General)}, Alternatives: 1}},
	} {
		for _, os := range []asm.OS{asm.Linux, asm.Darwin, asm.Windows} {
			got, err := ParseConstraint(asm.Target{Arch: c.arch, OS: os}, c.constraint, c.output, fakeLookup(c.arch))
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("%q: %+v %v, want %+v", c.constraint, got, err, c.want)
			}
		}
	}
}

func TestConstraintErrors(t *testing.T) {
	for _, c := range []struct {
		arch    asm.Arch
		inputs  string
		outputs string
	}{
		{asm.X8664, "=r +r &r w Q@ @ccz P H T B W Y j h A ,r r, r,,m { {} {nope} [ [] 99999 é =", "r = + =0 =i =[x] =@cc =@cceq =@ccq =@ccz,r +@ccz =r, ==r =r= +"},
		{asm.ARM64, "=r a b S@ D U Us Uz {rax} v f t H z", "=a =@ccz =@ccal =I r"},
		{0, "r", "=r"},
	} {
		target := asm.Target{Arch: c.arch, OS: asm.Linux}
		for i, list := range []string{c.inputs, c.outputs} {
			for _, constraint := range append(strings.Fields(list), "", " ", "r ") {
				if got, err := ParseConstraint(target, constraint, i == 1, fakeLookup(c.arch)); err == nil {
					t.Errorf("arch %d: %q: %+v is no error", c.arch, constraint, got)
				}
			}
		}
	}
	if _, err := ParseConstraint(x86Linux, "{rax}", false, nil); err == nil {
		t.Error("a register without a lookup")
	}
}

// FuzzExpand checks what holds for every template: no Placeholder that names no operand, nothing written
// for an operand that cannot be, and no trace of the operands in a text without %.
func FuzzExpand(f *testing.F) {
	for i, s := range templates {
		f.Add(s.template, uint8(i))
	}
	f.Add("%w[x]%[y]%l[out]%a0%H2{%k1|%q1}%=", uint8(0))
	inOut := named("x", inRegister(64, asm.General))
	inOut.InOut = true
	names, bound, err := Number([]Operand{inOut}, []Operand{named("y", inRegister(32, asm.Vector)), inMemory, seven}, []Operand{label})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, template string, kind uint8) {
		dialect := []asm.Dialect{asm.ATT, asm.Intel, asm.GNU}[kind%3]
		target := x86Linux
		if dialect == asm.GNU {
			target = armLinux
		}
		source, err := Expand(template, target, dialect, names, bound, 1)
		if err != nil {
			return
		}
		if again, _ := Expand(template, target, dialect, names, bound, 1); again.Text != source.Text {
			t.Fatalf("%q and %q", source.Text, again.Text)
		}
		if !strings.Contains(template, "%") && !strings.ContainsAny(template, "{|}") && source.Text != template {
			t.Fatalf("%q became %q", template, source.Text)
		}
		for s := source.Text; ; {
			i := strings.IndexAny(s, "\u27e8\u27e9")
			if i < 0 {
				break
			}
			n, modifier, rest, ok := asm.CutPlaceholder(s[i:])
			if !ok || n >= len(bound) || n == 4 || (bound[n].Class == asm.JumpLabel) != (modifier == "l") {
				t.Fatalf("%q in %q", s[i:], source.Text)
			}
			s = rest
		}
		if _, err := Basic(template, target, dialect, 1); err != nil {
			t.Fatalf("%q can be expanded but not be basic: %v", template, err)
		}
	})
}

// FuzzConstraint checks that a constraint that is read allows something, and nothing an output cannot be.
func FuzzConstraint(f *testing.F) {
	for _, s := range []string{"=r", "+&rm", "0", "%0,r", "=@ccnae", "[x]r", "Ump", "Yz", "{rax}", "r#m,*x", "={v3}", "Nd", "é"} {
		f.Add(s, true, true)
		f.Add(s, false, false)
	}
	f.Fuzz(func(t *testing.T, constraint string, output, arm64 bool) {
		target := x86Linux
		if arm64 {
			target = armLinux
		}
		c, err := ParseConstraint(target, constraint, output, fakeLookup(target.Arch))
		if err != nil {
			return
		}
		if (len(c.Choices) == 0) != (c.Flag != "") || !output && (c.InOut || c.Early || c.Flag != "") {
			t.Fatalf("%q: %+v", constraint, c)
		}
		for _, choice := range c.Choices {
			matches := choice.Match > 0 || choice.MatchName != ""
			if matches != (choice.Class == 0) || output && (matches || choice.Class == asm.Immediate) || choice.Alternative >= c.Alternatives {
				t.Fatalf("%q: %+v", constraint, choice)
			}
		}
		for i := range c.Alternatives {
			if c.Flag == "" && !slices.ContainsFunc(c.Choices, func(choice Choice) bool { return choice.Alternative == i }) {
				t.Fatalf("%q: alternative %d allows nothing", constraint, i)
			}
		}
	})
}
