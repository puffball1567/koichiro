//go:build asmwire

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/clang"
)

func init() { frontEndTags = []string{"-tags", "asmwire"} }

func needAssembly(t *testing.T) {
	if err := clang.Load(); err != nil {
		t.Skip(err)
	}
	if err := buildFrontEnd(); err != nil {
		t.Fatal(err)
	}
}

type asmFinding struct {
	Code, Message, Severity string
	Line                    int
}

type asmReport struct {
	Findings []asmFinding
	Coverage struct{ Functions, NothingLeftUnchecked int }
}

func checkAssembly(t *testing.T, file string) asmReport {
	t.Helper()
	out, code := koichiro(append([]string{"--format=json", file, "--"}, compilerArgs(t, file)...)...)
	var r asmReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err, out)
	}
	if code > 1 || (code == 1) != (len(r.Findings) > 0) || r.Coverage.Functions == 0 {
		t.Fatalf("%s: exit code %d with %d findings in %d functions", file, code, len(r.Findings), r.Coverage.Functions)
	}
	return r
}

func assemblyFiles(t *testing.T) []string {
	return append(glob(t, "testdata/assembly/*.c"), glob(t, "testdata/assembly/*.cpp")...)
}

// isRead reports whether the instructions of a file can be read by this build.
func isRead(t *testing.T, file string) bool {
	if !strings.HasPrefix(filepath.Base(file), "arm64") {
		return true
	}
	probe := filepath.Join(t.TempDir(), "a.c")
	if err := os.WriteFile(probe, []byte("//ARGS --target=aarch64-linux-gnu\nvoid f(void) { __asm__ volatile(\"yield\"); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return len(checkAssembly(t, probe).Findings) == 0
}

var (
	asmFunction = regexp.MustCompile(`(?m)^(?:[^\s/#{}].*?|  (?:int|void|~).*?)\b((?:good|bad)_\w+)\(.*\{`)
	asmExpect   = regexp.MustCompile(`//EXPECT (\w+)([^/\n]*)`)
)

// Each finding is where the file expects it and names what it expects, there is no other, no function
// with a refused statement counts as checked in full, and each bad case has a twin that is accepted.
func TestAssembly(t *testing.T) {
	needAssembly(t)
	for _, file := range assemblyFiles(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			if !isRead(t, file) {
				t.Skip("the instructions of the target cannot be read yet")
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			report := checkAssembly(t, file)
			rest := slices.Clone(report.Findings)
			reported := map[int]bool{}
			for i, line := range strings.Split(text, "\n") {
				for _, want := range asmExpect.FindAllStringSubmatch(line, -1) {
					reported[i+1] = true
					names := strings.TrimSpace(want[2])
					n := slices.IndexFunc(rest, func(f asmFinding) bool {
						return f.Line == i+1 && f.Code == want[1] && names != "" && strings.Contains(f.Message, names)
					})
					if n < 0 {
						t.Errorf("%d: no %s with the text %q", i+1, want[1], names)
						continue
					}
					rest = slices.Delete(rest, n, n+1)
				}
			}
			for _, f := range rest {
				t.Errorf("%d: %s is not expected: %s", f.Line, f.Code, f.Message)
			}
			// the functions with something refused
			at := asmFunction.FindAllStringSubmatchIndex(text, -1)
			names, refused := map[string]bool{}, map[int]bool{}
			for i, m := range at {
				name, end := text[m[2]:m[3]], len(text)
				if i+1 < len(at) {
					end = at[i+1][0]
				}
				if names[name] {
					t.Errorf("%s is there twice", name)
				}
				names[name] = true
				first, last := 1+strings.Count(text[:m[0]], "\n"), 1+strings.Count(text[:end], "\n")
				bad := false
				for line := range reported {
					bad = bad || line >= first && line < last || line == first
				}
				if bad != strings.HasPrefix(name, "bad_") {
					t.Errorf("what is expected in %s does not fit its name", name)
				}
				for _, f := range report.Findings {
					if f.Line >= first && (f.Line < last || f.Line == first) && slices.Contains([]string{"UNSUPPORTED_CONSTRUCT",
						"ASM_UNDECLARED_CLOBBER", "ASM_EARLY_CLOBBER"}, f.Code) {
						refused[first] = true
					}
				}
			}
			for name := range names {
				twin := strings.Replace(name, "bad_", "good_", 1)
				for !names[twin] && strings.Count(twin, "_") > 1 {
					twin = twin[:strings.LastIndexByte(twin, '_')]
				}
				if !names[twin] {
					t.Errorf("%s has no twin that is accepted", name)
				}
			}
			if c := report.Coverage; c.NothingLeftUnchecked > c.Functions-len(refused) {
				t.Errorf("%d of %d functions have nothing left unchecked, but in %d a statement is refused",
					c.NothingLeftUnchecked, c.Functions, len(refused))
			}
		})
	}
}

// What the files hold is accepted by the compilers for the target, down to the instructions.
func TestAssemblyCompiles(t *testing.T) {
	for _, file := range assemblyFiles(t) {
		args := append(compilerArgs(t, file), "-w", "-c", "-o", os.DevNull, file)
		compilers := []string{"clang-14"}
		if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && strings.HasPrefix(filepath.Base(file), "x86") &&
			!strings.Contains(file, "blocks") || strings.Contains(file, "refusals") {
			compilers = append(compilers, "gcc")
		}
		for _, compiler := range compilers {
			if _, err := exec.LookPath(compiler); err != nil {
				t.Logf("%s is not installed", compiler)
				continue
			}
			with := args
			if compiler == "gcc" {
				with = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "--target=") })
			}
			if out, err := exec.Command(compiler, with...).CombinedOutput(); err != nil {
				t.Errorf("%s: %s: %v\n%s", compiler, file, err, out)
			}
		}
	}
}

