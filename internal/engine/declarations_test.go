package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/ir"
)

func leaking(file string) *ir.Description {
	p := ir.Var{Name: "p", ID: "p"}
	return &ir.Description{File: "a.c", Adopted: true,
		Resources: []ir.Resource{{Name: "mem", Alloc: []string{"get"}, Free: []string{"put"}}},
		Functions: []ir.Function{{Name: "f", File: file, Line: 3,
			Body: []ir.Stmt{{Line: 4, Do: ir.Alloc{Var: p, Resource: "mem"}}}}}}
}

// A finding in a header is told from one in the described file only for a description: the front
// end for C gives findings the lines of the file it was started on.
func TestFromSource(t *testing.T) {
	for _, c := range []struct {
		fromSource                       bool
		file, wantPath, wantFile, wantFn string
	}{
		{false, "b.h", "b.h", "b.h", "b.h"},
		{true, "b.h", "dir/a.c", "", "b.h"},
		{true, "", "dir/a.c", "", "a.c"},
	} {
		in := Input{Path: "dir/a.c", Description: leaking(c.file), FromSource: c.fromSource}
		f := Analyze([]Input{in}).Files[0]
		if f.Err != nil || len(f.Findings) != 1 {
			t.Fatalf("%+v: %v, findings %v", c, f.Err, f.Findings)
		}
		if f.Path != c.wantPath || f.Findings[0].File != c.wantFile || f.unit.funcs[0].file != c.wantFn {
			t.Errorf("%+v: path %q, finding in %q, function in %q", c, f.Path, f.Findings[0].File,
				f.unit.funcs[0].file)
		}
		// without the check for bounds, only the description leaves open whether there is anything
		n := f.unit.coverage.Axes[axBounds]
		if (n.Nothing == 1) != c.fromSource || (n.Unchecked == 1) == c.fromSource {
			t.Errorf("%+v: bounds %+v", c, n)
		}
	}
}

func TestDeclarations(t *testing.T) {
	d := leaking("")
	d.Functions[0].Parameters = ir.Arguments{{Name: "q", ID: "q"}}
	d.Comments = []ir.Comment{{Line: 2, Text: "// @frees(q)"}}
	bad := leaking("")
	bad.Resources = nil
	unread := errors.New("unreadable")
	all := Declarations([]Input{{Path: "a", Description: d}, {Path: "b", Err: unread}, {Path: "c", Description: bad}})
	a := all[0]
	if a.Err != nil || len(a.Contracts) != 1 || a.Contracts[0].Effect != "@frees" || len(a.Resources) != 1 ||
		len(a.Functions) != 1 {
		t.Fatalf("%+v", a)
	}
	f := a.Functions[0]
	if f.Name != "f" || f.File != "a.c" || f.Line != 3 || len(f.ParamContracts) != 1 ||
		f.ParamContracts[0] != (ir.ParamContract{Index: 0, Contract: "frees"}) {
		t.Errorf("%+v", f)
	}
	if all[1].Err != unread || all[2].Err == nil || all[2].Functions != nil {
		t.Errorf("%+v, %+v", all[1], all[2])
	}
}

// Contracts in one comment are read one by one, each with its own argument.
func TestContractsInOneComment(t *testing.T) {
	d := leaking("")
	d.Functions[0].Parameters = ir.Arguments{{Name: "q", ID: "q"}, {Name: "r", ID: "r"}}
	d.Comments = []ir.Comment{{Line: 2, Text: "/* @owns @borrows(q),\n * @frees(r) */"}}
	all := Declarations([]Input{{Path: "a", Description: d}})
	var got []string
	for _, c := range all[0].Contracts {
		got = append(got, c.Effect+"("+c.Param+")")
	}
	slices.Sort(got)
	if want := []string{"@borrows(q)", "@frees(r)", "@owns()"}; all[0].Err != nil || !slices.Equal(got, want) {
		t.Errorf("%v, not %v (%v)", got, want, all[0].Err)
	}

	d.Comments[0].Text = "// @borrows(q) @unique(r)"
	if err := Declarations([]Input{{Path: "a", Description: d}})[0].Err; err == nil || !strings.Contains(err.Error(), "@unique") {
		t.Errorf("an annotation that is not read in a description is not refused: %v", err)
	}
}

func TestDump(t *testing.T) {
	var b strings.Builder
	if err := Dump(&b, Input{Path: "a.c", Description: leaking("")}); err != nil {
		t.Fatal(err)
	}
	if want := "== f @3\n  4: ikAlloc a=p b=mem aKey=p\n"; b.String() != want {
		t.Errorf("%q, want %q", b.String(), want)
	}
	for ik := range ikUnsharedEnd + 1 {
		if int(ik) >= len(instrNames) || instrNames[ik] == "" {
			t.Errorf("instruction %d has no name", ik)
		}
	}
}
