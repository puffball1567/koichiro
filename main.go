// Command koichiro checks programs for memory-safety defects: descriptions, and C and C++ files, which
// the program koichiro-c describes.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/frontend"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/report"
	"github.com/puffball1567/koichiro/internal/safety"
)

// The exit status.
const (
	clean    = 0
	findings = 1
	refused  = 2 // wrong usage, or something that was not analysed
)

const usage = `usage: koichiro [--format=text|json|sarif] [--compile-commands=PATH] [--project[=PATH]] [--baseline=PATH | --write-baseline=PATH] [--emit-contracts] <file> [more...] [-- <clang args>]
       koichiro [--format=text|json] --safety=project.json
       koichiro mcp
       koichiro strip [--dry-run] [--stdout] [--recursive] <file|dir> ...
       koichiro --version`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" { // its answers are not collected: a client waits for each
		if err := serveMCP(os.Args[2:], os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintf(os.Stderr, "koichiro: %v\n", err)
			os.Exit(refused)
		}
		return
	}
	out := bufio.NewWriter(os.Stdout)
	status, err := run(os.Args[1:], out, os.Stderr)
	if err == nil {
		err = out.Flush()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "koichiro: %v\n", err)
		status = refused
	}
	os.Exit(status)
}

type options struct {
	format                  string
	baseline, writeBaseline string
	emitContracts           bool
	safety                  []string // the paths given with --safety
	database                string   // the compilation database to use for every file
	project                 bool     // check the files of a compilation database: projectDatabase, or the one found
	projectDatabase         string
	dump                    bool
	clangArgs               []string
	unknown                 string // the first of clangArgs that looks like an option of koichiro
	files                   []string
}

func parse(args []string) (options, error) {
	o := options{format: "text"}
	for i, arg := range args {
		name, value, _ := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			o.clangArgs = append(o.clangArgs, args[i+1:]...)
			return o, nil
		case strings.HasPrefix(arg, "--format="):
			if value != "text" && value != "json" && value != "sarif" {
				return o, errors.New("unknown --format (use text|json|sarif)")
			}
			o.format = value
		case strings.HasPrefix(arg, "--baseline="):
			o.baseline = value
		case strings.HasPrefix(arg, "--write-baseline="):
			o.writeBaseline = value
		case strings.HasPrefix(arg, "--safety="):
			o.safety = append(o.safety, value)
		case arg == "--emit-contracts":
			o.emitContracts = true
		case strings.HasPrefix(arg, "--compile-commands="):
			o.database = value
		case arg == "--project":
			o.project = true
		case strings.HasPrefix(arg, "--project="):
			o.project, o.projectDatabase = true, value
		case arg == "--dump-ir":
			o.dump = true
		case strings.HasPrefix(arg, "-"):
			if o.unknown == "" && strings.HasPrefix(arg, "--") {
				o.unknown = name
			}
			o.clangArgs = append(o.clangArgs, arg)
		default:
			o.files = append(o.files, arg)
		}
	}
	return o, nil
}

func run(args []string, out, errOut io.Writer) (int, error) {
	if len(args) == 1 && args[0] == "--version" {
		// clang decides which C and C++ can be read, so its version is a part of the answer
		if clang, err := frontend.ClangVersion(); err == nil {
			fmt.Fprintf(out, "koichiro %s (%s)\n", report.Version, clang)
		} else {
			fmt.Fprintln(out, "koichiro", report.Version)
		}
		return clean, nil
	}
	if len(args) > 0 && args[0] == "strip" {
		if err := stripFiles(args[1:], out); err != nil {
			return refused, err
		}
		return clean, nil
	}
	o, err := parse(args)
	if err != nil {
		return refused, err
	}
	if o.safety != nil {
		return checkSafety(o, out, errOut)
	}
	c := &compilation{database: o.database, extra: o.clangArgs}
	if o.project {
		if o.files, err = projectFiles(&o, c); err != nil {
			return refused, err
		}
	}
	if o.baseline != "" && o.writeBaseline != "" {
		return refused, errors.New("use --baseline to compare with a record or --write-baseline to make one, not both")
	}
	if len(o.files) == 0 {
		return refused, errors.New("no files given\n" + usage)
	}
	if len(o.clangArgs) > 0 && !slices.ContainsFunc(o.files, report.IsCSource) {
		if o.unknown != "" {
			return refused, fmt.Errorf("unknown option '%s'\n%s", o.unknown, usage)
		}
		return refused, fmt.Errorf("'%s' is for the compiler, and no C or C++ file is given", o.clangArgs[0])
	}
	if o.dump {
		if err := dump(o.files, c, out); err != nil {
			return refused, err
		}
		return clean, nil
	}
	inputs, err := load(o.files, c)
	if err != nil {
		return refused, err
	}
	return analyze(o, inputs, out, errOut)
}

