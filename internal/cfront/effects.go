package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// Full call inventory, deliberately independent of ownership-relevant call edges.
func symbol(c clang.CXCursor) (result string) {
	result = clang.Usr(c)
	// Internal linkage USRs can embed only a basename. Preserve the declaration file.
	if len(result) > 0 && clang.Clang_getCursorLinkage(c) == 2 {
		result = absolutePath(clang.FileOf(clang.Clang_getCursorLocation(c))) + "#" + result
	}
	return result
}

func pointerSymbol(decl clang.CXCursor) string {
	// The identity of a function pointer a contract can name. A parameter is its function's
	// symbol and its own name (`c:@F@walk_tree@param:visit`): the USR clang gives a parameter
	// embeds a source offset, which changes whenever the file above it is edited.
	if clang.Clang_getCursorKind(decl) != clang.CkParmDecl {
		return symbol(decl)
	}
	owner := clang.Clang_getCursorSemanticParent(decl)
	if !slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod}, int(clang.Clang_getCursorKind(owner))) {
		return symbol(decl)
	}
	name := clang.Spelling(decl)
	if len(name) == 0 {
		for i := range int(clang.Clang_Cursor_getNumArguments(owner)) {
			if clang.Clang_equalCursors(clang.Clang_Cursor_getArgument(owner, uint32(i)), decl) != 0 {
				name = strconv.Itoa(i)
			}
		}
	}
	return symbol(owner) + "@param:" + name
}

func constantTypeQuery(c clang.CXCursor) bool {
	// A `sizeof` / `_Alignof` whose value is an integer constant. Its operand is then not
	// evaluated (C11 6.5.3.4p2: only an operand of variable length array type is), so nothing
	// written inside it runs. A `sizeof` of a variable length array is not a constant and is
	// still refused.
	evaluated := clang.Clang_Cursor_Evaluate(c)
	if evaluated == nil {
		return false
	}
	defer clang.Clang_EvalResult_dispose(evaluated)
	return clang.Clang_EvalResult_getKind(evaluated) == 1
}

func calledPointer(call clang.CXCursor) string {
	// The function pointer an indirect call goes through, when the callee expression names it:
	// a struct field (`cfg->read(...)`), a variable or a parameter (`cb(...)`, `(*cb)(...)`).
	kids := collectChildren(call)
	if len(kids) == 0 {
		return ""
	}
	callee := stripped(kids[0])
	// `(*fp)(...)`, `(**fp)(...)`
	for range 4 {
		if clang.Clang_getCursorKind(callee) != clang.CkUnaryOperator {
			break
		}
		inner := collectChildren(callee)
		if len(inner) != 1 {
			return ""
		}
		callee = stripped(inner[0])
	}
	if !slices.Contains([]int{clang.CkMemberRefExpr, clang.CkDeclRefExpr}, int(clang.Clang_getCursorKind(callee))) {
		return ""
	}
	decl := clang.Clang_getCursorReferenced(callee)
	if !slices.Contains([]int{clang.CkFieldDecl, clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(decl))) {
		return ""
	}
	return pointerSymbol(decl)
}

func isFunctionPointer(t clang.CXType) bool {
	// a pointer to function, or a function type that decays to one (110 / 111: FunctionNoProto /
	// FunctionProto)
	c := clang.Clang_getCanonicalType(t)
	if slices.Contains([]int32{int32(110), 111}, c.Kind) {
		return true
	}
	return c.Kind == clang.TyPointer && slices.Contains([]int32{int32(110), 111}, clang.Clang_getCanonicalType(clang.Clang_getPointeeType(c)).Kind)
}

