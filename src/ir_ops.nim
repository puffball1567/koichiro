## The operations of the interchange format that carry what a check looks at, as one table: for
## each instruction its `op`, and for each member which operand of the instruction it is. Reading
## and writing both go by the table, so neither can know an operation the other does not.
## Included by `ir_json.nim`.

type
  Slot = enum sA, sB, sAKey, sBKey, sCKey, sOff, sOff2, sOff3
  MemberKind = enum
    mkVar       ## a variable: its name in the slot (`sA` / `sB`), its id in the key beside it
    mkId        ## the id alone
    mkText
    mkInt
    mkWord      ## one of `words`, by its position
    mkBit       ## true: bit `bit` of the slot is set
    mkList      ## an array of strings, joined with `sep`
    mkRecords   ## an array of objects with the members `words`, joined with `sep` and `sub`
    mkPlaces    ## an array of token arrays
  Member = object
    name: string
    kind: MemberKind
    slot: Slot
    optional: bool
    bit: int
    words: seq[string]
    sep, sub: string
    terminated: bool     ## every record ends with `sep`, the last one too
  OpSpec = tuple[ik: InstrKind, op: string, members: seq[Member]]

proc v(name: string, slot: Slot): Member = Member(name: name, kind: mkVar, slot: slot)
proc id(name: string, slot: Slot): Member = Member(name: name, kind: mkId, slot: slot)
proc t(name: string, slot: Slot): Member = Member(name: name, kind: mkText, slot: slot)
proc i(name: string, slot: Slot): Member = Member(name: name, kind: mkInt, slot: slot)
proc w(name: string, slot: Slot, words: varargs[string]): Member =
  Member(name: name, kind: mkWord, slot: slot, words: @words)
proc b(name: string, slot: Slot, bit = 0): Member =
  Member(name: name, kind: mkBit, slot: slot, bit: bit, optional: true)
proc l(name: string, slot: Slot, sep: string): Member =
  Member(name: name, kind: mkList, slot: slot, sep: sep, optional: true)
proc r(name: string, slot: Slot, sep, sub: string, fields: openArray[string],
       terminated = false): Member =
  Member(name: name, kind: mkRecords, slot: slot, sep: sep, sub: sub, words: @fields,
         terminated: terminated, optional: true)
proc o(m: Member): Member =
  result = m
  result.optional = true

