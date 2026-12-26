package cfront

import (
	"slices"
	"strconv"

	"github.com/puffball1567/koichiro/internal/clang"
)

func (ctx *fnCtx) flushPendingLocals() {
	for _, l := range ctx.pendingLocal {
		ctx.liveLocals = append(ctx.liveLocals, l)
	}
	ctx.pendingLocal = ctx.pendingLocal[:0]
}

// Every call in a function body that may longjmp but was never lowered (in a position the
// lowering does not follow): each is refused rather than silently treated as returning.
func (ctx *fnCtx) unloweredLongjmps(c clang.CXCursor, found *[]tLineCallee, seen *set[int]) {
	u := unwrap(c)
	if clang.Clang_getCursorKind(u) == clang.CkCallExpr && !has(ctx.longjmpEmitted, clang.StartOffset(u)) && !has(*seen, clang.StartOffset(u)) && (ctx.longjmpKind(u) > 0 || slices.Contains(setjmpCallees, clang.Spelling(u))) {
		incl(seen, clang.StartOffset(u))
		*found = append(*found, tLineCallee{clang.StartLine(u), clang.Spelling(u)})
	}
	for _, ch := range collectChildren(c) {
		ctx.unloweredLongjmps(ch, found, seen)
	}
}

// The possible jumps inside a C++ object's initializer — constructor arguments, which the
// ownership lowering does not visit (`std::string s(f(), 'x')`). Arguments are evaluated
// before the call that takes them, so they come first. A lambda's body runs later, not here.
func (ctx *fnCtx) scanLongjmpCalls(c clang.CXCursor, outp *[]*stmt) {
	u := unwrap(c)
	if clang.Clang_getCursorKind(u) == clang.CkLambdaExpr {
		return
	}
	for _, ch := range collectChildren(u) {
		ctx.scanLongjmpCalls(ch, outp)
	}
	if clang.Clang_getCursorKind(u) == clang.CkCallExpr {
		ctx.emitLongjmp(u, clang.StartLine(u), outp)
	}
}

func (ctx *fnCtx) effectiveCallee(call clang.CXCursor) string {
	// The name a call is known by for the ALLOCATOR vocabulary. A project that injects its
	// allocator through a struct — `(*(strm->zalloc))(opaque, n, size)`, zlib's ZALLOC and the
	// same shape in sqlite / lua / most embedded APIs — has no callee name of its own, so the
	// function-pointer FIELD is what the declaration can name (`@allocator … { alloc: zalloc }`).
	// Used only when that name is actually declared; otherwise the plain spelling stands.
	ind := indirectFnptr(call)
	if ind.isIndirect && len(ind.disp) > 0 && (has(ctx.customAllocRes, ind.disp) || has(ctx.customRealloc, ind.disp) || has(ctx.deallocators, ind.disp)) {
		return ind.disp
	}
	return clang.Spelling(call)
}

func (ctx *fnCtx) collectionLink(res string, targetKey string) string {
	// The `link:` field of the intrusive collection this allocation is a node of, declared
	// either on the resource (`@mem … { link: next }`) or on the target's record TYPE
	// (`@list Cluster { link: next }` — the form that reaches a project's own allocator family,
	// where there is no per-site resource to hang it on). Empty = an ordinary single object.
	if has(ctx.prog.resources, res) && len(ctx.prog.resources[res].linkId) > 0 {
		return ctx.prog.resources[res].linkId
	}
	ty := ctx.varTypes[targetKey]
	if len(ty) > 0 {
		return ctx.listTypes[ty]
	}
	return ""
}

var returnFirstArg = []string{"strcpy", "strncpy", "strcat", "strncat", "memcpy", "memmove", "memset", "wcscpy", "wcsncpy", "wcscat", "wcsncat", "wmemcpy", "wmemmove", "wmemset"}

// C library functions whose result IS their first argument.

// The object `e` hands on: `strcpy(p, s)` is `p`.
func givesBack(e clang.CXCursor) (result clang.CXCursor) {
	result = unwrap(e)
	for clang.Clang_getCursorKind(result) == clang.CkCallExpr && slices.Contains(returnFirstArg, clang.Spelling(result)) && clang.Clang_Cursor_getNumArguments(result) >= 1 && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(result)) == clang.CkFunctionDecl {
		result = unwrap(collectChildren(result)[1])
	}
	return result
}

// The followed pointer or unnamed allocation a call gives back as its result, once the call has
// been lowered. Empty for any other expression.
func (ctx *fnCtx) handedBack(e clang.CXCursor) (result tKeyDisp) {
	v := unwrap(e)
	g := givesBack(v)
	if clang.Clang_equalCursors(v, g) != 0 {
		return result
	}
	var key string
	if clang.Clang_getCursorKind(g) == clang.CkDeclRefExpr {
		key = clang.ReferencedUsr(g)
	} else {
		key = "temporary:" + strconv.Itoa(clang.StartOffset(g))
	}
	if ctx.tracked[key] {
		return tKeyDisp{key, clang.Spelling(g)}
	}
	return result
}

