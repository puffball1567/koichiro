package cfront

import (
	"slices"
	"strings"
)

// What the annotations of one file declare, before any of it is bound to the code below it.
//
// An annotation is text at a line. Reading it needs nothing of the language it stands in, so the
// readers in annotations.go and the ann_*.go files fill this record. Which
// function or field a site belongs to is for the side that knows the code to say.

type returnKind int

const (
	// What a `return`-value contract makes the call result at the assignment.
	rcOwned returnKind = iota
	// `@owns`: the call returns a fresh owned obligation (factory)
	rcArenaFromArg
)

// `@arena_alloc`: the result borrows from the arena passed as arg 1
var returnKindNames = []string{"rcOwned", "rcArenaFromArg"}

func (x returnKind) String() string { return returnKindNames[x] }

type returnContract struct {
	kind returnKind
}

// one raw annotation site, before binding to a function (collectors append these)
type declared struct {
	prog     program
	ownerRes map[string]string
	// owner var name -> resource name (from @mem)
	memByLine []tF0F1
	// (decl line, resource name) for nearest-above fallback
	memElsewhere map[string][]tF0F1
	// the same for the files included, by file
	moveLines []int
	// lines carrying a `@move` annotation
	copyLines map[int]string
	// line carrying `@copy` -> resource name ("" if unspecified)
	drainLines map[int]string
	// line carrying `@drains(head)` -> the head handle's NAME:
	// the loop at (or just below) that line releases every
	// element of the intrusive collection rooted there
	namedContracts []tFnKwParam
	// `@contract <Fn> { frees: p, borrows: q }` — an ownership
	// contract declared BY NAME instead of above a declaration,
	// so a project you may not edit can be contracted from a
	// comment-only overlay header. Each entry is one (function,
	// keyword, parameter) triple; the resolver binds them to
	// every matching signature exactly as the inline form does,
	// body obligation included — so it is checked, not trusted.
	listTypes map[string]string
	// record type name -> its `link:` field, from
	// `@list <Type> { link: <field> }`: the collection is a
	// property of the TYPE, so it reaches allocations made
	// through a project's own `@allocator` family too
	declMarkers map[int]instrKind
	// decl line -> IR to emit on that decl (generic
	// decl-marker store: @nullable -> ikNullable, etc.)
	rawAnn map[string][]rawSite
	// keyword -> raw annotation sites
	customAllocRes map[string]string
	// `@allocator` alloc-fn name -> the resource its
	// result owns. A project's own malloc wrappers declared
	// ONCE become vocabulary: every call site is a tracked
	// allocation of a DECLARED resource (so an unreleased one
	// is a definite LEAK, and releasing it with the wrong
	// function is WRONG_DEALLOCATOR) — no per-site `@mem`.
	customRealloc set[string]
	// `@allocator ... { realloc: f }` — continues an obligation
	freeReturnsNull set[string]
	// release functions DECLARED to return NULL, so the
	// `p = release(p)` idiom leaves p null (owning nothing,
	// and releasing it again is the defined no-op)
	arenaCreate map[string]string
	// arena create-fn name -> arena resource name (`@arena`)
	arenaAlloc set[string]
	// arena alloc-fn names (`p = alloc(R,...)` borrows from R)
	deallocators set[string]
	// callee names that count as a release (free + declared free:)
	lockOrders []tLineAB
	// `@lock_order(a < b)` declarations
	initSites []tFileLine
	// `@initcheck` opt-in marker locations
	raiiNames set[string]
	// `@raii(Name)`: owner classes declared by NAME
	validAfterMoveNames set[string]
	// `@valid_after_move(Name)`: classes declared by NAME
	validAfterMoveSites []tFileLine
	// `@valid_after_move` marker locations
	raiiSites []tFileLine
	// `@raii` marker locations: the class / struct /
	// class template declared just below each is an RAII OWNER
	// type (unique_ptr / kir_owned_scalar) whose instances own a
	// resource their destructor releases at scope exit
	typecheckSites []tFileLine
	// `@typecheck` opt-in marker locations
	// (tagged-union type-confusion axis; resolved like spatialSites).
	variantSites []tFileLineSpec
	// `@variant(member : tag ==
	// value)` sites — a union member is the active variant only when
	// the discriminant `tag == value`. Resolved per function.
	concurrentSites []tFileLine
	// `@threadsafe` opt-in marker locations
	// (lock-discipline axis; resolved like spatialSites — to a
	// function below, or file-level). Gates `@guarded_by` access.
	guardedBySites []tFileLineSpec
	// `@guarded_by(field: lock)`
	// sites in the GATING form (a `:` present): the field is a data
	// race unless `lock` is held at every access. Resolved per
	// function. The single-arg form (`@guarded_by(lock)` on a struct
	// member) is collected in guardedMemberSites and bound by type.
	guardedMemberSites []tFileLineLockName
	// single-arg
	// `@guarded_by(lock)` sites — on a STRUCT MEMBER declaration, the
	// sibling field `lock` guards it. resolveGuardedMembers binds each
	// to the nearest field's decl USR; at an access `base->field` the
	// lock `base->lock` must be held (the per-instance, type-bound
	// version of the two-arg form). In a `@threadsafe` scope it GATES
	// (UNGUARDED_ACCESS); otherwise it stays advisory.
	setOnceSites []tFileLine
	// `@set_once` on a struct member
	unsharedSites []tFileLineNames
	// `@unshared(a, b)`
	confinedSites []tFileLine
	// `@confined` on a struct or a variable
	confinedNames set[string]
	// ... the struct names of `@confined(A, B)`
	sectionSites []tFileLineNameLock
	// `@lock_start(name: lock)` / `@lock_end(name)`
	lockClassSites []tFileLineName
	// `@lock_class(X)` sites — on a
	// lock DECLARATION (a global var), naming the lock's identity
	// CLASS. Resolves the USR<->class so every acquire/contract keys
	// by the author's class string (no USR / no same-name collision).
	fnCallsSites []tFileLineSpec
	// `@calls(f, g, ...)` sites — on
	// a function-pointer DECLARATION (var / field / param), naming
	// the exhaustive set of functions it may point to (v3 stage 4).
	acquireSites []tFileLineExpr
	// `@acquires(lock)` sites — in a
	// `@threadsafe` scope a VERIFIED lock-balance contract (the lock
	// is left held at exit); outside one it stays advisory (t42).
	releaseSites []tFileLineExpr
	// `@releases(lock)` sites — in a
	// `@threadsafe` scope the lock is held at entry and must be
	// released before return; outside one it stays advisory.
	requiresLockSites []tFileLineExpr
	// `@requires_lock(m)`
	// sites — a callee precondition: every call site in a
	// `@threadsafe` caller must hold `m`. Bound to the callee below.
	koichiroSites []tFileLine
	// `@koichiro` opt-in marker locations
	// (resolved to a function below, or file-level)
	spatialSites []tFileLine
	// `@spatial` opt-in marker locations
	// (bounds axis; resolved like koichiroSites)
	countedBySites []tFileLineSpec
	// `@counted_by(buf: size,
	// …)` sites: declares a pointer/array PARAMETER is sized by
	// another parameter (the `(ptr, len)` pair ubiquitous in C
	// APIs). Resolved to per-function (bufKey -> sizeKey) pairs.
	uniqueSites []tFileLineSpec
	// `@unique(p, q)` sites
	refSites []tFileLine
	// `@refcheck` opt-in marker locations
	invalidatesSites []tFileLineSpec
	// `@invalidates(p)` sites
	preservesSites []tFileLineSpec
	// `@preserves(p)` sites
	returnsIntoSites []tFileLineSpec
	// `@returns_into(p)` sites
	distinctSites []tFileLineSpec
	// `@distinct(a, b)` sites
	invariantSites []tFileLineSpec
	// `@invariant(lvalue rel
	// expr)` sites: a declared data-structure invariant relating a
	// PROTECTED field/var to a size (the jsmn `toknext <= num_tokens`).
	maintainsLines set[int]
	// lines carrying `@maintains(...)` — a write here is a declared,
	// invariant-preserving write (so it is not UNGUARDED_INVARIANT_WRITE).
	gotoNoreturnLines set[int]
	// lines carrying `@goto_noreturn` — the label on (or
	// just below) such a line is a non-returning terminus
	gotoFinallyLines set[int]
	// lines carrying `@goto_finally` — the label on (or just
	// below) such a line is the cleanup convergence funnel
	gotoBackwardLines set[int]
}

