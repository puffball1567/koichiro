## What the files of one run declare to each other. A contract written at a function's definition
## holds for every caller, also for one whose own declaration of the function says nothing: a header
## without annotations, or a library that comes as a description. Functions are matched by the
## identity of the declaration (its USR), not by name, so one C++ overload is never taken for another.

import std/[sets, tables]
import ir

const
  argumentKinds = ["@frees", "@borrows", "@moves", "@adopts"]
  shareable = ["@frees", "@borrows", "@moves", "@adopts", "@owns", "@must_use"]

type
  SharedContracts* = object
    contracts*: seq[ContractDecl]
    families*: seq[Resource]           ## allocator families, by the C functions they name
    deepFrees*: HashSet[string]        ## releases that release the object's owned fields too
    refused: HashSet[string]           ## places two files declare differently: neither is taken

proc cSymbol*(name: string): string = "c:@F@" & name
  ## The identity of a function with C linkage.

proc place(c: ContractDecl): string =
  ## What a contract is about. A parameter has one ownership effect, whichever word says it.
  c.symbol & "|" & (if c.effect in argumentKinds: "argument" else: c.effect) & "|" & c.at

proc add(s: var SharedContracts, c: ContractDecl) =
  if not c.external or c.symbol.len == 0 or c.effect notin shareable: return
  if c.param.len > 0 and c.at.len == 0: return            # it names no parameter: a file-scope object
  let here = place(c)
  if here in s.refused: return
  for i, have in s.contracts:
    if place(have) == here:
      if have.effect != c.effect:
        s.refused.incl here
        s.contracts.delete i
      return
  s.contracts.add c

proc gather*(s: var SharedContracts, contracts: seq[ContractDecl], resources: seq[Resource],
             deepFrees: HashSet[string], funcs: seq[Func] = @[]) =
  ## Add what one file declares. `funcs`: the functions of a description, which can state its
  ## contracts as members instead of comments.
  var stated = initHashSet[string]()
  for c in contracts:
    s.add c
    stated.incl c.symbol
  for r in resources:
    if (r.allocIds.len > 0 or r.reallocIds.len > 0) and r notin s.families: s.families.add r
  for f in deepFrees: s.deepFrees.incl f
  for f in funcs:
    if f.isStatic or cSymbol(f.name) in stated: continue
    var c = ContractDecl(fn: f.name, symbol: cSymbol(f.name), external: true, file: f.file,
                         line: f.line, hasBody: true)
    for (index, contract) in f.paramContracts:
      c.effect = "@" & contract
      c.at = "$" & $(index + 1)
      c.param = c.at
      s.add c
    if f.ownsReturn:
      c.effect = "@owns"
      c.at = ""
      c.param = ""
      s.add c

proc missingIn*(s: SharedContracts, declared: seq[ContractDecl], resources: seq[Resource],
                prototypes: HashSet[string]): SharedContracts =
  ## What a file has not declared itself about the functions it only sees a prototype of.
  var own = initHashSet[string]()
  for c in declared: own.incl place(c)
  for c in s.contracts:
    if c.symbol in prototypes and place(c) notin own: result.contracts.add c
  result.deepFrees = s.deepFrees
  var produced = initHashSet[string]()
  for r in resources:
    for f in r.allocIds & r.reallocIds: produced.incl f
  for r in s.families:
    var r = r
    proc theirs(names: seq[string]): seq[string] =
      for f in names:
        if cSymbol(f) in prototypes and f notin produced: result.add f
    r.allocIds = theirs(r.allocIds)
    r.reallocIds = theirs(r.reallocIds)
    if r.allocIds.len > 0 or r.reallocIds.len > 0: result.families.add r

proc isEmpty*(s: SharedContracts): bool = s.contracts.len == 0 and s.families.len == 0

proc disagreements*(files: seq[seq[ContractDecl]]):
    seq[tuple[file: int, declared, defined: ContractDecl]] =
  ## Functions one file declares to keep an argument with the caller, and the file that defines them
  ## to take it, or the reverse. Each side can be clean on its own while the pair is not.
  proc givesUp(c: ContractDecl): bool = c.effect != "@borrows"
  proc about(c: ContractDecl): bool =
    c.external and c.symbol.len > 0 and c.at.len > 0 and c.effect in argumentKinds
  var defined = initTable[string, ContractDecl]()
  for contracts in files:
    for c in contracts:
      if about(c) and c.hasBody: discard defined.hasKeyOrPut(place(c), c)
  for i, contracts in files:
    for c in contracts:
      if not about(c) or c.hasBody or place(c) notin defined: continue
      let d = defined[place(c)]
      if givesUp(c) != givesUp(d): result.add (i, c, d)
