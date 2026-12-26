package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// Ordered, deliberately explicit C subset for configured protocol checks.
// No third-party implementation or device specification is embedded here.
func protocolSymbol(c clang.CXCursor) (result string) {
	result = clang.Usr(c)
	if len(result) > 0 && clang.Clang_getCursorLinkage(c) == 2 {
		result = absolutePath(clang.FileOf(clang.Clang_getCursorLocation(c))) + "#" + result
	}
	return result
}

func rangeTokens(tu clang.CXTranslationUnit, extent clang.CXSourceRange, first int, last int) (result []string) {
	var data []clang.CXToken
	var count uint32
	tokenize(tu, extent, &data, &count)
	defer disposeTokens(tu, data, count)
	items := data
	for i := range int(count) {
		offset := clang.OffsetOf(clang.Clang_getTokenLocation(tu, items[i]))
		if offset >= first && offset < last && clang.Clang_getTokenKind(items[i]) != clang.TkComment {
			result = append(result, clang.Clang_getTokenSpelling(tu, items[i]))
		}
	}
	return result
}

func tokens(tu clang.CXTranslationUnit, c clang.CXCursor) []string {
	return rangeTokens(tu, clang.Clang_getCursorExtent(c), minInt, maxInt)
}

func alignmentLiteral(number string) int64 {
	// Parse only C integer-token spelling, with bounded arithmetic. Clang has
	// already type-checked the declaration; this never evaluates an expression.
	if len(number) == 0 {
		return -1
	}
	base := 10
	pos := 0
	if len(number) >= 2 && number[0] == '0' && slices.Contains([]byte{'x', 'X'}, number[1]) {
		base = 16
		pos = 2
	} else if number[0] == '0' {
		base = 8
	}
	first := pos
	var value int64
	for pos < len(number) {
		ch := number[pos]
		var digit int
		if ch >= '0' && ch <= '9' {
			digit = int(ch) - 48
		} else if ch >= 'a' && ch <= 'f' {
			digit = int(ch) - 97 + 10
		} else if ch >= 'A' && ch <= 'F' {
			digit = int(ch) - 65 + 10
		} else {
			digit = -1
		}
		if digit < 0 || digit >= base {
			break
		}
		if value > int64((536870912-digit)/base) {
			return -1
		}
		value = value*int64(base) + int64(digit)
		pos++
	}
	if pos == first {
		return -1
	}
	suffix := number[pos:len(number)]
	if !(suffix == "" || suffix == "u" || suffix == "U" || suffix == "l" || suffix == "L" || suffix == "ll" || suffix == "LL" || suffix == "ul" || suffix == "uL" || suffix == "Ul" || suffix == "UL" || suffix == "lu" || suffix == "lU" || suffix == "Lu" || suffix == "LU" || suffix == "ull" || suffix == "uLL" || suffix == "Ull" || suffix == "ULL" || suffix == "llu" || suffix == "llU" || suffix == "LLu" || suffix == "LLU") {
		return -1
	}
	return value
}

// Only a Clang-classified alignment attribute with a direct integer literal
// is modeled. Attribute extents for C11 _Alignas omit the argument in libclang.
// Read forward from the attribute's own location, never search by keyword.
func explicitAlignment(tu clang.CXTranslationUnit, decl clang.CXCursor, attribute clang.CXCursor) (result int64) {
	result = -1
	if clang.Clang_getCursorKind(attribute) != 441 {
		return result
	}
	location := clang.Clang_getCursorLocation(attribute)
	var file clang.CXFile
	var offset uint32
	clang.Clang_getExpansionLocation(location, &file, nil, nil, &offset)
	if file == nil || clang.Clang_equalLocations(location, clang.Clang_getLocationForOffset(tu, file, offset)) == 0 {
		// Expansion text must not be mistaken for the source's numeric argument.
		return result
	}
	ts := tokens(tu, attribute)
	if slices.Equal(ts, []string{"_Alignas"}) {
		ts = rangeTokens(tu, clang.Clang_getRange(clang.Clang_getRangeStart(clang.Clang_getCursorExtent(attribute)), clang.Clang_getRangeEnd(clang.Clang_getCursorExtent(decl))), minInt, maxInt)
	}
	if len(ts) < 4 || !slices.Contains([]string{"_Alignas", "aligned", "__aligned__"}, ts[0]) || ts[1] != "(" || ts[3] != ")" {
		return result
	}
	value := alignmentLiteral(ts[2])
	if value < 0 || value > 536870912 || value > 0 && value&(value-1) != 0 {
		return result
	}
	if value == 0 && ts[0] != "_Alignas" {
		return result
	}
	return value
}

func stripped(c clang.CXCursor) (result clang.CXCursor) {
	result = c
	for {
		kind := clang.Clang_getCursorKind(result)
		if int(kind) == clang.CkUnexposedExpr || int(kind) == clang.CkParenExpr {
			children := collectChildren(result)
			if len(children) != 1 {
				break
			}
			result = children[0]
		} else if kind == clang.CkCStyleCastExpr {
			// Only an identity conversion can preserve all pointer facts without a
			// separate conversion model. Ignore typedef references, not expressions.
			var operands []clang.CXCursor
			for _, child := range collectChildren(result) {
				if clang.Clang_getCursorKind(child) != clang.CkTypeRef {
					operands = append(operands, child)
				}
			}
			if len(operands) != 1 {
				break
			}
			target := clang.Clang_getCanonicalType(clang.Clang_getCursorType(result))
			source := clang.Clang_getCanonicalType(clang.Clang_getCursorType(operands[0]))
			if target.Kind == clang.TyPointer && clang.Clang_getTypeSpelling(target) == "void *" {
				// `(void *)0`, the other spelling of a null pointer constant (C11 6.3.2.3p3), e.g. NULL
				operand := stripped(operands[0])
				if clang.Clang_getCursorKind(operand) == clang.CkIntegerLiteral {
					evaluated := clang.Clang_Cursor_Evaluate(operand)
					if !(evaluated == nil) {
						zero := clang.Clang_EvalResult_getKind(evaluated) == 1 && clang.Clang_EvalResult_getAsLongLong(evaluated) == 0
						clang.Clang_EvalResult_dispose(evaluated)
						if zero {
							result = operand
							break
						}
					}
				}
			}
			if target.Kind != clang.TyPointer || source.Kind != clang.TyPointer {
				break
			}
			if clang.Clang_equalTypes(target, source) == 0 {
				// `void *` to a character pointer, the explicit form of the implicit conversion C already
				// applies: characters need no alignment and may view any object. Qualifiers may be added,
				// never removed.
				fromType := clang.Clang_getPointeeType(source)
				toType := clang.Clang_getPointeeType(target)
				if clang.Clang_getCanonicalType(fromType).Kind != 2 || !slices.Contains([]int32{int32(4), int32(5), int32(13), int32(14)}, clang.Clang_getCanonicalType(toType).Kind) {
					break
				}
				fromSpelling := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(fromType))
				toSpelling := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(toType))
				if clang.Clang_isConstQualifiedType(fromType) != 0 && clang.Clang_isConstQualifiedType(toType) == 0 || strings.Contains(fromSpelling, "volatile") && !strings.Contains(toSpelling, "volatile") || strings.Contains(fromSpelling, "_Atomic") || strings.Contains(toSpelling, "_Atomic") {
					break
				}
			}
			result = operands[0]
		} else {
			break
		}
	}
	return result
}

// Where a location is written in a source file, and whether it is written there directly
// rather than produced by a macro.
func expansion(tu clang.CXTranslationUnit, location clang.CXSourceLocation) (result tFileOffsetAtDirect) {
	var file clang.CXFile
	var offset uint32
	clang.Clang_getExpansionLocation(location, &file, nil, nil, &offset)
	if file == nil {
		return result
	}
	result.file = file
	result.offset = int(offset)
	result.at = clang.Clang_getLocationForOffset(tu, file, offset)
	result.direct = clang.Clang_equalLocations(result.at, location) != 0
	return result
}

// The operator token, read from the source between the two operands, both bounded in one file.
// An operand produced by a macro is bounded by where the macro is invoked: a right operand by
// the invocation's start, a left operand only when the invocation is a single name, which must
// then be followed by exactly the operator. An operator that itself comes from a macro, or two
// operands from one invocation, leave no such token and stay unrecognized.
func binaryOperator(tu clang.CXTranslationUnit, c clang.CXCursor) (result string) {
	children := collectChildren(c)
	if len(children) != 2 {
		return result
	}
	left := expansion(tu, clang.Clang_getRangeEnd(clang.Clang_getCursorExtent(children[0])))
	right := expansion(tu, clang.Clang_getRangeStart(clang.Clang_getCursorExtent(children[1])))
	if left.file == nil || right.file == nil || clang.Clang_equalLocations(clang.Clang_getLocationForOffset(tu, left.file, 0), clang.Clang_getLocationForOffset(tu, right.file, 0)) == 0 {
		return result
	}
	if left.direct {
		if left.offset >= right.offset {
			return result
		}
		between := rangeTokens(tu, clang.Clang_getRange(left.at, right.at), left.offset, right.offset)
		if len(between) == 1 {
			result = between[0]
		}
	} else {
		// the range end of a macro operand maps to the start of its invocation: expect the macro's
		// own single name token, then the operator
		if left.offset >= right.offset {
			return result
		}
		between := rangeTokens(tu, clang.Clang_getRange(left.at, right.at), left.offset, right.offset)
		if len(between) == 2 && len(between[0]) > 0 && (func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }(between[0][0])) {
			result = between[1]
		}
	}
	return result
}

