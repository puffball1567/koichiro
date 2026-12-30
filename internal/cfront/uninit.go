package cfront

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/clang"
)

func (ctx *fnCtx) isNullLit(c clang.CXCursor) bool {
	// Is `c` a null-pointer constant? `NULL` expands to `((void*)0)`, so peel
	// wrappers (UnexposedExpr / ParenExpr / CStyleCastExpr) down to an integer
	// literal; token-match `0` / `NULL` / `nullptr` as a fallback for the bare
	// forms (the macro expansion's tokens are empty).
	if slices.Contains([]string{"0", "NULL", "nullptr"}, ctx.firstTokenSpelling(c)) {
		return true
	}
	cur := c
	for range 16 {
		k := clang.Clang_getCursorKind(cur)
		if k == clang.CkIntegerLiteral {
			return true
		}
		if int(k) == clang.CkUnexposedExpr || int(k) == clang.CkParenExpr || int(k) == clang.CkCStyleCastExpr {
			kids := collectChildren(cur)
			if len(kids) == 0 {
				return false
			}
			cur = kids[len(kids)-1]
		} else {
			return false
		}
	}
	return false
}

// nullTested is nullCondTarget for a member at any depth, or behind a pointer to a local variable.
func (ctx *fnCtx) nullTested(c clang.CXCursor) tKeyDisp {
	if clang.Clang_getCursorKind(c) != clang.CkDeclRefExpr {
		if at := ctx.fieldPath(c); ctx.tracked[at.key] {
			return at
		}
		if at := ctx.addrStoreTarget(c); at.has {
			return tKeyDisp{at.key, at.disp}
		}
		if at := ctx.pointeeSlot(c); ctx.tracked[at.key] {
			return at
		}
	}
	return nullCondTarget(c)
}

func nullCondTarget(c clang.CXCursor) tKeyDisp {
	// The handle a null test is ABOUT: a plain variable, or a one-level field path
	// (`b->blob`, `arr[2]`) — which the engine tracks under exactly the same kind of key, so
	// everything downstream of the narrowing works unchanged. Only the recogniser was
	// variable-only, and the asymmetry showed:
	// if (p == NULL)       p       = malloc(n);   /* clean */
	// if (b->blob == NULL) b->blob = malloc(n);   /* a false overwrite-leak */
	// The second is ImageMagick's `AcquireVirtualMemory`, whose fall-back allocations are each
	// guarded by the field still being NULL.
	if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr {
		return tKeyDisp{clang.ReferencedUsr(c), clang.Spelling(c)}
	}
	return fieldPath(c)
}

// The integer / enum LOCALS and PARAMETERS this function never assigns after their
// declaration and never takes the address of. Such a value cannot change between two tests of
// it, so a branch that learns one is a fact every later statement on that path keeps.
//
// Restricted to locals and parameters on purpose. A FIELD (`c->verbose`) looks just as stable
// in the source and is not: any call in between can write it through the pointer, and koichiro
// would have to prove none does. A local's value can only change by an assignment here or
// through a pointer to it, and both are visible in this body.
func (ctx *fnCtx) scanStableScalars(fn clang.CXCursor) {
	ctx.stableScalars = set[string]{}
	var cands set[string]
	for _, parm := range collectChildren(fn) {
		if clang.Clang_getCursorKind(parm) == clang.CkParmDecl && clang.IsIntegerType(parm) {
			incl(&cands, clang.Usr(parm))
		}
	}
	var written set[string]
	var walk func(ctx *fnCtx, n clang.CXCursor, cands *set[string], written *set[string])
	walk = func(ctx *fnCtx, n clang.CXCursor, cands *set[string], written *set[string]) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkVarDecl && clang.IsIntegerType(n) && !slices.Contains([]int{clang.ScStatic, clang.ScExtern}, int(clang.Clang_Cursor_getStorageClass(n))) {
			// its initialiser is not an assignment
			incl(cands, clang.Usr(n))
		} else if k == clang.CkBinaryOperator || k == clang.CkCompoundAssign {
			kids := collectChildren(n)
			if len(kids) == 2 && (k == clang.CkCompoundAssign || ctx.binOperator(n) == "=") {
				lhs := unwrap(kids[0])
				if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr {
					incl(written, clang.ReferencedUsr(lhs))
				}
			}
		} else if k == clang.CkUnaryOperator {
			toks := ctx.cursorTokens(n)
			if len(toks) > 0 && (slices.Contains([]string{"&", "++", "--"}, toks[0]) || slices.Contains([]string{"++", "--"}, toks[len(toks)-1])) {
				kids := collectChildren(n)
				if len(kids) == 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
					incl(written, clang.ReferencedUsr(unwrap(kids[0])))
				}
			}
		}
		for _, key := range asmVariables(n) {
			incl(written, key)
		}
		for _, ch := range collectChildren(n) {
			walk(ctx, ch, cands, written)
		}
	}
	for _, ch := range collectChildren(fn) {
		if clang.Clang_getCursorKind(ch) == clang.CkCompoundStmt {
			walk(ctx, ch, &cands, &written)
		}
	}
	for _, k := range sortedKeys(cands) {
		if !has(written, k) {
			incl(&ctx.stableScalars, k)
		}
	}
}

