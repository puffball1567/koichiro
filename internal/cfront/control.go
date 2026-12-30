package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

func (ctx *fnCtx) ptrRoot2(e clang.CXCursor) ptrRoot {
	// What the pointer value `e` points into.
	u := unwrap(e)
	k := clang.Clang_getCursorKind(u)
	toks := ctx.cursorTokens(u)
	disp := strings.Join(toks, "")
	kids := collectChildren(u)
	if (int(k) == clang.CkIntegerLiteral || int(k) == clang.CkStringLiteral) || (disp == "NULL" || disp == "nullptr" || disp == "0") {
		return ptrRoot{kind: 'L', disp: disp}
	}
	switch k {
	case clang.CkDeclRefExpr:
		d := clang.Clang_getCursorReferenced(u)
		dk := clang.Clang_getCursorKind(d)
		if dk == clang.CkFunctionDecl {
			return ptrRoot{kind: 'L', disp: disp}
		}
		if int(dk) == clang.CkVarDecl || int(dk) == clang.CkParmDecl {
			if clang.IsArrayType(u) {
				return ptrRoot{kind: 'O', key: clang.ReferencedUsr(u), disp: disp}
			}
			if canonicalPointer(u) {
				return ptrRoot{kind: 'P', key: clang.ReferencedUsr(u), disp: disp}
			}
		}
	case clang.CkMemberRefExpr:
		// an array member used as a pointer
		if clang.IsArrayType(u) {
			return ctx.lvalueRoot(u)
		}
		fp := fieldPath(u)
		if len(fp.key) > 0 && canonicalPointer(u) {
			return ptrRoot{kind: 'P', key: fp.key, disp: disp}
		}
	case clang.CkArraySubscriptExpr:
		if clang.IsArrayType(u) {
			// a row of a 2-d array
			return ctx.lvalueRoot(u)
		}
	case clang.CkUnaryOperator:
		if len(toks) > 0 && toks[0] == "&" && len(kids) == 1 {
			return ctx.lvalueRoot(kids[0])
		}
	case clang.CkBinaryOperator:
		if len(kids) == 2 && slices.Contains([]string{"+", "-"}, ctx.binOperator(u)) {
			// pointer arithmetic stays inside the object the pointer operand points into
			for _, side := range kids {
				if canonicalPointer(side) || clang.IsArrayType(unwrap(side)) {
					r := ctx.ptrRoot2(side)
					r.disp = disp
					if slices.Contains([]byte{'O', 'P'}, r.kind) {
						r.path += "/["
					}
					return r
				}
			}
		}
	case clang.CkCStyleCastExpr:
		if len(kids) > 0 {
			r := ctx.ptrRoot2(kids[len(kids)-1])
			r.disp = disp
			return r
		}
	default:
	}
	return ptrRoot{kind: 'U', disp: disp}
}

