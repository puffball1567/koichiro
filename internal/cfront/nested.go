package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// Lower the argument side-effects (escape / `@frees` / `@moves` / borrow, plus lock
// and size effects) of every call embedded in an EXPRESSION that is not itself a
// statement: an `if`/`while`/`switch` condition (`if (f(p) != 0) goto fail;`), an
// assignment / initializer RHS (`int r = f(p);`), a `return` expression
// (`return take(p);`), or a call buried under an operator (`take(p) + 1`). A
// statement-form call reaches `lowerCall` via the ckCallExpr case, but a call in one
// of these positions otherwise does NOT — without this an owned pointer passed to it
// is neither escaped nor contracted, so it looks still-owned and FALSE-LEAKS at the
// function exit (the honest verdict is the same UNCONTRACTED_ESCAPE a statement-form
// call gets). The rule is: any ownership-affecting `ckCallExpr` passes through
// `lowerCall` exactly once. Recursion stops at the outermost call of a sub-tree,
// because `lowerCall` already recurses into its own nested-call arguments.
func (ctx *fnCtx) lowerExprCalls(c clang.CXCursor, outp *[]*stmt) {
	if ctx.hasRun(c) || ctx.hasRun(unwrap(c)) {
		return
	}
	cu := unwrap(c)
	switch clang.Clang_getCursorKind(cu) {
	case clang.CkSizeOfExpr:
		return // not evaluated
	case clang.CkGenericSelection:
		if v, ok := ctx.chosen(cu); ok {
			ctx.lowerExprCalls(v, outp)
			return
		}
	case clang.CkStmtExpr:
		// the statements before the last ran already
		if list := statementsOf(cu); len(list) > 0 && isExpression(list[len(list)-1]) {
			ctx.lowerExprCalls(list[len(list)-1], outp)
		}
		return
	}
	// `std::move(v)` anywhere in an expression (`y = std::move(x)`, `return std::move(x)`, a
	// condition) is the transfer itself, not a callee to lower: `v` is moved out here. An
	// untracked operand is simply skipped (never treated as an uncontracted escape).
	{
		sm := stdMoveOperand(cu)
		if sm.has {
			ctx.moveOwner(sm.key, sm.disp, clang.StartLine(cu), outp)
			return
		}
	}
	if clang.Clang_getCursorKind(cu) == clang.CkLambdaExpr {
		// A lambda appearing anywhere OTHER than `auto v = [..]{..}` (passed to a callee, returned,
		// stored in a std::function): koichiro cannot tell when — or how often — its body runs, so it
		// must not be lowered here as if it ran now. Inert if it touches no memory; refused if it
		// allocates or releases (silently ignoring that free could hide a later double free).
		if ctx.holdsMemoryOp(cu) {
			*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(cu), "lambda", "", 0, "", "", 0, "", 0))
		}
		return
	}
	if clang.Clang_getCursorKind(cu) == clang.CkCallExpr {
		ctx.lowerCall(cu, clang.StartLine(cu), outp)
		return
	}
	if clang.Clang_getCursorKind(cu) == clang.CkConditionalOperator && len(collectChildren(cu)) == 3 {
		// `c ? std::move(v) : v`: only one side is evaluated
		parts := collectChildren(cu)
		ctx.lowerExprCalls(parts[0], outp)
		s := &stmt{line: clang.StartLine(cu), kind: stIf}
		ctx.parseNullCond(parts[0], s)
		ctx.parsePredCond(parts[0], s)
		ctx.lowerExprCalls(parts[1], &s.thenBody)
		ctx.lowerExprCalls(parts[2], &s.elseBody)
		if len(s.thenBody)+len(s.elseBody) > 0 {
			*outp = append(*outp, s)
		}
		return
	}
	if clang.Clang_getCursorKind(cu) == clang.CkDeclRefExpr && ctx.raiiVars[clang.ReferencedUsr(cu)] == movedValueType {
		// a followed class-type value named in an expression is read there
		valueRead(outp, clang.Spelling(cu), clang.ReferencedUsr(cu), clang.StartLine(cu))
		return
	}
	for _, ch := range collectChildren(cu) {
		ctx.lowerExprCalls(ch, outp)
	}
}

