## The IR interchange format: a JSON description of functions in koichiro's own terms, for front
## ends that are not part of koichiro. A front end for another language translates its checked
## program into this form and koichiro analyses it exactly as it analyses what the C/C++ front
## end lowers — the engine reads only the IR.
##
## The format is EXPERIMENTAL (`schemaVersion` 0). It carries everything the engine reads. The
## operations of ownership and control flow are read and written here one by one; those of the
## other checks go by the table in `ir_ops.nim`. It is specified in `docs/ir_interchange.md`.
##
## Reading is strict. A version this reader does not know, a member it does not know, a missing
## member or a value of the wrong type is an error and nothing is analysed: a description
## koichiro only partly understands must not come out as a clean result. What the front end
## could not translate is said in the file with the `unsupported` operation, which the engine
## reports.

import std/[json, os, tables, sets, strutils, algorithm, sequtils]
import ir, protocol_tree, read_annotations, c_library, contract_share
import annotations/[declared, all]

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

proc cannot(what: string) {.noreturn.} =
  raise newException(IrFormatError, "not expressible in schemaVersion " & $irSchemaVersion &
                                    ": " & what)

include ir_ops

proc instr(ik: InstrKind, line: int, a = "", aKey = "", b = "", bKey = ""): Stmt =
  Stmt(line: line, kind: stInstr, ik: ik, a: a, aKey: aKey, b: b, bKey: bKey)

include ir_calls

const
  # the fields written under `facts`, by the statement or record they belong to
  unionFacts = ["tagFacts"]
  boundFacts = ["condBounds"]
  lockFacts = ["condLockKey", "condLockDisp", "condLockOnThen", "condPtrL", "condPtrR",
               "condPtrOp"]
  ifFacts = ["landingId", "landingThen", "tagFacts", "condBounds", "condLockKey",
             "condLockDisp", "condLockOnThen", "condPtrL", "condPtrR", "condPtrOp"]
  switchFacts = ["switchKey", "switchDisp", "switchPredKey", "caseValues", "switchLandingId",
                 "caseFirst", "caseLanding", "firstNoMatch", "landingNoMatch"]
  functionFacts = ["symbol", "mustUse", "nothrow", "isStatic", "paramContracts", "invariants", "lowInvariants",
                   "copyGaps", "countRole", "countSubject", "countParams", "countScoped",
                   "countEnded", "countEnd", "countTypes", "selfAssignCls", "acquiresLocks",
                   "releasesLocks", "callsUnshared", "unsharedKeys", "requiresLocks"]
  programFacts = ["noreturnLabels", "finallyLabels", "localPtrVars", "quarantined", "counted",
                  "deepFrees", "escapesLines", "reallocLines", "declaredMoves", "advisories",
                  "contractPackages", "contracts", "coveredBlocks", "lockOrder", "lockSections"]

type Scope = object
  fn: string                    ## the function being read: variables are its own
  where: string
  canBreak, canContinue: bool   ## a loop or switch / a loop encloses the statement
  labels: ref HashSet[string]   ## the labels of the function so far
  ownsReturn: bool              ## the function hands its result over to the caller
  stores: ref Table[int, bool]  ## line of a `store` -> whether it is `declared`
  calls: CallScope              ## what is declared about the functions a `call` can name

proc variable(sc: Scope, n: JsonNode, key, where: string): tuple[disp, key: string] =
  ## A variable is a name, or `{ "name": …, "id": … }` where two variables of one function
  ## share a name (shadowing): `name` is what messages show, `id` tells them apart. The facts
  ## given for the whole file name a variable by its id, so one they mention needs an id no
  ## other variable of the file has.
  let v = n[key]
  var disp, id: string
  case v.kind
  of JString:
    disp = v.getStr
    id = disp
  of JObject:
    members(v, where & "." & key, ["id"], ["name"])     # a value with no name has only an id
    id = readId(v["id"], where & "." & key)
    if "name" in v: disp = str(v, "name", where & "." & key)
  else:
    fail(where, "'" & key & "' must be a variable: a name, or { \"name\", \"id\" }")
  if id.len == 0: fail(where, "'" & key & "' must not be empty")
  (disp, id)

proc body(sc: Scope, prog: var Program, nodes: seq[JsonNode], where: string): seq[Stmt]

