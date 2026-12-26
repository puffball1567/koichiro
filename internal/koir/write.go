package koir

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/puffball1567/koichiro/internal/ir"
)

// Write writes a description, always the same way for the same description. A member that says no
// more than its absence is left out. What the format cannot say is refused, and nothing is written.
func Write(w io.Writer, d *ir.Description) error {
	if err := check(d, new(path)); err != nil {
		return err
	}
	e := new(writer)
	if err := e.object(reflect.ValueOf(d).Elem(), new(path), named); err != nil {
		return err
	}
	e.WriteByte('\n')
	_, err := w.Write(e.Bytes())
	return err
}

type writer struct{ bytes.Buffer }

// comma separates a member or an entry from the one before it.
func (e *writer) comma() {
	if last := e.Bytes()[e.Len()-1]; last != '{' && last != '[' {
		e.WriteByte(',')
	}
}

func (e *writer) member(name string) {
	e.comma()
	e.WriteString(`"` + name + `":`)
}

func (e *writer) number(x int64) { e.WriteString(strconv.FormatInt(x, 10)) }

func (e *writer) text(s string, at place) error {
	if !utf8.ValidString(s) {
		return at.errorf("a text is not valid UTF-8")
	}
	plain := true
	for i := range len(s) {
		if c := s[i]; c < ' ' || c == '"' || c == '\\' {
			plain = false
			break
		}
	}
	if plain {
		e.WriteString(`"` + s + `"`)
		return nil
	}
	enc := json.NewEncoder(&e.Buffer)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	e.Truncate(e.Len() - 1) // the newline the encoder ends with
	return nil
}

func (e *writer) value(v reflect.Value, at place, text textRule) error {
	switch x := v.Interface().(type) {
	case ir.Var:
		return e.variable(x, at, text)
	case ir.ID:
		return e.id(x, at, text)
	case ir.Selection:
		if x.All {
			e.WriteString("true")
			return nil
		}
		return e.value(reflect.ValueOf(x.Names), at, named)
	case ir.Arguments:
		return e.arguments(x, at, text)
	case ir.Decimal:
		e.WriteString(`"` + strconv.Itoa(int(x)) + `"`)
		return nil
	case ir.Stmt:
		if x.Do == nil {
			return at.errorf("a statement without an operation")
		}
		return e.tagged("op", x.Do.Op().String(), &x.Line, reflect.ValueOf(x.Do), at.inner(), inherit)
	case ir.Step:
		return e.kind(reflect.ValueOf(&x.Do).Elem(), &x.Line, at.inner(), text)
	}
	t := v.Type()
	if spellings, ok := words[t]; ok {
		if v.Uint() >= uint64(len(spellings)) || spellings[v.Uint()] == "" {
			return at.errorf("'%s' has no spelling for the value %d", at.name, v.Uint())
		}
		e.WriteString(`"` + spellings[v.Uint()] + `"`)
		return nil
	}
	switch t.Kind() {
	case reflect.Bool:
		e.WriteString(strconv.FormatBool(v.Bool()))
	case reflect.Int:
		if x := v.Int(); x < math.MinInt32 || x > math.MaxInt32 {
			return at.errorf("%d is out of range", x)
		}
		e.number(v.Int())
	case reflect.Int64:
		e.number(v.Int())
	case reflect.String:
		if v.Len() == 0 && text == named {
			return at.empty()
		}
		return e.text(v.String(), at)
	case reflect.Pointer:
		if v.IsNil() {
			e.WriteString("null")
			return nil
		}
		if t.Elem().Kind() == reflect.String {
			text = free
		}
		return e.value(v.Elem(), at, text)
	case reflect.Slice:
		p := at.inner()
		e.WriteByte('[')
		for i := range v.Len() {
			e.comma()
			if err := e.value(v.Index(i), place{path: p.entry(i)}, text); err != nil {
				return err
			}
		}
		e.WriteByte(']')
	case reflect.Map:
		p := at.inner()
		names := make(map[string]reflect.Value, v.Len())
		for it := v.MapRange(); it.Next(); {
			names[it.Key().String()] = it.Value()
		}
		e.WriteByte('{')
		for _, name := range slices.Sorted(maps.Keys(names)) {
			e.comma()
			if err := e.text(name, at); err != nil {
				return err
			}
			e.WriteByte(':')
			if err := e.value(names[name], place{path: p.member(quote(name))}, text); err != nil {
				return err
			}
		}
		e.WriteByte('}')
	case reflect.Struct:
		return e.object(v, at.inner(), text)
	case reflect.Interface:
		return e.kind(v, nil, at.inner(), text)
	default:
		panic("koir: no way to write a " + t.String())
	}
	return nil
}

