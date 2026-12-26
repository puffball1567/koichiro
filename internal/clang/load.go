package clang

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// LibclangEnv names the variable that holds the path of the libclang to use.
const LibclangEnv = "KOICHIRO_LIBCLANG"

// libclangBuild is a path, or several separated by |, set when the program is linked.
var libclangBuild string

func libclangCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		c := []string{"libclang.dll"}
		for _, v := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
			if base := os.Getenv(v); base != "" {
				c = append(c, filepath.Join(base, "LLVM", "bin", "libclang.dll"))
			}
		}
		return c
	case "darwin":
		return []string{"libclang.dylib",
			"/opt/homebrew/opt/llvm/lib/libclang.dylib",
			"/usr/local/opt/llvm/lib/libclang.dylib",
			"/Library/Developer/CommandLineTools/usr/lib/libclang.dylib",
			"/Applications/Xcode.app/Contents/Developer/Toolchains/XcodeDefault.xctoolchain" +
				"/usr/lib/libclang.dylib"}
	}
	c := []string{"libclang.so", "libclang.so.1"}
	for _, v := range []string{"20", "19", "18", "17", "16", "15", "14", "13"} {
		c = append(c, "libclang-"+v+".so", "libclang-"+v+".so.1")
	}
	return c
}

// Load loads libclang. It has to succeed before any other function of the package is called.
func Load() error {
	if loaded() {
		return nil
	}
	named := os.Getenv(LibclangEnv)
	var tried []string
	switch {
	case named != "":
		tried = []string{named}
	case libclangBuild != "":
		for _, p := range strings.Split(strings.Trim(libclangBuild, "()"), "|") {
			if p != "" {
				tried = append(tried, p)
			}
		}
	default:
		tried = libclangCandidates()
	}
	for _, candidate := range tried {
		ok, missing := open(candidate)
		if missing != "" {
			return fmt.Errorf("could not import: %s", missing)
		}
		if ok {
			return nil
		}
	}
	hint := "  Install libclang (see the README, \"Installing libclang per OS\"), or set " +
		LibclangEnv + " to the path of the libclang shared library."
	if named != "" {
		hint = "  " + LibclangEnv + " is set to '" + named + "': it must be the path of " +
			"the libclang shared library itself."
	}
	return fmt.Errorf("koichiro: could not load libclang. Tried: %s\n%s", strings.Join(tried, ", "), hint)
}

// ClangResourceDir is the directory with the headers of the compiler that belongs to the loaded
// libclang; empty where there is none or more than one.
func ClangResourceDir() string {
	file := LibclangFile()
	if file == "" {
		return ""
	}
	dirs := []string{filepath.Dir(file)}
	if real, err := filepath.EvalSymlinks(file); err == nil && filepath.Dir(real) != dirs[0] {
		dirs = append(dirs, filepath.Dir(real))
	}
	for _, dir := range dirs {
		var found []string
		up := filepath.Dir(dir)
		for _, base := range []string{filepath.Join(dir, "clang"), filepath.Join(up, "lib", "clang"),
			filepath.Join(up, "lib64", "clang")} {
			entries, err := os.ReadDir(base)
			if err != nil {
				continue
			}
			for _, e := range entries {
				path := filepath.Join(base, e.Name())
				header, err := os.Stat(filepath.Join(path, "include", "stddef.h"))
				if err == nil && !header.IsDir() && !slices.Contains(found, path) {
					found = append(found, path)
				}
			}
			if len(found) > 0 {
				break
			}
		}
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 1 {
			return ""
		}
	}
	return ""
}
