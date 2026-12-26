package koir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/ir"
)

const suffix = ".koir.json"

// descriptions returns the descriptions of the test data, and those in the directory
// KOICHIRO_DESCRIPTIONS names.
func descriptions(t testing.TB) []string {
	t.Helper()
	var all []string
	for _, dir := range []string{"../../testdata/cases", "../../testdata/format", os.Getenv("KOICHIRO_DESCRIPTIONS")} {
		if dir == "" {
			continue
		}
		found, err := filepath.Glob(filepath.Join(dir, "*"+suffix))
		if err != nil || len(found) == 0 {
			t.Fatalf("no descriptions in %s (%v)", dir, err)
		}
		all = append(all, found...)
	}
	return all
}

// refusal returns the text the refusal of a case has to contain, or "" where it is to be accepted.
func refusal(t testing.TB, description string) string {
	t.Helper()
	expect, err := os.ReadFile(strings.TrimSuffix(description, suffix) + ".expect")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !strings.Contains(description, "cases") {
			return ""
		}
		t.Fatal(err)
	}
	text, refused := strings.CutPrefix(strings.TrimSpace(string(expect)), "ERROR ")
	if !refused {
		return ""
	}
	return text
}

func write(t testing.TB, d *ir.Description) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, d); err != nil {
		t.Fatalf("cannot be written back: %v", err)
	}
	return b.Bytes()
}

// Every description is refused with the expected message, or comes out of reading and writing with
// the same meaning.
func TestDescriptions(t *testing.T) {
	for _, name := range descriptions(t) {
		t.Run(strings.TrimSuffix(filepath.Base(name), suffix), func(t *testing.T) {
			t.Parallel()
			want := refusal(t, name)
			d, err := ReadFile(name)
			if want != "" {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("got the error %v, want one with %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			first := write(t, d)
			again, err := Read(bytes.NewReader(first))
			if err != nil {
				t.Fatalf("what was written is refused: %v", err)
			}
			if !bytes.Equal(first, write(t, again)) {
				t.Error("written a second time, the description differs")
			}
			source, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := sameMeaning(decode(t, source), decode(t, first), ""); err != nil {
				t.Error(err)
			}
		})
	}
}

// decode reads JSON without any knowledge of the format.
func decode(t testing.TB, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var x any
	if err := dec.Decode(&x); err != nil {
		t.Fatal(err)
	}
	return x
}

// sameMeaning compares a description with what was written for it. Only a member that says no more
// than its absence may be missing.
func sameMeaning(source, written any, at string) error {
	switch s := source.(type) {
	case map[string]any:
		if s["name"] != nil && s["name"] == s["id"] && len(s) == 2 {
			return sameMeaning(s["name"], written, at) // a variable in its long form
		}
		w, ok := written.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: an object became %v", at, written)
		}
		for name := range w {
			if _, ok := s[name]; !ok {
				return fmt.Errorf("%s.%s: was not there", at, name)
			}
		}
		for name, x := range s {
			if y, ok := w[name]; ok {
				if err := sameMeaning(x, y, at+"."+name); err != nil {
					return err
				}
			} else if !saysNothing(name, x) {
				return fmt.Errorf("%s.%s: %v was dropped", at, name, x)
			}
		}
	case []any:
		w, ok := written.([]any)
		if !ok || len(w) != len(s) {
			return fmt.Errorf("%s: %v became %v", at, source, written)
		}
		for i := range s {
			if err := sameMeaning(s[i], w[i], fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	default:
		if source != written {
			return fmt.Errorf("%s: %v became %v", at, source, written)
		}
	}
	return nil
}

func saysNothing(name string, x any) bool {
	switch x := x.(type) {
	case nil:
		return name == "result"
	case bool:
		return !x
	case string:
		return x == "" || name == "what" && x == "outside" // of undeclaredTarget: the default
	case json.Number:
		// Absent, these are unknown and not 0.
		return x == "0" && name != "offset" && name != "afterContinue" && name != "constant" &&
			name != "integer"
	case []any:
		return len(x) == 0
	case map[string]any:
		for name, y := range x {
			if !saysNothing(name, y) {
				return false
			}
		}
		return true
	}
	return false
}

// Every member of every object, and every word, is in some description of the test data. So a name
// of the format cannot change, or be left out while reading, without a test that fails.
func TestEveryMemberOccurs(t *testing.T) {
	members := make(map[reflect.Type]map[string]bool)
	spelled := make(map[reflect.Type]map[uint64]bool)
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if words[v.Type()] != nil {
			if spelled[v.Type()] == nil {
				spelled[v.Type()] = make(map[uint64]bool)
			}
			spelled[v.Type()][v.Uint()] = true
			return
		}
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				walk(it.Value())
			}
		case reflect.Struct:
			if members[v.Type()] == nil {
				members[v.Type()] = make(map[string]bool)
			}
			for i := range v.NumField() {
				if name := memberName(v.Type().Field(i).Name); !isEmpty(v.Field(i)) {
					members[v.Type()][name] = true
				}
				walk(v.Field(i))
			}
		}
	}
	for _, name := range descriptions(t) {
		if refusal(t, name) != "" {
			continue
		}
		d, err := ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		walk(reflect.ValueOf(d))
	}
	for typ, s := range shapes {
		if members[typ] == nil {
			t.Errorf("no description has a %v", typ)
			continue
		}
		for _, f := range s.fields {
			if zeroOnly := words[typ.Field(f.index).Type] != nil; !zeroOnly && !members[typ][f.name] {
				t.Errorf("no description gives '%s' of a %v", f.name, typ)
			}
		}
	}
	for typ, spellings := range words {
		for i, s := range spellings {
			if s != "" && !spelled[typ][uint64(i)] {
				t.Errorf("no description has the word %q of a %v", s, typ)
			}
		}
	}
}