// What the exclusivity checks need to know about the function being lowered: which
// variables have their address taken and how often, which are assigned, where its loops are.
func (ctx *fnCtx) collectUniqueFacts(fn clang.CXCursor, body clang.CXCursor) {
	ctx.uqAddrCount = map[string]int{}
	ctx.uqAssigned = set[string]{}
	ctx.uqLocals = set[string]{}
	ctx.uqParams = set[string]{}
	ctx.uqLoops = []tFirstLast{}
	ctx.uqHasGoto = false
	for _, p := range collectChildren(fn) {
		if clang.Clang_getCursorKind(p) == clang.CkParmDecl {
			incl(&ctx.uqParams, clang.Usr(p))
			incl(&ctx.uqLocals, clang.Usr(p))
		}
	}
	var walk func(ctx *fnCtx, n clang.CXCursor, subscripted bool)
	walk = func(ctx *fnCtx, n clang.CXCursor, subscripted bool) {

		k := clang.Clang_getCursorKind(n)
		kids := collectChildren(n)
		switch k {
		case clang.CkVarDecl:
			if clang.HasAutomaticStorage(n) {
				incl(&ctx.uqLocals, clang.Usr(n))
			}
		case clang.CkGotoStmt:
			ctx.uqHasGoto = true
		case ckGCCAsmStmt, ckMSAsmStmt:
			ctx.uqHasGoto = true
			for _, key := range asmVariables(n) {
				incl(&ctx.uqAssigned, key)
			}
		case clang.CkForStmt, clang.CkWhileStmt, clang.CkDoStmt, clang.CkCXXForRangeStmt:
			ctx.uqLoops = append(ctx.uqLoops, tFirstLast{clang.StartOffset(n), clang.EndOffset(n)})
		case clang.CkBinaryOperator, clang.CkCompoundAssign:
			if len(kids) == 2 && (k == clang.CkCompoundAssign || ctx.binOperator(n) == "=") {
				lhs := unwrap(kids[0])
				if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr {
					incl(&ctx.uqAssigned, clang.ReferencedUsr(lhs))
				}
			}
		case clang.CkUnaryOperator:
			toks := ctx.cursorTokens(n)
			if len(toks) > 0 && len(kids) == 1 {
				if slices.Contains([]string{"++", "--"}, toks[0]) || slices.Contains([]string{"++", "--"}, toks[len(toks)-1]) {
					o := unwrap(kids[0])
					if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr {
						incl(&ctx.uqAssigned, clang.ReferencedUsr(o))
					}
				} else if toks[0] == "&" {
					r := ctx.lvalueRoot(kids[0])
					if r.kind == 'O' {
						k1_ := r.key
						v2_, okv2_ := ctx.uqAddrCount[k1_]
						if !okv2_ {
							v2_ = 0
						}
						v2_++
						put(&ctx.uqAddrCount, k1_, v2_)
					}
				}
			}
		case clang.CkDeclRefExpr:
			if clang.IsArrayType(n) && !subscripted {
				// an array named outside a subscript is a pointer to it
				k3_ := clang.ReferencedUsr(n)
				v4_, okv4_ := ctx.uqAddrCount[k3_]
				if !okv4_ {
					v4_ = 0
				}
				v4_++
				put(&ctx.uqAddrCount, k3_, v4_)
			}
		default:
		}
		for i, ch := range kids {
			walk(ctx, ch, k == clang.CkArraySubscriptExpr && i == 0 || (subscripted && (!(int(k) == clang.CkArraySubscriptExpr || int(k) == clang.CkCallExpr || int(k) == clang.CkUnaryOperator || int(k) == clang.CkBinaryOperator || int(k) == clang.CkCompoundAssign || int(k) == clang.CkMemberRefExpr))) && clang.Clang_isExpression(k) != 0)
		}
	}
	walk(ctx, body, false)
}

func (ctx *fnCtx) entryValue(key string) bool {
	// A parameter that still holds the pointer the function was called with: never assigned,
	return has(ctx.uqParams, key) && !has(ctx.uqAssigned, key) && ctx.uqAddrCount[key] == 0
}

// its own address never taken.
func (ctx *fnCtx) soleAddressHere(key string, at int) bool {
	// Is this the only pointer to the automatic local `key` that can exist — its address is
	// taken once in the function, at a place that runs at most once per call? (In C++ a
	// reference can be bound to it without an `&`, so the count is not the whole story there.)
	if ctx.isCpp || !has(ctx.uqLocals, key) || ctx.uqHasGoto {
		return false
	}
	if ctx.uqAddrCount[key] != 1 {
		return false
	}
	for _, l := range ctx.uqLoops {
		if at >= l.first && at < l.last {
			return false
		}
	}
	return true
}

// Does the function being lowered declare `x` and `y` (parameter keys or global names)
// different objects?
func (ctx *fnCtx) declaredDistinct(x string, y string) (result bool) {
	for _, set_ := range ctx.curDistinct {
		if slices.Contains(set_, x) && slices.Contains(set_, y) && x != y {
			return true
		}
	}
	return result
}

func (ctx *fnCtx) uniqueVerdict(u ptrRoot, o ptrRoot, at int) int {
	// Can the exclusive argument `u` and the other argument `o` reach the same object?
	// -1 no; 1 yes, as written; 2 nothing shows they cannot; 0 it depends on what the two
	// pointer variables are bound to on the path; 3 one is a local object and it depends on what
	// the other, a pointer variable, is bound to.
	if u.kind == 'L' || o.kind == 'L' {
		return -1
	}
	if u.kind == 'U' || o.kind == 'U' {
		return 2
	}
	if u.kind == o.kind && u.key == o.key {
		// one object: distinct members are distinct, a part and its container are not, and two
		// elements or two union members cannot be told apart
		a := strings.Split(u.path, "/")
		b := strings.Split(o.path, "/")
		for i, end_ := 1, min(len(a), len(b)); i < end_; i++ {
			if slices.Contains([]string{"[", "*"}, a[i]) || slices.Contains([]string{"[", "*"}, b[i]) {
				return 2
			}
			if a[i] != b[i] {
				return -1
			}
		}
		return 1
	}
	if u.kind == 'O' && o.kind == 'O' {
		return -1
	}
	if u.kind == 'P' && o.kind == 'P' {
		// two parameters as passed in, one of them declared exclusive by this function
		if ctx.entryValue(u.key) && ctx.entryValue(o.key) && (has(ctx.curUnique, u.key) || has(ctx.curUnique, o.key) || ctx.declaredDistinct(u.key, o.key)) {
			return -1
		}
		return 0
	}
	var tmpTuple tF0F14
	if u.kind == 'O' {
		tmpTuple = tF0F14{u, o}
	} else {
		tmpTuple = tF0F14{o, u}
	}
	obj := tmpTuple.f0
	ptrv := tmpTuple.f1
	if has(ctx.uqLocals, obj.key) {
		// a pointer the function was called with cannot point into its own frame; nor can any
		// other pointer when this is the only place the local's address is taken
		if ctx.entryValue(ptrv.key) || ctx.soleAddressHere(obj.key, at) {
			return -1
		}
		// ... nor one bound to a block this function allocated: decided on the path
		return 3
	}
	return 2
}

