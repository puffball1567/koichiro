package cfront

import (
	"maps"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// The spellings of every token in the cursor's extent.
func (ctx *fnCtx) cursorTokens(c clang.CXCursor) (result []string) {
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	defer disposeTokens(ctx.tu, toks, n)
	arr := toks
	for i := range int(n) {
		result = append(result, clang.Clang_getTokenSpelling(ctx.tu, arr[i]))
	}
	return result
}

func (ctx *fnCtx) foldCond(c clang.CXCursor) tKnownValue {
	// A condition's compile-time value, if it has one: a constant expression (constIntValue),
	// a file-scope `static` integer variable PROVABLY constant in this TU (foldedStatics), a
	// `static` function whose whole body is `return <const>;` (foldedFns), and comparisons /
	// logical connectives over those. Sound: a `static` object or function is invisible outside
	// the TU, and the pre-scan admits a variable only if nothing in the TU assigns, increments
	// or takes the address of it — so its value IS its initialiser. Anything else is unknown, so
	// a genuine runtime branch is never folded away.
	if v, ok := ctx.valueOf(c); ok {
		return ctx.foldCond(v)
	}
	v := constIntValue(c)
	if v.known {
		return v
	}
	u := unwrap(c)
	switch clang.Clang_getCursorKind(u) {
	case clang.CkDeclRefExpr:
		k := clang.ReferencedUsr(u)
		if has(ctx.foldedStatics, k) {
			return tKnownValue{true, ctx.foldedStatics[k]}
		}
	case clang.CkCallExpr:
		k := clang.ReferencedUsr(u)
		if has(ctx.foldedFns, k) && len(collectChildren(u)) <= 1 {
			return tKnownValue{true, ctx.foldedFns[k]}
		}
	case clang.CkUnaryOperator:
		if ctx.firstTokenSpelling(u) == "!" {
			kids := collectChildren(u)
			if len(kids) == 1 {
				a := ctx.foldCond(kids[0])
				if a.known {
					var t1_ int64
					if a.value == 0 {
						t1_ = 1
					} else {
						t1_ = 0
					}
					return tKnownValue{true, t1_}
				}
			}
		}
	case clang.CkBinaryOperator:
		kids := collectChildren(u)
		if len(kids) == 2 {
			op := ctx.binOperator(u)
			a := ctx.foldCond(kids[0])
			b := ctx.foldCond(kids[1])
			if a.known && b.known {
				switch op {
				case "==":
					var t2_ int64
					if a.value == b.value {
						t2_ = 1
					} else {
						t2_ = 0
					}
					return tKnownValue{true, t2_}
				case "!=":
					var t3_ int64
					if a.value != b.value {
						t3_ = 1
					} else {
						t3_ = 0
					}
					return tKnownValue{true, t3_}
				case "<":
					var t4_ int64
					if a.value < b.value {
						t4_ = 1
					} else {
						t4_ = 0
					}
					return tKnownValue{true, t4_}
				case "<=":
					var t5_ int64
					if a.value <= b.value {
						t5_ = 1
					} else {
						t5_ = 0
					}
					return tKnownValue{true, t5_}
				case ">":
					var t6_ int64
					if a.value > b.value {
						t6_ = 1
					} else {
						t6_ = 0
					}
					return tKnownValue{true, t6_}
				case ">=":
					var t7_ int64
					if a.value >= b.value {
						t7_ = 1
					} else {
						t7_ = 0
					}
					return tKnownValue{true, t7_}
				case "&&":
					var t8_ int64
					if a.value != 0 && b.value != 0 {
						t8_ = 1
					} else {
						t8_ = 0
					}
					return tKnownValue{true, t8_}
				case "||":
					var t9_ int64
					if a.value != 0 || b.value != 0 {
						t9_ = 1
					} else {
						t9_ = 0
					}
					return tKnownValue{true, t9_}
				default:
				}
			}
		}
	default:
	}
	return tKnownValue{false, 0}
}

func (ctx *fnCtx) forCondCursor(c clang.CXCursor, kids []clang.CXCursor, bodyCur clang.CXCursor, hasBody bool) tFoundAbsentCur {
	// A `for`'s controlling condition. libclang lists a ForStmt's children in source order with
	// no marker saying which is init / cond / inc, so the header's own semicolons place them: the
	// condition is the child starting between the first and the second `;` of `for (…;…;…)`.
	// `absent` is `for (…; ; …)` — no condition clause at all. Neither flag is set for a header
	// that does not tokenize into three clauses (a macro-hidden loop), so nothing is folded there.
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	defer disposeTokens(ctx.tu, toks, n)
	arr := toks
	depth := 0
	// source offsets of the header's top-level `;`
	var semis []int
loop170:
	for i := range int(n) {
		switch clang.Clang_getTokenSpelling(ctx.tu, arr[i]) {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				break loop170
			}
		case ";":
			if depth == 1 {
				semis = append(semis, clang.OffsetOf(clang.Clang_getTokenLocation(ctx.tu, arr[i])))
				if len(semis) == 2 {
					break loop170
				}
			}
		default:
		}
	}
	if len(semis) < 2 {
		return tFoundAbsentCur{false, false, c}
	}
	for _, ch := range kids {
		if hasBody && clang.Clang_equalCursors(ch, bodyCur) != 0 {
			continue
		}
		so := clang.StartOffset(ch)
		if so > semis[0] && so < semis[1] {
			return tFoundAbsentCur{true, false, ch}
		}
	}
	return tFoundAbsentCur{false, true, c}
}

