package cfront

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// File-scope variable NAME -> USR, so `@frees(g)` naming a global rather than a parameter can
// be resolved to the object it names.
//
// "File scope" includes what a `namespace` or an `extern "C"` block encloses: those are
// containers, not scopes that hide a name from the file's annotations. Walking only the
// translation unit's immediate children found C's globals and none of C++'s — every Juliet
// testcase wraps its globals in a namespace — so a `@frees(g)` contract on a sink that
// releases through a module global bound to nothing, and the release went unseen at every
// caller. Function bodies are NOT descended into: a local is not a file-scope name.
func collectFileScopeVars(tu clang.CXTranslationUnit) (result map[string]string) {
	result = map[string]string{}
	gv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		switch clang.Clang_getCursorKind(c) {
		case clang.CkVarDecl:
			put(client.(*map[string]string), clang.Spelling(c), clang.Usr(c))
			return clang.CvrContinue
		case clang.CkNamespace, clang.CkLinkageSpec, clang.CkUnexposedDecl:
			return clang.CvrRecurse
		default:
			return clang.CvrContinue
		}
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(tu), gv, &result)
	return result
}

// Generic binding pass for every registered ownership contract. For each raw
// annotation site, find the function it documents — the nearest declaration at
// or below it within a 2-line window, in the same file — then populate the
// resolved stores by the keyword's registered category:
// * arg / body contracts (`@frees`/`@moves`/`@borrows`) match the annotation's
// param name to a parameter index of that function.
// * return contracts (`@owns`/`@arena_alloc`) and func flags (`@must_use`)
// bind to the function itself (no param).
// This single pass replaces the per-annotation resolve procs; a new contract is
// a one-line registration (see registry.go) with no edit here.
// The binding itself lives in `applyContract`, shared with the by-NAME form
// (`@contract F { … }`, resolveNamedContracts) so the two cannot drift.
func (ctx *fnCtx) resolveContracts() {
	globalUsr := collectFileScopeVars(ctx.tu)
	for _, kw := range sortedKeys(ctx.rawAnn) {
		sites := ctx.rawAnn[kw]
		fl := lookupFuncFlag(kw)
		for _, site := range sites {
			if fl.has && fl.name == "nothrow" && len(site.param) > 0 {
				// `@nothrow(name)`: vouch by name, no binding
				incl(&ctx.nothrowFuncs, strip(site.param))
				continue
			}
			if fl.has && fl.name == "longjmps" && len(site.param) > 0 {
				// `@longjmps(name)`: declare by name, no binding
				incl(&ctx.longjmpFuncs, strip(site.param))
				continue
			}
			bestLine := maxInt
			best := -1
			for i, fn := range ctx.funcSigs {
				if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine {
					bestLine = fn.line
					best = i
				}
			}
			if best < 0 {
				continue
			}
			ctx.applyContract(ctx.funcSigs[best], kw, site.param, globalUsr, false)
		}
	}
}

// Bind every `@contract <Fn> { … }` to the signatures of that name. The by-NAME form exists
// because the inline annotations have to sit above a declaration, and a project koichiro may not
// edit offers nowhere to put one; this form lives in a comment-only overlay header instead.
// It goes through exactly the same binding as the inline form — including the BODY obligation,
// so a `frees:` contract on a function whose body is in this translation unit is still
// verified against it (CONTRACT_NOT_HONORED if it does not free). Not a suppression switch.
//
// A name this translation unit never declares is silently skipped: one overlay covers a whole
// project, and most of it is irrelevant to any single file. A name it DOES declare, with a
// parameter the signature does not have, is an advisory — the boundary it was meant to clear
// simply stays RED, which is the safe direction, and the advisory says why.
//
// The name is matched against every signature that carries it, so a C++ OVERLOAD SET all
// takes the same contract (`Class::method` selects a member function, but not one overload of
// it). Where that is wrong, the inline form still binds to one declaration.
func (ctx *fnCtx) resolveNamedContracts() {
	if len(ctx.namedContracts) == 0 {
		return
	}
	globalUsr := collectFileScopeVars(ctx.tu)
	for _, nc := range ctx.namedContracts {
		if nc.kw == "@nothrow" && len(nc.param) == 0 {
			// vouch by name; no signature needed
			incl(&ctx.nothrowFuncs, nc.fn)
			continue
		}
		// bound in resolveRefs
		if slices.Contains([]string{"@invalidates", "@preserves", "@returns_into"}, nc.kw) {
			continue
		}
		if nc.kw == "@longjmps" {
			// a library function, declared by name
			incl(&ctx.longjmpFuncs, nc.fn)
			// `longjmps: <jmp_buf>`
			if len(nc.param) > 0 {
				put(&ctx.longjmpTargets, nc.fn, nc.param)
			}
			continue
		}
		sawFn := false
		matched := false
		for _, fn := range ctx.funcSigs {
			if fn.name != nc.fn && fn.qual != nc.fn {
				continue
			}
			sawFn = true
			if ctx.applyContract(fn, nc.kw, nc.param, globalUsr, true) {
				matched = true
			}
		}
		if sawFn && len(nc.param) > 0 && !matched {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: 0, code: "CONTRACT_UNBOUND", msg: "`@contract " + nc.fn + "` names '" + nc.param + "', but '" + nc.fn + "' has no such parameter here — the contract is not applied, so the boundary it " + "was meant to declare stays uncontracted. Check the parameter name against the " + "declaration koichiro sees."})
		}
	}
}

