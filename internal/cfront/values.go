package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// What the value of a pointer expression leads to, and the order in which the parts of an
// expression run. Every place that reads through a pointer, hands one on or stores one asks here,
// so that an expression means the same wherever it is written.

// leadsTo is a followed handle an expression leads to. `inside`: not the start of the object, or not
// known to be it, so that releasing the value would not be releasing the object.
type leadsTo struct {
	key    string
	disp   string
	inside bool
}

// shortConditional gives the operands of `a ?: b`, which libclang does not name.
func shortConditional(c clang.CXCursor) (cond, other clang.CXCursor, ok bool) {
	if clang.Clang_getCursorKind(c) != clang.CkUnexposedExpr {
		return cond, other, false
	}
	kids := collectChildren(c)
	if len(kids) < 3 || clang.StartOffset(kids[0]) != clang.StartOffset(kids[1]) {
		return cond, other, false
	}
	return kids[0], kids[len(kids)-1], true
}

// chosen gives the expression a `_Generic` selects, where the type names in it decide that.
func (ctx *fnCtx) chosen(c clang.CXCursor) (result clang.CXCursor, ok bool) {
	kids := collectChildren(c)
	if len(kids) < 2 {
		return result, false
	}
	canonical := strings.TrimPrefix(clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(kids[0]))), "const ")
	written := strings.TrimPrefix(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(kids[0])), "const ")
	plain := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	// the associations: the text between a comma of the selection itself and the next `:`
	toks := ctx.cursorTokens(c)
	depth, name, naming := 0, "", false
	var names []string
	for _, t := range toks {
		switch t {
		case "(", "[", "{":
			depth++
			if depth == 1 {
				continue
			}
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 1 {
				name, naming = "", true
				continue
			}
		case ":":
			if depth == 1 && naming {
				names = append(names, name)
				naming = false
			}
		}
		if naming {
			name += t
		}
	}
	var values []clang.CXCursor
	for _, k := range kids[1:] {
		if kind := clang.Clang_getCursorKind(k); kind >= 100 && kind < 200 {
			values = append(values, k)
		}
	}
	if len(values) != len(names) {
		return result, false
	}
	for i, n := range names {
		if n == plain(canonical) || n == plain(written) {
			return values[i], true
		}
	}
	return result, false
}

// lastOf gives the statements of `({ … })`.
func statementsOf(c clang.CXCursor) []clang.CXCursor {
	kids := collectChildren(c)
	if len(kids) == 1 && clang.Clang_getCursorKind(kids[0]) == clang.CkCompoundStmt {
		return collectChildren(kids[0])
	}
	return kids
}

func isExpression(c clang.CXCursor) bool {
	k := clang.Clang_getCursorKind(c)
	return k >= 100 && k < 200
}

func holdsAddress(c clang.CXCursor) bool {
	return canonicalPointer(c) || clang.IsArrayType(c)
}

// follow calls `each` with every handle the value of `e` may lead to. Where a condition decides
// between two, it is called once in each branch, with the statements of that branch.
func (ctx *fnCtx) follow(e clang.CXCursor, outp *[]*stmt, each func(leadsTo, *[]*stmt)) {
	ctx.followValue(e, outp, func(h leadsTo, o *[]*stmt) {
		if h.key != "" {
			each(h, o)
		}
	})
}

// followValue is follow, and calls `each` with an empty handle where the value leads to none.
func (ctx *fnCtx) followValue(e clang.CXCursor, outp *[]*stmt, each func(leadsTo, *[]*stmt)) {
	u := unwrap(e)
	if v, ok := ctx.valueOf(u); ok {
		ctx.followValue(v, outp, each)
		return
	}
	kids := collectChildren(u)
	inside := func(h leadsTo, o *[]*stmt) {
		h.inside = true
		each(h, o)
	}
	named := func(key, disp string) bool {
		if key == "" || !ctx.tracked[key] {
			return false
		}
		each(leadsTo{key: key, disp: disp}, outp)
		return true
	}
	branches := func(cond clang.CXCursor, then, other clang.CXCursor) {
		s := &stmt{line: clang.StartLine(u), kind: stIf}
		ctx.parseNullCond(cond, s)
		ctx.parsePredCond(cond, s)
		ctx.followValue(then, &s.thenBody, each)
		ctx.followValue(other, &s.elseBody, each)
		if len(s.thenBody)+len(s.elseBody) > 0 {
			*outp = append(*outp, s)
		}
	}
	if cond, other, ok := shortConditional(u); ok {
		branches(cond, cond, other)
		return
	}
	if ctx.takesResults && clang.Clang_getCursorKind(u) == clang.CkCallExpr && ctx.rcCountedExpr(u) == "" {
		if t := ctx.lowerTemporary(u, outp, true); t.key != "" {
			if ctx.returnsOwned(u) {
				ctx.addCallEdge(u, clang.Spelling(u), clang.StartLine(u), ckContracted)
			}
			each(leadsTo{key: t.key, disp: t.disp}, outp)
			return
		}
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr:
		if named(clang.ReferencedUsr(u), clang.Spelling(u)) {
			return
		}
	case clang.CkConditionalOperator:
		if len(kids) == 3 {
			branches(kids[0], kids[1], kids[2])
			return
		}
	case clang.CkCompoundAssign:
		if len(kids) == 2 {
			ctx.followValue(kids[0], outp, inside)
			return
		}
	case clang.CkBinaryOperator:
		if len(kids) != 2 {
			break
		}
		switch ctx.binOperator(u) {
		case "+", "-", "&", "|", "^":
			// an address computed from one: the other operand is a number
			if side, ok := ctx.addressOperand(kids[0], kids[1]); ok {
				if isZero(kids[0]) || isZero(kids[1]) {
					inside = each
				}
				ctx.followValue(side, outp, inside)
				return
			}
		}
	case clang.CkUnaryOperator:
		if len(kids) != 1 {
			break
		}
		switch first := ctx.firstTokenSpelling(u); {
		case first == "++" || first == "--":
			ctx.followValue(kids[0], outp, inside)
			return
		case ctx.stepsBehind(u):
			ctx.followValue(kids[0], outp, each)
			return
		case first == "&":
			ctx.followAddress(kids[0], outp, each)
			return
		case first == "*":
			if clang.IsArrayType(u) {
				ctx.followValue(kids[0], outp, each)
				return
			}
			if ctx.followSlot(kids[0], 0, outp, each) {
				return
			}
			if at := ctx.addrStoreTarget(u); at.has && named(at.key, at.disp) {
				return
			}
			if ps := ctx.pointeeSlot(u); named(ps.key, ps.disp) {
				return
			}
		}
	case clang.CkMemberRefExpr:
		if clang.IsArrayType(u) {
			// a member that is an array: an address in the object it is a member of
			ctx.followAddress(u, outp, each)
			return
		}
		if at := ctx.fieldPath(u); named(at.key, at.disp) {
			return
		}
		if len(kids) == 1 {
			if v, ok := memberOfLiteral(unwrap(kids[0]), clang.Spelling(u)); ok {
				ctx.followValue(v, outp, each)
				return
			}
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) != 2 {
			break
		}
		if clang.IsArrayType(u) {
			ctx.followAddress(u, outp, each)
			return
		}
		if at := ctx.fieldPath(u); named(at.key, at.disp) {
			return
		}
		if ix := constIntValue(unwrap(kids[1])); ix.known {
			if v, ok := memberOfLiteral(unwrap(kids[0]), strconv.FormatInt(ix.value, 10)); ok {
				ctx.followValue(v, outp, each)
				return
			}
			if ctx.followSlot(kids[0], int(ix.value), outp, each) {
				return
			}
		}
	case clang.CkCallExpr:
		if g := givesBack(u); clang.Clang_equalCursors(g, u) == 0 {
			ctx.followValue(g, outp, each)
			return
		}
	}
	each(leadsTo{}, outp)
}