var pureBinary = []string{"+", "-", "*", "/", "%", "<<", ">>", "<", ">", "<=", ">=", "==", "!=", "&", "^", "|", "&&", "||", ","}

func fixedTypeQuery(tu clang.CXTranslationUnit, original clang.CXCursor) bool {
	c := stripped(original)
	// CXCursor_UnaryExpr
	if clang.Clang_getCursorKind(c) != 136 {
		return false
	}
	ts := tokens(tu, c)
	if len(ts) < 2 || !slices.Contains([]string{"sizeof", "_Alignof"}, ts[0]) {
		return false
	}
	children := collectChildren(c)
	if len(children) == 0 {
		// Builtin type spellings only: no typedef/VLA bounds or expressions hidden
		// in a type name. Those require a separate variably-modified type model.
		for _, token := range ts[1:] {
			if !(token == "(" || token == ")" || token == "*" || token == "char" || token == "short" || token == "int" || token == "long" || token == "signed" || token == "unsigned" || token == "float" || token == "double" || token == "_Bool" || token == "const" || token == "volatile" || token == "void") {
				return false
			}
		}
	} else if len(children) == 1 && ts[0] == "sizeof" {
		operand := stripped(children[0])
		kind := clang.Clang_getCursorKind(operand)
		if kind != clang.CkDeclRefExpr {
			parts := collectChildren(operand)
			spelling := tokens(tu, operand)
			if kind != clang.CkUnaryOperator || len(parts) != 1 || len(spelling) == 0 || spelling[0] != "*" || clang.Clang_getCursorKind(stripped(parts[0])) != clang.CkDeclRefExpr {
				return false
			}
		}
		if clang.Clang_Type_getSizeOf(clang.Clang_getCursorType(operand)) <= 0 {
			return false
		}
	} else {
		return false
	}
	evaluated := clang.Clang_Cursor_Evaluate(c)
	if evaluated == nil {
		return false
	}
	defer clang.Clang_EvalResult_dispose(evaluated)
	return clang.Clang_EvalResult_getKind(evaluated) == 1 && clang.Clang_EvalResult_getAsLongLong(evaluated) > 0
}

func simple(tu clang.CXTranslationUnit, c clang.CXCursor) bool {
	c2 := stripped(c)
	if fixedTypeQuery(tu, c2) {
		return true
	}
	children := collectChildren(c2)
	switch clang.Clang_getCursorKind(c2) {
	case clang.CkIntegerLiteral, 107, 110:
		// floating / character literals
		return true
	case clang.CkDeclRefExpr:
		typ := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)))
		return !strings.Contains(typ, "volatile") && !strings.Contains(typ, "_Atomic")
	case clang.CkUnaryOperator:
		ts := tokens(tu, c2)
		if len(ts) == 0 || !slices.Contains([]string{"&", "!", "+", "-", "~"}, ts[0]) {
			return false
		}
	case clang.CkBinaryOperator:
		if !slices.Contains(pureBinary, binaryOperator(tu, c2)) {
			// Absence of '=' in macro tokens is not positive evidence of purity.
			return false
		}
	default:
		return false
	}
	for _, child := range children {
		if !simple(tu, child) {
			return false
		}
	}
	return true
}

func storagePermission(typ clang.CXType, depth int) string {
	typ2 := clang.Clang_getCanonicalType(typ)
	if clang.Clang_isConstQualifiedType(typ2) != 0 {
		return "readonly"
	}
	if depth >= 32 {
		return "unknown"
	}
	if typ2.Kind == clang.TyConstantArray {
		return storagePermission(clang.Clang_getArrayElementType(typ2), depth+1)
	}
	// CXType_Record: partial const subobjects need field ranges.
	if typ2.Kind == 105 {
		for _, field := range collectChildren(clang.Clang_getTypeDeclaration(typ2)) {
			if clang.Clang_getCursorKind(field) == clang.CkFieldDecl && storagePermission(clang.Clang_getCursorType(field), depth+1) != "writable" {
				return "unknown"
			}
		}
	}
	return "writable"
}

func literalOffset(tu clang.CXTranslationUnit, c clang.CXCursor) (result bool) {
	value := stripped(c)
	if clang.Clang_getCursorKind(value) == clang.CkIntegerLiteral {
		return true
	}
	if fixedTypeQuery(tu, value) {
		return true
	}
	if clang.Clang_getCursorKind(value) == clang.CkUnaryOperator {
		parts := collectChildren(value)
		ts := tokens(tu, value)
		return len(parts) == 1 && len(ts) > 0 && slices.Contains([]string{"+", "-"}, ts[0]) && literalOffset(tu, parts[0])
	}
	return result
}

func shifted(tu clang.CXTranslationUnit, base *jsonNode, pointer clang.CXCursor, index clang.CXCursor, subtract bool) (result *jsonNode) {
	result = base
	if !slices.Contains([]string{"address", "pointer", "lastPointer"}, base.at("kind").getStr()) {
		return result
	}
	// Retain each step separately: an out-of-range intermediate pointer cannot
	// become valid by a later subtraction. Unknown steps remain unknown.
	if !result.has("offsets") {
		result.set("offsets", newJArray())
	}
	step := newJNull()
	if literalOffset(tu, index) {
		evaluated := clang.Clang_Cursor_Evaluate(index)
		if !(evaluated == nil) {
			defer clang.Clang_EvalResult_dispose(evaluated)
			if clang.Clang_EvalResult_getKind(evaluated) == 1 {
				representable := true
				if clang.Clang_EvalResult_isUnsignedInt(evaluated) != 0 {
					representable = clang.Clang_EvalResult_getAsUnsigned(evaluated) <= uint64(maxInt)
				}
				number := clang.Clang_EvalResult_getAsLongLong(evaluated)
				typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(stripped(pointer)))
				var element clang.CXType
				if typ.Kind == clang.TyPointer {
					element = clang.Clang_getPointeeType(typ)
				} else {
					element = clang.Clang_getArrayElementType(typ)
				}
				width := clang.Clang_Type_getSizeOf(element)
				if representable && number != minInt && width > 0 && abs(number) <= maxInt/width {
					bytes := number * width
					var t2_ int64
					if subtract {
						t2_ = -bytes
					} else {
						t2_ = bytes
					}
					step = jsonOf(t2_)
				}
			}
		}
	}
	result.at("offsets").add(step)
	return result
}

func pointerOperands(tu clang.CXTranslationUnit, parts []clang.CXCursor, commutative bool) (result []clang.CXCursor) {
	if len(parts) != 2 {
		return result
	}
	var t1_ int
	if commutative {
		t1_ = 1
	} else {
		t1_ = 0
	}
	for baseIndex, end_ := 0, t1_; baseIndex <= end_; baseIndex++ {
		index := 1 - baseIndex
		baseType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(stripped(parts[baseIndex]))).Kind
		indexType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(stripped(parts[index]))).Kind
		if ((int(baseType) == clang.TyPointer || int(baseType) == clang.TyConstantArray) && ((indexType >= int32(3) && indexType <= int32(20)) || indexType == clang.TyEnum)) && simple(tu, parts[index]) {
			return []clang.CXCursor{parts[baseIndex], parts[index]}
		}
	}
	return result
}

func argument(tu clang.CXTranslationUnit, c clang.CXCursor) *jsonNode {
	c2 := stripped(c)
	kind := clang.Clang_getCursorKind(c2)
	if kind == clang.CkIntegerLiteral {
		evaluated := clang.Clang_Cursor_Evaluate(c2)
		if !(evaluated == nil) {
			zero := clang.Clang_EvalResult_getKind(evaluated) == 1 && clang.Clang_EvalResult_getAsLongLong(evaluated) == 0
			clang.Clang_EvalResult_dispose(evaluated)
			if zero {
				return jsonObject("kind", jsonOf("null"))
			}
		}
	}
	if (int(kind) == clang.CkCallExpr || int(kind) == 116) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind == clang.TyPointer {
		return jsonObject("kind", jsonOf("lastPointer"))
	}
	if kind == clang.CkUnaryOperator {
		ts := tokens(tu, c2)
		children := collectChildren(c2)
		if len(ts) > 0 && ts[0] == "&" && len(children) == 1 {
			value := stripped(children[0])
			if clang.Clang_getCursorKind(value) == clang.CkDeclRefExpr {
				return jsonObject("kind", jsonOf("address"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(value))))
			}
			if clang.Clang_getCursorKind(value) == clang.CkArraySubscriptExpr {
				parts := pointerOperands(tu, collectChildren(value), true)
				if len(parts) == 2 {
					return shifted(tu, argument(tu, parts[0]), parts[0], parts[1], false)
				}
			}
		}
	}
	if kind == clang.CkDeclRefExpr {
		typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind
		if typ == clang.TyPointer {
			return jsonObject("kind", jsonOf("pointer"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(c2))))
		}
		if typ == clang.TyConstantArray {
			return jsonObject("kind", jsonOf("address"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(c2))))
		}
	}
	if kind == clang.CkBinaryOperator && slices.Contains([]string{"+", "-"}, binaryOperator(tu, c2)) {
		parts := pointerOperands(tu, collectChildren(c2), binaryOperator(tu, c2) == "+")
		if len(parts) == 2 {
			base := argument(tu, parts[0])
			if slices.Contains([]string{"address", "pointer", "lastPointer"}, base.at("kind").getStr()) {
				return shifted(tu, base, parts[0], parts[1], binaryOperator(tu, c2) == "-")
			}
		}
	}
	// A compile-time integer constant (`64`, `sizeof(buf)`) keeps its value, so a byte count passed
	// to a mark-setting API or a borrow is a fact rather than a guess. Only what Clang folds as a
	// constant expression; no run-time value is inferred.
	if clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind != clang.TyPointer {
		evaluated := clang.Clang_Cursor_Evaluate(c2)
		if !(evaluated == nil) {
			isInt := clang.Clang_EvalResult_getKind(evaluated) == 1
			var value int64
			if isInt {
				value = clang.Clang_EvalResult_getAsLongLong(evaluated)
			} else {
				value = 0
			}
			clang.Clang_EvalResult_dispose(evaluated)
			if isInt {
				return jsonObject("kind", jsonOf("value"), "constant", jsonOf(value))
			}
		}
	}
	if simple(tu, c2) {
		return jsonObject("kind", jsonOf("value"))
	}
	return jsonObject("kind", jsonOf("unknown"))
}