func functionArgument(tu clang.CXTranslationUnit, arg clang.CXCursor) tKindSymbol {
	// What is passed where a function pointer is expected: a function named directly (`f`,
	// `&f`), a parameter of the calling function passed on, a null pointer constant (`n`: no
	// function at all), or something else.
	{
		// `0`, `(void *)0`, `NULL`, `nullptr`: look through parentheses and casts for the constant
		n := stripped(arg)
		for range 6 {
			k := clang.Clang_getCursorKind(n)
			if k == clang.CkCStyleCastExpr || k == clang.CkParenExpr || k == clang.CkUnexposedExpr {
				inner := collectChildren(n)
				if len(inner) == 0 {
					break
				}
				n = stripped(inner[len(inner)-1])
			} else {
				break
			}
		}
		k := clang.Clang_getCursorKind(n)
		// CXXNullPtrLiteralExpr, GNUNullExpr
		if k == int32(120) || k == 123 {
			return tKindSymbol{'n', ""}
		}
		if k == clang.CkIntegerLiteral {
			evaluated := clang.Clang_Cursor_Evaluate(n)
			if !(evaluated == nil) {
				defer clang.Clang_EvalResult_dispose(evaluated)
				if clang.Clang_EvalResult_getKind(evaluated) == 1 && clang.Clang_EvalResult_getAsLongLong(evaluated) == 0 {
					return tKindSymbol{'n', ""}
				}
			}
		}
	}
	e := stripped(arg)
	for range 4 {
		if clang.Clang_getCursorKind(e) != clang.CkUnaryOperator {
			break
		}
		inner := collectChildren(e)
		if len(inner) != 1 {
			break
		}
		e = stripped(inner[0])
	}
	if clang.Clang_getCursorKind(e) == clang.CkDeclRefExpr {
		decl := clang.Clang_getCursorReferenced(e)
		if clang.Clang_getCursorKind(decl) == clang.CkFunctionDecl {
			return tKindSymbol{'f', symbol(decl)}
		}
		if clang.Clang_getCursorKind(decl) == clang.CkParmDecl {
			return tKindSymbol{'p', pointerSymbol(decl)}
		}
	}
	return tKindSymbol{'o', ""}
}

func assignment(tu clang.CXTranslationUnit, c clang.CXCursor) bool {
	// a plain `=` (not `==`, `+=`, ...)
	parts := collectChildren(c)
	if clang.Clang_getCursorKind(c) != clang.CkBinaryOperator || len(parts) != 2 {
		return false
	}
	all := tokens(tu, c)
	before := len(tokens(tu, parts[0]))
	return before < len(all) && all[before] == "="
}

// The expression a brace initialiser gives one field of its struct: by designator
// (`.read = f`) or by position. `found` is false when the list leaves the field out (it is
// then zero) or is not a list for the struct the field belongs to.
func initialiserFor(tu clang.CXTranslationUnit, list clang.CXCursor, field clang.CXCursor) (result tFoundValue) {
	record := clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(clang.Clang_getCursorType(list)))
	if clang.Clang_equalCursors(record, clang.Clang_getCursorSemanticParent(field)) == 0 {
		return result
	}
	position := -1
	i := 0
	for _, f := range collectChildren(record) {
		if clang.Clang_getCursorKind(f) != clang.CkFieldDecl {
			continue
		}
		if clang.Clang_equalCursors(f, field) != 0 {
			position = i
		}
		i++
	}
	index := 0
	for _, item := range collectChildren(list) {
		inner := collectChildren(item)
		if clang.Clang_getCursorKind(item) == clang.CkUnexposedExpr && len(inner) == 2 && clang.Clang_getCursorKind(inner[0]) == 47 {
			if clang.Clang_equalCursors(clang.Clang_getCursorReferenced(inner[0]), field) != 0 {
				// a designator: MemberRef, then the value
				return tFoundValue{true, inner[1]}
			}
		} else {
			if index == position {
				return tFoundValue{true, item}
			}
			index++
		}
	}
	return result
}

