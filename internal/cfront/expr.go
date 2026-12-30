package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// libclang front-end: lower real C / C++ into the same `Program` IR the
// engine consumes.
//
// Scope (Phase 1): straight-line code + if/else within a function body, the
// resource registry from `@mem` comment annotations, alias/interior tracking,
// and escape via `@move`-annotated calls. The goal is to run the t01–t17 cases
// on real C and reproduce the engine's verdicts.
// generic contract lookups for the resolver
// --- token helpers ----------------------------------------------------------
func (ctx *fnCtx) firstTokenSpelling(c clang.CXCursor) (result string) {
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	if n > 0 {
		arr := toks
		result = clang.Clang_getTokenSpelling(ctx.tu, arr[0])
	}
	disposeTokens(ctx.tu, toks, n)
	return result
}

var cBinaryOps = []string{"=", "==", "!=", "<", ">", "<=", ">=", "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "&&", "||", ",", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>="}

// The operator spelling of a BinaryOperator, recovered from its tokens (libclang-14 exposes
// no direct accessor): the punctuation lying between the two operands' source offsets.
//
// Inside a MACRO expansion there are no usable offsets — libclang collapses every cursor in
// an expansion onto the invocation, so both operands report the same span and the extent
// tokenises to a run that starts at the operand in the macro DEFINITION and reaches the
// invocation. The offset filter therefore found no operator at all for anything written in a
// macro. Three things went with it, and C keeps its error-path cleanup in exactly such a
// macro: the ASSIGNMENT (a release written the house way, `pivots = Relinquish(pivots);`, is
// an assignment — unlowered, so the release was invisible and the memory it freed was
// reported leaked: 4 such claims in ImageMagick's matrix.c); the NULL GUARD around it; and
// `p = realloc(p, n)`, which never drew the OOM-overwrite finding it draws everywhere else.
// In the degenerate case the token run still BEGINS with this expression, so the operator is
// the first punctuation at bracket depth zero — the top-level operator of any well-formed
// C expression, compound conditions included.
//
// For `p = new struct S` libclang-14 reports no valid end for the new-expression, and so no
// valid extent for the assignment, which then tokenises to nothing. In that case only the
// tokens from the start of the left operand to the start of the right one are read — the
// operator lies between them.
// tokensBetween reads the tokens of the checked file between two offsets.
func (ctx *fnCtx) tokensBetween(first, last int, toks *[]clang.CXToken, n *uint32) {
	from := clang.Clang_getLocationForOffset(ctx.tu, clang.MainFile, uint32(first))
	to := clang.Clang_getLocationForOffset(ctx.tu, clang.MainFile, uint32(last))
	tokenize(ctx.tu, clang.Clang_getRange(from, to), toks, n)
}

func (ctx *fnCtx) binOperator(c clang.CXCursor) (result string) {
	kids := collectChildren(c)
	if len(kids) < 2 {
		return ""
	}
	lhsEnd := clang.EndOffset(kids[0])
	rhsLoc := clang.Clang_getRangeStart(clang.Clang_getCursorExtent(kids[1]))
	// the new-expression itself
	if clang.LineOf(rhsLoc) == 0 {
		rhsLoc = clang.Clang_getCursorLocation(kids[1])
	}
	rhsStart := clang.OffsetOf(rhsLoc)
	var toks []clang.CXToken
	var n uint32
	ext := clang.Clang_getCursorExtent(c)
	if clang.LineOf(clang.Clang_getRangeStart(ext)) == 0 && rhsStart > lhsEnd {
		tokenize(ctx.tu, clang.Clang_getRange(clang.Clang_getRangeStart(clang.Clang_getCursorExtent(kids[0])), rhsLoc), &toks, &n)
	} else {
		tokenize(ctx.tu, ext, &toks, &n)
		if n == 0 && rhsStart > lhsEnd {
			// one side is written by a macro (`NULL == p`): the operator stands between the two
			ctx.tokensBetween(lhsEnd, rhsStart, &toks, &n)
		}
	}
	arr := toks
	if rhsStart > lhsEnd {
		for i := range int(n) {
			if clang.Clang_getTokenKind(arr[i]) == clang.TkPunctuation {
				s := clang.OffsetOf(clang.Clang_getTokenLocation(ctx.tu, arr[i]))
				if s >= lhsEnd && s < rhsStart {
					result = clang.Clang_getTokenSpelling(ctx.tu, arr[i])
					break
				}
			}
		}
	} else {
		// The token run still BEGINS with this expression, so the operator is the first punctuation
		// at bracket depth ZERO that is neither a bracket nor a leading unary sign. That is exactly
		// the top-level operator of `LHS op RHS` for any well-formed C expression, so the compound
		// forms a cleanup macro is built from are recovered too — `(a == NULL) || (b == NULL)`
		// returns `||`, not the inner `==`.
		prefixes := []string{"*", "&", "-", "+", "!", "~", "++", "--"}
		depth := 0
		i := 0
		for i < int(n) && clang.Clang_getTokenKind(arr[i]) == clang.TkPunctuation && slices.Contains(prefixes, clang.Clang_getTokenSpelling(ctx.tu, arr[i])) {
			i++
		}
		for i < int(n) {
			if clang.Clang_getTokenKind(arr[i]) == clang.TkPunctuation {
				t := clang.Clang_getTokenSpelling(ctx.tu, arr[i])
				if t == "(" || t == "[" || t == "{" {
					depth++
				} else if t == ")" || t == "]" || t == "}" {
					depth--
				} else if depth == 0 && t != "." && t != "->" { // a member is a part of the operand
					// Only a real C binary operator counts. A macro that takes ARGUMENTS maps its
					// expansion's cursors onto the INVOCATION including the argument list, so the run
					// begins at the macro name and the first depth-zero punctuation is the `;` or `,`
					// after it — a token that is not an operator at all. Rejecting those keeps such
					// statements exactly as unrecognised as they were, rather than lowering them as
					// something they are not.
					if slices.Contains(cBinaryOps, t) {
						result = t
					}
					break
				}
			}
			i++
		}
	}
	disposeTokens(ctx.tu, toks, n)
	return result
}