// followSlot follows the value kept at `slots[n]`, where `slots` is an array followed by its
// elements or the address of a followed variable.
func (ctx *fnCtx) followSlot(slots clang.CXCursor, n int, outp *[]*stmt, each func(leadsTo, *[]*stmt)) bool {
	base := unwrap(slots)
	key, disp := "", ""
	switch kind := clang.Clang_getCursorKind(base); {
	case kind == clang.CkDeclRefExpr && clang.IsArrayType(base):
		el := "[" + strconv.Itoa(n) + "]"
		key, disp = clang.ReferencedUsr(base)+"::"+el, clang.Spelling(base)+el
	case kind == clang.CkDeclRefExpr && n == 0 && has(ctx.addrOf, clang.ReferencedUsr(base)):
		at := ctx.addrOf[clang.ReferencedUsr(base)]
		key, disp = at.key, at.disp
	case kind == clang.CkUnaryOperator && n == 0 && ctx.firstTokenSpelling(base) == "&":
		kids := collectChildren(base)
		if len(kids) == 1 {
			ctx.followValue(kids[0], outp, each)
			return true
		}
	}
	if key == "" || !ctx.tracked[key] {
		return false
	}
	each(leadsTo{key: key, disp: disp}, outp)
	return true
}

// followAddress follows `&place`: the object that `place` is a part of.
func (ctx *fnCtx) followAddress(place clang.CXCursor, outp *[]*stmt, each func(leadsTo, *[]*stmt)) {
	u := unwrap(place)
	kids := collectChildren(u)
	inside := func(h leadsTo, o *[]*stmt) {
		h.inside = true
		each(h, o)
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkUnaryOperator:
		if len(kids) == 1 && ctx.firstTokenSpelling(u) == "*" {
			ctx.followValue(kids[0], outp, each)
			return
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) == 2 {
			if side, ok := ctx.addressOperand(kids[0], kids[1]); ok {
				if isZero(kids[0]) || isZero(kids[1]) {
					inside = each
				}
				if clang.IsArrayType(unwrap(side)) {
					ctx.followAddress(side, outp, inside)
				} else {
					ctx.followValue(side, outp, inside)
				}
				return
			}
		}
	case clang.CkMemberRefExpr:
		if len(kids) == 1 {
			if ctx.hasArrow(u) {
				ctx.followValue(kids[0], outp, inside)
			} else {
				ctx.followAddress(kids[0], outp, inside)
			}
			return
		}
	}
	each(leadsTo{}, outp)
}

func isZero(c clang.CXCursor) bool {
	cv := constIntValue(unwrap(c))
	return cv.known && cv.value == 0
}

// addressOperand tells which of two operands is the address the other is added to.
func (ctx *fnCtx) addressOperand(l, r clang.CXCursor) (clang.CXCursor, bool) {
	address := func(c clang.CXCursor) bool {
		return holdsAddress(c) || holdsAddress(unwrap(c)) || ctx.keepsAddress(c)
	}
	switch la, ra := address(l), address(r); {
	case la && !ra:
		return l, true
	case ra && !la:
		return r, true
	}
	return l, false
}

// keepsAddress tells whether a number is the address of something followed: `(uintptr_t)p`, or a
// variable that such a value was stored in.
func (ctx *fnCtx) keepsAddress(c clang.CXCursor) bool {
	u := unwrap(c)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr:
		return ctx.tracked[clang.ReferencedUsr(u)]
	case clang.CkBinaryOperator:
		if kids := collectChildren(u); len(kids) == 2 && slices.Contains([]string{"+", "-", "&", "|", "^"}, ctx.binOperator(u)) {
			_, ok := ctx.addressOperand(kids[0], kids[1])
			return ok
		}
	}
	return false
}