proc statement(sc: Scope, prog: var Program, n: JsonNode, where: string): Stmt =
  if n.kind != JObject: fail(where, "expected an object, found " & kindName(n.kind))
  if "op" notin n: fail(where, "missing member 'op'")
  let op = str(n, "op", where)
  let w = where & " (" & op & ")"
  case op
  of "alloc":
    members(n, w, ["op", "line", "var"], ["resource", "undeclared", "link"])
    let v = sc.variable(n, "var", w)
    result = instr(ikAlloc, num(n, "line", w), v.disp, v.key)
    if flag(n, "undeclared", w) == ("resource" in n):
      fail(w, "an allocation names its 'resource', or is marked 'undeclared'")
    if "resource" in n:
      result.b = str(n, "resource", w)
      if result.b notin prog.resources:
        fail(w, "resource '" & result.b & "' is not declared in 'resources'")
    if "link" in n: result.cKey = str(n, "link", w)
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
  of "store":
    members(n, w, ["op", "line", "var"], ["declared"])
    let v = sc.variable(n, "var", w)
    result = instr(ikEscape, num(n, "line", w), v.disp, v.key)
    let declared = flag(n, "declared", w)
    if sc.stores[].mgetOrPut(result.line, declared) != declared:
      fail(w, "line " & $result.line & " holds a 'store' that is 'declared' and one that is " &
              "not: the declaration covers a whole line")
    if declared: prog.escapesLines.incl result.line
  of "stackAddress", "setNull", "rebind", "nullable", "nonNull", "adopt",
     "releaseUnaccounted":
    let nameless = op == "releaseUnaccounted" and "var" notin n     # an expression, no variable
    members(n, w, (if nameless: @["op", "line"] else: @["op", "line", "var"]), [])
    let v = (if nameless: ("", "") else: sc.variable(n, "var", w))
    let ik =
      case op
      of "stackAddress": ikLocalAddr
      of "setNull": ikSetNull
      of "rebind": ikRebind
      of "nullable": ikNullable
      of "nonNull": ikNonNull
      of "adopt": ikAdopt
      else: ikUnaccountedFree
    result = instr(ik, num(n, "line", w), v[0], v[1])
  of "interior":
    members(n, w, ["op", "line", "dst", "src"], ["offset"])
    let d = sc.variable(n, "dst", w)
    let src = sc.variable(n, "src", w)
    result = instr(ikInterior, num(n, "line", w), d.disp, d.key, src.disp, src.key)
    result.off = (if "offset" in n: num(n, "offset", w) else: offsetUnknown)
    if result.off == offsetUnknown and "offset" in n:
      fail(w, "'offset' is out of range")
  of "pass":
    members(n, w, ["op", "line", "var", "argument"],
            ["callee", "parameter", "visiblyReleases"])
    let v = sc.variable(n, "var", w)
    result = instr((if flag(n, "visiblyReleases", w): ikEscapeCallFrees else: ikEscapeCall),
                   num(n, "line", w), v.disp, v.key,
                   (if "callee" in n: str(n, "callee", w) else: ""),
                   (if "parameter" in n: str(n, "parameter", w) else: ""))
    result.off = num(n, "argument", w)
    if result.off < 0: fail(w, "'argument' must not be negative")
  of "mayThrow", "discarded":
    members(n, w, ["op", "line"], ["callee"])
    result = instr((if op == "mayThrow": ikMayThrow else: ikMustUse), num(n, "line", w),
                   (if "callee" in n: str(n, "callee", w) else: ""))
  of "break":
    members(n, w, ["op", "line"], [])
    if not sc.canBreak: fail(w, "no loop or switch encloses this 'break'")
    result = instr(ikBreak, num(n, "line", w))
  of "continue":
    members(n, w, ["op", "line"], [])
    if not sc.canContinue:
      fail(w, "no loop encloses this 'continue', or one with 'once' and without 'continueExits'")
    result = instr(ikContinue, num(n, "line", w))
  of "goto":
    members(n, w, ["op", "line", "label"], [])
    result = instr(ikGoto, num(n, "line", w), str(n, "label", w))
  of "unsupportedGoto":
    members(n, w, ["op", "line"], [])
    result = instr(ikUnsupportedGoto, num(n, "line", w))
  of "label":
    members(n, w, ["op", "line", "name"], [])
    result = Stmt(line: num(n, "line", w), kind: stLabel, labelName: str(n, "name", w))
    if sc.labels[].containsOrIncl(result.labelName):
      fail(w, "the label '" & result.labelName & "' appears twice in the function")
  of "switch":
    members(n, w, ["op", "line", "cases"], ["hasDefault", "facts"])
    result = Stmt(line: num(n, "line", w), kind: stSwitch)
    var sc = sc
    sc.canBreak = true
    for i, c in list(n, "cases", w):
      if c.kind != JArray:
        fail(w, "'cases' must be an array of statement lists")
      result.cases.add sc.body(prog, c.elems, w & ".cases[" & $i & "]")
      result.caseValues.add low(int)
    result.hasDefault = flag(n, "hasDefault", w)
    if result.hasDefault and result.cases.len == 0:
      fail(w, "'hasDefault' without any case: the default is one of 'cases'")
    if "facts" in n:
      if "caseValues" in n["facts"]: result.caseValues = @[]
      n.readFields(result[], switchFacts, w)
      for (name, len) in {"caseValues": result.caseValues.len, "caseFirst": result.caseFirst.len,
                          "caseLanding": result.caseLanding.len}:
        if name in n["facts"] and len != result.cases.len:
          fail(w, "'" & name & "' must have one entry for each of 'cases'")
  of "try":
    members(n, w, ["op", "line", "body", "handlers"], [])
    result = Stmt(line: num(n, "line", w), kind: stTry)
    result.tryBody = sc.body(prog, list(n, "body", w), w & ".body")
    for i, h in list(n, "handlers", w):
      let wh = w & ".handlers[" & $i & "]"
      members(h, wh, ["body"], ["catches"])
      result.handlers.add sc.body(prog, list(h, "body", wh), wh & ".body")
      result.handlerTypes.add(if "catches" in h: str(h, "catches", wh) else: "")
  of "if":
    members(n, w, ["op", "line"], ["then", "else", "nullTest", "nonNull", "sameValue", "facts"])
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
    if "nonNull" in n:
      let t = n["nonNull"]
      members(t, w & ".nonNull", [], ["then", "else"])
      for side in ["then", "else"]:
        for i, e in list(t, side, w & ".nonNull"):
          let holder = %*{"var": e}
          let v = sc.variable(holder, "var", w & ".nonNull." & side & "[" & $i & "]")
          if side == "then": result.nonNullThen.add (key: v.key, disp: v.disp)
          else: result.nonNullElse.add (key: v.key, disp: v.disp)
    if "sameValue" in n:
      let t = n["sameValue"]
      members(t, w & ".sameValue", ["var", "nonZeroIn"], [])
      let v = sc.variable(t, "var", w & ".sameValue")
      let side = str(t, "nonZeroIn", w & ".sameValue")
      if side notin ["then", "else"]:
        fail(w & ".sameValue", "'nonZeroIn' must be \"then\" or \"else\"")
      result.predKey = v.key
      result.predThenNonZero = side == "then"
    n.readFields(result[], ifFacts, w)
  of "loop":
    members(n, w, ["op", "line", "body"], ["atLeastOnce", "step", "afterContinue", "continueExits", "once",
                                             "whileNull"])
    result = Stmt(line: num(n, "line", w), kind: stLoop)
    result.doWhile = flag(n, "atLeastOnce", w)
    result.contExits = flag(n, "continueExits", w)
    result.noBackEdge = flag(n, "once", w)
    for i, e in list(n, "whileNull", w):
      let v = sc.variable(%*{"var": e}, "var", w & ".whileNull[" & $i & "]")
      result.whileNull.add (key: v.key, disp: v.disp)
    var inner = sc
    inner.canBreak = true
    inner.canContinue = result.contExits or not result.noBackEdge
    result.loopBody = inner.body(prog, list(n, "body", w), w & ".body")
    result.headerAt = result.loopBody.len     # a `continue` jumps to the loop's own statements
    inner.canBreak = false                    # the step is no place to leave the loop from
    inner.canContinue = false
    result.loopBody.add inner.body(prog, list(n, "step", w), w & ".step")
    if "afterContinue" in n:
      let k = num(n, "afterContinue", w)
      if k notin 0 .. result.loopBody.len - result.headerAt:
        fail(w, "'afterContinue' must count statements of 'step'")
      result.tailAt = result.loopBody.len - k
    if result.contExits and not result.doWhile:
      fail(w, "'continueExits' needs 'atLeastOnce'")
  else:
    result = readOp(op, n, w)
    if result == nil: fail(where, "unknown operation '" & op & "'")