func (ctx *fnCtx) intLiteralValue(c clang.CXCursor) (result int) {
	s := ctx.firstTokenSpelling(c)
	if !tried(func() {
		result = parseInt(strip(s))
	}) {
		result = 0
	}
	return result
}

func (ctx *fnCtx) advancesTrackedPointer(c clang.CXCursor) tNameKey {
	// If `c` advances a TRACKED pointer in place — `p++` / `++p` / `p--` / `--p`
	// (a UnaryOperator) or `p += n` / `p -= n` (a CompoundAssign) — return that
	// pointer's (display, USR). Advancing a heap pointer makes it an INTERIOR
	// pointer: it no longer addresses the allocation's start, so a later `free(p)`
	// is FREE_INTERIOR (CWE-761, free not at start of buffer). Only tracked owned
	// pointers qualify — an `int` loop counter `i++` is irrelevant. ("","") if not
	// such an advance.
	k := clang.Clang_getCursorKind(c)
	if k == clang.CkUnaryOperator {
		// token-scan for ++ / -- (covers both prefix and postfix forms)
		var toks []clang.CXToken
		var n uint32
		tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
		arr := toks
		isPlusMinus := false
		for i := range int(n) {
			s := clang.Clang_getTokenSpelling(ctx.tu, arr[i])
			if s == "++" || s == "--" {
				isPlusMinus = true
				break
			}
		}
		disposeTokens(ctx.tu, toks, n)
		if isPlusMinus {
			for _, kid := range collectChildren(c) {
				o := unwrap(kid)
				if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr {
					key := clang.ReferencedUsr(o)
					if ctx.tracked[key] {
						return tNameKey{clang.Spelling(o), key}
					}
				}
			}
		}
	} else if k == clang.CkCompoundAssign {
		op := ctx.binOperator(c)
		if op == "+=" || op == "-=" {
			kids := collectChildren(c)
			if len(kids) >= 1 {
				l := unwrap(kids[0])
				if clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr {
					key := clang.ReferencedUsr(l)
					if ctx.tracked[key] {
						return tNameKey{clang.Spelling(l), key}
					}
				}
			}
		}
	}
	return tNameKey{"", ""}
}

func (ctx *fnCtx) advanceStep(c clang.CXCursor) int {
	// The CONSTANT amount a self-advance moves a pointer by — `p += 255` -> +255, `p -= 255` ->
	// -255, `p++` -> +1, `p--` -> -1 — or `offsetUnknown` when the step is not a compile-time
	// constant. Only the STEP is computed here: the running total is per-PATH and belongs to the
	// engine, which merges it at every join. A total kept here would add up
	// `if (c) p += 8; else p -= 8;` in source order and call the result 0 on both branches.
	k := clang.Clang_getCursorKind(c)
	if k == clang.CkUnaryOperator {
		var toks []clang.CXToken
		var n uint32
		tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
		defer disposeTokens(ctx.tu, toks, n)
		arr := toks
		for i := range int(n) {
			t := clang.Clang_getTokenSpelling(ctx.tu, arr[i])
			if t == "++" {
				return 1
			}
			if t == "--" {
				return -1
			}
		}
		return offsetUnknown
	}
	if k == clang.CkCompoundAssign {
		op := ctx.binOperator(c)
		kids := collectChildren(c)
		if len(kids) >= 2 && (op == "+=" || op == "-=") {
			v := constIntValue(unwrap(kids[1]))
			if v.known {
				if op == "-=" {
					return -int(v.value)
				} else {
					return int(v.value)
				}
			}
		}
	}
	return offsetUnknown
}

// --- statement lowering -----------------------------------------------------
func emit(ik instrKind, line int, a string, b string, off int, aKey string, bKey string, off2 int, cKey string, off3 int) *stmt {
	return &stmt{line: line, kind: stInstr, ik: ik, a: a, b: b, aKey: aKey, bKey: bKey, off: off, off2: off2, cKey: cKey, off3: off3}
}

func (ctx *fnCtx) pointsIntoLocal(v clang.CXCursor) tYesDisp {
	// Does expression `v` evaluate to a pointer into a function-local (stack)
	// object? Three decidable shapes, all flow-insensitive:
	// `&local`            — address-of an automatic local
	// `localArray`        — a local array name decays to a stack pointer
	// `p` (p is localAddr)— a copy of a pointer already known to point local
	// A `static` / `extern` local is excluded (its storage outlives the call).
	u := unwrap(v)
	k := clang.Clang_getCursorKind(u)
	if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(u) == "&" {
		kids := collectChildren(u)
		if len(kids) >= 1 {
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr && has(ctx.localVars, clang.ReferencedUsr(o)) {
				return tYesDisp{true, clang.Spelling(o)}
			}
			if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(o))) {
				// `&local.field` / `&localArray[i]` — the address of a PART of a stack object is as
				// dangling as the address of the whole one. Only a VALUE base counts: `&p->field` where
				// `p` is a local POINTER is the address of a member of whatever `p` points at, which is
				// not this frame's storage.
				mk := collectChildren(o)
				if len(mk) >= 1 {
					base := unwrap(mk[0])
					if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr && has(ctx.localVars, clang.ReferencedUsr(base)) && !strings.HasSuffix(strip(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(base))), "*") {
						return tYesDisp{true, clang.Spelling(base)}
					}
				}
			}
		}
	} else if k == clang.CkDeclRefExpr {
		key := clang.ReferencedUsr(u)
		if has(ctx.localArrayVars, key) || has(ctx.localAddrVars, key) {
			return tYesDisp{true, clang.Spelling(u)}
		}
	}
	return tYesDisp{false, ""}
}

