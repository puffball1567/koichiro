package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A contracted call rests on the contract while its function is not analysed. Analysed together, the
// files of tests/project settle each other's contracts, and only what none of them defines is left.
func TestProjectCoverage(t *testing.T) {
	needFrontEnd(t)
	alone := check(t, "tests/project/app.c").Coverage
	if alone.Green != 2 || alone.Verified != 0 {
		t.Errorf("app.c alone: %d green, %d verified", alone.Green, alone.Verified)
	}
	if want := []string{"lib_make", "lib_release", "vendor_release"}; !slices.Equal(alone.TrustedFrontier, want) {
		t.Errorf("app.c alone rests on %v", alone.TrustedFrontier)
	}

	both := check(t, "tests/project/app.c", "tests/project/lib.c").Coverage
	got := []int{both.MemoryFunctions, both.Green, both.Verified, both.Red, both.Functions, both.NothingLeftUnchecked,
		both.Checks["ownership"].Checked, both.Checks["bounds"].NothingToCheck}
	if want := []int{4, 4, 3, 0, 4, 4, 4, 4}; !slices.Equal(got, want) {
		t.Errorf("together: %v, not %v", got, want)
	}
	if want := []string{"vendor_release"}; !slices.Equal(both.TrustedFrontier, want) {
		t.Errorf("together they rest on %v", both.TrustedFrontier)
	}
	for _, f := range both.Flows {
		if f.Entry == "app" && !f.Verified {
			t.Error("the flow of app is not verified")
		}
		if f.Entry == "app_vendor" && !slices.Equal(f.Blockers, []string{"vendor_release"}) {
			t.Errorf("app_vendor is held up by %v", f.Blockers)
		}
	}

	red := check(t, "tests/project/red_entry.c").Coverage
	if red.Red != 1 || len(red.Flows) != 1 || red.Flows[0].Verified || len(red.Flows[0].Blockers) != 0 {
		t.Errorf("an entry with a finding of its own: %+v", red)
	}
}

// A description says nothing about the checks it does not name, and they count as not checked.
func TestDescribedCoverage(t *testing.T) {
	c := check(t, "testdata/cases/t01_double_free.koir.json").Coverage
	if c.Functions != 1 || c.Checks["ownership"].Checked != 1 || c.Checks["bounds"].NotChecked != 1 ||
		c.Checks["bounds"].NothingToCheck != 0 || c.NothingLeftUnchecked != 0 {
		t.Errorf("%+v", c)
	}
}