// oneTurn tells whether a loop counts through exactly one value: `for (i = 0; i < 1; i++)`, where
// only the step writes the local `i`.
func (ctx *fnCtx) oneTurn(kids []clang.CXCursor) bool {
	if len(kids) != 4 {
		return false
	}
	var decl clang.CXCursor
	var from tKnownValue
	first := collectChildren(kids[0])
	switch {
	case clang.Clang_getCursorKind(kids[0]) == clang.CkDeclStmt && len(first) == 1 && len(collectChildren(first[0])) > 0:
		decl = first[0]
		parts := collectChildren(decl)
		from = constIntValue(parts[len(parts)-1])
	case clang.Clang_getCursorKind(kids[0]) == clang.CkBinaryOperator && len(first) == 2 && ctx.binOperator(kids[0]) == "=" && clang.Clang_getCursorKind(unwrap(first[0])) == clang.CkDeclRefExpr:
		decl = clang.Clang_getCursorReferenced(unwrap(first[0]))
		from = constIntValue(first[1])
	default:
		return false
	}
	if clang.Clang_getCursorKind(decl) != clang.CkVarDecl || !clang.HasAutomaticStorage(decl) || !clang.IsIntegerType(decl) ||
		clang.Clang_isVolatileQualifiedType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(decl))) != 0 {
		return false
	}
	key := clang.Usr(decl)
	names := func(e clang.CXCursor) bool {
		u := unwrap(e)
		return clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && clang.Usr(clang.Clang_getCursorReferenced(u)) == key
	}
	test := unwrap(kids[1])
	sides := collectChildren(test)
	if clang.Clang_getCursorKind(test) != clang.CkBinaryOperator || len(sides) != 2 || !names(sides[0]) {
		return false
	}
	to := constIntValue(sides[1])
	switch ctx.binOperator(test) {
	case "<", "!=":
		to.value--
	case "<=":
	default:
		return false
	}
	if !from.known || !to.known || from.value != to.value {
		return false
	}
	name := clang.Spelling(decl)
	if step := strings.Join(ctx.cursorTokens(kids[2]), ""); step != name+"++" && step != "++"+name && step != name+"+=1" {
		return false
	}
	// nothing else writes it: not by name in the body, and not through its address anywhere
	var written func(n clang.CXCursor, inBody bool) bool
	written = func(n clang.CXCursor, inBody bool) bool {
		inBody = inBody || clang.Clang_equalCursors(n, kids[3]) != 0
		parts := collectChildren(n)
		switch k := clang.Clang_getCursorKind(n); k {
		case clang.CkLambdaExpr, 215: // inline assembly
			return true
		case clang.CkUnaryOperator:
			if len(parts) == 1 && names(parts[0]) && (inBody || ctx.firstTokenSpelling(n) == "&") {
				return true
			}
		case clang.CkBinaryOperator, clang.CkCompoundAssign:
			if inBody && len(parts) == 2 && names(parts[0]) && (k == clang.CkCompoundAssign || ctx.binOperator(n) == "=") {
				return true
			}
		case clang.CkCallExpr, clang.CkVarDecl, clang.CkInitListExpr:
			if ctx.isCpp && slices.ContainsFunc(parts, names) {
				return true
			}
		}
		return slices.ContainsFunc(parts, func(ch clang.CXCursor) bool { return written(ch, inBody) })
	}
	return !written(clang.Clang_getCursorSemanticParent(decl), false)
}

func (ctx *fnCtx) clearsItsTest(cond clang.CXCursor, body clang.CXCursor) bool {
	// `while (go) { …; go = 0; }`: every turn that comes to its end has set the local that the
	// test reads to zero, so there is no second one. Holds for a local nothing else can write —
	// its address is not taken, and it is not handed on where it could be taken by reference —
	// and a body whose end is reached only through the assignment.
	v := unwrap(cond)
	if clang.Clang_getCursorKind(v) != clang.CkDeclRefExpr {
		return false
	}
	decl := clang.Clang_getCursorReferenced(v)
	if clang.Clang_getCursorKind(decl) != clang.CkVarDecl && clang.Clang_getCursorKind(decl) != clang.CkParmDecl {
		return false
	}
	if clang.Clang_getCursorKind(decl) == clang.CkVarDecl && !clang.HasAutomaticStorage(decl) {
		return false
	}
	if !clang.IsIntegerType(decl) || clang.Clang_isVolatileQualifiedType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(decl))) != 0 {
		return false
	}
	key := clang.Usr(decl)
	names := func(e clang.CXCursor) bool {

		u := unwrap(e)
		return clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr && clang.Usr(clang.Clang_getCursorReferenced(u)) == key
	}
	var mentions func(n clang.CXCursor) (result bool)
	mentions = func(n clang.CXCursor) (result bool) {

		if names(n) {
			return true
		}
		for _, ch := range collectChildren(n) {
			if mentions(ch) {
				return true
			}
		}
		return result
	}
	var jumps func(n clang.CXCursor) (result bool)
	jumps = func(n clang.CXCursor) (result bool) {

		if slices.Contains([]int{clang.CkContinueStmt, clang.CkGotoStmt, clang.CkIndirectGotoStmt, clang.CkLabelStmt}, int(clang.Clang_getCursorKind(n))) {
			return true
		}
		for _, ch := range collectChildren(n) {
			if jumps(ch) {
				return true
			}
		}
		return result
	}
	var reachable func(ctx *fnCtx, n clang.CXCursor) (result bool)
	reachable = func(ctx *fnCtx, n clang.CXCursor) (result bool) {
		// Can something other than an assignment by name come to write it?
		k := clang.Clang_getCursorKind(n)
		// 215: inline assembly
		if k == clang.CkLambdaExpr || k == 215 {
			return mentions(n)
		}
		kids := collectChildren(n)
		if k == clang.CkUnaryOperator && len(kids) == 1 && names(kids[0]) && ctx.firstTokenSpelling(n) == "&" {
			return true
		}
		if ctx.isCpp && (int(k) == clang.CkCallExpr || int(k) == clang.CkVarDecl || int(k) == clang.CkInitListExpr) {
			for _, ch := range kids {
				if names(ch) {
					return true
				}
			}
		}
		for _, ch := range kids {
			if reachable(ctx, ch) {
				return true
			}
		}
		return result
	}
	if clang.Clang_getCursorKind(body) != clang.CkCompoundStmt || jumps(body) {
		return false
	}
	stmts := collectChildren(body)
	cleared := -1
	for i, st := range stmts {
		if clang.Clang_getCursorKind(st) != clang.CkBinaryOperator || ctx.binOperator(st) != "=" {
			continue
		}
		kids := collectChildren(st)
		if len(kids) == 2 && names(kids[0]) {
			value := constIntValue(kids[1])
			if value.known && value.value == 0 {
				cleared = i
			}
		}
	}
	if cleared < 0 {
		return false
	}
	for i, end_ := cleared+1, len(stmts); i < end_; i++ {
		if mentions(stmts[i]) {
			return false
		}
	}
	return !reachable(ctx, clang.Clang_getCursorSemanticParent(decl))
}