proc body(sc: Scope, prog: var Program, nodes: seq[JsonNode], where: string): seq[Stmt] =
  for i, n in nodes:
    let at = where & "[" & $i & "]"
    if n.kind == JObject and n.getOrDefault("op") == %"call":
      result.add sc.calls.callStatements(prog, n, at, sc.fn,
        proc(n: JsonNode, key, where: string): tuple[disp, key: string] = sc.variable(n, key, where))
    else:
      let s = sc.statement(prog, n, at)
      if s.kind == stInstr and s.ik == ikObligation and s.b notin ["", "moves", "adopts"]:
        fail(at, "'contract' must be one of \"moves\", \"adopts\"")
      # what an `ownsReturn` function returns is held against that, whoever lowered it
      if sc.ownsReturn and s.kind == stInstr and s.ik == ikReturn and s.aKey.len > 0:
        var said = false         # by the description itself, among what it writes for this return
        for k in countdown(result.high, 0):
          if result[k].kind != stInstr or result[k].ik == ikReturn or result[k].line != s.line: break
          if result[k].ik == ikOwnedReturn: said = true
        if not said: result.add instr(ikOwnedReturn, s.line, s.a, s.aKey)
      result.add s

# --- effect facts ---------------------------------------------------------------------------
#
# What the configured checks (`--safety`) read: for each function, the calls it makes and what
# it does with function pointers. A description that carries them can stand in a project's
# `sources` next to C/C++ translation units.

const fnValueKinds = {'f': "function", 'p': "parameter", 'n': "null", 'o': "other"}

proc fnValueKind(n: JsonNode, where: string): char =
  let word = str(n, "kind", where)
  for (c, w) in fnValueKinds:
    if w == word: return c
  fail(where, "'kind' must be \"function\", \"parameter\", \"null\" or \"other\"")

proc text(n: JsonNode, key, where: string): string =
  ## An optional string member: "" when absent, never empty when present.
  if key in n: str(n, key, where) else: ""

proc count(n: JsonNode, key, where: string): int =
  ## A required member that is a non-negative integer.
  result = num(n, key, where)
  if result < 0: fail(where, "'" & key & "' must not be negative")

proc parseEffects(n: JsonNode, where, baseDir: string): EffectUnit =
  proc located(path: string): string =
    if path.isAbsolute: path else: normalizedPath(baseDir / path)
  members(n, where, ["inputs", "functions"],
          ["target", "arguments", "unsupported", "requirements", "cellStores"])
  if "target" in n:
    let t = n["target"]
    let w = where & ": target"
    members(t, w, ["triple", "pointerWidth"], [])
    result.targetTriple = str(t, "triple", w)
    result.pointerWidth = count(t, "pointerWidth", w)
    if result.pointerWidth == 0: fail(w, "'pointerWidth' must be positive")
  result.arguments = names(n, "arguments", where)
  result.unsupported = names(n, "unsupported", where)
  for i, e in list(n, "inputs", where):
    let w = where & ": inputs[" & $i & "]"
    members(e, w, ["path", "sha1"], [])
    let digest = str(e, "sha1", w).toUpperAscii
    if digest.len != 40 or not digest.allCharsInSet(HexDigits):
      fail(w, "'sha1' must be 40 hexadecimal digits")
    result.inputs.add (located(str(e, "path", w)), digest)
  if result.inputs.len == 0:
    fail(where, "'inputs' must name at least one file the facts were taken from")
  for i, e in list(n, "requirements", where):
    let w = where & ": requirements[" & $i & "]"
    members(e, w, ["symbol", "profile"], [])
    result.requirements.add (str(e, "symbol", w), str(e, "profile", w))
  for i, e in list(n, "cellStores", where):
    let w = where & ": cellStores[" & $i & "]"
    members(e, w, ["cell", "kind", "file", "line"], ["symbol"])
    result.cellStores.add (str(e, "cell", w), fnValueKind(e, w), text(e, "symbol", w),
                           located(str(e, "file", w)), count(e, "line", w))
  for i, f in list(n, "functions", where):
    var w = where & ": functions[" & $i & "]"
    members(f, w, ["symbol", "name", "file", "first", "last"],
            ["nameLine", "external", "blockOf", "params", "calls", "unsupported",
             "addressTaken", "pointerStores", "order"])
    var fn = EffectFunction(symbol: str(f, "symbol", w), name: str(f, "name", w),
                            file: located(str(f, "file", w)), first: count(f, "first", w),
                            last: count(f, "last", w), external: flag(f, "external", w),
                            protocolOwner: text(f, "blockOf", w))
    w = where & ": function '" & fn.name & "'"
    if fn.last < fn.first: fail(w, "'last' is before 'first'")
    if "order" in f:
      try: fn.protocol = readTree(f["order"], w & ": order")
      except TreeError as e: raise newException(IrFormatError, e.msg)
    if "nameLine" in f: fn.nameLine = count(f, "nameLine", w)
    fn.addressTaken = names(f, "addressTaken", w)
    for j, e in list(f, "params", w):
      let wp = w & ": params[" & $j & "]"
      members(e, wp, [], ["symbol", "function"])     # an unnamed parameter has no symbol
      fn.params.add (text(e, "symbol", wp), flag(e, "function", wp))
    for j, e in list(f, "unsupported", w):
      let wu = w & ": unsupported[" & $j & "]"
      members(e, wu, ["line", "reason"], [])
      fn.unsupported.add (count(e, "line", wu), str(e, "reason", wu))
    for j, e in list(f, "pointerStores", w):
      let ws = w & ": pointerStores[" & $j & "]"
      members(e, ws, ["target", "kind"], ["symbol"])
      fn.pointerStores.add (str(e, "target", ws), fnValueKind(e, ws), text(e, "symbol", ws))
    for j, e in list(f, "calls", w):
      let wc = w & ": calls[" & $j & "]"
      members(e, wc, ["line"], ["symbol", "name", "file", "indirect", "pointer",
                               "functionArguments", "constantArguments"])
      var call = EffectCall(symbol: text(e, "symbol", wc), name: text(e, "name", wc),
                            line: count(e, "line", wc), indirect: flag(e, "indirect", wc),
                            pointer: text(e, "pointer", wc))
      if "file" in e: call.file = located(str(e, "file", wc))
      if call.symbol.len == 0 and not call.indirect:
        fail(wc, "a call names its callee with 'symbol', or is marked 'indirect'")
      for k, a in list(e, "functionArguments", wc):
        let wa = wc & ": functionArguments[" & $k & "]"
        members(a, wa, ["position", "kind"], ["symbol"])
        call.fnArgs.add (count(a, "position", wa), fnValueKind(a, wa), text(a, "symbol", wa))
      for k, a in list(e, "constantArguments", wc):
        let wa = wc & ": constantArguments[" & $k & "]"
        members(a, wa, ["position"], ["string", "integer", "variable"])
        if a.len != 2: fail(wa, "one of 'string', 'integer' and 'variable' says what it is")
        let pos = count(a, "position", wa)
        if "string" in a:
          if a["string"].kind != JString: fail(wa, "'string' must be a string")
          call.constants.add (pos, 's', a["string"].getStr)
        elif "integer" in a: call.constants.add (pos, 'i', $num(a, "integer", wa))
        else: call.constants.add (pos, 'v', str(a, "variable", wa))
      fn.calls.add call
    result.functions.add fn