// bufferOf gives the size of the buffer that an expression names: `sz` elements of a fixed array (-1:
// not known), or `bsym + bsymOff` elements by the variable it was allocated with ("": not known).
func (ctx *fnCtx) bufferOf(baseCur clang.CXCursor) (sz int, bsym string, bsymOff int) {
	base := unwrap(baseCur)
	sz = -1
	if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr {
		sz = clang.FixedArraySize(base)
		if sz < 0 {
			bs := ctx.bufSizeSym[clang.ReferencedUsr(base)]
			bsym = bs.symKey
			bsymOff = bs.off
		}
	} else if clang.Clang_getCursorKind(base) == clang.CkMemberRefExpr {
		// a fixed-size array member `s->buf[N]` (field buffer)
		sz = clang.FixedArraySize(base)
		if sz < 0 {
			// a pointer field sized by a declared `@counted_by`
			tmpTuple := fieldPath(base)
			fk := tmpTuple.key
			if len(fk) > 0 {
				bs := ctx.bufSizeSym[fk]
				bsym = bs.symKey
				bsymOff = bs.off
			}
		}
	}
	return sz, bsym, bsymOff
}

// constantIndex is the sink of `base[index]` for a known index.
func (ctx *fnCtx) constantIndex(base clang.CXCursor, index int, line int, outp *[]*stmt) {
	sz, bsym, bsymOff := ctx.bufferOf(base)
	if sz < 0 && len(bsym) == 0 {
		return
	}
	text := strconv.Itoa(index)
	own := "@index:" + strconv.Itoa(line) + ":" + strconv.Itoa(len(*outp))
	if index != maxInt {
		*outp = append(*outp, emit(ikValidate, line, text, "", index+1, own, "", 0, "", 0))
	}
	*outp = append(*outp, emit(ikLowBound, line, text, "", index, own, "", 0, "", 0))
	*outp = append(*outp, emit(ikIndex, line, text, "", sz, own, bsym, 0, "", bsymOff))
}

