package koir

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/puffball1567/koichiro/internal/ir"
)

// textRule says how the texts and variables of an object are read.
type textRule uint8

const (
	inherit textRule = iota
	named            // a text is never empty, and a variable has an id
	free             // a text may be empty, and a variable may be marked unidentified
	fact             // as free, and an id is always a string
)

// record is what is said about an object beside its fields. The lists are separated by spaces.
type record struct {
	required   string
	nullable   string // members that may be null
	text       textRule
	positional bool     // a member is given only if every one before it is
	contracts  []string // the spellings of its member "contract", where not all are allowed
}

// shape is how a struct type is read and written: a member for each field, in order.
type shape struct {
	record
	fields []field
}

type field struct {
	name     string
	index    int
	required bool
	nullable bool
}

func (s *shape) field(name string) int {
	return slices.IndexFunc(s.fields, func(f field) bool { return f.name == name })
}

// shapes holds a shape for every struct type a description can hold. It is filled here and only
// read afterwards.
var shapes = make(map[reflect.Type]*shape)

// operationTypes gives the type of each operation by its name in the format.
var operationTypes = make(map[string]reflect.Type)

// kindNames gives the word in "kind" for each type in kinds.
var kindNames = make(map[reflect.Type]string)

func init() {
	for _, o := range operations {
		t := reflect.TypeOf(o.empty)
		operationTypes[o.empty.Op().String()] = t
		records[t] = record{required: o.required, text: o.text}
	}
	for _, byName := range kinds {
		for name, empty := range byName {
			kindNames[reflect.TypeOf(empty)] = name
		}
	}
	addShapes(reflect.TypeFor[ir.Description]())
	for _, t := range operationTypes {
		addShapes(t)
	}
	for t := range kindNames {
		addShapes(t)
	}
}

func addShapes(t reflect.Type) {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		addShapes(t.Elem())
	case reflect.Struct:
		if shapes[t] != nil {
			return
		}
		s := &shape{record: records[t]}
		shapes[t] = s
		required, nullable := strings.Fields(s.required), strings.Fields(s.nullable)
		for i := range t.NumField() {
			name := memberName(t.Field(i).Name)
			s.fields = append(s.fields, field{name, i, slices.Contains(required, name),
				slices.Contains(nullable, name)})
			addShapes(t.Field(i).Type)
		}
		for _, name := range slices.Concat(required, nullable) {
			if s.field(name) < 0 {
				panic("koir: " + t.String() + " has no field for the member " + name)
			}
		}
	}
}

// memberName is the name of a field in the format: LandingID is landingId.
func memberName(fieldName string) string {
	name := []rune(strings.ReplaceAll(fieldName, "ID", "Id"))
	name[0] = unicode.ToLower(name[0])
	return string(name)
}

// Types returns the struct type of every object a description can hold, in the order of their names.
// Each exported field is a member.
func Types() []reflect.Type {
	return slices.SortedFunc(maps.Keys(shapes), func(a, b reflect.Type) int { return strings.Compare(a.Name(), b.Name()) })
}
