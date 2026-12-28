package mcp

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	_ "embed"
)

// Material is what the server gives an agent to read. Files holds the directory demo with its two
// sets of examples in three states: A triggers a finding, B is a half-fix, and C is the fix.
type Material struct {
	Annotations, Safety string // the references
	Files               fs.FS

	once     sync.Once
	examples []example    // for the findings of check_memory_safety
	projects []configured // for those of check_configured_safety
}

type example struct {
	ID, CWE, Axis, Intent, Title, File string
	Class, Contracts                   []string // Class holds the codes of the findings
	Provenance                         *struct{ CVE, Project, URL string }
	states                             [3]state
}

type state struct{ code, why string }

type configured struct {
	Code, Dir, Intent, Title string
	Why, Verdict             map[string]string // by state
}

// unix undoes the line ends a checkout on Windows can have.
func unix(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// read returns a file of the material, which is a part of the program: that it is not there or
// cannot be read is a mistake in the program.
func (m *Material) read(name string) string {
	text, err := fs.ReadFile(m.Files, name)
	if err != nil {
		panic(err)
	}
	return unix(string(text))
}

func (m *Material) load() {
	m.once.Do(func() {
		var examples struct{ Entries []example }
		var projects struct{ Entries []configured }
		for name, list := range map[string]any{"demo/juliet": &examples, "demo/safety_three_state": &projects} {
			if err := json.Unmarshal([]byte(m.read(name+"/manifest.json")), list); err != nil {
				panic(err)
			}
		}
		for i := range examples.Entries {
			e := &examples.Entries[i]
			for k, dir := range []string{"juliet", "juliet_annotated", "juliet_rewritten"} {
				e.states[k] = snippet(m.read("demo/" + dir + "/" + e.File))
			}
		}
		m.examples, m.projects = examples.Entries, projects.Entries
	})
}

var (
	prose = regexp.MustCompile(`(?s)/\*\s*(?:STATE\b|CWE:).*?\*/\s*`)
	why   = regexp.MustCompile(`(?s)STATE\s+[ABC]\s*[—-]\s*(.*?)\*/`)
)

// snippet splits a file into its code and what the comment that starts with STATE says of it. The
// annotations stay in the code.
func snippet(text string) state {
	s := state{code: strings.TrimSpace(prose.ReplaceAllString(text, "")) + "\n"}
	if m := why.FindStringSubmatch(text); m != nil {
		s.why = strings.Join(strings.Fields(m[1]), " ")
	}
	return s
}

func (e *example) contracts() string {
	if len(e.Contracts) == 0 {
		return "none"
	}
	return strings.Join(e.Contracts, ", ")
}

func (e *example) explain(code string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Fixing `%s`  (%s · %s axis · contracts: %s)\n", code, e.CWE, e.Axis, e.contracts())
	fmt.Fprintf(&b, "Intent: %s. %s.", e.Intent, e.Title)
	if p := e.Provenance; p != nil {
		fmt.Fprintf(&b, "\nProvenance: %s — %s (fix: %s)", p.CVE, p.Project, p.URL)
	}
	b.WriteString("\n\n")
	for i, title := range []string{"A — what triggers it (RED)", "B — why a half-fix stays RED", "C — the fix (GREEN)"} {
		fmt.Fprintf(&b, "## %s\n```c\n%s```\nWhy: %s\n\n", title, e.states[i].code, e.states[i].why)
	}
	b.WriteString("Apply the C shape, then re-run `check_memory_safety` to confirm GREEN.")
	return b.String()
}

func (m *Material) explainConfigured(p *configured) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Resolving `%s`  (configured checks, `check_configured_safety`)\n", p.Code)
	fmt.Fprintf(&b, "Intent: %s. %s.\n\n%s\n\n", p.Intent, p.Title, fixes[p.Code])
	for _, s := range [][2]string{{"A", "what triggers it (not accepted)"},
		{"B", "why a half-fix is still not accepted"}, {"C", "the fix (accepted)"}} {
		fmt.Fprintf(&b, "## %s — %s\n", s[0], s[1])
		dir := "demo/safety_three_state/" + p.Dir + "/" + s[0]
		for _, name := range m.projectFiles(dir) {
			language := "c"
			if path.Ext(name) == ".json" {
				language = "json"
			}
			fmt.Fprintf(&b, "`%s`\n```%s\n%s```\n", name, language, m.read(dir+"/"+name))
		}
		fmt.Fprintf(&b, "koichiro: %s\nWhy: %s\n\n", p.Verdict[s[0]], p.Why[s[0]])
	}
	b.WriteString("Every state above was run through koichiro. Apply the C shape, then re-run " +
		"`check_configured_safety` to confirm. See `koichiro://safety` for the project file, " +
		"contracts and function pointers.")
	return b.String()
}