func (ctx *fnCtx) stablePredKey(c clang.CXCursor) string {
	// `c` as a test of a stable scalar, or "" — a bare read of a local / parameter the function
	// never writes. Deliberately narrow: anything else is a condition koichiro cannot correlate.
	u := unwrap(c)
	if clang.Clang_getCursorKind(u) != clang.CkDeclRefExpr {
		return ""
	}
	k := clang.ReferencedUsr(u)
	if has(ctx.stableScalars, k) {
		return k
	} else {
		return ""
	}
}

// `if (x)` / `if (!x)` on a stable scalar: record which branch is the non-zero one, so a
// LATER test of the same scalar on this path takes only the branch that can still happen.
func (ctx *fnCtx) parsePredCond(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	direct := ctx.stablePredKey(cu)
	if len(direct) > 0 {
		s.predKey = direct
		s.predThenNonZero = true
		return
	}
	if clang.Clang_getCursorKind(cu) == clang.CkUnaryOperator && ctx.firstTokenSpelling(cu) == "!" {
		kids := collectChildren(cu)
		if len(kids) == 1 {
			inner := ctx.stablePredKey(kids[0])
			if len(inner) > 0 {
				s.predKey = inner
				s.predThenNonZero = false
			}
		}
	}
}

// Recognise `p`, `!p`, `p == NULL`, `p != NULL` — on a variable or a one-level field path —
// so the engine can narrow the branch. Anything else leaves condKey empty (no narrowing).
func (ctx *fnCtx) parseNullCond(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	if v, ok := ctx.valueOf(cu); ok {
		cu = v
	}
	nullCondTarget := func(c clang.CXCursor) tKeyDisp {
		v, _ := ctx.valueOf(c)
		return ctx.nullTested(v)
	}
	k := clang.Clang_getCursorKind(cu)
	direct := nullCondTarget(cu)
	if len(direct.key) > 0 {
		s.condKey = direct.key
		s.condDisp = direct.disp
		s.condThenNonNull = true
	} else if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(cu) == "!" {
		if kids := collectChildren(cu); len(kids) >= 1 {
			inner := &stmt{}
			if ctx.parseNullCond(kids[0], inner); len(inner.condKey) > 0 {
				s.condKey, s.condDisp, s.condThenNonNull = inner.condKey, inner.condDisp, !inner.condThenNonNull
			}
		}
	} else if k == clang.CkBinaryOperator {
		op := ctx.binOperator(cu)
		if op == "==" || op == "!=" {
			kids := collectChildren(cu)
			if len(kids) == 2 {
				l := nullCondTarget(unwrap(kids[0]))
				r := nullCondTarget(unwrap(kids[1]))
				var v tKeyDisp
				ok := false
				if len(l.key) > 0 && ctx.isNullLit(kids[1]) {
					v = l
					ok = true
				} else if len(r.key) > 0 && ctx.isNullLit(kids[0]) {
					v = r
					ok = true
				}
				if ok {
					s.condKey = v.key
					s.condDisp = v.disp
					s.condThenNonNull = op == "!="
				}
			}
		}
	}
}

