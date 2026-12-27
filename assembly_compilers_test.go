//go:build asmcompilers

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What the files hold is accepted by the compilers for the target, down to the instructions. The result
// depends on the compilers, so this runs only on request, on x86-64 Linux with clang and gcc:
//
//	go test -tags asmcompilers -run TestAssemblyCompiles .
func TestAssemblyCompiles(t *testing.T) {
	for _, file := range assemblyFiles(t) {
		args := append(compilerArgs(t, file), "-w", "-c", "-o", os.DevNull, file)
		compilers := []string{"clang"}
		if isRead(file) && !strings.Contains(file, "blocks") {
			compilers = append(compilers, "gcc")
		}
		for _, compiler := range compilers {
			with := args
			if compiler == "gcc" {
				with = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "--target=") })
			}
			if out, err := exec.Command(compiler, with...).CombinedOutput(); err != nil {
				t.Errorf("%s: %s: %v\n%s", compiler, filepath.Base(file), err, out)
			}
		}
	}
}
