package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// SPATIAL: collect the relational bounds a condition places on a value, per branch.
// A `&&` conjunction contributes only THEN bounds (one per conjunct); a `||`
// disjunction contributes only ELSE bounds (the negation of each disjunct — so the
// reject-guard `if (i < 0 || i >= n) return;` validates the fall-through). A single
// relational contributes its THEN bound AND the negated ELSE bound (so `if (x >= N)
// return;` validates x on the fall-through). Recognises `v OP lim`, `lim OP v`, and a
// `±k` offset on either side; unrecognised shapes add no effect (sound: stays RED).
func (ctx *fnCtx) fillBounds(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator {
		return
	}
	op := ctx.binOperator(cu)
	kids := collectChildren(cu)
	if op == "&&" {
		ctx.addThenBound(cu, s)
		// credit `end - p >= k` if `p < end` present
		s.condBounds = reconcileHeadroom(s.condBounds)
		return
	}
	if op == "||" {
		ctx.addElseBound(cu, s)
		return
	}
	if len(kids) != 2 {
		return
	}
	// `if (x != c)`: lift a known lower bound on the THEN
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
	// `if (x == c) return;`: `x != c` on the fall-through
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
	tmpTuple := ctx.boundWhenTrue(op, kids[0], kids[1])
	hasT := tmpTuple.has
	effT := tmpTuple.eff
	if hasT {
		e := effT
		e.onThen = true
		s.condBounds = append(s.condBounds, e)
	}
	nop := negateRel(op)
	if len(nop) > 0 {
		tmpTuple := ctx.boundWhenTrue(nop, kids[0], kids[1])
		hasE := tmpTuple.has
		effE := tmpTuple.eff
		if hasE {
			e := effE
			e.onThen = false
			s.condBounds = append(s.condBounds, e)
		}
	}
}

// TYPE-CONFUSION: collect each `field == const` equality a condition proves on its THEN
// branch (a discriminant guard `if (n->tag == 0)`). A `&&` contributes each conjunct. The
// type-confusion pass uses these to know a `@variant` member is the active one.
func (ctx *fnCtx) fillTagFacts(cond clang.CXCursor, s *stmt) {
	cu := unwrap(cond)
	if clang.Clang_getCursorKind(cu) != clang.CkBinaryOperator {
		return
	}
	op := ctx.binOperator(cu)
	kids := collectChildren(cu)
	if op == "&&" {
		for _, k := range kids {
			ctx.fillTagFacts(k, s)
		}
		return
	}
	if op == "==" && len(kids) == 2 {
		l := unwrap(kids[0])
		r := unwrap(kids[1])
		lc := constIntValue(l)
		rc := constIntValue(r)
		var memberC clang.CXCursor
		val := 0
		ok := false
		if clang.Clang_getCursorKind(l) == clang.CkMemberRefExpr && rc.known {
			memberC = l
			val = int(rc.value)
			ok = true
		} else if clang.Clang_getCursorKind(r) == clang.CkMemberRefExpr && lc.known {
			memberC = r
			val = int(lc.value)
			ok = true
		}
		if ok {
			tmpTuple := deepMemberKey(memberC)
			k := tmpTuple.key
			if len(k) > 0 {
				s.tagFacts = append(s.tagFacts, tKeyValueOnThen{k, val, true})
			}
		}
	}
}