// Every pointer a condition proves NON-NULL, per branch, recursing `&&` / `||`. A compound
// guard cannot say which operand is null, so only the non-null side is recorded — and that
// side is all that is needed: C allocates several buffers and guards them together
// (`if ((a == NULL) || (b == NULL)) { cleanup; return; }`), after which both are non-null.
// Without these facts every later use of them was a possibly-null dereference (47 such
// claims in ImageMagick's draw.c, whose extend-the-path macro is exactly this shape).
// `negated` tracks whether we are under a `!`, which swaps the branches.
func (ctx *fnCtx) collectNonNullFacts(cond clang.CXCursor, s *stmt, negated bool) {
	cu := unwrap(cond)
	if v, ok := ctx.valueOf(cu); ok {
		cu = v
	}
	nullCondTarget := func(c clang.CXCursor) tKeyDisp {
		v, _ := ctx.valueOf(c)
		return ctx.nullTested(v)
	}
	k := clang.Clang_getCursorKind(cu)
	add_ := func(key string, disp string, onThen bool) {

		if len(key) == 0 {
			return
		}
		if onThen != negated {
			s.nonNullThen = append(s.nonNullThen, tKeyDisp{key, disp})
		} else {
			s.nonNullElse = append(s.nonNullElse, tKeyDisp{key, disp})
		}
	}
	direct := nullCondTarget(cu)
	if len(direct.key) > 0 {
		// `if (p)` / `if (b->f)` -> THEN
		add_(direct.key, direct.disp, true)
	} else if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(cu) == "!" {
		kids := collectChildren(cu)
		if len(kids) >= 1 {
			ctx.collectNonNullFacts(kids[0], s, !negated)
		}
	} else if k == clang.CkBinaryOperator {
		op := ctx.binOperator(cu)
		kids := collectChildren(cu)
		if op == "&&" || op == "||" {
			// `A && B` proves both on THEN; `A || B` proves both negations on ELSE. Under a `!` the
			// roles swap, which `negated` already carries into the recursion.
			for _, kid := range kids {
				ctx.collectNonNullFacts(kid, s, negated)
			}
		} else if (op == "==" || op == "!=") && len(kids) == 2 {
			l := nullCondTarget(unwrap(kids[0]))
			r := nullCondTarget(unwrap(kids[1]))
			var v tKeyDisp
			ok := false
			if len(l.key) > 0 && ctx.isNullLit(kids[1]) {
				v = l
				ok = true
			} else if len(r.key) > 0 && ctx.isNullLit(kids[0]) {
				v = r
				ok = true
			}
			if ok {
				add_(v.key, v.disp, op == "!=")
			}
		}
	}
}

// CONCURRENCY (v3 stage 3): recognise an address comparison of two pointer variables
// (`if (a < b)`) so the lock-balance pass knows a canonical ordering between them holds on each
// branch. This is what legalises locking two same-class instances: `if (a<b) {lock(a);lock(b);}
// else {lock(b);lock(a);}` acquires the lower-addressed lock first on both paths. Only a bare
// `var <rel> var` is recognised (the recognisable discipline); anything else leaves it unset.
func (ctx *fnCtx) parsePtrCmpCond(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator {
		return
	}
	op := ctx.binOperator(cu)
	if !(op == "<" || op == ">" || op == "<=" || op == ">=") {
		return
	}
	kids := collectChildren(cu)
	if len(kids) != 2 {
		return
	}
	l := unwrap(kids[0])
	r := unwrap(kids[1])
	if clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(r) == clang.CkDeclRefExpr {
		s.condPtrL = clang.ReferencedUsr(l)
		s.condPtrR = clang.ReferencedUsr(r)
		s.condPtrOp = op
	}
}

