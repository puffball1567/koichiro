// Package koir reads and writes descriptions in the interchange format. Nothing is accepted that
// is not understood completely: what a reader passed over would look as if it had been checked.
package koir

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// SchemaVersion is the version of the format that is read and written.
const SchemaVersion = 0

// ReadFile reads the description in a file.
func ReadFile(name string) (*ir.Description, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := Read(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return d, nil
}

// Read reads a description. An error says where in the description it is.
func Read(r io.Reader) (*ir.Description, error) { return read(r, maxSize) }

func read(r io.Reader, limit int64) (*ir.Description, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the description is larger than the limit of %d bytes", limit)
	}
	n, err := parse(data)
	if err != nil {
		return nil, err
	}
	d := new(ir.Description)
	if err := object(n, reflect.ValueOf(d).Elem(), new(path), named); err != nil {
		return nil, err
	}
	if err := check(d, new(path)); err != nil {
		return nil, err
	}
	return d, nil
}

// place is what a message about a value names: a member of the object at path, or, without a name,
// what is at path itself.
type place struct {
	*path
	name string
}

func (at place) inner() *path {
	if at.name == "" {
		return at.path
	}
	return at.member(at.name)
}

func (at place) want(what string, found *node) error {
	if at.name == "" {
		return at.errorf("expected %s, found %s", what, found.describe())
	}
	return at.errorf("'%s' must be %s, found %s", at.name, what, found.describe())
}

func (at place) empty() error {
	if at.name == "" {
		return at.errorf("must not be empty")
	}
	return at.errorf("'%s' must not be empty", at.name)
}

// value reads n into v.
func value(n *node, v reflect.Value, at place, text textRule) error {
	switch x := v.Addr().Interface().(type) {
	case *ir.Var:
		return variable(n, x, at, text)
	case *ir.ID:
		return id(n, x, at, text)
	case *ir.Selection:
		return selection(n, x, at)
	case *ir.Arguments:
		return arguments(n, x, at, text)
	case *ir.Decimal:
		return decimal(n, x, at)
	case *ir.Stmt:
		return statement(n, x, at.inner())
	case *ir.Step:
		return step(n, x, at.inner(), text)
	}
	t := v.Type()
	if spellings, ok := words[t]; ok {
		return word(n, v, at, spellings)
	}
	switch t.Kind() {
	case reflect.Bool:
		if n.kind != boolNode {
			return at.want("true or false", n)
		}
		v.SetBool(n.truth)
	case reflect.Int, reflect.Int64:
		return integer(n, v, at)
	case reflect.String:
		if n.kind != stringNode {
			return at.want("a string", n)
		}
		if n.text == "" && text == named {
			return at.empty()
		}
		v.SetString(n.text)
	case reflect.Pointer:
		if n.kind == nullNode && t.Elem().Kind() == reflect.Int64 && at.name == "" {
			return nil // a step of unknown size among offsets
		}
		v.Set(reflect.New(t.Elem()))
		if t.Elem().Kind() == reflect.String {
			text = free // it is there to tell an empty text from none
		}
		return value(n, v.Elem(), at, text)
	case reflect.Slice:
		if n.kind != arrayNode {
			return at.want("an array", n)
		}
		p := at.inner()
		v.Set(reflect.MakeSlice(t, len(n.items), len(n.items)))
		for i := range n.items {
			if t.Elem() == reflect.TypeFor[[]ir.Stmt]() && n.items[i].kind != arrayNode {
				return at.errorf("'%s' must be an array of statement lists", at.name)
			}
			if err := value(&n.items[i], v.Index(i), place{path: p.entry(i)}, text); err != nil {
				return err
			}
		}
	case reflect.Map:
		if n.kind != objectNode {
			return at.want("an object", n)
		}
		p := at.inner()
		v.Set(reflect.MakeMapWithSize(t, len(n.items)))
		entry := reflect.New(t.Elem()).Elem()
		for i, name := range n.names {
			entry.SetZero()
			if err := value(&n.items[i], entry, place{path: p.member(quote(name))}, text); err != nil {
				return err
			}
			v.SetMapIndex(reflect.ValueOf(name), entry)
		}
	case reflect.Struct:
		return object(n, v, at.inner(), text)
	case reflect.Interface:
		return kind(n, v, at.inner(), text)
	default:
		panic("koir: no way to read a " + t.String())
	}
	return nil
}

