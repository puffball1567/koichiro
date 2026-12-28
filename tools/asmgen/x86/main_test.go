package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const xed = "../../../third_party/xed"

func TestTablesAreUpToDate(t *testing.T) {
	d, err := load(xed)
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate(d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../../internal/asm/x86/table/forms.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("internal/asm/x86/table/forms.go is not what the generator writes: run go run ./tools/asmgen/x86")
	}
}

// The data files are the ones of MANIFEST, unmodified, and all of them are read.
func TestManifest(t *testing.T) {
	d, err := load(xed)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(xed, "MANIFEST"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, ok := strings.Cut(string(b), "SHA-256\n")
	if !ok {
		t.Fatal("no list of files")
	}
	listed := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(list), "\n") {
		sum, name, _ := strings.Cut(line, "  ")
		listed[name] = sum
	}
	err = filepath.WalkDir(xed, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		name, _ := filepath.Rel(xed, path)
		name = filepath.ToSlash(name)
		if name == "MANIFEST" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		if listed[name] != hex.EncodeToString(sum[:]) {
			t.Errorf("%s is not the file of MANIFEST", name)
		}
		if name != "LICENSE" && !slices.Contains(d.Files, name) {
			t.Errorf("%s is not read", name)
		}
		delete(listed, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range listed {
		t.Errorf("%s is missing", name)
	}
}

func TestDeletedAndNewerRecords(t *testing.T) {
	d, err := load(xed)
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]map[int]bool{}
	for _, r := range d.Records {
		if slices.Contains([]string{"NOP0F1C", "NOP0F1E", "NOP0F1A", "NOP0F1B", "AMD_LZCNT", "NORM_BSR", "AMD_BSR"}, r.Name) {
			t.Errorf("%s: %s is still there", r.Where, r.Name)
		}
		if versions[r.Class] == nil {
			versions[r.Class] = map[int]bool{}
		}
		versions[r.Class][r.Version] = true
	}
	for class, v := range versions {
		if len(v) != 1 {
			t.Errorf("%s has records of %d versions", class, len(v))
		}
	}
	if !versions["WBINVD"][2] || !versions["TZCNT"][0] && !versions["BSF"][1] {
		t.Errorf("a newer version is not used: WBINVD %v, BSF %v, TZCNT %v", versions["WBINVD"], versions["BSF"], versions["TZCNT"])
	}
}
