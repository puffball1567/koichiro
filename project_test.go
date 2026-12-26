package main

import (
	"fmt"
	"path/filepath"
	"slices"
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