// object reads the members of n into the fields of v. The members named by known have been read by
// the caller.
func object(n *node, v reflect.Value, p *path, text textRule, known ...string) error {
	if n.kind != objectNode {
		return p.errorf("expected an object, found %s", n.describe())
	}
	s := shapes[v.Type()]
	if s.text != inherit {
		text = s.text
	}
	switch v.Interface().(type) {
	case ir.Description:
		if err := version(n, p); err != nil {
			return err
		}
		known = []string{"schemaVersion"}
	case ir.Function:
		if name := n.member("name"); name != nil && name.kind == stringNode {
			p.fn = name.text
		}
	}
	for i, name := range n.names {
		at := s.field(name)
		if at < 0 {
			if slices.Contains(known, name) {
				continue
			}
			return p.errorf("unknown member %s", quote(name))
		}
		f := s.fields[at]
		if f.nullable && n.items[i].kind == nullNode {
			continue
		}
		if name == "contract" && s.contracts != nil {
			if err := word(&n.items[i], v.Field(f.index), place{p, name}, s.contracts); err != nil {
				return err
			}
			continue
		}
		if err := value(&n.items[i], v.Field(f.index), place{p, name}, text); err != nil {
			return err
		}
	}
	missing := ""
	for _, f := range s.fields {
		if n.member(f.name) == nil {
			if f.required {
				return p.errorf("missing member '%s'", f.name)
			}
			missing = f.name
		} else if s.positional && missing != "" {
			return p.errorf("'%s' is given without '%s' before it", f.name, missing)
		}
	}
	return nil
}

func version(n *node, p *path) error {
	v := n.member("schemaVersion")
	switch {
	case v == nil:
		return p.errorf("missing member 'schemaVersion'")
	case v.kind != numberNode || !isInteger(v.text):
		return place{p, "schemaVersion"}.want("an integer", v)
	case v.text != strconv.Itoa(SchemaVersion):
		return p.errorf("schemaVersion %s is not supported (this koichiro reads %d)", v.text, SchemaVersion)
	}
	return nil
}

// statement reads an object whose "op" says which operation it holds.
func statement(n *node, s *ir.Stmt, p *path) error {
	op, err := selector(n, "op", p)
	if err != nil {
		return err
	}
	t, ok := operationTypes[op]
	if !ok {
		return p.errorf("unknown operation %s", quote(op))
	}
	p.op = op
	if err := line(n, &s.Line, p); err != nil {
		return err
	}
	v := reflect.New(t).Elem()
	if err := object(n, v, p, inherit, "op", "line"); err != nil {
		return err
	}
	s.Do = v.Interface().(ir.Operation)
	return nil
}

func step(n *node, s *ir.Step, p *path, text textRule) error {
	if err := kind(n, reflect.ValueOf(&s.Do).Elem(), p, text, "line"); err != nil {
		return err
	}
	return line(n, &s.Line, p)
}

// kind reads an object whose "kind" says which type the interface v holds.
func kind(n *node, v reflect.Value, p *path, text textRule, known ...string) error {
	name, err := selector(n, "kind", p)
	if err != nil {
		return err
	}
	empty, ok := kinds[v.Type()][name]
	if !ok {
		return p.errorf("unknown kind %s", quote(name))
	}
	p.op = name
	x := reflect.New(reflect.TypeOf(empty)).Elem()
	if err := object(n, x, p, text, append(known, "kind")...); err != nil {
		return err
	}
	v.Set(x)
	return nil
}

func selector(n *node, name string, p *path) (string, error) {
	if n.kind != objectNode {
		return "", p.errorf("expected an object, found %s", n.describe())
	}
	m := n.member(name)
	if m == nil {
		return "", p.errorf("missing member '%s'", name)
	}
	if m.kind != stringNode {
		return "", place{p, name}.want("a string", m)
	}
	return m.text, nil
}

func line(n *node, into *int, p *path) error {
	m := n.member("line")
	if m == nil {
		return p.errorf("missing member 'line'")
	}
	return integer(m, reflect.ValueOf(into).Elem(), place{p, "line"})
}

// integer reads a number. One that is kept in an int has to fit into 32 bits, so that a
// description means the same on every platform.
func integer(n *node, v reflect.Value, at place) error {
	if n.kind != numberNode || !isInteger(n.text) {
		return at.want("an integer", n)
	}
	bits := 64
	if v.Kind() == reflect.Int {
		bits = 32
	}
	x, err := strconv.ParseInt(n.text, 10, bits)
	if err != nil {
		return at.errorf("%s is out of range", quote(n.text))
	}
	v.SetInt(x)
	return nil
}

