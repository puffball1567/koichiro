package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

var refLambdaDepth int

// The events of a lambda's body, at a place where it may run: where it is called, or handed
// to something that may call it.
func (ctx *fnCtx) refLambdaBody(lambda clang.CXCursor, outp *[]*stmt) {
	// a closure that refers to itself
	if refLambdaDepth >= 2 {
		return
	}
	kids := collectChildren(lambda)
	if len(kids) == 0 || clang.Clang_getCursorKind(kids[len(kids)-1]) != clang.CkCompoundStmt {
		return
	}
	refLambdaDepth++
	ctx.refBodyStmts(kids[len(kids)-1], outp)
	refLambdaDepth--
}

// The locals holding references that the lambda captures BY VALUE — a copy that stays what
// it was when the closure was made. (One captured by reference is read when the body runs.)
func (ctx *fnCtx) refLambdaCaptures(lambda clang.CXCursor) (result []string) {
	toks := ctx.cursorTokens(lambda)
	byRefDefault := false
	var byRef []string
	var byValue []string
	i := 1
	for i < len(toks) && toks[i] != "]" {
		if toks[i] == "&" {
			if i+1 < len(toks) && !slices.Contains([]string{",", "]"}, toks[i+1]) {
				byRef = append(byRef, toks[i+1])
				i++
			} else {
				byRefDefault = true
			}
		} else if !slices.Contains([]string{",", "="}, toks[i]) {
			byValue = append(byValue, toks[i])
		}
		i++
	}
	first := clang.StartOffset(lambda)
	last := clang.EndOffset(lambda)
	seen := set[string]{}
	var walk func(ctx *fnCtx, n clang.CXCursor, res *[]string, seen *set[string])
	walk = func(ctx *fnCtx, n clang.CXCursor, res *[]string, seen *set[string]) {

		if clang.Clang_getCursorKind(n) == clang.CkDeclRefExpr {
			key := clang.ReferencedUsr(n)
			at := clang.StartOffset(clang.Clang_getCursorReferenced(n))
			if has(ctx.refTargets, key) && !has(*seen, key) && !(at >= first && at < last) {
				incl(seen, key)
				name := clang.Spelling(n)
				if slices.Contains(byValue, name) || !slices.Contains(byRef, name) && !byRefDefault {
					*res = append(*res, key)
				}
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ctx, ch, res, seen)
		}
	}
	walk(ctx, lambda, &result, &seen)
	return result
}