proc effectsNode*(u: EffectUnit): JsonNode =
  ## The effect facts of a unit as the `effects` member of a description.
  proc kindWord(c: char): string =
    for (k, w) in fnValueKinds:
      if k == c: return w
    cannot("a function value of kind '" & $c & "'")
  proc put(n: JsonNode, key, value: string) =
    if value.len > 0: n[key] = %value
  result = %*{"inputs": [], "functions": []}
  if u.targetTriple.len > 0:
    result["target"] = %*{"triple": u.targetTriple, "pointerWidth": u.pointerWidth}
  if u.arguments.len > 0: result["arguments"] = %u.arguments
  if u.unsupported.len > 0: result["unsupported"] = %u.unsupported
  for item in u.inputs: result["inputs"].add %*{"path": item.path, "sha1": item.digest}
  if u.requirements.len > 0:
    result["requirements"] = newJArray()
    for r in u.requirements:
      result["requirements"].add %*{"symbol": r.symbol, "profile": r.profile}
  if u.cellStores.len > 0:
    result["cellStores"] = newJArray()
    for c in u.cellStores:
      let n = %*{"cell": c.cell, "kind": kindWord(c.kind), "file": c.file, "line": c.line}
      n.put("symbol", c.symbol)
      result["cellStores"].add n
  for fn in u.functions:
    let f = %*{"symbol": fn.symbol, "name": fn.name, "file": fn.file, "first": fn.first,
               "last": fn.last, "nameLine": fn.nameLine}
    if fn.external: f["external"] = %true
    if not fn.protocol.isNil: f["order"] = treeNode(fn.protocol)
    f.put("blockOf", fn.protocolOwner)
    if fn.addressTaken.len > 0: f["addressTaken"] = %fn.addressTaken
    if fn.params.len > 0:
      f["params"] = newJArray()
      for p in fn.params:
        let n = newJObject()
        n.put("symbol", p.symbol)
        if p.fn: n["function"] = %true
        f["params"].add n
    if fn.unsupported.len > 0:
      f["unsupported"] = newJArray()
      for x in fn.unsupported: f["unsupported"].add %*{"line": x.line, "reason": x.reason}
    if fn.pointerStores.len > 0:
      f["pointerStores"] = newJArray()
      for st in fn.pointerStores:
        let n = %*{"target": st.target, "kind": kindWord(st.kind)}
        n.put("symbol", st.symbol)
        f["pointerStores"].add n
    if fn.calls.len > 0:
      f["calls"] = newJArray()
      for c in fn.calls:
        let n = %*{"line": c.line}
        n.put("symbol", c.symbol); n.put("name", c.name); n.put("file", c.file)
        n.put("pointer", c.pointer)
        if c.indirect: n["indirect"] = %true
        if c.fnArgs.len > 0:
          n["functionArguments"] = newJArray()
          for a in c.fnArgs:
            let an = %*{"position": a.pos, "kind": kindWord(a.kind)}
            an.put("symbol", a.symbol)
            n["functionArguments"].add an
        if c.constants.len > 0:
          n["constantArguments"] = newJArray()
          for a in c.constants:
            let an = %*{"position": a.pos}
            case a.kind
            of 's': an["string"] = %a.value
            of 'i': an["integer"] = %parseInt(a.value)
            else: an["variable"] = %a.value
            n["constantArguments"].add an
        f["calls"].add n
    result["functions"].add f