// SPATIAL: classify a scalar-integer assignment / initializer RHS into a
// validated-state event so the bounds pass can follow values through locals:
// * a compile-time constant, or `x % n` / `x & mask`  -> VALIDATED (bounded)
// * `term - k` (k >= 1 const) into a SIGNED target     -> VALIDATED `value < term`
// * a copy of another scalar `m`                       -> inherit m's state
// * anything else (a parameter, a call return, a deref / field read, or other
// arithmetic)                                         -> TAINTED (unvalidated)
func (ctx *fnCtx) lowerScalarAssign(name string, key string, rhs clang.CXCursor, line int, outp *[]*stmt, lhsSigned bool) {
	v := unwrap(rhs)
	cv := constIntValue(v)
	// value == c  ->  c <= value < c+1
	if cv.known {
		c := int(cv.value)
		// skip the (unrepresentable) c+1 upper bound at
		if c != maxInt {
			// INT64_MAX — trivial anyway
			*outp = append(*outp, emit(ikValidate, line, name, "", c+1, key, "", 0, "", 0))
		}
		*outp = append(*outp, emit(ikLowBound, line, name, "", c, key, "", 0, "", 0))
		return
	}
	vk := clang.Clang_getCursorKind(v)
	if vk == clang.CkBinaryOperator && slices.Contains([]string{"%", "&"}, ctx.binOperator(v)) {
		kids := collectChildren(v)
		var m tKnownValue
		if len(kids) == 2 {
			m = constIntValue(unwrap(kids[1]))
		} else {
			m = tKnownValue{false, 0}
		}
		// x % m < m ;  x & mask <= mask < mask+1
		if m.known {
			isMod := ctx.binOperator(v) == "%"
			mv := int(m.value)
			if isMod {
				*outp = append(*outp, emit(ikValidate, line, name, "", mv, key, "", 0, "", 0))
			} else {
				// skip the unrepresentable mask+1 (trivial upper)
				if mv != maxInt {
					*outp = append(*outp, emit(ikValidate, line, name, "", mv+1, key, "", 0, "", 0))
				}
				// `x & mask` (mask >= 0) is non-negative even for negative x; `x % m` can be negative
				// for a signed x, so only the mask form supplies a lower bound.
				*outp = append(*outp, emit(ikLowBound, line, name, "", 0, key, "", 0, "", 0))
			}
			return
		}
		// SYMBOLIC mask `x & mask` where `mask` is an UNSIGNED variable / field (the power-of-two
		// ring-buffer idiom `i & buffer_mask`). ANDing only clears bits, so for a non-negative mask
		// `0 <= x & mask <= mask`, i.e. `result < mask + 1` AND `result >= 0`. The mask IS the
		// runtime bounds check, so recognising it is consistent with the existing `& const` / `% const`
		// validation (koichiro confirms a present check; it never proves one unnecessary). A runtime `%`
		// is NOT bounded this way (left tainted). The named operand must be unsigned (>= 0).
		if ctx.binOperator(v) == "&" && len(kids) == 2 {
			// prefer the right operand (the usual `x & mask`)
			for _, mi := range []int{1, 0} {
				mt := ctx.scalarTerm(unwrap(kids[mi]))
				if mt.ok && clang.IsUnsignedInteger(unwrap(kids[mi])) {
					*outp = append(*outp, emit(ikValidate, line, name, mt.disp, 1, key, mt.key, 0, "", 0))
					// result < mask + 1
					*outp = append(*outp, emit(ikLowBound, line, name, "", 0, key, "", 0, "", 0))
					return
				}
			}
		}
		// non-const modulus / unbounded mask
		*outp = append(*outp, emit(ikTaint, line, name, "", 0, key, "", 0, "", 0))
		return
	}
	if vk == clang.CkDeclRefExpr {
		*outp = append(*outp, emit(ikValueCopy, line, name, clang.Spelling(v), 0, key, clang.ReferencedUsr(v), 0, "", 0))
		return
	}
	// `value = term - k` (k >= 1) into a SIGNED target establishes the SYMBOLIC upper bound
	// `value < term + (off + 1)` (off <= -1): value = term + off <= term - 1 < term. Sound for
	// a signed target — even if `term - k` underflows an unsigned `term` to a negative, the
	// signed value is still mathematically < term (the loop/guard supplies the lower bound,
	// the same deferred concern as every signed index). An UNSIGNED target could wrap to a
	// huge value, so it is NOT derived here (left tainted — no false green). This is the
	// reverse-loop idiom `i = toknext - 1` and the `toksuper = toknext - 1` cursor step.
	// `v = v ± k`: a step, like `v += k`
	{
		lin := ctx.parseLinear(v)
		if lin.ok && len(lin.key) > 0 && lin.key == key && abs(lin.off) < int(2147483647) {
			var t2_ string
			if lhsSigned {
				t2_ = ""
			} else {
				t2_ = "u"
			}
			*outp = append(*outp, emit(ikScalarStep, line, name, "", lin.off, key, "", 0, t2_, 0))
			return
		}
	}
	if lhsSigned {
		lin := ctx.parseLinear(v)
		if lin.ok && len(lin.key) > 0 && lin.off <= (-1) {
			*outp = append(*outp, emit(ikValidate, line, name, lin.disp, lin.off+1, key, lin.key, 0, "", 0))
			return
		}
	}
	*outp = append(*outp, emit(ikTaint, line, name, "", 0, key, "", 0, "", 0))
}

// CONCURRENCY: what the lock check needs of the expression `c`, see scanLockUse. Deduped per
// statement.
func (ctx *fnCtx) scanGuarded(c clang.CXCursor, outp *[]*stmt) {
	seen := set[string]{}
	var post []*stmt
	ctx.scanLockUse(c, outp, &post, &seen, amRead, false, true, false, false, false, "")
	*outp = append(*outp, post...)
}