// EXCLUSIVITY at a call: for each parameter the callee declares `@unique`, the argument
// passed for it against every other pointer argument of the call.
func (ctx *fnCtx) emitUniqueChecks(call clang.CXCursor, callee string, line int, outp *[]*stmt) {
	names := slices.Clone(get(ctx.uniqueParams, callee, []string{}))
	if len(names) == 0 {
		return
	}
	decl := clang.Clang_getCursorReferenced(call)
	np := int(clang.Clang_Cursor_getNumArguments(decl))
	na := int(clang.Clang_Cursor_getNumArguments(call))
	var roots []ptrRoot
	var isPtr []bool
	for ai := range na {
		arg := clang.Clang_Cursor_getArgument(call, uint32(ai))
		isPtr = append(isPtr, canonicalPointer(arg) || clang.IsArrayType(unwrap(arg)))
		var t1_ ptrRoot
		if isPtr[len(isPtr)-1] {
			t1_ = ctx.ptrRoot2(arg)
		} else {
			t1_ = ptrRoot{kind: 'L'}
		}
		roots = append(roots, t1_)
	}
	for pi := range min(np, na) {
		pname := clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(pi)))
		if !slices.Contains(names, pname) || !isPtr[pi] {
			continue
		}
		for oi := range na {
			if oi == pi || !isPtr[oi] {
				continue
			}
			if oi < pi && oi < np && slices.Contains(names, clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(oi)))) {
				// pair seen
				continue
			}
			v := ctx.uniqueVerdict(roots[pi], roots[oi], clang.StartOffset(call))
			if v < 0 {
				continue
			}
			var t2_ int
			if ctx.entryValue(roots[pi].key) {
				t2_ = 1
			} else {
				t2_ = 0
			}
			var t3_ int
			if ctx.entryValue(roots[oi].key) {
				t3_ = 2
			} else {
				t3_ = 0
			}
			var t4_ int
			if roots[pi].kind == 'O' {
				t4_ = 4
			} else {
				t4_ = 0
			}
			*outp = append(*outp, emit(ikUniqueCheck, line, roots[pi].disp, roots[oi].disp, v, roots[pi].key, roots[oi].key, (t2_|t3_)|t4_, callee+"|"+pname, 0))
		}
	}
}