const opTable: seq[OpSpec] = @[
  # --- ownership ---
  (ikObligation, "obligation", @[v("var", sA), t("contract", sB).o]),
  (ikBorrow, "borrow", @[v("var", sA), t("from", sB).o]),
  (ikIncomingPtr, "incoming", @[v("var", sA)]),
  (ikRealloc, "realloc", @[v("var", sA), v("src", sB).o]),
  (ikFieldAlloc, "fieldAlloc", @[v("field", sA), t("resource", sB).o, id("owner", sCKey).o,
                                 b("ownerIsLocal", sOff)]),
  (ikFieldStore, "fieldStore", @[v("src", sA), v("field", sB), id("owner", sCKey).o,
                                 b("ownerIsLocal", sOff)]),
  (ikFieldBaseEscape, "ownerLeaves", @[v("var", sA)]),
  (ikOwnedReturn, "ownedReturn", @[v("var", sA).o,
                                    w("what", sOff, "variable", "notOwned", "unknown", "checkedElsewhere"),
                                    t("why", sB).o, t("through", sCKey).o]),
  (ikRaiiAlloc, "construct", @[v("var", sA), t("class", sB).o]),
  (ikRaiiMove, "moveInto", @[v("src", sA), v("dst", sB)]),
  (ikArenaAlloc, "arenaAlloc", @[v("var", sA), v("arena", sB)]),
  (ikMaybeFreedResult, "maybeFreedResult", @[v("var", sA), t("callee", sB).o]),
  (ikLinkRead, "nextElement", @[v("dst", sA), v("src", sB), t("link", sCKey)]),
  (ikListDrain, "drained", @[v("var", sA)]),
  (ikReArm, "elementAgain", @[v("var", sA)]),
  (ikNonVirtualDelete, "deleteThroughBase", @[v("var", sA), t("class", sB),
                                              b("derived", sOff)]),
  (ikThrow, "throw", @[t("what", sA).o, t("type", sB).o]),
  (ikNoReturn, "noReturn", @[w("what", sOff, "ends", "broken"), t("label", sA).o, t("why", sB).o]),
  (ikUniqueCheck, "distinctArguments",
     @[v("first", sA), v("second", sB), l("declaration", sCKey, "|"),
       w("relation", sOff, "byBinding", "same", "unproven", "localObject"),
       b("firstIsParameter", sOff2, 0), b("secondIsParameter", sOff2, 1),
       b("firstIsLocal", sOff2, 2)]),
  (ikUniqueEscape, "parameterKept",
     @[v("var", sA), t("parameter", sB), w("how", sOff, "stored", "passed", "taken"),
       b("borrowed", sOff2), t("callee", sCKey).o, t("calleeParameter", sBKey).o]),
  # --- non-local jumps ---
  (ikMayLongjmp, "mayJump",
     @[t("callee", sA), b("always", sOff, 0), b("declared", sOff, 1), b("landsHere", sOff, 2),
       b("targetUnknown", sOff, 3), b("otherTarget", sOff, 4), b("mayLeave", sOff, 5),
       r("skipped", sB, "\n", "\t", ["name", "type", "line"], terminated = true),
       r("landings", sBKey, ",", ":", ["id", "line"]), l("targets", sCKey, "\t")]),
  (ikSetjmp, "unsupportedLanding", @[t("callee", sA)]),
  (ikLongjmpUnmodeled, "unsupportedJump", @[t("callee", sA)]),
  (ikJmpLocalRead, "landingRead", @[v("var", sA)]),
  (ikJmpLocalWrite, "landingWrite", @[v("var", sA), b("certain", sOff, 0),
                                      b("changed", sOff, 1)]),
  # --- reference counting (in `countBody`) ---
  (ikCount, "count",
     @[w("event", sOff, "", "bind", "acquire", "release", "use", "store", "call", "step", "set",
         "deallocate", "unmodeled", "assigned", "unproven", "freshStorage", "movedOut",
         "holderFreed"),
       v("var", sA).o, v("other", sB).o, i("value", sOff2).o,
       Member(name: "places", kind: mkPlaces, slot: sCKey, optional: true)]),
  # --- bounds ---
  (ikIndex, "index", @[v("value", sA).o, v("count", sB).o, i("size", sOff).o,
                       i("offset", sOff2).o, i("countOffset", sOff3).o, t("sign", sCKey).o]),
  (ikValidate, "bounded", @[v("value", sA), v("below", sB).o, i("offset", sOff).o]),
  (ikTaint, "unbounded", @[v("value", sA)]),
  (ikScalarStep, "stepValue", @[v("value", sA), i("by", sOff).o, t("sign", sCKey).o]),
  (ikLowBound, "atLeast", @[v("value", sA), i("limit", sOff).o]),
  (ikValueCopy, "copyValue", @[v("dst", sA), v("src", sB)]),
  (ikArgRelCheck, "relationArgument",
     @[v("first", sA).o, v("second", sB).o, l("declaration", sCKey, "|"),
       i("firstOffset", sOff).o, i("secondOffset", sOff2).o, b("inclusive", sOff3, 0),
       b("secondUnsigned", sOff3, 1)]),
  (ikArgLowCheck, "limitArgument",
     @[v("value", sA).o, t("callee", sB).o, t("parameter", sBKey).o, i("limit", sOff).o,
       i("offset", sOff2).o, t("kind", sCKey).o]),
  (ikMaintainsCheck, "maintains", @[v("field", sA), v("limit", sB).o, i("by", sOff).o,
                                    b("inclusive", sOff2)]),
  (ikInvariantWrite, "protectedWrite", @[v("field", sA)]),
  (ikEstablishCheck, "establishes",
     @[v("field", sA), v("limit", sB).o, id("value", sCKey).o, i("offset", sOff).o,
       b("inclusive", sOff2, 0), b("limitUnsigned", sOff2, 1)]),
  (ikLowInvariantCheck, "maintainsLow",
     @[v("field", sA), id("value", sCKey).o, i("offset", sOff).o, b("assigns", sOff2, 0),
       b("unsigned", sOff2, 1)]),
  # --- initialisation and tagged unions ---
  (ikInitWrite, "assigned", @[v("var", sA)]),
  (ikInitRead, "read", @[v("var", sA)]),
  (ikVariantAccess, "variant", @[v("member", sA), v("tag", sB), i("value", sOff).o]),
  # --- references into managed storage ---
  (ikRefDerive, "refer",
     @[v("var", sA), r("into", sBKey, "\x1e", "\x1f",
                       ["root", "steps", "name", "storage", "callee"]),
       l("like", sCKey, "\x1e"), b("element", sOff)]),
  (ikRefDistinct, "distinct", @[l("names", sA, ";")]),
  (ikRefReturn, "referReturned", @[v("var", sA), v("into", sB).o, b("declaresOther", sOff),
                                  t("through", sCKey).o]),
  (ikRefUse, "referUsed", @[v("var", sA), b("byLoop", sOff)]),
  (ikRefInvalidate, "invalidate",
     @[t("what", sA).o, t("callee", sB).o, id("root", sAKey).o, t("steps", sBKey).o,
       t("storage", sCKey).o, w("how", sOff, "declared", "possible", "released", "globals"),
       b("namesGlobals", sOff2)]),
  (ikRefNotPreserved, "notPreserved",
     @[t("what", sA).o, t("parameter", sB).o, t("callee", sCKey).o,
       w("how", sOff, "declared", "possible", "released", "globals"), i("form", sOff2).o]),
  # --- locks ---
  (ikLockAcquire, "lock", @[v("lock", sA), v("class", sB).o]),
  (ikLockRelease, "unlock", @[v("lock", sA), v("class", sB).o]),
  (ikLockUnknown, "lockNotFollowed", @[t("what", sA).o, t("callee", sB).o]),
  (ikLockCall, "pathsMayChange", @[t("callee", sA).o]),
  (ikLockRebind, "lockPathAssigned", @[v("var", sA), id("src", sBKey).o]),
  (ikGuardedAccess, "guardedAccess", @[v("field", sA), v("lock", sB).o, id("through", sCKey).o]),
  (ikGuardedEscape, "guardedAddress", @[v("field", sA), id("through", sCKey).o]),
  (ikRequiredLockCall, "lockedCall", @[t("callee", sA), v("lock", sB).o]),
  (ikIndirectCall, "indirectCall", @[v("pointer", sA).o, l("acquires", sB, ";")]),
  (ikFnAssign, "undeclaredTarget", @[t("pointer", sA), t("function", sB),
                                     w("what", sOff, "outside", "unproven", "callRelies").o]),
  (ikSharedUndeclared, "undeclaredShared",
     @[v("what", sA), t("lock", sB).o, id("type", sBKey).o, id("through", sCKey).o,
       b("isVariable", sOff)]),
  (ikSetOnceAccess, "setOnceAccess", @[v("field", sA), id("through", sCKey).o,
                                       b("writes", sOff)]),
  (ikConfinedUse, "confinedUse", @[v("what", sA), v("type", sB).o, id("through", sCKey).o]),
  (ikConfinedShared, "confinedShared", @[v("what", sA), t("type", sB).o,
                                         id("through", sCKey).o]),
  (ikUnsharedCall, "unsharedCall", @[t("callee", sA), t("argument", sB).o,
                                     id("var", sCKey).o]),
  (ikUnsharedStart, "unshared", @[v("var", sA)]),
  (ikUnsharedEnd, "mayBeShared", @[v("var", sA), id("handle", sBKey).o, b("certain", sOff, 0),
                                    b("copied", sOff, 1)]),
  (ikThreadStart, "threadStart",
     @[v("object", sA).o, id("handle", sBKey).o, id("eachOf", sCKey).o, b("inFrame", sOff),
       b("oneAtATime", sOff2), b("first", sOff3)]),
  (ikThreadJoin, "threadJoin", @[id("handle", sBKey).o]),
  (ikLentUse, "lentUse", @[v("var", sA), id("eachOf", sBKey).o]),
  (ikLentRound, "nextRound", @[id("loop", sBKey)]),
  (ikPtrLoad, "pointerLoad",
     @[v("pointer", sA), v("from", sB).o, id("field", sCKey).o,
       w("origin", sOff, "guarded", "setOnce", "unknown", "pointer"), b("adds", sOff2)]),
  (ikPtrUse, "pointerUse", @[v("pointer", sA), w("how", sOff, "read", "write", "kept")]),
  (ikPtrTaken, "fieldTaken", @[id("field", sCKey)]),
]

