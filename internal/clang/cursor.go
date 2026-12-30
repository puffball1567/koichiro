package clang

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A call to a function of string.h or stdio.h may be compiled as one to a checking variant with
// arguments of its own. It is presented as the call the source has.
var (
	fortifiedLast = []string{"memcpy", "memmove", "mempcpy", "memset", "memccpy", "strcpy", "stpcpy",
		"strncpy", "stpncpy", "strcat", "strncat", "strlcpy", "strlcat"}
	fortifiedFormat = []string{"sprintf", "vsprintf", "snprintf", "vsnprintf", "fprintf", "vfprintf",
		"printf", "vprintf"}
)

// builtinNames are the library functions a compiler offers as `__builtin_NAME` with the same arguments.
var builtinNames = []string{"malloc", "calloc", "realloc", "free", "strdup", "strndup", "memcpy", "memmove",
	"memset", "memcmp", "memchr", "strcpy", "strncpy", "strcat", "strncat", "strlen", "strcmp", "strncmp",
	"strcasecmp", "strncasecmp", "strchr", "strrchr", "strstr", "strspn", "strcspn", "strpbrk", "printf",
	"fprintf", "sprintf", "snprintf", "vprintf", "vfprintf", "vsprintf", "vsnprintf", "puts", "putchar"}

func fortifiedPlain(name string) string {
	plain, ok := strings.CutPrefix(name, "__builtin___")
	if !ok {
		return ""
	}
	plain, ok = strings.CutSuffix(plain, "_chk")
	if ok && (slices.Contains(fortifiedLast, plain) || slices.Contains(fortifiedFormat, plain)) {
		return plain
	}
	return ""
}

func fortifiedAdded(plain string, written int) []int {
	switch plain {
	case "sprintf", "vsprintf":
		return []int{1, 2}
	case "snprintf", "vsnprintf":
		return []int{2, 3}
	case "fprintf", "vfprintf":
		return []int{1}
	case "printf", "vprintf":
		return []int{0}
	}
	return []int{written - 1}
}

// FortifiedCall gives the positions of the arguments the checking variant of a function adds.
func FortifiedCall(c CXCursor) []int {
	if c.Kind != CkCallExpr {
		return nil
	}
	plain := fortifiedPlain(Clang_getCursorSpelling(c))
	if plain == "" {
		return nil
	}
	n := int(rawNumArguments(c))
	var added []int
	for _, i := range fortifiedAdded(plain, n) {
		if i >= 0 && i < n {
			added = append(added, i)
		}
	}
	return added
}

func Clang_Cursor_getNumArguments(c CXCursor) int32 {
	n := rawNumArguments(c)
	if n <= 0 {
		return n
	}
	return n - int32(len(FortifiedCall(c)))
}

func Clang_Cursor_getArgument(c CXCursor, index uint32) CXCursor {
	added := FortifiedCall(c)
	if len(added) == 0 {
		return rawArgument(c, index)
	}
	at := -1
	n := int(rawNumArguments(c))
	for i := range n {
		if slices.Contains(added, i) {
			continue
		}
		if at++; at == int(index) {
			return rawArgument(c, uint32(i))
		}
	}
	return rawArgument(c, uint32(n))
}

// CollectChildren returns the children of a cursor.
func CollectChildren(parent CXCursor) []CXCursor {
	kids := rawChildren(parent)
	added := FortifiedCall(parent)
	for i := len(added) - 1; i >= 0; i-- {
		if added[i]+1 < len(kids) {
			kids = slices.Delete(kids, added[i]+1, added[i]+2)
		}
	}
	return kids
}

func firstChild(c CXCursor) CXCursor {
	if kids := rawChildren(c); len(kids) > 0 {
		return kids[0]
	}
	return Clang_getNullCursor()
}

func calledThroughParens(call CXCursor) CXCursor {
	if call.Kind == CkCallExpr {
		c := firstChild(call)
		for c.Kind == CkUnexposedExpr || c.Kind == CkParenExpr || c.Kind == CkUnaryOperator {
			c = firstChild(c)
		}
		if c.Kind == CkDeclRefExpr || c.Kind == CkMemberRefExpr {
			if r := rawReferenced(c); r.Kind == CkFunctionDecl || r.Kind == CkCXXMethod {
				return r
			}
		}
	}
	return Clang_getNullCursor()
}

func Clang_getCursorReferenced(c CXCursor) CXCursor {
	r := rawReferenced(c)
	if Clang_Cursor_isNull(r) != 0 {
		r = calledThroughParens(c)
	}
	return r
}

// Spelling is the name of what a cursor stands for.
func Spelling(c CXCursor) string {
	s := Clang_getCursorSpelling(c)
	if s == "" {
		if f := calledThroughParens(c); Clang_Cursor_isNull(f) == 0 {
			s = Clang_getCursorSpelling(f)
		}
	}
	if plain := fortifiedPlain(s); plain != "" {
		return plain
	}
	if plain, ok := strings.CutPrefix(s, "__builtin_"); ok && slices.Contains(builtinNames, plain) {
		return plain
	}
	if len(LinkNames) > 0 {
		f := c
		if c.Kind == CkCallExpr || c.Kind == CkDeclRefExpr || c.Kind == CkUnexposedExpr {
			f = Clang_getCursorReferenced(c)
		}
		if name := LinkNames[Clang_getCursorUSR(f)]; name != "" {
			return name
		}
	}
	return s
}