// Lower an initializer / RHS bound to `target` into one IR instruction.
// `targetKey` is the target declaration's USR (its identity); `targetName`
// is the display name. Tracking is keyed by identity, so same-named decls in
// different scopes never alias.
// SPATIAL: any reassignment invalidates the target's recorded allocation-size symbol
// (re-added below only if this RHS is a fresh builtin allocation). Sound: a stale
// symbol could otherwise produce a false GREEN at a later index sink.
func (ctx *fnCtx) lowerAssignInner(targetName string, targetKey string, value clang.CXCursor, line int, outp *[]*stmt) {
	delete(ctx.bufSizeSym, targetKey)
	// any reassignment ends `p = &local` (re-recorded below)
	delete(ctx.addrOf, targetKey)
	delete(ctx.dynType, targetKey)
	delete(ctx.newClass, targetKey)
	// `Base *b = new Derived`: the object `delete b` destroys
	{
		nc := newClassUsr(value)
		if len(nc) > 0 {
			put(&ctx.newClass, targetKey, nc)
		}
	}
	// `Base *b = new Derived` / `Base &b = Derived()`: b dispatches to Derived
	{
		dyn := constructedClassOf(value)
		if len(dyn) > 0 {
			put(&ctx.dynType, targetKey, dyn)
		}
	}
	// `@copy` (duplicate): the RHS produces a NEW independent owned object, so the
	// target gets a fresh obligation rather than aliasing the source. This is the
	// disambiguation the move/copy ambiguity needs (deep copy vs. borrow/alias).
	if has(ctx.copyLines, line) {
		var res string
		if len(ctx.copyLines[line]) > 0 {
			res = ctx.copyLines[line]
		} else {
			res = resourceFor(&ctx.declared, targetName, line, -1, "")
		}
		if clang.Clang_getCursorKind(unwrap(value)) == clang.CkCallExpr && ctx.mayThrow(unwrap(value)) {
			// a throwing copy assigns nothing
			*outp = append(*outp, emit(ikMayThrow, line, clang.Spelling(unwrap(value)), "", 0, "", "", 0, "", 0))
		}
		// ... nor does a jumping one
		ctx.emitLongjmp(value, line, outp)
		*outp = append(*outp, emit(ikAlloc, line, targetName, res, 0, targetKey, "", 0, "", 0))
		put(&ctx.tracked, targetKey, true)
		return
	}
	v := unwrap(value)
	vk := clang.Clang_getCursorKind(v)
	// `p = NULL` / `p = 0` on a tracked pointer: p owns nothing from here, and releasing it is
	// the defined no-op — `free(p); p = NULL;` is the standard defensive idiom and must not read
	// as a double free at the next release.
	if vk != clang.CkCallExpr && ctx.tracked[targetKey] {
		cv := constIntValue(v)
		if cv.known && cv.value == 0 {
			*outp = append(*outp, emit(ikSetNull, line, targetName, "", 0, targetKey, "", 0, "", 0))
			return
		}
	}
	// `p = release(p)` where the release is DECLARED to return NULL (`free_returns_null`): the
	// release happens (lowered through the call below), and p is null afterwards.
	if vk == clang.CkCallExpr && has(ctx.freeReturnsNull, clang.Spelling(v)) {
		ctx.lowerExprCalls(v, outp)
		*outp = append(*outp, emit(ikSetNull, line, targetName, "", 0, targetKey, "", 0, "", 0))
		return
	}
	// CONCURRENCY (v3 stage 4): assigning a function-pointer with a declared `@calls(...)` set a target
	// OUTSIDE that set — the annotation-vs-implementation check. Emitted on the violation only (the
	// target set is in scope here); a function-name RHS produces no ownership instruction, so this does
	// not disturb the normal lowering below.
	// arena create: `R = arena_create()` allocates the arena resource (owned, freed
	// once by its declared destroy fn); arena alloc: `p = arena_alloc(R, ...)` makes
	// p a region-owned object borrowed from R (shares R's lifetime).
	if vk == clang.CkCallExpr && has(ctx.arenaCreate, clang.Spelling(v)) {
		if ctx.mayThrow(v) {
			*outp = append(*outp, emit(ikMayThrow, line, clang.Spelling(v), "", 0, "", "", 0, "", 0))
		}
		ctx.emitLongjmp(v, line, outp)
		*outp = append(*outp, emit(ikAlloc, line, targetName, ctx.arenaCreate[clang.Spelling(v)], 0, targetKey, "", 0, "", 0))
		put(&ctx.tracked, targetKey, true)
		return
	}
	var rc tF0F15
	if vk == clang.CkCallExpr && has(ctx.returnContracts, clang.Spelling(v)) {
		rc = tF0F15{true, ctx.returnContracts[clang.Spelling(v)].kind}
	} else {
		rc = tF0F15{false, rcOwned}
	}
	if vk == clang.CkCallExpr && (has(ctx.arenaAlloc, clang.Spelling(v)) || rc.f0 && rc.f1 == rcArenaFromArg) {
		// built-in arena alloc, or a `@arena_alloc` wrapper (cross-file contract): the
		// result is a region object borrowed from the arena passed as arg 1.
		kids := collectChildren(v)
		// a declared `@arena_alloc` wrapper: trusted too
		if !has(ctx.arenaAlloc, clang.Spelling(v)) {
			ctx.addCallEdge(v, clang.Spelling(v), line, ckContracted)
		}
		if len(kids) >= 2 {
			arenaArg := unwrap(kids[1])
			if clang.Clang_getCursorKind(arenaArg) == clang.CkDeclRefExpr {
				*outp = append(*outp, emit(ikArenaAlloc, line, targetName, clang.Spelling(arenaArg), 0, targetKey, clang.ReferencedUsr(arenaArg), 0, "", 0))
				put(&ctx.tracked, targetKey, true)
			}
		}
		return
	}
	// pointer-into-local: `p = &local` / `p = localArray` / `p = anotherLocalPtr`.
	// The target now aliases stack storage; returning it later is DANGLING_RETURN.
	local := ctx.pointsIntoLocal(v)
	if local.yes {
		*outp = append(*outp, emit(ikLocalAddr, line, targetName, "", 0, targetKey, "", 0, "", 0))
		incl(&ctx.localAddrVars, targetKey)
		if vk == clang.CkUnaryOperator && ctx.firstTokenSpelling(v) == "&" {
			inner := collectChildren(v)
			if len(inner) >= 1 && clang.Clang_getCursorKind(unwrap(inner[0])) == clang.CkDeclRefExpr {
				// `dataPtr = &data`: stores / reads through `*dataPtr` act on `data` (addrStoreTarget)
				put(&ctx.addrOf, targetKey, tKeyDisp{clang.ReferencedUsr(unwrap(inner[0])), clang.Spelling(unwrap(inner[0]))})
			}
		}
		return
	}
	// `q = realloc(p, n)`: reallocation CONTINUES the buffer's obligation — the old block at `p` is
	// extended in place or freed-and-moved, so the result carries the SAME obligation, not a fresh
	// one. Alias the result to `p`'s origin so a single owner remains: the safe idiom
	// `q = realloc(p,n); if(q) p=q; free(p)` frees exactly once (GREEN), a result that is never freed
	// still leaks, and freeing both `p` and the result is a double free. `realloc(NULL, n)` / an
	// untracked pointer is a fresh malloc — fall through to the allocator branch below.
	var vCallee string
	if vk == clang.CkCallExpr {
		vCallee = ctx.effectiveCallee(v)
	} else {
		vCallee = ""
	}
	if vk == clang.CkCallExpr && (vCallee == "realloc" || has(ctx.customRealloc, vCallee)) {
		kids := collectChildren(v)
		if len(kids) >= 2 {
			arg := unwrap(kids[1])
			var srcKey string
			var srcDisp string
			if clang.Clang_getCursorKind(arg) == clang.CkDeclRefExpr {
				srcKey = clang.ReferencedUsr(arg)
				srcDisp = clang.Spelling(arg)
			} else if clang.Clang_getCursorKind(arg) == clang.CkMemberRefExpr {
				tmpTupleAsgn := fieldPath(arg)
				srcKey = tmpTupleAsgn.key
				srcDisp = tmpTupleAsgn.disp
			}
			if len(srcKey) > 0 && ctx.tracked[srcKey] {
				if ctx.mayThrow(v) {
					*outp = append(*outp, emit(ikMayThrow, line, clang.Spelling(v), "", 0, "", "", 0, "", 0))
				}
				ctx.emitLongjmp(v, line, outp)
				if targetKey == srcKey {
					// SELF-reassign `p = realloc(p, n)`: the success model (alias the result to the source
					// origin) hides the failure path — on OOM the NULL result overwrites the only handle to
					// the original block, which then leaks irrecoverably. Flag it (REALLOC_SELF_REASSIGN);
					// the obligation is left on the same origin so a following `free(p)` still discharges it.
					*outp = append(*outp, emit(ikRealloc, line, targetName, "", 0, targetKey, "", 0, "", 0))
				} else {
					// FRESH-dest `q = realloc(p, n)`: the result continues the same obligation (aliases the
					// source origin — the SUCCESS path). The failure path (q NULL, original retained via p)
					// is not flatly verifiable, so the engine default-reds it (REALLOC_UNVERIFIED) unless the
					// line carries a `@realloc` vouch. Carry both handles so the engine can alias + decide.
					*outp = append(*outp, emit(ikRealloc, line, targetName, srcDisp, 0, targetKey, srcKey, 0, "", 0))
				}
				put(&ctx.tracked, targetKey, true)
				// SPATIAL: the reallocated buffer's new size symbol
				if len(kids) >= 3 {
					sym := ctx.allocCountSym(unwrap(kids[2]))
					if len(sym.symKey) > 0 {
						put(&ctx.bufSizeSym, targetKey, tSymKeySymDispOff{sym.symKey, sym.symDisp, 0})
					}
				}
				return
			}
		}
	}
	// a fresh obligation is created by `new`, a builtin allocator, or a call to a
	// function declared `@owns` (a factory returning an owned pointer — the
	// callsite owns the result and must free it exactly once, across the call
	// boundary; generalises the fixed allocator vocabulary).
	if vk == clang.CkCXXNewExpr || vk == clang.CkCallExpr && (slices.Contains(allocators, vCallee) || has(ctx.customAllocRes, vCallee) || rc.f0 && rc.f1 == rcOwned) {
		// A `@owns` FACTORY is a trusted boundary like any other declared contract: this GREEN
		// rests on that function really returning a fresh owned object. Record the ownership edge
		// so the trusted frontier lists it until its body is covered too (a plain malloc / new is
		// koichiro's own vocabulary — a flow leaf, not a body to cover).
		if vk == clang.CkCallExpr && rc.f0 && rc.f1 == rcOwned && !slices.Contains(allocators, clang.Spelling(v)) {
			ctx.addCallEdge(v, clang.Spelling(v), line, ckContracted)
		}
		// a `@allocator`-declared wrapper names its resource directly; otherwise the nearest `@mem`
		var res string
		if has(ctx.customAllocRes, vCallee) {
			res = ctx.customAllocRes[vCallee]
		} else {
			var t5_ int
			if vk == clang.CkCXXNewExpr {
				t5_ = 1
			} else {
				t5_ = 0
			}
			res = resourceFor(&ctx.declared, targetName, line, t5_, "")
		}
		// a THROWING allocation assigns nothing: the unwinding exit precedes the new obligation —
		// what that path loses is every raw owner already held, never this one (C++ only).
		if vk == clang.CkCXXNewExpr && ctx.newMayThrow(v) || vk == clang.CkCallExpr && ctx.mayThrow(v) {
			var t6_ string
			if vk == clang.CkCXXNewExpr {
				t6_ = "new"
			} else {
				t6_ = clang.Spelling(v)
			}
			*outp = append(*outp, emit(ikMayThrow, line, t6_, "", 0, "", "", 0, "", 0))
		}
		if vk == clang.CkCallExpr {
			ctx.emitLongjmp(v, line, outp)
		}
		// `new T(p)`: what the constructor is given is handed to it like to any other call
		if vk == clang.CkCXXNewExpr {
			for _, ch := range collectChildren(v) {
				ctx.lowerExprCalls(ch, outp)
			}
		}
		*outp = append(*outp, emit(ikAlloc, line, targetName, res, 0, targetKey, "", 0, ctx.collectionLink(res, targetKey), 0))
		put(&ctx.tracked, targetKey, true)
		// SPATIAL: record the buffer's symbolic allocation count, so a later `idx < n` bound
		// that names the same identifier covers it (variable-size buffer by identity match).
		if vk == clang.CkCallExpr && slices.Contains(allocators, clang.Spelling(v)) {
			ai := allocSizeArgIndex(clang.Spelling(v))
			kids := collectChildren(v)
			if ai >= 1 && ai < len(kids) {
				sym := ctx.allocCountSym(kids[ai])
				if len(sym.symKey) > 0 {
					put(&ctx.bufSizeSym, targetKey, tSymKeySymDispOff{sym.symKey, sym.symDisp, 0})
				}
			}
		}
		return
	}
	if vk == clang.CkCallExpr && slices.Contains(returnFirstArg, clang.Spelling(v)) {
		ctx.lowerExprCalls(v, outp)
		g := ctx.handedBack(v)
		if len(g.key) > 0 {
			*outp = append(*outp, emit(ikCopy, line, targetName, g.disp, 0, targetKey, g.key, 0, "", 0))
			put(&ctx.tracked, targetKey, true)
		}
		return
	}
	if vk == clang.CkDeclRefExpr {
		srcKey := clang.ReferencedUsr(v)
		// `char **p = (char **)v` where `*v`'s slot carries a contract: the copy derefs to the same
		// object, so it inherits the slot. Without this the `void *` hand-off variants lost the
		// contract at the cast and the sink's own `free(*p)` read as an unaccounted release.
		if ctx.tracked[srcKey+"::*"] {
			put(&ctx.pointeeAlias, targetKey, srcKey+"::*")
		} else if has(ctx.pointeeAlias, srcKey) {
			put(&ctx.pointeeAlias, targetKey, ctx.pointeeAlias[srcKey])
		}
		if ctx.tracked[srcKey] {
			*outp = append(*outp, emit(ikCopy, line, targetName, clang.Spelling(v), 0, targetKey, srcKey, 0, "", 0))
			put(&ctx.tracked, targetKey, true)
		}
		return
	}
	{
		// `y = *dataPtr` with `dataPtr = &data`: a copy of `data`
		at := ctx.addrStoreTarget(v)
		if at.has {
			if ctx.tracked[at.key] {
				*outp = append(*outp, emit(ikCopy, line, targetName, at.disp, 0, targetKey, at.key, 0, "", 0))
				put(&ctx.tracked, targetKey, true)
			}
			return
		}
	}
	{
		// `data = *dataPtr` where the pointee slot carries a contract (`@frees(*dataPtr)`): the
		// local aliases that obligation, so the `free(data)` the sink actually writes discharges
		// the declared contract instead of reading as an unaccounted release.
		ps := ctx.pointeeSlot(v)
		if len(ps.key) > 0 && ctx.tracked[ps.key] {
			*outp = append(*outp, emit(ikCopy, line, targetName, ps.disp, 0, targetKey, ps.key, 0, "", 0))
			put(&ctx.tracked, targetKey, true)
			return
		}
	}
	if vk == clang.CkMemberRefExpr || vk == clang.CkArraySubscriptExpr && len(fieldPath(v).key) > 0 {
		// `x = b->buf` / `x = arr[2]`: the target aliases the field's origin. The alias means the field is no
		// longer confined to the field path, so the exit leak scan defers it (an alias could free
		// it); and a later free / return of the target discharges the origin. Same origin -> a
		// double-free through both handles is still caught (#2b).
		tmpTuple := fieldPath(v)
		fk := tmpTuple.key
		fd := tmpTuple.disp
		if len(fk) > 0 && ctx.tracked[fk] {
			*outp = append(*outp, emit(ikCopy, line, targetName, fd, 0, targetKey, fk, 0, "", 0))
			put(&ctx.tracked, targetKey, true)
			return
		}
		// `cur = cur->next` where `next` is a resource's declared `link:` field: a WALK STEP along
		// an intrusive collection, not a read of an object koichiro cannot place. The engine confirms
		// the base's own resource declares this link (some unrelated struct's `next` field is a
		// plain unplaceable read) and binds the target as another cursor on the same collection.
		if vk == clang.CkMemberRefExpr && has(ctx.linkFields, clang.Spelling(v)) {
			kids := collectChildren(v)
			if len(kids) >= 1 {
				base := unwrap(kids[0])
				bk := clang.ReferencedUsr(base)
				if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr && ctx.tracked[bk] {
					*outp = append(*outp, emit(ikLinkRead, line, targetName, clang.Spelling(base), 0, targetKey, bk, 0, clang.Spelling(v), 0))
					put(&ctx.tracked, targetKey, true)
					return
				}
			}
		}
		return
	}
	if vk == clang.CkBinaryOperator {
		op := ctx.binOperator(v)
		if op == "+" {
			kids := collectChildren(v)
			if len(kids) == 2 {
				base := unwrap(kids[0])
				offc := unwrap(kids[1])
				baseKey := clang.ReferencedUsr(base)
				if clang.Clang_getCursorKind(base) == clang.CkDeclRefExpr && ctx.tracked[baseKey] {
					var off int
					if clang.Clang_getCursorKind(offc) == clang.CkIntegerLiteral {
						off = ctx.intLiteralValue(offc)
					} else {
						off = 0
					}
					*outp = append(*outp, emit(ikInterior, line, targetName, clang.Spelling(base), off, targetKey, baseKey, 0, "", 0))
					put(&ctx.tracked, targetKey, true)
				}
			}
		}
		// a call UNDER an operator (`take(p) + 1`) still escapes its args
		ctx.lowerExprCalls(v, outp)
		return
	}
	// LIBRARY SEAM of an owner: `p = up.get()` hands out a BORROW — p is a non-owning interior
	// alias of the owner's resource (freeing it is FREE_INTERIOR: the owner still releases it);
	// `p = up.release()` hands out OWNERSHIP — the owner relinquishes (moved) and p owns a raw
	// resource that must now be freed or transferred (a declared @mem names it; else default-red).
	{
		if vk == clang.CkCallExpr && has(containerReaders, clang.Spelling(v)) {
			// `p = v[2]` / `v.at(i)` / `v.front()` on a STANDARD container holding an owned element:
			// the target ALIASES the element slot, so releasing it there discharges the obligation
			// (`for (auto p : v) free(p);` is clean) and a second release is a DOUBLE_FREE.
			rk := collectChildren(v)
			if len(rk) >= 1 {
				slot := ctx.containerSlot(containerObjectOf(v))
				if slot.has && ctx.tracked[slot.key] {
					*outp = append(*outp, emit(ikCopy, line, targetName, slot.disp, 0, targetKey, slot.key, 0, "", 0))
					put(&ctx.tracked, targetKey, true)
					return
				}
			}
		}
	}
	{
		mc := memberCallOn(v)
		if mc.has && has(ctx.raiiVars, mc.key) {
			ok := mc.key
			if ctx.mayThrow(v) {
				*outp = append(*outp, emit(ikMayThrow, line, mc.meth, "", 0, "", "", 0, "", 0))
			}
			// the seam USES the handle (moved = UAM)
			*outp = append(*outp, emit(ikUse, line, mc.disp, "", 0, ok, "", 0, "", 0))
			if mc.meth == "get" {
				incl(&ctx.rawHandedOut, ok)
				*outp = append(*outp, emit(ikInterior, line, targetName, mc.disp, 0, targetKey, ok, 0, "", 0))
				put(&ctx.tracked, targetKey, true)
				return
			}
			if mc.meth == "release" {
				*outp = append(*outp, emit(ikMove, line, mc.disp, "", 0, ok, "", 0, "", 0))
				*outp = append(*outp, emit(ikAlloc, line, targetName, resourceFor(&ctx.declared, targetName, line, -1, ""), 0, targetKey, "", 0, "", 0))
				put(&ctx.tracked, targetKey, true)
				return
			}
		}
	}
	// `x = f(...)` where f's VISIBLE body frees the pointer it returns (and declares nothing): the
	// result is a possibly-dangling handle — default-red advisory (POSSIBLE_USE_AFTER_FREE on a
	// use, POSSIBLE_DOUBLE_FREE on a free), the result-side sibling of the visibly-frees-its-
	// argument advisory. The bug itself is reported in f (DANGLING_RETURN).
	if vk == clang.CkCallExpr && has(ctx.returnsFreed, clang.Spelling(v)) && !rc.f0 {
		ctx.lowerExprCalls(v, outp)
		*outp = append(*outp, emit(ikMaybeFreedResult, line, targetName, clang.Spelling(v), 0, targetKey, "", 0, "", 0))
		put(&ctx.tracked, targetKey, true)
		return
	}
	// Fall-through: a GENERIC call whose result is assigned (`int ret = f(p)`) or any other
	// expression shape. The result-producing forms above (allocator / @owns / arena / copy /
	// alias / interior) all returned early, so this lowers ARG effects only for values whose
	// result is NOT tracked-owned — no double-lowering of an owned-result call's own args.
	ctx.lowerExprCalls(v, outp)
}

