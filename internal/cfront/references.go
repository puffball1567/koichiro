package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// the standard classes that manage storage their methods hand out pointers into
var refNodeBased = []string{"list", "forward_list", "map", "multimap", "set", "multiset"}

// ... those whose elements stay where they are when another is inserted
var refKeeps = []string{"begin", "end", "rbegin", "rend", "cbegin", "cend", "crbegin", "crend", "data", "front", "back", "at", "find", "lower_bound", "upper_bound", "equal_range", "get", "operator*", "operator->", "c_str", "top", "value", "operator bool"}

// non-const methods that move nothing
var refInserts = []string{"push_back", "emplace_back", "push_front", "emplace_front", "insert", "emplace", "emplace_hint", "insert_or_assign", "try_emplace", "append", "operator+=", "push"}

// methods that add elements: they may reallocate, except in a node-based container
var refChanges = []string{"erase", "clear", "resize", "reserve", "shrink_to_fit", "assign", "swap", "operator=", "pop_back", "pop_front", "pop", "replace", "rehash", "merge", "splice", "remove", "remove_if", "unique", "extract", "reset", "release", "sort", "reverse"}

// methods that remove, move or replace elements
var refStdKeeps = []string{"begin", "end", "cbegin", "cend", "rbegin", "rend", "data", "size", "empty", "get", "addressof", "ref", "cref", "forward", "as_const", "next", "prev", "distance", "to_address"}

// free functions of the standard library that leave their reference arguments in place
var refStdChanges = []string{"move", "swap", "exchange"}

// ... and those that leave them moved from or exchanged
const refGroupSep = "\x1e"

var refIntoArg = map[string]int{"basename": 0, "bsearch": 1, "dirname": 0, "fgets": 0, "index": 0, "memchr": 0, "memcpy": 0, "memmove": 0, "memrchr": 0, "memset": 0, "rindex": 0, "stpcpy": 0, "strcasestr": 0, "strcat": 0, "strchr": 0, "strcpy": 0, "strncat": 0, "strncpy": 0, "strpbrk": 0, "strrchr": 0, "strstr": 0, "strtok": 0, "wcschr": 0, "wcsrchr": 0, "wcsstr": 0, "wmemchr": 0}

// C library functions whose result points into the block this argument points into
func isClosureClass(c clang.CXCursor) bool {
	// The class the compiler makes for a lambda. It has no name of its own: libclang up to 15
	// spells it as nothing, later releases as `(lambda at file:line:column)`.
	s := clang.Spelling(c)
	return len(s) == 0 || strings.HasPrefix(s, "(lambda")
}

// `c` without parentheses, casts and the copy a by-value class argument is wrapped in.
func refStrip(c clang.CXCursor) (result clang.CXCursor) {
	result = unwrap(c)
	for {
		k := clang.Clang_getCursorKind(result)
		kids := collectChildren(result)
		if (k == clang.CkCStyleCastExpr || slices.Contains(cxxCastKinds, k)) && len(kids) > 0 {
			result = unwrap(kids[len(kids)-1])
		} else if k == clang.CkCallExpr && len(kids) == 1 && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(result)) == clang.CkConstructor {
			result = unwrap(kids[0])
		} else {
			break
		}
	}
	return result
}

func canonKind(c clang.CXCursor) int32 {
	return clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind
}

func inStd(d clang.CXCursor) (result bool) {
	p := clang.Clang_getCursorSemanticParent(d)
	for range 12 {
		if clang.IsNull(p) {
			return false
		}
		if clang.Clang_getCursorKind(p) == clang.CkNamespace && clang.Spelling(p) == "std" {
			return true
		}
		p = clang.Clang_getCursorSemanticParent(p)
	}
	return result
}

// The object a method or operator call acts on.
func (ctx *fnCtx) refObject(call clang.CXCursor) (result tHasArrowImplicitThisOperatorForm) {
	kids := collectChildren(call)
	if len(kids) == 0 {
		return result
	}
	first := unwrap(kids[0])
	if clang.Clang_getCursorKind(first) == clang.CkMemberRefExpr && slices.Contains(refMethodKinds, int(clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(first)))) {
		mk := collectChildren(first)
		if len(mk) == 0 || clang.Clang_getCursorKind(unwrap(mk[0])) == clang.CkCXXThisExpr {
			return tHasArrowImplicitThisOperatorForm{true, false, true, false, first}
		}
		toks := ctx.cursorTokens(first)
		return tHasArrowImplicitThisOperatorForm{true, len(toks) >= 2 && toks[len(toks)-2] == "->", false, false, mk[0]}
	}
	if strings.HasPrefix(clang.Spelling(call), "operator") && clang.Clang_Cursor_getNumArguments(call) >= 1 {
		return tHasArrowImplicitThisOperatorForm{true, false, false, true, clang.Clang_Cursor_getArgument(call, 0)}
	}
	return result
}

func (ctx *fnCtx) refObjectPath(call clang.CXCursor) (result refPath) {
	// Where the object of a method or operator call is.
	o := ctx.refObject(call)
	if !o.has {
		return result
	}
	if o.implicitThis {
		return refPath{ok: true, root: "this", disp: "this", steps: []string{"*"}}
	} else if o.arrow {
		return ctx.refPointee(o.obj)
	} else {
		return ctx.refLvalue(o.obj)
	}
}

// What the result of a method or operator call on a class object points into: the storage
// that object manages. `std::begin(v)` and the like are the method form written as a call.
func (ctx *fnCtx) refCallRegion(call clang.CXCursor) (result refPath) {
	decl := clang.Clang_getCursorReferenced(call)
	dk := clang.Clang_getCursorKind(decl)
	if slices.Contains(refMethodKinds, int(dk)) || dk == clang.CkFunctionDecl && strings.HasPrefix(clang.Spelling(decl), "operator") {
		result = ctx.refObjectPath(call)
	} else if dk == clang.CkFunctionDecl && inStd(decl) && slices.Contains(refStdKeeps, clang.Spelling(decl)) && clang.Clang_Cursor_getNumArguments(call) >= 1 {
		result = ctx.refLvalue(clang.Clang_Cursor_getArgument(call, 0))
	}
	if result.ok {
		result.steps = append(result.steps, []string{".#", "*"}...)
	}
	return result
}