func (ctx *fnCtx) loopTripFacts(c clang.CXCursor, k int32, kids []clang.CXCursor, bodyCur clang.CXCursor, hasBody bool) tAtLeastOnceContExitsAtMostOnce {
	// What a loop's controlling test says about how often its body runs, when that test has a
	// compile-time value (see foldCond: an absent condition, a literal, a TU-private `static
	// const`, a comparison of those). Anything not provably constant is a genuine 0+-trip loop
	// and gets none of these.
	//
	// `while (1)` / `for (;;)`  — enters unconditionally, and `continue` always re-enters, so
	// the loop is left only by break / goto / return.
	// `do … while (cond)`       — enters unconditionally; `continue` jumps to the test, which
	// may be false, so it is an exit edge too.
	// `do … while (0)`          — the standard multi-statement macro wrapper: runs exactly once.
	// `while (go) { …; go = 0; }` — runs at most once (see clearsItsTest).
	//
	// Without the first, `while (1) { p = malloc(…); … break; }` reads as "the allocation may be
	// skipped and the release may never run" — a leak the program cannot produce. Without the
	// last, `do { … free(p); } while (0)` reads as a double free of itself across a back edge
	// that does not exist.
	var cond clang.CXCursor
	hasCond := false
	noCond := false
	switch k {
	case clang.CkDoStmt:
		// children are [body, cond]
		if len(kids) >= 2 && !(hasBody && clang.Clang_equalCursors(kids[len(kids)-1], bodyCur) != 0) {
			cond = kids[len(kids)-1]
			hasCond = true
		}
		var cv tKnownValue
		if hasCond {
			cv = ctx.foldCond(cond)
		} else {
			cv = tKnownValue{false, 0}
		}
		return tAtLeastOnceContExitsAtMostOnce{true, !(cv.known && cv.value != 0), cv.known && cv.value == 0}
	case clang.CkWhileStmt:
		if len(kids) >= 2 {
			// children are [cond, body]; a C++ condition-variable declaration never folds.
			cond = kids[len(kids)-2]
			hasCond = true
		}
	case clang.CkForStmt:
		fc := ctx.forCondCursor(c, kids, bodyCur, hasBody)
		cond = fc.cur
		hasCond = fc.found
		noCond = fc.absent
	default:
	}
	if k == clang.CkForStmt && hasBody && ctx.oneTurn(kids) {
		return tAtLeastOnceContExitsAtMostOnce{true, true, true}
	}
	constTrue := noCond || hasCond && func() bool {
		cv := ctx.foldCond(cond)
		return cv.known && cv.value != 0
	}()
	return tAtLeastOnceContExitsAtMostOnce{constTrue, false, !constTrue && k == clang.CkWhileStmt && hasCond && hasBody && ctx.clearsItsTest(cond, bodyCur)}
}

var stdContainers = set[string]{"array": true, "deque": true, "forward_list": true, "list": true, "map": true, "multimap": true, "multiset": true, "priority_queue": true, "queue": true, "set": true, "stack": true, "unordered_map": true, "unordered_multimap": true, "unordered_multiset": true, "unordered_set": true, "vector": true}

// The standard sequence / associative containers, as a BUILT-IN vocabulary item (like
// unique_ptr / malloc): one holding RAW pointers releases nothing when it dies, so an owned
// pointer put into a local one leaks at scope exit unless something takes it out. A user
// class is NOT assumed to behave this way (its destructor may well delete the elements) —
// passing an owned pointer to one stays the ordinary uncontracted escape.
var containerAdders = set[string]{"emplace": true, "emplace_back": true, "emplace_front": true, "insert": true, "push": true, "push_back": true, "push_front": true}

var containerReaders = set[string]{"at": true, "back": true, "front": true, "operator[]": true, "top": true}

func (ctx *fnCtx) containerSlot(obj clang.CXCursor) tHasKeyDisp {
	// The synthetic element slot of a STANDARD container object: `<objKey>::[]`, one slot for
	// all its elements (index-insensitive — `v[0]` and `v[1]` share it, so koichiro never claims a
	// precise per-element fact it cannot know).
	r := ownerRef(obj)
	if !r.has {
		return tHasKeyDisp{false, "", ""}
	}
	tn := raiiBaseName(clang.Clang_getTypeSpelling(clang.Clang_getCursorType(unwrap(obj))))
	if !has(stdContainers, tn) {
		return tHasKeyDisp{false, "", ""}
	}
	return tHasKeyDisp{true, r.key + "::[]", r.disp + "[]"}
}

func containerObjectOf(e clang.CXCursor) clang.CXCursor {
	// The object a container accessor call acts on: `v[i]` / `v.at(i)` is a member CallExpr whose
	// first child is a MemberRefExpr on the object (or, for `operator[]`, the object itself).
	kids := collectChildren(e)
	if len(kids) == 0 {
		return e
	}
	first := unwrap(kids[0])
	if clang.Clang_getCursorKind(first) == clang.CkMemberRefExpr {
		mk := collectChildren(first)
		if len(mk) >= 1 {
			return mk[0]
		}
	}
	return first
}

func (ctx *fnCtx) containerStoreTarget(lhs clang.CXCursor) tHasSlotKeySlotDispBaseKey {
	// `m[k] = p` — an assignment THROUGH a standard container's element accessor: the container's
	// element slot, and the container variable it belongs to.
	if clang.Clang_getCursorKind(lhs) != clang.CkCallExpr || !has(containerReaders, clang.Spelling(lhs)) {
		return tHasSlotKeySlotDispBaseKey{false, "", "", ""}
	}
	obj := containerObjectOf(lhs)
	slot := ctx.containerSlot(obj)
	if !slot.has {
		return tHasSlotKeySlotDispBaseKey{false, "", "", ""}
	}
	return tHasSlotKeySlotDispBaseKey{true, slot.key, slot.disp, ownerRef(obj).key}
}

func (ctx *fnCtx) holdsMemoryOp(c clang.CXCursor) bool {
	// Does this subtree allocate or release? (a `new` / `delete`, an allocator or a declared
	// deallocator call). Decides whether an unmodelled construct is inert or must be refused.
	k := clang.Clang_getCursorKind(c)
	if k == clang.CkCXXNewExpr || k == clang.CkCXXDeleteExpr {
		return true
	}
	if k == clang.CkCallExpr && (slices.Contains(allocators, clang.Spelling(c)) || has(ctx.deallocators, clang.Spelling(c))) {
		return true
	}
	for _, ch := range collectChildren(c) {
		if ctx.holdsMemoryOp(ch) {
			return true
		}
	}
	return false
}

func (ctx *fnCtx) declSaysNothrow(decl clang.CXCursor) bool {
	// A `noexcept(<expr>)` specification libclang reports only as "computed" — it does not
	// evaluate the expression. Read the declaration's own tokens for the two forms that are
	// literally true: `noexcept(true)`, and glibc's `__THROW` / `__THROWNL` (which expand to
	// it and mark every libc function — malloc / free / memcpy ...). Anything else stays "may
	// throw" (default-red: `noexcept(false)` or a dependent expression is not a proof).
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(decl), &toks, &n)
	defer disposeTokens(ctx.tu, toks, n)
	arr := toks
	var words []string
	for i := range int(n) {
		words = append(words, clang.Clang_getTokenSpelling(ctx.tu, arr[i]))
	}
	for i, w := range words {
		if w == "__THROW" || w == "__THROWNL" {
			return true
		}
		if w == "noexcept" && i+3 < len(words) && words[i+1] == "(" && words[i+2] == "true" && words[i+3] == ")" {
			return true
		}
	}
	return false
}

func normExcType(s string) string {
	// An exception type for handler matching: canonical, minus const / volatile / reference
	// decoration and spacing — `const std::bad_alloc &` and `std::bad_alloc` are the same catch.
	t := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "const ", ""), "volatile ", ""), "&", "")
	return strip(t)
}

