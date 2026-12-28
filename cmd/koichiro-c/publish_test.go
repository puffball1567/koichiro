package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/clang"
)

// vendor makes a small library in a new directory, which becomes the working directory.
func vendor(t *testing.T) {
	t.Helper()
	if err := clang.Load(); err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Chdir(t.TempDir())
	for name, text := range map[string]string{
		"vendor.h": "// @frees(p)\nvoid vendor_drop(char *p);\n",
		"in.h":     "// @frees(gone)\nvoid secret_drop(char *gone);\n",
		"a.c":      "#include \"vendor.h\"\n#include \"in.h\"\nvoid vendor_drop(char *p) { secret_drop(p); }\n",
		"b.c":      "#include <stdlib.h>\n#include \"in.h\"\nvoid secret_drop(char *gone) { free(gone); }\n",
		"one.c":    "#include <stdlib.h>\n#include \"vendor.h\"\nstatic void secret_drop(char *gone) { free(gone); }\nvoid vendor_drop(char *p) { free(p); if (0) secret_drop(0); }\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func command(args ...string) (status int, out, err string) {
	var stdout, stderr bytes.Buffer
	status = run(args, &stdout, &stderr)
	return status, stdout.String(), stderr.String()
}

func TestPublishOne(t *testing.T) {
	vendor(t)
	status, out, err := command("--emit=publish", "--public=vendor.h", "--names=map.json", "-o", "vendor-1.2.koir.json", "one.c")
	if status != 0 || out != "" || err != "" {
		t.Fatalf("status %d, %q, %q", status, out, err)
	}
	text, _ := os.ReadFile("vendor-1.2.koir.json")
	if !strings.Contains(string(text), `"vendor_drop"`) || strings.Contains(string(text), "secret") || strings.Contains(string(text), "one.c") {
		t.Errorf("%s", text)
	}
	if !strings.Contains(string(text), ".vendor-1_2\"") {
		t.Error("the symbols of functions do not have the name of the output")
	}
	info, e := os.Stat("map.json")
	if e != nil {
		t.Fatal(e)
	}
	if info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read the map: %v", info.Mode())
	}
	var names struct{ Symbols, Sources map[string]string }
	data, _ := os.ReadFile("map.json")
	if e := json.Unmarshal(data, &names); e != nil {
		t.Fatal(e)
	}
	found := false
	for _, original := range names.Symbols {
		found = found || original == "secret_drop"
	}
	if !found || names.Sources["vendor-1.2.koir.json"] != "one.c" {
		t.Errorf("the map: %s", data)
	}
	if status, _, err := command("--emit=publish", "--public=vendor.h", "-o", "x.koir.json", "one.c"); status != 0 || !strings.Contains(err, "--names=FILE") {
		t.Errorf("without a map: %d, %q", status, err)
	}
}

func TestPublishSeveral(t *testing.T) {
	vendor(t)
	args := []string{"--emit=publish", "--public=vendor.h", "--names=map.json", "-o", "out", "a.c", "b.c"}
	for range 2 { // the second time over the first result
		if status, _, err := command(args...); status != 0 {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir("out")
	if len(entries) != 2 || entries[0].Name() != "1.koir.json" || entries[1].Name() != "2.koir.json" {
		t.Errorf("the directory: %v", entries)
	}
	if err := os.WriteFile("out/3.koir.json", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _, err := command(args...); status != 2 || !strings.Contains(err, "3.koir.json") {
		t.Errorf("a file of another run: %d, %q", status, err)
	}
}

func TestPublishRefuses(t *testing.T) {
	vendor(t)
	if err := os.Symlink("one.c", "link.koir.json"); err != nil && os.PathSeparator == '/' {
		t.Fatal(err)
	}
	before := listing(t)
	for _, c := range []struct{ args, says string }{
		{"--public=vendor.h one.c", "--emit=publish"},
		{"--names=m one.c", "--emit=publish"},
		{"--emit=other one.c", "'other'"},
		{"--emit=publish --public=vendor.h -o x.koir.json", "usage"},
		{"--emit=publish --public=vendor.h one.c", "needs -o"},
		{"--emit=publish -o x.koir.json one.c", "--public"},
		{"--emit=publish --effects --public=vendor.h -o x.koir.json one.c", "--effects"},
		{"--emit=publish --public=vendor.h -o x.json one.c", ".koir.json"},
		{"--emit=publish --public=vendor.h -o x.koir.json a.c b.c", "directory"},
		{"--emit=publish --public=vendor.h -o x.koir.json --names=x.koir.json one.c", "same file"},
		{"--emit=publish --public=vendor.h -o x.koir.json --names=./y/../x.koir.json one.c", "same file"},
		{"--emit=publish --public=vendor.h -o out --names=out/map.json a.c b.c", "handed out"},
		{"--emit=publish --public=vendor.h -o x.koir.json --names=one.c one.c", "one.c"},
		{"--emit=publish --public=vendor.h -o x.koir.json --names=vendor.h one.c", "vendor.h"},
		{"--emit=publish --public=vendor.h -o link.koir.json one.c", "written over"},
		{"--emit=publish --public=vendor.h -o x.koir.json --names=m a.c", "'secret_drop'"},
	} {
		if c.says == "written over" && os.PathSeparator != '/' {
			continue
		}
		if status, out, err := command(strings.Fields(c.args)...); status != 2 || out != "" || !strings.Contains(err, c.says) {
			t.Errorf("%s: status %d, %q, %q", c.args, status, out, err)
		}
	}
	if after := listing(t); after != before {
		t.Errorf("a refused run left files: %s, before %s", after, before)
	}
}

func listing(t *testing.T) string {
	names, err := filepath.Glob("*")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, " ")
}

// What is written without the mode is the same with and without naming it.
func TestEmitFull(t *testing.T) {
	vendor(t)
	for _, effects := range [][]string{nil, {"--effects"}} {
		_, plain, _ := command(append(effects, "one.c")...)
		status, named, _ := command(append(effects, "--emit=full", "one.c")...)
		if status != 0 || plain == "" || plain != named {
			t.Errorf("%v: %d, %q, %q", effects, status, plain, named)
		}
	}
}