// Bind what other files of the run declare about functions this one has only a prototype of.
// The contracts are the other file's: they are not recorded as declared here.
func (ctx *fnCtx) bindSharedContracts() {
	defined := set[string]{}
	// the key contracts are stored under -> USRs
	named := map[string]set[string]{}
	for _, fn := range ctx.funcSigs {
		if fn.hasBody || fn.isStatic {
			incl(&defined, fn.usr)
		}
		var t1_ string
		if len(fn.qual) > 0 {
			t1_ = fn.qual
		} else {
			t1_ = fn.name
		}
		k2_ := t1_
		v3_ := named[k2_]
		incl(&v3_, fn.usr)
		put(&named, k2_, v3_)
	}
	for _, fn := range ctx.funcSigs {
		if len(fn.usr) > 0 && !has(defined, fn.usr) {
			incl(&ctx.prog.prototypes, fn.usr)
		}
	}
	if isEmpty(ctx.shared) {
		return
	}
	found := []resource{}
	for _, k4_ := range sortedKeys(ctx.prog.resources) {
		x := ctx.prog.resources[k4_]
		found = append(found, cloneResource(x))
	}
	missing := missingIn(ctx.shared, ctx.prog.contracts, found, ctx.prog.prototypes)
	declaredHere := cloneScontractDecl(ctx.prog.contracts)
	globals := map[string]string{}
	for _, c := range missing.contracts {
		// an asm label can give one function several names
		bound := set[string]{}
		for _, fn := range ctx.funcSigs {
			// contracts are stored by name: with overloads in view, one of them cannot be singled out
			if fn.usr != c.symbol || len(named[func() string {
				if len(fn.qual) > 0 {
					return fn.qual
				} else {
					return fn.name
				}
			}()]) != 1 {
				continue
			}
			if !containsOrIncl(&bound, fn.name) {
				ctx.applyContract(fn, c.effect, c.at, globals, false)
			}
		}
	}
	ctx.prog.contracts = cloneScontractDecl(declaredHere)
	for _, f := range sortedKeys(missing.deepFrees) {
		incl(&ctx.prog.deepFrees, f)
	}
	for _, r := range missing.families {
		r2 := cloneResource(r)
		for has(ctx.prog.resources, r2.name) {
			r2.name += "'"
		}
		put(&ctx.prog.resources, r2.name, cloneResource(r2))
		if len(r2.linkId) > 0 {
			incl(&ctx.linkFields, r2.linkId)
		}
		for _, f := range slices.Concat(r2.allocIds, r2.reallocIds) {
			put(&ctx.customAllocRes, f, r2.name)
		}
		for _, f := range r2.reallocIds {
			incl(&ctx.customRealloc, f)
		}
		for _, f := range r2.freeIds {
			incl(&ctx.deallocators, f)
		}
		for _, f := range r2.nullingFreeIds {
			incl(&ctx.freeReturnsNull, f)
		}
	}
}

func (ctx *fnCtx) definedAfterMove(t0 clang.CXType) bool {
	// Is an object of this type in a state the language or a checked declaration defines once
	// it has been moved from? A scalar, a pointer or plain old data keeps its value; a
	// `unique_ptr` / `shared_ptr` is empty by the standard; a class declared `@valid_after_move`
	// says so itself. Any other class is left "valid but unspecified".
	t := clang.Clang_getCanonicalType(t0)
	for {
		el := clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(t))
		// not an array
		if el.Kind == 0 {
			break
		}
		t = el
	}
	// 105: a record (class / struct)
	if t.Kind != 105 {
		return true
	}
	if clang.Clang_isPODType(t) != 0 {
		return true
	}
	name := raiiBaseName(clang.Clang_getTypeSpelling(t))
	return (name == "unique_ptr" || name == "shared_ptr") || has(ctx.validAfterMoveTypes, name)
}

func sourceField(e clang.CXCursor, param string) tHasField {
	// `other.f` / `other->f` for the move operation's source parameter `other`.
	u := unwrap(e)
	if clang.Clang_getCursorKind(u) == clang.CkMemberRefExpr {
		kids := collectChildren(u)
		if len(kids) >= 1 && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkDeclRefExpr && clang.ReferencedUsr(unwrap(kids[0])) == param {
			return tHasField{true, clang.Clang_getCursorReferenced(u)}
		}
	}
	return tHasField{false, u}
}

