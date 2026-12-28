package publish

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/safety"
)

// verdicts checks every function of a description against two profiles.
func verdicts(t *testing.T, d *ir.Description, dir string) []string {
	t.Helper()
	// a published description names no input, and the format asks for one
	placeholder := []byte("placeholder\n")
	d.Effects.Inputs = []ir.Input{{Path: "input", Sha1: fmt.Sprintf("%X", sha1.Sum(placeholder))}}
	d.Effects.Requirements = nil // published ones are dropped
	var text bytes.Buffer
	if err := koir.Write(&text, d); err != nil {
		t.Fatal(err)
	}
	checks := []map[string]string{}
	count := map[string]int{}
	for _, f := range d.Effects.Functions {
		count[f.File+f.Name]++
	}
	for _, f := range d.Effects.Functions {
		if count[f.File+f.Name] > 1 { // a check could not say which
			continue
		}
		for _, profile := range []string{"closed", "memory"} {
			checks = append(checks, map[string]string{"file": f.File, "function": f.Name, "profile": profile})
		}
	}
	if len(checks) == 0 {
		return nil
	}
	project, _ := json.Marshal(map[string]any{"schemaVersion": 1, "kind": "project", "id": "test.published",
		"sources": []string{"unit.koir.json"}, "checks": checks, "profiles": map[string]any{
			"closed": map[string]any{"forbid": []string{"heap_allocate", "block", "wait", "recurse", "network", "process", "file_write", "output"}},
			"memory": map[string]any{"forbid": []string{}, "memoryAccess": true, "maxLiveHeapBytes": 4096, "maxCallDepth": 3}}})
	for name, data := range map[string][]byte{"input": placeholder, "unit.koir.json": text.Bytes(), "project.json": project} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if status := safety.Run(filepath.Join(dir, "project.json"), "json", &stdout, &stderr); status == 2 {
		t.Fatalf("refused: %s%s", stdout.String(), stderr.String())
	}
	var report struct {
		Obligations []struct {
			FirstLine       int
			Profile, Status string
			Effects         []string
			CallDepth       any
		}
		Findings []struct {
			Line         int
			Code, Status string
			CallChain    []string
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, o := range report.Obligations {
		all = append(all, fmt.Sprint(o.FirstLine, " ", o.Profile, " ", o.Status, " ", o.Effects))
	}
	for _, f := range report.Findings {
		all = append(all, fmt.Sprint(f.Line, " ", f.Code, " ", f.Status, " ", len(f.CallChain)))
	}
	slices.Sort(all)
	return all
}

// The configured checks say the same about the published effects, once an input is named.
func TestSameVerdicts(t *testing.T) {
	needClang(t)
	files, _ := filepath.Glob("../../tests/c/*.c")
	compared, functions, entries, refused, violations := 0, 0, 0, 0, 0
	for _, file := range files {
		full, r, err := open([]Source{{Path: file}}, true)
		if err != nil && strings.Contains(err.Error(), "diagnostic") {
			refused++ // a warning of the compiler is an error here
			continue
		} else if err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
			continue
		}
		if err := r.search.visit(reflect.ValueOf(*r.Descriptions[0]), member{}); err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
		}
		dir := t.TempDir()
		want := verdicts(t, full[0].Description, dir)
		got := verdicts(t, r.Descriptions[0], dir)
		compared++
		functions += len(full[0].Description.Effects.Functions)
		entries += len(want)
		for _, line := range want {
			if strings.Contains(line, "violation") {
				violations++
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: published\n%s\nfull\n%s", filepath.Base(file), strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if compared < 300 {
		t.Errorf("only %d files were compared", compared)
	}
	t.Logf("%d files, %d of them with a violation; %d functions, %d results; %d files are not accepted with effects",
		compared, violations, functions, entries, refused)
}