// The reference-validity events of one expression or declaration, in evaluation order: the
// uses of the locals that hold references, what each call may invalidate, and what an
// assignment makes its target refer into.
func (ctx *fnCtx) refEvents(n clang.CXCursor, outp *[]*stmt) {
	k := clang.Clang_getCursorKind(n)
	if k == clang.CkLambdaExpr {
		// written where it is handed over: it may run
		ctx.refLambdaBody(n, outp)
		return
	}
	kids := collectChildren(n)
	line := clang.StartLine(n)
	derive := func(ctx *fnCtx, decl clang.CXCursor, disp string, rhs clang.CXCursor, line int, outp *[]*stmt) {

		if !has(ctx.refTargets, clang.Usr(decl)) {
			return
		}
		d := ctx.refDerivation(decl, rhs)
		*outp = append(*outp, emit(ikRefDerive, line, disp, "", 0, clang.Usr(decl), strings.Join(d.sources, refGroupSep), 0, strings.Join(d.inherits, refGroupSep), 0))
	}
	rebindable := func(l clang.CXCursor) bool {

		// a variable an assignment gives a new value (a reference is written through instead)
		return clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr && slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(l)))) && refHandle(clang.Clang_getCursorReferenced(l)) != 2
	}
	switch k {
	case clang.CkDeclRefExpr:
		key := clang.ReferencedUsr(n)
		// it may run here
		if has(ctx.refLambdas, key) {
			ctx.refLambdaBody(ctx.refLambdas[key], outp)
		}
		if has(ctx.refTargets, key) {
			*outp = append(*outp, emit(ikRefUse, line, clang.Spelling(n), "", 0, key, "", 0, "", 0))
		}
		// a struct or an array used as a whole: every reference kept in it
		for _, f := range get(ctx.refAggFields, key, []tKeySteps{}) {
			*outp = append(*outp, emit(ikRefUse, line, clang.Spelling(n), "", 0, f.key, "", 0, "", 0))
		}
		return
	case clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
		// a member of a local struct that keeps references: the ones in that member only
		slot := ctx.refAggSlot(n)
		if len(slot.key) > 0 && has(ctx.refAggFields, slot.root) {
			disp := strings.Join(ctx.cursorTokens(n), "")
			// ... and what the struct held when it was made
			if has(ctx.refTargets, slot.root) {
				*outp = append(*outp, emit(ikRefUse, line, disp, "", 0, slot.root, "", 0, "", 0))
			}
			for _, f := range ctx.refAggFields[slot.root] {
				if refSlotsMeet(f.steps, slot.steps) {
					*outp = append(*outp, emit(ikRefUse, line, disp, "", 0, f.key, "", 0, "", 0))
				}
			}
			if k == clang.CkArraySubscriptExpr && len(kids) == 2 {
				ctx.refEvents(kids[1], outp)
			}
			return
		}
	case clang.CkVarDecl:
		if has(ctx.refLambdas, clang.Usr(n)) {
			// the closure holds a copy of each reference it captures by value
			var held []string
			for _, key := range ctx.refLambdaCaptures(ctx.refLambdas[clang.Usr(n)]) {
				held = append(held, key)
			}
			*outp = append(*outp, emit(ikRefDerive, line, clang.Spelling(n), "", 0, clang.Usr(n), "", 0, strings.Join(held, refGroupSep), 0))
			return
		}
		for _, ch := range kids {
			ctx.refEvents(ch, outp)
		}
		if has(ctx.refTargets, clang.Usr(n)+"\x1d") && len(kids) > 0 && clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) == 119 {
			d := ctx.refInitDerivation(unwrap(kids[len(kids)-1]))
			*outp = append(*outp, emit(ikRefDerive, line, clang.Spelling(n), "", 0, clang.Usr(n)+"\x1d", strings.Join(d.sources, refGroupSep), 0, strings.Join(d.inherits, refGroupSep), 0))
		} else if len(kids) > 0 && clang.Clang_isExpression(clang.Clang_getCursorKind(kids[len(kids)-1])) != 0 {
			derive(ctx, n, clang.Spelling(n), kids[len(kids)-1], line, outp)
		}
		return
	case clang.CkBinaryOperator:
		if len(kids) == 2 && ctx.binOperator(n) == "=" {
			ctx.refEvents(kids[1], outp)
			l := unwrap(kids[0])
			var slot tKeyRootStepsElement
			if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(l))) {
				slot = ctx.refAggSlot(l)
			} else {
				slot = tKeyRootStepsElement{"", "", make([]string, 0), false}
			}
			if rebindable(l) {
				derive(ctx, clang.Clang_getCursorReferenced(l), clang.Spelling(l), kids[1], line, outp)
			} else if len(slot.key) > 0 && has(ctx.refTargets, slot.key) {
				// the member is given a new value: what it held before is no longer used through it
				d := ctx.refDerivation(l, kids[1])
				var t2_ int
				if slot.element {
					t2_ = 1
				} else {
					t2_ = 0
				}
				*outp = append(*outp, emit(ikRefDerive, line, strings.Join(ctx.cursorTokens(l), ""), "", t2_, slot.key, strings.Join(d.sources, refGroupSep), 0, strings.Join(d.inherits, refGroupSep), 0))
			} else {
				ctx.refEvents(kids[0], outp)
			}
			return
		}
	case clang.CkCallExpr:
		if clang.Spelling(n) == "operator=" && clang.Clang_Cursor_getNumArguments(n) == 2 {
			l := unwrap(clang.Clang_Cursor_getArgument(n, 0))
			if rebindable(l) && has(ctx.refTargets, clang.ReferencedUsr(l)) {
				rhs := clang.Clang_Cursor_getArgument(n, 1)
				ctx.refEvents(rhs, outp)
				derive(ctx, clang.Clang_getCursorReferenced(l), clang.Spelling(l), rhs, line, outp)
				return
			}
		}
		for _, ch := range kids {
			ctx.refEvents(ch, outp)
		}
		ctx.refCallEffects(n, outp)
		return
	default:
	}
	for _, ch := range kids {
		ctx.refEvents(ch, outp)
	}
}