// valueOf gives the part of an expression that its value comes from, where the rest is only run: the
// right side of a comma, the end of `({ … })`, the variable of an assignment, the choice of `_Generic`.
func (ctx *fnCtx) valueOf(c clang.CXCursor) (value clang.CXCursor, ok bool) {
	u := unwrap(c)
	for {
		next := u
		switch clang.Clang_getCursorKind(u) {
		case clang.CkGenericSelection:
			if v, ok := ctx.chosen(u); ok {
				next = v
			}
		case clang.CkStmtExpr:
			if list := statementsOf(u); len(list) > 0 && isExpression(list[len(list)-1]) {
				next = list[len(list)-1]
			}
		case clang.CkBinaryOperator:
			if kids := collectChildren(u); len(kids) == 2 {
				switch ctx.binOperator(u) {
				case ",":
					next = kids[1]
				case "=":
					next = kids[0]
				}
			}
		}
		if clang.Clang_equalCursors(next, u) != 0 {
			return u, ok
		}
		u, ok = unwrap(next), true
	}
}

// memberOfLiteral gives the value a member or element of a compound literal is written with.
func memberOfLiteral(c clang.CXCursor, name string) (value clang.CXCursor, ok bool) {
	if clang.Clang_getCursorKind(c) != clang.CkCompoundLiteralExpr {
		return value, false
	}
	kids := collectChildren(c)
	if len(kids) == 0 || clang.Clang_getCursorKind(kids[len(kids)-1]) != clang.CkInitListExpr {
		return value, false
	}
	var names []string
	isArray := clang.IsArrayType(c)
	if !isArray {
		rec := clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)))
		for _, m := range collectChildren(rec) {
			if clang.Clang_getCursorKind(m) == clang.CkFieldDecl {
				names = append(names, clang.Spelling(m))
			}
		}
	}
	at := 0
	for _, item := range collectChildren(kids[len(kids)-1]) {
		v := item
		if parts := collectChildren(item); clang.Clang_getCursorKind(item) == clang.CkUnexposedExpr && len(parts) >= 2 {
			// a designator
			v = parts[len(parts)-1]
			if clang.Clang_getCursorKind(parts[0]) == clang.CkMemberRef {
				at = slices.Index(names, clang.Spelling(parts[0]))
			} else if ix := constIntValue(unwrap(parts[0])); isArray && ix.known {
				at = int(ix.value)
			} else {
				return value, false
			}
		}
		if at < 0 || !isArray && at >= len(names) {
			return value, false
		}
		if isArray && strconv.Itoa(at) == name || !isArray && names[at] == name {
			return v, true
		}
		at++
	}
	return value, false
}

// bind makes `target` lead to what the value of `v` leads to. False where that is nothing followed.
func (ctx *fnCtx) bind(targetName, targetKey string, v clang.CXCursor, line int, outp *[]*stmt) bool {
	return ctx.bindMember(targetName, targetKey, tKeyIsLocal{}, v, line, outp)
}

// bindMember is bind for a member of `of`, which holds then what it is given.
func (ctx *fnCtx) bindMember(targetName, targetKey string, of tKeyIsLocal, v clang.CXCursor, line int, outp *[]*stmt) bool {
	found := false
	var body []*stmt
	local := 0
	if of.isLocal {
		local = 1
	}
	defer func(was bool) { ctx.takesResults = was }(ctx.takesResults)
	ctx.takesResults = true
	ctx.followValue(v, &body, func(h leadsTo, o *[]*stmt) {
		switch {
		case h.key == "":
			*o = append(*o, emit(ikRebind, line, targetName, "", 0, targetKey, "", 0, "", 0))
			return
		case h.inside:
			*o = append(*o, emit(ikInterior, line, targetName, h.disp, 0, targetKey, h.key, 0, "", 0))
		case h.key != targetKey && of.key != "" && strings.HasPrefix(h.key, "temporary:"):
			*o = append(*o, emit(ikFieldStore, line, h.disp, targetName, local, h.key, targetKey, 0, of.key, 0))
		case h.key != targetKey:
			*o = append(*o, emit(ikCopy, line, targetName, h.disp, 0, targetKey, h.key, 0, "", 0))
		}
		if strings.HasPrefix(h.key, "temporary:") {
			// only the target names the object from here on
			*o = append(*o, emit(ikRebind, line, h.disp, "", 0, h.key, "", 0, "", 0))
		}
		found = true
	})
	if !found {
		return false
	}
	*outp = append(*outp, body...)
	put(&ctx.tracked, targetKey, true)
	return true
}

// --- evaluation order ---------------------------------------------------------

type span struct{ kind, first, last int }

func spanOf(c clang.CXCursor) span {
	return span{int(clang.Clang_getCursorKind(c)), clang.StartOffset(c), clang.EndOffset(c)}
}

// hasRun tells whether the effects of a part of an expression were already written.
func (ctx *fnCtx) hasRun(c clang.CXCursor) bool {
	return len(ctx.ran) > 0 && has(ctx.ran, spanOf(c))
}

// runFirst writes the effects of a part of an expression as a statement of its own.
func (ctx *fnCtx) runFirst(c clang.CXCursor, outp *[]*stmt) {
	delete(ctx.ran, spanOf(c))
	ctx.lowerStmt(c, outp)
	incl(&ctx.ran, spanOf(c))
}

// evaluate writes the effects of a part of an expression whose value is used.
func (ctx *fnCtx) evaluate(c clang.CXCursor, outp *[]*stmt) {
	ctx.scanDerefs(c, outp)
	ctx.scanInvariantWrites(c, outp)
	ctx.scanGuarded(c, outp)
	ctx.lowerExprCalls(c, outp)
	ctx.scanInit(c, outp)
	ctx.scanVariant(c, outp)
	ctx.stepsAfter(c, outp)
	incl(&ctx.ran, spanOf(c))
}

// ordered tells whether an expression has parts that run in an order of their own.
func (ctx *fnCtx) ordered(c clang.CXCursor) bool {
	switch clang.Clang_getCursorKind(c) {
	case clang.CkStmtExpr:
		return true
	case clang.CkSizeOfExpr, clang.CkLambdaExpr:
		return false
	case clang.CkBinaryOperator:
		if op := ctx.binOperator(c); op == "=" || op == "," {
			return true
		}
	}
	return slices.ContainsFunc(collectChildren(c), ctx.ordered)
}

