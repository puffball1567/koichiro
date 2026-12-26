package safety

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/frontend"
)

// testCase is a project in one file, with what is expected of it.
type testCase struct {
	Project string                     // the name of the file to check
	Files   map[string]json.RawMessage // JSON files by name
	Texts   map[string]string          // other files by name
	Status  int
	Output  []string // the lines of the text report, with paths relative to the project
}

const cases = "../../testdata/safety/*.json"

func eachCase(t *testing.T, check func(t *testing.T, c testCase, project string)) {
	names, err := filepath.Glob(cases)
	if err != nil || len(names) == 0 {
		t.Fatalf("no cases in %s: %v", cases, err)
	}
	for _, name := range names {
		t.Run(strings.TrimSuffix(filepath.Base(name), ".json"), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			var c testCase
			if err := json.Unmarshal(data, &c); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, text := range c.Files {
				write(t, filepath.Join(dir, name), text)
			}
			for name, text := range c.Texts {
				write(t, filepath.Join(dir, name), []byte(text))
			}
			check(t, c, filepath.Join(dir, c.Project))
		})
	}
}

func write(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCases(t *testing.T) {
	eachCase(t, func(t *testing.T, c testCase, project string) {
		var stdout, stderr bytes.Buffer
		status := Run(project, "text", &stdout, &stderr)
		if status != c.Status {
			t.Errorf("status %d, want %d", status, c.Status)
		}
		text := strings.ReplaceAll(stdout.String()+stderr.String(), filepath.Dir(project)+string(filepath.Separator), "")
		if want := strings.Join(c.Output, "\n") + "\n"; text != want {
			t.Errorf("got\n%swant\n%s", text, want)
		}
	})
}

const minimal = `"schemaVersion":1,"kind":"project","id":"p"`

// malformed are project files that are refused, with the end of the message.
var malformed = []struct{ project, message string }{
	{``, "byte 0: expected value"},
	{`[]`, "expected object"},
	{`{"id":"a","id":"b"}`, "byte 14: duplicate key 'id'"},
	{`{"id":"a",}`, "byte 10: expected JSON string"},
	{`{"id":"a"} x`, "byte 11: trailing input"},
	{`{"id":01}`, "byte 7: expected ',' or '}'"},
	{`{"id":1.}`, "byte 8: invalid fraction"},
	{`{"id":"\ud800"}`, "byte 14: invalid string"},
	{`{"id":"\x"}`, "byte 9: invalid escape"},
	{"{\"id\":\"\n\"}", "byte 8: control character in string"},
	{"{\"id\":\"\xff\"}", "invalid UTF-8"},
	{`{"id":` + strings.Repeat("[", 80), "byte 70: configuration nesting exceeds 64"},
	{`{"schemaVersion":2}`, "unsupported schemaVersion"},
	{`{"schemaVersion":1,"kind":"contracts"}`, "expected kind 'project'"},
	{`{"schemaVersion":1,"kind":"project","id":" "}`, "'id' must be a nonempty string"},
	{`{` + minimal + `}`, "sources must be nonempty"},
	{`{` + minimal + `,"extra":1}`, "unknown key 'extra'"},
	{`{` + minimal + `,"extends":["project.json"]}`, "cyclic extends"},
	{`{` + minimal + `,"sources":["a","a"]}`, "duplicate 'a'"},
	{`{` + minimal + `,"profiles":{"q":{}}}`, "profile must require effects, protocols or a context"},
	{`{` + minimal + `,"profiles":{"q":{"forbid":["sleep"]}}}`, "unknown effect 'sleep'"},
	{`{` + minimal + `,"profiles":{"q":{"memoryAccess":false}}}`,
		"memoryAccess must be true; requirements cannot be disabled"},
	{`{` + minimal + `,"sources":["a.txt"]}`,
		"a.txt: safety checks require a C/C++ translation unit or a description (.koir.json)"},
}

func TestMalformed(t *testing.T) {
	for _, m := range malformed {
		project := filepath.Join(t.TempDir(), "project.json")
		write(t, project, []byte(m.project))
		var stdout, stderr bytes.Buffer
		status := Run(project, "text", &stdout, &stderr)
		if want := m.message + " [SAFETY_INPUT_ERROR]\n"; status != refused || stdout.Len() > 0 ||
			!strings.HasSuffix(stderr.String(), want) {
			t.Errorf("%.60q: status %d, %q, want %q", m.project, status, stderr.String(), want)
		}
	}
}

// TestMain builds the C/C++ front end, which is looked for on PATH. Without it the tests that read C
// are skipped.
func TestMain(m *testing.M) {
	if os.Getenv(withoutFrontEnd) != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "koichiro-c-")
	if err != nil {
		panic(err)
	}
	build := exec.Command("go", "build", "-o", dir, "../../cmd/koichiro-c")
	if text, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "koichiro-c was not built: %v\n%s", err, text)
	}
	os.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
	status := m.Run()
	os.RemoveAll(dir)
	os.Exit(status)
}