// The location an lvalue expression names.
func (ctx *fnCtx) refLvalue(e clang.CXCursor) (result refPath) {
	u := refStrip(e)
	kids := collectChildren(u)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr:
		if slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)))) {
			key := clang.ReferencedUsr(u)
			return refPath{ok: true, root: key, disp: clang.Spelling(u), global: !has(ctx.uqLocals, key)}
		}
	case clang.CkMemberRefExpr:
		if clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) != clang.CkFieldDecl {
			return result
		}
		if len(kids) == 0 || clang.Clang_getCursorKind(unwrap(kids[0])) == clang.CkCXXThisExpr {
			return refPath{ok: true, root: "this", disp: "this", steps: []string{"*", "." + clang.Spelling(u)}}
		}
		toks := ctx.cursorTokens(u)
		if len(toks) >= 2 && toks[len(toks)-2] == "->" {
			result = ctx.refPointee(kids[0])
		} else {
			result = ctx.refLvalue(kids[0])
		}
		if result.ok {
			result.steps = append(result.steps, "."+clang.Spelling(u))
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) == 2 {
			if clang.IsArrayType(unwrap(kids[0])) {
				return ctx.refLvalue(kids[0])
			} else {
				return ctx.refPointee(kids[0])
			}
		}
	case clang.CkUnaryOperator:
		toks := ctx.cursorTokens(u)
		if len(toks) > 0 && toks[0] == "*" && len(kids) == 1 {
			return ctx.refPointee(kids[0])
		}
	case clang.CkCallExpr:
		return ctx.refCallRegion(u)
	default:
	}
	return result
}

// The region the pointer, reference or iterator value `e` points into.
func (ctx *fnCtx) refPointee(e clang.CXCursor) (result refPath) {
	u := refStrip(e)
	kids := collectChildren(u)
	if clang.IsArrayType(u) {
		return ctx.refLvalue(u)
	}
	switch clang.Clang_getCursorKind(u) {
	case clang.CkCXXThisExpr:
		return refPath{ok: true, root: "this", disp: "this", steps: []string{"*"}}
	case clang.CkUnaryOperator:
		toks := ctx.cursorTokens(u)
		if len(kids) != 1 || len(toks) == 0 {
			return result
		}
		if toks[0] == "&" {
			return ctx.refLvalue(kids[0])
		}
		if slices.Contains([]string{"++", "--"}, toks[0]) || slices.Contains([]string{"++", "--"}, toks[len(toks)-1]) {
			return ctx.refPointee(kids[0])
		}
		if toks[0] != "*" {
			return result
		}
	case clang.CkBinaryOperator:
		if len(kids) == 2 && slices.Contains([]string{"+", "-"}, ctx.binOperator(u)) {
			for _, side := range kids {
				if canonicalPointer(side) || clang.IsArrayType(unwrap(side)) {
					return ctx.refPointee(side)
				}
			}
		}
		return result
	case clang.CkCallExpr:
		return ctx.refCallRegion(u)
	case clang.CkDeclRefExpr, clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
	default:
		return result
	}
	// a pointer read out of a location
	result = ctx.refLvalue(u)
	if result.ok {
		result.steps = append(result.steps, "*")
	}
	return result
}

func (ctx *fnCtx) refClass(p refPath) byte {
	// Who else can reach the storage of a region — which decides what a call that is not handed
	// it may still do to it. `p` private: storage of a local of this function, or managed by a
	// local container, which nothing outside reaches. `g` reached from a global. `x` reached
	// through an `@unique` parameter: no other argument of the caller reaches it. `a` through
	// another parameter as it was passed in. `s` anything else behind a pointer.
	if p.root == "this" {
		return 'a'
	}
	if p.global {
		return 'g'
	}
	behindPointer := has(ctx.refReferences, p.root)
	for i, step := range p.steps {
		if step == "*" && (i == 0 || p.steps[i-1] != ".#") {
			behindPointer = true
		}
	}
	if !behindPointer {
		return 'p'
	}
	if has(ctx.uqParams, p.root) && ctx.entryValue(p.root) {
		if has(ctx.refExclusive, p.root) {
			return 'x'
		} else {
			return 'a'
		}
	}
	return 's'
}

func (ctx *fnCtx) refSource(p refPath) string {
	// The pointer a region is reached through — what has to stay as it is for a pointer into
	// the region to remain valid — or "" when the region is a variable's own storage. It
	// carries who else can reach the region (`refClass`).
	if !p.ok {
		return ""
	}
	last := -1
	for i, s := range p.steps {
		if s == "*" {
			last = i
		}
	}
	if last < 0 {
		return ""
	}
	return p.root + refSep + strings.Join(p.steps[:last], "/") + refSep + p.disp + refSep + string(rune(ctx.refClass(p)))
}

var refRecordCache map[string]bool

// Can an object of this struct or class type refer into storage outside itself? A type of
// the standard library does when it is an iterator or a view (its containers own what
// they point to). Any other type does when it has a pointer or reference member, directly
// or in a member or base of such a type: a cursor, a slice, a handle — or an owner, which
// cannot be told from them by its layout. What a particular value refers into is then a
// matter of where it came from (`refDerivation`).
func recordHoldsPointer(t clang.CXType, depth int) (result bool) {
	name := clang.Clang_getTypeSpelling(t)
	if has(refRecordCache, name) {
		return refRecordCache[name]
	}
	// a type that contains itself through a pointer
	put(&refRecordCache, name, false)
	d := clang.Clang_getTypeDeclaration(t)
	// by name: the iterators and views of the standard library, wherever its implementation
	// declares them (a template's members are not always there to be read)
	lower := strings.ToLower(name)
	if strings.Contains(lower, "iter") || strings.Contains(lower, "string_view") || strings.Contains(lower, "span<") {
		result = true
	} else if inStd(d) {
		result = false
	} else if depth < 6 {
		parts := collectChildren(d)
		tmpl := clang.Clang_getSpecializedCursorTemplate(d)
		if len(parts) == 0 && clang.Clang_Cursor_isNull(tmpl) == 0 {
			// an instance of a class template has no children of its own: its fields are read from the
			// type, its bases from the template
			field := func(c clang.CXCursor, data any) int32 {

				*data.(*[]clang.CXCursor) = append(*data.(*[]clang.CXCursor), c)
				return 1
			}
			visitFields(t, field, &parts)
			for _, b := range collectChildren(tmpl) {
				if clang.Clang_getCursorKind(b) == 44 {
					parts = append(parts, b)
				}
			}
		}
		for _, f := range parts {
			fk := clang.Clang_getCursorKind(f)
			// 44: a base class
			if fk != clang.CkFieldDecl && fk != 44 {
				continue
			}
			ft := clang.Clang_getCanonicalType(clang.Clang_getCursorType(f))
			for slices.Contains([]int{clang.TyConstantArray, clang.TyIncompleteArray, clang.TyVariableArray}, int(ft.Kind)) {
				ft = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(ft))
			}
			if slices.Contains([]int{clang.TyPointer, clang.TyLValueReference, clang.TyRValueReference}, int(ft.Kind)) || ft.Kind == clang.TyRecord && recordHoldsPointer(ft, depth+1) {
				result = true
				break
			}
		}
	}
	put(&refRecordCache, name, result)
	return result
}