func localFieldValues(tu clang.CXTranslationUnit, body clang.CXCursor, local string, field clang.CXCursor) tKnownValues {
	// What the function-pointer `field` of the automatic local `local` can hold: everything the
	// function stores into it — `local.field = v`, `local[i].field = v`, an element or the whole
	// assigned a compound literal, the local's own initialiser. Nothing else can write it as
	// long as the local is only ever used member by member; if its address is taken or it is
	// used as a whole, or one of those stores is not a literal, the answer is not known.
	known := true
	var values_ []tKindSymbol
	rooted := func(e clang.CXCursor) (result bool) {
		// does this lvalue name storage inside `local` itself?
		u := stripped(e)
		for range 16 {
			k := clang.Clang_getCursorKind(u)
			kids := collectChildren(u)
			if k == clang.CkDeclRefExpr {
				return clang.ReferencedUsr(u) == local
			}
			if k == clang.CkMemberRefExpr {
				ts := tokens(tu, u)
				if len(kids) != 1 || len(ts) >= 2 && ts[len(ts)-2] == "->" {
					return false
				}
				u = stripped(kids[0])
			} else if k == clang.CkArraySubscriptExpr && len(kids) == 2 {
				u = stripped(kids[0])
			} else {
				return false
			}
		}
		return result
	}
	var fromList func(list clang.CXCursor)
	fromList = func(list clang.CXCursor) {

		t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(list))
		if t.Kind == clang.TyRecord {
			init_ := initialiserFor(tu, list, field)
			if init_.found {
				a := functionArgument(tu, init_.value)
				values_ = append(values_, tKindSymbol{a.kind, a.symbol})
			} else if clang.Clang_equalCursors(clang.Clang_getTypeDeclaration(t), clang.Clang_getCursorSemanticParent(field)) == 0 {
				// the field is nested deeper than this list
				known = false
			}
		} else {
			// an array of them
			for _, item := range collectChildren(list) {
				if clang.Clang_getCursorKind(stripped(item)) == 119 {
					fromList(stripped(item))
				} else {
					known = false
				}
			}
		}
	}
	var visit func(n clang.CXCursor)
	visit = func(n clang.CXCursor) {

		k := clang.Clang_getCursorKind(n)
		kids := collectChildren(n)
		// sizeof: nothing in it runs
		if k == 136 {
			return
		}
		if assignment(tu, n) && rooted(kids[0]) {
			lhs := stripped(kids[0])
			if clang.Clang_getCursorKind(lhs) == clang.CkMemberRefExpr && clang.Clang_equalCursors(clang.Clang_getCursorReferenced(lhs), field) != 0 {
				a := functionArgument(tu, kids[1])
				values_ = append(values_, tKindSymbol{a.kind, a.symbol})
			} else if clang.Clang_getCanonicalType(clang.Clang_getCursorType(lhs)).Kind == clang.TyRecord {
				rhs := stripped(kids[1])
				// a compound literal: its list is the child
				if clang.Clang_getCursorKind(rhs) == 118 {
					for _, part_ := range collectChildren(rhs) {
						if clang.Clang_getCursorKind(part_) == 119 {
							rhs = part_
						}
					}
				}
				if clang.Clang_getCursorKind(rhs) == 119 {
					fromList(rhs)
				} else {
					known = false
				}
			}
			visit(kids[1])
			// the index expressions on the way down may
			at := lhs
			// mention anything; the base is the local
			for range 16 {
				inner := collectChildren(at)
				if clang.Clang_getCursorKind(at) == clang.CkArraySubscriptExpr && len(inner) == 2 {
					visit(inner[1])
				}
				if !slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(at))) || len(inner) == 0 {
					break
				}
				at = stripped(inner[0])
			}
			return
		}
		if k == clang.CkVarDecl && clang.Usr(n) == local {
			for _, part_ := range kids {
				if clang.Clang_getCursorKind(part_) == 119 {
					fromList(part_)
				} else if clang.Clang_isExpression(clang.Clang_getCursorKind(part_)) != 0 && slices.Contains([]int{clang.TyRecord, clang.TyConstantArray, clang.TyIncompleteArray, clang.TyVariableArray}, int(clang.Clang_getCanonicalType(clang.Clang_getCursorType(part_)).Kind)) {
					// initialised from another object (an integer
					known = false
				}
			}
			// expression here is the size of an array)
			return
		}
		if (int(k) == clang.CkMemberRefExpr || int(k) == clang.CkArraySubscriptExpr) && rooted(n) {
			// read member by member: fine. (The indices on the way down are ordinary expressions.)
			at := n
			for range 16 {
				inner := collectChildren(at)
				if clang.Clang_getCursorKind(at) == clang.CkArraySubscriptExpr && len(inner) == 2 {
					visit(inner[1])
				}
				if !slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(at))) || len(inner) == 0 {
					break
				}
				at = stripped(inner[0])
			}
			return
		}
		if k == clang.CkDeclRefExpr && clang.ReferencedUsr(n) == local {
			// used as a whole, or its address taken
			known = false
			return
		}
		for _, part_ := range kids {
			visit(part_)
		}
	}
	visit(body)
	return tKnownValues{known, slices.Clone(values_)}
}

