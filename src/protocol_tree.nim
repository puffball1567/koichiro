## The ordered tree of a function that the protocol checks of `--safety` walk: which nodes there
## are and which members each has. The C front end's trees are reduced to these members, and a
## tree read from an interchange description has to consist of exactly them, so the checks never
## meet a node of a shape they do not know.

import std/[json, strutils]

type
  Part = enum
    ptNode, ptNodes         ## a statement node / an array of them
    ptPointer, ptPointers   ## a pointer expression / an array of them
    ptValue, ptValues       ## a value expression / an array of them
    ptText, ptInt, ptCount, ptBool
    ptIntOrNull, ptOffsets
    ptCondition, ptTruth, ptMode, ptPermission, ptComparison
  Shape = tuple[kind: string, required, optional: seq[tuple[name: string, part: Part]]]

const
  statements: seq[Shape] = @[
    ("sequence", @[("children", ptNodes)], @[]),
    ("scope", @[("children", ptNodes)], @[]),
    ("declare", @[("symbol", ptText), ("pointer", ptBool), ("storagePermission", ptPermission),
                  ("storageAlignment", ptCount), ("storageBytes", ptCount),
                  ("value", ptPointer)], @[]),
    ("call", @[("symbol", ptText), ("site", ptInt), ("void", ptBool), ("returnsInt", ptBool),
               ("returnsPointer", ptBool), ("arguments", ptPointers),
               ("argumentValues", ptValues)], @[("pointerResultUsed", ptBool)]),
    ("memory", @[("value", ptPointer), ("mode", ptMode), ("optional", ptBool),
                 ("accessBytes", ptCount), ("accessAlignment", ptCount)], @[]),
    ("mmio", @[("mode", ptMode), ("address", ptInt), ("width", ptCount), ("operation", ptText),
               ("value", ptIntOrNull)], @[]),
    ("pointerStore", @[("symbol", ptText), ("value", ptPointer)], @[]),
    ("pointerValue", @[("value", ptPointer)], @[]),
    ("pointerFormation", @[("value", ptPointer)], @[]),
    ("pointerResult", @[("value", ptPointer)], @[]),
    ("pointerDifference", @[("left", ptPointer), ("right", ptPointer)], @[]),
    ("pointerComparison", @[("operator", ptComparison), ("left", ptPointer),
                            ("right", ptPointer)], @[]),
    ("scalarStore", @[("symbol", ptText), ("value", ptValue)], @[("initialization", ptBool)]),
    ("scalarResult", @[("value", ptValue)], @[]),
    ("if", @[("condition", ptCondition), ("then", ptNode), ("else", ptNode)],
           @[("conditionValue", ptValue)]),
    ("while", @[("condition", ptCondition), ("conditionReads", ptNodes), ("body", ptNode)],
              @[("conditionValue", ptValue), ("increment", ptNode)]),
    ("doWhile", @[("condition", ptCondition), ("conditionReads", ptNodes), ("body", ptNode)],
                @[("conditionValue", ptValue)]),
    ("return", @[], @[("value", ptValue), ("pointerReturn", ptPointer)]),
    ("break", @[], @[]),
    ("continue", @[], @[]),
    ("unknown", @[], @[("reason", ptText)])]
  pointers: seq[Shape] = @[
    ("address", @[("symbol", ptText)], @[("offsets", ptOffsets)]),
    ("pointer", @[("symbol", ptText)], @[("offsets", ptOffsets)]),
    ("lastPointer", @[], @[("offsets", ptOffsets)]),
    ("null", @[], @[]),
    ("value", @[], @[("constant", ptInt)]),
    ("unknown", @[], @[])]
  values: seq[Shape] = @[
    ("constant", @[("value", ptTruth)], @[]),
    ("variable", @[("symbol", ptText)], @[]),
    ("pointerTruth", @[("value", ptPointer)], @[]),
    ("lastCall", @[], @[]),
    ("choice", @[("condition", ptValue), ("then", ptValue), ("else", ptValue)], @[]),
    ("not", @[("value", ptValue)], @[]),
    ("==", @[("left", ptValue), ("right", ptValue)], @[]),
    ("!=", @[("left", ptValue), ("right", ptValue)], @[]),
    ("&&", @[("left", ptValue), ("right", ptValue)], @[]),
    ("||", @[("left", ptValue), ("right", ptValue)], @[]),
    ("unknown", @[], @[])]
  parameterKinds* = ["int", "scalar", "pointer", "other"]
  permissions = ["writable", "readonly", "unknown"]