func bindsTarget(body []*stmt, key string) bool {
	// Did any instruction emitted for this assignment rebind `key`?
	for _, s := range body {
		switch s.kind {
		case stInstr:
			if slices.Contains([]instrKind{ikAlloc, ikCopy, ikRealloc, ikInterior, ikLocalAddr, ikArenaAlloc, ikRaiiAlloc, ikRaiiMove, ikMaybeFreedResult, ikSetNull, ikReArm, ikOwnsOut}, s.ik) && s.aKey == key {
				return true
			}
		case stIf:
			if bindsTarget(s.thenBody, key) || bindsTarget(s.elseBody, key) {
				return true
			}
		case stLoop:
			if bindsTarget(s.loopBody, key) {
				return true
			}
		case stSwitch:
			for _, cse := range s.cases {
				if bindsTarget(cse, key) {
					return true
				}
			}
		case stLabel:
		case stTry:
			if bindsTarget(s.tryBody, key) {
				return true
			}
			for _, h := range s.handlers {
				if bindsTarget(h, key) {
					return true
				}
			}
		}
	}
	return false
}

// `y = x;  // @move` (also into a member, also in an initializer): the target holds the object
// from here and the name `x` is given up — using, releasing or moving it again is an error,
// although the object is still alive under its new name.
func (ctx *fnCtx) declaredMove(value clang.CXCursor, targetName string, targetKey string, line int, outp *[]*stmt) {
	if !slices.Contains(ctx.moveLines, line) {
		return
	}
	v := unwrap(value)
	if clang.Clang_getCursorKind(v) == clang.CkDeclRefExpr && len(targetKey) > 0 && clang.ReferencedUsr(v) != targetKey && ctx.tracked[clang.ReferencedUsr(v)] {
		incl(&ctx.prog.declaredMoves, line)
		*outp = append(*outp, emit(ikRaiiMove, line, clang.Spelling(v), targetName, 0, clang.ReferencedUsr(v), targetKey, 0, "", 0))
	}
}