proc parseIr*(text, path: string, known = CallContracts(), contractsOnly = false): Program =
  ## The program an interchange file describes. `path` is the file's own path, the source file
  ## when the description names none. `known`: what the other files of the run declare.
  ## `contractsOnly`: leave the bodies out, for what this file declares to the others.
  const top = "top level"
  let storeLines = new Table[int, bool]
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
          ["language", "file", "adopted", "resources", "imports", "effects", "checks", "facts",
           "comments", "reached", "headers"])
  if "language" in root: discard str(root, "language", top)
  let source = (if "file" in root: str(root, "file", top) else: path)

  result.described = true
  result.source = source
  if "effects" in root:
    result.effects = parseEffects(root["effects"], "effects", absolutePath(path).parentDir)
  result.resources = initTable[string, Resource]()
  for i, r in list(root, "resources", top):
    let w = "resources[" & $i & "]"
    members(r, w, ["name", "free"],
            ["alloc", "line", "owner", "size", "link", "realloc", "nullingFree"])
    var res = Resource(name: str(r, "name", w))
    if res.name in result.resources: fail(w, "resource '" & res.name & "' is declared twice")
    res.freeIds = names(r, "free", w)
    if res.freeIds.len == 0: fail(w, "'free' must name at least one release")
    res.freeId = res.freeIds[0]
    res.allocIds = names(r, "alloc", w)
    if "line" in r: res.declLine = num(r, "line", w)
    if "owner" in r: res.ownerId = str(r, "owner", w)
    if "size" in r: res.sizeId = str(r, "size", w)
    if "link" in r: res.linkId = str(r, "link", w)
    res.reallocIds = names(r, "realloc", w)
    res.nullingFreeIds = names(r, "nullingFree", w)
    result.resources[res.name] = res

  for i, m in list(root, "imports", top):
    let w = "imports[" & $i & "]"
    members(m, w, ["name", "line"], ["params", "ownsReturn", "parameters"])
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

  let calls = CallScope(known: known)
  calls.declared = readComments(root, result, source)
  # the functions a comment can stand above: those described here and those imported
  proc parameterNames(n: JsonNode, where: string): seq[string] =
    for k, p in list(n, "parameters", where):
      if p.kind == JNull: result.add ""
      else: result.add Scope().variable(%*{"var": p}, "var", where & ".parameters[" & $k & "]").disp
  var subjects: seq[Subject]
  for (key, imported) in {"functions": false, "imports": true}:
    for i, f in list(root, key, top):
      let w = key & "[" & $i & "]"
      if f.kind == JObject and "name" in f and "line" in f and     # checked in full below
         f.getOrDefault("file").getStr(source) == source:          # the comments are of that file
        subjects.add Subject(name: str(f, "name", w), line: num(f, "line", w), imported: imported,
                             names: parameterNames(f, w))
  calls.declared.bindComments(result, subjects, calls.local)
  for s in subjects:
    if s.name in calls.local.functions: calls.local.functions[s.name].names = s.names
  # ... and what the description states itself
  for (key, member) in {"functions": "contract", "imports": "contract"}:
    for f in list(root, key, top):
      if f.kind != JObject or "name" notin f: continue
      let name = str(f, "name", key)
      for p in list(f, "params", name):
        if p.kind == JObject and "index" in p and p.getOrDefault(member).getStr in ["frees", "borrows"]:
          calls.local.functions.mgetOrPut(name, CalleeContract()).put(num(p, "index", name),
                                                                      p[member].getStr)
      if flag(f, "ownsReturn", name):
        calls.local.functions.mgetOrPut(name, CalleeContract()).ownsReturn = true
  for decl in result.imports.mitems:             # an import's comments are its side of the boundary
    let c = calls.local.functions.getOrDefault(decl.name)
    decl.ownsReturn = decl.ownsReturn or c.ownsReturn
    for at, effect in c.effects:
      if effect in ["frees", "borrows"] and not decl.params.anyIt(it.index == at):
        decl.params.add (at, effect)

  if flag(root, "adopted", top):
    result.allCovered = true
  if result.allCovered or result.coveredFuncs.len > 0: result.hasKoichiroMarker = true

  if "checks" in root:
    let c = root["checks"]
    members(c, "checks", [], ["bounds", "locks", "initialisation", "unions", "references"])
    template check(name: string, all: var bool, some: var HashSet[string]) =
      if name in c:
        if c[name].kind == JBool: all = c[name].getBool
        else: some = names(c, name, "checks").toHashSet
    check("bounds", result.spatialAll, result.spatialFuncs)
    check("locks", result.concurrentAll, result.concurrentFuncs)
    check("initialisation", result.initAll, result.initFuncs)
    check("unions", result.typecheckAll, result.typecheckFuncs)
    check("references", result.refAll, result.refFuncs)
  root.readFields(result, programFacts, top)
  if result.coveredBlocks.len > 0: result.hasKoichiroMarker = true

  var seen: HashSet[string]
  var described: seq[tuple[node: JsonNode, where: string, reached: bool]]
  for (key, reached) in {"functions": false, "reached": true}:
    for i, f in list(root, key, top): described.add (f, key & "[" & $i & "]", reached)
  for (f, w0, reached) in described:
    members(f, w0, ["name", "line", "body"], ["params", "parameters", "ownsReturn", "adopted", "calls", "file",
            "overload", "countBody", "facts"])
    var fn = Func(name: str(f, "name", w0), line: num(f, "line", w0),
                  file: (if "file" in f: str(f, "file", w0) else: source))
    let w = "function '" & fn.name & "'"
    if not reached and fn.name in seen and not flag(f, "overload", w): fail(w, "defined twice")
    f.readFields(fn, functionFacts, w)
    if not reached: seen.incl fn.name
    let sc = Scope(fn: fn.name, where: w, labels: new HashSet[string], stores: storeLines,
                   calls: calls)
    if "parameters" in f and "params" in f:
      fail(w, "'parameters' with the comments of the source, or 'params' with contracts, not both")
    for j, p in list(f, "parameters", w):
      if p.kind == JNull: continue               # it cannot refer to a resource
      let v = sc.variable(%*{"var": p}, "var", w & ": parameters[" & $j & "]")
      let effect = calls.local.functions.getOrDefault(fn.name).effects.getOrDefault(j)
      case effect
      of "frees":
        fn.body.add instr(ikObligation, fn.line, v.disp, v.key)
        fn.freesParams.add (v.key, v.disp)
      of "borrows": fn.body.add instr(ikBorrow, fn.line, v.disp, v.key)
      of "moves", "adopts":
        # the body has to store, release or hand on what the caller gives up
        var s = instr(ikObligation, fn.line, v.disp, v.key)
        s.b = effect
        fn.body.add s
      else: fn.body.add instr(ikIncomingPtr, fn.line, v.disp, v.key)
      if effect in ["frees", "borrows"]: fn.paramContracts.add (j, effect)
    for j, p in list(f, "params", w):
      let wp = w & ": params[" & $j & "]"
      members(p, wp, ["contract"], ["var", "index"])
      let contract = str(p, "contract", wp)
      if "var" notin p and contract != "none": fail(wp, "missing member 'var'")
      let v = (if "var" in p: sc.variable(p, "var", wp) else: (disp: "", key: ""))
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
    fn.ownsReturn = flag(f, "ownsReturn", w) or
                    calls.local.functions.getOrDefault(fn.name).ownsReturn
    if contractsOnly:
      if not reached: result.funcs.add fn
      continue
    calls.edges = @[]
    for j, c in list(f, "calls", w):
      let wc = w & ": calls[" & $j & "]"
      members(c, wc, ["line", "kind"], ["callee", "symbol", "unsettled"])
      var edge = CallEdge(callee: (if "callee" in c: str(c, "callee", wc) else: ""),
                          symbol: (if "symbol" in c: str(c, "symbol", wc) else: ""),
                          unsettled: flag(c, "unsettled", wc), line: num(c, "line", wc))
      case str(c, "kind", wc)
      of "known": edge.kind = ckKnown
      of "contracted": edge.kind = ckContracted
      of "uncontracted": edge.kind = ckUncontracted
      else: fail(wc, "'kind' must be \"known\", \"contracted\" or \"uncontracted\"")
      fn.calls.add edge
    var inside = sc
    inside.ownsReturn = fn.ownsReturn
    fn.body.add inside.body(result, list(f, "body", w), w & ": body")
    let counting = Scope(fn: fn.name, where: w, labels: new HashSet[string], stores: storeLines)
    fn.countBody = counting.body(result, list(f, "countBody", w), w & ": countBody")
    fn.calls.add calls.edges
    if flag(f, "adopted", w):
      result.coveredFuncs.incl fn.name
      result.hasKoichiroMarker = true
    if reached: result.reached.add fn else: result.funcs.add fn
  if not contractsOnly:
    for h in list(root, "headers", top):
      result.headers.add parseIr($h, path, known)