func (ctx *fnCtx) trylockOf(c clang.CXCursor) tIsTryKeyDisp {
	// If `c` is a recognised `trylock(&m)` call, the lock's identity (key/display); else isTry=false.
	cu := unwrap(c)
	if clang.Clang_getCursorKind(cu) == clang.CkCallExpr && slices.Contains(lockTryAcquirers, clang.Spelling(cu)) {
		// kids[0] = callee ref, kids[1] = &lock
		kids := collectChildren(cu)
		if len(kids) >= 2 {
			tmpTuple := ctx.lockKeyOf(kids[1])
			k := tmpTuple.key
			d := tmpTuple.disp
			if len(k) > 0 {
				return tIsTryKeyDisp{true, k, d}
			}
		}
	}
	return tIsTryKeyDisp{false, "", ""}
}

func isZeroLit(c clang.CXCursor) bool {
	v := constIntValue(c)
	return v.known && v.value == 0
}

// Recognise a `trylock` test so the engine knows the lock is HELD only on the SUCCESS branch
// (trylock returns 0 on success, nonzero on failure). Forms, with the branch that HOLDS:
// `trylock(&m) == 0` / `!trylock(&m)`            -> success on THEN
// `trylock(&m) != 0` / bare `if (trylock(&m))`   -> success on ELSE (nonzero = failure)
// Anything else leaves condLockKey empty (no acquire recognised).
func (ctx *fnCtx) parseTrylockCond(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	// bare `if (trylock(&m))`: truthy = failure
	bare := ctx.trylockOf(cu)
	if bare.isTry {
		s.condLockKey = bare.key
		s.condLockDisp = bare.disp
		s.condLockOnThen = false
		return
	}
	k := clang.Clang_getCursorKind(cu)
	if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(cu) == "!" {
		kids := collectChildren(cu)
		if len(kids) >= 1 {
			// `!trylock(&m)`: success on THEN
			t := ctx.trylockOf(kids[0])
			if t.isTry {
				s.condLockKey = t.key
				s.condLockDisp = t.disp
				s.condLockOnThen = true
			}
		}
	} else if k == clang.CkBinaryOperator {
		op := ctx.binOperator(cu)
		if op == "==" || op == "!=" {
			kids := collectChildren(cu)
			if len(kids) == 2 {
				t := ctx.trylockOf(kids[0])
				lit := kids[1]
				if !t.isTry {
					t = ctx.trylockOf(kids[1])
					lit = kids[0]
				}
				if t.isTry && isZeroLit(lit) {
					s.condLockKey = t.key
					s.condLockDisp = t.disp
					// == 0 success on THEN; != 0 on ELSE
					s.condLockOnThen = op == "=="
				}
			}
		}
	}
}

func subPlus(a int, b int, plus1 bool) tOkV {
	// `a - b (+1 if plus1)`, REFUSING (ok=false) if it would overflow `int`. Bound
	// offsets come from real C integer literals, so an extreme constant (INT64_MAX,
	// 0x7fff…, common in real code) can overflow the offset arithmetic. Refusing then
	// places NO bound — sound (undecidable → stays RED) — instead of crashing.
	// a - b overflows high
	if b < 0 && a > maxInt+b {
		return tOkV{false, 0}
	}
	// a - b underflows low
	if b > 0 && a < minInt+b {
		return tOkV{false, 0}
	}
	r := a - b
	if plus1 {
		if r == maxInt {
			return tOkV{false, 0}
		}
		r++
	}
	return tOkV{true, r}
}