// `c ? malloc(n) : other`: does the condition decide whether something is allocated?
func (ctx *fnCtx) choosesAllocation(e clang.CXCursor) (result bool) {
	v := unwrap(e)
	if clang.Clang_getCursorKind(v) != clang.CkConditionalOperator {
		return false
	}
	parts := collectChildren(v)
	if len(parts) != 3 {
		return false
	}
	for _, arm := range parts[1 : 2+1] {
		if ctx.ownedResult(arm).owned || ctx.choosesAllocation(arm) {
			return true
		}
	}
	return result
}

// Lower an assignment, then make sure the target's OLD identity does not survive it.
// Every binding form in lowerAssignInner recognises one RHS shape and returns; an RHS
// none of them recognised (a read out of an untracked field, an uncontracted call's
// result, an arbitrary expression) used to emit nothing at all for the target, which
// silently left a tracked handle naming a resource it no longer points at. See ikRebind.
func (ctx *fnCtx) lowerAssign(targetName string, targetKey string, value clang.CXCursor, line int, outp *[]*stmt) {
	if ctx.choosesAllocation(value) {
		// `p = c ? malloc(n) : NULL;` is `if (c) p = malloc(n); else p = NULL;`
		parts := collectChildren(unwrap(value))
		ctx.scanDerefs(parts[0], outp)
		ctx.lowerExprCalls(parts[0], outp)
		s := &stmt{line: line, kind: stIf}
		ctx.parseNullCond(parts[0], s)
		ctx.parsePredCond(parts[0], s)
		put(&ctx.tracked, targetKey, true)
		ctx.lowerAssign(targetName, targetKey, parts[1], line, &s.thenBody)
		ctx.lowerAssign(targetName, targetKey, parts[2], line, &s.elseBody)
		*outp = append(*outp, s)
		return
	}
	wasTracked := ctx.tracked[targetKey]
	ctx.valueReadsOutsideCalls(value, outp)
	before := len(*outp)
	ctx.lowerAssignInner(targetName, targetKey, value, line, outp)
	ctx.declaredMove(value, targetName, targetKey, line, outp)
	if wasTracked && !bindsTarget((*outp)[before:], targetKey) {
		*outp = append(*outp, emit(ikRebind, line, targetName, "", 0, targetKey, "", 0, "", 0))
	}
}

