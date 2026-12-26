package engine

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// compare adds the findings about what the files of a run say about each other.
func (r *Run) compare() {
	units, files := r.units()
	report := func(i int, d Finding) { files[i].Findings = append(files[i].Findings, d) }
	r.Matched, r.Unmatched = compareImports(units, report)
	compareReleases(units, report)
	compareContracts(files, report)
	compareSections(units, report)
}

type reporter = func(file int, d Finding)

func at(file string, line int) string { return file + ":" + strconv.Itoa(line) }

type definition struct {
	fn   *function
	unit int
}

// definitions returns the functions other files can call, by name.
func definitions(units []*unit) map[string]definition {
	defs := map[string]definition{}
	for i, u := range units {
		for _, fn := range u.funcs {
			if !fn.IsStatic && fn.name != "" && !has(defs, fn.name) {
				defs[fn.name] = definition{fn, i}
			}
		}
	}
	return defs
}

// compareImports compares what a file takes a function defined elsewhere to do with what its
// definition declares.
func compareImports(units []*unit, report reporter) (matched, unmatched int) {
	defs := definitions(units)
	for i, u := range units {
		for _, imp := range u.imports {
			d, found := defs[imp.name]
			if !found {
				unmatched++
				continue
			}
			matched++
			def := d.fn
			var indexes []int
			here, there := map[int]string{}, map[int]string{}
			hold := func(side map[int]string, index int, contract string) {
				if !slices.Contains(indexes, index) {
					indexes = append(indexes, index)
				}
				if !has(side, index) {
					side[index] = contract
				}
			}
			for _, p := range imp.params {
				hold(here, p.Index, pick(p.Contract == ir.Frees, "frees", "borrows"))
			}
			for _, p := range def.ParamContracts {
				hold(there, p.Index, p.Contract)
			}
			mismatch := func(message string) {
				report(i, Finding{Line: imp.line, Code: "BOUNDARY_CONTRACT_MISMATCH", Message: message})
			}
			defined := ", but its definition (" + at(def.file, def.line) + ") "
			for _, index := range indexes {
				mine, theirs := get(here, index, "borrows"), get(there, index, "borrows")
				if mine == theirs {
					continue
				}
				mismatch("'" + imp.name + "' is taken here to hold argument " + strconv.Itoa(index+1) + " as `" +
					mine + "`" + defined + "declares `" + theirs + "` — " +
					pick(mine == "frees",
						"the caller gives the object up and the function does not release it: it is never released",
						"the caller keeps the object and the function releases it: it is released twice, or used after the release"))
			}
			if imp.ownsReturn != def.ownsReturn {
				mismatch("'" + imp.name + "' is taken here to " +
					pick(imp.ownsReturn, "hand its result over", "keep its result") + defined +
					pick(def.ownsReturn, "hands it over", "keeps it") + " — " +
					pick(imp.ownsReturn,
						"the caller releases a result the function still owns: it is released twice",
						"the function hands its result over and the caller does not take it: it is never released"))
			}
		}
	}
	return matched, unmatched
}

// builtinRelease is what releases the memory an allocation of C or C++ returns.
var builtinRelease = map[string]string{"malloc": "free", "calloc": "free", "realloc": "free", "strdup": "free",
	"strndup": "free", "aligned_alloc": "free", "new": "delete", "new[]": "delete[]"}

