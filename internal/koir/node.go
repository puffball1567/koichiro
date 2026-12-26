package koir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"
)

// Limits on a description, so that one made to exhaust the reader is refused instead. The largest
// ones of real projects are far below both.
const (
	maxSize  = 256 << 20 // bytes
	maxDepth = 5000      // arrays and objects inside one another
)

type nodeKind uint8

const (
	nullNode nodeKind = iota
	boolNode
	numberNode
	stringNode
	arrayNode
	objectNode
)

func (k nodeKind) String() string {
	return [...]string{"null", "a boolean", "a number", "a string", "an array", "an object"}[k]
}

// node is a JSON value. The names of the members of an object are kept in their order, and every
// one occurs once.
type node struct {
	kind  nodeKind
	truth bool
	text  string // of a string or a number
	names []string
	items []node // of an array, or the values of the members
}

// describe says what the node is, for a message.
func (n *node) describe() string {
	if n.kind == numberNode && isInteger(n.text) {
		return "an integer"
	}
	return n.kind.String()
}

func isInteger(number string) bool {
	return !bytes.ContainsAny([]byte(number), ".eE")
}

func (n *node) member(name string) *node {
	for i, have := range n.names {
		if have == name {
			return &n.items[i]
		}
	}
	return nil
}

// parse reads one JSON value and refuses what encoding/json would let pass: a member given twice,
// and text that is not valid Unicode, which it replaces, so that two names could become one.
func parse(data []byte) (*node, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("not valid JSON: the text is not valid UTF-8")
	}
	if err := scan(data); err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		var discard json.RawMessage
		return nil, fmt.Errorf("not valid JSON: %w", json.Unmarshal(data, &discard))
	}
	w := walker{text: string(data)}
	n, err := w.value()
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// walker builds the nodes of a text that is known to be valid JSON, so it only has to find where
// each value ends. The texts of the nodes are parts of the one it reads.
type walker struct {
	text string
	at   int
	// The names and values of the objects and arrays being read. Each takes its own from the end
	// when it is complete, in slices of the right size.
	names []string
	items []node
}

// next skips white space, commas and colons, and returns the character after them.
func (w *walker) next() byte {
	for {
		switch c := w.text[w.at]; c {
		case ' ', '\t', '\r', '\n', ',', ':':
			w.at++
		default:
			return c
		}
	}
}

func (w *walker) value() (node, error) {
	switch w.next() {
	case 'n':
		w.at += len("null")
		return node{kind: nullNode}, nil
	case 't':
		w.at += len("true")
		return node{kind: boolNode, truth: true}, nil
	case 'f':
		w.at += len("false")
		return node{kind: boolNode}, nil
	case '"':
		text, err := w.string()
		return node{kind: stringNode, text: text}, err
	case '[':
		w.at++
		first := len(w.items)
		for w.next() != ']' {
			item, err := w.value()
			if err != nil {
				return node{}, err
			}
			w.items = append(w.items, item)
		}
		w.at++
		return node{kind: arrayNode, items: take(&w.items, first)}, nil
	case '{':
		return w.object()
	}
	start := w.at
	for w.at < len(w.text) && isNumberPart(w.text[w.at]) {
		w.at++
	}
	return node{kind: numberNode, text: w.text[start:w.at]}, nil
}

func isNumberPart(c byte) bool {
	return c >= '0' && c <= '9' || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E'
}

// take removes the entries from first on from the end of a stack and returns them.
func take[T any](stack *[]T, first int) []T {
	if len(*stack) == first {
		return nil
	}
	taken := slices.Clone((*stack)[first:])
	clear((*stack)[first:])
	*stack = (*stack)[:first]
	return taken
}

func (w *walker) string() (string, error) {
	start := w.at
	w.at++
	plain := true
	for ; w.text[w.at] != '"'; w.at++ {
		if w.text[w.at] == '\\' {
			plain = false
			w.at++ // the escaped character may be a quote
		}
	}
	w.at++
	if plain {
		return w.text[start+1 : w.at-1], nil
	}
	var s string
	if err := json.Unmarshal([]byte(w.text[start:w.at]), &s); err != nil {
		return "", fmt.Errorf("not valid JSON: %w", err)
	}
	return s, nil
}

func (w *walker) object() (node, error) {
	const few = 16
	var seen map[string]bool // only for a large object, where looking through the names is slow
	firstName, firstItem := len(w.names), len(w.items)
	w.at++
	for w.next() != '}' {
		name, err := w.string()
		if err != nil {
			return node{}, err
		}
		names := w.names[firstName:]
		if seen == nil && len(names) == few {
			seen = make(map[string]bool)
			for _, have := range names {
				seen[have] = true
			}
		}
		if seen[name] || seen == nil && slices.Contains(names, name) {
			return node{}, fmt.Errorf("the member %s is given twice in one object", quote(name))
		}
		if seen != nil {
			seen[name] = true
		}
		item, err := w.value()
		if err != nil {
			return node{}, err
		}
		w.names = append(w.names, name)
		w.items = append(w.items, item)
	}
	w.at++
	return node{kind: objectNode, names: take(&w.names, firstName), items: take(&w.items, firstItem)}, nil
}

// scan refuses a text that is nested too deeply or has half of a surrogate pair in a string. It
// leaves every other error to the parser.
func scan(data []byte) error {
	depth := 0
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '[', '{':
			if depth++; depth > maxDepth {
				return fmt.Errorf("the description is nested deeper than the limit of %d levels", maxDepth)
			}
		case ']', '}':
			depth--
		case '"':
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] != '\\' {
					continue
				}
				switch unit := escapedUnit(data[i:]); {
				case unit >= 0xDC00 && unit <= 0xDFFF:
					return errHalfPair
				case unit >= 0xD800 && unit <= 0xDBFF:
					i += 6
					if low := escapedUnit(data[min(i, len(data)):]); low < 0xDC00 || low > 0xDFFF {
						return errHalfPair
					}
					i += 5
				default:
					i++ // the escaped character may be a quote
				}
			}
		}
	}
	return nil
}

var errHalfPair = errors.New("not valid JSON: a string holds half of a surrogate pair")

// escapedUnit returns the value of the \uXXXX that s begins with, or -1.
func escapedUnit(s []byte) int {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return -1
	}
	unit := 0
	for _, c := range s[2:6] {
		switch {
		case c >= '0' && c <= '9':
			unit = unit<<4 | int(c-'0')
		case c|0x20 >= 'a' && c|0x20 <= 'f':
			unit = unit<<4 | int(c|0x20-'a'+10)
		default:
			return -1
		}
	}
	return unit
}