// SPATIAL: given a relational `lhs op rhs` is TRUE, the bound it places on its variable.
// UPPER bound (the variable on the SMALLER side): `v OP limit` with OP in {<,<=} or
// `limit OP v` with OP in {>,>=}, normalised to `value < limit` (const) / `value < sym +
// off` (symbolic). LOWER bound (the variable on the LARGER side, CONSTANT limit only):
// `v >= c` / `v > c` / `c <= v` / `c < v`, normalised to `value >= constLimit` — used to
// discharge the signed-index lower-bound requirement (`i >= 0`).
func (ctx *fnCtx) boundWhenTrue(op string, lhs clang.CXCursor, rhs clang.CXCursor) tHasEff {
	if !(op == "<" || op == "<=" || op == ">" || op == ">=") {
		return tHasEff{false, boundEffect{}}
	}
	ll := ctx.parseLinear(lhs)
	rr := ctx.parseLinear(rhs)
	if !ll.ok || !rr.ok {
		return tHasEff{false, boundEffect{}}
	}
	var varLin tOkKeyDispOff
	var limLin tOkKeyDispOff
	// cursors of the variable / limit sides
	var varCur clang.CXCursor
	var limCur clang.CXCursor
	var nonStrict bool
	if (op == "<" || op == "<=") && len(ll.key) > 0 {
		varLin = ll
		limLin = rr
		nonStrict = op == "<="
		varCur = lhs
		limCur = rhs
	} else if (op == ">" || op == ">=") && len(rr.key) > 0 {
		varLin = rr
		limLin = ll
		nonStrict = op == ">="
		varCur = rhs
		limCur = lhs
	} else {
		// The variable is on the LARGER side -> a LOWER bound. Track it only for a CONSTANT
		// limit (`i >= 0` is the case that matters): `var + varOff >= limConst` -> `var >=
		// limConst - varOff`; `>` adds 1. `varKey OP constKey` is `v >`/`>=` c here.
		var vLin tOkKeyDispOff
		var cLin tOkKeyDispOff
		var strict bool
		if ((op == ">" || op == ">=") && len(ll.key) > 0) && len(rr.key) == 0 {
			// v > / >= const
			vLin = ll
			cLin = rr
			strict = op == ">"
		} else if ((op == "<" || op == "<=") && len(rr.key) > 0) && len(ll.key) == 0 {
			// const < / <= v
			vLin = rr
			cLin = ll
			strict = op == "<"
		} else {
			// symbolic lower bound: not tracked
			return tHasEff{false, boundEffect{}}
		}
		tmpTuple := subPlus(cLin.off, vLin.off, strict)
		okL := tmpTuple.ok
		lowLimit := tmpTuple.v
		if !okL {
			return tHasEff{false, boundEffect{}}
		}
		return tHasEff{true, boundEffect{key: vLin.key, isLower: true, constLimit: lowLimit}}
	}
	// `var + varOff <REL> lim + limOff`  ->  `var < lim + (limOff - varOff [+1 if <=])`
	tmpTuple := subPlus(limLin.off, varLin.off, nonStrict)
	okR := tmpTuple.ok
	rawOff := tmpTuple.v
	if !okR {
		return tHasEff{false, boundEffect{}}
	}
	// OVERFLOW-SAFETY (spatial soundness): the ℤ rewrite above is unsound where the guard's
	// OWN arithmetic misbehaves at runtime. Two hazards, marked and carried to the sink (which
	// knows the access offset and the limit's tracked lower bound) rather than refused here:
	// (1) UNTRUSTED-variable positive offset `var + k`. Whether `var + k` overflows is an
	// unverified property of an untrusted value, so it is NOT creditable — default-red.
	// UNSIGNED: `var + k` WRAPS near the type max (`i = 0xFFFFFFFE`, `i + 4 == 2 <= size`
	// passes yet `buf[i]` is ~4GB OOB), landing at a SMALL value the check catches — so the
	// bound is still sound for an access at exactly `k`; the sink drops only a SMALLER
	// offset. SIGNED (option B, `wrapVarStrict`): overflow is UB and `var` near INT_MAX
	// wraps to INT_MIN — a large NEGATIVE that passes `< limit` yet is far OOB. No access
	// offset is safe (the `j == gk` neighbour form is unsafe too), so the sink drops EVERY
	// access. Signed is stricter than unsigned, not weaker.
	// (2) LIMIT-side negative offset `sym - k`. UNSIGNED: `sym - k` UNDERFLOWS to a huge value
	// when `sym < k` (fail-OPEN), making the bound vacuous — the sink requires the companion
	// `sym >= k`. SIGNED needs no companion: `sym - k` goes NEGATIVE, so `var <= sym - k`
	// is false and the branch is not taken (fail-CLOSED) — already safe.
	// The overflow-safe forms are `lim >= k && var <= lim - k` or `var < lim && lim - var >= k`.
	varUnsigned := clang.IsUnsignedInteger(unwrap(varCur))
	wrapVar := varLin.off > 0
	wrapVarStrict := varLin.off > 0 && !varUnsigned
	var wrapLimNeed int
	if len(limLin.key) > 0 && limLin.off < 0 && clang.IsUnsignedInteger(unwrap(limCur)) {
		wrapLimNeed = -limLin.off
	} else {
		wrapLimNeed = 0
	}
	// constant limit
	if len(limLin.key) == 0 {
		return tHasEff{true, boundEffect{key: varLin.key, isConst: true, constLimit: rawOff, wrapVar: wrapVar, wrapGuardOff: varLin.off, wrapVarStrict: wrapVarStrict}}
	}
	return tHasEff{true, boundEffect{key: varLin.key, isConst: false, symKey: limLin.key, symDisp: limLin.disp, symOff: rawOff, wrapVar: wrapVar, wrapGuardOff: varLin.off, wrapVarStrict: wrapVarStrict, wrapLimNeed: wrapLimNeed}}
}

