package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type obligation struct {
	File, Function, Profile, Status string
	Forbid, Assumptions             []string
}

type configuredResult struct {
	Accepted    bool
	Obligations []obligation
	Findings    []finding
}

const maxAttached = 200 // findings

func checkConfigured(a *arguments) ([]string, error) {
	document, err := koichiro(a, a.Project, "--safety="+a.Project)
	if err != nil {
		return nil, err
	}
	var r configuredResult
	if err := parse(document, &r, func() bool { return r.Findings != nil }); err != nil {
		return nil, err
	}
	// The whole document can have megabytes, so only the decisions are attached.
	type decision struct {
		File        json.RawMessage `json:"file,omitempty"`
		Function    json.RawMessage `json:"function,omitempty"`
		Profile     json.RawMessage `json:"profile,omitempty"`
		Status      json.RawMessage `json:"status,omitempty"`
		Assumptions json.RawMessage `json:"assumptions,omitempty"`
	}
	var decisions struct {
		Project     json.RawMessage   `json:"project,omitempty"`
		Status      json.RawMessage   `json:"status,omitempty"`
		Accepted    json.RawMessage   `json:"accepted,omitempty"`
		Obligations []decision        `json:"obligations"`
		Findings    []json.RawMessage `json:"findings"`
	}
	if err := json.Unmarshal(document, &decisions); err != nil {
		return nil, err
	}
	if decisions.Obligations == nil {
		decisions.Obligations = []decision{}
	}
	decisions.Findings = decisions.Findings[:min(len(decisions.Findings), maxAttached)]
	attached, err := encode(decisions, "  ")
	if err != nil {
		return nil, err
	}
	return []string{r.summary(), fenced(attached)}, nil
}

const (
	maxObligations = 20 // named for a status
	maxPerCode     = 5  // findings spelled out for a code
)

// summary says what was decided and what the result rests on, since an agent may read nothing else.
func (r *configuredResult) summary() string {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	if len(r.Obligations) == 0 {
		add("koichiro --safety checked NOTHING: the input was refused.")
		known := false
		for _, f := range r.Findings {
			add("  %s: %s", f.Code, f.Message)
			known = known || fixes[f.Code] != ""
		}
		if known {
			add("\n%s", fixes["SAFETY_INPUT_ERROR"])
		}
		return strings.Join(lines, "\n")
	}
	by := map[string][]obligation{}
	for _, o := range r.Obligations {
		by[o.Status] = append(by[o.Status], o)
	}
	verdict := "NOT ACCEPTED"
	if r.Accepted {
		verdict = "ACCEPTED"
	}
	add("koichiro --safety: %s — %d obligation(s): %d violation, %d unverified, %d conditional, %d verified.", verdict,
		len(r.Obligations), len(by["violation"]), len(by["unverified"]), len(by["conditional"]), len(by["verified"]))
	show := func(title string, list []obligation) {
		if len(list) == 0 {
			return
		}
		add("%s", title)
		for _, o := range list[:min(len(list), maxObligations)] {
			add("  - %s [%s: forbids %s]", o.Function, o.Profile, strings.Join(o.Forbid, ", "))
		}
		if n := len(list) - maxObligations; n > 0 {
			add("  - … and %d more (see the JSON)", n)
		}
	}
	show("Violations — the code does what the profile forbids:", by["violation"])
	show("Unverified — koichiro could not decide; this is NOT a pass:", by["unverified"])
	r.addFindings(add)

	var assumptions []string
	for _, o := range r.Obligations {
		assumptions = append(assumptions, o.Assumptions...)
	}
	slices.Sort(assumptions)
	assumptions = slices.Compact(assumptions)
	add("\nScope — the result covers only this:")
	add("  - checked: %d (function, profile) pair(s) the project file or a "+
		"`// @verify(profile)` comment names — the function and everything it calls, against the "+
		"effects the profile forbids. Nothing else in the sources was checked.", len(r.Obligations))
	if assumptions != nil {
		uses := "the result uses these declared assumptions."
		if n := len(by["conditional"]); n > 0 {
			uses = fmt.Sprintf("%d obligation(s) are `conditional`: they hold IF these declared assumptions do.", n)
		}
		add("  - %s koichiro checks a contract against the code wherever the sources contain it; what is "+
			"outside the sources is taken as declared:", uses)
		for _, a := range assumptions {
			add("      %s", a)
		}
	}
	add("  - this says what the source MAY do on some path; it does not show that a path runs, and " +
		"it is not the memory-safety check (use `check_memory_safety` for ownership and bounds).")
	return strings.Join(lines, "\n")
}

// addFindings adds the findings by their codes, in the order in which the codes come up.
func (r *configuredResult) addFindings(add func(string, ...any)) {
	var codes []string
	by := map[string][]finding{}
	for _, f := range r.Findings {
		if by[f.Code] == nil {
			codes = append(codes, f.Code)
		}
		by[f.Code] = append(by[f.Code], f)
	}
	if codes != nil {
		add("\nFindings:")
	}
	for _, code := range codes {
		add("- %s (%d)", code, len(by[code]))
		type place struct {
			message, file string
			line          int
		}
		seen := map[place]bool{}
		for _, f := range by[code] {
			p := place{f.Message, f.File, f.Line}
			if seen[p] {
				continue
			}
			seen[p] = true
			if len(seen) > maxPerCode {
				add("    … more in the JSON")
				break
			}
			at, via := "", ""
			if f.File != "" {
				at = fmt.Sprintf("%s:%d", base(f.File), f.Line)
			}
			if n := len(f.CallChain); n > 0 {
				last := f.CallChain[n-1]
				if last = last[strings.LastIndex(last, "#")+1:]; last != "" {
					via = "  [reached through " + last + "]"
				}
			}
			add("    %s  %s%s", at, f.Message, via)
		}
		if fix := fixes[code]; fix != "" {
			add("    To resolve: %s", fix)
		}
	}
}