// `@distinct` at a call: for each set the callee declares, the arguments passed for the
// parameters it names are compared pair by pair, and each with every global it names.
// A global stands for the object it is or points to, so an argument is shown different
// from it only when it is a local of the caller that nothing else has the address of, or a
// parameter the caller itself declares distinct from that global.
func (ctx *fnCtx) emitDistinctChecks(call clang.CXCursor, callee string, line int, outp *[]*stmt) {
	sets := cloneSSstring(get(ctx.distinctSets, callee, [][]string{}))
	if len(sets) == 0 {
		return
	}
	decl := clang.Clang_getCursorReferenced(call)
	np := int(clang.Clang_Cursor_getNumArguments(decl))
	na := int(clang.Clang_Cursor_getNumArguments(call))
	var pnames []string
	for i := range np {
		pnames = append(pnames, clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(i))))
	}
	for _, set_ := range sets {
		var args []tNameRoot
		var globals []string
		for _, name := range set_ {
			pi := slices.Index(pnames, name)
			if pi >= 0 {
				if pi < na {
					arg := clang.Clang_Cursor_getArgument(call, uint32(pi))
					if canonicalPointer(arg) || clang.IsArrayType(unwrap(arg)) {
						args = append(args, tNameRoot{name, ctx.ptrRoot2(arg)})
					}
				}
			} else {
				globals = append(globals, name)
			}
		}
		for i := range len(args) {
			for j, end_ := i+1, len(args); j < end_; j++ {
				v := ctx.uniqueVerdict(args[i].root, args[j].root, clang.StartOffset(call))
				if v < 0 {
					continue
				}
				var t1_ int
				if ctx.entryValue(args[i].root.key) {
					t1_ = 1
				} else {
					t1_ = 0
				}
				var t2_ int
				if ctx.entryValue(args[j].root.key) {
					t2_ = 2
				} else {
					t2_ = 0
				}
				var t3_ int
				if args[i].root.kind == 'O' {
					t3_ = 4
				} else {
					t3_ = 0
				}
				*outp = append(*outp, emit(ikUniqueCheck, line, args[i].root.disp, args[j].root.disp, v, args[i].root.key, args[j].root.key, (t1_|t2_)|t3_, callee+"|"+args[i].name+"|"+args[j].name, 0))
			}
			for _, g := range globals {
				r := args[i].root
				gusr := ctx.globalUsrs[g]
				v := 2
				if r.kind == 'L' {
					v = -1
				} else if slices.Contains([]byte{'O', 'P'}, r.kind) && len(gusr) > 0 && r.key == gusr {
					v = 1
				} else if r.kind == 'O' && ctx.soleAddressHere(r.key, clang.StartOffset(call)) {
					v = -1
				} else if r.kind == 'P' && ctx.entryValue(r.key) && ctx.declaredDistinct(r.key, g) {
					v = -1
				}
				if v < 0 {
					continue
				}
				*outp = append(*outp, emit(ikUniqueCheck, line, r.disp, g, v, r.key, gusr, 0, callee+"|"+args[i].name+"|"+g, 0))
			}
		}
	}
}

// The body side of `@unique` and `@borrows`: the pointer, or anything derived from it, must
// not be stored where it outlives the call — a global, a field, or through another pointer.
// Leaves in `ctx.curKept` the variables that hold such a pointer, for the check of what the
// body passes on to other functions.
func (ctx *fnCtx) keptEscapes(fn clang.CXCursor, body clang.CXCursor, unique []string, borrowed []string, parts []tKeyDisp, outp *[]*stmt) {
	ctx.curKept = map[string]tParamBorrow{}
	for _, part := range parts {
		put(&ctx.curKept, part.key, tParamBorrow{part.disp, true})
	}
	for _, p := range collectChildren(fn) {
		if clang.Clang_getCursorKind(p) != clang.CkParmDecl {
			continue
		}
		if slices.Contains(unique, clang.Spelling(p)) {
			put(&ctx.curKept, clang.Usr(p), tParamBorrow{clang.Spelling(p), false})
			incl(&ctx.curUnique, clang.Usr(p))
		} else if slices.Contains(borrowed, clang.Spelling(p)) && canonicalPointer(p) {
			put(&ctx.curKept, clang.Usr(p), tParamBorrow{clang.Spelling(p), true})
		}
	}
	for key, kept := range ctx.asmKept {
		put(&ctx.curKept, key, kept)
	}
	if len(ctx.curKept) == 0 {
		return
	}
	var stores []tTargetHasTargetTargetKeyValue
	var collect func(ctx *fnCtx, n clang.CXCursor, stores *[]tTargetHasTargetTargetKeyValue)
	collect = func(ctx *fnCtx, n clang.CXCursor, stores *[]tTargetHasTargetTargetKeyValue) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkLambdaExpr {
			return
		}
		kids := collectChildren(n)
		if k == clang.CkBinaryOperator && len(kids) == 2 && ctx.binOperator(n) == "=" {
			*stores = append(*stores, tTargetHasTargetTargetKeyValue{kids[0], true, "", kids[1]})
		} else if k == clang.CkVarDecl && len(kids) > 0 && clang.Clang_isExpression(clang.Clang_getCursorKind(kids[len(kids)-1])) != 0 {
			var t1_ string
			if clang.HasAutomaticStorage(n) {
				t1_ = clang.Usr(n)
			} else {
				t1_ = ""
			}
			*stores = append(*stores, tTargetHasTargetTargetKeyValue{n, false, t1_, kids[len(kids)-1]})
		}
		for _, ch := range kids {
			collect(ctx, ch, stores)
		}
	}
	collect(ctx, body, &stores)
	localTarget := func(ctx *fnCtx, st tTargetHasTargetTargetKeyValue) string {

		// the automatic local a store writes, or "" when it writes anything else
		if !st.hasTarget {
			return st.targetKey
		}
		t := unwrap(st.target)
		if clang.Clang_getCursorKind(t) != clang.CkDeclRefExpr {
			return ""
		}
		key := clang.ReferencedUsr(t)
		if has(ctx.uqLocals, key) {
			return key
		} else {
			return ""
		}
	}
	grown := true
	// copies of copies
	for grown {
		grown = false
		for _, st := range stores {
			r, ok := ctx.keptIn(st.value)
			if !ok {
				continue
			}
			lt := localTarget(ctx, st)
			if len(lt) > 0 && !has(ctx.curKept, lt) {
				put(&ctx.curKept, lt, ctx.curKept[r.key])
				grown = true
			}
		}
	}
	for _, st := range stores {
		r, ok := ctx.keptIn(st.value)
		if !ok {
			continue
		}
		if len(localTarget(ctx, st)) == 0 {
			kept := ctx.curKept[r.key]
			var t2_ int
			if kept.borrow {
				t2_ = 1
			} else {
				t2_ = 0
			}
			*outp = append(*outp, emit(ikUniqueEscape, clang.StartLine(st.value), r.disp, kept.param, 0, "", "", t2_, "", 0))
		}
	}
}