func (ctx *fnCtx) catchType(catchStmt clang.CXCursor) string {
	// What a `catch` clause names: "..." for `catch (...)` (the `...` token — libclang exposes no
	// exception-declaration kind for it), else the caught type — from the exception declaration
	// cursor when there is one (canonical, so a typedef / `using` resolves), or from the tokens
	// between the parentheses for an unnamed `catch (T)`.
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(catchStmt), &toks, &n)
	defer disposeTokens(ctx.tu, toks, n)
	arr := toks
	var words []string
	for i := range int(n) {
		words = append(words, clang.Clang_getTokenSpelling(ctx.tu, arr[i]))
	}
	if len(words) >= 3 && words[2] == "..." {
		return "..."
	}
	for _, k := range collectChildren(catchStmt) {
		if clang.Clang_getCursorKind(k) == clang.CkVarDecl {
			return normExcType(clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(k))))
		}
	}
	var inner []string
	i := 2
	for i < len(words) && words[i] != ")" {
		inner = append(inner, words[i])
		i++
	}
	return normExcType(strings.Join(inner, " "))
}

func thrownType(c clang.CXCursor) string {
	// The canonical type of a `throw e` operand ("" for a bare re-throw `throw;`).
	kids := collectChildren(c)
	if len(kids) == 0 {
		return ""
	}
	return normExcType(clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(unwrap(kids[0])))))
}

var cLibraryNothrow = []string{"malloc", "calloc", "realloc", "free", "aligned_alloc", "abort", "_Exit", "getenv", "abs", "labs", "llabs", "div", "ldiv", "lldiv", "rand", "srand", "atoi", "atol", "atoll", "atof", "strtol", "strtoul", "strtoll", "strtoull", "strtod", "strtof", "strtold", "memcpy", "memmove", "memset", "memcmp", "memchr", "strlen", "strcmp", "strncmp", "strcoll", "strxfrm", "strcpy", "strncpy", "strcat", "strncat", "strchr", "strrchr", "strstr", "strspn", "strcspn", "strpbrk", "strtok", "strerror", "wcslen", "wcscmp", "wcsncmp", "wcscpy", "wcsncpy", "wcscat", "wcsncat", "wcschr", "wcsrchr", "wcsstr", "wcsspn", "wcscspn", "wcspbrk", "wcstok", "wcstol", "wcstoul", "wcstoll", "wcstoull", "wcstod", "wcstof", "wmemcpy", "wmemmove", "wmemset", "wmemcmp", "wmemchr", "isalnum", "isalpha", "isblank", "iscntrl", "isdigit", "isgraph", "islower", "isprint", "ispunct", "isspace", "isupper", "isxdigit", "tolower", "toupper", "sprintf", "snprintf", "vsprintf", "vsnprintf", "sscanf", "vsscanf"}

// Functions of the C standard library that call nothing of the program's: memory, strings,
// characters and conversions. C++ requires that they do not throw ([res.on.exception.handling]);
// glibc says so on each declaration, the libraries of macOS and Windows do not. The functions
// that take a callback (`qsort`, `bsearch`) and those that do input or output are not here.
func isCLibraryNothrow(decl clang.CXCursor) bool {
	// Is this the C library's own declaration of one of the functions above? It is declared in
	// a system header, outside any namespace or class, under that name.
	if clang.Clang_getCursorKind(decl) != clang.CkFunctionDecl {
		return false
	}
	if clang.Clang_Location_isInSystemHeader(clang.Clang_getCursorLocation(decl)) == 0 {
		return false
	}
	if slices.Contains([]int{clang.CkNamespace, clang.CkClassDecl, clang.CkStructDecl}, int(clang.Clang_getCursorKind(clang.Clang_getCursorSemanticParent(decl)))) {
		return false
	}
	return slices.Contains(cLibraryNothrow, clang.Spelling(decl))
}

func (ctx *fnCtx) mayThrow(call clang.CXCursor) bool {
	// Can control leave the caller through this call by unwinding? C++ with exceptions on
	// only. The proof is the callee's DECLARED exception specification, read from the
	// referenced declaration (`noexcept`, `throw()`, `__attribute__((nothrow))`, a literally
	// true computed form) or the `@nothrow` vouch on its name, or that the callee is a function
	// of the C library the language says does not throw. No specification = may throw:
	// declared, not inferred from the callee's body.
	if !ctx.exceptionsOn {
		return false
	}
	return !has(ctx.nothrowFuncs, clang.Spelling(call)) && ctx.functionMayThrow(calledDecl(call))
}

// functionMayThrow is mayThrow for a call of a declaration.
func (ctx *fnCtx) functionMayThrow(r clang.CXCursor) bool {
	if !ctx.exceptionsOn || has(ctx.nothrowFuncs, clang.Spelling(r)) {
		return false
	}
	if isCLibraryNothrow(r) {
		return false
	}
	switch int(clang.Clang_getCursorExceptionSpecificationType(r)) {
	case 1, 4, 9:
		return false
	case 5:
		return !ctx.declSaysNothrow(r)
	default:
		return true
	}
}

// throw() / noexcept / nothrow attribute
// noexcept(expr): only a literally-true form counts
// none / dynamic / unevaluated / not a function
func (ctx *fnCtx) newMayThrow(e clang.CXCursor) bool {
	// A plain `new T(...)` may throw std::bad_alloc; `new (std::nothrow) T(...)` returns null.
	// `@nothrow(new)` declares the project's allocation-failure policy — OOM terminates, `new`
	// never unwinds — so every plain `new` counts as nothrow without rewriting each site.
	if !ctx.exceptionsOn || has(ctx.nothrowFuncs, "new") {
		return false
	}
	for _, k := range collectChildren(e) {
		if clang.Spelling(unwrap(k)) == "nothrow" {
			return false
		}
	}
	return true
}

// The unwinding exits inside an expression whose ownership effects are NOT lowered (an
// RAII owner's initializer: `auto sp = std::make_shared<int>(1)`, `unique_ptr<int> up(new
// int)`) — a factory or `new` that throws assigns nothing, but every raw owner already
// held is lost on that path, so the exits are still emitted.
func (ctx *fnCtx) scanMayThrow(c clang.CXCursor, outp *[]*stmt) {
	u := unwrap(c)
	k := clang.Clang_getCursorKind(u)
	if k == clang.CkCallExpr && ctx.mayThrow(u) {
		*outp = append(*outp, emit(ikMayThrow, clang.StartLine(u), clang.Spelling(u), "", 0, "", "", 0, "", 0))
	} else if k == clang.CkCXXNewExpr && ctx.newMayThrow(u) {
		*outp = append(*outp, emit(ikMayThrow, clang.StartLine(u), "new", "", 0, "", "", 0, "", 0))
	}
	for _, ch := range collectChildren(u) {
		ctx.scanMayThrow(ch, outp)
	}
}

