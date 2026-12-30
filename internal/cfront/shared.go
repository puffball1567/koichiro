package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

func (ctx *fnCtx) isConfined(rec clang.CXCursor) bool {
	// Is this struct or class declared `@confined`, itself or as the template it is an instance of?
	if has(ctx.confined, clang.Usr(rec)) || has(ctx.confinedNames, clang.Spelling(rec)) {
		return true
	}
	if len(ctx.confined) == 0 {
		return false
	}
	tmpl := clang.Clang_getSpecializedCursorTemplate(rec)
	return clang.Clang_Cursor_isNull(tmpl) == 0 && has(ctx.confined, clang.Usr(tmpl))
}

func isTemporary(e clang.CXCursor) bool {
	// Does `e` name an object that only this expression has: the result a function returns by value,
	// an object built in place, or a member of one (not what a pointer in it leads to)?
	u := unwrap(e)
	for range 16 {
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(u)).Kind != clang.TyRecord {
			return false
		}
		switch int(clang.Clang_getCursorKind(u)) {
		case clang.CkMemberRefExpr:
			kids := collectChildren(u)
			if len(kids) == 0 || slices.Contains([]int{clang.TyLValueReference, clang.TyRValueReference}, int(clang.Clang_getCanonicalType(clang.Clang_getCursorType(clang.Clang_getCursorReferenced(u))).Kind)) {
				return false
			}
			u = unwrap(kids[0])
		case clang.CkCallExpr:
			f := clang.Clang_getCursorReferenced(u)
			if clang.Clang_Cursor_isNull(f) != 0 {
				return false
			}
			return !slices.Contains([]int{clang.TyPointer, clang.TyLValueReference, clang.TyRValueReference}, int(clang.Clang_getCanonicalType(clang.Clang_getCursorResultType(f)).Kind))
		case 118, clang.CkInitListExpr:
			// 118: a compound literal
			return true
		case 128:
			// `T{…}`, `T(…)`
			return clang.Clang_getCanonicalType(clang.Clang_getCursorType(u)).Kind == clang.TyRecord
		default:
			return false
		}
	}
	return false
}

// A field whose TYPE says it may be used without one: a lock or another synchronisation
// object, an atomic, or a const.
func needsNoLock(field clang.CXCursor) (result bool) {
	t := clang.Clang_getCursorType(field)
	if namesType(t, lockTypes) || namesType(t, syncTypes) {
		return true
	}
	if clang.Clang_isConstQualifiedType(t) != 0 {
		return true
	}
	for _, n := range []string{clang.Clang_getTypeSpelling(t), clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(t))} {
		if strings.HasPrefix(n, "_Atomic") || strings.HasPrefix(n, "std::atomic") || strings.HasPrefix(n, "atomic_") || strings.Contains(n, " _Atomic") {
			return true
		}
	}
	return result
}

func (ctx *fnCtx) isSharedStorage(v clang.CXCursor) bool {
	// Is `v` a variable every thread sees: file-scope or `static`, and not thread-local?
	if clang.Clang_getCursorKind(v) != clang.CkVarDecl {
		return false
	}
	parent := clang.Clang_getCursorKind(clang.Clang_getCursorSemanticParent(v))
	fileScope := ctx.globalVars[clang.Spelling(v)] == clang.Usr(v) || (int(parent) == clang.CkStructDecl || int(parent) == clang.CkClassDecl || int(parent) == clang.CkNamespace)
	if !fileScope && clang.HasAutomaticStorage(v) {
		return false
	}
	for _, t := range ctx.cursorTokens(v) {
		if t == "thread_local" || t == "_Thread_local" || t == "__thread" {
			return false
		}
		if t == "=" {
			break
		}
	}
	return true
}

// The `@lock_start` section the expression is in. Where several overlap, which of their locks
// protects the data is not said: `found` counts them.
func (ctx *fnCtx) sectionAt(c clang.CXCursor) (result tFoundNameLock) {
	if len(ctx.sections) == 0 {
		return result
	}
	line := clang.StartLine(c)
	file := clang.FileOf(clang.Clang_getCursorLocation(c))
	for _, s := range ctx.sections {
		if s.file == file && line > s.first && line <= s.last {
			result.found++
			if result.found == 1 {
				tmpTupleAsgn := tF0F16{s.name, s.lock}
				result.name = tmpTupleAsgn.f0
				result.lock = tmpTupleAsgn.f1
			} else {
				result.lock += "' or '" + s.lock
			}
		}
	}
	return result
}

func (ctx *fnCtx) lockOperand(lock string) string {
	// The key of a lock named in an annotation, as far as the names in scope give one.
	if has(ctx.lockClasses, lock) {
		return lock
	}
	l := resolveInvLValue(ctx.curLockNames, lock)
	if l.ok {
		return get(ctx.varClass, l.key, l.key)
	} else {
		return ""
	}
}

func (ctx *fnCtx) declaredUse(decl clang.CXCursor, at clang.CXCursor) tUseLockDispLockKey {
	// What the sections say about a field or variable that has no declaration of its own.
	data := clang.Usr(decl)
	here := ctx.sectionAt(at)
	if here.found > 1 {
		return tUseLockDispLockKey{fuGuarded, here.lock, ""}
	}
	if here.found == 1 {
		// two locks for one field protect nothing
		for _, o := range get(ctx.sectionData, data, []tLockKey{}) {
			if o.lock != here.name {
				return tUseLockDispLockKey{fuGuarded, o.lock, o.key}
			}
		}
		k := ctx.lockOperand(here.lock)
		var t1_ string
		if len(k) > 0 {
			t1_ = k
		} else {
			t1_ = "=" + here.lock
		}
		return tUseLockDispLockKey{fuGuarded, here.lock, t1_}
	}
	if has(ctx.sectionData, data) {
		o := ctx.sectionData[data][0]
		return tUseLockDispLockKey{fuGuarded, o.lock, o.key}
	}
	return tUseLockDispLockKey{fuNone, "", ""}
}

