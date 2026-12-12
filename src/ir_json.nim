## The IR interchange format: a JSON description of functions in koichiro's own terms, for front
## ends that are not part of koichiro. A front end for another language translates its checked
## program into this form and koichiro analyses it exactly as it analyses what the C/C++ front
## end lowers — the engine reads only the IR.
##
## The format is EXPERIMENTAL (`schemaVersion` 0) and covers ownership only: allocation, release,
## use, copies, moves, returns, branches and loops, with the `@mem` / `@frees` / `@borrows` /
## `@owns` declarations. It is specified in `docs/ir_interchange.md`.
##
## Reading is strict. A version this reader does not know, a member it does not know, a missing
## member or a value of the wrong type is an error and nothing is analysed: a description
## koichiro only partly understands must not come out as a clean result. What the front end
## could not translate is said in the file with the `unsupported` operation, which the engine
## reports.

import std/[json, tables, sets, strutils]
import ir

type IrFormatError* = object of CatchableError

const irSchemaVersion* = 0

proc isIrFile*(path: string): bool =
  path.toLowerAscii.endsWith(".koir.json")

proc fail(where, msg: string) {.noreturn.} =
  raise newException(IrFormatError, where & ": " & msg)

proc kindName(k: JsonNodeKind): string =
  case k
  of JNull: "null"
  of JBool: "a boolean"
  of JInt: "an integer"
  of JFloat: "a number"
  of JString: "a string"
  of JObject: "an object"
  of JArray: "an array"

proc members(n: JsonNode, where: string, required, optional: openArray[string]) =
  ## `n` is an object with every `required` member and no member outside the two lists.
  if n.kind != JObject: fail(where, "expected an object, found " & kindName(n.kind))
  for key in n.keys:
    if key notin required and key notin optional:
      fail(where, "unknown member '" & key & "'")
  for key in required:
    if key notin n: fail(where, "missing member '" & key & "'")

proc str(n: JsonNode, key, where: string): string =
  if n[key].kind != JString:
    fail(where, "'" & key & "' must be a string, found " & kindName(n[key].kind))
  result = n[key].getStr
  if result.len == 0: fail(where, "'" & key & "' must not be empty")

proc num(n: JsonNode, key, where: string): int =
  if n[key].kind != JInt:
    fail(where, "'" & key & "' must be an integer, found " & kindName(n[key].kind))
  n[key].getInt

proc flag(n: JsonNode, key, where: string): bool =
  if key notin n: return false
  if n[key].kind != JBool:
    fail(where, "'" & key & "' must be true or false, found " & kindName(n[key].kind))
  n[key].getBool

proc list(n: JsonNode, key, where: string): seq[JsonNode] =
  if key notin n: return
  if n[key].kind != JArray:
    fail(where, "'" & key & "' must be an array, found " & kindName(n[key].kind))
  n[key].elems

proc names(n: JsonNode, key, where: string): seq[string] =
  for e in list(n, key, where):
    if e.kind != JString or e.getStr.len == 0:
      fail(where, "'" & key & "' must be an array of non-empty strings")
    result.add e.getStr

type Scope = object
  fn: string                    ## the function being read: variables are its own
  where: string

proc variable(sc: Scope, n: JsonNode, key, where: string): tuple[disp, key: string] =
  ## A variable is a name, or `{ "name": …, "id": … }` where two variables of one function
  ## share a name (shadowing): `name` is what messages show, `id` tells them apart.
  let v = n[key]
  var disp, id: string
  case v.kind
  of JString:
    disp = v.getStr
    id = disp
  of JObject:
    members(v, where & "." & key, ["name", "id"], [])
    disp = str(v, "name", where & "." & key)
    id = str(v, "id", where & "." & key)
  else:
    fail(where, "'" & key & "' must be a variable: a name, or { \"name\", \"id\" }")
  if disp.len == 0: fail(where, "'" & key & "' must not be empty")
  (disp, "ir:" & sc.fn & ":" & id)

proc instr(ik: InstrKind, line: int, a = "", aKey = "", b = "", bKey = ""): Stmt =
  Stmt(line: line, kind: stInstr, ik: ik, a: a, aKey: aKey, b: b, bKey: bKey)

