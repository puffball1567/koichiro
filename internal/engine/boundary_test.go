package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/koir"
)

func input(path string) Input {
	d, err := koir.ReadFile(path)
	return Input{Path: path, Description: d, Err: err}
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for l := range strings.Lines(string(text)) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

func compare(t *testing.T, got, want []string) {
	t.Helper()
	slices.Sort(got)
	if len(want) == 1 && len(got) == 1 && strings.HasPrefix(want[0], "ERROR ") {
		if !strings.Contains(got[0], strings.TrimPrefix(want[0], "ERROR ")) {
			t.Errorf("got %s, want %s", got[0], want[0])
		}
	} else if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Each description is analysed together with the library it calls, lib.koir.json.
func TestBoundary(t *testing.T) {
	const dir = "../../testdata/boundary/"
	lib := input(dir + "lib.koir.json")
	files, _ := filepath.Glob(dir + "t*.koir.json")
	calls, _ := filepath.Glob(dir + "calls/*.koir.json")
	if len(files) == 0 || len(calls) == 0 {
		t.Fatal("the cases are missing")
	}
	for _, path := range append(files, calls...) {
		name := strings.TrimSuffix(path, ".koir.json")
		t.Run(filepath.Base(name), func(t *testing.T) {
			run := Analyze([]Input{input(path), lib})
			var got []string
			if err := run.Files[0].Err; err != nil {
				got = append(got, "ERROR "+err.Error())
			}
			for i, f := range run.Files {
				for _, d := range f.Findings {
					got = append(got, pick(i == 1, "in lib.c: ", "")+d.Code+"@"+strconv.Itoa(d.Line))
				}
			}
			compare(t, got, lines(t, name+".expect"))
		})
	}
}

// Each directory holds the files of both sides of a boundary. A case without findings also has every
// function checked and clean.
func TestPairs(t *testing.T) {
	dirs, _ := filepath.Glob("../../testdata/boundary/pairs/*")
	if len(dirs) == 0 {
		t.Fatal("the cases are missing")
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			files, _ := filepath.Glob(dir + "/*.koir.json")
			var inputs []Input
			for _, f := range files {
				inputs = append(inputs, input(f))
			}
			run := Analyze(inputs)
			var got []string
			for i, f := range run.Files {
				if f.Err != nil {
					t.Fatal(f.Err)
				}
				name := filepath.Base(files[i])
				if of := strings.TrimSuffix(name, ".koir.json"); strings.HasSuffix(of, ".c") || strings.HasSuffix(of, ".cpp") {
					name = of
				}
				for _, d := range f.Findings {
					got = append(got, name+": "+d.Code+"@"+strconv.Itoa(d.Line))
				}
			}
			want := lines(t, dir+"/expect")
			compare(t, got, want)
			if c := run.Coverage(); len(want) == 0 && (c.Green != c.Functions || c.Functions == 0) {
				t.Errorf("%d of %d functions are green", c.Green, c.Functions)
			}
		})
	}
}