// The lowered body of a range-`for`, between the uses of the iterators the loop itself
// holds: one as each iteration starts, one as it steps to the next. The loop variable, when
// it refers into the range, is bound at the start.
func (ctx *fnCtx) refRangeBody(body clang.CXCursor, lowered []*stmt) (result []*stmt) {
	rb := ctx.refRangeBodies[clang.StartOffset(body)]
	if !ctx.refActive || len(rb.synth) == 0 {
		return slices.Clone(lowered)
	}
	result = append(result, emit(ikRefUse, rb.line, rb.disp, "", 1, rb.synth, "", 0, "", 0))
	if len(rb.varKey) > 0 {
		result = append(result, emit(ikRefDerive, rb.line, rb.varDisp, "", 0, rb.varKey, rb.source, 0, "", 0))
	}
	result = append(result, lowered...)
	result = append(result, emit(ikRefUse, rb.line, rb.disp, "", 1, rb.synth, "", 0, "", 0))
	return result
}

// The reference-validity events of statement `c` and everything nested in it, with its
// `if`s and loops kept as branches and loops — for a lambda's body, which is read from the
// source at each place the closure is used. A `return` ends the lambda, not the function
// around it, so it transfers nothing here; what follows it is read as reachable. A `switch`
// or a `try` is read as one sequence.
func (ctx *fnCtx) refBodyStmts(c clang.CXCursor, outp *[]*stmt) {
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	switch k {
	case clang.CkCompoundStmt:
		for _, ch := range kids {
			ctx.refBodyStmts(ch, outp)
		}
	case clang.CkIfStmt:
		i := 0
		if len(kids) >= 3 && slices.Contains([]int{clang.CkDeclStmt, clang.CkVarDecl}, int(clang.Clang_getCursorKind(kids[0]))) {
			ctx.refEvents(kids[0], outp)
			i = 1
		}
		if i < len(kids) {
			ctx.refEvents(kids[i], outp)
		}
		s := &stmt{line: clang.StartLine(c), kind: stIf}
		if i+1 < len(kids) {
			ctx.refBodyStmts(kids[i+1], &s.thenBody)
		}
		if i+2 < len(kids) {
			ctx.refBodyStmts(kids[i+2], &s.elseBody)
		}
		*outp = append(*outp, s)
	case clang.CkForStmt, clang.CkWhileStmt, clang.CkDoStmt:
		// the header runs on every iteration (its initialiser too: reading it again changes nothing)
		s := &stmt{line: clang.StartLine(c), kind: stLoop}
		for i := range len(kids) - 1 {
			ctx.refEvents(kids[i], &s.loopBody)
		}
		if len(kids) > 0 {
			ctx.refBodyStmts(kids[len(kids)-1], &s.loopBody)
		}
		s.headerAt = len(s.loopBody)
		*outp = append(*outp, s)
	case clang.CkCXXForRangeStmt:
		if len(kids) >= 3 {
			ctx.refEvents(kids[len(kids)-2], outp)
			rb := ctx.refRangeBodies[clang.StartOffset(kids[len(kids)-1])]
			if len(rb.synth) > 0 {
				*outp = append(*outp, emit(ikRefDerive, clang.StartLine(c), rb.disp, "", 0, rb.synth, rb.source, 0, "", 0))
			}
			var inner []*stmt
			ctx.refBodyStmts(kids[len(kids)-1], &inner)
			s := &stmt{line: clang.StartLine(c), kind: stLoop}
			s.loopBody = ctx.refRangeBody(kids[len(kids)-1], inner)
			s.headerAt = len(s.loopBody)
			*outp = append(*outp, s)
		}
	case clang.CkReturnStmt:
		for _, ch := range kids {
			ctx.refEvents(ch, outp)
		}
	default:
		ctx.refEvents(c, outp)
	}
}