proc parseIrFile*(path: string, known = CallContracts(), contractsOnly = false): Program =
  parseIr(readFile(path), path, known, contractsOnly)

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

proc varNode(disp, key: string): JsonNode =
  if disp.len == 0:
    if key.len == 0: cannot("an operand with neither a name nor an id")
    return %*{"id": idNode(key)}
  if key.len == 0 or key == disp: %disp else: %*{"name": disp, "id": idNode(key)}

proc plain(s: Stmt, needB = false) =
  ## The instruction carries nothing beyond the operands the format has a place for.
  if s.cKey.len > 0 or s.off != 0 or s.off2 != 0 or s.off3 != 0:
    cannot($s.ik & " with an offset or a third operand (line " & $s.line & ")")
  if s.a.len == 0 and s.aKey.len == 0 and s.ik notin {ikReturn, ikBreak, ikContinue,
     ikUnsupportedGoto, ikUnsupportedConstruct, ikUnaccountedFree}:
    cannot($s.ik & " without an operand (line " & $s.line & ")")
  if not needB and s.bKey.len > 0:
    cannot($s.ik & " with a second operand (line " & $s.line & ")")

type Omitted = object
  ## What the description leaves out: the facts of a check that runs on no function of the
  ## program. The ownership check reads none of them, so a description without them draws the
  ## same findings.
  instrs: set[InstrKind]
  bounds, locks, unions: bool
  declaredStores: HashSet[int]   ## the lines of the stores written as declared

proc omitted(prog: Program): Omitted =
  if not prog.spatialAll and prog.spatialFuncs.len == 0:
    result.bounds = true
    result.instrs.incl {ikIndex, ikValidate, ikTaint, ikValueCopy, ikLowBound, ikScalarStep}
  # a function that calls an `@unshared` one is checked for that whatever it opted in to
  var locks = prog.concurrentAll or prog.concurrentFuncs.len > 0
  for fn in prog.funcs:
    if fn.callsUnshared: locks = true
  if not locks:
    result.locks = true
    # (not `ikFnAssign`: what breaks a declared `@calls` set is the ownership check's too)
    result.instrs.incl {ikLockAcquire, ikLockRelease, ikIndirectCall,
                          ikGuardedAccess, ikGuardedEscape, ikSharedUndeclared, ikSetOnceAccess,
                          ikLockRebind, ikUnsharedStart, ikUnsharedEnd, ikRequiredLockCall,
                          ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall,
                          ikLockUnknown, ikThreadStart, ikThreadJoin, ikLentUse,
                          ikLentRound, ikPtrLoad, ikPtrUse, ikPtrTaken}
  if not prog.initAll and prog.initFuncs.len == 0:
    result.instrs.incl {ikInitWrite, ikInitRead}
  if not prog.typecheckAll and prog.typecheckFuncs.len == 0:
    result.unions = true
  if not prog.refAll and prog.refFuncs.len == 0:
    result.instrs.incl {ikRefDerive, ikRefUse, ikRefInvalidate}

proc single(s: Stmt) =
  ## The instruction names one variable and nothing else.
  plain(s)
  if s.b.len > 0: cannot($s.ik & " with a second operand (line " & $s.line & ")")

proc without(facts: JsonNode, names: openArray[string]) =
  for name in names:
    if name in facts: facts.delete(name)

