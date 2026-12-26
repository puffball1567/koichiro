// Package strip removes koichiro's annotations from C and C++ source, for a change that is to be
// handed on without them. A comment goes when its first word is an annotation, by the same rule the
// front end recognises it by; every other comment stays. String and character literals are passed
// over, except raw strings of C++, which are not known here.
package strip

import (
	"slices"
	"strings"
)

// Directives are the annotations koichiro knows.
var Directives = []string{
	"@acquires", "@adopts", "@allocator", "@arena", "@arena_alloc", "@borrows", "@calls", "@confined",
	"@contract", "@contracts_for", "@copy", "@counted_by", "@distinct", "@drains", "@escapes", "@frees",
	"@goto_backward", "@goto_finally", "@goto_noreturn", "@guarded_by", "@initcheck", "@invalidates",
	"@invariant", "@koichiro", "@list", "@llm", "@lock_class", "@lock_end", "@lock_order", "@lock_start",
	"@longjmps", "@longjmps_to", "@maintains", "@mem", "@move", "@moves", "@must_use", "@nonnull",
	"@nothrow", "@nullable", "@owns", "@preserves", "@raii", "@realloc", "@refcheck", "@refcounted",
	"@releases", "@requires_lock", "@returns_into", "@set_once", "@spatial", "@threadsafe", "@typecheck",
	"@unique", "@unsafe", "@unshared", "@valid_after_move", "@variant", "@verify",
}

const space = " \t\v\r\n\f"

// comment is src[start:end], from its first slash to behind its end.
type comment struct {
	start, end int
	line       bool // a // comment
}

func comments(src string) []comment {
	var all []comment
	for i := 0; i < len(src); {
		switch rest := src[i:]; {
		case src[i] == '"' || src[i] == '\'':
			quote := src[i]
			for i++; i < len(src) && src[i] != quote; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			i++
		case strings.HasPrefix(rest, "//"):
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			all = append(all, comment{i, i + n, true})
			i += n
		case strings.HasPrefix(rest, "/*"):
			n := len(rest)
			if end := strings.Index(rest[2:], "*/"); end >= 0 {
				n = 2 + end + 2
			}
			all = append(all, comment{i, i + n, false})
			i += n
		default:
			i++
		}
	}
	return all
}

func isAnnotation(text string) bool {
	text = strings.Trim(text, space)
	if body, ok := strings.CutPrefix(text, "/*"); ok {
		text = strings.TrimSuffix(body, "*/")
	} else {
		text = strings.TrimPrefix(text, "//")
	}
	text = strings.Trim(text, space)
	if i := strings.IndexAny(text, space+"("); i >= 0 {
		text = text[:i]
	}
	return slices.Contains(Directives, text)
}

func blank(text string) bool { return strings.Trim(text, " \t") == "" }

// removal is what goes with a comment: the whole of the lines it has to itself, the space before one
// that ends a line, and one of the two spaces around one inside a line.
func removal(src string, c comment) (from, to int) {
	first := strings.LastIndexByte(src[:c.start], '\n') + 1
	last := len(src)
	if n := strings.IndexByte(src[c.end:], '\n'); n >= 0 {
		last = c.end + n
	}
	endsLine := c.line || blank(src[c.end:last])
	switch {
	case endsLine && blank(src[first:c.start]):
		return first, min(last+1, len(src))
	case endsLine:
		return first + len(strings.TrimRight(src[first:c.start], " \t")), last
	}
	isSpace := func(i int) bool { return src[i] == ' ' || src[i] == '\t' }
	if c.start > 0 && isSpace(c.start-1) && isSpace(c.end) {
		return c.start, c.end + 1
	}
	return c.start, c.end
}

// Annotations returns src without its annotations, and how many there were.
func Annotations(src string) (string, int) {
	var out strings.Builder
	at, removed := 0, 0
	for _, c := range comments(src) {
		if !isAnnotation(src[c.start:c.end]) {
			continue
		}
		from, to := removal(src, c)
		if from > at {
			out.WriteString(src[at:from])
		}
		at = to
		removed++
	}
	if at < len(src) {
		out.WriteString(src[at:])
	}
	return out.String(), removed
}