proc body(sc: Scope, prog: Program, nodes: seq[JsonNode], where: string): seq[Stmt]

proc statement(sc: Scope, prog: Program, n: JsonNode, where: string): Stmt =
  if n.kind != JObject: fail(where, "expected an object, found " & kindName(n.kind))
  if "op" notin n: fail(where, "missing member 'op'")
  let op = str(n, "op", where)
  let w = where & " (" & op & ")"
  case op
  of "alloc":
    members(n, w, ["op", "line", "var", "resource"], [])
    let v = sc.variable(n, "var", w)
    let res = str(n, "resource", w)
    if res notin prog.resources:
      fail(w, "resource '" & res & "' is not declared in 'resources'")
    result = instr(ikAlloc, num(n, "line", w), v.disp, v.key, res)
  of "copy":
    members(n, w, ["op", "line", "dst", "src"], [])
    let d = sc.variable(n, "dst", w)
    let s = sc.variable(n, "src", w)
    result = instr(ikCopy, num(n, "line", w), d.disp, d.key, s.disp, s.key)
  of "use":
    members(n, w, ["op", "line", "var"], [])
    let v = sc.variable(n, "var", w)
    result = instr(ikUse, num(n, "line", w), v.disp, v.key)
  of "deref":
    members(n, w, ["op", "line", "var"], [])
    let v = sc.variable(n, "var", w)
    result = instr(ikDeref, num(n, "line", w), v.disp, v.key)
  of "free":
    members(n, w, ["op", "line", "var"], ["by"])
    let v = sc.variable(n, "var", w)
    result = instr(ikFree, num(n, "line", w), v.disp, v.key,
                   (if "by" in n: str(n, "by", w) else: ""))
  of "move":
    members(n, w, ["op", "line", "var"], [])
    let v = sc.variable(n, "var", w)
    result = instr(ikMove, num(n, "line", w), v.disp, v.key)
  of "return":
    members(n, w, ["op", "line"], ["var"])
    if "var" in n:
      let v = sc.variable(n, "var", w)
      result = instr(ikReturn, num(n, "line", w), v.disp, v.key)
    else:
      result = instr(ikReturn, num(n, "line", w))
  of "unsupported":
    members(n, w, ["op", "line", "what"], [])
    result = instr(ikUnsupportedConstruct, num(n, "line", w), str(n, "what", w))
  of "if":
    members(n, w, ["op", "line"], ["then", "else", "nullTest"])
    result = Stmt(line: num(n, "line", w), kind: stIf)
    result.thenBody = sc.body(prog, list(n, "then", w), w & ".then")
    result.elseBody = sc.body(prog, list(n, "else", w), w & ".else")
    if "nullTest" in n:
      let t = n["nullTest"]
      members(t, w & ".nullTest", ["var", "nonNullIn"], [])
      let v = sc.variable(t, "var", w & ".nullTest")
      let side = str(t, "nonNullIn", w & ".nullTest")
      if side notin ["then", "else"]:
        fail(w & ".nullTest", "'nonNullIn' must be \"then\" or \"else\"")
      result.condKey = v.key
      result.condDisp = v.disp
      result.condThenNonNull = side == "then"
  of "loop":
    members(n, w, ["op", "line", "body"], ["atLeastOnce"])
    result = Stmt(line: num(n, "line", w), kind: stLoop)
    result.loopBody = sc.body(prog, list(n, "body", w), w & ".body")
    result.doWhile = flag(n, "atLeastOnce", w)
    result.headerAt = result.loopBody.len     # no statements of the loop's own after the body
  else:
    fail(where, "unknown operation '" & op & "'")

proc body(sc: Scope, prog: Program, nodes: seq[JsonNode], where: string): seq[Stmt] =
  for i, n in nodes:
    result.add sc.statement(prog, n, where & "[" & $i & "]")

