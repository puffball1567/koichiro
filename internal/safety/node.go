package safety

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type nodeKind uint8

const (
	nullNode nodeKind = iota
	boolNode
	integerNode
	fractionNode
	textNode
	arrayNode
	objectNode
)

// node is a value read from a configuration file. An integer that does not fit 64 bits is read as
// a text, which no numeric member accepts.
type node struct {
	kind   nodeKind
	truth  bool
	number int64
	text   string
	names  []string // of an object, in the order of items
	items  []*node
}

func (n *node) is(k nodeKind) bool { return n != nil && n.kind == k }

// get returns a member of an object, or nil.
func (n *node) get(name string) *node {
	if n.is(objectNode) {
		if i := slices.Index(n.names, name); i >= 0 {
			return n.items[i]
		}
	}
	return nil
}

func (n *node) has(name string) bool { return n.get(name) != nil }

// within says whether n is an integer from low to high.
func (n *node) within(low, high int64) bool {
	return n.is(integerNode) && n.number >= low && n.number <= high
}

// space is what a text is trimmed of.
const space = " \t\v\r\n\f"

func blank(s string) bool { return strings.Trim(s, space) == "" }

const (
	maxConfigurationSize    = 4 * 1024 * 1024
	maxConfigurationNesting = 64
)

type jsonReader struct {
	source, name string
	pos          int
}

// parseConfiguration reads strict JSON. An object that names a member twice is refused.
func parseConfiguration(source, name string) *node {
	if len(source) > maxConfigurationSize {
		fail(name, ": configuration exceeds 4 MiB")
	}
	if !utf8.ValidString(source) {
		fail(name, ": invalid UTF-8")
	}
	r := &jsonReader{source: source, name: name}
	n := r.value(0)
	r.space()
	if r.pos != len(source) {
		r.bad("trailing input")
	}
	return n
}

func (r *jsonReader) bad(message string) {
	fail(r.name, ": byte ", r.pos, ": ", message)
}

func (r *jsonReader) space() {
	for r.pos < len(r.source) && strings.IndexByte(" \r\n\t", r.source[r.pos]) >= 0 {
		r.pos++
	}
}

// at says whether the next byte is one of chars.
func (r *jsonReader) at(chars string) bool {
	return r.pos < len(r.source) && strings.IndexByte(chars, r.source[r.pos]) >= 0
}

func (r *jsonReader) skip(chars string) bool {
	if r.at(chars) {
		r.pos++
		return true
	}
	return false
}

func (r *jsonReader) value(depth int) *node {
	if depth > maxConfigurationNesting {
		r.bad("configuration nesting exceeds 64")
	}
	r.space()
	if r.pos >= len(r.source) {
		r.bad("expected value")
	}
	switch c := r.source[r.pos]; {
	case c == '{':
		return r.object(depth)
	case c == '[':
		return r.array(depth)
	case c == '"':
		return &node{kind: textNode, text: r.quoted()}
	case c == 't':
		r.literal("true")
		return &node{kind: boolNode, truth: true}
	case c == 'f':
		r.literal("false")
		return &node{kind: boolNode}
	case c == 'n':
		r.literal("null")
		return &node{}
	case c == '-' || c >= '0' && c <= '9':
		return r.numeral()
	}
	r.bad("invalid JSON token")
	return nil
}

func (r *jsonReader) literal(word string) {
	if !strings.HasPrefix(r.source[r.pos:], word) {
		r.bad("invalid literal")
	}
	r.pos += len(word)
}

func (r *jsonReader) object(depth int) *node {
	n := &node{kind: objectNode}
	seen := make(set)
	r.pos++
	r.space()
	if r.skip("}") {
		return n
	}
	for {
		r.space()
		name := r.quoted()
		if seen[name] {
			r.bad("duplicate key '" + name + "'")
		}
		seen.add(name)
		r.space()
		if !r.skip(":") {
			r.bad("expected ':'")
		}
		n.names = append(n.names, name)
		n.items = append(n.items, r.value(depth+1))
		r.space()
		if r.skip("}") {
			return n
		}
		if !r.skip(",") {
			r.bad("expected ',' or '}'")
		}
	}
}

func (r *jsonReader) array(depth int) *node {
	n := &node{kind: arrayNode}
	r.pos++
	r.space()
	if r.skip("]") {
		return n
	}
	for {
		n.items = append(n.items, r.value(depth+1))
		r.space()
		if r.skip("]") {
			return n
		}
		if !r.skip(",") {
			r.bad("expected ',' or ']'")
		}
	}
}

const digits = "0123456789"

func (r *jsonReader) digits(message string) {
	if !r.at(digits) {
		r.bad(message)
	}
	for r.skip(digits) {
	}
}

func (r *jsonReader) numeral() *node {
	first := r.pos
	r.skip("-")
	if !r.skip("0") {
		r.digits("invalid number")
	}
	kind := integerNode
	if r.skip(".") {
		kind = fractionNode
		r.digits("invalid fraction")
	}
	if r.skip("eE") {
		kind = fractionNode
		r.skip("+-")
		r.digits("invalid exponent")
	}
	text := r.source[first:r.pos]
	if kind == fractionNode {
		return &node{kind: kind}
	}
	x, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return &node{kind: textNode, text: text}
	}
	return &node{kind: kind, number: x}
}

const hexDigits = "0123456789abcdefABCDEF"