func clangVersion(t *testing.T) string {
	t.Helper()
	version, err := frontend.ClangVersion()
	if err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skip(err)
	}
	return version
}

const withoutFrontEnd = "KOICHIRO_TEST_WITHOUT_FRONT_END"

// A project that needs Clang is refused when there is none; one of descriptions only is checked.
func TestWithoutFrontEnd(t *testing.T) {
	if os.Getenv(withoutFrontEnd) == "" { // a front end that has been started stays, so start anew
		again := exec.Command(os.Args[0], "-test.run=^(TestWithoutFrontEnd|TestCases)$")
		again.Env = append(os.Environ(), withoutFrontEnd+"=1", "PATH="+t.TempDir())
		if text, err := again.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, text)
		}
		return
	}
	for name, edit := range map[string]func(p *cProject){
		"source": func(*cProject) {},
		"pinned": func(p *cProject) { p.pinned = &pin{[]string{}, "..", "any"} },
	} {
		p := newCProject()
		edit(p)
		var stdout, stderr bytes.Buffer
		status := Run(p.write(t), "text", &stdout, &stderr)
		if status != refused || !strings.Contains(stderr.String(), "found neither beside koichiro nor on PATH") {
			t.Errorf("%s: status %d, %s%s", name, status, &stdout, &stderr)
		}
	}
}

// cProject is a project with C sources that uses the contract of a package.
type cProject struct {
	name      string // of the file with the entry
	entry     string
	extra     map[string]string
	arguments []string
	pinned    *pin
}

// pin is how a package says that its contract holds for one way of compiling only.
type pin struct {
	ClangArgs    []string `json:"clangArgs"`
	Directory    string   `json:"directory"`
	ClangVersion string   `json:"clangVersion"`
}

func newCProject() *cProject {
	return &cProject{name: "entry.c", entry: "void external_api(void);\nvoid entry(void) { external_api(); }\n"}
}

func (p *cProject) write(t *testing.T) string {
	dir := t.TempDir()
	sources := []string{p.name}
	write(t, filepath.Join(dir, p.name), []byte(p.entry))
	for name, text := range p.extra {
		sources = append(sources, name)
		write(t, filepath.Join(dir, name), []byte(text))
	}
	object := func(name string, members map[string]any) {
		text, err := json.Marshal(members)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, name), text)
	}
	api := map[string]any{"schemaVersion": 1, "kind": "contracts", "id": "api", "version": "1",
		"functions": []any{map[string]any{"symbol": "c:@F@external_api", "effects": []any{},
			"assumption": "api.behavior"}}}
	if p.pinned != nil {
		api["compilation"] = p.pinned
	}
	if err := os.Mkdir(filepath.Join(dir, "package"), 0o700); err != nil {
		t.Fatal(err)
	}
	object("package/api.json", api)
	project := map[string]any{"schemaVersion": 1, "kind": "project", "id": "p", "sources": sources,
		"contracts": []string{"package/api.json"}, "acceptedAssumptions": []string{"api.behavior"},
		"profiles": map[string]any{"safe": map[string]any{"forbid": []string{"heap_allocate"}}},
		"checks":   []any{map[string]any{"file": p.name, "function": "entry", "profile": "safe"}}}
	if p.arguments != nil {
		project["clangArgs"] = p.arguments
	}
	object("project.json", project)
	return filepath.Join(dir, "project.json")
}