proc parseIr*(text, path: string): Program =
  ## The program an interchange file describes. `path` is the file's own path, the source file
  ## when the description names none.
  const top = "top level"
  var root: JsonNode
  try: root = parseJson(text)
  except JsonParsingError as e: fail(top, "not valid JSON: " & e.msg)
  except ValueError as e: fail(top, "not valid JSON: " & e.msg)
  if root.kind != JObject: fail(top, "expected an object at the top level")
  if "schemaVersion" notin root: fail(top, "missing member 'schemaVersion'")
  let version = num(root, "schemaVersion", top)
  if version != irSchemaVersion:
    fail(top, "schemaVersion " & $version & " is not supported (this koichiro reads " &
               $irSchemaVersion & ")")
  members(root, top, ["schemaVersion", "functions"],
          ["language", "file", "adopted", "resources", "imports"])
  if "language" in root: discard str(root, "language", top)
  let source = (if "file" in root: str(root, "file", top) else: path)

  result.described = true
  result.resources = initTable[string, Resource]()
  for i, r in list(root, "resources", top):
    let w = "resources[" & $i & "]"
    members(r, w, ["name", "free"], ["alloc", "line", "owner", "size"])
    var res = Resource(name: str(r, "name", w))
    if res.name in result.resources: fail(w, "resource '" & res.name & "' is declared twice")
    res.freeIds = names(r, "free", w)
    if res.freeIds.len == 0: fail(w, "'free' must name at least one release")
    res.freeId = res.freeIds[0]
    res.allocIds = names(r, "alloc", w)
    if "line" in r: res.declLine = num(r, "line", w)
    if "owner" in r: res.ownerId = str(r, "owner", w)
    if "size" in r: res.sizeId = str(r, "size", w)
    result.resources[res.name] = res

  for i, m in list(root, "imports", top):
    let w = "imports[" & $i & "]"
    members(m, w, ["name", "line"], ["params", "ownsReturn"])
    var decl = ImportDecl(name: str(m, "name", w), line: num(m, "line", w),
                          ownsReturn: flag(m, "ownsReturn", w))
    for other in result.imports:
      if other.name == decl.name: fail(w, "'" & decl.name & "' is imported twice")
    for j, p in list(m, "params", w):
      let wp = w & ".params[" & $j & "]"
      members(p, wp, ["index", "contract"], [])
      let index = num(p, "index", wp)
      if index < 0: fail(wp, "'index' must not be negative")
      let contract = str(p, "contract", wp)
      if contract notin ["frees", "borrows"]:
        fail(wp, "'contract' must be \"frees\" or \"borrows\"")
      for (seen, _) in decl.params:
        if seen == index: fail(wp, "parameter " & $index & " is given twice")
      decl.params.add (index, contract)
    result.imports.add decl

  if flag(root, "adopted", top):
    result.allCovered = true
    result.hasKoichiroMarker = true

  var seen: HashSet[string]
  for i, f in list(root, "functions", top):
    let w0 = "functions[" & $i & "]"
    members(f, w0, ["name", "line", "body"], ["params", "ownsReturn", "adopted", "calls"])
    var fn = Func(name: str(f, "name", w0), file: source, line: num(f, "line", w0))
    let w = "function '" & fn.name & "'"
    if fn.name in seen: fail(w, "defined twice")
    seen.incl fn.name
    let sc = Scope(fn: fn.name, where: w)
    for j, p in list(f, "params", w):
      let wp = w & ": params[" & $j & "]"
      members(p, wp, ["var", "contract"], ["index"])
      let v = sc.variable(p, "var", wp)
      let contract = str(p, "contract", wp)
      if "index" in p:
        let index = num(p, "index", wp)
        if index < 0: fail(wp, "'index' must not be negative")
        if contract != "none": fn.paramContracts.add (index, contract)
      case contract
      of "frees":
        fn.body.add instr(ikObligation, fn.line, v.disp, v.key)
        fn.freesParams.add (v.key, v.disp)
      of "borrows":
        fn.body.add instr(ikBorrow, fn.line, v.disp, v.key)
      of "none":
        fn.body.add instr(ikIncomingPtr, fn.line, v.disp, v.key)
      else:
        fail(wp, "'contract' must be \"frees\", \"borrows\" or \"none\"")
    fn.ownsReturn = flag(f, "ownsReturn", w)
    for j, c in list(f, "calls", w):
      let wc = w & ": calls[" & $j & "]"
      members(c, wc, ["callee", "line", "kind"], [])
      var edge = CallEdge(callee: str(c, "callee", wc), line: num(c, "line", wc))
      case str(c, "kind", wc)
      of "known": edge.kind = ckKnown
      of "contracted": edge.kind = ckContracted
      else: fail(wc, "'kind' must be \"known\" or \"contracted\"")
      fn.calls.add edge
    fn.body.add sc.body(result, list(f, "body", w), w & ": body")
    if flag(f, "adopted", w):
      result.coveredFuncs.incl fn.name
      result.hasKoichiroMarker = true
    result.funcs.add fn