func fieldPath(c clang.CXCursor) tKeyDisp {
	// A one-level field path `base->field` / `base.field` where base is a plain
	// variable, as a tracking key (base USR + "::" + field) and a display name.
	// Empty for nested paths or non-variable bases (kept bounded, no aliasing).
	kind := clang.Clang_getCursorKind(c)
	if kind == clang.CkArraySubscriptExpr {
		// `arr[2]` with a CONSTANT index on a plain variable is a field path too — element `[2]` of
		// the array (Juliet 66: `dataArray[2] = data; sink(dataArray)`). A variable index is not.
		kids := collectChildren(c)
		if len(kids) >= 2 {
			base := unwrap(kids[0])
			idx := constIntValue(unwrap(kids[1]))
			if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr && idx.known {
				el := "[" + strconv.FormatInt(int64(idx.value), 10) + "]"
				return tKeyDisp{clang.ReferencedUsr(base) + "::" + el, clang.Spelling(base) + el}
			}
		}
		return tKeyDisp{"", ""}
	}
	if kind != clang.CkMemberRefExpr {
		return tKeyDisp{"", ""}
	}
	kids := collectChildren(c)
	if len(kids) >= 1 {
		base := unwrap(kids[0])
		if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr {
			field := clang.Spelling(c)
			return tKeyDisp{clang.ReferencedUsr(base) + "::" + field, clang.Spelling(base) + "->" + field}
		}
	}
	// a member of the enclosing class inside its own member function — `this->f`, or the
	// implicit-this `f` (no variable base): keyed `this::f`, the identity ownerRef and the
	// constructor / destructor bookkeeping use (a raw member allocated in a ctor: ctorAllocs)
	if len(kids) == 0 || clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkCXXThisExpr {
		field := clang.Spelling(c)
		return tKeyDisp{"this::" + field, "this->" + field}
	}
	return tKeyDisp{"", ""}
}

func (ctx *fnCtx) pointeeSlot(c clang.CXCursor) tKeyDisp {
	// `*p` where `p` is a plain variable: the slot its POINTEE occupies, keyed like any other
	// field path (`<p usr>::*`). This is what an `@frees(*p)` / `@borrows(*p)` contract binds
	// inside the callee — the `T**` out-parameter sink, where the obligation that arrives is on
	// the pointed-to object and not on the pointer that carries it.
	if clang.Clang_getCursorKind(c) != clang.CkUnaryOperator || ctx.firstTokenSpelling(c) != "*" {
		return tKeyDisp{"", ""}
	}
	kids := collectChildren(c)
	if len(kids) != 1 {
		return tKeyDisp{"", ""}
	}
	base := unwrap(kids[0])
	if clang.Clang_getCursorKind(base) != clang.CkDeclRefExpr {
		return tKeyDisp{"", ""}
	}
	bk := clang.ReferencedUsr(base)
	// A pointer COPIED from the contracted one (`char **p = (char **)v`) derefs to the same
	// object, so it resolves to the slot the contract was seeded on rather than a fresh one.
	if !ctx.tracked[bk+"::*"] && has(ctx.pointeeAlias, bk) {
		return tKeyDisp{ctx.pointeeAlias[bk], "*" + clang.Spelling(base)}
	}
	return tKeyDisp{bk + "::*", "*" + clang.Spelling(base)}
}

func fieldBaseInfo(c clang.CXCursor) tKeyIsLocal {
	// The base variable of a one-level field path `base->field` / `base.field`: its USR key,
	// and whether it is a function-LOCAL declaration (`ckVarDecl`, i.e. NOT a parameter — a
	// parameter names the caller's struct, whose field is the caller's obligation). Empty key
	// for nested paths or a non-variable base. Lets the leak scan resolve a field origin back
	// to its container to decide whether the container carries the obligation away (escapes /
	// is the caller's) or leaves the field to leak at scope exit (#2b).
	kind := clang.Clang_getCursorKind(c)
	if kind != clang.CkMemberRefExpr && !(kind == clang.CkArraySubscriptExpr && len(fieldPath(c).key) > 0) {
		return tKeyIsLocal{"", false}
	}
	kids := collectChildren(c)
	if len(kids) >= 1 {
		base := unwrap(kids[0])
		if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr {
			isLocal := clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(base)) == clang.CkVarDecl
			return tKeyIsLocal{clang.ReferencedUsr(base), isLocal}
		}
	}
	return tKeyIsLocal{"", false}
}

func deepMemberKey(c clang.CXCursor) tKeyDisp {
	// TYPE-CONFUSION: a possibly-NESTED member access `n->u.i` keyed `<n-USR>::u.i` (and a
	// one-level `n->tag` as `<n-USR>::tag`). Walks member refs down to a plain-variable base;
	// "" for a non-variable base. Matches resolveFieldPathExpr so a `@variant` operand and the
	// access produce the same key.
	if clang.Clang_getCursorKind(c) != clang.CkMemberRefExpr {
		return tKeyDisp{"", ""}
	}
	var members []string
	cur := unwrap(c)
	for range 8 {
		if clang.Clang_getCursorKind(cur) != clang.CkMemberRefExpr {
			break
		}
		members = append(members, clang.Spelling(cur))
		kids := collectChildren(cur)
		if len(kids) == 0 {
			return tKeyDisp{"", ""}
		}
		cur = unwrap(kids[0])
	}
	if clang.Clang_getCursorKind(cur) != clang.CkDeclRefExpr {
		return tKeyDisp{"", ""}
	}
	path := ""
	for j := len(members) - 1; j >= 0; j-- {
		if len(path) > 0 {
			path += "."
		}
		path += members[j]
	}
	return tKeyDisp{clang.ReferencedUsr(cur) + "::" + path, clang.Spelling(cur) + "->" + path}
}