// lines carrying `@goto_backward` — the goto on that line
// is a declared loop back-edge (modelled via the fixpoint)
func commentBody(text string) string {
	// Strip the `//` or `/* */` delimiters, returning the trimmed inner text.
	s := strip(text)
	if strings.HasPrefix(s, "//") {
		s = s[2:]
	} else if strings.HasPrefix(s, "/*") {
		s = s[2:]
		if strings.HasSuffix(s, "*/") {
			s = s[:len(s)-3+1]
		}
	}
	return strip(s)
}

const annBindWindow = 6

// How many lines below an annotation comment its function may start. Each resolver
// binds an annotation to the NEAREST function below it (smallest fn.line >= site.line)
// within this window — the window only caps an orphan annotation from binding to a
// far-away function. 6 accommodates several STACKED annotations on one function (e.g.
// `@counted_by` + two `@invariant` lines on jsmn-style code), which a tight window dropped.
func ownerTail(varName string) string {
	// The last component of an owner path: `b->data` / `s.data` / `X::data` -> `data`. A `@mem`
	// declares the FIELD it owns (`owner: data`) above `b->data = malloc(…)`, so the declaration
	// and the allocation site spell the same object differently.
	t := varName
	for _, sep := range []string{"->", "::", "."} {
		at := strings.LastIndex(t, sep)
		if at >= 0 {
			t = t[at+len(sep):]
		}
	}
	return t
}