// `tracked` deliberately stays true: it decides which INSTRUCTIONS are emitted for later
// mentions of the handle (a release, a return, a copy), and those must keep being emitted —
// what the handle names is the engine's question now, and it answers it per path. Clearing
// it here dropped the operand from a later `return blob`, and the resource the returned
// handle carries out looked abandoned.
func (ctx *fnCtx) argContract(callee string, pos int) tHasInstrAccessor {
	// The declared callsite effect (@frees->ikFree, @moves->ikMove) on argument
	// `pos` of `callee`, if any. Generic over every registered arg contract. `accessor`
	// names what the callee acts on: "" = the arg, "*" = its pointee, else a field name.
	for _, el1_ := range get(ctx.argContracts, callee, []tIdxInstrAccessor{}) {
		idx := el1_.idx
		instr := el1_.instr
		accessor := el1_.accessor
		if idx == pos {
			return tHasInstrAccessor{true, instr, accessor}
		}
	}
	return tHasInstrAccessor{false, ikUse, ""}
}

// The callsite effect on argument `pos` of a call THROUGH a function pointer: resolved via the
// pointer's declared `@calls(f, g, ...)` target set — the contract every target agrees on.
// Targets that disagree (or an undeclared pointer) give no contract: the argument crosses an
// uncontracted boundary (default-red), never the most convenient target's contract.
func (ctx *fnCtx) indirectArgContract(fnptrUsr string, pos int) (result tHasInstrAccessor) {
	targets := ctx.trustedTargets(fnptrUsr)
	if len(targets) == 0 {
		return tHasInstrAccessor{false, ikUse, ""}
	}
	first := true
	for _, t := range sortedKeys(targets) {
		c := ctx.argContract(t, pos)
		if first {
			result = c
			first = false
		} else if c != (result) {
			return tHasInstrAccessor{false, ikUse, ""}
		}
	}
	return result
}

