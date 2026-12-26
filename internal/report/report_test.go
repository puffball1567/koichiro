package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/koir"
)

func analyse(t *testing.T, name string) *engine.Run {
	t.Helper()
	d, err := koir.ReadFile("../../testdata/cases/" + name + ".koir.json")
	if err != nil {
		t.Fatal(err)
	}
	return engine.Analyze([]engine.Input{{Path: name, Description: d}})
}

func TestStableMessage(t *testing.T) {
	for message, want := range map[string]string{
		"freed at line 12, again at line 7": "freed at line N, again at line N",
		"line x, line ":                     "line x, line ",
		"online 5":                          "online N",
		"":                                  "",
	} {
		if got := stableMessage(message); got != want {
			t.Errorf("%q: %q, want %q", message, got, want)
		}
	}
}

func TestPaths(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(dir), "x.c")
	for path, want := range map[string]string{
		filepath.Join(dir, "a", "b.c"): "a/b.c",
		"./a//b.c":                     "a/b.c",
		`a\b.c`:                        "a/b.c",
		outside:                        strings.ReplaceAll(outside, `\`, "/"),
	} {
		if got := displayPath(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if got := uri("a b/ü#%.c"); got != "a%20b/%C3%BC%23%25.c" {
		t.Error(got)
	}
}

func TestBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "baseline.json")
	run := analyse(t, "t43_free_in_loop_twice") // two findings
	if n, err := WriteBaseline(path, run); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	read := func(run *engine.Run) *Baseline {
		t.Helper()
		b, err := ReadBaseline(path, run)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := read(run); b.Known != 2 || b.Fresh != 0 || b.Gone != 0 || Issues(run, b) != 0 {
		t.Errorf("the same run: %+v", b)
	}
	if Issues(run, nil) != 2 {
		t.Error("without a record every finding decides")
	}
	if ok := analyse(t, "t04_ok"); read(ok).Gone != 2 {
		t.Errorf("the findings are gone: %+v", read(ok))
	}
	// Known as often as recorded, and new from there on.
	run.Files[0].Findings = append(run.Files[0].Findings, run.Files[0].Findings[0])
	if b := read(run); b.Known != 2 || b.Fresh != 1 || Issues(run, b) != 1 {
		t.Errorf("one more of the same: %+v", b)
	}
	for _, text := range []string{"", "{}", `{"kind":"baseline"}`, `{"kind":"other","findings":[]}`,
		`{"kind":"baseline","findings":[{"file":"a","code":"b","message":"c"}]}`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadBaseline(path, run); err == nil {
			t.Errorf("%q was taken for a record", text)
		}
	}
}

func TestSARIF(t *testing.T) {
	run := analyse(t, "t43_free_in_loop_twice")
	run.Files[0].Findings = append(run.Files[0].Findings, run.Files[0].Findings[0])
	run.Files = append(run.Files, &engine.File{Path: "broken.c", Err: errors.New("it cannot be read")})
	var out bytes.Buffer
	if err := SARIF(&out, run, nil); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version string
		Runs    []struct {
			Tool struct {
				Driver struct{ Rules []struct{ ID string } }
			}
			Invocations []struct {
				ExecutionSuccessful        bool
				ToolExecutionNotifications []any
			}
			Results []struct {
				RuleID              string
				RuleIndex           int
				PartialFingerprints map[string]string
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	r := doc.Runs[0]
	if doc.Version != "2.1.0" || len(r.Results) != 3 || len(r.Tool.Driver.Rules) != 2 {
		t.Fatalf("%+v", doc)
	}
	prints := map[string]bool{}
	for _, x := range r.Results {
		if r.Tool.Driver.Rules[x.RuleIndex].ID != x.RuleID {
			t.Errorf("%s points to the rule %d", x.RuleID, x.RuleIndex)
		}
		for _, p := range x.PartialFingerprints {
			prints[p] = true
		}
	}
	if len(prints) != 3 {
		t.Errorf("%d fingerprints for 3 findings", len(prints))
	}
	// A file that could not be read must not look like a clean one.
	if i := r.Invocations[0]; i.ExecutionSuccessful || len(i.ToolExecutionNotifications) != 1 {
		t.Errorf("%+v", i)
	}
}