// Every operation of ir can be read and written, and every type of an order of operations as well.
func TestEveryOperationHasAFormat(t *testing.T) {
	for _, op := range ir.Ops() {
		typ, ok := operationTypes[op.String()]
		if !ok {
			t.Errorf("the operation %v has no entry", op)
		} else if got := reflect.New(typ).Elem().Interface().(ir.Operation).Op(); got != op {
			t.Errorf("the entry of %v is one of %v", op, got)
		}
	}
	if len(operations) != len(ir.Ops()) {
		t.Errorf("%d entries for %d operations", len(operations), len(ir.Ops()))
	}
}

func TestRefused(t *testing.T) {
	body := func(s string) string {
		return `{"schemaVersion":0,"functions":[{"name":"f","line":1,"body":[` + s + `]}]}`
	}
	effects := func(s string) string {
		return `{"schemaVersion":0,"functions":[],"effects":{` + s + `}}`
	}
	const input = `"inputs":[{"path":"a","sha1":"2fd4e1c67a2d28fced849ee1bb76e7391b93eb12"}]`
	order := func(s string) string {
		return effects(input + `,"functions":[{"symbol":"f","name":"f","file":"a","first":1,"last":2,` +
			`"order":{"parameters":[],"body":` + s + `}}]`)
	}
	nested := func(depth int) string {
		return strings.Repeat("[", depth) + strings.Repeat("]", depth)
	}
	for _, c := range []struct{ name, input, want string }{
		{"empty", ``, "not valid JSON"},
		{"cut off", `{"schemaVersion":0,`, "not valid JSON"},
		{"more than one value", `{"schemaVersion":0,"functions":[]} {}`, "not valid JSON"},
		{"trailing comma", `{"schemaVersion":0,"functions":[],}`, "not valid JSON"},
		{"no object", `[]`, "top level: expected an object, found an array"},
		{"no version", `{"functions":[]}`, "missing member 'schemaVersion'"},
		{"version as text", `{"schemaVersion":"0","functions":[]}`, "'schemaVersion' must be an integer"},
		{"other case", `{"schemaVersion":0,"Functions":[]}`, "unknown member 'Functions'"},
		{"member twice", `{"schemaVersion":0,"functions":[],"functions":[]}`, "'functions' is given twice"},
		{"member twice, escaped", `{"schemaVersion":0,"functions":[],"\u0066unctions":[]}`, "given twice"},
		{"member twice of many", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"i":1,"j":1,"k":1,"l":1,"m":1,` +
			`"n":1,"o":1,"p":1,"q":1,"r":1,"s":1,"t":1,"a":1}`, "'a' is given twice"},
		{"invalid UTF-8", "{\"schemaVersion\":0,\"language\":\"\xff\",\"functions\":[]}", "not valid UTF-8"},
		{"high surrogate alone", `{"schemaVersion":0,"language":"\ud800x","functions":[]}`, "surrogate"},
		{"high surrogate at the end", `{"schemaVersion":0,"language":"\ud800","functions":[]}`, "surrogate"},
		{"low surrogate alone", `{"schemaVersion":0,"language":"\udc00","functions":[]}`, "surrogate"},
		{"too deep", nested(maxDepth + 1), "deeper than the limit of 5000"},
		{"as deep as allowed", nested(maxDepth), "expected an object"},
		{"null for a member", `{"schemaVersion":0,"functions":null}`, "'functions' must be an array, found null"},
		{"fraction", body(`{"op":"break","line":1.0}`), "'line' must be an integer, found a number"},
		{"exponent", body(`{"op":"break","line":1e2}`), "'line' must be an integer"},
		{"line out of range", body(`{"op":"break","line":4294967297}`), "'4294967297' is out of range"},
		{"number out of range", body(`{"op":"atLeast","line":1,"value":"i","limit":9223372036854775808}`), "out of range"},
		{"empty name", body(`{"op":"use","line":1,"var":""}`), "'var' must not be empty"},
		{"variable without an id", body(`{"op":"use","line":1,"var":{"name":"p"}}`), "missing member 'id'"},
		{"id without tokens", body(`{"op":"use","line":1,"var":{"id":[]}}`), "must not be empty"},
		{"token with a separator", body(`{"op":"use","line":1,"var":{"id":["a\u001fb"]}}`), "must not hold"},
		{"identified and not", body(`{"op":"assigned","line":1,"var":{"id":"x","unidentified":true}}`), "marked 'unidentified'"},
		{"statement without op", body(`{"line":1}`), "body[0]: missing member 'op'"},
		{"call in a count body", `{"schemaVersion":0,"functions":[{"name":"f","line":1,"body":[],"countBody":[` +
			`{"op":"call","line":2,"callee":"g","arguments":[]}]}]}`, "countBody[0] (call)"},
		{"both forms of parameters", `{"schemaVersion":0,"functions":[{"name":"f","line":1,"body":[],` +
			`"params":[],"parameters":[]}]}`, "not both"},
		{"parameter without a name", `{"schemaVersion":0,"functions":[{"name":"f","line":1,"body":[],` +
			`"params":[{"contract":"frees"}]}]}`, "missing member 'var'"},
		{"parameter twice", `{"schemaVersion":0,"functions":[{"name":"f","line":1,"body":[],"params":[` +
			`{"index":0,"contract":"none"},{"index":0,"contract":"none"}]}]}`, "parameter 0 is given twice"},
		{"nothing releases it", `{"schemaVersion":0,"functions":[],"resources":[{"name":"r","free":[]}]}`, "at least one release"},
		{"resource twice", `{"schemaVersion":0,"functions":[],"resources":[{"name":"r","free":["f"]},` +
			`{"name":"r","free":["f"]}]}`, "declared twice"},
		{"header of another version", `{"schemaVersion":0,"functions":[],"headers":[{"schemaVersion":1,` +
			`"functions":[]}]}`, "headers[0]: schemaVersion 1"},
		{"defect in a header", `{"schemaVersion":0,"functions":[],"headers":[{"schemaVersion":0,"functions":[` +
			`{"name":"f","line":1,"body":[{"op":"break","line":2}]}]}]}`, "no loop or switch encloses"},
		{"gap in a record", body(`{"op":"refer","line":1,"var":"r","into":[{"root":"v","name":"v"}]}`), "'name' is given without 'steps'"},
		{"line that is no number", body(`{"op":"mayJump","line":1,"callee":"j","landings":[{"id":"1","line":"x"}]}`), "written as a string"},
		{"no inputs", effects(`"inputs":[],"functions":[]`), "at least one file"},
		{"bad digest", effects(`"inputs":[{"path":"a","sha1":"12"}],"functions":[]`), "40 hexadecimal digits"},
		{"order: unknown kind", order(`{"kind":"jump","line":1}`), "unknown kind 'jump'"},
		{"order: other member", order(`{"kind":"break","line":1,"x":1}`), "unknown member 'x'"},
		{"order: break outside", order(`{"kind":"break","line":1}`), "no loop encloses it"},
		{"order: null pointer value", order(`{"kind":"pointerValue","line":1,"value":null}`), "expected an object, found null"},
		{"order: null constant", order(`{"kind":"pointerValue","line":1,"value":{"kind":"value","constant":null}}`), "'constant' must be an integer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(c.input))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got the error %v, want one with %q", err, c.want)
			}
		})
	}
}

func TestSizeLimit(t *testing.T) {
	const small = `{"schemaVersion":0,"functions":[]}`
	if _, err := read(strings.NewReader(small), int64(len(small))); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	_, err := read(strings.NewReader(small), int64(len(small))-1)
	if err == nil || !strings.Contains(err.Error(), "limit of 33 bytes") {
		t.Errorf("above the limit: got %v", err)
	}
}

// A message stays short, however deep the place it names and however long the names are.
func TestMessageLength(t *testing.T) {
	const depth = 1000
	open := strings.Repeat(`{"op":"if","line":1,"then":[`, depth)
	input := `{"schemaVersion":0,"functions":[{"name":"` + strings.Repeat("é", 10000) + `","line":1,"body":[` +
		open + `{"op":"break","line":1}` + strings.Repeat(`]}`, depth) + `]}]}`
	_, err := Read(strings.NewReader(input))
	if err == nil || len(err.Error()) > 1000 || !strings.Contains(err.Error(), "no loop or switch") {
		t.Errorf("got %v", err)
	}
}

func TestWriteRefuses(t *testing.T) {
	body := func(do ir.Operation) *ir.Description {
		return &ir.Description{Functions: []ir.Function{{Name: "f", Body: []ir.Stmt{{Line: 1, Do: do}}}}}
	}
	for name, d := range map[string]*ir.Description{
		"no operation":     body(nil),
		"no variable":      body(ir.Use{}),
		"no such event":    body(ir.Count{}),
		"unknown word":     body(ir.PointerUse{Pointer: ir.Var{Name: "p", ID: "p"}, How: 9}),
		"stray break":      body(ir.Break{}),
		"invalid UTF-8":    body(ir.Unsupported{What: "\xff"}),
		"unnamed function": {Functions: []ir.Function{{}}},
	} {
		var b bytes.Buffer
		if err := Write(&b, d); err == nil || b.Len() > 0 {
			t.Errorf("%s: got the error %v and %d bytes", name, err, b.Len())
		}
	}
}

// Whatever is read, nothing panics, and what is accepted can be written and read again.
func FuzzRead(f *testing.F) {
	for _, name := range descriptions(f) {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Read(bytes.NewReader(data))
		if err != nil {
			return
		}
		first := write(t, d)
		again, err := Read(bytes.NewReader(first))
		if err != nil {
			t.Fatalf("what was written is refused: %v\n%s", err, first)
		}
		if second := write(t, again); !bytes.Equal(first, second) {
			t.Errorf("written a second time, the description differs:\n%s\n%s", first, second)
		}
	})
}