func (ctx *fnCtx) argContractOf(callee string, pos int, instr instrKind) tHasAccessor {
	// The declared contract of ONE kind on argument `pos` (a parameter can carry several:
	// `@owns(p)` + `@frees(p)` — a source that allocates into the out-parameter and frees it
	// again before returning hands the caller a DANGLING pointer).
	for _, el1_ := range get(ctx.argContracts, callee, []tIdxInstrAccessor{}) {
		idx := el1_.idx
		i := el1_.instr
		accessor := el1_.accessor
		if idx == pos && i == instr {
			return tHasAccessor{true, accessor}
		}
	}
	return tHasAccessor{false, ""}
}

// Every ACCESSOR contract on argument `pos` beyond the one `argContract` will return. One
// parameter legitimately carries several — a destructor declares `@frees(n)` for the node and
// `@frees(n.name)` / `@frees(n.next)` for what it owns — and the ladder below applies exactly
// one, so the rest were silently dropped: the caller's field kept its obligation and read as a
// leak at the very call that releases it. Returns the others so they can be applied too, and
// deliberately excludes the one the ladder already handles so nothing is emitted twice.
func (ctx *fnCtx) extraAccessorContracts(callee string, pos int) (result []tInstrAccessor) {
	first := ctx.argContract(callee, pos)
	skipped := false
	for _, el1_ := range get(ctx.argContracts, callee, []tIdxInstrAccessor{}) {
		idx := el1_.idx
		instr := el1_.instr
		accessor := el1_.accessor
		if idx != pos || len(accessor) == 0 {
			continue
		}
		if !skipped && first.has && first.instr == instr && first.accessor == accessor {
			// this is the one the ladder applies
			skipped = true
			continue
		}
		result = append(result, tInstrAccessor{instr, accessor})
	}
	return result
}

