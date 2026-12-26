package cfront

import (
	"encoding/json"
	"slices"
	"strings"
)

// jsonNode is a JSON value whose members keep the order they were set in.
type jsonNode struct {
	value   any // string, int64, bool or nil for a value that is neither object nor array
	object  bool
	array   bool
	names   []string
	members map[string]*jsonNode
	items   []*jsonNode
}

func newJObject() *jsonNode { return &jsonNode{object: true, members: map[string]*jsonNode{}} }
func newJArray() *jsonNode  { return &jsonNode{array: true} }
func newJNull() *jsonNode   { return &jsonNode{} }

type jsonNodeKind int

const (
	JNull jsonNodeKind = iota
	JBool
	JInt
	JString
	JObject
	JArray
)

func (n *jsonNode) kind() jsonNodeKind {
	switch n.value.(type) {
	case bool:
		return JBool
	case int64:
		return JInt
	case string:
		return JString
	}
	if n.object {
		return JObject
	}
	if n.array {
		return JArray
	}
	return JNull
}

func jsonOf(x any) *jsonNode {
	switch x := x.(type) {
	case *jsonNode:
		return x
	case []*jsonNode:
		return &jsonNode{array: true, items: slices.Clone(x)}
	case []string:
		n := newJArray()
		for _, s := range x {
			n.add(jsonOf(s))
		}
		return n
	case int:
		return &jsonNode{value: int64(x)}
	case int32:
		return &jsonNode{value: int64(x)}
	}
	return &jsonNode{value: x}
}

// jsonObject makes an object of names and values in turn.
func jsonObject(pairs ...any) *jsonNode {
	n := newJObject()
	for i := 0; i < len(pairs); i += 2 {
		n.set(pairs[i].(string), jsonOf(pairs[i+1]))
	}
	return n
}

func (n *jsonNode) at(name string) *jsonNode {
	if n == nil {
		return nil
	}
	return n.members[name]
}

func (n *jsonNode) item(i int) *jsonNode { return n.items[i] }

func (n *jsonNode) set(name string, v *jsonNode) {
	if _, ok := n.members[name]; !ok {
		n.names = append(n.names, name)
	}
	n.members[name] = v
}

func (n *jsonNode) remove(name string) {
	delete(n.members, name)
	n.names = slices.DeleteFunc(n.names, func(s string) bool { return s == name })
}

func (n *jsonNode) has(name string) bool { return n.at(name) != nil }
func (n *jsonNode) add(v *jsonNode)      { n.items = append(n.items, v) }
func (n *jsonNode) size() int            { return len(n.names) + len(n.items) }

func (n *jsonNode) getStr() string {
	if n == nil {
		return ""
	}
	s, _ := n.value.(string)
	return s
}

func (n *jsonNode) getInt() int { return int(n.getBiggestInt()) }

func (n *jsonNode) getBiggestInt() int64 {
	if n == nil {
		return 0
	}
	i, _ := n.value.(int64)
	return i
}

func (n *jsonNode) getBool() bool {
	if n == nil {
		return false
	}
	b, _ := n.value.(bool)
	return b
}

func (n *jsonNode) copy() *jsonNode {
	if n == nil {
		return nil
	}
	c := *n
	c.names = slices.Clone(n.names)
	c.items = cloneSlice(n.items, (*jsonNode).copy)
	if n.members != nil {
		c.members = cloneMap(n.members, (*jsonNode).copy)
	}
	return &c
}

// String gives the JSON text.
func (n *jsonNode) String() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *jsonNode) write(b *strings.Builder) {
	switch {
	case n == nil:
		b.WriteString("null")
	case n.object:
		b.WriteByte('{')
		for i, name := range n.names {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, name)
			b.WriteByte(':')
			n.members[name].write(b)
		}
		b.WriteByte('}')
	case n.array:
		b.WriteByte('[')
		for i, x := range n.items {
			if i > 0 {
				b.WriteByte(',')
			}
			x.write(b)
		}
		b.WriteByte(']')
	default:
		writeJSON(b, n.value)
	}
}

func writeJSON(b *strings.Builder, v any) {
	text, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	b.Write(text)
}
