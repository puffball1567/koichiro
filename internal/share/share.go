// Package share holds what the files of one run declare to each other. A contract written at the
// definition of a function holds for every caller, also for one whose own declaration of it says
// nothing: a header without annotations, or a library that comes as a description. Functions are
// matched by the identity of the declaration (its USR) and not by name, so that one C++ overload is
// never taken for another.
package share

import (
	"reflect"
	"slices"
	"strconv"

	"github.com/puffball1567/koichiro/internal/ir"
)

var (
	argumentEffects = []string{"@frees", "@borrows", "@moves", "@adopts"}
	otherEffects    = []string{"@owns", "@must_use"}
)

// Contracts is what files declare.
type Contracts struct {
	Contracts []ir.DeclaredContract
	Families  []ir.Resource // allocator families, by the C functions they name
	DeepFrees []string      // releases that release what the fields hold as well
}

// Empty reports whether nothing is declared about a function.
func (c *Contracts) Empty() bool { return len(c.Contracts) == 0 && len(c.Families) == 0 }

// Function is a function of a description, which can state its contracts as members instead of in
// comments.
type Function struct {
	Name, File     string
	Line           int
	IsStatic       bool
	OwnsReturn     bool
	ParamContracts []ir.ParamContract
}

// CSymbol is the identity of a function with C linkage.
func CSymbol(name string) string { return "c:@F@" + name }

// place is what a contract is about. A parameter has one ownership effect, whichever word says it.
type place struct{ symbol, effect, at string }

func placeOf(c ir.DeclaredContract) place {
	if slices.Contains(argumentEffects, c.Effect) {
		return place{c.Symbol, "argument", c.At}
	}
	return place{c.Symbol, c.Effect, c.At}
}

// Pool gathers the declarations of all files.
type Pool struct {
	all     Contracts
	refused map[place]bool // two files declare it differently: neither is taken
}

func (p *Pool) add(c ir.DeclaredContract) {
	if !c.External || c.Symbol == "" ||
		!slices.Contains(argumentEffects, c.Effect) && !slices.Contains(otherEffects, c.Effect) {
		return
	}
	if c.Param != "" && c.At == "" {
		return // it names no parameter but an object of the file
	}
	here := placeOf(c)
	if p.refused[here] {
		return
	}
	i := slices.IndexFunc(p.all.Contracts, func(have ir.DeclaredContract) bool { return placeOf(have) == here })
	if i < 0 {
		p.all.Contracts = append(p.all.Contracts, c)
	} else if p.all.Contracts[i].Effect != c.Effect {
		if p.refused == nil {
			p.refused = map[place]bool{}
		}
		p.refused[here] = true
		p.all.Contracts = slices.Delete(p.all.Contracts, i, i+1)
	}
}

// Add gathers what one file declares. functions are those of a description.
func (p *Pool) Add(contracts []ir.DeclaredContract, resources []ir.Resource, deepFrees []string, functions []Function) {
	stated := map[string]bool{}
	for _, c := range contracts {
		p.add(c)
		stated[c.Symbol] = true
	}
	for _, r := range resources {
		same := func(have ir.Resource) bool { return reflect.DeepEqual(have, r) }
		if (len(r.Alloc) > 0 || len(r.Realloc) > 0) && !slices.ContainsFunc(p.all.Families, same) {
			p.all.Families = append(p.all.Families, r)
		}
	}
	for _, f := range deepFrees {
		if !slices.Contains(p.all.DeepFrees, f) {
			p.all.DeepFrees = append(p.all.DeepFrees, f)
		}
	}
	for _, f := range functions {
		if f.IsStatic || stated[CSymbol(f.Name)] {
			continue
		}
		c := ir.DeclaredContract{Fn: f.Name, Symbol: CSymbol(f.Name), External: true, File: f.File,
			Line: f.Line, HasBody: true}
		for _, of := range f.ParamContracts {
			c.Effect = "@" + of.Contract
			c.At = "$" + strconv.Itoa(of.Index+1)
			c.Param = c.At
			p.add(c)
		}
		if f.OwnsReturn {
			c.Effect, c.At, c.Param = "@owns", "", ""
			p.add(c)
		}
	}
}

// Missing is what is declared, and not by a file itself, about the functions the file has only a
// prototype of. contracts and resources are those of the file, prototypes the identities.
func (p *Pool) Missing(contracts []ir.DeclaredContract, resources []ir.Resource, prototypes []string) Contracts {
	seen := map[string]bool{}
	for _, symbol := range prototypes {
		seen[symbol] = true
	}
	own := map[place]bool{}
	for _, c := range contracts {
		own[placeOf(c)] = true
	}
	out := Contracts{DeepFrees: p.all.DeepFrees}
	for _, c := range p.all.Contracts {
		if seen[c.Symbol] && !own[placeOf(c)] {
			out.Contracts = append(out.Contracts, c)
		}
	}
	produced := map[string]bool{}
	for _, r := range resources {
		for _, f := range slices.Concat(r.Alloc, r.Realloc) {
			produced[f] = true
		}
	}
	theirs := func(names []string) (out []string) {
		for _, f := range names {
			if seen[CSymbol(f)] && !produced[f] {
				out = append(out, f)
			}
		}
		return out
	}
	for _, r := range p.all.Families {
		r.Alloc, r.Realloc = theirs(r.Alloc), theirs(r.Realloc)
		if len(r.Alloc) > 0 || len(r.Realloc) > 0 {
			out.Families = append(out.Families, r)
		}
	}
	return out
}
