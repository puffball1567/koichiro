package report

import (
	"fmt"
	"strconv"
)

// object is a JSON object whose members keep their order.
type object []member

type member struct {
	name  string
	value any // object, []any, string, int or bool
}

// array makes a JSON array of what convert returns for each item.
func array[T any](items []T, convert func(T) any) []any {
	all := make([]any, len(items))
	for i, item := range items {
		all[i] = convert(item)
	}
	return all
}

func texts(items []string) []any { return array(items, func(s string) any { return s }) }

// pretty returns v as JSON, one member or entry to a line. It ends without a line break.
func pretty(v any) string { return string(appendJSON(nil, v, "\n")) }

// appendJSON writes v; newline is a line break with the indentation v itself has.
func appendJSON(b []byte, v any, newline string) []byte {
	inner := newline + "  "
	switch v := v.(type) {
	case object:
		if len(v) == 0 {
			return append(b, "{}"...)
		}
		for i, m := range v {
			b = append(append(b, "{,"[min(i, 1)]), inner...)
			b = append(appendString(b, m.name), ": "...)
			b = appendJSON(b, m.value, inner)
		}
		return append(append(b, newline...), '}')
	case []any:
		if len(v) == 0 {
			return append(b, "[]"...)
		}
		for i, x := range v {
			b = append(append(b, "[,"[min(i, 1)]), inner...)
			b = appendJSON(b, x, inner)
		}
		return append(append(b, newline...), ']')
	case string:
		return appendString(b, v)
	case int:
		return strconv.AppendInt(b, int64(v), 10)
	case bool:
		return strconv.AppendBool(b, v)
	}
	panic(fmt.Sprintf("no JSON for a %T", v))
}

func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := range len(s) {
		switch c := s[i]; c {
		case '\n':
			b = append(b, `\n`...)
		case '\b':
			b = append(b, `\b`...)
		case '\f':
			b = append(b, `\f`...)
		case '\t':
			b = append(b, `\t`...)
		case '\r':
			b = append(b, `\r`...)
		case '"', '\\':
			b = append(b, '\\', c)
		case '\v':
			b = append(b, `\u000b`...)
		default:
			if c < 0x20 {
				b = fmt.Appendf(b, `\u%04X`, c)
			} else {
				b = append(b, c)
			}
		}
	}
	return append(b, '"')
}