// Data that two files share has to have one name and one lock in both.
func TestSections(t *testing.T) {
	needFrontEnd(t)
	for _, c := range []struct {
		files []string
		want  []string
	}{
		{[]string{"a.c", "same.c"}, nil},
		{[]string{"a.c", "other_name.c"}, []string{"other_name.c:6 LOCK_SECTION_MISMATCH"}},
		{[]string{"a.c", "other_lock.c"}, []string{"other_lock.c:6 LOCK_SECTION_MISMATCH"}},
		{[]string{"member.c", "member_same.c"}, nil},
		{[]string{"member.c", "member_other_struct.c"}, []string{"member_other_struct.c:6 LOCK_SECTION_MISMATCH"}},
	} {
		var paths, got []string
		for _, f := range c.files {
			paths = append(paths, filepath.Join("tests/project/sections", f))
		}
		for _, f := range check(t, paths...).Findings {
			if f.Code == "LOCK_SECTION_MISMATCH" {
				got = append(got, fmt.Sprintf("%s:%d %s", filepath.Base(f.File), f.Line, f.Code))
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, not %v", c.files, got, c.want)
		}
	}
	lone := check(t, "tests/project/sections/no_section.c").Findings
	if len(lone) != 1 || lone[0].Code != "UNDECLARED_SHARED_DATA" {
		t.Errorf("data used in no section: %v", lone)
	}
}

// The contracts of a project are published with what was established about each. A contract that is only
// declared must not look like one whose implementation was checked.
func TestContractsOfAProject(t *testing.T) {
	needFrontEnd(t)
	dir, err := filepath.Abs("tests/project")
	if err != nil {
		t.Fatal(err)
	}
	database := func(files ...string) string {
		var entries []map[string]any
		for _, f := range files {
			entries = append(entries, map[string]any{"directory": dir, "file": f, "arguments": []string{"cc", "-c", f, "-I", "."}})
		}
		text, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "compile_commands.json")
		if err := os.WriteFile(path, text, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	c := check(t, "--project="+database("app.c", "lib.c")).Coverage
	if c.Verified != 3 || c.MemoryFunctions != 4 || !slices.Equal(c.TrustedFrontier, []string{"vendor_release"}) {
		t.Errorf("the project: %+v", c)
	}
	out, status := koichiro("--emit-contracts", "--project="+database("app.c", "lib.c", "ext.c"))
	var set struct {
		Kind      string
		Contracts []struct{ Function, Effect, Param, Status string }
		Resources []struct{ Name string }
	}
	if err := json.Unmarshal([]byte(out), &set); err != nil || status != clean || set.Kind != "contract-set" {
		t.Fatalf("status %d, kind %q, %v", status, set.Kind, err)
	}
	var got []string
	for _, c := range set.Contracts {
		got = append(got, fmt.Sprintf("%s %s(%s)=%s", c.Function, c.Effect, c.Param, c.Status))
	}
	if want := []string{
		"ext_bad @frees(p)=red",        // the body contradicts it
		"ext_take @frees(p)=unchecked", // the body is not under @koichiro
		"ext_trusting @frees(p)=green", // rests on vendor_release
		"lib_make @owns()=verified",
		"lib_release @frees(p)=verified",
		"vendor_release @frees(p)=declared", // no body anywhere
	}; !slices.Equal(got, want) {
		t.Errorf("contracts %q, want %q", got, want)
	}
	got = nil
	for _, r := range set.Resources {
		got = append(got, r.Name)
	}
	if want := []string{"app::buf", "app::vbuf", "lib::buf"}; !slices.Equal(got, want) {
		t.Errorf("resources %q, want %q", got, want)
	}
}

// Both sides of each boundary are read from their sources: a library in C, and callers in C, C++ or a
// description.
func TestBoundaries(t *testing.T) {
	needFrontEnd(t)
	const suffix = ".koir.json"
	compare := func(t *testing.T, expect string, files []string, library string) {
		text, err := os.ReadFile(expect)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.FieldsFunc(string(text), func(r rune) bool { return r == '\n' || r == '\r' })
		out, _ := koichiro(append([]string{"--format=json"}, files...)...)
		if len(want) == 1 && strings.HasPrefix(want[0], "ERROR ") {
			if !strings.Contains(out, strings.TrimPrefix(want[0], "ERROR ")) {
				t.Errorf("want %s, got\n%s", want[0], out)
			}
			return
		}
		var got []string
		r := check(t, files...)
		for _, f := range r.Findings {
			name := filepath.Base(f.File)
			finding := fmt.Sprintf("%s@%d", f.Code, f.Line)
			if library == "" {
				finding = name + ": " + finding
			} else if name == library {
				finding = "in " + name + ": " + finding
			}
			got = append(got, finding)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if library == "" && len(want) == 0 && (r.Coverage.Green != r.Coverage.Functions || r.Coverage.Functions == 0) {
			t.Errorf("%d of %d functions are green", r.Coverage.Green, r.Coverage.Functions)
		}
	}
	const lib = "tests/boundary/lib.c"
	for _, f := range append(glob(t, "tests/boundary/*"+suffix), glob(t, "tests/boundary/calls/*"+suffix)...) {
		t.Run(strings.TrimSuffix(filepath.Base(f), suffix), func(t *testing.T) {
			compare(t, strings.TrimSuffix(f, suffix)+".expect", []string{f, lib}, "lib.c")
		})
	}
	for _, dir := range glob(t, "tests/boundary/pairs/*") {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			compare(t, filepath.Join(dir, "expect"), sources(t, dir), "")
		})
	}
}
