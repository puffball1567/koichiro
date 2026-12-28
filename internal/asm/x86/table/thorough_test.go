package table

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
)

// KOICHIRO_ASM_THOROUGH=1 makes the tests of this file try everything instead of a selection, which
// takes some minutes. KOICHIRO_ASM_EXECUTED names a file with the results of
//
//	go run ./tests/asm/execute -list table -json <file>
//
// to count the forms that were run on a processor too.
var thorough = os.Getenv("KOICHIRO_ASM_THOROUGH") != ""

// Every form is found by its own sample, or by one that has the same effects.
func TestSamplesFindEveryForm(t *testing.T) {
	itself, equal, refused := 0, 0, 0
	eachSample(func(name string, f *form, s asm.Form, _ choice) {
		q, err := regular(s)
		if err != nil {
			t.Errorf("%s: %v", s.Text, err)
			return
		}
		if stringNames.MatchString(q.Mnemonic) && len(q.Operands) == 0 {
			if _, ok, err := stringInstruction(q); !ok || err != nil {
				t.Errorf("%s: not found: %v", s.Text, err)
			}
			itself++
			return
		}
		fits, err := find(q)
		if err != nil {
			t.Errorf("%s: %v", s.Text, err)
			return
		}
		if slices.ContainsFunc(fits, func(m match) bool { return m.form == f }) {
			itself++
			return
		}
		// Another form is preferred. That is right if this one says the same.
		for _, m := range fit(q, candidate{name: name}, f) {
			mine, err := effects(q, m)
			if err != nil {
				refused++
				return
			}
			got, err := New().Effects(s)
			if err == nil && merge(&mine, got) {
				equal++
				return
			}
			t.Errorf("%s: another form is found, with other effects:\n got %s\nwant %s", s.Text, show(got), show(mine))
			return
		}
		t.Errorf("%s: its form is not found", s.Text)
	})
	t.Logf("%d samples: %d find their form, %d one with the same effects, %d are refused by both", len(Samples()), itself, equal, refused)
}

// recorded returns the lists of operands that some assembler accepts for each mnemonic of a dialect.
func recorded(t *testing.T) map[string]map[string]bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "accepted.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] == "#" {
			continue
		}
		key := f[0] + " " + f[2]
		if out[key] == nil {
			out[key] = map[string]bool{}
		}
		for _, s := range f[3:] {
			out[key][strings.TrimPrefix(s, "-")] = true
		}
	}
	return out
}

// What neither GNU as nor clang accepts, the tables refuse: operands of a wrong kind or width, too many
// or too few. An answer without any effect is only right for the instructions that have none.
func TestNothingElseIsAccepted(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	tried, refused, newer, excused := 0, 0, 0, map[string]int{}
	for key, accepted := range recorded(t) {
		dialect, mnemonic, _ := strings.Cut(key, " ")
		d := map[string]asm.Dialect{"att": asm.ATT, "intel": asm.Intel}[dialect]
		list := allShapes[d]
		share := 60
		if thorough {
			share = 1
		}
		for _, s := range list {
			if accepted[s] || random.Intn(share) != 0 {
				continue
			}
			tried++
			f := asm.Form{Line: 1, Text: shapeText(mnemonic, s, d), Mnemonic: mnemonic, Dialect: d, Operands: shapeOperands(s)}
			e, err := New().Effects(f)
			if err != nil {
				refused++
				if !reflect.DeepEqual(e, asm.Effects{}) {
					t.Errorf("%s: an error and effects", f.Text)
				}
				continue
			}
			if q, err := regular(f); err == nil {
				if fits, err := find(q); err == nil && len(fits) > 0 && !slices.ContainsFunc(fits, func(m match) bool { return !newerThanAssemblers(m) }) {
					newer++
					continue
				}
			}
			why := allowed(mnemonic, s)
			excused[why]++
			if why == "" {
				t.Errorf("%s: no assembler accepts it: %s", f.Text, show(e))
			}
		}
	}
	t.Logf("%d tried, %d refused, %d are forms that the assemblers are too old for, accepted for a reason: %v", tried, refused, newer, excused)
}

func newerThanAssemblers(m match) bool { return m.form.tags["apx"] }

// allowed gives the reason why the tables take what the assemblers do not. In each case the text can
// only mean one thing, and the effects are those of it.
func allowed(mnemonic, shape string) string {
	for _, r := range lenient {
		if r.mnemonics.MatchString(mnemonic) && r.shapes.MatchString(shape) {
			return r.why
		}
	}
	return ""
}