func (ctx *fnCtx) landingSiteAt(stmtOff int) int {
	// The landing site whose `if` / `switch` starts at `stmtOff`, or -1.
	for i, site := range ctx.landingSites {
		if site.stmtOff == stmtOff {
			return i
		}
	}
	return -1
}

func (ctx *fnCtx) declaredNoreturn(call clang.CXCursor) bool {
	// Does the language or the C library say this call never comes back? Read from the callee's
	// declarations (`noreturn`, `_Noreturn`, `[[noreturn]]`, a macro named after them), not
	// inferred from its body.
	enders := []string{"abort", "exit", "_exit", "_Exit", "quick_exit", "__assert_fail", "__builtin_trap", "__builtin_abort", "__builtin_exit"}
	r := clang.Clang_getCursorReferenced(call)
	if clang.Clang_Cursor_isNull(r) != 0 || !slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod}, int(clang.Clang_getCursorKind(r))) {
		return false
	}
	if slices.Contains(enders, clang.Spelling(r)) && !slices.Contains([]int{clang.CkNamespace, clang.CkClassDecl, clang.CkStructDecl}, int(clang.Clang_getCursorKind(clang.Clang_getCursorSemanticParent(r)))) {
		return true
	}
	for _, d := range []clang.CXCursor{r, clang.Clang_getCanonicalCursor(r), clang.Clang_getCursorDefinition(r)} {
		if clang.Clang_Cursor_isNull(d) != 0 {
			continue
		}
		if strings.Contains(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(d)), "noreturn") {
			return true
		}
		for _, w := range ctx.cursorTokens(d) {
			if w == "{" {
				break
			}
			if strings.ToLower(strings.Trim(w, "_")) == "noreturn" || strings.Contains(w, "NORETURN") && w == strings.ToUpper(w) {
				return true
			}
		}
		// `[[noreturn]]` in front is not in its extent
		for _, ch := range collectChildren(d) {
			if int(clang.Clang_getCursorKind(ch)) == 400 {
				for _, w := range ctx.cursorTokens(ch) {
					if strings.Trim(w, "_") == "noreturn" {
						return true
					}
				}
			}
		}
	}
	return false
}

type fate struct {
	// Where control can go from a run of statements, other than ending the program.
	falls     bool
	breaks    bool
	continues bool
	leaves    bool
	line      int
	// of the first statement that lets it out
	how string
}