func (r *jsonReader) quoted() string {
	if !r.skip(`"`) {
		r.bad("expected JSON string")
	}
	var b []byte
	var high rune // the first half of a surrogate pair, not yet written
	paired := true
	for r.pos < len(r.source) {
		c := r.source[r.pos]
		r.pos++
		if high != 0 && !(c == '\\' && r.at("u")) {
			high, paired = 0, false
		}
		switch {
		case c == '"':
			if !paired {
				r.bad("invalid string")
			}
			return string(b)
		case c < ' ':
			r.bad("control character in string")
		case c != '\\':
			b = append(b, c)
		default:
			if r.pos >= len(r.source) {
				r.bad("unfinished escape")
			}
			escape := r.source[r.pos]
			r.pos++
			if escape != 'u' {
				i := strings.IndexByte(`"\/bfnrt`, escape)
				if i < 0 {
					r.bad("invalid escape")
				}
				b = append(b, "\"\\/\b\f\n\r\t"[i])
				continue
			}
			unit := r.unit()
			low := unit >= 0xdc00 && unit < 0xe000
			switch {
			case high != 0 && low:
				b = utf8.AppendRune(b, 0x10000+(high-0xd800)<<10|(unit-0xdc00))
				high = 0
			case high != 0:
				high, paired = 0, false
			case unit >= 0xd800 && unit < 0xdc00:
				high = unit
			case low: // half a pair has no UTF-8 form; its three bytes are kept as they are
				b = append(b, 0xe0|byte(unit>>12), 0x80|byte(unit>>6&0x3f), 0x80|byte(unit&0x3f))
			default:
				b = utf8.AppendRune(b, unit)
			}
		}
	}
	r.bad("unterminated string")
	return ""
}

func (r *jsonReader) unit() rune {
	first := r.pos
	for range 4 {
		if !r.skip(hexDigits) {
			r.bad("invalid unicode escape")
		}
	}
	x, _ := strconv.ParseUint(r.source[first:r.pos], 16, 32)
	return rune(x)
}

// keys refuses anything but an object with members among allowed.
func (n *node) keys(where string, allowed ...string) {
	if !n.is(objectNode) {
		fail(where, ": expected object")
	}
	for _, name := range n.names {
		if !slices.Contains(allowed, name) {
			fail(where, ": unknown key '", name, "'")
		}
	}
}

// word returns a member that has to be a nonempty text.
func (n *node) word(name, where string) string {
	x := n.get(name)
	if !x.is(textNode) || blank(x.text) {
		fail(where, ": '", name, "' must be a nonempty string")
	}
	if strings.Contains(x.text, "\x00") {
		fail(where, ": NUL in '", name, "'")
	}
	return x.text
}

// words returns a member that, if given, is a list of nonempty texts, none of them twice.
func (n *node) words(name, where string) []string {
	x := n.get(name)
	if x == nil {
		return nil
	}
	if !x.is(arrayNode) {
		fail(where, ": '", name, "' must be an array")
	}
	var result []string
	for _, item := range x.items {
		if !item.is(textNode) || blank(item.text) || strings.Contains(item.text, "\x00") {
			fail(where, ": '", name, "' must contain nonempty strings")
		}
		if name != "clangArgs" && slices.Contains(result, item.text) {
			fail(where, ": duplicate '", item.text, "'")
		}
		result = append(result, item.text)
	}
	return result
}

// someWords is words for a member that, if given, must not be empty.
func (n *node) someWords(name, where, message string) []string {
	result := n.words(name, where)
	if n.has(name) && len(result) == 0 {
		fail(where, message)
	}
	return result
}

// flag returns a member that, if given, is true or false.
func (n *node) flag(name, message string) bool {
	x := n.get(name)
	if x != nil && !x.is(boolNode) {
		fail(message)
	}
	return x != nil && x.truth
}

// list returns the entries of a member that has to be an array, and not an empty one.
func (n *node) list(name, message string) []*node {
	x := n.get(name)
	if !x.is(arrayNode) || len(x.items) == 0 {
		fail(message)
	}
	return x.items
}

// argument checks a one-based position of a parameter.
func (n *node) argument(where string) int {
	if !n.within(1, 1024) {
		fail(where, ": argument must be a one-based parameter index (1..1024)")
	}
	return int(n.number)
}

func (n *node) alignment(where string) int64 {
	if !n.within(1, 536870912) {
		fail(where, ": alignment must be a power of two from 1 to 536870912")
	}
	if n.number&(n.number-1) != 0 {
		fail(where, ": alignment must be a power of two")
	}
	return n.number
}

func (n *node) callDepth(where string) int {
	if !n.within(1, 1000000) {
		fail(where, ": maxCallDepth must be an integer from 1 to 1000000")
	}
	return int(n.number)
}

func (n *node) effects(name, where string) []string {
	if !n.has(name) {
		fail(where, ": missing '", name, "'")
	}
	result := n.words(name, where)
	for _, effect := range result {
		if !slices.Contains(callEffects, effect) && !slices.Contains(externalEffects, effect) {
			fail(where, ": unknown effect '", effect, "'")
		}
	}
	return result
}

// integer returns an integer that is written as such or as a hexadecimal text.
func (n *node) integer(where string, low, high int64) int64 {
	var result int64
	switch {
	case n.is(integerNode):
		result = n.number
	case n.is(textNode) && len(n.text) > 2 && (n.text[:2] == "0x" || n.text[:2] == "0X"):
		for _, c := range []byte(n.text[2:]) {
			if c == '_' {
				continue
			}
			digit := int64(strings.IndexByte(hexDigits, c))
			if digit > 15 {
				digit -= 6 // a capital
			}
			if digit < 0 {
				fail(where, " must be an integer or a 0x hexadecimal string")
			}
			if result > (1<<63-1-digit)/16 {
				fail(where, " is too large")
			}
			result = result*16 + digit
		}
	default:
		fail(where, " must be an integer or a 0x hexadecimal string")
	}
	if result < low || result > high {
		fail(where, " is out of range")
	}
	return result
}
