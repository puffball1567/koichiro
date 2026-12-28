package cfront

import (
	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/share"
)

// Options says what is wanted of a file.
type Options struct {
	Effects     bool            // the facts of the configured checks too; compiler warnings are then refused like errors
	EffectsOnly bool            // those facts and nothing else
	AllFacts    bool            // also the facts of checks that run on no function of the file
	Interface   bool            // also the declarations of the file, by name
	Shared      share.Contracts // what other files declare
}

// Unit is what was read from a file.
type Unit struct {
	*ir.Description
	Prototypes []string   // the functions it declares and does not define, by identity
	Interface  *Interface // where it was asked for
}

// Describe reads a C or C++ file and says what its functions do.
func Describe(path string, args []string, o Options) (Unit, error) {
	effects := o.Effects || o.EffectsOnly
	var names *Interface
	if o.Interface {
		names = new(Interface)
	}
	prog, err := parseUnit(path, args, effects, sharedOf(o.Shared), names)
	if err != nil {
		return Unit{}, err
	}
	u := Unit{Description: &ir.Description{File: path}, Prototypes: sorted(prog.prototypes), Interface: names}
	if !o.EffectsOnly {
		if u.Description, err = emitIr(prog, path, o.AllFacts); err != nil {
			return Unit{}, err
		}
	}
	if effects {
		if u.Effects, err = emitEffects(&prog.effects); err != nil {
			return Unit{}, err
		}
	}
	return u, nil
}

// sharedOf brings what other files declare into the form the front end works with.
func sharedOf(c share.Contracts) sharedContracts {
	s := sharedContracts{deepFrees: set[string]{}}
	for _, x := range c.Contracts {
		s.contracts = append(s.contracts, contractDecl{fn: x.Fn, effect: x.Effect, param: x.Param,
			positions: x.Positions, symbol: x.Symbol, at: x.At, external: x.External, file: x.File,
			line: x.Line, hasBody: x.HasBody, viaOverlay: x.ViaOverlay})
	}
	for _, r := range c.Families {
		f := resource{name: r.Name, sizeId: r.Size, freeIds: r.Free, allocIds: r.Alloc, reallocIds: r.Realloc,
			nullingFreeIds: r.NullingFree, ownerId: r.Owner, linkId: r.Link, declLine: r.Line}
		if len(r.Free) > 0 {
			f.freeId = r.Free[0]
		}
		s.families = append(s.families, f)
	}
	for _, f := range c.DeepFrees {
		s.deepFrees[f] = true
	}
	return s
}

// parseUnit is parseCFile with the refusals of the front end as an error.
func parseUnit(path string, args []string, effects bool, shared sharedContracts, names *Interface) (prog *program, err error) {
	if err := clang.Load(); err != nil {
		return nil, err
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *cFrontError:
			err = e
		default:
			panic(e)
		}
	}()
	p := parseCFile(path, args, effects, shared, names)
	return &p, nil
}