// Follow `run` in order. `ends` collects the calls and loops at which the program ends.
func (ctx *fnCtx) fateOf(run []clang.CXCursor, labels map[string][]clang.CXCursor, seen *set[string], ends *set[int]) (result fate) {
	result.falls = true
	for _, c := range run {
		if !result.falls {
			break
		}
		f := fate{falls: true}
		kids := collectChildren(c)
		k := clang.Clang_getCursorKind(c)
		switch k {
		case clang.CkReturnStmt:
			f = fate{line: clang.StartLine(c), how: "`return`"}
			f.leaves = true
		case clang.CkIndirectGotoStmt:
			f = fate{line: clang.StartLine(c), how: "a computed `goto`"}
			f.leaves = true
		case clang.CkBreakStmt:
			f = fate{line: clang.StartLine(c), how: "`break`"}
			f.breaks = true
		case clang.CkContinueStmt:
			f = fate{line: clang.StartLine(c), how: "`continue`"}
			f.continues = true
		case clang.CkCXXThrowExpr:
			// checked as the exit it is
			f = fate{}
		case clang.CkGotoStmt:
			f = fate{}
			target := clang.Usr(clang.Clang_getCursorReferenced(c))
			if !has(labels, target) {
				f = fate{line: clang.StartLine(c), how: "`goto`"}
				f.leaves = true
			} else if !containsOrIncl(seen, target) {
				g := ctx.fateOf(labels[target], labels, seen, ends)
				f.breaks = f.breaks || g.breaks
				f.continues = f.continues || g.continues
				f.leaves = f.leaves || g.leaves
				f.falls = f.falls || g.falls
				if f.line == 0 {
					f.line = g.line
					f.how = g.how
				}
			}
		case clang.CkCompoundStmt, clang.CkLabelStmt:
			f.falls = false
			g := ctx.fateOf(kids, labels, seen, ends)
			f.breaks = f.breaks || g.breaks
			f.continues = f.continues || g.continues
			f.leaves = f.leaves || g.leaves
			f.falls = f.falls || g.falls
			if f.line == 0 {
				f.line = g.line
				f.how = g.how
			}
		case clang.CkCaseStmt, clang.CkDefaultStmt:
			f.falls = false
			if len(kids) > 0 {
				g := ctx.fateOf([]clang.CXCursor{kids[len(kids)-1]}, labels, seen, ends)
				f.breaks = f.breaks || g.breaks
				f.continues = f.continues || g.continues
				f.leaves = f.leaves || g.leaves
				f.falls = f.falls || g.falls
				if f.line == 0 {
					f.line = g.line
					f.how = g.how
				}
			}
		case clang.CkIfStmt:
			f.falls = len(kids) < 3
			for i, end_ := 1, len(kids); i < end_; i++ {
				g := ctx.fateOf([]clang.CXCursor{kids[i]}, labels, seen, ends)
				f.breaks = f.breaks || g.breaks
				f.continues = f.continues || g.continues
				f.leaves = f.leaves || g.leaves
				f.falls = f.falls || g.falls
				if f.line == 0 {
					f.line = g.line
					f.how = g.how
				}
			}
		case clang.CkCXXTryStmt:
			f.falls = false
			for _, kid := range kids {
				if clang.Clang_getCursorKind(kid) == clang.CkCXXCatchStmt {
					g := ctx.fateOf(collectChildren(kid)[len(collectChildren(kid))-1:], labels, seen, ends)
					f.breaks = f.breaks || g.breaks
					f.continues = f.continues || g.continues
					f.leaves = f.leaves || g.leaves
					f.falls = f.falls || g.falls
					if f.line == 0 {
						f.line = g.line
						f.how = g.how
					}
				} else {
					g := ctx.fateOf([]clang.CXCursor{kid}, labels, seen, ends)
					f.breaks = f.breaks || g.breaks
					f.continues = f.continues || g.continues
					f.leaves = f.leaves || g.leaves
					f.falls = f.falls || g.falls
					if f.line == 0 {
						f.line = g.line
						f.how = g.how
					}
				}
			}
		case clang.CkSwitchStmt:
			if len(kids) > 0 {
				g := ctx.fateOf([]clang.CXCursor{kids[len(kids)-1]}, labels, seen, ends)
				f.breaks = f.breaks || g.breaks
				f.continues = f.continues || g.continues
				f.leaves = f.leaves || g.leaves
				f.falls = f.falls || g.falls
				if f.line == 0 {
					f.line = g.line
					f.how = g.how
				}
			}
			f.breaks = false
		case clang.CkForStmt, clang.CkWhileStmt, clang.CkDoStmt, clang.CkCXXForRangeStmt:
			var body clang.CXCursor
			hasBody := false
			if len(kids) > 0 {
				if k == clang.CkDoStmt {
					body = kids[0]
				} else {
					body = kids[len(kids)-1]
				}
				hasBody = true
			}
			f.falls = false
			if hasBody {
				g := ctx.fateOf([]clang.CXCursor{body}, labels, seen, ends)
				f.breaks = f.breaks || g.breaks
				f.continues = f.continues || g.continues
				f.leaves = f.leaves || g.leaves
				f.falls = f.falls || g.falls
				if f.line == 0 {
					f.line = g.line
					f.how = g.how
				}
			}
			var trips tAtLeastOnceContExitsAtMostOnce
			if k == clang.CkCXXForRangeStmt {
				trips = tAtLeastOnceContExitsAtMostOnce{false, true, false}
			} else {
				trips = ctx.loopTripFacts(c, k, kids, body, hasBody)
			}
			comesRound := f.falls || f.continues
			if k == clang.CkDoStmt {
				f.falls = f.breaks || comesRound && trips.contExits
			} else {
				f.falls = f.breaks || !trips.atLeastOnce
			}
			if !f.falls && !f.leaves {
				incl(ends, clang.StartOffset(c))
			}
			f.breaks = false
			f.continues = false
		default:
			u := unwrap(c)
			if clang.Clang_getCursorKind(u) == clang.CkCallExpr {
				if ctx.longjmpKind(u) == 2 {
					// checked as the exit it is
					f = fate{}
				} else if ctx.declaredNoreturn(u) {
					incl(ends, clang.StartOffset(u))
					f = fate{}
				} else if clang.Spelling(u) == "operator()" && len(collectChildren(u)) > 0 {
					// `[&] { abort(); }()` runs here; a `return` in it only leaves the lambda
					called := unwrap(collectChildren(u)[0])
					inner := collectChildren(called)
					if clang.Clang_getCursorKind(called) == clang.CkLambdaExpr && len(inner) > 0 {
						g := ctx.fateOf([]clang.CXCursor{inner[len(inner)-1]}, labels, seen, ends)
						f.falls = g.falls || g.leaves
					}
				}
			}
		}
		result.breaks = result.breaks || f.breaks
		result.continues = result.continues || f.continues
		result.leaves = result.leaves || f.leaves
		result.falls = f.falls
		if result.line == 0 && (f.breaks || f.continues || f.leaves) {
			result.line = f.line
			result.how = f.how
		}
	}
	return result
}