func constantArgument(arg clang.CXCursor) tKindValue {
	// A literal string, an integer constant expression, or a global variable named as it is; '-'
	// for anything else.
	v := stripped(arg)
	switch clang.Clang_getCursorKind(v) {
	case clang.CkStringLiteral:
		text := clang.Spelling(v)
		if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' && !strings.Contains(text, "\\") {
			return tKindValue{'s', text[1 : len(text)-2+1]}
		}
	case clang.CkDeclRefExpr:
		decl := clang.Clang_getCursorReferenced(v)
		if clang.Clang_getCursorKind(decl) == clang.CkVarDecl && clang.Clang_getCursorLinkage(decl) == 4 {
			// external
			return tKindValue{'v', clang.Spelling(decl)}
		}
	case clang.CkCallExpr:
		// the standard streams of the Windows C library
		if clang.Spelling(v) == "__acrt_iob_func" && clang.Clang_Cursor_getNumArguments(v) == 1 {
			index := constantArgument(clang.Clang_Cursor_getArgument(v, 0))
			streams := []string{"stdin", "stdout", "stderr"}
			for i, name := range streams {
				if index.kind == 'i' && index.value == strconv.Itoa(i) {
					return tKindValue{'v', name}
				}
			}
		}
		return tKindValue{'-', ""}
	default:
	}
	// names of variables do not count: only what is constant by itself
	variable := false
	var look func(c clang.CXCursor)
	look = func(c clang.CXCursor) {

		if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(c)) != clang.CkEnumConstantDecl {
			variable = true
		}
		for _, part_ := range collectChildren(c) {
			look(part_)
		}
	}
	look(v)
	if variable || !(clang.Clang_getCanonicalType(clang.Clang_getCursorType(v)).Kind >= int32(3) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(v)).Kind <= int32(20)) {
		return tKindValue{'-', ""}
	}
	evaluated := clang.Clang_Cursor_Evaluate(v)
	if evaluated == nil {
		return tKindValue{'-', ""}
	}
	defer clang.Clang_EvalResult_dispose(evaluated)
	if clang.Clang_EvalResult_getKind(evaluated) != 1 {
		return tKindValue{'-', ""}
	}
	return tKindValue{'i', strconv.FormatInt(int64(clang.Clang_EvalResult_getAsLongLong(evaluated)), 10)}
}