// The accesses in a function body that the lowering gave to the lock check at no point of the
// flow. Which locks are held there is unknown, so they are reported rather than dropped.
func (ctx *fnCtx) unplacedLockUses(c clang.CXCursor, outp *[]*stmt) {
	at := clang.StartOffset(c)
	for _, el1_ := range ctx.deadRanges {
		first := el1_.first
		last := el1_.last
		if at >= first && at < last {
			return
		}
	}
	if clang.Clang_getCursorKind(c) == clang.CkSizeOfExpr {
		return
	}
	if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkDeclRefExpr}, int(clang.Clang_getCursorKind(c))) && !has(ctx.lockSeen, seenKey(c)) {
		u := ctx.fieldUse2(c)
		switch u.use {
		case fuGuarded:
			*outp = append(*outp, emit(ikGuardedAccess, clang.StartLine(c), u.disp, u.lockDisp, 0, u.key, "", 0, "", 0))
		case fuUndeclared:
			*outp = append(*outp, emit(ikSharedUndeclared, clang.StartLine(c), u.disp, u.lockDisp, 0, u.key, u.typeKey, 0, u.base, 0))
		case fuVariable, fuConfined, fuConfinedVar, fuSetOnce, fuNone:
		}
	}
	for _, ch := range collectChildren(c) {
		ctx.unplacedLockUses(ch, outp)
	}
}

// A call or a store through a pointer: each uninitialised local whose address was taken may be
// written by it, so from here it counts as assigned.
func (ctx *fnCtx) addrTakenWritten(line int, outp *[]*stmt) {
	for _, key := range sortedKeys(ctx.initAddrTaken) {
		name := ctx.initAddrTaken[key]
		*outp = append(*outp, emit(ikInitWrite, line, name, "", 0, key, "", 0, "", 0))
	}
	clear(ctx.initAddrTaken)
}

// INIT (definite-assignment): emit ikInitRead for a READ of a declared-uninit local and
// ikInitWrite where one becomes assigned. Reads are emitted in evaluation order BEFORE the
// write of an assignment (`v = rhs` reads rhs, then assigns v). Taking `&v` assigns nothing
// by itself: from there a call (which may write through the pointer) or a store through a
// pointer counts as assigning `v`, and a read before either is still a read of an
// uninitialised `v`. A compound `v += …` / `v++` reads then writes.
func (ctx *fnCtx) scanInitEffects(c clang.CXCursor, outp *[]*stmt) {
	if ctx.hasRun(c) {
		return
	}
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	switch k {
	case clang.CkDeclRefExpr:
		key := clang.ReferencedUsr(c)
		if has(ctx.uninitLocals, key) {
			*outp = append(*outp, emit(ikInitRead, clang.StartLine(c), clang.Spelling(c), "", 0, key, "", 0, "", 0))
		}
	case clang.CkUnaryOperator:
		if ctx.firstTokenSpelling(c) == "&" && len(kids) >= 1 {
			// `&v`: may be written through from here on
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr && has(ctx.uninitLocals, clang.ReferencedUsr(o)) {
				put(&ctx.initAddrTaken, clang.ReferencedUsr(o), clang.Spelling(o))
				return
			}
		}
		d := ctx.incDecDelta(c)
		// `v++`/`--v`: a read then a write
		if d != 0 && len(kids) >= 1 {
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr && has(ctx.uninitLocals, clang.ReferencedUsr(o)) {
				key := clang.ReferencedUsr(o)
				*outp = append(*outp, emit(ikInitRead, clang.StartLine(c), clang.Spelling(o), "", 0, key, "", 0, "", 0))
				*outp = append(*outp, emit(ikInitWrite, clang.StartLine(c), clang.Spelling(o), "", 0, key, "", 0, "", 0))
				return
			}
		}
		for _, ch := range kids {
			ctx.scanInitEffects(ch, outp)
		}
	case clang.CkSizeOfExpr:
	// `sizeof v` does not evaluate (read) `v`
	case clang.CkCallExpr:
		// the arguments are read, then the callee may
		// write what an address was taken of
		for _, ch := range kids {
			ctx.scanInitEffects(ch, outp)
		}
		ctx.addrTakenWritten(clang.StartLine(c), outp)
	case clang.CkBinaryOperator:
		if ctx.binOperator(c) == "=" && len(kids) == 2 {
			// RHS reads first
			ctx.scanInitEffects(kids[1], outp)
			lhs := unwrap(kids[0])
			if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && has(ctx.uninitLocals, clang.ReferencedUsr(lhs)) {
				*outp = append(*outp, emit(ikInitWrite, clang.StartLine(c), clang.Spelling(lhs), "", 0, clang.ReferencedUsr(lhs), "", 0, "", 0))
			} else {
				// `arr[i]=` / `*p=` / `s->f=` have their own reads
				ctx.scanInitEffects(kids[0], outp)
				if clang.Clang_getCursorKind(lhs) != clang.CkDeclRefExpr {
					// a store through a pointer may reach one
					ctx.addrTakenWritten(clang.StartLine(c), outp)
				}
			}
		} else {
			for _, ch := range kids {
				ctx.scanInitEffects(ch, outp)
			}
		}
	case clang.CkCompoundAssign:
		if len(kids) == 2 {
			ctx.scanInitEffects(kids[1], outp)
			lhs := unwrap(kids[0])
			if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && has(ctx.uninitLocals, clang.ReferencedUsr(lhs)) {
				// `v += …`: read then write
				key := clang.ReferencedUsr(lhs)
				*outp = append(*outp, emit(ikInitRead, clang.StartLine(c), clang.Spelling(lhs), "", 0, key, "", 0, "", 0))
				*outp = append(*outp, emit(ikInitWrite, clang.StartLine(c), clang.Spelling(lhs), "", 0, key, "", 0, "", 0))
			} else {
				ctx.scanInitEffects(kids[0], outp)
			}
		} else {
			for _, ch := range kids {
				ctx.scanInitEffects(ch, outp)
			}
		}
	default:
		for _, ch := range kids {
			ctx.scanInitEffects(ch, outp)
		}
	}
}

