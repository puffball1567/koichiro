package cfront

import (
	"strings"
)

// Advisory annotations: lock-discipline / freeform intents the deterministic
// engine does NOT decide. Each emits a `severity: advisory` finding for the
// AI/human review layer (never gates). A self-contained plugin: to add one,
// write the handler and a registerCollector line in registerAdvisory.

// Two forms, BOTH gating in a `@threadsafe` scope. `@guarded_by(field: lock)` (a `:` present)
// binds per FUNCTION (the field/lock operands resolve to keys against the function's params).
// The single-arg `@guarded_by(lock)` on a STRUCT MEMBER binds per TYPE: the sibling field
// `lock` guards the annotated member, so an access `base->member` must hold `base->lock`.
// resolveGuardedMembers binds it (and falls back to advisory outside a `@threadsafe` scope).
func guardedBy(ctx *declared, a annArgs) {
	if strings.Contains(a.pa, ":") {
		ctx.guardedBySites = append(ctx.guardedBySites, tFileLineSpec{a.file, a.line, a.pa})
	} else {
		ctx.guardedMemberSites = append(ctx.guardedMemberSites, tFileLineLockName{a.file, a.line, a.pa})
	}
}

// A cross-function lock precondition. The site is recorded so the lock-balance pass can
// VERIFY every call site in a `@threadsafe` caller holds the lock (REQUIRED_LOCK_NOT_HELD).
// The advisory is still emitted (it sits on the callee decl, not a @threadsafe-gated site) so
// a non-thread-safe consumer / a bare prototype keeps the old reviewer hint (t42).
func requiresLock(ctx *declared, a annArgs) {
	ctx.requiresLockSites = append(ctx.requiresLockSites, tFileLineExpr{a.file, a.line, a.pa})
	ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: a.line, code: "REQUIRES_LOCK", msg: "advisory: callers must already hold '" + a.pa + "' when calling this. Reviewer: verify every call site holds it."})
}

// In a `@threadsafe` scope this becomes a VERIFIED lock-balance contract (the lock is left
// held at exit — an intentional hand-off, not a leak). Outside one it stays advisory. The
// site is recorded here; resolveLockContracts decides which, once @threadsafe is resolved.
func acquires(ctx *declared, a annArgs) {
	ctx.acquireSites = append(ctx.acquireSites, tFileLineExpr{a.file, a.line, a.pa})
}

// In a `@threadsafe` scope the lock is held at entry (the caller's contract) and must be
// released before return; outside one it stays advisory. See acquires.
func releases(ctx *declared, a annArgs) {
	ctx.releaseSites = append(ctx.releaseSites, tFileLineExpr{a.file, a.line, a.pa})
}

func llm(ctx *declared, a annArgs) {
	ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: a.line, code: "LLM_REVIEW", msg: "advisory (author note for AI review): " + a.rest})
}

// `@lock_class(X)` on a lock DECLARATION names the lock's identity class. resolveLockClasses
// binds it to the declared lock (CHECKED: derived from the decl, not trusted) so every acquire
// and contract keys by the author's class string X — sidestepping USR/display ambiguity and
// `static` same-name collisions, and making cross-function / cross-file identity stable.
func lockClass(ctx *declared, a annArgs) {
	if len(a.pa) > 0 {
		ctx.lockClassSites = append(ctx.lockClassSites, tFileLineName{a.file, a.line, a.pa})
	}
}

// `@calls(f, g, ...)` on a function-pointer DECLARATION names the exhaustive set of functions it
// may point to. resolveFnptrTargets binds it to the nearest fnptr decl; an indirect call then
// resolves through the set (CHECKED: an assignment outside it is UNDECLARED_FN_TARGET, and a
// lock-holding call through a pointer with no set is UNDECLARED_INDIRECT_CALL — v3 stage 4).
func calls(ctx *declared, a annArgs) {
	if len(a.pa) > 0 {
		ctx.fnCallsSites = append(ctx.fnCallsSites, tFileLineSpec{a.file, a.line, a.pa})
	}
}

// `@set_once` on a struct member: written before the object is shared, only read afterwards.
// The reads need no lock; every write is checked (SET_ONCE_WRITTEN) in a `@threadsafe` scope.
func setOnce(ctx *declared, a annArgs) {
	ctx.setOnceSites = append(ctx.setOnceSites, tFileLine{a.file, a.line})
}

// `@unshared(s)` on a function: while it runs, no other thread can reach the object the
// parameter, local or global `s` designates (it is being set up, or torn down). Its fields
// need no lock until it is handed to a thread or stored where one can find it.
func unshared(ctx *declared, a annArgs) {
	if len(a.pa) > 0 {
		ctx.unsharedSites = append(ctx.unsharedSites, tFileLineNames{a.file, a.line, a.pa})
	}
}

// `@confined` on a struct: each object of it is used by one thread at a time; on a variable:
// only one thread uses it. `@confined(Name)` names a struct that cannot be annotated.
func confined(ctx *declared, a annArgs) {
	if len(a.pa) == 0 {
		ctx.confinedSites = append(ctx.confinedSites, tFileLine{a.file, a.line})
	} else {
		for _, n := range strings.Split(a.pa, ",") {
			incl(&ctx.confinedNames, strings.ReplaceAll(strip(n), "struct ", ""))
		}
	}
}

// `@lock_start(name: lock)` .. `@lock_end(name)`: the data used in between that has no
// declaration of its own is protected by `lock`, there and everywhere else. The name is what
// other files know the protection by; without one, the lock's own spelling is the name.
func lockStart(ctx *declared, a annArgs) {
	text := strings.ReplaceAll(a.pa, " ", "")
	colon := strings.IndexByte(text, ':')
	var t1_ string
	if colon >= 0 {
		t1_ = text[colon+1:]
	} else {
		t1_ = text
	}
	lock := strings.Trim(t1_, "&")
	var t2_ string
	if colon >= 0 {
		t2_ = text[:colon]
	} else {
		t2_ = lock
	}
	ctx.sectionSites = append(ctx.sectionSites, tFileLineNameLock{a.file, a.line, t2_, lock, true})
}

func lockEnd(ctx *declared, a annArgs) {
	ctx.sectionSites = append(ctx.sectionSites, tFileLineNameLock{a.file, a.line, strings.Trim(strings.ReplaceAll(a.pa, " ", ""), "&"), "", false})
}

func registerAdvisory() {
	registerCollector("@confined", confined)
	registerCollector("@lock_start", lockStart)
	registerCollector("@lock_end", lockEnd)
	registerCollector("@set_once", setOnce)
	registerCollector("@unshared", unshared)
	registerCollector("@guarded_by", guardedBy)
	registerCollector("@requires_lock", requiresLock)
	registerCollector("@acquires", acquires)
	registerCollector("@releases", releases)
	registerCollector("@lock_class", lockClass)
	registerCollector("@calls", calls)
	registerCollector("@llm", llm)
}