func (e *writer) kind(v reflect.Value, line *int, p *path, text textRule) error {
	if v.IsNil() {
		return p.errorf("nothing where a '%s' has to be", "kind")
	}
	return e.tagged("kind", kindNames[v.Elem().Type()], line, v.Elem(), p, text)
}

// tagged writes an object whose member tag says which type it is.
func (e *writer) tagged(tag, name string, line *int, v reflect.Value, p *path, text textRule) error {
	p.op = name
	e.WriteByte('{')
	e.member(tag)
	e.WriteString(`"` + name + `"`)
	if line != nil {
		e.member("line")
		if err := e.value(reflect.ValueOf(*line), place{p, "line"}, text); err != nil {
			return err
		}
	}
	return e.members(v, p, text)
}

func (e *writer) object(v reflect.Value, p *path, text textRule) error {
	e.WriteByte('{')
	switch x := v.Interface().(type) {
	case ir.Description:
		e.member("schemaVersion")
		e.number(SchemaVersion)
	case ir.Function:
		p.fn = x.Name
	}
	return e.members(v, p, text)
}

// members writes the fields of v and closes the object.
func (e *writer) members(v reflect.Value, p *path, text textRule) error {
	s := shapes[v.Type()]
	if s.text != inherit {
		text = s.text
	}
	last := -1 // of the members that are not empty
	for i, f := range s.fields {
		if !isEmpty(v.Field(f.index)) {
			last = i
		}
	}
	for i, f := range s.fields {
		x := v.Field(f.index)
		if !f.required && isEmpty(x) && !(s.positional && i < last) {
			continue
		}
		if x.Kind() == reflect.Pointer && x.IsNil() && !f.nullable {
			return p.errorf("missing member '%s'", f.name)
		}
		e.member(f.name)
		if err := e.value(x, place{p, f.name}, text); err != nil {
			return err
		}
	}
	e.WriteByte('}')
	return nil
}

// isEmpty reports whether a member with this value says no more than its absence.
func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	case reflect.Struct:
		for i := range v.NumField() {
			if !isEmpty(v.Field(i)) {
				return false
			}
		}
		return true
	}
	return v.IsZero()
}

func (e *writer) variable(v ir.Var, at place, text textRule) error {
	if v.Name != "" && ir.ID(v.Name) == v.ID {
		return e.text(v.Name, at)
	}
	if v.ID == "" && text == named {
		return at.errorf("a variable without an id")
	}
	e.WriteByte('{')
	if v.Name != "" {
		e.member("name")
		if err := e.text(v.Name, at); err != nil {
			return err
		}
	}
	if v.ID == "" {
		e.member("unidentified")
		e.WriteString("true")
	} else {
		e.member("id")
		if err := e.id(v.ID, at, named); err != nil {
			return err
		}
	}
	e.WriteByte('}')
	return nil
}

func (e *writer) id(id ir.ID, at place, text textRule) error {
	if tokens, ok := id.Tokens(); ok && text != fact {
		return e.value(reflect.ValueOf(tokens), at, free)
	}
	if id == "" && text != fact {
		return at.empty()
	}
	return e.text(string(id), at)
}

func (e *writer) arguments(a ir.Arguments, at place, text textRule) error {
	p := at.inner()
	e.WriteByte('[')
	for i, v := range a {
		e.comma()
		if v.IsZero() {
			e.WriteString("null")
		} else if err := e.variable(v, place{path: p.entry(i)}, text); err != nil {
			return err
		}
	}
	e.WriteByte(']')
	return nil
}