func (ctx *fnCtx) moveLeavesDefined(cls clang.CXCursor, op clang.CXCursor) string {
	// Does this move constructor / move assignment leave its source in a defined state? ""
	// when it does, else the reason it cannot be established. Established means: no field
	// whose type is unspecified after a move is moved from without being assigned again (at
	// the top level of the body, after the move), and the source is never handed on whole or
	// by a reference something else could move through.
	fieldsUndefined := func(ctx *fnCtx, cls clang.CXCursor) string {

		for _, ch := range collectChildren(cls) {
			if clang.Clang_getCursorKind(ch) == clang.CkCXXBaseSpecifier && !ctx.definedAfterMove(clang.Clang_getCursorType(ch)) {
				return "its base class '" + clang.Spelling(ch) + "' is unspecified after a move"
			}
			if clang.Clang_getCursorKind(ch) == clang.CkFieldDecl && !ctx.definedAfterMove(clang.Clang_getCursorType(ch)) {
				return "member '" + clang.Spelling(ch) + "' is of a type that is unspecified after a move"
			}
		}
		return ""
	}
	if clang.Clang_CXXMethod_isDefaulted(op) != 0 {
		why := fieldsUndefined(ctx, cls)
		if len(why) > 0 {
			return "the defaulted move moves each member, and " + why
		} else {
			return ""
		}
	}
	def := clang.Clang_getCursorDefinition(op)
	if clang.IsNull(def) {
		return "its body is not in the analysed sources"
	}
	parts := collectChildren(def)
	param := ""
	for _, ch := range parts {
		if clang.Clang_getCursorKind(ch) == clang.CkParmDecl {
			param = clang.Usr(ch)
		}
	}
	if len(parts) == 0 || clang.Clang_getCursorKind(parts[len(parts)-1]) != clang.CkCompoundStmt || len(param) == 0 {
		return "its body is not in the analysed sources"
	}
	// moved-from members, in source order
	var pending []string
	why := ""
	isStd := func(c clang.CXCursor) bool {

		return strings.Contains(clang.ReferencedUsr(c), "@N@std@")
	}
	var scan func(ctx *fnCtx, c clang.CXCursor, top bool, param string, pending *[]string, why *string)
	scan = func(ctx *fnCtx, c clang.CXCursor, top bool, param string, pending *[]string, why *string) {

		e := unwrap(c)
		k := clang.Clang_getCursorKind(e)
		if k == clang.CkDeclRefExpr && clang.ReferencedUsr(e) == param {
			if len(*why) == 0 {
				*why = "it hands the source object on whole"
			}
			return
		}
		// a member, read in place
		if k == clang.CkMemberRefExpr && sourceField(e, param).has {
			return
		}
		if k == clang.CkCallExpr {
			kids := collectChildren(e)
			name := clang.Spelling(e)
			if name == "move" && isStd(e) && clang.Clang_Cursor_getNumArguments(e) == 1 && len(kids) >= 2 {
				sf := sourceField(kids[1], param)
				if sf.has {
					if !ctx.definedAfterMove(clang.Clang_getCursorType(sf.field)) && !slices.Contains(*pending, clang.Spelling(sf.field)) {
						*pending = append(*pending, clang.Spelling(sf.field))
					}
					return
				}
			}
			if name == "swap" && isStd(e) {
				// the member takes the value the other operand held: a value, not a moved-from state
				for _, kid := range kids {
					if !sourceField(kid, param).has {
						scan(ctx, kid, false, param, pending, why)
					}
				}
				return
			}
			// `other.f = v`, and for the standard library's classes `other.f.clear()` and the like
			if len(kids) >= 1 {
				target := sourceField(kids[0], param)
				if !target.has && clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkMemberRefExpr {
					inner := collectChildren(unwrap(kids[0]))
					if len(inner) >= 1 {
						target = sourceField(inner[0], param)
					}
				}
				if target.has && (name == "operator=" || has(movedValueResets, name) && isStd(e)) {
					if top {
						at := slices.Index(*pending, clang.Spelling(target.field))
						if at >= 0 {
							*pending = slices.Delete(*pending, at, at+1)
						}
					}
					for i, end_ := 1, len(kids); i < end_; i++ {
						scan(ctx, kids[i], false, param, pending, why)
					}
					return
				}
			}
			// a member handed to something that takes it by a reference it could move through
			decl := clang.Clang_getCursorReferenced(e)
			na := int(clang.Clang_Cursor_getNumArguments(e))
			for i := range na {
				sf := sourceField(clang.Clang_Cursor_getArgument(e, uint32(i)), param)
				if !sf.has || ctx.definedAfterMove(clang.Clang_getCursorType(sf.field)) {
					continue
				}
				pt := clang.Clang_getCursorType(clang.Clang_Cursor_getArgument(decl, uint32(i)))
				spelled := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(pt))
				if slices.Contains([]int32{int32(103), int32(104)}, pt.Kind) && !strings.HasPrefix(spelled, "const ") {
					if len(*why) == 0 {
						*why = "it hands member '" + clang.Spelling(sf.field) + "' to '" + name + "' by a reference that could move from it"
					}
				}
			}
		}
		if k == clang.CkBinaryOperator && top {
			// `other.f = v` on a scalar or pointer member: a plain assignment
			kids := collectChildren(e)
			if len(kids) == 2 && sourceField(kids[0], param).has {
				scan(ctx, kids[1], false, param, pending, why)
				return
			}
		}
		for _, ch := range collectChildren(e) {
			scan(ctx, ch, false, param, pending, why)
		}
	}
	for i, part_ := range parts {
		if clang.Clang_getCursorKind(part_) == clang.CkParmDecl {
			continue
		}
		if i == len(parts)-1 {
			for _, st := range collectChildren(part_) {
				scan(ctx, st, true, param, &pending, &why)
			}
		} else {
			scan(ctx, part_, false, param, &pending, &why)
		}
	}
	if len(why) > 0 {
		return why
	}
	if len(pending) > 0 {
		return "it moves from member '" + pending[0] + "' and does not assign it again afterwards"
	}
	return ""
}