// projectFiles lists the project file, the sources, and then the contracts.
func (m *Material) projectFiles(dir string) []string {
	entries, err := fs.ReadDir(m.Files, dir)
	if err != nil {
		panic(err)
	}
	var lists [3][]string
	for _, e := range entries {
		k := 2
		if e.Name() == "project.json" {
			k = 0
		} else if ext := path.Ext(e.Name()); ext == ".c" || ext == ".h" {
			k = 1
		}
		lists[k] = append(lists[k], e.Name())
	}
	return slices.Concat(lists[:]...)
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// explain answers with the examples for the code of a finding, or for a weakness (CWE).
func (m *Material) explain(asked string) string {
	m.load()
	key := strings.ToUpper(strings.TrimSpace(asked))
	var texts []string
	if number, isCWE := strings.CutPrefix(key, "CWE"); isCWE {
		// in the order in which the codes come up in the corpus
		var codes []string
		seen := map[string]bool{}
		for i := range m.examples {
			for _, c := range m.examples[i].Class {
				if !slices.Contains(codes, c) {
					codes = append(codes, c)
				}
			}
		}
		for _, c := range codes {
			for i := range m.examples {
				e := &m.examples[i]
				if slices.Contains(e.Class, c) && e.CWE == "CWE-"+strings.TrimPrefix(number, "-") && !seen[e.ID] {
					seen[e.ID] = true
					texts = append(texts, e.explain(e.Class[0]))
				}
			}
		}
	} else {
		for i := range m.examples {
			if e := &m.examples[i]; slices.Contains(e.Class, key) {
				texts = append(texts, e.explain(key))
			}
		}
	}
	if texts != nil {
		return strings.Join(texts, "\n\n---\n\n")
	}
	for i := range m.projects {
		if p := &m.projects[i]; p.Code == key {
			return m.explainConfigured(p)
		}
	}
	if fix := fixes[key]; fix != "" {
		return fmt.Sprintf("# Resolving `%s` (configured checks, `check_configured_safety`)\n%s\n\n"+
			"See `koichiro://safety` for the project file, contracts and function pointers. "+
			"Re-run `check_configured_safety` to confirm.", key, fix)
	}
	known := map[string]bool{}
	for _, e := range m.examples {
		for _, c := range e.Class {
			known[c] = true
		}
	}
	return fmt.Sprintf("No worked A/B/C example for `%s`. koichiro has fix examples for these finding codes:\n%s\n\n"+
		"See `koichiro://annotations` for the directive reference and `koichiro://patterns` for the safe shapes by intent.",
		asked, strings.Join(sortedKeys(known), ", "))
}

//go:embed patterns.md
var patternsPage string

const catalogueIntro = "## Complete coverage, indexed by intent (generated from the verified corpus)\n\n" +
	"What you are trying to DO, grouped by axis, each with the safe shape (state C) that passes and " +
	"the class it prevents — so you can look up a shape BEFORE writing. For the full A (trigger) / " +
	"B (why a half-fix stays RED) / C (fix) worked example of a finding you already hit, call the " +
	"`explain_finding` tool with its code. Generated from the three-state corpus, so it can never " +
	"drift or show wrong code.\n"

// patterns returns the page about safe code, with state C of every example.
func (m *Material) patterns() string {
	m.load()
	parts := []string{catalogueIntro}
	for _, axis := range [][2]string{{"ownership", "Ownership & lifetime"}, {"spatial", "Spatial (bounds)"},
		{"init", "Initialisation"}, {"typecheck", "Type confusion"},
		{"refcheck", "References into buffers and containers"}, {"concurrency", "Concurrency (locks / deadlock)"}} {
		var examples []example
		for _, e := range m.examples {
			if e.Axis == axis[0] {
				examples = append(examples, e)
			}
		}
		slices.SortStableFunc(examples, func(a, b example) int { return strings.Compare(a.Intent, b.Intent) })
		if examples != nil {
			parts = append(parts, "### "+axis[1]+"\n")
		}
		for _, e := range examples {
			real, language := "", "c"
			if e.Provenance != nil {
				real = "  _(real: " + e.Provenance.CVE + ")_"
			}
			if path.Ext(e.File) == ".cpp" {
				language = "cpp"
			}
			parts = append(parts, fmt.Sprintf("**%s%s** — prevents `%s` · %s · %s%s\n```%s\n%s```\n",
				strings.ToUpper(e.Intent[:1]), e.Intent[1:], strings.Join(e.Class, "` / `"), e.CWE, e.contracts(), real,
				language, e.states[2].code))
		}
	}
	return strings.TrimSuffix(strings.Replace(unix(patternsPage), "{{catalogue}}", strings.Join(parts, "\n"), 1), "\n")
}