// A lowered body without its reference-validity events. A lambda's body is spliced in where
// the lambda is called; its reference events are read from the source at each place the
// closure is used instead (`refLambdaBody`), a call among them, so they are not kept twice.
func withoutRefEvents(stmts []*stmt) (result []*stmt) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if !slices.Contains([]instrKind{ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn, ikRefDistinct}, s.ik) {
				result = append(result, s)
			}
		case stIf:
			c := &stmt{line: s.line, kind: stIf}
			*c = cloneStmt(*s)
			c.thenBody = withoutRefEvents(s.thenBody)
			c.elseBody = withoutRefEvents(s.elseBody)
			result = append(result, c)
		case stLoop:
			c := &stmt{line: s.line, kind: stLoop}
			*c = cloneStmt(*s)
			c.loopBody = withoutRefEvents(s.loopBody)
			// the loop's own header statements start where they did, less what was removed before them
			before := 0
			for i := range min(s.headerAt, len(s.loopBody)) {
				h := s.loopBody[i]
				if h.kind == stInstr && slices.Contains([]instrKind{ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn}, h.ik) {
					before++
				}
			}
			c.headerAt = s.headerAt - before
			result = append(result, c)
		case stSwitch:
			c := &stmt{line: s.line, kind: stSwitch}
			*c = cloneStmt(*s)
			c.cases = [][]*stmt{}
			for _, body := range s.cases {
				c.cases = append(c.cases, withoutRefEvents(body))
			}
			result = append(result, c)
		case stTry:
			c := &stmt{line: s.line, kind: stTry}
			*c = cloneStmt(*s)
			c.tryBody = withoutRefEvents(s.tryBody)
			c.handlers = [][]*stmt{}
			for _, h := range s.handlers {
				c.handlers = append(c.handlers, withoutRefEvents(h))
			}
			result = append(result, c)
		case stLabel:
			result = append(result, s)
		}
	}
	return result
}

// The events of the part of statement `c` that runs when control reaches it (as for
// `jmpLocalStmtEvents`).
func (ctx *fnCtx) refStmtEvents(c clang.CXCursor, outp *[]*stmt, post *[]*stmt) {
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	if k == clang.CkDeclStmt || clang.Clang_isExpression(k) != 0 {
		ctx.refEvents(c, outp)
	} else if k == clang.CkReturnStmt {
		for _, ch := range kids {
			ctx.refEvents(ch, outp)
		}
		if len(kids) == 1 && !ctx.resultOwns && slices.Contains([]int{clang.TyPointer, clang.TyLValueReference, clang.TyRecord}, int(canonKind(kids[0]))) {
			// what the function hands back: a pointer into what a parameter holds is something the
			// caller must know about, so the function declares it
			var roots []string
			// the callee whose silence makes it only "may"
			through := ""
			pc := refPlainCall(kids[0])
			// `return (struct Slice){ b->data, n };`
			var lit clang.CXCursor
			{
				u := unwrap(kids[0])
				if clang.Clang_getCursorKind(u) == 118 && len(collectChildren(u)) > 0 {
					u = unwrap(collectChildren(u)[len(collectChildren(u))-1])
				}
				lit = u
			}
			if pc.has {
				d := ctx.refCallSources(pc.call)
				roots = slices.Clone(d.inherits)
				for _, s := range d.sources {
					parts := strings.Split(s, refSep)
					roots = append(roots, parts[0])
					// a source the callee does not declare is a possibility, not a fact: `refSource`'s four
					// parts, then that callee's name
					if len(parts) > 4 && len(through) == 0 {
						through = parts[4]
					}
				}
			} else if clang.Clang_getCursorKind(lit) == 119 {
				d := ctx.refInitDerivation(lit)
				roots = slices.Clone(d.inherits)
				for _, s := range d.sources {
					roots = append(roots, strings.Split(s, refSep)[0])
				}
			} else {
				region := ctx.refPointee(kids[0])
				if len(ctx.refSource(region)) > 0 || region.ok && has(ctx.refTargets, region.root) {
					roots = append(roots, region.root)
				}
			}
			for _, r := range roots {
				name := ctx.refParamOf[r]
				if len(name) > 0 && !slices.Contains(ctx.refReturns, name) {
					// the expression as written, words kept apart
					shown := ""
					for _, t := range ctx.cursorTokens(kids[0]) {
						if (len(shown) > 0 && len(t) > 0 && (func(c byte) bool {
							return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
						}(shown[len(shown)-1]))) && (func(c byte) bool {
							return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
						}(t[0])) {
							shown += " "
						}
						shown += t
					}
					var t2_ int
					if ctx.refReturnsDeclared {
						t2_ = 1
					} else {
						t2_ = 0
					}
					*outp = append(*outp, emit(ikRefReturn, clang.StartLine(c), shown, name, t2_, "", "", 0, through, 0))
					break
				}
			}
		}
	} else if int(k) == clang.CkIfStmt || int(k) == clang.CkSwitchStmt {
		last := 1
		if len(kids) >= 3 && slices.Contains([]int{clang.CkDeclStmt, clang.CkVarDecl}, int(clang.Clang_getCursorKind(kids[0]))) {
			last = 2
		}
		for i := range min(last, len(kids)) {
			ctx.refEvents(kids[i], outp)
		}
	} else if k == clang.CkCXXForRangeStmt && len(kids) >= 3 {
		ctx.refEvents(kids[len(kids)-2], outp)
		body := ctx.refRangeBodies[clang.StartOffset(kids[len(kids)-1])]
		if len(body.synth) > 0 {
			*outp = append(*outp, emit(ikRefDerive, clang.StartLine(c), body.disp, "", 0, body.synth, body.source, 0, "", 0))
		}
	}
}