var scalarKinds = set[byte]{2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true, 11: true, 12: true, 13: true, 14: true, 15: true, 16: true, 17: true, 18: true, 19: true, 20: true, 21: true, 22: true, 23: true, 24: true, 30: true, 31: true, 32: true, 100: true, 106: true}

// the kinds of the arithmetic types, `void`, `nullptr_t` and enumerations
func valueRefers(t0 clang.CXType, depth int) bool {
	// Can a value of this type refer into storage outside itself? A pointer or a reference does;
	// a container or an owner of the standard library does when what it holds does; `std::function`
	// and `std::reference_wrapper` may; any other record when it has such a member. A scalar or a
	// `std::string` does not: returning one hands out an object of its own.
	t := clang.Clang_getCanonicalType(t0)
	if slices.Contains([]int{clang.TyPointer, clang.TyLValueReference, clang.TyRValueReference}, int(t.Kind)) {
		return true
	}
	if t.Kind != clang.TyRecord || depth > 6 {
		return t.Kind < 0 || t.Kind > 255 || !(func(c byte) bool { return c >= 2 && c <= 24 || c >= 30 && c <= 32 || c == 100 || c == 106 }(byte(t.Kind)))
	}
	d := clang.Clang_getTypeDeclaration(t)
	name := clang.Spelling(d)
	if !inStd(d) {
		if recordHoldsPointer(t, 0) {
			return true
		}
		var parts []clang.CXCursor
		field := func(c clang.CXCursor, data any) int32 {

			*data.(*[]clang.CXCursor) = append(*data.(*[]clang.CXCursor), c)
			return 1
		}
		visitFields(t, field, &parts)
		tmpl := clang.Clang_getSpecializedCursorTemplate(d)
		var t1_ clang.CXCursor
		if clang.Clang_Cursor_isNull(tmpl) == 0 {
			t1_ = tmpl
		} else {
			t1_ = d
		}
		for _, b := range collectChildren(t1_) {
			if clang.Clang_getCursorKind(b) == 44 {
				parts = append(parts, b)
			}
		}
		for _, f := range parts {
			ft := clang.Clang_getCanonicalType(clang.Clang_getCursorType(f))
			for slices.Contains([]int{clang.TyConstantArray, clang.TyIncompleteArray, clang.TyVariableArray}, int(ft.Kind)) {
				ft = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(ft))
			}
			if valueRefers(ft, depth+1) {
				return true
			}
		}
		return false
	}
	if recordHoldsPointer(t, 0) {
		return true
	}
	selfContained := []string{"basic_string", "allocator", "char_traits", "less", "greater", "hash", "equal_to", "default_delete", "bitset", "complex", "optional", "vector", "array", "deque", "list", "forward_list", "map", "multimap", "set", "multiset", "unordered_map", "unordered_multimap", "unordered_set", "unordered_multiset", "stack", "queue", "priority_queue", "pair", "tuple", "variant", "monostate", "unique_ptr", "shared_ptr", "weak_ptr", "atomic", "in_place_t", "nullopt_t", "error_code", "thread", "mutex", "ratio", "duration", "time_point", "system_clock", "steady_clock"}
	if !slices.Contains(selfContained, name) {
		return true
	}
	for i := range max(0, int(clang.Clang_Type_getNumTemplateArguments(t))) {
		a := clang.Clang_Type_getTemplateArgumentAsType(t, uint32(i))
		// 0: not a type (`array<T, 2>`)
		if a.Kind != 0 && valueRefers(a, depth+1) {
			return true
		}
	}
	return false
}

func refHandle(decl clang.CXCursor) int {
	// What kind of thing a variable can hold a reference into storage with: 1 a pointer, 2 a
	// reference, 3 a struct or class object that can carry one (an iterator, a view, a struct
	// with a pointer member); 0 none of these.
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(decl))
	if t.Kind == clang.TyPointer {
		return 1
	}
	if slices.Contains([]int{clang.TyLValueReference, clang.TyRValueReference}, int(t.Kind)) {
		return 2
	}
	if t.Kind == clang.TyRecord && recordHoldsPointer(t, 0) {
		return 3
	}
	return 0
}

// The call to an ordinary function — not a method, an operator or a constructor — whose
// result the pointer expression `e` is, or is an offset or a member of.
func refPlainCall(e clang.CXCursor) (result tHasCall) {
	u := refStrip(e)
	for range 16 {
		k := clang.Clang_getCursorKind(u)
		kids := collectChildren(u)
		if k == clang.CkCallExpr {
			dk := clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u))
			if slices.Contains(refMethodKinds, int(dk)) || dk == clang.CkConstructor || strings.HasPrefix(clang.Spelling(u), "operator") {
				return result
			}
			return tHasCall{true, u}
		}
		if len(kids) == 0 {
			return result
		}
		if int(k) == clang.CkMemberRefExpr || int(k) == clang.CkArraySubscriptExpr || int(k) == clang.CkUnaryOperator {
			u = refStrip(kids[0])
		} else if k == clang.CkBinaryOperator && len(kids) == 2 {
			var t1_ clang.CXCursor
			if canonKind(kids[0]) == clang.TyPointer {
				t1_ = kids[0]
			} else {
				t1_ = kids[1]
			}
			u = refStrip(t1_)
		} else {
			return result
		}
	}
	return result
}