func resourceFor(ctx *declared, varName string, line int, isNew int, file string) string {
	// Resolve which declared resource an allocation belongs to: the nearest @mem ABOVE the line
	// whose `owner` names this variable — by its full spelling or by its last path component, so
	// `owner: data` covers `b->data = malloc(…)`. Nearest-above and not merely "any @mem naming
	// it", because the same owner name recurs in every function of a file (`data` in every Juliet
	// function) and picking the LAST one brought its deallocator with it: a false
	// WRONG_DEALLOCATOR. Else any @mem naming it.
	//
	// Else the nearest @mem above whatever it owns — one declaration per resource KIND, several
	// locals of that kind (`char *n = new char[8];` beside the member the class declares). That
	// last step is a guess about identity, so it is held to the one thing the site does state:
	// the allocation FLAVOUR. A `new` cannot belong to a resource released by `free`, nor a
	// `malloc` to one released by `delete`. Without that check `Base *obj = new Base;` next to an
	// unrelated `@mem … { free: free, owner: data }` took on THAT resource's identity and
	// `delete obj` read as WRONG_DEALLOCATOR against a resource it has nothing to do with.
	// An allocation nothing names at all resolves to "" — UNKNOWN_RESOURCE, declare it.
	//
	// `file`: the included file `line` is a line of, where it is not one of the file analysed.
	var declared_ []tF0F1
	if has(ctx.memElsewhere, file) {
		declared_ = slices.Clone(ctx.memElsewhere[file])
	} else {
		declared_ = slices.Clone(ctx.memByLine)
	}
	best := ""
	bestLine := -1
	tail := ownerTail(varName)
	for _, el2_ := range declared_ {
		l := el2_.f0
		name := el2_.f1
		if l <= line && l > bestLine {
			owner := ctx.prog.resources[name].ownerId
			if owner == varName || owner == tail {
				best = name
				bestLine = l
			}
		}
	}
	if len(best) > 0 {
		return best
	}
	if has(ctx.ownerRes, varName) {
		return ctx.ownerRes[varName]
	}
	bestLine = -1
	for _, el3_ := range declared_ {
		l := el3_.f0
		name := el3_.f1
		if l <= line && l > bestLine {
			if isNew >= 0 {
				f := ctx.prog.resources[name].freeId
				byDelete := strings.HasPrefix(f, "delete")
				if !(byDelete == (isNew == 1)) {
					continue
				}
			}
			best = name
			bestLine = l
		}
	}
	return best
}
