package engine

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// allocSet is the set of states an origin may be in: after a join, several are possible.
type allocSet uint8

const (
	asOwned      allocSet = 1 << iota // this function still has to release it
	asFreed                           // it was released
	asMoved                           // it was handed over
	asMaybeFreed                      // it was passed to a function with no contract that is seen to release it
	asEscaped                         // it went where it is not followed; already reported
	asAdopted                         // its release was taken over; it can still be used
)

func (s allocSet) has(x allocSet) bool { return s&x != 0 }

type nullKind uint8

const (
	nkNonNull nullKind = iota
	nkMaybe
	nkNull
)

type (
	stateMap  map[int]allocSet
	nullState map[string]nullKind

	// reallocLink ties the result of a realloc and its source until the result is tested.
	reallocLink struct {
		other, srcDisp, resDisp string
		line                    int
		isResult                bool
	}
	// predFact is what is known of an unchanging condition variable: its value, or that it is not 0.
	predFact struct {
		exact bool
		val   int
	}
	maybeFreedAt struct {
		callee string
		line   int
	}
)

// fieldsOf returns the handles of the members of base, in order.
func fieldsOf(varOrigin map[string]int, base string) []string {
	prefix := base + "::"
	var fields []string
	for k := range varOrigin {
		if strings.HasPrefix(k, prefix) {
			fields = append(fields, k)
		}
	}
	slices.Sort(fields)
	return fields
}

// owned returns the origins below limit that are still to be released, in the order they were made.
// The head of a loop can hold origins of an earlier pass that the current one has not made yet.
func (st stateMap) owned(limit int) []int {
	var out []int
	for o, s := range st {
		if o < limit && s.has(asOwned) {
			out = append(out, o)
		}
	}
	slices.Sort(out)
	return out
}

// flow is what is known about resources and null at a point of a path.
type flow struct {
	st  stateMap
	nst nullState
}

func (f flow) clone() flow { return flow{maps.Clone(f.st), maps.Clone(f.nst)} }

// bindings is what the handles refer to at a point of a path.
type bindings struct {
	varOrigin         map[string]int  // the origin each handle refers to
	interiorVar       map[string]bool // the handles that point into the middle of a block
	interiorOff       map[string]int  // ... and how far
	unknownOrigin     set[string]     // handles of values that are not followed
	ambiguousHandles  set[string]     // handles that name different objects on different paths
	reallocTie        map[string]reallocLink
	staleAfterRealloc set[string]
	movedHandles      map[string]int // names given up, with the origin they referred to
}

func newBindings() bindings {
	return bindings{map[string]int{}, map[string]bool{}, map[string]int{}, set[string]{}, set[string]{},
		map[string]reallocLink{}, set[string]{}, map[string]int{}}
}

// clone is the one way to a second set of bindings: paths must not share a map.
func (b bindings) clone() bindings {
	return bindings{
		varOrigin:         maps.Clone(b.varOrigin),
		interiorVar:       maps.Clone(b.interiorVar),
		interiorOff:       maps.Clone(b.interiorOff),
		unknownOrigin:     maps.Clone(b.unknownOrigin),
		ambiguousHandles:  maps.Clone(b.ambiguousHandles),
		reallocTie:        maps.Clone(b.reallocTie),
		staleAfterRealloc: maps.Clone(b.staleAfterRealloc),
		movedHandles:      maps.Clone(b.movedHandles),
	}
}

// pathState is everything kept of a path for the place it joins others.
type pathState struct {
	flow
	bindings
}

func (p pathState) clone() pathState { return pathState{p.flow.clone(), p.bindings.clone()} }

// settled returns the path without the origins that are done and have no handle.
func (p pathState) settled() pathState {
	p = p.clone()
	dropOrphanedFreed(p.st, p.varOrigin)
	return p
}

// deposit is what holds where an exception is thrown. It is not changed afterwards.
type deposit struct {
	flow
	ty string
}

// world is what is known about the origins, beside the state of a path. A loop starts each pass
// from the same one, so that origins get the same numbers.
type world struct {
	bindings
	nextOrigin       int
	removedHandles   set[string]
	predFacts        map[string]predFact
	leftover         map[int]int
	listOrigins      set[int]
	listReleased     set[int]
	conflatedOrigins set[int]
	originLink       map[int]string
	localAddrVars    set[string]
	originRes        map[int]string
	originDecl       map[int]int
	originDisp       map[int]string
	fieldBase        map[int]string
	earlier          set[int] // numbers of objects from an earlier turn of a loop
	storedOrigins    set[int] // objects a variable owned before a field of a local struct got them
	baseEscaped      set[string]
	contractOrigins  set[int]
	borrowedOrigins  set[int]
	leakedOrigins    set[int]
	throwReported    set[int]
	longjmpReported  set[int]
	arenaObjects     set[int]
	raiiOrigins      set[int]
	fieldOrigins     set[int]
	undeclaredParams set[int]
	arenaOf          map[int]int
	maybeFreedBy     map[int]maybeFreedAt
	nulledByRelease  set[string]
	tryFrames        [][]deposit
	pendingLabels    map[string][]pathState
}