proc parseIrFile*(path: string): Program =
  parseIr(readFile(path), path)

proc irSourceFile*(prog: Program, path: string): string =
  ## The source file the description is about: what findings are reported against.
  for fn in prog.funcs:
    if fn.file.len > 0: return fn.file
  path

# --- writing -------------------------------------------------------------------------------
#
# The reverse direction: the description of a program the C/C++ front end lowered. It exists to
# check the format against the engine — a program written out and read back has to draw the same
# findings — and it refuses, rather than approximates, whatever version 0 cannot say.

proc cannot(what: string) {.noreturn.} =
  raise newException(IrFormatError, "not expressible in schemaVersion " & $irSchemaVersion &
                                    ": " & what)

proc varNode(disp, key: string): JsonNode =
  if disp.len == 0: cannot("an operand without a name")
  if key.len == 0 or key == disp: %disp else: %*{"name": disp, "id": key}

proc plain(s: Stmt, needB = false) =
  ## The instruction carries nothing beyond the operands the format has a place for.
  if s.cKey.len > 0 or s.off != 0 or s.off2 != 0 or s.off3 != 0:
    cannot($s.ik & " with an offset or a third operand (line " & $s.line & ")")
  if not needB and s.bKey.len > 0:
    cannot($s.ik & " with a second operand (line " & $s.line & ")")

proc stmtsNode(prog: Program, stmts: seq[Stmt]): JsonNode =
  result = newJArray()
  for s in stmts:
    case s.kind
    of stInstr:
      case s.ik
      of ikAlloc:
        plain(s)
        if s.b notin prog.resources:
          cannot("an allocation of no declared resource (line " & $s.line & ")")
        result.add %*{"op": "alloc", "line": s.line, "var": varNode(s.a, s.aKey), "resource": s.b}
      of ikCopy:
        plain(s, needB = true)
        result.add %*{"op": "copy", "line": s.line, "dst": varNode(s.a, s.aKey),
                      "src": varNode(s.b, s.bKey)}
      of ikUse, ikDeref, ikMove:
        plain(s)
        if s.b.len > 0: cannot($s.ik & " with a second operand (line " & $s.line & ")")
        let op = (if s.ik == ikUse: "use" elif s.ik == ikDeref: "deref" else: "move")
        result.add %*{"op": op, "line": s.line, "var": varNode(s.a, s.aKey)}
      of ikFree:
        plain(s)
        var n = %*{"op": "free", "line": s.line, "var": varNode(s.a, s.aKey)}
        if s.b.len > 0: n["by"] = %s.b
        result.add n
      of ikReturn:
        plain(s)
        if s.b.len > 0: cannot("ikReturn with a second operand (line " & $s.line & ")")
        var n = %*{"op": "return", "line": s.line}
        if s.a.len > 0 or s.aKey.len > 0: n["var"] = varNode(s.a, s.aKey)
        result.add n
      of ikUnsupportedConstruct:
        plain(s)
        result.add %*{"op": "unsupported", "line": s.line,
                      "what": (if s.a.len > 0: s.a else: "construct")}
      else: cannot($s.ik & " (line " & $s.line & ")")
    of stIf:
      if s.landingId != 0 or s.nonNullThen.len > 0 or s.nonNullElse.len > 0 or
         s.tagFacts.len > 0 or s.condBounds.len > 0 or s.predKey.len > 0 or
         s.condLockKey.len > 0 or s.condPtrL.len > 0 or s.condPtrR.len > 0:
        cannot("a condition that carries more than a null test (line " & $s.line & ")")
      var n = %*{"op": "if", "line": s.line}
      if s.thenBody.len > 0: n["then"] = stmtsNode(prog, s.thenBody)
      if s.elseBody.len > 0: n["else"] = stmtsNode(prog, s.elseBody)
      if s.condKey.len > 0:
        n["nullTest"] = %*{"var": varNode(s.condDisp, s.condKey),
                           "nonNullIn": (if s.condThenNonNull: "then" else: "else")}
      result.add n
    of stLoop:
      if s.contExits or s.noBackEdge or s.headerAt != s.loopBody.len:
        cannot("a loop with statements of its own after the body (line " & $s.line & ")")
      var n = %*{"op": "loop", "line": s.line, "body": stmtsNode(prog, s.loopBody)}
      if s.doWhile: n["atLeastOnce"] = %true
      result.add n
    of stSwitch: cannot("switch (line " & $s.line & ")")
    of stLabel: cannot("a label (line " & $s.line & ")")
    of stTry: cannot("try (line " & $s.line & ")")