// compareReleases compares the release a file declares for a resource with the one the function
// that allocates it calls for.
func compareReleases(units []*unit, report reporter) {
	defs := definitions(units)
	// ends returns the plain releases that calling by comes down to; ok is false where that is
	// not known.
	var ends func(by string, seen set[string]) (with set[string], ok bool)
	ends = func(by string, seen set[string]) (set[string], bool) {
		if by == "free" || by == "delete" || by == "delete[]" {
			return setOf(by), true
		}
		def, found := defs[by]
		if seen[by] || !found {
			return nil, false
		}
		seen[by] = true
		with := set[string]{}
		for _, inner := range units[def.unit].releases[by] {
			more, ok := ends(inner, seen)
			if !ok {
				return nil, false
			}
			maps.Copy(with, more)
		}
		return with, len(with) > 0
	}
	// required returns the releases that memory from producer needs, and says where it comes from.
	required := func(producer string) (with set[string], origin string, ok bool) {
		if by, builtin := builtinRelease[producer]; builtin {
			return setOf(by), "'" + producer + "' allocates memory", true
		}
		def, found := defs[producer]
		if !found {
			return nil, "", false
		}
		u := units[def.unit]
		with = set[string]{}
		for _, name := range u.returned[producer] {
			res, declared := u.resources[name]
			if !declared {
				return nil, "", false
			}
			for _, by := range res.Free {
				more, ok := ends(by, set[string]{})
				if !ok {
					return nil, "", false
				}
				maps.Copy(with, more)
			}
		}
		return with, "'" + producer + "' (" + at(def.fn.file, def.fn.line) + ") returns memory", len(with) > 0
	}
	listed := func(names set[string]) string { return "'" + strings.Join(sortedKeys(names), "' / '") + "'" }
	for i, u := range units {
		for _, name := range sortedKeys(u.resources) {
			r := u.resources[name]
			for _, producer := range r.Alloc {
				need, origin, ok := required(producer)
				if !ok {
					continue
				}
				for _, by := range r.Free {
					with, ok := ends(by, set[string]{})
					foreign := func(x string) bool { return !need[x] }
					if !ok || !slices.ContainsFunc(sortedKeys(with), foreign) {
						continue
					}
					report(i, Finding{Line: r.Line, Code: "DEALLOCATOR_MISMATCH",
						Message: "'" + name + "' is declared released with '" + by + "'" +
							pick(len(with) == 1 && with[by], "", ", which releases with "+listed(with)) +
							", but " + origin + " that is released with " + listed(need) +
							" — releasing it any other way is undefined behaviour"})
				}
			}
		}
	}
}

// compareContracts compares the declarations of a function with the contracts at its definition.
func compareContracts(files []*File, report reporter) {
	type place struct{ symbol, at string }
	concerned := func(c ir.DeclaredContract) bool {
		return c.External && c.Symbol != "" && c.At != "" &&
			slices.Contains([]string{"@frees", "@borrows", "@moves", "@adopts"}, c.Effect)
	}
	defined := map[place]ir.DeclaredContract{}
	for _, f := range files {
		for _, c := range f.contracts {
			if p := (place{c.Symbol, c.At}); concerned(c) && c.HasBody && !has(defined, p) {
				defined[p] = c
			}
		}
	}
	for i, f := range files {
		for _, c := range f.contracts {
			d, found := defined[place{c.Symbol, c.At}]
			if !found || !concerned(c) || c.HasBody || (c.Effect == "@borrows") == (d.Effect == "@borrows") {
				continue
			}
			report(i, Finding{Line: c.Line, File: c.File, Code: "BOUNDARY_CONTRACT_MISMATCH",
				Message: "'" + c.Fn + "' is declared `" + c.Effect + "(" + c.Param + ")` (" + at(c.File, c.Line) +
					"), but its definition (" + at(d.File, d.Line) + ") declares `" + d.Effect + "(" + d.Param +
					")` — " + pick(c.Effect == "@borrows",
					"the caller keeps the object and the function takes it: it is released twice, or used after the release",
					"the caller gives the object up and the function does not take it: it is never released")})
		}
	}
}

// compareSections finds sections that name different locks, and data used in different sections.
func compareSections(units []*unit, report reporter) {
	byName, byData := map[string]ir.LockSection{}, map[string]ir.LockSection{}
	for i, u := range units {
		for _, s := range u.sections {
			mismatch := func(message string) {
				report(i, Finding{Line: s.Line, File: pick(u.source != "" && s.File != u.source, s.File, ""),
					Code: "LOCK_SECTION_MISMATCH", Message: message})
			}
			if o, found := byName[s.Name]; !found {
				byName[s.Name] = s
			} else if o.Lock != s.Lock {
				mismatch("the section '" + s.Name + "' names another lock here than at " + at(o.File, o.Line) +
					": threads that hold one do not keep out those that hold the other. " +
					"Give them different names, or declare `@lock_class` on the lock when it is one " +
					"lock reached in two ways.")
			}
			if s.Data == "" {
				continue
			}
			if o, found := byData[s.Data]; !found {
				byData[s.Data] = s
			} else if o.Name != s.Name {
				mismatch("'" + s.Disp + "' is used here in the section '" + s.Name + "', and at " +
					at(o.File, o.Line) + " in the section '" + o.Name + "': two locks for the same data " +
					"protect it from neither side.")
			}
		}
	}
}