// What the lock check has to know about the access `c` to a field or to a shared variable.
func (ctx *fnCtx) fieldUse2(c clang.CXCursor) (result tUseKeyDispLockDisp) {
	decl := clang.Clang_getCursorReferenced(c)
	if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr {
		if !ctx.threadScope && len(ctx.sections) == 0 && !has(ctx.guardedMember, clang.Usr(decl)) {
			return result
		}
		if !ctx.isSharedStorage(decl) || needsNoLock(decl) {
			return result
		}
		result.key = clang.Usr(decl)
		result.disp = clang.Spelling(c)
		result.base = result.key
		if has(ctx.guardedMember, result.key) {
			result.use = fuGuarded
			result.lockDisp = ctx.guardedMember[result.key]
			result.lockKey = ctx.lockOperand(result.lockDisp)
			return result
		}
		if has(ctx.setOnceMember, result.key) {
			result.use = fuSetOnce
			return result
		}
		if has(ctx.confined, result.key) {
			if has(ctx.confinedBad, result.key) {
				result.use = fuConfinedVar
				result.typeKey = ctx.confinedBad[result.key]
			}
			return result
		}
		if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(decl)) != 0 {
			return result
		}
		d := ctx.declaredUse(decl, c)
		if d.use != fuNone {
			tmpTupleAsgn := d
			result.use = tmpTupleAsgn.use
			result.lockDisp = tmpTupleAsgn.lockDisp
			result.lockKey = tmpTupleAsgn.lockKey
		} else if ctx.threadScope {
			result.use = fuVariable
			result.typeKey = result.key
		}
		return result
	}
	if clang.Clang_getCursorKind(c) != clang.CkMemberRefExpr {
		return result
	}
	field := decl
	if clang.Clang_getCursorKind(field) != clang.CkFieldDecl || len(clang.Spelling(field)) == 0 {
		return result
	}
	kids := collectChildren(c)
	var path tKeyDispOwner
	if len(kids) == 0 {
		path = tKeyDispOwner{"this", "this", "this"}
	} else {
		path = ctx.lockPath(kids[0])
	}
	tmpTuple := path
	base := tmpTuple.key
	baseDisp := tmpTuple.disp
	owner := tmpTuple.owner
	name := clang.Spelling(c)
	result.base = owner
	if len(base) > 0 {
		result.key = base + "::" + name
	} else {
		result.key = "?::" + name
	}
	if len(baseDisp) > 0 {
		result.disp = baseDisp + "->" + name
	} else {
		result.disp = name
	}
	// `@guarded_by(field: lock)`
	if len(base) > 0 && has(ctx.curGuarded, result.key) {
		g := ctx.curGuarded[result.key]
		result.use = fuGuarded
		result.lockDisp = g.lockDisp
		result.lockKey = g.lockKey
		return result
	}
	declUsr := clang.Usr(field)
	rec := ownerRecord(field)
	// `@guarded_by(lock)` on the member
	if has(ctx.guardedMember, declUsr) {
		result.use = fuGuarded
		lock := ctx.guardedMember[declUsr]
		sibling := false
		var look func(r clang.CXCursor)
		look = func(r clang.CXCursor) {

			for _, f := range collectChildren(r) {
				if clang.Clang_getCursorKind(f) == clang.CkFieldDecl && clang.Spelling(f) == lock {
					sibling = true
				} else if slices.Contains([]int{clang.CkStructDecl, clang.CkUnionDecl}, int(clang.Clang_getCursorKind(f))) && isAnonymousRecord(f) {
					look(f)
				}
			}
		}
		look(rec)
		if sibling {
			if len(baseDisp) > 0 {
				result.lockDisp = baseDisp + "->" + lock
			} else {
				result.lockDisp = lock
			}
			if len(base) > 0 {
				result.lockKey = base + "::" + lock
			}
		} else {
			// a global lock, or a lock class
			result.lockDisp = lock
			if has(ctx.lockClasses, lock) {
				result.lockKey = lock
			} else if has(ctx.globalVars, lock) {
				g := ctx.globalVars[lock]
				result.lockKey = get(ctx.varClass, g, g)
			}
		}
		return result
	}
	if has(ctx.setOnceMember, declUsr) {
		result.use = fuSetOnce
		return result
	}
	if needsNoLock(field) {
		return result
	}
	if len(kids) > 0 && (isTemporary(kids[0]) || has(ctx.lambdaOwn, owner)) {
		return result
	}
	recName := clang.Spelling(rec)
	if ctx.isConfined(rec) {
		result.use = fuConfined
		result.typeKey = recName
		return result
	}
	// a member of a struct that is itself a member (`o->in.n`) is part of `in`, which is asked
	// about instead — unless the inner struct brings its own lock
	result.lockDisp = ctx.heldLockName(rec)
	if len(result.lockDisp) == 0 && len(kids) > 0 {
		b := unwrap(kids[0])
		for clang.Clang_getCursorKind(b) == clang.CkArraySubscriptExpr && clang.IsArrayType(unwrap(collectChildren(b)[0])) {
			b = unwrap(collectChildren(b)[0])
		}
		if clang.Clang_getCursorKind(b) == clang.CkMemberRefExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(b)).Kind != clang.TyPointer {
			return result
		}
	}
	if len(result.lockDisp) > 0 {
		result.use = fuUndeclared
		return result
	}
	d := ctx.declaredUse(field, c)
	if d.use != fuNone {
		tmpTupleAsgn := d
		result.use = tmpTupleAsgn.use
		result.lockDisp = tmpTupleAsgn.lockDisp
		result.lockKey = tmpTupleAsgn.lockKey
	} else if ctx.threadScope {
		result.use = fuUndeclared
		if len(recName) > 0 {
			result.typeKey = recName
		} else {
			result.typeKey = "<unnamed>"
		}
	}
	return result
}

func seenKey(c clang.CXCursor) string {
	return strconv.Itoa(clang.StartOffset(c)) + ":" + strconv.Itoa(clang.EndOffset(c)) + ":" + clang.Spelling(c)
}

// The struct a variable or expression is, or points to.
func recordOf(v clang.CXCursor) (result tRecPointerFound) {
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(v))
	if clang.IsArrayType(v) {
		t = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(t))
	} else if t.Kind == clang.TyPointer {
		result.pointer = true
		t = clang.Clang_getCanonicalType(clang.Clang_getPointeeType(t))
	}
	result.rec = clang.Clang_getTypeDeclaration(t)
	result.found = slices.Contains([]int{clang.CkStructDecl, clang.CkUnionDecl, clang.CkClassDecl, clang.CkClassTemplate}, int(clang.Clang_getCursorKind(result.rec)))
	return result
}

func (ctx *fnCtx) isLocalVar(d clang.CXCursor) bool {
	return clang.Clang_getCursorKind(d) == clang.CkVarDecl && clang.HasAutomaticStorage(d) && ctx.globalVars[clang.Spelling(d)] != clang.Usr(d)
}

func (ctx *fnCtx) followed(e clang.CXCursor) string {
	// The variable `e` names, or whose address it takes, when the lock check follows whether its
	// object is shared: one declared `@unshared`, or a local that holds or points to a struct.
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) == clang.CkUnaryOperator && ctx.firstTokenSpelling(u) == "&" {
		kids := collectChildren(u)
		if len(kids) == 1 {
			u = unwrap(kids[0])
		}
		if clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && recordOf(u).pointer {
			return ""
		}
	}
	if clang.Clang_getCursorKind(u) != clang.CkDeclRefExpr {
		return ""
	}
	key := clang.ReferencedUsr(u)
	if has(ctx.curUnshared, key) {
		return key
	}
	d := clang.Clang_getCursorReferenced(u)
	if (ctx.threadScope && slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(d))) && (clang.Clang_getCursorKind(d) == clang.CkParmDecl || ctx.isLocalVar(d))) && recordOf(d).found {
		return key
	} else {
		return ""
	}
}