// What the result of a call to an ordinary function points into. A function that declares
// `@returns_into` says so; the C library's searches and copies return a pointer into their
// argument's block; a fresh allocation and any other library function point into nothing the
// caller holds. The result of any other function may point into what any of its pointer or
// reference arguments holds — a source recorded with the callee's name, so that a use after
// that argument is invalidated is reported as unproven.
func (ctx *fnCtx) refCallSources(call clang.CXCursor) (result tSourcesInherits) {
	decl := clang.Clang_getCursorReferenced(call)
	dk := clang.Clang_getCursorKind(decl)
	var ind tIsIndirectUsrDisp
	if dk == clang.CkFunctionDecl {
		ind = tIsIndirectUsrDisp{false, "", ""}
	} else {
		ind = indirectFnptr(call)
	}
	var callee string
	if ind.isIndirect {
		callee = ind.disp
	} else {
		callee = ctx.effectiveCallee(call)
	}
	if dk != clang.CkFunctionDecl && !ind.isIndirect {
		return result
	}
	na := int(clang.Clang_Cursor_getNumArguments(call))
	same := func(ctx *fnCtx, arg clang.CXCursor, res *tSourcesInherits) {
		// the result points where the argument does
		region := ctx.refPointee(arg)
		s := ctx.refSource(region)
		if len(s) > 0 {
			res.sources = append(res.sources, s)
		}
		if region.ok && has(ctx.refTargets, region.root) {
			res.inherits = append(res.inherits, region.root)
		}
	}
	if !ind.isIndirect {
		names := []string{callee}
		if len(qualName(decl)) > 0 {
			names = append(names, qualName(decl))
		}
		declared_ := false
		var into []string
		for _, n := range names {
			if has(ctx.returnsInto, n) {
				declared_ = true
				into = append(into, ctx.returnsInto[n]...)
			}
		}
		if !declared_ {
			// a fresh object
			if has(ctx.returnContracts, callee) {
				return result
			}
			if has(refIntoArg, callee) {
				if refIntoArg[callee] < na {
					same(ctx, clang.Clang_Cursor_getArgument(call, uint32(refIntoArg[callee])), &result)
				}
				return result
			}
			if inStd(decl) {
				// an algorithm returns one of the iterators it was given, or one between them
				for ai := range na {
					same(ctx, clang.Clang_Cursor_getArgument(call, uint32(ai)), &result)
				}
				return result
			}
			if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(decl)) != 0 {
				return result
			}
			// A function this run checks for references: its own returns are held to its declaration,
			// and it declares none, so its result points into none of its arguments.
			def := clang.Clang_getCursorDefinition(decl)
			if clang.Clang_Cursor_isNull(def) == 0 && clang.InSubjectFile(clang.Clang_getCursorLocation(def)) && (ctx.prog.refAll || has(ctx.prog.refFuncs, clang.Spelling(def))) {
				return result
			}
		}
		np := int(clang.Clang_Cursor_getNumArguments(decl))
		for ai := range na {
			arg := clang.Clang_Cursor_getArgument(call, uint32(ai))
			pname := ""
			kind := canonKind(arg)
			if ai < np {
				pd := clang.Clang_Cursor_getArgument(decl, uint32(ai))
				pname = clang.Spelling(pd)
				kind = canonKind(pd)
			}
			if declared_ && !slices.Contains(into, pname) && !slices.Contains(into, "$"+strconv.Itoa(ai+1)) {
				continue
			}
			var region refPath
			if kind == clang.TyPointer {
				region = ctx.refPointee(arg)
			} else if kind == clang.TyLValueReference {
				region = ctx.refLvalue(arg)
			} else {
				continue
			}
			if !region.ok {
				continue
			}
			region.steps = append(region.steps, []string{".#", "*"}...)
			var t3_ string
			if declared_ {
				t3_ = ""
			} else {
				t3_ = refSep + callee
			}
			result.sources = append(result.sources, ctx.refSource(region)+t3_)
		}
		return result
	}
	// through a function pointer
	for ai := range na {
		arg := clang.Clang_Cursor_getArgument(call, uint32(ai))
		if canonKind(arg) != clang.TyPointer {
			continue
		}
		region := ctx.refPointee(arg)
		if !region.ok {
			continue
		}
		region.steps = append(region.steps, []string{".#", "*"}...)
		result.sources = append(result.sources, ctx.refSource(region)+refSep+callee)
	}
	return result
}

// What assigning `rhs` to the variable `decl` makes it refer into: the pointers it is
// reached through, and the locals it copies or offsets.
func (ctx *fnCtx) refDerivation(decl clang.CXCursor, rhs clang.CXCursor) (result tSourcesInherits) {
	h := refHandle(decl)
	if h == 0 {
		return result
	}
	pc := refPlainCall(rhs)
	if pc.has {
		return ctx.refCallSources(pc.call)
	}
	u := refStrip(rhs)
	var region refPath
	if h == 3 {
		// built from one argument of another type (`span<int> sp(v)`): a view of it, not a copy
		raw := unwrap(rhs)
		if clang.Clang_getCursorKind(raw) == clang.CkCallExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(raw)) == clang.CkConstructor && clang.Clang_Cursor_getNumArguments(raw) == 1 && clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(clang.Clang_Cursor_getArgument(raw, 0)))) != clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(decl))) {
			u = raw
		}
		if clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr {
			if has(ctx.refTargets, clang.ReferencedUsr(u)) {
				result.inherits = append(result.inherits, clang.ReferencedUsr(u))
			}
			// a copy of a struct holds what each of its members held
			for _, f := range get(ctx.refAggFields, clang.ReferencedUsr(u), []tKeySteps{}) {
				result.inherits = append(result.inherits, f.key)
			}
			return result
		}
		if clang.Clang_getCursorKind(u) != clang.CkCallExpr {
			return result
		}
		ctor := clang.Clang_getCursorReferenced(u)
		if clang.Clang_getCursorKind(ctor) == clang.CkConstructor {
			// a view built from its parts (`string_view(s.data(), n)`, `span(v)`): it refers into
			// what each pointer or iterator it is given points into, and into each object it is
			// given by reference
			for ai := range int(clang.Clang_Cursor_getNumArguments(u)) {
				arg := clang.Clang_Cursor_getArgument(u, uint32(ai))
				var part_ refPath
				var pk int32
				if ai < int(clang.Clang_Cursor_getNumArguments(ctor)) {
					pk = canonKind(clang.Clang_Cursor_getArgument(ctor, uint32(ai)))
				} else {
					pk = canonKind(arg)
				}
				if pk == clang.TyPointer || pk == clang.TyRecord && refHandle(arg) == 3 {
					part_ = ctx.refPointee(arg)
				} else if ((int(pk) == clang.TyLValueReference || int(pk) == clang.TyRValueReference) && canonKind(arg) == clang.TyRecord) && slices.Contains([]int{clang.CkDeclRefExpr, clang.CkMemberRefExpr}, int(clang.Clang_getCursorKind(refStrip(arg)))) {
					part_ = ctx.refLvalue(arg)
					if part_.ok {
						part_.steps = append(part_.steps, []string{".#", "*"}...)
					}
				} else {
					continue
				}
				if len(ctx.refSource(part_)) > 0 {
					result.sources = append(result.sources, ctx.refSource(part_))
				}
				if part_.ok && has(ctx.refTargets, part_.root) {
					result.inherits = append(result.inherits, part_.root)
				}
			}
			return result
		}
		region = ctx.refCallRegion(u)
	} else if h == 2 {
		region = ctx.refLvalue(rhs)
	} else {
		region = ctx.refPointee(rhs)
	}
	if len(ctx.refSource(region)) > 0 {
		result.sources = append(result.sources, ctx.refSource(region))
	}
	if region.ok && has(ctx.refTargets, region.root) {
		result.inherits = append(result.inherits, region.root)
	}
	return result
}