func memoryNode(c clang.CXCursor, value *jsonNode, mode string, optional bool) *jsonNode {
	return jsonObject("kind", jsonOf("memory"), "line", jsonOf(clang.StartLine(c)), "value", value, "mode", jsonOf(mode), "optional", jsonOf(optional), "accessBytes", jsonOf(max(int64(0), clang.Clang_Type_getSizeOf(clang.Clang_getCursorType(c)))), "accessAlignment", jsonOf(max(int64(0), clang.Clang_Type_getAlignOf(clang.Clang_getCursorType(c)))))
}

func pointee(tu clang.CXTranslationUnit, c clang.CXCursor) *jsonNode {
	c2 := stripped(c)
	typ := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)))
	if strings.Contains(typ, "volatile") || strings.Contains(typ, "_Atomic") {
		return jsonObject("kind", jsonOf("unknown"))
	}
	parts := collectChildren(c2)
	kind := clang.Clang_getCursorKind(c2)
	if kind == clang.CkDeclRefExpr && ((clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind >= int32(2) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind <= int32(32)) || clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind == clang.TyEnum) {
		return jsonObject("kind", jsonOf("address"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(c2))))
	}
	if kind == clang.CkArraySubscriptExpr {
		operands := pointerOperands(tu, parts, true)
		if len(operands) == 2 {
			return shifted(tu, argument(tu, operands[0]), operands[0], operands[1], false)
		}
	}
	if kind == clang.CkUnaryOperator && len(parts) == 1 {
		ts := tokens(tu, c2)
		if len(ts) > 0 && ts[0] == "*" {
			return argument(tu, parts[0])
		}
	}
	return jsonObject("kind", jsonOf("unknown"))
}

func integerValue(c clang.CXCursor) (result tOkValue) {
	// The value of an integer constant expression, when it fits the analyzer's integers.
	evaluated := clang.Clang_Cursor_Evaluate(c)
	if evaluated == nil {
		return result
	}
	defer clang.Clang_EvalResult_dispose(evaluated)
	if clang.Clang_EvalResult_getKind(evaluated) != 1 {
		return result
	}
	if clang.Clang_EvalResult_isUnsignedInt(evaluated) != 0 {
		value := clang.Clang_EvalResult_getAsUnsigned(evaluated)
		if value > uint64(maxInt) {
			return result
		}
		return tOkValue{true, int64(value)}
	}
	return tOkValue{true, clang.Clang_EvalResult_getAsLongLong(evaluated)}
}

// A volatile access at an address fixed by an integer constant: `*(volatile T *)K` or
// `((S *)K)->field`. `found` says the expression has that shape; `ok` that its address and width
// are established. Anything else is left to the ordinary rules.
func mmioTarget(tu clang.CXTranslationUnit, original clang.CXCursor) (result tFoundOkAddressWidth) {
	c := stripped(original)
	typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(c))
	if !strings.Contains(clang.Clang_getTypeSpelling(typ), "volatile") {
		return result
	}
	constantBase := func(pointer clang.CXCursor) (result tOkAddressPointee) {

		conversion := stripped(pointer)
		if clang.Clang_getCursorKind(conversion) != clang.CkCStyleCastExpr {
			return result
		}
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(conversion)).Kind != clang.TyPointer {
			return result
		}
		var operands []clang.CXCursor
		for _, child := range collectChildren(conversion) {
			if clang.Clang_getCursorKind(child) != clang.CkTypeRef {
				operands = append(operands, child)
			}
		}
		if len(operands) != 1 || !(clang.Clang_getCanonicalType(clang.Clang_getCursorType(operands[0])).Kind >= int32(3) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(operands[0])).Kind <= int32(20)) {
			return result
		}
		value := integerValue(operands[0])
		if !value.ok || value.value < 0 {
			return result
		}
		return tOkAddressPointee{true, value.value, clang.Clang_getCanonicalType(clang.Clang_getPointeeType(clang.Clang_getCanonicalType(clang.Clang_getCursorType(conversion))))}
	}
	parts := collectChildren(c)
	kind := clang.Clang_getCursorKind(c)
	if kind == clang.CkUnaryOperator && len(parts) == 1 {
		base := constantBase(parts[0])
		if !base.ok || clang.Clang_equalTypes(base.pointee, typ) == 0 {
			return result
		}
		result.found = true
		width := clang.Clang_Type_getSizeOf(typ)
		if width <= 0 {
			result.reason = "register access width is not established"
			return result
		}
		return tFoundOkAddressWidth{true, true, base.address, width, ""}
	}
	if kind == clang.CkMemberRefExpr && len(parts) == 1 {
		base := constantBase(parts[0])
		// CXType_Record: `->` on a register block
		if !base.ok || base.pointee.Kind != 105 {
			return result
		}
		result.found = true
		field := clang.Clang_getCursorReferenced(c)
		if clang.Clang_Cursor_isBitField(field) != 0 {
			result.reason = "bit-field register access is not modeled"
			return result
		}
		offset := clang.Clang_Cursor_getOffsetOfField(field)
		width := clang.Clang_Type_getSizeOf(typ)
		if offset < 0 || offset%8 != 0 || width <= 0 {
			result.reason = "register field position is not established"
			return result
		}
		return tFoundOkAddressWidth{true, true, base.address + (offset / 8), width, ""}
	}
	return result
}

func mmioNode(c clang.CXCursor, target tFoundOkAddressWidth, mode string, operation string, value *jsonNode) *jsonNode {
	if !target.ok {
		return jsonObject("kind", jsonOf("unknown"), "line", jsonOf(clang.StartLine(c)), "reason", jsonOf(target.reason))
	}
	return jsonObject("kind", jsonOf("mmio"), "line", jsonOf(clang.StartLine(c)), "mode", jsonOf(mode), "address", jsonOf(target.address), "width", jsonOf(target.width), "operation", jsonOf(operation), "value", value)
}