func (ctx *fnCtx) validAfterMoveReason(cls clang.CXCursor) string {
	// Why a class declared `@valid_after_move` cannot be shown to be so; "" when it can. Every
	// move operation the class has must leave its source defined. A class that declares none
	// is moved member by member (or copied), so each member's own type must be defined.
	found := false
	for _, ch := range collectChildren(cls) {
		k := clang.Clang_getCursorKind(ch)
		if k != clang.CkConstructor && !(k == clang.CkCXXMethod && clang.Spelling(ch) == "operator=") {
			continue
		}
		var params []clang.CXCursor
		for _, pc := range collectChildren(ch) {
			if clang.Clang_getCursorKind(pc) == clang.CkParmDecl {
				params = append(params, pc)
			}
		}
		if len(params) != 1 || clang.Clang_getCanonicalType(clang.Clang_getCursorType(params[0])).Kind != 104 {
			// 104: an rvalue reference
			continue
		}
		found = true
		why := ctx.moveLeavesDefined(cls, ch)
		if len(why) > 0 {
			var t1_ string
			if k == clang.CkConstructor {
				t1_ = "its move constructor"
			} else {
				t1_ = "its move assignment"
			}
			return t1_ + " does not establish it: " + why
		}
	}
	if !found {
		for _, ch := range collectChildren(cls) {
			k := clang.Clang_getCursorKind(ch)
			if (int(k) == clang.CkCXXBaseSpecifier || int(k) == clang.CkFieldDecl) && !ctx.definedAfterMove(clang.Clang_getCursorType(ch)) {
				return "it declares no move operation, so its members are moved one by one, and '" + clang.Spelling(ch) + "' is of a type that is unspecified after a move"
			}
		}
	}
	return ""
}

// Bind each `@raii` marker to the class / struct / union / class template declared at or
// below it (nearest, within annBindWindow, same file): instances of that type OWN a resource
// their destructor releases at scope exit (unique_ptr / KIR's kir_owned_scalar). This is a
// DECLARED contract about the type — koichiro trusts the RAII release the class promises, it does
// not infer it from the class body. The bound bare class name feeds the local-decl lowering.
func (ctx *fnCtx) resolveRaiiTypes() {
	ctx.raiiTypes = set[string]{}
	ctx.structOwnerFields = map[string][]tNameCls{}
	// std::unique_ptr is a BUILT-IN owner — a fixed vocabulary item like malloc/free, not an
	// inference: its destructor releases, std::move transfers, .get()/.release() are the seam.
	incl(&ctx.raiiTypes, "unique_ptr")
	// std::shared_ptr likewise: the last handle's destructor releases, std::move transfers (the
	// source is empty — use-after-move), a COPY is a second live handle (not a move), .get() is
	// the borrow seam. The template arguments (a custom deleter) are not the owner's identity.
	incl(&ctx.raiiTypes, "shared_ptr")
	// A standard-library value some `std::move` names (see `collectMoveCandidates`).
	incl(&ctx.raiiTypes, movedValueType)
	// `@raii(Name)`: declared by name
	for _, n := range sortedKeys(ctx.raiiNames) {
		incl(&ctx.raiiTypes, n)
	}
	var decls []tFileLineNameCur
	rv := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		k := clang.Clang_getCursorKind(c)
		if k == clang.CkStructDecl || k == clang.CkClassDecl || k == clang.CkClassTemplate || k == clang.CkUnionDecl {
			*client.(*[]tFileLineNameCur) = append(*client.(*[]tFileLineNameCur), tFileLineNameCur{clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c), clang.Spelling(c), c})
			return clang.CvrContinue
		}
		if k == clang.CkNamespace || k == clang.CkLinkageSpec || k == clang.CkUnexposedDecl {
			return clang.CvrRecurse
		}
		return clang.CvrContinue
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), rv, &decls)
	for _, site := range ctx.raiiSites {
		bestLine := maxInt
		best := ""
		for _, d := range decls {
			if ctx.isBelow(d.file, d.line, site.file, site.line) && d.line < bestLine && len(d.name) > 0 {
				bestLine = d.line
				best = d.name
			}
		}
		if len(best) > 0 {
			incl(&ctx.raiiTypes, best)
		}
	}
	ctx.validAfterMoveTypes = maps.Clone(ctx.validAfterMoveNames)
	for _, site := range ctx.validAfterMoveSites {
		bestLine := maxInt
		best := ""
		for _, d := range decls {
			if ctx.isBelow(d.file, d.line, site.file, site.line) && d.line < bestLine && len(d.name) > 0 {
				bestLine = d.line
				best = d.name
			}
		}
		if len(best) > 0 {
			incl(&ctx.validAfterMoveTypes, best)
		}
	}
	// `@valid_after_move` is a claim about the class's move operations, and it is checked against
	// them. A class it cannot be shown for is followed like any other, with the reason given;
	// dropping one can undo another that relied on it, so repeat until nothing changes.
	dropped := true
	for dropped {
		dropped = false
		for _, d := range decls {
			if !has(ctx.validAfterMoveTypes, d.name) || clang.Clang_isCursorDefinition(d.cur) == 0 {
				continue
			}
			why := ctx.validAfterMoveReason(d.cur)
			if len(why) == 0 {
				continue
			}
			delete(ctx.validAfterMoveTypes, d.name)
			dropped = true
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: d.line, code: "VALID_AFTER_MOVE_NOT_ESTABLISHED", msg: "'" + d.name + "' is declared @valid_after_move, but " + why + " — a moved-from '" + d.name + "' is still treated as unspecified"})
		}
	}
	defined := set[string]{}
	for _, d := range decls {
		if clang.Clang_isCursorDefinition(d.cur) != 0 {
			incl(&defined, d.name)
		}
	}
	var declared_ []string
	for _, name := range sortedKeys(ctx.validAfterMoveTypes) {
		declared_ = append(declared_, name)
	}
	for _, name := range declared_ {
		if has(defined, name) {
			continue
		}
		delete(ctx.validAfterMoveTypes, name)
		ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: 0, code: "VALID_AFTER_MOVE_NOT_ESTABLISHED", msg: "'" + name + "' is declared @valid_after_move, but no definition of the class is " + "in the analysed sources — a moved-from '" + name + "' is still treated as unspecified"})
	}
	// Owner FIELDS: a struct / class whose fields include an owner type (an `@raii` class or the
	// built-in unique_ptr) HOLDS those owners — a local / parameter of that struct carries one RAII
	// origin per owner field, all released by the struct's destructor. One level deep.
	for _, d := range decls {
		if len(d.name) == 0 {
			continue
		}
		for _, ch := range collectChildren(d.cur) {
			if clang.Clang_getCursorKind(ch) != clang.CkFieldDecl {
				continue
			}
			ft := ctx.ownerTypeName(ch).name
			if has(ctx.raiiTypes, ft) {
				k1_ := d.name
				v2_ := ctx.structOwnerFields[k1_]
				v2_ = append(v2_, tNameCls{clang.Spelling(ch), ft})
				put(&ctx.structOwnerFields, k1_, v2_)
			}
		}
	}
}