// pin pins what the report of the project says of its first source.
func (p *cProject) pin(t *testing.T, version string) {
	var stdout, stderr bytes.Buffer
	Run(p.write(t), "json", &stdout, &stderr)
	var report struct {
		Compilation []struct{ Arguments []string }
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || len(report.Compilation) == 0 {
		t.Fatalf("no arguments: %v\n%s%s", err, &stdout, &stderr)
	}
	arguments := report.Compilation[0].Arguments
	p.pinned = &pin{arguments[:len(arguments)-1], "..", version} // the last one gives the directory
}

// cProjects are C sources and what is said of them.
var cProjects = []struct {
	name   string
	edit   func(t *testing.T, p *cProject, version string)
	status int
	output string // part of the text report
}{
	{"accepted", func(*testing.T, *cProject, string) {}, accepted, "conditional (accepted: true)"},
	{"forbidden", func(_ *testing.T, p *cProject, _ string) {
		p.entry = "void *malloc(__SIZE_TYPE__);\nvoid *entry(void) { return malloc(8); }\n" +
			"void external_api(void);\nvoid other(void) { external_api(); }\n"
	}, rejected, "entry.c:2: "},
	{"error", func(_ *testing.T, p *cProject, _ string) { p.entry = "void entry(void) { undeclared; }\n" },
		refused, "entry.c produced 1 error diagnostic(s)"},
	{"pinned", func(t *testing.T, p *cProject, version string) {
		p.arguments = []string{"-DMODE=1", "-DMODE=1"}
		p.pin(t, version)
	}, accepted, "conditional (accepted: true)"},
	{"pinned without arguments", func(t *testing.T, p *cProject, version string) {
		p.pin(t, version)
	}, accepted, "conditional (accepted: true)"},
	{"pinned version", func(_ *testing.T, p *cProject, _ string) {
		p.entry = "not C" // the version is compared before a source is read
		p.pinned = &pin{[]string{}, "..", "another compiler"}
	}, refused, "package/api.json: compilation Clang version mismatch"},
	{"pinned arguments", func(t *testing.T, p *cProject, version string) {
		p.arguments = []string{"-DB", "-DA"}
		p.pin(t, version)
		p.arguments = []string{"-DA", "-DB"}
	}, refused, "package/api.json: compilation arguments mismatch for entry.c"},
	{"pinned directory", func(t *testing.T, p *cProject, version string) {
		p.pin(t, version)
		p.pinned.Directory = "."
	}, refused, "package/api.json: compilation arguments mismatch for entry.c"},
	{"pinned, second source", func(t *testing.T, p *cProject, version string) {
		p.pin(t, version)
		p.extra = map[string]string{"extra.cpp": "void helper() {}\n"}
	}, refused, "package/api.json: compilation arguments mismatch for extra.cpp"},
	{"pinned, description", func(_ *testing.T, p *cProject, version string) {
		p.name = "entry.koir.json"
		p.entry = `{"schemaVersion":0,"functions":[],"effects":{"inputs":[{"path":"unit.c",` +
			`"sha1":"0000000000000000000000000000000000000000"}],"functions":[]}}`
		p.pinned = &pin{[]string{}, "..", version}
	}, refused, "entry.koir.json: compilation requirements cannot be established for a described unit"},
}

func TestCSources(t *testing.T) {
	version := clangVersion(t)
	for _, c := range cProjects {
		t.Run(c.name, func(t *testing.T) {
			p := newCProject()
			c.edit(t, p, version)
			project := p.write(t)
			var stdout, stderr bytes.Buffer
			status := Run(project, "text", &stdout, &stderr)
			text := strings.ReplaceAll(stdout.String()+stderr.String(), filepath.Dir(project)+string(filepath.Separator), "")
			if status != c.status || !strings.Contains(filepath.ToSlash(text), c.output) {
				t.Errorf("status %d, want %d with %q, got\n%s", status, c.status, c.output, text)
			}
		})
	}
}

func TestDirectoryOf(t *testing.T) {
	paths := map[string]string{"/a/b.json": "/a", "/b.json": "/", "/a//b.json": "/a/"}
	if runtime.GOOS == "windows" {
		paths = map[string]string{`C:\a\b.json`: `C:\a`, `C:\b.json`: `C:\`, `C:/a/b.json`: `C:/a`, `\\s\d\b.json`: `\\s\d\`}
	}
	for path, want := range paths {
		if got := directoryOf(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}
