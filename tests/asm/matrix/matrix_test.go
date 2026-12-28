//go:build linux

package matrix

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// matrixVariable asks for more than what koichiro says of a selection of the cells. With "short", clang
// has to accept them as well and the processor runs them; "whole" is the same for all cells and takes
// minutes. Without it the result does not depend on compilers and processors.
const matrixVariable = "KOICHIRO_ASM_MATRIX"

// programVariable names a koichiro to judge in place of the one of this source. koichiro-c stands beside it.
const programVariable = "KOICHIRO_ASM_PROGRAM"

func whole() bool { return os.Getenv(matrixVariable) == "whole" }

func judged() bool { return whole() || os.Getenv(matrixVariable) == "short" }

func tools(t *testing.T) *Tools {
	t.Helper()
	dir := t.TempDir()
	k := &Tools{Koichiro: os.Getenv(programVariable), Dir: dir, Jobs: 3}
	if k.Koichiro == "" {
		k.Koichiro = buildKoichiro(t, dir)
	}
	if out, err := exec.Command(filepath.Join(filepath.Dir(k.Koichiro), "koichiro-c"), "--version").CombinedOutput(); err != nil {
		if os.Getenv("CI") != "" || judged() { // there a test that is left out would look like one that passed
			t.Fatalf("%s", out)
		}
		t.Skipf("nothing was tested: %s", out)
	}
	if judged() {
		path, err := exec.LookPath("clang")
		if err != nil {
			t.Fatal(err)
		}
		k.Clang = path
	}
	return k
}