func (ctx *fnCtx) collectBlocks() []tFileFirstLast {
	// Every statement inside a function body that a `@koichiro` marker can cover: a compound
	// statement and the control-flow statements that own one. Their line ranges are what
	// block-level adoption is expressed in.
	// a closure cannot capture `var ctx`
	var found []tFileFirstLast
	var walk func(n clang.CXCursor)
	walk = func(n clang.CXCursor) {

		k := clang.Clang_getCursorKind(n)
		if int(k) == clang.CkCompoundStmt || int(k) == clang.CkIfStmt || int(k) == clang.CkForStmt || int(k) == clang.CkWhileStmt || int(k) == clang.CkDoStmt || int(k) == clang.CkSwitchStmt || int(k) == clang.CkCXXForRangeStmt || int(k) == clang.CkCXXTryStmt {
			f := clang.FileOf(clang.Clang_getCursorLocation(n))
			if len(f) > 0 {
				found = append(found, tFileFirstLast{f, clang.StartLine(n), clang.EndLine(n)})
			}
		}
		for _, ch := range collectChildren(n) {
			walk(ch)
		}
	}
	for _, top := range collectChildren(clang.Clang_getTranslationUnitCursor(ctx.tu)) {
		walk(top)
	}
	return found
}

// Bind each `@koichiro` opt-in marker to what it covers, at the granularity it was written at:
// * the nearest FUNCTION at/below it within a 2-line window — function-level opt-in;
// * failing that, the nearest STATEMENT at/below it in the same window — BLOCK-level
// opt-in, for adopting one part of a function too large to clean up at once. The
// findings inside that line range are kept while the rest of the function stays
// neutral, and the function does NOT count as adopted: the coverage numbers must not
// claim a function is under discipline when only a block of it is.
// * failing both (a marker at the top of a file), file-level: every function in the TU.
func (ctx *fnCtx) resolveKoichiroCoverage() {
	ctx.prog.coveredFuncs = set[string]{}
	blocks := ctx.collectBlocks()
	for _, site := range ctx.koichiroSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				// hasBody: a bare PROTOTYPE is not a coverage
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			// target - binding to it
			incl(&ctx.prog.coveredFuncs, ctx.funcSigs[best].name)
			continue
		}
		blkLine := maxInt
		blk := -1
		for i, b := range blocks {
			if b.file != site.file || b.first < site.line {
				continue
			}
			if b.first > site.line+annBindWindow {
				continue
			}
			// the NEAREST block below the marker, and the widest one starting on that line (an
			// `if` and its body start together; the marker means the whole statement)
			if b.first < blkLine || b.first == blkLine && blk >= 0 && b.last > blocks[blk].last {
				blkLine = b.first
				blk = i
			}
		}
		if blk >= 0 {
			ctx.prog.coveredBlocks = append(ctx.prog.coveredBlocks, blocks[blk])
		} else {
			// file-level marker (no function or block just below)
			ctx.prog.allCovered = true
		}
	}
}

// Bind each `@spatial` opt-in marker to the function it covers, exactly like
// resolveKoichiroCoverage but for the independent bounds axis.
func (ctx *fnCtx) resolveSpatialCoverage() {
	ctx.prog.spatialFuncs = set[string]{}
	for _, site := range ctx.spatialSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			incl(&ctx.prog.spatialFuncs, ctx.funcSigs[best].name)
		} else {
			// file-level marker
			ctx.prog.spatialAll = true
		}
	}
}

func resolveFieldPathExpr(byName map[string]string, expr string) tOkKeyDisp {
	// TYPE-CONFUSION: resolve a `@variant` operand — a possibly-NESTED field path `n->u.i`
	// (keyed `<n-USR>::u.i`), a one-level `n->tag`, or a bare name — matching deepMemberKey.
	arrow := strings.Index(expr, "->")
	if arrow >= 0 {
		baseN := strip(expr[:arrow])
		// `u.i` / `tag`
		path := strip(expr[arrow+2:])
		if !has(byName, baseN) || len(path) == 0 {
			return tOkKeyDisp{false, "", ""}
		}
		return tOkKeyDisp{true, byName[baseN] + "::" + path, expr}
	} else {
		if !has(byName, expr) {
			return tOkKeyDisp{false, "", ""}
		}
		return tOkKeyDisp{true, byName[expr], expr}
	}
}