// releases tells whether a call in the expression may end the life of an object.
func (ctx *fnCtx) releases(c clang.CXCursor) bool {
	switch clang.Clang_getCursorKind(c) {
	case clang.CkSizeOfExpr, clang.CkLambdaExpr:
		return false
	case clang.CkCXXDeleteExpr:
		return true
	case clang.CkCallExpr:
		callee := clang.Spelling(c)
		if has(ctx.deallocators, callee) || slices.ContainsFunc(ctx.argContracts[callee], func(a tIdxInstrAccessor) bool {
			return a.instr == ikFree || a.instr == ikMove || a.instr == ikAdopt
		}) {
			return true
		}
	}
	return slices.ContainsFunc(collectChildren(c), ctx.releases)
}

// inOrder writes first what has to run before the rest of an expression: the left side of a comma,
// the statements of `({ … })`, an assignment inside an expression, and the parts that run only when
// a condition holds.
func (ctx *fnCtx) inOrder(c clang.CXCursor, outp *[]*stmt) {
	if !ctx.ordered(c) && !ctx.releases(c) {
		return
	}
	ctx.inOrderWithin(c, outp)
}

func (ctx *fnCtx) inOrderWithin(c clang.CXCursor, outp *[]*stmt) {
	u := unwrap(c)
	kids := collectChildren(u)
	conditional := func(cond clang.CXCursor, then, other *clang.CXCursor) {
		ctx.inOrderWithin(cond, outp)
		ctx.evaluate(cond, outp)
		s := &stmt{line: clang.StartLine(u), kind: stIf}
		ctx.parseNullCond(cond, s)
		ctx.parsePredCond(cond, s)
		if then != nil {
			ctx.inOrderWithin(*then, &s.thenBody)
			ctx.evaluate(*then, &s.thenBody)
		}
		if other != nil {
			ctx.inOrderWithin(*other, &s.elseBody)
			ctx.evaluate(*other, &s.elseBody)
		}
		*outp = append(*outp, s)
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkSizeOfExpr, clang.CkLambdaExpr:
		return
	case clang.CkGenericSelection:
		if v, ok := ctx.chosen(u); ok {
			ctx.inOrderWithin(v, outp)
			return
		}
	case clang.CkStmtExpr:
		list := statementsOf(u)
		for i, s := range list {
			if i == len(list)-1 && isExpression(s) {
				ctx.inOrderWithin(s, outp)
				return
			}
			ctx.runFirst(s, outp)
		}
		return
	case clang.CkConditionalOperator:
		if len(kids) == 3 && (ctx.ordered(kids[1]) || ctx.ordered(kids[2])) {
			conditional(kids[0], &kids[1], &kids[2])
			return
		}
	case clang.CkBinaryOperator:
		if len(kids) != 2 {
			break
		}
		switch op := ctx.binOperator(u); op {
		case ",":
			ctx.runFirst(kids[0], outp)
			ctx.inOrderWithin(kids[1], outp)
			return
		case "=":
			ctx.runFirst(u, outp)
			return
		case "&&", "||":
			if ctx.ordered(kids[1]) || ctx.releases(kids[1]) {
				if op == "&&" {
					conditional(kids[0], &kids[1], nil)
				} else {
					conditional(kids[0], nil, &kids[1])
				}
				return
			}
		}
	}
	for _, k := range kids {
		ctx.inOrderWithin(k, outp)
	}
}

// partsInOrder is inOrder for the operands of a statement that is lowered as a whole.
func (ctx *fnCtx) partsInOrder(c clang.CXCursor, outp *[]*stmt) {
	if clang.Clang_getCursorKind(c) == clang.CkBinaryOperator {
		switch ctx.binOperator(c) {
		case ",":
			return // each side is a statement
		case "&&", "||":
			ctx.inOrder(c, outp)
			return
		}
	}
	for _, k := range collectChildren(c) {
		ctx.inOrder(k, outp)
	}
}

// stepsAfter moves the pointers an expression advances once their old value was used: `*p++`.
func (ctx *fnCtx) stepsAfter(c clang.CXCursor, outp *[]*stmt) {
	if ctx.hasRun(c) {
		return
	}
	switch clang.Clang_getCursorKind(c) {
	case clang.CkSizeOfExpr, clang.CkLambdaExpr, clang.CkStmtExpr:
		return
	case clang.CkUnaryOperator:
		if ctx.stepsBehind(c) {
			ctx.step(c, outp)
		}
	}
	for _, k := range collectChildren(c) {
		ctx.stepsAfter(k, outp)
	}
}

// stepsBehind tells whether an expression is `x++` or `x--`.
func (ctx *fnCtx) stepsBehind(c clang.CXCursor) bool {
	if clang.Clang_getCursorKind(c) != clang.CkUnaryOperator {
		return false
	}
	toks := ctx.cursorTokens(c)
	if len(toks) < 2 {
		return false
	}
	last := toks[len(toks)-1]
	return (last == "++" || last == "--") && !slices.Contains([]string{"*", "&", "-", "+", "!", "~", "++", "--"}, toks[0])
}

// step writes the advance of a followed pointer.
func (ctx *fnCtx) step(c clang.CXCursor, outp *[]*stmt) {
	kids := collectChildren(c)
	if len(kids) == 0 {
		return
	}
	at := unwrap(kids[0])
	key, disp := "", ""
	if clang.Clang_getCursorKind(at) == clang.CkDeclRefExpr {
		key, disp = clang.ReferencedUsr(at), clang.Spelling(at)
	} else if canonicalPointer(at) {
		f := ctx.fieldPath(at)
		key, disp = f.key, f.disp
	}
	if key != "" && ctx.tracked[key] {
		*outp = append(*outp, emit(ikInterior, clang.StartLine(c), disp, disp, ctx.advanceStep(c), key, key, 0, "", 0))
	}
}

// --- members --------------------------------------------------------------------