type TreeError* = object of CatchableError

proc fail(where, msg: string) {.noreturn.} =
  raise newException(TreeError, where & ": " & msg)

proc shapeOf(table: seq[Shape], n: JsonNode, where: string): Shape =
  if n.isNil or n.kind != JObject: fail(where, "expected an object")
  let kind = n.getOrDefault("kind")
  if kind.isNil or kind.kind != JString: fail(where, "missing member 'kind'")
  for s in table:
    if s.kind == kind.getStr: return s
  fail(where, "unknown kind '" & kind.getStr & "'")

proc word(n: JsonNode, where: string, allowed: openArray[string]) =
  if n.kind != JString or n.getStr notin allowed:
    fail(where, "must be one of \"" & allowed.join("\", \"") & "\"")

proc check(n: JsonNode, table: seq[Shape], where: string, inLoop: bool)

proc checkPart(n: JsonNode, part: Part, where: string, inLoop: bool) =
  proc each(table: seq[Shape]) =
    if n.kind != JArray: fail(where, "must be an array")
    for i, e in n.elems: check(e, table, where & "[" & $i & "]", inLoop)
  case part
  of ptNode: check(n, statements, where, inLoop)
  of ptNodes: each(statements)
  of ptPointer: check(n, pointers, where, inLoop)
  of ptPointers: each(pointers)
  of ptValue: check(n, values, where, inLoop)
  of ptValues: each(values)
  of ptText:
    if n.kind != JString: fail(where, "must be a string")
  of ptInt:
    if n.kind != JInt: fail(where, "must be an integer")
  of ptCount:
    if n.kind != JInt or n.getBiggestInt < 0: fail(where, "must be an integer, not negative")
  of ptBool:
    if n.kind != JBool: fail(where, "must be true or false")
  of ptIntOrNull:
    if n.kind notin {JInt, JNull}: fail(where, "must be an integer or null")
  of ptOffsets:
    if n.kind != JArray: fail(where, "must be an array of integers and nulls")
    for e in n.elems:
      if e.kind notin {JInt, JNull}: fail(where, "must be an array of integers and nulls")
  of ptCondition: word(n, where, ["true", "false", "unknown"])
  of ptTruth: word(n, where, ["zero", "nonzero"])
  of ptMode: word(n, where, ["read", "write", "update"])
  of ptPermission: word(n, where, permissions)
  of ptComparison: word(n, where, ["==", "!=", "<", ">", "<=", ">="])

proc check(n: JsonNode, table: seq[Shape], where: string, inLoop: bool) =
  let shape = shapeOf(table, n, where)
  let at = where & " (" & shape.kind & ")"
  let isStatement = table == statements
  for key in n.keys:
    var known = key == "kind" or (key == "line" and isStatement)
    for m in shape.required & shape.optional:
      if m.name == key: known = true
    if not known: fail(at, "unknown member '" & key & "'")
  if isStatement:
    if "line" notin n: fail(at, "missing member 'line'")
    checkPart(n["line"], ptInt, at & ".line", inLoop)
    if shape.kind in ["break", "continue"] and not inLoop: fail(at, "no loop encloses it")
  for m in shape.required:
    if m.name notin n: fail(at, "missing member '" & m.name & "'")
  for m in shape.required & shape.optional:
    if m.name in n:
      checkPart(n[m.name], m.part, at & "." & m.name,
                if shape.kind in ["while", "doWhile"]: m.name == "body" else: inLoop)
  if shape.kind == "call" and n["arguments"].len != n["argumentValues"].len:
    fail(at, "'arguments' and 'argumentValues' must have the same length")