func resolveInvLValue(byName map[string]string, expr string) tOkKeyDisp {
	// Resolve an `@invariant` / `@counted_by` / `@guarded_by` operand — a one-level field path
	if strings.Contains(expr, "->") {
		// `base->field` (keyed `<base-USR>::field`, the same key its writes / a bound on it use) or
		// a bare parameter name — to its identity key + display. ok=false for anything else.
		parts := strings.Split(expr, "->")
		if len(parts) != 2 {
			return tOkKeyDisp{false, "", ""}
		}
		baseN := strip(parts[0])
		fld := strip(parts[1])
		if !has(byName, baseN) {
			return tOkKeyDisp{false, "", ""}
		}
		return tOkKeyDisp{true, byName[baseN] + "::" + fld, expr}
	} else {
		if !has(byName, expr) {
			return tOkKeyDisp{false, "", ""}
		}
		return tOkKeyDisp{true, byName[expr], expr}
	}
}

// Bind each `@threadsafe` opt-in marker to the function it covers (the lock-discipline
// axis), exactly like resolveSpatialCoverage.
func (ctx *fnCtx) resolveThreadsafeCoverage() {
	ctx.prog.concurrentFuncs = set[string]{}
	for _, site := range ctx.concurrentSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			incl(&ctx.prog.concurrentFuncs, ctx.funcSigs[best].name)
		} else {
			// file-level marker
			ctx.prog.concurrentAll = true
		}
	}
}

// Bind each `@initcheck` opt-in marker to the function it covers (definite-assignment axis),
// exactly like resolveSpatialCoverage.
func (ctx *fnCtx) resolveInitCoverage() {
	ctx.prog.initFuncs = set[string]{}
	for _, site := range ctx.initSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			incl(&ctx.prog.initFuncs, ctx.funcSigs[best].name)
		} else {
			// file-level marker
			ctx.prog.initAll = true
		}
	}
}

// Bind each `@typecheck` opt-in marker to the function it covers (type-confusion axis).
func (ctx *fnCtx) resolveTypecheckCoverage() {
	ctx.prog.typecheckFuncs = set[string]{}
	for _, site := range ctx.typecheckSites {
		bestLine := maxInt
		best := -1
		for i, fn := range ctx.funcSigs {
			if ctx.isBelow(fn.file, fn.line, site.file, site.line) && fn.line < bestLine && fn.hasBody {
				bestLine = fn.line
				best = i
			}
		}
		if best >= 0 {
			incl(&ctx.prog.typecheckFuncs, ctx.funcSigs[best].name)
		} else {
			// file-level marker
			ctx.prog.typecheckAll = true
		}
	}
}

func (ctx *fnCtx) siteFuncName(file string, line int) string {
	// The name of the function an annotation at (file, line) binds to: the nearest function
	// decl below it within the bind window, in the SAME file (a header prototype OR a same-file
	// definition). Operands are resolved later against the DEFINING function's params, so a
	// header-declared contract binds to its implementation in another TU by NAME (cross-file).
	bestLine := maxInt
	best := -1
	for i, fn := range ctx.funcSigs {
		if ctx.isBelow(fn.file, fn.line, file, line) && fn.line < bestLine {
			bestLine = fn.line
			best = i
		}
	}
	if best >= 0 {
		return ctx.funcSigs[best].name
	} else {
		return ""
	}
}

// Bind each `@guarded_by(field: lock)` to the function below it by NAME and STORE the raw
// operand exprs; fnVisitor resolves them to keys against the defining function's params, so
// the contract binds to the implementation even in another file (cross-file).
func (ctx *fnCtx) resolveGuardedBy() {
	ctx.guardedBy = map[string][]tFieldExprLockExpr{}
	for _, site := range ctx.guardedBySites {
		fn := ctx.siteFuncName(site.file, site.line)
		if len(fn) == 0 {
			continue
		}
		kv := strings.Split(site.spec, ":")
		if len(kv) != 2 {
			continue
		}
		v1_ := ctx.guardedBy[fn]
		v1_ = append(v1_, tFieldExprLockExpr{strip(kv[0]), strip(kv[1])})
		put(&ctx.guardedBy, fn, v1_)
	}
}