var lenient = func() (out []struct {
	mnemonics, shapes *regexp.Regexp
	why               string
}) {
	for _, r := range [][3]string{
		{"nop[wlq]?|ud0", ".*", "operands that are not used"},
		{"f.*", ".*", "st written out, or left out"},
		{"(stos|scas|lods|cmps|movs|ins|outs)[bwdlq]?", ".*", "the operands of a string instruction written out, or one of them"},
		{"test[bwlq]?|out", ".*", "operands in the other order, or al left out"},
		{"(xsave|xsaveopt|xrstor|fxsave|fxrstor|[ls][gi]dt)q|cmpxchg(8b|16b|8bq)|enqcmds?|movdir64b", ".*", "the size written for memory is not used"},
		{"v(p?gather|p?scatter)[dq](ps|pd|[dq])", ".*", "the length of the index, which the operand does not tell; the access is unknown in any case"},
		{"verr|verw|ltr|lldt|lmsw|la[r][wlq]?|lsl[wlq]?|vpbroadcast[bw]", ".*", "a register of another size, of which the low part is used"},
		{"mov(z|zw|zb|zbw|zwq|zbq|sb[wlq]|sw)", ".*", "a name of AT&T syntax for a move that is spelled out"},
		{"movabs", ".*,i", "a small number in movabs"},
		{"movsxd|bswap|rdmsr|vmovd|vmovw|vmpsadbw|vcvtps2phx|vcvtneps2bf16[xy]|p(sl|sr)ldq|v?pcmpestr[im]q|invlpgb|[lc](jmp|call)w|cvtt?ss2siq", ".*",
			"a form that the data files have, or a spelling of one syntax in the other"},
	} {
		out = append(out, struct {
			mnemonics, shapes *regexp.Regexp
			why               string
		}{regexp.MustCompile("^(" + r[0] + ")$"), regexp.MustCompile("^(" + r[1] + ")$"), r[2]})
	}
	return out
}()

var allShapes = map[asm.Dialect][]string{asm.ATT: shapes(asm.ATT), asm.Intel: shapes(asm.Intel)}

// Names that are nearly right are unknown.
func TestUnknownMnemonics(t *testing.T) {
	known := map[string]bool{}
	for key := range recorded(t) {
		_, m, _ := strings.Cut(key, " ")
		known[m] = true
	}
	tried := 0
	for name := range parsed().names {
		for _, m := range []string{name + "zz", "x" + name, name[:len(name)-1], name[1:], name + "_", strings.ToUpper(name), " " + name} {
			for _, d := range []asm.Dialect{asm.ATT, asm.Intel, asm.MASM} {
				if _, ok := parsed().names[m]; ok || known[m] || aliases[m] != "" {
					continue
				}
				tried++
				if len(candidates(m, d)) > 0 && !slices.ContainsFunc(candidates(m, d), func(c candidate) bool { return c.accept != nil }) {
					t.Errorf("%q stands for %v", m, candidates(m, d))
				}
				if e, err := New().Effects(asm.Form{Line: 1, Text: m, Mnemonic: m, Dialect: d}); err == nil {
					t.Errorf("%q is accepted: %s", m, show(e))
				}
			}
		}
	}
	t.Logf("%d names", tried)
}

// An access whose size nothing in the text gives is an error.
func TestMissingSizes(t *testing.T) {
	tried := 0
	for _, s := range Samples() {
		if s.Dialect != asm.Intel || len(s.Operands) == 0 {
			continue
		}
		sized := false
		for i, o := range s.Operands {
			switch o.Kind {
			case asm.OperandReg:
				sized = true
			case asm.OperandMem:
				s.Operands[i].Bits = 0
			}
		}
		if sized || s.Operands[0].Kind != asm.OperandMem {
			continue
		}
		q, err := regular(s)
		if err != nil {
			t.Fatal(err)
		}
		sizes := map[int]bool{}
		for _, c := range candidates(q.Mnemonic, q.Dialect) {
			for _, i := range parsed().names[c.name] {
				for _, m := range fit(q, c, parsed().forms[i]) {
					for _, o := range m.form.operands {
						if o.kind == memory && !o.hidden {
							sizes[o.bits] = true
						}
					}
				}
			}
		}
		if len(sizes) < 2 {
			continue
		}
		tried++
		e, err := New().Effects(s)
		if err == nil && e.Stack == 0 && len(e.Memory) > 0 && !strings.HasPrefix(s.Mnemonic, "call") && !strings.HasPrefix(s.Mnemonic, "jmp") {
			t.Errorf("%s without its size: %s", s.Text, show(e))
		}
	}
	t.Logf("%d samples", tried)
}