// The expressions of a brace initialiser, nested ones included.
func refInitLeaves(n clang.CXCursor, res *[]clang.CXCursor) {
	for _, ch := range collectChildren(n) {
		// InitListExpr
		if clang.Clang_getCursorKind(unwrap(ch)) == 119 {
			refInitLeaves(unwrap(ch), res)
		} else if clang.Clang_isExpression(clang.Clang_getCursorKind(ch)) != 0 {
			*res = append(*res, ch)
		}
	}
}

// What a struct or array initialised with braces holds references into: whatever any of its
// initialisers does.
func (ctx *fnCtx) refInitDerivation(init_ clang.CXCursor) (result tSourcesInherits) {
	var leaves []clang.CXCursor
	refInitLeaves(init_, &leaves)
	for _, e := range leaves {
		d := ctx.refDerivation(e, e)
		result.sources = append(result.sources, d.sources...)
		result.inherits = append(result.inherits, d.inherits...)
	}
	return result
}

// What the reference-validity events of the function being lowered need: which locals can
// hold a reference into managed storage, what the function declares it preserves and the
// local copies of that, and its range-`for` loops.
func (ctx *fnCtx) collectRefFacts(fn clang.CXCursor, body clang.CXCursor, fnKey string) {
	ctx.refTargets = set[string]{}
	ctx.refPromised = map[string]string{}
	ctx.refPromisedGlobals = set[string]{}
	ctx.refRangeBodies = map[int]tSynthDispVarKeyVarDisp{}
	promised := slices.Clone(get(ctx.preservesParams, fnKey, []string{}))
	if len(promised) == 0 {
		promised = slices.Clone(get(ctx.preservesParams, clang.Spelling(fn), []string{}))
	}
	ctx.refParamOf = map[string]string{}
	ctx.refReturnsDeclared = has(ctx.returnsInto, fnKey) || has(ctx.returnsInto, clang.Spelling(fn))
	ctx.refReturns = slices.Concat(get(ctx.returnsInto, fnKey, []string{}), get(ctx.returnsInto, clang.Spelling(fn), []string{}))
	// what it declares it may reallocate or release: with `@invalidates` or `@preserves` on it,
	// the function says so completely — nothing beyond what `@invalidates` lists
	ctx.refDeclared = false
	ctx.refMayInvalidate = []string{}
	for _, name := range []string{fnKey, clang.Spelling(fn)} {
		if has(ctx.invalidatesParams, name) || has(ctx.preservesParams, name) {
			ctx.refDeclared = true
		}
		ctx.refMayInvalidate = append(ctx.refMayInvalidate, get(ctx.invalidatesParams, name, []string{})...)
	}
	ctx.refExclusive = set[string]{}
	ctx.refReferences = set[string]{}
	exclusive := slices.Concat(get(ctx.uniqueParams, fnKey, []string{}), get(ctx.uniqueParams, clang.Spelling(fn), []string{}))
	ctx.refActive = len(ctx.refSites) > 0 || ctx.refDeclared || ctx.refReturnsDeclared
	if !ctx.refActive {
		return
	}
	var pnames []string
	pi := 0
	for _, p := range collectChildren(fn) {
		if clang.Clang_getCursorKind(p) != clang.CkParmDecl {
			continue
		}
		pi++
		pnames = append(pnames, clang.Spelling(p))
		if slices.Contains(promised, clang.Spelling(p)) || slices.Contains(promised, "$"+strconv.Itoa(pi)) {
			put(&ctx.refPromised, clang.Usr(p), clang.Spelling(p))
		}
		put(&ctx.refParamOf, clang.Usr(p), clang.Spelling(p))
		if slices.Contains(ctx.refReturns, "$"+strconv.Itoa(pi)) {
			ctx.refReturns = append(ctx.refReturns, clang.Spelling(p))
		}
		if slices.Contains(ctx.refMayInvalidate, "$"+strconv.Itoa(pi)) {
			ctx.refMayInvalidate = append(ctx.refMayInvalidate, clang.Spelling(p))
		}
		if slices.Contains(exclusive, clang.Spelling(p)) {
			incl(&ctx.refExclusive, clang.Usr(p))
		}
		if slices.Contains([]int{clang.TyLValueReference, clang.TyRValueReference}, int(canonKind(p))) {
			incl(&ctx.refReferences, clang.Usr(p))
		}
		// a parameter the function is declared to release is one it says it invalidates
		for _, el1_ := range get(ctx.argContracts, fnKey, []tIdxInstrAccessor{}) {
			idx := el1_.idx
			instr := el1_.instr
			if idx == pi-1 && instr == ikFree {
				ctx.refMayInvalidate = append(ctx.refMayInvalidate, clang.Spelling(p))
			}
		}
	}
	for _, n := range promised {
		if n == "this" {
			put(&ctx.refPromised, "this", "this")
		} else if !slices.Contains(pnames, n) && !strings.HasPrefix(n, "$") {
			incl(&ctx.refPromisedGlobals, n)
		}
	}
	ctx.refAggFields = map[string][]tKeySteps{}
	ctx.refLambdas = map[string]clang.CXCursor{}
	var stores []tDeclValue
	var memberStores []tTargetValue
	var braceInits []tDeclInit
	var collect func(ctx *fnCtx, n clang.CXCursor, stores *[]tDeclValue, memberStores *[]tTargetValue, braceInits *[]tDeclInit)
	collect = func(ctx *fnCtx, n clang.CXCursor, stores *[]tDeclValue, memberStores *[]tTargetValue, braceInits *[]tDeclInit) {

		k := clang.Clang_getCursorKind(n)
		kids := collectChildren(n)
		if k == clang.CkVarDecl && slices.Contains([]int{clang.TyLValueReference, clang.TyRValueReference}, int(canonKind(n))) {
			incl(&ctx.refReferences, clang.Usr(n))
		}
		if k == clang.CkVarDecl && len(kids) > 0 && clang.Clang_isExpression(clang.Clang_getCursorKind(kids[len(kids)-1])) != 0 {
			if clang.HasAutomaticStorage(n) {
				if clang.Clang_getCursorKind(refStrip(kids[len(kids)-1])) == clang.CkLambdaExpr {
					// a closure: it holds what it captured, and runs its body wherever it is used
					put(&ctx.refLambdas, clang.Usr(n), refStrip(kids[len(kids)-1]))
					incl(&ctx.refTargets, clang.Usr(n))
				} else if clang.Clang_getCursorKind(unwrap(kids[len(kids)-1])) == 119 {
					*braceInits = append(*braceInits, tDeclInit{n, unwrap(kids[len(kids)-1])})
				} else {
					*stores = append(*stores, tDeclValue{n, kids[len(kids)-1]})
				}
			}
		} else if k == clang.CkBinaryOperator && len(kids) == 2 && ctx.binOperator(n) == "=" {
			l := unwrap(kids[0])
			if clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr && has(ctx.uqLocals, clang.ReferencedUsr(l)) {
				*stores = append(*stores, tDeclValue{clang.Clang_getCursorReferenced(l), kids[1]})
			} else if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(l))) {
				*memberStores = append(*memberStores, tTargetValue{l, kids[1]})
			}
		} else if k == clang.CkCallExpr && clang.Spelling(n) == "operator=" && clang.Clang_Cursor_getNumArguments(n) == 2 {
			l := unwrap(clang.Clang_Cursor_getArgument(n, 0))
			if clang.Clang_getCursorKind(l) == clang.CkDeclRefExpr && has(ctx.uqLocals, clang.ReferencedUsr(l)) {
				*stores = append(*stores, tDeclValue{clang.Clang_getCursorReferenced(l), clang.Clang_Cursor_getArgument(n, 1)})
			}
		} else if k == clang.CkCXXForRangeStmt && len(kids) >= 3 && !clang.IsArrayType(unwrap(kids[len(kids)-2])) {
			// the loop holds iterators into the range for as long as it runs
			region := ctx.refLvalue(kids[len(kids)-2])
			if region.ok {
				region.steps = append(region.steps, []string{".#", "*"}...)
				synth := "range@" + strconv.Itoa(clang.StartOffset(n))
				v := kids[0]
				refers := clang.Clang_getCursorKind(v) == clang.CkVarDecl && refHandle(v) != 0
				incl(&ctx.refTargets, synth)
				if refers {
					incl(&ctx.refTargets, clang.Usr(v))
				}
				var t2_ string
				if refers {
					t2_ = clang.Usr(v)
				} else {
					t2_ = ""
				}
				put(&ctx.refRangeBodies, clang.StartOffset(kids[len(kids)-1]), tSynthDispVarKeyVarDisp{synth, strings.Join(ctx.cursorTokens(kids[len(kids)-2]), ""), t2_, clang.Spelling(v), ctx.refSource(region), clang.StartLine(n)})
			}
		}
		for _, ch := range kids {
			collect(ctx, ch, stores, memberStores, braceInits)
		}
	}
	collect(ctx, body, &stores, &memberStores, &braceInits)
	grown := true
	for grown {
		grown = false
		refersIntoParam := func(ctx *fnCtx, root string, d tSourcesInherits) (result bool) {
			// records that the local `root` refers into what a parameter holds
			if has(ctx.refParamOf, root) {
				return false
			}
			roots := slices.Clone(d.inherits)
			for _, s := range d.sources {
				roots = append(roots, strings.Split(s, refSep)[0])
			}
			for _, r := range roots {
				base := strings.Split(r, "\x1d")[0]
				if has(ctx.refParamOf, base) {
					put(&ctx.refParamOf, root, ctx.refParamOf[base])
					return true
				}
			}
			return result
		}
		for _, b := range braceInits {
			// a local struct or array initialised with braces: followed as a whole
			key := clang.Usr(b.decl) + "\x1d"
			d := ctx.refInitDerivation(b.init)
			if refersIntoParam(ctx, clang.Usr(b.decl), d) {
				grown = true
			}
			if has(ctx.refTargets, key) {
				continue
			}
			if len(d.sources) > 0 || len(d.inherits) > 0 {
				incl(&ctx.refTargets, key)
				k3_ := clang.Usr(b.decl)
				v4_ := ctx.refAggFields[k3_]
				v4_ = append(v4_, tKeySteps{key, make([]string, 0)})
				put(&ctx.refAggFields, k3_, v4_)
				grown = true
			}
		}
		for _, st := range memberStores {
			// a member of a local struct, or an element of a local array, that is given a reference
			slot := ctx.refAggSlot(st.target)
			if len(slot.key) == 0 {
				continue
			}
			d := ctx.refDerivation(st.target, st.value)
			if refersIntoParam(ctx, slot.root, d) {
				grown = true
			}
			if has(ctx.refTargets, slot.key) {
				continue
			}
			if len(d.sources) > 0 || len(d.inherits) > 0 {
				incl(&ctx.refTargets, slot.key)
				k5_ := slot.root
				v6_ := ctx.refAggFields[k5_]
				v6_ = append(v6_, tKeySteps{slot.key, slices.Clone(slot.steps)})
				put(&ctx.refAggFields, k5_, v6_)
				grown = true
			}
		}
		for _, st := range stores {
			key := clang.Usr(st.decl)
			if !has(ctx.refTargets, key) {
				d := ctx.refDerivation(st.decl, st.value)
				if len(d.sources) > 0 || len(d.inherits) > 0 {
					incl(&ctx.refTargets, key)
					grown = true
				}
			}
			if !has(ctx.refParamOf, key) {
				// a local that refers into what a parameter holds
				d := ctx.refDerivation(st.decl, st.value)
				roots := slices.Clone(d.inherits)
				for _, s := range d.sources {
					roots = append(roots, strings.Split(s, refSep)[0])
				}
				for _, r := range roots {
					if has(ctx.refParamOf, r) {
						put(&ctx.refParamOf, key, ctx.refParamOf[r])
						grown = true
						break
					}
				}
			}
			if !has(ctx.refPromised, key) && slices.Contains([]int{1, 2}, refHandle(st.decl)) {
				// a local copy of a pointer into what the function declares it preserves
				var r refPath
				if refHandle(st.decl) == 2 {
					r = ctx.refLvalue(st.value)
				} else {
					r = ctx.refPointee(st.value)
				}
				if !r.ok {
					continue
				}
				name := ctx.refPromised[r.root]
				if len(name) == 0 && r.global && has(ctx.refPromisedGlobals, r.disp) {
					name = r.disp
				}
				if len(name) > 0 {
					put(&ctx.refPromised, key, name)
					grown = true
				}
			}
		}
	}
}