// INIT: emit definite-assignment effects for a statement. No-op (zero cost) until the
// function has declared an uninitialised local.
func (ctx *fnCtx) scanInit(c clang.CXCursor, outp *[]*stmt) {
	if len(ctx.uninitLocals) == 0 {
		return
	}
	ctx.scanInitEffects(c, outp)
}

// TYPE-CONFUSION: emit ikVariantAccess for each read/write of a `@variant` union member in an
// expression subtree, so the pass requires its discriminant proven. Deduped per statement.
func (ctx *fnCtx) scanVariantAccess(c clang.CXCursor, outp *[]*stmt, seen *set[string]) {
	if ctx.hasRun(c) {
		return
	}
	if clang.Clang_getCursorKind(c) == clang.CkMemberRefExpr {
		tmpTuple := deepMemberKey(c)
		k := tmpTuple.key
		d := tmpTuple.disp
		if len(k) > 0 && has(ctx.curVariants, k) && !has(*seen, k) {
			incl(seen, k)
			v := ctx.curVariants[k]
			*outp = append(*outp, emit(ikVariantAccess, clang.StartLine(c), d, v.tagDisp, v.value, k, v.tagKey, 0, "", 0))
		}
	}
	for _, ch := range collectChildren(c) {
		ctx.scanVariantAccess(ch, outp, seen)
	}
}

// TYPE-CONFUSION: emit variant-access sinks for a statement. No-op until the function
// declares a `@variant`.
func (ctx *fnCtx) scanVariant(c clang.CXCursor, outp *[]*stmt) {
	if len(ctx.curVariants) == 0 {
		return
	}
	seen := set[string]{}
	ctx.scanVariantAccess(c, outp, &seen)
}

func (ctx *fnCtx) ownerTypeName(c clang.CXCursor) tNameRaw {
	// The owner class a declaration's type names: the type as WRITTEN, or — when that is
	// `auto` or an alias — its canonical form (`auto up = std::make_unique<int>(1)` is a
	// unique_ptr; a typedef of an `@raii` class is that class). `raw` is the spelling of the
	// form that matched, keeping the reference decorations for the parameter-ownership rule.
	t := clang.Clang_getCursorType(c)
	spelled := clang.Clang_getTypeSpelling(t)
	if has(ctx.moveCandidates, clang.Usr(c)) {
		return tNameRaw{movedValueType, spelled}
	}
	n1 := raiiBaseName(spelled)
	if has(ctx.raiiTypes, n1) || has(ctx.structOwnerFields, n1) {
		return tNameRaw{n1, spelled}
	}
	canon := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(t))
	n2 := raiiBaseName(canon)
	if has(ctx.raiiTypes, n2) || has(ctx.structOwnerFields, n2) {
		return tNameRaw{n2, canon}
	}
	return tNameRaw{n1, spelled}
}

func leavesLoop(c clang.CXCursor) (result bool) {
	if slices.Contains([]int{clang.CkBreakStmt, clang.CkContinueStmt, clang.CkReturnStmt, clang.CkGotoStmt}, int(clang.Clang_getCursorKind(c))) {
		return true
	}
	for _, ch := range collectChildren(c) {
		if leavesLoop(ch) {
			return true
		}
	}
	return result
}