// SPATIAL sink for an access `base[idx]` (or `*(base + idx)`): emit the ikIndex the spatial
// pass checks. The index is read as one of:
// * `var ± k`                 — the sink names `var`, carrying the offset, so a neighbour
// access `buf[i + 1]` needs `i` bounded to cover `i + 1`;
// * `var++` / `var--`         — reads `var`; `++var` / `--var` reads `var ± 1` (the sink
// comes before the step, so it is stated on the old value);
// * a constant, `x % K`, `x & K`, `x & unsignedMask` — bounded by its own form. The bound
// is still checked against the buffer, through a value of its own that carries it. A
// constant index is checked when the buffer's size is known (fixed or symbolic).
// Anything else (a product, a call, two variables, a nested read) is a sink with no key:
// no bound check can be matched to it, so it is reported.
func (ctx *fnCtx) emitIndexSink(baseCur clang.CXCursor, idxCur clang.CXCursor, line int, outp *[]*stmt) {
	sz, bsym, bsymOff := ctx.bufferOf(baseCur)
	ix := unwrap(idxCur)
	sink := func(disp string, key string, off2 int, uns bool) *stmt {

		var t1_ string
		if uns {
			t1_ = "u"
		} else {
			t1_ = ""
		}
		return emit(ikIndex, line, disp, "", sz, key, bsym, off2, t1_, bsymOff)
	}
	text := strings.Join(ctx.cursorTokens(ix), "")
	// the value an expression-form index carries
	own := "@index:" + strconv.Itoa(line) + ":" + strconv.Itoa(len(*outp))
	cv := constIntValue(ix)
	if cv.known {
		if sz >= 0 || len(bsym) > 0 {
			c := int(cv.value)
			if c != maxInt {
				*outp = append(*outp, emit(ikValidate, line, text, "", c+1, own, "", 0, "", 0))
			}
			*outp = append(*outp, emit(ikLowBound, line, text, "", c, own, "", 0, "", 0))
			*outp = append(*outp, sink(text, own, 0, false))
		}
		return
	}
	lin := ctx.parseLinear(ix)
	if lin.ok && len(lin.key) > 0 {
		*outp = append(*outp, sink(lin.disp, lin.key, lin.off, clang.IsUnsignedInteger(ix)))
		return
	}
	d := ctx.incDecDelta(ix)
	if d != 0 {
		kids := collectChildren(ix)
		if len(kids) >= 1 {
			t := ctx.scalarTerm(unwrap(kids[0]))
			if t.ok {
				prefix := slices.Contains([]string{"++", "--"}, ctx.firstTokenSpelling(ix))
				var t2_ int
				if prefix {
					t2_ = d
				} else {
					t2_ = 0
				}
				*outp = append(*outp, sink(t.disp, t.key, t2_, clang.IsUnsignedInteger(unwrap(kids[0]))))
				return
			}
		}
	}
	if clang.Clang_getCursorKind(ix) == clang.CkBinaryOperator && slices.Contains([]string{"%", "&"}, ctx.binOperator(ix)) {
		kids := collectChildren(ix)
		if len(kids) == 2 {
			isMod := ctx.binOperator(ix) == "%"
			uns := clang.IsUnsignedInteger(ix)
			m := constIntValue(unwrap(kids[1]))
			if m.known && m.value > 0 && m.value < int64(maxInt) {
				// x % K < K (and >= 0 only when unsigned);  0 <= x & K <= K
				var t3_ int
				if isMod {
					t3_ = int(m.value)
				} else {
					t3_ = int(m.value) + 1
				}
				*outp = append(*outp, emit(ikValidate, line, text, "", t3_, own, "", 0, "", 0))
				if !isMod {
					*outp = append(*outp, emit(ikLowBound, line, text, "", 0, own, "", 0, "", 0))
				}
				*outp = append(*outp, sink(text, own, 0, uns))
				return
			}
			if !isMod {
				// `x & mask`, mask an unsigned variable / field: 0 <= result <= mask
				for _, mi := range []int{1, 0} {
					mt := ctx.scalarTerm(unwrap(kids[mi]))
					if mt.ok && clang.IsUnsignedInteger(unwrap(kids[mi])) {
						*outp = append(*outp, emit(ikValidate, line, text, mt.disp, 1, own, mt.key, 0, "", 0))
						*outp = append(*outp, emit(ikLowBound, line, text, "", 0, own, "", 0, "", 0))
						*outp = append(*outp, sink(text, own, 0, uns))
						return
					}
				}
			}
		}
	}
	*outp = append(*outp, sink(text, "", 0, false))
}

