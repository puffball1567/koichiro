package engine

import (
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/share"
)

// Declared is what one file declares, in its description and in the comments that come with it.
type Declared struct {
	Err       error // why the file is refused; the rest is then empty
	Contracts []ir.DeclaredContract
	Resources []ir.Resource // by name
	DeepFrees []string
	Functions []DeclaredFunction
}

// DeclaredFunction is a function the file defines, with the contracts it states.
type DeclaredFunction struct {
	Name, File     string
	Line           int
	IsStatic       bool
	OwnsReturn     bool
	ParamContracts []ir.ParamContract
}

// Declarations returns what each file of a run declares, without checking anything. A file is
// refused where Analyze refuses it.
func Declarations(inputs []Input) []Declared {
	known := sharedContracts(inputs)
	all := make([]Declared, len(inputs))
	for i, in := range inputs {
		all[i] = declarations(in, known)
	}
	return all
}

func declarations(in Input, known callContracts) Declared {
	if in.Err != nil {
		return Declared{Err: in.Err}
	}
	p, err := lower(in, known, false)
	if err != nil {
		return Declared{Err: err}
	}
	d := Declared{Contracts: p.Contracts, DeepFrees: p.DeepFrees}
	for _, name := range sortedKeys(p.resources) {
		d.Resources = append(d.Resources, p.resources[name])
	}
	for _, fn := range p.funcs {
		d.Functions = append(d.Functions, DeclaredFunction{Name: fn.name, File: fn.file, Line: fn.line,
			IsStatic: fn.IsStatic, OwnsReturn: fn.ownsReturn, ParamContracts: fn.ParamContracts})
	}
	return d
}

// Missing returns for each file of a run what the other files declare about the functions it has only a
// prototype of. prototypes holds the identities of those for each file read from source, and nil for a
// description, which is not read again.
func Missing(inputs []Input, prototypes [][]string) []share.Contracts {
	var pool share.Pool
	declared := Declarations(inputs)
	for i, d := range declared {
		if d.Err != nil {
			continue
		}
		var functions []share.Function
		if !inputs[i].FromSource {
			for _, f := range d.Functions {
				functions = append(functions, share.Function(f))
			}
		}
		pool.Add(d.Contracts, d.Resources, d.DeepFrees, functions)
	}
	missing := make([]share.Contracts, len(inputs))
	for i, d := range declared {
		if d.Err == nil && inputs[i].FromSource {
			missing[i] = pool.Missing(d.Contracts, d.Resources, prototypes[i])
		}
	}
	return missing
}
