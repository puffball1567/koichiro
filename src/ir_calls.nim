## Comments and calls of an interchange description. A front end copies the comments of the source
## and writes each call as a call; what the annotations mean, and what a call does to its arguments,
## is decided here, the same way for every language. Included by `ir_json.nim`.

type
  CalleeContract* = object
    ## What is declared about a function, as a caller in any file has to take it.
    effects*: Table[int, string]   ## argument position -> `frees`, `borrows`, `moves`, `adopts`;
                                   ## "" where two files declare different things
    names*: seq[string]            ## the parameters' names, where the description gives them
    ownsReturn*, mustUse*: bool
  CallContracts* = object
    ## What the files of one run declare about the functions they share.
    functions*: Table[string, CalleeContract]
    produces*: Table[string, Resource]   ## a function -> the resource its result is
    releases*: HashSet[string]           ## functions named as the release of a resource

const
  # the annotations a description's comments may hold. Another one is refused: an annotation that
  # nothing reads must not look as if it were checked.
  understoodAnnotations = ["@koichiro", "@spatial", "@threadsafe", "@initcheck", "@typecheck",
                     "@refcheck", "@mem", "@allocator", "@contract", "@frees", "@borrows", "@moves",
                     "@adopts", "@owns", "@must_use", "@unsafe", "@escapes", "@realloc", "@move",
                     "@llm"]
  argumentEffects = {"@frees": "frees", "@borrows": "borrows", "@moves": "moves",
                     "@adopts": "adopts"}

proc put(c: var CalleeContract, index: int, effect: string) =
  if index in c.effects and c.effects[index] != effect: c.effects[index] = ""
  else: c.effects[index] = effect

proc gather*(known: var CallContracts, prog: Program) =
  ## Add what one file of the run declares about functions other files can call.
  for c in prog.contracts:
    if not c.external: continue
    for (kw, effect) in argumentEffects:
      if c.effect == kw:
        for at in c.positions: known.functions.mgetOrPut(c.fn, CalleeContract()).put(at, effect)
    if c.effect == "@owns" and c.param.len == 0:
      known.functions.mgetOrPut(c.fn, CalleeContract()).ownsReturn = true
    elif c.effect == "@must_use":
      known.functions.mgetOrPut(c.fn, CalleeContract()).mustUse = true
  for r in prog.resources.values:
    for f in r.allocIds: known.produces[f] = r
    for f in r.freeIds: known.releases.incl f

type CallScope = ref object
  local, known: CallContracts
  declared: Declared
  edges: seq[CallEdge]          ## the calls of the function being read, for the coverage figures

proc readComments(root: JsonNode, prog: var Program, source: string): Declared =
  ## The `comments` of the description, read as annotations.
  registerBuiltinAnnotations()
  let directives = allKoichiroDirectives()
  result.prog = prog
  result.deallocators.incl "free"
  for i, c in list(root, "comments", "top level"):
    let w = "comments[" & $i & "]"
    members(c, w, ["line", "text"], [])
    let line = num(c, "line", w)
    if c["text"].kind != JString: fail(w, "'text' must be a string")
    let body = commentBody(c["text"].getStr)
    let words = body.splitWhitespace()
    if words.len == 0: continue
    let kw = words[0].split('(')[0]
    if kw notin directives: continue              # an ordinary comment
    if kw notin understoodAnnotations:
      fail(w, "the annotation `" & kw & "` (line " & $line & ") is not read in a description")
    try: result.readAnnotation(body, source, line)
    except CFrontError as e: fail(w, e.msg)
  prog = result.prog

type Subject = object           ## a function a comment can be about
  name: string
  line: int
  names: seq[string]            ## its parameters; "" for one that is not given
  imported: bool

proc nearest(subjects: seq[Subject], line: int): int =
  ## The function an annotation at `line` is about: the first one at or below it, close by.
  result = -1
  for i, s in subjects:
    if s.line >= line and s.line <= line + annBindWindow and
       (result < 0 or s.line < subjects[result].line): result = i

proc bindContract(local: var CallContracts, s: Subject, kw, param, where: string): int =
  ## Enter one contract of `s`. The position of the parameter it names, or -1.
  result = -1
  template c: untyped = local.functions.mgetOrPut(s.name, CalleeContract())
  if param.len > 0:
    let effect = block:
      var e = ""
      for (k, v) in argumentEffects:
        if k == kw: e = v
      e
    if effect.len == 0: fail(where, "`" & kw & "` of '" & s.name & "' names a parameter")
    if param.startsWith("$"):
      result = (try: parseInt(param[1 .. ^1]) - 1 except ValueError: -1)
    else: result = s.names.find(param)
    if result < 0:
      fail(where, "`" & kw & "(" & param & ")` names no parameter of '" & s.name & "'")
    c.put(result, effect)
  elif kw == "@owns": c.ownsReturn = true
  elif kw == "@must_use": c.mustUse = true
  else: fail(where, "`" & kw & "` of '" & s.name & "' does not name a parameter")

