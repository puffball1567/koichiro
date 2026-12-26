package cfront

import ()

// Annotation plugin registry. Collectors self-register by keyword, so adding /
// changing / removing an annotation is one self-contained ann_*.go file (+ one
// line in registerBuiltinAnnotations). No edit to the dispatch or the engine is
// needed.
//
// Two registration styles:
// * `registerCollector` — a custom handler (the collection IS the effect, e.g.
// advisory annotations) or a decl-marker that writes the generic declMarkers.
// * the declarative contract registrars (`registerArgContract` etc.) — for
// ownership contracts whose effect is uniform: each just records the keyword
// in a kind-table and wires the generic raw collector. The resolver in
// frontend_c then binds raw sites to functions generically (no per-annotation
// resolve proc). Adding an ownership contract is one line here, no engine edit.
type annArgs struct {
	// everything a collector needs from one comment token
	kw   string
	body string
	pa   string
	rest string
	file string
	line int
}

type collectProc = func(*declared, annArgs)

var collectors map[string]func(*declared, annArgs)

var argContractKinds map[string]instrKind

// keyword -> callsite arg instr
var bodyContractKinds map[string]instrKind

// keyword -> body param seed instr
var returnContractKinds map[string]returnKind

// keyword -> return-value kind
var funcFlagKws map[string]string

// keyword -> the func flag it sets
// ("must_use" / "nothrow")

// Called at module-init time from each annotation plugin.
func registerCollector(keyword string, p func(*declared, annArgs)) {
	put(&collectors, keyword, p)
}

func runCollector(ctx *declared, kw string, a annArgs) bool {
	// Dispatch to a registered collector; true if one handled the keyword.
	if has(collectors, kw) {
		collectors[kw](ctx, a)
		return true
	}
	return false
}

// Every directive keyword a plugin has registered a collector for (ownership /
// null-safety / advisory). The single source of truth for the plugin-provided
// half of the annotation vocabulary — consumed by `koichiro strip` so it removes
// exactly what `scanCommentTokens` recognises (no drift). Call after
// `registerBuiltinAnnotations()` so the table is populated.
func registeredKeywords() (result []string) {
	for _, k := range sortedKeys(collectors) {
		result = append(result, k)
	}
	return result
}

// --- generic ownership-contract registration --------------------------------

// Shared collector for every declarative contract keyword: it just records the
// raw site (keyword from `a.kw`); the resolver binds it to a function later.
func rawCollector(ctx *declared, a annArgs) {
	k1_ := a.kw
	v2_ := ctx.rawAnn[k1_]
	v2_ = append(v2_, rawSite{a.file, a.line, a.pa})
	put(&ctx.rawAnn, k1_, v2_)
}

func ensureRawCollector(kw string) {
	if !has(collectors, kw) {
		put(&collectors, kw, rawCollector)
	}
}

// `@frees(p)` -> ikFree, `@moves(p)` -> ikMove at the callsite arg `p`.
func registerArgContract(kw string, instr instrKind) {
	put(&argContractKinds, kw, instr)
	ensureRawCollector(kw)
}

// `@frees(p)` -> ikObligation, `@borrows(p)` -> ikBorrow seeded on body param `p`.
func registerBodyContract(kw string, instr instrKind) {
	put(&bodyContractKinds, kw, instr)
	ensureRawCollector(kw)
}

// `@owns` -> rcOwned, `@arena_alloc` -> rcArenaFromArg on the call's result.
func registerReturnContract(kw string, rk returnKind) {
	put(&returnContractKinds, kw, rk)
	ensureRawCollector(kw)
}

// `@must_use` -> a boolean flag on the function (discarded call = finding);
// `@nothrow` -> the "nothrow" flag (a call to it is not an unwinding exit).
func registerFuncFlag(kw string, flag string) {
	put(&funcFlagKws, kw, flag)
	ensureRawCollector(kw)
}

// --- queries used by the generic resolver ------------------------------------
func lookupArgContract(kw string) tHasInstr {
	if has(argContractKinds, kw) {
		return tHasInstr{true, argContractKinds[kw]}
	} else {
		return tHasInstr{false, ikUse}
	}
}

func lookupBodyContract(kw string) tHasInstr {
	if has(bodyContractKinds, kw) {
		return tHasInstr{true, bodyContractKinds[kw]}
	} else {
		return tHasInstr{false, ikUse}
	}
}

func lookupReturnContract(kw string) tHasKind {
	if has(returnContractKinds, kw) {
		return tHasKind{true, returnContractKinds[kw]}
	} else {
		return tHasKind{false, rcOwned}
	}
}

func lookupFuncFlag(kw string) tHasName {
	if has(funcFlagKws, kw) {
		return tHasName{true, funcFlagKws[kw]}
	} else {
		return tHasName{false, ""}
	}
}