func allocSizeArgIndex(callee string) int {
	// SPATIAL: the child index (kids[0] is the callee ref) of the argument that gives
	switch callee {
	case "malloc", "calloc":
		return 1
	case "realloc", "aligned_alloc":
		return 2
	default:
		return -1
	}
}

// the allocation's element/byte count, for the builtin allocators. -1 = none.
// malloc(size) / calloc(count, size) — count is arg0
// realloc(p, size) / aligned_alloc(align, size)
func (ctx *fnCtx) allocCountSym(sizeExpr clang.CXCursor) tSymKeySymDisp {
	// SPATIAL: extract the COUNT identifier from an allocation-size expression so a later
	// `idx < n` bound naming the same identifier can be matched to the buffer. Handles a
	// bare `n` and `n * sizeof(T)` / `sizeof(T) * n` (the count operand). Identity only —
	// no arithmetic — so an unrecognised size yields no symbol (the buffer stays "unknown
	// size" = RED, never a false GREEN).
	e := unwrap(sizeExpr)
	if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr && clang.IsIntegerType(e) {
		return tSymKeySymDisp{clang.ReferencedUsr(e), clang.Spelling(e)}
	}
	if clang.Clang_getCursorKind(e) == clang.CkBinaryOperator && ctx.binOperator(e) == "*" {
		kids := collectChildren(e)
		if len(kids) == 2 {
			a := unwrap(kids[0])
			b := unwrap(kids[1])
			aCount := clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && clang.IsIntegerType(a) && !constIntValue(a).known
			bCount := clang.Clang_getCursorKind(b) == clang.CkDeclRefExpr && clang.IsIntegerType(b) && !constIntValue(b).known
			if aCount && !bCount {
				return tSymKeySymDisp{clang.ReferencedUsr(a), clang.Spelling(a)}
			}
			if bCount && !aCount {
				return tSymKeySymDisp{clang.ReferencedUsr(b), clang.Spelling(b)}
			}
		}
	}
	return tSymKeySymDisp{"", ""}
}

func (ctx *fnCtx) scalarTerm(c clang.CXCursor) tOkKeyDisp {
	// SPATIAL: a scalar-integer LEAF that the bounds pass tracks by identity — a
	// local / parameter variable, or a one-level field read `s->len` (keyed by its
	// field path). A field read is untrusted exactly like a parameter (a parser reads
	// lengths / offsets straight out of a struct), so making it a tracked value closes
	// the silent gap where `buf[s->idx]` / `memcpy(.., s->len)` reached a sink unchecked.
	u := unwrap(c)
	if clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && clang.IsIntegerType(u) {
		return tOkKeyDisp{true, clang.ReferencedUsr(u), clang.Spelling(u)}
	}
	if clang.Clang_getCursorKind(u) == clang.CkMemberRefExpr && clang.IsIntegerType(u) {
		tmpTuple := fieldPath(u)
		fk := tmpTuple.key
		fd := tmpTuple.disp
		if len(fk) > 0 {
			return tOkKeyDisp{true, fk, fd}
		}
	}
	return tOkKeyDisp{false, "", ""}
}

func (ctx *fnCtx) parseLinear(c clang.CXCursor) tOkKeyDispOff {
	// SPATIAL: read an expression as a simple linear form `term + k` / `term - k` / a bare
	// `term` / a pure constant, where a `term` is a variable or a field read (scalarTerm).
	// Returns ok=false for anything else (a product, a call, two variables, …) so a bound
	// built on it is not asserted. `key` empty + ok = a pure constant `off`. This lets
	// bounds and index/length expressions carry a `±k` offset (the look-ahead idiom
	// `pos + 4 <= len`, the neighbour access `buf[i + 1]`).
	u := unwrap(c)
	cv := constIntValue(u)
	if cv.known {
		return tOkKeyDispOff{true, "", "", int(cv.value)}
	}
	t := ctx.scalarTerm(u)
	if t.ok {
		return tOkKeyDispOff{true, t.key, t.disp, 0}
	}
	if clang.Clang_getCursorKind(u) == clang.CkBinaryOperator {
		op := ctx.binOperator(u)
		if op == "+" || op == "-" {
			kids := collectChildren(u)
			if len(kids) == 2 {
				l := unwrap(kids[0])
				r := unwrap(kids[1])
				lc := constIntValue(l)
				rc := constIntValue(r)
				lt := ctx.scalarTerm(l)
				rt := ctx.scalarTerm(r)
				if lt.ok && rc.known {
					var t1_ int
					if op == "+" {
						t1_ = int(rc.value)
					} else {
						t1_ = -int(rc.value)
					}
					return tOkKeyDispOff{true, lt.key, lt.disp, t1_}
				}
				if op == "+" && rt.ok && lc.known {
					return tOkKeyDispOff{true, rt.key, rt.disp, int(lc.value)}
				}
			}
		}
	}
	return tOkKeyDispOff{false, "", "", 0}
}

func (ctx *fnCtx) assignedFnName(value clang.CXCursor) string {
	// If `value` is `f` or `&f` referencing a FUNCTION declaration, its name; else "" (v3 stage 4).
	e := unwrap(value)
	if clang.Clang_getCursorKind(e) == clang.CkUnaryOperator && ctx.firstTokenSpelling(e) == "&" {
		kids := collectChildren(e)
		if len(kids) >= 1 {
			e = unwrap(kids[0])
		}
	}
	if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(e)) == clang.CkFunctionDecl {
		return clang.Spelling(e)
	}
	return ""
}