proc textSlot(s: Stmt, slot: Slot): string =
  case slot
  of sA: s.a
  of sB: s.b
  of sAKey: s.aKey
  of sBKey: s.bKey
  else: s.cKey

proc `textSlot=`(s: Stmt, slot: Slot, x: string) =
  case slot
  of sA: s.a = x
  of sB: s.b = x
  of sAKey: s.aKey = x
  of sBKey: s.bKey = x
  else: s.cKey = x

proc intSlot(s: Stmt, slot: Slot): int =
  case slot
  of sOff: s.off
  of sOff2: s.off2
  else: s.off3

proc `intSlot=`(s: Stmt, slot: Slot, x: int) =
  case slot
  of sOff: s.off = x
  of sOff2: s.off2 = x
  else: s.off3 = x

proc keyBeside(slot: Slot): Slot = (if slot == sA: sAKey else: sBKey)

# An id is a string, or the tokens that name a stored pointer.

proc idNode(key: string): JsonNode =
  if key.startsWith(rcSlotMark): %key[rcSlotMark.len .. ^1].split(rcTokSep) else: %key

proc readId(n: JsonNode, where: string): string =
  case n.kind
  of JString:
    if n.getStr.len == 0: fail(where, "an id must not be empty")
    n.getStr
  of JArray:
    var toks: seq[string]
    for e in n.elems:
      if e.kind != JString: fail(where, "an id given as tokens must be an array of strings")
      toks.add e.getStr
    rcSlotMark & toks.join(rcTokSep)
  else: fail(where, "an id must be a string or an array of tokens")

