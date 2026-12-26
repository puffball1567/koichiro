// Command execute compares what is claimed of instructions with what the processor does. Each
// instruction runs on its own from many states, and whatever changes, is read or is touched beyond
// the claims is a failure. An instruction that the processor does not have counts as not run.
//
//	go run ./tests/asm/execute              the list of this package, which has wrong claims to find
//	go run ./tests/asm/execute -list table  the instructions of the tables
//	go run ./tests/asm/execute -list all    both, the second where there is a table
//
// It needs clang, and runs the instructions of the machine it is on.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// Case is an instruction and what is claimed of it.
type Case struct {
	Form    asm.Form
	Effects asm.Effects
	// Wrong is the kind of failure that has to be found, for a claim that is wrong on purpose.
	Wrong Kind
}

// source is where the instructions of an architecture come from.
type source struct {
	table   func() asm.Table
	samples func() []asm.Form
}

// tables holds the tables that can be tested with -list table.
var tables = map[asm.Arch]source{}

func hostTarget() (asm.Target, error) {
	arch := map[string]asm.Arch{"amd64": asm.X8664, "arm64": asm.ARM64}[runtime.GOARCH]
	system := map[string]asm.OS{"linux": asm.Linux, "darwin": asm.Darwin, "windows": asm.Windows}[runtime.GOOS]
	if arch == 0 || system == 0 {
		return asm.Target{}, fmt.Errorf("nothing to run on %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return asm.Target{Arch: arch, OS: system}, nil
}

// Status is what became of an instruction.
type Status string

const (
	Agrees       Status = "agrees"
	Fails        Status = "failed"
	NotSupported Status = "not supported" // the processor does not have it
	NotRun       Status = "not run"       // never got to its end, or cannot be set up
	NotAssembled Status = "not assembled" // clang does not know it
	LeftOut      Status = "left out"      // on the list of what is not run, with a reason
	Refused      Status = "refused"       // the table gives no effects
)

var statuses = []Status{Agrees, Fails, NotSupported, NotRun, NotAssembled, LeftOut, Refused}

// Result is an instruction with what was found.
type Result struct {
	Text     string
	Status   Status
	Reason   string    `json:",omitempty"`
	Findings []Finding `json:",omitempty"` // where the claims are wrong
	Notes    []string  `json:",omitempty"` // where they say more than was seen, and the like
	Wrong    Kind      `json:",omitempty"`
	States   int       `json:",omitempty"` // the runs that got to the end
}

// caught says whether the failure that was put into the claim was found.
func (r Result) caught() bool {
	for _, f := range r.Findings {
		if f.Kind == r.Wrong {
			return true
		}
	}
	return false
}

// fromTable asks a table for the effects of its samples.
func fromTable(s source) (cases []Case, refused []Result) {
	table := s.table()
	for _, form := range s.samples() {
		effects, err := table.Effects(form)
		if err != nil {
			refused = append(refused, Result{Text: form.Text, Status: Refused, Reason: err.Error()})
			continue
		}
		cases = append(cases, Case{Form: form, Effects: effects})
	}
	return cases, refused
}

// report writes the numbers and what is wrong, as Markdown.
func report(w io.Writer, title string, results []Result) (failed int) {
	count := map[Status]int{}
	var wrong, caught, notFound int
	var problems, notes []string
	reasons := map[Status]map[string][]string{}
	for _, r := range results {
		if r.Wrong != "" {
			if r.Status != Agrees && r.Status != Fails {
				notFound++
				continue
			}
			wrong++
			if r.caught() {
				caught++
			} else {
				problems = append(problems, fmt.Sprintf("`%s`: a wrong claim was not found (%s)", r.Text, r.Wrong))
			}
			continue
		}
		count[r.Status]++
		for i, f := range r.Findings {
			if i == 6 {
				problems = append(problems, fmt.Sprintf("`%s`: and %d more", r.Text, len(r.Findings)-i))
				break
			}
			problems = append(problems, fmt.Sprintf("`%s`: %s: %s", r.Text, f.Kind, f.Text))
		}
		for _, n := range r.Notes {
			notes = append(notes, fmt.Sprintf("`%s`: %s", r.Text, n))
		}
		if r.Reason != "" {
			if reasons[r.Status] == nil {
				reasons[r.Status] = map[string][]string{}
			}
			reasons[r.Status][r.Reason] = append(reasons[r.Status][r.Reason], r.Text)
		}
	}
	fmt.Fprintf(w, "### %s\n\n| result | instructions |\n| --- | ---: |\n", title)
	for _, s := range statuses {
		fmt.Fprintf(w, "| %s | %d |\n", s, count[s])
	}
	if wrong+notFound > 0 {
		fmt.Fprintf(w, "\nClaims that are wrong on purpose: %d of %d found, %d could not be run.\n", caught, wrong, notFound)
	}
	section(w, "Failures", problems)
	var why []string
	for _, s := range statuses {
		for reason, texts := range reasons[s] {
			example := texts[0]
			if len(texts) > 1 {
				example = fmt.Sprintf("%s` and %d more, such as `%s", texts[0], len(texts)-1, texts[1])
			}
			why = append(why, fmt.Sprintf("%s: %s: `%s`", s, reason, example))
		}
	}
	sort.Strings(why)
	section(w, "Not run", why)
	section(w, "Notes", notes)
	return len(problems)
}

func section(w io.Writer, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	const most = 200
	fmt.Fprintf(w, "\n%s:\n\n", title)
	for i, l := range lines {
		if i == most {
			fmt.Fprintf(w, "- and %d more\n", len(lines)-most)
			break
		}
		fmt.Fprintf(w, "- %s\n", strings.ReplaceAll(l, "\n", " "))
	}
}

func main() {
	list := flag.String("list", "own", "the instructions to run: own, table or all")
	clang := flag.String("clang", "clang", "the compiler")
	summary := flag.String("summary", "", "a file to append the report to, as well as printing it")
	output := flag.String("json", "", "a file for the result of every instruction")
	match := flag.String("match", "", "run only instructions whose text contains this")
	flag.Parse()
	if err := execute(*list, *clang, *summary, *output, *match); err != nil {
		fmt.Fprintln(os.Stderr, "execute:", err)
		os.Exit(1)
	}
}

func execute(list, clang, summary, output, match string) error {
	target, err := hostTarget()
	if err != nil {
		return err
	}
	var text strings.Builder
	var all []Result
	failed := 0
	one := func(name string, cases []Case, results []Result) error {
		if match != "" {
			cases = slices.DeleteFunc(cases, func(c Case) bool { return !strings.Contains(c.Form.Text, match) })
		}
		ran, machine, err := Run(cases, target, clang)
		if err != nil {
			return err
		}
		results = append(results, ran...)
		title := fmt.Sprintf("%s/%s, %s, vectors of %d bits", runtime.GOOS, runtime.GOARCH, name, 8*machine.VectorBytes)
		failed += report(&text, title, results)
		text.WriteString("\n")
		all = append(all, results...)
		if !slices.ContainsFunc(results, func(r Result) bool { return r.Status == Agrees }) {
			return fmt.Errorf("%s: no instruction ran to its end and agreed", name)
		}
		return nil
	}

	table, connected := tables[target.Arch]
	switch {
	case list != "own" && list != "table" && list != "all":
		return fmt.Errorf("unknown list %q", list)
	case list == "table" && !connected:
		return fmt.Errorf("no table to test on %s", runtime.GOARCH)
	}
	if list != "table" {
		err = one("list of the harness", ownCases(target.Arch), nil)
	}
	if list != "own" && err == nil {
		if connected {
			cases, refused := fromTable(table)
			err = one("instruction table", cases, refused)
		} else {
			fmt.Fprintf(&text, "There is no instruction table to test on %s.\n", runtime.GOARCH)
		}
	}

	fmt.Print(text.String())
	if summary != "" {
		if e := appendTo(summary, text.String()); err == nil {
			err = e
		}
	}
	if output != "" {
		if e := writeJSON(output, all); err == nil {
			err = e
		}
	}
	if err == nil && failed > 0 {
		err = fmt.Errorf("%d failures", failed)
	}
	return err
}

func appendTo(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
