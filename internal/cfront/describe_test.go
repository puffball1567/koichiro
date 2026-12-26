package cfront

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/koir"
)

// The effects name system headers and their digests, so only the rest is compared.
func needClang(t *testing.T) {
	t.Helper()
	if err := clang.Load(); err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skip(err)
	}
}

func TestDescribe(t *testing.T) {
	needClang(t)
	t.Chdir("testdata")
	expected, err := filepath.Glob("*.koir.json")
	if err != nil || len(expected) == 0 {
		t.Fatal("no fixtures", err)
	}
	for _, name := range expected {
		t.Run(name, func(t *testing.T) {
			if name == "checks.c.koir.json" && runtime.GOOS == "windows" {
				t.Skip("it needs pthread.h")
			}
			want, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for range 3 { // always the same
				d, err := Describe(strings.TrimSuffix(name, ".koir.json"), nil, Options{})
				if err != nil {
					t.Fatal(err)
				}
				var got, indented bytes.Buffer
				if err := koir.Write(&got, d.Description); err != nil {
					t.Fatal(err)
				}
				if err := json.Indent(&indented, got.Bytes(), "", " "); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(indented.Bytes(), want) {
					t.Fatalf("the description differs; it is now\n%s", indented.Bytes())
				}
			}
		})
	}
}

func TestDescribeRefuses(t *testing.T) {
	needClang(t)
	file := filepath.Join(t.TempDir(), "broken.c")
	if err := os.WriteFile(file, []byte("int f(void) { return undeclared; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Describe(file, nil, Options{})
	if err == nil || !strings.Contains(err.Error(), "produced 1 error diagnostic(s)") {
		t.Fatalf("a file that does not compile: %v", err)
	}
	if _, err := Describe(filepath.Join(t.TempDir(), "missing.c"), nil, Options{}); err == nil {
		t.Fatal("a missing file was described")
	}
}
