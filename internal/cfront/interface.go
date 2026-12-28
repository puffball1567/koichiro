package cfront

import (
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

// Interface is what a file and the files it includes declare, by the names in the source. Paths are
// absolute.
type Interface struct {
	Functions []FunctionDeclaration
	Files     []SourceFile // the file itself and those it includes
}

// SourceFile is a file that was read.
type SourceFile struct {
	Path   string
	System bool // a header of the system, found as one by the compiler
	Text   string
}

// FunctionDeclaration is one declaration of a function. A function can have several.
type FunctionDeclaration struct {
	Name           string
	File           string
	Line           int
	System         bool // it is in a header of the system
	Defined        bool // it has a body
	Static         bool
	Pointers       []PointerParameter
	ReturnsPointer bool
}

// PointerParameter is a parameter that points to an object. One that points to a function is not
// here, and neither is a va_list.
type PointerParameter struct {
	Index int // from 0
	Name  string
}

// IsCPlusPlus reports whether a file is read as C++ with these arguments.
func IsCPlusPlus(path string, args []string) bool {
	lower := strings.ToLower(path)
	return slices.ContainsFunc([]string{".cpp", ".cc", ".cxx", ".c++", ".hpp", ".hh", ".hxx"},
		func(end string) bool { return strings.HasSuffix(lower, end) }) ||
		strings.HasSuffix(path, ".C") ||
		slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "c++") })
}

func collectInterface(tu clang.CXTranslationUnit) *Interface {
	in := &Interface{}
	pointer := func(t clang.CXType) bool {
		if strings.Contains(clang.Clang_getTypeSpelling(t), "va_list") { // on some targets a pointer
			return false
		}
		switch clang.Clang_getCanonicalType(t).Kind {
		case clang.TyPointer, clang.TyConstantArray, clang.TyIncompleteArray, clang.TyVariableArray:
			return !isFunctionPointer(t)
		}
		return false
	}
	visitChildren(clang.Clang_getTranslationUnitCursor(tu), func(c, _ clang.CXCursor, _ any) clang.CXChildVisitResult {
		loc := clang.Clang_getCursorLocation(c)
		system := clang.Clang_Location_isInSystemHeader(loc) != 0
		if clang.Clang_getCursorKind(c) == clang.CkFunctionDecl {
			f := FunctionDeclaration{Name: clang.Spelling(c), File: absolutePath(clang.FileOf(loc)), Line: clang.LineOf(loc),
				System: system, Defined: isBody(bodyOf(c)),
				Static: clang.Clang_getCursorLinkage(c) == 2, ReturnsPointer: pointer(clang.Clang_getCursorResultType(c))}
			for i := range int(clang.Clang_Cursor_getNumArguments(c)) {
				if p := clang.Clang_Cursor_getArgument(c, uint32(i)); pointer(clang.Clang_getCursorType(p)) {
					f.Pointers = append(f.Pointers, PointerParameter{i, clang.Spelling(p)})
				}
			}
			in.Functions = append(in.Functions, f)
			// an asm label can make it another function in the description
			if written := clang.Clang_getCursorSpelling(c); written != f.Name {
				f.Name = written
				in.Functions = append(in.Functions, f)
			}
		}
		if system {
			return clang.CvrContinue
		}
		return clang.CvrRecurse // a function can be declared in the body of another
	}, nil)
	seen := set[string]{}
	getInclusions(tu, func(f clang.CXFile, _ *clang.CXSourceLocation, _ uint32, _ any) {
		if f == nil || containsOrIncl(&seen, clang.FileName(f)) {
			return
		}
		var size uint64
		start := clang.Clang_getLocationForOffset(tu, f, 0)
		in.Files = append(in.Files, SourceFile{Path: absolutePath(clang.FileName(f)),
			System: clang.Clang_Location_isInSystemHeader(start) != 0, Text: clang.Clang_getFileContents(tu, f, &size)})
	}, nil)
	return in
}