// `@goto_noreturn` says that the code behind a label ends the program, so that what is still
// owned there is no leak. Follow that code: where it does end the program, the paths through
// it stop; where control gets away, the declaration is not kept and the label is an
// ordinary one.
func (ctx *fnCtx) checkNoreturnLabels(body clang.CXCursor) {
	ctx.programEnds = set[int]{}
	ctx.noreturnBroken = map[int]tLineWhy{}
	if len(ctx.gotoNoreturnLines) == 0 {
		return
	}
	var labels map[string][]clang.CXCursor
	var marked []clang.CXCursor
	var collect func(ctx *fnCtx, c clang.CXCursor, labels *map[string][]clang.CXCursor, marked *[]clang.CXCursor)
	collect = func(ctx *fnCtx, c clang.CXCursor, labels *map[string][]clang.CXCursor, marked *[]clang.CXCursor) {

		kids := collectChildren(c)
		for i, kid := range kids {
			if clang.Clang_getCursorKind(kid) == clang.CkLabelStmt {
				var after []clang.CXCursor
				if clang.Clang_getCursorKind(c) == clang.CkCompoundStmt {
					after = slices.Clone(kids[i:])
				} else {
					after = []clang.CXCursor{kid}
				}
				put(labels, clang.Usr(kid), slices.Clone(after))
				line := clang.StartLine(kid)
				if has(ctx.gotoNoreturnLines, line) || has(ctx.gotoNoreturnLines, line-1) {
					*marked = append(*marked, kid)
				}
			}
			collect(ctx, kid, labels, marked)
		}
	}
	collect(ctx, body, &labels, &marked)
	for _, label := range marked {
		ends := set[int]{}
		seen := setOf[string](clang.Usr(label))
		f := ctx.fateOf(labels[clang.Usr(label)], labels, &seen, &ends)
		if f.leaves || f.breaks || f.continues {
			put(&ctx.noreturnBroken, clang.StartOffset(label), tLineWhy{f.line, "the " + f.how + " at line " + strconv.Itoa(f.line) + " leaves the code behind it"})
		} else if f.falls {
			put(&ctx.noreturnBroken, clang.StartOffset(label), tLineWhy{clang.StartLine(label), "the code behind it can run on past its end: no call there is declared never to return (`abort`, `exit`, a function declared `noreturn`)"})
		} else {
			ctx.programEnds = unionOf(ctx.programEnds, ends)
		}
	}
}