proc stmtsNode(prog: Program, om: var Omitted, stmts: seq[Stmt]): JsonNode =
  result = newJArray()
  for s in stmts:
    case s.kind
    of stInstr:
      if s.ik in om.instrs: continue
      case s.ik
      of ikEscape:
        single(s)
        var n = %*{"op": "store", "line": s.line, "var": varNode(s.a, s.aKey)}
        if s.line in prog.escapesLines:
          n["declared"] = %true
          om.declaredStores.incl s.line
        result.add n
      of ikLocalAddr, ikSetNull, ikRebind, ikNullable, ikNonNull, ikAdopt,
         ikUnaccountedFree:
        single(s)
        let op =
          case s.ik
          of ikLocalAddr: "stackAddress"
          of ikSetNull: "setNull"
          of ikRebind: "rebind"
          of ikNullable: "nullable"
          of ikNonNull: "nonNull"
          of ikAdopt: "adopt"
          else: "releaseUnaccounted"
        var n = %*{"op": op, "line": s.line}
        if s.a.len > 0 or s.aKey.len > 0: n["var"] = varNode(s.a, s.aKey)
        result.add n
      of ikInterior:
        if s.cKey.len > 0 or s.off2 != 0 or s.off3 != 0:
          cannot("ikInterior with a third operand (line " & $s.line & ")")
        var n = %*{"op": "interior", "line": s.line, "dst": varNode(s.a, s.aKey),
                   "src": varNode(s.b, s.bKey)}
        if s.off != offsetUnknown: n["offset"] = %s.off
        result.add n
      of ikEscapeCall, ikEscapeCallFrees:
        if s.cKey.len > 0 or s.off2 != 0 or s.off3 != 0 or s.off < 0:
          cannot($s.ik & " in a form the format has no place for (line " & $s.line & ")")
        var n = %*{"op": "pass", "line": s.line, "var": varNode(s.a, s.aKey),
                   "argument": s.off}
        if s.b.len > 0: n["callee"] = %s.b
        if s.bKey.len > 0: n["parameter"] = %s.bKey
        if s.ik == ikEscapeCallFrees: n["visiblyReleases"] = %true
        result.add n
      of ikMayThrow, ikMustUse:
        if s.aKey.len > 0: cannot($s.ik & " without a plain callee (line " & $s.line & ")")
        var n = %*{"op": (if s.ik == ikMayThrow: "mayThrow" else: "discarded"), "line": s.line}
        if s.a.len > 0:
          single(s)
          n["callee"] = %s.a
        elif s.b.len > 0 or s.bKey.len > 0 or s.cKey.len > 0 or s.off != 0 or s.off2 != 0 or
             s.off3 != 0:
          cannot($s.ik & " with an operand but no callee (line " & $s.line & ")")
        result.add n
      of ikBreak, ikContinue, ikUnsupportedGoto:
        single(s)
        if s.a.len > 0 or s.aKey.len > 0:
          cannot($s.ik & " with an operand (line " & $s.line & ")")
        result.add %*{"op": (if s.ik == ikBreak: "break" elif s.ik == ikContinue: "continue"
                             else: "unsupportedGoto"), "line": s.line}
      of ikGoto:
        single(s)
        if s.aKey.len > 0 or s.a.len == 0:
          cannot("ikGoto without a plain label (line " & $s.line & ")")
        result.add %*{"op": "goto", "line": s.line, "label": s.a}
      of ikAlloc:
        if s.bKey.len > 0 or s.off != 0 or s.off2 != 0 or s.off3 != 0:
          cannot("ikAlloc with another operand (line " & $s.line & ")")
        var n = %*{"op": "alloc", "line": s.line, "var": varNode(s.a, s.aKey)}
        if s.b.len == 0: n["undeclared"] = %true
        elif s.b in prog.resources: n["resource"] = %s.b
        else: cannot("an allocation of the undeclared resource '" & s.b & "' (line " &
                     $s.line & ")")
        if s.cKey.len > 0: n["link"] = %s.cKey
        result.add n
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
      else: result.add writeOp(s)
    of stIf:
      var n = %*{"op": "if", "line": s.line}
      for (side, body) in {"then": s.thenBody, "else": s.elseBody}:
        let node = stmtsNode(prog, om, body)
        if node.len > 0: n[side] = node
      if s.condKey.len > 0:
        n["nullTest"] = %*{"var": varNode(s.condDisp, s.condKey),
                           "nonNullIn": (if s.condThenNonNull: "then" else: "else")}
      if s.nonNullThen.len > 0 or s.nonNullElse.len > 0:
        var t = newJObject()
        var thenVars, elseVars = newJArray()
        for f in s.nonNullThen: thenVars.add varNode(f.disp, f.key)
        for f in s.nonNullElse: elseVars.add varNode(f.disp, f.key)
        if thenVars.len > 0: t["then"] = thenVars
        if elseVars.len > 0: t["else"] = elseVars
        n["nonNull"] = t
      if s.predKey.len > 0:
        n["sameValue"] = %*{"var": varNode(s.predKey, s.predKey),
                            "nonZeroIn": (if s.predThenNonZero: "then" else: "else")}
      n.writeFields(s[], ifFacts)
      if "facts" in n:
        let facts = n["facts"]
        if om.unions: facts.without(unionFacts)
        if om.bounds: facts.without(boundFacts)
        if om.locks: facts.without(lockFacts)
        if facts.len == 0: n.delete("facts")
      result.add n
    of stLoop:
      if s.headerAt < 0 or s.headerAt > s.loopBody.len:
        cannot("a loop whose own statements cannot be placed (line " & $s.line & ")")
      if s.contExits and not s.doWhile:
        cannot("a loop a `continue` may leave without running at least once (line " &
               $s.line & ")")
      var n = %*{"op": "loop", "line": s.line,
                 "body": stmtsNode(prog, om, s.loopBody[0 ..< s.headerAt])}
      let step = stmtsNode(prog, om, s.loopBody[s.headerAt .. ^1])
      if step.len > 0: n["step"] = step
      if s.tailAt > 0:
        if s.tailAt notin s.headerAt .. s.loopBody.len or step.len != s.loopBody.len - s.headerAt:
          cannot("a loop whose own statements cannot be placed (line " & $s.line & ")")
        n["afterContinue"] = %(s.loopBody.len - s.tailAt)
      if s.doWhile: n["atLeastOnce"] = %true
      if s.contExits: n["continueExits"] = %true
      if s.noBackEdge: n["once"] = %true
      if s.whileNull.len > 0:
        n["whileNull"] = newJArray()
        for p in s.whileNull: n["whileNull"].add varNode(p.disp, p.key)
      result.add n
    of stSwitch:
      var cases = newJArray()
      for c in s.cases: cases.add stmtsNode(prog, om, c)
      var n = %*{"op": "switch", "line": s.line, "cases": cases}
      if s.hasDefault: n["hasDefault"] = %true
      n.writeFields(s[], switchFacts)
      if "facts" in n:
        if om.unions: n["facts"].without(["switchKey", "switchDisp"])
        if s.caseValues.allIt(it == low(int)): n["facts"].without(["caseValues"])
        if n["facts"].len == 0: n.delete("facts")
      result.add n
    of stLabel:
      if s.labelName.len == 0: cannot("a label without a name (line " & $s.line & ")")
      result.add %*{"op": "label", "line": s.line, "name": s.labelName}
    of stTry:
      var handlers = newJArray()
      for i, h in s.handlers:
        var e = %*{"body": stmtsNode(prog, om, h)}
        if i < s.handlerTypes.len and s.handlerTypes[i].len > 0:
          e["catches"] = %s.handlerTypes[i]
        handlers.add e
      result.add %*{"op": "try", "line": s.line, "body": stmtsNode(prog, om, s.tryBody),
                    "handlers": handlers}