func (ctx *fnCtx) wholeLoop(c clang.CXCursor, kids []clang.CXCursor, bodyCur clang.CXCursor, hasBody bool) (result tIndexText) {
	// A `for` that counts through a fixed range: its index, and its header as a text two loops over
	// the same range share. Nothing else in the header may change during the function.
	if len(kids) < 4 || !hasBody || leavesLoop(bodyCur) {
		return result
	}
	init_ := unwrap(kids[0])
	var index string
	var from0 string
	if clang.Clang_getCursorKind(init_) == clang.CkDeclStmt {
		ds := collectChildren(init_)
		if len(ds) != 1 {
			return result
		}
		vs := collectChildren(ds[0])
		if len(vs) == 0 {
			return result
		}
		index = clang.Usr(ds[0])
		v := constIntValue(unwrap(vs[len(vs)-1]))
		if !v.known {
			return result
		}
		from0 = strconv.FormatInt(int64(v.value), 10)
	} else if clang.Clang_getCursorKind(init_) == clang.CkBinaryOperator && ctx.binOperator(init_) == "=" {
		ik := collectChildren(init_)
		if len(ik) != 2 || clang.Clang_getCursorKind(unwrap(ik[0])) != clang.CkDeclRefExpr {
			return result
		}
		index = clang.ReferencedUsr(unwrap(ik[0]))
		v := constIntValue(unwrap(ik[1]))
		if !v.known {
			return result
		}
		from0 = strconv.FormatInt(int64(v.value), 10)
	} else {
		return result
	}
	test := unwrap(kids[1])
	if clang.Clang_getCursorKind(test) != clang.CkBinaryOperator || !slices.Contains([]string{"<", "<=", "!="}, ctx.binOperator(test)) {
		return result
	}
	tk := collectChildren(test)
	if len(tk) != 2 || clang.Clang_getCursorKind(unwrap(tk[0])) != clang.CkDeclRefExpr || clang.ReferencedUsr(unwrap(tk[0])) != index {
		return result
	}
	limit := unwrap(tk[1])
	lv := constIntValue(limit)
	var to string
	if lv.known {
		to = strconv.FormatInt(int64(lv.value), 10)
	} else if clang.Clang_getCursorKind(limit) == clang.CkDeclRefExpr && has(ctx.stableScalars, clang.ReferencedUsr(limit)) {
		to = clang.ReferencedUsr(limit)
	} else {
		return result
	}
	step := unwrap(kids[2])
	if clang.Clang_getCursorKind(step) != clang.CkUnaryOperator || ctx.incDecDelta(step) != 1 || clang.ReferencedUsr(unwrap(collectChildren(step)[0])) != index {
		return result
	}
	// the body leaves the index alone
	var assigned func(x clang.CXCursor) (result bool)
	assigned = func(x clang.CXCursor) (result bool) {

		if slices.Contains(asmVariables(x), index) {
			return true
		}
		xk := collectChildren(x)
		switch clang.Clang_getCursorKind(x) {
		case clang.CkCompoundAssign, clang.CkUnaryOperator, clang.CkBinaryOperator:
			var op string
			if clang.Clang_getCursorKind(x) == clang.CkBinaryOperator {
				op = ctx.binOperator(x)
			} else {
				op = ""
			}
			if len(xk) > 0 && clang.Clang_getCursorKind(unwrap(xk[0])) == clang.CkDeclRefExpr && clang.ReferencedUsr(unwrap(xk[0])) == index && (clang.Clang_getCursorKind(x) == clang.CkCompoundAssign || op == "=" || ctx.incDecDelta(x) != 0 || ctx.firstTokenSpelling(x) == "&") {
				return true
			}
		default:
		}
		for _, y := range xk {
			if assigned(y) {
				return true
			}
		}
		return result
	}
	if assigned(bodyCur) {
		return result
	}
	return tIndexText{index, from0 + ctx.binOperator(test) + to + "\x04"}
}

// The handle arrays every element of which the loop joins: a join among the statements it runs
// each time.
func (ctx *fnCtx) joinedHandles(body clang.CXCursor, head tIndexText) (result []string) {
	var stmts []clang.CXCursor
	if clang.Clang_getCursorKind(body) == clang.CkCompoundStmt {
		stmts = collectChildren(body)
	} else {
		stmts = []clang.CXCursor{body}
	}
	for _, st := range stmts {
		u := unwrap(st)
		if clang.Clang_getCursorKind(u) == clang.CkCallExpr && slices.Contains([]string{"pthread_join", "thrd_join"}, clang.Spelling(u)) {
			k := collectChildren(u)
			if len(k) < 2 {
				continue
			}
			x := unwrap(k[1])
			if clang.Clang_getCursorKind(x) == clang.CkArraySubscriptExpr {
				xk := collectChildren(x)
				if len(xk) == 2 && clang.Clang_getCursorKind(unwrap(xk[1])) == clang.CkDeclRefExpr && clang.ReferencedUsr(unwrap(xk[1])) == head.index {
					b := ctx.lockPath(xk[0])
					if len(b.key) > 0 {
						result = append(result, b.key+"["+head.text+"]")
					}
				}
			}
		}
	}
	return result
}

func isLoopTest(c clang.CXCursor) bool {
	// Is this header expression of a `for` its test? The increment has the same form as a child,
	// so an assignment or a step is taken for the increment.
	u := unwrap(c)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkCompoundAssign, clang.CkUnaryOperator, clang.CkCallExpr:
		return false
	default:
		return true
	}
}