proc reduced(n: JsonNode, table: seq[Shape]): JsonNode =
  ## `n` with the members its kind has, and no others.
  var shape: Shape
  for s in table:
    if s.kind == n["kind"].getStr: shape = s
  if shape.kind.len == 0: return n                  # `checkTree` reports it
  result = %*{"kind": shape.kind}
  if table == statements and "line" in n: result["line"] = n["line"]
  for m in shape.required & shape.optional:
    if m.name notin n: continue
    let x = n[m.name]
    proc all(table: seq[Shape]): JsonNode =
      result = newJArray()
      for e in x.elems: result.add reduced(e, table)
    result[m.name] =
      case m.part
      of ptNode: reduced(x, statements)
      of ptNodes: all(statements)
      of ptPointer: reduced(x, pointers)
      of ptPointers: all(pointers)
      of ptValue: reduced(x, values)
      of ptValues: all(values)
      else: x

proc reducedTree*(tree: JsonNode): JsonNode =
  result = tree
  result["body"] = reduced(tree["body"], statements)

proc treeNode*(tree: JsonNode): JsonNode =
  ## The tree as a description holds it: each parameter one object.
  result = %*{"parameters": [], "body": tree["body"]}
  for i in 0 ..< tree["parameters"].len:
    result["parameters"].add %*{
      "symbol": tree["parameters"][i], "kind": tree["parameterKinds"][i],
      "permission": tree["parameterPermissions"][i],
      "alignment": tree["parameterAlignments"][i], "bytes": tree["parameterBytes"][i]}
  for name in ["returnsInt", "returnsPointer"]:
    if tree[name].getBool: result[name] = %true

proc readTree*(n: JsonNode, where: string): JsonNode =
  ## ... and back, with every node checked. Raises `TreeError`.
  if n.kind != JObject: fail(where, "expected an object")
  for key in n.keys:
    if key notin ["parameters", "body", "returnsInt", "returnsPointer"]:
      fail(where, "unknown member '" & key & "'")
  for key in ["parameters", "body"]:
    if key notin n: fail(where, "missing member '" & key & "'")
  result = %*{"parameters": [], "parameterKinds": [], "parameterBytes": [],
              "parameterAlignments": [], "parameterPermissions": [], "returnsInt": false,
              "returnsPointer": false, "body": n["body"]}
  for name in ["returnsInt", "returnsPointer"]:
    if name in n:
      checkPart(n[name], ptBool, where & "." & name, false)
      result[name] = n[name]
  if n["parameters"].kind != JArray: fail(where, "'parameters' must be an array")
  for i, p in n["parameters"].elems:
    let at = where & ".parameters[" & $i & "]"
    if p.kind != JObject: fail(at, "expected an object")
    for (name, into, part) in [("symbol", "parameters", ptText),
                               ("permission", "parameterPermissions", ptPermission),
                               ("alignment", "parameterAlignments", ptCount),
                               ("bytes", "parameterBytes", ptCount)]:
      if name notin p: fail(at, "missing member '" & name & "'")
      checkPart(p[name], part, at & "." & name, false)
      result[into].add p[name]
    if "kind" notin p: fail(at, "missing member 'kind'")
    word(p["kind"], at & ".kind", parameterKinds)
    result["parameterKinds"].add p["kind"]
    if p.len != 5: fail(at, "unknown member")
  check(n["body"], statements, where & ".body", false)

proc treeShapes*(): seq[tuple[table, kind: string, members: seq[string]]] =
  ## Every kind of node and its members, for comparing the document with them.
  for (name, table) in {"statement": statements, "pointer": pointers, "value": values}:
    for s in table:
      var members: seq[string]
      for m in s.required & s.optional: members.add m.name
      result.add (name, s.kind, members)