func (ctx *fnCtx) calleeParamName(callee string, pos int) string {
	// The name of parameter `pos` of `callee`, from any recorded signature (proto
	// or definition). Used to say WHICH parameter lacks an ownership contract in an
	// UNCONTRACTED_ESCAPE message. Empty if the signature / position is unknown.
	for _, fn := range ctx.funcSigs {
		if (fn.name == callee || fn.qual == callee) && pos < len(fn.params) {
			return fn.params[pos].name
		}
	}
	return ""
}

// The other way a pointer outlives a call: the body hands it to a function that keeps it.
// A pointer the function may not keep (`ctx.curKept`) may be passed only where the receiving
// parameter is declared not to keep it either — `@borrows` or `@unique`, each verified in
// that function's own body, so the promise holds however many calls deep the pointer goes —
// or to a function known to release or only read it. Anything else is reported at the call.
func (ctx *fnCtx) keptPassedOn(body clang.CXCursor, outp *[]*stmt) {
	if len(ctx.curKept) == 0 {
		return
	}
	var walk func(ctx *fnCtx, n clang.CXCursor, outp *[]*stmt)
	walk = func(ctx *fnCtx, n clang.CXCursor, outp *[]*stmt) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkLambdaExpr {
			return
		}
		if k == clang.CkCallExpr {
			decl := clang.Clang_getCursorReferenced(n)
			ind := indirectFnptr(n)
			callee := ctx.effectiveCallee(n)
			if clang.Clang_getCursorKind(decl) == clang.CkCXXMethod {
				q := clang.Spelling(clang.Clang_getCursorSemanticParent(decl)) + "::" + clang.Spelling(n)
				if has(ctx.argContracts, q) || has(ctx.uniqueParams, q) {
					callee = q
				}
			}
			for ai := range int(clang.Clang_Cursor_getNumArguments(n)) {
				arg := clang.Clang_Cursor_getArgument(n, uint32(ai))
				if !(canonicalPointer(arg) || clang.IsArrayType(unwrap(arg))) {
					continue
				}
				r := ctx.ptrRoot2(arg)
				if r.kind != 'P' || !has(ctx.curKept, r.key) {
					continue
				}
				kept := ctx.curKept[r.key]
				var ci tHasInstrAccessor
				if ind.isIndirect {
					ci = ctx.indirectArgContract(ind.usr, ai)
				} else {
					ci = ctx.argContract(callee, ai)
				}
				// 1: nothing declared; 2: declared to take it
				how := 1
				if ci.has && slices.Contains([]instrKind{ikMove, ikAdopt}, ci.instr) {
					// reported as BORROW_MOVED
					if kept.borrow {
						continue
					}
					how = 2
				} else if ci.has {
					// borrows it, or releases it
					continue
				} else if !ind.isIndirect {
					if has(knownBorrowFns, callee) || has(ctx.deallocators, callee) {
						continue
					}
					if ai < int(clang.Clang_Cursor_getNumArguments(decl)) && slices.Contains(get(ctx.uniqueParams, callee, []string{}), clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(ai)))) {
						continue
					}
				}
				var t2_ string
				if ind.isIndirect {
					t2_ = ""
				} else {
					t2_ = ctx.calleeParamName(callee, ai)
				}
				var t3_ int
				if kept.borrow {
					t3_ = 1
				} else {
					t3_ = 0
				}
				var t4_ string
				if ind.isIndirect {
					t4_ = ind.disp
				} else {
					t4_ = callee
				}
				*outp = append(*outp, emit(ikUniqueEscape, clang.StartLine(arg), r.disp, kept.param, how, "", t2_, t3_, t4_, 0))
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ctx, ch, outp)
		}
	}
	walk(ctx, body, outp)
}

// --- references into storage another object manages (`@refcheck`) ---------------------------
type refPath struct {
	// A storage location, or the region a pointer points into, written as a root variable and
	// the steps that lead from it: `*` through a pointer, `.name` a member, `.#` the storage a
	// class object manages (what its methods hand out pointers, references and iterators into).
	ok     bool
	root   string
	disp   string
	global bool
	// the root is not an automatic local or a parameter of this function
	steps []string
}

const refSep = "\x1f"

var cxxCastKinds = []int32{124, 125, 126, 127, 128}

// static / dynamic / reinterpret / const / functional
var refMethodKinds = []int{clang.CkCXXMethod, 26}

// a member function, a conversion function
var refOwners = []string{"vector", "deque", "basic_string", "list", "forward_list", "map", "multimap", "set", "multiset", "unordered_map", "unordered_multimap", "unordered_set", "unordered_multiset", "unique_ptr", "shared_ptr", "optional", "any", "variant", "function", "queue", "stack", "priority_queue"}