// SPATIAL: functions whose argument at this 0-based position is a length / count
// written into a fixed buffer — an untrusted size here is the classic overflow
// (CWE-120 / CWE-787). Emitted as an ikIndex size sink (must be validated).
var sizeArgPos = map[string]int{"fgets": 1, "memcpy": 2, "memmove": 2, "memset": 2, "read": 2, "recv": 2, "snprintf": 1, "strncat": 2, "strncpy": 2, "vsnprintf": 1}

// The 0-based position of the DESTINATION buffer argument, so the size sink can check
// the length is APPROPRIATE for that buffer (covers its size), not merely bounded.
var bufArgPos = map[string]int{"fgets": 0, "memcpy": 0, "memmove": 0, "memset": 0, "read": 1, "recv": 1, "snprintf": 0, "strncat": 0, "strncpy": 0, "vsnprintf": 0}

// SPATIAL: the 0-based position of the SOURCE (read) buffer for a copy — `len` bytes are also
// READ from here. A read past a shorter-than-`len` source is a memcpy SOURCE over-read (e.g.
// Heartbleed: copy `payload` bytes from a record that only holds `rrec_length`). Checked ONLY
// when the source's size is DECLARED (@counted_by / fixed array); an unsized source is the
// caller's contract, not flagged (else every raw-pointer copy would be RED). memset has no source.
var srcArgPos = map[string]int{"memcpy": 1, "memmove": 1, "strncat": 1, "strncpy": 1}

// SPATIAL: fixed-width binary read/write helpers (cutils.h convention). Each accesses
// `width` bytes at its FIRST argument, a `buf + idx` pointer — the classic binary-parser
// OOB when `idx + width` is not proven within the buffer (`get_u32(bc_buf + pos + 1)` with
// only `pos < bc_len`). Modelled as an ikIndex on `idx` with the highest byte `idx + width-1`
// so the existing bound check requires `idx + width - 1 < size`. get/put are symmetric (a
// read OOB and a write OOB have the same bound); the width is the byte count.
var readWidthFn = map[string]int{"get_i16": 2, "get_i32": 4, "get_i64": 8, "get_i8": 1, "get_u16": 2, "get_u32": 4, "get_u64": 8, "get_u8": 1, "put_i16": 2, "put_i32": 4, "put_i64": 8, "put_i8": 1, "put_u16": 2, "put_u32": 4, "put_u64": 8, "put_u8": 1}

