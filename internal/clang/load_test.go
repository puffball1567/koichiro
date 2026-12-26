package clang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	named := os.Getenv(LibclangEnv)
	absent := filepath.Join(t.TempDir(), "absent")
	t.Setenv(LibclangEnv, absent)
	if err := Load(); err == nil || !strings.Contains(err.Error(), absent) {
		t.Fatalf("a library that is not there: %v", err)
	}
	t.Setenv(LibclangEnv, named)
	if err := Load(); err != nil {
		if os.Getenv("CI") != "" { // there a test that is left out would look like one that passed
			t.Fatal(err)
		}
		t.Skip(err)
	}
	if v := Clang_getClangVersion(); !strings.Contains(v, "clang version") {
		t.Errorf("version %q", v)
	}
	if dir := ClangResourceDir(); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "include", "stddef.h")); err != nil {
			t.Error(err)
		}
	}
}