// `v = value`: the lock check follows what the pointer `v` designates.
func (ctx *fnCtx) rebindOf(v clang.CXCursor, value clang.CXCursor, hasValue bool, certain bool, line int, outp *[]*stmt) {
	declares := clang.Clang_getCursorKind(v) == clang.CkVarDecl
	var key string
	if declares {
		key = clang.Usr(v)
	} else {
		key = clang.ReferencedUsr(v)
	}
	if len(key) == 0 {
		return
	}
	mine := has(ctx.curUnshared, key)
	if !mine && !ctx.threadScope {
		return
	}
	// only a pointer or an index can come to designate something else: `&s` of a struct or a lock
	// leaves it the object it is
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(v))
	if t.Kind != clang.TyPointer && (!clang.IsIntegerType(v) || namesType(clang.Clang_getCursorType(v), lockTypes)) {
		return
	}
	source := ""
	if hasValue && certain {
		u := unwrap(value)
		if clang.Clang_getCursorKind(u) == clang.CkCXXNewExpr || clang.Clang_getCursorKind(u) == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(u)) || has(ctx.customAllocRes, clang.Spelling(u))) {
			var d clang.CXCursor
			if declares {
				d = v
			} else {
				d = clang.Clang_getCursorReferenced(v)
			}
			if clang.Spelling(u) != "realloc" && (mine || ctx.threadScope && ctx.isLocalVar(d)) {
				*outp = append(*outp, emit(ikLockRebind, line, "", "", 0, key, "", 0, "", 0))
				// a new object, which nobody else has
				*outp = append(*outp, emit(ikUnsharedStart, line, "", "", 0, key, "", 0, "", 0))
				return
			}
		} else {
			source = ctx.lockPath(u).key
		}
	}
	*outp = append(*outp, emit(ikLockRebind, line, clang.Spelling(v), "", 0, key, source, 0, "", 0))
}

var deallocatorNames = []string{"free", "realloc"}

var keepsNothing = []string{"memset", "memcpy", "memmove", "memcmp", "free", "realloc", "pthread_mutex_init", "pthread_mutex_destroy", "pthread_cond_init", "pthread_cond_destroy", "pthread_rwlock_init", "pthread_rwlock_destroy", "pthread_spin_init", "pthread_spin_destroy", "mtx_init", "mtx_destroy", "cnd_init", "cnd_destroy", "pthread_cond_wait", "pthread_cond_signal", "pthread_cond_broadcast", "pthread_cond_timedwait", "cnd_wait", "cnd_signal", "cnd_broadcast", "pthread_join", "thrd_join", "printf", "fprintf", "snprintf", "puts", "strlen", "strcmp", "strcpy", "strncpy"}

// Functions that keep no pointer they are given, start no thread, and assign no pointer field.
func (ctx *fnCtx) keepsParam(callee clang.CXCursor, idx int, depth int) bool {
	// May the function store its parameter where it outlives the call, or give it to a thread? A
	// body in view answers; so does `@borrows`, which the function is checked against. A library
	// function of the system headers is taken not to. Anything else may.
	if clang.Clang_Cursor_isNull(callee) != 0 {
		return true
	}
	if slices.Contains(keepsNothing, clang.Spelling(callee)) {
		return false
	}
	if slices.Contains(threadStarters, clang.Spelling(callee)) {
		return true
	}
	for _, el1_ := range get(ctx.bodyContracts, clang.Spelling(callee), []tIdxInstrAccessor{}) {
		i := el1_.idx
		instr := el1_.instr
		accessor := el1_.accessor
		if i == idx && instr == ikBorrow && len(accessor) == 0 {
			return false
		}
	}
	for _, n := range get(ctx.unshared, clang.Spelling(callee), []string{}) {
		var ps []clang.CXCursor
		found := make([]clang.CXCursor, 0)
		for _, it := range collectChildren(callee) {
			if clang.Clang_getCursorKind(it) == clang.CkParmDecl {
				found = append(found, it)
			}
		}
		ps = slices.Clone(found)
		// checked at its exits
		if idx < len(ps) && clang.Spelling(ps[idx]) == n {
			return false
		}
	}
	def := clang.Clang_getCursorDefinition(callee)
	if clang.Clang_Cursor_isNull(def) != 0 {
		return clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(callee)) == 0
	}
	if depth > 6 {
		return true
	}
	var ps []clang.CXCursor
	found := make([]clang.CXCursor, 0)
	for _, it := range collectChildren(def) {
		if clang.Clang_getCursorKind(it) == clang.CkParmDecl {
			found = append(found, it)
		}
	}
	ps = slices.Clone(found)
	if idx >= len(ps) {
		return true
	}
	p := clang.Usr(ps[idx])
	names := func(e clang.CXCursor) bool {

		u := unwrap(e)
		return clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && clang.ReferencedUsr(u) == p
	}
	var kept func(c clang.CXCursor) (result bool)
	kept = func(c clang.CXCursor) (result bool) {

		kids := collectChildren(c)
		switch clang.Clang_getCursorKind(c) {
		case clang.CkCallExpr:
			for i, end_ := 1, len(kids); i < end_; i++ {
				if names(kids[i]) && ctx.keepsParam(clang.Clang_getCursorReferenced(c), i-1, depth+1) {
					return true
				}
			}
		case clang.CkBinaryOperator:
			if len(kids) == 2 && ctx.binOperator(c) == "=" && names(kids[1]) {
				return true
			}
		case clang.CkVarDecl:
			if len(kids) > 0 && names(kids[len(kids)-1]) {
				// a copy is not followed here
				return true
			}
		case clang.CkReturnStmt, clang.CkInitListExpr, clang.CkLambdaExpr:
			for _, k := range kids {
				if names(k) {
					return true
				}
			}
			if clang.Clang_getCursorKind(c) == clang.CkLambdaExpr {
				var inside func(x clang.CXCursor) (result bool)
				inside = func(x clang.CXCursor) (result bool) {

					if names(x) {
						return true
					}
					for _, y := range collectChildren(x) {
						if inside(y) {
							return true
						}
					}
					return result
				}
				if inside(c) {
					return true
				}
			}
		default:
		}
		for _, k := range kids {
			if kept(k) {
				return true
			}
		}
		return result
	}
	return kept(def)
}