// The object an expression designates, as a key that is the same wherever the same object is
// meant: a variable, and from there through fields and elements (`o->s`, `v[i]`). `owner` is the
// variable whose own object it is part of ("" once a pointer field has been followed). "" for
// anything else. A step through a pointer field that may be assigned later is marked `~`: what
// it leads to can change (see ikLockCall, and the assignments scanLockUse reports).
func (ctx *fnCtx) lockPath(c clang.CXCursor) (result tKeyDispOwner) {
	e := unwrap(c)
	switch clang.Clang_getCursorKind(e) {
	case clang.CkCXXThisExpr:
		return tKeyDispOwner{"this", "this", "this"}
	case clang.CkDeclRefExpr:
		u := clang.ReferencedUsr(e)
		if has(ctx.addressKept, u) {
			return result
		}
		return tKeyDispOwner{u, clang.Spelling(e), u}
	case clang.CkUnaryOperator:
		kids := collectChildren(e)
		if len(kids) != 1 {
			return result
		}
		// `&o->in`
		if ctx.firstTokenSpelling(e) == "&" {
			return ctx.lockPath(kids[0])
		}
		if ctx.firstTokenSpelling(e) == "*" && clang.Clang_getCursorType(e).Kind != clang.TyPointer && clang.Clang_getCursorType(kids[0]).Kind == clang.TyPointer {
			// `(*s)` is the object `s` points to; a pointer read through a pointer is not followed
			return ctx.lockPath(kids[0])
		}
	case clang.CkArraySubscriptExpr:
		kids := collectChildren(e)
		if len(kids) != 2 || clang.Clang_getCanonicalType(clang.Clang_getCursorType(e)).Kind == clang.TyPointer {
			return result
		}
		b := ctx.lockPath(kids[0])
		if len(b.key) == 0 {
			return result
		}
		i := unwrap(kids[1])
		v := constIntValue(i)
		var ik string
		var id string
		if v.known {
			tmpTupleAsgn := tF0F16{strconv.FormatInt(int64(v.value), 10), strconv.FormatInt(int64(v.value), 10)}
			ik = tmpTupleAsgn.f0
			id = tmpTupleAsgn.f1
		} else if clang.Clang_getCursorKind(i) == clang.CkDeclRefExpr && !has(ctx.addressKept, clang.ReferencedUsr(i)) {
			tmpTupleAsgn := tF0F16{clang.ReferencedUsr(i), clang.Spelling(i)}
			ik = tmpTupleAsgn.f0
			id = tmpTupleAsgn.f1
		} else {
			return result
		}
		return tKeyDispOwner{b.key + "[" + ik + "]", b.disp + "[" + id + "]", b.owner}
	case clang.CkMemberRefExpr:
		field := clang.Clang_getCursorReferenced(e)
		if clang.Clang_getCursorKind(field) != clang.CkFieldDecl {
			return result
		}
		kids := collectChildren(e)
		var b tKeyDispOwner
		if len(kids) == 0 {
			b = tKeyDispOwner{"this", "this", "this"}
		} else {
			b = ctx.lockPath(kids[0])
		}
		if len(b.key) == 0 {
			return result
		}
		// an anonymous struct or union
		if len(clang.Spelling(e)) == 0 {
			return b
		}
		t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(field))
		var dot string
		if len(kids) > 0 && clang.Clang_getCanonicalType(clang.Clang_getCursorType(unwrap(kids[0]))).Kind != clang.TyPointer {
			dot = "."
		} else {
			dot = "->"
		}
		pointer := t.Kind == clang.TyPointer
		fixed := !pointer || has(ctx.setOnceMember, clang.Usr(field)) || clang.Clang_isConstQualifiedType(t) != 0
		var t3_ string
		if fixed {
			t3_ = ""
		} else {
			t3_ = "~"
		}
		var t4_ string
		if pointer {
			t4_ = ""
		} else {
			t4_ = b.owner
		}
		return tKeyDispOwner{b.key + "::" + t3_ + clang.Spelling(e), b.disp + dot + clang.Spelling(e), t4_}
	default:
	}
	return result
}