// The function being lowered declares what it may reallocate or release, and here it does
// that to something reached through a parameter or a global the declaration does not name.
func (ctx *fnCtx) refUndeclaredEffect(root string, disp string, global bool, text string, callee string, kind int, line int, outp *[]*stmt) {
	if !ctx.refDeclared {
		return
	}
	name := ctx.refPromised[root]
	if len(name) == 0 {
		name = ctx.refParamOf[root]
	}
	if len(name) == 0 && root == "this" {
		name = "this"
	}
	if len(name) == 0 && global {
		name = disp
	}
	if len(name) == 0 || slices.Contains(ctx.refMayInvalidate, name) {
		return
	}
	*outp = append(*outp, emit(ikRefNotPreserved, line, text, name, kind, "", "", 0, callee, 0))
}

// One call may have reallocated or released what `region` holds. `cls` says who else can
// reach that storage when it cannot be read from `region` itself (a release names the
// pointer, not the block).
func (ctx *fnCtx) refInvalidate(region refPath, text string, callee string, kind int, line int, outp *[]*stmt, cls byte) {
	var t1_ byte
	if cls != (' ') {
		t1_ = cls
	} else {
		t1_ = ctx.refClass(region)
	}
	*outp = append(*outp, emit(ikRefInvalidate, line, text, callee, kind, region.root, strings.Join(region.steps, "/"), 0, string(rune(t1_))+region.disp, 0))
	ctx.refUndeclaredEffect(region.root, region.disp, region.global, text, callee, kind, line, outp)
}

