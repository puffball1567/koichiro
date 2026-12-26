package cfront

import (
	"maps"
	"slices"
)

// What the files of one run declare to each other. A contract written at a function's definition
// holds for every caller, also for one whose own declaration of the function says nothing: a header
// without annotations, or a library that comes as a description. Functions are matched by the
// identity of the declaration (its USR), not by name, so one C++ overload is never taken for another.
var argumentKinds = []string{"@frees", "@borrows", "@moves", "@adopts"}

type sharedContracts struct {
	contracts []contractDecl
	families  []resource
	// allocator families, by the C functions they name
	deepFrees set[string]
	// releases that release the object's owned fields too
}

func cSymbol(name string) string {
	return "c:@F@" + name
}

// The identity of a function with C linkage.
func place(c contractDecl) string {
	// What a contract is about. A parameter has one ownership effect, whichever word says it.
	var t1_ string
	if slices.Contains(argumentKinds, c.effect) {
		t1_ = "argument"
	} else {
		t1_ = c.effect
	}
	return c.symbol + "|" + t1_ + "|" + c.at
}

// What a file has not declared itself about the functions it only sees a prototype of.
func missingIn(s sharedContracts, declared_ []contractDecl, resources []resource, prototypes set[string]) (result sharedContracts) {
	own := set[string]{}
	for _, c := range declared_ {
		incl(&own, place(c))
	}
	for _, c := range s.contracts {
		if has(prototypes, c.symbol) && !has(own, place(c)) {
			result.contracts = append(result.contracts, cloneContractDecl(c))
		}
	}
	result.deepFrees = maps.Clone(s.deepFrees)
	produced := set[string]{}
	for _, r := range resources {
		for _, f := range slices.Concat(r.allocIds, r.reallocIds) {
			incl(&produced, f)
		}
	}
	for _, r := range s.families {
		r2 := cloneResource(r)
		theirs := func(names []string) (result []string) {

			for _, f := range names {
				if has(prototypes, cSymbol(f)) && !has(produced, f) {
					result = append(result, f)
				}
			}
			return result
		}
		r2.allocIds = theirs(r2.allocIds)
		r2.reallocIds = theirs(r2.reallocIds)
		if len(r2.allocIds) > 0 || len(r2.reallocIds) > 0 {
			result.families = append(result.families, cloneResource(r2))
		}
	}
	return result
}

func isEmpty(s sharedContracts) bool {
	return len(s.contracts) == 0 && len(s.families) == 0
}