// Walk an expression subtree and emit `ikDeref` for `*p` / `p->x` / `p[i]`
// of a named variable. Harmless on non-nullable vars (the engine only warns
// when null-state says maybe). Does not descend into nested statements. Also emits the
// SPATIAL effects found in an expression: the index sinks, and every in-place change of a
// scalar (`i++`, `--i`, `i += k`), in evaluation order.
func (ctx *fnCtx) scanDerefs(c clang.CXCursor, outp *[]*stmt) {
	if ctx.hasRun(c) {
		return
	}
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	switch k {
	case clang.CkSizeOfExpr:
		return // not evaluated
	case clang.CkGenericSelection:
		if v, ok := ctx.chosen(c); ok {
			ctx.scanDerefs(v, outp)
			return
		}
	case clang.CkStmtExpr:
		if list := statementsOf(c); len(list) > 0 && isExpression(list[len(list)-1]) {
			ctx.scanDerefs(list[len(list)-1], outp)
		}
		return
	case clang.CkBinaryOperator:
		// SHORT-CIRCUIT `&&`: a guard conjunct (`toksuper != -1`, lifting a declared lower
		// invariant) bounds the conjuncts to its RIGHT, which are evaluated only when it holds.
		// Walk conjuncts left-to-right, emitting each guard's lift (ikLowBound) before the rest;
		// then CLEAR the lifts (ikTaint) so they do not persist past this condition (sound — a
		// later unguarded access falls back to the declared invariant, not the transient lift).
		if ctx.binOperator(c) == "&&" && len(kids) == 2 {
			var conj []clang.CXCursor
			ctx.flattenAnd(c, &conj)
			var lifted []string
			for i, cj := range conj {
				test := &stmt{line: clang.StartLine(cj), kind: stIf}
				if ctx.parseNullCond(cj, test); len(test.condKey) > 0 && i+1 < len(conj) {
					// `p && *p`: the rest runs only where the pointer is not null
					ctx.scanDerefs(cj, outp)
					for _, rest := range conj[i+1:] {
						ctx.scanDerefs(rest, &test.thenBody)
					}
					if len(test.thenBody) > 0 {
						*outp = append(*outp, test)
					}
					break
				}
				ctx.scanDerefs(cj, outp)
				g := ctx.condLowerLift(cj)
				if g.has {
					*outp = append(*outp, emit(ikLowBound, clang.StartLine(cj), "", "", g.lifted, g.key, "", 0, "", 0))
					lifted = append(lifted, g.key)
				}
			}
			for _, f := range lifted {
				*outp = append(*outp, emit(ikTaint, clang.StartLine(c), "", "", 0, f, "", 0, "", 0))
			}
			return
		}
		if ctx.binOperator(c) == "||" && len(kids) == 2 {
			ctx.scanDerefs(kids[0], outp)
			test := &stmt{line: clang.StartLine(c), kind: stIf}
			if ctx.parseNullCond(kids[0], test); len(test.condKey) > 0 {
				if ctx.scanDerefs(kids[1], &test.elseBody); len(test.elseBody) > 0 {
					*outp = append(*outp, test)
				}
			} else {
				ctx.scanDerefs(kids[1], outp)
			}
			return
		}
		for _, ch := range kids {
			ctx.scanDerefs(ch, outp)
		}
		return
	case clang.CkConditionalOperator:
		if len(kids) == 3 {
			ctx.scanDerefs(kids[0], outp)
			test := &stmt{line: clang.StartLine(c), kind: stIf}
			ctx.parseNullCond(kids[0], test)
			ctx.parsePredCond(kids[0], test)
			if len(test.condKey) > 0 {
				ctx.scanDerefs(kids[1], &test.thenBody)
				ctx.scanDerefs(kids[2], &test.elseBody)
				if len(test.thenBody)+len(test.elseBody) > 0 {
					*outp = append(*outp, test)
				}
				return
			}
			ctx.scanDerefs(kids[1], outp)
			ctx.scanDerefs(kids[2], outp)
			return
		}
	case clang.CkCompoundAssign:
		// `v OP= rhs` on a scalar: the right side is evaluated first, then `v` changes. `+=` /
		// `-=` by a constant is a step; `%= K` / `&= K` bound it; anything else leaves it with no
		// bound. A protected field written under `@maintains` is verified (and re-bounded) by the
		// invariant check instead.
		for _, ch := range kids {
			ctx.scanDerefs(ch, outp)
		}
		ctx.step(c, outp)
		if len(kids) == 2 {
			lhs := unwrap(kids[0])
			t := ctx.scalarTerm(lhs)
			if t.ok && !(has(ctx.curProtected, t.key) && has(ctx.maintainsLines, clang.StartLine(c))) {
				op := ctx.binOperator(c)
				rc := constIntValue(unwrap(kids[1]))
				line := clang.StartLine(c)
				if ((op == "+=" || op == "-=") && rc.known) && abs(rc.value) < int64(2147483647) {
					var t1_ int
					if op == "+=" {
						t1_ = int(rc.value)
					} else {
						t1_ = -int(rc.value)
					}
					var t2_ string
					if clang.IsUnsignedInteger(lhs) {
						t2_ = "u"
					} else {
						t2_ = ""
					}
					*outp = append(*outp, emit(ikScalarStep, line, t.disp, "", t1_, t.key, "", 0, t2_, 0))
				} else if op == "%=" && rc.known && rc.value > 0 {
					// the old lower bound is gone
					*outp = append(*outp, emit(ikTaint, line, t.disp, "", 0, t.key, "", 0, "", 0))
					*outp = append(*outp, emit(ikValidate, line, t.disp, "", int(rc.value), t.key, "", 0, "", 0))
				} else if op == "&=" && rc.known && rc.value >= 0 && rc.value < int64(maxInt) {
					*outp = append(*outp, emit(ikTaint, line, t.disp, "", 0, t.key, "", 0, "", 0))
					*outp = append(*outp, emit(ikValidate, line, t.disp, "", int(rc.value)+1, t.key, "", 0, "", 0))
					*outp = append(*outp, emit(ikLowBound, line, t.disp, "", 0, t.key, "", 0, "", 0))
				} else {
					*outp = append(*outp, emit(ikTaint, line, t.disp, "", 0, t.key, "", 0, "", 0))
				}
			}
		}
		return
	case clang.CkUnaryOperator:
		if ctx.firstTokenSpelling(c) == "*" && len(kids) >= 1 {
			ctx.derefVar(kids[0], clang.StartLine(c), outp)
			// `*(p + i)` / `*(i + p)` is `p[i]`; `*(p - i)` reads below `p`
			inner := unwrap(kids[0])
			if clang.Clang_getCursorKind(inner) == clang.CkBinaryOperator && slices.Contains([]string{"+", "-"}, ctx.binOperator(inner)) {
				ik := collectChildren(inner)
				if len(ik) == 2 {
					l := unwrap(ik[0])
					r := unwrap(ik[1])
					if clang.IsIntegerType(r) && !clang.IsIntegerType(l) {
						if ctx.binOperator(inner) == "+" {
							ctx.emitIndexSink(ik[0], ik[1], clang.StartLine(c), outp)
						} else if !constIntValue(r).known || clang.FixedArraySize(l) >= 0 {
							*outp = append(*outp, emit(ikIndex, clang.StartLine(c), "-("+strings.Join(ctx.cursorTokens(r), "")+")", "", clang.FixedArraySize(l), "", "", 0, "", 0))
						}
					} else if clang.IsIntegerType(l) && !clang.IsIntegerType(r) && ctx.binOperator(inner) == "+" {
						ctx.emitIndexSink(ik[1], ik[0], clang.StartLine(c), outp)
					}
				}
			}
		} else {
			if f := ctx.firstTokenSpelling(c); f == "++" || f == "--" {
				ctx.step(c, outp)
			}
			d := ctx.incDecDelta(c)
			if d != 0 && len(kids) >= 1 {
				o := unwrap(kids[0])
				t := ctx.scalarTerm(o)
				if t.ok {
					for _, ch := range kids {
						ctx.scanDerefs(ch, outp)
					}
					if !(has(ctx.curProtected, t.key) && has(ctx.maintainsLines, clang.StartLine(c))) {
						var t3_ string
						if clang.IsUnsignedInteger(o) {
							t3_ = "u"
						} else {
							t3_ = ""
						}
						*outp = append(*outp, emit(ikScalarStep, clang.StartLine(c), t.disp, "", d, t.key, "", 0, t3_, 0))
					}
					return
				}
			}
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) >= 2 {
			base, index := kids[0], kids[1]
			if (holdsAddress(index) || holdsAddress(unwrap(index))) && !holdsAddress(base) && !holdsAddress(unwrap(base)) {
				base, index = index, base // `2[p]`
			}
			if !clang.IsArrayType(c) { // the address of a row is not a read
				ctx.derefVar(base, clang.StartLine(c), outp)
			}
			ctx.emitIndexSink(base, index, clang.StartLine(c), outp)
		}
	case clang.CkMemberRefExpr:
		if len(kids) >= 1 && ctx.hasArrow(c) {
			ctx.derefVar(kids[0], clang.StartLine(c), outp)
		}
	default:
	}
	for _, ch := range kids {
		ctx.scanDerefs(ch, outp)
	}
}