func (ctx *fnCtx) threadObjects(call clang.CXCursor) []tKeyDispFrameSingle {
	// What a call that starts a thread gives it: the objects its arguments lead to. `frame`: the
	// object is a local of this function; `single`: it brings no protection of its own, so only
	// one thread may have it.
	kids := collectChildren(call)
	var first int
	switch clang.Spelling(call) {
	case "pthread_create":
		first = 4
	case "thrd_create":
		first = 3
	default:
		first = 1
	}
	var found []tKeyDispFrameSingle
	add_ := func(u clang.CXCursor, byAddress bool, loop string) {

		d := clang.Clang_getCursorReferenced(u)
		if !slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(d))) {
			return
		}
		// asked about where it is declared
		if ctx.isSharedStorage(d) {
			return
		}
		r := recordOf(u)
		pointer := clang.Clang_getCanonicalType(clang.Clang_getCursorType(u)).Kind == clang.TyPointer
		// a copy
		if !byAddress && !pointer && !clang.IsArrayType(d) {
			return
		}
		auto := (byAddress || clang.IsArrayType(d)) && clang.HasAutomaticStorage(d)
		found = append(found, tKeyDispFrameSingle{clang.ReferencedUsr(u), clang.Spelling(u), auto, len(loop) == 0 && (!r.found || ctx.isConfined(r.rec)), loop})
	}
	var visit func(e clang.CXCursor, captured bool)
	visit = func(e clang.CXCursor, captured bool) {

		u := unwrap(e)
		k := clang.Clang_getCursorKind(u)
		if k == clang.CkDeclRefExpr {
			add_(u, captured, "")
		} else if k == clang.CkUnaryOperator && ctx.firstTokenSpelling(u) == "&" {
			uk := collectChildren(u)
			if len(uk) == 1 {
				root := unwrap(uk[0])
				// `&args[i]`: one element per thread
				each := ""
				for slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(root))) {
					rk := collectChildren(root)
					if len(rk) == 0 {
						break
					}
					if clang.Clang_getCursorKind(root) == clang.CkArraySubscriptExpr && len(rk) == 2 {
						for _, h := range ctx.loopHeads {
							if h.index == clang.ReferencedUsr(unwrap(rk[1])) {
								each = h.id
							}
						}
					}
					up := unwrap(rk[0])
					if clang.Clang_getCanonicalType(clang.Clang_getCursorType(up)).Kind == clang.TyPointer && !clang.IsArrayType(up) {
						add_(up, false, each)
						return
					}
					root = up
				}
				if clang.Clang_getCursorKind(root) == clang.CkDeclRefExpr {
					add_(root, true, each)
				}
			}
		} else if k == clang.CkLambdaExpr {
			for _, ch := range collectChildren(u) {
				visit(ch, true)
			}
		} else if captured {
			for _, ch := range collectChildren(u) {
				visit(ch, true)
			}
		} else if k == clang.CkCallExpr {
			// `std::ref(x)`
			for _, ch := range collectChildren(u) {
				visit(ch, slices.Contains([]string{"ref", "cref"}, clang.Spelling(u)))
			}
		}
	}
	for i, end_ := first, len(kids); i < end_; i++ {
		visit(kids[i], false)
	}
	return found
}

func (ctx *fnCtx) threadHandle(e clang.CXCursor) string {
	// The variable a thread handle is kept in. One kept in an array by a loop over the whole array
	// stands for all of them: the key then names the loop's header, and a loop with the same
	// header joins them all.
	u := unwrap(e)
	x := u
	if clang.Clang_getCursorKind(u) == clang.CkUnaryOperator && ctx.firstTokenSpelling(u) == "&" {
		k := collectChildren(u)
		if len(k) == 1 {
			x = unwrap(k[0])
		}
	}
	if clang.Clang_getCursorKind(x) == clang.CkArraySubscriptExpr {
		k := collectChildren(x)
		if len(k) == 2 {
			i := unwrap(k[1])
			if clang.Clang_getCursorKind(i) == clang.CkDeclRefExpr {
				b := ctx.lockPath(k[0])
				for _, h := range ctx.loopHeads {
					if h.index == clang.ReferencedUsr(i) && len(b.key) > 0 {
						return b.key + "[" + h.text + "]"
					}
				}
				return ""
			}
		}
	}
	return ctx.lockPath(x).key
}

// What the callee declares `@unshared`: parameters by position, globals by name (idx -1).
func (ctx *fnCtx) unsharedParams(call clang.CXCursor) (result []tIdxName) {
	callee := clang.Clang_getCursorReferenced(call)
	if clang.Clang_Cursor_isNull(callee) != 0 {
		return result
	}
	names := slices.Clone(get(ctx.unshared, clang.Spelling(callee), []string{}))
	if len(names) == 0 {
		names = slices.Clone(get(ctx.unshared, qualName(callee), []string{}))
	}
	if len(names) == 0 {
		return result
	}
	var params []clang.CXCursor
	found := make([]clang.CXCursor, 0)
	for _, it := range collectChildren(callee) {
		if clang.Clang_getCursorKind(it) == clang.CkParmDecl {
			found = append(found, it)
		}
	}
	params = slices.Clone(found)
	for _, n := range names {
		at := -1
		for i, p := range params {
			if clang.Spelling(p) == n {
				at = i
			}
		}
		if at >= 0 {
			result = append(result, tIdxName{at, n})
		} else if has(ctx.globalVars, n) {
			result = append(result, tIdxName{-1, n})
		}
	}
	return result
}

// Where a pointer value comes from: `kind` -1 = the variable `v`, else as ikPtrLoad's `off`
func pointsToData(e clang.CXCursor) bool {
	// A pointer (or array) whose target is no struct: a struct answers for itself, by its type.
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(e))
	if t.Kind != clang.TyPointer && !clang.IsArrayType(e) {
		return false
	}
	var p clang.CXType
	if t.Kind == clang.TyPointer {
		p = clang.Clang_getCanonicalType(clang.Clang_getPointeeType(t))
	} else {
		p = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(t))
	}
	return !slices.Contains([]int{clang.CkStructDecl, clang.CkUnionDecl, clang.CkClassDecl}, int(clang.Clang_getCursorKind(clang.Clang_getTypeDeclaration(p)))) && clang.Clang_getResultType(p).Kind == 0
}

// nor a function

// The spelling of the variable `key` inside `e`.
func (ctx *fnCtx) nameOf(e clang.CXCursor, key string) (result string) {
	if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr && clang.ReferencedUsr(e) == key {
		return clang.Spelling(e)
	}
	for _, ch := range collectChildren(e) {
		n := ctx.nameOf(ch, key)
		if len(n) > 0 {
			return n
		}
	}
	return result
}