// member gives the variable a member or element belongs to and the way to it: `s.in.f`, `s.a[1]`,
// `a[1]`, `h->in.f`. Only the first step may go through a pointer.
func member(c clang.CXCursor) (root clang.CXCursor, path string, arrow, ok bool) {
	kids := collectChildren(c)
	var step string
	switch clang.Clang_getCursorKind(c) {
	case clang.CkMemberRefExpr:
		if len(kids) != 1 {
			return root, "", false, false
		}
		step = "." + clang.Spelling(c)
	case clang.CkArraySubscriptExpr:
		if len(kids) != 2 {
			return root, "", false, false
		}
		ix := constIntValue(unwrap(kids[1]))
		if !ix.known {
			return root, "", false, false
		}
		step = "[" + strconv.FormatInt(ix.value, 10) + "]"
	default:
		return root, "", false, false
	}
	base := unwrap(kids[0])
	through := canonicalPointer(base)
	if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr {
		return base, strings.TrimPrefix(step, "."), through, true
	}
	if to := collectChildren(base); clang.Clang_getCursorKind(base) == clang.CkUnaryOperator && len(to) == 1 && !through {
		// `(*h).f` is `h->f`
		if v := unwrap(to[0]); clang.Clang_getCursorKind(v) == clang.CkDeclRefExpr && canonicalPointer(v) {
			return v, strings.TrimPrefix(step, "."), true, true
		}
	}
	if through {
		return root, "", false, false
	}
	root, path, arrow, ok = member(base)
	return root, path + step, arrow, ok
}

// fieldPath is fieldPath for the members that hold followed pointers: at any depth, and also where
// the variable is reached through a pointer to it (`h = &s; h->f`).
func (ctx *fnCtx) fieldPath(c clang.CXCursor) tKeyDisp {
	if clang.Clang_getCursorKind(c) == clang.CkArraySubscriptExpr {
		// `p[0]` is `*p`
		if root, path, arrow, ok := member(c); ok && arrow && path == "[0]" {
			if slot := clang.ReferencedUsr(root) + "::*"; ctx.tracked[slot] {
				return tKeyDisp{slot, clang.Spelling(root) + "[0]"}
			}
		}
	}
	if at := fieldPath(c); at.key != "" && !strings.HasPrefix(at.key, "this::") {
		root, path, arrow, ok := member(c)
		if !ok || !arrow {
			return at
		}
		if to, local := ctx.localBehind(root); local {
			return tKeyDisp{to.key + "::" + path, at.disp}
		}
		return at
	} else if at.key != "" {
		return at
	}
	root, path, arrow, ok := member(c)
	if !ok {
		return tKeyDisp{}
	}
	key := clang.ReferencedUsr(root)
	if to, local := ctx.localBehind(root); arrow && local {
		key = to.key
	}
	sep := "."
	if arrow {
		sep = "->"
	}
	if strings.HasPrefix(path, "[") {
		sep = ""
	}
	return tKeyDisp{key + "::" + path, clang.Spelling(root) + sep + path}
}

// localBehind gives the variable a pointer was given the address of, where that was one only.
func (ctx *fnCtx) localBehind(v clang.CXCursor) (tKeyDisp, bool) {
	key := clang.ReferencedUsr(v)
	at, ok := ctx.addrOf[key]
	return at, ok && !has(ctx.addrVaries, key)
}

// fieldBase is fieldBaseInfo for the members fieldPath of the context gives.
func (ctx *fnCtx) fieldBase(c clang.CXCursor) tKeyIsLocal {
	root, _, arrow, ok := member(c)
	if !ok {
		if base, slot := strings.CutSuffix(ctx.pointeeSlot(c).key, "::*"); slot {
			return tKeyIsLocal{base, false}
		}
		return fieldBaseInfo(c)
	}
	if to, local := ctx.localBehind(root); arrow && local {
		return tKeyIsLocal{to.key, true}
	}
	return tKeyIsLocal{clang.ReferencedUsr(root), clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(root)) == clang.CkVarDecl}
}

// copyMembers writes what assigning a whole struct does to the followed members of it.
func (ctx *fnCtx) copyMembers(toKey, toDisp string, isLocal bool, value clang.CXCursor, line int, outp *[]*stmt) {
	v := unwrap(value)
	from := ""
	if clang.Clang_getCursorKind(v) == clang.CkCompoundLiteralExpr {
		for _, key := range ctx.trackedUnder(toKey + "::") {
			if path, ok := strings.CutPrefix(key, toKey+"::"); ok && path != "*" && ctx.tracked[key] {
				*outp = append(*outp, emit(ikRebind, line, toDisp+"."+path, "", 0, key, "", 0, "", 0))
			}
		}
		if kids := collectChildren(v); len(kids) > 0 && clang.Clang_getCursorKind(kids[len(kids)-1]) == clang.CkInitListExpr {
			ctx.initMembers(v, kids[len(kids)-1], toKey, "", toDisp, isLocal, outp)
		}
		return
	}
	if clang.Clang_getCursorKind(v) == clang.CkDeclRefExpr {
		from = clang.ReferencedUsr(v)
	} else if clang.Clang_getCursorKind(v) == clang.CkUnaryOperator && ctx.firstTokenSpelling(v) == "*" {
		if kids := collectChildren(v); len(kids) == 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
			from = clang.ReferencedUsr(unwrap(kids[0]))
			if at, ok := ctx.localBehind(unwrap(kids[0])); ok {
				from = at.key
			}
		}
	}
	if from == toKey {
		return
	}
	copied := set[string]{}
	for _, key := range ctx.trackedUnder(from + "::") {
		path, ok := strings.CutPrefix(key, from+"::")
		if from == "" || !ok || path == "*" || !ctx.tracked[key] {
			continue
		}
		to := toKey + "::" + path
		*outp = append(*outp, emit(ikCopy, line, toDisp+"."+path, clang.Spelling(v)+"."+path, 0, to, key, 0, "", 0))
		incl(&copied, to)
	}
	for _, key := range ctx.trackedUnder(toKey + "::") {
		if path, ok := strings.CutPrefix(key, toKey+"::"); ok && path != "*" && ctx.tracked[key] && !copied[key] {
			*outp = append(*outp, emit(ikRebind, line, toDisp+"."+path, "", 0, key, "", 0, "", 0))
		}
	}
	for key := range copied {
		put(&ctx.tracked, key, true)
		if isLocal {
			incl(&ctx.fieldBaseVars, toKey)
		}
	}
}

