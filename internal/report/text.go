package report

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
)

// IsCSource reports whether a file is C or C++ source by its name.
func IsCSource(path string) bool {
	path = strings.ToLower(path)
	return slices.ContainsFunc([]string{".c", ".cc", ".cpp", ".cxx", ".cppm"},
		func(suffix string) bool { return strings.HasSuffix(path, suffix) })
}

func axisLabel(ax int) string {
	if name := engine.AxisNames[ax]; name != "taggedUnions" {
		return name
	}
	return "tagged unions"
}

func scopeText(s engine.Scope) string {
	var ran, partial, off []string
	for ax, a := range s.Axes {
		label := axisLabel(ax)
		switch a.Mode {
		case "file":
			ran = append(ran, label)
		case "functions":
			partial = append(partial, fmt.Sprintf("%s in %d of %d functions", label, a.Checked, s.Functions))
		default:
			off = append(off, label)
		}
	}
	var parts []string
	add := func(title string, labels []string) {
		if len(labels) > 0 {
			parts = append(parts, title+": "+strings.Join(labels, ", "))
		}
	}
	add("checked", ran)
	add("partly checked", partial)
	add("not checked", off)
	return strings.Join(parts, "; ")
}

// Text writes a run for people to read, and to errors the files that were not analysed.
func Text(w, errors io.Writer, run *engine.Run, base *Baseline) error {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	onlyC := true // the figures name the annotation of C then
	for _, f := range run.Files {
		onlyC = onlyC && IsCSource(f.Path)
		if f.Err != nil {
			fmt.Fprintf(errors, "%s: %v\n", f.Path, f.Err)
			continue
		}
		shown, hidden := 0, 0
		for i, d := range f.Findings {
			if base.isKnown(f, i) {
				hidden++
				continue
			}
			shown++
			say("%s:%d: %s: %s [%s]", f.FileOf(d), d.Line, severity(d.Severity), d.Message, d.Code)
		}
		if shown == 0 && hidden > 0 {
			say("%s: no new findings — %d recorded in the baseline, not shown", f.Path, hidden)
		} else if shown == 0 {
			say("%s: ok — no findings from the checks that ran", f.Path)
		}
		say("  %s", scopeText(f.Scope))
	}
	if base != nil {
		say("── baseline (%s) ─────────────────", base.Path)
		say("  new findings              : %d  ← these decide the result", base.Fresh)
		say("  recorded, not shown       : %d  ← still findings; fix them to shrink the baseline", base.Known)
		if base.Gone > 0 {
			say("  recorded, no longer found : %d  ← write the baseline again to drop them", base.Gone)
		}
	}
	c := run.Coverage()
	if c.Functions > 0 {
		checksText(say, &c)
	}
	if c.Memory > 0 {
		coverageText(say, &c, run, onlyC)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func checksText(say func(string, ...any), c *engine.Coverage) {
	say("── checks over all functions ───────────────────")
	say("  functions analysed        : %d", c.Functions)
	say("  %-16s%9s%18s%13s", "", "checked", "nothing to check", "not checked")
	for ax, n := range c.Axes {
		say("  %-16s%9d%18d%13d", axisLabel(ax), n.Checked, n.Nothing, n.Unchecked)
	}
	say("  nothing left unchecked    : %d of %d  (%d%%)  ← every check ran or had nothing to look at",
		c.Settled, c.Functions, percent(c.Settled, c.Functions))
	if len(c.Vouches) > 0 {
		say("  @unsafe vouches           : %d  ← inside what was checked; asserted, not verified", len(c.Vouches))
	}
}

func coverageText(say func(string, ...any), c *engine.Coverage, run *engine.Run, onlyC bool) {
	marker := ""
	if onlyC {
		marker = " (@koichiro)"
	}
	say("── koichiro coverage ───────────────────────────")
	say("  memory-relevant functions : %d", c.Memory)
	say("  GREEN (contracted)        : %d  (%d%%)  ← boundaries declared, modular-trust",
		c.Green, percent(c.Green, c.Memory))
	say("  verified (no trust residue): %d  (%d%%)  ← whole closure covered",
		c.Verified, percent(c.Verified, c.Memory))
	say("  %-26s: %d  (%d%%)", "adopted"+marker, c.Adopted, percent(c.Adopted, c.Memory))
	if c.Blocks > 0 {
		say("  %-26s: %d  ← inside functions that are not adopted as a whole", "blocks adopted"+marker, c.Blocks)
	}
	if c.Red > 0 {
		say("  RED (needs fixing)        : %d  (separate from coverage — fix these)", c.Red)
	}
	if len(c.TrustedFrontier) > 0 {
		say("  trusted frontier          : %d  ← cover these to remove trust residue", len(c.TrustedFrontier))
		say("      %s", strings.Join(c.TrustedFrontier, ", "))
	}
	if len(c.Packages) > 0 {
		say("  contract packages         : %d", len(c.Packages))
	}
	for _, p := range c.Packages {
		version, note := " (no version declared)", "build conditions checked"
		if p.Version != "" {
			version = " " + p.Version
		}
		if len(p.Mismatched) > 0 {
			note = "BUILD MISMATCH — " + strings.Join(p.Mismatched, "; ")
		} else if len(p.Unverified) > 0 {
			note = "unverified: " + strings.Join(p.Unverified, ", ") + " (not on the compile line)"
		} else if len(p.Requires) == 0 {
			note = "no build conditions declared"
		}
		say("      %s%s — %s  [version declared, not verified]", p.Name, version, note)
	}
	if n := run.Matched + run.Unmatched; n > 0 {
		say("  boundaries stated separately: %d  (%d compared with the definition, %d with no definition analysed)",
			n, run.Matched, run.Unmatched)
	}
	if len(c.Vouches) > 0 {
		say("  @unsafe vouches           : %d  ← asserted, not verified", len(c.Vouches))
	}
	vouched := map[string]bool{}
	for _, v := range c.Vouches {
		vouched[v.Function] = true
		say("      %s (line %d): %s", v.Function, v.Line, v.Code)
	}
	var blocked []string
	for _, flow := range c.Flows {
		if flow.Verified {
			continue
		}
		by := "its own findings"
		if len(flow.Blockers) > 0 {
			by = strings.Join(flow.Blockers, ", ")
		} else if vouched[flow.Entry] {
			by = "its own `@unsafe`"
		}
		blocked = append(blocked, flow.Entry+"  ← blocked by: "+by)
	}
	if len(blocked) > 0 {
		say("  flows needing work        : %d of %d", len(blocked), len(c.Flows))
	}
	for _, flow := range blocked {
		say("      %s", flow)
	}
	if c.Adopted == 0 && c.Blocks == 0 {
		if onlyC {
			say("  (no @koichiro markers — add one to adopt a function/file and start raising coverage)")
		} else {
			say("  (nothing adopted — adopt a function or a file to start raising coverage)")
		}
	}
}
