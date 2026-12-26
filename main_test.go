package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const suffix = ".koir.json"

func glob(t testing.TB, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("nothing matches %s (%v)", pattern, err)
	}
	return files
}

// koichiro runs the command and returns what it printed and its exit status.
func koichiro(args ...string) (string, int) {
	var out, errOut bytes.Buffer
	status, err := run(args, &out, &errOut)
	if err != nil {
		status = refused
	}
	return out.String(), status
}

// Each case draws exactly the findings its .expect file lists.
func TestCases(t *testing.T) {
	for _, name := range glob(t, "testdata/cases/*"+suffix) {
		t.Run(strings.TrimSuffix(filepath.Base(name), suffix), func(t *testing.T) {
			t.Parallel()
			expect, err := os.ReadFile(strings.TrimSuffix(name, suffix) + ".expect")
			if err != nil {
				t.Fatal(err)
			}
			out, status := koichiro("--format=json", name)
			if again, _ := koichiro("--format=json", name); again != out {
				t.Error("a second run gives another result")
			}
			var result struct {
				Findings []struct {
					File, Code, Severity, Message string
					Line                          int
				}
				Scope []struct{ File string }
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			if text, isRefused := strings.CutPrefix(strings.TrimSpace(string(expect)), "ERROR "); isRefused {
				if status != refused || len(result.Findings) != 1 || !strings.Contains(result.Findings[0].Message, text) {
					t.Errorf("not refused with %q (exit status %d): %v", text, status, result.Findings)
				}
				return
			}
			want, got := strings.Fields(string(expect)), []string{}
			wantStatus := clean
			for _, f := range result.Findings {
				at := fmt.Sprintf("%s@%d", f.Code, f.Line)
				if f.File != result.Scope[0].File {
					at = fmt.Sprintf("%s@%s:%d", f.Code, f.File, f.Line)
				}
				got = append(got, at)
				if f.Severity != "advisory" {
					wantStatus = findings
				}
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(want, got) {
				t.Errorf("got the findings %v, want %v", got, want)
			}
			if status != wantStatus {
				t.Errorf("the exit status is %d, want %d", status, wantStatus)
			}
		})
	}
}

func TestRefusedArguments(t *testing.T) {
	const good = "testdata/format/comments_and_calls.koir.json"
	for _, args := range [][]string{
		{}, {"a.c"}, {good, "a.cpp"}, {"strip", "a.c"}, {"--project"}, {"--project=missing.json"}, {"--dump-ir", "missing.c"}, {good, "--", "-DX"},
		{"--format=xml", good}, {"--unknown", good}, {"a.txt"}, {"missing.koir.json"},
		{"--baseline=a", "--write-baseline=b", good}, {"--baseline=missing.json", good},
		{"--safety="}, {"--safety=a", good}, {"--safety=a", "--safety=b"},
	} {
		if out, status := koichiro(args...); status != refused || strings.Contains(out, ": ok") {
			t.Errorf("%q: the exit status is %d, want %d; printed %q", args, status, refused, out)
		}
	}
}
