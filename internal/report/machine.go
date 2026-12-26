package report

import (
	"crypto/sha1"
	"fmt"
	"io"
	"slices"

	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/ir"
)

func writeJSON(w io.Writer, v any) error {
	_, err := io.WriteString(w, pretty(v)+"\n")
	return err
}

func packages(all []ir.ContractPackage) []any {
	return array(all, func(p ir.ContractPackage) any {
		return object{{"name", p.Name}, {"versionDeclared", p.Version}, {"file", p.File}, {"line", p.Line},
			{"requires", array(p.Requires, func(r ir.Requirement) any {
				return object{{"name", r.Name}, {"value", r.Value}}
			})},
			{"mismatched", texts(p.Mismatched)}, {"unverified", texts(p.Unverified)},
			{"appliesToThisBuild", len(p.Mismatched) == 0 && len(p.Unverified) == 0}}
	})
}

// JSON writes a run for programs to read.
func JSON(w io.Writer, run *engine.Run, base *Baseline) error {
	findings, scopes := []any{}, []any{}
	for _, f := range run.Files {
		if f.Err != nil {
			findings = append(findings, object{{"file", f.Path}, {"line", 0}, {"code", "PARSE_ERROR"},
				{"severity", "error"}, {"message", f.Err.Error()}})
			continue
		}
		for i, d := range f.Findings {
			o := object{{"file", f.FileOf(d)}, {"line", d.Line}, {"code", d.Code},
				{"severity", severity(d.Severity)}, {"message", d.Message}}
			if base != nil && d.Severity != engine.Advisory {
				o = append(o, member{"baseline", age(base.isKnown(f, i), "known")})
			}
			findings = append(findings, o)
		}
		scopes = append(scopes, scopeJSON(f))
	}
	doc := object{{"version", 1}, {"tool", "koichiro"}, {"findings", findings},
		{"coverage", coverageJSON(run)}, {"scope", scopes}}
	if base != nil {
		doc = append(doc, member{"baseline", object{{"path", base.Path}, {"new", base.Fresh},
			{"known", base.Known}, {"noLongerFound", base.Gone}}})
	}
	return writeJSON(w, doc)
}

func age(known bool, word string) string {
	if known {
		return word
	}
	return "new"
}

func scopeJSON(f *engine.File) object {
	axes := object{}
	for ax, a := range f.Scope.Axes {
		axes = append(axes, member{engine.AxisNames[ax],
			object{{"mode", a.Mode}, {"checked", a.Checked}, {"unchecked", texts(a.Unchecked)}}})
	}
	blocks := array(f.Scope.Blocks, func(b ir.Block) any { return object{{"first", b.First}, {"last", b.Last}} })
	return object{{"functions", f.Scope.Functions}, {"axes", axes}, {"ownershipBlocks", blocks}, {"file", f.Path}}
}

func coverageJSON(run *engine.Run) object {
	c := run.Coverage()
	axes := object{}
	for ax, n := range c.Axes {
		axes = append(axes, member{engine.AxisNames[ax],
			object{{"checked", n.Checked}, {"nothingToCheck", n.Nothing}, {"notChecked", n.Unchecked}}})
	}
	return object{{"functions", c.Functions}, {"checks", axes}, {"nothingLeftUnchecked", c.Settled},
		{"memoryFunctions", c.Memory}, {"green", c.Green}, {"verified", c.Verified}, {"adopted", c.Adopted},
		{"red", c.Red}, {"blocksAdopted", c.Blocks}, {"coveragePct", percent(c.Verified, c.Memory)},
		{"contractedPct", percent(c.Green, c.Memory)}, {"trustedFrontier", texts(c.TrustedFrontier)},
		{"contractPackages", packages(c.Packages)},
		{"unsafeVouches", array(c.Vouches, func(v engine.Vouch) any {
			return object{{"function", v.Function}, {"line", v.Line}, {"code", v.Code}}
		})},
		{"boundaries", object{{"compared", run.Matched}, {"noDefinitionAnalysed", run.Unmatched}}},
		{"flows", array(c.Flows, func(f engine.Flow) any {
			return object{{"entry", f.Entry}, {"verified", f.Verified}, {"blockers", texts(f.Blockers)}}
		})}}
}