proc readMember(s: Stmt, m: Member, n: JsonNode, where: string) =
  let at = where & "." & m.name
  proc want(kind: JsonNodeKind) =
    if n.kind != kind: fail(where, "'" & m.name & "' must be " & kindName(kind) & ", found " &
                                   kindName(n.kind))
  case m.kind
  of mkVar:
    if n.kind == JString:
      if n.getStr.len == 0: fail(where, "'" & m.name & "' must not be empty")
      `textSlot=`(s, m.slot, n.getStr)
      `textSlot=`(s, keyBeside(m.slot), n.getStr)
    else:
      members(n, at, [], ["name", "id", "unidentified"])
      if "name" in n: `textSlot=`(s, m.slot, str(n, "name", at))
      if "id" in n: `textSlot=`(s, keyBeside(m.slot), readId(n["id"], at))
      elif not flag(n, "unidentified", at):
        fail(at, "a variable without an 'id' is written as its name, or is marked 'unidentified'")
  of mkId: `textSlot=`(s, m.slot, readId(n, at))
  of mkText:
    want(JString)
    `textSlot=`(s, m.slot, n.getStr)
  of mkInt:
    want(JInt)
    `intSlot=`(s, m.slot, n.getInt)
  of mkWord:
    want(JString)
    let word = m.words.find(n.getStr)
    if word < 0 or n.getStr.len == 0:
      var known: seq[string]
      for x in m.words:
        if x.len > 0: known.add "\"" & x & "\""
      fail(where, "'" & m.name & "' must be one of " & known.join(", "))
    `intSlot=`(s, m.slot, word)
  of mkBit:
    want(JBool)
    if n.getBool: `intSlot=`(s, m.slot, s.intSlot(m.slot) or (1 shl m.bit))
  of mkList:
    want(JArray)
    var parts: seq[string]
    for e in n.elems:
      if e.kind != JString: fail(where, "'" & m.name & "' must be an array of strings")
      if m.sep in e.getStr: fail(where, "an entry of '" & m.name & "' holds a separator")
      parts.add e.getStr
    `textSlot=`(s, m.slot, parts.join(m.sep))
  of mkPlaces:
    want(JArray)
    var places: seq[string]
    for e in n.elems:
      if e.kind != JArray: fail(where, "'" & m.name & "' must be an array of token arrays")
      var toks: seq[string]
      for x in e.elems:
        if x.kind != JString: fail(where, "'" & m.name & "' must be an array of token arrays")
        toks.add x.getStr
      places.add toks.join(rcTokSep)
    `textSlot=`(s, m.slot, places.join(rcPathSep))
  of mkRecords:
    want(JArray)
    var all = ""
    for k, e in n.elems:
      let atRec = at & "[" & $k & "]"
      members(e, atRec, [], m.words)
      var parts: seq[string]
      for x in m.words:
        if x notin e: break
        if e[x].kind != JString: fail(atRec, "'" & x & "' must be a string")
        if m.sep in e[x].getStr or m.sub in e[x].getStr:
          fail(atRec, "'" & x & "' holds a separator")
        parts.add e[x].getStr
      if parts.len != e.len: fail(atRec, "a member is missing before the last one given")
      if k > 0 and not m.terminated: all.add m.sep
      all.add parts.join(m.sub)
      if m.terminated: all.add m.sep
    `textSlot=`(s, m.slot, all)

