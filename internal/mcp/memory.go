package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
)

type finding struct {
	File, Code, Severity, Message string
	Line                          int
	CallChain                     []string
}

type axisScope struct {
	Mode      string // file: every function, functions: some, off: none
	Checked   int
	Unchecked []string
}

type fileScope struct {
	File            string
	Functions       int
	Axes            map[string]axisScope
	OwnershipBlocks []struct{}
}

type coverage struct {
	Functions            int
	Checks               map[string]struct{ NotChecked int }
	NothingLeftUnchecked int
	Verified, Adopted    int
	TrustedFrontier      []string
	UnsafeVouches        []struct {
		Function, Code string
		Line           int
	}
}

type memoryResult struct {
	Findings []finding
	Coverage *coverage
	Scope    []fileScope
}

func checkMemory(a *arguments) ([]string, error) {
	var options []string
	if a.CompileCommands != "" {
		options = append(options, "--compile-commands="+a.CompileCommands)
	}
	for _, f := range a.Files {
		if strings.HasPrefix(f, "-") {
			f = "./" + f // else it would be an option
		}
		options = append(options, f)
	}
	if len(a.ClangArgs) > 0 {
		options = append(append(options, "--"), a.ClangArgs...)
	}
	document, err := koichiro(a, fmt.Sprintf("%d file(s)", len(a.Files)), options...)
	if err != nil {
		return nil, err
	}
	var r memoryResult
	if err := parse(document, &r, func() bool { return r.Findings != nil }); err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, document, "", "  "); err != nil {
		return nil, err
	}
	return []string{r.summary(len(a.Files)), fenced(pretty.Bytes())}, nil
}

// labels describe the checks, in the order of engine.AxisNames.
var labels = [...]string{
	"ownership, lifetime and null (`@koichiro`, or a file with no marker)",
	"bounds (`@spatial`)",
	"locks (`@threadsafe`)",
	"initialisation (`@initcheck`)",
	"tagged unions (`@typecheck`)",
	"references into managed storage (`@refcheck`)",
}

const maxNames = 10 // of unchecked functions for a check; the JSON has them all

// summary says what was found and, with or without findings, what the result covers: an agent may
// read nothing else, and "no findings" must not be taken for "safe".
func (r *memoryResult) summary(files int) string {
	var b strings.Builder
	if len(r.Findings) == 0 {
		fmt.Fprintf(&b, "koichiro: no findings in %d file(s) from the checks that ran. This is not a "+
			"statement about anything outside the scope below.\n", files)
	} else {
		count := map[string]int{}
		for _, f := range r.Findings {
			count[f.Severity]++
		}
		fmt.Fprintf(&b, "koichiro: %d error(s), %d warning(s) across %d file(s):\n", count["error"], count["warning"], files)
		for _, f := range r.Findings {
			fmt.Fprintf(&b, "  %s:%d: %s: %s [%s]\n", f.File, f.Line, f.Severity, f.Message, f.Code)
		}
	}
	b.WriteString("\n")
	if len(r.Scope) == 0 {
		b.WriteString("Scope: this koichiro did not report which checks ran. Treat the result as covering only the " +
			"checks and functions you opted into.")
		return b.String()
	}
	b.WriteString("Scope — the result covers only this:\n")
	var off []string
	for i, label := range labels {
		if line := r.axis(engine.AxisNames[i]); line != "" {
			fmt.Fprintf(&b, "  - %s: %s\n", label, line)
		} else {
			off = append(off, label)
		}
	}
	if off != nil {
		fmt.Fprintf(&b, "  - NOT checked anywhere: %s\n", strings.Join(off, "; "))
	}
	blocks := 0
	for _, s := range r.Scope {
		blocks += len(s.OwnershipBlocks)
	}
	if blocks > 0 {
		fmt.Fprintf(&b, "  - ownership is also checked in %d `@koichiro` block(s) inside functions that are "+
			"otherwise unchecked; the rest of those functions is not\n", blocks)
	}
	if r.Coverage != nil {
		r.Coverage.write(&b)
	}
	b.WriteString("  - code the preprocessor excluded under these flags was not analysed")
	return b.String()
}

// axis says where a check ran, and returns "" if it ran nowhere.
func (r *memoryResult) axis(name string) string {
	total, checked, off := 0, 0, 0
	var unchecked []string
	for _, s := range r.Scope {
		a := s.Axes[name]
		total += s.Functions
		checked += a.Checked
		switch a.Mode {
		case "file":
		case "functions":
			for _, n := range a.Unchecked {
				unchecked = append(unchecked, base(s.File)+": "+n)
			}
		default:
			off++
			unchecked = append(unchecked, "all of "+base(s.File))
		}
	}
	if off == len(r.Scope) {
		return ""
	}
	if unchecked == nil {
		return "checked in every function"
	}
	more := ""
	if n := len(unchecked) - maxNames; n > 0 {
		unchecked, more = unchecked[:maxNames], fmt.Sprintf(", and %d more", n)
	}
	return fmt.Sprintf("checked in %d of %d functions; NOT checked in %s%s", checked, total, strings.Join(unchecked, ", "), more)
}

func (c *coverage) write(b *strings.Builder) {
	if c.Functions > 0 && c.Checks != nil {
		var left []string
		for _, name := range engine.AxisNames {
			if n := c.Checks[name].NotChecked; n > 0 {
				if name == "taggedUnions" {
					name = "tagged unions"
				}
				left = append(left, fmt.Sprintf("%s in %d", name, n))
			}
		}
		if left == nil {
			fmt.Fprintf(b, "  - all %d function(s): every check either ran or had nothing to look at\n", c.Functions)
		} else {
			fmt.Fprintf(b, "  - %d of %d function(s) hold code a check looks at but did not run on: %s\n",
				c.Functions-c.NothingLeftUnchecked, c.Functions, strings.Join(left, "; "))
		}
	}
	if c.Adopted == 0 {
		b.WriteString("  - trust: no function is adopted with `@koichiro`, so nothing here is `verified`; calls into " +
			"code that was not analysed rely on its declared contracts\n")
	} else {
		fmt.Fprintf(b, "  - verified (nothing taken on trust): %d of %d adopted memory-relevant functions\n", c.Verified, c.Adopted)
		if len(c.TrustedFrontier) > 0 {
			fmt.Fprintf(b, "  - rests on the contracts of functions whose bodies were not analysed: %s\n",
				strings.Join(c.TrustedFrontier, ", "))
		}
	}
	var vouches []string
	for _, v := range c.UnsafeVouches {
		vouches = append(vouches, fmt.Sprintf("%s (line %d: %s)", v.Function, v.Line, v.Code))
	}
	if vouches != nil {
		fmt.Fprintf(b, "  - `@unsafe` (asserted by the author, not checked): %s\n", strings.Join(vouches, ", "))
	}
}
