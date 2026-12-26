package compiledb

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDatabase(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, Name)
	text := `[{"directory": "` + filepath.ToSlash(dir) + `", "file": "a.c",
	  "command": "cc -c -O2 '-DNAME=\"a b\"' -I inc -Wall -o a.o a.c"},
	 {"directory": "` + filepath.ToSlash(dir) + `", "file": "b.c", "arguments": ["cc", "-std=c99", "b.c"]},
	 {"directory": "` + filepath.ToSlash(dir) + `", "file": "a.c"}, 3]`
	if err := os.WriteFile(db, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(dir, "a.c"), filepath.Join(dir, "b.c")
	if got := Read(db).Files(); !slices.Equal(got, []string{a, b}) {
		t.Errorf("files: %q", got)
	}
	if got := Read(db).Args(a); !slices.Equal(got, []string{`-DNAME="a b"`, "-I", "inc", "-Wall"}) {
		t.Errorf("a.c: %q", got)
	}
	if got := Read(db).Args(b); !slices.Equal(got, []string{"-std=c99"}) {
		t.Errorf("b.c: %q", got)
	}
	if got := Read(db).Args(filepath.Join(dir, "c.c")); got != nil {
		t.Errorf("c.c: %q", got)
	}
	if got := Find(filepath.Join(dir, "sub", "x.c")); got != db {
		t.Errorf("found %q", got)
	}
}