// The possible non-local jump of one call, emitted once (several lowering paths reach the
// same call). It carries the C++ objects in scope here: the jump skips their destructors.
// A `setjmp` call marks the function as a landing site instead.
func (ctx *fnCtx) emitLongjmp(call clang.CXCursor, line int, outp *[]*stmt) {
	u := unwrap(call)
	if clang.Clang_getCursorKind(u) != clang.CkCallExpr {
		return
	}
	at := clang.StartOffset(u)
	if has(ctx.programEnds, at) && !has(ctx.longjmpEmitted, at) && ctx.longjmpKind(u) == 0 {
		incl(&ctx.longjmpEmitted, at)
		*outp = append(*outp, emit(ikNoReturn, line, "", "", 0, "", "", 0, "", 0))
		return
	}
	if has(ctx.longjmpEmitted, at) {
		return
	}
	if slices.Contains(setjmpCallees, clang.Spelling(u)) || slices.Contains(setjmpCallees, clang.Spelling(clang.Clang_getCursorReferenced(u))) {
		incl(&ctx.longjmpEmitted, at)
		*outp = append(*outp, emit(ikSetjmp, line, clang.Spelling(u), "", 0, "", "", 0, "", 0))
		return
	}
	kind := ctx.longjmpKind(u)
	if kind == 0 {
		return
	}
	incl(&ctx.longjmpEmitted, at)
	locals := ""
	for _, l := range ctx.liveLocals {
		locals += l.name + "\t" + l.typ + "\t" + strconv.Itoa(l.line) + "\t" + l.disp + "\n"
	}
	var t1_ int
	if kind == 2 {
		t1_ = 1
	} else {
		t1_ = 0
	}
	var t2_ int
	if ctx.curFnLongjmps {
		t2_ = 2
	} else {
		t2_ = 0
	}
	flags := t1_ | t2_
	targets := ""
	// WHERE THE JUMP GOES. A landing site of this function on the jump's jmp_buf may have run
	// before this call if it comes earlier in the source or shares a loop with it; it certainly
	// has if this call is in the region it dominates. The jump returns to the latest of those
	// that ran — a site before a dominating one is not it — and if none certainly ran, the
	// jmp_buf may still hold a caller's setjmp, so the jump may also leave the function.
	cands := ""
	if len(ctx.landingSites) > 0 {
		target := ctx.longjmpTarget(u, kind)
		var possible []tIdxKeepLine
		lastDom := -1
		for i, site := range ctx.landingSites {
			if len(target) > 0 && site.buf != target {
				continue
			}
			keepLine := -1
			if site.callOff < at {
				keepLine = site.line
			} else {
				// later in the source, but in a loop around both: reached on an earlier iteration, and
				// the jump back leaves what this iteration declared since the loop began
				inner := -1
				for _, l := range site.loops {
					if at >= l.first && at < l.last && l.first > inner {
						inner = l.first
						keepLine = l.line - 1
					}
				}
			}
			if keepLine < 0 {
				continue
			}
			possible = append(possible, tIdxKeepLine{i, keepLine})
			if len(target) > 0 && at >= site.callOff && at < site.regionEnd {
				lastDom = max(lastDom, site.callOff)
			}
		}
		for _, p := range possible {
			// a later setjmp replaced it
			if ctx.landingSites[p.idx].callOff < lastDom {
				continue
			}
			if len(cands) > 0 {
				cands += ","
			}
			cands += strconv.Itoa(ctx.landingSites[p.idx].id) + ":" + strconv.Itoa(p.keepLine)
		}
		if len(possible) > 0 {
			flags = flags | 4
			if len(target) == 0 {
				// undeclared: cannot tell — RED
				flags = flags | 8
			} else if lastDom < 0 {
				// no matching setjmp certainly ran
				flags = flags | 32
			}
		}
	}
	if (flags&4 == 0 || flags&32 != 0) && len(ctx.curFnTarget) > 0 {
		// this jump may leave the function: it must go where the function declares it jumps
		target := ctx.longjmpTarget(u, kind)
		if target != ctx.curFnTarget {
			flags = flags | 16
			targets = ctx.curFnTarget + "\t" + target
		}
	}
	*outp = append(*outp, emit(ikMayLongjmp, line, clang.Spelling(u), locals, flags, "", cands, 0, targets, 0))
	if has(ctx.programEnds, at) {
		*outp = append(*outp, emit(ikNoReturn, line, "", "", 0, "", "", 0, "", 0))
	}
}

// C++: the canonical spelling of the type of local or parameter `d` when it is a class type
// or an array of one — the types that can have a destructor a longjmp would skip. "" for
// anything else (a scalar, a pointer, a reference). A type that cannot be named at file
// scope (a function-local or unnamed class) is prefixed `!`: whether its destructor is
// trivial is not asked, so it counts as non-trivial.
func (ctx *fnCtx) destructibleType(d clang.CXCursor) (result string) {
	if !ctx.isCpp {
		return ""
	}
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(d))
	e := t
	for e.Kind == clang.TyConstantArray {
		e = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(e))
	}
	if e.Kind != clang.TyRecord {
		return ""
	}
	result = clang.Clang_getTypeSpelling(t)
	decl := clang.Clang_getTypeDeclaration(e)
	parentKind := clang.Clang_getCursorKind(clang.Clang_getCursorSemanticParent(decl))
	if isFuncLikeKind(parentKind) || strings.Contains(result, "(anonymous") || strings.Contains(result, "(unnamed") || strings.Contains(result, "(lambda") {
		result = "!" + result
	}
	return result
}