proc unset[T](v: T): bool =
  ## The field holds nothing: the value a freshly made object has.
  v == default(T)

proc emitIr*(prog: Program, source: string): JsonNode =
  ## The interchange description of `prog`. Raises `IrFormatError` when the program holds
  ## anything version 0 has no place for.
  for field, v in fieldPairs(prog):
    when field in ["resources", "funcs", "allCovered", "coveredFuncs", "hasKoichiroMarker"]:
      discard                                   # written below
    elif field in ["effects", "effectMarkers", "contracts", "localPtrVars"]:
      discard                                   # records the ownership analysis does not read
    else:
      if not unset(v): cannot("the program's '" & field & "'")
  result = %*{"schemaVersion": irSchemaVersion, "file": source}
  if prog.allCovered: result["adopted"] = %true
  var resources = newJArray()
  for name, r in prog.resources:
    if r.linkId.len > 0 or r.reallocIds.len > 0 or r.nullingFreeIds.len > 0:
      cannot("resource '" & name & "' with a link, realloc or nulling release")
    var n = %*{"name": name, "free": (if r.freeIds.len > 0: r.freeIds else: @[r.freeId])}
    if r.allocIds.len > 0: n["alloc"] = %r.allocIds
    if r.declLine != 0: n["line"] = %r.declLine
    if r.ownerId.len > 0: n["owner"] = %r.ownerId
    if r.sizeId.len > 0: n["size"] = %r.sizeId
    resources.add n
  if resources.len > 0: result["resources"] = resources
  var functions = newJArray()
  for fn in prog.funcs:
    for field, v in fieldPairs(fn):
      when field in ["name", "file", "line", "body", "freesParams", "ownsReturn", "calls",
                     "isStatic", "countEnd", "paramContracts"]:
        discard
      else:
        if not unset(v): cannot("function '" & fn.name & "' with '" & field & "'")
    var f = %*{"name": fn.name, "line": fn.line}
    # the contracts of the parameters are the instructions the body opens with
    var params = newJArray()
    var first = 0
    while first < fn.body.len and fn.body[first].kind == stInstr and
          fn.body[first].ik in {ikObligation, ikBorrow, ikIncomingPtr}:
      let s = fn.body[first]
      plain(s)
      params.add %*{"var": varNode(s.a, s.aKey),
                    "contract": (if s.ik == ikObligation: "frees"
                                 elif s.ik == ikBorrow: "borrows" else: "none")}
      inc first
    if params.len > 0: f["params"] = params
    if fn.ownsReturn: f["ownsReturn"] = %true
    if fn.name in prog.coveredFuncs: f["adopted"] = %true
    var calls = newJArray()
    for c in fn.calls:
      if c.kind == ckUncontracted:
        cannot("function '" & fn.name & "' with a call nothing is declared about")
      calls.add %*{"callee": c.callee, "line": c.line,
                   "kind": (if c.kind == ckKnown: "known" else: "contracted")}
    if calls.len > 0: f["calls"] = calls
    f["body"] = stmtsNode(prog, fn.body[first .. ^1])
    functions.add f
  result["functions"] = functions