proc unset[T](v: T): bool =
  ## The field holds nothing: the value a freshly made object has.
  v == default(T)

proc emitIr*(prog: Program, source: string): JsonNode =
  ## The interchange description of `prog`. Raises `IrFormatError` when the program holds
  ## anything version 0 has no place for.
  for field, v in fieldPairs(prog):
    when field in programFacts or
         field in ["resources", "funcs", "allCovered", "coveredFuncs", "hasKoichiroMarker",
                   "spatialAll", "spatialFuncs", "concurrentAll", "concurrentFuncs", "initAll",
                   "initFuncs", "typecheckAll", "typecheckFuncs", "refAll", "refFuncs", "reached",
                   "headers"]:
      discard                                   # written below
    elif field in ["effects", "effectMarkers", "described", "source", "prototypes"]:
      discard        # `effects` is written by `effectsNode`; every description is `described`
    else:
      if not unset(v): cannot("the program's '" & field & "'")
  result = %*{"schemaVersion": irSchemaVersion, "file": source}
  if prog.allCovered: result["adopted"] = %true
  var checks = newJObject()
  for (name, all, some) in [("bounds", prog.spatialAll, prog.spatialFuncs),
                            ("locks", prog.concurrentAll, prog.concurrentFuncs),
                            ("initialisation", prog.initAll, prog.initFuncs),
                            ("unions", prog.typecheckAll, prog.typecheckFuncs),
                            ("references", prog.refAll, prog.refFuncs)]:
    if all: checks[name] = %true
    elif some.len > 0: checks[name] = writeFact(some)
  if checks.len > 0: result["checks"] = checks
  var om = omitted(prog)
  var resources = newJArray()
  var order: seq[string]
  for name in prog.resources.keys: order.add name
  order.sort()
  for name in order:
    let r = prog.resources[name]
    var n = %*{"name": name, "free": (if r.freeIds.len > 0: r.freeIds else: @[r.freeId])}
    if r.allocIds.len > 0: n["alloc"] = %r.allocIds
    if r.declLine != 0: n["line"] = %r.declLine
    if r.ownerId.len > 0: n["owner"] = %r.ownerId
    if r.sizeId.len > 0: n["size"] = %r.sizeId
    if r.linkId.len > 0: n["link"] = %r.linkId
    if r.reallocIds.len > 0: n["realloc"] = %r.reallocIds
    if r.nullingFreeIds.len > 0: n["nullingFree"] = %r.nullingFreeIds
    resources.add n
  if resources.len > 0: result["resources"] = resources
  var functions = newJArray()
  var reached = newJArray()
  var defined: seq[string]
  for i, fn in prog.funcs & prog.reached:
    let own = i < prog.funcs.len
    for field, v in fieldPairs(fn):
      when field in ["name", "file", "line", "body", "freesParams", "ownsReturn", "calls",
                     "countBody"] or field in functionFacts:
        discard
      else:
        if not unset(v): cannot("function '" & fn.name & "' with '" & field & "'")
    var f = %*{"name": fn.name, "line": fn.line}
    if own and fn.name in defined: f["overload"] = %true
    defined.add fn.name
    if fn.file.len > 0 and fn.file != source: f["file"] = %fn.file
    f.writeFields(fn, functionFacts)
    if fn.countBody.len > 0: f["countBody"] = stmtsNode(prog, om, fn.countBody)
    # the contracts of the parameters are the instructions the body opens with
    var params = newJArray()
    var first = 0
    while first < fn.body.len and fn.body[first].kind == stInstr and
          fn.body[first].ik in {ikObligation, ikBorrow, ikIncomingPtr} and
          fn.body[first].b.len == 0 and fn.body[first].line == fn.line:
      let s = fn.body[first]
      var p = %*{"contract": (if s.ik == ikObligation: "frees"
                              elif s.ik == ikBorrow: "borrows" else: "none")}
      if s.ik != ikIncomingPtr or s.a.len > 0 or s.aKey.len > 0:      # ... or it has no name
        single(s)
        p["var"] = varNode(s.a, s.aKey)
      params.add p
      inc first
    if params.len > 0: f["params"] = params
    if fn.ownsReturn: f["ownsReturn"] = %true
    if fn.name in prog.coveredFuncs: f["adopted"] = %true
    var calls = newJArray()
    for c in fn.calls:
      calls.add %*{"line": c.line,
                   "kind": (case c.kind
                            of ckKnown: "known"
                            of ckContracted: "contracted"
                            of ckUncontracted: "uncontracted")}
      if c.callee.len > 0: calls.elems[^1]["callee"] = %c.callee
      if c.symbol.len > 0: calls.elems[^1]["symbol"] = %c.symbol
      if c.unsettled: calls.elems[^1]["unsettled"] = %true
    if calls.len > 0: f["calls"] = calls
    f["body"] = stmtsNode(prog, om, fn.body[first .. ^1])
    if own: functions.add f else: reached.add f
  result["functions"] = functions
  if reached.len > 0: result["reached"] = reached
  if prog.headers.len > 0:
    result["headers"] = newJArray()
    for h in prog.headers:
      result["headers"].add emitIr(h, (if h.funcs.len > 0: h.funcs[0].file else: source))
  # what the statements did not say already: a declared store carries its own line
  var rest = prog
  for line in om.declaredStores: rest.escapesLines.excl line
  result.writeFields(rest, programFacts)