func (ctx *fnCtx) protectedKeyOf(e clang.CXCursor) tKeyDisp {
	// If `e` is a PROTECTED field/var (an `@invariant` target of the current function),
	// its key + display. A one-level field path `s->f` or a bare variable.
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) == clang.CkMemberRefExpr {
		tmpTuple := fieldPath(u)
		fk := tmpTuple.key
		fd := tmpTuple.disp
		if len(fk) > 0 && (has(ctx.curProtected, fk) || has(ctx.curProtectedLow, fk)) {
			return tKeyDisp{fk, fd}
		}
	} else if clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr {
		key := clang.ReferencedUsr(u)
		if has(ctx.curProtected, key) || has(ctx.curProtectedLow, key) {
			return tKeyDisp{key, clang.Spelling(u)}
		}
	}
	return tKeyDisp{"", ""}
}

// +1 for a `++` UnaryOperator, -1 for `--`, 0 if `c` is neither (prefix or postfix,
// by token scan).
func (ctx *fnCtx) incDecDelta(c clang.CXCursor) (result int) {
	if clang.Clang_getCursorKind(c) != clang.CkUnaryOperator {
		return 0
	}
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	arr := toks
	result = 0
	for i := range int(n) {
		s := clang.Clang_getTokenSpelling(ctx.tu, arr[i])
		if s == "++" {
			result = 1
			break
		} else if s == "--" {
			result = -1
			break
		}
	}
	disposeTokens(ctx.tu, toks, n)
	return result
}