// A mistake put into an accepted function is reported in that function.
func TestAssemblyMutations(t *testing.T) {
	needAssembly(t)
	clobbers := regexp.MustCompile(`: *((?:"\w+"(?:,\s*)?)+)(?:\)| :)`)
	quoted := regexp.MustCompile(`"(\w+)"`)
	statement := regexp.MustCompile(`(?m)^.*\b(?:__asm__|asm|STORE)\b[^;]*?\((?:[^"]|"[^"]*")*?\);`)
	release := regexp.MustCompile(`(?m)^  (?:free\(p\)|delete p);.*\n`)
	output := regexp.MustCompile(`: "\+(\w)"\((\w+)\)(\)| : : | : )`)
	size := regexp.MustCompile(`"(mov|add)[bwlq] \$`)
	made := map[string]int{}
	for _, file := range assemblyFiles(t) {
		if strings.Contains(file, "blocks") || strings.Contains(file, "refusals") || !isRead(t, file) {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		at := asmFunction.FindAllStringSubmatchIndex(text, -1)
		try := func(kind, name string, from, to int, body string) {
			made[kind]++
			mutant := filepath.Join(t.TempDir(), filepath.Base(file))
			if err := os.WriteFile(mutant, []byte(text[:from]+body+text[to:]), 0o644); err != nil {
				t.Fatal(err)
			}
			first := 1 + strings.Count(text[:from], "\n")
			last := first + strings.Count(body, "\n")
			var got []string
			for _, f := range checkAssembly(t, mutant).Findings {
				if f.Line >= first && f.Line <= last && f.Severity == "error" {
					got = append(got, f.Code)
				}
			}
			want := map[string][]string{
				"free first": {"USE_AFTER_FREE", "DOUBLE_FREE", "UNSUPPORTED_CONSTRUCT"},
				"clobber":    {"ASM_UNDECLARED_CLOBBER"},
				"output":     {"ASM_UNDECLARED_CLOBBER", "UNSUPPORTED_CONSTRUCT", "USE_OF_UNINITIALIZED"},
				"early":      {"ASM_EARLY_CLOBBER"},
				"size":       {"UNSUPPORTED_CONSTRUCT"},
			}[kind]
			if !slices.ContainsFunc(got, func(code string) bool { return slices.Contains(want, code) }) {
				t.Errorf("%s: %s: %s is not reported, findings %q\n%s", file, name, kind, got, body)
			}
		}
		for i, m := range at {
			name, end := text[m[2]:m[3]], len(text)
			if i+1 < len(at) {
				end = at[i+1][0]
			}
			if !strings.HasPrefix(name, "good_") {
				continue
			}
			body := text[m[0]:end]
			s := statement.FindStringIndex(body)
			if s == nil {
				continue
			}
			asmText := body[s[0]:s[1]]
			var spare []string // what the statement would do without as well
			if _, words, ok := strings.Cut(strings.SplitN(body, "\n", 2)[0], "//SPARE "); ok {
				spare = strings.Fields(words)
			}
			put := func(kind, with string) { try(kind, name, m[0], end, body[:s[0]]+with+body[s[1]:]) }

			if free := release.FindStringIndex(body); free != nil && !slices.Contains(spare, "free") && free[0] > s[0] && !strings.Contains(asmText, "goto") && strings.Contains(asmText, "p)") {
				moved := body[:s[0]] + body[free[0]:free[1]] + body[s[0]:free[0]] + body[free[1]:]
				try("free first", name, m[0], end, moved)
			}
			if c := clobbers.FindStringSubmatchIndex(asmText); c != nil {
				list := asmText[c[2]:c[3]]
				var all []string
				for _, q := range quoted.FindAllStringSubmatch(list, -1) {
					all = append(all, q[1])
				}
				for n, dropped := range all {
					if dropped == "cc" && !strings.Contains(file, "arm64") || slices.Contains(spare, dropped) {
						continue // the compilers add it
					}
					left := slices.Delete(slices.Clone(all), n, n+1)
					with := ""
					if len(left) > 0 {
						with = `"` + strings.Join(left, `", "`) + `"`
					}
					put("clobber", asmText[:c[2]]+with+asmText[c[3]:])
				}
			}
			if strings.Contains(asmText, `"=&`) || strings.Contains(asmText, `"+&`) {
				put("early", strings.NewReplacer(`"=&`, `"=`, `"+&`, `"+`).Replace(asmText))
			}
			if out := output.FindStringSubmatch(asmText); out != nil && !slices.Contains(spare, "output") && (out[1] != "m" || !strings.Contains(asmText, `"memory"`)) {
				input := fmt.Sprintf(`: : "%s"(%s)`, out[1], out[2])
				switch out[3] {
				case ")":
					input += ")"
				case " : : ":
					input += " : "
				default:
					input += ", "
				}
				put("output", strings.Replace(asmText, out[0], input, 1))
			}
			if at := size.FindStringSubmatchIndex(asmText); at != nil && strings.Contains(asmText, "(%0)") {
				put("size", asmText[:at[3]]+asmText[at[3]+1:])
			}
		}
	}
	t.Log(made)
}