func negateRel(op string) string {
	switch op {
	case "<":
		return ">="
	case "<=":
		return ">"
	case ">":
		return "<="
	case ">=":
		return "<"
	default:
		return ""
	}
}

func (ctx *fnCtx) neqBound(lhs clang.CXCursor, rhs clang.CXCursor) tHasEff {
	// SPATIAL: `value != const` (or `const != value`) — a DISEQUALITY that, combined with a
	// known lower bound of exactly that constant, lifts it by 1 (`x != -1` ∧ `x >= -1` ⟹
	// `x >= 0`). It asserts no bound on its own (the value could be anywhere but the constant),
	// so it is sound: it only tightens an EXISTING declared lower bound at the analyzer.
	ll := ctx.parseLinear(lhs)
	rr := ctx.parseLinear(rhs)
	var vLin tOkKeyDispOff
	var cLin tOkKeyDispOff
	if ll.ok && len(ll.key) > 0 && rr.ok && len(rr.key) == 0 {
		vLin = ll
		cLin = rr
	} else if rr.ok && len(rr.key) > 0 && ll.ok && len(ll.key) == 0 {
		vLin = rr
		cLin = ll
	} else {
		return tHasEff{false, boundEffect{}}
	}
	// `value + vOff != cConst`  ->  `value != cConst - vOff`
	tmpTuple := subPlus(cLin.off, vLin.off, false)
	ok := tmpTuple.ok
	lim := tmpTuple.v
	if !ok {
		return tHasEff{false, boundEffect{}}
	}
	// an UNSIGNED value `!= 0` is `>= 1` outright: its type already gives `>= 0`
	var vCur clang.CXCursor
	if vLin.key == ll.key && len(ll.key) > 0 {
		vCur = lhs
	} else {
		vCur = rhs
	}
	if lim == 0 && vLin.off == 0 && clang.IsUnsignedInteger(unwrap(vCur)) {
		return tHasEff{true, boundEffect{key: vLin.key, isLower: true, isConst: true, constLimit: 1}}
	}
	return tHasEff{true, boundEffect{key: vLin.key, isNeq: true, constLimit: lim}}
}