func collectEffectFacts(tu clang.CXTranslationUnit, cpp bool, args []string, transformed bool, hidden hiddenByAssembly, markers []tFileProfileLineAfter, original tPathText) (result effectUnit) {
	result.arguments = slices.Clone(args)
	target := clang.Clang_getTranslationUnitTargetInfo(tu)
	if !(target == nil) {
		result.targetTriple = clang.Clang_TargetInfo_getTriple(target)
		result.pointerWidth = int(clang.Clang_TargetInfo_getPointerWidth(target))
		clang.Clang_TargetInfo_dispose(target)
	}
	if cpp {
		result.unsupported = append(result.unsupported, "C++ implicit construction, destruction and dispatch effects are not yet modeled")
	}
	if transformed {
		result.unsupported = append(result.unsupported, "parallel pragmas introduce runtime effects not represented in this call inventory")
	}
	for _, u := range hidden.outside {
		result.unsupported = append(result.unsupported, "koichiro does not read "+u.what)
	}
	var declarations []clang.CXCursor
	visitor := func(c clang.CXCursor, parent clang.CXCursor, data any) clang.CXChildVisitResult {

		if slices.Contains([]int{clang.CkFunctionDecl, clang.CkCXXMethod, clang.CkConstructor, clang.CkDestructor, clang.CkConversionFunction, clang.CkFunctionTemplate}, int(clang.Clang_getCursorKind(c))) {
			for _, child := range collectChildren(c) {
				if clang.Clang_getCursorKind(child) == clang.CkCompoundStmt {
					*data.(*[]clang.CXCursor) = append(*data.(*[]clang.CXCursor), c)
					break
				}
			}
			return clang.CvrContinue
		}
		return clang.CvrRecurse
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(tu), visitor, &declarations)
	// where a function is named as the callee of a direct call
	var callees set[int]
	// the function definition being walked
	var current clang.CXCursor
	var stores []tCellKindSymbolFile
	recordStores := func(c clang.CXCursor) {
		// a value stored into a function-pointer field or variable: by assignment, by a
		// declaration's initialiser, or by one entry of a brace initialiser
		kind := clang.Clang_getCursorKind(c)
		parts := collectChildren(c)
		add_ := func(decl clang.CXCursor, value clang.CXCursor) {

			if !slices.Contains([]int{clang.CkFieldDecl, clang.CkVarDecl}, int(clang.Clang_getCursorKind(decl))) || !isFunctionPointer(clang.Clang_getCursorType(decl)) {
				return
			}
			a := functionArgument(tu, value)
			stores = append(stores, tCellKindSymbolFile{pointerSymbol(decl), a.kind, a.symbol, absolutePath(clang.FileOf(clang.Clang_getCursorLocation(value))), clang.StartLine(value)})
		}
		if assignment(tu, c) {
			lhs := stripped(parts[0])
			if slices.Contains([]int{clang.CkMemberRefExpr, clang.CkDeclRefExpr}, int(clang.Clang_getCursorKind(lhs))) {
				add_(clang.Clang_getCursorReferenced(lhs), parts[1])
			}
		} else if kind == clang.CkVarDecl && len(parts) > 0 && clang.Clang_isExpression(clang.Clang_getCursorKind(parts[len(parts)-1])) != 0 && clang.Clang_getCursorKind(parts[len(parts)-1]) != 119 {
			add_(c, parts[len(parts)-1])
		} else if kind == 119 {
			// InitListExpr
			record := clang.Clang_getTypeDeclaration(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)))
			if clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyRecord {
				for _, f := range collectChildren(record) {
					if clang.Clang_getCursorKind(f) == clang.CkFieldDecl && isFunctionPointer(clang.Clang_getCursorType(f)) {
						init_ := initialiserFor(tu, c, f)
						if init_.found {
							add_(f, init_.value)
						}
					}
				}
			}
		}
	}
	var walk func(c clang.CXCursor, fn *effectFunction)
	walk = func(c clang.CXCursor, fn *effectFunction) {

		kind := clang.Clang_getCursorKind(c)
		recordStores(c)
		if kind == 136 && (fixedTypeQuery(tu, c) || constantTypeQuery(c)) {
			return
		}
		if kind == clang.CkCallExpr {
			target := clang.Clang_getCursorReferenced(c)
			direct := clang.Clang_getCursorKind(target) == clang.CkFunctionDecl
			var t1_ string
			if direct {
				t1_ = symbol(target)
			} else {
				t1_ = ""
			}
			var t2_ string
			if direct {
				t2_ = ""
			} else {
				t2_ = calledPointer(c)
			}
			call := effectCall{symbol: t1_, name: clang.Spelling(c), file: absolutePath(clang.FileOf(clang.Clang_getCursorLocation(c))), line: clang.StartLine(c), indirect: !direct, pointer: t2_}
			parts := collectChildren(c)
			if direct && len(parts) > 0 {
				incl(&callees, clang.StartOffset(stripped(parts[0])))
			}
			for ai := range int(clang.Clang_Cursor_getNumArguments(c)) {
				arg := clang.Clang_Cursor_getArgument(c, uint32(ai))
				if isFunctionPointer(clang.Clang_getCursorType(arg)) {
					a := functionArgument(tu, arg)
					call.fnArgs = append(call.fnArgs, tPosKindSymbol{ai, a.kind, a.symbol})
				} else if direct && dependsOnArguments(call.symbol) {
					value := constantArgument(arg)
					if value.kind != '-' {
						call.constants = append(call.constants, tPosKindValue{ai, value.kind, value.value})
					}
				}
			}
			fn.calls = append(fn.calls, cloneEffectCall(call))
		}
		// a function-pointer parameter given a new value in the body, or exposed by `&param`
		if int(kind) == clang.CkBinaryOperator || int(kind) == clang.CkUnaryOperator {
			parts := collectChildren(c)
			if len(parts) >= 1 {
				lhs := stripped(parts[0])
				decl := clang.Clang_getCursorReferenced(lhs)
				if clang.Clang_getCursorKind(lhs) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(decl) == clang.CkParmDecl && isFunctionPointer(clang.Clang_getCursorType(decl)) {
					all := tokens(tu, c)
					if kind == clang.CkBinaryOperator && len(parts) == 2 {
						before := len(tokens(tu, parts[0]))
						if before < len(all) && all[before] == "=" {
							// read back out of a local of this function (`cb = saved[i].cb`): whatever the
							// function itself put there, when nothing else can have written it
							resolved := false
							rhs := stripped(parts[1])
							field := clang.Clang_getCursorReferenced(rhs)
							if clang.Clang_getCursorKind(rhs) == clang.CkMemberRefExpr && clang.Clang_getCursorKind(field) == clang.CkFieldDecl {
								root := rhs
								for range 16 {
									inner := collectChildren(root)
									if !slices.Contains([]int{clang.CkMemberRefExpr, clang.CkArraySubscriptExpr}, int(clang.Clang_getCursorKind(root))) || len(inner) == 0 {
										break
									}
									root = stripped(inner[0])
								}
								holder := clang.Clang_getCursorReferenced(root)
								if clang.Clang_getCursorKind(root) == clang.CkDeclRefExpr && clang.Clang_getCursorKind(holder) == clang.CkVarDecl && clang.HasAutomaticStorage(holder) && clang.Clang_equalCursors(clang.Clang_getCursorSemanticParent(holder), current) != 0 {
									for _, body := range collectChildren(current) {
										if clang.Clang_getCursorKind(body) != clang.CkCompoundStmt {
											continue
										}
										held := localFieldValues(tu, body, clang.Usr(holder), field)
										if held.known {
											resolved = true
											for _, v := range held.values {
												fn.pointerStores = append(fn.pointerStores, tTargetKindSymbol{pointerSymbol(decl), v.kind, v.symbol})
											}
										}
									}
								}
							}
							if !resolved {
								a := functionArgument(tu, parts[1])
								fn.pointerStores = append(fn.pointerStores, tTargetKindSymbol{pointerSymbol(decl), a.kind, a.symbol})
							}
						}
					} else if kind == clang.CkUnaryOperator && len(all) > 0 && all[0] == "&" {
						fn.pointerStores = append(fn.pointerStores, tTargetKindSymbol{pointerSymbol(decl), 'o', ""})
					}
				}
			}
		}
		if kind == clang.CkDeclRefExpr && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(c)) == clang.CkFunctionDecl && !has(callees, clang.StartOffset(c)) {
			taken := symbol(clang.Clang_getCursorReferenced(c))
			if !slices.Contains(fn.addressTaken, taken) {
				fn.addressTaken = append(fn.addressTaken, taken)
			}
		}
		if kind == clang.CkDeclRefExpr || kind == clang.CkMemberRefExpr {
			if l := hidden.labels[clang.Clang_getCursorUSR(clang.Clang_getCursorReferenced(c))]; l != nil && !isDefinedHere(l.decl) {
				fn.unsupported = append(fn.unsupported, tLineReason{clang.StartLine(c), "the asm label of '" + l.name + "' makes it the symbol '" + l.label + "'"})
			}
		}
		// Explicitly refuse constructs with hidden effects instead of treating them as pure.
		// 215 = GCCAsmStmt, 229 = MSAsmStmt, 136 = UnaryExpr (sizeof / alignof).
		// sizeof may evaluate a VLA size; absence of ordinary children is not proof of purity.
		if kind == int32(215) || kind == 229 || kind == 136 || kind == 200 || kind == clang.CkLambdaExpr || kind == clang.CkCXXNewExpr {
			fn.unsupported = append(fn.unsupported, tLineReason{clang.StartLine(c), "unmodeled expression/statement kind " + strconv.Itoa(int(kind))})
			// children may be unevaluated; do not accuse them of executing effects
			return
		}
		if kind == clang.CkVarDecl {
			// Attributes such as cleanup can call code at scope exit outside explicit CallExprs.
			for _, child := range collectChildren(c) {
				if clang.Clang_getCursorKind(child) >= 400 && explicitAlignment(tu, c, child) < 0 {
					fn.unsupported = append(fn.unsupported, tLineReason{clang.StartLine(c), "local declaration attribute may have implicit effects"})
				}
			}
		}
		for _, child := range collectChildren(c) {
			walk(child, fn)
		}
	}
	var candidates []tCursorOwnerWhole
	for _, decl := range declarations {
		fn := effectFunction{symbol: symbol(decl), name: clang.Spelling(decl), file: absolutePath(clang.FileOf(clang.Clang_getCursorLocation(decl))), first: clang.StartLine(decl), last: clang.EndLine(decl), nameLine: clang.LineOf(clang.Clang_getCursorLocation(decl))}
		fn.external = clang.Clang_getCursorLinkage(decl) == 3
		current = decl
		for i := range int(clang.Clang_Cursor_getNumArguments(decl)) {
			parm := clang.Clang_Cursor_getArgument(decl, uint32(i))
			fn.params = append(fn.params, tSymbolFn{pointerSymbol(parm), isFunctionPointer(clang.Clang_getCursorType(parm))})
		}
		for _, child := range collectChildren(decl) {
			// Parameter VLA bounds can execute on entry as well as expressions inside the body.
			if slices.Contains([]int{clang.CkCompoundStmt, clang.CkParmDecl}, int(clang.Clang_getCursorKind(child))) {
				walk(child, &fn)
			}
		}
		fn.protocol = collectProtocolFacts(tu, decl)
		result.functions = append(result.functions, cloneEffectFunction(fn))
		candidates = append(candidates, tCursorOwnerWhole{decl, cloneEffectFunction(fn), true})
		var blocks func(c clang.CXCursor)
		blocks = func(c clang.CXCursor) {

			if clang.Clang_getCursorKind(c) == clang.CkCompoundStmt {
				candidates = append(candidates, tCursorOwnerWhole{c, cloneEffectFunction(fn), false})
			}
			for _, child := range collectChildren(c) {
				blocks(child)
			}
		}
		for _, child := range collectChildren(decl) {
			blocks(child)
		}
	}
	// ... and the initialisers of the variables declared at file scope
	var fileScope func(c clang.CXCursor)
	fileScope = func(c clang.CXCursor) {

		recordStores(c)
		for _, child := range collectChildren(c) {
			fileScope(child)
		}
	}
	for _, top := range collectChildren(clang.Clang_getTranslationUnitCursor(tu)) {
		if clang.Clang_getCursorKind(top) == clang.CkVarDecl {
			fileScope(top)
		}
	}
	for _, store := range stores {
		if !slices.Contains(result.cellStores, store) {
			result.cellStores = append(result.cellStores, store)
		}
	}
	trivia := func(text string) bool {

		i := 0
		for i < len(text) {
			if slices.Contains([]byte{' ', '\t', '\n', '\r'}, text[i]) {
				i++
			} else if i+1 < len(text) && text[i:i+1+1] == "//" {
				stop := findFrom(text, "\n", i+2)
				if stop < 0 {
					i = len(text)
				} else {
					i = stop + 1
				}
			} else if i+1 < len(text) && text[i:i+1+1] == "/*" {
				stop := findFrom(text, "*/", i+2)
				if stop < 0 {
					return false
				}
				i = stop + 2
			} else {
				return false
			}
		}
		return true
	}
	for _, marker := range markers {
		path := absolutePath(marker.file)
		source := readFile(path)
		best := -1
		first := maxInt
		for i, candidate := range candidates {
			offset := clang.StartOffset(candidate.cursor)
			if candidate.owner.file == path && offset >= marker.after && offset < first {
				best = i
				first = offset
			}
		}
		if best < 0 || first > len(source) || !trivia(source[marker.after:first]) {
			panic(&cFrontError{msg: path + ":" + strconv.Itoa(marker.line) + ": @verify must immediately precede a function definition or compound block"})
		}
		candidate := cloneTCursorOwnerWhole(candidates[best])
		fn := cloneEffectFunction(candidate.owner)
		if !candidate.whole {
			fn.protocolOwner = candidate.owner.symbol
			fn.symbol += "#block@" + strconv.Itoa(first)
			fn.name += "::<block@" + strconv.Itoa(clang.StartLine(candidate.cursor)) + ">"
			fn.first = clang.StartLine(candidate.cursor)
			fn.last = clang.EndLine(candidate.cursor)
			fn.calls = []effectCall{}
			// Keep enclosing-function uncertainty: e.g. returning inside this block
			// can run a cleanup attribute on a local declared BEFORE the block.
			// Ordinary outside calls are excluded, but implicit lifetime effects must
			// not disappear merely because their declaration is outside the region.
			walk(candidate.cursor, &fn)
			var unique []tLineReason
			for _, issue := range fn.unsupported {
				if !slices.Contains(unique, issue) {
					unique = append(unique, issue)
				}
			}
			fn.unsupported = slices.Clone(unique)
			result.functions = append(result.functions, cloneEffectFunction(fn))
		}
		result.requirements = append(result.requirements, tSymbolProfile{fn.symbol, marker.profile})
	}
	paths := set[string]{}
	inclusion := func(f clang.CXFile, stack *clang.CXSourceLocation, n uint32, data any) {

		if !(f == nil) {
			path := clang.FileName(f)
			if len(path) > 0 {
				incl(data.(*set[string]), absolutePath(path))
			}
		}
	}
	getInclusions(tu, inclusion, &paths)
	var ordered []string
	for _, path := range sortedKeys(paths) {
		ordered = append(ordered, path)
	}
	slices.Sort(ordered)
	for _, path := range ordered {
		if transformed && path == absolutePath(original.path) {
			// The frontend blanks parallel pragmas in an unsaved buffer. Fingerprint
			// the ORIGINAL input, not that internal view, while retaining the explicit
			// unsupported-model reason above. Otherwise unchanged source looks stale.
			result.inputs = append(result.inputs, tPathDigest{path, sha1Hex(original.text)})
			continue
		}
		var size uint64
		file := clang.Clang_getFile(tu, path)
		// libclang 17 and later crash on a nil file here; 14 returned nil
		var content string
		if file == nil {
			content = ""
		} else {
			content = clang.Clang_getFileContents(tu, file, &size)
		}
		if file == nil {
			result.unsupported = append(result.unsupported, "cannot snapshot parsed input: "+path)
		} else {
			snapshot := content
			result.inputs = append(result.inputs, tPathDigest{path, sha1Hex(snapshot)})
		}
	}
	return result
}