func (ctx *fnCtx) lockKeyOf(arg clang.CXCursor) tKeyDispClsBase {
	// The identity of a lock named by an acquire/release argument: `&s->lock` -> the `s->lock`
	// field-path key, `&g` / `g` -> the variable key. Returns ("","","","") if not a simple lock ref.
	// `cls`/`base` are populated ONLY for a FIELD-instance lock carrying an `@lock_class` (its class
	// name + the base variable's USR) — the v3 stage-3 inputs for the same-class canonical-order check.
	// A class-keyed global / pointer alias leaves them empty (those collide by key, not by instance).
	e := unwrap(arg)
	if clang.Clang_getCursorKind(e) == clang.CkUnaryOperator && ctx.firstTokenSpelling(e) == "&" {
		kids := collectChildren(e)
		if len(kids) >= 1 {
			e = unwrap(kids[0])
		}
	}
	if clang.Clang_getCursorKind(e) == clang.CkMemberRefExpr {
		tmpTuple := fieldPath(e)
		fk := tmpTuple.key
		fd := tmpTuple.disp
		if len(fk) > 0 {
			// the lock field's declared class
			cls := ctx.fieldClass[clang.ReferencedUsr(e)]
			base := ""
			if len(cls) > 0 {
				// the base variable (`a` of `a->lock`)
				kids := collectChildren(e)
				if len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr {
					base = clang.ReferencedUsr(unwrap(kids[0]))
				}
			}
			return tKeyDispClsBase{fk, fd, cls, base}
		}
		// `&o->s->lock`, `&v[i].lock`
		p := ctx.lockPath(e)
		if len(p.key) > 0 {
			kids := collectChildren(e)
			var t1_ string
			if len(kids) > 0 {
				t1_ = ctx.lockPath(kids[0]).key
			} else {
				t1_ = ""
			}
			return tKeyDispClsBase{p.key, strings.ReplaceAll(p.disp, ".", "->"), ctx.fieldClass[clang.ReferencedUsr(e)], t1_}
		}
	} else if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr {
		u := clang.ReferencedUsr(e)
		// classed global: key by class
		if has(ctx.varClass, u) {
			return tKeyDispClsBase{ctx.varClass[u], ctx.varClass[u], "", ""}
		}
		// a verified pointer alias of a classed lock
		if has(ctx.lockAliasClass, u) {
			return tKeyDispClsBase{ctx.lockAliasClass[u], ctx.lockAliasClass[u], "", ""}
		}
		return tKeyDispClsBase{u, clang.Spelling(e), "", ""}
	}
	return tKeyDispClsBase{"", "", "", ""}
}

func (ctx *fnCtx) requiredLockSink(call clang.CXCursor, reqExpr string) tDispKey {
	// Resolve a `@requires_lock` operand at a CALL SITE. A bare name (`g_lock`) is a global /
	// file-scope lock -> (name, "") matched by display. A `param->field` form is mapped through
	// the callee's parameter to THIS call's argument and keyed in the CALLER's space:
	// `@requires_lock(s->lock)` + `helper(x)` -> (`x->lock`, `<x-USR>::lock`), the same key the
	// caller's held-set uses for `x->lock`. Unresolvable (param unnamed / arg not a plain var) ->
	// (reqExpr, "") which matches no held lock = a sound refusal (default-red).
	if !strings.Contains(reqExpr, "->") {
		return tDispKey{reqExpr, ""}
	}
	parts := strings.Split(reqExpr, "->")
	if len(parts) != 2 {
		return tDispKey{reqExpr, ""}
	}
	pname := strip(parts[0])
	field := strip(parts[1])
	// the callee parameter index named `pname`
	idx := -1
	i := 0
	for _, k := range collectChildren(clang.Clang_getCursorReferenced(call)) {
		if clang.Clang_getCursorKind(k) == clang.CkParmDecl {
			if clang.Spelling(k) == pname {
				idx = i
				break
			}
			i++
		}
	}
	if idx < 0 {
		return tDispKey{reqExpr, ""}
	}
	// kids[0] = callee ref; args from kids[1]
	kids := collectChildren(call)
	if idx+1 >= len(kids) {
		return tDispKey{reqExpr, ""}
	}
	arg := unwrap(kids[idx+1])
	if clang.Clang_getCursorKind(arg) == clang.CkDeclRefExpr {
		return tDispKey{clang.Spelling(arg) + "->" + field, clang.ReferencedUsr(arg) + "::" + field}
	}
	// `grow(o->s)`, `grow(&v[i])`
	p := ctx.lockPath(arg)
	if len(p.key) > 0 {
		return tDispKey{p.disp + "->" + field, p.key + "::" + field}
	}
	return tDispKey{reqExpr, ""}
}