func (ctx *fnCtx) handsOut(lhs clang.CXCursor) (result bool) {
	// Is `lhs` the pointee of a `@owns(*p)` out-parameter, the declared hand-out to the caller?
	if clang.Clang_getCursorKind(lhs) != clang.CkUnaryOperator || ctx.firstTokenSpelling(lhs) != "*" {
		return result
	}
	kids := collectChildren(lhs)
	return len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr && get(ctx.ownsOutParams, clang.ReferencedUsr(unwrap(kids[0])), "-") == "*"
}

// Does `rhs` allocate, and which declared resource is it when `owner` receives it?
func (ctx *fnCtx) allocatedResource(rhs clang.CXCursor, owner string, line int) (result tAllocatesRes) {
	rk := clang.Clang_getCursorKind(rhs)
	if rk == clang.CkCallExpr && has(ctx.customAllocRes, clang.Spelling(rhs)) {
		return tAllocatesRes{true, ctx.customAllocRes[clang.Spelling(rhs)]}
	}
	if rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && slices.Contains(allocators, clang.Spelling(rhs)) {
		return tAllocatesRes{true, resourceFor(&ctx.declared, owner, line, -1, "")}
	}
	return result
}

// `*out = malloc(n)`, `a[i] = malloc(n)`, `x.in.f = malloc(n)`: an allocation stored where no
// tracked path leads, lowered as if it went through a variable first (`t = malloc(n);`).
// Empty when `rhs` allocates nothing.
func (ctx *fnCtx) lowerSlotAlloc(lhs clang.CXCursor, rhs clang.CXCursor, line int, outp *[]*stmt) (result tKeyDisp) {
	toks := ctx.cursorTokens(lhs)
	owner := ""
	// the name an `@mem … { owner: … }` would give it
	for _, t := range toks {
		if len(t) > 0 && (func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }(t[0])) {
			owner = t
			if clang.Clang_getCursorKind(lhs) == clang.CkArraySubscriptExpr {
				break
			}
		}
	}
	al := ctx.allocatedResource(rhs, owner, line)
	if !al.allocates {
		return result
	}
	result = tKeyDisp{"slot:" + strconv.Itoa(clang.StartOffset(rhs)), strings.Join(toks, "")}
	*outp = append(*outp, emit(ikAlloc, line, result.disp, al.res, 0, result.key, "", 0, "", 0))
	return result
}

// `struct S s = { make(), p };` / `T *a[2] = { make(), p };`: each member the list names is
// initialized as `s.f = value` would assign it — an allocation belongs to the variable's
// member, a followed pointer moves into it. Nested lists hold members no path names.
func (ctx *fnCtx) lowerInitList(d clang.CXCursor, init_ clang.CXCursor, outp *[]*stmt) {
	if clang.Clang_getCursorKind(init_) != clang.CkInitListExpr {
		return
	}
	for _, part := range ctx.trackedUnder(clang.Usr(d) + "::") {
		// what the list does not name is null
		*outp = append(*outp, emit(ikSetNull, clang.StartLine(d), clang.Spelling(d), "", 0, part, "", 0, "", 0))
	}
	ctx.initMembers(d, init_, clang.Usr(d), "", clang.Spelling(d), clang.HasAutomaticStorage(d), outp)
}