func (ctx *fnCtx) refMethodEffect(decl clang.CXCursor) int {
	// What a method does to the storage its object manages: -1 leaves it in place, 0 may
	// reallocate or release it, 1 nothing says.
	if clang.Clang_CXXMethod_isConst(decl) != 0 {
		return -1
	}
	cls := clang.Spelling(clang.Clang_getCursorSemanticParent(decl))
	m := clang.Spelling(decl)
	for _, name := range []string{cls + "::" + m, m} {
		if slices.Contains(get(ctx.invalidatesParams, name, []string{}), "this") {
			return 0
		}
		if slices.Contains(get(ctx.preservesParams, name, []string{}), "this") {
			return -1
		}
	}
	handle := strings.ToLower(cls)
	// a reference itself: it manages nothing
	if strings.Contains(handle, "iter") || strings.Contains(handle, "string_view") {
		return -1
	}
	if inStd(decl) {
		if slices.Contains(refKeeps, m) {
			return -1
		}
		// a pair, a stream: nothing handed out of it
		if !slices.Contains(refOwners, cls) {
			return -1
		}
		if m == "operator[]" {
			if strings.HasPrefix(cls, "unordered_") {
				return 0
			} else {
				return -1
			}
		}
		if slices.Contains(refInserts, m) {
			if slices.Contains(refNodeBased, cls) {
				return -1
			} else {
				return 0
			}
		}
		if slices.Contains(refChanges, m) {
			return 0
		}
	}
	return 1
}