func indirectFnptr(call clang.CXCursor) tIsIndirectUsrDisp {
	// If `call` goes THROUGH a function pointer (a var / param fnptr, or a struct-field fnptr), the
	// pointer's decl USR (what `@calls` binds to) + display; else isIndirect=false. A DIRECT call
	// (callee references a ckFunctionDecl) is not indirect. (v3 stage 4.)
	kids := collectChildren(call)
	if len(kids) == 0 {
		return tIsIndirectUsrDisp{false, "", ""}
	}
	// a CONSTRUCTOR call's children are all ARGUMENTS (no callee-ref child): its first argument
	// is the source object, never a function pointer being called through
	if clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(call)) == clang.CkConstructor {
		return tIsIndirectUsrDisp{false, "", ""}
	}
	callee := unwrap(kids[0])
	// `(*fp)(x)` is `fp(x)`: dereferencing a function pointer is a no-op in C, and the explicit
	// form is what allocator macros expand to (zlib's ZALLOC, and the same shape elsewhere)
	for clang.Clang_getCursorKind(callee) == clang.CkUnaryOperator {
		inner := collectChildren(callee)
		if len(inner) != 1 {
			break
		}
		callee = unwrap(inner[0])
	}
	switch clang.Clang_getCursorKind(callee) {
	case clang.CkDeclRefExpr:
		rk := clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(callee))
		if rk == clang.CkVarDecl || rk == clang.CkParmDecl {
			// a function-pointer variable / parameter
			return tIsIndirectUsrDisp{true, clang.ReferencedUsr(callee), clang.Spelling(callee)}
		}
	case clang.CkMemberRefExpr:
		if clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(callee)) == clang.CkFieldDecl {
			// a fnptr FIELD `c->cb`
			return tIsIndirectUsrDisp{true, clang.ReferencedUsr(callee), clang.Spelling(callee)}
		}
	default:
	}
	return tIsIndirectUsrDisp{false, "", ""}
}

// Every cursor kind that is a function-like DEFINITION carrying a body: a free function, a
// member function (ctor / dtor / method / conversion), or a function template (its
// uninstantiated body is still a real AST and lowers like any other). Anything here that
// the collector skipped would be a body koichiro never looked at — silently GREEN.
var longjmpCallees = []string{"longjmp", "_longjmp", "siglongjmp", "__builtin_longjmp", "__longjmp_chk"}

// the C library's non-local jumps (glibc's fortified `longjmp` is `__longjmp_chk`)
var setjmpCallees = []string{"setjmp", "_setjmp", "sigsetjmp", "__sigsetjmp", "__builtin_setjmp"}

// ... and the calls that set a landing site (glibc's `setjmp` macro expands to `_setjmp`)
func (ctx *fnCtx) trustedTargets(usr string) (result set[string]) {
	// The declared `@calls` set of a function pointer, if every store into it keeps the set. A set
	// that a store breaks says nothing about where a call through the pointer goes.
	if has(ctx.fnptrBroken, usr) {
		return result
	}
	return maps.Clone(ctx.fnptrTargets[usr])
}

func (ctx *fnCtx) longjmpKind(call clang.CXCursor) int {
	// Can control leave the caller through this call by a non-local jump? 2: always (`longjmp`
	// itself); 1: it may (the callee is declared `@longjmps`, by name or on its declaration, or
	// a function pointer whose `@calls` targets include one); 0: no. Declared, not inferred:
	// an undeclared callee is taken to return, and its own body is what must declare it.
	r := clang.Clang_getCursorReferenced(call)
	name := clang.Spelling(call)
	if slices.Contains(longjmpCallees, name) || slices.Contains(longjmpCallees, clang.Spelling(r)) {
		return 2
	}
	if has(ctx.longjmpFuncs, name) || has(ctx.longjmpFuncs, clang.Spelling(r)) || has(ctx.longjmpFuncs, qualName(r)) {
		return 1
	}
	ind := indirectFnptr(call)
	if ind.isIndirect {
		for _, t := range sortedKeys(ctx.trustedTargets(ind.usr)) {
			if has(ctx.longjmpFuncs, t) || slices.Contains(longjmpCallees, t) {
				return 1
			}
		}
	}
	return 0
}

func (ctx *fnCtx) exprText(c clang.CXCursor) string {
	// An expression as written, whitespace dropped — how two jmp_buf expressions are compared.
	return strings.Join(ctx.cursorTokens(c), "")
}

// The arguments of the first parenthesised list at or after token `start`.
func argsAfter(toks []string, start int) (result []string) {
	open := -1
	for i, end_ := start, len(toks); i < end_; i++ {
		if toks[i] == "(" {
			open = i
			break
		}
	}
	if open < 0 {
		return result
	}
	depth := 0
	cur := ""
	for i, end_ := open+1, len(toks); i < end_; i++ {
		t := toks[i]
		if t == "(" || t == "[" || t == "{" {
			depth++
		} else if t == ")" || t == "]" || t == "}" {
			if depth == 0 {
				if len(cur) > 0 || len(result) > 0 {
					result = append(result, cur)
				}
				return result
			}
			depth--
		} else if t == "," && depth == 0 {
			result = append(result, cur)
			cur = ""
			continue
		}
		cur += t
	}
	return result
}

func (ctx *fnCtx) writtenArgs(call clang.CXCursor) []string {
	// A call's arguments as written at the call site, whitespace dropped. Read from the call's
	return argsAfter(ctx.cursorTokens(call), 0)
}

// own tokens rather than from each argument's cursor: when the call or an argument is a macro
// (glibc's `setjmp`, libpng's `png_jmpbuf`), an argument's extent can point into the macro's
// definition instead of the source the programmer wrote.

// The jmp_buf a call jumps to, as written at this call ("" when not declared): `longjmp`'s
// first argument, or the callee's declared target with `$N` and its parameter names replaced
// by this call's arguments.
func (ctx *fnCtx) longjmpTarget(call clang.CXCursor, kind int) (result string) {
	args := ctx.writtenArgs(call)
	if kind == 2 {
		if len(args) > 0 {
			return args[0]
		} else {
			return ""
		}
	}
	r := clang.Clang_getCursorReferenced(call)
	tmpl := ""
	for _, key := range []string{clang.Spelling(call), clang.Spelling(r), qualName(r)} {
		if has(ctx.longjmpTargets, key) {
			tmpl = ctx.longjmpTargets[key]
			break
		}
	}
	if len(tmpl) == 0 {
		return ""
	}
	var params []string
	for _, ch := range collectChildren(r) {
		if clang.Clang_getCursorKind(ch) == clang.CkParmDecl {
			params = append(params, clang.Spelling(ch))
		}
	}
	i := 0
	for i < len(tmpl) {
		ch := tmpl[i]
		if ch == '$' && i+1 < len(tmpl) && isDigit(tmpl[i+1]) {
			j := i + 1
			for j < len(tmpl) && isDigit(tmpl[j]) {
				j++
			}
			k := parseInt(tmpl[i+1:j]) - 1
			// names an argument the call does not have
			if k < 0 || k >= len(args) {
				return ""
			}
			result += args[k]
			i = j
		} else if isAlphaAscii(ch) || ch == '_' {
			j := i
			for j < len(tmpl) && (isAlphaNumeric(tmpl[j]) || tmpl[j] == '_') {
				j++
			}
			word_ := tmpl[i:j]
			k := slices.Index(params, word_)
			var t1_ string
			if k >= 0 && k < len(args) {
				t1_ = args[k]
			} else {
				t1_ = word_
			}
			result += t1_
			i = j
		} else if ch == ' ' || ch == '\t' || ch == '\x0b' || ch == '\r' || ch == '\n' || ch == '\x0c' {
			i++
		} else {
			result += string(rune(ch))
			i++
		}
	}
	return result
}