// initMembers is lowerInitList for the member of a variable that `path` leads to. `d` is something
// of the type of that member.
func (ctx *fnCtx) initMembers(d, init_ clang.CXCursor, base, path, name string, isLocal bool, outp *[]*stmt) {
	// the members, in order; an array's by index
	var names []string
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(d))
	isArray := clang.IsArrayType(d)
	if !isArray {
		rec := clang.Clang_getTypeDeclaration(t)
		// a union: one member
		if !slices.Contains([]int{clang.CkStructDecl, clang.CkClassDecl}, int(clang.Clang_getCursorKind(rec))) {
			return
		}
		for _, m := range collectChildren(rec) {
			if clang.Clang_getCursorKind(m) == clang.CkFieldDecl {
				names = append(names, clang.Spelling(m))
			}
		}
	}
	pos := 0
	for _, item := range collectChildren(init_) {
		value := item
		member := ""
		parts := collectChildren(item)
		// a designator
		if clang.Clang_getCursorKind(item) == clang.CkUnexposedExpr && len(parts) >= 2 {
			if clang.Clang_getCursorKind(parts[0]) == clang.CkMemberRef {
				member = clang.Spelling(parts[0])
				at := slices.Index(names, member)
				if at < 0 {
					return
				}
				pos = at
			} else if isArray {
				ix := constIntValue(unwrap(parts[0]))
				if !ix.known {
					return
				}
				pos = int(ix.value)
			} else {
				return
			}
			value = parts[len(parts)-1]
		}
		if isArray {
			member = "[" + strconv.Itoa(pos) + "]"
		} else if len(member) == 0 {
			if pos >= len(names) {
				return
			}
			member = names[pos]
		}
		pos++
		rhs := unwrap(value)
		rk := clang.Clang_getCursorKind(rhs)
		way := member
		if !isArray && len(path) > 0 {
			way = "." + member
		}
		way = path + way
		if rk == clang.CkInitListExpr {
			ctx.initMembers(rhs, rhs, base, way, name, isLocal, outp)
			continue
		}
		key := base + "::" + way
		sep := "->"
		if strings.HasPrefix(way, "[") {
			sep = ""
		}
		disp := name + sep + way
		line := clang.StartLine(value)
		if rk == clang.CkCXXNewExpr || rk == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(rhs)) || has(ctx.customAllocRes, clang.Spelling(rhs))) {
			var t2_ string
			if rk == clang.CkCallExpr && has(ctx.customAllocRes, clang.Spelling(rhs)) {
				t2_ = ctx.customAllocRes[clang.Spelling(rhs)]
			} else {
				t2_ = resourceFor(&ctx.declared, member, line, -1, "")
			}
			var t3_ int
			if isLocal {
				t3_ = 1
			} else {
				t3_ = 0
			}
			*outp = append(*outp, emit(ikFieldAlloc, line, disp, t2_, t3_, key, "", 0, base, 0))
		} else if rk == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(rhs)] {
			var t4_ int
			if isLocal {
				t4_ = 1
			} else {
				t4_ = 0
			}
			*outp = append(*outp, emit(ikFieldStore, line, clang.Spelling(rhs), disp, t4_, clang.ReferencedUsr(rhs), key, 0, base, 0))
			ctx.declaredMove(rhs, disp, key, line, outp)
		} else if !holdsAddress(value) || !ctx.bindMember(disp, key, tKeyIsLocal{base, isLocal}, value, line, outp) {
			continue
		}
		put(&ctx.tracked, key, true)
		if isLocal {
			incl(&ctx.fieldBaseVars, base)
		}
	}
}