// Forward decl: defined after lowerCall (which it calls); lowerAssign below needs it.
// Forward decl: the call's effects (lowerCallCore) plus its unwinding exit; defined after them.
func raiiBaseName(typeSpelling string) string {
	// `const ns::kir_owned_scalar<std::uint32_t> &` -> `kir_owned_scalar`: strip template
	// arguments, cv / reference / pointer decorations and namespace qualifiers to the bare
	// class name the `@raii` binding recorded.
	s := typeSpelling
	lt := strings.IndexByte(s, '<')
	if lt >= 0 {
		s = s[:lt]
	}
	s = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "const ", ""), "struct ", ""), "class ", "")
	s = strings.Trim(s, " &*")
	sep := strings.LastIndex(s, "::")
	if sep >= 0 {
		s = s[sep+2:]
	}
	return strip(s)
}

func pointeeRecordName(c clang.CXCursor) string {
	// `Cluster *c` -> "Cluster": the record a declaration's POINTER type points at, stripped of
	// `struct` / cv decoration and typedef aliasing, so `@list <Type>` can be matched against it.
	// Empty for a non-pointer, or a pointer to something that is not a record.
	t := clang.Clang_getCursorType(c)
	if clang.Clang_getCanonicalType(t).Kind != clang.TyPointer {
		return ""
	}
	spelled := raiiBaseName(clang.Clang_getTypeSpelling(t))
	if len(spelled) > 0 {
		return spelled
	}
	return raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(t)))
}

func qualName(c clang.CXCursor) string {
	// `Class::method` for a member function (its semantic parent is a class / struct / class
	// template — also for an out-of-line definition); "" for a free function. Contracts on a
	// member function are stored under this key, so `action` of two classes never collide.
	p := clang.Clang_getCursorSemanticParent(c)
	pk := clang.Clang_getCursorKind(p)
	if pk == clang.CkClassDecl || pk == clang.CkStructDecl || pk == clang.CkClassTemplate || pk == clang.CkUnionDecl {
		return clang.Spelling(p) + "::" + clang.Spelling(c)
	}
	return ""
}

func constructedClassOf(e clang.CXCursor) string {
	// The class an initializer / RHS constructs: `new Derived` (the new-expression's type),
	// or a constructor call `Derived(...)` (the constructor's class). "" otherwise.
	u := unwrap(e)
	k := clang.Clang_getCursorKind(u)
	if k == clang.CkCXXNewExpr {
		return raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(u)))
	}
	if k == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) == clang.CkConstructor {
		return clang.Spelling(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(u)))
	}
	return ""
}

func classDefOfPointee(e clang.CXCursor) clang.CXCursor {
	// The class definition a pointer expression points to (`Base *b` -> Base's definition), or a
	// null cursor when the pointee is not a class / struct whose definition is in view.
	t := clang.Clang_getPointeeType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(e)))
	d := clang.Clang_getCursorDefinition(clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(t)))
	k := clang.Clang_getCursorKind(d)
	if k == clang.CkClassDecl || k == clang.CkStructDecl {
		return d
	} else {
		return clang.Clang_getNullCursor()
	}
}

func hasVirtualDestructor(cls clang.CXCursor, depth int) bool {
	// Is the destructor of class `cls` virtual — declared `virtual` here, or inherited from a base
	// whose destructor is (an overriding destructor is virtual whether or not it says so)?
	if depth > 32 || clang.Clang_Cursor_isNull(cls) != 0 {
		return false
	}
	for _, ch := range collectChildren(cls) {
		k := clang.Clang_getCursorKind(ch)
		if k == clang.CkDestructor && clang.Clang_CXXMethod_isVirtual(ch) != 0 {
			return true
		}
		if k == clang.CkCXXBaseSpecifier {
			b := clang.Clang_getCursorDefinition(clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(clang.Clang_getCursorType(ch))))
			if hasVirtualDestructor(b, depth+1) {
				return true
			}
		}
	}
	return false
}

func newClassUsr(e clang.CXCursor) string {
	// The class a `new` expression constructs (`new Derived(...)` -> Derived's USR), "" otherwise.
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) != clang.CkCXXNewExpr {
		return ""
	}
	d := classDefOfPointee(u)
	if clang.Clang_Cursor_isNull(d) != 0 {
		return ""
	} else {
		return clang.Usr(d)
	}
}

func ownerRef(c clang.CXCursor) tHasKeyDisp {
	// The owner HANDLE an RAII operation acts on: a plain variable (`up`), or a one-level field
	// path on a variable (`h.p` / `h->p` — an owner living in a struct field), keyed like every
	// other field path (`<baseUSR>::field`) so an owner field has one identity everywhere.
	e := unwrap(c)
	if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr {
		return tHasKeyDisp{true, clang.ReferencedUsr(e), clang.Spelling(e)}
	}
	if clang.Clang_getCursorKind(e) == clang.CkMemberRefExpr {
		tmpTuple := fieldPath(e)
		fk := tmpTuple.key
		fd := tmpTuple.disp
		if len(fk) > 0 {
			return tHasKeyDisp{true, fk, fd}
		}
		// a field of the enclosing class inside its own member function — `this->p`, or the
		// implicit-this `p` (a MemberRefExpr with no variable base). Keyed `this::p`, the identity
		// fnVisitor seeds for every owner field at method entry.
		kids := collectChildren(e)
		if len(kids) == 0 || clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkCXXThisExpr {
			field := clang.Spelling(e)
			return tHasKeyDisp{true, "this::" + field, "this->" + field}
		}
	}
	return tHasKeyDisp{false, "", ""}
}