// A `@confined` variable is used by one thread. Which threads can use it follows from the calls:
// a function runs on the thread that calls it, and a function a thread is started with, or whose
// address is taken, is the beginning of another one.
func (ctx *fnCtx) checkConfinedVars() {
	ctx.confinedBad = map[string]string{}
	if len(ctx.confined) == 0 {
		return
	}
	// caller -> called
	calls_ := map[string]set[string]{}
	// variable -> functions
	uses := map[string]set[string]{}
	// entry -> how many threads (2 = many)
	starts := map[string]int{}
	names := map[string]string{}
	called := set[string]{}
	var visit func(ctx *fnCtx, c clang.CXCursor, fn string, inLoop bool, asCallee bool)
	visit = func(ctx *fnCtx, c clang.CXCursor, fn string, inLoop bool, asCallee bool) {

		k := clang.Clang_getCursorKind(c)
		kids := collectChildren(c)
		if k == clang.CkDeclRefExpr {
			d := clang.Clang_getCursorReferenced(c)
			if clang.Clang_getCursorKind(d) == clang.CkFunctionDecl {
				if asCallee {
					v1_ := calls_[fn]
					incl(&v1_, clang.Spelling(d))
					put(&calls_, fn, v1_)
					incl(&called, clang.Spelling(d))
				} else {
					var t2_ int
					if inLoop {
						t2_ = 2
					} else {
						t2_ = 1
					}
					put(&starts, clang.Spelling(d), starts[clang.Spelling(d)]+t2_)
				}
			} else if has(ctx.confined, clang.Usr(d)) {
				k3_ := clang.Usr(d)
				v4_ := uses[k3_]
				incl(&v4_, fn)
				put(&uses, k3_, v4_)
				put(&names, clang.Usr(d), clang.Spelling(d))
			}
		}
		if k == clang.CkCallExpr {
			for i, ch := range kids {
				visit(ctx, ch, fn, inLoop, i == 0)
			}
			return
		}
		loop := inLoop || (int(k) == clang.CkForStmt || int(k) == clang.CkWhileStmt || int(k) == clang.CkDoStmt)
		for _, ch := range kids {
			visit(ctx, ch, fn, loop, asCallee && (int(k) == clang.CkUnexposedExpr || int(k) == clang.CkParenExpr))
		}
	}
	var defined []tNameIsStatic
	var functions func(ctx *fnCtx, at clang.CXCursor)
	functions = func(ctx *fnCtx, at clang.CXCursor) {

		for _, ch := range collectChildren(at) {
			if isFuncContainer(ch) {
				functions(ctx, ch)
			} else if isBody(bodyOf(ch)) {
				defined = append(defined, tNameIsStatic{clang.Spelling(ch), clang.Clang_Cursor_getStorageClass(ch) == clang.ScStatic})
				visit(ctx, bodyOf(ch), clang.Spelling(ch), false, false)
			}
		}
	}
	functions(ctx, clang.Clang_getTranslationUnitCursor(ctx.tu))
	if len(uses) == 0 {
		return
	}
	reach := func(root string) (result set[string]) {

		todo := []string{root}
		for len(todo) > 0 {
			f := pop(&todo)
			if has(result, f) {
				continue
			}
			incl(&result, f)
			for _, g := range sortedKeys(get(calls_, f, set[string]{})) {
				todo = append(todo, g)
			}
		}
		return result
	}
	var roots []tWhatManyFns
	for _, e := range sortedKeys(starts) {
		n := starts[e]
		roots = append(roots, tWhatManyFns{"a thread started with '" + e + "'", n > 1, reach(e)})
	}
	outside := set[string]{}
	for _, d := range defined {
		if has(starts, d.name) {
			continue
		}
		if !d.isStatic || !has(called, d.name) {
			for _, f := range sortedKeys(reach(d.name)) {
				incl(&outside, f)
			}
		}
	}
	roots = append(roots, tWhatManyFns{"its callers", false, maps.Clone(outside)})
	for _, v := range sortedKeys(uses) {
		fns := uses[v]
		var by []string
		for _, r := range roots {
			if len(both(r.fns, fns)) == 0 {
				continue
			}
			by = append(by, r.what)
			if r.many {
				by = append(by, r.what+", more than once,")
			}
		}
		if len(by) > 1 {
			put(&ctx.confinedBad, v, by[0]+" and "+by[1]+" reach it")
		}
	}
}

// Pair each `@lock_start(name: lock)` with the `@lock_end(name)` after it in the function. One
// without a partner leaves open what it covers, so the file is refused.
func (ctx *fnCtx) pairSections(bodies []tFileFirstLast) {
	ctx.sections = []tFileFirstLastName{}
	var open []tFileLineNameLock2
	refuse := func(file string, line int, what string) {

		panic(&cFrontError{msg: file + ":" + strconv.Itoa(line) + ": " + what})
	}
	for _, site := range ctx.sectionSites {
		body := -1
		for i, b := range bodies {
			if b.file == site.file && site.line > b.first && site.line <= b.last {
				body = i
			}
		}
		if body < 0 {
			refuse(site.file, site.line, "a lock section is written inside a function")
		}
		if len(site.name) == 0 {
			var t1_ string
			if site.start {
				t1_ = "@lock_start needs the lock: @lock_start(lock) or @lock_start(name: lock)"
			} else {
				t1_ = "@lock_end needs the name its @lock_start has: @lock_end(name)"
			}
			refuse(site.file, site.line, t1_)
		}
		if site.start {
			if len(site.lock) == 0 {
				refuse(site.file, site.line, "@lock_start(name: lock) without the lock")
			}
			for _, o := range open {
				if o.body == body && o.name == site.name {
					refuse(site.file, site.line, "the section '"+site.name+"' is already open here")
				}
			}
			open = append(open, tFileLineNameLock2{site.file, site.line, site.name, site.lock, body})
		} else {
			at := -1
			for i, o := range open {
				if o.body == body && o.name == site.name {
					at = i
				}
			}
			if at < 0 {
				refuse(site.file, site.line, "@lock_end("+site.name+") without a @lock_start of that "+"name before it in this function")
			}
			o := open[at]
			ctx.sections = append(ctx.sections, tFileFirstLastName{o.file, o.line, site.line, o.name, o.lock})
			open = slices.Delete(open, at, at+1)
		}
	}
	if len(open) > 0 {
		refuse(open[0].file, open[0].line, "@lock_start of '"+open[0].name+"' without a @lock_end("+open[0].name+") in this function")
	}
}

