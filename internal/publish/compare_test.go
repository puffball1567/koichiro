package publish

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/koir"
)

func needClang(t *testing.T) {
	t.Helper()
	if err := clang.Load(); err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skip(err)
	}
}

// open publishes sources without a public header. The functions they only declare are taken for public.
func open(sources []Source, effects bool) (full []engine.Input, r *Result, err error) {
	units, err := read(sources, effects)
	if err != nil {
		return nil, nil, err
	}
	for i, u := range units {
		full = append(full, engine.Input{Path: sources[i].Path, Description: u.Description})
	}
	k, scopes := learn(units, set{})
	for _, s := range scopes {
		for name := range s.declared {
			if !k.defined[name] && !s.defined[name] {
				k.public[name] = true
			}
		}
	}
	r, err = hide(sources, units, set{}, k, scopes, "lib")
	return full, r, err
}

// published gives what was written as input for the checks.
func published(t *testing.T, r *Result) (inputs []engine.Input) {
	t.Helper()
	texts, err := r.Write()
	if err != nil {
		t.Error(err)
	}
	for i, text := range texts {
		d, err := koir.Read(bytes.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, engine.Input{Path: fmt.Sprint(i), Description: d})
	}
	return inputs
}

var aSymbol = regexp.MustCompile(`\bn[0-9]+(\.lib)?\b`)

// findings lists code, severity and line, and with names the message as well.
func findings(inputs []engine.Input, names map[string]string) (codes, messages []string) {
	for i, f := range engine.Analyze(inputs).Files {
		if f.Err != nil {
			codes = append(codes, fmt.Sprint(i, " refused"))
			messages = append(messages, f.Err.Error())
		}
		for _, d := range f.Findings {
			message := aSymbol.ReplaceAllStringFunc(d.Message, func(s string) string {
				return cmp.Or(names[strings.TrimSuffix(s, ".lib")], s)
			})
			codes = append(codes, fmt.Sprint(i, " ", d.Line, " ", d.Code, " ", d.Severity))
			messages = append(messages, fmt.Sprint(i, " ", d.Line, " ", d.Code, " ", message))
		}
	}
	slices.Sort(codes)
	slices.Sort(messages)
	return codes, messages
}

// The checks say the same about a published description as about the full one.
func TestSameFindings(t *testing.T) {
	needClang(t)
	dir := "../../tests/c"
	files, err := filepath.Glob(filepath.Join(dir, "*.c"))
	if err != nil || len(files) < 300 {
		t.Fatal("the files to compare are missing", len(files), err)
	}
	compared, defects, total, reworded := 0, 0, 0, 0
	for _, file := range files {
		full, r, err := open([]Source{{Path: file}}, false)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
			continue
		}
		want, wantText := findings(full, nil)
		got, gotText := findings(published(t, r), r.Names)
		compared++
		total += len(want)
		if len(want) > 0 {
			defects++
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: published\n%s\nfull\n%s", filepath.Base(file), strings.Join(gotText, "\n"), strings.Join(wantText, "\n"))
		} else if !slices.Equal(gotText, wantText) {
			reworded++
			t.Logf("%s: messages differ: published\n%s\nfull\n%s", filepath.Base(file), strings.Join(gotText, "\n"), strings.Join(wantText, "\n"))
		}
	}
	t.Logf("%d files, %d of them with findings, %d findings; in %d files a message differs", compared, defects, total, reworded)
}