// SPATIAL overflow-SAFE idiom: `(A - B) >= c` / `(A - B) > c` (or the const on the left),
// the parser "remaining bytes" check `end - p >= k`. It bounds the SUBTRAHEND `B` by the
// minuend `A`: `A - B >= c` ⟹ `B <= A - c` ⟹ `B < A + (1 - c)`. The arithmetic is on the
// TRUSTED limit `A`, so the untrusted `B` never wraps — the overflow-safe counterpart to the
// wrap-prone `B + c <REL> A`. The remaining hazard is that `A - B` UNDERFLOWS when `B > A`
// (unsigned): then it is huge and `>= c` passes with `B` unbounded. So an UNSIGNED `B` needs
// the companion `B <= A` (`p < end`), verified among the sibling conjuncts
// (`needsLtCompanion`); a SIGNED `B` fails CLOSED (`A - B` goes negative → `>= c` false →
// branch skipped), so it needs no companion. Recognises `A`, `B` as bare scalar terms.
func (ctx *fnCtx) subHeadroomBound(op string, lhs clang.CXCursor, rhs clang.CXCursor) tHasEff {
	if !(op == "<" || op == "<=" || op == ">" || op == ">=") {
		return tHasEff{false, boundEffect{}}
	}
	asSub := func(cur clang.CXCursor) tOkAKeyADispBKey {

		u := unwrap(cur)
		if clang.Clang_getCursorKind(u) == clang.CkBinaryOperator && ctx.binOperator(u) == "-" {
			kids := collectChildren(u)
			if len(kids) == 2 {
				a := ctx.scalarTerm(unwrap(kids[0]))
				b := ctx.scalarTerm(unwrap(kids[1]))
				if a.ok && b.ok {
					return tOkAKeyADispBKey{true, a.key, a.disp, b.key, b.disp, clang.IsUnsignedInteger(unwrap(kids[1]))}
				}
			}
		}
		return tOkAKeyADispBKey{false, "", "", "", "", false}
	}
	lc := constIntValue(unwrap(lhs))
	rc := constIntValue(unwrap(rhs))
	var sub tOkAKeyADispBKey
	var c int
	var rel string
	// `(A - B) op c`
	if rc.known {
		sub = asSub(lhs)
		c = int(rc.value)
		rel = op
	} else if lc.known {
		// `c op (A - B)`  ->  `(A - B) swap(op) c`
		sub = asSub(rhs)
		c = int(lc.value)
		switch op {
		case "<":
			rel = ">"
		case "<=":
			rel = ">="
		case ">":
			rel = "<"
		case ">=":
			rel = "<="
		default:
			rel = ""
		}
	} else {
		return tHasEff{false, boundEffect{}}
	}
	// only positive headroom is useful
	if !sub.ok || c < 1 {
		return tHasEff{false, boundEffect{}}
	}
	var symOff int
	// B <= A - c  ->  B < A + (1 - c)
	if rel == ">=" {
		symOff = 1 - c
	} else if rel == ">" {
		// B <  A - c  ->  B < A + (-c)
		symOff = -c
	} else {
		// `A - B <= c` lower-bounds B — not tracked
		return tHasEff{false, boundEffect{}}
	}
	return tHasEff{true, boundEffect{key: sub.bKey, isConst: false, symKey: sub.aKey, symDisp: sub.aDisp, symOff: symOff, needsLtCompanion: sub.bUns}}
}

