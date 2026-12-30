package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/puffball1567/koichiro/internal/frontend"
)

type axisCount struct{ Checked, NothingToCheck, NotChecked int }

// result is what a test reads of the JSON output.
type result struct {
	Findings []struct {
		File, Code, Severity, Message string
		Line                          int
	}
	Coverage struct {
		Functions, NothingLeftUnchecked, MemoryFunctions int
		Green, Verified, Adopted, Red, BlocksAdopted     int
		Checks                                           map[string]axisCount
		TrustedFrontier                                  []string
		UnsafeVouches                                    []any
		Flows                                            []flow
	}
}

type flow struct {
	Entry    string
	Verified bool
	Blockers []string
}

// check runs koichiro with JSON output and requires that everything was analysed.
func check(t *testing.T, args ...string) (r result) {
	t.Helper()
	out, status := koichiro(append([]string{"--format=json"}, args...)...)
	if status != 0 && status != 1 {
		t.Fatalf("status %d\n%s", status, out)
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// expected reads the //EXPECT markers of a file: CODE after a statement is a finding on that line,
// CODE@LINE one on the line named, and CODE on a line of its own one on any line (line -1).
func expected(t *testing.T, source string) (want []string) {
	for i, line := range strings.Split(source, "\n") {
		before, codes, marked := strings.Cut(line, "//EXPECT")
		if !marked {
			continue
		}
		for _, code := range strings.Fields(codes) {
			switch {
			case strings.Contains(code, "@"):
				want = append(want, code)
			case strings.TrimSpace(before) != "":
				want = append(want, code+"@"+strconv.Itoa(i+1))
			default:
				want = append(want, code)
			}
		}
	}
	return want
}

// unmatched removes a finding for each expectation and returns what is left on both sides.
func unmatched(want, got []string) (missing, extra []string) {
	extra = slices.Clone(got)
	for _, w := range want {
		i := slices.IndexFunc(extra, func(g string) bool {
			code, _, _ := strings.Cut(g, "@")
			return g == w || code == w
		})
		if i < 0 {
			missing = append(missing, w)
			continue
		}
		extra = slices.Delete(extra, i, i+1)
	}
	return missing, extra
}

func names(list []string, separator string) string {
	if len(list) == 0 {
		return "-"
	}
	return strings.Join(list, separator)
}

// coverageOf gives the value a key of a //COV marker stands for.
func coverageOf(t *testing.T, r result, key, want string) string {
	c := r.Coverage
	numbers := map[string]int{"functions": c.Functions, "settled": c.NothingLeftUnchecked, "green": c.Green,
		"verified": c.Verified, "adopted": c.Adopted, "totalMem": c.MemoryFunctions, "red": c.Red,
		"blocks": c.BlocksAdopted, "unsafeVouches": len(c.UnsafeVouches), "flows": len(c.Flows)}
	if n, ok := numbers[key]; ok {
		return strconv.Itoa(n)
	}
	if name, ok := strings.CutPrefix(key, "check."); ok {
		if name == "unions" {
			name = "taggedUnions"
		}
		a, ok := c.Checks[name]
		if !ok {
			t.Fatalf("there is no check %q", name)
		}
		return fmt.Sprintf("%d/%d/%d", a.Checked, a.NothingToCheck, a.NotChecked)
	}
	switch key {
	case "frontier":
		return names(c.TrustedFrontier, ",")
	case "flow":
		entry, _, _ := strings.Cut(want, "/")
		for _, f := range c.Flows {
			if f.Entry == entry {
				return fmt.Sprintf("%s/%t/%s", f.Entry, f.Verified, names(f.Blockers, "+"))
			}
		}
		return "no such flow"
	}
	t.Fatalf("unknown key %q in a //COV marker", key)
	return ""
}

// checkedFiles counts the files TestAnnotated has compared with their markers.
var checkedFiles atomic.Int32

// testSummary names a file to write the number of checked files to: go test does not show what a
// package that passes prints.
const testSummary = "KOICHIRO_TEST_SUMMARY"

func writeSummary() error {
	path := os.Getenv(testSummary)
	if path == "" {
		return nil
	}
	clang, err := frontend.ClangVersion()
	if err != nil {
		return err
	}
	return os.WriteFile(path, fmt.Appendf(nil, "%d annotated C and C++ files were checked on %s with %s\n",
		checkedFiles.Load(), runtime.GOOS, clang), 0o644)
}

// TestAnnotated checks every C and C++ file of tests/c and tests/cpp against the markers in it. A
// file without //EXPECT has to be clean.
func TestAnnotated(t *testing.T) {
	needFrontEnd(t)
	files := append(glob(t, "tests/c/*.c"), glob(t, "tests/cpp/*.cpp")...)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{file}
			if extra := compilerArgs(t, file); len(extra) > 0 {
				args = append(append(args, "--"), extra...)
			}
			r := check(t, args...)
			var got []string
			for _, f := range r.Findings {
				if f.Code == "LOCK_SECTION_MISMATCH" { // compares whole files: see TestSections
					continue
				}
				got = append(got, f.Code+"@"+strconv.Itoa(f.Line))
			}
			if missing, extra := unmatched(expected(t, string(data)), got); missing != nil || len(extra) > 0 {
				t.Errorf("not reported: %v; not expected: %v", missing, extra)
			}
			checkedFiles.Add(1)
			for line := range strings.Lines(string(data)) {
				marker, ok := strings.CutPrefix(strings.TrimSpace(line), "//COV")
				if !ok {
					continue
				}
				for _, pair := range strings.Fields(marker) {
					key, want, _ := strings.Cut(pair, "=")
					if got := coverageOf(t, r, key, want); got != want {
						t.Errorf("%s is %s, not %s", key, got, want)
					}
				}
			}
		})
	}
}
