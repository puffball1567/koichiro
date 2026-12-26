package safety

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// object is a JSON object that keeps its members in order. A value is a string, an integer, a bool,
// nil, an object, or a slice of strings, objects or values.
type object []member

type member struct {
	name  string
	value any
}

// obj makes an object of names and values in turn.
func obj(pairs ...any) object {
	o := make(object, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		o = append(o, member{pairs[i].(string), pairs[i+1]})
	}
	return o
}

func (o object) get(name string) any {
	for _, m := range o {
		if m.name == name {
			return m.value
		}
	}
	return nil
}

// with returns a copy of o in which name has the given value.
func (o object) with(name string, value any) object {
	o = slices.Clone(o)
	for i := range o {
		if o[i].name == name {
			o[i].value = value
			return o
		}
	}
	return append(o, member{name, value})
}

// key returns a text that is the same for equal objects.
func (o object) key() string {
	var b strings.Builder
	writeValue(&b, o, -1)
	return b.String()
}

// orNil returns value if it is known, else nil.
func orNil(known bool, value any) any {
	if known {
		return value
	}
	return nil
}

func textOrNil(s string) any { return orNil(s != "", s) }

func writeJSON(w io.Writer, o object) {
	var b strings.Builder
	writeValue(&b, o, 0)
	b.WriteByte('\n')
	io.WriteString(w, b.String())
}

// writeValue writes x with the lines of its members indented by two more than indent, or on one
// line if indent is negative.
func writeValue(b *strings.Builder, x any, indent int) {
	switch x := x.(type) {
	case nil:
		b.WriteString("null")
	case string:
		writeText(b, x)
	case bool, int, int64:
		fmt.Fprint(b, x)
	case object:
		writeList(b, '{', '}', len(x), indent, func(i, inner int) {
			writeText(b, x[i].name)
			b.WriteByte(':')
			if indent >= 0 {
				b.WriteByte(' ')
			}
			writeValue(b, x[i].value, inner)
		})
	case []object:
		writeItems(b, x, indent)
	case []string:
		writeItems(b, x, indent)
	case []any:
		writeItems(b, x, indent)
	default:
		panic(fmt.Sprintf("safety: no way to write a %T", x))
	}
}

func writeItems[T any](b *strings.Builder, items []T, indent int) {
	writeList(b, '[', ']', len(items), indent, func(i, inner int) { writeValue(b, items[i], inner) })
}

func writeList(b *strings.Builder, open, end byte, n, indent int, item func(i, inner int)) {
	b.WriteByte(open)
	inner := indent
	if indent >= 0 {
		inner += 2
	}
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		newLine(b, inner)
		item(i, inner)
	}
	if n > 0 {
		newLine(b, indent)
	}
	b.WriteByte(end)
}

func newLine(b *strings.Builder, indent int) {
	if indent >= 0 {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat(" ", indent))
	}
}

func writeText(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\v':
			b.WriteString(`\u000b`)
		case c < ' ':
			fmt.Fprintf(b, `\u%04X`, c)
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// listed writes names as messages show a list.
func listed(names []string) string {
	var b strings.Builder
	b.WriteString("@[")
	for i, name := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('"')
		for j := range len(name) {
			switch c := name[j]; {
			case c == '\\' || c == '\'' || c == '"':
				b.WriteByte('\\')
				b.WriteByte(c)
			case c == 0x1b:
				b.WriteString(`\e`)
			case c >= 7 && c <= 13:
				b.WriteByte('\\')
				b.WriteByte("abtnvfr"[c-7])
			case c < ' ' || c == 0x7f:
				fmt.Fprintf(&b, `\x%02X`, c)
			default:
				b.WriteByte(c)
			}
		}
		b.WriteByte('"')
	}
	b.WriteByte(']')
	return b.String()
}

type set map[string]bool

func setOf(names ...string) set {
	s := make(set, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

func (s set) add(names ...string) {
	for _, n := range names {
		s[n] = true
	}
}

func (s set) addAll(t set) { maps.Copy(s, t) }

// sorted returns the keys of m in order: nothing that is reported depends on the order of a map.
func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// extend returns a new slice; those made from the same chain never share storage.
func extend(chain []string, names ...string) []string {
	return append(slices.Clip(chain), names...)
}

func addNew(list []string, name string) []string {
	if slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}

func decimal(n int64) string { return strconv.FormatInt(n, 10) }
