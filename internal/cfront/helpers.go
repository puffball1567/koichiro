package cfront

import (
	"cmp"
	"crypto/sha1"
	"encoding/hex"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/puffball1567/koichiro/internal/clang"
)

const (
	maxInt = math.MaxInt
	minInt = math.MinInt
	spaces = " \t\v\r\n\f"
)

type set[T comparable] map[T]bool

func setOf[T comparable](items ...T) set[T] {
	s := make(set[T], len(items))
	for _, x := range items {
		s[x] = true
	}
	return s
}

// put writes an entry of a map that may not have been made yet.
func put[M ~map[K]V, K comparable, V any](m *M, k K, v V) {
	if *m == nil {
		*m = M{}
	}
	(*m)[k] = v
}

func incl[T comparable](s *set[T], x T) { put(s, x, true) }

func inclAll[T comparable](s *set[T], from set[T]) {
	for x := range from {
		incl(s, x)
	}
}

func exclAll[T comparable](s *set[T], from set[T]) {
	for x := range from {
		delete(*s, x)
	}
}

// containsOrIncl adds x and reports whether it was there before.
func containsOrIncl[T comparable](s *set[T], x T) bool {
	if (*s)[x] {
		return true
	}
	incl(s, x)
	return false
}

func has[M ~map[K]V, K comparable, V any](m M, k K) bool {
	_, ok := m[k]
	return ok
}

func get[M ~map[K]V, K comparable, V any](m M, k K, otherwise V) V {
	if v, ok := m[k]; ok {
		return v
	}
	return otherwise
}

func unionOf[T comparable](a, b set[T]) set[T] {
	r := maps.Clone(a)
	inclAll(&r, b)
	return r
}

func minus[T comparable](a, b set[T]) set[T] {
	r := set[T]{}
	for x := range a {
		if !b[x] {
			r[x] = true
		}
	}
	return r
}

func both[T comparable](a, b set[T]) set[T] {
	r := set[T]{}
	for x := range a {
		if b[x] {
			r[x] = true
		}
	}
	return r
}

func disjoint[T comparable](a, b set[T]) bool { return len(both(a, b)) == 0 }

// sortedKeys gives the keys of a map in an order that is always the same.
func sortedKeys[M ~map[K]V, K comparable, V any](m M) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortTuples(keys)
	return keys
}

// sortTuples sorts by the members of a value, from the first one on.
func sortTuples[T any](xs []T) {
	slices.SortStableFunc(xs, func(a, b T) int { return compareValues(reflect.ValueOf(a), reflect.ValueOf(b)) })
}

func compareValues(a, b reflect.Value) int {
	switch a.Kind() {
	case reflect.String:
		return strings.Compare(a.String(), b.String())
	case reflect.Int, reflect.Int32, reflect.Int64:
		return cmp.Compare(a.Int(), b.Int())
	case reflect.Uint8, reflect.Uint32, reflect.Uint64:
		return cmp.Compare(a.Uint(), b.Uint())
	case reflect.Bool:
		x, y := a.Bool(), b.Bool()
		switch {
		case x == y:
			return 0
		case y:
			return -1
		}
		return 1
	case reflect.Struct:
		for i := range a.NumField() {
			if c := compareValues(a.Field(i), b.Field(i)); c != 0 {
				return c
			}
		}
	case reflect.Slice:
		for i := range min(a.Len(), b.Len()) {
			if c := compareValues(a.Index(i), b.Index(i)); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.Len(), b.Len())
	}
	return 0
}

func sortedCopy[T any](xs []T) []T {
	r := slices.Clone(xs)
	sortTuples(r)
	return r
}

func cloneMap[M ~map[K]V, K comparable, V any](m M, clone func(V) V) M {
	r := make(M, len(m))
	for k, v := range m {
		r[k] = clone(v)
	}
	return r
}