func isSetjmpCall(c clang.CXCursor) bool {
	u := unwrap(c)
	return clang.Clang_getCursorKind(u) == clang.CkCallExpr && (slices.Contains(setjmpCallees, clang.Spelling(u)) || slices.Contains(setjmpCallees, clang.Spelling(clang.Clang_getCursorReferenced(u))))
}

// Is this `if` a landing site — a setjmp as its whole condition, in one of the forms the C
// standard allows: `setjmp(b)`, `!setjmp(b)`, `setjmp(b) == 0` / `!= 0`? `thenLands`: the
// THEN branch is the one a longjmp returns into.
func (ctx *fnCtx) landingCondition(ifStmt clang.CXCursor) (result tOkCallThenLands) {
	result.call = ifStmt
	kids := collectChildren(ifStmt)
	if len(kids) < 2 {
		return result
	}
	c := unwrap(kids[0])
	if isSetjmpCall(c) {
		return tOkCallThenLands{true, unwrap(c), true}
	}
	k := collectChildren(c)
	if clang.Clang_getCursorKind(c) == clang.CkUnaryOperator && ctx.firstTokenSpelling(c) == "!" && len(k) == 1 && isSetjmpCall(k[0]) {
		return tOkCallThenLands{true, unwrap(k[0]), false}
	}
	if clang.Clang_getCursorKind(c) == clang.CkBinaryOperator && len(k) == 2 {
		op := ctx.binOperator(c)
		if op == "==" || op == "!=" {
			for _, el1_ := range []tF0F13{tF0F13{k[0], k[1]}, tF0F13{k[1], k[0]}} {
				call := el1_.f0
				other := el1_.f1
				v := constIntValue(unwrap(other))
				if isSetjmpCall(call) && v.known && v.value == 0 {
					return tOkCallThenLands{true, unwrap(call), op == "!="}
				}
			}
		}
	}
	return result
}

func switchSetjmp(c clang.CXCursor) tOkCall {
	// Is this `switch` on a setjmp — `switch (setjmp(b))`, the call as its whole condition?
	kids := collectChildren(c)
	if len(kids) >= 2 && isSetjmpCall(kids[0]) {
		return tOkCall{true, unwrap(kids[0])}
	}
	return tOkCall{false, c}
}

// The landing sites of one function body, numbered, with what decides where a jump goes:
// the region each one dominates and the loops around it. A setjmp inside a `try` or a
// lambda is not one (it stays refused where it is lowered).
func (ctx *fnCtx) findLandingSites(body clang.CXCursor) {
	ctx.landingSites = []landingSite{}
	labels := map[string]tOffLine{}
	var gotos []tOffLastName
	var walk func(ctx *fnCtx, n clang.CXCursor, regionEnd int, inTry bool, switchBody bool, loops []tFirstLastLine, labels *map[string]tOffLine, gotos *[]tOffLastName)
	walk = func(ctx *fnCtx, n clang.CXCursor, regionEnd int, inTry bool, switchBody bool, loops []tFirstLastLine, labels *map[string]tOffLine, gotos *[]tOffLastName) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkLambdaExpr {
			return
		}
		if k == clang.CkLabelStmt {
			put(labels, clang.Spelling(n), tOffLine{clang.StartOffset(n), clang.StartLine(n)})
		}
		if k == clang.CkGotoStmt {
			*gotos = append(*gotos, tOffLastName{clang.StartOffset(n), clang.EndOffset(n), clang.Spelling(clang.Clang_getCursorReferenced(n))})
		}
		if !inTry && (k == clang.CkIfStmt || k == clang.CkSwitchStmt) {
			ok := false
			call := n
			thenLands := false
			if k == clang.CkIfStmt {
				lc := ctx.landingCondition(n)
				tmpTupleAsgn := tF0F1F22{lc.ok, lc.call, lc.thenLands}
				ok = tmpTupleAsgn.f0
				call = tmpTupleAsgn.f1
				thenLands = tmpTupleAsgn.f2
			} else {
				tmpTupleAsgn := switchSetjmp(n)
				ok = tmpTupleAsgn.ok
				call = tmpTupleAsgn.call
			}
			if ok {
				// the jmp_buf as written: from the statement's own tokens — `setjmp` is usually a
				// macro, and the expanded condition has no source extent of its own to read
				toks := ctx.cursorTokens(n)
				at := 0
				for at < len(toks) && !slices.Contains(setjmpCallees, toks[at]) {
					at++
				}
				args := argsAfter(toks, at)
				ctx.landingCount++
				var t1_ string
				if at < len(toks) && len(args) > 0 {
					t1_ = args[0]
				} else {
					t1_ = ""
				}
				ctx.landingSites = append(ctx.landingSites, landingSite{id: ctx.landingCount, stmtOff: clang.StartOffset(n), callOff: clang.StartOffset(call), line: clang.StartLine(call), buf: t1_, thenLands: thenLands, regionEnd: regionEnd, loops: slices.Clone(loops)})
			}
		}
		inner := slices.Clone(loops)
		if int(k) == clang.CkForStmt || int(k) == clang.CkWhileStmt || int(k) == clang.CkDoStmt || int(k) == clang.CkCXXForRangeStmt {
			inner = append(inner, tFirstLastLine{clang.StartOffset(n), clang.EndOffset(n), clang.StartLine(n)})
		}
		tryHere := inTry || k == clang.CkCXXTryStmt
		kids := collectChildren(n)
		if k == clang.CkCompoundStmt {
			// a statement runs before the rest of its block — in a switch body, up to the next case
			// label, through which control can enter without it
			for i, ch := range kids {
				e := clang.EndOffset(n)
				if switchBody {
					for j, end_ := i+1, len(kids); j < end_; j++ {
						if slices.Contains([]int{clang.CkCaseStmt, clang.CkDefaultStmt}, int(clang.Clang_getCursorKind(kids[j]))) {
							e = clang.StartOffset(kids[j])
							break
						}
					}
				}
				walk(ctx, ch, e, tryHere, false, inner, labels, gotos)
			}
		} else if int(k) == clang.CkCaseStmt || int(k) == clang.CkDefaultStmt || int(k) == clang.CkLabelStmt {
			for _, ch := range kids {
				walk(ctx, ch, regionEnd, tryHere, false, inner, labels, gotos)
			}
		} else {
			for _, ch := range kids {
				walk(ctx, ch, clang.EndOffset(ch), tryHere, k == clang.CkSwitchStmt && clang.Clang_getCursorKind(ch) == clang.CkCompoundStmt, inner, labels, gotos)
			}
		}
	}
	walk(ctx, body, clang.EndOffset(body), false, false, []tFirstLastLine{}, &labels, &gotos)
	for i2_ := range ctx.landingSites {
		site := &ctx.landingSites[i2_]
		for _, g := range gotos {
			if !has(labels, g.name) {
				continue
			}
			l := labels[g.name]
			// a goto back to a label before it is a loop, as `for` is
			if l.off < g.off && site.callOff >= l.off && site.callOff < g.last {
				site.loops = append(site.loops, tFirstLastLine{l.off, g.last, l.line})
			}
			// a goto from outside the region to a label inside it enters the region past the setjmp
			if l.off > site.callOff && l.off < site.regionEnd && (g.off < site.callOff || g.off >= site.regionEnd) {
				site.regionEnd = l.off
			}
		}
	}
}