// uri writes a path as the reference to a file that SARIF asks for.
func uri(path string) string {
	var b []byte
	for _, c := range []byte(displayPath(path)) {
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', isDigit(c),
			c == '.', c == '_', c == '~', c == '/', c == '-':
			b = append(b, c)
		default:
			b = fmt.Appendf(b, "%%%02X", c)
		}
	}
	return string(b)
}

func sarifLevel(s engine.Severity) string {
	if s == engine.Advisory {
		return "note"
	}
	return severity(s)
}

// SARIF writes a run in the format code hosts and editors read.
func SARIF(w io.Writer, run *engine.Run, base *Baseline) error {
	level := map[string]string{} // of the first finding with the code
	var codes []string
	for _, f := range run.Files {
		for _, d := range f.Findings {
			if _, seen := level[d.Code]; !seen {
				codes = append(codes, d.Code)
				level[d.Code] = sarifLevel(d.Severity)
			}
		}
	}
	slices.Sort(codes)
	location := func(path string, line int) []any {
		physical := object{{"artifactLocation", object{{"uri", uri(path)}}}}
		if line >= 1 {
			physical = append(physical, member{"region", object{{"startLine", line}}})
		}
		return []any{object{{"physicalLocation", physical}}}
	}
	results, notifications := []any{}, []any{}
	for _, f := range run.Files {
		if f.Err != nil {
			notifications = append(notifications, object{{"level", "error"},
				{"message", object{{"text", f.Err.Error()}}}, {"locations", location(f.Path, 0)}})
			continue
		}
		occurrences := map[key]int{}
		for i, d := range f.Findings {
			k := keyOf(f, d)
			fingerprint := sha1.Sum(fmt.Appendf(nil, "%s\x1f%d", k, occurrences[k]))
			occurrences[k]++
			rule, _ := slices.BinarySearch(codes, d.Code)
			result := object{{"ruleId", d.Code}, {"ruleIndex", rule}, {"level", sarifLevel(d.Severity)},
				{"message", object{{"text", d.Message}}}, {"locations", location(f.FileOf(d), d.Line)},
				{"partialFingerprints", object{{"koichiroFinding/v1", fmt.Sprintf("%x", fingerprint)}}}}
			if base != nil {
				result = append(result, member{"baselineState", age(base.isKnown(f, i), "unchanged")})
			}
			results = append(results, result)
		}
	}
	rules := array(codes, func(code string) any {
		return object{{"id", code}, {"defaultConfiguration", object{{"level", level[code]}}},
			{"helpUri", "https://github.com/puffball1567/koichiro#readme"}}
	})
	driver := object{{"name", "koichiro"}, {"version", Version},
		{"informationUri", "https://github.com/puffball1567/koichiro"}, {"rules", rules}}
	invocation := object{{"executionSuccessful", len(notifications) == 0},
		{"toolExecutionNotifications", notifications}}
	return writeJSON(w, object{{"$schema", "https://json.schemastore.org/sarif-2.1.0.json"}, {"version", "2.1.0"},
		{"runs", []any{object{{"tool", object{{"driver", driver}}}, {"invocations", []any{invocation}},
			{"results", results}}}}})
}

// Contracts writes the contracts the files of a run declare, for those who use the code.
func Contracts(w io.Writer, run *engine.Run) error {
	resources := array(run.Resources(), func(r engine.PublishedResource) any {
		return object{{"name", r.Name}, {"alloc", texts(r.Alloc)}, {"realloc", texts(r.Realloc)},
			{"free", texts(r.Free)}, {"freeReturnsNull", texts(r.NullingFree)},
			{"freesFields", texts(r.FreesFields)}, {"link", r.Link}, {"owner", r.Owner}, {"declLine", r.Line}}
	})
	contracts := array(run.Contracts(), func(c engine.PublishedContract) any {
		by := "inline"
		if c.ViaOverlay {
			by = "overlay"
		}
		return object{{"function", c.Fn}, {"symbol", c.Symbol}, {"effect", c.Effect}, {"param", c.Param},
			{"parameter", c.At}, {"file", c.File}, {"line", c.Line}, {"implementationSeen", c.HasBody},
			{"declaredBy", by}, {"status", c.Status}}
	})
	return writeJSON(w, object{{"version", 1}, {"tool", "koichiro"}, {"kind", "contract-set"},
		{"packages", packages(run.Coverage().Packages)}, {"resources", resources}, {"contracts", contracts}})
}