func cloneSlice[S ~[]T, T any](xs S, clone func(T) T) S {
	r := make(S, len(xs))
	for i, x := range xs {
		r[i] = clone(x)
	}
	return r
}

func pop[T any](xs *[]T) T {
	last := (*xs)[len(*xs)-1]
	*xs = (*xs)[:len(*xs)-1]
	return last
}

func deduplicate[T comparable](xs []T) []T {
	var r []T
	for _, x := range xs {
		if !slices.Contains(r, x) {
			r = append(r, x)
		}
	}
	return r
}

func reversed[T any](xs []T) []T {
	r := slices.Clone(xs)
	slices.Reverse(r)
	return r
}

func strip(s string) string { return strings.Trim(s, spaces) }

func splitWhitespace(s string) []string { return dropEmpty(splitAny(s, spaces)) }

func dropEmpty(xs []string) []string {
	return slices.DeleteFunc(xs, func(s string) bool { return s == "" })
}

func splitAny(s, seps string) []string {
	var r []string
	from := 0
	for i := range len(s) {
		if strings.IndexByte(seps, s[i]) >= 0 {
			r = append(r, s[from:i])
			from = i + 1
		}
	}
	return append(r, s[from:])
}

func splitLines(s string) []string {
	return strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
}

func findFrom(s, sub string, from int) int {
	if from > len(s) {
		return -1
	}
	if i := strings.Index(s[from:], sub); i >= 0 {
		return from + i
	}
	return -1
}

func findAny(s, chars string, from int) int {
	if from > len(s) {
		return -1
	}
	if i := strings.IndexAny(s[from:], chars); i >= 0 {
		return from + i
	}
	return -1
}

func isDigit(c byte) bool        { return c >= '0' && c <= '9' }
func isUpperAscii(c byte) bool   { return c >= 'A' && c <= 'Z' }
func isLowerAscii(c byte) bool   { return c >= 'a' && c <= 'z' }
func isAlphaAscii(c byte) bool   { return isUpperAscii(c) || isLowerAscii(c) }
func isAlphaNumeric(c byte) bool { return isAlphaAscii(c) || isDigit(c) }
func isSpaceAscii(c byte) bool   { return strings.IndexByte(spaces, c) >= 0 }

// notANumber is what parseInt raises.
type notANumber struct{ text string }

func parseInt(s string) int {
	n, err := strconv.Atoi(strings.ReplaceAll(s, "_", ""))
	if err != nil {
		panic(notANumber{s})
	}
	return n
}

// tried runs f and reports whether it got to its end; what f raises is dropped.
func tried(f func()) (ok bool) {
	defer func() {
		if !ok {
			switch r := recover().(type) {
			case notANumber, *cFrontError, *os.PathError:
			default:
				panic(r)
			}
		}
	}()
	f()
	return true
}

// cFrontError is a refusal of the source.
type cFrontError struct{ msg string }

func (e *cFrontError) Error() string { return e.msg }

func getCurrentDir() string {
	dir, _ := os.Getwd()
	return dir
}

func absolutePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return joinPath(getCurrentDir(), path)
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	return filepath.Join(a, b)
}

func parentDir(path string) string {
	d := filepath.Dir(path)
	if d == "." {
		return ""
	}
	return d
}