// What one call may reallocate or release: the storage of the object a method is called on,
// whatever it is handed a writable pointer or reference to, the block it is asked to
// release, and — when it is a function of the program itself — anything reached from a
// global.
func (ctx *fnCtx) refCallEffects(call clang.CXCursor, outp *[]*stmt) {
	decl := clang.Clang_getCursorReferenced(call)
	dk := clang.Clang_getCursorKind(decl)
	line := clang.StartLine(call)
	// an operator call has its object, a variable, where a callee is looked for
	var ind tIsIndirectUsrDisp
	if slices.Contains(refMethodKinds, int(dk)) || (int(dk) == clang.CkFunctionDecl || int(dk) == clang.CkConstructor) {
		ind = tIsIndirectUsrDisp{false, "", ""}
	} else {
		ind = indirectFnptr(call)
	}
	var callee string
	if ind.isIndirect {
		callee = ind.disp
	} else if slices.Contains(refMethodKinds, int(dk)) {
		callee = clang.Spelling(decl)
	} else {
		callee = ctx.effectiveCallee(call)
	}
	names := []string{callee}
	if (slices.Contains(refMethodKinds, int(dk)) || dk == clang.CkFunctionDecl) && len(qualName(decl)) > 0 {
		names = append(names, qualName(decl))
	}
	declares := func(ctx *fnCtx, table map[string][]string, names []string, pname string, pos int) (result bool) {

		for _, n := range names {
			l := slices.Clone(get(table, n, []string{}))
			if len(pname) > 0 && slices.Contains(l, pname) || slices.Contains(l, "$"+strconv.Itoa(pos+1)) {
				return true
			}
		}
		return result
	}
	std := (slices.Contains(refMethodKinds, int(dk)) || (int(dk) == clang.CkFunctionDecl || int(dk) == clang.CkConstructor || int(dk) == clang.CkDestructor)) && inStd(decl)
	calleeDeclared := false
	if !ind.isIndirect {
		for _, n := range names {
			if has(ctx.invalidatesParams, n) || has(ctx.preservesParams, n) {
				calleeDeclared = true
			}
		}
	}
	firstArg := 0
	if slices.Contains(refMethodKinds, int(dk)) {
		o := ctx.refObject(call)
		if o.has {
			if o.operatorForm {
				firstArg = 1
			}
			p := ctx.refObjectPath(call)
			eff := ctx.refMethodEffect(decl)
			if p.ok && eff >= 0 {
				var t3_ string
				if o.implicitThis {
					t3_ = "this"
				} else {
					t3_ = strings.Join(ctx.cursorTokens(o.obj), "")
				}
				ctx.refInvalidate(p, t3_, callee, eff, line, outp, ' ')
			}
		}
	}
	na := int(clang.Clang_Cursor_getNumArguments(call))
	var np int
	if ind.isIndirect {
		np = -1
	} else {
		np = int(clang.Clang_Cursor_getNumArguments(decl))
	}
	before := len(*outp)
	for ai, end_ := firstArg, na; ai < end_; ai++ {
		arg := clang.Clang_Cursor_getArgument(call, uint32(ai))
		pos := ai - firstArg
		var region refPath
		pname := ""
		if pos < np {
			pd := clang.Clang_Cursor_getArgument(decl, uint32(pos))
			pname = clang.Spelling(pd)
			pt := clang.Clang_getCanonicalType(clang.Clang_getCursorType(pd))
			if !slices.Contains([]int{clang.TyPointer, clang.TyLValueReference}, int(pt.Kind)) {
				continue
			}
			if clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(pt)) != 0 {
				continue
			}
			if pt.Kind == clang.TyPointer {
				region = ctx.refPointee(arg)
			} else {
				region = ctx.refLvalue(arg)
			}
		} else {
			at := clang.Clang_getCanonicalType(clang.Clang_getCursorType(arg))
			if at.Kind != clang.TyPointer || clang.Clang_isConstQualifiedType(clang.Clang_getPointeeType(at)) != 0 {
				continue
			}
			region = ctx.refPointee(arg)
		}
		if !region.ok {
			continue
		}
		text := strings.Join(ctx.cursorTokens(arg), "")
		var ci tHasInstrAccessor
		if ind.isIndirect {
			ci = ctx.indirectArgContract(ind.usr, pos)
		} else {
			ci = ctx.argContract(callee, pos)
		}
		if ci.has && ci.instr == ikFree && len(ci.accessor) == 0 || !ind.isIndirect && (has(ctx.deallocators, callee) || has(ctx.customRealloc, callee) || (callee == "realloc" || callee == "reallocarray")) {
			// the block itself is released or moved: exactly what this pointer holds
			if len(region.steps) > 0 && region.steps[len(region.steps)-1] == "*" {
				held := cloneRefPath(region)
				held.steps = held.steps[:len(held.steps)-1]
				ctx.refInvalidate(held, text, callee, 2, line, outp, ctx.refClass(region))
			}
			continue
		}
		kind := 1
		if !ind.isIndirect {
			if declares(ctx, ctx.invalidatesParams, names, pname, pos) {
				kind = 0
			} else if calleeDeclared || has(knownBorrowFns, callee) {
				// a declaration is complete
				continue
			} else if std && slices.Contains(refStdKeeps, callee) {
				continue
			} else if std && slices.Contains(refStdChanges, callee) {
				kind = 0
			}
		}
		ctx.refInvalidate(region, text, callee, kind, line, outp, ' ')
	}
	// a function of the program can reach its globals without being handed anything
	if ind.isIndirect || (((((slices.Contains(refMethodKinds, int(dk)) || (int(dk) == clang.CkFunctionDecl || int(dk) == clang.CkConstructor)) && !std) && clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(decl)) == 0) && !has(knownBorrowFns, callee)) && !has(ctx.deallocators, callee)) && !(slices.Contains(refMethodKinds, int(dk)) && isClosureClass(clang.Clang_getCursorSemanticParent(decl))) {
		// (a closure's call operator is not one of them: its body is read where it runs)
		// ... nor does what it reaches have to be a global: it may be the very object a pointer of
		// this function points into. Only a declaration says what the callee leaves alone.
		var changes []string
		if calleeDeclared {
			var params []string
			{
				var ps []string
				if !ind.isIndirect {
					for i := range int(clang.Clang_Cursor_getNumArguments(decl)) {
						ps = append(ps, clang.Spelling(clang.Clang_Cursor_getArgument(decl, uint32(i))))
					}
				}
				params = slices.Clone(ps)
			}
			for _, n := range names {
				for _, c := range get(ctx.invalidatesParams, n, []string{}) {
					if !slices.Contains(params, c) && !strings.HasPrefix(c, "$") && c != "this" {
						changes = append(changes, c)
					}
				}
			}
		}
		var t7_ int
		if calleeDeclared {
			t7_ = 1
		} else {
			t7_ = 0
		}
		*outp = append(*outp, emit(ikRefInvalidate, line, "", callee, 3, "", "", t7_, strings.Join(changes, ";"), 0))
		if ctx.refDeclared {
			// already reported for an argument of this call
			told := false
			for i, end_ := before, len(*outp); i < end_; i++ {
				if (*outp)[i].kind == stInstr && (*outp)[i].ik == ikRefNotPreserved {
					told = true
				}
			}
			if !calleeDeclared && !told {
				*outp = append(*outp, emit(ikRefNotPreserved, line, callee, "", 1, "", "", 2, callee, 0))
			}
			for _, g := range changes {
				if !slices.Contains(ctx.refMayInvalidate, g) {
					*outp = append(*outp, emit(ikRefNotPreserved, line, g, g, 0, "", "", 0, callee, 0))
				}
			}
		}
	}
}

// The member of a local struct, or the element of a local array, that the lvalue `e` names
// — storage inside the local itself, not something reached through a pointer. Steps are
// `.name` for a member and `[k]` for an element, `[?]` when the index is not a constant;
// `element`: an index is not known, so the slot may be any element.
func (ctx *fnCtx) refAggSlot(e clang.CXCursor) (result tKeyRootStepsElement) {
	u := unwrap(e)
	var steps []string
	for range 16 {
		k := clang.Clang_getCursorKind(u)
		kids := collectChildren(u)
		if k == clang.CkMemberRefExpr {
			if clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) != clang.CkFieldDecl || len(kids) == 0 {
				return result
			}
			toks := ctx.cursorTokens(u)
			if len(toks) >= 2 && toks[len(toks)-2] == "->" {
				return result
			}
			steps = slices.Insert(steps, 0, "."+clang.Spelling(u))
			u = unwrap(kids[0])
		} else if k == clang.CkArraySubscriptExpr {
			if len(kids) != 2 || !clang.IsArrayType(unwrap(kids[0])) {
				return result
			}
			idx := constIntValue(kids[1])
			var t1_ string
			if idx.known {
				t1_ = "[" + strconv.FormatInt(int64(idx.value), 10) + "]"
			} else {
				t1_ = "[?]"
			}
			steps = slices.Insert(steps, 0, t1_)
			u = unwrap(kids[0])
		} else if k == clang.CkDeclRefExpr {
			key := clang.ReferencedUsr(u)
			if len(steps) == 0 || clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) != clang.CkVarDecl || !has(ctx.uqLocals, key) || has(ctx.uqParams, key) {
				return result
			}
			return tKeyRootStepsElement{key + "\x1d" + strings.Join(steps, "/"), key, slices.Clone(steps), slices.Contains(steps, "[?]")}
		} else {
			return result
		}
	}
	return result
}

func refSlotsMeet(a []string, b []string) bool {
	// Can two slots of one local be the same storage, or one contain the other?
	for i := range min(len(a), len(b)) {
		if a[i] == b[i] {
			continue
		}
		if strings.HasPrefix(a[i], "[") && strings.HasPrefix(b[i], "[") && (a[i] == "[?]" || b[i] == "[?]") {
			continue
		}
		return false
	}
	return true
}