// The fields and variables without a declaration of their own that each section uses. A named
// section is one protection wherever it appears, so within a file its name has to mean one lock.
func (ctx *fnCtx) collectSectionData() {
	ctx.sectionData = map[string][]tLockKey{}
	if len(ctx.sections) == 0 {
		return
	}
	ctx.curLockNames = maps.Clone(ctx.globalVars)
	ctx.curGuarded = map[string]tDispLockKeyLockDisp{}
	var declNamed func(at clang.CXCursor, name string, found *[]clang.CXCursor)
	declNamed = func(at clang.CXCursor, name string, found *[]clang.CXCursor) {

		for _, ch := range collectChildren(at) {
			if slices.Contains([]int{clang.CkParmDecl, clang.CkVarDecl}, int(clang.Clang_getCursorKind(ch))) && clang.Spelling(ch) == name {
				*found = append(*found, ch)
			}
			declNamed(ch, name, found)
		}
	}
	identity := func(ctx *fnCtx, inFn bool, fn clang.CXCursor, at clang.CXCursor, lock string) string {

		// What the lock is, as far as it can be told in another file: a class or a global by itself,
		// a member by the field of the struct it belongs to (`s->inner.lock` is the field `lock` of
		// the struct `inner` is). A lock that cannot be told this way is unlike any other, so that a
		// section naming it agrees with no section of another file.
		unknown := "?" + clang.FileOf(clang.Clang_getCursorLocation(at)) + ":" + strconv.Itoa(clang.StartLine(at)) + ":" + lock
		k := ctx.lockOperand(lock)
		if len(k) > 0 {
			return k
		}
		var parts []string
		word_ := ""
		i := 0
		for i < len(lock) {
			ch := lock[i]
			if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' {
				word_ += string(rune(ch))
			} else if ch == '.' || ch == '-' && i+1 < len(lock) && lock[i+1] == '>' {
				if len(word_) == 0 {
					return unknown
				}
				parts = append(parts, word_)
				word_ = ""
				if ch == '-' {
					i++
				}
			} else if ch != (' ') {
				return unknown
			}
			i++
		}
		if len(word_) == 0 || len(parts) == 0 {
			return unknown
		}
		parts = append(parts, word_)
		var decls []clang.CXCursor
		if inFn {
			declNamed(fn, parts[0], &decls)
		}
		if len(decls) == 0 {
			for _, ch := range collectChildren(clang.Clang_getTranslationUnitCursor(ctx.tu)) {
				if clang.Clang_getCursorKind(ch) == clang.CkVarDecl && clang.Spelling(ch) == parts[0] {
					decls = append(decls, ch)
				}
			}
		}
		if len(decls) == 0 {
			return unknown
		}
		rec := recordOf(decls[0]).rec
		// one name for several variables: they have to be one struct
		for _, d := range decls {
			r := recordOf(d)
			if !r.found || clang.Usr(r.rec) != clang.Usr(rec) {
				return unknown
			}
		}
		for j, end_ := 1, len(parts); j < end_; j++ {
			var fields []clang.CXCursor
			for _, ch := range collectChildren(rec) {
				if clang.Clang_getCursorKind(ch) == clang.CkFieldDecl && clang.Spelling(ch) == parts[j] {
					fields = append(fields, ch)
				}
			}
			if len(fields) != 1 {
				return unknown
			}
			field := fields[0]
			if j == len(parts)-1 {
				return "member " + clang.Usr(field)
			}
			r := recordOf(field)
			if !r.found {
				return unknown
			}
			rec = r.rec
		}
		return unknown
	}
	var fn clang.CXCursor
	inFn := false
	var visit func(ctx *fnCtx, c clang.CXCursor)
	visit = func(ctx *fnCtx, c clang.CXCursor) {

		outer := fn
		wasIn := inFn
		if slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod, clang.CkConstructor, clang.CkDestructor, clang.CkFunctionTemplate, clang.CkLambdaExpr}, int(clang.Clang_getCursorKind(c))) {
			tmpTupleAsgn := tF0F17{c, true}
			fn = tmpTupleAsgn.f0
			inFn = tmpTupleAsgn.f1
		}
		defer func() {
			tmpTupleAsgn := tF0F17{outer, wasIn}
			fn = tmpTupleAsgn.f0
			inFn = tmpTupleAsgn.f1
		}()
		if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkDeclRefExpr}, int(clang.Clang_getCursorKind(c))) {
			here := ctx.sectionAt(c)
			if here.found == 1 && ctx.fieldUse2(c).use == fuGuarded {
				data := clang.Usr(clang.Clang_getCursorReferenced(c))
				if !has(ctx.guardedMember, data) {
					one := tLockKey{here.name, ctx.lockOperand(here.lock)}
					if !slices.Contains(get(ctx.sectionData, data, []tLockKey{}), one) {
						v1_ := ctx.sectionData[data]
						v1_ = append(v1_, one)
						put(&ctx.sectionData, data, v1_)
					}
					said := tNameLockDataDisp{here.name, identity(ctx, inFn, fn, c, here.lock), data, clang.Spelling(c), clang.FileOf(clang.Clang_getCursorLocation(c)), clang.StartLine(c)}
					found := false
					for _, it := range ctx.prog.lockSections {
						if it.name == said.name && it.data == data && it.lock == said.lock {
							found = true
							break
						}
					}
					if !found {
						ctx.prog.lockSections = append(ctx.prog.lockSections, said)
					}
				}
			}
		}
		for _, ch := range collectChildren(c) {
			visit(ctx, ch)
		}
	}
	visit(ctx, clang.Clang_getTranslationUnitCursor(ctx.tu))
}

// isBelow reports whether what is declared at a line can be what an annotation above it is about. An
// annotation in the body of a function belongs there, never to what follows that function.
func (ctx *fnCtx) isBelow(file string, line int, siteFile string, siteLine int) bool {
	if file != siteFile || line < siteLine || line > siteLine+annBindWindow {
		return false
	}
	for _, fn := range ctx.funcSigs {
		if fn.hasBody && fn.file == file && fn.line <= siteLine && siteLine < fn.end && fn.end <= line {
			return false
		}
	}
	return true
}