func reads(tu clang.CXTranslationUnit, c clang.CXCursor) (result tOkNodes) {
	c2 := stripped(c)
	if fixedTypeQuery(tu, c2) {
		return tOkNodes{true, []*jsonNode{}}
	}
	kind := clang.Clang_getCursorKind(c2)
	parts := collectChildren(c2)
	typ := clang.Clang_getTypeSpelling(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)))
	register := mmioTarget(tu, c2)
	if register.found {
		if !register.ok {
			return result
		}
		return tOkNodes{true, []*jsonNode{mmioNode(c2, register, "read", "", newJNull())}}
	}
	if strings.Contains(typ, "volatile") || strings.Contains(typ, "_Atomic") {
		return result
	}
	switch kind {
	case clang.CkIntegerLiteral, 107, 110:
		result.ok = true
		return result
	case clang.CkDeclRefExpr:
		result.ok = true
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind == clang.TyPointer {
			result.nodes = append(result.nodes, jsonObject("kind", jsonOf("pointerValue"), "line", jsonOf(clang.StartLine(c2)), "value", argument(tu, c2)))
		}
		if !slices.Contains([]int{clang.TyPointer, clang.TyConstantArray, clang.TyIncompleteArray, clang.TyVariableArray, clang.TyDependentSizedArray}, int(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind)) {
			result.nodes = append(result.nodes, memoryNode(c2, jsonObject("kind", jsonOf("address"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(c2)))), "read", true))
		}
		return result
	case clang.CkArraySubscriptExpr:
		value := pointee(tu, c2)
		if value.at("kind").getStr() == "unknown" {
			return result
		}
		base := reads(tu, parts[0])
		index := reads(tu, parts[1])
		if !base.ok || !index.ok {
			return result
		}
		result.nodes = slices.Concat(slices.Concat(base.nodes, index.nodes), []*jsonNode{memoryNode(c2, value, "read", false)})
		result.ok = true
		return result
	case 116:
		// CXCursor_ConditionalOperator: scalar read-only arms only.
		valueType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind
		if len(parts) != 3 || !(valueType >= int32(3) && valueType <= int32(20)) && valueType != clang.TyEnum {
			return result
		}
		condition := reads(tu, parts[0])
		yes := reads(tu, parts[1])
		no := reads(tu, parts[2])
		if !condition.ok || !yes.ok || !no.ok {
			return result
		}
		branch := jsonObject("kind", jsonOf("if"), "line", jsonOf(clang.StartLine(c2)), "condition", jsonOf("unknown"), "conditionValue", statusExpression(tu, parts[0]), "then", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[1])), "children", jsonOf(yes.nodes)), "else", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[2])), "children", jsonOf(no.nodes)))
		return tOkNodes{true, slices.Concat(condition.nodes, []*jsonNode{branch})}
	case clang.CkUnaryOperator:
		ts := tokens(tu, c2)
		if len(ts) == 0 || len(parts) != 1 {
			return result
		}
		if ts[0] == "&" {
			value := stripped(parts[0])
			if clang.Clang_getCursorKind(value) == clang.CkDeclRefExpr {
				result.ok = true
				return result
			}
			if clang.Clang_getCursorKind(value) == clang.CkArraySubscriptExpr {
				children := collectChildren(value)
				if len(children) == 2 && argument(tu, c2).at("kind").getStr() != "unknown" {
					base := reads(tu, children[0])
					index := reads(tu, children[1])
					return tOkNodes{base.ok && index.ok, slices.Concat(slices.Concat(base.nodes, index.nodes), []*jsonNode{jsonObject("kind", jsonOf("pointerFormation"), "line", jsonOf(clang.StartLine(c2)), "value", argument(tu, c2))})}
				}
			}
			return result
		}
		if ts[0] == "*" {
			value := pointee(tu, c2)
			if value.at("kind").getStr() == "unknown" {
				return result
			}
			base := reads(tu, parts[0])
			if !base.ok {
				return result
			}
			result.ok = true
			result.nodes = slices.Concat(base.nodes, []*jsonNode{memoryNode(c2, value, "read", false)})
			return result
		}
		if !slices.Contains([]string{"!", "+", "-", "~"}, ts[0]) {
			return result
		}
	case clang.CkBinaryOperator:
		op := binaryOperator(tu, c2)
		if !slices.Contains(pureBinary, op) {
			return result
		}
		if op == "&&" || op == "||" {
			evaluated := clang.Clang_Cursor_Evaluate(parts[0])
			if !(evaluated == nil) {
				known := clang.Clang_EvalResult_getKind(evaluated) == 1
				truth := known && clang.Clang_EvalResult_getAsLongLong(evaluated) != 0
				clang.Clang_EvalResult_dispose(evaluated)
				if known && (op == "&&" && !truth || op == "||" && truth) {
					return reads(tu, parts[0])
				}
			}
			left := reads(tu, parts[0])
			right := reads(tu, parts[1])
			if !left.ok || !right.ok {
				return result
			}
			evaluatedRight := jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[1])), "children", jsonOf(right.nodes))
			skippedRight := jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(c2)), "children", newJArray())
			var t1_ *jsonNode
			if op == "&&" {
				t1_ = evaluatedRight
			} else {
				t1_ = skippedRight
			}
			var t2_ *jsonNode
			if op == "&&" {
				t2_ = skippedRight
			} else {
				t2_ = evaluatedRight
			}
			branch := jsonObject("kind", jsonOf("if"), "line", jsonOf(clang.StartLine(c2)), "condition", jsonOf("unknown"), "conditionValue", statusExpression(tu, parts[0]), "then", t1_, "else", t2_)
			return tOkNodes{true, slices.Concat(left.nodes, []*jsonNode{branch})}
		}
	case 119:
	// array initializer list; declarations still reject record initialization
	default:
		return result
	}
	for _, child := range parts {
		childReads := reads(tu, child)
		if !childReads.ok {
			return tOkNodes{false, []*jsonNode{}}
		}
		result.nodes = append(result.nodes, childReads.nodes...)
	}
	if kind == clang.CkBinaryOperator && slices.Contains([]string{"+", "-"}, binaryOperator(tu, c2)) && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c2)).Kind == clang.TyPointer {
		result.nodes = append(result.nodes, jsonObject("kind", jsonOf("pointerFormation"), "line", jsonOf(clang.StartLine(c2)), "value", argument(tu, c2)))
	}
	if kind == clang.CkBinaryOperator && binaryOperator(tu, c2) == "-" && len(parts) == 2 && clang.Clang_getCanonicalType(clang.Clang_getCursorType(parts[0])).Kind == clang.TyPointer && clang.Clang_getCanonicalType(clang.Clang_getCursorType(parts[1])).Kind == clang.TyPointer {
		result.nodes = append(result.nodes, jsonObject("kind", jsonOf("pointerDifference"), "line", jsonOf(clang.StartLine(c2)), "left", argument(tu, parts[0]), "right", argument(tu, parts[1])))
	}
	if kind == clang.CkBinaryOperator && len(parts) == 2 && slices.Contains([]string{"<", ">", "<=", ">=", "==", "!="}, binaryOperator(tu, c2)) && (clang.Clang_getCanonicalType(clang.Clang_getCursorType(parts[0])).Kind == clang.TyPointer || clang.Clang_getCanonicalType(clang.Clang_getCursorType(parts[1])).Kind == clang.TyPointer) {
		result.nodes = append(result.nodes, jsonObject("kind", jsonOf("pointerComparison"), "line", jsonOf(clang.StartLine(c2)), "operator", jsonOf(binaryOperator(tu, c2)), "left", argument(tu, parts[0]), "right", argument(tu, parts[1])))
	}
	result.ok = true
	return result
}

func preceded(n *jsonNode, prefix []*jsonNode) *jsonNode {
	if len(prefix) == 0 {
		return n
	}
	return jsonObject("kind", jsonOf("sequence"), "line", n.at("line"), "children", jsonOf(slices.Concat(prefix, []*jsonNode{n})))
}

func pointerUpdate(c clang.CXCursor, target clang.CXCursor, value *jsonNode, prefix []*jsonNode) *jsonNode {
	return preceded(jsonObject("kind", jsonOf("pointerStore"), "line", jsonOf(clang.StartLine(c)), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(target))), "value", value), slices.Concat(prefix, []*jsonNode{jsonObject("kind", jsonOf("pointerFormation"), "line", jsonOf(clang.StartLine(c)), "value", value)}))
}

func statusExpression(tu clang.CXTranslationUnit, original clang.CXCursor) *jsonNode {
	c := stripped(original)
	kind := clang.Clang_getCursorKind(c)
	children := collectChildren(c)
	if kind == 116 && len(children) == 3 && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == 17 {
		return jsonObject("kind", jsonOf("choice"), "condition", statusExpression(tu, children[0]), "then", statusExpression(tu, children[1]), "else", statusExpression(tu, children[2]))
	}
	if kind == clang.CkDeclRefExpr {
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == 17 {
			return jsonObject("kind", jsonOf("variable"), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(c))))
		}
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyPointer {
			return jsonObject("kind", jsonOf("pointerTruth"), "value", argument(tu, c))
		}
		return jsonObject("kind", jsonOf("unknown"))
	}
	if kind == clang.CkCallExpr {
		return jsonObject("kind", jsonOf("lastCall"))
	}
	if kind == clang.CkUnaryOperator && len(children) == 1 {
		ts := tokens(tu, c)
		if len(ts) > 0 && ts[0] == "!" {
			return jsonObject("kind", jsonOf("not"), "value", statusExpression(tu, children[0]))
		}
	}
	if kind == clang.CkBinaryOperator {
		op := binaryOperator(tu, c)
		if op == "==" || op == "!=" || op == "&&" || op == "||" {
			return jsonObject("kind", jsonOf(op), "left", statusExpression(tu, children[0]), "right", statusExpression(tu, children[1]))
		}
	}
	evaluated := clang.Clang_Cursor_Evaluate(c)
	if !(evaluated == nil) {
		defer clang.Clang_EvalResult_dispose(evaluated)
		if clang.Clang_EvalResult_getKind(evaluated) == 1 {
			var t1_ string
			if clang.Clang_EvalResult_getAsLongLong(evaluated) == 0 {
				t1_ = "zero"
			} else {
				t1_ = "nonzero"
			}
			return jsonObject("kind", jsonOf("constant"), "value", jsonOf(t1_))
		}
	}
	return jsonObject("kind", jsonOf("unknown"))
}

func resultCall(tu clang.CXTranslationUnit, original clang.CXCursor) (result tFoundCursor) {
	c := stripped(original)
	kind := clang.Clang_getCursorKind(c)
	children := collectChildren(c)
	if kind == clang.CkCallExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == 17 {
		return tFoundCursor{true, c}
	}
	if kind == clang.CkUnaryOperator && len(children) == 1 {
		ts := tokens(tu, c)
		if len(ts) > 0 && ts[0] == "!" {
			return resultCall(tu, children[0])
		}
	}
	if kind == clang.CkBinaryOperator && slices.Contains([]string{"==", "!="}, binaryOperator(tu, c)) {
		for i := 0; i <= 1; i++ {
			other := children[1-i]
			effects := reads(tu, other)
			// Do not reorder a call against a memory read (completion may end a loan).
			if effects.ok && len(effects.nodes) == 0 && statusExpression(tu, other).at("kind").getStr() == "constant" {
				found := resultCall(tu, children[i])
				if found.found {
					return found
				}
			}
		}
	}
	return result
}

func forSlots(tu clang.CXTranslationUnit, c clang.CXCursor) (result []int) {
	// Locate optional header slots using source tokens, then require a one-to-one
	// correspondence with Clang children. Never guess from the child count.
	var data []clang.CXToken
	var count uint32
	tokenize(tu, clang.Clang_getCursorExtent(c), &data, &count)
	defer disposeTokens(tu, data, count)
	items := data
	var spellings []string
	var offsets []int
	for i := range int(count) {
		if clang.Clang_getTokenKind(items[i]) != clang.TkComment {
			spellings = append(spellings, clang.Clang_getTokenSpelling(tu, items[i]))
			offsets = append(offsets, clang.OffsetOf(clang.Clang_getTokenLocation(tu, items[i])))
		}
	}
	if len(spellings) < 5 || spellings[0] != "for" || spellings[1] != "(" {
		return result
	}
	if offsets[0] != clang.StartOffset(c) {
		return result
	}
	depth := 1
	var separators []int
	close_ := -1
	for i, end_ := 2, len(spellings); i < end_; i++ {
		if spellings[i] == "(" {
			depth++
		} else if spellings[i] == ")" {
			depth--
			if depth == 0 {
				close_ = i
				break
			}
		} else if spellings[i] == ";" && depth == 1 {
			separators = append(separators, i)
		}
	}
	if close_ < 0 || len(separators) != 2 {
		return result
	}
	bounds := []int{1, separators[0], separators[1], close_}
	children := collectChildren(c)
	if len(children) == 0 || clang.StartOffset(children[len(children)-1]) < offsets[close_]+1 {
		return result
	}
	slots := []int{-1, -1, -1, len(children) - 1}
	for i := range len(children) - 1 {
		found := false
		for slot := 0; slot <= 2; slot++ {
			if clang.StartOffset(children[i]) > offsets[bounds[slot]] && clang.StartOffset(children[i]) < offsets[bounds[slot+1]] && clang.EndOffset(children[i]) <= offsets[bounds[slot+1]]+(func() int {
				if slot == 0 {
					return 1
				} else {
					return 0
				}
			}()) {
				if slots[slot] >= 0 {
					return result
				}
				slots[slot] = i
				found = true
				break
			}
		}
		if !found {
			return result
		}
	}
	for slot := 0; slot <= 2; slot++ {
		if (bounds[slot+1] > bounds[slot]+1) != (slots[slot] >= 0) {
			return result
		}
	}
	return slots
}

