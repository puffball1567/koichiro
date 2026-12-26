package engine

import (
	"cmp"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// PublishedResource is a resource as a library publishes it.
type PublishedResource struct {
	ir.Resource
	FreesFields []string // the releases that release what the fields hold as well
}

// PublishedContract is a contract, and what was found out about the function that declares it.
type PublishedContract struct {
	ir.DeclaredContract
	// Status is "declared" where no implementation was seen, "unchecked" where it is not adopted,
	// "red" where it has errors, and otherwise "green" or "verified".
	Status string
}

// Resources returns the resources of all files by name; the first file that declares one counts.
func (r *Run) Resources() []PublishedResource {
	units, files := r.units()
	deep := set[string]{}
	byName := map[string]ir.Resource{}
	for i, u := range units {
		for _, name := range files[i].deepFrees {
			deep[name] = true
		}
		for name, res := range u.resources {
			if !has(byName, name) {
				byName[name] = res
			}
		}
	}
	var all []PublishedResource
	for _, name := range sortedKeys(byName) {
		p := PublishedResource{Resource: byName[name]}
		for _, free := range p.Free {
			if deep[free] {
				p.FreesFields = append(p.FreesFields, free)
			}
		}
		all = append(all, p)
	}
	return all
}

// Contracts returns the contracts of all files, each once.
func (r *Run) Contracts() []PublishedContract {
	units, files := r.units()
	verified := projectCoverage(units).verified
	type verdict struct{ adopted, green, verified bool }
	verdicts := map[string]verdict{}
	for _, u := range units {
		for _, fn := range u.funcs {
			key := funcKey(fn)
			st, found := u.status[key]
			if !found {
				continue
			}
			v := get(verdicts, fn.name, verdict{true, true, true}) // overloads: what holds for each
			verdicts[fn.name] = verdict{v.adopted && st.adopted, v.green && st.adopted && st.green,
				v.verified && verified[key]}
		}
	}
	status := func(c ir.DeclaredContract) string {
		name := c.Fn
		if i := strings.LastIndex(name, "::"); i >= 0 && !has(verdicts, name) {
			name = name[i+2:]
		}
		v, defined := verdicts[name]
		switch {
		case !c.HasBody || !defined:
			return "declared"
		case !v.adopted:
			return "unchecked"
		case !v.green:
			return "red"
		case v.verified:
			return "verified"
		}
		return "green"
	}
	type identity struct{ fn, effect, param string }
	index := map[identity]int{}
	var all []PublishedContract
	for _, f := range files {
		for _, c := range f.contracts {
			id := identity{c.Fn, c.Effect, c.Param}
			i, seen := index[id]
			if !seen {
				index[id] = len(all)
				all = append(all, PublishedContract{DeclaredContract: c})
			} else if c.HasBody {
				all[i].HasBody, all[i].File, all[i].Line = true, c.File, c.Line
			}
		}
	}
	slices.SortStableFunc(all, func(x, y PublishedContract) int {
		return cmp.Or(cmp.Compare(x.Fn, y.Fn), cmp.Compare(x.Effect, y.Effect), cmp.Compare(x.Param, y.Param))
	})
	for i := range all {
		all[i].Status = status(all[i].DeclaredContract)
	}
	return all
}