func (ctx *fnCtx) maskByKey(rhs clang.CXCursor) string {
	// If `rhs` is `X & mask` where `mask` is a bare UNSIGNED variable / field, its key — else
	// "". `X & mask` (mask >= 0) yields a value `<= mask`, so a SET `field = X & mask`
	// ESTABLISHES `field <= mask` (the power-of-two ring-buffer write `idx = (idx+1) & buffer_mask`
	// maintaining `idx <= buffer_mask`). Used by the invariant establish check.
	v := unwrap(rhs)
	if clang.Clang_getCursorKind(v) != clang.CkBinaryOperator || ctx.binOperator(v) != "&" {
		return ""
	}
	kids := collectChildren(v)
	if len(kids) != 2 {
		return ""
	}
	// prefer the right operand (`x & mask`)
	for _, mi := range []int{1, 0} {
		mt := ctx.scalarTerm(unwrap(kids[mi]))
		if mt.ok && clang.IsUnsignedInteger(unwrap(kids[mi])) {
			return mt.key
		}
	}
	return ""
}

const unknownDelta = maxInt

// a write whose delta the front-end cannot compute

// INVARIANT: handle a write to a PROTECTED field/var (an `@invariant` target), anywhere
// in an expression subtree. A NON-`@maintains` write -> ikInvariantWrite (write-barrier,
// slice 2). A `@maintains` write -> ikMaintainsCheck carrying the write's delta + the
// declared relation, so the spatial pass can verify it preserves the invariant (slice 3).
// Write forms + deltas: `f++`/`--f` (±1), `f += k`/`f -= k` (±k, k const), `f = …` /
// other compound (unknown delta -> not verifiable in this slice).
func (ctx *fnCtx) scanInvariantWrites(c clang.CXCursor, outp *[]*stmt) {
	if ctx.hasRun(c) {
		return
	}
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	// the written lvalue, if this is a write
	target := clang.CXCursor{}
	isWrite := false
	// `field = rhs` (an establishing set)
	isSet := false
	delta := unknownDelta
	switch k {
	case clang.CkBinaryOperator:
		if ctx.binOperator(c) == "=" && len(kids) >= 1 {
			// set: verified via its RHS (slice 4)
			target = kids[0]
			isWrite = true
			isSet = true
		}
	case clang.CkCompoundAssign:
		if len(kids) >= 1 {
			target = kids[0]
			isWrite = true
			op := ctx.binOperator(c)
			if len(kids) >= 2 {
				rc := constIntValue(unwrap(kids[1]))
				if op == "+=" && rc.known {
					delta = int(rc.value)
				} else if op == "-=" && rc.known {
					delta = -int(rc.value)
				}
			}
		}
	case clang.CkUnaryOperator:
		d := ctx.incDecDelta(c)
		if d != 0 && len(kids) >= 1 {
			target = kids[0]
			isWrite = true
			delta = d
		}
	default:
	}
	if isWrite {
		tmpTuple := ctx.protectedKeyOf(target)
		pk := tmpTuple.key
		pd := tmpTuple.disp
		if len(pk) > 0 {
			if has(ctx.maintainsLines, clang.StartLine(c)) {
				// The RHS as a linear form `term ± off` (shared by the upper establish + the lower
				// check); "@opaque" if koichiro cannot read it. A field may carry an UPPER invariant, a
				// LOWER invariant, or BOTH — one `@maintains` is verified against every one.
				var lin tOkKeyDispOff
				if isSet && len(kids) >= 2 {
					lin = ctx.parseLinear(kids[1])
				} else {
					lin = tOkKeyDispOff{false, "", "", 0}
				}
				var rhsKey string
				if !lin.ok {
					rhsKey = "@opaque"
				} else {
					rhsKey = lin.key
				}
				rhsUnsigned := lin.ok && len(lin.key) > 0 && has(ctx.fieldUnsigned, lin.key)
				// UPPER invariant: verify preservation
				if has(ctx.curProtected, pk) {
					inv := ctx.curProtected[pk]
					var relBit int
					if inv.rel == "<=" {
						relBit = 1
					} else {
						relBit = 0
					}
					// `field = field ± k` is a SET that is really an INCREMENT/DECREMENT (`len = len + 1`
					// ≡ `len += 1`) — verify it like a compound `+=`, not as an establishing set.
					selfDelta := isSet && lin.ok && lin.key == pk
					if isSet && len(kids) >= 2 && !selfDelta {
						// A SET establishes the relation from its RHS directly (slice 4 — the init leg).
						// `field = X & sizeOperand` establishes `field <= sizeOperand` (the mask idiom):
						// mark it cKey="@mask" so the spatial pass accepts it for a `<=` invariant.
						masked := ctx.maskByKey(kids[1]) == inv.sizeKey && len(inv.sizeKey) > 0
						var t4_ int
						if inv.sizeUnsigned {
							t4_ = 2
						} else {
							t4_ = 0
						}
						var t5_ string
						if masked {
							t5_ = "@mask"
						} else {
							t5_ = rhsKey
						}
						*outp = append(*outp, emit(ikEstablishCheck, clang.StartLine(c), pd, inv.sizeDisp, lin.off, pk, inv.sizeKey, relBit|t4_, t5_, 0))
					} else {
						var t6_ int
						if selfDelta {
							t6_ = lin.off
						} else {
							t6_ = delta
						}
						*outp = append(*outp, emit(ikMaintainsCheck, clang.StartLine(c), pd, inv.sizeDisp, t6_, pk, inv.sizeKey, relBit, "", 0))
					}
				}
				if has(ctx.curProtectedLow, pk) {
					if isSet {
						// LOWER invariant (C2): verify preservation
						// `field = rhs`: rhs >= c — a pure constant, an unsigned term (>= 0), or a
						// path-tracked `low[rhs]`. off2 bit0 = isSet, bit1 = the RHS term is unsigned.
						var t7_ int
						if rhsUnsigned {
							t7_ = 2
						} else {
							t7_ = 0
						}
						*outp = append(*outp, emit(ikLowInvariantCheck, clang.StartLine(c), pd, "", lin.off, pk, "", 1|t7_, rhsKey, 0))
					} else {
						// `++`/`--`/`+=`: a non-negative δ preserves it
						*outp = append(*outp, emit(ikLowInvariantCheck, clang.StartLine(c), pd, "", delta, pk, "", 0, "", 0))
					}
				}
			} else {
				*outp = append(*outp, emit(ikInvariantWrite, clang.StartLine(c), pd, "", 0, pk, "", 0, "", 0))
			}
		}
	}
	for _, ch := range kids {
		ctx.scanInvariantWrites(ch, outp)
	}
}