// safetyUsage is what a program that reads JSON gets for a wrong use of --safety.
const safetyUsage = `{
  "schemaVersion": 1,
  "kind": "safety-result",
  "phase": "source",
  "status": "unverified",
  "accepted": false,
  "findings": [
    {
      "code": "SAFETY_INPUT_ERROR",
      "message": "provide exactly one nonempty --safety=PATH, using sources and clangArgs from that project"
    }
  ]
}`

func checkSafety(o options, out, errOut io.Writer) (int, error) {
	if len(o.safety) == 1 && o.safety[0] != "" && len(o.files) == 0 && len(o.clangArgs) == 0 &&
		o.database == "" && !o.project && !o.dump && !o.emitContracts && o.baseline == "" && o.writeBaseline == "" && o.format != "sarif" {
		return safety.Run(o.safety[0], o.format, out, errOut), nil
	}
	if o.format != "json" {
		return refused, errors.New("--safety cannot be combined with other input modes")
	}
	fmt.Fprintln(out, safetyUsage)
	return refused, nil
}

func read(path string) engine.Input {
	in := engine.Input{Path: path}
	if !strings.HasSuffix(strings.ToLower(path), ".koir.json") {
		in.Err = errors.New("neither C or C++ source nor a description (*.koir.json)")
		return in
	}
	f, err := os.Open(path)
	if err != nil {
		in.Err = errors.New("cannot read " + path)
		return in
	}
	defer f.Close()
	in.Description, in.Err = koir.Read(f)
	return in
}

func analyze(o options, inputs []engine.Input, out, errOut io.Writer) (int, error) {
	result := engine.Analyze(inputs)
	var failed error
	for _, f := range result.Files {
		if f.Err != nil {
			failed = fmt.Errorf("%s: %w", f.Path, f.Err)
			break
		}
	}
	if o.emitContracts {
		if err := report.Contracts(out, result); err != nil || failed == nil {
			return clean, err
		}
		fmt.Fprintln(errOut, failed)
		return refused, nil
	}
	var base *report.Baseline
	if o.baseline != "" {
		var err error
		if base, err = report.ReadBaseline(o.baseline, result); err != nil {
			return refused, fmt.Errorf("cannot read the baseline %s: %w", o.baseline, err)
		}
	}
	var err error
	switch o.format {
	case "json":
		err = report.JSON(out, result, base)
	case "sarif":
		err = report.SARIF(out, result, base)
	default:
		err = report.Text(out, errOut, result, base)
	}
	if err != nil || failed != nil {
		return refused, err
	}
	if o.writeBaseline != "" {
		n, err := report.WriteBaseline(o.writeBaseline, result)
		if err != nil {
			return refused, fmt.Errorf("cannot write the baseline %s: %w", o.writeBaseline, err)
		}
		fmt.Fprintf(errOut, "koichiro: recorded %d finding(s) in %s\n", n, o.writeBaseline)
		return clean, nil
	}
	if report.Issues(result, base) > 0 {
		return findings, nil
	}
	return clean, nil
}