func decimal(n *node, d *ir.Decimal, at place) error {
	if n.kind != stringNode {
		return at.want("a string", n)
	}
	x, err := strconv.ParseInt(n.text, 10, 32)
	if err != nil || strconv.FormatInt(x, 10) != n.text {
		return at.errorf("'%s' must be a number written as a string", at.name)
	}
	*d = ir.Decimal(x)
	return nil
}

func word(n *node, v reflect.Value, at place, spellings []string) error {
	if n.kind != stringNode {
		return at.want("a string", n)
	}
	i := slices.Index(spellings, n.text)
	if i < 0 || n.text == "" {
		return at.errorf("'%s' must be %s", at.name, oneOf(spellings))
	}
	v.SetUint(uint64(i))
	return nil
}

func oneOf(spellings []string) string {
	var quoted []string
	for _, s := range spellings {
		if s != "" {
			quoted = append(quoted, `"`+s+`"`)
		}
	}
	if len(quoted) == 2 {
		return quoted[0] + " or " + quoted[1]
	}
	return "one of " + strings.Join(quoted, ", ")
}

// variable reads a name, or an object where the name alone does not identify the variable.
func variable(n *node, v *ir.Var, at place, text textRule) error {
	if n.kind == stringNode {
		if n.text == "" {
			return at.empty()
		}
		*v = ir.Var{Name: n.text, ID: ir.ID(n.text)}
		return nil
	}
	if n.kind != objectNode {
		return at.want(`a variable (a name, or { "name", "id" })`, n)
	}
	p := at.inner()
	unidentified := false
	for i, name := range n.names {
		m := &n.items[i]
		switch {
		case name == "name":
			if m.kind != stringNode {
				return place{p, name}.want("a string", m)
			}
			if m.text == "" {
				return place{p, name}.empty()
			}
			v.Name = m.text
		case name == "id":
			if err := id(m, &v.ID, place{p, name}, named); err != nil {
				return err
			}
		case name == "unidentified" && text != named:
			if m.kind != boolNode {
				return place{p, name}.want("true or false", m)
			}
			unidentified = m.truth
		default:
			return p.errorf("unknown member %s", quote(name))
		}
	}
	switch {
	case v.ID == "" && text == named:
		return p.errorf("missing member 'id'")
	case v.ID == "" && !unidentified:
		return p.errorf("a variable without an 'id' is written as its name, or is marked 'unidentified'")
	case v.ID != "" && unidentified:
		return p.errorf("a variable with an 'id' is marked 'unidentified'")
	}
	return nil
}

func id(n *node, into *ir.ID, at place, text textRule) error {
	if n.kind == stringNode {
		if n.text == "" && text != fact {
			return at.empty()
		}
		*into = ir.ID(n.text)
		return nil
	}
	if n.kind != arrayNode || text == fact {
		if text == fact {
			return at.want("a string", n)
		}
		return at.want("a string or an array of tokens", n)
	}
	if len(n.items) == 0 {
		return at.empty()
	}
	tokens := make([]string, len(n.items))
	for i := range n.items {
		token := &n.items[i]
		if token.kind != stringNode {
			return place{path: at.inner().entry(i)}.want("a string", token)
		}
		if strings.Contains(token.text, ir.TokenSeparator) {
			return at.inner().entry(i).errorf("a token must not hold the character U+001F")
		}
		tokens[i] = token.text
	}
	*into = ir.StoredPointer(tokens)
	return nil
}

func selection(n *node, s *ir.Selection, at place) error {
	switch n.kind {
	case boolNode:
		s.All = n.truth
		return nil
	case arrayNode:
		return value(n, reflect.ValueOf(&s.Names).Elem(), at, named)
	}
	return at.want("true, false or an array of function names", n)
}

func arguments(n *node, a *ir.Arguments, at place, text textRule) error {
	if n.kind != arrayNode {
		return at.want("an array", n)
	}
	p := at.inner()
	*a = make(ir.Arguments, len(n.items))
	for i := range n.items {
		if n.items[i].kind == nullNode {
			continue
		}
		if err := variable(&n.items[i], &(*a)[i], place{path: p.entry(i)}, text); err != nil {
			return err
		}
	}
	return nil
}