// sides are the ways a form has been looked at.
func TestSides(t *testing.T) {
	all := readDescribed(t)
	ran := map[string]string{}
	if path := os.Getenv("KOICHIRO_ASM_EXECUTED"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var of struct {
			Results []struct{ Text, Status string }
		}
		if err := json.Unmarshal(b, &of); err != nil {
			t.Fatal(err)
		}
		for _, r := range of.Results {
			ran[r.Text] = r.Status
		}
	}
	accepted := recorded(t)
	count := map[int]int{}
	only := map[string][]string{} // the mnemonics, one for each form
	eachSample(func(name string, f *form, s asm.Form, _ choice) {
		n := 1 // found by its sample
		if _, ok := all[s.Text]; ok {
			n += 2 // LLVM, and both syntaxes of objdump
		}
		if ran[s.Text] == "agrees" {
			n++
		}
		if n == 1 {
			group := "a name that the assemblers do not know"
			switch {
			case f.tags["apx"]:
				group = "APX"
			case accepted["att "+s.Mnemonic] != nil || accepted["intel "+s.Mnemonic] != nil:
				group = "operands that clang does not take"
			}
			only[group] = append(only[group], s.Mnemonic)
		}
		count[n]++
	})
	t.Logf("forms by the number of sides: 1 (the lookup alone) %d, 2 %d, 3 (LLVM and objdump) %d, 4 (and execution) %d", count[1], count[2], count[3], count[4])
	for g, list := range only {
		n := len(list)
		slices.Sort(list)
		t.Logf("the lookup alone: %d forms, %s: %s", n, g, strings.Join(slices.Compact(list), " "))
	}
}

// mutated returns e without one of its parts, chosen by n, and says which. ok is false where the part is
// there twice, so that nothing changes.
func mutated(e asm.Effects, n int) (asm.Effects, string, bool) {
	type part struct {
		what string
		take func()
	}
	var parts []part
	for i, u := range e.Reads {
		if !slices.ContainsFunc(slices.Delete(slices.Clone(e.Reads), i, i+1), func(o asm.RegUse) bool { return o.Reg == u.Reg }) {
			parts = append(parts, part{"read", func() { e.Reads = slices.Delete(slices.Clone(e.Reads), i, i+1) }})
		}
	}
	for i, u := range e.Writes {
		if !slices.ContainsFunc(slices.Delete(slices.Clone(e.Writes), i, i+1), func(o asm.RegUse) bool { return o.Reg == u.Reg }) {
			parts = append(parts, part{"write", func() { e.Writes = slices.Delete(slices.Clone(e.Writes), i, i+1) }})
		}
	}
	for i := range e.Memory {
		parts = append(parts, part{"memory", func() { e.Memory = slices.Delete(slices.Clone(e.Memory), i, i+1) }})
	}
	if e.ReadsFlags {
		parts = append(parts, part{"flags read", func() { e.ReadsFlags = false }})
	}
	if e.WritesFlags {
		parts = append(parts, part{"flags written", func() { e.WritesFlags = false }})
	}
	if len(parts) == 0 {
		return e, "", false
	}
	p := parts[n%len(parts)]
	p.take()
	return e, p.what, true
}

// Effects that lack one part are noticed, by what LLVM says or by the effects written out in TestEffects.
func TestMutationsAreNoticed(t *testing.T) {
	all := readDescribed(t)
	type rule struct{ kind, mnemonics, registers *regexp.Regexp }
	var rules []rule
	for _, r := range reasons {
		rules = append(rules, rule{regexp.MustCompile("^(" + r.kind + ")$"), regexp.MustCompile("^(" + r.mnemonics + ")$"), regexp.MustCompile("^(" + r.registers + ")$")})
	}
	random := rand.New(rand.NewSource(2))
	noticed, total := map[string]int{}, map[string]int{}
	missed := map[string]int{}
	for _, s := range Samples() {
		d, ok := all[s.Text]
		if !ok || !thorough && random.Intn(4) != 0 {
			continue
		}
		e, err := New().Effects(s)
		if err != nil {
			continue
		}
		less, what, ok := mutated(e, random.Intn(1<<20))
		if !ok {
			continue
		}
		total[what]++
		if slices.ContainsFunc(compare(less, d), func(x difference) bool {
			return !slices.ContainsFunc(rules, func(r rule) bool {
				return r.kind.MatchString(x.kind) && r.mnemonics.MatchString(s.Mnemonic) && r.registers.MatchString(x.what)
			})
		}) {
			noticed[what]++
		} else {
			missed[what+" of "+s.Mnemonic]++
		}
	}
	n, of := 0, 0
	for what, k := range total {
		t.Logf("%-14s %5d of %5d noticed", what, noticed[what], k)
		n, of = n+noticed[what], of+k
	}
	t.Logf("%d of %d noticed; not noticed: %v", n, of, missed)
	if n*100 < of*90 {
		t.Errorf("only %d of %d mutations are noticed", n, of)
	}
}