func buildKoichiro(t *testing.T, dir string) string {
	t.Helper()
	build := exec.Command("go", "build", "-o", dir+string(filepath.Separator), ".", "./cmd/koichiro-c")
	build.Dir = filepath.Join("..", "..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return filepath.Join(dir, "koichiro")
}

func selection(all bool) *Selection {
	const act, state, entry, flow, place, width, offset, count, decl, target, dialect, lang, after = 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 13
	s := NewSelection()
	s.AllPairs()
	if !all {
		s.Product(Cell{}, act, state, entry)
		s.Product(Cell{}, act, flow, decl)
		s.Product(Cell{Target: LinuxArm, Dialect: GNU}, act, flow, decl)
		return s
	}
	s.Product(Cell{}, act, state, entry, target)
	s.Product(Cell{}, act, flow, decl, target)
	s.Product(Cell{}, act, state, after, target)
	s.Product(Cell{}, act, state, flow)
	s.Product(Cell{}, act, state, place)
	s.Product(Cell{Lang: CXX}, act, state, place)
	s.Product(Cell{}, act, entry, flow)
	s.Product(Cell{}, act, entry, place)
	s.Product(Cell{}, act, entry, decl)
	s.Product(Cell{}, act, entry, dialect, lang)
	s.Product(Cell{Entry: ThroughMem, Dialect: MS}, act, state, after)
	s.Product(Cell{}, act, state, width, offset)
	s.Product(Cell{Target: LinuxArm, Dialect: GNU}, act, state, width, offset)
	s.Product(Cell{}, act, width, offset, target)
	s.Product(Cell{Act: Write, Width: W1}, state, offset, count)
	return s
}

func TestMatrix(t *testing.T) {
	start := time.Now()
	k := tools(t)
	s := selection(whole())
	for _, c := range s.Cells { // the harmless twins have to be there
		if twin, ok := Twin(c); ok && Judge(c).Bad() && !s.Has(twin) {
			s.Add(twin)
		}
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}

	in := Input{Cells: s.Cells, OtherOf: map[Cell][]int{}}
	var err error
	if in.Outcomes, err = k.Judge(s.Cells, true); err != nil {
		t.Fatal(err)
	}
	for i, o := range in.Outcomes {
		if o.Assembles != "" {
			t.Errorf("clang does not accept %v: %s", s.Cells[i], o.Assembles)
		}
	}
	in.Reads = in.Outcomes[numberOf(s.Cells, Cell{})].Clean()
	in.ReadsArm = in.Outcomes[numberOf(s.Cells, Cell{Target: LinuxArm, Dialect: GNU})].Clean()

	base := s.Cells
	if !whole() {
		pairs := NewSelection()
		pairs.AllPairs()
		base = pairs.Cells
	}
	other := map[Cell]int{}
	for _, c := range base {
		for _, o := range Spellings(c) {
			n, there := other[o]
			if !there {
				n = len(in.Others)
				other[o] = n
				in.Others = append(in.Others, o)
			}
			in.OtherOf[c] = append(in.OtherOf[c], n)
		}
	}
	if in.OtherOutcomes, err = k.Judge(in.Others, false); err != nil {
		t.Fatal(err)
	}
	for i, o := range in.OtherOutcomes {
		if o.Assembles != "" {
			t.Errorf("clang does not accept %v: %s", in.Others[i], o.Assembles)
		}
	}
	switch {
	case !CanRun(LinuxX86):
		in.Executed = "the target does not run here"
	case k.Clang == "":
		in.Executed = "it is only run on request"
	default:
		if err := k.Execute(s.Cells, in.Outcomes); err != nil {
			t.Fatal(err)
		}
	}

	b := Look(in)
	var out strings.Builder
	b.Print(&out)
	printCounts(&out, "combinations left out:", s.LeftOut)
	printCounts(&out, "pairs that no cell can have:", s.Reasons)
	t.Logf("%d combinations asked for: %d run, %d there already, %d left out; %d pairs of values, %d of them impossible\n%s",
		s.Asked, len(s.Cells), s.Again, s.Asked-len(s.Cells)-s.Again, s.Pairs, s.Impossible, out.String())
	bad := 0
	for _, v := range b.Verdicts {
		if v.Bad() {
			bad++
		}
	}
	t.Logf("koichiro reads assembly: %v, for arm64: %v; %d bad cells: %d missed (and %d in other spellings), %d refused, %d passed that are not promised; %d harmless cells: %d refused or reported, %d of them must pass; %d other spellings; %v",
		in.Reads, in.ReadsArm, bad, len(b.Missed), len(b.MissedOthers), len(b.RefusedBad), len(b.Unpromised), len(b.Cells)-bad, len(b.HarmlessReported), len(b.MustPass), len(in.Others), time.Since(start).Round(time.Second))
	plainC(t, in)

	if all := b.NotLookedAt(); len(all) > 0 {
		t.Errorf("%d cells that a side did not look at:\n%s", len(all), some(all))
	}
	if all := b.MissedOthers; len(all) > 0 {
		t.Errorf("%d bad cells in other spellings passed as clean:\n%s", len(all), some(all))
	}
	for side := range sideCount {
		all := b.Failures(side)
		if len(all) == 0 {
			continue
		}
		if side == Reason { // counted apart: a report is there
			t.Logf("%v: %d for another reason:\n%s", side, len(all), some(all))
			continue
		}
		t.Errorf("%v: %d failed:\n%s", side, len(all), some(all))
	}
}

// plainC shows how the verdicts compare with what koichiro says of the same function without assembly.
func plainC(t *testing.T, in Input) {
	agree, unpromised := 0, 0
	var missed, cautious []string
	kinds := map[string]int{}
	for i, c := range in.Others {
		if c.Spell != PlainC {
			continue
		}
		v, o := Judge(c), &in.OtherOutcomes[i]
		switch {
		case v.Bad() == !o.Clean():
			agree++
		case !v.Bad():
			cautious = append(cautious, c.String()+": "+codes(o.Findings))
		case v.Unpromised != "":
			unpromised++
		default:
			kinds[v.Faults[0].Kind.String()+" ("+c.set()+")"]++
			missed = append(missed, c.String()+": "+v.Faults[0].Kind.String())
		}
	}
	var by strings.Builder
	printCounts(&by, "bad ones passed in plain C:", kinds)
	t.Log(by.String())
	t.Logf("the same in plain C: %d answers as expected, %d bad ones passed that are not promised, %d harmless ones reported, %d bad ones passed:\n%s",
		agree, unpromised, len(cautious), len(missed), some(missed))
}

// set names what sets a cell apart from a plain one, for a count.
func (c Cell) set() string {
	s := "at the pointer"
	if c.offset() != 0 && (c.access() || c.Act == Copy) {
		s = "at an offset"
	}
	if c.Entry == Field {
		s += ", through a field"
	}
	if c.Place >= InExpression {
		s += ", in a " + Dimensions[4].Values[c.Place]
	}
	return s
}

func numberOf(cells []Cell, c Cell) int {
	for i := range cells {
		if cells[i] == c {
			return i
		}
	}
	return 0
}

func some(all []string) string {
	const most = 40
	if len(all) > most {
		all = append(all[:most:most], "...")
	}
	return strings.Join(all, "\n")
}

// gaps are functions without assembly about which koichiro gives a wrong answer. They explain cells of
// the matrix that differ from plain C; a gap that is closed can go from here.
var gaps = []struct {
	what, text string
	bad        bool
}{
	{"use after release through a cast of the pointer with an offset", `
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  free(p);
  *(int *)(p + 4) = 1;
}
`, true},
	{"use after move through a cast of the pointer with an offset", `
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  take(p);
  *(int *)(p + 4) = 1;
}
`, true},
	{"use after release through the field of a struct", `
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  struct box s; s.f = p;
  free(p);
  s.f[0] = 1;
}
`, true},
	{"null access through a cast of the pointer with an offset", `
void f(void) {
  char *p = maybe(); // @nullable
  *(int *)(p + 4) = 1;
}
`, true},
	{"jump out of a statement expression over the release", `
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  (void)({ goto out; 0; });
  free(p);
out:
  return;
}
`, true},
	{"jump over the release while a struct holds the pointer too", `
void f(int n) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  if (n) free(p);
  { struct box s; s.f = p; goto out; }
  if (!n) free(p);
out:
  return;
}
`, true},
	{"access across the end of an array through a cast with an offset", `
void f(void) {
  char b[64]; b[0] = 0;
  *(w8 *)(b + 57) = *(w8 *)b;
}
`, true},
	{"pointer into an owned object given to a function without a contract", `
void stranger(char *p);
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  char *q = p + 8;
  stranger(q);
  free(p);
}
`, true},
	{"borrowed pointer in a local struct", `
// @borrows(p)
void f(char *p) { struct box s; s.f = p; sink = s.f[0]; }
`, false},
	{"contract of a statement taken for the next function", `
void g(void) {
  char *p = (char *)malloc(64); // @owns(m)
  free(p);
}
// @borrows(p)
static void h(char *p) { (void)p; }
void f(void) {
  char *p = (char *)malloc(64); // @owns(m)
  if (!p) return;
  h(p);
  free(p);
}
`, false},
}

func TestGaps(t *testing.T) {
	k := tools(t)
	for i, g := range gaps {
		f := &file{name: filepath.Join(k.Dir, fmt.Sprintf("m%d.c", i))}
		if err := os.WriteFile(f.name, []byte(Head+g.text+Foot), 0o644); err != nil {
			t.Fatal(err)
		}
		text, _, err := k.koichiro(f, "json")
		if err != nil {
			t.Fatal(err)
		}
		all, _, err := parseJSON(text)
		if err != nil {
			t.Fatal(err)
		}
		state := "open"
		if g.bad == (len(all) > 0) {
			state = "closed"
		}
		t.Logf("%-7s %s", state, g.what)
	}
}