func newWorld() world {
	return world{
		bindings:       newBindings(),
		removedHandles: set[string]{}, predFacts: map[string]predFact{}, leftover: map[int]int{},
		listOrigins: set[int]{}, listReleased: set[int]{}, conflatedOrigins: set[int]{},
		originLink: map[int]string{}, localAddrVars: set[string]{}, originRes: map[int]string{},
		originDecl: map[int]int{}, originDisp: map[int]string{}, fieldBase: map[int]string{}, storedOrigins: set[int]{}, earlier: set[int]{},
		baseEscaped: set[string]{}, contractOrigins: set[int]{}, borrowedOrigins: set[int]{},
		leakedOrigins: set[int]{}, throwReported: set[int]{}, longjmpReported: set[int]{},
		arenaObjects: set[int]{}, raiiOrigins: set[int]{}, fieldOrigins: set[int]{},
		undeclaredParams: set[int]{}, arenaOf: map[int]int{},
		maybeFreedBy: map[int]maybeFreedAt{}, nulledByRelease: set[string]{},
		pendingLabels: map[string][]pathState{},
	}
}

func (w world) clone() world {
	c := w
	c.bindings = w.bindings.clone()
	c.removedHandles = maps.Clone(w.removedHandles)
	c.predFacts = maps.Clone(w.predFacts)
	c.leftover = maps.Clone(w.leftover)
	c.listOrigins = maps.Clone(w.listOrigins)
	c.listReleased = maps.Clone(w.listReleased)
	c.conflatedOrigins = maps.Clone(w.conflatedOrigins)
	c.originLink = maps.Clone(w.originLink)
	c.localAddrVars = maps.Clone(w.localAddrVars)
	c.originRes = maps.Clone(w.originRes)
	c.originDecl = maps.Clone(w.originDecl)
	c.originDisp = maps.Clone(w.originDisp)
	c.fieldBase = maps.Clone(w.fieldBase)
	c.storedOrigins = maps.Clone(w.storedOrigins)
	c.earlier = maps.Clone(w.earlier)
	c.baseEscaped = maps.Clone(w.baseEscaped)
	c.contractOrigins = maps.Clone(w.contractOrigins)
	c.borrowedOrigins = maps.Clone(w.borrowedOrigins)
	c.leakedOrigins = maps.Clone(w.leakedOrigins)
	c.throwReported = maps.Clone(w.throwReported)
	c.longjmpReported = maps.Clone(w.longjmpReported)
	c.arenaObjects = maps.Clone(w.arenaObjects)
	c.raiiOrigins = maps.Clone(w.raiiOrigins)
	c.fieldOrigins = maps.Clone(w.fieldOrigins)
	c.undeclaredParams = maps.Clone(w.undeclaredParams)
	c.arenaOf = maps.Clone(w.arenaOf)
	c.maybeFreedBy = maps.Clone(w.maybeFreedBy)
	c.nulledByRelease = maps.Clone(w.nulledByRelease)
	c.tryFrames = slices.Clone(w.tryFrames)
	for i, frame := range c.tryFrames {
		c.tryFrames[i] = slices.Clone(frame)
	}
	c.pendingLabels = maps.Clone(w.pendingLabels)
	for label, paths := range c.pendingLabels {
		c.pendingLabels[label] = slices.Clone(paths)
	}
	return c
}

// lineFacts are the lines of a file that declare something, to be looked up.
type lineFacts struct{ vouched, escapes, reallocs, moves set[int] }

// analyzer runs the ownership check on the functions of a program, one after the other.
type analyzer struct {
	world
	prog            *program
	lines           lineFacts
	contractKind    map[int]string
	curNothrow      bool
	curCovered      bool
	curReturned     set[string] // the resources the function returns
	curReleases     set[string] // the operations it releases its parameters with
	landingDeposits map[int][]pathState
	landingLines    map[int]int
	skippedReported set[string]
	clobberLine     map[string]int
	clobberReported set[string]
	hasFinally      bool
	passedFinally   bool
	finallyName     string
	gotoMode        bool
	modelledGotos   set[*stmt]
	breakStates     []pathState
	continueStates  []pathState
	silent          bool // a pass over a loop that is not the last one
	diags           []Finding
}

func has[K comparable, V any](m map[K]V, k K) bool {
	_, ok := m[k]
	return ok
}

func get[K comparable, V any](m map[K]V, k K, otherwise V) V {
	if v, ok := m[k]; ok {
		return v
	}
	return otherwise
}

func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}

func (a *analyzer) addDiag(line int, code, msg string, severity ...Severity) {
	if a.silent {
		return
	}
	f := Finding{Line: line, Code: code, Message: msg}
	if len(severity) > 0 {
		f.Severity = severity[0]
	}
	a.diags = append(a.diags, f)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s) // the numbers of a lowered operand are written by lower.go
	return n
}