proc readOp(op: string, n: JsonNode, where: string): Stmt =
  ## The instruction of a table operation, or nil when `op` is none.
  for spec in opTable:
    if spec.op != op: continue
    var required = @["op", "line"]
    var optional: seq[string]
    for m in spec.members:
      if m.optional: optional.add m.name else: required.add m.name
    members(n, where, required, optional)
    result = Stmt(line: num(n, "line", where), kind: stInstr, ik: spec.ik)
    for m in spec.members:
      if m.name in n: readMember(result, m, n[m.name], where)
    return

proc writeOp(s: Stmt): JsonNode =
  ## A table operation. Read back it has to be the same instruction, operand by operand: one the
  ## table has no member for is refused, never left out.
  for spec in opTable:
    if spec.ik != s.ik: continue
    result = %*{"op": spec.op, "line": s.line}
    for m in spec.members:
      var node: JsonNode
      case m.kind
      of mkVar:
        let (name, key) = (s.textSlot(m.slot), s.textSlot(keyBeside(m.slot)))
        if name.len == 0 and key.len == 0: (if m.optional: continue)
        if name.len > 0 and name == key: node = %name
        else:
          node = newJObject()
          if name.len > 0: node["name"] = %name
          if key.len > 0: node["id"] = idNode(key) else: node["unidentified"] = %true
      of mkId:
        if s.textSlot(m.slot).len == 0: continue
        node = idNode(s.textSlot(m.slot))
      of mkText:
        if s.textSlot(m.slot).len == 0 and m.optional: continue
        node = %s.textSlot(m.slot)
      of mkInt:
        if s.intSlot(m.slot) == 0 and m.optional: continue
        node = %s.intSlot(m.slot)
      of mkWord:
        if s.intSlot(m.slot) notin 0 .. m.words.high: cannot($s.ik & " of an unknown form")
        node = %m.words[s.intSlot(m.slot)]
      of mkBit:
        if (s.intSlot(m.slot) and (1 shl m.bit)) == 0: continue
        node = %true
      of mkList:
        if s.textSlot(m.slot).len == 0: continue
        node = %s.textSlot(m.slot).split(m.sep)
      of mkPlaces:
        if s.textSlot(m.slot).len == 0: continue
        node = newJArray()
        for p in s.textSlot(m.slot).split(rcPathSep): node.add %p.split(rcTokSep)
      of mkRecords:
        var text = s.textSlot(m.slot)
        if text.len == 0: continue
        if m.terminated and text.endsWith(m.sep): text.setLen(text.len - m.sep.len)
        node = newJArray()
        for rec in text.split(m.sep):
          let e = newJObject()
          let parts = rec.split(m.sub)
          if parts.len > m.words.len: cannot($s.ik & " with an unknown record")
          for k, x in parts: e[m.words[k]] = %x
          node.add e
      result[m.name] = node
    var back: Stmt
    try: back = readOp(spec.op, result, "")
    except IrFormatError as e: cannot($s.ik & " (line " & $s.line & "): " & e.msg)
    if (back.a, back.b, back.aKey, back.bKey, back.cKey) != (s.a, s.b, s.aKey, s.bKey, s.cKey) or
       (back.off, back.off2, back.off3) != (s.off, s.off2, s.off3):
      cannot($s.ik & " with an operand its operation has no member for (line " & $s.line & ")")
    return
  cannot($s.ik & " (line " & $s.line & ")")