func (ctx *fnCtx) splitBufOff(c clang.CXCursor, accOff int) tOkBaseIdxIdxKey {
	// Decompose a pointer expression `buf + idx` (with any constant addends) into its
	// BUFFER base and the integer INDEX linear form. Constants fold into `accOff`; the
	// pointer-typed operand is the base and the integer-typed operand the index. Handles
	// `buf + pos`, `buf + pos + k`, `buf + (pos + k)`. Returns ok=false for shapes it can't
	// split (two pointers, a product, a non-linear index) — sound: no sink, stays RED elsewhere.
	u := unwrap(c)
	if clang.Clang_getCursorKind(u) == clang.CkBinaryOperator && slices.Contains([]string{"+", "-"}, ctx.binOperator(u)) {
		op := ctx.binOperator(u)
		kids := collectChildren(u)
		if len(kids) == 2 {
			l := unwrap(kids[0])
			r := unwrap(kids[1])
			lc := constIntValue(l)
			rc := constIntValue(r)
			if rc.known {
				var t1_ int
				if op == "+" {
					t1_ = int(rc.value)
				} else {
					t1_ = -int(rc.value)
				}
				return ctx.splitBufOff(l, accOff+t1_)
			}
			if op == "+" && lc.known {
				return ctx.splitBufOff(r, accOff+int(lc.value))
			}
			if op == "+" {
				if clang.IsIntegerType(r) && !clang.IsIntegerType(l) {
					// pointer-side + integer-index-side
					ri := ctx.parseLinear(r)
					if ri.ok && len(ri.key) > 0 {
						return tOkBaseIdxIdxKey{true, l, r, ri.key, ri.disp, accOff + ri.off}
					}
				} else if clang.IsIntegerType(l) && !clang.IsIntegerType(r) {
					li := ctx.parseLinear(l)
					if li.ok && len(li.key) > 0 {
						return tOkBaseIdxIdxKey{true, r, l, li.key, li.disp, accOff + li.off}
					}
				}
			}
		}
		return tOkBaseIdxIdxKey{false, u, u, "", "", 0}
	}
	return tOkBaseIdxIdxKey{true, u, u, "", "", accOff}
}

// leaf: the buffer itself, only a constant offset
func stdReads(ctor clang.CXCursor, pos int) bool {
	// A constructor of the standard library whose parameter `pos` can only be read through: a
	// pointer to const, or a value / reference of a class (a copy). One that takes a pointer to
	// modifiable memory (`std::unique_ptr<T>(T *)`) adopts it, and is not this.
	if !inStd(ctor) {
		return false
	}
	p := clang.Clang_Cursor_getArgument(ctor, uint32(pos))
	if clang.Clang_Cursor_isNull(p) != 0 {
		return false
	}
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(p))
	if t.Kind == clang.TyPointer {
		return clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(t)) != 0
	}
	return true
}

func ofStdOnly(symbol_ string) bool {
	// Does a function of the standard library work on types of the standard library and builtin
	// ones only? Its symbol spells the type arguments; with a type of the program among them the
	// call can run the program's own code.
	mark := "$@"
	at := strings.Index(symbol_, mark)
	for at >= 0 {
		if !continuesWith(symbol_, "N@std@", at+2) {
			return false
		}
		at = findFrom(symbol_, mark, at+2)
	}
	return true
}

func sameRecord(t clang.CXType, cls clang.CXCursor) bool {
	r := clang.Clang_getCanonicalType(t)
	if slices.Contains([]int{clang.TyLValueReference, clang.TyRValueReference}, int(r.Kind)) {
		r = clang.Clang_getCanonicalType(clang.Clang_getPointeeType(r))
	}
	return r.Kind == clang.TyRecord && clang.Usr(clang.Clang_getTypeDeclaration(r)) == clang.Usr(cls)
}

// The copy and move constructors of a class (its assignments, with `assign`).
func transfersOf(cls clang.CXCursor, assign bool) (result []clang.CXCursor) {
	for _, m := range collectChildren(cls) {
		mk := clang.Clang_getCursorKind(m)
		var t1_ bool
		if assign {
			t1_ = mk == clang.CkCXXMethod && clang.Spelling(m) == "operator="
		} else {
			t1_ = mk == clang.CkConstructor
		}
		if t1_ && clang.Clang_Cursor_getNumArguments(m) >= 1 && sameRecord(clang.Clang_getCursorType(clang.Clang_Cursor_getArgument(m, 0)), cls) {
			result = append(result, m)
		}
	}
	return result
}