func boundedSignedCounter(tu clang.CXTranslationUnit, decl clang.CXCursor, condition clang.CXCursor, body clang.CXCursor, update clang.CXCursor) (result bool) {
	// A signed `for` counter update that cannot overflow: the update is `i++`/`++i` under the
	// condition `i < E` (or `E > i`), or `i--`/`--i` under `i > E` (or `E < i`), compared in the
	// counter's own type. The condition then bounds i below the type's maximum (above its minimum)
	// whenever the update runs, provided nothing changes i between the test and the update: i is an
	// automatic variable or parameter of this C function, its address is never formed, and inside
	// the condition and body it is only read. Any other form stays unsupported.
	if clang.Clang_getCursorLanguage(decl) != 1 {
		return result
	}
	var operand clang.CXCursor
	{
		u := stripped(update)
		if clang.Clang_getCursorKind(u) != clang.CkUnaryOperator {
			return result
		}
		parts := collectChildren(u)
		if len(parts) != 1 {
			return result
		}
		operand = parts[0]
	}
	target := stripped(operand)
	ts := tokens(tu, stripped(update))
	names := tokens(tu, target)
	if clang.Clang_getCursorKind(target) != clang.CkDeclRefExpr || len(names) != 1 || len(ts) != 2 {
		return result
	}
	var increment bool
	if ts[0] == "++" && ts[1] == names[0] || ts[1] == "++" && ts[0] == names[0] {
		increment = true
	} else if ts[0] == "--" && ts[1] == names[0] || ts[1] == "--" && ts[0] == names[0] {
		increment = false
	} else {
		return result
	}
	counter := clang.Clang_getCursorReferenced(target)
	counterType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(counter))
	// int, long, long long: no promotion, so the update is arithmetic in the counter's own type
	if !slices.Contains([]int{clang.CkVarDecl, clang.CkParmDecl}, int(clang.Clang_getCursorKind(counter))) || !(counterType.Kind >= int32(17) && counterType.Kind <= int32(19)) {
		return result
	}
	spelling := clang.Clang_getTypeSpelling(counterType)
	if strings.Contains(spelling, "volatile") || strings.Contains(spelling, "_Atomic") {
		return result
	}
	if slices.Contains([]int{clang.ScStatic, clang.ScExtern}, int(clang.Clang_Cursor_getStorageClass(counter))) || clang.Clang_equalCursors(clang.Clang_getCursorSemanticParent(counter), decl) == 0 {
		return result
	}
	test := stripped(condition)
	if clang.Clang_getCursorKind(test) != clang.CkBinaryOperator {
		return result
	}
	sides := collectChildren(test)
	if len(sides) != 2 {
		return result
	}
	op := binaryOperator(tu, test)
	var side int
	if increment && op == "<" || !increment && op == ">" {
		side = 0
	} else if increment && op == ">" || !increment && op == "<" {
		side = 1
	} else {
		return result
	}
	compared := stripped(sides[side])
	if clang.Clang_getCursorKind(compared) != clang.CkDeclRefExpr || clang.Clang_equalCursors(clang.Clang_getCursorReferenced(compared), counter) == 0 {
		return result
	}
	// both operands converted to the counter's type, not to a wider common type
	for _, s := range sides {
		if clang.Clang_getCanonicalType(clang.Clang_getCursorType(s)).Kind != counterType.Kind {
			return result
		}
	}
	// every reference: a plain read, or (outside the condition and body) a direct assignment
	var guarded []tFirstLast
	guarded = append(guarded, tFirstLast{clang.StartOffset(condition), clang.EndOffset(condition)})
	guarded = append(guarded, tFirstLast{clang.StartOffset(body), clang.EndOffset(body)})
	ok := true
	var scan func(c clang.CXCursor, ancestors []clang.CXCursor)
	scan = func(c clang.CXCursor, ancestors []clang.CXCursor) {

		if !ok {
			return
		}
		if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr && clang.Clang_equalCursors(clang.Clang_getCursorReferenced(c), counter) != 0 {
			if clang.StartOffset(c) == clang.StartOffset(target) && clang.EndOffset(c) == clang.EndOffset(target) {
				return
			}
			i := len(ancestors) - 1
			child := c
			for i >= 0 && clang.Clang_getCursorKind(ancestors[i]) == clang.CkParenExpr {
				child = ancestors[i]
				i--
			}
			if i < 0 {
				ok = false
				return
			}
			parent := ancestors[i]
			kind := clang.Clang_getCursorKind(parent)
			// lvalue-to-rvalue conversion: a read
			if kind == clang.CkUnexposedExpr {
				return
			}
			write := false
			if kind == clang.CkUnaryOperator {
				t := tokens(tu, parent)
				write = len(t) > 0 && (slices.Contains([]string{"++", "--"}, t[0]) || slices.Contains([]string{"++", "--"}, t[len(t)-1]))
			} else if int(kind) == clang.CkBinaryOperator || int(kind) == clang.CkCompoundAssign {
				parts := collectChildren(parent)
				write = len(parts) == 2 && clang.StartOffset(parts[0]) == clang.StartOffset(child) && clang.EndOffset(parts[0]) == clang.EndOffset(child) && (kind == clang.CkCompoundAssign || binaryOperator(tu, parent) == "=")
			}
			if !write {
				ok = false
				return
			}
			for _, g := range guarded {
				if clang.StartOffset(c) >= g.first && clang.EndOffset(c) <= g.last {
					ok = false
					return
				}
			}
			return
		}
		next := slices.Concat(ancestors, []clang.CXCursor{c})
		for _, child := range collectChildren(c) {
			scan(child, next)
		}
	}
	scan(decl, []clang.CXCursor{})
	return ok
}