// The protected data the value of the pointer expression `e` leads to.
func (ctx *fnCtx) pointerSources(e clang.CXCursor) (result []ptrSource) {
	c := e
	// a cast from a number, before unwrapping
	for range 8 {
		k := clang.Clang_getCursorKind(c)
		if !(int(k) == clang.CkUnexposedExpr || int(k) == clang.CkParenExpr || int(k) == clang.CkCStyleCastExpr) {
			break
		}
		kids := collectChildren(c)
		if len(kids) == 0 {
			break
		}
		if k == clang.CkCStyleCastExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyPointer && clang.IsIntegerType(unwrap(kids[len(kids)-1])) {
			v := constIntValue(unwrap(kids[len(kids)-1]))
			if !(v.known && v.value == 0) {
				return []ptrSource{ptrSource{2, "", "", "", ""}}
			}
			return result
		}
		c = kids[len(kids)-1]
	}
	u := unwrap(e)
	kids := collectChildren(u)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr, clang.CkMemberRefExpr:
		if !pointsToData(u) {
			return result
		}
		d := clang.Clang_getCursorReferenced(u)
		if clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && !ctx.isSharedStorage(d) {
			return []ptrSource{ptrSource{-1, clang.ReferencedUsr(u), "", "", ""}}
		}
		f := ctx.fieldUse2(u)
		if f.use == fuGuarded {
			return []ptrSource{ptrSource{0, "", f.lockKey, f.lockDisp, f.key}}
		}
		if f.use == fuSetOnce && clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(u)))) == 0 {
			return []ptrSource{ptrSource{1, "", "", f.disp, f.key}}
		}
	case clang.CkUnaryOperator:
		if ctx.firstTokenSpelling(u) == "&" && len(kids) == 1 {
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkArraySubscriptExpr {
				ok := collectChildren(o)
				if len(ok) == 2 {
					return ctx.pointerSources(ok[0])
				}
			}
		} else if ctx.incDecDelta(u) != 0 && len(kids) == 1 {
			return ctx.pointerSources(kids[0])
		} else if ctx.firstTokenSpelling(u) == "*" && len(kids) == 1 && pointsToData(u) {
			// `*pp`: protected as `pp` is
			return ctx.pointerSources(kids[0])
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) == 2 && pointsToData(u) {
			return ctx.pointerSources(kids[0])
		}
	case clang.CkBinaryOperator:
		op := ctx.binOperator(u)
		if op == "+" || op == "-" {
			for _, k := range kids {
				if pointsToData(unwrap(k)) {
					result = append(result, ctx.pointerSources(k)...)
				}
			}
		} else if (op == "," || op == "=") && len(kids) == 2 {
			return ctx.pointerSources(kids[1])
		}
	case clang.CkConditionalOperator:
		if len(kids) == 3 {
			return slices.Concat(ctx.pointerSources(kids[1]), ctx.pointerSources(kids[2]))
		}
	case clang.CkCallExpr:
		// `strchr(s->buf, c)`: a result may point into what an argument points to, unless the call
		// makes something new
		if slices.Contains(allocators, clang.Spelling(u)) || has(ctx.customAllocRes, clang.Spelling(u)) || !pointsToData(u) {
			return result
		}
		for i, end_ := 1, len(kids); i < end_; i++ {
			if pointsToData(unwrap(kids[i])) {
				result = append(result, ctx.pointerSources(kids[i])...)
			}
		}
	default:
	}
	return result
}

// What `e` points to is read (`how` 0), written (1), or handed on for keeps (2). Reading the
// field itself already needs the lock; a pointer taken from it earlier is checked here.
func (ctx *fnCtx) usePointer(e clang.CXCursor, how int, line int, outp *[]*stmt) {
	if !ctx.threadScope {
		return
	}
	for _, s := range ctx.pointerSources(e) {
		v := unwrap(e)
		var name string
		if len(clang.Spelling(v)) > 0 {
			name = clang.Spelling(v)
		} else {
			name = "the pointer"
		}
		switch s.kind {
		case -1:
			*outp = append(*outp, emit(ikPtrUse, line, ctx.nameOf(e, s.v), "", how, s.v, "", 0, "", 0))
		default:
			if s.kind == 0 && how == 2 || s.kind == 1 && how == 1 || s.kind == 2 {
				tmp := "\x05" + strconv.Itoa(clang.StartOffset(e))
				*outp = append(*outp, emit(ikPtrLoad, line, name, s.disp, s.kind, tmp, s.lock, 0, s.field, 0))
				*outp = append(*outp, emit(ikPtrUse, line, name, "", how, tmp, "", 0, "", 0))
			}
		}
	}
}

// `key = value` for a pointer to plain data: it is protected as what it was taken from is.
func (ctx *fnCtx) loadPointer(key string, name string, value clang.CXCursor, line int, outp *[]*stmt) {
	if !ctx.threadScope {
		return
	}
	for _, s := range ctx.pointerSources(value) {
		if s.kind >= 0 {
			*outp = append(*outp, emit(ikPtrLoad, line, name, s.disp, s.kind, key, s.lock, 1, s.field, 0))
		} else if s.v != key && clang.ReferencedUsr(unwrap(value)) != s.v {
			// `q = p + 1`; a plain copy is a rebind
			*outp = append(*outp, emit(ikPtrLoad, line, name, "", 3, key, s.v, 1, "", 0))
		}
	}
}

func (ctx *fnCtx) mayStartThread(callee clang.CXCursor, depth int) bool {
	// May a call of this function leave a thread running, which can reach every global?
	if clang.Clang_Cursor_isNull(callee) != 0 {
		return true
	}
	if slices.Contains(threadStarters, clang.Spelling(callee)) {
		return true
	}
	if slices.Contains(keepsNothing, clang.Spelling(callee)) || has(ctx.unshared, clang.Spelling(callee)) {
		return false
	}
	def := clang.Clang_getCursorDefinition(callee)
	if clang.Clang_Cursor_isNull(def) != 0 {
		return clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(callee)) == 0
	}
	if depth > 6 {
		return true
	}
	var visit func(c clang.CXCursor) (result bool)
	visit = func(c clang.CXCursor) (result bool) {

		if clang.Clang_getCursorKind(c) == clang.CkCallExpr && ctx.mayStartThread(clang.Clang_getCursorReferenced(c), depth+1) {
			return true
		}
		for _, ch := range collectChildren(c) {
			if visit(ch) {
				return true
			}
		}
		return result
	}
	return visit(def)
}

