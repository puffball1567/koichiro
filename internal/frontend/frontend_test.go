package frontend

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/report"
)

const says = "KOICHIRO_TEST_FRONT_END_SAYS"

// TestMain lets a copy of the test program stand in for koichiro-c: it prints one line and ends.
func TestMain(m *testing.M) {
	if text, ok := os.LookupEnv(says); ok {
		fmt.Println(text)
		return
	}
	os.Exit(m.Run())
}

// A front end that cannot be used is an error that says so, never a file without findings.
func TestUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	refused := func(name, want string) {
		t.Helper()
		if s, err := start(); s != nil || !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused("absent", "found neither beside koichiro nor on PATH")

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := program
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o700); err != nil {
		t.Fatal(err)
	}
	// One in the working directory is never started, and does not hide the one on PATH.
	t.Chdir(t.TempDir())
	if err := os.WriteFile(name, []byte("not a program"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(says, `{"Version":"0.0.1"}`)
	refused("another version", "is version 0.0.1, and this is koichiro "+report.Version)
	t.Setenv(says, `{"Version":"`+report.Version+`","Err":"no libclang"}`)
	refused("without libclang", "no libclang")
	t.Setenv(says, "not what was agreed")
	refused("another program", "cannot start")
}