// condition writes the effects of the condition of a branch and what it tells each side.
func (ctx *fnCtx) condition(test clang.CXCursor, s *stmt, outp *[]*stmt) {
	ctx.inOrder(test, outp)
	ctx.scanDerefs(test, outp)
	ctx.scanInvariantWrites(test, outp)
	ctx.scanGuarded(test, outp)
	ctx.lowerExprCalls(test, outp)
	ctx.lowerDiscarded(test, outp)
	ctx.scanInit(test, outp)
	ctx.scanVariant(test, outp)
	ctx.stepsAfter(test, outp)
	ctx.parseNullCond(test, s)
	ctx.parsePredCond(test, s)
	ctx.collectNonNullFacts(test, s, false)
	ctx.fillBounds(test, s)
	ctx.fillTagFacts(test, s)
	ctx.parseTrylockCond(test, s)
	ctx.parsePtrCmpCond(test, s)
}

// orderedTest gives the test of a loop where running it does more than decide about the next turn.
func (ctx *fnCtx) orderedTest(c clang.CXCursor, k int32, kids []clang.CXCursor, body clang.CXCursor, hasBody bool) (none clang.CXCursor) {
	none = clang.Clang_getNullCursor()
	test := none
	switch k {
	case clang.CkWhileStmt:
		if len(kids) >= 2 {
			test = kids[len(kids)-2]
		}
	case clang.CkDoStmt:
		if len(kids) >= 2 && !continues(kids[0]) {
			test = kids[len(kids)-1]
		}
	case clang.CkForStmt:
		if fc := ctx.forCondCursor(c, kids, body, hasBody); fc.found {
			test = fc.cur
		}
	}
	if clang.Clang_Cursor_isNull(test) != 0 || !isExpression(test) || !ctx.ordered(test) && !ctx.releases(test) && !ctx.refills(c, test) {
		return none
	}
	return test
}

// refills tells whether a loop runs while a pointer is not null and stores a new object in it for the
// next turn: `for (p = make(); p; p = make())`. It ends with a null pointer, not with an object.
func (ctx *fnCtx) refills(loop, test clang.CXCursor) bool {
	s := &stmt{kind: stIf}
	if ctx.parseNullCond(test, s); s.condKey == "" || !s.condThenNonNull {
		return false
	}
	var stores func(c clang.CXCursor) bool
	stores = func(c clang.CXCursor) bool {
		kids := collectChildren(c)
		if clang.Clang_getCursorKind(c) == clang.CkBinaryOperator && len(kids) == 2 && ctx.binOperator(c) == "=" && ctx.nullTested(unwrap(kids[0])).key == s.condKey {
			value := kids[1]
			if v, ok := ctx.valueOf(value); ok {
				value = v
			}
			if ctx.ownedResult(value).owned {
				return true
			}
		}
		return slices.ContainsFunc(kids, stores)
	}
	return stores(loop)
}

// continues tells whether a `continue` in a loop body belongs to that loop.
func continues(c clang.CXCursor) bool {
	switch clang.Clang_getCursorKind(c) {
	case clang.CkContinueStmt:
		return true
	case clang.CkForStmt, clang.CkWhileStmt, clang.CkDoStmt, clang.CkCXXForRangeStmt, clang.CkLambdaExpr:
		return false
	}
	return slices.ContainsFunc(collectChildren(c), continues)
}

// beforeSemicolon tells whether an expression stands before the first `;` of a `for`.
func (ctx *fnCtx) beforeSemicolon(loop, e clang.CXCursor) bool {
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(loop), &toks, &n)
	defer disposeTokens(ctx.tu, toks, n)
	depth := 0
	for i := range int(n) {
		switch clang.Clang_getTokenSpelling(ctx.tu, toks[i]) {
		case "(", "{", "[":
			depth++
		case ")", "}", "]":
			depth--
		case ";":
			if depth == 1 {
				return clang.StartOffset(e) < clang.OffsetOf(clang.Clang_getTokenLocation(ctx.tu, toks[i]))
			}
		}
	}
	return false
}

// refilled ends what is known of the released members of the objects a call is given: it may have
// stored something else there.
func (ctx *fnCtx) refilled(call clang.CXCursor, outp *[]*stmt) {
	n := int(clang.Clang_Cursor_getNumArguments(call))
	decl := clang.Clang_getCursorReferenced(call)
	params := int(clang.Clang_Cursor_getNumArguments(decl))
	for i := range n {
		a := unwrap(clang.Clang_Cursor_getArgument(call, uint32(i)))
		key, disp := "", ""
		if clang.Clang_getCursorKind(a) == clang.CkUnaryOperator && ctx.firstTokenSpelling(a) == "&" {
			if kids := collectChildren(a); len(kids) == 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
				key, disp = clang.ReferencedUsr(unwrap(kids[0])), clang.Spelling(unwrap(kids[0]))
			}
		} else if clang.Clang_getCursorKind(a) == clang.CkDeclRefExpr && holdsAddress(a) {
			key, disp = clang.ReferencedUsr(a), clang.Spelling(a)
			if to, ok := ctx.localBehind(a); ok {
				key, disp = to.key, to.disp
			}
		}
		if clang.IsArrayType(a) && has(ctx.fieldBaseVars, key) {
			continue // its elements are given to the function one by one
		}
		if key == "" || i < params && readsOnly(clang.Clang_Cursor_getArgument(decl, uint32(i))) {
			continue
		}
		if slices.ContainsFunc(ctx.argContracts[clang.Spelling(call)], func(a tIdxInstrAccessor) bool {
			return a.idx == i && a.instr != ikUse
		}) {
			continue // what happens to the members is declared
		}
		for _, k := range ctx.trackedUnder(key + "::") {
			if path, ok := strings.CutPrefix(k, key+"::"); ok && ctx.tracked[k] && path != "*" {
				if slices.ContainsFunc(ctx.argContracts[clang.Spelling(call)], func(c tIdxInstrAccessor) bool {
					return c.idx == i && c.accessor != "" && ctx.partOf(a, c.accessor).key == k
				}) {
					continue // it is only read
				}
				*outp = append(*outp, emit(ikRebind, clang.StartLine(call), disp+"."+path, "", 1, k, "", 0, "", 0))
			}
		}
	}
}