func collectProtocolFacts(tu clang.CXTranslationUnit, decl clang.CXCursor) (result *jsonNode) {
	returnsInt := clang.Clang_getCanonicalType(clang.Clang_getResultType(clang.Clang_getCursorType(decl))).Kind == 17
	returnsPointer := clang.Clang_getCanonicalType(clang.Clang_getResultType(clang.Clang_getCursorType(decl))).Kind == clang.TyPointer
	var node func(c clang.CXCursor) (result *jsonNode)
	var expression func(c clang.CXCursor) (result tOkCallsPrefixValue)
	expression = func(c clang.CXCursor) (result tOkCallsPrefixValue) {

		effects := reads(tu, c)
		if effects.ok {
			return tOkCallsPrefixValue{true, false, slices.Clone(effects.nodes), statusExpression(tu, c)}
		}
		value := stripped(c)
		if clang.Clang_getCursorKind(value) == clang.CkBinaryOperator && slices.Contains([]string{"==", "!="}, binaryOperator(tu, value)) {
			parts := collectChildren(value)
			if len(parts) == 2 {
				for pointerIndex := 0; pointerIndex <= 1; pointerIndex++ {
					nullIndex := 1 - pointerIndex
					if clang.Clang_getCanonicalType(clang.Clang_getCursorType(stripped(parts[pointerIndex]))).Kind != clang.TyPointer {
						continue
					}
					nullReads := reads(tu, parts[nullIndex])
					if !nullReads.ok || len(nullReads.nodes) != 0 || argument(tu, parts[nullIndex]).at("kind").getStr() != "null" {
						continue
					}
					operand := expression(parts[pointerIndex])
					if !operand.ok {
						return result
					}
					target := argument(tu, parts[pointerIndex])
					truth := jsonObject("kind", jsonOf("pointerTruth"), "value", target)
					comparison := jsonObject("kind", jsonOf("pointerComparison"), "line", jsonOf(clang.StartLine(value)), "operator", jsonOf(binaryOperator(tu, value)), "left", target, "right", jsonObject("kind", jsonOf("null")))
					var t12_ *jsonNode
					if binaryOperator(tu, value) == "==" {
						t12_ = jsonObject("kind", jsonOf("not"), "value", truth)
					} else {
						t12_ = truth
					}
					return tOkCallsPrefixValue{true, operand.calls, slices.Concat(operand.prefix, []*jsonNode{comparison}), t12_}
				}
			}
		}
		if clang.Clang_getCursorKind(value) == clang.CkBinaryOperator && clang.Clang_getCanonicalType(clang.Clang_getCursorType(value)).Kind == clang.TyPointer && slices.Contains([]string{"+", "-"}, binaryOperator(tu, value)) {
			parts := pointerOperands(tu, collectChildren(value), binaryOperator(tu, value) == "+")
			if len(parts) != 2 || !literalOffset(tu, parts[1]) {
				return result
			}
			index := reads(tu, parts[1])
			if !index.ok || len(index.nodes) != 0 {
				return result
			}
			base := expression(parts[0])
			target := argument(tu, value)
			if !base.ok || target.at("kind").getStr() == "unknown" {
				return result
			}
			return tOkCallsPrefixValue{true, base.calls, slices.Concat(base.prefix, []*jsonNode{jsonObject("kind", jsonOf("pointerFormation"), "line", jsonOf(clang.StartLine(value)), "value", target)}), jsonObject("kind", jsonOf("pointerTruth"), "value", target)}
		}
		if clang.Clang_getCursorKind(value) == clang.CkArraySubscriptExpr {
			typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(value))
			spelling := clang.Clang_getTypeSpelling(typ)
			if !(typ.Kind >= int32(3) && typ.Kind <= int32(20)) && typ.Kind != clang.TyEnum || strings.Contains(spelling, "volatile") || strings.Contains(spelling, "_Atomic") {
				return result
			}
			parts := pointerOperands(tu, collectChildren(value), true)
			if len(parts) != 2 || !literalOffset(tu, parts[1]) {
				return result
			}
			index := reads(tu, parts[1])
			if !index.ok || len(index.nodes) != 0 {
				return result
			}
			base := expression(parts[0])
			target := pointee(tu, value)
			if !base.ok || target.at("kind").getStr() == "unknown" {
				return result
			}
			return tOkCallsPrefixValue{true, base.calls, slices.Concat(base.prefix, []*jsonNode{memoryNode(value, target, "read", false)}), jsonObject("kind", jsonOf("unknown"))}
		}
		if clang.Clang_getCursorKind(value) == clang.CkUnaryOperator {
			parts := collectChildren(value)
			ts := tokens(tu, value)
			if len(parts) == 1 && len(ts) > 0 && ts[0] == "!" {
				operand := expression(parts[0])
				if !operand.ok {
					return result
				}
				return tOkCallsPrefixValue{true, operand.calls, slices.Clone(operand.prefix), jsonObject("kind", jsonOf("not"), "value", operand.value)}
			}
			if len(parts) == 1 && len(ts) > 0 && ts[0] == "&" {
				indexed := stripped(parts[0])
				if clang.Clang_getCursorKind(indexed) != clang.CkArraySubscriptExpr {
					return result
				}
				operands := pointerOperands(tu, collectChildren(indexed), true)
				if len(operands) != 2 || !literalOffset(tu, operands[1]) {
					return result
				}
				index := reads(tu, operands[1])
				if !index.ok || len(index.nodes) != 0 {
					return result
				}
				base := expression(operands[0])
				target := argument(tu, value)
				if !base.ok || target.at("kind").getStr() == "unknown" {
					return result
				}
				return tOkCallsPrefixValue{true, base.calls, slices.Concat(base.prefix, []*jsonNode{jsonObject("kind", jsonOf("pointerFormation"), "line", jsonOf(clang.StartLine(value)), "value", target)}), jsonObject("kind", jsonOf("pointerTruth"), "value", target)}
			}
			if len(parts) == 1 && len(ts) > 0 && ts[0] == "*" {
				typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(value))
				spelling := clang.Clang_getTypeSpelling(typ)
				if !(typ.Kind >= int32(3) && typ.Kind <= int32(20)) && typ.Kind != clang.TyEnum || strings.Contains(spelling, "volatile") || strings.Contains(spelling, "_Atomic") {
					return result
				}
				operand := expression(parts[0])
				target := pointee(tu, value)
				if !operand.ok || target.at("kind").getStr() == "unknown" {
					return result
				}
				return tOkCallsPrefixValue{true, operand.calls, slices.Concat(operand.prefix, []*jsonNode{memoryNode(value, target, "read", false)}), jsonObject("kind", jsonOf("unknown"))}
			}
		}
		if clang.Clang_getCursorKind(value) == clang.CkBinaryOperator && slices.Contains([]string{"&&", "||"}, binaryOperator(tu, value)) {
			parts := collectChildren(value)
			if len(parts) != 2 {
				return result
			}
			left := expression(parts[0])
			right := expression(parts[1])
			if !left.ok || !right.ok {
				return result
			}
			conjunction := binaryOperator(tu, value) == "&&"
			evaluated := jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[1])), "children", jsonOf(slices.Concat(right.prefix, []*jsonNode{jsonObject("kind", jsonOf("scalarResult"), "line", jsonOf(clang.StartLine(parts[1])), "value", right.value)})))
			var t13_ string
			if conjunction {
				t13_ = "zero"
			} else {
				t13_ = "nonzero"
			}
			skipped := jsonObject("kind", jsonOf("scalarResult"), "line", jsonOf(clang.StartLine(value)), "value", jsonObject("kind", jsonOf("constant"), "value", jsonOf(t13_)))
			var t14_ *jsonNode
			if conjunction {
				t14_ = evaluated
			} else {
				t14_ = skipped
			}
			var t15_ *jsonNode
			if conjunction {
				t15_ = skipped
			} else {
				t15_ = evaluated
			}
			branch := jsonObject("kind", jsonOf("if"), "line", jsonOf(clang.StartLine(value)), "condition", jsonOf("unknown"), "conditionValue", left.value, "then", t14_, "else", t15_)
			return tOkCallsPrefixValue{true, true, slices.Concat(left.prefix, []*jsonNode{branch}), jsonObject("kind", jsonOf("lastCall"))}
		}
		if clang.Clang_getCursorKind(value) == 116 && clang.Clang_getCanonicalType(clang.Clang_getCursorType(value)).Kind == 17 {
			parts := collectChildren(value)
			if len(parts) != 3 {
				return result
			}
			condition := expression(parts[0])
			yes := expression(parts[1])
			no := expression(parts[2])
			if !condition.ok || !yes.ok || !no.ok {
				return result
			}
			yesValue := jsonObject("kind", jsonOf("scalarResult"), "line", jsonOf(clang.StartLine(parts[1])), "value", yes.value)
			noValue := jsonObject("kind", jsonOf("scalarResult"), "line", jsonOf(clang.StartLine(parts[2])), "value", no.value)
			branch := jsonObject("kind", jsonOf("if"), "line", jsonOf(clang.StartLine(value)), "condition", jsonOf("unknown"), "conditionValue", condition.value, "then", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[1])), "children", jsonOf(slices.Concat(yes.prefix, []*jsonNode{yesValue}))), "else", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[2])), "children", jsonOf(slices.Concat(no.prefix, []*jsonNode{noValue}))))
			return tOkCallsPrefixValue{true, true, slices.Concat(condition.prefix, []*jsonNode{branch}), jsonObject("kind", jsonOf("lastCall"))}
		}
		if clang.Clang_getCursorKind(value) == 116 && clang.Clang_getCanonicalType(clang.Clang_getCursorType(value)).Kind == clang.TyPointer {
			parts := collectChildren(value)
			if len(parts) != 3 {
				return result
			}
			condition := expression(parts[0])
			yes := expression(parts[1])
			no := expression(parts[2])
			if !condition.ok || !yes.ok || !no.ok {
				return result
			}
			yesValue := jsonObject("kind", jsonOf("pointerResult"), "line", jsonOf(clang.StartLine(parts[1])), "value", argument(tu, parts[1]))
			noValue := jsonObject("kind", jsonOf("pointerResult"), "line", jsonOf(clang.StartLine(parts[2])), "value", argument(tu, parts[2]))
			branch := jsonObject("kind", jsonOf("if"), "line", jsonOf(clang.StartLine(value)), "condition", jsonOf("unknown"), "conditionValue", condition.value, "then", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[1])), "children", jsonOf(slices.Concat(yes.prefix, []*jsonNode{yesValue}))), "else", jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(parts[2])), "children", jsonOf(slices.Concat(no.prefix, []*jsonNode{noValue}))))
			return tOkCallsPrefixValue{true, condition.calls || yes.calls || no.calls, slices.Concat(condition.prefix, []*jsonNode{branch}), jsonObject("kind", jsonOf("pointerTruth"), "value", jsonObject("kind", jsonOf("lastPointer")))}
		}
		if clang.Clang_getCursorKind(value) == clang.CkCallExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(value)).Kind == clang.TyPointer {
			call := node(value)
			call.set("pointerResultUsed", jsonOf(true))
			return tOkCallsPrefixValue{true, true, []*jsonNode{call}, jsonObject("kind", jsonOf("pointerTruth"), "value", jsonObject("kind", jsonOf("lastPointer")))}
		}
		found := resultCall(tu, c)
		if found.found {
			return tOkCallsPrefixValue{true, true, []*jsonNode{node(found.cursor)}, statusExpression(tu, c)}
		}
		return result
	}
	node = func(c clang.CXCursor) (result *jsonNode) {

		kind := clang.Clang_getCursorKind(c)
		children := collectChildren(c)
		result = jsonObject("kind", jsonOf("unknown"), "line", jsonOf(clang.StartLine(c)), "reason", jsonOf("unmodeled protocol syntax kind "+strconv.Itoa(int(kind))))
		switch kind {
		case clang.CkCompoundStmt, clang.CkDeclStmt:
			var t16_ string
			if kind == clang.CkCompoundStmt {
				t16_ = "scope"
			} else {
				t16_ = "sequence"
			}
			result.set("kind", jsonOf(t16_))
			result.set("children", newJArray())
			for _, child := range children {
				result.at("children").add(node(child))
			}
		case clang.CkVarDecl:
			typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind
			if slices.Contains([]int{clang.ScStatic, clang.ScExtern}, int(clang.Clang_Cursor_getStorageClass(c))) || (int(typ) == clang.TyVariableArray || int(typ) == clang.TyDependentSizedArray) {
				return result
			}
			alignment := max(int64(0), clang.Clang_Type_getAlignOf(clang.Clang_getCursorType(c)))
			for _, child := range children {
				if clang.Clang_getCursorKind(child) >= 400 {
					explicit := explicitAlignment(tu, c, child)
					if explicit < 0 {
						return result
					}
					alignment = max(alignment, explicit)
				}
			}
			init_ := clang.Clang_Cursor_getVarDeclInitializer(c)
			hasInit := clang.Clang_Cursor_isNull(init_) == 0
			var initialReads []*jsonNode
			initialValue := jsonObject("kind", jsonOf("unknown"))
			if hasInit {
				effects := expression(init_)
				if !effects.ok || effects.calls && (!(typ == int32(17) || typ == clang.TyPointer)) {
					return result
				}
				initialReads = slices.Clone(effects.prefix)
				initialValue = effects.value
			}
			if hasInit && ((!(int(typ) == clang.TyPointer || int(typ) == clang.TyConstantArray || int(typ) == clang.TyEnum)) && !(typ >= int32(2) && typ <= int32(32))) {
				return result
			}
			result.set("kind", jsonOf("declare"))
			result.set("symbol", jsonOf(clang.Usr(c)))
			result.set("pointer", jsonOf(typ == clang.TyPointer))
			result.set("storagePermission", jsonOf(storagePermission(clang.Clang_getCursorType(c), 0)))
			result.set("storageAlignment", jsonOf(alignment))
			result.set("storageBytes", jsonOf(max(int64(0), clang.Clang_Type_getSizeOf(clang.Clang_getCursorType(c)))))
			var t17_ *jsonNode
			if hasInit {
				t17_ = argument(tu, init_)
			} else {
				t17_ = jsonObject("kind", jsonOf("unknown"))
			}
			result.set("value", t17_)
			if hasInit && typ == 17 {
				assignment_ := jsonObject("kind", jsonOf("scalarStore"), "line", jsonOf(clang.StartLine(c)), "symbol", jsonOf(clang.Usr(c)), "value", initialValue, "initialization", jsonOf(true))
				result = jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(c)), "children", jsonOf(slices.Concat(slices.Concat([]*jsonNode{result}, initialReads), []*jsonNode{assignment_})))
			} else {
				result = preceded(result, initialReads)
			}
		case clang.CkCallExpr:
			target := clang.Clang_getCursorReferenced(c)
			if clang.Clang_getCursorKind(target) != clang.CkFunctionDecl {
				return result
			}
			result.set("kind", jsonOf("call"))
			result.set("symbol", jsonOf(protocolSymbol(target)))
			result.set("site", jsonOf(clang.StartOffset(c)))
			result.set("void", jsonOf(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == 2))
			result.set("returnsInt", jsonOf(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == 17))
			result.set("returnsPointer", jsonOf(clang.Clang_getCanonicalType(clang.Clang_getCursorType(c)).Kind == clang.TyPointer))
			result.set("arguments", newJArray())
			result.set("argumentValues", newJArray())
			count := clang.Clang_Cursor_getNumArguments(c)
			if count < 0 {
				result.set("kind", jsonOf("unknown"))
				return result
			}
			var argumentReads []*jsonNode
			for i, end_ := int32(0), count; i < end_; i++ {
				arg := clang.Clang_Cursor_getArgument(c, uint32(i))
				effects := reads(tu, arg)
				if !effects.ok {
					result.set("kind", jsonOf("unknown"))
					return result
				}
				argumentReads = append(argumentReads, effects.nodes...)
				result.at("arguments").add(argument(tu, arg))
				var t18_ *jsonNode
				if clang.Clang_getCanonicalType(clang.Clang_getCursorType(arg)).Kind == 17 {
					t18_ = statusExpression(tu, arg)
				} else {
					t18_ = jsonObject("kind", jsonOf("unknown"))
				}
				result.at("argumentValues").add(t18_)
			}
			result = preceded(result, argumentReads)
		case clang.CkIfStmt:
			if !slices.Contains([]int{2, 3}, len(children)) {
				return result
			}
			effects := expression(children[0])
			if !effects.ok {
				return result
			}
			result.set("conditionValue", effects.value)
			result.set("kind", jsonOf("if"))
			result.set("then", node(children[1]))
			var t19_ *jsonNode
			if len(children) == 3 {
				t19_ = node(children[2])
			} else {
				t19_ = jsonObject("kind", jsonOf("sequence"), "children", newJArray(), "line", jsonOf(clang.StartLine(c)))
			}
			result.set("else", t19_)
			result.set("condition", jsonOf("unknown"))
			evaluated := clang.Clang_Cursor_Evaluate(children[0])
			if !(evaluated == nil) {
				if clang.Clang_EvalResult_getKind(evaluated) == 1 {
					var t20_ string
					if clang.Clang_EvalResult_getAsLongLong(evaluated) == 0 {
						t20_ = "false"
					} else {
						t20_ = "true"
					}
					result.set("condition", jsonOf(t20_))
				}
				clang.Clang_EvalResult_dispose(evaluated)
			}
			result = preceded(result, effects.prefix)
		case clang.CkForStmt:
			slots := forSlots(tu, c)
			if len(slots) != 4 {
				return result
			}
			loop := jsonObject("kind", jsonOf("while"), "line", jsonOf(clang.StartLine(c)), "condition", jsonOf("true"), "conditionValue", jsonObject("kind", jsonOf("constant"), "value", jsonOf("nonzero")), "conditionReads", newJArray(), "body", node(children[slots[3]]))
			if slots[1] >= 0 {
				effects := expression(children[slots[1]])
				if !effects.ok {
					return result
				}
				loop.set("condition", jsonOf("unknown"))
				loop.set("conditionValue", effects.value)
				loop.set("conditionReads", jsonOf(effects.prefix))
			}
			if slots[2] >= 0 {
				update := children[slots[2]]
				if slots[1] >= 0 && boundedSignedCounter(tu, decl, children[slots[1]], children[slots[3]], update) {
					operand := stripped(collectChildren(stripped(update))[0])
					before := reads(tu, operand)
					target := pointee(tu, operand)
					if !before.ok || target.at("kind").getStr() == "unknown" {
						return result
					}
					loop.set("increment", preceded(memoryNode(operand, target, "write", false), before.nodes))
				} else {
					loop.set("increment", node(update))
				}
			}
			result = jsonObject("kind", jsonOf("scope"), "line", jsonOf(clang.StartLine(c)), "children", newJArray())
			if slots[0] >= 0 {
				result.at("children").add(node(children[slots[0]]))
			}
			result.at("children").add(loop)
		case clang.CkWhileStmt, clang.CkDoStmt:
			if len(children) != 2 {
				return result
			}
			var conditionIndex int
			if kind == clang.CkDoStmt {
				conditionIndex = 1
			} else {
				conditionIndex = 0
			}
			bodyIndex := 1 - conditionIndex
			effects := expression(children[conditionIndex])
			if !effects.ok {
				return result
			}
			result.set("conditionValue", effects.value)
			result.set("conditionReads", jsonOf(effects.prefix))
			var t22_ string
			if kind == clang.CkDoStmt {
				t22_ = "doWhile"
			} else {
				t22_ = "while"
			}
			result.set("kind", jsonOf(t22_))
			result.set("body", node(children[bodyIndex]))
			result.set("condition", jsonOf("unknown"))
			evaluated := clang.Clang_Cursor_Evaluate(children[conditionIndex])
			if !(evaluated == nil) {
				if clang.Clang_EvalResult_getKind(evaluated) == 1 {
					var t23_ string
					if clang.Clang_EvalResult_getAsLongLong(evaluated) == 0 {
						t23_ = "false"
					} else {
						t23_ = "true"
					}
					result.set("condition", jsonOf(t23_))
				}
				clang.Clang_EvalResult_dispose(evaluated)
			}
		case clang.CkReturnStmt:
			var returnReads []*jsonNode
			result.set("value", jsonObject("kind", jsonOf("unknown")))
			for _, child := range children {
				effects := expression(child)
				if !effects.ok || effects.calls && !returnsInt && !returnsPointer {
					return result
				}
				returnReads = append(returnReads, effects.prefix...)
				if returnsInt {
					result.set("value", effects.value)
				}
				if returnsPointer {
					result.set("pointerReturn", argument(tu, child))
					value := stripped(child)
					result.set("nullReturn", jsonOf(clang.Clang_getCursorKind(value) == clang.CkIntegerLiteral && statusExpression(tu, value).at("value").getStr() == "zero"))
				}
			}
			result.set("kind", jsonOf("return"))
			result = preceded(result, returnReads)
		case clang.CkBreakStmt:
			result.set("kind", jsonOf("break"))
		case clang.CkContinueStmt:
			result.set("kind", jsonOf("continue"))
		case 230:
			result.set("kind", jsonOf("sequence"))
			result.set("children", newJArray())
		default:
			if (int(kind) == clang.CkBinaryOperator || int(kind) == clang.CkCompoundAssign) && len(children) == 2 {
				register := mmioTarget(tu, children[0])
				if register.found && (kind == clang.CkCompoundAssign || binaryOperator(tu, c) == "=") {
					op := binaryOperator(tu, c)
					if len(op) == 0 {
						return result
					}
					var prefix []*jsonNode
					rhs := expression(children[1])
					if rhs.ok {
						prefix = slices.Clone(rhs.prefix)
					} else if clang.Clang_getCursorKind(stripped(children[1])) == clang.CkCallExpr {
						call := node(stripped(children[1]))
						if call.at("kind").getStr() == "unknown" {
							return call
						}
						prefix = []*jsonNode{call}
					} else {
						return result
					}
					value := integerValue(children[1])
					var t24_ string
					if kind == clang.CkCompoundAssign {
						t24_ = "update"
					} else {
						t24_ = "write"
					}
					var t25_ *jsonNode
					if value.ok {
						t25_ = jsonOf(value.value)
					} else {
						t25_ = newJNull()
					}
					return preceded(mmioNode(c, register, t24_, op, t25_), prefix)
				}
			}
			if kind == clang.CkUnaryOperator && len(children) == 1 && clang.Clang_getCursorKind(children[0]) != clang.CkUnexposedExpr {
				register := mmioTarget(tu, children[0])
				if register.found {
					return mmioNode(c, register, "update", "step", newJNull())
				}
			}
			if kind == clang.CkBinaryOperator && slices.Contains([]string{"&&", "||"}, binaryOperator(tu, c)) {
				effects := expression(c)
				if effects.ok {
					return jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(c)), "children", jsonOf(effects.prefix))
				}
			}
			if kind == clang.CkUnaryOperator && len(children) == 1 {
				operand := stripped(children[0])
				ts := tokens(tu, c)
				operandTokens := tokens(tu, operand)
				typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(operand))
				if clang.Clang_getCursorKind(operand) == clang.CkDeclRefExpr && typ.Kind == clang.TyPointer && len(operandTokens) == 1 && len(ts) == 2 && (slices.Contains([]string{"++", "--"}, ts[0]) && ts[1] == operandTokens[0] || slices.Contains([]string{"++", "--"}, ts[1]) && ts[0] == operandTokens[0]) {
					before := reads(tu, operand)
					width := clang.Clang_Type_getSizeOf(clang.Clang_getPointeeType(typ))
					if !before.ok || width <= 0 {
						return result
					}
					value := argument(tu, operand)
					var t26_ int64
					if slices.Contains(ts, "--") {
						t26_ = -width
					} else {
						t26_ = width
					}
					value.set("offsets", jsonOf([]*jsonNode{jsonOf(t26_)}))
					result = pointerUpdate(c, operand, value, before.nodes)
					return result
				}
				if clang.Clang_getCursorKind(operand) == clang.CkDeclRefExpr && (typ.Kind >= int32(4) && typ.Kind <= int32(12)) && len(operandTokens) == 1 && len(ts) == 2 && (slices.Contains([]string{"++", "--"}, ts[0]) && ts[1] == operandTokens[0] || slices.Contains([]string{"++", "--"}, ts[1]) && ts[0] == operandTokens[0]) {
					before := reads(tu, operand)
					if !before.ok {
						return result
					}
					target := pointee(tu, operand)
					if target.at("kind").getStr() == "unknown" {
						return result
					}
					result = preceded(memoryNode(operand, target, "write", false), before.nodes)
					return result
				}
			}
			if kind == clang.CkCompoundAssign && len(children) == 2 && slices.Contains([]string{"+=", "-="}, binaryOperator(tu, c)) {
				left := stripped(children[0])
				leftType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(left))
				rightType := clang.Clang_getCanonicalType(clang.Clang_getCursorType(children[1]))
				if clang.Clang_getCursorKind(left) == clang.CkDeclRefExpr && leftType.Kind == clang.TyPointer && (rightType.Kind >= int32(3) && rightType.Kind <= int32(20)) {
					before := reads(tu, left)
					rhs := reads(tu, children[1])
					if !before.ok || !rhs.ok || !simple(tu, children[1]) {
						return result
					}
					value := shifted(tu, argument(tu, left), left, children[1], binaryOperator(tu, c) == "-=")
					result = pointerUpdate(c, left, value, slices.Concat(before.nodes, rhs.nodes))
					return result
				}
				if clang.Clang_getCursorKind(left) != clang.CkDeclRefExpr || !(leftType.Kind >= int32(9) && leftType.Kind <= int32(12)) || !(rightType.Kind >= int32(3) && rightType.Kind <= int32(20)) || clang.Clang_Type_getSizeOf(rightType) <= 0 || clang.Clang_Type_getSizeOf(rightType) > clang.Clang_Type_getSizeOf(leftType) {
					return result
				}
				before := reads(tu, left)
				rhs := reads(tu, children[1])
				target := pointee(tu, left)
				if !before.ok || !rhs.ok || target.at("kind").getStr() == "unknown" {
					return result
				}
				result = preceded(memoryNode(left, target, "write", false), slices.Concat(before.nodes, rhs.nodes))
				return result
			}
			if kind == clang.CkBinaryOperator && binaryOperator(tu, c) == "=" && len(children) == 2 {
				target := pointee(tu, children[0])
				left := stripped(children[0])
				if clang.Clang_getCursorKind(left) == clang.CkDeclRefExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(left)).Kind == clang.TyPointer {
					lhs := reads(tu, left)
					rhs := expression(children[1])
					if !lhs.ok || !rhs.ok {
						return result
					}
					value := argument(tu, children[1])
					result = preceded(jsonObject("kind", jsonOf("pointerStore"), "line", jsonOf(clang.StartLine(c)), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(left))), "value", value), rhs.prefix)
					return result
				}
				if target.at("kind").getStr() == "lastPointer" {
					rhs := reads(tu, children[1])
					if !rhs.ok || len(rhs.nodes) != 0 || !literalOffset(tu, children[1]) {
						return result
					}
					typ := clang.Clang_getCanonicalType(clang.Clang_getCursorType(left))
					if !(typ.Kind >= int32(3) && typ.Kind <= int32(20)) && typ.Kind != clang.TyEnum {
						return result
					}
					parts := collectChildren(left)
					var base clang.CXCursor
					if clang.Clang_getCursorKind(left) == clang.CkUnaryOperator && len(parts) == 1 {
						ts := tokens(tu, left)
						if len(ts) == 0 || ts[0] != "*" {
							return result
						}
						base = parts[0]
					} else if clang.Clang_getCursorKind(left) == clang.CkArraySubscriptExpr {
						operands := pointerOperands(tu, parts, true)
						if len(operands) != 2 || !literalOffset(tu, operands[1]) {
							return result
						}
						index := reads(tu, operands[1])
						if !index.ok || len(index.nodes) != 0 {
							return result
						}
						base = operands[0]
					} else {
						return result
					}
					location := expression(base)
					if !location.ok {
						return result
					}
					return preceded(memoryNode(left, target, "write", false), location.prefix)
				}
				scalar := clang.Clang_getCursorKind(left) == clang.CkDeclRefExpr && clang.Clang_getCanonicalType(clang.Clang_getCursorType(left)).Kind == 17
				effects := expression(children[1])
				if target.at("kind").getStr() == "unknown" || !effects.ok || effects.calls && !scalar {
					return result
				}
				prefix := slices.Clone(effects.prefix)
				for _, part_ := range collectChildren(left) {
					locationReads := reads(tu, part_)
					if !locationReads.ok {
						return result
					}
					prefix = append(prefix, locationReads.nodes...)
				}
				if scalar {
					result = preceded(jsonObject("kind", jsonOf("scalarStore"), "line", jsonOf(clang.StartLine(c)), "symbol", jsonOf(clang.Usr(clang.Clang_getCursorReferenced(left))), "value", effects.value), prefix)
				} else {
					result = preceded(memoryNode(c, target, "write", false), prefix)
				}
			} else {
				effects := reads(tu, c)
				if effects.ok {
					result = jsonObject("kind", jsonOf("sequence"), "line", jsonOf(clang.StartLine(c)), "children", jsonOf(effects.nodes))
				}
			}
		}
		return result
	}
	result = jsonObject("parameters", newJArray(), "parameterKinds", newJArray(), "parameterBytes", newJArray(), "parameterAlignments", newJArray(), "parameterPermissions", newJArray(), "returnsInt", jsonOf(returnsInt), "returnsPointer", jsonOf(returnsPointer), "body", jsonObject("kind", jsonOf("unknown"), "line", jsonOf(clang.StartLine(decl))))
	unsupportedEntry := false
	for _, child := range collectChildren(decl) {
		if clang.Clang_getCursorKind(child) == clang.CkParmDecl {
			result.at("parameters").add(jsonOf(clang.Usr(child)))
			result.at("parameterPermissions").add(jsonOf(storagePermission(clang.Clang_getCursorType(child), 0)))
			result.at("parameterAlignments").add(jsonOf(max(int64(0), clang.Clang_Type_getAlignOf(clang.Clang_getCursorType(child)))))
			result.at("parameterBytes").add(jsonOf(max(int64(0), clang.Clang_Type_getSizeOf(clang.Clang_getCursorType(child)))))
			kind := clang.Clang_getCanonicalType(clang.Clang_getCursorType(child)).Kind
			var t27_ string
			if kind == 17 {
				t27_ = "int"
			} else if (kind >= int32(3) && kind <= int32(20)) || kind == clang.TyEnum {
				t27_ = "scalar"
			} else if kind == clang.TyPointer {
				t27_ = "pointer"
			} else {
				t27_ = "other"
			}
			result.at("parameterKinds").add(jsonOf(t27_))
			// Parameter bounds/attributes can execute before the compound body.
			for _, part_ := range collectChildren(child) {
				if clang.Clang_getCursorKind(part_) != clang.CkTypeRef {
					unsupportedEntry = true
				}
			}
		} else if clang.Clang_getCursorKind(child) == clang.CkCompoundStmt {
			result.set("body", node(child))
		}
	}
	if unsupportedEntry {
		result.set("body", jsonObject("kind", jsonOf("unknown"), "line", jsonOf(clang.StartLine(decl)), "reason", jsonOf("parameter bounds or attributes require protocol entry modeling")))
	}
	return reducedTree(result)
}