// What a call does to who can reach the objects it is given.
func (ctx *fnCtx) scanLockCall(c clang.CXCursor, kids []clang.CXCursor, outp *[]*stmt, post *[]*stmt) {
	callee := clang.Spelling(c)
	line := clang.StartLine(c)
	demands := ctx.unsharedParams(c)
	for _, d := range demands {
		if d.idx < 0 {
			*outp = append(*outp, emit(ikUnsharedCall, line, callee, d.name, 0, "", "", 0, ctx.globalVars[d.name], 0))
		} else if d.idx+1 < len(kids) {
			arg := kids[d.idx+1]
			p := ctx.lockPath(arg)
			var t1_ string
			if len(p.disp) > 0 {
				t1_ = p.disp
			} else {
				t1_ = "the argument for '" + d.name + "'"
			}
			*outp = append(*outp, emit(ikUnsharedCall, line, callee, t1_, 0, "", "", 0, p.owner, 0))
		}
	}
	if !ctx.threadScope {
		return
	}
	if (callee == "pthread_join" || callee == "thrd_join") && len(kids) >= 2 {
		h := ctx.threadHandle(kids[1])
		if len(h) > 0 && !strings.HasSuffix(h, "\x04]") {
			*post = append(*post, emit(ikThreadJoin, line, "", "", 0, "", h, 0, "", 0))
		}
		return
	}
	if callee == "join" && len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkMemberRefExpr {
		// `t.join()`
		on := collectChildren(unwrap(kids[0]))
		if len(on) == 1 && strings.Contains(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(unwrap(on[0]))), "thread") {
			h := ctx.lockPath(on[0]).key
			if len(h) > 0 {
				*post = append(*post, emit(ikThreadJoin, line, "", "", 0, "", h, 0, "", 0))
			}
			return
		}
	}
	if slices.Contains(threadStarters, callee) {
		var h string
		if (callee == "pthread_create" || callee == "thrd_create") && len(kids) >= 2 {
			h = ctx.threadHandle(kids[1])
		} else {
			h = ctx.threadVar
		}
		for i, end_ := 1, len(kids); i < end_; i++ {
			r := recordOf(unwrap(kids[i]))
			if r.found && ctx.isConfined(r.rec) {
				o := ctx.threadObjects(c)
				var t3_ string
				if len(o) > 0 {
					t3_ = o[0].key
				} else {
					t3_ = ""
				}
				*outp = append(*outp, emit(ikConfinedShared, line, ctx.lockPath(kids[i]).disp, clang.Spelling(r.rec), 0, "", "", 0, t3_, 0))
			}
		}
		for i, o := range ctx.threadObjects(c) {
			*post = append(*post, emit(ikThreadStart, line, o.disp, "", boolInt(o.frame), o.key, h, boolInt(o.single), o.loop, boolInt(i == 0)))
		}
		// every thread can reach a global
		for _, g := range sortedKeys(ctx.curUnshared) {
			found := []string{}
			for _, k4_ := range sortedKeys(ctx.globalVars) {
				x := ctx.globalVars[k4_]
				found = append(found, x)
			}
			if slices.Contains(found, g) {
				*post = append(*post, emit(ikThreadStart, line, "a global", "", 0, g, h, 0, "", 0))
			}
		}
		return
	}
	known := slices.Contains(lockAcquirers, callee) || slices.Contains(lockReleasers, callee) || slices.Contains(lockTryAcquirers, callee)
	if !known && !slices.Contains(deallocatorNames, callee) {
		// a pointer to plain data passed on: used during the call, or for longer
		to := clang.Clang_getCursorReferenced(c)
		var ps []clang.CXCursor
		if clang.Clang_Cursor_isNull(to) != 0 {
			ps = []clang.CXCursor{}
		} else {
			found := make([]clang.CXCursor, 0)
			for _, it := range collectChildren(to) {
				if clang.Clang_getCursorKind(it) == clang.CkParmDecl {
					found = append(found, it)
				}
			}
			ps = slices.Clone(found)
		}
		for i, end_ := 1, len(kids); i < end_; i++ {
			if !pointsToData(unwrap(kids[i])) {
				continue
			}
			writes := i-1 >= len(ps) || clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(ps[i-1])))) == 0
			var t6_ int
			if ctx.keepsParam(to, i-1, 0) {
				t6_ = 2
			} else if writes && i-1 < len(ps) {
				t6_ = 1
			} else {
				t6_ = 0
			}
			ctx.usePointer(kids[i], t6_, line, outp)
		}
	}
	if !known {
		target := clang.Clang_getCursorReferenced(c)
		for i, end_ := 1, len(kids); i < end_; i++ {
			v := ctx.followed(kids[i])
			if len(v) > 0 && ctx.keepsParam(target, i-1, 0) {
				// given to a function that may keep it: the object can be found from now on
				*post = append(*post, emit(ikUnsharedEnd, line, "", "", 1, v, "", 0, "", 0))
			}
		}
		if len(ctx.curUnshared) > 0 && ctx.mayStartThread(target, 0) {
			for _, g := range sortedKeys(ctx.curUnshared) {
				found := []string{}
				for _, k7_ := range sortedKeys(ctx.globalVars) {
					x := ctx.globalVars[k7_]
					found = append(found, x)
				}
				if slices.Contains(found, g) {
					*post = append(*post, emit(ikUnsharedEnd, line, "", "", 1, g, "", 0, "", 0))
				}
			}
		}
	}
	if ctx.threadScope && !known {
		*post = append(*post, emit(ikLockCall, line, callee, "", 0, "", "", 0, "", 0))
	}
}

// The structs a lambda declares and uses only through their members, or returns: each run of
// the lambda has its own, which nothing else can find.
func (ctx *fnCtx) keepOwnLocals(lambda clang.CXCursor) {
	var own set[string]
	var left set[string]
	var visit func(c clang.CXCursor, parent clang.CXCursor)
	visit = func(c clang.CXCursor, parent clang.CXCursor) {

		k := clang.Clang_getCursorKind(c)
		if ((int(k) == clang.CkVarDecl || int(k) == clang.CkParmDecl) && clang.HasAutomaticStorage(c)) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyRecord {
			incl(&own, clang.Usr(c))
		} else if k == clang.CkDeclRefExpr {
			pk := clang.Clang_getCursorKind(parent)
			if !(pk == clang.CkReturnStmt || pk == clang.CkMemberRefExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyRecord) {
				incl(&left, clang.ReferencedUsr(c))
			}
		}
		for _, ch := range collectChildren(c) {
			var t1_ clang.CXCursor
			if (int(k) == clang.CkUnexposedExpr || int(k) == clang.CkParenExpr) || k == clang.CkCallExpr && len(collectChildren(c)) == 1 && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(c)) == clang.CkConstructor {
				t1_ = parent
			} else {
				t1_ = c
			}
			visit(ch, t1_)
		}
	}
	for _, ch := range collectChildren(lambda) {
		visit(ch, lambda)
	}
	ctx.lambdaOwn = unionOf(ctx.lambdaOwn, minus(own, left))
}

func (ctx *fnCtx) collectLambdaLocals(c clang.CXCursor) {
	if clang.Clang_getCursorKind(c) == clang.CkLambdaExpr {
		ctx.keepOwnLocals(c)
	}
	for _, ch := range collectChildren(c) {
		ctx.collectLambdaLocals(ch)
	}
}