// SPATIAL: resolve `sym - key >= k` two-variable bounds (`needsLtCompanion`) against their
// sibling conjuncts. A pending bound is credited only when another conjunct on the SAME
// branch establishes `key <= sym` (a symbolic upper bound of the same key by the same symbol
// with `symOff <= 1`, itself not pending) — otherwise `sym - key` may underflow and the bound
// is unsound, so it is dropped. Credited bounds are appended LAST so, under the analyzer's
// last-writer-wins per key, the tighter headroom bound wins regardless of source order.
func reconcileHeadroom(bounds []boundEffect) (result []boundEffect) {
	var credited []boundEffect
	for _, b := range bounds {
		if !b.needsLtCompanion {
			result = append(result, b)
		}
	}
	for _, b := range bounds {
		if !b.needsLtCompanion {
			continue
		}
		found := false
		// search the non-pending (normal) bounds
		for _, c := range result {
			if c.key == b.key && !c.isConst && !c.isLower && !c.isNeq && len(c.symKey) > 0 && c.symKey == b.symKey && c.symOff <= 1 && c.onThen == b.onThen {
				found = true
				break
			}
		}
		if found {
			bb := b
			bb.needsLtCompanion = false
			credited = append(credited, bb)
		}
	}
	result = append(result, credited...)
	return result
}

// SPATIAL: add the THEN-branch upper bound(s) of a (sub)condition. Recurses through
// `&&` so every conjunct of `if (i >= 0 && i < n)` contributes; never adds an ELSE
// bound (the negation of one conjunct is not the if's else). A `!=` conjunct contributes
// its disequality lift (`s->cur != -1 && s->cur < 256`). The caller reconciles any
// `needsLtCompanion` (two-variable `end - p >= k`) bounds after all conjuncts are collected.
func (ctx *fnCtx) addThenBound(c clang.CXCursor, s *stmt) {
	cu := unwrap(c)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator {
		return
	}
	op := ctx.binOperator(cu)
	kids := collectChildren(cu)
	if op == "&&" {
		for _, k := range kids {
			ctx.addThenBound(k, s)
		}
		return
	}
	if len(kids) != 2 {
		return
	}
	if op == "!=" {
		tmpTuple := ctx.neqBound(kids[0], kids[1])
		has_ := tmpTuple.has
		eff := tmpTuple.eff
		if has_ {
			e := eff
			e.onThen = true
			s.condBounds = append(s.condBounds, e)
		}
		return
	}
	tmpTuple := ctx.boundWhenTrue(op, kids[0], kids[1])
	hasT := tmpTuple.has
	effT := tmpTuple.eff
	if hasT {
		e := effT
		e.onThen = true
		s.condBounds = append(s.condBounds, e)
	} else {
		// `end - p >= k`
		tmpTuple := ctx.subHeadroomBound(op, kids[0], kids[1])
		hasH := tmpTuple.has
		effH := tmpTuple.eff
		if hasH {
			e := effH
			e.onThen = true
			s.condBounds = append(s.condBounds, e)
		}
	}
}

// SPATIAL: add the ELSE-branch bound(s) of a `||` disjunction. By De Morgan the
// disjunction is FALSE on the else only when every disjunct is false, so each
// disjunct's NEGATED when-true bound holds — `if (i < 0 || i >= n) return;` leaves
// `i < n` (and `i >= 0`, a lower bound we don't track) on the fall-through. Recurses
// through nested `||`; never adds a THEN bound (the disjunction's then is ambiguous).
func (ctx *fnCtx) addElseBound(c clang.CXCursor, s *stmt) {
	cu := unwrap(c)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator {
		return
	}
	op := ctx.binOperator(cu)
	kids := collectChildren(cu)
	if op == "||" {
		for _, k := range kids {
			ctx.addElseBound(k, s)
		}
		return
	}
	if len(kids) != 2 {
		return
	}
	// false on the else: `value != c`
	if op == "==" {
		tmpTuple := ctx.neqBound(kids[0], kids[1])
		has_ := tmpTuple.has
		eff := tmpTuple.eff
		if has_ {
			e := eff
			e.onThen = false
			s.condBounds = append(s.condBounds, e)
		}
		return
	}
	nop := negateRel(op)
	if len(nop) == 0 {
		return
	}
	tmpTuple := ctx.boundWhenTrue(nop, kids[0], kids[1])
	has_ := tmpTuple.has
	eff := tmpTuple.eff
	if has_ {
		e := eff
		e.onThen = false
		s.condBounds = append(s.condBounds, e)
	}
}