var lockTypes = []string{"pthread_mutex_t", "pthread_rwlock_t", "pthread_spinlock_t", "mtx_t", "std::mutex", "std::recursive_mutex", "std::timed_mutex", "std::recursive_timed_mutex", "std::shared_mutex", "std::shared_timed_mutex"}

var syncTypes = []string{"pthread_cond_t", "cnd_t", "pthread_once_t", "once_flag", "pthread_barrier_t", "sem_t", "std::condition_variable", "std::condition_variable_any", "std::once_flag"}

// made to be used by several threads without a lock
var threadStarters = []string{"pthread_create", "thrd_create", "thread", "jthread", "async"}

type accessMode int

const (
	amRead accessMode = iota
	amWrite
	amAddress
)

var accessModeNames = []string{"amRead", "amWrite", "amAddress"}

func (x accessMode) String() string { return accessModeNames[x] }

type fieldUse int

const (
	fuNone fieldUse = iota
	fuGuarded
	fuUndeclared
	fuVariable
	fuSetOnce
	fuConfined
	fuConfinedVar
)

var fieldUseNames = []string{"fuNone", "fuGuarded", "fuUndeclared", "fuVariable", "fuSetOnce", "fuConfined", "fuConfinedVar"}

func (x fieldUse) String() string { return fieldUseNames[x] }