# --- facts ---------------------------------------------------------------------------------
#
# Plain records of the IR — a declared invariant, what a condition proves, an advisory — are
# written by their own field names: a member that is left out has the value a fresh one has
# (false, 0, "", empty).

proc writeFact[T](v: T): JsonNode =
  when T is bool or T is int or T is string: result = %v
  elif T is HashSet:
    var items: seq[typeof(for x in v: x)]
    for x in v: items.add x
    items.sort()
    result = %items
  elif T is Table:
    result = newJObject()
    for k, x in v: result[k] = writeFact(x)
  elif T is seq:
    result = newJArray()
    for x in v: result.add writeFact(x)
  else:
    result = newJObject()
    for name, x in fieldPairs(v):
      if x != default(typeof(x)): result[name] = writeFact(x)

proc readFact[T](n: JsonNode, into: var T, where: string) =
  proc want(kind: JsonNodeKind) =
    if n.kind != kind: fail(where, "expected " & kindName(kind) & ", found " & kindName(n.kind))
  when T is bool:
    want(JBool)
    into = n.getBool
  elif T is int:
    want(JInt)
    into = n.getInt
  elif T is string:
    want(JString)
    into = n.getStr
  elif T is HashSet:
    want(JArray)
    for k, e in n.elems:
      var x: typeof(for y in into: y)
      readFact(e, x, where & "[" & $k & "]")
      into.incl x
  elif T is Table:
    want(JObject)
    for k, e in n:
      var x: typeof(for y in into.values: y)
      readFact(e, x, where & "." & k)
      into[k] = x
  elif T is seq:
    want(JArray)
    for k, e in n.elems:
      var x: typeof(into[0])
      readFact(e, x, where & "[" & $k & "]")
      into.add x
  else:
    want(JObject)
    for key in n.keys:
      var known = false
      for name, x in fieldPairs(into):
        if name == key: known = true
      if not known: fail(where, "unknown member '" & key & "'")
    for name, x in fieldPairs(into):
      if name in n: readFact(n[name], x, where & "." & name)

template writeFields(into: JsonNode, o: untyped, wanted: untyped) =
  ## The `facts` member: the named fields of `o` that hold anything.
  block:
    let facts = newJObject()
    for name, x in fieldPairs(o):
      when name in wanted:
        if x != default(typeof(x)): facts[name] = writeFact(x)
    if facts.len > 0: into["facts"] = facts

template readFields(n: JsonNode, o: untyped, wanted: untyped, where: string) =
  if "facts" in n:
    let facts = n["facts"]
    members(facts, where & ".facts", [], wanted)
    for name, x in fieldPairs(o):
      when name in wanted:
        if name in facts: readFact(facts[name], x, where & ".facts." & name)

proc tableOperations*(): seq[tuple[op: string, members: seq[string]]] =
  ## The operations of the table and their members, for comparing the document with it.
  for spec in opTable:
    var names: seq[string]
    for m in spec.members: names.add m.name
    result.add (spec.op, names)