var (
	KeyAlias         = map[string]string{} // what to take in place of the USR of a cursor
	LinkNames        = map[string]string{} // by USR: the function that an asm label makes a function
	LinkUsrs         = map[string]string{} // by USR: the USR of the symbol that an asm label names
	SubjectFile      string                // the file analysed, where it is not the main one
	MainFile         CXFile                // the main file of the translation unit
	PackParams       []CXCursor            // the parameters of one pack, which share a USR
	WorkingDirectory string                // what relative paths are relative to
)

// Usr identifies a declaration across files.
func Usr(c CXCursor) string {
	u := Clang_getCursorUSR(c)
	if linked, ok := LinkUsrs[u]; ok {
		return linked
	}
	const prefix = "c:@F@"
	if strings.HasPrefix(u, prefix+"__builtin___") {
		if plain := fortifiedPlain(u[len(prefix):]); plain != "" {
			u = prefix + plain
		}
	}
	for i, p := range PackParams {
		if Clang_equalCursors(p, c) != 0 {
			return u + "#" + strconv.Itoa(i+2)
		}
	}
	return u
}

func ReferencedUsr(c CXCursor) string {
	u := Usr(Clang_getCursorReferenced(c))
	if alias, ok := KeyAlias[u]; ok {
		return alias
	}
	return u
}

func IsArrayType(c CXCursor) bool {
	switch Clang_getCursorType(c).Kind {
	case TyConstantArray, TyIncompleteArray, TyVariableArray, TyDependentSizedArray:
		return true
	}
	return false
}

func IsPointerType(c CXCursor) bool { return Clang_getCursorType(c).Kind == TyPointer }

func IsIntegerType(c CXCursor) bool {
	k := Clang_getCanonicalType(Clang_getCursorType(c)).Kind
	return k >= 3 && k <= 20 || k == TyEnum
}

func IsUnsignedInteger(c CXCursor) bool {
	k := Clang_getCanonicalType(Clang_getCursorType(c)).Kind
	return k >= 3 && k <= 12
}

// FixedArraySize is the number of elements of an array of constant size, or -1.
func FixedArraySize(c CXCursor) int {
	t := Clang_getCanonicalType(Clang_getCursorType(c))
	if t.Kind != TyConstantArray {
		return -1
	}
	return int(Clang_getArraySize(t))
}

func HasAutomaticStorage(c CXCursor) bool {
	s := Clang_Cursor_getStorageClass(c)
	return s != ScStatic && s != ScExtern
}

func IsNull(c CXCursor) bool { return Clang_Cursor_isNull(c) != 0 }

// ConstIntValue evaluates an integer constant expression.
func ConstIntValue(c CXCursor) (known bool, value int64) {
	e := Clang_Cursor_Evaluate(c)
	if e == nil {
		return false, 0
	}
	defer Clang_EvalResult_dispose(e)
	if Clang_EvalResult_getKind(e) == CXEval_Int {
		return true, Clang_EvalResult_getAsLongLong(e)
	}
	return false, 0
}

func LineOf(loc CXSourceLocation) int {
	var line uint32
	Clang_getFileLocation(loc, nil, &line, nil, nil)
	return int(line)
}

func OffsetOf(loc CXSourceLocation) int {
	var offset uint32
	Clang_getFileLocation(loc, nil, nil, nil, &offset)
	return int(offset)
}

func FileName(f CXFile) string {
	if f == nil {
		return ""
	}
	name := Clang_getFileName(f)
	if name != "" && WorkingDirectory != "" && !filepath.IsAbs(name) {
		return filepath.Join(WorkingDirectory, name)
	}
	return name
}

func FileOf(loc CXSourceLocation) string {
	var f CXFile
	Clang_getFileLocation(loc, &f, nil, nil, nil)
	return FileName(f)
}

func StartLine(c CXCursor) int {
	if line := LineOf(Clang_getRangeStart(Clang_getCursorExtent(c))); line != 0 {
		return line
	}
	return LineOf(Clang_getCursorLocation(c))
}

func EndLine(c CXCursor) int { return LineOf(Clang_getRangeEnd(Clang_getCursorExtent(c))) }

func StartOffset(c CXCursor) int { return OffsetOf(Clang_getRangeStart(Clang_getCursorExtent(c))) }

func EndOffset(c CXCursor) int { return OffsetOf(Clang_getRangeEnd(Clang_getCursorExtent(c))) }

// InMainFile reports whether a place is in the main file. For what a macro makes that is the place
// where the macro is used: clang_Location_isFromMainFile says no there, even if it is defined and used
// in the main file.
func InMainFile(loc CXSourceLocation) bool {
	if Clang_Location_isFromMainFile(loc) != 0 {
		return true
	}
	if MainFile == nil {
		return false
	}
	var f CXFile
	Clang_getFileLocation(loc, &f, nil, nil, nil)
	return f == MainFile
}

// InSubjectFile reports whether a place is in the file analysed.
func InSubjectFile(loc CXSourceLocation) bool {
	if SubjectFile == "" {
		return InMainFile(loc)
	}
	return FileOf(loc) == SubjectFile
}