// The name a type is written with, without qualifiers, array bounds or pointer stars.
func bareType(t clang.CXType) (result string) {
	result = clang.Clang_getTypeSpelling(t)
	b := strings.IndexByte(result, '[')
	if b >= 0 {
		result = result[:b]
	}
	result = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(result, "const ", ""), "volatile ", ""), "struct ", "")
	return strings.Trim(result, " *&")
}

func namesType(t clang.CXType, names []string) (result bool) {
	n := bareType(t)
	for _, x := range names {
		if n == x || strings.HasPrefix(x, "std::") && n == x[5:] {
			return true
		}
	}
	return result
}

func isAnonymousRecord(c clang.CXCursor) bool {
	n := clang.Spelling(c)
	return len(n) == 0 || strings.Contains(n, "(anonymous") || strings.Contains(n, "(unnamed")
}

// The name of the first lock among the fields of `rec` ("" = it holds none).
func (ctx *fnCtx) heldLockName(rec clang.CXCursor) (result string) {
	key := clang.Usr(rec)
	if has(ctx.lockRecords, key) {
		return ctx.lockRecords[key]
	}
	for _, f := range collectChildren(rec) {
		k := clang.Clang_getCursorKind(f)
		if k == clang.CkFieldDecl && namesType(clang.Clang_getCursorType(f), lockTypes) {
			result = clang.Spelling(f)
			break
		}
		if (int(k) == clang.CkStructDecl || int(k) == clang.CkUnionDecl || int(k) == clang.CkClassDecl) && isAnonymousRecord(f) {
			result = ctx.heldLockName(f)
			if len(result) > 0 {
				break
			}
		}
	}
	put(&ctx.lockRecords, key, result)
	return result
}

// The named record a field is a member of, through anonymous structs and unions.
func ownerRecord(field clang.CXCursor) (result clang.CXCursor) {
	result = clang.Clang_getCursorSemanticParent(field)
	for range 8 {
		if !isAnonymousRecord(result) {
			return result
		}
		up := clang.Clang_getCursorSemanticParent(result)
		if !slices.Contains([]int{clang.CkStructDecl, clang.CkUnionDecl, clang.CkClassDecl}, int(clang.Clang_getCursorKind(up))) {
			return result
		}
		result = up
	}
	return result
}