// readsOnly tells whether a parameter is a pointer to const.
func readsOnly(param clang.CXCursor) bool {
	return clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(param)))) != 0
}

// splitBranch is `if (a && b)` and `if (a || b)` where running b does more than decide: b then runs
// in the branch of a, and what it assigned or released is known on each way out. False where the
// condition is of another form, or where a label would have to be written twice.
func (ctx *fnCtx) splitBranch(cond clang.CXCursor, then, other *clang.CXCursor, outp *[]*stmt) bool {
	u := unwrap(cond)
	if clang.Clang_getCursorKind(u) != clang.CkBinaryOperator {
		return false
	}
	op, kids := ctx.binOperator(u), collectChildren(u)
	if op != "&&" && op != "||" || len(kids) != 2 || !ctx.ordered(kids[1]) && !ctx.releases(kids[1]) {
		return false
	}
	twice := other
	if op == "||" {
		twice = then
	}
	if twice != nil && holdsLabel(*twice) {
		return false
	}
	body := func(c *clang.CXCursor) []*stmt {
		if c == nil {
			return nil
		}
		return ctx.lowerBody([]clang.CXCursor{*c})
	}
	outer := &stmt{line: clang.StartLine(cond), kind: stIf}
	ctx.condition(kids[0], outer, outp)
	second := func(o *[]*stmt) {
		if ctx.splitBranch(kids[1], then, other, o) {
			return
		}
		s := &stmt{line: clang.StartLine(kids[1]), kind: stIf}
		ctx.condition(kids[1], s, o)
		s.thenBody, s.elseBody = body(then), body(other)
		*o = append(*o, s)
	}
	if op == "&&" {
		second(&outer.thenBody)
		outer.elseBody = body(other)
	} else {
		outer.thenBody = body(then)
		second(&outer.elseBody)
	}
	*outp = append(*outp, outer)
	return true
}

func holdsLabel(c clang.CXCursor) bool {
	return clang.Clang_getCursorKind(c) == clang.CkLabelStmt || slices.ContainsFunc(collectChildren(c), holdsLabel)
}

func isRecord(c clang.CXCursor) bool {
	return clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyRecord
}

// assignRecord is `s = t;` and `*h = t;` for the followed members of s.
func (ctx *fnCtx) assignRecord(lhs, value clang.CXCursor, line int, outp *[]*stmt) {
	at := lhs
	if clang.Clang_getCursorKind(lhs) == clang.CkUnaryOperator && ctx.firstTokenSpelling(lhs) == "*" {
		if kids := collectChildren(lhs); len(kids) == 1 {
			at = unwrap(kids[0])
		}
	}
	if clang.Clang_getCursorKind(at) != clang.CkDeclRefExpr {
		return
	}
	key := clang.ReferencedUsr(at)
	if to, ok := ctx.localBehind(at); ok && canonicalPointer(at) {
		key = to.key
	}
	ctx.copyMembers(key, clang.Spelling(at), has(ctx.localVars, key), value, line, outp)
}

// storeMember is `s.f = value;` where the value is not a followed variable itself.
func (ctx *fnCtx) storeMember(lhs clang.CXCursor, key, disp string, value clang.CXCursor, line int, outp *[]*stmt) bool {
	was := ctx.tracked[key]
	if cv := constIntValue(unwrap(value)); cv.known && cv.value == 0 {
		if was {
			*outp = append(*outp, emit(ikSetNull, line, disp, "", 0, key, "", 0, "", 0))
		}
		return true
	}
	ctx.lowerExprCalls(value, outp)
	if ctx.bindMember(disp, key, ctx.fieldBase(lhs), value, line, outp) {
		if b := ctx.fieldBase(lhs); b.isLocal {
			incl(&ctx.fieldBaseVars, b.key)
		}
	} else if was {
		*outp = append(*outp, emit(ikRebind, line, disp, "", 0, key, "", 0, "", 0))
	}
	return true
}

// --- contracts on a part of a parameter --------------------------------------------

// object is a variable or a part of one: its members are kept as `<root>::<path>`.
type object struct {
	root, path, disp string
	array            bool // its elements are what an address of it leads to
}

func (o object) part(path string) tKeyDisp {
	sep := "."
	if o.path == "" || strings.HasPrefix(path, "[") {
		sep = ""
	}
	shown := "."
	if strings.HasPrefix(path, "[") {
		shown = ""
	}
	return tKeyDisp{o.root + "::" + o.path + sep + path, o.disp + shown + path}
}

func (o object) whole() tKeyDisp {
	if o.path == "" {
		return tKeyDisp{o.root, o.disp}
	}
	return tKeyDisp{o.root + "::" + o.path, o.disp}
}

// placed gives the object an expression like `s`, `s.in`, `a[0]` or `*h` stands for.
func (ctx *fnCtx) placed(e clang.CXCursor) (object, bool) {
	u := unwrap(e)
	if v, ok := ctx.valueOf(u); ok {
		return ctx.placed(v)
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr:
		return object{clang.ReferencedUsr(u), "", clang.Spelling(u), clang.IsArrayType(u)}, true
	case clang.CkUnaryOperator:
		if kids := collectChildren(u); len(kids) == 1 && ctx.firstTokenSpelling(u) == "*" {
			return ctx.pointed(kids[0])
		}
	case clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
		if root, path, arrow, ok := member(u); ok {
			key, disp := clang.ReferencedUsr(root), ctx.fieldPath(u).disp
			if to, local := ctx.localBehind(root); arrow && local {
				if inner, below, nested := strings.Cut(to.key, "::"); nested {
					key, path = inner, below+"."+path
				} else {
					key = to.key
				}
			}
			return object{key, path, disp, clang.IsArrayType(u)}, true
		}
	}
	return object{}, false
}