// What an `@owns` function hands back, for the engine to hold against the contract: a variable
// or member it follows, something it can judge by itself (a string literal, static storage), or
// something whose owner is not known. An allocation, the result of another `@owns` function and
// null are what the contract asks for. `outParam` names the out-parameter (`*out`) the value is
// handed out through, for a function declared `@owns(*out)`.
func (ctx *fnCtx) ownedReturn(value clang.CXCursor, line int, outp *[]*stmt, outParam string) {
	r := givesBack(value)
	if v, ok := ctx.valueOf(r); ok {
		r = givesBack(v)
	}
	k := clang.Clang_getCursorKind(r)
	text := strings.Join(ctx.cursorTokens(r), "")
	// the shares of a counted object are checked, and a pointer into a local is DANGLING_RETURN
	if len(ctx.rcCountedExpr(r)) > 0 || ctx.pointsIntoLocal(r).yes {
		*outp = append(*outp, emit(ikOwnedReturn, line, "", "", 3, "", "", 0, outParam, 0))
		return
	}
	switch k {
	case clang.CkCXXNewExpr:
		return
	case clang.CkStringLiteral:
		*outp = append(*outp, emit(ikOwnedReturn, line, "", "a string literal, which nobody can release", 1, "", "", 0, outParam, 0))
	case clang.CkConditionalOperator:
		parts := collectChildren(r)
		if len(parts) == 3 {
			ctx.ownedReturn(parts[1], line, outp, outParam)
			ctx.ownedReturn(parts[2], line, outp, outParam)
		} else {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"'", 2, "", "", 0, outParam, 0))
		}
	case clang.CkCallExpr:
		callee := clang.Spelling(r)
		decl := clang.Clang_getCursorReferenced(r)
		var qualified string
		if clang.Clang_Cursor_isNull(decl) == 0 {
			qualified = qualName(decl)
		} else {
			qualified = ""
		}
		if slices.Contains(allocators, callee) || has(ctx.customAllocRes, callee) || has(ctx.customRealloc, callee) || has(ctx.freeReturnsNull, callee) || has(ctx.arenaCreate, callee) {
			return
		}
		for _, name := range []string{qualified, callee} {
			if len(name) > 0 && has(ctx.returnContracts, name) {
				if ctx.returnContracts[name].kind == rcOwned {
					return
				}
				*outp = append(*outp, emit(ikOwnedReturn, line, "", "an object of an arena, which is released with it", 1, "", "", 0, outParam, 0))
				return
			}
		}
		if has(ctx.arenaAlloc, callee) {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "an object of an arena, which is released with it", 1, "", "", 0, outParam, 0))
			return
		}
		if clang.Clang_Cursor_isNull(decl) == 0 && strings.Contains(clang.Usr(decl), "@N@std@") {
			// a smart pointer gives its object up
			if callee == "release" {
				return
			}
			if callee == "get" {
				*outp = append(*outp, emit(ikOwnedReturn, line, "", "what a smart pointer holds, which the smart pointer releases", 1, "", "", 0, outParam, 0))
				return
			}
		}
		*outp = append(*outp, emit(ikOwnedReturn, line, "", "it is the result of '"+callee+"', which declares nothing about it. Declare `@owns` "+"on '"+callee+"' if its caller has to release it", 2, "", "", 0, outParam, 0))
	case clang.CkDeclRefExpr, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
		target := clang.Clang_getCursorReferenced(r)
		if k != clang.CkArraySubscriptExpr && clang.IsArrayType(target) {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"', an array that is part of static storage or of another object", 1, "", "", 0, outParam, 0))
			return
		}
		var key string
		if k == clang.CkDeclRefExpr {
			key = clang.ReferencedUsr(r)
		} else {
			key = fieldPath(r).key
		}
		if len(key) > 0 && ctx.tracked[key] {
			var t3_ string
			if k == clang.CkDeclRefExpr {
				t3_ = clang.Spelling(r)
			} else {
				t3_ = fieldPath(r).disp
			}
			*outp = append(*outp, emit(ikOwnedReturn, line, t3_, "", 0, key, "", 0, outParam, 0))
		} else if k == clang.CkDeclRefExpr && !clang.HasAutomaticStorage(target) && clang.Clang_getCursorKind(target) == clang.CkVarDecl {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"' outlives the call and still holds it", 2, "", "", 0, outParam, 0))
		} else if k == clang.CkDeclRefExpr && clang.Clang_getCursorKind(target) == clang.CkParmDecl {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"' is a parameter about which nothing is declared. `@frees` on it says "+"that the function takes it over", 2, "", "", 0, outParam, 0))
		} else {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "nothing here says where '"+text+"' comes from. If it is the result of a "+"function, declare that function `@owns`", 2, "", "", 0, outParam, 0))
		}
	case clang.CkUnaryOperator:
		if ctx.firstTokenSpelling(r) == "&" {
			parts := collectChildren(r)
			var inner clang.CXCursor
			if len(parts) == 1 {
				inner = unwrap(parts[0])
			} else {
				inner = r
			}
			if clang.Clang_getCursorKind(inner) == clang.CkMemberRefExpr {
				// the address of the first member stands for the whole block (see the return itself)
				base := collectChildren(inner)
				if len(base) >= 1 && clang.Clang_getCursorKind(unwrap(base[0])) == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(unwrap(base[0]))] {
					*outp = append(*outp, emit(ikOwnedReturn, line, clang.Spelling(unwrap(base[0])), "", 0, clang.ReferencedUsr(unwrap(base[0])), "", 0, outParam, 0))
					return
				}
				*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"' is a part of another object", 2, "", "", 0, outParam, 0))
			} else {
				*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"', the address of static storage", 1, "", "", 0, outParam, 0))
			}
		} else {
			*outp = append(*outp, emit(ikOwnedReturn, line, "", "nothing here says who owns '"+text+"'", 2, "", "", 0, outParam, 0))
		}
	default:
		zero := constIntValue(r)
		if zero.known && zero.value == 0 || (text == "NULL" || text == "nullptr" || text == "0") {
			return
		}
		// a step from a pointer this function follows lies inside its block
		parts := collectChildren(r)
		if k == clang.CkBinaryOperator && len(parts) == 2 {
			for _, p := range parts {
				b := unwrap(p)
				if clang.Clang_getCursorKind(b) == clang.CkDeclRefExpr && ctx.tracked[clang.ReferencedUsr(b)] {
					*outp = append(*outp, emit(ikOwnedReturn, line, "", "'"+text+"', which points into the middle of a block that has to be "+"released from its start", 1, "", "", 0, outParam, 0))
					return
				}
			}
		}
		*outp = append(*outp, emit(ikOwnedReturn, line, "", "nothing here says who owns '"+text+"'", 2, "", "", 0, outParam, 0))
	}
}

// A store into a `@owns(*p)` out-parameter's pointee, or into a `@owns(p)` reference parameter:
// what is stored is held to the contract like what an `@owns` function returns.
func (ctx *fnCtx) outParamStored(lhs clang.CXCursor, rhs clang.CXCursor, line int, outp *[]*stmt) {
	var key string
	var disp string
	if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && get(ctx.ownsOutParams, clang.ReferencedUsr(lhs), "-") == "" {
		key = clang.ReferencedUsr(lhs)
		disp = clang.Spelling(lhs)
	} else if ctx.handsOut(lhs) {
		inner := unwrap(collectChildren(lhs)[0])
		key = clang.ReferencedUsr(inner)
		disp = "*" + clang.Spelling(inner)
	} else {
		return
	}
	incl(&ctx.outStored, key)
	ctx.ownedReturn(rhs, line, outp, disp)
}