// The objects a longjmp can leave indeterminate (C11 7.13.2.1): the function's automatic,
// non-volatile locals and parameters. Empty when the function has no landing site.
func (ctx *fnCtx) collectJmpLocals(fn clang.CXCursor, body clang.CXCursor) {
	ctx.jmpLocals = set[string]{}
	if len(ctx.landingSites) == 0 {
		return
	}
	notVolatile := func(d clang.CXCursor) bool {

		return clang.Clang_isVolatileQualifiedType(clang.Clang_getCursorType(d)) == 0
	}
	for _, p := range collectChildren(fn) {
		if clang.Clang_getCursorKind(p) == clang.CkParmDecl && notVolatile(p) {
			incl(&ctx.jmpLocals, clang.Usr(p))
		}
	}
	var walk func(n clang.CXCursor, acc *set[string])
	walk = func(n clang.CXCursor, acc *set[string]) {

		k := clang.Clang_getCursorKind(n)
		if k == clang.CkLambdaExpr {
			return
		}
		if k == clang.CkVarDecl && clang.HasAutomaticStorage(n) && notVolatile(n) {
			incl(acc, clang.Usr(n))
		}
		for _, ch := range collectChildren(n) {
			walk(ch, acc)
		}
	}
	walk(body, &ctx.jmpLocals)
}

// The uses and changes of the function's jump-sensitive locals in one expression or
// declaration: `pre` the uses of a value, `marks` the possible changes (both placed before
// the statement), `post` the assignments that give a fresh value (placed after it — only
// for the statement's own assignment, `top`, which runs whenever the statement completes).
func (ctx *fnCtx) jmpLocalEvents(n clang.CXCursor, top bool, pre *[]*stmt, marks *[]*stmt, post *[]*stmt) {
	u := unwrap(n)
	k := clang.Clang_getCursorKind(u)
	if k == clang.CkLambdaExpr {
		return
	}
	local := func(ctx *fnCtx, e clang.CXCursor) tKeyDisp {

		r := unwrap(e)
		if clang.Clang_getCursorKind(r) != clang.CkDeclRefExpr {
			return tKeyDisp{"", ""}
		}
		key := clang.ReferencedUsr(r)
		if has(ctx.jmpLocals, key) {
			return tKeyDisp{key, clang.Spelling(r)}
		} else {
			return tKeyDisp{"", ""}
		}
	}
	base := func(ctx *fnCtx, e clang.CXCursor) tKeyDisp {

		// the local a `.field` / `[i]` chain is part of (not through a pointer)
		r := unwrap(e)
		for {
			rk := clang.Clang_getCursorKind(r)
			kids := collectChildren(r)
			if len(kids) == 0 {
				break
			}
			if rk == clang.CkArraySubscriptExpr && clang.IsArrayType(unwrap(kids[0])) {
				r = unwrap(kids[0])
			} else if rk == clang.CkMemberRefExpr && !slices.Contains(ctx.cursorTokens(r), "->") {
				r = unwrap(kids[0])
			} else {
				break
			}
		}
		return local(ctx, r)
	}
	switch k {
	case clang.CkVarDecl:
		kids := collectChildren(u)
		if len(kids) > 0 && clang.Clang_isExpression(clang.Clang_getCursorKind(kids[len(kids)-1])) != 0 {
			ctx.jmpLocalEvents(kids[len(kids)-1], false, pre, marks, post)
			if has(ctx.jmpLocals, clang.Usr(u)) {
				*post = append(*post, emit(ikJmpLocalWrite, clang.StartLine(u), clang.Spelling(u), "", 3, clang.Usr(u), "", 0, "", 0))
			}
		}
		return
	case clang.CkDeclStmt:
		for _, d := range collectChildren(u) {
			ctx.jmpLocalEvents(d, top, pre, marks, post)
		}
		return
	case clang.CkBinaryOperator, clang.CkCompoundAssign:
		kids := collectChildren(u)
		if len(kids) == 2 && (k == clang.CkCompoundAssign || ctx.binOperator(u) == "=") {
			whole := local(ctx, kids[0])
			var part_ tKeyDisp
			if len(whole.key) > 0 {
				part_ = whole
			} else {
				part_ = base(ctx, kids[0])
			}
			if len(part_.key) > 0 {
				if k == clang.CkCompoundAssign || len(whole.key) == 0 {
					// `x += e` uses the old value; `s.f = e` / `a[i] = e` changes part of the object
					if k == clang.CkCompoundAssign {
						*pre = append(*pre, emit(ikJmpLocalRead, clang.StartLine(u), part_.disp, "", 0, part_.key, "", 0, "", 0))
					}
					*marks = append(*marks, emit(ikJmpLocalWrite, clang.StartLine(u), part_.disp, "", 2, part_.key, "", 0, "", 0))
					if len(whole.key) == 0 {
						// the subscripts
						for _, ch := range collectChildren(unwrap(kids[0]))[1:] {
							ctx.jmpLocalEvents(ch, false, pre, marks, post)
						}
					}
				} else if top {
					*post = append(*post, emit(ikJmpLocalWrite, clang.StartLine(u), part_.disp, "", 3, part_.key, "", 0, "", 0))
				} else {
					*marks = append(*marks, emit(ikJmpLocalWrite, clang.StartLine(u), part_.disp, "", 2, part_.key, "", 0, "", 0))
				}
				ctx.jmpLocalEvents(kids[1], false, pre, marks, post)
				return
			}
		}
	case clang.CkUnaryOperator:
		toks := ctx.cursorTokens(u)
		kids := collectChildren(u)
		if len(toks) > 0 && len(kids) == 1 {
			step := slices.Contains([]string{"++", "--"}, toks[0]) || slices.Contains([]string{"++", "--"}, toks[len(toks)-1])
			if step || toks[0] == "&" {
				part_ := base(ctx, kids[0])
				if len(part_.key) > 0 {
					if step {
						*pre = append(*pre, emit(ikJmpLocalRead, clang.StartLine(u), part_.disp, "", 0, part_.key, "", 0, "", 0))
					}
					*marks = append(*marks, emit(ikJmpLocalWrite, clang.StartLine(u), part_.disp, "", 2, part_.key, "", 0, "", 0))
					return
				}
			}
		}
	case clang.CkArraySubscriptExpr:
		kids := collectChildren(u)
		if len(kids) == 2 && clang.IsArrayType(unwrap(kids[0])) {
			// an element of a local array: a use of the array, not an exposure of it
			arr := local(ctx, kids[0])
			if len(arr.key) > 0 {
				*pre = append(*pre, emit(ikJmpLocalRead, clang.StartLine(u), arr.disp, "", 0, arr.key, "", 0, "", 0))
				ctx.jmpLocalEvents(kids[1], false, pre, marks, post)
				return
			}
		}
	case clang.CkDeclRefExpr:
		v := local(ctx, u)
		if len(v.key) > 0 {
			*pre = append(*pre, emit(ikJmpLocalRead, clang.StartLine(u), v.disp, "", 0, v.key, "", 0, "", 0))
			if clang.IsArrayType(u) {
				// an array used as a pointer may be written through it from here on
				*marks = append(*marks, emit(ikJmpLocalWrite, clang.StartLine(u), v.disp, "", 2, v.key, "", 0, "", 0))
			}
		}
		return
	default:
	}
	for _, ch := range collectChildren(u) {
		ctx.jmpLocalEvents(ch, false, pre, marks, post)
	}
}

