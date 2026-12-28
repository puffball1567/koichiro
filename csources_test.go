package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/puffball1567/koichiro/internal/frontend"
)

var buildFrontEnd = sync.OnceValue(func() error {
	dir, err := os.MkdirTemp("", "koichiro-c")
	if err != nil {
		return err
	}
	frontEndDir = dir
	if out, err := exec.Command("go", "build", "-o", dir+string(filepath.Separator), "./cmd/koichiro-c").CombinedOutput(); err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	if err := os.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH")); err != nil {
		return err
	}
	_, err = frontend.ClangVersion()
	return err
})

var frontEndDir string

// asProgram makes the test binary be koichiro, for what runs koichiro as another process.
const asProgram = "KOICHIRO_TEST_AS_PROGRAM"

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) != "" {
		main()
		os.Exit(clean) // the server returns when its input ends
	}
	if os.Getenv(asServer) != "" {
		if err := serveRuns(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(refused)
		}
		return
	}
	status := m.Run()
	if err := writeSummary(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		status = 1
	}
	if frontEndDir != "" {
		os.RemoveAll(frontEndDir)
	}
	os.Exit(status)
}

// needFrontEnd skips a test where the C/C++ front end cannot be built or finds no libclang.
func needFrontEnd(t *testing.T) {
	t.Helper()
	if err := buildFrontEnd(); err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skipf("nothing was tested: %v", err)
	}
}

// Each directory holds the files of one run, C and C++ files with or without descriptions, and in
// expect the findings.
func TestSources(t *testing.T) {
	needFrontEnd(t)
	for _, dir := range glob(t, "testdata/sources/*") {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join(dir, "expect"))
			if err != nil {
				t.Fatal(err)
			}
			out, status := koichiro(append([]string{"--format=json"}, sources(t, dir)...)...)
			var result struct {
				Findings []struct {
					File, Code string
					Line       int
				}
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range result.Findings {
				got = append(got, fmt.Sprintf("%s: %s@%d", filepath.Base(f.File), f.Code, f.Line))
			}
			wanted := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n")
			slices.Sort(got)
			slices.Sort(wanted)
			if !slices.Equal(got, wanted) || status != findings {
				t.Errorf("status %d with the findings %q, want %q", status, got, wanted)
			}
		})
	}
}

func sources(t *testing.T, dir string) []string {
	return slices.DeleteFunc(glob(t, dir+"/*"), func(f string) bool {
		return filepath.Base(f) == "expect" || filepath.Ext(f) == ".h"
	})
}

// A project is what its compilation database lists, with the arguments it gives each file.
func TestProject(t *testing.T) {
	needFrontEnd(t)
	dir := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := write("a.c", "#ifndef NAMED\n#error not named\n#endif\nvoid a(void) {}\n")
	b := write("b.c", "void b(void) {}\n")
	entry := `{"directory": ` + fmt.Sprintf("%q", dir) + `, "file": `
	db := write("compile_commands.json", "["+entry+`"b.c", "arguments": ["cc", "b.c"]},`+entry+`"a.c", "command": "cc -DNAMED a.c"}]`)
	for _, args := range [][]string{{"--project=" + db}, {"--project", a}, {"--project", "--compile-commands=" + db}} {
		out, status := koichiro(args...)
		first, second := strings.Index(out, b+": ok"), strings.Index(out, a+": ok")
		if status != clean || first < 0 || second < first {
			t.Errorf("%q: status %d, printed\n%s", args, status, out)
		}
	}
	if _, status := koichiro(a, "--compile-commands="+write("none.json", "[]")); status != refused {
		t.Errorf("a file that does not compile: status %d", status)
	}
	if _, status := koichiro("--project=" + write("none.json", "[]")); status != refused {
		t.Errorf("a project without files: status %d", status)
	}
}

func TestStrip(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.h")
	const text, stripped = "// @frees(p)\nvoid f(int *p); // releases p\n", "void f(int *p); // releases p\n"
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	holds := func(want string) {
		t.Helper()
		if got, err := os.ReadFile(file); err != nil || string(got) != want {
			t.Errorf("the file holds %q (%v), want %q", got, err, want)
		}
	}
	if out, status := koichiro("strip", "--stdout", file); status != clean || out != stripped {
		t.Errorf("--stdout: status %d, printed %q", status, out)
	}
	if _, status := koichiro("strip", dir); status != refused {
		t.Errorf("a directory without --recursive: status %d", status)
	}
	if out, status := koichiro("strip", "-n", "-r", dir); status != clean || !strings.Contains(out, "would remove 1 annotation(s) in 1 of 1") {
		t.Errorf("--dry-run: status %d, printed %q", status, out)
	}
	holds(text)
	if _, status := koichiro("strip", "-r", dir); status != clean {
		t.Errorf("strip: status %d", status)
	}
	holds(stripped)
}

// compilerArgs are the arguments a source file asks for in a line that starts with //ARGS.
func compilerArgs(t *testing.T, file string) (args []string) {
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(text)) {
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "//ARGS") {
			args = append(args, f[1:]...)
		}
	}
	return args
}
