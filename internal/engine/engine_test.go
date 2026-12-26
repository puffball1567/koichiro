package engine

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
)

// fill gives v, and everything in it, a value that is not zero.
func fill(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(t, key)
		fill(t, value)
		v.SetMapIndex(key, value)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 4))
		fill(t, v.Index(0))
	case reflect.Struct:
		for i := range v.NumField() {
			fill(t, settable(v.Field(i)))
		}
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int:
		v.SetInt(1)
	case reflect.Uint8:
		v.SetUint(1)
	default:
		t.Fatalf("a field of kind %s: say here how it is copied", v.Kind())
	}
}

func settable(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem()
}

// change alters every map and slice a path writes to in place.
func change(v reflect.Value) {
	switch v.Kind() {
	case reflect.Map:
		v.Clear()
	case reflect.Slice:
		v.Index(0).SetZero()
	case reflect.Struct:
		for i := range v.NumField() {
			change(settable(v.Field(i)))
		}
	}
}

func testClone[T any](t *testing.T, clone func(T) T) {
	var original T
	fill(t, reflect.ValueOf(&original).Elem())
	before := fmt.Sprintf("%#v", original)
	c := clone(original)
	if got := fmt.Sprintf("%#v", c); got != before {
		t.Fatalf("the clone differs:\n%s\n%s", got, before)
	}
	change(reflect.ValueOf(&c).Elem())
	if got := fmt.Sprintf("%#v", original); got != before {
		t.Errorf("a change of the clone shows in the original:\n%s\n%s", got, before)
	}
}

// What one path learns must not show on another.
func TestClone(t *testing.T) {
	t.Run("path", func(t *testing.T) { testClone(t, pathState.clone) })
	t.Run("world", func(t *testing.T) { testClone(t, world.clone) })
}

// Nested lists of a world are copied one by one, as they are extended in place.
func TestCloneNested(t *testing.T) {
	w := newWorld()
	w.tryFrames = [][]deposit{make([]deposit, 0, 4)}
	w.pendingLabels["x"] = make([]pathState, 0, 4)
	c := w.clone()
	c.tryFrames[0] = append(c.tryFrames[0], deposit{ty: "clone"})
	c.pendingLabels["x"] = append(c.pendingLabels["x"], pathState{})
	if len(w.tryFrames[0]) != 0 || len(w.pendingLabels["x"]) != 0 {
		t.Error("a change of the clone shows in the original")
	}
}

// The descriptions in testdata/format hold every operation. Each has to be known to the checks: one
// that is not stops the analysis.
func TestEveryOperationIsKnown(t *testing.T) {
	var functions []ir.Function
	for _, name := range []string{"every_member", "comments_and_calls"} {
		d, err := koir.ReadFile("../../testdata/format/" + name + ".koir.json")
		if err != nil {
			t.Fatal(err)
		}
		functions = append(functions, d.Functions...)
	}
	seen := map[ir.Op]bool{}
	var walk func([]ir.Stmt)
	walk = func(list []ir.Stmt) {
		for _, s := range list {
			seen[s.Do.Op()] = true
			switch x := s.Do.(type) {
			case ir.If:
				walk(x.Then)
				walk(x.Else)
			case ir.Loop:
				walk(x.Body)
				walk(x.Step)
			case ir.Switch:
				for _, c := range x.Cases {
					walk(c)
				}
			case ir.Try:
				walk(x.Body)
				for _, h := range x.Handlers {
					walk(h.Body)
				}
			case ir.Break, ir.Continue, ir.Call, ir.Label:
			default:
				one := &ir.Description{Functions: []ir.Function{{Name: "f", Line: 1, Body: []ir.Stmt{s}, CountBody: []ir.Stmt{s}}},
					Adopted: true, Checks: ir.Checks{Bounds: ir.Selection{All: true}, Locks: ir.Selection{All: true},
						Initialisation: ir.Selection{All: true}, Unions: ir.Selection{All: true}, References: ir.Selection{All: true}}}
				if a, ok := x.(ir.Alloc); ok && !a.Undeclared {
					one.Resources = []ir.Resource{{Name: a.Resource, Free: []string{"free"}}}
				}
				if run := Analyze([]Input{{Path: "one", Description: one}}); run.Files[0].Err != nil {
					t.Errorf("%s: %v", x.Op(), run.Files[0].Err)
				}
			}
		}
	}
	for _, f := range functions {
		walk(f.Body)
		walk(f.CountBody)
	}
	for _, op := range ir.Ops() {
		if !seen[op] {
			t.Errorf("%s is not in the description", op)
		}
	}
}

// The same description draws the same findings in the same order every time.
func TestDeterministic(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*/*.koir.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no descriptions (%v)", err)
	}
	for _, file := range files {
		d, err := koir.ReadFile(file)
		if err != nil {
			continue // refused, which the tests of koir are about
		}
		first := ""
		for i := range 10 {
			f := Analyze([]Input{{Path: file, Description: d}}).Files[0]
			got := fmt.Sprint(f.Findings, f.Err)
			if i == 0 {
				first = got
			} else if got != first {
				t.Errorf("%s: run %d differs:\n%s\n%s", file, i, got, first)
				break
			}
		}
	}
}