// pointed gives the object an address leads to: `&s`, `h` after `h = &s`, an array for its elements.
func (ctx *fnCtx) pointed(e clang.CXCursor) (object, bool) {
	u := unwrap(e)
	if v, ok := ctx.valueOf(u); ok {
		return ctx.pointed(v)
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkUnaryOperator:
		if kids := collectChildren(u); len(kids) == 1 && ctx.firstTokenSpelling(u) == "&" {
			return ctx.placed(kids[0])
		}
	case clang.CkDeclRefExpr:
		if to, local := ctx.localBehind(u); local {
			if root, path, nested := strings.Cut(to.key, "::"); nested {
				return object{root, path, to.disp, false}, true
			}
			return object{to.key, "", to.disp, false}, true
		}
		return ctx.placed(u)
	case clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
		if clang.IsArrayType(u) {
			return ctx.placed(u)
		}
	}
	return object{}, false
}

// partOf gives the followed slot that a contract on a part of a parameter (`*p`, `p.f`, `p[1]`) is
// about, where the function is called with `arg`. Its key is empty where nothing followed is there.
func (ctx *fnCtx) partOf(arg clang.CXCursor, accessor string) tKeyDisp {
	if slot, _ := ctx.slotOf(arg, accessor); ctx.tracked[slot.key] {
		return slot
	}
	return tKeyDisp{}
}

// slotOf is partOf for a slot that need not be followed yet. `known`: it is not behind a pointer that
// came from elsewhere.
func (ctx *fnCtx) slotOf(arg clang.CXCursor, accessor string) (slot tKeyDisp, known bool) {
	var o object
	var ok bool
	byAddress := holdsAddress(arg) || holdsAddress(unwrap(arg))
	if byAddress {
		o, ok = ctx.pointed(arg)
	} else {
		o, ok = ctx.placed(arg)
	}
	if !ok {
		return tKeyDisp{}, false
	}
	switch u := unwrap(arg); {
	case accessor == "*" && o.array:
		return o.part("[0]"), true
	case accessor == "*" && clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && o.root == clang.ReferencedUsr(u):
		return tKeyDisp{o.root + "::*", "*" + o.disp}, false
	case accessor == "*":
		return o.whole(), true
	case strings.HasPrefix(accessor, "["):
		return o.part(accessor), true
	case byAddress && o.array:
		first := o.part("[0]")
		return tKeyDisp{first.key + "." + accessor, first.disp + "." + accessor}, true
	}
	return o.part(accessor), true
}

// returnsOwned tells whether the result of a call is declared `@owns`; through a function pointer,
// whether that of each of its declared targets is.
func (ctx *fnCtx) returnsOwned(call clang.CXCursor) bool {
	owned := func(name string) bool {
		c, ok := ctx.returnContracts[name]
		return ok && c.kind == rcOwned
	}
	if ind := indirectFnptr(call); ind.isIndirect {
		targets := sortedKeys(ctx.trustedTargets(ind.usr))
		return len(targets) > 0 && !slices.ContainsFunc(targets, func(t string) bool { return !owned(t) })
	}
	return owned(clang.Spelling(call))
}

// partContracts applies what a function declares about parts of the parameter that `arg` is given
// for, and tells whether something followed was there.
func (ctx *fnCtx) partContracts(contracts []tInstrAccessor, arg clang.CXCursor, line int, outp *[]*stmt) (found bool) {
	for _, c := range contracts {
		if !slices.Contains([]instrKind{ikFree, ikMove, ikAdopt, ikUse}, c.instr) {
			continue
		}
		literal := unwrap(arg)
		if v, ok := ctx.valueOf(literal); ok {
			literal = unwrap(v)
		}
		if v, ok := memberOfLiteral(literal, strings.Trim(c.accessor, "[]")); ok {
			ctx.follow(v, outp, func(h leadsTo, o *[]*stmt) {
				found = true
				*o = append(*o, emit(c.instr, line, h.disp, "", 0, h.key, "", 0, "", 0))
			})
		} else if at := ctx.partOf(arg, c.accessor); at.key != "" {
			found = true
			*outp = append(*outp, emit(c.instr, line, at.disp, "", 0, at.key, "", 0, "", 0))
		}
	}
	return found
}

// keptIn gives the pointer in `e` that this function may not keep: a borrowed or unique parameter,
// a borrowed part of one, or a copy of them.
func (ctx *fnCtx) keptIn(e clang.CXCursor) (tKeyDisp, bool) {
	u := unwrap(e)
	if v, ok := ctx.valueOf(u); ok {
		return ctx.keptIn(v)
	}
	kids := collectChildren(u)
	if clang.Clang_getCursorKind(u) == clang.CkConditionalOperator && len(kids) == 3 {
		if at, ok := ctx.keptIn(kids[1]); ok {
			return at, true
		}
		return ctx.keptIn(kids[2])
	}
	if first, other, short := shortConditional(u); short {
		for _, k := range []clang.CXCursor{first, other} {
			if at, ok := ctx.keptIn(k); ok {
				return at, true
			}
		}
		return tKeyDisp{}, false
	}
	if canonicalPointer(u) {
		for _, at := range []tKeyDisp{ctx.pointeeSlot(u), ctx.fieldPath(u)} {
			if has(ctx.curKept, at.key) {
				return at, true
			}
		}
	}
	r := ctx.ptrRoot2(u)
	if r.kind == 'P' && has(ctx.curKept, r.key) {
		return tKeyDisp{r.key, r.disp}, true
	}
	if op := clang.Clang_getCursorKind(u); op == clang.CkBinaryOperator && canonicalPointer(u) {
		for _, k := range kids { // `*p + 4`
			if at, ok := ctx.keptIn(k); ok && canonicalPointer(unwrap(k)) {
				return at, true
			}
		}
	}
	return tKeyDisp{}, false
}

// trackedUnder gives the followed members of a variable in order, without ordering all there are.
func (ctx *fnCtx) trackedUnder(prefix string) (keys []string) {
	for key := range ctx.tracked {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}
