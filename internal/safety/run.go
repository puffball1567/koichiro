// Package safety is the configured checks: whether functions keep to the effects, contexts,
// protocols and limits that a project's JSON files ask for. It reads facts about functions, not
// source text. Whatever the facts leave open is reported as unverified, never as verified.
package safety

import (
	"crypto/sha1"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/puffball1567/koichiro/internal/report"
)

// Version is the version of the tool that a report names.
const Version = report.Version

const (
	accepted = 0
	rejected = 1
	refused  = 2
)

// refusal ends a run whose input cannot be checked. It is thrown by fail and caught by Run.
type refusal struct{ message string }

func fail(parts ...any) {
	var b strings.Builder
	for _, p := range parts {
		fmt.Fprint(&b, p)
	}
	panic(refusal{b.String()})
}

// Run checks the project described by the file at path and writes the result to stdout, as JSON if
// format is "json". It returns the exit status: 0 if the project's requirements are met, 1 if not,
// 2 if the input was refused.
func Run(path, format string, stdout, stderr io.Writer) int {
	asJSON := format == "json"
	report, message := run(path)
	if message != "" {
		if asJSON {
			writeJSON(stdout, obj("schemaVersion", 1, "kind", "safety-result", "phase", "source",
				"status", "unverified", "accepted", false,
				"findings", []object{obj("code", "SAFETY_INPUT_ERROR", "message", message)}))
		} else {
			fmt.Fprintf(stderr, "koichiro: %s [SAFETY_INPUT_ERROR]\n", message)
		}
		return refused
	}
	if asJSON {
		writeJSON(stdout, report)
	} else {
		fmt.Fprintf(stdout, "koichiro source effects: %v (accepted: %v)\n",
			report.get("status"), report.get("accepted"))
		for _, f := range report.get("findings").([]object) {
			fmt.Fprintf(stdout, "%v:%v: %v [%v]\n",
				f.get("file"), f.get("line"), f.get("message"), f.get("code"))
		}
	}
	if report.get("accepted") == true {
		return accepted
	}
	return rejected
}

func run(path string) (report object, message string) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case refusal:
			message = r.message
		default:
			panic(r)
		}
	}()
	return newChecker(loadConfig(path)).check(), ""
}

func workingDirectory() string {
	dir, err := os.Getwd()
	if err != nil {
		fail("the working directory is not known: ", err)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return dir
}

func digest(data []byte) string { return fmt.Sprintf("%X", sha1.Sum(data)) }

// readFile reads a file, or refuses the run naming it.
func readFile(name string) []byte {
	data, err := os.ReadFile(name)
	if err != nil {
		fail(name, ": cannot open: ", name)
	}
	return data
}