func stdMoveOperand(c clang.CXCursor) tHasKeyDisp {
	// `std::move(v)` with `v` an owner handle -> that handle. The standard rvalue cast is a KNOWN
	// vocabulary form (like `free`), not an inference: for a move-only owner it IS the ownership
	// transfer (KIR's OwnershipConsume emits exactly this). Recognised by spelling `move` on a
	// callee whose USR lives in namespace std (`@N@std@`). `std::forward<T>(v)` is the same cast
	// where the instance's `T` makes its result an rvalue, and none where it is an lvalue.
	e := unwrap(c)
	if ((clang.Clang_getCursorKind(e) == clang.CkCallExpr && (clang.Spelling(e) == "move" || clang.Spelling(e) == "forward" && clang.Clang_getCanonicalType(clang.Clang_getCursorResultType(clang.Clang_getCursorReferenced(e))).Kind == clang.TyRValueReference)) && strings.Contains(clang.ReferencedUsr(e), "@N@std@")) && clang.Clang_Cursor_getNumArguments(e) == 1 {
		// one argument: the rvalue cast. The three-argument `std::move` is the algorithm that
		// moves a range, and its first argument is an iterator that stays what it was.
		mk := collectChildren(e)
		if len(mk) >= 2 {
			return ownerRef(mk[1])
		}
	}
	return tHasKeyDisp{false, "", ""}
}

const movedValueType = "std value"

// The owner class every followed class-type value is entered under.
var movedValueResets = set[string]{"assign": true, "clear": true, "emplace": true, "operator=": true, "reset": true}

// Member functions of the STANDARD LIBRARY's classes that have no precondition and leave the
// value in a known state: after one of them a moved-from value is a value again. A class of
// the program is given a value again by assignment only — what its own `clear` does is not
// something its name tells.

// Every variable or parameter of a class type that a `std::move` under `c` names. What a
// moved-from object holds is whatever its class's move operations left, which the language
// does not define, so nothing can be expected of reading it. Left out:
// * owners (`unique_ptr`, `shared_ptr`, declared `@raii` classes, structs holding them) —
// they are followed as owners already;
// * plain old data — moving it is copying it, and the source keeps its value;
// * a class declared `@valid_after_move` — it defines the state a moved-from object has.
func (ctx *fnCtx) collectMoveCandidates(c clang.CXCursor) {
	e := unwrap(c)
	if stdMoveOperand(e).has {
		mk := collectChildren(e)
		if len(mk) >= 2 && clang.Clang_getCursorKind(unwrap(mk[1])) == clang.CkDeclRefExpr {
			d := clang.Clang_getCursorReferenced(unwrap(mk[1]))
			if slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(d))) {
				t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(d))
				// an lvalue / rvalue reference: what it names
				if t.Kind == 103 || t.Kind == 104 {
					t = clang.Clang_getCanonicalType(clang.Clang_getPointeeType(t))
				}
				name := raiiBaseName(clang.Clang_getTypeSpelling(t))
				if t.Kind == 105 && clang.Clang_isPODType(t) == 0 && !has(ctx.raiiTypes, name) && !has(ctx.structOwnerFields, name) && !has(ctx.validAfterMoveTypes, name) {
					// 105: a record (class / struct)
					incl(&ctx.moveCandidates, clang.Usr(d))
				}
			}
		}
	}
	for _, ch := range collectChildren(c) {
		ctx.collectMoveCandidates(ch)
	}
}

// One read of a followed value per statement position: an expression reached by two
// lowering routes still reads the value once.
func valueRead(outp *[]*stmt, disp string, key string, line int) {
	for i := len(*outp) - 1; i >= 0; i-- {
		if (*outp)[i].kind != stInstr || (*outp)[i].line != line {
			break
		}
		if slices.Contains([]instrKind{ikMove, ikRaiiMove}, (*outp)[i].ik) && (*outp)[i].aKey == key {
			break
		}
		if (*outp)[i].ik == ikUse && (*outp)[i].aKey == key {
			return
		}
	}
	*outp = append(*outp, emit(ikUse, line, disp, "", 0, key, "", 0, "", 0))
}

// The followed class-type values an expression names outside any call — `&s`, `c ? s
// : t` — are read there. Calls are left to the call lowering, which reads their operands.
func (ctx *fnCtx) valueReadsOutsideCalls(c clang.CXCursor, outp *[]*stmt) {
	e := unwrap(c)
	k := clang.Clang_getCursorKind(e)
	if k == clang.CkCallExpr || k == clang.CkLambdaExpr {
		return
	}
	if k == clang.CkDeclRefExpr {
		if ctx.raiiVars[clang.ReferencedUsr(e)] == movedValueType {
			valueRead(outp, clang.Spelling(e), clang.ReferencedUsr(e), clang.StartLine(e))
		}
		return
	}
	for _, ch := range collectChildren(e) {
		ctx.valueReadsOutsideCalls(ch, outp)
	}
}

// The owner handles an initializer / constructor argument list moves INTO a new owner: a
// `std::move(v)` — directly, or inside the move-constructor wrapper libclang reports as a
// CallExpr spelled with the class name (children = all arguments, no callee-ref) — and a plain
// RAW handle given to an owner constructor (`unique_ptr<T> up(p)`: the owner takes p). A plain
// handle whose own type is an owner class (`shared_ptr<T> b = a`, a struct holding owners) is
// a COPY — a second live handle, never a move (a move-only owner does not compile there).
// Callers route each through moveOwner, which filters by what is actually tracked.
func (ctx *fnCtx) ownedOperandsIn(c clang.CXCursor) (result []tKeyDisp) {
	e := unwrap(c)
	for int(clang.Clang_getCursorKind(e)) == 128 && len(collectChildren(e)) > 0 {
		// `P(q)`: what the temporary is built from
		e = unwrap(collectChildren(e)[len(collectChildren(e))-1])
	}
	sm := stdMoveOperand(e)
	if sm.has {
		return []tKeyDisp{tKeyDisp{sm.key, sm.disp}}
	}
	if clang.Clang_getCursorKind(e) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(e)) == clang.CkConstructor {
		for _, ck := range collectChildren(e) {
			ism := stdMoveOperand(ck)
			if ism.has {
				result = append(result, tKeyDisp{ism.key, ism.disp})
			} else if int(clang.Clang_getCursorKind(unwrap(ck))) == 128 {
				result = append(result, ctx.ownedOperandsIn(ck)...)
			} else {
				r := ownerRef(ck)
				if !r.has {
					continue
				}
				ty := raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(unwrap(ck))))
				// a copy, not a move
				if has(ctx.raiiTypes, ty) || has(ctx.structOwnerFields, ty) {
					continue
				}
				result = append(result, tKeyDisp{r.key, r.disp})
			}
		}
	}
	return result
}