proc bindComments(d: Declared, prog: var Program, subjects: seq[Subject],
                  local: var CallContracts) =
  ## Each annotation goes to the function it stands above, as in C.
  for kw, sites in d.rawAnn:
    for site in sites:
      let at = subjects.nearest(site.line)
      let where = "comment at line " & $site.line
      if at < 0: fail(where, "`" & kw & "` stands above no function")
      let s = subjects[at]
      let position = local.bindContract(s, kw, site.param.strip, where)
      prog.contracts.add ContractDecl(fn: s.name, effect: kw, param: site.param.strip,
        positions: (if position >= 0: @[position] else: @[]), file: site.file, line: s.line,
        hasBody: not s.imported, external: true, symbol: cSymbol(s.name),
        at: (if position >= 0: "$" & $(position + 1) else: ""))
  for (fn, kw, param) in d.namedContracts:
    var s = Subject(name: fn)
    for x in subjects:
      if x.name == fn: s = x
    discard local.bindContract(s, kw, param.strip, "`@contract " & fn & "`")
  template marker(sites: seq[tuple[file: string, line: int]], all: var bool,
                  some: var HashSet[string]) =
    for site in sites:
      let at = (if site.line < 0: -1 else: subjects.nearest(site.line))
      if at >= 0 and not subjects[at].imported: some.incl subjects[at].name
      else: all = true
  marker(d.koichiroSites, prog.allCovered, prog.coveredFuncs)
  marker(d.spatialSites, prog.spatialAll, prog.spatialFuncs)
  marker(d.concurrentSites, prog.concurrentAll, prog.concurrentFuncs)
  marker(d.initSites, prog.initAll, prog.initFuncs)
  marker(d.typecheckSites, prog.typecheckAll, prog.typecheckFuncs)
  marker(d.refSites, prog.refAll, prog.refFuncs)
  for line in d.moveLines: prog.declaredMoves.incl line

proc callStatements(cs: CallScope, prog: var Program, n: JsonNode, where, fn: string,
                    variable: proc(n: JsonNode, key, where: string): tuple[disp, key: string]):
                    seq[Stmt] =
  ## `call`: what the callee's contract says happens to each argument and to the result.
  let w = where & " (call)"
  members(n, w, ["op", "line", "callee", "arguments"], ["result"])
  let line = num(n, "line", w)
  let callee = str(n, "callee", w)
  var made: seq[Stmt]
  template add(ik: InstrKind, v: tuple[disp, key: string], b = "") =
    made.add instr(ik, line, v.disp, v.key, b)
  template edge(how: CallKind) = cs.edges.add CallEdge(callee: callee, line: line, kind: how)
  # the first that knows the function: this file, the other files of the run, the C library
  var contract: CalleeContract
  let declared = callee in cs.local.functions or callee in cs.known.functions
  if callee in cs.local.functions: contract = cs.local.functions[callee]
  elif declared: contract = cs.known.functions[callee]
  var releases = callee in cs.declared.deallocators or callee in cs.known.releases
  for r in prog.resources.values:
    if callee in r.freeIds: releases = true
  for i, a in list(n, "arguments", w):
    if a.kind == JNull: continue                 # nothing that can refer to a resource
    let v = variable(%*{"var": a}, "var", w & ".arguments[" & $i & "]")
    if declared and i in contract.effects and contract.effects[i].len > 0:
      case contract.effects[i]
      of "frees": add(ikFree, v, (if releases: callee else: ""))
      of "moves": add(ikMove, v)
      of "adopts": add(ikAdopt, v)
      else: add(ikUse, v)
      edge(ckContracted)
    elif releases and i == 0 and not declared:
      add(ikFree, v, callee)
      edge(ckKnown)
    elif not declared and callee in knownBorrowFns:
      add(ikUse, v)
      edge(ckKnown)
    elif line in cs.declared.moveLines:
      add(ikMove, v)
      edge(ckContracted)
    else:
      var s = instr(ikEscapeCall, line, v.disp, v.key, callee,
                    (if i < contract.names.len: contract.names[i] else: ""))
      s.off = i
      made.add s
      edge(ckUncontracted)
  let hasResult = "result" in n and n["result"].kind != JNull
  if contract.mustUse and not hasResult: add(ikMustUse, (disp: callee, key: ""))
  # the result: a new object of the resource the function is declared to produce, or unknown
  var resource = ""
  var allocates = contract.ownsReturn
  for name, r in prog.resources:
    if callee in r.allocIds: (allocates, resource) = (true, name)
  if resource.len == 0 and callee in cs.known.produces and (declared or not allocates):
    let r = cs.known.produces[callee]
    allocates = true
    resource = r.name
    if r.name notin prog.resources: prog.resources[r.name] = r
  if not declared and callee in allocators: allocates = true
  if contract.ownsReturn and resource.len == 0:
    # `@owns` alone declares that the caller has to give the result up. How is for the functions
    # that declare they take it; no release is named that could be called on it directly.
    resource = callee & "()"
    if resource notin prog.resources:
      prog.resources[resource] = Resource(name: resource, freeId: "a function declared to take it",
                                          freeIds: @["a function declared to take it"])
  if not hasResult:
    if allocates:                                # dropped where it is made: nothing can release it
      add(ikAlloc, (disp: "the result of '" & callee & "'", key: "result:" & fn & ":" & $line),
          resource)
    return made
  let v = variable(n, "result", w)
  if allocates:
    if resource.len == 0: resource = cs.declared.resourceFor(v.disp, line)
    add(ikAlloc, v, resource)
  else: add(ikRebind, v)
  made