func extractFilename(path string) string {
	end := len(path)
	for end > 0 && !os.IsPathSeparator(path[end-1]) {
		end--
	}
	return path[end:]
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func warn(line string) { os.Stderr.WriteString(line + "\n") }

type childVisitor = func(c, parent clang.CXCursor, client any) clang.CXChildVisitResult

func visitChildren(parent clang.CXCursor, v childVisitor, client any) uint32 {
	return clang.Clang_visitChildren(parent, func(c, p clang.CXCursor) clang.CXChildVisitResult {
		return v(c, p, client)
	})
}

func visitFields(t clang.CXType, v func(c clang.CXCursor, client any) int32, client any) uint32 {
	return clang.Clang_Type_visitFields(t, func(c clang.CXCursor) int32 { return v(c, client) })
}

func getInclusions(tu clang.CXTranslationUnit, v func(file clang.CXFile, stack *clang.CXSourceLocation, n uint32, client any), client any) {
	clang.Clang_getInclusions(tu, func(file clang.CXFile, stack []clang.CXSourceLocation) {
		v(file, nil, uint32(len(stack)), client)
	})
}

// ensure makes an empty entry where there is none.
func ensure[M ~map[K]V, K comparable, V any](m *M, k K) {
	if !has(*m, k) {
		var none V
		put(m, k, none)
	}
}

func hasKeyOrPut[M ~map[K]V, K comparable, V any](m *M, k K, v V) bool {
	if has(*m, k) {
		return true
	}
	put(m, k, v)
	return false
}

// allIn reports whether s holds only characters of chars; an empty s does.
func allIn(s, chars string) bool { return strings.Trim(s, chars) == "" }

func continuesWith(s, sub string, at int) bool {
	return at >= 0 && at <= len(s) && strings.HasPrefix(s[at:], sub)
}

func sha1Hex(text string) string {
	sum := sha1.Sum([]byte(text))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func constIntValue(c clang.CXCursor) tKnownValue {
	known, value := clang.ConstIntValue(c)
	return tKnownValue{known, value}
}

func tokenize(tu clang.CXTranslationUnit, r clang.CXSourceRange, tokens *[]clang.CXToken, n *uint32) {
	var first *clang.CXToken
	clang.Clang_tokenize(tu, r, &first, n)
	*tokens = unsafe.Slice(first, *n)
}

func disposeTokens(tu clang.CXTranslationUnit, tokens []clang.CXToken, n uint32) {
	if len(tokens) > 0 {
		clang.Clang_disposeTokens(tu, &tokens[0], n)
	}
}

func parseTranslationUnit(index clang.CXIndex, path string, args []string, _ int32, unsaved *clang.CXUnsavedFile, n, options uint32) clang.CXTranslationUnit {
	var files []clang.CXUnsavedFile
	if n > 0 {
		files = append(files, *unsaved)
	}
	tu := clang.Clang_parseTranslationUnit(index, path, args, files, options)
	clang.MainFile = nil
	if tu != nil {
		clang.MainFile = clang.Clang_getFile(tu, path)
	}
	return tu
}

// isFuncLikeKind reports whether a cursor of this kind is a function with a body of its own.
func isFuncLikeKind(k int32) bool {
	switch k {
	case clang.CkFunctionDecl, clang.CkCXXMethod, clang.CkConstructor, clang.CkDestructor,
		clang.CkConversionFunction, clang.CkFunctionTemplate:
		return true
	}
	return false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func abs[T int | int32 | int64](x T) T {
	if x < 0 {
		return -x
	}
	return x
}

// setByte replaces the byte of s at index i.
func setByte(s *string, i int, c byte) { *s = (*s)[:i] + string([]byte{c}) + (*s)[i+1:] }

// containsEqual is slices.Contains for values that hold slices or maps.
func containsEqual[T any](xs []T, x T) bool {
	return slices.ContainsFunc(xs, func(y T) bool { return reflect.DeepEqual(x, y) })
}

// argumentDependent are the functions whose constant arguments say what a call does.
var argumentDependent = setOf("fopen", "fopen64", "freopen", "freopen64", "open", "open64",
	"openat", "openat64", "fwrite", "fputs", "fputc", "putc", "fprintf", "vfprintf", "write",
	"pwrite", "pwrite64", "writev", "dprintf", "vdprintf", "fread", "fgets", "fgetc", "getc",
	"fscanf", "getline", "getdelim", "read", "pread", "pread64", "readv")

func dependsOnArguments(symbol string) bool {
	name, ok := strings.CutPrefix(symbol, "c:@F@")
	return ok && argumentDependent[name]
}