// Move an owner handle out. A struct variable that HOLDS owner fields (`std::move(h)`) moves
// every one of its owner fields; a tracked owner (or owner field) moves itself. An untracked
// handle is not an owner here and is left alone.
func (ctx *fnCtx) moveOwner(key string, disp string, line int, outp *[]*stmt) {
	if has(ctx.structOwnerVars, key) {
		for _, f := range ctx.structOwnerVars[key] {
			*outp = append(*outp, emit(ikMove, line, f.disp, "", 0, f.key, "", 0, "", 0))
		}
	} else if ctx.tracked[key] {
		*outp = append(*outp, emit(ikMove, line, disp, "", 0, key, "", 0, "", 0))
	}
}

func memberCallOn(c clang.CXCursor) tHasMethKeyDisp {
	// `obj.meth(...)` on an owner handle (a variable or a one-level field path): a CallExpr whose
	// callee is a member function and whose callee child is a MemberRefExpr on the object. The
	// library-seam accessors (`up.get()` / `up.release()` / `up.reset(p)`) are read from this shape.
	e := unwrap(c)
	if clang.Clang_getCursorKind(e) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(e)) == clang.CkCXXMethod {
		mk := collectChildren(e)
		if len(mk) >= 1 && clang.Clang_getCursorKind(unwrap(mk[0])) == clang.CkMemberRefExpr {
			mkids := collectChildren(unwrap(mk[0]))
			if len(mkids) >= 1 {
				r := ownerRef(mkids[0])
				if r.has {
					return tHasMethKeyDisp{true, clang.Spelling(e), r.key, r.disp}
				}
			}
		}
	}
	return tHasMethKeyDisp{false, "", "", ""}
}

// `(obj.*m)(…)` / `(p->*m)(…)`: the object and the pointer to member a call goes through.
func memberPointer(call clang.CXCursor) (result tHasObjPointer) {
	kids := collectChildren(call)
	if clang.Clang_getCursorKind(call) != clang.CkCallExpr || len(kids) == 0 {
		return result
	}
	callee := unwrap(kids[0])
	if clang.Clang_getCursorKind(callee) != clang.CkBinaryOperator {
		return result
	}
	sides := collectChildren(callee)
	if len(sides) == 2 {
		result = tHasObjPointer{true, sides[0], sides[1]}
	}
	return result
}

// The member function a pointer to member names wherever it is read: `&C::f`, cast to select
// an overload or not, or a constant initialised with one. A null cursor for any other: what a
// variable that can change holds at a call is not known from its declaration.
func constMemberFunction(e clang.CXCursor, depth int) (result clang.CXCursor) {
	result = clang.Clang_getNullCursor()
	if depth > 8 {
		return result
	}
	u := unwrap(e)
	// static_cast / T(…)
	for slices.Contains([]int{124, 128}, int(clang.Clang_getCursorKind(u))) {
		kids := collectChildren(u)
		if len(kids) == 0 {
			return result
		}
		u = unwrap(kids[len(kids)-1])
	}
	kids := collectChildren(u)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkUnaryOperator:
		if len(kids) == 1 {
			m := clang.Clang_getCursorReferenced(unwrap(kids[0]))
			if clang.Clang_getCursorKind(m) == clang.CkCXXMethod {
				return m
			}
		}
	case clang.CkDeclRefExpr:
		d := clang.Clang_getCursorDefinition(clang.Clang_getCursorReferenced(u))
		if clang.Clang_Cursor_isNull(d) == 0 && clang.Clang_getCursorKind(d) == clang.CkVarDecl && clang.Clang_isConstQualifiedType(clang.Clang_getCursorType(d)) != 0 {
			init_ := collectChildren(d)
			if len(init_) > 0 {
				return constMemberFunction(init_[len(init_)-1], depth+1)
			}
		}
	default:
	}
	return result
}

// The declaration a call names, through a constant pointer to member too.
func calledDecl(call clang.CXCursor) (result clang.CXCursor) {
	result = clang.Clang_getCursorReferenced(call)
	if clang.Clang_Cursor_isNull(result) != 0 || !slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod, clang.CkConstructor, clang.CkDestructor, clang.CkConversionFunction, clang.CkFunctionTemplate}, int(clang.Clang_getCursorKind(result))) {
		mp := memberPointer(call)
		if mp.has {
			result = constMemberFunction(mp.pointer, 0)
		}
	}
	return result
}

func (ctx *fnCtx) dispatchesElsewhere(call clang.CXCursor, target clang.CXCursor) bool {
	// Can the function that runs be another than `target`? A virtual member function called on an
	// object whose class is not known exactly.
	if clang.Clang_getCursorKind(target) != clang.CkCXXMethod || clang.Clang_CXXMethod_isVirtual(target) == 0 {
		return false
	}
	for _, c := range []clang.CXCursor{target, clang.Clang_getCursorSemanticParent(target)} {
		for _, ch := range collectChildren(c) {
			if int(clang.Clang_getCursorKind(ch)) == 404 {
				return false
			}
		}
	}
	if memberPointer(call).has {
		return true
	}
	kids := collectChildren(call)
	if len(kids) == 0 {
		return true
	}
	obj := unwrap(kids[0])
	if clang.Clang_getCursorKind(obj) == clang.CkMemberRefExpr {
		parts := collectChildren(obj)
		for _, p := range parts {
			// `b.Base::f()`
			if clang.Clang_getCursorKind(p) == clang.CkTypeRef {
				return false
			}
		}
		// on `this`
		if len(parts) == 0 {
			return true
		}
		obj = unwrap(parts[0])
	}
	if clang.Clang_getCursorKind(obj) != clang.CkDeclRefExpr {
		return true
	}
	if ctx.dynType[clang.ReferencedUsr(obj)] == clang.Spelling(clang.Clang_getCursorSemanticParent(target)) {
		return false
	}
	return clang.Clang_getCanonicalType(clang.Clang_getCursorType(clang.Clang_getCursorReferenced(obj))).Kind != clang.TyRecord
}

