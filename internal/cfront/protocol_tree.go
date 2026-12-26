package cfront

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// The ordered tree of a function that the protocol checks of `--safety` walk: which nodes there
// are and which members each has. The C front end's trees are reduced to these members, and a
// tree read from an interchange description has to consist of exactly them, so the checks never
// meet a node of a shape they do not know.
type part int

const (
	ptNode part = iota
	ptNodes
	// a statement node / an array of them
	ptPointer
	ptPointers
	// a pointer expression / an array of them
	ptValue
	ptValues
	// a value expression / an array of them
	ptText
	ptInt
	ptCount
	ptBool
	ptIntOrNull
	ptOffsets
	ptCondition
	ptTruth
	ptMode
	ptPermission
	ptComparison
)

var partNames = []string{"ptNode", "ptNodes", "ptPointer", "ptPointers", "ptValue", "ptValues", "ptText", "ptInt", "ptCount", "ptBool", "ptIntOrNull", "ptOffsets", "ptCondition", "ptTruth", "ptMode", "ptPermission", "ptComparison"}

func (x part) String() string { return partNames[x] }

var statements = []shape{shape{"sequence", []tNamePart{tNamePart{"children", ptNodes}}, []tNamePart{}}, shape{"scope", []tNamePart{tNamePart{"children", ptNodes}}, []tNamePart{}}, shape{"declare", []tNamePart{tNamePart{"symbol", ptText}, tNamePart{"pointer", ptBool}, tNamePart{"storagePermission", ptPermission}, tNamePart{"storageAlignment", ptCount}, tNamePart{"storageBytes", ptCount}, tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"call", []tNamePart{tNamePart{"symbol", ptText}, tNamePart{"site", ptInt}, tNamePart{"void", ptBool}, tNamePart{"returnsInt", ptBool}, tNamePart{"returnsPointer", ptBool}, tNamePart{"arguments", ptPointers}, tNamePart{"argumentValues", ptValues}}, []tNamePart{tNamePart{"pointerResultUsed", ptBool}}}, shape{"memory", []tNamePart{tNamePart{"value", ptPointer}, tNamePart{"mode", ptMode}, tNamePart{"optional", ptBool}, tNamePart{"accessBytes", ptCount}, tNamePart{"accessAlignment", ptCount}}, []tNamePart{}}, shape{"mmio", []tNamePart{tNamePart{"mode", ptMode}, tNamePart{"address", ptInt}, tNamePart{"width", ptCount}, tNamePart{"operation", ptText}, tNamePart{"value", ptIntOrNull}}, []tNamePart{}}, shape{"pointerStore", []tNamePart{tNamePart{"symbol", ptText}, tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"pointerValue", []tNamePart{tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"pointerFormation", []tNamePart{tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"pointerResult", []tNamePart{tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"pointerDifference", []tNamePart{tNamePart{"left", ptPointer}, tNamePart{"right", ptPointer}}, []tNamePart{}}, shape{"pointerComparison", []tNamePart{tNamePart{"operator", ptComparison}, tNamePart{"left", ptPointer}, tNamePart{"right", ptPointer}}, []tNamePart{}}, shape{"scalarStore", []tNamePart{tNamePart{"symbol", ptText}, tNamePart{"value", ptValue}}, []tNamePart{tNamePart{"initialization", ptBool}}}, shape{"scalarResult", []tNamePart{tNamePart{"value", ptValue}}, []tNamePart{}}, shape{"if", []tNamePart{tNamePart{"condition", ptCondition}, tNamePart{"then", ptNode}, tNamePart{"else", ptNode}}, []tNamePart{tNamePart{"conditionValue", ptValue}}}, shape{"while", []tNamePart{tNamePart{"condition", ptCondition}, tNamePart{"conditionReads", ptNodes}, tNamePart{"body", ptNode}}, []tNamePart{tNamePart{"conditionValue", ptValue}, tNamePart{"increment", ptNode}}}, shape{"doWhile", []tNamePart{tNamePart{"condition", ptCondition}, tNamePart{"conditionReads", ptNodes}, tNamePart{"body", ptNode}}, []tNamePart{tNamePart{"conditionValue", ptValue}}}, shape{"return", []tNamePart{}, []tNamePart{tNamePart{"value", ptValue}, tNamePart{"pointerReturn", ptPointer}}}, shape{"break", []tNamePart{}, []tNamePart{}}, shape{"continue", []tNamePart{}, []tNamePart{}}, shape{"unknown", []tNamePart{}, []tNamePart{tNamePart{"reason", ptText}}}}

var pointers = []shape{shape{"address", []tNamePart{tNamePart{"symbol", ptText}}, []tNamePart{tNamePart{"offsets", ptOffsets}}}, shape{"pointer", []tNamePart{tNamePart{"symbol", ptText}}, []tNamePart{tNamePart{"offsets", ptOffsets}}}, shape{"lastPointer", []tNamePart{}, []tNamePart{tNamePart{"offsets", ptOffsets}}}, shape{"null", []tNamePart{}, []tNamePart{}}, shape{"value", []tNamePart{}, []tNamePart{tNamePart{"constant", ptInt}}}, shape{"unknown", []tNamePart{}, []tNamePart{}}}

var values = []shape{shape{"constant", []tNamePart{tNamePart{"value", ptTruth}}, []tNamePart{}}, shape{"variable", []tNamePart{tNamePart{"symbol", ptText}}, []tNamePart{}}, shape{"pointerTruth", []tNamePart{tNamePart{"value", ptPointer}}, []tNamePart{}}, shape{"lastCall", []tNamePart{}, []tNamePart{}}, shape{"choice", []tNamePart{tNamePart{"condition", ptValue}, tNamePart{"then", ptValue}, tNamePart{"else", ptValue}}, []tNamePart{}}, shape{"not", []tNamePart{tNamePart{"value", ptValue}}, []tNamePart{}}, shape{"==", []tNamePart{tNamePart{"left", ptValue}, tNamePart{"right", ptValue}}, []tNamePart{}}, shape{"!=", []tNamePart{tNamePart{"left", ptValue}, tNamePart{"right", ptValue}}, []tNamePart{}}, shape{"&&", []tNamePart{tNamePart{"left", ptValue}, tNamePart{"right", ptValue}}, []tNamePart{}}, shape{"||", []tNamePart{tNamePart{"left", ptValue}, tNamePart{"right", ptValue}}, []tNamePart{}}, shape{"unknown", []tNamePart{}, []tNamePart{}}}

var parameterKinds = []string{"int", "scalar", "pointer", "other"}

var permissions = []string{"writable", "readonly", "unknown"}

func fail(where string, msg string) {
	panic(&treeError{msg: where + ": " + msg})
}

func shapeOf(table []shape, n *jsonNode, where string) shape {
	if n == nil || n.kind() != JObject {
		fail(where, "expected an object")
	}
	kind := n.at("kind")
	if kind == nil || kind.kind() != JString {
		fail(where, "missing member 'kind'")
	}
	for _, s := range table {
		if s.kind == kind.getStr() {
			return s
		}
	}
	fail(where, "unknown kind '"+kind.getStr()+"'")
	panic("unreachable")
}

func word(n *jsonNode, where string, allowed []string) {
	if n.kind() != JString || !slices.Contains(allowed, n.getStr()) {
		fail(where, "must be one of \""+strings.Join(allowed, "\", \"")+"\"")
	}
}

func checkPart(n *jsonNode, part_ part, where string, inLoop bool) {
	each := func(table []shape) {

		if n.kind() != JArray {
			fail(where, "must be an array")
		}
		for i, e := range n.items {
			check(e, table, where+"["+strconv.Itoa(i)+"]", inLoop)
		}
	}
	switch part_ {
	case ptNode:
		check(n, statements, where, inLoop)
	case ptNodes:
		each(statements)
	case ptPointer:
		check(n, pointers, where, inLoop)
	case ptPointers:
		each(pointers)
	case ptValue:
		check(n, values, where, inLoop)
	case ptValues:
		each(values)
	case ptText:
		if n.kind() != JString {
			fail(where, "must be a string")
		}
	case ptInt:
		if n.kind() != JInt {
			fail(where, "must be an integer")
		}
	case ptCount:
		if n.kind() != JInt || n.getBiggestInt() < 0 {
			fail(where, "must be an integer, not negative")
		}
	case ptBool:
		if n.kind() != JBool {
			fail(where, "must be true or false")
		}
	case ptIntOrNull:
		if !slices.Contains([]jsonNodeKind{JInt, JNull}, n.kind()) {
			fail(where, "must be an integer or null")
		}
	case ptOffsets:
		if n.kind() != JArray {
			fail(where, "must be an array of integers and nulls")
		}
		for _, e := range n.items {
			if !slices.Contains([]jsonNodeKind{JInt, JNull}, e.kind()) {
				fail(where, "must be an array of integers and nulls")
			}
		}
	case ptCondition:
		word(n, where, []string{"true", "false", "unknown"})
	case ptTruth:
		word(n, where, []string{"zero", "nonzero"})
	case ptMode:
		word(n, where, []string{"read", "write", "update"})
	case ptPermission:
		word(n, where, permissions)
	case ptComparison:
		word(n, where, []string{"==", "!=", "<", ">", "<=", ">="})
	}
}

func check(n *jsonNode, table []shape, where string, inLoop bool) {
	shape_ := shapeOf(table, n, where)
	at := where + " (" + shape_.kind + ")"
	isStatement := reflect.DeepEqual(table, statements)
	for _, key := range n.names {
		known := key == "kind" || key == "line" && isStatement
		for _, m := range slices.Concat(shape_.required, shape_.optional) {
			if m.name == key {
				known = true
			}
		}
		if !known {
			fail(at, "unknown member '"+key+"'")
		}
	}
	if isStatement {
		if !n.has("line") {
			fail(at, "missing member 'line'")
		}
		checkPart(n.at("line"), ptInt, at+".line", inLoop)
		if slices.Contains([]string{"break", "continue"}, shape_.kind) && !inLoop {
			fail(at, "no loop encloses it")
		}
	}
	for _, m := range shape_.required {
		if !n.has(m.name) {
			fail(at, "missing member '"+m.name+"'")
		}
	}
	for _, m := range slices.Concat(shape_.required, shape_.optional) {
		if n.has(m.name) {
			var t1_ bool
			if slices.Contains([]string{"while", "doWhile"}, shape_.kind) {
				t1_ = m.name == "body"
			} else {
				t1_ = inLoop
			}
			checkPart(n.at(m.name), m.part, at+"."+m.name, t1_)
		}
	}
	if shape_.kind == "call" && n.at("arguments").size() != n.at("argumentValues").size() {
		fail(at, "'arguments' and 'argumentValues' must have the same length")
	}
}

// `n` with the members its kind has, and no others.
func reduced(n *jsonNode, table []shape) (result *jsonNode) {
	var shape_ shape
	for _, s := range table {
		if s.kind == n.at("kind").getStr() {
			shape_ = cloneShape(s)
		}
	}
	// `checkTree` reports it
	if len(shape_.kind) == 0 {
		return n
	}
	result = jsonObject("kind", jsonOf(shape_.kind))
	if reflect.DeepEqual(table, statements) && n.has("line") {
		result.set("line", n.at("line"))
	}
	for _, m := range slices.Concat(shape_.required, shape_.optional) {
		if !n.has(m.name) {
			continue
		}
		x := n.at(m.name)
		all := func(table []shape) (result *jsonNode) {

			result = newJArray()
			for _, e := range x.items {
				result.add(reduced(e, table))
			}
			return result
		}
		var t1_ *jsonNode
		switch m.part {
		case ptNode:
			t1_ = reduced(x, statements)
		case ptNodes:
			t1_ = all(statements)
		case ptPointer:
			t1_ = reduced(x, pointers)
		case ptPointers:
			t1_ = all(pointers)
		case ptValue:
			t1_ = reduced(x, values)
		case ptValues:
			t1_ = all(values)
		default:
			t1_ = x
		}
		result.set(m.name, t1_)
	}
	return result
}

func reducedTree(tree *jsonNode) (result *jsonNode) {
	result = tree
	result.set("body", reduced(tree.at("body"), statements))
	return result
}

// The tree as a description holds it: each parameter one object.
func treeNode(tree *jsonNode) (result *jsonNode) {
	result = jsonObject("parameters", newJArray(), "body", tree.at("body"))
	for i := range tree.at("parameters").size() {
		result.at("parameters").add(jsonObject("symbol", tree.at("parameters").item(i), "kind", tree.at("parameterKinds").item(i), "permission", tree.at("parameterPermissions").item(i), "alignment", tree.at("parameterAlignments").item(i), "bytes", tree.at("parameterBytes").item(i)))
	}
	for _, name := range []string{"returnsInt", "returnsPointer"} {
		if tree.at(name).getBool() {
			result.set(name, jsonOf(true))
		}
	}
	return result
}

// ... and back, with every node checked. Raises `TreeError`.
func readTree(n *jsonNode, where string) (result *jsonNode) {
	if n.kind() != JObject {
		fail(where, "expected an object")
	}
	for _, key := range n.names {
		if !(key == "parameters" || key == "body" || key == "returnsInt" || key == "returnsPointer") {
			fail(where, "unknown member '"+key+"'")
		}
	}
	for _, key := range []string{"parameters", "body"} {
		if !n.has(key) {
			fail(where, "missing member '"+key+"'")
		}
	}
	result = jsonObject("parameters", newJArray(), "parameterKinds", newJArray(), "parameterBytes", newJArray(), "parameterAlignments", newJArray(), "parameterPermissions", newJArray(), "returnsInt", jsonOf(false), "returnsPointer", jsonOf(false), "body", n.at("body"))
	for _, name := range []string{"returnsInt", "returnsPointer"} {
		if n.has(name) {
			checkPart(n.at(name), ptBool, where+"."+name, false)
			result.set(name, n.at(name))
		}
	}
	if n.at("parameters").kind() != JArray {
		fail(where, "'parameters' must be an array")
	}
	for i, p := range n.at("parameters").items {
		at := where + ".parameters[" + strconv.Itoa(i) + "]"
		if p.kind() != JObject {
			fail(at, "expected an object")
		}
		for _, el1_ := range []tF0F1F2{tF0F1F2{"symbol", "parameters", ptText}, tF0F1F2{"permission", "parameterPermissions", ptPermission}, tF0F1F2{"alignment", "parameterAlignments", ptCount}, tF0F1F2{"bytes", "parameterBytes", ptCount}} {
			name := el1_.f0
			into := el1_.f1
			part_ := el1_.f2
			if !p.has(name) {
				fail(at, "missing member '"+name+"'")
			}
			checkPart(p.at(name), part_, at+"."+name, false)
			result.at(into).add(p.at(name))
		}
		if !p.has("kind") {
			fail(at, "missing member 'kind'")
		}
		word(p.at("kind"), at+".kind", parameterKinds)
		result.at("parameterKinds").add(p.at("kind"))
		if p.size() != 5 {
			fail(at, "unknown member")
		}
	}
	check(n.at("body"), statements, where+".body", false)
	return result
}

// Every kind of node and its members, for comparing the document with them.
func treeShapes() (result []tTableKindMembers) {
	for _, el1_ := range []tF0F12{tF0F12{"statement", cloneSshape(statements)}, tF0F12{"pointer", cloneSshape(pointers)}, tF0F12{"value", cloneSshape(values)}} {
		name := el1_.f0
		table := el1_.f1
		for _, s := range table {
			var members []string
			for _, m := range slices.Concat(s.required, s.optional) {
				members = append(members, m.name)
			}
			result = append(result, tTableKindMembers{name, s.kind, slices.Clone(members)})
		}
	}
	return result
}