// Emit what the lock check needs of the expression `c`: each access to data that a lock
// protects, might protect, or that is `@set_once`; and, into `post`, what the expression makes
// of the pointers the locks are reached through. `mode` says what happens to the value of `c`;
// `constView`, that an array decays to a pointer that cannot write it; `certain`, that `c` is
// evaluated whenever the statement is; `later`, that it runs at another time (a lambda body);
// `viaDot`, that only a member of `c` is accessed.
func (ctx *fnCtx) scanLockUse(c clang.CXCursor, outp *[]*stmt, post *[]*stmt, seen *set[string], mode accessMode, constView bool, certain bool, later bool, viaDot bool, asCallee bool, element string) {
	if ctx.hasRun(c) {
		return
	}
	k := clang.Clang_getCursorKind(c)
	if k == clang.CkSizeOfExpr {
		return
	}
	kids := collectChildren(c)
	switch k {
	case clang.CkLambdaExpr:
		for _, ch := range kids {
			ctx.scanLockUse(ch, outp, post, seen, amRead, false, false, true, false, false, "")
		}
		return
	case clang.CkUnexposedExpr, clang.CkParenExpr, clang.CkCStyleCastExpr:
		cv := constView
		t := clang.Clang_getCursorType(c)
		if t.Kind == clang.TyPointer && clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(t)) != 0 {
			cv = true
		}
		for _, ch := range kids {
			ctx.scanLockUse(ch, outp, post, seen, mode, cv, certain, later, viaDot, asCallee, element)
		}
		return
	case clang.CkUnaryOperator:
		op := ctx.firstTokenSpelling(c)
		d := ctx.incDecDelta(c)
		if op == "*" && d == 0 && len(kids) == 1 && mode != amAddress {
			ctx.usePointer(kids[0], boolInt(mode == amWrite), clang.StartLine(c), outp)
		}
		for _, ch := range kids {
			var t1_ accessMode
			if op == "&" {
				t1_ = amAddress
			} else if d != 0 {
				t1_ = amWrite
			} else {
				t1_ = amRead
			}
			ctx.scanLockUse(ch, outp, post, seen, t1_, false, certain, later, false, false, "")
		}
		if len(kids) == 1 && (d != 0 || op == "&") {
			o := unwrap(kids[0])
			if clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr {
				// `s++`, or `&s` handed out
				ctx.rebindOf(o, o, false, false, clang.StartLine(c), post)
			} else if clang.Clang_getCursorKind(o) == clang.CkMemberRefExpr && ctx.threadScope && clang.Clang_getCanonicalType(clang.Clang_getCursorType(o)).Kind == clang.TyPointer {
				*post = append(*post, emit(ikLockRebind, clang.StartLine(c), "", "", 0, "*::~"+clang.Spelling(o), "", 0, "", 0))
			}
		}
		return
	case clang.CkBinaryOperator, clang.CkCompoundAssign:
		var op string
		if k == clang.CkBinaryOperator {
			op = ctx.binOperator(c)
		} else {
			op = ""
		}
		if len(kids) == 2 && (k == clang.CkCompoundAssign || op == "=") {
			ctx.scanLockUse(kids[1], outp, post, seen, amRead, false, certain, later, false, false, "")
			ctx.scanLockUse(kids[0], outp, post, seen, amWrite, false, certain, later, false, false, "")
			lhs := unwrap(kids[0])
			var target tUseKeyDispLockDisp
			if pointsToData(lhs) {
				target = ctx.fieldUse2(lhs)
			} else {
				target = tUseKeyDispLockDisp{fuNone, "", "", "", "", "", ""}
			}
			if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && !ctx.isSharedStorage(clang.Clang_getCursorReferenced(lhs)) {
				ctx.rebindOf(lhs, kids[1], op == "=", certain, clang.StartLine(c), post)
				if op == "=" && pointsToData(lhs) {
					ctx.loadPointer(clang.ReferencedUsr(lhs), clang.Spelling(lhs), kids[1], clang.StartLine(c), post)
				}
			} else if op == "=" && pointsToData(lhs) && ctx.threadScope {
				// a pointer stored in shared data: what the data held is taken out, and what is stored is
				// protected by the data's lock from here on
				if len(target.key) > 0 {
					*post = append(*post, emit(ikPtrTaken, clang.StartLine(c), "", "", 0, "", "", 0, target.key, 0))
				}
				for _, src := range ctx.pointerSources(kids[1]) {
					if src.kind == (-1) && target.use == fuGuarded {
						*post = append(*post, emit(ikPtrLoad, clang.StartLine(c), ctx.nameOf(kids[1], src.v), target.lockDisp, 0, src.v, target.lockKey, 1, target.key, 0))
					} else if !(src.kind == 0 && target.use == fuGuarded && src.lock == target.lockKey) {
						ctx.usePointer(kids[1], 2, clang.StartLine(c), outp)
						break
					}
				}
			}
			if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && ctx.isSharedStorage(clang.Clang_getCursorReferenced(lhs)) {
				ctx.rebindOf(lhs, kids[1], op == "=", certain, clang.StartLine(c), post)
			} else if clang.Clang_getCursorKind(lhs) == clang.CkMemberRefExpr && ctx.threadScope && clang.Clang_getCanonicalType(clang.Clang_getCursorType(lhs)).Kind == clang.TyPointer {
				// whatever object the field belongs to, a path through a field of this name may now
				// lead elsewhere
				*post = append(*post, emit(ikLockRebind, clang.StartLine(c), "", "", 0, "*::~"+clang.Spelling(lhs), "", 0, "", 0))
			}
			// an object stored where another thread can find it
			given := ctx.followed(kids[1])
			if len(given) > 0 && op == "=" {
				root := lhs
				// reached through a pointer
				through := false
				for range 8 {
					if !slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr, clang.CkUnaryOperator}, int(clang.Clang_getCursorKind(root))) {
						break
					}
					rk := collectChildren(root)
					if len(rk) == 0 {
						break
					}
					root = unwrap(rk[0])
					if clang.Clang_getCanonicalType(clang.Clang_getCursorType(root)).Kind == clang.TyPointer {
						through = true
					}
				}
				var rootUsr string
				if clang.Clang_getCursorKind(root) == clang.CkDeclRefExpr {
					rootUsr = clang.ReferencedUsr(root)
				} else {
					rootUsr = ""
				}
				rootDecl := clang.Clang_getCursorReferenced(root)
				local := len(rootUsr) > 0 && !through && (clang.Clang_getCursorKind(rootDecl) == clang.CkParmDecl || ctx.isLocalVar(rootDecl))
				copies := recordOf(kids[1]).found && !recordOf(kids[1]).pointer && clang.Clang_getCursorKind(unwrap(kids[1])) == clang.CkDeclRefExpr
				if rootUsr == given {
					// `s->self = s`
				} else if copies {
					// `d = c`: d holds what c does
					var t5_ string
					if local {
						t5_ = rootUsr
					} else {
						t5_ = ""
					}
					*post = append(*post, emit(ikUnsharedEnd, clang.StartLine(c), "", "", 2, given, t5_, 0, "", 0))
				} else if !local {
					// stored in an object nobody else has yet, it is shared when that one is
					var t6_ string
					if clang.Clang_equalCursors(root, lhs) != 0 {
						t6_ = ""
					} else {
						t6_ = rootUsr
					}
					*post = append(*post, emit(ikUnsharedEnd, clang.StartLine(c), "", "", 0, given, t6_, 0, "", 0))
				} else if clang.Clang_equalCursors(root, lhs) == 0 {
					// in a local struct or array
					*post = append(*post, emit(ikUnsharedEnd, clang.StartLine(c), "", "", 0, given, rootUsr, 0, "", 0))
				}
			}
			return
		}
		short := k == clang.CkBinaryOperator && (op == "&&" || op == "||")
		for i, ch := range kids {
			ctx.scanLockUse(ch, outp, post, seen, amRead, false, certain && !(short && i > 0), later, false, false, "")
		}
		return
	case clang.CkConditionalOperator:
		for i, ch := range kids {
			ctx.scanLockUse(ch, outp, post, seen, amRead, false, certain && i == 0, later, false, false, "")
		}
		return
	case clang.CkArraySubscriptExpr:
		if len(kids) == 2 {
			// an element of an array member is part of the member; of a pointer member, it is not
			whole := clang.IsArrayType(unwrap(kids[0]))
			if !whole && mode != amAddress {
				ctx.usePointer(kids[0], boolInt(mode == amWrite), clang.StartLine(c), outp)
			}
			loop := ""
			i := unwrap(kids[1])
			if whole && clang.Clang_getCursorKind(i) == clang.CkDeclRefExpr {
				for _, h := range ctx.loopHeads {
					if h.index == clang.ReferencedUsr(i) {
						loop = h.id
					}
				}
			}
			var t7_ accessMode
			if whole {
				t7_ = mode
			} else {
				t7_ = amRead
			}
			ctx.scanLockUse(kids[0], outp, post, seen, t7_, true, certain, later, whole && viaDot, false, loop)
			ctx.scanLockUse(kids[1], outp, post, seen, amRead, false, certain, later, false, false, "")
			return
		}
	case clang.CkCallExpr:
		direct := clang.Clang_Cursor_isNull(clang.Clang_getCursorReferenced(c)) == 0
		starts := slices.Contains(threadStarters, clang.Spelling(c))
		for i, ch := range kids {
			var t8_ accessMode
			if starts && i > 0 {
				t8_ = amAddress
			} else {
				t8_ = amRead
			}
			ctx.scanLockUse(ch, outp, post, seen, t8_, false, certain, later, false, direct && i == 0, "")
		}
		// what the call does follows its arguments
		ctx.scanLockCall(c, kids, outp, post)
		return
	case clang.CkInitListExpr:
		// `struct Args a = { &s };`
		for _, ch := range kids {
			v := ctx.followed(ch)
			// the variable it initialises holds the object from here on, as after an assignment
			if len(v) > 0 {
				*post = append(*post, emit(ikUnsharedEnd, clang.StartLine(c), "", "", 0, v, ctx.initListOf[clang.StartOffset(c)], 0, "", 0))
			}
		}
	case clang.CkDeclRefExpr, clang.CkMemberRefExpr:
		u := ctx.fieldUse2(c)
		r := recordOf(c)
		if viaDot && r.found && !r.pointer {
			if len(ctx.heldLockName(r.rec)) > 0 || k == clang.CkDeclRefExpr && !ctx.isConfined(r.rec) {
				// only a member is accessed: it answers for itself when its struct has a lock, and when
				// the object is a variable
				u.use = fuNone
			}
		}
		if k == clang.CkDeclRefExpr && !asCallee {
			d := clang.Clang_getCursorReferenced(c)
			if has(ctx.unshared, clang.Spelling(d)) && slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod}, int(clang.Clang_getCursorKind(d))) {
				*outp = append(*outp, emit(ikUnsharedCall, clang.StartLine(c), clang.Spelling(c), "whatever it is called with through a pointer", 0, "", "", 0, "", 0))
			}
			if has(ctx.threadGiven, clang.ReferencedUsr(c)) && mode != amAddress && !viaDot && (!r.found || r.pointer == false) {
				*outp = append(*outp, emit(ikLentUse, clang.StartLine(c), clang.Spelling(c), "", 0, clang.ReferencedUsr(c), element, 0, "", 0))
			}
		}
		if u.use != fuNone {
			incl(&ctx.lockSeen, seenKey(c))
			address := mode == amAddress
			writes := mode != amRead || clang.IsArrayType(clang.Clang_getCursorReferenced(c)) && !constView
			var t9_ string
			if u.use == fuSetOnce && writes {
				t9_ = "="
			} else if address {
				t9_ = "&"
			} else {
				t9_ = ""
			}
			id := u.key + t9_
			if !has(*seen, id) || strings.HasPrefix(u.key, "?") {
				incl(seen, id)
				line := clang.StartLine(c)
				var base string
				if later {
					base = ""
				} else {
					base = u.base
				}
				switch u.use {
				case fuGuarded:
					if address {
						*outp = append(*outp, emit(ikGuardedEscape, line, u.disp, "", 0, u.key, "", 0, base, 0))
					} else {
						var t11_ string
						if later {
							t11_ = ""
						} else {
							t11_ = u.lockKey
						}
						*outp = append(*outp, emit(ikGuardedAccess, line, u.disp, u.lockDisp, 0, u.key, t11_, 0, base, 0))
					}
				case fuUndeclared, fuVariable:
					*outp = append(*outp, emit(ikSharedUndeclared, line, u.disp, u.lockDisp, boolInt(u.use == fuVariable), u.key, u.typeKey, 0, base, 0))
				case fuConfinedVar:
					*outp = append(*outp, emit(ikConfinedShared, line, u.disp, "", 0, u.key, "", 0, u.typeKey, 0))
				case fuConfined:
					// `arg[i].n` in a loop over `i`
					loop := ""
					if len(kids) > 0 {
						b := unwrap(kids[0])
						if clang.Clang_getCursorKind(b) == clang.CkArraySubscriptExpr {
							bk := collectChildren(b)
							if len(bk) == 2 && clang.IsArrayType(unwrap(bk[0])) {
								for _, h := range ctx.loopHeads {
									if h.index == clang.ReferencedUsr(unwrap(bk[1])) {
										loop = h.id
									}
								}
							}
						}
					}
					*outp = append(*outp, emit(ikConfinedUse, line, u.disp, u.typeKey, 0, u.key, loop, 0, base, 0))
				case fuSetOnce:
					*outp = append(*outp, emit(ikSetOnceAccess, line, u.disp, "", boolInt(writes), u.key, "", 0, base, 0))
				case fuNone:
				}
			}
		}
		for _, ch := range kids {
			// `s->in.n`: what is done to `n` is done to `in`; through a pointer it is done elsewhere
			inside := clang.Clang_getCanonicalType(clang.Clang_getCursorType(unwrap(ch))).Kind != clang.TyPointer
			var t12_ accessMode
			if inside {
				t12_ = mode
			} else {
				t12_ = amRead
			}
			ctx.scanLockUse(ch, outp, post, seen, t12_, true, certain, later, inside, false, "")
		}
		return
	default:
	}
	for _, ch := range kids {
		ctx.scanLockUse(ch, outp, post, seen, amRead, false, certain, later, false, false, "")
	}
}