// The events of the part of statement `c` that runs when control reaches it: the whole of a
// declaration, an expression or a `return`, the condition of an `if` or `switch`, the range
// of a range-`for`. Nested statements, and the header of a loop, are lowered as statements
// of their own and emit theirs there.
func (ctx *fnCtx) jmpLocalStmtEvents(c clang.CXCursor, outp *[]*stmt, post *[]*stmt) {
	k := clang.Clang_getCursorKind(c)
	var pre []*stmt
	var marks []*stmt
	kids := collectChildren(c)
	if k == clang.CkDeclStmt || clang.Clang_isExpression(k) != 0 {
		ctx.jmpLocalEvents(c, true, &pre, &marks, post)
	} else if k == clang.CkReturnStmt {
		for _, ch := range kids {
			ctx.jmpLocalEvents(ch, false, &pre, &marks, post)
		}
	} else if int(k) == clang.CkIfStmt || int(k) == clang.CkSwitchStmt {
		// the condition, with the declaration before it when there is one (C++)
		last := 1
		if len(kids) >= 3 && slices.Contains([]int{clang.CkDeclStmt, clang.CkVarDecl}, int(clang.Clang_getCursorKind(kids[0]))) {
			last = 2
		}
		var condPost []*stmt
		for i := range min(last, len(kids)) {
			ctx.jmpLocalEvents(kids[i], false, &pre, &marks, &condPost)
		}
		marks = append(marks, condPost...)
	} else if k == clang.CkCXXForRangeStmt {
		for i := range len(kids) - 1 {
			ctx.jmpLocalEvents(kids[i], false, &pre, &marks, post)
		}
	}
	*outp = append(*outp, pre...)
	*outp = append(*outp, marks...)
}

type ptrRoot struct {
	// What a pointer expression points into, as far as it can be read from the expression.
	kind byte
	// 'O' a named object (`&x`, an array `x`, `&x.f`), 'P' the value of a pointer
	// variable or one-level field (`p`, `p + 4`, `&p->f`, `s->buf`), 'L' nothing
	// that can be shared (a null constant, a literal, a function), 'U' unreadable
	key string
	// 'O': the object's USR; 'P': the variable's tracking key
	path string
	// the part of that object pointed to, one `/`-led step per level: `/.name` a
	// struct member, `/[` an element or offset (indices are not compared), `/*` a
	// union member (which overlaps the others)
	disp string
}

func canonicalPointer(c clang.CXCursor) bool {
	return clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyPointer
}

func (ctx *fnCtx) lvalueRoot(e clang.CXCursor) ptrRoot {
	// The object an lvalue expression names — what `&e` points into.
	u := unwrap(e)
	k := clang.Clang_getCursorKind(u)
	disp := strings.Join(ctx.cursorTokens(u), "")
	kids := collectChildren(u)
	switch k {
	case clang.CkDeclRefExpr:
		d := clang.Clang_getCursorReferenced(u)
		if slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(d))) {
			return ptrRoot{kind: 'O', key: clang.ReferencedUsr(u), disp: disp}
		}
	case clang.CkMemberRefExpr:
		if len(kids) == 1 {
			toks := ctx.cursorTokens(u)
			arrow := len(toks) >= 2 && toks[len(toks)-2] == "->"
			var r ptrRoot
			if arrow {
				r = ctx.ptrRoot2(kids[0])
			} else {
				r = ctx.lvalueRoot(kids[0])
			}
			r.disp = disp
			if slices.Contains([]byte{'O', 'P'}, r.kind) {
				inUnion := clang.Clang_getCursorKind(clang.Clang_getCursorSemanticParent(clang.Clang_getCursorReferenced(u))) == clang.CkUnionDecl
				var t2_ string
				if inUnion {
					t2_ = "/*"
				} else {
					t2_ = "/." + clang.Spelling(u)
				}
				r.path += t2_
			}
			return r
		}
	case clang.CkArraySubscriptExpr:
		if len(kids) == 2 {
			var r ptrRoot
			if clang.IsArrayType(unwrap(kids[0])) {
				r = ctx.lvalueRoot(kids[0])
			} else {
				r = ctx.ptrRoot2(kids[0])
			}
			r.disp = disp
			if slices.Contains([]byte{'O', 'P'}, r.kind) {
				r.path += "/["
			}
			return r
		}
	case clang.CkUnaryOperator:
		toks := ctx.cursorTokens(u)
		if len(toks) > 0 && toks[0] == "*" && len(kids) == 1 {
			r := ctx.ptrRoot2(kids[0])
			r.disp = disp
			return r
		}
	default:
	}
	return ptrRoot{kind: 'U', disp: disp}
}