const releasedResName = "unique_ptr::released"

func (ctx *fnCtx) ownsAtExit(e clang.CXCursor, ret clang.CXCursor) bool {
	// Does the expression name a local variable or a parameter taken by value, of the function the
	// `return` leaves? What a lambda captured by reference lives on after the lambda returns.
	if clang.Clang_getCursorKind(e) != clang.CkDeclRefExpr {
		return false
	}
	d := clang.Clang_getCursorReferenced(e)
	if clang.Clang_getCanonicalType(clang.Clang_getCursorType(d)).Kind != clang.TyRecord {
		return false
	}
	for _, l := range ctx.lambdaSpans {
		if clang.StartOffset(ret) >= l.first && clang.StartOffset(ret) < l.last && !(clang.StartOffset(d) >= l.first && clang.StartOffset(d) < l.last) {
			return false
		}
	}
	return clang.Clang_getCursorKind(d) == clang.CkParmDecl || clang.Clang_getCursorKind(d) == clang.CkVarDecl && clang.HasAutomaticStorage(d)
}

func deletesItsObject(owner clang.CXCursor) bool {
	// Is it a `std::unique_ptr` with the deleter of the library? What another one does is not known.
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(owner))
	return clang.Clang_Type_getNumTemplateArguments(t) == 2 && clang.Spelling(clang.Clang_getTypeDeclaration(clang.Clang_Type_getTemplateArgumentAsType(t, 1))) == "default_delete"
}

func (ctx *fnCtx) isCopied(key string) bool {
	// Is naming the variable `key`, without `std::move`, a copy that leaves it what it holds? A class
	// value is copied, and so is a shared owner; a pointer passes on the object it points to.
	owner := ctx.raiiVars[key]
	return owner == movedValueType || (owner == "shared_ptr" || owner == "weak_ptr")
}

func callsStd(call clang.CXCursor) bool {
	// Is what `call` calls declared in namespace std?
	d := calledDecl(call)
	return clang.Clang_Cursor_isNull(d) == 0 && strings.Contains(clang.Usr(d), "@N@std@")
}

func releasesItself(t clang.CXType, ctx *fnCtx, depth int) bool {
	// Does the end of an object of type `t` release everything it holds? A smart pointer, an `@raii`
	// class, and whatever is made of such only. A raw pointer in it is somebody's to release.
	c := clang.Clang_getCanonicalType(t)
	if depth > 8 || c.Kind == clang.TyPointer {
		return false
	}
	if c.Kind == 112 {
		return releasesItself(clang.Clang_getArrayElementType(c), ctx, depth+1)
	}
	if c.Kind != clang.TyRecord {
		return !slices.Contains([]int{clang.TyLValueReference, 104}, int(c.Kind))
	}
	name := raiiBaseName(clang.Clang_getTypeSpelling(c))
	if name != movedValueType && has(ctx.raiiTypes, name) {
		return true
	}
	decl := clang.Clang_getTypeDeclaration(c)
	if strings.Contains(clang.Usr(decl), "@N@std@") {
		for i := range int(clang.Clang_Type_getNumTemplateArguments(c)) {
			a := clang.Clang_Type_getTemplateArgumentAsType(c, uint32(i))
			// a value, as the size of a `std::array`
			if a.Kind == 0 {
				continue
			}
			if slices.Contains([]string{"allocator", "default_delete"}, clang.Spelling(clang.Clang_getTypeDeclaration(a))) {
				continue
			}
			if !releasesItself(a, ctx, depth+1) {
				return false
			}
		}
		return true
	}
	for _, m := range collectChildren(decl) {
		if slices.Contains([]int{clang.CkFieldDecl, clang.CkCXXBaseSpecifier}, int(clang.Clang_getCursorKind(m))) && !releasesItself(clang.Clang_getCursorType(m), ctx, depth+1) {
			return false
		}
	}
	return true
}

// The raw pointer a built-in owner hands out through `.release()` is a KNOWN resource kind
// (koichiro's own vocabulary, like the owner itself): freed by `delete`. Registered so that a
// released pointer that nobody frees is a definite LEAK, not merely an undeclared resource.
func (ctx *fnCtx) ensureReleasedResource() {
	if !has(ctx.prog.resources, releasedResName) {
		put(&ctx.prog.resources, releasedResName, resource{name: releasedResName, freeId: "delete", freeIds: []string{"delete"}, ownerId: "", sizeId: "", declLine: 0})
	}
}

func (ctx *fnCtx) addrStoreTarget(e clang.CXCursor) tHasKeyDisp {
	// `*dataPtr` where `dataPtr = &data` was recorded (addrOf): the LOCAL `data` itself — the
	// store `*dataPtr = x` assigns it, the read `y = *dataPtr` copies it (Juliet 32).
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) != clang.CkUnaryOperator || ctx.firstTokenSpelling(u) != "*" {
		return tHasKeyDisp{false, "", ""}
	}
	bk := collectChildren(u)
	if len(bk) < 1 || clang.Clang_getCursorKind(unwrap(bk[0])) != clang.CkDeclRefExpr {
		return tHasKeyDisp{false, "", ""}
	}
	pk := clang.ReferencedUsr(unwrap(bk[0]))
	if !has(ctx.addrOf, pk) {
		return tHasKeyDisp{false, "", ""}
	}
	return tHasKeyDisp{true, ctx.addrOf[pk].key, ctx.addrOf[pk].disp}
}
