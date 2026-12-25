## libclang front-end: lower real C / C++ into the same `Program` IR the
## temporal engine consumes (ir.nim). The analysis engine stays untouched —
## only the source of `Program` changes (mini parser vs. this).
##
## Scope (Phase 1): straight-line code + if/else within a function body, the
## resource registry from `@mem` comment annotations, alias/interior tracking,
## and escape via `@move`-annotated calls. The goal is to run the t01–t17 cases
## on real C and reproduce the engine's verdicts.

import std/[tables, strutils, sets, os, sequtils, algorithm]
import ir, clang, cfront_core, cfront_annotations, contract_share
import annotations/registry   # generic contract lookups for the resolver
import effect_facts

# --- token helpers ----------------------------------------------------------

proc firstTokenSpelling(ctx: Ctx, c: CXCursor): string =
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
  if n > 0:
    let arr = cast[ptr UncheckedArray[CXToken]](toks)
    result = $clang_getTokenSpelling(ctx.tu, arr[0])
  clang_disposeTokens(ctx.tu, toks, n)

const cBinaryOps = [
  "=", "==", "!=", "<", ">", "<=", ">=", "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>",
  "&&", "||", ",", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>="]

proc binOperator(ctx: Ctx, c: CXCursor): string =
  ## The operator spelling of a BinaryOperator, recovered from its tokens (libclang-14 exposes
  ## no direct accessor): the punctuation lying between the two operands' source offsets.
  ##
  ## Inside a MACRO expansion there are no usable offsets — libclang collapses every cursor in
  ## an expansion onto the invocation, so both operands report the same span and the extent
  ## tokenises to a run that starts at the operand in the macro DEFINITION and reaches the
  ## invocation. The offset filter therefore found no operator at all for anything written in a
  ## macro. Three things went with it, and C keeps its error-path cleanup in exactly such a
  ## macro: the ASSIGNMENT (a release written the house way, `pivots = Relinquish(pivots);`, is
  ## an assignment — unlowered, so the release was invisible and the memory it freed was
  ## reported leaked: 4 such claims in ImageMagick's matrix.c); the NULL GUARD around it; and
  ## `p = realloc(p, n)`, which never drew the OOM-overwrite finding it draws everywhere else.
  ## In the degenerate case the token run still BEGINS with this expression, so the operator is
  ## the first punctuation at bracket depth zero — the top-level operator of any well-formed
  ## C expression, compound conditions included.
  ##
  ## For `p = new struct S` libclang-14 reports no valid end for the new-expression, and so no
  ## valid extent for the assignment, which then tokenises to nothing. In that case only the
  ## tokens from the start of the left operand to the start of the right one are read — the
  ## operator lies between them.
  let kids = collectChildren(c)
  if kids.len < 2: return ""
  let lhsEnd = endOffset(kids[0])
  var rhsLoc = clang_getRangeStart(clang_getCursorExtent(kids[1]))
  if lineOf(rhsLoc) == 0: rhsLoc = clang_getCursorLocation(kids[1])   # the new-expression itself
  let rhsStart = offsetOf(rhsLoc)
  var toks: ptr CXToken
  var n: cuint
  let ext = clang_getCursorExtent(c)
  if lineOf(clang_getRangeStart(ext)) == 0 and rhsStart > lhsEnd:
    clang_tokenize(ctx.tu, clang_getRange(clang_getRangeStart(clang_getCursorExtent(kids[0])),
                                          rhsLoc),
                   addr toks, addr n)
  else:
    clang_tokenize(ctx.tu, ext, addr toks, addr n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  if rhsStart > lhsEnd:
    for i in 0 ..< int(n):
      if clang_getTokenKind(arr[i]) == tkPunctuation:
        let s = offsetOf(clang_getTokenLocation(ctx.tu, arr[i]))
        if s >= lhsEnd and s < rhsStart:
          result = $clang_getTokenSpelling(ctx.tu, arr[i])
          break
  else:
    # The token run still BEGINS with this expression, so the operator is the first punctuation
    # at bracket depth ZERO that is neither a bracket nor a leading unary sign. That is exactly
    # the top-level operator of `LHS op RHS` for any well-formed C expression, so the compound
    # forms a cleanup macro is built from are recovered too — `(a == NULL) || (b == NULL)`
    # returns `||`, not the inner `==`.
    const prefixes = ["*", "&", "-", "+", "!", "~", "++", "--"]
    var depth = 0
    var i = 0
    while i < int(n) and clang_getTokenKind(arr[i]) == tkPunctuation and
          $clang_getTokenSpelling(ctx.tu, arr[i]) in prefixes: inc i
    while i < int(n):
      if clang_getTokenKind(arr[i]) == tkPunctuation:
        let t = $clang_getTokenSpelling(ctx.tu, arr[i])
        if t in ["(", "[", "{"]: inc depth
        elif t in [")", "]", "}"]: dec depth
        elif depth == 0:
          # Only a real C binary operator counts. A macro that takes ARGUMENTS maps its
          # expansion's cursors onto the INVOCATION including the argument list, so the run
          # begins at the macro name and the first depth-zero punctuation is the `;` or `,`
          # after it — a token that is not an operator at all. Rejecting those keeps such
          # statements exactly as unrecognised as they were, rather than lowering them as
          # something they are not.
          if t in cBinaryOps: result = t
          break
      inc i
  clang_disposeTokens(ctx.tu, toks, n)

proc intLiteralValue(ctx: Ctx, c: CXCursor): int =
  let s = firstTokenSpelling(ctx, c)
  try: result = parseInt(s.strip())
  except ValueError: result = 0

proc advancesTrackedPointer(ctx: Ctx, c: CXCursor): tuple[name, key: string] =
  ## If `c` advances a TRACKED pointer in place — `p++` / `++p` / `p--` / `--p`
  ## (a UnaryOperator) or `p += n` / `p -= n` (a CompoundAssign) — return that
  ## pointer's (display, USR). Advancing a heap pointer makes it an INTERIOR
  ## pointer: it no longer addresses the allocation's start, so a later `free(p)`
  ## is FREE_INTERIOR (CWE-761, free not at start of buffer). Only tracked owned
  ## pointers qualify — an `int` loop counter `i++` is irrelevant. ("","") if not
  ## such an advance.
  let k = clang_getCursorKind(c)
  if k == ckUnaryOperator:
    # token-scan for ++ / -- (covers both prefix and postfix forms)
    var toks: ptr CXToken
    var n: cuint
    clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
    let arr = cast[ptr UncheckedArray[CXToken]](toks)
    var isPlusMinus = false
    for i in 0 ..< int(n):
      let s = $clang_getTokenSpelling(ctx.tu, arr[i])
      if s == "++" or s == "--": isPlusMinus = true; break
    clang_disposeTokens(ctx.tu, toks, n)
    if isPlusMinus:
      for kid in collectChildren(c):
        let o = unwrap(kid)
        if clang_getCursorKind(o) == ckDeclRefExpr:
          let key = referencedUsr(o)
          if ctx.tracked.getOrDefault(key, false): return (spelling(o), key)
  elif k == ckCompoundAssign:
    let op = ctx.binOperator(c)
    if op == "+=" or op == "-=":
      let kids = collectChildren(c)
      if kids.len >= 1:
        let l = unwrap(kids[0])
        if clang_getCursorKind(l) == ckDeclRefExpr:
          let key = referencedUsr(l)
          if ctx.tracked.getOrDefault(key, false): return (spelling(l), key)
  ("", "")

proc advanceStep(ctx: Ctx, c: CXCursor): int =
  ## The CONSTANT amount a self-advance moves a pointer by — `p += 255` -> +255, `p -= 255` ->
  ## -255, `p++` -> +1, `p--` -> -1 — or `offsetUnknown` when the step is not a compile-time
  ## constant. Only the STEP is computed here: the running total is per-PATH and belongs to the
  ## engine, which merges it at every join. A total kept here would add up
  ## `if (c) p += 8; else p -= 8;` in source order and call the result 0 on both branches.
  let k = clang_getCursorKind(c)
  if k == ckUnaryOperator:
    var toks: ptr CXToken
    var n: cuint
    clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
    defer: clang_disposeTokens(ctx.tu, toks, n)
    let arr = cast[ptr UncheckedArray[CXToken]](toks)
    for i in 0 ..< int(n):
      let t = $clang_getTokenSpelling(ctx.tu, arr[i])
      if t == "++": return 1
      if t == "--": return -1
    return offsetUnknown
  if k == ckCompoundAssign:
    let op = ctx.binOperator(c)
    let kids = collectChildren(c)
    if kids.len >= 2 and (op == "+=" or op == "-="):
      let v = constIntValue(unwrap(kids[1]))
      if v.known: return (if op == "-=": -int(v.value) else: int(v.value))
  offsetUnknown

# --- statement lowering -----------------------------------------------------

proc lowerBody(ctx: var Ctx, body: seq[CXCursor]): seq[Stmt]

proc emit(ik: InstrKind, line: int, a = "", b = "", off = 0,
          aKey = "", bKey = "", off2 = 0, cKey = "", off3 = 0): Stmt =
  Stmt(line: line, kind: stInstr, ik: ik, a: a, b: b, aKey: aKey, bKey: bKey,
       off: off, off2: off2, cKey: cKey, off3: off3)

proc pointsIntoLocal(ctx: Ctx, v: CXCursor): tuple[yes: bool, disp: string] =
  ## Does expression `v` evaluate to a pointer into a function-local (stack)
  ## object? Three decidable shapes, all flow-insensitive:
  ##   `&local`            — address-of an automatic local
  ##   `localArray`        — a local array name decays to a stack pointer
  ##   `p` (p is localAddr)— a copy of a pointer already known to point local
  ## A `static` / `extern` local is excluded (its storage outlives the call).
  let u = unwrap(v)
  let k = clang_getCursorKind(u)
  if k == ckUnaryOperator and ctx.firstTokenSpelling(u) == "&":
    let kids = collectChildren(u)
    if kids.len >= 1:
      let o = unwrap(kids[0])
      if clang_getCursorKind(o) == ckDeclRefExpr and referencedUsr(o) in ctx.localVars:
        return (true, spelling(o))
      # `&local.field` / `&localArray[i]` — the address of a PART of a stack object is as
      # dangling as the address of the whole one. Only a VALUE base counts: `&p->field` where
      # `p` is a local POINTER is the address of a member of whatever `p` points at, which is
      # not this frame's storage.
      if clang_getCursorKind(o) in [ckMemberRefExpr, ckArraySubscriptExpr]:
        let mk = collectChildren(o)
        if mk.len >= 1:
          let base = unwrap(mk[0])
          if clang_getCursorKind(base) == ckDeclRefExpr and
             referencedUsr(base) in ctx.localVars and
             not ($clang_getTypeSpelling(clang_getCursorType(base))).strip.endsWith("*"):
            return (true, spelling(base))
  elif k == ckDeclRefExpr:
    let key = referencedUsr(u)
    if key in ctx.localArrayVars or key in ctx.localAddrVars:
      return (true, spelling(u))
  (false, "")

proc fieldPath(c: CXCursor): tuple[key, disp: string] =
  ## A one-level field path `base->field` / `base.field` where base is a plain
  ## variable, as a tracking key (base USR + "::" + field) and a display name.
  ## Empty for nested paths or non-variable bases (kept bounded, no aliasing).
  let kind = clang_getCursorKind(c)
  if kind == ckArraySubscriptExpr:
    # `arr[2]` with a CONSTANT index on a plain variable is a field path too — element `[2]` of
    # the array (Juliet 66: `dataArray[2] = data; sink(dataArray)`). A variable index is not.
    let kids = collectChildren(c)
    if kids.len >= 2:
      let base = unwrap(kids[0])
      let idx = constIntValue(unwrap(kids[1]))
      if clang_getCursorKind(base) == ckDeclRefExpr and idx.known:
        let el = "[" & $idx.value & "]"
        return (referencedUsr(base) & "::" & el, spelling(base) & el)
    return ("", "")
  if kind != ckMemberRefExpr: return ("", "")
  let kids = collectChildren(c)
  if kids.len >= 1:
    let base = unwrap(kids[0])
    if clang_getCursorKind(base) == ckDeclRefExpr:
      let field = spelling(c)
      return (referencedUsr(base) & "::" & field, spelling(base) & "->" & field)
  # a member of the enclosing class inside its own member function — `this->f`, or the
  # implicit-this `f` (no variable base): keyed `this::f`, the identity ownerRef and the
  # constructor / destructor bookkeeping use (a raw member allocated in a ctor: ctorAllocs)
  if kids.len == 0 or clang_getCursorKind(unwrap(kids[0])) == ckCXXThisExpr:
    let field = spelling(c)
    return ("this::" & field, "this->" & field)
  ("", "")

proc pointeeSlot(ctx: Ctx, c: CXCursor): tuple[key, disp: string] =
  ## `*p` where `p` is a plain variable: the slot its POINTEE occupies, keyed like any other
  ## field path (`<p usr>::*`). This is what an `@frees(*p)` / `@borrows(*p)` contract binds
  ## inside the callee — the `T**` out-parameter sink, where the obligation that arrives is on
  ## the pointed-to object and not on the pointer that carries it.
  if clang_getCursorKind(c) != ckUnaryOperator or ctx.firstTokenSpelling(c) != "*": return ("", "")
  let kids = collectChildren(c)
  if kids.len != 1: return ("", "")
  let base = unwrap(kids[0])
  if clang_getCursorKind(base) != ckDeclRefExpr: return ("", "")
  let bk = referencedUsr(base)
  # A pointer COPIED from the contracted one (`char **p = (char **)v`) derefs to the same
  # object, so it resolves to the slot the contract was seeded on rather than a fresh one.
  if not ctx.tracked.getOrDefault(bk & "::*", false) and bk in ctx.pointeeAlias:
    return (ctx.pointeeAlias[bk], "*" & spelling(base))
  (bk & "::*", "*" & spelling(base))

proc fieldBaseInfo(c: CXCursor): tuple[key: string, isLocal: bool] =
  ## The base variable of a one-level field path `base->field` / `base.field`: its USR key,
  ## and whether it is a function-LOCAL declaration (`ckVarDecl`, i.e. NOT a parameter — a
  ## parameter names the caller's struct, whose field is the caller's obligation). Empty key
  ## for nested paths or a non-variable base. Lets the leak scan resolve a field origin back
  ## to its container to decide whether the container carries the obligation away (escapes /
  ## is the caller's) or leaves the field to leak at scope exit (#2b).
  let kind = clang_getCursorKind(c)
  if kind != ckMemberRefExpr and not (kind == ckArraySubscriptExpr and fieldPath(c).key.len > 0):
    return ("", false)
  let kids = collectChildren(c)
  if kids.len >= 1:
    let base = unwrap(kids[0])
    if clang_getCursorKind(base) == ckDeclRefExpr:
      let isLocal = clang_getCursorKind(clang_getCursorReferenced(base)) == ckVarDecl
      return (referencedUsr(base), isLocal)
  ("", false)

proc deepMemberKey(c: CXCursor): tuple[key, disp: string] =
  ## TYPE-CONFUSION: a possibly-NESTED member access `n->u.i` keyed `<n-USR>::u.i` (and a
  ## one-level `n->tag` as `<n-USR>::tag`). Walks member refs down to a plain-variable base;
  ## "" for a non-variable base. Matches resolveFieldPathExpr so a `@variant` operand and the
  ## access produce the same key.
  if clang_getCursorKind(c) != ckMemberRefExpr: return ("", "")
  var members: seq[string]
  var cur = unwrap(c)
  for _ in 0 ..< 8:
    if clang_getCursorKind(cur) != ckMemberRefExpr: break
    members.add spelling(cur)
    let kids = collectChildren(cur)
    if kids.len == 0: return ("", "")
    cur = unwrap(kids[0])
  if clang_getCursorKind(cur) != ckDeclRefExpr: return ("", "")
  var path = ""
  for j in countdown(members.high, 0):
    if path.len > 0: path.add "."
    path.add members[j]
  (referencedUsr(cur) & "::" & path, spelling(cur) & "->" & path)

proc allocSizeArgIndex(callee: string): int =
  ## SPATIAL: the child index (kids[0] is the callee ref) of the argument that gives
  ## the allocation's element/byte count, for the builtin allocators. -1 = none.
  case callee
  of "malloc", "calloc": 1        # malloc(size) / calloc(count, size) — count is arg0
  of "realloc", "aligned_alloc": 2  # realloc(p, size) / aligned_alloc(align, size)
  else: -1

proc allocCountSym(ctx: Ctx, sizeExpr: CXCursor): tuple[symKey, symDisp: string] =
  ## SPATIAL: extract the COUNT identifier from an allocation-size expression so a later
  ## `idx < n` bound naming the same identifier can be matched to the buffer. Handles a
  ## bare `n` and `n * sizeof(T)` / `sizeof(T) * n` (the count operand). Identity only —
  ## no arithmetic — so an unrecognised size yields no symbol (the buffer stays "unknown
  ## size" = RED, never a false GREEN).
  let e = unwrap(sizeExpr)
  if clang_getCursorKind(e) == ckDeclRefExpr and isIntegerType(e):
    return (referencedUsr(e), spelling(e))
  if clang_getCursorKind(e) == ckBinaryOperator and ctx.binOperator(e) == "*":
    let kids = collectChildren(e)
    if kids.len == 2:
      let a = unwrap(kids[0])
      let b = unwrap(kids[1])
      let aCount = clang_getCursorKind(a) == ckDeclRefExpr and isIntegerType(a) and
                   not constIntValue(a).known
      let bCount = clang_getCursorKind(b) == ckDeclRefExpr and isIntegerType(b) and
                   not constIntValue(b).known
      if aCount and not bCount: return (referencedUsr(a), spelling(a))
      if bCount and not aCount: return (referencedUsr(b), spelling(b))
  ("", "")

proc scalarTerm(ctx: Ctx, c: CXCursor): tuple[ok: bool, key, disp: string] =
  ## SPATIAL: a scalar-integer LEAF that the bounds pass tracks by identity — a
  ## local / parameter variable, or a one-level field read `s->len` (keyed by its
  ## field path). A field read is untrusted exactly like a parameter (a parser reads
  ## lengths / offsets straight out of a struct), so making it a tracked value closes
  ## the silent gap where `buf[s->idx]` / `memcpy(.., s->len)` reached a sink unchecked.
  let u = unwrap(c)
  if clang_getCursorKind(u) == ckDeclRefExpr and isIntegerType(u):
    return (true, referencedUsr(u), spelling(u))
  if clang_getCursorKind(u) == ckMemberRefExpr and isIntegerType(u):
    let (fk, fd) = fieldPath(u)
    if fk.len > 0: return (true, fk, fd)
  (false, "", "")

proc parseLinear(ctx: Ctx, c: CXCursor): tuple[ok: bool, key, disp: string, off: int] =
  ## SPATIAL: read an expression as a simple linear form `term + k` / `term - k` / a bare
  ## `term` / a pure constant, where a `term` is a variable or a field read (scalarTerm).
  ## Returns ok=false for anything else (a product, a call, two variables, …) so a bound
  ## built on it is not asserted. `key` empty + ok = a pure constant `off`. This lets
  ## bounds and index/length expressions carry a `±k` offset (the look-ahead idiom
  ## `pos + 4 <= len`, the neighbour access `buf[i + 1]`).
  let u = unwrap(c)
  let cv = constIntValue(u)
  if cv.known: return (true, "", "", int(cv.value))
  let t = ctx.scalarTerm(u)
  if t.ok: return (true, t.key, t.disp, 0)
  if clang_getCursorKind(u) == ckBinaryOperator:
    let op = ctx.binOperator(u)
    if op == "+" or op == "-":
      let kids = collectChildren(u)
      if kids.len == 2:
        let l = unwrap(kids[0]); let r = unwrap(kids[1])
        let lc = constIntValue(l); let rc = constIntValue(r)
        let lt = ctx.scalarTerm(l); let rt = ctx.scalarTerm(r)
        if lt.ok and rc.known:
          return (true, lt.key, lt.disp, (if op == "+": int(rc.value) else: -int(rc.value)))
        if op == "+" and rt.ok and lc.known:
          return (true, rt.key, rt.disp, int(lc.value))
  (false, "", "", 0)

proc assignedFnName(ctx: Ctx, value: CXCursor): string =
  ## If `value` is `f` or `&f` referencing a FUNCTION declaration, its name; else "" (v3 stage 4).
  var e = unwrap(value)
  if clang_getCursorKind(e) == ckUnaryOperator and ctx.firstTokenSpelling(e) == "&":
    let kids = collectChildren(e)
    if kids.len >= 1: e = unwrap(kids[0])
  if clang_getCursorKind(e) == ckDeclRefExpr and
     clang_getCursorKind(clang_getCursorReferenced(e)) == ckFunctionDecl:
    return spelling(e)
  ""

proc lowerExprCalls(ctx: var Ctx, c: CXCursor, outp: var seq[Stmt])
  ## Forward decl: defined after lowerCall (which it calls); lowerAssign below needs it.
proc addCallEdge(ctx: var Ctx, call: CXCursor, callee: string, line: int, how: CallKind)
proc lowerCall(ctx: var Ctx, call: CXCursor, line: int, outp: var seq[Stmt])
  ## Forward decl: the call's effects (lowerCallCore) plus its unwinding exit; defined after them.

proc raiiBaseName(typeSpelling: string): string =
  ## `const ns::kir_owned_scalar<std::uint32_t> &` -> `kir_owned_scalar`: strip template
  ## arguments, cv / reference / pointer decorations and namespace qualifiers to the bare
  ## class name the `@raii` binding recorded.
  var s = typeSpelling
  let lt = s.find('<')
  if lt >= 0: s = s[0 ..< lt]
  s = s.replace("const ", "").replace("struct ", "").replace("class ", "")
  s = s.strip(chars = {' ', '&', '*'})
  let sep = s.rfind("::")
  if sep >= 0: s = s[sep + 2 .. ^1]
  s.strip

proc pointeeRecordName(c: CXCursor): string =
  ## `Cluster *c` -> "Cluster": the record a declaration's POINTER type points at, stripped of
  ## `struct` / cv decoration and typedef aliasing, so `@list <Type>` can be matched against it.
  ## Empty for a non-pointer, or a pointer to something that is not a record.
  let t = clang_getCursorType(c)
  if clang_getCanonicalType(t).kind != tyPointer: return ""
  let spelled = raiiBaseName($clang_getTypeSpelling(t))
  if spelled.len > 0: return spelled
  raiiBaseName($clang_getTypeSpelling(clang_getCanonicalType(t)))

proc qualName(c: CXCursor): string =
  ## `Class::method` for a member function (its semantic parent is a class / struct / class
  ## template — also for an out-of-line definition); "" for a free function. Contracts on a
  ## member function are stored under this key, so `action` of two classes never collide.
  let p = clang_getCursorSemanticParent(c)
  let pk = clang_getCursorKind(p)
  if pk == ckClassDecl or pk == ckStructDecl or pk == ckClassTemplate or pk == ckUnionDecl:
    return spelling(p) & "::" & spelling(c)
  ""

proc constructedClassOf(e: CXCursor): string =
  ## The class an initializer / RHS constructs: `new Derived` (the new-expression's type),
  ## or a constructor call `Derived(...)` (the constructor's class). "" otherwise.
  let u = unwrap(e)
  let k = clang_getCursorKind(u)
  if k == ckCXXNewExpr:
    return raiiBaseName($clang_getTypeSpelling(clang_getCursorType(u)))
  if k == ckCallExpr and clang_getCursorKind(clang_getCursorReferenced(u)) == ckConstructor:
    return spelling(clang_getCursorSemanticParent(clang_getCursorReferenced(u)))
  ""

proc classDefOfPointee(e: CXCursor): CXCursor =
  ## The class definition a pointer expression points to (`Base *b` -> Base's definition), or a
  ## null cursor when the pointee is not a class / struct whose definition is in view.
  let t = clang_getPointeeType(clang_getCanonicalType(clang_getCursorType(e)))
  let d = clang_getCursorDefinition(clang_getTypeDeclaration(clang_getCanonicalType(t)))
  let k = clang_getCursorKind(d)
  if k == ckClassDecl or k == ckStructDecl: d else: clang_getNullCursor()

proc hasVirtualDestructor(cls: CXCursor, depth = 0): bool =
  ## Is the destructor of class `cls` virtual — declared `virtual` here, or inherited from a base
  ## whose destructor is (an overriding destructor is virtual whether or not it says so)?
  if depth > 32 or clang_Cursor_isNull(cls) != 0: return false
  for ch in collectChildren(cls):
    let k = clang_getCursorKind(ch)
    if k == ckDestructor and clang_CXXMethod_isVirtual(ch) != 0: return true
    if k == ckCXXBaseSpecifier:
      let b = clang_getCursorDefinition(clang_getTypeDeclaration(
                clang_getCanonicalType(clang_getCursorType(ch))))
      if hasVirtualDestructor(b, depth + 1): return true
  false

proc newClassUsr(e: CXCursor): string =
  ## The class a `new` expression constructs (`new Derived(...)` -> Derived's USR), "" otherwise.
  let u = unwrap(e)
  if clang_getCursorKind(u) != ckCXXNewExpr: return ""
  let d = classDefOfPointee(u)
  if clang_Cursor_isNull(d) != 0: "" else: usr(d)

proc ownerRef(c: CXCursor): tuple[has: bool, key, disp: string] =
  ## The owner HANDLE an RAII operation acts on: a plain variable (`up`), or a one-level field
  ## path on a variable (`h.p` / `h->p` — an owner living in a struct field), keyed like every
  ## other field path (`<baseUSR>::field`) so an owner field has one identity everywhere.
  let e = unwrap(c)
  if clang_getCursorKind(e) == ckDeclRefExpr: return (true, referencedUsr(e), spelling(e))
  if clang_getCursorKind(e) == ckMemberRefExpr:
    let (fk, fd) = fieldPath(e)
    if fk.len > 0: return (true, fk, fd)
    # a field of the enclosing class inside its own member function — `this->p`, or the
    # implicit-this `p` (a MemberRefExpr with no variable base). Keyed `this::p`, the identity
    # fnVisitor seeds for every owner field at method entry.
    let kids = collectChildren(e)
    if kids.len == 0 or clang_getCursorKind(unwrap(kids[0])) == ckCXXThisExpr:
      let field = spelling(e)
      return (true, "this::" & field, "this->" & field)
  (false, "", "")

proc stdMoveOperand(c: CXCursor): tuple[has: bool, key, disp: string] =
  ## `std::move(v)` with `v` an owner handle -> that handle. The standard rvalue cast is a KNOWN
  ## vocabulary form (like `free`), not an inference: for a move-only owner it IS the ownership
  ## transfer (KIR's OwnershipConsume emits exactly this). Recognised by spelling `move` on a
  ## callee whose USR lives in namespace std (`@N@std@`). `std::forward<T>(v)` is the same cast
  ## where the instance's `T` makes its result an rvalue, and none where it is an lvalue.
  let e = unwrap(c)
  if clang_getCursorKind(e) == ckCallExpr and
     (spelling(e) == "move" or (spelling(e) == "forward" and
        clang_getCanonicalType(clang_getCursorResultType(clang_getCursorReferenced(e))).kind ==
          tyRValueReference)) and
     ("@N@std@" in referencedUsr(e)) and clang_Cursor_getNumArguments(e) == 1:
    # one argument: the rvalue cast. The three-argument `std::move` is the algorithm that
    # moves a range, and its first argument is an iterator that stays what it was.
    let mk = collectChildren(e)
    if mk.len >= 2: return ownerRef(mk[1])
  (false, "", "")

const movedValueType = movedValueResource
  ## The owner class every followed class-type value is entered under.

const movedValueResets = ["clear", "assign", "operator=", "reset", "emplace"].toHashSet
  ## Member functions of the STANDARD LIBRARY's classes that have no precondition and leave the
  ## value in a known state: after one of them a moved-from value is a value again. A class of
  ## the program is given a value again by assignment only — what its own `clear` does is not
  ## something its name tells.

proc collectMoveCandidates(ctx: var Ctx, c: CXCursor) =
  ## Every variable or parameter of a class type that a `std::move` under `c` names. What a
  ## moved-from object holds is whatever its class's move operations left, which the language
  ## does not define, so nothing can be expected of reading it. Left out:
  ##   * owners (`unique_ptr`, `shared_ptr`, declared `@raii` classes, structs holding them) —
  ##     they are followed as owners already;
  ##   * plain old data — moving it is copying it, and the source keeps its value;
  ##   * a class declared `@valid_after_move` — it defines the state a moved-from object has.
  let e = unwrap(c)
  if stdMoveOperand(e).has:
    let mk = collectChildren(e)
    if mk.len >= 2 and clang_getCursorKind(unwrap(mk[1])) == ckDeclRefExpr:
      let d = clang_getCursorReferenced(unwrap(mk[1]))
      if clang_getCursorKind(d) in {ckVarDecl, ckParmDecl}:
        var t = clang_getCanonicalType(clang_getCursorType(d))
        if t.kind == 103 or t.kind == 104:           # an lvalue / rvalue reference: what it names
          t = clang_getCanonicalType(clang_getPointeeType(t))
        let name = raiiBaseName($clang_getTypeSpelling(t))
        if t.kind == 105 and clang_isPODType(t) == 0 and    # 105: a record (class / struct)
           name notin ctx.raiiTypes and name notin ctx.structOwnerFields and
           name notin ctx.validAfterMoveTypes:
          ctx.moveCandidates.incl usr(d)
  for ch in collectChildren(c): ctx.collectMoveCandidates(ch)

proc valueRead(outp: var seq[Stmt], disp, key: string, line: int) =
  ## One read of a followed value per statement position: an expression reached by two
  ## lowering routes still reads the value once.
  for i in countdown(outp.high, 0):
    if outp[i].kind != stInstr or outp[i].line != line: break
    if outp[i].ik in {ikMove, ikRaiiMove} and outp[i].aKey == key: break
    if outp[i].ik == ikUse and outp[i].aKey == key: return
  outp.add emit(ikUse, line, a = disp, aKey = key)

proc valueReadsOutsideCalls(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## The followed class-type values an expression names outside any call — `&s`, `c ? s
  ## : t` — are read there. Calls are left to the call lowering, which reads their operands.
  let e = unwrap(c)
  let k = clang_getCursorKind(e)
  if k == ckCallExpr or k == ckLambdaExpr: return
  if k == ckDeclRefExpr:
    if ctx.raiiVars.getOrDefault(referencedUsr(e), "") == movedValueType:
      outp.valueRead(spelling(e), referencedUsr(e), startLine(e))
    return
  for ch in collectChildren(e): ctx.valueReadsOutsideCalls(ch, outp)

proc ownedOperandsIn(ctx: Ctx, c: CXCursor): seq[tuple[key, disp: string]] =
  ## The owner handles an initializer / constructor argument list moves INTO a new owner: a
  ## `std::move(v)` — directly, or inside the move-constructor wrapper libclang reports as a
  ## CallExpr spelled with the class name (children = all arguments, no callee-ref) — and a plain
  ## RAW handle given to an owner constructor (`unique_ptr<T> up(p)`: the owner takes p). A plain
  ## handle whose own type is an owner class (`shared_ptr<T> b = a`, a struct holding owners) is
  ## a COPY — a second live handle, never a move (a move-only owner does not compile there).
  ## Callers route each through moveOwner, which filters by what is actually tracked.
  var e = unwrap(c)
  while clang_getCursorKind(e).int == 128 and collectChildren(e).len > 0:
    e = unwrap(collectChildren(e)[^1])            # `P(q)`: what the temporary is built from
  let sm = stdMoveOperand(e)
  if sm.has: return @[(sm.key, sm.disp)]
  if clang_getCursorKind(e) == ckCallExpr and
     clang_getCursorKind(clang_getCursorReferenced(e)) == ckConstructor:
    for ck in collectChildren(e):
      let ism = stdMoveOperand(ck)
      if ism.has: result.add (ism.key, ism.disp)
      elif clang_getCursorKind(unwrap(ck)).int == 128: result.add ctx.ownedOperandsIn(ck)
      else:
        let r = ownerRef(ck)
        if not r.has: continue
        let ty = raiiBaseName($clang_getTypeSpelling(clang_getCursorType(unwrap(ck))))
        if ty in ctx.raiiTypes or ty in ctx.structOwnerFields: continue   # a copy, not a move
        result.add (r.key, r.disp)

proc moveOwner(ctx: var Ctx, key, disp: string, line: int, outp: var seq[Stmt]) =
  ## Move an owner handle out. A struct variable that HOLDS owner fields (`std::move(h)`) moves
  ## every one of its owner fields; a tracked owner (or owner field) moves itself. An untracked
  ## handle is not an owner here and is left alone.
  if key in ctx.structOwnerVars:
    for f in ctx.structOwnerVars[key]:
      outp.add emit(ikMove, line, a = f.disp, aKey = f.key)
  elif ctx.tracked.getOrDefault(key, false):
    outp.add emit(ikMove, line, a = disp, aKey = key)

proc memberCallOn(c: CXCursor): tuple[has: bool, meth, key, disp: string] =
  ## `obj.meth(...)` on an owner handle (a variable or a one-level field path): a CallExpr whose
  ## callee is a member function and whose callee child is a MemberRefExpr on the object. The
  ## library-seam accessors (`up.get()` / `up.release()` / `up.reset(p)`) are read from this shape.
  let e = unwrap(c)
  if clang_getCursorKind(e) == ckCallExpr and
     clang_getCursorKind(clang_getCursorReferenced(e)) == ckCXXMethod:
    let mk = collectChildren(e)
    if mk.len >= 1 and clang_getCursorKind(unwrap(mk[0])) == ckMemberRefExpr:
      let mkids = collectChildren(unwrap(mk[0]))
      if mkids.len >= 1:
        let r = ownerRef(mkids[0])
        if r.has: return (true, spelling(e), r.key, r.disp)
  (false, "", "", "")

proc memberPointer(call: CXCursor): tuple[has: bool, obj, pointer: CXCursor] =
  ## `(obj.*m)(…)` / `(p->*m)(…)`: the object and the pointer to member a call goes through.
  let kids = collectChildren(call)
  if clang_getCursorKind(call) != ckCallExpr or kids.len == 0: return
  let callee = unwrap(kids[0])
  if clang_getCursorKind(callee) != ckBinaryOperator: return
  let sides = collectChildren(callee)
  if sides.len == 2: result = (true, sides[0], sides[1])

proc constMemberFunction(e: CXCursor, depth = 0): CXCursor =
  ## The member function a pointer to member names wherever it is read: `&C::f`, cast to select
  ## an overload or not, or a constant initialised with one. A null cursor for any other: what a
  ## variable that can change holds at a call is not known from its declaration.
  result = clang_getNullCursor()
  if depth > 8: return
  var u = unwrap(e)
  while clang_getCursorKind(u).int in [124, 128]:       # static_cast / T(…)
    let kids = collectChildren(u)
    if kids.len == 0: return
    u = unwrap(kids[^1])
  let kids = collectChildren(u)
  case clang_getCursorKind(u)
  of ckUnaryOperator:
    if kids.len == 1:
      let m = clang_getCursorReferenced(unwrap(kids[0]))
      if clang_getCursorKind(m) == ckCXXMethod: return m
  of ckDeclRefExpr:
    let d = clang_getCursorDefinition(clang_getCursorReferenced(u))
    if clang_Cursor_isNull(d) == 0 and clang_getCursorKind(d) == ckVarDecl and
       clang_isConstQualifiedType(clang_getCursorType(d)) != 0:
      let init = collectChildren(d)
      if init.len > 0: return constMemberFunction(init[^1], depth + 1)
  else: discard

proc calledDecl(call: CXCursor): CXCursor =
  ## The declaration a call names, through a constant pointer to member too.
  result = clang_getCursorReferenced(call)
  if clang_Cursor_isNull(result) != 0 or clang_getCursorKind(result) notin
     [ckFunctionDecl, ckCXXMethod, ckConstructor, ckDestructor, ckConversionFunction,
      ckFunctionTemplate]:
    let mp = memberPointer(call)
    if mp.has: result = constMemberFunction(mp.pointer)

proc dispatchesElsewhere(ctx: Ctx, call, target: CXCursor): bool =
  ## Can the function that runs be another than `target`? A virtual member function called on an
  ## object whose class is not known exactly.
  const finalAttr = 404
  if clang_getCursorKind(target) != ckCXXMethod or clang_CXXMethod_isVirtual(target) == 0:
    return false
  for c in [target, clang_getCursorSemanticParent(target)]:
    for ch in collectChildren(c):
      if clang_getCursorKind(ch).int == finalAttr: return false
  if memberPointer(call).has: return true
  let kids = collectChildren(call)
  if kids.len == 0: return true
  var obj = unwrap(kids[0])
  if clang_getCursorKind(obj) == ckMemberRefExpr:
    let parts = collectChildren(obj)
    for p in parts:
      if clang_getCursorKind(p) == ckTypeRef: return false        # `b.Base::f()`
    if parts.len == 0: return true                                # on `this`
    obj = unwrap(parts[0])
  if clang_getCursorKind(obj) != ckDeclRefExpr: return true
  if ctx.dynType.getOrDefault(referencedUsr(obj)) ==
     spelling(clang_getCursorSemanticParent(target)): return false
  clang_getCanonicalType(clang_getCursorType(clang_getCursorReferenced(obj))).kind != tyRecord

const releasedResName = "unique_ptr::released"

proc ownsAtExit(ctx: Ctx, e, ret: CXCursor): bool =
  ## Does the expression name a local variable or a parameter taken by value, of the function the
  ## `return` leaves? What a lambda captured by reference lives on after the lambda returns.
  if clang_getCursorKind(e) != ckDeclRefExpr: return false
  let d = clang_getCursorReferenced(e)
  if clang_getCanonicalType(clang_getCursorType(d)).kind != tyRecord: return false
  for l in ctx.lambdaSpans:
    if startOffset(ret) >= l.first and startOffset(ret) < l.last and
       not (startOffset(d) >= l.first and startOffset(d) < l.last): return false
  clang_getCursorKind(d) == ckParmDecl or
    (clang_getCursorKind(d) == ckVarDecl and hasAutomaticStorage(d))

proc deletesItsObject(owner: CXCursor): bool =
  ## Is it a `std::unique_ptr` with the deleter of the library? What another one does is not known.
  let t = clang_getCanonicalType(clang_getCursorType(owner))
  clang_Type_getNumTemplateArguments(t) == 2 and
    spelling(clang_getTypeDeclaration(clang_Type_getTemplateArgumentAsType(t, 1))) == "default_delete"

proc isCopied(ctx: Ctx, key: string): bool =
  ## Is naming the variable `key`, without `std::move`, a copy that leaves it what it holds? A class
  ## value is copied, and so is a shared owner; a pointer passes on the object it points to.
  let owner = ctx.raiiVars.getOrDefault(key)
  owner == movedValueType or owner in ["shared_ptr", "weak_ptr"]

proc callsStd(call: CXCursor): bool =
  ## Is what `call` calls declared in namespace std?
  let d = calledDecl(call)
  clang_Cursor_isNull(d) == 0 and "@N@std@" in usr(d)

proc releasesItself(t: CXType, ctx: Ctx, depth = 0): bool =
  ## Does the end of an object of type `t` release everything it holds? A smart pointer, an `@raii`
  ## class, and whatever is made of such only. A raw pointer in it is somebody's to release.
  let c = clang_getCanonicalType(t)
  if depth > 8 or c.kind == tyPointer: return false
  if c.kind == 112: return releasesItself(clang_getArrayElementType(c), ctx, depth + 1)
  if c.kind != tyRecord: return c.kind notin [tyLValueReference, 104]
  let name = raiiBaseName($clang_getTypeSpelling(c))
  if name != movedValueType and name in ctx.raiiTypes: return true
  let decl = clang_getTypeDeclaration(c)
  if "@N@std@" in usr(decl):
    for i in 0 ..< int(clang_Type_getNumTemplateArguments(c)):
      let a = clang_Type_getTemplateArgumentAsType(c, cuint(i))
      if a.kind == 0: continue                    # a value, as the size of a `std::array`
      if spelling(clang_getTypeDeclaration(a)) in ["allocator", "default_delete"]: continue
      if not releasesItself(a, ctx, depth + 1): return false
    return true
  for m in collectChildren(decl):
    if clang_getCursorKind(m) in [ckFieldDecl, ckCXXBaseSpecifier] and
       not releasesItself(clang_getCursorType(m), ctx, depth + 1): return false
  true

proc ensureReleasedResource(ctx: var Ctx) =
  ## The raw pointer a built-in owner hands out through `.release()` is a KNOWN resource kind
  ## (koichiro's own vocabulary, like the owner itself): freed by `delete`. Registered so that a
  ## released pointer that nobody frees is a definite LEAK, not merely an undeclared resource.
  if releasedResName notin ctx.prog.resources:
    ctx.prog.resources[releasedResName] = Resource(name: releasedResName, freeId: "delete",
                                                   freeIds: @["delete"],
                                                   ownerId: "", sizeId: "", declLine: 0)

proc addrStoreTarget(ctx: Ctx, e: CXCursor): tuple[has: bool, key, disp: string] =
  ## `*dataPtr` where `dataPtr = &data` was recorded (addrOf): the LOCAL `data` itself — the
  ## store `*dataPtr = x` assigns it, the read `y = *dataPtr` copies it (Juliet 32).
  let u = unwrap(e)
  if clang_getCursorKind(u) != ckUnaryOperator or ctx.firstTokenSpelling(u) != "*": return (false, "", "")
  let bk = collectChildren(u)
  if bk.len < 1 or clang_getCursorKind(unwrap(bk[0])) != ckDeclRefExpr: return (false, "", "")
  let pk = referencedUsr(unwrap(bk[0]))
  if pk notin ctx.addrOf: return (false, "", "")
  (true, ctx.addrOf[pk].key, ctx.addrOf[pk].disp)

proc cursorTokens(ctx: Ctx, c: CXCursor): seq[string] =
  ## The spellings of every token in the cursor's extent.
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
  defer: clang_disposeTokens(ctx.tu, toks, n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  for i in 0 ..< int(n): result.add $clang_getTokenSpelling(ctx.tu, arr[i])

proc foldCond(ctx: Ctx, c: CXCursor): tuple[known: bool, value: int64] =
  ## A condition's compile-time value, if it has one: a constant expression (constIntValue),
  ## a file-scope `static` integer variable PROVABLY constant in this TU (foldedStatics), a
  ## `static` function whose whole body is `return <const>;` (foldedFns), and comparisons /
  ## logical connectives over those. Sound: a `static` object or function is invisible outside
  ## the TU, and the pre-scan admits a variable only if nothing in the TU assigns, increments
  ## or takes the address of it — so its value IS its initialiser. Anything else is unknown, so
  ## a genuine runtime branch is never folded away.
  let v = constIntValue(c)
  if v.known: return v
  let u = unwrap(c)
  case clang_getCursorKind(u)
  of ckDeclRefExpr:
    let k = referencedUsr(u)
    if k in ctx.foldedStatics: return (true, ctx.foldedStatics[k])
  of ckCallExpr:
    let k = referencedUsr(u)
    if k in ctx.foldedFns and collectChildren(u).len <= 1: return (true, ctx.foldedFns[k])
  of ckUnaryOperator:
    if ctx.firstTokenSpelling(u) == "!":
      let kids = collectChildren(u)
      if kids.len == 1:
        let a = ctx.foldCond(kids[0])
        if a.known: return (true, (if a.value == 0: 1'i64 else: 0'i64))
  of ckBinaryOperator:
    let kids = collectChildren(u)
    if kids.len == 2:
      let op = ctx.binOperator(u)
      let a = ctx.foldCond(kids[0])
      let b = ctx.foldCond(kids[1])
      if a.known and b.known:
        case op
        of "==": return (true, (if a.value == b.value: 1'i64 else: 0'i64))
        of "!=": return (true, (if a.value != b.value: 1'i64 else: 0'i64))
        of "<":  return (true, (if a.value < b.value: 1'i64 else: 0'i64))
        of "<=": return (true, (if a.value <= b.value: 1'i64 else: 0'i64))
        of ">":  return (true, (if a.value > b.value: 1'i64 else: 0'i64))
        of ">=": return (true, (if a.value >= b.value: 1'i64 else: 0'i64))
        of "&&": return (true, (if a.value != 0 and b.value != 0: 1'i64 else: 0'i64))
        of "||": return (true, (if a.value != 0 or b.value != 0: 1'i64 else: 0'i64))
        else: discard
  else: discard
  (false, 0'i64)

proc forCondCursor(ctx: Ctx, c: CXCursor, kids: seq[CXCursor],
                   bodyCur: CXCursor, hasBody: bool): tuple[found, absent: bool, cur: CXCursor] =
  ## A `for`'s controlling condition. libclang lists a ForStmt's children in source order with
  ## no marker saying which is init / cond / inc, so the header's own semicolons place them: the
  ## condition is the child starting between the first and the second `;` of `for (…;…;…)`.
  ## `absent` is `for (…; ; …)` — no condition clause at all. Neither flag is set for a header
  ## that does not tokenize into three clauses (a macro-hidden loop), so nothing is folded there.
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
  defer: clang_disposeTokens(ctx.tu, toks, n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  var depth = 0
  var semis: seq[int]                       # source offsets of the header's top-level `;`
  for i in 0 ..< int(n):
    case $clang_getTokenSpelling(ctx.tu, arr[i])
    of "(": inc depth
    of ")":
      dec depth
      if depth == 0: break
    of ";":
      if depth == 1:
        semis.add offsetOf(clang_getTokenLocation(ctx.tu, arr[i]))
        if semis.len == 2: break
    else: discard
  if semis.len < 2: return (false, false, c)
  for ch in kids:
    if hasBody and clang_equalCursors(ch, bodyCur) != 0: continue
    let so = startOffset(ch)
    if so > semis[0] and so < semis[1]: return (true, false, ch)
  (false, true, c)

proc clearsItsTest(ctx: Ctx, cond, body: CXCursor): bool =
  ## `while (go) { …; go = 0; }`: every turn that comes to its end has set the local that the
  ## test reads to zero, so there is no second one. Holds for a local nothing else can write —
  ## its address is not taken, and it is not handed on where it could be taken by reference —
  ## and a body whose end is reached only through the assignment.
  let v = unwrap(cond)
  if clang_getCursorKind(v) != ckDeclRefExpr: return false
  let decl = clang_getCursorReferenced(v)
  if clang_getCursorKind(decl) != ckVarDecl and clang_getCursorKind(decl) != ckParmDecl: return false
  if clang_getCursorKind(decl) == ckVarDecl and not hasAutomaticStorage(decl): return false
  if not isIntegerType(decl) or
     clang_isVolatileQualifiedType(clang_getCanonicalType(clang_getCursorType(decl))) != 0:
    return false
  let key = usr(decl)
  proc names(e: CXCursor): bool =
    let u = unwrap(e)
    clang_getCursorKind(u) == ckDeclRefExpr and usr(clang_getCursorReferenced(u)) == key
  proc mentions(n: CXCursor): bool =
    if names(n): return true
    for ch in collectChildren(n):
      if mentions(ch): return true
  proc jumps(n: CXCursor): bool =
    if clang_getCursorKind(n) in [ckContinueStmt, ckGotoStmt, ckIndirectGotoStmt, ckLabelStmt]: return true
    for ch in collectChildren(n):
      if jumps(ch): return true
  proc reachable(ctx: Ctx, n: CXCursor): bool =
    ## Can something other than an assignment by name come to write it?
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr or k == 215: return mentions(n)     # 215: inline assembly
    let kids = collectChildren(n)
    if k == ckUnaryOperator and kids.len == 1 and names(kids[0]) and ctx.firstTokenSpelling(n) == "&":
      return true
    if ctx.isCpp and k in [ckCallExpr, ckVarDecl, ckInitListExpr]:
      for ch in kids:
        if names(ch): return true
    for ch in kids:
      if ctx.reachable(ch): return true
  if clang_getCursorKind(body) != ckCompoundStmt or jumps(body): return false
  let stmts = collectChildren(body)
  var cleared = -1
  for i, st in stmts:
    if clang_getCursorKind(st) != ckBinaryOperator or ctx.binOperator(st) != "=": continue
    let kids = collectChildren(st)
    if kids.len == 2 and names(kids[0]):
      let value = constIntValue(kids[1])
      if value.known and value.value == 0: cleared = i
  if cleared < 0: return false
  for i in cleared + 1 ..< stmts.len:
    if mentions(stmts[i]): return false
  not ctx.reachable(clang_getCursorSemanticParent(decl))

proc loopTripFacts(ctx: Ctx, c: CXCursor, k: cint, kids: seq[CXCursor],
                   bodyCur: CXCursor, hasBody: bool):
                   tuple[atLeastOnce, contExits, atMostOnce: bool] =
  ## What a loop's controlling test says about how often its body runs, when that test has a
  ## compile-time value (see foldCond: an absent condition, a literal, a TU-private `static
  ## const`, a comparison of those). Anything not provably constant is a genuine 0+-trip loop
  ## and gets none of these.
  ##
  ##   `while (1)` / `for (;;)`  — enters unconditionally, and `continue` always re-enters, so
  ##                               the loop is left only by break / goto / return.
  ##   `do … while (cond)`       — enters unconditionally; `continue` jumps to the test, which
  ##                               may be false, so it is an exit edge too.
  ##   `do … while (0)`          — the standard multi-statement macro wrapper: runs exactly once.
  ##   `while (go) { …; go = 0; }` — runs at most once (see clearsItsTest).
  ##
  ## Without the first, `while (1) { p = malloc(…); … break; }` reads as "the allocation may be
  ## skipped and the release may never run" — a leak the program cannot produce. Without the
  ## last, `do { … free(p); } while (0)` reads as a double free of itself across a back edge
  ## that does not exist.
  var cond: CXCursor
  var hasCond = false
  var noCond = false
  case k
  of ckDoStmt:
    # children are [body, cond]
    if kids.len >= 2 and not (hasBody and clang_equalCursors(kids[^1], bodyCur) != 0):
      cond = kids[^1]; hasCond = true
    let cv = (if hasCond: ctx.foldCond(cond) else: (known: false, value: 0'i64))
    return (true, not (cv.known and cv.value != 0), cv.known and cv.value == 0)
  of ckWhileStmt:
    # children are [cond, body]; a C++ condition-variable declaration never folds.
    if kids.len >= 2: cond = kids[^2]; hasCond = true
  of ckForStmt:
    let fc = ctx.forCondCursor(c, kids, bodyCur, hasBody)
    cond = fc.cur; hasCond = fc.found; noCond = fc.absent
  else: discard
  let constTrue = noCond or (hasCond and (let cv = ctx.foldCond(cond); cv.known and cv.value != 0))
  (constTrue, false, not constTrue and k == ckWhileStmt and hasCond and hasBody and
                     ctx.clearsItsTest(cond, bodyCur))

const stdContainers = [
  ## The standard sequence / associative containers, as a BUILT-IN vocabulary item (like
  ## unique_ptr / malloc): one holding RAW pointers releases nothing when it dies, so an owned
  ## pointer put into a local one leaks at scope exit unless something takes it out. A user
  ## class is NOT assumed to behave this way (its destructor may well delete the elements) —
  ## passing an owned pointer to one stays the ordinary uncontracted escape.
  "vector", "list", "deque", "set", "multiset", "unordered_set", "unordered_multiset",
  "stack", "queue", "priority_queue", "array", "forward_list",
  "map", "multimap", "unordered_map", "unordered_multimap"].toHashSet

const containerAdders = ["push_back", "push_front", "emplace_back", "emplace_front",
                         "insert", "emplace", "push"].toHashSet
const containerReaders = ["operator[]", "at", "front", "back", "top"].toHashSet

proc containerSlot(ctx: Ctx, obj: CXCursor): tuple[has: bool, key, disp: string] =
  ## The synthetic element slot of a STANDARD container object: `<objKey>::[]`, one slot for
  ## all its elements (index-insensitive — `v[0]` and `v[1]` share it, so koichiro never claims a
  ## precise per-element fact it cannot know).
  let r = ownerRef(obj)
  if not r.has: return (false, "", "")
  let tn = raiiBaseName($clang_getTypeSpelling(clang_getCursorType(unwrap(obj))))
  if tn notin stdContainers: return (false, "", "")
  (true, r.key & "::[]", r.disp & "[]")

proc containerObjectOf(e: CXCursor): CXCursor =
  ## The object a container accessor call acts on: `v[i]` / `v.at(i)` is a member CallExpr whose
  ## first child is a MemberRefExpr on the object (or, for `operator[]`, the object itself).
  let kids = collectChildren(e)
  if kids.len == 0: return e
  let first = unwrap(kids[0])
  if clang_getCursorKind(first) == ckMemberRefExpr:
    let mk = collectChildren(first)
    if mk.len >= 1: return mk[0]
  first

proc containerStoreTarget(ctx: Ctx, lhs: CXCursor):
    tuple[has: bool, slotKey, slotDisp, baseKey: string] =
  ## `m[k] = p` — an assignment THROUGH a standard container's element accessor: the container's
  ## element slot, and the container variable it belongs to.
  if clang_getCursorKind(lhs) != ckCallExpr or spelling(lhs) notin containerReaders:
    return (false, "", "", "")
  let obj = containerObjectOf(lhs)
  let slot = ctx.containerSlot(obj)
  if not slot.has: return (false, "", "", "")
  (true, slot.key, slot.disp, ownerRef(obj).key)

proc holdsMemoryOp(ctx: Ctx, c: CXCursor): bool =
  ## Does this subtree allocate or release? (a `new` / `delete`, an allocator or a declared
  ## deallocator call). Decides whether an unmodelled construct is inert or must be refused.
  let k = clang_getCursorKind(c)
  if k == ckCXXNewExpr or k == ckCXXDeleteExpr: return true
  if k == ckCallExpr and (spelling(c) in allocators or spelling(c) in ctx.deallocators): return true
  for ch in collectChildren(c):
    if ctx.holdsMemoryOp(ch): return true
  false

proc declSaysNothrow(ctx: Ctx, decl: CXCursor): bool =
  ## A `noexcept(<expr>)` specification libclang reports only as "computed" — it does not
  ## evaluate the expression. Read the declaration's own tokens for the two forms that are
  ## literally true: `noexcept(true)`, and glibc's `__THROW` / `__THROWNL` (which expand to
  ## it and mark every libc function — malloc / free / memcpy ...). Anything else stays "may
  ## throw" (default-red: `noexcept(false)` or a dependent expression is not a proof).
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(decl), addr toks, addr n)
  defer: clang_disposeTokens(ctx.tu, toks, n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  var words: seq[string]
  for i in 0 ..< int(n): words.add $clang_getTokenSpelling(ctx.tu, arr[i])
  for i, w in words:
    if w == "__THROW" or w == "__THROWNL": return true
    if w == "noexcept" and i + 3 < words.len and words[i + 1] == "(" and
       words[i + 2] == "true" and words[i + 3] == ")":
      return true
  false

proc normExcType(s: string): string =
  ## An exception type for handler matching: canonical, minus const / volatile / reference
  ## decoration and spacing — `const std::bad_alloc &` and `std::bad_alloc` are the same catch.
  var t = s.replace("const ", "").replace("volatile ", "").replace("&", "")
  t.strip

proc catchType(ctx: Ctx, catchStmt: CXCursor): string =
  ## What a `catch` clause names: "..." for `catch (...)` (the `...` token — libclang exposes no
  ## exception-declaration kind for it), else the caught type — from the exception declaration
  ## cursor when there is one (canonical, so a typedef / `using` resolves), or from the tokens
  ## between the parentheses for an unnamed `catch (T)`.
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(catchStmt), addr toks, addr n)
  defer: clang_disposeTokens(ctx.tu, toks, n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  var words: seq[string]
  for i in 0 ..< int(n): words.add $clang_getTokenSpelling(ctx.tu, arr[i])
  if words.len >= 3 and words[2] == "...": return "..."
  for k in collectChildren(catchStmt):
    if clang_getCursorKind(k) == ckVarDecl:
      return normExcType($clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(k))))
  var inner: seq[string]
  var i = 2
  while i < words.len and words[i] != ")":
    inner.add words[i]; inc i
  normExcType(inner.join(" "))

proc thrownType(c: CXCursor): string =
  ## The canonical type of a `throw e` operand ("" for a bare re-throw `throw;`).
  let kids = collectChildren(c)
  if kids.len == 0: return ""
  normExcType($clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(unwrap(kids[0])))))

const cLibraryNothrow = [
  ## Functions of the C standard library that call nothing of the program's: memory, strings,
  ## characters and conversions. C++ requires that they do not throw ([res.on.exception.handling]);
  ## glibc says so on each declaration, the libraries of macOS and Windows do not. The functions
  ## that take a callback (`qsort`, `bsearch`) and those that do input or output are not here.
  "malloc", "calloc", "realloc", "free", "aligned_alloc", "abort", "_Exit", "getenv",
  "abs", "labs", "llabs", "div", "ldiv", "lldiv", "rand", "srand",
  "atoi", "atol", "atoll", "atof", "strtol", "strtoul", "strtoll", "strtoull", "strtod",
  "strtof", "strtold",
  "memcpy", "memmove", "memset", "memcmp", "memchr",
  "strlen", "strcmp", "strncmp", "strcoll", "strxfrm", "strcpy", "strncpy", "strcat", "strncat",
  "strchr", "strrchr", "strstr", "strspn", "strcspn", "strpbrk", "strtok", "strerror",
  "wcslen", "wcscmp", "wcsncmp", "wcscpy", "wcsncpy", "wcscat", "wcsncat", "wcschr", "wcsrchr",
  "wcsstr", "wcsspn", "wcscspn", "wcspbrk", "wcstok", "wcstol", "wcstoul", "wcstoll",
  "wcstoull", "wcstod", "wcstof", "wmemcpy", "wmemmove", "wmemset", "wmemcmp", "wmemchr",
  "isalnum", "isalpha", "isblank", "iscntrl", "isdigit", "isgraph", "islower", "isprint",
  "ispunct", "isspace", "isupper", "isxdigit", "tolower", "toupper",
  "sprintf", "snprintf", "vsprintf", "vsnprintf", "sscanf", "vsscanf",
]

proc isCLibraryNothrow(decl: CXCursor): bool =
  ## Is this the C library's own declaration of one of the functions above? It is declared in
  ## a system header, outside any namespace or class, under that name.
  if clang_getCursorKind(decl) != ckFunctionDecl: return false
  if clang_Location_isInSystemHeader(clang_getCursorLocation(decl)) == 0: return false
  if clang_getCursorKind(clang_getCursorSemanticParent(decl)) in
     [ckNamespace, ckClassDecl, ckStructDecl]: return false
  spelling(decl) in cLibraryNothrow

proc mayThrow(ctx: Ctx, call: CXCursor): bool =
  ## Can control leave the caller through this call by unwinding? C++ with exceptions on
  ## only. The proof is the callee's DECLARED exception specification, read from the
  ## referenced declaration (`noexcept`, `throw()`, `__attribute__((nothrow))`, a literally
  ## true computed form) or the `@nothrow` vouch on its name, or that the callee is a function
  ## of the C library the language says does not throw. No specification = may throw:
  ## declared, not inferred from the callee's body.
  if not ctx.exceptionsOn: return false
  let r = calledDecl(call)
  if spelling(call) in ctx.nothrowFuncs or spelling(r) in ctx.nothrowFuncs: return false
  if isCLibraryNothrow(r): return false
  case int(clang_getCursorExceptionSpecificationType(r))
  of 1, 4, 9: false                       # throw() / noexcept / nothrow attribute
  of 5: not ctx.declSaysNothrow(r)        # noexcept(expr): only a literally-true form counts
  else: true                              # none / dynamic / unevaluated / not a function

proc newMayThrow(ctx: Ctx, e: CXCursor): bool =
  ## A plain `new T(...)` may throw std::bad_alloc; `new (std::nothrow) T(...)` returns null.
  ## `@nothrow(new)` declares the project's allocation-failure policy — OOM terminates, `new`
  ## never unwinds — so every plain `new` counts as nothrow without rewriting each site.
  if not ctx.exceptionsOn or "new" in ctx.nothrowFuncs: return false
  for k in collectChildren(e):
    if spelling(unwrap(k)) == "nothrow": return false
  true

proc scanMayThrow(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## The unwinding exits inside an expression whose ownership effects are NOT lowered (an
  ## RAII owner's initializer: `auto sp = std::make_shared<int>(1)`, `unique_ptr<int> up(new
  ## int)`) — a factory or `new` that throws assigns nothing, but every raw owner already
  ## held is lost on that path, so the exits are still emitted.
  let u = unwrap(c)
  let k = clang_getCursorKind(u)
  if k == ckCallExpr and ctx.mayThrow(u):
    outp.add emit(ikMayThrow, startLine(u), a = spelling(u))
  elif k == ckCXXNewExpr and ctx.newMayThrow(u):
    outp.add emit(ikMayThrow, startLine(u), a = "new")
  for ch in collectChildren(u): ctx.scanMayThrow(ch, outp)

proc indirectFnptr(call: CXCursor): tuple[isIndirect: bool, usr, disp: string] =
  ## If `call` goes THROUGH a function pointer (a var / param fnptr, or a struct-field fnptr), the
  ## pointer's decl USR (what `@calls` binds to) + display; else isIndirect=false. A DIRECT call
  ## (callee references a ckFunctionDecl) is not indirect. (v3 stage 4.)
  let kids = collectChildren(call)
  if kids.len == 0: return (false, "", "")
  # a CONSTRUCTOR call's children are all ARGUMENTS (no callee-ref child): its first argument
  # is the source object, never a function pointer being called through
  if clang_getCursorKind(clang_getCursorReferenced(call)) == ckConstructor: return (false, "", "")
  var callee = unwrap(kids[0])
  # `(*fp)(x)` is `fp(x)`: dereferencing a function pointer is a no-op in C, and the explicit
  # form is what allocator macros expand to (zlib's ZALLOC, and the same shape elsewhere)
  while clang_getCursorKind(callee) == ckUnaryOperator:
    let inner = collectChildren(callee)
    if inner.len != 1: break
    callee = unwrap(inner[0])
  case clang_getCursorKind(callee)
  of ckDeclRefExpr:
    let rk = clang_getCursorKind(clang_getCursorReferenced(callee))
    if rk == ckVarDecl or rk == ckParmDecl:            # a function-pointer variable / parameter
      return (true, referencedUsr(callee), spelling(callee))
  of ckMemberRefExpr:
    if clang_getCursorKind(clang_getCursorReferenced(callee)) == ckFieldDecl:  # a fnptr FIELD `c->cb`
      return (true, referencedUsr(callee), spelling(callee))
  else: discard
  (false, "", "")

proc isFuncLikeKind(k: auto): bool =
  ## Every cursor kind that is a function-like DEFINITION carrying a body: a free function, a
  ## member function (ctor / dtor / method / conversion), or a function template (its
  ## uninstantiated body is still a real AST and lowers like any other). Anything here that
  ## the collector skipped would be a body koichiro never looked at — silently GREEN.
  k == ckFunctionDecl or k == ckCXXMethod or k == ckConstructor or k == ckDestructor or
  k == ckConversionFunction or k == ckFunctionTemplate

const
  longjmpCallees = ["longjmp", "_longjmp", "siglongjmp", "__builtin_longjmp", "__longjmp_chk"]
    ## the C library's non-local jumps (glibc's fortified `longjmp` is `__longjmp_chk`)
  setjmpCallees = ["setjmp", "_setjmp", "sigsetjmp", "__sigsetjmp", "__builtin_setjmp"]
    ## ... and the calls that set a landing site (glibc's `setjmp` macro expands to `_setjmp`)

proc trustedTargets(ctx: Ctx, usr: string): HashSet[string] =
  ## The declared `@calls` set of a function pointer, if every store into it keeps the set. A set
  ## that a store breaks says nothing about where a call through the pointer goes.
  if usr in ctx.fnptrBroken: return
  ctx.fnptrTargets.getOrDefault(usr)

proc longjmpKind(ctx: Ctx, call: CXCursor): int =
  ## Can control leave the caller through this call by a non-local jump? 2: always (`longjmp`
  ## itself); 1: it may (the callee is declared `@longjmps`, by name or on its declaration, or
  ## a function pointer whose `@calls` targets include one); 0: no. Declared, not inferred:
  ## an undeclared callee is taken to return, and its own body is what must declare it.
  let r = clang_getCursorReferenced(call)
  let name = spelling(call)
  if name in longjmpCallees or spelling(r) in longjmpCallees: return 2
  if name in ctx.longjmpFuncs or spelling(r) in ctx.longjmpFuncs or
     qualName(r) in ctx.longjmpFuncs:
    return 1
  let ind = indirectFnptr(call)
  if ind.isIndirect:
    for t in ctx.trustedTargets(ind.usr):
      if t in ctx.longjmpFuncs or t in longjmpCallees: return 1
  0

proc exprText(ctx: Ctx, c: CXCursor): string =
  ## An expression as written, whitespace dropped — how two jmp_buf expressions are compared.
  ctx.cursorTokens(c).join("")

proc argsAfter(toks: seq[string], start: int): seq[string] =
  ## The arguments of the first parenthesised list at or after token `start`.
  var open = -1
  for i in start ..< toks.len:
    if toks[i] == "(": open = i; break
  if open < 0: return
  var depth = 0
  var cur = ""
  for i in open + 1 ..< toks.len:
    let t = toks[i]
    if t in ["(", "[", "{"]: inc depth
    elif t in [")", "]", "}"]:
      if depth == 0:
        if cur.len > 0 or result.len > 0: result.add cur
        return
      dec depth
    elif t == "," and depth == 0:
      result.add cur; cur = ""; continue
    cur.add t

proc writtenArgs(ctx: Ctx, call: CXCursor): seq[string] =
  ## A call's arguments as written at the call site, whitespace dropped. Read from the call's
  ## own tokens rather than from each argument's cursor: when the call or an argument is a macro
  ## (glibc's `setjmp`, libpng's `png_jmpbuf`), an argument's extent can point into the macro's
  ## definition instead of the source the programmer wrote.
  argsAfter(ctx.cursorTokens(call), 0)

proc longjmpTarget(ctx: Ctx, call: CXCursor, kind: int): string =
  ## The jmp_buf a call jumps to, as written at this call ("" when not declared): `longjmp`'s
  ## first argument, or the callee's declared target with `$N` and its parameter names replaced
  ## by this call's arguments.
  let args = ctx.writtenArgs(call)
  if kind == 2: return (if args.len > 0: args[0] else: "")
  let r = clang_getCursorReferenced(call)
  var tmpl = ""
  for key in [spelling(call), spelling(r), qualName(r)]:
    if key in ctx.longjmpTargets:
      tmpl = ctx.longjmpTargets[key]
      break
  if tmpl.len == 0: return ""
  var params: seq[string]
  for ch in collectChildren(r):
    if clang_getCursorKind(ch) == ckParmDecl: params.add spelling(ch)
  var i = 0
  while i < tmpl.len:
    let ch = tmpl[i]
    if ch == '$' and i + 1 < tmpl.len and tmpl[i + 1].isDigit:
      var j = i + 1
      while j < tmpl.len and tmpl[j].isDigit: inc j
      let k = parseInt(tmpl[i + 1 ..< j]) - 1
      if k < 0 or k >= args.len: return ""          # names an argument the call does not have
      result.add args[k]
      i = j
    elif ch.isAlphaAscii or ch == '_':
      var j = i
      while j < tmpl.len and (tmpl[j].isAlphaNumeric or tmpl[j] == '_'): inc j
      let word = tmpl[i ..< j]
      let k = params.find(word)
      result.add (if k >= 0 and k < args.len: args[k] else: word)
      i = j
    elif ch in Whitespace: inc i
    else:
      result.add ch
      inc i

proc isSetjmpCall(c: CXCursor): bool =
  let u = unwrap(c)
  clang_getCursorKind(u) == ckCallExpr and
    (spelling(u) in setjmpCallees or spelling(clang_getCursorReferenced(u)) in setjmpCallees)

proc landingCondition(ctx: Ctx, ifStmt: CXCursor): tuple[ok: bool, call: CXCursor, thenLands: bool] =
  ## Is this `if` a landing site — a setjmp as its whole condition, in one of the forms the C
  ## standard allows: `setjmp(b)`, `!setjmp(b)`, `setjmp(b) == 0` / `!= 0`? `thenLands`: the
  ## THEN branch is the one a longjmp returns into.
  result.call = ifStmt
  let kids = collectChildren(ifStmt)
  if kids.len < 2: return
  let c = unwrap(kids[0])
  if isSetjmpCall(c): return (true, unwrap(c), true)
  let k = collectChildren(c)
  if clang_getCursorKind(c) == ckUnaryOperator and ctx.firstTokenSpelling(c) == "!" and
     k.len == 1 and isSetjmpCall(k[0]):
    return (true, unwrap(k[0]), false)
  if clang_getCursorKind(c) == ckBinaryOperator and k.len == 2:
    let op = ctx.binOperator(c)
    if op in ["==", "!="]:
      for (call, other) in [(k[0], k[1]), (k[1], k[0])]:
        let v = constIntValue(unwrap(other))
        if isSetjmpCall(call) and v.known and v.value == 0:
          return (true, unwrap(call), op == "!=")

proc switchSetjmp(c: CXCursor): tuple[ok: bool, call: CXCursor] =
  ## Is this `switch` on a setjmp — `switch (setjmp(b))`, the call as its whole condition?
  let kids = collectChildren(c)
  if kids.len >= 2 and isSetjmpCall(kids[0]): return (true, unwrap(kids[0]))
  (false, c)

proc findLandingSites(ctx: var Ctx, body: CXCursor) =
  ## The landing sites of one function body, numbered, with what decides where a jump goes:
  ## the region each one dominates and the loops around it. A setjmp inside a `try` or a
  ## lambda is not one (it stays refused where it is lowered).
  ctx.landingSites = @[]
  var labels = initTable[string, tuple[off, line: int]]()
  var gotos: seq[tuple[off, last: int, name: string]]
  proc walk(ctx: var Ctx, n: CXCursor, regionEnd: int, inTry, switchBody: bool,
            loops: seq[tuple[first, last, line: int]],
            labels: var Table[string, tuple[off, line: int]],
            gotos: var seq[tuple[off, last: int, name: string]]) =
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr: return
    if k == ckLabelStmt: labels[spelling(n)] = (startOffset(n), startLine(n))
    if k == ckGotoStmt:
      gotos.add (startOffset(n), endOffset(n), spelling(clang_getCursorReferenced(n)))
    if not inTry and (k == ckIfStmt or k == ckSwitchStmt):
      var ok = false
      var call = n
      var thenLands = false
      if k == ckIfStmt:
        let lc = ctx.landingCondition(n)
        (ok, call, thenLands) = (lc.ok, lc.call, lc.thenLands)
      else:
        (ok, call) = switchSetjmp(n)
      if ok:
        # the jmp_buf as written: from the statement's own tokens — `setjmp` is usually a
        # macro, and the expanded condition has no source extent of its own to read
        let toks = ctx.cursorTokens(n)
        var at = 0
        while at < toks.len and toks[at] notin setjmpCallees: inc at
        let args = argsAfter(toks, at)
        inc ctx.landingCount
        ctx.landingSites.add LandingSite(id: ctx.landingCount, stmtOff: startOffset(n),
          callOff: startOffset(call), line: startLine(call),
          buf: (if at < toks.len and args.len > 0: args[0] else: ""), thenLands: thenLands,
          regionEnd: regionEnd, loops: loops)
    var inner = loops
    if k in [ckForStmt, ckWhileStmt, ckDoStmt, ckCXXForRangeStmt]:
      inner.add (startOffset(n), endOffset(n), startLine(n))
    let tryHere = inTry or k == ckCXXTryStmt
    let kids = collectChildren(n)
    if k == ckCompoundStmt:
      # a statement runs before the rest of its block — in a switch body, up to the next case
      # label, through which control can enter without it
      for i, ch in kids:
        var e = endOffset(n)
        if switchBody:
          for j in i + 1 ..< kids.len:
            if clang_getCursorKind(kids[j]) in [ckCaseStmt, ckDefaultStmt]:
              e = startOffset(kids[j]); break
        ctx.walk(ch, e, tryHere, false, inner, labels, gotos)
    elif k in [ckCaseStmt, ckDefaultStmt, ckLabelStmt]:
      for ch in kids: ctx.walk(ch, regionEnd, tryHere, false, inner, labels, gotos)
    else:
      for ch in kids:
        ctx.walk(ch, endOffset(ch), tryHere,
                 k == ckSwitchStmt and clang_getCursorKind(ch) == ckCompoundStmt,
                 inner, labels, gotos)
  ctx.walk(body, endOffset(body), false, false, @[], labels, gotos)
  for site in ctx.landingSites.mitems:
    for g in gotos:
      if g.name notin labels: continue
      let l = labels[g.name]
      # a goto back to a label before it is a loop, as `for` is
      if l.off < g.off and site.callOff >= l.off and site.callOff < g.last:
        site.loops.add (l.off, g.last, l.line)
      # a goto from outside the region to a label inside it enters the region past the setjmp
      if l.off > site.callOff and l.off < site.regionEnd and
         (g.off < site.callOff or g.off >= site.regionEnd):
        site.regionEnd = l.off

proc collectJmpLocals(ctx: var Ctx, fn, body: CXCursor) =
  ## The objects a longjmp can leave indeterminate (C11 7.13.2.1): the function's automatic,
  ## non-volatile locals and parameters. Empty when the function has no landing site.
  ctx.jmpLocals = initHashSet[string]()
  if ctx.landingSites.len == 0: return
  proc notVolatile(d: CXCursor): bool =
    clang_isVolatileQualifiedType(clang_getCursorType(d)) == 0
  for p in collectChildren(fn):
    if clang_getCursorKind(p) == ckParmDecl and notVolatile(p): ctx.jmpLocals.incl usr(p)
  proc walk(n: CXCursor, acc: var HashSet[string]) =
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr: return
    if k == ckVarDecl and hasAutomaticStorage(n) and notVolatile(n): acc.incl usr(n)
    for ch in collectChildren(n): walk(ch, acc)
  walk(body, ctx.jmpLocals)

proc jmpLocalEvents(ctx: Ctx, n: CXCursor, top: bool, pre, marks, post: var seq[Stmt]) =
  ## The uses and changes of the function's jump-sensitive locals in one expression or
  ## declaration: `pre` the uses of a value, `marks` the possible changes (both placed before
  ## the statement), `post` the assignments that give a fresh value (placed after it — only
  ## for the statement's own assignment, `top`, which runs whenever the statement completes).
  let u = unwrap(n)
  let k = clang_getCursorKind(u)
  if k == ckLambdaExpr: return
  proc local(ctx: Ctx, e: CXCursor): tuple[key, disp: string] =
    let r = unwrap(e)
    if clang_getCursorKind(r) != ckDeclRefExpr: return ("", "")
    let key = referencedUsr(r)
    if key in ctx.jmpLocals: (key, spelling(r)) else: ("", "")
  proc base(ctx: Ctx, e: CXCursor): tuple[key, disp: string] =
    ## the local a `.field` / `[i]` chain is part of (not through a pointer)
    var r = unwrap(e)
    while true:
      let rk = clang_getCursorKind(r)
      let kids = collectChildren(r)
      if kids.len == 0: break
      if rk == ckArraySubscriptExpr and isArrayType(unwrap(kids[0])): r = unwrap(kids[0])
      elif rk == ckMemberRefExpr and "->" notin ctx.cursorTokens(r): r = unwrap(kids[0])
      else: break
    ctx.local(r)
  case k
  of ckVarDecl:
    let kids = collectChildren(u)
    if kids.len > 0 and clang_isExpression(clang_getCursorKind(kids[^1])) != 0:
      ctx.jmpLocalEvents(kids[^1], false, pre, marks, post)
      if usr(u) in ctx.jmpLocals:
        post.add emit(ikJmpLocalWrite, startLine(u), a = spelling(u), aKey = usr(u), off = 3)
    return
  of ckDeclStmt:
    for d in collectChildren(u): ctx.jmpLocalEvents(d, top, pre, marks, post)
    return
  of ckBinaryOperator, ckCompoundAssign:
    let kids = collectChildren(u)
    if kids.len == 2 and (k == ckCompoundAssign or ctx.binOperator(u) == "="):
      let whole = ctx.local(kids[0])
      let part = (if whole.key.len > 0: whole else: ctx.base(kids[0]))
      if part.key.len > 0:
        if k == ckCompoundAssign or whole.key.len == 0:
          # `x += e` uses the old value; `s.f = e` / `a[i] = e` changes part of the object
          if k == ckCompoundAssign:
            pre.add emit(ikJmpLocalRead, startLine(u), a = part.disp, aKey = part.key)
          marks.add emit(ikJmpLocalWrite, startLine(u), a = part.disp, aKey = part.key, off = 2)
          if whole.key.len == 0:
            for ch in collectChildren(unwrap(kids[0]))[1 .. ^1]:    # the subscripts
              ctx.jmpLocalEvents(ch, false, pre, marks, post)
        elif top:
          post.add emit(ikJmpLocalWrite, startLine(u), a = part.disp, aKey = part.key, off = 3)
        else:
          marks.add emit(ikJmpLocalWrite, startLine(u), a = part.disp, aKey = part.key, off = 2)
        ctx.jmpLocalEvents(kids[1], false, pre, marks, post)
        return
  of ckUnaryOperator:
    let toks = ctx.cursorTokens(u)
    let kids = collectChildren(u)
    if toks.len > 0 and kids.len == 1:
      let step = toks[0] in ["++", "--"] or toks[^1] in ["++", "--"]
      if step or toks[0] == "&":
        let part = ctx.base(kids[0])
        if part.key.len > 0:
          if step: pre.add emit(ikJmpLocalRead, startLine(u), a = part.disp, aKey = part.key)
          marks.add emit(ikJmpLocalWrite, startLine(u), a = part.disp, aKey = part.key, off = 2)
          return
  of ckArraySubscriptExpr:
    let kids = collectChildren(u)
    if kids.len == 2 and isArrayType(unwrap(kids[0])):
      # an element of a local array: a use of the array, not an exposure of it
      let arr = ctx.local(kids[0])
      if arr.key.len > 0:
        pre.add emit(ikJmpLocalRead, startLine(u), a = arr.disp, aKey = arr.key)
        ctx.jmpLocalEvents(kids[1], false, pre, marks, post)
        return
  of ckDeclRefExpr:
    let v = ctx.local(u)
    if v.key.len > 0:
      pre.add emit(ikJmpLocalRead, startLine(u), a = v.disp, aKey = v.key)
      # an array used as a pointer may be written through it from here on
      if isArrayType(u):
        marks.add emit(ikJmpLocalWrite, startLine(u), a = v.disp, aKey = v.key, off = 2)
    return
  else: discard
  for ch in collectChildren(u): ctx.jmpLocalEvents(ch, false, pre, marks, post)

proc jmpLocalStmtEvents(ctx: Ctx, c: CXCursor, outp, post: var seq[Stmt]) =
  ## The events of the part of statement `c` that runs when control reaches it: the whole of a
  ## declaration, an expression or a `return`, the condition of an `if` or `switch`, the range
  ## of a range-`for`. Nested statements, and the header of a loop, are lowered as statements
  ## of their own and emit theirs there.
  let k = clang_getCursorKind(c)
  var pre, marks: seq[Stmt]
  let kids = collectChildren(c)
  if k == ckDeclStmt or clang_isExpression(k) != 0:
    ctx.jmpLocalEvents(c, true, pre, marks, post)
  elif k == ckReturnStmt:
    for ch in kids: ctx.jmpLocalEvents(ch, false, pre, marks, post)
  elif k in [ckIfStmt, ckSwitchStmt]:
    # the condition, with the declaration before it when there is one (C++)
    var last = 1
    if kids.len >= 3 and clang_getCursorKind(kids[0]) in [ckDeclStmt, ckVarDecl]: last = 2
    var condPost: seq[Stmt]
    for i in 0 ..< min(last, kids.len): ctx.jmpLocalEvents(kids[i], false, pre, marks, condPost)
    marks.add condPost
  elif k == ckCXXForRangeStmt:
    for i in 0 ..< kids.len - 1: ctx.jmpLocalEvents(kids[i], false, pre, marks, post)
  outp.add pre
  outp.add marks

type PtrRoot = object
  ## What a pointer expression points into, as far as it can be read from the expression.
  kind: char     ## 'O' a named object (`&x`, an array `x`, `&x.f`), 'P' the value of a pointer
                 ## variable or one-level field (`p`, `p + 4`, `&p->f`, `s->buf`), 'L' nothing
                 ## that can be shared (a null constant, a literal, a function), 'U' unreadable
  key: string    ## 'O': the object's USR; 'P': the variable's tracking key
  path: string   ## the part of that object pointed to, one `/`-led step per level: `/.name` a
                 ## struct member, `/[` an element or offset (indices are not compared), `/*` a
                 ## union member (which overlaps the others)
  disp: string

proc canonicalPointer(c: CXCursor): bool =
  clang_getCanonicalType(clang_getCursorType(c)).kind == tyPointer

proc ptrRoot(ctx: Ctx, e: CXCursor): PtrRoot
proc lvalueRoot(ctx: Ctx, e: CXCursor): PtrRoot =
  ## The object an lvalue expression names — what `&e` points into.
  let u = unwrap(e)
  let k = clang_getCursorKind(u)
  let disp = ctx.cursorTokens(u).join("")
  let kids = collectChildren(u)
  case k
  of ckDeclRefExpr:
    let d = clang_getCursorReferenced(u)
    if clang_getCursorKind(d) in [ckVarDecl, ckParmDecl]:
      return PtrRoot(kind: 'O', key: referencedUsr(u), disp: disp)
  of ckMemberRefExpr:
    if kids.len == 1:
      let toks = ctx.cursorTokens(u)
      let arrow = toks.len >= 2 and toks[^2] == "->"
      var r = (if arrow: ctx.ptrRoot(kids[0]) else: ctx.lvalueRoot(kids[0]))
      r.disp = disp
      if r.kind in {'O', 'P'}:
        let inUnion = clang_getCursorKind(clang_getCursorSemanticParent(
          clang_getCursorReferenced(u))) == ckUnionDecl
        r.path.add (if inUnion: "/*" else: "/." & spelling(u))
      return r
  of ckArraySubscriptExpr:
    if kids.len == 2:
      var r = (if isArrayType(unwrap(kids[0])): ctx.lvalueRoot(kids[0]) else: ctx.ptrRoot(kids[0]))
      r.disp = disp
      if r.kind in {'O', 'P'}: r.path.add "/["
      return r
  of ckUnaryOperator:
    let toks = ctx.cursorTokens(u)
    if toks.len > 0 and toks[0] == "*" and kids.len == 1:
      var r = ctx.ptrRoot(kids[0])
      r.disp = disp
      return r
  else: discard
  PtrRoot(kind: 'U', disp: disp)

proc ptrRoot(ctx: Ctx, e: CXCursor): PtrRoot =
  ## What the pointer value `e` points into.
  let u = unwrap(e)
  let k = clang_getCursorKind(u)
  let toks = ctx.cursorTokens(u)
  let disp = toks.join("")
  let kids = collectChildren(u)
  if k in [ckIntegerLiteral, ckStringLiteral] or disp in ["NULL", "nullptr", "0"]:
    return PtrRoot(kind: 'L', disp: disp)
  case k
  of ckDeclRefExpr:
    let d = clang_getCursorReferenced(u)
    let dk = clang_getCursorKind(d)
    if dk == ckFunctionDecl: return PtrRoot(kind: 'L', disp: disp)
    if dk in [ckVarDecl, ckParmDecl]:
      if isArrayType(u): return PtrRoot(kind: 'O', key: referencedUsr(u), disp: disp)
      if canonicalPointer(u): return PtrRoot(kind: 'P', key: referencedUsr(u), disp: disp)
  of ckMemberRefExpr:
    if isArrayType(u): return ctx.lvalueRoot(u)          # an array member used as a pointer
    let fp = fieldPath(u)
    if fp.key.len > 0 and canonicalPointer(u):
      return PtrRoot(kind: 'P', key: fp.key, disp: disp)
  of ckArraySubscriptExpr:
    if isArrayType(u): return ctx.lvalueRoot(u)          # a row of a 2-d array
  of ckUnaryOperator:
    if toks.len > 0 and toks[0] == "&" and kids.len == 1: return ctx.lvalueRoot(kids[0])
  of ckBinaryOperator:
    # pointer arithmetic stays inside the object the pointer operand points into
    if kids.len == 2 and ctx.binOperator(u) in ["+", "-"]:
      for side in kids:
        if canonicalPointer(side) or isArrayType(unwrap(side)):
          var r = ctx.ptrRoot(side)
          r.disp = disp
          if r.kind in {'O', 'P'}: r.path.add "/["
          return r
  of ckCStyleCastExpr:
    if kids.len > 0:
      var r = ctx.ptrRoot(kids[^1])
      r.disp = disp
      return r
  else: discard
  PtrRoot(kind: 'U', disp: disp)

proc collectUniqueFacts(ctx: var Ctx, fn, body: CXCursor) =
  ## What the exclusivity checks need to know about the function being lowered: which
  ## variables have their address taken and how often, which are assigned, where its loops are.
  ctx.uqAddrCount = initTable[string, int]()
  ctx.uqAssigned = initHashSet[string]()
  ctx.uqLocals = initHashSet[string]()
  ctx.uqParams = initHashSet[string]()
  ctx.uqLoops = @[]
  ctx.uqHasGoto = false
  for p in collectChildren(fn):
    if clang_getCursorKind(p) == ckParmDecl:
      ctx.uqParams.incl usr(p)
      ctx.uqLocals.incl usr(p)
  proc walk(ctx: var Ctx, n: CXCursor, subscripted: bool) =
    let k = clang_getCursorKind(n)
    let kids = collectChildren(n)
    case k
    of ckVarDecl:
      if hasAutomaticStorage(n): ctx.uqLocals.incl usr(n)
    of ckGotoStmt: ctx.uqHasGoto = true
    of ckForStmt, ckWhileStmt, ckDoStmt, ckCXXForRangeStmt:
      ctx.uqLoops.add (startOffset(n), endOffset(n))
    of ckBinaryOperator, ckCompoundAssign:
      if kids.len == 2 and (k == ckCompoundAssign or ctx.binOperator(n) == "="):
        let lhs = unwrap(kids[0])
        if clang_getCursorKind(lhs) == ckDeclRefExpr: ctx.uqAssigned.incl referencedUsr(lhs)
    of ckUnaryOperator:
      let toks = ctx.cursorTokens(n)
      if toks.len > 0 and kids.len == 1:
        if toks[0] in ["++", "--"] or toks[^1] in ["++", "--"]:
          let o = unwrap(kids[0])
          if clang_getCursorKind(o) == ckDeclRefExpr: ctx.uqAssigned.incl referencedUsr(o)
        elif toks[0] == "&":
          let r = ctx.lvalueRoot(kids[0])
          if r.kind == 'O': ctx.uqAddrCount.mgetOrPut(r.key, 0).inc
    of ckDeclRefExpr:
      # an array named outside a subscript is a pointer to it
      if isArrayType(n) and not subscripted: ctx.uqAddrCount.mgetOrPut(referencedUsr(n), 0).inc
    else: discard
    for i, ch in kids:
      ctx.walk(ch, k == ckArraySubscriptExpr and i == 0 or
                   (subscripted and k notin [ckArraySubscriptExpr, ckCallExpr, ckUnaryOperator,
                                             ckBinaryOperator, ckCompoundAssign, ckMemberRefExpr] and
                    clang_isExpression(k) != 0))
  ctx.walk(body, false)

proc entryValue(ctx: Ctx, key: string): bool =
  ## A parameter that still holds the pointer the function was called with: never assigned,
  ## its own address never taken.
  key in ctx.uqParams and key notin ctx.uqAssigned and ctx.uqAddrCount.getOrDefault(key) == 0

proc soleAddressHere(ctx: Ctx, key: string, at: int): bool =
  ## Is this the only pointer to the automatic local `key` that can exist — its address is
  ## taken once in the function, at a place that runs at most once per call? (In C++ a
  ## reference can be bound to it without an `&`, so the count is not the whole story there.)
  if ctx.isCpp or key notin ctx.uqLocals or ctx.uqHasGoto: return false
  if ctx.uqAddrCount.getOrDefault(key) != 1: return false
  for l in ctx.uqLoops:
    if at >= l.first and at < l.last: return false
  true

proc declaredDistinct(ctx: Ctx, x, y: string): bool =
  ## Does the function being lowered declare `x` and `y` (parameter keys or global names)
  ## different objects?
  for set in ctx.curDistinct:
    if x in set and y in set and x != y: return true

proc uniqueVerdict(ctx: Ctx, u, o: PtrRoot, at: int): int =
  ## Can the exclusive argument `u` and the other argument `o` reach the same object?
  ## -1 no; 1 yes, as written; 2 nothing shows they cannot; 0 it depends on what the two
  ## pointer variables are bound to on the path; 3 one is a local object and it depends on what
  ## the other, a pointer variable, is bound to.
  if u.kind == 'L' or o.kind == 'L': return -1
  if u.kind == 'U' or o.kind == 'U': return 2
  if u.kind == o.kind and u.key == o.key:
    # one object: distinct members are distinct, a part and its container are not, and two
    # elements or two union members cannot be told apart
    let (a, b) = (u.path.split('/'), o.path.split('/'))
    for i in 1 ..< min(a.len, b.len):
      if a[i] in ["[", "*"] or b[i] in ["[", "*"]: return 2
      if a[i] != b[i]: return -1
    return 1
  if u.kind == 'O' and o.kind == 'O': return -1
  if u.kind == 'P' and o.kind == 'P':
    # two parameters as passed in, one of them declared exclusive by this function
    if ctx.entryValue(u.key) and ctx.entryValue(o.key) and
       (u.key in ctx.curUnique or o.key in ctx.curUnique or
        ctx.declaredDistinct(u.key, o.key)): return -1
    return 0
  let (obj, ptrv) = (if u.kind == 'O': (u, o) else: (o, u))
  if obj.key in ctx.uqLocals:
    # a pointer the function was called with cannot point into its own frame; nor can any
    # other pointer when this is the only place the local's address is taken
    if ctx.entryValue(ptrv.key) or ctx.soleAddressHere(obj.key, at): return -1
    return 3            # ... nor one bound to a block this function allocated: decided on the path
  2

proc emitUniqueChecks(ctx: Ctx, call: CXCursor, callee: string, line: int, outp: var seq[Stmt]) =
  ## EXCLUSIVITY at a call: for each parameter the callee declares `@unique`, the argument
  ## passed for it against every other pointer argument of the call.
  let names = ctx.uniqueParams.getOrDefault(callee, @[])
  if names.len == 0: return
  let decl = clang_getCursorReferenced(call)
  let np = int(clang_Cursor_getNumArguments(decl))
  let na = int(clang_Cursor_getNumArguments(call))
  var roots: seq[PtrRoot]
  var isPtr: seq[bool]
  for ai in 0 ..< na:
    let arg = clang_Cursor_getArgument(call, cuint(ai))
    isPtr.add canonicalPointer(arg) or isArrayType(unwrap(arg))
    roots.add (if isPtr[^1]: ctx.ptrRoot(arg) else: PtrRoot(kind: 'L'))
  for pi in 0 ..< min(np, na):
    let pname = spelling(clang_Cursor_getArgument(decl, cuint(pi)))
    if pname notin names or not isPtr[pi]: continue
    for oi in 0 ..< na:
      if oi == pi or not isPtr[oi]: continue
      if oi < pi and oi < np and
         spelling(clang_Cursor_getArgument(decl, cuint(oi))) in names: continue   # pair seen
      let v = ctx.uniqueVerdict(roots[pi], roots[oi], startOffset(call))
      if v < 0: continue
      outp.add emit(ikUniqueCheck, line, a = roots[pi].disp, aKey = roots[pi].key,
                    b = roots[oi].disp, bKey = roots[oi].key, cKey = callee & "|" & pname,
                    off = v, off2 = (if ctx.entryValue(roots[pi].key): 1 else: 0) or
                                    (if ctx.entryValue(roots[oi].key): 2 else: 0) or
                                    (if roots[pi].kind == 'O': 4 else: 0))

proc emitDistinctChecks(ctx: Ctx, call: CXCursor, callee: string, line: int, outp: var seq[Stmt]) =
  ## `@distinct` at a call: for each set the callee declares, the arguments passed for the
  ## parameters it names are compared pair by pair, and each with every global it names.
  ## A global stands for the object it is or points to, so an argument is shown different
  ## from it only when it is a local of the caller that nothing else has the address of, or a
  ## parameter the caller itself declares distinct from that global.
  let sets = ctx.distinctSets.getOrDefault(callee, @[])
  if sets.len == 0: return
  let decl = clang_getCursorReferenced(call)
  let np = int(clang_Cursor_getNumArguments(decl))
  let na = int(clang_Cursor_getNumArguments(call))
  var pnames: seq[string]
  for i in 0 ..< np: pnames.add spelling(clang_Cursor_getArgument(decl, cuint(i)))
  for set in sets:
    var args: seq[tuple[name: string, root: PtrRoot]]
    var globals: seq[string]
    for name in set:
      let pi = pnames.find(name)
      if pi >= 0:
        if pi < na:
          let arg = clang_Cursor_getArgument(call, cuint(pi))
          if canonicalPointer(arg) or isArrayType(unwrap(arg)): args.add (name, ctx.ptrRoot(arg))
      else: globals.add name
    for i in 0 ..< args.len:
      for j in i + 1 ..< args.len:
        let v = ctx.uniqueVerdict(args[i].root, args[j].root, startOffset(call))
        if v < 0: continue
        outp.add emit(ikUniqueCheck, line, a = args[i].root.disp, aKey = args[i].root.key,
                      b = args[j].root.disp, bKey = args[j].root.key,
                      cKey = callee & "|" & args[i].name & "|" & args[j].name, off = v,
                      off2 = (if ctx.entryValue(args[i].root.key): 1 else: 0) or
                             (if ctx.entryValue(args[j].root.key): 2 else: 0) or
                             (if args[i].root.kind == 'O': 4 else: 0))
      for g in globals:
        let r = args[i].root
        let gusr = ctx.globalUsrs.getOrDefault(g)
        var v = 2
        if r.kind == 'L': v = -1
        elif r.kind in {'O', 'P'} and gusr.len > 0 and r.key == gusr: v = 1
        elif r.kind == 'O' and ctx.soleAddressHere(r.key, startOffset(call)): v = -1
        elif r.kind == 'P' and ctx.entryValue(r.key) and ctx.declaredDistinct(r.key, g): v = -1
        if v < 0: continue
        outp.add emit(ikUniqueCheck, line, a = r.disp, aKey = r.key, b = g, bKey = gusr,
                      cKey = callee & "|" & args[i].name & "|" & g, off = v)

proc keptEscapes(ctx: var Ctx, fn, body: CXCursor, unique, borrowed: seq[string],
                 outp: var seq[Stmt]) =
  ## The body side of `@unique` and `@borrows`: the pointer, or anything derived from it, must
  ## not be stored where it outlives the call — a global, a field, or through another pointer.
  ## Leaves in `ctx.curKept` the variables that hold such a pointer, for the check of what the
  ## body passes on to other functions.
  ctx.curKept = initTable[string, tuple[param: string, borrow: bool]]()
  for p in collectChildren(fn):
    if clang_getCursorKind(p) != ckParmDecl: continue
    if spelling(p) in unique:
      ctx.curKept[usr(p)] = (spelling(p), false)
      ctx.curUnique.incl usr(p)
    elif spelling(p) in borrowed and canonicalPointer(p):
      ctx.curKept[usr(p)] = (spelling(p), true)
  if ctx.curKept.len == 0: return
  var stores: seq[tuple[target: CXCursor, hasTarget: bool, targetKey: string, value: CXCursor]]
  proc collect(ctx: Ctx, n: CXCursor,
               stores: var seq[tuple[target: CXCursor, hasTarget: bool, targetKey: string,
                                     value: CXCursor]]) =
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr: return
    let kids = collectChildren(n)
    if k == ckBinaryOperator and kids.len == 2 and ctx.binOperator(n) == "=":
      stores.add (kids[0], true, "", kids[1])
    elif k == ckVarDecl and kids.len > 0 and clang_isExpression(clang_getCursorKind(kids[^1])) != 0:
      stores.add (n, false, (if hasAutomaticStorage(n): usr(n) else: ""), kids[^1])
    for ch in kids: ctx.collect(ch, stores)
  ctx.collect(body, stores)
  proc localTarget(ctx: Ctx, st: tuple[target: CXCursor, hasTarget: bool, targetKey: string,
                                         value: CXCursor]): string =
    ## the automatic local a store writes, or "" when it writes anything else
    if not st.hasTarget: return st.targetKey
    let t = unwrap(st.target)
    if clang_getCursorKind(t) != ckDeclRefExpr: return ""
    let key = referencedUsr(t)
    if key in ctx.uqLocals: key else: ""
  var grown = true
  while grown:                                    # copies of copies
    grown = false
    for st in stores:
      let r = ctx.ptrRoot(st.value)
      if r.kind != 'P' or r.key notin ctx.curKept: continue
      let lt = ctx.localTarget(st)
      if lt.len > 0 and lt notin ctx.curKept:
        ctx.curKept[lt] = ctx.curKept[r.key]
        grown = true
  for st in stores:
    let r = ctx.ptrRoot(st.value)
    if r.kind != 'P' or r.key notin ctx.curKept: continue
    if ctx.localTarget(st).len == 0:
      let kept = ctx.curKept[r.key]
      outp.add emit(ikUniqueEscape, startLine(st.value), a = r.disp, b = kept.param,
                    off2 = (if kept.borrow: 1 else: 0))

proc landingSiteAt(ctx: Ctx, stmtOff: int): int =
  ## The landing site whose `if` / `switch` starts at `stmtOff`, or -1.
  for i, site in ctx.landingSites:
    if site.stmtOff == stmtOff: return i
  -1

proc declaredNoreturn(ctx: Ctx, call: CXCursor): bool =
  ## Does the language or the C library say this call never comes back? Read from the callee's
  ## declarations (`noreturn`, `_Noreturn`, `[[noreturn]]`, a macro named after them), not
  ## inferred from its body.
  const enders = ["abort", "exit", "_exit", "_Exit", "quick_exit", "__assert_fail",
                  "__builtin_trap", "__builtin_abort", "__builtin_exit"]
  let r = clang_getCursorReferenced(call)
  if clang_Cursor_isNull(r) != 0 or clang_getCursorKind(r) notin
     [ckFunctionDecl, ckCXXMethod]: return false
  if spelling(r) in enders and clang_getCursorKind(clang_getCursorSemanticParent(r)) notin
     [ckNamespace, ckClassDecl, ckStructDecl]: return true
  for d in [r, clang_getCanonicalCursor(r), clang_getCursorDefinition(r)]:
    if clang_Cursor_isNull(d) != 0: continue
    if "noreturn" in $clang_getTypeSpelling(clang_getCursorType(d)): return true
    for w in ctx.cursorTokens(d):
      if w == "{": break
      if w.strip(chars = {'_'}).toLowerAscii == "noreturn" or
         ("NORETURN" in w and w == w.toUpperAscii): return true
    for ch in collectChildren(d):                 # `[[noreturn]]` in front is not in its extent
      if clang_getCursorKind(ch).int == 400:
        for w in ctx.cursorTokens(ch):
          if w.strip(chars = {'_'}) == "noreturn": return true
  false

type Fate = object
  ## Where control can go from a run of statements, other than ending the program.
  falls, breaks, continues, leaves: bool
  line: int                   ## of the first statement that lets it out
  how: string

proc fateOf(ctx: Ctx, run: seq[CXCursor], labels: Table[string, seq[CXCursor]],
            seen: var HashSet[string], ends: var HashSet[int]): Fate =
  ## Follow `run` in order. `ends` collects the calls and loops at which the program ends.
  result.falls = true
  for c in run:
    if not result.falls: break
    var f = Fate(falls: true)
    let kids = collectChildren(c)
    template part(cs: seq[CXCursor]) =
      let g = ctx.fateOf(cs, labels, seen, ends)
      f.breaks = f.breaks or g.breaks
      f.continues = f.continues or g.continues
      f.leaves = f.leaves or g.leaves
      f.falls = f.falls or g.falls
      if f.line == 0: f.line = g.line; f.how = g.how
    template away(field: untyped, what: string) =
      f = Fate(line: startLine(c), how: what)
      f.field = true
    let k = clang_getCursorKind(c)
    case k
    of ckReturnStmt: away(leaves, "`return`")
    of ckIndirectGotoStmt: away(leaves, "a computed `goto`")
    of ckBreakStmt: away(breaks, "`break`")
    of ckContinueStmt: away(continues, "`continue`")
    of ckCXXThrowExpr: f = Fate()             # checked as the exit it is
    of ckGotoStmt:
      f = Fate()
      let target = usr(clang_getCursorReferenced(c))
      if target notin labels: away(leaves, "`goto`")
      elif not seen.containsOrIncl(target): part(labels[target])
    of ckCompoundStmt, ckLabelStmt:
      f.falls = false
      part(kids)
    of ckCaseStmt, ckDefaultStmt:
      f.falls = false
      if kids.len > 0: part(@[kids[^1]])
    of ckIfStmt:
      f.falls = kids.len < 3
      for i in 1 ..< kids.len: part(@[kids[i]])
    of ckCXXTryStmt:
      f.falls = false
      for kid in kids:
        if clang_getCursorKind(kid) == ckCXXCatchStmt:
          part(collectChildren(kid)[^1 .. ^1])
        else: part(@[kid])
    of ckSwitchStmt:
      if kids.len > 0: part(@[kids[^1]])
      f.breaks = false
    of ckForStmt, ckWhileStmt, ckDoStmt, ckCXXForRangeStmt:
      var body: CXCursor
      var hasBody = false
      if kids.len > 0:
        body = (if k == ckDoStmt: kids[0] else: kids[^1])
        hasBody = true
      f.falls = false
      if hasBody: part(@[body])
      let trips = (if k == ckCXXForRangeStmt: (atLeastOnce: false, contExits: true, atMostOnce: false)
                   else: ctx.loopTripFacts(c, k, kids, body, hasBody))
      let comesRound = f.falls or f.continues
      if k == ckDoStmt: f.falls = f.breaks or (comesRound and trips.contExits)
      else: f.falls = f.breaks or not trips.atLeastOnce
      if not f.falls and not f.leaves: ends.incl startOffset(c)
      f.breaks = false
      f.continues = false
    else:
      let u = unwrap(c)
      if clang_getCursorKind(u) == ckCallExpr:
        if ctx.longjmpKind(u) == 2: f = Fate()      # checked as the exit it is
        elif ctx.declaredNoreturn(u):
          ends.incl startOffset(u)
          f = Fate()
        elif spelling(u) == "operator()" and collectChildren(u).len > 0:
          # `[&] { abort(); }()` runs here; a `return` in it only leaves the lambda
          let called = unwrap(collectChildren(u)[0])
          let inner = collectChildren(called)
          if clang_getCursorKind(called) == ckLambdaExpr and inner.len > 0:
            let g = ctx.fateOf(@[inner[^1]], labels, seen, ends)
            f.falls = g.falls or g.leaves
    result.breaks = result.breaks or f.breaks
    result.continues = result.continues or f.continues
    result.leaves = result.leaves or f.leaves
    result.falls = f.falls
    if result.line == 0 and (f.breaks or f.continues or f.leaves):
      result.line = f.line
      result.how = f.how

proc checkNoreturnLabels(ctx: var Ctx, body: CXCursor) =
  ## `@goto_noreturn` says that the code behind a label ends the program, so that what is still
  ## owned there is no leak. Follow that code: where it does end the program, the paths through
  ## it stop; where control gets away, the declaration is not kept and the label is an
  ## ordinary one.
  ctx.programEnds = initHashSet[int]()
  ctx.noreturnBroken = initTable[int, tuple[line: int, why: string]]()
  if ctx.gotoNoreturnLines.len == 0: return
  var labels: Table[string, seq[CXCursor]]
  var marked: seq[CXCursor]
  proc collect(ctx: Ctx, c: CXCursor, labels: var Table[string, seq[CXCursor]],
               marked: var seq[CXCursor]) =
    let kids = collectChildren(c)
    for i, kid in kids:
      if clang_getCursorKind(kid) == ckLabelStmt:
        let after = (if clang_getCursorKind(c) == ckCompoundStmt: kids[i .. ^1] else: @[kid])
        labels[usr(kid)] = after
        let line = startLine(kid)
        if line in ctx.gotoNoreturnLines or (line - 1) in ctx.gotoNoreturnLines: marked.add kid
      ctx.collect(kid, labels, marked)
  ctx.collect(body, labels, marked)
  for label in marked:
    var ends = initHashSet[int]()
    var seen = [usr(label)].toHashSet
    let f = ctx.fateOf(labels[usr(label)], labels, seen, ends)
    if f.leaves or f.breaks or f.continues:
      ctx.noreturnBroken[startOffset(label)] =
        (f.line, "the " & f.how & " at line " & $f.line & " leaves the code behind it")
    elif f.falls:
      ctx.noreturnBroken[startOffset(label)] =
        (startLine(label), "the code behind it can run on past its end: no call there is declared " &
         "never to return (`abort`, `exit`, a function declared `noreturn`)")
    else: ctx.programEnds = ctx.programEnds + ends

proc emitLongjmp(ctx: var Ctx, call: CXCursor, line: int, outp: var seq[Stmt]) =
  ## The possible non-local jump of one call, emitted once (several lowering paths reach the
  ## same call). It carries the C++ objects in scope here: the jump skips their destructors.
  ## A `setjmp` call marks the function as a landing site instead.
  let u = unwrap(call)
  if clang_getCursorKind(u) != ckCallExpr: return
  let at = startOffset(u)
  if at in ctx.programEnds and at notin ctx.longjmpEmitted and ctx.longjmpKind(u) == 0:
    ctx.longjmpEmitted.incl at
    outp.add emit(ikNoReturn, line)
    return
  if at in ctx.longjmpEmitted: return
  if spelling(u) in setjmpCallees or spelling(clang_getCursorReferenced(u)) in setjmpCallees:
    ctx.longjmpEmitted.incl at
    outp.add emit(ikSetjmp, line, a = spelling(u))
    return
  let kind = ctx.longjmpKind(u)
  if kind == 0: return
  ctx.longjmpEmitted.incl at
  var locals = ""
  for l in ctx.liveLocals:
    locals.add l.name & "\t" & l.typ & "\t" & $l.line & "\t" & l.disp & "\n"
  var flags = (if kind == 2: 1 else: 0) or (if ctx.curFnLongjmps: 2 else: 0)
  var targets = ""
  # WHERE THE JUMP GOES. A landing site of this function on the jump's jmp_buf may have run
  # before this call if it comes earlier in the source or shares a loop with it; it certainly
  # has if this call is in the region it dominates. The jump returns to the latest of those
  # that ran — a site before a dominating one is not it — and if none certainly ran, the
  # jmp_buf may still hold a caller's setjmp, so the jump may also leave the function.
  var cands = ""
  if ctx.landingSites.len > 0:
    let target = ctx.longjmpTarget(u, kind)
    var possible: seq[tuple[idx, keepLine: int]]
    var lastDom = -1
    for i, site in ctx.landingSites:
      if target.len > 0 and site.buf != target: continue
      var keepLine = -1
      if site.callOff < at: keepLine = site.line
      else:
        # later in the source, but in a loop around both: reached on an earlier iteration, and
        # the jump back leaves what this iteration declared since the loop began
        var inner = -1
        for l in site.loops:
          if at >= l.first and at < l.last and l.first > inner:
            inner = l.first
            keepLine = l.line - 1
      if keepLine < 0: continue
      possible.add (i, keepLine)
      if target.len > 0 and at >= site.callOff and at < site.regionEnd:
        lastDom = max(lastDom, site.callOff)
    for p in possible:
      if ctx.landingSites[p.idx].callOff < lastDom: continue   # a later setjmp replaced it
      if cands.len > 0: cands.add ","
      cands.add $ctx.landingSites[p.idx].id & ":" & $p.keepLine
    if possible.len > 0:
      flags = flags or 4
      if target.len == 0: flags = flags or 8        # undeclared: cannot tell — RED
      elif lastDom < 0: flags = flags or 32         # no matching setjmp certainly ran
  if ((flags and 4) == 0 or (flags and 32) != 0) and ctx.curFnTarget.len > 0:
    # this jump may leave the function: it must go where the function declares it jumps
    let target = ctx.longjmpTarget(u, kind)
    if target != ctx.curFnTarget:
      flags = flags or 16
      targets = ctx.curFnTarget & "\t" & target
  outp.add emit(ikMayLongjmp, line, a = spelling(u), b = locals, off = flags,
                bKey = cands, cKey = targets)
  if at in ctx.programEnds: outp.add emit(ikNoReturn, line)

proc destructibleType(ctx: Ctx, d: CXCursor): string =
  ## C++: the canonical spelling of the type of local or parameter `d` when it is a class type
  ## or an array of one — the types that can have a destructor a longjmp would skip. "" for
  ## anything else (a scalar, a pointer, a reference). A type that cannot be named at file
  ## scope (a function-local or unnamed class) is prefixed `!`: whether its destructor is
  ## trivial is not asked, so it counts as non-trivial.
  if not ctx.isCpp: return ""
  let t = clang_getCanonicalType(clang_getCursorType(d))
  var e = t
  while e.kind == tyConstantArray: e = clang_getCanonicalType(clang_getArrayElementType(e))
  if e.kind != tyRecord: return ""
  result = $clang_getTypeSpelling(t)
  let decl = clang_getTypeDeclaration(e)
  let parentKind = clang_getCursorKind(clang_getCursorSemanticParent(decl))
  if isFuncLikeKind(parentKind) or "(anonymous" in result or "(unnamed" in result or
     "(lambda" in result:
    result = "!" & result

proc flushPendingLocals(ctx: var Ctx) =
  for l in ctx.pendingLocal: ctx.liveLocals.add l
  ctx.pendingLocal.setLen(0)

proc unloweredLongjmps(ctx: Ctx, c: CXCursor, found: var seq[tuple[line: int, callee: string]],
                       seen: var HashSet[int]) =
  ## Every call in a function body that may longjmp but was never lowered (in a position the
  ## lowering does not follow): each is refused rather than silently treated as returning.
  let u = unwrap(c)
  if clang_getCursorKind(u) == ckCallExpr and startOffset(u) notin ctx.longjmpEmitted and
     startOffset(u) notin seen and (ctx.longjmpKind(u) > 0 or spelling(u) in setjmpCallees):
    seen.incl startOffset(u)
    found.add (startLine(u), spelling(u))
  for ch in collectChildren(c): ctx.unloweredLongjmps(ch, found, seen)

proc scanLongjmpCalls(ctx: var Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## The possible jumps inside a C++ object's initializer — constructor arguments, which the
  ## ownership lowering does not visit (`std::string s(f(), 'x')`). Arguments are evaluated
  ## before the call that takes them, so they come first. A lambda's body runs later, not here.
  let u = unwrap(c)
  if clang_getCursorKind(u) == ckLambdaExpr: return
  for ch in collectChildren(u): ctx.scanLongjmpCalls(ch, outp)
  if clang_getCursorKind(u) == ckCallExpr: ctx.emitLongjmp(u, startLine(u), outp)

proc effectiveCallee(ctx: Ctx, call: CXCursor): string =
  ## The name a call is known by for the ALLOCATOR vocabulary. A project that injects its
  ## allocator through a struct — `(*(strm->zalloc))(opaque, n, size)`, zlib's ZALLOC and the
  ## same shape in sqlite / lua / most embedded APIs — has no callee name of its own, so the
  ## function-pointer FIELD is what the declaration can name (`@allocator … { alloc: zalloc }`).
  ## Used only when that name is actually declared; otherwise the plain spelling stands.
  let ind = indirectFnptr(call)
  if ind.isIndirect and ind.disp.len > 0 and
     (ind.disp in ctx.customAllocRes or ind.disp in ctx.customRealloc or
      ind.disp in ctx.deallocators):
    return ind.disp
  spelling(call)

proc collectionLink(ctx: Ctx, res, targetKey: string): string =
  ## The `link:` field of the intrusive collection this allocation is a node of, declared
  ## either on the resource (`@mem … { link: next }`) or on the target's record TYPE
  ## (`@list Cluster { link: next }` — the form that reaches a project's own allocator family,
  ## where there is no per-site resource to hang it on). Empty = an ordinary single object.
  if res in ctx.prog.resources and ctx.prog.resources[res].linkId.len > 0:
    return ctx.prog.resources[res].linkId
  let ty = ctx.varTypes.getOrDefault(targetKey, "")
  if ty.len > 0: return ctx.listTypes.getOrDefault(ty, "")
  ""

const returnFirstArg = ["strcpy", "strncpy", "strcat", "strncat", "memcpy", "memmove", "memset",
                        "wcscpy", "wcsncpy", "wcscat", "wcsncat", "wmemcpy", "wmemmove", "wmemset"]
  ## C library functions whose result IS their first argument.

proc givesBack(e: CXCursor): CXCursor =
  ## The object `e` hands on: `strcpy(p, s)` is `p`.
  result = unwrap(e)
  while clang_getCursorKind(result) == ckCallExpr and spelling(result) in returnFirstArg and
        clang_Cursor_getNumArguments(result) >= 1 and
        clang_getCursorKind(clang_getCursorReferenced(result)) == ckFunctionDecl:
    result = unwrap(collectChildren(result)[1])

proc handedBack(ctx: Ctx, e: CXCursor): tuple[key, disp: string] =
  ## The followed pointer or unnamed allocation a call gives back as its result, once the call has
  ## been lowered. Empty for any other expression.
  let v = unwrap(e)
  let g = givesBack(v)
  if clang_equalCursors(v, g) != 0: return
  let key = (if clang_getCursorKind(g) == ckDeclRefExpr: referencedUsr(g)
             else: "temporary:" & $startOffset(g))
  if ctx.tracked.getOrDefault(key, false): return (key, spelling(g))

proc lowerAssignInner(ctx: var Ctx, targetName, targetKey: string, value: CXCursor,
                      line: int, outp: var seq[Stmt]) =
  ## Lower an initializer / RHS bound to `target` into one IR instruction.
  ## `targetKey` is the target declaration's USR (its identity); `targetName`
  ## is the display name. Tracking is keyed by identity, so same-named decls in
  ## different scopes never alias.
  # SPATIAL: any reassignment invalidates the target's recorded allocation-size symbol
  # (re-added below only if this RHS is a fresh builtin allocation). Sound: a stale
  # symbol could otherwise produce a false GREEN at a later index sink.
  ctx.bufSizeSym.del targetKey
  ctx.addrOf.del targetKey          # any reassignment ends `p = &local` (re-recorded below)
  ctx.dynType.del targetKey
  ctx.newClass.del targetKey
  block newClass:                   # `Base *b = new Derived`: the object `delete b` destroys
    let nc = newClassUsr(value)
    if nc.len > 0: ctx.newClass[targetKey] = nc
  block dynamicType:                # `Base *b = new Derived` / `Base &b = Derived()`: b dispatches to Derived
    let dyn = constructedClassOf(value)
    if dyn.len > 0: ctx.dynType[targetKey] = dyn
  # `@copy` (duplicate): the RHS produces a NEW independent owned object, so the
  # target gets a fresh obligation rather than aliasing the source. This is the
  # disambiguation the move/copy ambiguity needs (deep copy vs. borrow/alias).
  if line in ctx.copyLines:
    let res = (if ctx.copyLines[line].len > 0: ctx.copyLines[line]
               else: ctx.resourceFor(targetName, line))
    if clang_getCursorKind(unwrap(value)) == ckCallExpr and ctx.mayThrow(unwrap(value)):
      outp.add emit(ikMayThrow, line, a = spelling(unwrap(value)))  # a throwing copy assigns nothing
    ctx.emitLongjmp(value, line, outp)                                # ... nor does a jumping one
    outp.add emit(ikAlloc, line, a = targetName, b = res, aKey = targetKey)
    ctx.tracked[targetKey] = true
    return
  let v = unwrap(value)
  let vk = clang_getCursorKind(v)
  # `p = NULL` / `p = 0` on a tracked pointer: p owns nothing from here, and releasing it is
  # the defined no-op — `free(p); p = NULL;` is the standard defensive idiom and must not read
  # as a double free at the next release.
  if vk != ckCallExpr and ctx.tracked.getOrDefault(targetKey, false):
    let cv = constIntValue(v)
    if cv.known and cv.value == 0:
      outp.add emit(ikSetNull, line, a = targetName, aKey = targetKey)
      return
  # `p = release(p)` where the release is DECLARED to return NULL (`free_returns_null`): the
  # release happens (lowered through the call below), and p is null afterwards.
  if vk == ckCallExpr and spelling(v) in ctx.freeReturnsNull:
    ctx.lowerExprCalls(v, outp)
    outp.add emit(ikSetNull, line, a = targetName, aKey = targetKey)
    return
  # CONCURRENCY (v3 stage 4): assigning a function-pointer with a declared `@calls(...)` set a target
  # OUTSIDE that set — the annotation-vs-implementation check. Emitted on the violation only (the
  # target set is in scope here); a function-name RHS produces no ownership instruction, so this does
  # not disturb the normal lowering below.
  # arena create: `R = arena_create()` allocates the arena resource (owned, freed
  # once by its declared destroy fn); arena alloc: `p = arena_alloc(R, ...)` makes
  # p a region-owned object borrowed from R (shares R's lifetime).
  if vk == ckCallExpr and spelling(v) in ctx.arenaCreate:
    if ctx.mayThrow(v): outp.add emit(ikMayThrow, line, a = spelling(v))
    ctx.emitLongjmp(v, line, outp)
    outp.add emit(ikAlloc, line, a = targetName, b = ctx.arenaCreate[spelling(v)], aKey = targetKey)
    ctx.tracked[targetKey] = true
    return
  let rc = (if vk == ckCallExpr and ctx.returnContracts.hasKey(spelling(v)):
              (true, ctx.returnContracts[spelling(v)].kind) else: (false, rcOwned))
  if vk == ckCallExpr and (spelling(v) in ctx.arenaAlloc or (rc[0] and rc[1] == rcArenaFromArg)):
    # built-in arena alloc, or a `@arena_alloc` wrapper (cross-file contract): the
    # result is a region object borrowed from the arena passed as arg 1.
    let kids = collectChildren(v)
    if spelling(v) notin ctx.arenaAlloc:        # a declared `@arena_alloc` wrapper: trusted too
      ctx.addCallEdge(v, spelling(v), line, ckContracted)
    if kids.len >= 2:
      let arenaArg = unwrap(kids[1])
      if clang_getCursorKind(arenaArg) == ckDeclRefExpr:
        outp.add emit(ikArenaAlloc, line, a = targetName, b = spelling(arenaArg),
                      aKey = targetKey, bKey = referencedUsr(arenaArg))
        ctx.tracked[targetKey] = true
    return
  # pointer-into-local: `p = &local` / `p = localArray` / `p = anotherLocalPtr`.
  # The target now aliases stack storage; returning it later is DANGLING_RETURN.
  let local = ctx.pointsIntoLocal(v)
  if local.yes:
    outp.add emit(ikLocalAddr, line, a = targetName, aKey = targetKey)
    ctx.localAddrVars.incl targetKey
    if vk == ckUnaryOperator and ctx.firstTokenSpelling(v) == "&":
      let inner = collectChildren(v)
      if inner.len >= 1 and clang_getCursorKind(unwrap(inner[0])) == ckDeclRefExpr:
        # `dataPtr = &data`: stores / reads through `*dataPtr` act on `data` (addrStoreTarget)
        ctx.addrOf[targetKey] = (referencedUsr(unwrap(inner[0])), spelling(unwrap(inner[0])))
    return
  # `q = realloc(p, n)`: reallocation CONTINUES the buffer's obligation — the old block at `p` is
  # extended in place or freed-and-moved, so the result carries the SAME obligation, not a fresh
  # one. Alias the result to `p`'s origin so a single owner remains: the safe idiom
  # `q = realloc(p,n); if(q) p=q; free(p)` frees exactly once (GREEN), a result that is never freed
  # still leaks, and freeing both `p` and the result is a double free. `realloc(NULL, n)` / an
  # untracked pointer is a fresh malloc — fall through to the allocator branch below.
  let vCallee = (if vk == ckCallExpr: ctx.effectiveCallee(v) else: "")
  if vk == ckCallExpr and (vCallee == "realloc" or vCallee in ctx.customRealloc):
    let kids = collectChildren(v)
    if kids.len >= 2:
      let arg = unwrap(kids[1])
      var srcKey, srcDisp: string
      if clang_getCursorKind(arg) == ckDeclRefExpr:
        srcKey = referencedUsr(arg); srcDisp = spelling(arg)
      elif clang_getCursorKind(arg) == ckMemberRefExpr:
        (srcKey, srcDisp) = fieldPath(arg)
      if srcKey.len > 0 and ctx.tracked.getOrDefault(srcKey, false):
        if ctx.mayThrow(v): outp.add emit(ikMayThrow, line, a = spelling(v))
        ctx.emitLongjmp(v, line, outp)
        if targetKey == srcKey:
          # SELF-reassign `p = realloc(p, n)`: the success model (alias the result to the source
          # origin) hides the failure path — on OOM the NULL result overwrites the only handle to
          # the original block, which then leaks irrecoverably. Flag it (REALLOC_SELF_REASSIGN);
          # the obligation is left on the same origin so a following `free(p)` still discharges it.
          outp.add emit(ikRealloc, line, a = targetName, aKey = targetKey)
        else:
          # FRESH-dest `q = realloc(p, n)`: the result continues the same obligation (aliases the
          # source origin — the SUCCESS path). The failure path (q NULL, original retained via p)
          # is not flatly verifiable, so the engine default-reds it (REALLOC_UNVERIFIED) unless the
          # line carries a `@realloc` vouch. Carry both handles so the engine can alias + decide.
          outp.add emit(ikRealloc, line, a = targetName, b = srcDisp, aKey = targetKey, bKey = srcKey)
        ctx.tracked[targetKey] = true
        if kids.len >= 3:                       # SPATIAL: the reallocated buffer's new size symbol
          let sym = ctx.allocCountSym(unwrap(kids[2]))
          if sym.symKey.len > 0: ctx.bufSizeSym[targetKey] = (sym.symKey, sym.symDisp, 0)
        return
  # a fresh obligation is created by `new`, a builtin allocator, or a call to a
  # function declared `@owns` (a factory returning an owned pointer — the
  # callsite owns the result and must free it exactly once, across the call
  # boundary; generalises the fixed allocator vocabulary).
  if vk == ckCXXNewExpr or
     (vk == ckCallExpr and (vCallee in allocators or vCallee in ctx.customAllocRes or
                            (rc[0] and rc[1] == rcOwned))):
    # A `@owns` FACTORY is a trusted boundary like any other declared contract: this GREEN
    # rests on that function really returning a fresh owned object. Record the ownership edge
    # so the trusted frontier lists it until its body is covered too (a plain malloc / new is
    # koichiro's own vocabulary — a flow leaf, not a body to cover).
    if vk == ckCallExpr and rc[0] and rc[1] == rcOwned and spelling(v) notin allocators:
      ctx.addCallEdge(v, spelling(v), line, ckContracted)
    # a `@allocator`-declared wrapper names its resource directly; otherwise the nearest `@mem`
    let res = (if vCallee in ctx.customAllocRes: ctx.customAllocRes[vCallee]
               else: ctx.resourceFor(targetName, line,
                                     isNew = (if vk == ckCXXNewExpr: 1 else: 0)))
    # a THROWING allocation assigns nothing: the unwinding exit precedes the new obligation —
    # what that path loses is every raw owner already held, never this one (C++ only).
    if (vk == ckCXXNewExpr and ctx.newMayThrow(v)) or (vk == ckCallExpr and ctx.mayThrow(v)):
      outp.add emit(ikMayThrow, line, a = (if vk == ckCXXNewExpr: "new" else: spelling(v)))
    if vk == ckCallExpr: ctx.emitLongjmp(v, line, outp)
    # `new T(p)`: what the constructor is given is handed to it like to any other call
    if vk == ckCXXNewExpr:
      for ch in collectChildren(v): ctx.lowerExprCalls(ch, outp)
    outp.add emit(ikAlloc, line, a = targetName, b = res, aKey = targetKey,
                  cKey = ctx.collectionLink(res, targetKey))
    ctx.tracked[targetKey] = true
    # SPATIAL: record the buffer's symbolic allocation count, so a later `idx < n` bound
    # that names the same identifier covers it (variable-size buffer by identity match).
    if vk == ckCallExpr and spelling(v) in allocators:
      let ai = allocSizeArgIndex(spelling(v))
      let kids = collectChildren(v)
      if ai >= 1 and ai < kids.len:
        let sym = ctx.allocCountSym(kids[ai])
        if sym.symKey.len > 0: ctx.bufSizeSym[targetKey] = (sym.symKey, sym.symDisp, 0)
    return
  if vk == ckCallExpr and spelling(v) in returnFirstArg:
    ctx.lowerExprCalls(v, outp)
    let g = ctx.handedBack(v)
    if g.key.len > 0:
      outp.add emit(ikCopy, line, a = targetName, b = g.disp, aKey = targetKey, bKey = g.key)
      ctx.tracked[targetKey] = true
    return
  if vk == ckDeclRefExpr:
    let srcKey = referencedUsr(v)
    # `char **p = (char **)v` where `*v`'s slot carries a contract: the copy derefs to the same
    # object, so it inherits the slot. Without this the `void *` hand-off variants lost the
    # contract at the cast and the sink's own `free(*p)` read as an unaccounted release.
    if ctx.tracked.getOrDefault(srcKey & "::*", false):
      ctx.pointeeAlias[targetKey] = srcKey & "::*"
    elif srcKey in ctx.pointeeAlias:
      ctx.pointeeAlias[targetKey] = ctx.pointeeAlias[srcKey]
    if ctx.tracked.getOrDefault(srcKey, false):
      outp.add emit(ikCopy, line, a = targetName, b = spelling(v),
                    aKey = targetKey, bKey = srcKey)
      ctx.tracked[targetKey] = true
    return
  block readThroughAddr:
    let at = ctx.addrStoreTarget(v)   # `y = *dataPtr` with `dataPtr = &data`: a copy of `data`
    if at.has:
      if ctx.tracked.getOrDefault(at.key, false):
        outp.add emit(ikCopy, line, a = targetName, b = at.disp, aKey = targetKey, bKey = at.key)
        ctx.tracked[targetKey] = true
      return
  block readPointeeSlot:
    # `data = *dataPtr` where the pointee slot carries a contract (`@frees(*dataPtr)`): the
    # local aliases that obligation, so the `free(data)` the sink actually writes discharges
    # the declared contract instead of reading as an unaccounted release.
    let ps = ctx.pointeeSlot(v)
    if ps.key.len > 0 and ctx.tracked.getOrDefault(ps.key, false):
      outp.add emit(ikCopy, line, a = targetName, b = ps.disp, aKey = targetKey, bKey = ps.key)
      ctx.tracked[targetKey] = true
      return
  if vk == ckMemberRefExpr or (vk == ckArraySubscriptExpr and fieldPath(v).key.len > 0):
    # `x = b->buf` / `x = arr[2]`: the target aliases the field's origin. The alias means the field is no
    # longer confined to the field path, so the exit leak scan defers it (an alias could free
    # it); and a later free / return of the target discharges the origin. Same origin -> a
    # double-free through both handles is still caught (#2b).
    let (fk, fd) = fieldPath(v)
    if fk.len > 0 and ctx.tracked.getOrDefault(fk, false):
      outp.add emit(ikCopy, line, a = targetName, b = fd, aKey = targetKey, bKey = fk)
      ctx.tracked[targetKey] = true
      return
    # `cur = cur->next` where `next` is a resource's declared `link:` field: a WALK STEP along
    # an intrusive collection, not a read of an object koichiro cannot place. The engine confirms
    # the base's own resource declares this link (some unrelated struct's `next` field is a
    # plain unplaceable read) and binds the target as another cursor on the same collection.
    if vk == ckMemberRefExpr and spelling(v) in ctx.linkFields:
      let kids = collectChildren(v)
      if kids.len >= 1:
        let base = unwrap(kids[0])
        let bk = referencedUsr(base)
        if clang_getCursorKind(base) == ckDeclRefExpr and ctx.tracked.getOrDefault(bk, false):
          outp.add emit(ikLinkRead, line, a = targetName, aKey = targetKey,
                        b = spelling(base), bKey = bk, cKey = spelling(v))
          ctx.tracked[targetKey] = true
          return
    return
  if vk == ckBinaryOperator:
    let op = ctx.binOperator(v)
    if op == "+":
      let kids = collectChildren(v)
      if kids.len == 2:
        let base = unwrap(kids[0])
        let offc = unwrap(kids[1])
        let baseKey = referencedUsr(base)
        if clang_getCursorKind(base) == ckDeclRefExpr and
           ctx.tracked.getOrDefault(baseKey, false):
          let off = (if clang_getCursorKind(offc) == ckIntegerLiteral:
                       ctx.intLiteralValue(offc) else: 0)
          outp.add emit(ikInterior, line, a = targetName, b = spelling(base),
                        off = off, aKey = targetKey, bKey = baseKey)
          ctx.tracked[targetKey] = true
    ctx.lowerExprCalls(v, outp)   # a call UNDER an operator (`take(p) + 1`) still escapes its args
    return
  # LIBRARY SEAM of an owner: `p = up.get()` hands out a BORROW — p is a non-owning interior
  # alias of the owner's resource (freeing it is FREE_INTERIOR: the owner still releases it);
  # `p = up.release()` hands out OWNERSHIP — the owner relinquishes (moved) and p owns a raw
  # resource that must now be freed or transferred (a declared @mem names it; else default-red).
  block containerRead:
    # `p = v[2]` / `v.at(i)` / `v.front()` on a STANDARD container holding an owned element:
    # the target ALIASES the element slot, so releasing it there discharges the obligation
    # (`for (auto p : v) free(p);` is clean) and a second release is a DOUBLE_FREE.
    if vk == ckCallExpr and spelling(v) in containerReaders:
      let rk = collectChildren(v)
      if rk.len >= 1:
        let slot = ctx.containerSlot(containerObjectOf(v))
        if slot.has and ctx.tracked.getOrDefault(slot.key, false):
          outp.add emit(ikCopy, line, a = targetName, b = slot.disp,
                        aKey = targetKey, bKey = slot.key)
          ctx.tracked[targetKey] = true
          return
  block seamAssign:
    let mc = memberCallOn(v)
    if mc.has and mc.key in ctx.raiiVars:
      let ok = mc.key
      if ctx.mayThrow(v): outp.add emit(ikMayThrow, line, a = mc.meth)
      outp.add emit(ikUse, line, a = mc.disp, aKey = ok)   # the seam USES the handle (moved = UAM)
      if mc.meth == "get":
        ctx.rawHandedOut.incl ok
        outp.add emit(ikInterior, line, a = targetName, b = mc.disp, aKey = targetKey, bKey = ok)
        ctx.tracked[targetKey] = true
        return
      if mc.meth == "release":
        outp.add emit(ikMove, line, a = mc.disp, aKey = ok)
        outp.add emit(ikAlloc, line, a = targetName, b = ctx.resourceFor(targetName, line), aKey = targetKey)
        ctx.tracked[targetKey] = true
        return
  # `x = f(...)` where f's VISIBLE body frees the pointer it returns (and declares nothing): the
  # result is a possibly-dangling handle — default-red advisory (POSSIBLE_USE_AFTER_FREE on a
  # use, POSSIBLE_DOUBLE_FREE on a free), the result-side sibling of the visibly-frees-its-
  # argument advisory. The bug itself is reported in f (DANGLING_RETURN).
  if vk == ckCallExpr and spelling(v) in ctx.returnsFreed and not rc[0]:
    ctx.lowerExprCalls(v, outp)
    outp.add emit(ikMaybeFreedResult, line, a = targetName, b = spelling(v), aKey = targetKey)
    ctx.tracked[targetKey] = true
    return
  # Fall-through: a GENERIC call whose result is assigned (`int ret = f(p)`) or any other
  # expression shape. The result-producing forms above (allocator / @owns / arena / copy /
  # alias / interior) all returned early, so this lowers ARG effects only for values whose
  # result is NOT tracked-owned — no double-lowering of an owned-result call's own args.
  ctx.lowerExprCalls(v, outp)

proc bindsTarget(body: seq[Stmt], key: string): bool =
  ## Did any instruction emitted for this assignment rebind `key`?
  for s in body:
    case s.kind
    of stInstr:
      if s.ik in bindingInstrs and s.aKey == key: return true
    of stIf:
      if s.thenBody.bindsTarget(key) or s.elseBody.bindsTarget(key): return true
    of stLoop:
      if s.loopBody.bindsTarget(key): return true
    of stSwitch:
      for cse in s.cases:
        if cse.bindsTarget(key): return true
    of stLabel: discard
    of stTry:
      if s.tryBody.bindsTarget(key): return true
      for h in s.handlers:
        if h.bindsTarget(key): return true
  false

proc declaredMove(ctx: var Ctx, value: CXCursor, targetName, targetKey: string, line: int,
                  outp: var seq[Stmt]) =
  ## `y = x;  // @move` (also into a member, also in an initializer): the target holds the object
  ## from here and the name `x` is given up — using, releasing or moving it again is an error,
  ## although the object is still alive under its new name.
  if line notin ctx.moveLines: return
  let v = unwrap(value)
  if clang_getCursorKind(v) == ckDeclRefExpr and targetKey.len > 0 and
     referencedUsr(v) != targetKey and ctx.tracked.getOrDefault(referencedUsr(v), false):
    ctx.prog.declaredMoves.incl line
    outp.add emit(ikRaiiMove, line, a = spelling(v), b = targetName, aKey = referencedUsr(v),
                  bKey = targetKey)

proc ownedResult(ctx: Ctx, e: CXCursor): tuple[owned: bool, res: string]
proc parseNullCond(ctx: Ctx, cond: CXCursor, s: Stmt)
proc parsePredCond(ctx: Ctx, cond: CXCursor, s: Stmt)
proc scanDerefs(ctx: Ctx, c: CXCursor, outp: var seq[Stmt])

proc choosesAllocation(ctx: Ctx, e: CXCursor): bool =
  ## `c ? malloc(n) : other`: does the condition decide whether something is allocated?
  let v = unwrap(e)
  if clang_getCursorKind(v) != ckConditionalOperator: return false
  let parts = collectChildren(v)
  if parts.len != 3: return false
  for arm in parts[1 .. 2]:
    if ctx.ownedResult(arm).owned or ctx.choosesAllocation(arm): return true

proc lowerAssign(ctx: var Ctx, targetName, targetKey: string, value: CXCursor,
                 line: int, outp: var seq[Stmt]) =
  ## Lower an assignment, then make sure the target's OLD identity does not survive it.
  ## Every binding form in lowerAssignInner recognises one RHS shape and returns; an RHS
  ## none of them recognised (a read out of an untracked field, an uncontracted call's
  ## result, an arbitrary expression) used to emit nothing at all for the target, which
  ## silently left a tracked handle naming a resource it no longer points at. See ikRebind.
  if ctx.choosesAllocation(value):
    # `p = c ? malloc(n) : NULL;` is `if (c) p = malloc(n); else p = NULL;`
    let parts = collectChildren(unwrap(value))
    ctx.scanDerefs(parts[0], outp)
    ctx.lowerExprCalls(parts[0], outp)
    let s = Stmt(line: line, kind: stIf)
    ctx.parseNullCond(parts[0], s)
    ctx.parsePredCond(parts[0], s)
    ctx.tracked[targetKey] = true
    ctx.lowerAssign(targetName, targetKey, parts[1], line, s.thenBody)
    ctx.lowerAssign(targetName, targetKey, parts[2], line, s.elseBody)
    outp.add s
    return
  let wasTracked = ctx.tracked.getOrDefault(targetKey, false)
  ctx.valueReadsOutsideCalls(value, outp)
  let before = outp.len
  ctx.lowerAssignInner(targetName, targetKey, value, line, outp)
  ctx.declaredMove(value, targetName, targetKey, line, outp)
  if wasTracked and not outp[before .. ^1].bindsTarget(targetKey):
    outp.add emit(ikRebind, line, a = targetName, aKey = targetKey)
    # `tracked` deliberately stays true: it decides which INSTRUCTIONS are emitted for later
    # mentions of the handle (a release, a return, a copy), and those must keep being emitted —
    # what the handle names is the engine's question now, and it answers it per path. Clearing
    # it here dropped the operand from a later `return blob`, and the resource the returned
    # handle carries out looked abandoned.

proc argContract(ctx: Ctx, callee: string, pos: int): tuple[has: bool, instr: InstrKind, accessor: string] =
  ## The declared callsite effect (@frees->ikFree, @moves->ikMove) on argument
  ## `pos` of `callee`, if any. Generic over every registered arg contract. `accessor`
  ## names what the callee acts on: "" = the arg, "*" = its pointee, else a field name.
  for (idx, instr, accessor) in ctx.argContracts.getOrDefault(callee, @[]):
    if idx == pos: return (true, instr, accessor)
  (false, ikUse, "")

proc indirectArgContract(ctx: Ctx, fnptrUsr: string, pos: int): tuple[has: bool, instr: InstrKind, accessor: string] =
  ## The callsite effect on argument `pos` of a call THROUGH a function pointer: resolved via the
  ## pointer's declared `@calls(f, g, ...)` target set — the contract every target agrees on.
  ## Targets that disagree (or an undeclared pointer) give no contract: the argument crosses an
  ## uncontracted boundary (default-red), never the most convenient target's contract.
  let targets = ctx.trustedTargets(fnptrUsr)
  if targets.len == 0: return (false, ikUse, "")
  var first = true
  for t in targets:
    let c = ctx.argContract(t, pos)
    if first: result = c; first = false
    elif c != result: return (false, ikUse, "")

proc argContractOf(ctx: Ctx, callee: string, pos: int, instr: InstrKind): tuple[has: bool, accessor: string] =
  ## The declared contract of ONE kind on argument `pos` (a parameter can carry several:
  ## `@owns(p)` + `@frees(p)` — a source that allocates into the out-parameter and frees it
  ## again before returning hands the caller a DANGLING pointer).
  for (idx, i, accessor) in ctx.argContracts.getOrDefault(callee, @[]):
    if idx == pos and i == instr: return (true, accessor)
  (false, "")

proc extraAccessorContracts(ctx: Ctx, callee: string, pos: int):
    seq[tuple[instr: InstrKind, accessor: string]] =
  ## Every ACCESSOR contract on argument `pos` beyond the one `argContract` will return. One
  ## parameter legitimately carries several — a destructor declares `@frees(n)` for the node and
  ## `@frees(n.name)` / `@frees(n.next)` for what it owns — and the ladder below applies exactly
  ## one, so the rest were silently dropped: the caller's field kept its obligation and read as a
  ## leak at the very call that releases it. Returns the others so they can be applied too, and
  ## deliberately excludes the one the ladder already handles so nothing is emitted twice.
  let first = ctx.argContract(callee, pos)
  var skipped = false
  for (idx, instr, accessor) in ctx.argContracts.getOrDefault(callee, @[]):
    if idx != pos or accessor.len == 0: continue
    if not skipped and first.has and first.instr == instr and first.accessor == accessor:
      skipped = true                                  # this is the one the ladder applies
      continue
    result.add (instr, accessor)

proc calleeParamName(ctx: Ctx, callee: string, pos: int): string =
  ## The name of parameter `pos` of `callee`, from any recorded signature (proto
  ## or definition). Used to say WHICH parameter lacks an ownership contract in an
  ## UNCONTRACTED_ESCAPE message. Empty if the signature / position is unknown.
  for fn in ctx.funcSigs:
    if (fn.name == callee or fn.qual == callee) and pos < fn.params.len: return fn.params[pos].name
  ""

proc keptPassedOn(ctx: Ctx, body: CXCursor, outp: var seq[Stmt]) =
  ## The other way a pointer outlives a call: the body hands it to a function that keeps it.
  ## A pointer the function may not keep (`ctx.curKept`) may be passed only where the receiving
  ## parameter is declared not to keep it either — `@borrows` or `@unique`, each verified in
  ## that function's own body, so the promise holds however many calls deep the pointer goes —
  ## or to a function known to release or only read it. Anything else is reported at the call.
  if ctx.curKept.len == 0: return
  proc walk(ctx: Ctx, n: CXCursor, outp: var seq[Stmt]) =
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr: return
    if k == ckCallExpr:
      let decl = clang_getCursorReferenced(n)
      let ind = indirectFnptr(n)
      var callee = ctx.effectiveCallee(n)
      if clang_getCursorKind(decl) == ckCXXMethod:
        let q = spelling(clang_getCursorSemanticParent(decl)) & "::" & spelling(n)
        if ctx.argContracts.hasKey(q) or ctx.uniqueParams.hasKey(q): callee = q
      for ai in 0 ..< int(clang_Cursor_getNumArguments(n)):
        let arg = clang_Cursor_getArgument(n, cuint(ai))
        if not (canonicalPointer(arg) or isArrayType(unwrap(arg))): continue
        let r = ctx.ptrRoot(arg)
        if r.kind != 'P' or r.key notin ctx.curKept: continue
        let kept = ctx.curKept[r.key]
        let ci = (if ind.isIndirect: ctx.indirectArgContract(ind.usr, ai)
                  else: ctx.argContract(callee, ai))
        var how = 1                               # 1: nothing declared; 2: declared to take it
        if ci.has and ci.instr in {ikMove, ikAdopt}:
          if kept.borrow: continue                # reported as BORROW_MOVED
          how = 2
        elif ci.has: continue                     # borrows it, or releases it
        elif not ind.isIndirect:
          if callee in knownBorrowFns or callee in ctx.deallocators: continue
          if ai < int(clang_Cursor_getNumArguments(decl)) and
             spelling(clang_Cursor_getArgument(decl, cuint(ai))) in
               ctx.uniqueParams.getOrDefault(callee, @[]): continue
        outp.add emit(ikUniqueEscape, startLine(arg), a = r.disp, b = kept.param,
                      cKey = (if ind.isIndirect: ind.disp else: callee),
                      bKey = (if ind.isIndirect: "" else: ctx.calleeParamName(callee, ai)),
                      off = how, off2 = (if kept.borrow: 1 else: 0))
    for ch in collectChildren(n): ctx.walk(ch, outp)
  ctx.walk(body, outp)

# --- references into storage another object manages (`@refcheck`) ---------------------------

type RefPath = object
  ## A storage location, or the region a pointer points into, written as a root variable and
  ## the steps that lead from it: `*` through a pointer, `.name` a member, `.#` the storage a
  ## class object manages (what its methods hand out pointers, references and iterators into).
  ok: bool
  root, disp: string
  global: bool     ## the root is not an automatic local or a parameter of this function
  steps: seq[string]

const
  refSep = "\x1f"
  cxxCastKinds = [124.cint, 125, 126, 127, 128]   # static / dynamic / reinterpret / const / functional
  refMethodKinds = [ckCXXMethod, 26.cint]         # a member function, a conversion function
  refOwners = ["vector", "deque", "basic_string", "list", "forward_list", "map", "multimap", "set",
               "multiset", "unordered_map", "unordered_multimap", "unordered_set",
               "unordered_multiset", "unique_ptr", "shared_ptr", "optional", "any", "variant",
               "function", "queue", "stack", "priority_queue"]
    ## the standard classes that manage storage their methods hand out pointers into
  refNodeBased = ["list", "forward_list", "map", "multimap", "set", "multiset"]
    ## ... those whose elements stay where they are when another is inserted
  refKeeps = ["begin", "end", "rbegin", "rend", "cbegin", "cend", "crbegin", "crend", "data",
              "front", "back", "at", "find", "lower_bound", "upper_bound", "equal_range", "get",
              "operator*", "operator->", "c_str", "top", "value", "operator bool"]
    ## non-const methods that move nothing
  refInserts = ["push_back", "emplace_back", "push_front", "emplace_front", "insert", "emplace",
                "emplace_hint", "insert_or_assign", "try_emplace", "append", "operator+=", "push"]
    ## methods that add elements: they may reallocate, except in a node-based container
  refChanges = ["erase", "clear", "resize", "reserve", "shrink_to_fit", "assign", "swap",
                "operator=", "pop_back", "pop_front", "pop", "replace", "rehash", "merge", "splice",
                "remove", "remove_if", "unique", "extract", "reset", "release", "sort", "reverse"]
    ## methods that remove, move or replace elements
  refStdKeeps = ["begin", "end", "cbegin", "cend", "rbegin", "rend", "data", "size", "empty", "get",
                 "addressof", "ref", "cref", "forward", "as_const", "next", "prev", "distance",
                 "to_address"]
    ## free functions of the standard library that leave their reference arguments in place
  refStdChanges = ["move", "swap", "exchange"]
    ## ... and those that leave them moved from or exchanged
  refGroupSep = "\x1e"
  refIntoArg = {"strchr": 0, "strrchr": 0, "strstr": 0, "strcasestr": 0, "strpbrk": 0,
                "memchr": 0, "memrchr": 0, "strtok": 0, "index": 0, "rindex": 0, "strcpy": 0,
                "strncpy": 0, "stpcpy": 0, "strcat": 0, "strncat": 0, "memcpy": 0, "memmove": 0,
                "memset": 0, "fgets": 0, "basename": 0, "dirname": 0, "bsearch": 1, "wcschr": 0,
                "wcsrchr": 0, "wcsstr": 0, "wmemchr": 0}.toTable
    ## C library functions whose result points into the block this argument points into

proc isClosureClass(c: CXCursor): bool =
  ## The class the compiler makes for a lambda. It has no name of its own: libclang up to 15
  ## spells it as nothing, later releases as `(lambda at file:line:column)`.
  let s = spelling(c)
  s.len == 0 or s.startsWith("(lambda")

proc refStrip(c: CXCursor): CXCursor =
  ## `c` without parentheses, casts and the copy a by-value class argument is wrapped in.
  result = unwrap(c)
  while true:
    let k = clang_getCursorKind(result)
    let kids = collectChildren(result)
    if (k == ckCStyleCastExpr or k in cxxCastKinds) and kids.len > 0: result = unwrap(kids[^1])
    elif k == ckCallExpr and kids.len == 1 and
         clang_getCursorKind(clang_getCursorReferenced(result)) == ckConstructor:
      result = unwrap(kids[0])
    else: break

proc canonKind(c: CXCursor): auto = clang_getCanonicalType(clang_getCursorType(c)).kind

proc inStd(d: CXCursor): bool =
  var p = clang_getCursorSemanticParent(d)
  for _ in 0 ..< 12:
    if isNull(p): return false
    if clang_getCursorKind(p) == ckNamespace and spelling(p) == "std": return true
    p = clang_getCursorSemanticParent(p)

proc refObject(ctx: Ctx, call: CXCursor): tuple[has, arrow, implicitThis, operatorForm: bool,
                                                obj: CXCursor] =
  ## The object a method or operator call acts on.
  let kids = collectChildren(call)
  if kids.len == 0: return
  let first = unwrap(kids[0])
  if clang_getCursorKind(first) == ckMemberRefExpr and
     clang_getCursorKind(clang_getCursorReferenced(first)) in refMethodKinds:
    let mk = collectChildren(first)
    if mk.len == 0 or clang_getCursorKind(unwrap(mk[0])) == ckCXXThisExpr:
      return (true, false, true, false, first)
    let toks = ctx.cursorTokens(first)
    return (true, toks.len >= 2 and toks[^2] == "->", false, false, mk[0])
  if spelling(call).startsWith("operator") and clang_Cursor_getNumArguments(call) >= 1:
    return (true, false, false, true, clang_Cursor_getArgument(call, 0))

proc refLvalue(ctx: Ctx, e: CXCursor): RefPath
proc refPointee(ctx: Ctx, e: CXCursor): RefPath

proc refObjectPath(ctx: Ctx, call: CXCursor): RefPath =
  ## Where the object of a method or operator call is.
  let o = ctx.refObject(call)
  if not o.has: return
  if o.implicitThis: RefPath(ok: true, root: "this", disp: "this", steps: @["*"])
  elif o.arrow: ctx.refPointee(o.obj)
  else: ctx.refLvalue(o.obj)

proc refCallRegion(ctx: Ctx, call: CXCursor): RefPath =
  ## What the result of a method or operator call on a class object points into: the storage
  ## that object manages. `std::begin(v)` and the like are the method form written as a call.
  let decl = clang_getCursorReferenced(call)
  let dk = clang_getCursorKind(decl)
  if dk in refMethodKinds or (dk == ckFunctionDecl and spelling(decl).startsWith("operator")):
    result = ctx.refObjectPath(call)
  elif dk == ckFunctionDecl and inStd(decl) and spelling(decl) in refStdKeeps and
       clang_Cursor_getNumArguments(call) >= 1:
    result = ctx.refLvalue(clang_Cursor_getArgument(call, 0))
  if result.ok: result.steps.add [".#", "*"]

proc refLvalue(ctx: Ctx, e: CXCursor): RefPath =
  ## The location an lvalue expression names.
  let u = refStrip(e)
  let kids = collectChildren(u)
  case clang_getCursorKind(u)
  of ckDeclRefExpr:
    if clang_getCursorKind(clang_getCursorReferenced(u)) in [ckVarDecl, ckParmDecl]:
      let key = referencedUsr(u)
      return RefPath(ok: true, root: key, disp: spelling(u), global: key notin ctx.uqLocals)
  of ckMemberRefExpr:
    if clang_getCursorKind(clang_getCursorReferenced(u)) != ckFieldDecl: return
    if kids.len == 0 or clang_getCursorKind(unwrap(kids[0])) == ckCXXThisExpr:
      return RefPath(ok: true, root: "this", disp: "this", steps: @["*", "." & spelling(u)])
    let toks = ctx.cursorTokens(u)
    result = (if toks.len >= 2 and toks[^2] == "->": ctx.refPointee(kids[0])
              else: ctx.refLvalue(kids[0]))
    if result.ok: result.steps.add "." & spelling(u)
  of ckArraySubscriptExpr:
    if kids.len == 2:
      return (if isArrayType(unwrap(kids[0])): ctx.refLvalue(kids[0]) else: ctx.refPointee(kids[0]))
  of ckUnaryOperator:
    let toks = ctx.cursorTokens(u)
    if toks.len > 0 and toks[0] == "*" and kids.len == 1: return ctx.refPointee(kids[0])
  of ckCallExpr: return ctx.refCallRegion(u)
  else: discard

proc refPointee(ctx: Ctx, e: CXCursor): RefPath =
  ## The region the pointer, reference or iterator value `e` points into.
  let u = refStrip(e)
  let kids = collectChildren(u)
  if isArrayType(u): return ctx.refLvalue(u)
  case clang_getCursorKind(u)
  of ckCXXThisExpr: return RefPath(ok: true, root: "this", disp: "this", steps: @["*"])
  of ckUnaryOperator:
    let toks = ctx.cursorTokens(u)
    if kids.len != 1 or toks.len == 0: return
    if toks[0] == "&": return ctx.refLvalue(kids[0])
    if toks[0] in ["++", "--"] or toks[^1] in ["++", "--"]: return ctx.refPointee(kids[0])
    if toks[0] != "*": return
  of ckBinaryOperator:
    if kids.len == 2 and ctx.binOperator(u) in ["+", "-"]:
      for side in kids:
        if canonicalPointer(side) or isArrayType(unwrap(side)): return ctx.refPointee(side)
    return
  of ckCallExpr: return ctx.refCallRegion(u)
  of ckDeclRefExpr, ckMemberRefExpr, ckArraySubscriptExpr: discard
  else: return
  result = ctx.refLvalue(u)                       # a pointer read out of a location
  if result.ok: result.steps.add "*"

proc refClass(ctx: Ctx, p: RefPath): char =
  ## Who else can reach the storage of a region — which decides what a call that is not handed
  ## it may still do to it. `p` private: storage of a local of this function, or managed by a
  ## local container, which nothing outside reaches. `g` reached from a global. `x` reached
  ## through an `@unique` parameter: no other argument of the caller reaches it. `a` through
  ## another parameter as it was passed in. `s` anything else behind a pointer.
  if p.root == "this": return 'a'
  if p.global: return 'g'
  var behindPointer = p.root in ctx.refReferences
  for i, step in p.steps:
    if step == "*" and (i == 0 or p.steps[i - 1] != ".#"): behindPointer = true
  if not behindPointer: return 'p'
  if p.root in ctx.uqParams and ctx.entryValue(p.root):
    return (if p.root in ctx.refExclusive: 'x' else: 'a')
  's'

proc refSource(ctx: Ctx, p: RefPath): string =
  ## The pointer a region is reached through — what has to stay as it is for a pointer into
  ## the region to remain valid — or "" when the region is a variable's own storage. It
  ## carries who else can reach the region (`refClass`).
  if not p.ok: return ""
  var last = -1
  for i, s in p.steps:
    if s == "*": last = i
  if last < 0: return ""
  p.root & refSep & p.steps[0 ..< last].join("/") & refSep & p.disp & refSep & $ctx.refClass(p)

var refRecordCache {.threadvar.}: Table[string, bool]

proc recordHoldsPointer(t: CXType, depth = 0): bool =
  ## Can an object of this struct or class type refer into storage outside itself? A type of
  ## the standard library does when it is an iterator or a view (its containers own what
  ## they point to). Any other type does when it has a pointer or reference member, directly
  ## or in a member or base of such a type: a cursor, a slice, a handle — or an owner, which
  ## cannot be told from them by its layout. What a particular value refers into is then a
  ## matter of where it came from (`refDerivation`).
  let name = $clang_getTypeSpelling(t)
  if name in refRecordCache: return refRecordCache[name]
  refRecordCache[name] = false                    # a type that contains itself through a pointer
  let d = clang_getTypeDeclaration(t)
  # by name: the iterators and views of the standard library, wherever its implementation
  # declares them (a template's members are not always there to be read)
  let lower = name.toLowerAscii
  if "iter" in lower or "string_view" in lower or "span<" in lower: result = true
  elif inStd(d): result = false
  elif depth < 6:
    var parts = collectChildren(d)
    let tmpl = clang_getSpecializedCursorTemplate(d)
    if parts.len == 0 and clang_Cursor_isNull(tmpl) == 0:
      # an instance of a class template has no children of its own: its fields are read from the
      # type, its bases from the template
      proc field(c: CXCursor, data: pointer): cint {.cdecl.} =
        cast[ptr seq[CXCursor]](data)[].add c
        1
      discard clang_Type_visitFields(t, field, addr parts)
      for b in collectChildren(tmpl):
        if clang_getCursorKind(b) == 44: parts.add b
    for f in parts:
      let fk = clang_getCursorKind(f)
      if fk != ckFieldDecl and fk != 44: continue  # 44: a base class
      var ft = clang_getCanonicalType(clang_getCursorType(f))
      while ft.kind in [tyConstantArray, tyIncompleteArray, tyVariableArray]:
        ft = clang_getCanonicalType(clang_getArrayElementType(ft))
      if ft.kind in [tyPointer, tyLValueReference, tyRValueReference] or
         (ft.kind == tyRecord and recordHoldsPointer(ft, depth + 1)):
        result = true
        break
  refRecordCache[name] = result

const scalarKinds = {2'u8 .. 24'u8, 30'u8 .. 32'u8, 100'u8, 106'u8}
  ## the kinds of the arithmetic types, `void`, `nullptr_t` and enumerations

proc valueRefers(t0: CXType, depth = 0): bool =
  ## Can a value of this type refer into storage outside itself? A pointer or a reference does;
  ## a container or an owner of the standard library does when what it holds does; `std::function`
  ## and `std::reference_wrapper` may; any other record when it has such a member. A scalar or a
  ## `std::string` does not: returning one hands out an object of its own.
  let t = clang_getCanonicalType(t0)
  if t.kind in [tyPointer, tyLValueReference, tyRValueReference]: return true
  if t.kind != tyRecord or depth > 6: return t.kind < 0 or t.kind > 255 or uint8(t.kind) notin scalarKinds
  let d = clang_getTypeDeclaration(t)
  let name = spelling(d)
  if not inStd(d):
    if recordHoldsPointer(t): return true
    var parts: seq[CXCursor]
    proc field(c: CXCursor, data: pointer): cint {.cdecl.} =
      cast[ptr seq[CXCursor]](data)[].add c
      1
    discard clang_Type_visitFields(t, field, addr parts)
    let tmpl = clang_getSpecializedCursorTemplate(d)
    for b in collectChildren(if clang_Cursor_isNull(tmpl) == 0: tmpl else: d):
      if clang_getCursorKind(b) == 44: parts.add b
    for f in parts:
      var ft = clang_getCanonicalType(clang_getCursorType(f))
      while ft.kind in [tyConstantArray, tyIncompleteArray, tyVariableArray]:
        ft = clang_getCanonicalType(clang_getArrayElementType(ft))
      if valueRefers(ft, depth + 1): return true
    return false
  if recordHoldsPointer(t): return true
  const selfContained = ["basic_string", "allocator", "char_traits", "less", "greater", "hash",
                         "equal_to", "default_delete", "bitset", "complex", "optional", "vector",
                         "array", "deque", "list", "forward_list", "map", "multimap", "set",
                         "multiset", "unordered_map", "unordered_multimap", "unordered_set",
                         "unordered_multiset", "stack", "queue", "priority_queue", "pair", "tuple",
                         "variant", "monostate", "unique_ptr", "shared_ptr", "weak_ptr", "atomic",
                         "in_place_t", "nullopt_t", "error_code", "thread", "mutex", "ratio",
                         "duration", "time_point", "system_clock", "steady_clock"]
  if name notin selfContained: return true
  for i in 0 ..< max(0, int(clang_Type_getNumTemplateArguments(t))):
    let a = clang_Type_getTemplateArgumentAsType(t, cuint(i))
    if a.kind != 0 and valueRefers(a, depth + 1): return true    # 0: not a type (`array<T, 2>`)
  false

proc refHandle(decl: CXCursor): int =
  ## What kind of thing a variable can hold a reference into storage with: 1 a pointer, 2 a
  ## reference, 3 a struct or class object that can carry one (an iterator, a view, a struct
  ## with a pointer member); 0 none of these.
  let t = clang_getCanonicalType(clang_getCursorType(decl))
  if t.kind == tyPointer: return 1
  if t.kind in [tyLValueReference, tyRValueReference]: return 2
  if t.kind == tyRecord and recordHoldsPointer(t): return 3
  0

proc refPlainCall(e: CXCursor): tuple[has: bool, call: CXCursor] =
  ## The call to an ordinary function — not a method, an operator or a constructor — whose
  ## result the pointer expression `e` is, or is an offset or a member of.
  var u = refStrip(e)
  for _ in 0 ..< 16:
    let k = clang_getCursorKind(u)
    let kids = collectChildren(u)
    if k == ckCallExpr:
      let dk = clang_getCursorKind(clang_getCursorReferenced(u))
      if dk in refMethodKinds or dk == ckConstructor or spelling(u).startsWith("operator"): return
      return (true, u)
    if kids.len == 0: return
    if k in [ckMemberRefExpr, ckArraySubscriptExpr, ckUnaryOperator]: u = refStrip(kids[0])
    elif k == ckBinaryOperator and kids.len == 2:
      u = refStrip(if canonKind(kids[0]) == tyPointer: kids[0] else: kids[1])
    else: return

proc refCallSources(ctx: Ctx, call: CXCursor): tuple[sources, inherits: seq[string]] =
  ## What the result of a call to an ordinary function points into. A function that declares
  ## `@returns_into` says so; the C library's searches and copies return a pointer into their
  ## argument's block; a fresh allocation and any other library function point into nothing the
  ## caller holds. The result of any other function may point into what any of its pointer or
  ## reference arguments holds — a source recorded with the callee's name, so that a use after
  ## that argument is invalidated is reported as unproven.
  let decl = clang_getCursorReferenced(call)
  let dk = clang_getCursorKind(decl)
  let ind = (if dk == ckFunctionDecl: (isIndirect: false, usr: "", disp: "")
             else: indirectFnptr(call))
  let callee = (if ind.isIndirect: ind.disp else: ctx.effectiveCallee(call))
  if dk != ckFunctionDecl and not ind.isIndirect: return
  let na = int(clang_Cursor_getNumArguments(call))
  proc same(ctx: Ctx, arg: CXCursor, res: var tuple[sources, inherits: seq[string]]) =
    ## the result points where the argument does
    let region = ctx.refPointee(arg)
    let s = ctx.refSource(region)
    if s.len > 0: res.sources.add s
    if region.ok and region.root in ctx.refTargets: res.inherits.add region.root
  if not ind.isIndirect:
    var names = @[callee]
    if qualName(decl).len > 0: names.add qualName(decl)
    var declared = false
    var into: seq[string]
    for n in names:
      if n in ctx.returnsInto:
        declared = true
        into.add ctx.returnsInto[n]
    if not declared:
      if callee in ctx.returnContracts: return             # a fresh object
      if callee in refIntoArg:
        if refIntoArg[callee] < na:
          ctx.same(clang_Cursor_getArgument(call, cuint(refIntoArg[callee])), result)
        return
      if inStd(decl):
        # an algorithm returns one of the iterators it was given, or one between them
        for ai in 0 ..< na: ctx.same(clang_Cursor_getArgument(call, cuint(ai)), result)
        return
      if clang_Location_isInSystemHeader(clang_getCursorLocation(decl)) != 0: return
      # A function this run checks for references: its own returns are held to its declaration,
      # and it declares none, so its result points into none of its arguments.
      let def = clang_getCursorDefinition(decl)
      if clang_Cursor_isNull(def) == 0 and inSubjectFile(clang_getCursorLocation(def)) and
         (ctx.prog.refAll or spelling(def) in ctx.prog.refFuncs): return
    let np = int(clang_Cursor_getNumArguments(decl))
    for ai in 0 ..< na:
      let arg = clang_Cursor_getArgument(call, cuint(ai))
      var pname = ""
      var kind = canonKind(arg)
      if ai < np:
        let pd = clang_Cursor_getArgument(decl, cuint(ai))
        pname = spelling(pd)
        kind = canonKind(pd)
      if declared and pname notin into and ("$" & $(ai + 1)) notin into: continue
      var region: RefPath
      if kind == tyPointer: region = ctx.refPointee(arg)
      elif kind == tyLValueReference: region = ctx.refLvalue(arg)
      else: continue
      if not region.ok: continue
      region.steps.add [".#", "*"]
      result.sources.add ctx.refSource(region) & (if declared: "" else: refSep & callee)
    return
  for ai in 0 ..< na:                                      # through a function pointer
    let arg = clang_Cursor_getArgument(call, cuint(ai))
    if canonKind(arg) != tyPointer: continue
    var region = ctx.refPointee(arg)
    if not region.ok: continue
    region.steps.add [".#", "*"]
    result.sources.add ctx.refSource(region) & refSep & callee

proc refDerivation(ctx: Ctx, decl, rhs: CXCursor): tuple[sources, inherits: seq[string]] =
  ## What assigning `rhs` to the variable `decl` makes it refer into: the pointers it is
  ## reached through, and the locals it copies or offsets.
  let h = refHandle(decl)
  if h == 0: return
  let pc = refPlainCall(rhs)
  if pc.has: return ctx.refCallSources(pc.call)
  var u = refStrip(rhs)
  var region: RefPath
  if h == 3:
    # built from one argument of another type (`span<int> sp(v)`): a view of it, not a copy
    let raw = unwrap(rhs)
    if clang_getCursorKind(raw) == ckCallExpr and
       clang_getCursorKind(clang_getCursorReferenced(raw)) == ckConstructor and
       clang_Cursor_getNumArguments(raw) == 1 and
       $clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(
         clang_Cursor_getArgument(raw, 0)))) !=
       $clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(decl))): u = raw
    if clang_getCursorKind(u) == ckDeclRefExpr:
      if referencedUsr(u) in ctx.refTargets: result.inherits.add referencedUsr(u)
      # a copy of a struct holds what each of its members held
      for f in ctx.refAggFields.getOrDefault(referencedUsr(u), @[]): result.inherits.add f.key
      return
    if clang_getCursorKind(u) != ckCallExpr: return
    let ctor = clang_getCursorReferenced(u)
    if clang_getCursorKind(ctor) == ckConstructor:
      # a view built from its parts (`string_view(s.data(), n)`, `span(v)`): it refers into
      # what each pointer or iterator it is given points into, and into each object it is
      # given by reference
      for ai in 0 ..< int(clang_Cursor_getNumArguments(u)):
        let arg = clang_Cursor_getArgument(u, cuint(ai))
        var part: RefPath
        let pk = (if ai < int(clang_Cursor_getNumArguments(ctor)):
                    canonKind(clang_Cursor_getArgument(ctor, cuint(ai)))
                  else: canonKind(arg))
        if pk == tyPointer or (pk == tyRecord and refHandle(arg) == 3):
          part = ctx.refPointee(arg)
        elif pk in [tyLValueReference, tyRValueReference] and canonKind(arg) == tyRecord and
             clang_getCursorKind(refStrip(arg)) in [ckDeclRefExpr, ckMemberRefExpr]:
          part = ctx.refLvalue(arg)
          if part.ok: part.steps.add [".#", "*"]
        else: continue
        if ctx.refSource(part).len > 0: result.sources.add ctx.refSource(part)
        if part.ok and part.root in ctx.refTargets: result.inherits.add part.root
      return
    region = ctx.refCallRegion(u)
  elif h == 2: region = ctx.refLvalue(rhs)
  else: region = ctx.refPointee(rhs)
  if ctx.refSource(region).len > 0: result.sources.add ctx.refSource(region)
  if region.ok and region.root in ctx.refTargets: result.inherits.add region.root

proc refAggSlot(ctx: Ctx, e: CXCursor): tuple[key, root: string, steps: seq[string],
                                               element: bool]

proc refInitLeaves(n: CXCursor, res: var seq[CXCursor]) =
  ## The expressions of a brace initialiser, nested ones included.
  for ch in collectChildren(n):
    if clang_getCursorKind(unwrap(ch)) == 119: refInitLeaves(unwrap(ch), res)   # InitListExpr
    elif clang_isExpression(clang_getCursorKind(ch)) != 0: res.add ch

proc refInitDerivation(ctx: Ctx, init: CXCursor): tuple[sources, inherits: seq[string]] =
  ## What a struct or array initialised with braces holds references into: whatever any of its
  ## initialisers does.
  var leaves: seq[CXCursor]
  refInitLeaves(init, leaves)
  for e in leaves:
    let d = ctx.refDerivation(e, e)
    result.sources.add d.sources
    result.inherits.add d.inherits

proc collectRefFacts(ctx: var Ctx, fn, body: CXCursor, fnKey: string) =
  ## What the reference-validity events of the function being lowered need: which locals can
  ## hold a reference into managed storage, what the function declares it preserves and the
  ## local copies of that, and its range-`for` loops.
  ctx.refTargets = initHashSet[string]()
  ctx.refPromised = initTable[string, string]()
  ctx.refPromisedGlobals = initHashSet[string]()
  ctx.refRangeBodies = initTable[int, tuple[synth, disp, varKey, varDisp, source: string,
                                            line: int]]()
  var promised = ctx.preservesParams.getOrDefault(fnKey, @[])
  if promised.len == 0: promised = ctx.preservesParams.getOrDefault(spelling(fn), @[])
  ctx.refParamOf = initTable[string, string]()
  ctx.refReturnsDeclared = fnKey in ctx.returnsInto or spelling(fn) in ctx.returnsInto
  ctx.refReturns = ctx.returnsInto.getOrDefault(fnKey, @[]) &
                   ctx.returnsInto.getOrDefault(spelling(fn), @[])
  # what it declares it may reallocate or release: with `@invalidates` or `@preserves` on it,
  # the function says so completely — nothing beyond what `@invalidates` lists
  ctx.refDeclared = false
  ctx.refMayInvalidate = @[]
  for name in [fnKey, spelling(fn)]:
    if name in ctx.invalidatesParams or name in ctx.preservesParams: ctx.refDeclared = true
    ctx.refMayInvalidate.add ctx.invalidatesParams.getOrDefault(name, @[])
  ctx.refExclusive = initHashSet[string]()
  ctx.refReferences = initHashSet[string]()
  let exclusive = ctx.uniqueParams.getOrDefault(fnKey, @[]) &
                  ctx.uniqueParams.getOrDefault(spelling(fn), @[])
  ctx.refActive = ctx.refSites.len > 0 or ctx.refDeclared or ctx.refReturnsDeclared
  if not ctx.refActive: return
  var pnames: seq[string]
  var pi = 0
  for p in collectChildren(fn):
    if clang_getCursorKind(p) != ckParmDecl: continue
    inc pi
    pnames.add spelling(p)
    if spelling(p) in promised or ("$" & $pi) in promised: ctx.refPromised[usr(p)] = spelling(p)
    ctx.refParamOf[usr(p)] = spelling(p)
    if ("$" & $pi) in ctx.refReturns: ctx.refReturns.add spelling(p)
    if ("$" & $pi) in ctx.refMayInvalidate: ctx.refMayInvalidate.add spelling(p)
    if spelling(p) in exclusive: ctx.refExclusive.incl usr(p)
    if canonKind(p) in [tyLValueReference, tyRValueReference]: ctx.refReferences.incl usr(p)
    # a parameter the function is declared to release is one it says it invalidates
    for (idx, instr, accessor) in ctx.argContracts.getOrDefault(fnKey, @[]):
      if idx == pi - 1 and instr == ikFree: ctx.refMayInvalidate.add spelling(p)
  for n in promised:
    if n == "this": ctx.refPromised["this"] = "this"
    elif n notin pnames and not n.startsWith("$"): ctx.refPromisedGlobals.incl n
  ctx.refAggFields = initTable[string, seq[tuple[key: string, steps: seq[string]]]]()
  ctx.refLambdas = initTable[string, CXCursor]()
  var stores: seq[tuple[decl, value: CXCursor]]
  var memberStores: seq[tuple[target, value: CXCursor]]
  var braceInits: seq[tuple[decl, init: CXCursor]]
  proc collect(ctx: var Ctx, n: CXCursor, stores: var seq[tuple[decl, value: CXCursor]],
               memberStores: var seq[tuple[target, value: CXCursor]],
               braceInits: var seq[tuple[decl, init: CXCursor]]) =
    let k = clang_getCursorKind(n)
    let kids = collectChildren(n)
    if k == ckVarDecl and canonKind(n) in [tyLValueReference, tyRValueReference]:
      ctx.refReferences.incl usr(n)
    if k == ckVarDecl and kids.len > 0 and clang_isExpression(clang_getCursorKind(kids[^1])) != 0:
      if hasAutomaticStorage(n):
        if clang_getCursorKind(refStrip(kids[^1])) == ckLambdaExpr:
          # a closure: it holds what it captured, and runs its body wherever it is used
          ctx.refLambdas[usr(n)] = refStrip(kids[^1])
          ctx.refTargets.incl usr(n)
        elif clang_getCursorKind(unwrap(kids[^1])) == 119: braceInits.add (n, unwrap(kids[^1]))
        else: stores.add (n, kids[^1])
    elif k == ckBinaryOperator and kids.len == 2 and ctx.binOperator(n) == "=":
      let l = unwrap(kids[0])
      if clang_getCursorKind(l) == ckDeclRefExpr and referencedUsr(l) in ctx.uqLocals:
        stores.add (clang_getCursorReferenced(l), kids[1])
      elif clang_getCursorKind(l) in [ckMemberRefExpr, ckArraySubscriptExpr]:
        memberStores.add (l, kids[1])
    elif k == ckCallExpr and spelling(n) == "operator=" and clang_Cursor_getNumArguments(n) == 2:
      let l = unwrap(clang_Cursor_getArgument(n, 0))
      if clang_getCursorKind(l) == ckDeclRefExpr and referencedUsr(l) in ctx.uqLocals:
        stores.add (clang_getCursorReferenced(l), clang_Cursor_getArgument(n, 1))
    elif k == ckCXXForRangeStmt and kids.len >= 3 and not isArrayType(unwrap(kids[^2])):
      # the loop holds iterators into the range for as long as it runs
      var region = ctx.refLvalue(kids[^2])
      if region.ok:
        region.steps.add [".#", "*"]
        let synth = "range@" & $startOffset(n)
        let v = kids[0]
        let refers = clang_getCursorKind(v) == ckVarDecl and refHandle(v) != 0
        ctx.refTargets.incl synth
        if refers: ctx.refTargets.incl usr(v)
        ctx.refRangeBodies[startOffset(kids[^1])] =
          (synth, ctx.cursorTokens(kids[^2]).join(""), (if refers: usr(v) else: ""),
           spelling(v), ctx.refSource(region), startLine(n))
    for ch in kids: ctx.collect(ch, stores, memberStores, braceInits)
  ctx.collect(body, stores, memberStores, braceInits)
  var grown = true
  while grown:
    grown = false
    proc refersIntoParam(ctx: var Ctx, root: string,
                         d: tuple[sources, inherits: seq[string]]): bool =
      ## records that the local `root` refers into what a parameter holds
      if root in ctx.refParamOf: return false
      var roots = d.inherits
      for s in d.sources: roots.add s.split(refSep)[0]
      for r in roots:
        let base = r.split("\x1d")[0]
        if base in ctx.refParamOf:
          ctx.refParamOf[root] = ctx.refParamOf[base]
          return true
    for b in braceInits:
      # a local struct or array initialised with braces: followed as a whole
      let key = usr(b.decl) & "\x1d"
      let d = ctx.refInitDerivation(b.init)
      if ctx.refersIntoParam(usr(b.decl), d): grown = true
      if key in ctx.refTargets: continue
      if d.sources.len > 0 or d.inherits.len > 0:
        ctx.refTargets.incl key
        ctx.refAggFields.mgetOrPut(usr(b.decl), @[]).add (key, newSeq[string]())
        grown = true
    for st in memberStores:
      # a member of a local struct, or an element of a local array, that is given a reference
      let slot = ctx.refAggSlot(st.target)
      if slot.key.len == 0: continue
      let d = ctx.refDerivation(st.target, st.value)
      if ctx.refersIntoParam(slot.root, d): grown = true
      if slot.key in ctx.refTargets: continue
      if d.sources.len > 0 or d.inherits.len > 0:
        ctx.refTargets.incl slot.key
        ctx.refAggFields.mgetOrPut(slot.root, @[]).add (slot.key, slot.steps)
        grown = true
    for st in stores:
      let key = usr(st.decl)
      if key notin ctx.refTargets:
        let d = ctx.refDerivation(st.decl, st.value)
        if d.sources.len > 0 or d.inherits.len > 0:
          ctx.refTargets.incl key
          grown = true
      if key notin ctx.refParamOf:
        # a local that refers into what a parameter holds
        let d = ctx.refDerivation(st.decl, st.value)
        var roots = d.inherits
        for s in d.sources: roots.add s.split(refSep)[0]
        for r in roots:
          if r in ctx.refParamOf:
            ctx.refParamOf[key] = ctx.refParamOf[r]
            grown = true
            break
      if key notin ctx.refPromised and refHandle(st.decl) in [1, 2]:
        # a local copy of a pointer into what the function declares it preserves
        let r = (if refHandle(st.decl) == 2: ctx.refLvalue(st.value) else: ctx.refPointee(st.value))
        if not r.ok: continue
        var name = ctx.refPromised.getOrDefault(r.root)
        if name.len == 0 and r.global and r.disp in ctx.refPromisedGlobals: name = r.disp
        if name.len > 0:
          ctx.refPromised[key] = name
          grown = true

proc refUndeclaredEffect(ctx: Ctx, root, disp: string, global: bool, text, callee: string,
                         kind, line: int, outp: var seq[Stmt]) =
  ## The function being lowered declares what it may reallocate or release, and here it does
  ## that to something reached through a parameter or a global the declaration does not name.
  if not ctx.refDeclared: return
  var name = ctx.refPromised.getOrDefault(root)
  if name.len == 0: name = ctx.refParamOf.getOrDefault(root)
  if name.len == 0 and root == "this": name = "this"
  if name.len == 0 and global: name = disp
  if name.len == 0 or name in ctx.refMayInvalidate: return
  outp.add emit(ikRefNotPreserved, line, a = text, b = name, cKey = callee, off = kind)

proc refInvalidate(ctx: Ctx, region: RefPath, text, callee: string, kind, line: int,
                   outp: var seq[Stmt], cls = ' ') =
  ## One call may have reallocated or released what `region` holds. `cls` says who else can
  ## reach that storage when it cannot be read from `region` itself (a release names the
  ## pointer, not the block).
  outp.add emit(ikRefInvalidate, line, a = text, b = callee, aKey = region.root,
                bKey = region.steps.join("/"), off = kind,
                cKey = $(if cls != ' ': cls else: ctx.refClass(region)) & region.disp)
  ctx.refUndeclaredEffect(region.root, region.disp, region.global, text, callee, kind, line, outp)

proc refMethodEffect(ctx: Ctx, decl: CXCursor): int =
  ## What a method does to the storage its object manages: -1 leaves it in place, 0 may
  ## reallocate or release it, 1 nothing says.
  if clang_CXXMethod_isConst(decl) != 0: return -1
  let cls = spelling(clang_getCursorSemanticParent(decl))
  let m = spelling(decl)
  for name in [cls & "::" & m, m]:
    if "this" in ctx.invalidatesParams.getOrDefault(name, @[]): return 0
    if "this" in ctx.preservesParams.getOrDefault(name, @[]): return -1
  let handle = cls.toLowerAscii
  if "iter" in handle or "string_view" in handle: return -1   # a reference itself: it manages nothing
  if inStd(decl):
    if m in refKeeps: return -1
    if cls notin refOwners: return -1             # a pair, a stream: nothing handed out of it
    if m == "operator[]": return (if cls.startsWith("unordered_"): 0 else: -1)
    if m in refInserts: return (if cls in refNodeBased: -1 else: 0)
    if m in refChanges: return 0
  1

proc refCallEffects(ctx: Ctx, call: CXCursor, outp: var seq[Stmt]) =
  ## What one call may reallocate or release: the storage of the object a method is called on,
  ## whatever it is handed a writable pointer or reference to, the block it is asked to
  ## release, and — when it is a function of the program itself — anything reached from a
  ## global.
  let decl = clang_getCursorReferenced(call)
  let dk = clang_getCursorKind(decl)
  let line = startLine(call)
  # an operator call has its object, a variable, where a callee is looked for
  let ind = (if dk in refMethodKinds or dk in [ckFunctionDecl, ckConstructor]:
               (isIndirect: false, usr: "", disp: "")
             else: indirectFnptr(call))
  let callee = (if ind.isIndirect: ind.disp
                elif dk in refMethodKinds: spelling(decl)
                else: ctx.effectiveCallee(call))
  var names = @[callee]
  if (dk in refMethodKinds or dk == ckFunctionDecl) and qualName(decl).len > 0:
    names.add qualName(decl)
  proc declares(ctx: Ctx, table: Table[string, seq[string]], names: seq[string],
                pname: string, pos: int): bool =
    for n in names:
      let l = table.getOrDefault(n, @[])
      if (pname.len > 0 and pname in l) or ("$" & $(pos + 1)) in l: return true
  let std = (dk in refMethodKinds or dk in [ckFunctionDecl, ckConstructor, ckDestructor]) and
            inStd(decl)
  var calleeDeclared = false
  if not ind.isIndirect:
    for n in names:
      if n in ctx.invalidatesParams or n in ctx.preservesParams: calleeDeclared = true
  var firstArg = 0
  if dk in refMethodKinds:
    let o = ctx.refObject(call)
    if o.has:
      if o.operatorForm: firstArg = 1
      let p = ctx.refObjectPath(call)
      let eff = ctx.refMethodEffect(decl)
      if p.ok and eff >= 0:
        ctx.refInvalidate(p, (if o.implicitThis: "this" else: ctx.cursorTokens(o.obj).join("")),
                          callee, eff, line, outp)
  let na = int(clang_Cursor_getNumArguments(call))
  let np = (if ind.isIndirect: -1 else: int(clang_Cursor_getNumArguments(decl)))
  let before = outp.len
  for ai in firstArg ..< na:
    let arg = clang_Cursor_getArgument(call, cuint(ai))
    let pos = ai - firstArg
    var region: RefPath
    var pname = ""
    if pos < np:
      let pd = clang_Cursor_getArgument(decl, cuint(pos))
      pname = spelling(pd)
      let pt = clang_getCanonicalType(clang_getCursorType(pd))
      if pt.kind notin [tyPointer, tyLValueReference]: continue
      if clang_isConstQualifiedType(clang_getPointeeType(pt)) != 0: continue
      region = (if pt.kind == tyPointer: ctx.refPointee(arg) else: ctx.refLvalue(arg))
    else:
      let at = clang_getCanonicalType(clang_getCursorType(arg))
      if at.kind != tyPointer or clang_isConstQualifiedType(clang_getPointeeType(at)) != 0: continue
      region = ctx.refPointee(arg)
    if not region.ok: continue
    let text = ctx.cursorTokens(arg).join("")
    let ci = (if ind.isIndirect: ctx.indirectArgContract(ind.usr, pos)
              else: ctx.argContract(callee, pos))
    if (ci.has and ci.instr == ikFree and ci.accessor.len == 0) or
       (not ind.isIndirect and (callee in ctx.deallocators or callee in ctx.customRealloc or
                                callee in ["realloc", "reallocarray"])):
      # the block itself is released or moved: exactly what this pointer holds
      if region.steps.len > 0 and region.steps[^1] == "*":
        var held = region
        held.steps.setLen(held.steps.len - 1)
        ctx.refInvalidate(held, text, callee, 2, line, outp, ctx.refClass(region))
      continue
    var kind = 1
    if not ind.isIndirect:
      if ctx.declares(ctx.invalidatesParams, names, pname, pos): kind = 0
      elif calleeDeclared or callee in knownBorrowFns: continue   # a declaration is complete
      elif std and callee in refStdKeeps: continue
      elif std and callee in refStdChanges: kind = 0
    ctx.refInvalidate(region, text, callee, kind, line, outp)
  # a function of the program can reach its globals without being handed anything
  if ind.isIndirect or ((dk in refMethodKinds or dk in [ckFunctionDecl, ckConstructor]) and not std and
     clang_Location_isInSystemHeader(clang_getCursorLocation(decl)) == 0 and
     callee notin knownBorrowFns and callee notin ctx.deallocators and
     not (dk in refMethodKinds and isClosureClass(clang_getCursorSemanticParent(decl)))):
    # (a closure's call operator is not one of them: its body is read where it runs)
    # ... nor does what it reaches have to be a global: it may be the very object a pointer of
    # this function points into. Only a declaration says what the callee leaves alone.
    var changes: seq[string]
    if calleeDeclared:
      let params = block:
        var ps: seq[string]
        if not ind.isIndirect:
          for i in 0 ..< int(clang_Cursor_getNumArguments(decl)):
            ps.add spelling(clang_Cursor_getArgument(decl, cuint(i)))
        ps
      for n in names:
        for c in ctx.invalidatesParams.getOrDefault(n, @[]):
          if c notin params and not c.startsWith("$") and c != "this": changes.add c
    outp.add emit(ikRefInvalidate, line, b = callee, cKey = changes.join(";"), off = 3,
                  off2 = (if calleeDeclared: 1 else: 0))
    if ctx.refDeclared:
      var told = false                            # already reported for an argument of this call
      for i in before ..< outp.len:
        if outp[i].kind == stInstr and outp[i].ik == ikRefNotPreserved: told = true
      if not calleeDeclared and not told:
        outp.add emit(ikRefNotPreserved, line, a = callee, b = "", cKey = callee, off = 1, off2 = 2)
      for g in changes:
        if g notin ctx.refMayInvalidate:
          outp.add emit(ikRefNotPreserved, line, a = g, b = g, cKey = callee, off = 0)

proc refAggSlot(ctx: Ctx, e: CXCursor): tuple[key, root: string, steps: seq[string],
                                               element: bool] =
  ## The member of a local struct, or the element of a local array, that the lvalue `e` names
  ## — storage inside the local itself, not something reached through a pointer. Steps are
  ## `.name` for a member and `[k]` for an element, `[?]` when the index is not a constant;
  ## `element`: an index is not known, so the slot may be any element.
  var u = unwrap(e)
  var steps: seq[string]
  for _ in 0 ..< 16:
    let k = clang_getCursorKind(u)
    let kids = collectChildren(u)
    if k == ckMemberRefExpr:
      if clang_getCursorKind(clang_getCursorReferenced(u)) != ckFieldDecl or kids.len == 0: return
      let toks = ctx.cursorTokens(u)
      if toks.len >= 2 and toks[^2] == "->": return
      steps.insert("." & spelling(u), 0)
      u = unwrap(kids[0])
    elif k == ckArraySubscriptExpr:
      if kids.len != 2 or not isArrayType(unwrap(kids[0])): return
      let idx = constIntValue(kids[1])
      steps.insert((if idx.known: "[" & $idx.value & "]" else: "[?]"), 0)
      u = unwrap(kids[0])
    elif k == ckDeclRefExpr:
      let key = referencedUsr(u)
      if steps.len == 0 or clang_getCursorKind(clang_getCursorReferenced(u)) != ckVarDecl or
         key notin ctx.uqLocals or key in ctx.uqParams: return
      return (key & "\x1d" & steps.join("/"), key, steps, "[?]" in steps)
    else: return

proc refSlotsMeet(a, b: seq[string]): bool =
  ## Can two slots of one local be the same storage, or one contain the other?
  for i in 0 ..< min(a.len, b.len):
    if a[i] == b[i]: continue
    if a[i].startsWith("[") and b[i].startsWith("[") and (a[i] == "[?]" or b[i] == "[?]"): continue
    return false
  true

proc refEvents(ctx: Ctx, n: CXCursor, outp: var seq[Stmt])
proc refBodyStmts(ctx: Ctx, c: CXCursor, outp: var seq[Stmt])

var refLambdaDepth {.threadvar.}: int

proc refLambdaBody(ctx: Ctx, lambda: CXCursor, outp: var seq[Stmt]) =
  ## The events of a lambda's body, at a place where it may run: where it is called, or handed
  ## to something that may call it.
  if refLambdaDepth >= 2: return                  # a closure that refers to itself
  let kids = collectChildren(lambda)
  if kids.len == 0 or clang_getCursorKind(kids[^1]) != ckCompoundStmt: return
  inc refLambdaDepth
  ctx.refBodyStmts(kids[^1], outp)
  dec refLambdaDepth

proc refLambdaCaptures(ctx: Ctx, lambda: CXCursor): seq[string] =
  ## The locals holding references that the lambda captures BY VALUE — a copy that stays what
  ## it was when the closure was made. (One captured by reference is read when the body runs.)
  let toks = ctx.cursorTokens(lambda)
  var byRefDefault = false
  var byRef, byValue: seq[string]
  var i = 1
  while i < toks.len and toks[i] != "]":
    if toks[i] == "&":
      if i + 1 < toks.len and toks[i + 1] notin [",", "]"]:
        byRef.add toks[i + 1]
        inc i
      else: byRefDefault = true
    elif toks[i] notin [",", "="]: byValue.add toks[i]
    inc i
  let first = startOffset(lambda)
  let last = endOffset(lambda)
  var seen = initHashSet[string]()
  proc walk(ctx: Ctx, n: CXCursor, res: var seq[string], seen: var HashSet[string]) =
    if clang_getCursorKind(n) == ckDeclRefExpr:
      let key = referencedUsr(n)
      let at = startOffset(clang_getCursorReferenced(n))
      if key in ctx.refTargets and key notin seen and not (at >= first and at < last):
        seen.incl key
        let name = spelling(n)
        if name in byValue or (name notin byRef and not byRefDefault): res.add key
    for ch in collectChildren(n): ctx.walk(ch, res, seen)
  ctx.walk(lambda, result, seen)

proc refEvents(ctx: Ctx, n: CXCursor, outp: var seq[Stmt]) =
  ## The reference-validity events of one expression or declaration, in evaluation order: the
  ## uses of the locals that hold references, what each call may invalidate, and what an
  ## assignment makes its target refer into.
  let k = clang_getCursorKind(n)
  if k == ckLambdaExpr:
    ctx.refLambdaBody(n, outp)                    # written where it is handed over: it may run
    return
  let kids = collectChildren(n)
  let line = startLine(n)
  proc derive(ctx: Ctx, decl: CXCursor, disp: string, rhs: CXCursor, line: int,
              outp: var seq[Stmt]) =
    if usr(decl) notin ctx.refTargets: return
    let d = ctx.refDerivation(decl, rhs)
    outp.add emit(ikRefDerive, line, a = disp, aKey = usr(decl),
                  bKey = d.sources.join(refGroupSep), cKey = d.inherits.join(refGroupSep))
  proc rebindable(l: CXCursor): bool =
    ## a variable an assignment gives a new value (a reference is written through instead)
    clang_getCursorKind(l) == ckDeclRefExpr and
      clang_getCursorKind(clang_getCursorReferenced(l)) in [ckVarDecl, ckParmDecl] and
      refHandle(clang_getCursorReferenced(l)) != 2
  case k
  of ckDeclRefExpr:
    let key = referencedUsr(n)
    if key in ctx.refLambdas: ctx.refLambdaBody(ctx.refLambdas[key], outp)   # it may run here
    if key in ctx.refTargets: outp.add emit(ikRefUse, line, a = spelling(n), aKey = key)
    # a struct or an array used as a whole: every reference kept in it
    for f in ctx.refAggFields.getOrDefault(key, @[]):
      outp.add emit(ikRefUse, line, a = spelling(n), aKey = f.key)
    return
  of ckMemberRefExpr, ckArraySubscriptExpr:
    # a member of a local struct that keeps references: the ones in that member only
    let slot = ctx.refAggSlot(n)
    if slot.key.len > 0 and slot.root in ctx.refAggFields:
      let disp = ctx.cursorTokens(n).join("")
      if slot.root in ctx.refTargets:             # ... and what the struct held when it was made
        outp.add emit(ikRefUse, line, a = disp, aKey = slot.root)
      for f in ctx.refAggFields[slot.root]:
        if refSlotsMeet(f.steps, slot.steps):
          outp.add emit(ikRefUse, line, a = disp, aKey = f.key)
      if k == ckArraySubscriptExpr and kids.len == 2: ctx.refEvents(kids[1], outp)
      return
  of ckVarDecl:
    if usr(n) in ctx.refLambdas:
      # the closure holds a copy of each reference it captures by value
      var held: seq[string]
      for key in ctx.refLambdaCaptures(ctx.refLambdas[usr(n)]): held.add key
      outp.add emit(ikRefDerive, line, a = spelling(n), aKey = usr(n),
                    cKey = held.join(refGroupSep))
      return
    for ch in kids: ctx.refEvents(ch, outp)
    if (usr(n) & "\x1d") in ctx.refTargets and kids.len > 0 and
       clang_getCursorKind(unwrap(kids[^1])) == 119:
      let d = ctx.refInitDerivation(unwrap(kids[^1]))
      outp.add emit(ikRefDerive, line, a = spelling(n), aKey = usr(n) & "\x1d",
                    bKey = d.sources.join(refGroupSep), cKey = d.inherits.join(refGroupSep))
    elif kids.len > 0 and clang_isExpression(clang_getCursorKind(kids[^1])) != 0:
      ctx.derive(n, spelling(n), kids[^1], line, outp)
    return
  of ckBinaryOperator:
    if kids.len == 2 and ctx.binOperator(n) == "=":
      ctx.refEvents(kids[1], outp)
      let l = unwrap(kids[0])
      let slot = (if clang_getCursorKind(l) in [ckMemberRefExpr, ckArraySubscriptExpr]:
                    ctx.refAggSlot(l) else: (key: "", root: "", steps: newSeq[string](), element: false))
      if rebindable(l): ctx.derive(clang_getCursorReferenced(l), spelling(l), kids[1], line, outp)
      elif slot.key.len > 0 and slot.key in ctx.refTargets:
        # the member is given a new value: what it held before is no longer used through it
        let d = ctx.refDerivation(l, kids[1])
        outp.add emit(ikRefDerive, line, a = ctx.cursorTokens(l).join(""), aKey = slot.key,
                      bKey = d.sources.join(refGroupSep), cKey = d.inherits.join(refGroupSep),
                      off = (if slot.element: 1 else: 0))
      else: ctx.refEvents(kids[0], outp)
      return
  of ckCallExpr:
    if spelling(n) == "operator=" and clang_Cursor_getNumArguments(n) == 2:
      let l = unwrap(clang_Cursor_getArgument(n, 0))
      if rebindable(l) and referencedUsr(l) in ctx.refTargets:
        let rhs = clang_Cursor_getArgument(n, 1)
        ctx.refEvents(rhs, outp)
        ctx.derive(clang_getCursorReferenced(l), spelling(l), rhs, line, outp)
        return
    for ch in kids: ctx.refEvents(ch, outp)
    ctx.refCallEffects(n, outp)
    return
  else: discard
  for ch in kids: ctx.refEvents(ch, outp)

proc refRangeBody(ctx: Ctx, body: CXCursor, lowered: seq[Stmt]): seq[Stmt] =
  ## The lowered body of a range-`for`, between the uses of the iterators the loop itself
  ## holds: one as each iteration starts, one as it steps to the next. The loop variable, when
  ## it refers into the range, is bound at the start.
  let rb = ctx.refRangeBodies.getOrDefault(startOffset(body))
  if not ctx.refActive or rb.synth.len == 0: return lowered
  result.add emit(ikRefUse, rb.line, a = rb.disp, aKey = rb.synth, off = 1)
  if rb.varKey.len > 0:
    result.add emit(ikRefDerive, rb.line, a = rb.varDisp, aKey = rb.varKey, bKey = rb.source)
  result.add lowered
  result.add emit(ikRefUse, rb.line, a = rb.disp, aKey = rb.synth, off = 1)

proc refBodyStmts(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## The reference-validity events of statement `c` and everything nested in it, with its
  ## `if`s and loops kept as branches and loops — for a lambda's body, which is read from the
  ## source at each place the closure is used. A `return` ends the lambda, not the function
  ## around it, so it transfers nothing here; what follows it is read as reachable. A `switch`
  ## or a `try` is read as one sequence.
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  case k
  of ckCompoundStmt:
    for ch in kids: ctx.refBodyStmts(ch, outp)
  of ckIfStmt:
    var i = 0
    if kids.len >= 3 and clang_getCursorKind(kids[0]) in [ckDeclStmt, ckVarDecl]:
      ctx.refEvents(kids[0], outp)
      i = 1
    if i < kids.len: ctx.refEvents(kids[i], outp)
    var s = Stmt(line: startLine(c), kind: stIf)
    if i + 1 < kids.len: ctx.refBodyStmts(kids[i + 1], s.thenBody)
    if i + 2 < kids.len: ctx.refBodyStmts(kids[i + 2], s.elseBody)
    outp.add s
  of ckForStmt, ckWhileStmt, ckDoStmt:
    # the header runs on every iteration (its initialiser too: reading it again changes nothing)
    var s = Stmt(line: startLine(c), kind: stLoop)
    for i in 0 ..< kids.len - 1: ctx.refEvents(kids[i], s.loopBody)
    if kids.len > 0: ctx.refBodyStmts(kids[^1], s.loopBody)
    s.headerAt = s.loopBody.len
    outp.add s
  of ckCXXForRangeStmt:
    if kids.len >= 3:
      ctx.refEvents(kids[^2], outp)
      let rb = ctx.refRangeBodies.getOrDefault(startOffset(kids[^1]))
      if rb.synth.len > 0:
        outp.add emit(ikRefDerive, startLine(c), a = rb.disp, aKey = rb.synth, bKey = rb.source)
      var inner: seq[Stmt]
      ctx.refBodyStmts(kids[^1], inner)
      var s = Stmt(line: startLine(c), kind: stLoop)
      s.loopBody = ctx.refRangeBody(kids[^1], inner)
      s.headerAt = s.loopBody.len
      outp.add s
  of ckReturnStmt:
    for ch in kids: ctx.refEvents(ch, outp)
  else: ctx.refEvents(c, outp)

proc withoutRefEvents(stmts: seq[Stmt]): seq[Stmt] =
  ## A lowered body without its reference-validity events. A lambda's body is spliced in where
  ## the lambda is called; its reference events are read from the source at each place the
  ## closure is used instead (`refLambdaBody`), a call among them, so they are not kept twice.
  for s in stmts:
    case s.kind
    of stInstr:
      if s.ik notin {ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn,
                      ikRefDistinct}:
        result.add s
    of stIf:
      var c = Stmt(line: s.line, kind: stIf)
      c[] = s[]
      c.thenBody = withoutRefEvents(s.thenBody)
      c.elseBody = withoutRefEvents(s.elseBody)
      result.add c
    of stLoop:
      var c = Stmt(line: s.line, kind: stLoop)
      c[] = s[]
      c.loopBody = withoutRefEvents(s.loopBody)
      # the loop's own header statements start where they did, less what was removed before them
      var before = 0
      for i in 0 ..< min(s.headerAt, s.loopBody.len):
        let h = s.loopBody[i]
        if h.kind == stInstr and
           h.ik in {ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn}: inc before
      c.headerAt = s.headerAt - before
      result.add c
    of stSwitch:
      var c = Stmt(line: s.line, kind: stSwitch)
      c[] = s[]
      c.cases = @[]
      for body in s.cases: c.cases.add withoutRefEvents(body)
      result.add c
    of stTry:
      var c = Stmt(line: s.line, kind: stTry)
      c[] = s[]
      c.tryBody = withoutRefEvents(s.tryBody)
      c.handlers = @[]
      for h in s.handlers: c.handlers.add withoutRefEvents(h)
      result.add c
    of stLabel: result.add s

proc refStmtEvents(ctx: Ctx, c: CXCursor, outp, post: var seq[Stmt]) =
  ## The events of the part of statement `c` that runs when control reaches it (as for
  ## `jmpLocalStmtEvents`).
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  if k == ckDeclStmt or clang_isExpression(k) != 0: ctx.refEvents(c, outp)
  elif k == ckReturnStmt:
    for ch in kids: ctx.refEvents(ch, outp)
    # what the function hands back: a pointer into what a parameter holds is something the
    # caller must know about, so the function declares it
    if kids.len == 1 and not ctx.resultOwns and
       canonKind(kids[0]) in [tyPointer, tyLValueReference, tyRecord]:
      var roots: seq[string]
      var through = ""                            # the callee whose silence makes it only "may"
      let pc = refPlainCall(kids[0])
      let lit = (block:                           # `return (struct Slice){ b->data, n };`
        var u = unwrap(kids[0])
        if clang_getCursorKind(u) == 118 and collectChildren(u).len > 0:
          u = unwrap(collectChildren(u)[^1])
        u)
      if pc.has:
        let d = ctx.refCallSources(pc.call)
        roots = d.inherits
        for s in d.sources:
          let parts = s.split(refSep)
          roots.add parts[0]
          # a source the callee does not declare is a possibility, not a fact: `refSource`'s four
          # parts, then that callee's name
          if parts.len > 4 and through.len == 0: through = parts[4]
      elif clang_getCursorKind(lit) == 119:
        let d = ctx.refInitDerivation(lit)
        roots = d.inherits
        for s in d.sources: roots.add s.split(refSep)[0]
      else:
        let region = ctx.refPointee(kids[0])
        if ctx.refSource(region).len > 0 or (region.ok and region.root in ctx.refTargets):
          roots.add region.root
      for r in roots:
        let name = ctx.refParamOf.getOrDefault(r)
        if name.len > 0 and name notin ctx.refReturns:
          var shown = ""                          # the expression as written, words kept apart
          for t in ctx.cursorTokens(kids[0]):
            if shown.len > 0 and t.len > 0 and shown[^1] in IdentChars and t[0] in IdentChars:
              shown.add ' '
            shown.add t
          outp.add emit(ikRefReturn, startLine(c), a = shown, cKey = through,
                        b = name, off = (if ctx.refReturnsDeclared: 1 else: 0))
          break
  elif k in [ckIfStmt, ckSwitchStmt]:
    var last = 1
    if kids.len >= 3 and clang_getCursorKind(kids[0]) in [ckDeclStmt, ckVarDecl]: last = 2
    for i in 0 ..< min(last, kids.len): ctx.refEvents(kids[i], outp)
  elif k == ckCXXForRangeStmt and kids.len >= 3:
    ctx.refEvents(kids[^2], outp)
    let body = ctx.refRangeBodies.getOrDefault(startOffset(kids[^1]))
    if body.synth.len > 0:
      outp.add emit(ikRefDerive, startLine(c), a = body.disp, aKey = body.synth, bKey = body.source)

# SPATIAL: functions whose argument at this 0-based position is a length / count
# written into a fixed buffer — an untrusted size here is the classic overflow
# (CWE-120 / CWE-787). Emitted as an ikIndex size sink (must be validated).
const sizeArgPos = {
  "memcpy": 2, "memmove": 2, "memset": 2, "strncpy": 2, "strncat": 2,
  "snprintf": 1, "vsnprintf": 1, "fgets": 1, "read": 2, "recv": 2,
}.toTable
# The 0-based position of the DESTINATION buffer argument, so the size sink can check
# the length is APPROPRIATE for that buffer (covers its size), not merely bounded.
const bufArgPos = {
  "memcpy": 0, "memmove": 0, "memset": 0, "strncpy": 0, "strncat": 0,
  "snprintf": 0, "vsnprintf": 0, "fgets": 0, "read": 1, "recv": 1,
}.toTable
# SPATIAL: the 0-based position of the SOURCE (read) buffer for a copy — `len` bytes are also
# READ from here. A read past a shorter-than-`len` source is a memcpy SOURCE over-read (e.g.
# Heartbleed: copy `payload` bytes from a record that only holds `rrec_length`). Checked ONLY
# when the source's size is DECLARED (@counted_by / fixed array); an unsized source is the
# caller's contract, not flagged (else every raw-pointer copy would be RED). memset has no source.
const srcArgPos = {
  "memcpy": 1, "memmove": 1, "strncpy": 1, "strncat": 1,
}.toTable
# SPATIAL: fixed-width binary read/write helpers (cutils.h convention). Each accesses
# `width` bytes at its FIRST argument, a `buf + idx` pointer — the classic binary-parser
# OOB when `idx + width` is not proven within the buffer (`get_u32(bc_buf + pos + 1)` with
# only `pos < bc_len`). Modelled as an ikIndex on `idx` with the highest byte `idx + width-1`
# so the existing bound check requires `idx + width - 1 < size`. get/put are symmetric (a
# read OOB and a write OOB have the same bound); the width is the byte count.
const readWidthFn = {
  "get_u8": 1, "get_u16": 2, "get_u32": 4, "get_u64": 8,
  "get_i8": 1, "get_i16": 2, "get_i32": 4, "get_i64": 8,
  "put_u8": 1, "put_u16": 2, "put_u32": 4, "put_u64": 8,
  "put_i8": 1, "put_i16": 2, "put_i32": 4, "put_i64": 8,
}.toTable

proc lockPath(ctx: Ctx, c: CXCursor): tuple[key, disp, owner: string] =
  ## The object an expression designates, as a key that is the same wherever the same object is
  ## meant: a variable, and from there through fields and elements (`o->s`, `v[i]`). `owner` is the
  ## variable whose own object it is part of ("" once a pointer field has been followed). "" for
  ## anything else. A step through a pointer field that may be assigned later is marked `~`: what
  ## it leads to can change (see ikLockCall, and the assignments scanLockUse reports).
  let e = unwrap(c)
  case clang_getCursorKind(e)
  of ckCXXThisExpr: return ("this", "this", "this")
  of ckDeclRefExpr:
    let u = referencedUsr(e)
    if u in ctx.addressKept: return
    return (u, spelling(e), u)
  of ckUnaryOperator:
    let kids = collectChildren(e)
    if kids.len != 1: return
    if ctx.firstTokenSpelling(e) == "&": return ctx.lockPath(kids[0])    # `&o->in`
    # `(*s)` is the object `s` points to; a pointer read through a pointer is not followed
    if ctx.firstTokenSpelling(e) == "*" and clang_getCursorType(e).kind != tyPointer and
       clang_getCursorType(kids[0]).kind == tyPointer: return ctx.lockPath(kids[0])
  of ckArraySubscriptExpr:
    let kids = collectChildren(e)
    if kids.len != 2 or clang_getCanonicalType(clang_getCursorType(e)).kind == tyPointer: return
    let b = ctx.lockPath(kids[0])
    if b.key.len == 0: return
    let i = unwrap(kids[1])
    let v = constIntValue(i)
    var ik, id: string
    if v.known: (ik, id) = ($v.value, $v.value)
    elif clang_getCursorKind(i) == ckDeclRefExpr and referencedUsr(i) notin ctx.addressKept:
      (ik, id) = (referencedUsr(i), spelling(i))
    else: return
    return (b.key & "[" & ik & "]", b.disp & "[" & id & "]", b.owner)
  of ckMemberRefExpr:
    let field = clang_getCursorReferenced(e)
    if clang_getCursorKind(field) != ckFieldDecl: return
    let kids = collectChildren(e)
    let b = (if kids.len == 0: ("this", "this", "this") else: ctx.lockPath(kids[0]))
    if b[0].len == 0: return
    if spelling(e).len == 0: return b                    # an anonymous struct or union
    let t = clang_getCanonicalType(clang_getCursorType(field))
    let dot = (if kids.len > 0 and
                  clang_getCanonicalType(clang_getCursorType(unwrap(kids[0]))).kind != tyPointer:
                 "." else: "->")
    let pointer = t.kind == tyPointer
    let fixed = not pointer or usr(field) in ctx.setOnceMember or clang_isConstQualifiedType(t) != 0
    return (b[0] & "::" & (if fixed: "" else: "~") & spelling(e), b[1] & dot & spelling(e),
            (if pointer: "" else: b[2]))
  else: discard

proc lockKeyOf(ctx: Ctx, arg: CXCursor): tuple[key, disp, cls, base: string] =
  ## The identity of a lock named by an acquire/release argument: `&s->lock` -> the `s->lock`
  ## field-path key, `&g` / `g` -> the variable key. Returns ("","","","") if not a simple lock ref.
  ## `cls`/`base` are populated ONLY for a FIELD-instance lock carrying an `@lock_class` (its class
  ## name + the base variable's USR) — the v3 stage-3 inputs for the same-class canonical-order check.
  ## A class-keyed global / pointer alias leaves them empty (those collide by key, not by instance).
  var e = unwrap(arg)
  if clang_getCursorKind(e) == ckUnaryOperator and ctx.firstTokenSpelling(e) == "&":
    let kids = collectChildren(e)
    if kids.len >= 1: e = unwrap(kids[0])
  if clang_getCursorKind(e) == ckMemberRefExpr:
    let (fk, fd) = fieldPath(e)
    if fk.len > 0:
      let cls = ctx.fieldClass.getOrDefault(referencedUsr(e), "")  # the lock field's declared class
      var base = ""
      if cls.len > 0:
        let kids = collectChildren(e)                    # the base variable (`a` of `a->lock`)
        if kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
          base = referencedUsr(unwrap(kids[0]))
      return (fk, fd, cls, base)
    let p = ctx.lockPath(e)                              # `&o->s->lock`, `&v[i].lock`
    if p.key.len > 0:
      let kids = collectChildren(e)
      return (p.key, p.disp.replace(".", "->"), ctx.fieldClass.getOrDefault(referencedUsr(e), ""),
              (if kids.len > 0: ctx.lockPath(kids[0]).key else: ""))
  elif clang_getCursorKind(e) == ckDeclRefExpr:
    let u = referencedUsr(e)
    if u in ctx.varClass: return (ctx.varClass[u], ctx.varClass[u], "", "")  # classed global: key by class
    if u in ctx.lockAliasClass:                          # a verified pointer alias of a classed lock
      return (ctx.lockAliasClass[u], ctx.lockAliasClass[u], "", "")
    return (u, spelling(e), "", "")
  ("", "", "", "")

proc requiredLockSink(ctx: Ctx, call: CXCursor, reqExpr: string): tuple[disp, key: string] =
  ## Resolve a `@requires_lock` operand at a CALL SITE. A bare name (`g_lock`) is a global /
  ## file-scope lock -> (name, "") matched by display. A `param->field` form is mapped through
  ## the callee's parameter to THIS call's argument and keyed in the CALLER's space:
  ## `@requires_lock(s->lock)` + `helper(x)` -> (`x->lock`, `<x-USR>::lock`), the same key the
  ## caller's held-set uses for `x->lock`. Unresolvable (param unnamed / arg not a plain var) ->
  ## (reqExpr, "") which matches no held lock = a sound refusal (default-red).
  if "->" notin reqExpr: return (reqExpr, "")
  let parts = reqExpr.split("->")
  if parts.len != 2: return (reqExpr, "")
  let pname = parts[0].strip
  let field = parts[1].strip
  var idx = -1                                   # the callee parameter index named `pname`
  var i = 0
  for k in collectChildren(clang_getCursorReferenced(call)):
    if clang_getCursorKind(k) == ckParmDecl:
      if spelling(k) == pname: idx = i; break
      inc i
  if idx < 0: return (reqExpr, "")
  let kids = collectChildren(call)               # kids[0] = callee ref; args from kids[1]
  if idx + 1 >= kids.len: return (reqExpr, "")
  let arg = unwrap(kids[idx + 1])
  if clang_getCursorKind(arg) == ckDeclRefExpr:
    return (spelling(arg) & "->" & field, referencedUsr(arg) & "::" & field)
  let p = ctx.lockPath(arg)                      # `grow(o->s)`, `grow(&v[i])`
  if p.key.len > 0: return (p.disp & "->" & field, p.key & "::" & field)
  (reqExpr, "")

proc splitBufOff(ctx: Ctx, c: CXCursor, accOff: int):
    tuple[ok: bool, base, idx: CXCursor, idxKey, idxDisp: string, idxOff: int] =
  ## Decompose a pointer expression `buf + idx` (with any constant addends) into its
  ## BUFFER base and the integer INDEX linear form. Constants fold into `accOff`; the
  ## pointer-typed operand is the base and the integer-typed operand the index. Handles
  ## `buf + pos`, `buf + pos + k`, `buf + (pos + k)`. Returns ok=false for shapes it can't
  ## split (two pointers, a product, a non-linear index) — sound: no sink, stays RED elsewhere.
  let u = unwrap(c)
  if clang_getCursorKind(u) == ckBinaryOperator and ctx.binOperator(u) in ["+", "-"]:
    let op = ctx.binOperator(u)
    let kids = collectChildren(u)
    if kids.len == 2:
      let l = unwrap(kids[0]); let r = unwrap(kids[1])
      let lc = constIntValue(l); let rc = constIntValue(r)
      if rc.known: return ctx.splitBufOff(l, accOff + (if op == "+": int(rc.value) else: -int(rc.value)))
      if op == "+" and lc.known: return ctx.splitBufOff(r, accOff + int(lc.value))
      if op == "+":                      # pointer-side + integer-index-side
        if isIntegerType(r) and not isIntegerType(l):
          let ri = ctx.parseLinear(r)
          if ri.ok and ri.key.len > 0: return (true, l, r, ri.key, ri.disp, accOff + ri.off)
        elif isIntegerType(l) and not isIntegerType(r):
          let li = ctx.parseLinear(l)
          if li.ok and li.key.len > 0: return (true, r, l, li.key, li.disp, accOff + li.off)
    return (false, u, u, "", "", 0)
  (true, u, u, "", "", accOff)          # leaf: the buffer itself, only a constant offset

proc rcSkipsArgument(ctx: Ctx, arg: CXCursor): bool

proc stdReads(ctor: CXCursor, pos: int): bool =
  ## A constructor of the standard library whose parameter `pos` can only be read through: a
  ## pointer to const, or a value / reference of a class (a copy). One that takes a pointer to
  ## modifiable memory (`std::unique_ptr<T>(T *)`) adopts it, and is not this.
  if not inStd(ctor): return false
  let p = clang_Cursor_getArgument(ctor, cuint(pos))
  if clang_Cursor_isNull(p) != 0: return false
  let t = clang_getCanonicalType(clang_getCursorType(p))
  if t.kind == tyPointer: return clang_isConstQualifiedType(clang_getPointeeType(t)) != 0
  true

proc ofStdOnly(symbol: string): bool =
  ## Does a function of the standard library work on types of the standard library and builtin
  ## ones only? Its symbol spells the type arguments; with a type of the program among them the
  ## call can run the program's own code.
  const mark = "$@"
  var at = symbol.find(mark)
  while at >= 0:
    if not symbol.continuesWith("N@std@", at + mark.len): return false
    at = symbol.find(mark, at + mark.len)
  true

proc sameRecord(t: CXType, cls: CXCursor): bool =
  var r = clang_getCanonicalType(t)
  if r.kind in [tyLValueReference, tyRValueReference]:
    r = clang_getCanonicalType(clang_getPointeeType(r))
  r.kind == tyRecord and usr(clang_getTypeDeclaration(r)) == usr(cls)

proc transfersOf(cls: CXCursor, assign: bool): seq[CXCursor] =
  ## The copy and move constructors of a class (its assignments, with `assign`).
  for m in collectChildren(cls):
    let mk = clang_getCursorKind(m)
    if (if assign: mk == ckCXXMethod and spelling(m) == "operator=" else: mk == ckConstructor) and
       clang_Cursor_getNumArguments(m) >= 1 and
       sameRecord(clang_getCursorType(clang_Cursor_getArgument(m, 0)), cls): result.add m

proc addEdge(ctx: var Ctx, call, target: CXCursor, callee: string, line: int, kind: CallKind,
             depth = 0) =
  ## A call to `target`, or — where the compiler writes it — to what it calls in turn: the copy or
  ## move of every base and member.
  if clang_CXXMethod_isDefaulted(target) == 0:
    ctx.callEdges.add CallEdge(callee: callee, symbol: usr(target), line: line, kind: kind)
    ctx.wanted.add target
    return
  let cls = clang_getCursorSemanticParent(target)
  var parts: seq[CXCursor]
  proc field(c: CXCursor, data: pointer): cint {.cdecl.} =
    cast[ptr seq[CXCursor]](data)[].add c
    1
  discard clang_Type_visitFields(clang_getCursorType(cls), field, addr parts)
  let tmpl = clang_getSpecializedCursorTemplate(cls)
  for b in collectChildren(if clang_Cursor_isNull(tmpl) != 0: cls else: tmpl):
    if clang_getCursorKind(b) == ckCXXBaseSpecifier: parts.add b
  for p in parts:
    var t = clang_getCanonicalType(clang_getCursorType(p))
    while t.kind == tyConstantArray: t = clang_getCanonicalType(clang_getArrayElementType(t))
    if t.kind != tyRecord:
      # (a base that depends on the template's parameters has no record to look into)
      if clang_getCursorKind(p) == ckCXXBaseSpecifier:
        ctx.callEdges.add CallEdge(callee: callee & " (base " & spelling(p) & ")", line: line,
                                   kind: kind, unsettled: true)
      continue
    let d = clang_getTypeDeclaration(t)
    if inStd(d): continue
    let members = collectChildren(d)
    if depth > 8 or (members.len == 0 and
                     clang_Cursor_isNull(clang_getSpecializedCursorTemplate(d)) == 0):
      # an instance does not list its members: they are those of the template
      var written = depth > 8
      for m in transfersOf(clang_getSpecializedCursorTemplate(d),
                           clang_getCursorKind(target) == ckCXXMethod):
        if clang_CXXMethod_isDefaulted(m) == 0: written = true
      if written:
        ctx.callEdges.add CallEdge(callee: spelling(d) & "::" & spelling(target), line: line,
                                   kind: kind, unsettled: true)
      continue
    for m in transfersOf(d, clang_getCursorKind(target) == ckCXXMethod):
      ctx.addEdge(call, m, spelling(m), line, kind, depth + 1)

proc addCallEdge(ctx: var Ctx, call: CXCursor, callee: string, line: int, how: CallKind) =
  ## The ownership-flow edge of one call.
  let ind = indirectFnptr(call)
  if ind.isIndirect and how != ckUncontracted:
    # through a pointer with a declared `@calls` set every store of which keeps it: to each of them
    let targets = ctx.trustedTargets(ind.usr)
    for t in targets: ctx.callEdges.add CallEdge(callee: t, line: line, kind: how)
    if targets.len > 0: return
  let target = calledDecl(call)
  if ind.isIndirect or clang_Cursor_isNull(target) != 0 or
     not isFuncLikeKind(clang_getCursorKind(target)):
    let what = (if callee.len > 0: callee
                elif memberPointer(call).has: "call through a pointer to member (line " & $line & ")"
                else: "call whose function is not known (line " & $line & ")")
    ctx.callEdges.add CallEdge(callee: what, line: line, kind: how, unsettled: true)
  elif ctx.dispatchesElsewhere(call, target):
    ctx.callEdges.add CallEdge(callee: callee & " (virtual)", line: line, kind: how,
                               unsettled: true)
  else: ctx.addEdge(call, target, callee, line, how)

proc addOwnerEdge(ctx: var Ctx, init: CXCursor, line: int) =
  ## The constructor an object built from what another one holds is built by (`Host h(std::move(p))`).
  let e = unwrap(init)
  if clang_getCursorKind(e) != ckCallExpr: return
  let target = clang_getCursorReferenced(e)
  if clang_getCursorKind(target) == ckConstructor and not inStd(target):
    ctx.addCallEdge(e, spelling(e), line, ckContracted)

proc allocatedResource(ctx: Ctx, rhs: CXCursor, owner: string, line: int):
    tuple[allocates: bool, res: string]

proc ownedResult(ctx: Ctx, e: CXCursor): tuple[owned: bool, res: string] =
  ## Does `e` hand its reader an object to release: an allocation, or a call declared `@owns`? An
  ## object returned by value releases itself, and `realloc` is about the block it is given.
  let a = unwrap(e)
  let k = clang_getCursorKind(a)
  if k notin [ckCallExpr, ckCXXNewExpr]: return
  let line = startLine(a)
  if k == ckCallExpr and (spelling(a) == "realloc" or spelling(a) in ctx.customRealloc or
                          clang_getCanonicalType(clang_getCursorType(a)).kind == 105): return
  let al = ctx.allocatedResource(a, "", line)
  if al.allocates: return (true, al.res)
  if k == ckCallExpr and spelling(a) in ctx.returnContracts and
     ctx.returnContracts[spelling(a)].kind == rcOwned:
    return (true, ctx.resourceFor("", line))

proc lowerTemporary(ctx: var Ctx, e: CXCursor, outp: var seq[Stmt], lowered = false):
    tuple[key, disp: string] =
  ## An allocation no variable receives (`look(malloc(n))`, `make();`), lowered as if one did:
  ## it is owned here until something takes it. Empty when `e` allocates nothing. `lowered`: the
  ## call itself has been.
  let al = ctx.ownedResult(e)
  if not al.owned: return
  let a = unwrap(e)
  let k = clang_getCursorKind(a)
  let line = startLine(a)
  if lowered: discard
  elif k == ckCallExpr: ctx.lowerCall(a, line, outp)
  else:
    ctx.scanMayThrow(a, outp)
    for ch in collectChildren(a): ctx.lowerExprCalls(ch, outp)
  result = ("temporary:" & $startOffset(a),
            (if k == ckCallExpr: spelling(a) & "(…)" else: "new …"))
  outp.add emit(ikAlloc, line, a = result.disp, b = al.res, aKey = result.key)
  ctx.tracked[result.key] = true

proc lowerDiscarded(ctx: var Ctx, e: CXCursor, outp: var seq[Stmt]) =
  ## The allocations whose result an expression uses up without keeping it: dropped as a statement
  ## of its own, tested (`if (malloc(n))`), read or written through (`*make() = 0`). The calls
  ## in it have been lowered.
  let c = unwrap(e)
  let kids = collectChildren(c)
  case clang_getCursorKind(c)
  of ckCallExpr, ckCXXNewExpr:
    let mc = memberCallOn(c)
    if mc.has and mc.meth == "release" and mc.key in ctx.raiiVars and callsStd(c):
      # `p.release();` gives the object up to nobody, unless its raw pointer went somewhere before
      if mc.key notin ctx.rawHandedOut:
        ctx.ensureReleasedResource()
        let key = "temporary:" & $startOffset(c)
        outp.add emit(ikMove, startLine(c), a = mc.disp, aKey = mc.key)
        outp.add emit(ikAlloc, startLine(c), a = mc.disp & ".release()", b = releasedResName, aKey = key)
        ctx.tracked[key] = true
      return
    discard ctx.lowerTemporary(c, outp, lowered = true)
  of ckUnaryOperator, ckMemberRefExpr, ckArraySubscriptExpr:
    # an address in the object leads back to it: `&make()->n`, or a member that is an array
    if ctx.firstTokenSpelling(c) != "&" and not isArrayType(c):
      for ch in kids: ctx.lowerDiscarded(ch, outp)
  of ckBinaryOperator:
    if kids.len == 2 and ctx.binOperator(c) in ["==", "!=", "&&", "||", "<", ">", "<=", ">="]:
      for ch in kids: ctx.lowerDiscarded(ch, outp)
  else: discard

proc lowerCallCore(ctx: var Ctx, call: CXCursor, line: int, outp: var seq[Stmt]) =
  # A member call resolves its contracts by the CLASS::method the object dispatches to: the
  # class it was locally constructed as when known (dynType — a virtual call through a base
  # pointer / reference devirtualised by the construction in view), else the static class of
  # the referenced method. Used only when such a qualified contract exists; the plain name
  # keeps the deallocator / lock / libc vocabulary working.
  let callee = block:
    let r = calledDecl(call)
    var q = ""
    if clang_getCursorKind(r) == ckCXXMethod:
      var cls = spelling(clang_getCursorSemanticParent(r))
      let mc = memberCallOn(call)
      if mc.has and mc.key in ctx.dynType: cls = ctx.dynType[mc.key]
      q = cls & "::" & spelling(r)
    elif clang_getCursorKind(r) == ckConstructor:
      # a constructor's contracts live under `Class::Class`
      q = spelling(clang_getCursorSemanticParent(r)) & "::" & spelling(r)
    if q.len > 0 and (ctx.argContracts.hasKey(q) or ctx.bodyContracts.hasKey(q) or
                      ctx.returnContracts.hasKey(q) or q in ctx.nothrowFuncs or
                      ctx.ownsOut.hasKey(q)): q
    elif spelling(call).len == 0 and memberPointer(call).has: spelling(r)
    else: ctx.effectiveCallee(call)
  # Assignment to a CLASS-typed owner (`y = std::move(x)` / `y = T(...)`) is not a BinaryOperator
  # in C++ — it is a call to `operator=`, which libclang reports as a CallExpr spelled
  # "operator=" whose first child is the LHS and last child the RHS. Lowered as a plain call, the LHS
  # owner looked like an escape into an uncontracted callee. Instead: the RHS's moved-from
  # variables are moved out (later use = USE_AFTER_MOVE), and the LHS owner takes ownership
  # afresh — its previous resource is released by the move-assignment / destructor (never a
  # leak), which is exactly the RAII guarantee `@raii` / unique_ptr declare.
  block lambdaCall:
    # `v()` on a local bound to a lambda, or an immediately-invoked `[..]{..}()`: THIS is where
    # the body runs. Lowering it at the definition instead (the old behaviour) both invented a
    # release that had not happened and hid a real one — calling a cleanup lambda twice reported
    # nothing at all. Splice the stored body here; each call runs it again.
    if spelling(call) == "operator()":
      let ok = collectChildren(call)
      if ok.len >= 1:
        let obj = unwrap(ok[0])
        if clang_getCursorKind(obj) == ckDeclRefExpr and referencedUsr(obj) in ctx.lambdaBodies:
          for st in withoutRefEvents(ctx.lambdaBodies[referencedUsr(obj)]):
            outp.add relined(st, line)
          return
        if clang_getCursorKind(obj) == ckLambdaExpr:
          let lb = collectChildren(obj)
          if lb.len >= 1:
            ctx.lambdaSpans.add (startOffset(obj), endOffset(obj))
            for st in withoutRefEvents(ctx.lowerBody(@[lb[^1]])): outp.add st
          return
  if callee == "operator=":
    let ok = collectChildren(call)
    if ok.len >= 2:
      # children: [LHS, (callee ref — present for a library class such as unique_ptr,
      # absent for a defaulted user move-assignment), RHS] — the object FIRST, the value LAST.
      let lhs = ownerRef(ok[0])
      if lhs.has and lhs.key in ctx.raiiVars:
        let mvs = ctx.ownedOperandsIn(ok[^1])
        if mvs.len > 0 and not inStd(calledDecl(call)):
          ctx.addCallEdge(call, spelling(call), line, ckContracted)
        if mvs.len == 1 and ctx.raiiVars.getOrDefault(mvs[0].key, "") == ctx.raiiVars[lhs.key]:
          # `y = std::move(x)` between owners of the same class: y takes x's resource (its own
          # previous one is released by the move-assignment); only the handle x is moved-from.
          outp.add emit(ikRaiiMove, line, a = mvs[0].disp, b = lhs.disp, aKey = mvs[0].key, bKey = lhs.key)
          return
        for mv in mvs: ctx.moveOwner(mv.key, mv.disp, line, outp)
        outp.add emit(ikRaiiAlloc, line, a = lhs.disp, b = ctx.raiiVars[lhs.key], aKey = lhs.key)
        for mv in mvs:   # a raw handle the owner took: now a borrow of the owner (see lowerStmt)
          if mv.key notin ctx.raiiVars and mv.key notin ctx.structOwnerVars and
             ctx.tracked.getOrDefault(mv.key, false):
            outp.add emit(ikInterior, line, a = mv.disp, b = lhs.disp, aKey = mv.key, bKey = lhs.key)
        return
      if lhs.has and lhs.key in ctx.structOwnerVars:
        # whole-struct assignment `g = std::move(h)`: every owner field of the source moves out
        # and every OWNED field of the target is owned afresh (its old resource is released by
        # the move-assignment / destructor). Borrowed fields (a `Holder&` parameter) stay borrows.
        let mvs = ctx.ownedOperandsIn(ok[^1])
        if mvs.len > 0 and not inStd(calledDecl(call)):
          ctx.addCallEdge(call, spelling(call), line, ckContracted)
        let dst = ctx.structOwnerVars[lhs.key]
        if mvs.len == 1 and mvs[0].key in ctx.structOwnerVars and
           ctx.structOwnerVars[mvs[0].key].len == dst.len:
          # `g = std::move(h)`: field-wise handle move into g's OWNED fields; a borrowed field
          # (a `Holder&` parameter) just sees the source moved out, as before.
          let src = ctx.structOwnerVars[mvs[0].key]
          for i, f in dst:
            if f.key in ctx.raiiVars:
              outp.add emit(ikRaiiMove, line, a = src[i].disp, b = f.disp, aKey = src[i].key, bKey = f.key)
            else:
              ctx.moveOwner(src[i].key, src[i].disp, line, outp)
          return
        for mv in mvs: ctx.moveOwner(mv.key, mv.disp, line, outp)
        for f in dst:
          if f.key in ctx.raiiVars:
            outp.add emit(ikRaiiAlloc, line, a = f.disp, b = ctx.raiiVars[f.key], aKey = f.key)
        return
  # A DEREFERENCING member operator on an owner — `*up` / `up->f` / `up[i]` — is a CallExpr
  # spelled "operator*" / "operator->" / "operator[]" whose children are the OBJECT and the
  # operator ref (object FIRST, unlike a normal call). Lowered as a call, the object read as a
  # function-pointer variable (ikIndirectCall — inert for the temporal engine), so dereferencing
  # a moved-from unique_ptr was never a USE. It is one. Only the dereferencing operators count:
  # `operator bool` / `==` / `!=` on a moved-from owner are well-defined C++ (it is null), so
  # treating them as uses would be a false RED.
  if callee == "operator*" or callee == "operator->" or callee == "operator[]":
    for ch in collectChildren(call):
      let obj = ownerRef(ch)
      if obj.has and ctx.tracked.getOrDefault(obj.key, false):
        outp.valueRead(obj.disp, obj.key, line)
        return
  let isMove = line in ctx.moveLines
  # CONCURRENCY (v3 stage 4): a call THROUGH a function pointer. Resolve it against the pointer's
  # declared `@calls(...)` targets so the lock-balance pass can gate it — an undeclared pointer held
  # while locked is refused; declared targets contribute their `@acquires` locks to the order check.
  let ind = indirectFnptr(call)
  if ind.isIndirect:
    let targets = ctx.trustedTargets(ind.usr)
    if ind.usr in ctx.fnptrBroken:
      let broken = ctx.fnptrBroken[ind.usr]
      outp.add emit(ikFnAssign, line, a = ind.disp, off = 2,
                    b = "line " & $broken.line & " stores " & broken.what)
    var acqDisps: seq[string]                          # the locks the declared targets are to acquire
    for t in targets:
      for e in ctx.acquiresExprs.getOrDefault(t, @[]): acqDisps.add e
    outp.add emit(ikIndirectCall, line, a = ind.disp,
                  aKey = (if targets.len > 0: "T" else: ""), b = acqDisps.join(";"))
  # CONCURRENCY: a recognised lock acquire / release (`pthread_mutex_lock(&m)` / unlock)
  # toggles the lock named by its first argument in the flow-sensitive held-set.
  if callee in lockAcquirers or callee in lockReleasers:
    let lkids = collectChildren(call)
    if lkids.len >= 2:                              # lkids[0] = callee ref, lkids[1] = &lock
      let (lk, ld, lc, lb) = ctx.lockKeyOf(lkids[1])
      if lk.len > 0:
        # b = the lock's @lock_class (field-instance only), bKey = its base var — the same-class
        # canonical-order inputs; empty for class-keyed globals / aliases.
        outp.add emit((if callee in lockAcquirers: ikLockAcquire else: ikLockRelease),
                      line, a = ld, aKey = lk, b = lc, bKey = lb)
      else: outp.add emit(ikLockUnknown, line, b = callee)
  # CONCURRENCY precondition: a call to a callee declared `@requires_lock(m)` — the lock-balance
  # pass verifies `m` is held here. Global locks match by display; `param->field` locks resolve
  # through this call's argument to a key in the caller's held-set (struct-based locking).
  for reqLock in ctx.requiresLockByCallee.getOrDefault(callee, @[]):
    let (disp, key) = ctx.requiredLockSink(call, reqLock)
    outp.add emit(ikRequiredLockCall, line, a = callee, b = disp, bKey = key)
  # CONCURRENCY cross-function lock flow: a callee declared `@acquires(C)` leaves C held in the
  # CALLER after the call; `@releases(C)` requires C held at entry and drops it. Modelling that in
  # the caller's held-set makes the within-function lock-order / double-lock / unlock checks span
  # the call boundary — cross-function AB-BA falls out of the existing LOCK_ORDER_VIOLATION, with
  # no new check. `param->field` locks resolve to the SAME key direct acquires use (struct-based
  # locking); a global (empty key) is skipped here — its direct acquire keys by USR, so emitting a
  # display-keyed sink would mismatch (the global key-unification is a separate follow-up).
  for acq in ctx.acquiresExprs.getOrDefault(callee, @[]):
    var (disp, key) = ctx.requiredLockSink(call, acq)
    if key.len == 0 and acq in ctx.lockClasses: (disp, key) = (acq, acq)  # `@acquires(X)` class
    if key.len > 0: outp.add emit(ikLockAcquire, line, a = disp, aKey = key)
  for rel in ctx.releasesExprs.getOrDefault(callee, @[]):
    var (disp, key) = ctx.requiredLockSink(call, rel)
    if key.len == 0 and rel in ctx.lockClasses: (disp, key) = (rel, rel)
    if key.len > 0: outp.add emit(ikLockRelease, line, a = disp, aKey = key)
  ctx.emitUniqueChecks(call, callee, line, outp)
  ctx.emitDistinctChecks(call, callee, line, outp)
  # INVARIANT at the call: a callee's `@invariant(param >= K)` is what its body assumes of that
  # parameter, so each call must establish it for the argument it passes.
  for lo in ctx.lowInvariants.getOrDefault(callee, @[]):
    let decl = clang_getCursorReferenced(call)
    let np = int(clang_Cursor_getNumArguments(decl))
    let na = int(clang_Cursor_getNumArguments(call))
    for pi in 0 ..< min(np, na):
      if spelling(clang_Cursor_getArgument(decl, cuint(pi))) != lo.fieldExpr: continue
      let arg = clang_Cursor_getArgument(call, cuint(pi))
      let uns = isUnsignedInteger(unwrap(arg))
      if uns and lo.lowConst <= 0: continue          # `>= 0` by type
      let lin = ctx.parseLinear(arg)
      if lin.ok and lin.key.len == 0:
        if lin.off < lo.lowConst:
          outp.add emit(ikArgLowCheck, line, a = $lin.off, b = callee, bKey = lo.fieldExpr,
                        off = lo.lowConst, cKey = "@const")
      elif lin.ok:
        outp.add emit(ikArgLowCheck, line, a = lin.disp, aKey = lin.key, b = callee,
                      bKey = lo.fieldExpr, off = lo.lowConst, off2 = lin.off,
                      cKey = (if isUnsignedInteger(unwrap(arg)) and lin.off >= 0: "u" else: ""))
      else:
        outp.add emit(ikArgLowCheck, line, a = ctx.cursorTokens(unwrap(arg)).join(""), b = callee,
                      bKey = lo.fieldExpr, off = lo.lowConst, cKey = "@opaque")
  for inv in ctx.invariants.getOrDefault(callee, @[]):
    # `@invariant(p REL q)` between two parameters: the call must establish it for the
    # arguments. (An invariant naming a field is a property of the object, kept by its writers.)
    let decl = clang_getCursorReferenced(call)
    let np = min(int(clang_Cursor_getNumArguments(decl)), int(clang_Cursor_getNumArguments(call)))
    var li = -1
    var ri = -1
    for pi in 0 ..< np:
      let pn = spelling(clang_Cursor_getArgument(decl, cuint(pi)))
      if pn == inv.lhsExpr: li = pi
      if pn == inv.rhsExpr: ri = pi
    if li < 0 or ri < 0: continue
    let la = clang_Cursor_getArgument(call, cuint(li))
    let ra = clang_Cursor_getArgument(call, cuint(ri))
    let ll = ctx.parseLinear(la)
    let rl = ctx.parseLinear(ra)
    let tag = callee & "|" & inv.lhsExpr & " " & inv.rel & " " & inv.rhsExpr
    let relBits = (if inv.rel == "<=": 1 else: 0) or (if isUnsignedInteger(unwrap(ra)): 2 else: 0)
    if ll.ok and rl.ok:
      outp.add emit(ikArgRelCheck, line, a = ll.disp, aKey = ll.key, off = ll.off,
                    b = rl.disp, bKey = rl.key, off2 = rl.off, cKey = tag, off3 = relBits)
    else:
      outp.add emit(ikArgRelCheck, line, a = "@opaque", cKey = tag, off3 = relBits)
  # SPATIAL size sink: if this callee takes a length argument and it is an untrusted
  # scalar parameter with no bound on the path, that is a buffer-overflow risk.
  if callee in sizeArgPos:
    let kids = collectChildren(call)
    let pos = sizeArgPos[callee] + 1            # +1: kids[0] is the callee reference
    if pos < kids.len:
      var lin = ctx.parseLinear(kids[pos])           # the length, possibly `len ± k`
      var lenConst = false
      if lin.ok and lin.key.len == 0:
        # a CONSTANT length: carried by a value of its own, bounded to exactly that constant,
        # so it is checked against a fixed-size destination / source like any other length
        lenConst = true
        lin.key = "@size:" & $line & ":" & $outp.len
        lin.disp = ctx.cursorTokens(unwrap(kids[pos])).join("")
        if lin.off != high(int):
          outp.add emit(ikValidate, line, a = lin.disp, aKey = lin.key, off = lin.off + 1)
        outp.add emit(ikLowBound, line, a = lin.disp, aKey = lin.key, off = lin.off)
        lin.off = 0
      elif not lin.ok:
        # a length koichiro cannot read as `variable ± constant`: no bound check can be matched
        # to it, so the sink carries no key and is reported
        lin = (true, "", ctx.cursorTokens(unwrap(kids[pos])).join(""), 0)
      block:
        var sz = -1                         # the destination buffer's size, if a fixed array
        var bsym = ""                       # or its symbolic allocation count, if malloc'd
        let bp = bufArgPos.getOrDefault(callee, -1) + 1   # +1: kids[0] is the callee ref
        if bp >= 1 and bp < kids.len:
          let bufc = unwrap(kids[bp])
          if clang_getCursorKind(bufc) == ckDeclRefExpr:
            sz = fixedArraySize(bufc)
            if sz < 0: bsym = ctx.bufSizeSym.getOrDefault(referencedUsr(bufc)).symKey
          elif clang_getCursorKind(bufc) == ckMemberRefExpr:
            sz = fixedArraySize(bufc)    # a fixed-size array member `memcpy(s->buf, …)`
        let uns = isUnsignedInteger(unwrap(kids[pos]))   # unsigned length: >= 0 by type
        if not lenConst or sz >= 0 or bsym.len > 0:   # a constant needs a known size to check
          outp.add emit(ikIndex, line, a = lin.disp, b = "size",
                        aKey = lin.key, off = sz, off2 = lin.off, bKey = bsym,
                        cKey = (if uns: "u" else: ""))
        # SPATIAL source-read sink: the copy also READS `len` bytes from the source buffer. When
        # the source's size is DECLARED, check the read stays within it (the memcpy SOURCE
        # over-read — Heartbleed). Only for a known source size; an unsized source is not flagged.
        let sp = srcArgPos.getOrDefault(callee, -1) + 1
        if sp >= 1 and sp < kids.len:
          var ssz = -1
          var ssym = ""
          let srcc = unwrap(kids[sp])
          if clang_getCursorKind(srcc) == ckDeclRefExpr:
            ssz = fixedArraySize(srcc)
            if ssz < 0: ssym = ctx.bufSizeSym.getOrDefault(referencedUsr(srcc)).symKey
          elif clang_getCursorKind(srcc) == ckMemberRefExpr:
            ssz = fixedArraySize(srcc)
          if (ssz >= 0 or ssym.len > 0) and lin.key.len > 0:
            outp.add emit(ikIndex, line, a = lin.disp, b = "rsize",   # rsize = a READ length
                          aKey = lin.key, off = ssz, off2 = lin.off, bKey = ssym,
                          cKey = (if uns: "u" else: ""))
  # SPATIAL fixed-width read/write sink: `get_u32(buf + idx)` accesses `width` bytes at
  # `buf + idx`. The highest byte is `idx + width - 1`, which must be within the buffer —
  # emitted as an ikIndex on `idx` with that offset so the bound check requires it < size.
  if callee in readWidthFn:
    let kids = collectChildren(call)
    if kids.len >= 2:
      let width = readWidthFn[callee]
      let sp = ctx.splitBufOff(unwrap(kids[1]), 0)
      if sp.ok and sp.idxKey.len > 0:
        var sz = -1                         # the buffer's fixed size, if known
        var bsym = ""                       # or its symbolic allocation count / @counted_by size
        var bsymOff = 0
        if clang_getCursorKind(sp.base) == ckDeclRefExpr:
          sz = fixedArraySize(sp.base)
          if sz < 0:
            let s = ctx.bufSizeSym.getOrDefault(referencedUsr(sp.base))
            bsym = s.symKey; bsymOff = s.off
        elif clang_getCursorKind(sp.base) == ckMemberRefExpr:
          sz = fixedArraySize(sp.base)
          if sz < 0:
            let (fk, _) = fieldPath(sp.base)
            if fk.len > 0:
              let s = ctx.bufSizeSym.getOrDefault(fk)
              bsym = s.symKey; bsymOff = s.off
        let uns = isUnsignedInteger(sp.idx)
        outp.add emit(ikIndex, line, a = sp.idxDisp, aKey = sp.idxKey,
                      off = sz, off2 = sp.idxOff + width - 1, bKey = bsym,
                      cKey = (if uns: "u" else: ""), off3 = bsymOff)
  # Track how this call participates in the ownership flow (for the per-flow /
  # trusted-frontier coverage views). Recorded once per call, taking the strongest
  # kind seen across its tracked pointer args (uncontracted > contracted > known).
  var edgeKind = ckKnown
  var edgeSeen = false
  proc note(k: CallKind) =
    edgeSeen = true
    if ord(k) > ord(edgeKind): edgeKind = k
  # GLOBAL free effect (`@frees(g)` on the callee, g a file-scope global): this call releases the
  # global's origin. Emit a free of the global HERE when it currently carries an obligation in this
  # function (`g = data` aliased it) — so `free(data); g = data; sink()` is a DOUBLE_FREE across the
  # static-global channel (Juliet _45), modularly. Guarded by ctx.tracked so a call where the global
  # holds nothing here emits nothing (no spurious UNKNOWN_VAR).
  for g in ctx.funcFreesGlobal.getOrDefault(callee, @[]):
    if ctx.tracked.getOrDefault(g.usr, false):
      outp.add emit(ikFree, line, a = g.name, aKey = g.usr); note(ckContracted)
  # A member call `obj.method(...)` is a CallExpr whose callee child is a MemberRefExpr on
  # `obj` — so `obj` is NOT an argument and was never a USE. For a tracked owner (an `@raii`
  # local) that hid every use-after-move (`l0.read()` after `std::move(l0)`). Emit the use.
  block memberUse:
    let mp = memberPointer(call)
    if mp.has:                                    # `(obj.*m)(…)`: the same on the object
      let obj = ownerRef(mp.obj)
      if obj.has and ctx.tracked.getOrDefault(obj.key, false):
        outp.add emit(ikUse, line, a = obj.disp, aKey = obj.key)
    let mk = collectChildren(call)
    if mk.len >= 1 and clang_getCursorKind(unwrap(mk[0])) == ckMemberRefExpr:
      let mkids = collectChildren(unwrap(mk[0]))
      if mkids.len >= 1:
        let obj = ownerRef(mkids[0])
        if obj.has and ctx.raiiVars.getOrDefault(obj.key, "") == movedValueType and
           spelling(call) in movedValueResets and "@N@std@" in referencedUsr(call):
          # `s.clear()` / `s.assign(..)` on a followed value: it holds a known value again
          outp.add emit(ikRaiiAlloc, line, a = obj.disp, b = movedValueType, aKey = obj.key)
        elif obj.has and ctx.tracked.getOrDefault(obj.key, false):
          outp.add emit(ikUse, line, a = obj.disp, aKey = obj.key)
  # `up.reset(p)`: the owner TAKES a tracked raw p (its obligation is discharged into the owner,
  # whose destructor releases it) — freeing p afterwards is FREE_AFTER_MOVE. Handled here in
  # full so the positional arg loop does not also read p as passed to an uncontracted "reset".
  block ownerReset:
    let mc = memberCallOn(call)
    if mc.has and mc.meth == "reset" and mc.key in ctx.raiiVars:
      # `up.reset(p)` / `up.reset()`: the owner RELEASES its current resource (a borrow taken
      # from it — `q = up.get()` — dangles: its use is USE_AFTER_FREE) and, with an argument,
      # takes p — moved out of its own origin and re-pointed as a borrow of the owner.
      outp.add emit(ikUse, line, a = mc.disp, aKey = mc.key)
      outp.add emit(ikFree, line, a = mc.disp, aKey = mc.key)
      outp.add emit(ikRaiiAlloc, line, a = mc.disp, b = ctx.raiiVars[mc.key], aKey = mc.key)
      let rk = collectChildren(call)
      for ai in 1 ..< rk.len:
        let arg = ownerRef(rk[ai])
        if not arg.has: continue
        ctx.moveOwner(arg.key, arg.disp, line, outp)
        if arg.key notin ctx.raiiVars and arg.key notin ctx.structOwnerVars and
           ctx.tracked.getOrDefault(arg.key, false):
          outp.add emit(ikInterior, line, a = arg.disp, b = mc.disp, aKey = arg.key, bKey = mc.key)
      return
  block containerStore:
    # `v.push_back(p)` / `v.insert(it, n, p)` on a STANDARD container: the container now holds
    # the owned pointer — its obligation moves to the container's element slot. A container of
    # raw pointers frees nothing when it dies, so a local one still holding it at scope exit is
    # a LEAK; passing the container on carries the element across that boundary (the struct
    # channel), and reading an element back aliases the slot.
    if spelling(call) in containerAdders:
      let mk = collectChildren(call)
      if mk.len >= 1 and clang_getCursorKind(unwrap(mk[0])) == ckMemberRefExpr:
        let objs = collectChildren(unwrap(mk[0]))
        if objs.len >= 1:
          let slot = ctx.containerSlot(objs[0])
          let base = ownerRef(objs[0])
          if slot.has:
            var stored = false
            for ai in 1 ..< mk.len:
              let a = unwrap(mk[ai])
              if clang_getCursorKind(a) != ckDeclRefExpr: continue
              let k = referencedUsr(a)
              if not ctx.tracked.getOrDefault(k, false) or ctx.isCopied(k): continue
              let isLocal = base.key in ctx.localVars
              outp.add emit(ikFieldStore, line, a = spelling(a), aKey = k,
                            b = slot.disp, bKey = slot.key,
                            cKey = base.key, off = (if isLocal: 1 else: 0))
              ctx.tracked[slot.key] = true
              ctx.slotRes[slot.key] = ctx.resourceFor(spelling(a), line)
              if isLocal: ctx.fieldBaseVars.incl base.key
              stored = true
            if stored: return
  block ownerSwap:
    # `p.swap(q)` / `std::swap(p, q)`: each owner holds what the other did, and both still release.
    # Not where a raw pointer into one was handed on, which now leads into the other.
    if spelling(call) != "swap" or not callsStd(call): break ownerSwap
    let parts = collectChildren(call)
    var both: seq[tuple[key, disp: string]]
    let mc = memberCallOn(call)
    if mc.has: both.add (mc.key, mc.disp)
    for i in 1 ..< parts.len:
      let r = ownerRef(parts[i])
      if r.has: both.add (r.key, r.disp)
    if both.len != 2: break ownerSwap
    for o in both:
      if ctx.raiiVars.getOrDefault(o.key) notin ["unique_ptr", "shared_ptr"] or
         o.key in ctx.rawHandedOut: break ownerSwap
    for o in both: outp.add emit(ikUse, line, a = o.disp, aKey = o.key)
    return
  # children: [callee-ref, arg0, arg1, ...] — index args positionally so an
  # `@frees(N)` contract maps to the right argument even past non-pointer args. A constructor
  # call has no callee child: every child is an argument, so a place is kept for the callee and
  # the first argument is looked at like any other (it was skipped, and an owned pointer handed
  # to a constructor crossed the boundary unseen).
  var kids = collectChildren(call)
  let ctorCall = clang_getCursorKind(clang_getCursorReferenced(call)) == ckConstructor
  if ctorCall: kids.insert(clang_getNullCursor(), 0)
  # The first child is the callee for an ordinary call, but it is an OPERAND where the call is
  # written with an operator or on an object: the left operand of an overloaded operator
  # (`std::cout << *a << "\n"` — the outer `<<` has `std::cout << *a` there) and the object of a
  # member call (`make(p).run()`). A call inside it runs before this one and is lowered like any
  # other; a plain callee reference holds none.
  if kids.len > 0 and not ctorCall:
    # (a constructor call has no callee child at all — `std::string t = s` is a call whose only
    # child is `s`.) The object a member function is called on directly is handled above.
    let first = unwrap(kids[0])
    let onObject = clang_getCursorKind(first) == ckMemberRefExpr and (block:
      let inner = collectChildren(first)
      inner.len >= 1 and clang_getCursorKind(unwrap(inner[0])) == ckDeclRefExpr)
    if not onObject:
      ctx.lowerExprCalls(kids[0], outp)
      if clang_getCursorKind(first) == ckMemberRefExpr: ctx.lowerDiscarded(first, outp)
  let wasFilling = ctx.fillingContainer
  if not ctorCall: ctx.fillingContainer = spelling(call) in containerAdders and callsStd(call)
  defer: ctx.fillingContainer = wasFilling
  template handOver(nm, key: string) =
    ## The owned `nm` is argument `ai`: what the callee declares about that parameter happens to it.
    if ci.has and ci.instr == ikFree:
      # the callee's signature declares it frees this argument (b="" => the
      # deallocator-name check is skipped: the free happens inside the callee)
      outp.add emit(ikFree, line, a = nm, aKey = key)
      note(ckContracted)
    elif ci.has and ci.instr == ikMove:
      # `@moves`: the callee takes ownership (channel send / thread handoff) —
      # the arg is moved out, so using it afterwards is use-after-move.
      outp.add emit(ikMove, line, a = nm, aKey = key)
      note(ckContracted)
    elif ci.has and ci.instr == ikAdopt:
      # `@adopts`: a consumer takes over the RELEASE while the object stays valid — the
      # container hand-off. Reading the value afterwards is ordinary C, so this is not a move.
      outp.add emit(ikAdopt, line, a = nm, aKey = key)
      note(ckContracted)
    elif ci.has and ci.instr == ikUse:
      # `@borrows`: the callee declares it only borrows this arg — a safe use that
      # neither takes ownership nor escapes (so it is not an UNCONTRACTED_ESCAPE).
      outp.add emit(ikUse, line, a = nm, aKey = key)
      note(ckContracted)
    elif callee in ctx.deallocators:
      # a declared deallocator (or builtin free); carry the callee so the engine
      # can check it matches the resource's declared `free:`.
      outp.add emit(ikFree, line, a = nm, b = callee, aKey = key)
      note(ckKnown)
    elif isMove:
      outp.add emit(ikMove, line, a = nm, aKey = key)
      note(ckKnown)
    elif callee in knownBorrowFns:
      # a known-safe libc borrow (read / write / format) — a plain use.
      outp.add emit(ikUse, line, a = nm, aKey = key)
      note(ckKnown)
    elif ctorCall and stdReads(clang_getCursorReferenced(call), ai - 1):
      # a standard-library constructor that only reads what it is given (`std::string(p)` copies
      # the characters): a plain use, the caller still owns it
      outp.add emit(ikUse, line, a = nm, aKey = key)
      note(ckKnown)
    else:
      # an UNCONTRACTED boundary: this callee declares no @frees / @borrows /
      # @moves contract and is not a known-safe borrow. Don't silently infer a
      # borrow — if the arg is owned here, the engine reports UNCONTRACTED_ESCAPE
      # (default-red) so the developer declares the contract / region / @unsafe.
      # Still carries the use semantics (use-after-free etc.) via ikEscapeCall.
      # bKey carries the callee's parameter name (which param needs a contract),
      # off carries its 0-based position, for a precise "where / what" message.
      # If the callee's VISIBLE body frees this arg, use ikEscapeCallFrees so the
      # engine can hint at a possible later double-free (still uncontracted = red).
      let visiblyFrees = (ai - 1) in ctx.bodyFreesParam.getOrDefault(callee)
      outp.add emit((if visiblyFrees: ikEscapeCallFrees else: ikEscapeCall),
                    line, a = nm, b = callee, aKey = key,
                    bKey = ctx.calleeParamName(callee, ai - 1), off = ai - 1)
      note(ckUncontracted)
  for ai in 1 ..< kids.len:
    var a = unwrap(kids[ai])
    if ctx.rcSkipsArgument(kids[ai]): continue    # a share of a `@refcounted` object
    block movedValueArgument:
      # a followed class-type value handed to a call is READ by it — by reference or as
      # a copy; nothing of it passes to the callee unless the argument is `std::move(v)`
      let r = ownerRef(kids[ai])
      if r.has and (ctx.raiiVars.getOrDefault(r.key, "") == movedValueType or
                    (ctx.isCopied(r.key) and callsStd(call))):
        outp.add emit(ikUse, line, a = r.disp, aKey = r.key)
        continue
    if clang_getCursorKind(a) != ckDeclRefExpr and ctx.lambdaMemOp.len > 0:
      # A closure converted on its way in - to a `std::function` parameter, say. How the
      # conversion is spelled in the AST is the standard library's business; what matters is
      # that the closure is inside it.
      proc namesClosure(ctx: Ctx, c: CXCursor): bool =
        if clang_getCursorKind(c) == ckLambdaExpr: return false
        if clang_getCursorKind(c) == ckDeclRefExpr and referencedUsr(c) in ctx.lambdaMemOp:
          return true
        for k in collectChildren(c):
          if ctx.namesClosure(k): return true
        false
      if ctx.namesClosure(kids[ai]):
        outp.add emit(ikUnsupportedConstruct, line, a = "lambda handed to '" & callee & "'")
        continue
    # declared arg effect, if any — through a function pointer, the effect its declared
    # `@calls` targets unanimously give (the pointer's own name has no contract)
    let ci = (if ind.isIndirect: ctx.indirectArgContract(ind.usr, ai - 1)
              else: ctx.argContract(callee, ai - 1))
    # `std::move(v)` passed directly: `v` is moved out here (later use = USE_AFTER_MOVE, a
    # second move = DOUBLE_MOVE). Only a tracked (e.g. `@raii`) operand is moved.
    block directMove:
      let sm = stdMoveOperand(a)
      if sm.has and (sm.key in ctx.structOwnerVars or ctx.tracked.getOrDefault(sm.key, false)):
        ctx.moveOwner(sm.key, sm.disp, line, outp); note(ckContracted)
        continue
    if clang_getCursorKind(a) == ckCallExpr and
       clang_getCursorKind(clang_getCursorReferenced(a)) == ckConstructor:
      # A by-value class argument materialised from an rvalue — `consume(std::move(l0))` — is
      # wrapped in a move-CONSTRUCTOR call. libclang reports it as a CallExpr spelled with the
      # class name whose children are ALL arguments (no callee-ref child), so the positional
      # loop, which skips child 0 as the callee, never saw its only argument: the `std::move`
      # inside stayed invisible and the owner read as still "owned" after the move. Look through
      # the wrapper: each `std::move(v)` argument moves `v` out here.
      var moved = false
      for ck in collectChildren(a):
        let sm = stdMoveOperand(ck)
        if sm.has and (sm.key in ctx.structOwnerVars or ctx.tracked.getOrDefault(sm.key, false)):
          ctx.moveOwner(sm.key, sm.disp, line, outp); note(ckContracted)
          moved = true
      if moved: continue
      # A by-value COPY of an object (`sink(v)` where the parameter is `std::vector<T> v`) is the
      # same wrapper around a plain lvalue: the contract on that parameter applies to the object
      # copied from — its element slot / owner fields cross the boundary, exactly as for a
      # by-value struct argument. Look through to it and let the ordinary handling below run.
      let ctorArgs = collectChildren(a)
      if ctorArgs.len == 1:
        let inner = unwrap(ctorArgs[0])
        # an argument of another type is CONVERTED by the constructor (`submit(p)` building the
        # parameter's `Host` from a `char *`): it is handed to that constructor, as when written
        # `submit(Host(p))`, not copied
        if $clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(inner))) !=
           $clang_getTypeSpelling(clang_getCanonicalType(clang_getCursorType(a))) and
           clang_getCanonicalType(clang_getCursorType(inner)).kind == tyPointer:
          ctx.lowerCall(a, startLine(a), outp)
          continue
        if clang_getCursorKind(inner) == ckDeclRefExpr or clang_getCursorKind(inner) == ckMemberRefExpr:
          a = inner
    # Every ACCESSOR contract on this argument beyond the one the ladder applies (a destructor
    # that declares the node AND its owned fields). Each binds the caller's matching slot, so the
    # release the callee performs discharges the obligation here rather than leaving it to read
    # as a leak at the call that satisfies it.
    if not ind.isIndirect and clang_getCursorKind(a) == ckDeclRefExpr:
      let argKey = referencedUsr(a)
      for (instr, accessor) in ctx.extraAccessorContracts(callee, ai - 1):
        let slotKey = argKey & "::" & accessor
        if not ctx.tracked.getOrDefault(slotKey, false): continue
        let slotDisp = spelling(a) & (if accessor == "*": "" else:
                                      (if accessor.startsWith("["): "" else: "->")) & accessor
        outp.add emit(instr, line, a = (if accessor == "*": "*" & spelling(a) else: slotDisp),
                      aKey = slotKey)
    # LIBRARY SEAM as an argument. `f(up.get())` passes a BORROW: an interior alias of the owner —
    # a callee that frees it frees what the owner still releases (FREE_INTERIOR), anything else
    # is a use. `f(up.release())` passes OWNERSHIP: the owner relinquishes and the raw resource
    # needs a receiver that frees / moves it — a borrower leaves it unowned (LEAK), an
    # uncontracted callee is the usual default-red boundary. Both use a synthetic key for the
    # temporary, so the ordinary contract dispatch applies unchanged.
    block seamArg:
      let mc = memberCallOn(a)
      if mc.has and mc.key in ctx.raiiVars:
        let ok = mc.key
        let od = mc.disp
        outp.add emit(ikUse, line, a = od, aKey = ok)   # the seam USES the handle (moved = UAM)
        if mc.meth == "get":
          ctx.rawHandedOut.incl ok
          let syn = ok & "::get()"
          outp.add emit(ikInterior, line, a = od & ".get()", b = od, aKey = syn, bKey = ok)
          if (ci.has and ci.instr == ikFree) or callee in ctx.deallocators:
            outp.add emit(ikFree, line, a = od & ".get()", aKey = syn); note(ckContracted)
          else:
            note(ckKnown)
          continue
        if mc.meth == "release":
          outp.add emit(ikMove, line, a = od, aKey = ok)
          let syn = ok & "::release()"
          let disp = od & ".release()"
          ctx.ensureReleasedResource()
          outp.add emit(ikAlloc, line, a = disp, b = releasedResName, aKey = syn)
          if ctorCall and spelling(clang_getCursorSemanticParent(clang_getCursorReferenced(call))) in
                          ctx.raiiTypes:          # `P(p.release())`: another owner takes it
            outp.add emit(ikMove, line, a = disp, aKey = syn); note(ckContracted)
          elif ci.has and ci.instr == ikFree:
            outp.add emit(ikFree, line, a = disp, aKey = syn); note(ckContracted)
          elif ci.has and ci.instr == ikMove:
            outp.add emit(ikMove, line, a = disp, aKey = syn); note(ckContracted)
          elif ci.has and ci.instr == ikUse:
            outp.add emit(ikUse, line, a = disp, aKey = syn); note(ckContracted)
          elif callee in ctx.deallocators:
            outp.add emit(ikFree, line, a = disp, b = callee, aKey = syn); note(ckKnown)
          else:
            outp.add emit(ikEscapeCall, line, a = disp, b = callee, aKey = syn,
                          bKey = ctx.calleeParamName(callee, ai - 1), off = ai - 1); note(ckUncontracted)
          continue
    if clang_getCursorKind(a) == ckConditionalOperator:
      # `take(c ? p : q)` is `if (c) take(p); else take(q);`
      let taken = ctorCall and spelling(clang_getCursorSemanticParent(clang_getCursorReferenced(call))) in
                               ctx.raiiTypes
      proc eachSide(ctx: var Ctx, e: CXCursor, outp: var seq[Stmt]) =
        let v = unwrap(e)
        let parts = collectChildren(v)
        if clang_getCursorKind(v) == ckConditionalOperator and parts.len == 3:
          ctx.lowerExprCalls(parts[0], outp)
          let s = Stmt(line: startLine(v), kind: stIf)
          ctx.parseNullCond(parts[0], s)
          ctx.parsePredCond(parts[0], s)
          ctx.eachSide(parts[1], s.thenBody)
          ctx.eachSide(parts[2], s.elseBody)
          if s.thenBody.len + s.elseBody.len > 0: outp.add s
          return
        var t = ctx.lowerTemporary(v, outp)
        if t.key.len == 0:
          let r = ownerRef(v)
          let isPointer = clang_getCanonicalType(clang_getCursorType(v)).kind == tyPointer
          if r.has and isPointer and ctx.tracked.getOrDefault(r.key, false): t = (r.key, r.disp)
        if t.key.len == 0: ctx.lowerExprCalls(v, outp)
        elif taken: outp.add emit(ikMove, line, a = t.disp, aKey = t.key)
        else: handOver(t.disp, t.key)
      ctx.eachSide(a, outp)
      continue
    if ctorCall and not ci.has and
       clang_getCanonicalType(clang_getCursorType(a)).kind == tyPointer and
       spelling(clang_getCursorSemanticParent(clang_getCursorReferenced(call))) in ctx.raiiTypes:
      # `P(q)`: the owner built here takes the object `q` points to. In a container it lives on,
      # and `q` still leads to it; anywhere else it is gone once the expression is done with it.
      let r = ownerRef(a)
      if r.has and ctx.tracked.getOrDefault(r.key, false):
        outp.add emit((if ctx.fillingContainer: ikAdopt else: ikMove), line, a = r.disp, aKey = r.key)
        note(ckContracted)
        continue
    block temporary:
      # `look(malloc(n))`: nothing names the block but this argument, and it is handed over like
      # one held in a variable. An owner class built from it takes it.
      if ctorCall and spelling(clang_getCursorSemanticParent(clang_getCursorReferenced(call))) in
                      ctx.raiiTypes: break temporary
      var t = ctx.lowerTemporary(a, outp)
      if t.key.len == 0 and clang_getCursorKind(a) == ckCallExpr and spelling(a) in returnFirstArg:
        ctx.lowerCall(a, startLine(a), outp)      # `keep(strcpy(p, s))` hands over p
        t = ctx.handedBack(a)
        if t.key.len == 0: continue
      if t.key.len == 0: break temporary
      handOver(t.disp, t.key)
      continue
    if clang_getCursorKind(a) == ckCallExpr:
      # a nested call argument, e.g. `print(eval(e))` — analyze it too, so the
      # inner call's own argument uses / contracts aren't lost.
      ctx.lowerCall(a, startLine(a), outp)
      continue
    if clang_getCursorKind(a).int == 128 or clang_getCursorKind(a) == ckInitListExpr:
      # a temporary built for the parameter, `submit(Host(p))` / `submit({p})`: what it is
      # built from is handed to its constructor, a call like any other
      ctx.lowerExprCalls(a, outp)
      continue
    if clang_getCursorKind(a) == ckMemberRefExpr or
       (clang_getCursorKind(a) == ckArraySubscriptExpr and ctx.tracked.getOrDefault(fieldPath(a).key, false)):
      # a one-level field path `base->field` (or a tracked constant element `arr[2]`) argument: free / move / use it through
      # the tracked field path (double-free / UAF detection through the field).
      let (fk, fd) = fieldPath(a)
      if fk.len > 0 and ctx.tracked.getOrDefault(fk, false):
        if ci.has and ci.instr == ikFree: outp.add emit(ikFree, line, a = fd, aKey = fk)
        elif callee in ctx.deallocators: outp.add emit(ikFree, line, a = fd, b = callee, aKey = fk)
        elif ci.has and ci.instr == ikMove: outp.add emit(ikMove, line, a = fd, aKey = fk)
        elif ci.has and ci.instr == ikAdopt: outp.add emit(ikAdopt, line, a = fd, aKey = fk)
        else: outp.add emit(ikUse, line, a = fd, aKey = fk)
      elif (ci.has and ci.instr == ikFree) or (callee in ctx.deallocators and kids.len == 2):
        # A RELEASE through a field path nothing here owns — `free(p->buf)` on a parameter, the
        # field form of UNCONTRACTED_RELEASE. It used to fall out of this branch silently, so a
        # function that frees part of a struct it was handed said nothing at all. Declaring
        # `@frees(p.buf)` seeds the slot above and makes the release checkable.
        #
        # Which ARGUMENT a release frees is only known from a `@frees` contract or from the
        # one-argument shape (`free(x)`, `DestroyFoo(x)`). A multi-argument deallocator —
        # zlib's `zfree(opaque, address)` — also passes a context pointer that it does NOT
        # free, and the field path of one of those is not a release to report. Those stay on
        # the tracked-origin path above, which tells the two apart by what the caller owns.
        outp.add emit(ikUnaccountedFree, line, a = fd); note(ckKnown)
      continue
    let co = (if ind.isIndirect: (has: false, accessor: "") else: ctx.argContractOf(callee, ai - 1, ikOwnsOut))
    if co.has:
      # `source(&data)` with `@owns(*p)`, or `source(data)` with `@owns(p)` on a `T*&` reference
      # parameter: the callee allocates a fresh owned object INTO the argument — the caller now
      # owns `data`, as if it had called the allocator itself (a declared resource via `@mem`
      # above the call, else default-red UNKNOWN_RESOURCE). The out-parameter SOURCE form.
      var target = a
      var shape = false
      if co.accessor == "*":
        if clang_getCursorKind(a) == ckUnaryOperator and ctx.firstTokenSpelling(a) == "&":
          let inner = collectChildren(a)
          if inner.len >= 1: target = unwrap(inner[0]); shape = true
        elif clang_getCursorKind(a) == ckDeclRefExpr and referencedUsr(a) in ctx.addrOf:
          # `source(pp)` where `pp = &data` (addrOf): the pointee is `data` (Juliet 64: `void *`)
          let at = ctx.addrOf[referencedUsr(a)]
          outp.add emit(ikAlloc, line, a = at.disp, b = ctx.resourceFor(at.disp, line), aKey = at.key)
          ctx.tracked[at.key] = true
          if ctx.argContractOf(callee, ai - 1, ikFree).has and ctx.argContractOf(callee, ai - 1, ikFree).accessor == "*":
            outp.add emit(ikFree, line, a = at.disp, aKey = at.key)
          note(ckContracted)
          continue
      elif co.accessor.len == 0:
        shape = true
      if shape and clang_getCursorKind(target) == ckDeclRefExpr:
        let tk = referencedUsr(target)
        # a throwing source assigns nothing: its unwinding exit precedes the new obligation
        if not ctx.throwEmitted and ctx.mayThrow(call):
          outp.add emit(ikMayThrow, line, a = spelling(call)); ctx.throwEmitted = true
        ctx.emitLongjmp(call, line, outp)
        outp.add emit(ikAlloc, line, a = spelling(target),
                      b = ctx.resourceFor(spelling(target), line), aKey = tk)
        ctx.tracked[tk] = true
        # ... and ALSO declared `@frees` on the same parameter: the source releases what it
        # handed out before returning — the caller receives a dangling pointer (a use of it
        # is USE_AFTER_FREE, a free DOUBLE_FREE).
        if ctx.argContractOf(callee, ai - 1, ikFree).accessor == co.accessor and
           ctx.argContractOf(callee, ai - 1, ikFree).has:
          outp.add emit(ikFree, line, a = spelling(target), aKey = tk)
        note(ckContracted)
        continue
    if ci.has and ci.instr in {ikFree, ikMove, ikUse} and ci.accessor == "*" and
       clang_getCursorKind(a) == ckUnaryOperator and ctx.firstTokenSpelling(a) == "&":
      # `sink(&data)` where `sink` declares `@frees(*p)` / `@moves(*p)` / `@borrows(*p)`: the
      # callee acts on the POINTEE, so the `&data` argument frees / moves / USES `data` ITSELF
      # (the cross-file `T**` source/sink form). A later/earlier free of `data` is then a
      # DOUBLE_FREE, a read through a `@borrows(*p)` reader after `free(data)` is
      # USE_AFTER_FREE — modular detection across the boundary, no whole-program pass. Only
      # fires for `&<tracked var>`; anything else falls through.
      let inner = collectChildren(a)
      if inner.len >= 1 and clang_getCursorKind(unwrap(inner[0])) == ckDeclRefExpr:
        let iv = unwrap(inner[0])
        let vk = referencedUsr(iv)
        if ctx.tracked.getOrDefault(vk, false):
          outp.add emit(ci.instr, line, a = spelling(iv), aKey = vk); note(ckContracted)
          continue
    if ci.has and ci.instr in {ikFree, ikMove, ikUse} and ci.accessor == "*" and
       clang_getCursorKind(a) == ckDeclRefExpr and referencedUsr(a) in ctx.addrOf:
      # `sink(pp)` where `pp = &data` was recorded (addrOf) — the same pointee form through a
      # pointer VARIABLE (Juliet 64: `void *dataVoidPtr = &data; sink(dataVoidPtr)`)
      let at = ctx.addrOf[referencedUsr(a)]
      if ctx.tracked.getOrDefault(at.key, false):
        outp.add emit(ci.instr, line, a = at.disp, aKey = at.key); note(ckContracted)
        continue
    if ci.has and ci.instr == ikFree and ci.accessor.len > 0 and ci.accessor != "*" and
       clang_getCursorKind(a) == ckDeclRefExpr:
      # `sink(myStruct)` where `sink` declares `@frees(p.f)`: the callee frees the FIELD `p.f`, so
      # the struct-var argument transfers ownership of `arg.f`. Free the caller's field path
      # (`<argUSR>::f`) — which `myStruct.f = data` aliased to data's origin (#2) — for modular
      # cross-file struct source/sink detection. Fires only when that field path is tracked here.
      let fk = referencedUsr(a) & "::" & ci.accessor
      if ctx.tracked.getOrDefault(fk, false):
        outp.add emit(ikFree, line, a = spelling(a) & (if ci.accessor.startsWith("["): "" else: ".") & ci.accessor,
                      aKey = fk); note(ckContracted)
        continue
    block argThroughAddr:
      let at = ctx.addrStoreTarget(a)   # `sink(*dataPtr)` with `dataPtr = &data`: the arg is `data`
      if at.has and ctx.tracked.getOrDefault(at.key, false):
        if (ci.has and ci.instr == ikFree) or callee in ctx.deallocators:
          outp.add emit(ikFree, line, a = at.disp, aKey = at.key); note(ckContracted)
        elif ci.has and ci.instr == ikMove:
          outp.add emit(ikMove, line, a = at.disp, aKey = at.key); note(ckContracted)
        elif ci.has and ci.instr == ikAdopt:
          outp.add emit(ikAdopt, line, a = at.disp, aKey = at.key); note(ckContracted)
        else:
          outp.add emit(ikUse, line, a = at.disp, aKey = at.key); note(ckKnown)
        continue
    block argPointeeSlot:
      # `free(*dataPtr)` / `use(*dataPtr)` where the pointee slot carries a contract: the
      # release the `@frees(*dataPtr)` sink declares, written directly.
      let ps = ctx.pointeeSlot(a)
      if ps.key.len > 0 and ctx.tracked.getOrDefault(ps.key, false):
        if (ci.has and ci.instr == ikFree) or callee in ctx.deallocators:
          outp.add emit(ikFree, line, a = ps.disp, aKey = ps.key); note(ckContracted)
        elif ci.has and ci.instr == ikMove:
          outp.add emit(ikMove, line, a = ps.disp, aKey = ps.key); note(ckContracted)
        elif ci.has and ci.instr == ikAdopt:
          outp.add emit(ikAdopt, line, a = ps.disp, aKey = ps.key); note(ckContracted)
        else:
          outp.add emit(ikUse, line, a = ps.disp, aKey = ps.key); note(ckKnown)
        continue
    if clang_getCursorKind(a) != ckDeclRefExpr:
      # The freed argument is not a plain variable: `free(*dataPtr)` (release through
      # an out-parameter) / `free(arr[i])`. koichiro cannot bind it to a tracked origin,
      # so in covered scope it is an unaccounted release (default-red). A `free(NULL)`
      # / `free(0)` literal is NOT a release of a pointer we lost track of, so only an
      # actual deref / subscript fires (never a literal).
      let isRelease = (ci.has and ci.instr == ikFree) or callee in ctx.deallocators
      let isDeref = clang_getCursorKind(a) == ckUnaryOperator and ctx.firstTokenSpelling(a) == "*"
      let isSubscript = clang_getCursorKind(a) == ckArraySubscriptExpr
      if isRelease and (isDeref or isSubscript):
        var disp = "the freed expression"
        let inner = collectChildren(a)
        if inner.len >= 1 and clang_getCursorKind(unwrap(inner[0])) == ckDeclRefExpr:
          disp = (if isDeref: "*" else: "") & spelling(unwrap(inner[0]))
        outp.add emit(ikUnaccountedFree, line, a = disp); note(ckKnown)
      continue
    let nm = spelling(a)
    let key = referencedUsr(a)
    if key in ctx.lambdaMemOp:
      # the callee decides when (and how often) this lambda runs — its allocation / release
      # cannot be placed on any path here
      outp.add emit(ikUnsupportedConstruct, line, a = "lambda handed to '" & callee & "'")
      continue
    if not ctx.tracked.getOrDefault(key, false) and key in ctx.fieldBaseVars:
      # A STRUCT passed BY VALUE whose tracked field paths carry owned origins (`s.buf = data;
      # sink(s)` — the struct channel): every such field crosses the boundary. The contract on
      # the struct parameter applies to each — `@borrows(s)` a read, `@moves(s)` a move,
      # `@frees(s)` a release (`@frees(s.f)` for one field was handled above) — and NO contract
      # is the usual UNCONTRACTED_ESCAPE per field: the callee may take it (default-red, never a
      # silent hand-off of an owned field).
      var handled = false
      for fk, tr in ctx.tracked:
        if not tr or not fk.startsWith(key & "::"): continue
        let member = fk[key.len + 2 .. ^1]
        let fd = nm & (if member.startsWith("["): "" else: ".") & member
        if ci.has and ci.instr == ikUse:
          outp.add emit(ikUse, line, a = fd, aKey = fk); note(ckContracted)
        elif ci.has and ci.instr == ikMove:
          outp.add emit(ikMove, line, a = fd, aKey = fk); note(ckContracted)
        elif ci.has and ci.instr == ikAdopt:
          outp.add emit(ikAdopt, line, a = fd, aKey = fk); note(ckContracted)
        elif ci.has and ci.instr == ikFree:
          outp.add emit(ikFree, line, a = fd, aKey = fk); note(ckContracted)
        else:
          outp.add emit(ikEscapeCall, line, a = fd, b = callee, aKey = fk,
                        bKey = ctx.calleeParamName(callee, ai - 1), off = ai - 1)
          note(ckUncontracted)
        handled = true
      if handled: continue
    if not ctx.tracked.getOrDefault(key, false):
      # A non-tracked pointer being released. Two kinds, both default-red in covered
      # scope: an undeclared incoming parameter (UNCONTRACTED_RELEASE naming @frees /
      # @borrows), or an untracked LOCAL whose provenance koichiro cannot account for
      # (assigned from `*outparam` / a non-@owns factory) -> ikUnaccountedFree. Using /
      # passing either emits nothing (no ownership claim), so a pure reader/forwarder
      # stays non-memory-relevant; only the RELEASE is recorded.
      let isRelease = (ci.has and ci.instr == ikFree) or callee in ctx.deallocators
      if key in ctx.incomingPtrs:
        if ci.has and ci.instr == ikFree:
          outp.add emit(ikFree, line, a = nm, aKey = key); note(ckContracted)
        elif ci.has and ci.instr == ikMove:
          # a `@moves` sink takes ownership of this uncontracted param and will release it —
          # NOT a benign forward (that is only `@borrows` / a plain use). This function never
          # declared it owns the param, so handing it to a consumer is an unverifiable ownership
          # transfer: default-red UNCONTRACTED_MOVE (the engine's intake ladder, symmetric to
          # UNCONTRACTED_RELEASE on a free). Records it as an ownership edge so it is coverage-
          # relevant, like the free case.
          outp.add emit(ikMove, line, a = nm, aKey = key); note(ckContracted)
        elif ci.has and ci.instr == ikAdopt:
          outp.add emit(ikAdopt, line, a = nm, aKey = key); note(ckContracted)
        elif callee in ctx.deallocators:
          outp.add emit(ikFree, line, a = nm, b = callee, aKey = key); note(ckKnown)
      elif isRelease:
        outp.add emit(ikUnaccountedFree, line, a = nm, aKey = key); note(ckKnown)
      continue
    handOver(nm, key)
  # Record one ownership-flow edge per call (only if it passed a tracked pointer). A standard-
  # library constructor is the library's own vocabulary, like a libc call: not a body to cover.
  # So is any other function of it that works on its own types only (`s = std::move(t)`).
  if edgeSeen:
    let target = calledDecl(call)
    if edgeKind != ckUncontracted and inStd(target) and (ctorCall or ofStdOnly(usr(target))):
      edgeKind = ckKnown
    ctx.addCallEdge(call, callee, line, edgeKind)

# --- null safety: deref detection + null-condition parsing ------------------

proc hasArrow(ctx: Ctx, c: CXCursor): bool =
  ## Does this member access use `->` (a pointer deref) rather than `.`?
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  for i in 0 ..< int(n):
    if $clang_getTokenSpelling(ctx.tu, arr[i]) == "->": result = true; break
  clang_disposeTokens(ctx.tu, toks, n)

proc derefVar(ctx: Ctx, base: CXCursor, line: int, outp: var seq[Stmt]) =
  let b = unwrap(base)
  if clang_getCursorKind(b) == ckDeclRefExpr:
    outp.add emit(ikDeref, line, a = spelling(b), aKey = referencedUsr(b))

proc flattenAnd(ctx: Ctx, c: CXCursor, acc: var seq[CXCursor]) =
  ## Flatten a left-associative `A && B && C` into its conjuncts [A, B, C] (in evaluation
  ## order). A non-`&&` node is itself one conjunct. Used to model `&&` SHORT-CIRCUIT: a
  ## conjunct's index sinks are only reached when every conjunct to its LEFT held.
  let cu = unwrap(c)
  if clang_getCursorKind(cu) == ckBinaryOperator and ctx.binOperator(cu) == "&&":
    let kids = collectChildren(cu)
    if kids.len == 2:
      ctx.flattenAnd(kids[0], acc); ctx.flattenAnd(kids[1], acc); return
  acc.add c

proc condLowerLift(ctx: Ctx, c: CXCursor): tuple[has: bool, key: string, lifted: int] =
  ## A guard conjunct `field != c` (or `c != field`) where `field` carries a declared
  ## `@invariant(field >= c)`: combined, `field >= c ∧ field != c ⟹ field >= c+1`. Returns
  ## the lift so a SHORT-CIRCUIT `&&` conjunct evaluated after it sees `field >= c+1`. The
  ## `!= c` asserts nothing on its own (sound: it only tightens an EXISTING declared bound).
  let cu = unwrap(c)
  if clang_getCursorKind(cu) != ckBinaryOperator or ctx.binOperator(cu) != "!=": return
  let kids = collectChildren(cu)
  if kids.len != 2: return
  let ll = ctx.parseLinear(kids[0])
  let rr = ctx.parseLinear(kids[1])
  var vLin, cLin: tuple[ok: bool, key, disp: string, off: int]
  if ll.ok and ll.key.len > 0 and rr.ok and rr.key.len == 0: vLin = ll; cLin = rr
  elif rr.ok and rr.key.len > 0 and ll.ok and ll.key.len == 0: vLin = rr; cLin = ll
  else: return
  let neqConst = cLin.off - vLin.off              # `value + vOff != cConst` -> `value != cConst-vOff`
  if vLin.key in ctx.curProtectedLow and ctx.curProtectedLow[vLin.key].lowConst == neqConst:
    return (true, vLin.key, neqConst + 1)

proc lowerCall(ctx: var Ctx, call: CXCursor, line: int, outp: var seq[Stmt]) =
  ## Every call: its declared effects (lowerCallCore), THEN — C++ with exceptions on — the
  ## unwinding exit a callee without a nothrow guarantee may take (ikMayThrow). After the
  ## effects, so a `@frees` / `@moves` argument is already the callee's (its fate on a throw
  ## is the callee's own body to answer for) and what the caller still holds is exactly what
  ## that path loses.
  ctx.throwEmitted = false
  ctx.lowerCallCore(call, line, outp)
  if not ctx.throwEmitted and ctx.mayThrow(call):
    outp.add emit(ikMayThrow, line, a = spelling(call))
  ctx.throwEmitted = false
  ctx.emitLongjmp(call, line, outp)   # after the effects, as for unwinding

proc lowerExprCalls(ctx: var Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## Lower the argument side-effects (escape / `@frees` / `@moves` / borrow, plus lock
  ## and size effects) of every call embedded in an EXPRESSION that is not itself a
  ## statement: an `if`/`while`/`switch` condition (`if (f(p) != 0) goto fail;`), an
  ## assignment / initializer RHS (`int r = f(p);`), a `return` expression
  ## (`return take(p);`), or a call buried under an operator (`take(p) + 1`). A
  ## statement-form call reaches `lowerCall` via the ckCallExpr case, but a call in one
  ## of these positions otherwise does NOT — without this an owned pointer passed to it
  ## is neither escaped nor contracted, so it looks still-owned and FALSE-LEAKS at the
  ## function exit (the honest verdict is the same UNCONTRACTED_ESCAPE a statement-form
  ## call gets). The rule is: any ownership-affecting `ckCallExpr` passes through
  ## `lowerCall` exactly once. Recursion stops at the outermost call of a sub-tree,
  ## because `lowerCall` already recurses into its own nested-call arguments.
  let cu = unwrap(c)
  # `std::move(v)` anywhere in an expression (`y = std::move(x)`, `return std::move(x)`, a
  # condition) is the transfer itself, not a callee to lower: `v` is moved out here. An
  # untracked operand is simply skipped (never treated as an uncontracted escape).
  block exprMove:
    let sm = stdMoveOperand(cu)
    if sm.has:
      ctx.moveOwner(sm.key, sm.disp, startLine(cu), outp)
      return
  if clang_getCursorKind(cu) == ckLambdaExpr:
    # A lambda appearing anywhere OTHER than `auto v = [..]{..}` (passed to a callee, returned,
    # stored in a std::function): koichiro cannot tell when — or how often — its body runs, so it
    # must not be lowered here as if it ran now. Inert if it touches no memory; refused if it
    # allocates or releases (silently ignoring that free could hide a later double free).
    if ctx.holdsMemoryOp(cu):
      outp.add emit(ikUnsupportedConstruct, startLine(cu), a = "lambda")
    return
  if clang_getCursorKind(cu) == ckCallExpr:
    ctx.lowerCall(cu, startLine(cu), outp)
    return
  if clang_getCursorKind(cu) == ckConditionalOperator and collectChildren(cu).len == 3:
    # `c ? std::move(v) : v`: only one side is evaluated
    let parts = collectChildren(cu)
    ctx.lowerExprCalls(parts[0], outp)
    let s = Stmt(line: startLine(cu), kind: stIf)
    ctx.parseNullCond(parts[0], s)
    ctx.parsePredCond(parts[0], s)
    ctx.lowerExprCalls(parts[1], s.thenBody)
    ctx.lowerExprCalls(parts[2], s.elseBody)
    if s.thenBody.len + s.elseBody.len > 0: outp.add s
    return
  if clang_getCursorKind(cu) == ckDeclRefExpr and
     ctx.raiiVars.getOrDefault(referencedUsr(cu), "") == movedValueType:
    # a followed class-type value named in an expression is read there
    outp.valueRead(spelling(cu), referencedUsr(cu), startLine(cu))
    return
  for ch in collectChildren(cu):
    ctx.lowerExprCalls(ch, outp)

proc incDecDelta(ctx: Ctx, c: CXCursor): int

proc emitIndexSink(ctx: Ctx, baseCur, idxCur: CXCursor, line: int, outp: var seq[Stmt]) =
  ## SPATIAL sink for an access `base[idx]` (or `*(base + idx)`): emit the ikIndex the spatial
  ## pass checks. The index is read as one of:
  ##   * `var ± k`                 — the sink names `var`, carrying the offset, so a neighbour
  ##                                 access `buf[i + 1]` needs `i` bounded to cover `i + 1`;
  ##   * `var++` / `var--`         — reads `var`; `++var` / `--var` reads `var ± 1` (the sink
  ##                                 comes before the step, so it is stated on the old value);
  ##   * a constant, `x % K`, `x & K`, `x & unsignedMask` — bounded by its own form. The bound
  ##     is still checked against the buffer, through a value of its own that carries it. A
  ##     constant index is checked when the buffer's size is known (fixed or symbolic).
  ## Anything else (a product, a call, two variables, a nested read) is a sink with no key:
  ## no bound check can be matched to it, so it is reported.
  let base = unwrap(baseCur)
  var sz = -1                    # a fixed array's element count
  var bsym = ""                  # the buffer's symbolic allocation count, if known
  var bsymOff = 0                # the buffer holds `bsym + bsymOff` elements
  if clang_getCursorKind(base) == ckDeclRefExpr:
    sz = fixedArraySize(base)
    if sz < 0:
      let bs = ctx.bufSizeSym.getOrDefault(referencedUsr(base))
      bsym = bs.symKey; bsymOff = bs.off
  elif clang_getCursorKind(base) == ckMemberRefExpr:
    sz = fixedArraySize(base)    # a fixed-size array member `s->buf[N]` (field buffer)
    if sz < 0:                   # a pointer field sized by a declared `@counted_by`
      let (fk, _) = fieldPath(base)
      if fk.len > 0:
        let bs = ctx.bufSizeSym.getOrDefault(fk)
        bsym = bs.symKey; bsymOff = bs.off
  let ix = unwrap(idxCur)
  proc sink(disp, key: string, off2: int, uns: bool): Stmt =
    emit(ikIndex, line, a = disp, aKey = key, off = sz, off2 = off2, bKey = bsym,
         cKey = (if uns: "u" else: ""), off3 = bsymOff)
  let text = ctx.cursorTokens(ix).join("")
  let own = "@index:" & $line & ":" & $outp.len      # the value an expression-form index carries
  let cv = constIntValue(ix)
  if cv.known:
    if sz >= 0 or bsym.len > 0:
      let c = int(cv.value)
      if c != high(int): outp.add emit(ikValidate, line, a = text, aKey = own, off = c + 1)
      outp.add emit(ikLowBound, line, a = text, aKey = own, off = c)
      outp.add sink(text, own, 0, false)
    return
  let lin = ctx.parseLinear(ix)
  if lin.ok and lin.key.len > 0:
    outp.add sink(lin.disp, lin.key, lin.off, isUnsignedInteger(ix))
    return
  let d = ctx.incDecDelta(ix)
  if d != 0:
    let kids = collectChildren(ix)
    if kids.len >= 1:
      let t = ctx.scalarTerm(unwrap(kids[0]))
      if t.ok:
        let prefix = ctx.firstTokenSpelling(ix) in ["++", "--"]
        outp.add sink(t.disp, t.key, (if prefix: d else: 0), isUnsignedInteger(unwrap(kids[0])))
        return
  if clang_getCursorKind(ix) == ckBinaryOperator and ctx.binOperator(ix) in ["%", "&"]:
    let kids = collectChildren(ix)
    if kids.len == 2:
      let isMod = ctx.binOperator(ix) == "%"
      let uns = isUnsignedInteger(ix)
      let m = constIntValue(unwrap(kids[1]))
      if m.known and m.value > 0 and m.value < int64(high(int)):
        # x % K < K (and >= 0 only when unsigned);  0 <= x & K <= K
        outp.add emit(ikValidate, line, a = text, aKey = own,
                      off = (if isMod: int(m.value) else: int(m.value) + 1))
        if not isMod: outp.add emit(ikLowBound, line, a = text, aKey = own, off = 0)
        outp.add sink(text, own, 0, uns)
        return
      if not isMod:
        for mi in [1, 0]:        # `x & mask`, mask an unsigned variable / field: 0 <= result <= mask
          let mt = ctx.scalarTerm(unwrap(kids[mi]))
          if mt.ok and isUnsignedInteger(unwrap(kids[mi])):
            outp.add emit(ikValidate, line, a = text, aKey = own, b = mt.disp, bKey = mt.key, off = 1)
            outp.add emit(ikLowBound, line, a = text, aKey = own, off = 0)
            outp.add sink(text, own, 0, uns)
            return
  outp.add sink(text, "", 0, false)

proc scanDerefs(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## Walk an expression subtree and emit `ikDeref` for `*p` / `p->x` / `p[i]`
  ## of a named variable. Harmless on non-nullable vars (the engine only warns
  ## when null-state says maybe). Does not descend into nested statements. Also emits the
  ## SPATIAL effects found in an expression: the index sinks, and every in-place change of a
  ## scalar (`i++`, `--i`, `i += k`), in evaluation order.
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  case k
  of ckBinaryOperator:
    # SHORT-CIRCUIT `&&`: a guard conjunct (`toksuper != -1`, lifting a declared lower
    # invariant) bounds the conjuncts to its RIGHT, which are evaluated only when it holds.
    # Walk conjuncts left-to-right, emitting each guard's lift (ikLowBound) before the rest;
    # then CLEAR the lifts (ikTaint) so they do not persist past this condition (sound — a
    # later unguarded access falls back to the declared invariant, not the transient lift).
    if ctx.binOperator(c) == "&&" and kids.len == 2:
      var conj: seq[CXCursor]
      ctx.flattenAnd(c, conj)
      var lifted: seq[string]
      for cj in conj:
        ctx.scanDerefs(cj, outp)
        let g = ctx.condLowerLift(cj)
        if g.has:
          outp.add emit(ikLowBound, startLine(cj), aKey = g.key, off = g.lifted)
          lifted.add g.key
      for f in lifted: outp.add emit(ikTaint, startLine(c), aKey = f)
      return
    for ch in kids: ctx.scanDerefs(ch, outp)
    return
  of ckCompoundAssign:
    # `v OP= rhs` on a scalar: the right side is evaluated first, then `v` changes. `+=` /
    # `-=` by a constant is a step; `%= K` / `&= K` bound it; anything else leaves it with no
    # bound. A protected field written under `@maintains` is verified (and re-bounded) by the
    # invariant check instead.
    for ch in kids: ctx.scanDerefs(ch, outp)
    if kids.len == 2:
      let lhs = unwrap(kids[0])
      let t = ctx.scalarTerm(lhs)
      if t.ok and not (t.key in ctx.curProtected and startLine(c) in ctx.maintainsLines):
        let op = ctx.binOperator(c)
        let rc = constIntValue(unwrap(kids[1]))
        let line = startLine(c)
        if op in ["+=", "-="] and rc.known and abs(rc.value) < int64(high(int32)):
          outp.add emit(ikScalarStep, line, a = t.disp, aKey = t.key,
                        off = (if op == "+=": int(rc.value) else: -int(rc.value)),
                        cKey = (if isUnsignedInteger(lhs): "u" else: ""))
        elif op == "%=" and rc.known and rc.value > 0:
          outp.add emit(ikTaint, line, a = t.disp, aKey = t.key)   # the old lower bound is gone
          outp.add emit(ikValidate, line, a = t.disp, aKey = t.key, off = int(rc.value))
        elif op == "&=" and rc.known and rc.value >= 0 and rc.value < int64(high(int)):
          outp.add emit(ikTaint, line, a = t.disp, aKey = t.key)
          outp.add emit(ikValidate, line, a = t.disp, aKey = t.key, off = int(rc.value) + 1)
          outp.add emit(ikLowBound, line, a = t.disp, aKey = t.key, off = 0)
        else:
          outp.add emit(ikTaint, line, a = t.disp, aKey = t.key)
    return
  of ckUnaryOperator:
    if ctx.firstTokenSpelling(c) == "*" and kids.len >= 1:
      ctx.derefVar(kids[0], startLine(c), outp)
      # `*(p + i)` / `*(i + p)` is `p[i]`; `*(p - i)` reads below `p`
      let inner = unwrap(kids[0])
      if clang_getCursorKind(inner) == ckBinaryOperator and ctx.binOperator(inner) in ["+", "-"]:
        let ik = collectChildren(inner)
        if ik.len == 2:
          let l = unwrap(ik[0]); let r = unwrap(ik[1])
          if isIntegerType(r) and not isIntegerType(l):
            if ctx.binOperator(inner) == "+": ctx.emitIndexSink(ik[0], ik[1], startLine(c), outp)
            elif not constIntValue(r).known or fixedArraySize(l) >= 0:
              outp.add emit(ikIndex, startLine(c), a = "-(" & ctx.cursorTokens(r).join("") & ")",
                            off = fixedArraySize(l))
          elif isIntegerType(l) and not isIntegerType(r) and ctx.binOperator(inner) == "+":
            ctx.emitIndexSink(ik[1], ik[0], startLine(c), outp)
    else:
      let d = ctx.incDecDelta(c)
      if d != 0 and kids.len >= 1:
        let o = unwrap(kids[0])
        let t = ctx.scalarTerm(o)
        if t.ok:
          for ch in kids: ctx.scanDerefs(ch, outp)
          if not (t.key in ctx.curProtected and startLine(c) in ctx.maintainsLines):
            outp.add emit(ikScalarStep, startLine(c), a = t.disp, aKey = t.key, off = d,
                          cKey = (if isUnsignedInteger(o): "u" else: ""))
          return
  of ckArraySubscriptExpr:
    if kids.len >= 1: ctx.derefVar(kids[0], startLine(c), outp)
    if kids.len >= 2: ctx.emitIndexSink(kids[0], kids[1], startLine(c), outp)
  of ckMemberRefExpr:
    if kids.len >= 1 and ctx.hasArrow(c): ctx.derefVar(kids[0], startLine(c), outp)
  else: discard
  for ch in kids: ctx.scanDerefs(ch, outp)

proc protectedKeyOf(ctx: Ctx, e: CXCursor): tuple[key, disp: string] =
  ## If `e` is a PROTECTED field/var (an `@invariant` target of the current function),
  ## its key + display. A one-level field path `s->f` or a bare variable.
  let u = unwrap(e)
  if clang_getCursorKind(u) == ckMemberRefExpr:
    let (fk, fd) = fieldPath(u)
    if fk.len > 0 and (fk in ctx.curProtected or fk in ctx.curProtectedLow): return (fk, fd)
  elif clang_getCursorKind(u) == ckDeclRefExpr:
    let key = referencedUsr(u)
    if key in ctx.curProtected or key in ctx.curProtectedLow: return (key, spelling(u))
  ("", "")

proc incDecDelta(ctx: Ctx, c: CXCursor): int =
  ## +1 for a `++` UnaryOperator, -1 for `--`, 0 if `c` is neither (prefix or postfix,
  ## by token scan).
  if clang_getCursorKind(c) != ckUnaryOperator: return 0
  var toks: ptr CXToken
  var n: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr n)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  result = 0
  for i in 0 ..< int(n):
    let s = $clang_getTokenSpelling(ctx.tu, arr[i])
    if s == "++": result = 1; break
    elif s == "--": result = -1; break
  clang_disposeTokens(ctx.tu, toks, n)

proc maskByKey(ctx: Ctx, rhs: CXCursor): string =
  ## If `rhs` is `X & mask` where `mask` is a bare UNSIGNED variable / field, its key — else
  ## "". `X & mask` (mask >= 0) yields a value `<= mask`, so a SET `field = X & mask`
  ## ESTABLISHES `field <= mask` (the power-of-two ring-buffer write `idx = (idx+1) & buffer_mask`
  ## maintaining `idx <= buffer_mask`). Used by the invariant establish check.
  let v = unwrap(rhs)
  if clang_getCursorKind(v) != ckBinaryOperator or ctx.binOperator(v) != "&": return ""
  let kids = collectChildren(v)
  if kids.len != 2: return ""
  for mi in [1, 0]:                                   # prefer the right operand (`x & mask`)
    let mt = ctx.scalarTerm(unwrap(kids[mi]))
    if mt.ok and isUnsignedInteger(unwrap(kids[mi])): return mt.key
  ""

const unknownDelta = high(int)   ## a write whose delta the front-end cannot compute

proc scanInvariantWrites(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## INVARIANT: handle a write to a PROTECTED field/var (an `@invariant` target), anywhere
  ## in an expression subtree. A NON-`@maintains` write -> ikInvariantWrite (write-barrier,
  ## slice 2). A `@maintains` write -> ikMaintainsCheck carrying the write's delta + the
  ## declared relation, so the spatial pass can verify it preserves the invariant (slice 3).
  ## Write forms + deltas: `f++`/`--f` (±1), `f += k`/`f -= k` (±k, k const), `f = …` /
  ## other compound (unknown delta -> not verifiable in this slice).
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  var target = CXCursor()                           # the written lvalue, if this is a write
  var isWrite = false
  var isSet = false                                 # `field = rhs` (an establishing set)
  var delta = unknownDelta
  case k
  of ckBinaryOperator:
    if ctx.binOperator(c) == "=" and kids.len >= 1:
      target = kids[0]; isWrite = true; isSet = true  # set: verified via its RHS (slice 4)
  of ckCompoundAssign:
    if kids.len >= 1:
      target = kids[0]; isWrite = true
      let op = ctx.binOperator(c)
      if kids.len >= 2:
        let rc = constIntValue(unwrap(kids[1]))
        if op == "+=" and rc.known: delta = int(rc.value)
        elif op == "-=" and rc.known: delta = -int(rc.value)
  of ckUnaryOperator:
    let d = ctx.incDecDelta(c)
    if d != 0 and kids.len >= 1: target = kids[0]; isWrite = true; delta = d
  else: discard
  if isWrite:
    let (pk, pd) = ctx.protectedKeyOf(target)
    if pk.len > 0:
      if startLine(c) in ctx.maintainsLines:
        # The RHS as a linear form `term ± off` (shared by the upper establish + the lower
        # check); "@opaque" if koichiro cannot read it. A field may carry an UPPER invariant, a
        # LOWER invariant, or BOTH — one `@maintains` is verified against every one.
        let lin = (if isSet and kids.len >= 2: ctx.parseLinear(kids[1])
                   else: (ok: false, key: "", disp: "", off: 0))
        let rhsKey = (if not lin.ok: "@opaque" else: lin.key)
        let rhsUnsigned = lin.ok and lin.key.len > 0 and lin.key in ctx.fieldUnsigned
        if pk in ctx.curProtected:                  # UPPER invariant: verify preservation
          let inv = ctx.curProtected[pk]
          let relBit = (if inv.rel == "<=": 1 else: 0)
          # `field = field ± k` is a SET that is really an INCREMENT/DECREMENT (`len = len + 1`
          # ≡ `len += 1`) — verify it like a compound `+=`, not as an establishing set.
          let selfDelta = isSet and lin.ok and lin.key == pk
          if isSet and kids.len >= 2 and not selfDelta:
            # A SET establishes the relation from its RHS directly (slice 4 — the init leg).
            # `field = X & sizeOperand` establishes `field <= sizeOperand` (the mask idiom):
            # mark it cKey="@mask" so the spatial pass accepts it for a `<=` invariant.
            let masked = (ctx.maskByKey(kids[1]) == inv.sizeKey and inv.sizeKey.len > 0)
            outp.add emit(ikEstablishCheck, startLine(c), a = pd, aKey = pk,
                          b = inv.sizeDisp, bKey = inv.sizeKey,
                          cKey = (if masked: "@mask" else: rhsKey),
                          off = lin.off, off2 = relBit or (if inv.sizeUnsigned: 2 else: 0))
          else:
            outp.add emit(ikMaintainsCheck, startLine(c), a = pd, aKey = pk,
                          b = inv.sizeDisp, bKey = inv.sizeKey,
                          off = (if selfDelta: lin.off else: delta), off2 = relBit)
        if pk in ctx.curProtectedLow:               # LOWER invariant (C2): verify preservation
          if isSet:
            # `field = rhs`: rhs >= c — a pure constant, an unsigned term (>= 0), or a
            # path-tracked `low[rhs]`. off2 bit0 = isSet, bit1 = the RHS term is unsigned.
            outp.add emit(ikLowInvariantCheck, startLine(c), a = pd, aKey = pk,
                          cKey = rhsKey, off = lin.off,
                          off2 = 1 or (if rhsUnsigned: 2 else: 0))
          else:                                     # `++`/`--`/`+=`: a non-negative δ preserves it
            outp.add emit(ikLowInvariantCheck, startLine(c), a = pd, aKey = pk,
                          off = delta, off2 = 0)
      else:
        outp.add emit(ikInvariantWrite, startLine(c), a = pd, aKey = pk)
  for ch in kids: ctx.scanInvariantWrites(ch, outp)

const
  lockTypes = ["pthread_mutex_t", "pthread_rwlock_t", "pthread_spinlock_t", "mtx_t",
               "std::mutex", "std::recursive_mutex", "std::timed_mutex",
               "std::recursive_timed_mutex", "std::shared_mutex", "std::shared_timed_mutex"]
  syncTypes = ["pthread_cond_t", "cnd_t", "pthread_once_t", "once_flag", "pthread_barrier_t",
               "sem_t", "std::condition_variable", "std::condition_variable_any",
               "std::once_flag"]          ## made to be used by several threads without a lock
  threadStarters = ["pthread_create", "thrd_create", "thread", "jthread", "async"]

type
  AccessMode = enum amRead, amWrite, amAddress
  FieldUse = enum fuNone, fuGuarded, fuUndeclared, fuVariable, fuSetOnce, fuConfined, fuConfinedVar

proc bareType(t: CXType): string =
  ## The name a type is written with, without qualifiers, array bounds or pointer stars.
  result = $clang_getTypeSpelling(t)
  let b = result.find('[')
  if b >= 0: result = result[0 ..< b]
  result = result.replace("const ", "").replace("volatile ", "").replace("struct ", "")
  result = result.strip(chars = {' ', '*', '&'})

proc namesType(t: CXType, names: openArray[string]): bool =
  let n = bareType(t)
  for x in names:
    if n == x or (x.startsWith("std::") and n == x[5 .. ^1]): return true

proc isAnonymousRecord(c: CXCursor): bool =
  let n = spelling(c)
  n.len == 0 or "(anonymous" in n or "(unnamed" in n

proc heldLockName(ctx: Ctx, rec: CXCursor): string =
  ## The name of the first lock among the fields of `rec` ("" = it holds none).
  let key = usr(rec)
  if key in ctx.lockRecords[]: return ctx.lockRecords[][key]
  for f in collectChildren(rec):
    let k = clang_getCursorKind(f)
    if k == ckFieldDecl and namesType(clang_getCursorType(f), lockTypes):
      result = spelling(f)
      break
    if k in [ckStructDecl, ckUnionDecl, ckClassDecl] and isAnonymousRecord(f):
      result = ctx.heldLockName(f)
      if result.len > 0: break
  ctx.lockRecords[][key] = result

proc ownerRecord(field: CXCursor): CXCursor =
  ## The named record a field is a member of, through anonymous structs and unions.
  result = clang_getCursorSemanticParent(field)
  for _ in 0 ..< 8:
    if not isAnonymousRecord(result): return
    let up = clang_getCursorSemanticParent(result)
    if clang_getCursorKind(up) notin [ckStructDecl, ckUnionDecl, ckClassDecl]: return
    result = up

proc isConfined(ctx: Ctx, rec: CXCursor): bool =
  ## Is this struct or class declared `@confined`, itself or as the template it is an instance of?
  if usr(rec) in ctx.confined or spelling(rec) in ctx.confinedNames: return true
  if ctx.confined.len == 0: return false
  let tmpl = clang_getSpecializedCursorTemplate(rec)
  clang_Cursor_isNull(tmpl) == 0 and usr(tmpl) in ctx.confined

proc isTemporary(e: CXCursor): bool =
  ## Does `e` name an object that only this expression has: the result a function returns by value,
  ## an object built in place, or a member of one (not what a pointer in it leads to)?
  var u = unwrap(e)
  for _ in 0 ..< 16:
    if clang_getCanonicalType(clang_getCursorType(u)).kind != tyRecord: return false
    case int(clang_getCursorKind(u))
    of ckMemberRefExpr:
      let kids = collectChildren(u)
      if kids.len == 0 or clang_getCanonicalType(clang_getCursorType(
           clang_getCursorReferenced(u))).kind in [tyLValueReference, tyRValueReference]: return false
      u = unwrap(kids[0])
    of ckCallExpr:
      let f = clang_getCursorReferenced(u)
      if clang_Cursor_isNull(f) != 0: return false
      return clang_getCanonicalType(clang_getCursorResultType(f)).kind notin
        [tyPointer, tyLValueReference, tyRValueReference]
    of 118, ckInitListExpr: return true          # 118: a compound literal
    of 128:                                      # `T{…}`, `T(…)`
      return clang_getCanonicalType(clang_getCursorType(u)).kind == tyRecord
    else: return false
  false

proc needsNoLock(field: CXCursor): bool =
  ## A field whose TYPE says it may be used without one: a lock or another synchronisation
  ## object, an atomic, or a const.
  let t = clang_getCursorType(field)
  if namesType(t, lockTypes) or namesType(t, syncTypes): return true
  if clang_isConstQualifiedType(t) != 0: return true
  for n in [$clang_getTypeSpelling(t), $clang_getTypeSpelling(clang_getCanonicalType(t))]:
    if n.startsWith("_Atomic") or n.startsWith("std::atomic") or n.startsWith("atomic_") or
       " _Atomic" in n: return true

proc resolveInvLValue(byName: Table[string, string], expr: string):
    tuple[ok: bool, key, disp: string]

proc isSharedStorage(ctx: Ctx, v: CXCursor): bool =
  ## Is `v` a variable every thread sees: file-scope or `static`, and not thread-local?
  if clang_getCursorKind(v) != ckVarDecl: return false
  let parent = clang_getCursorKind(clang_getCursorSemanticParent(v))
  let fileScope = ctx.globalVars.getOrDefault(spelling(v)) == usr(v) or
                  parent in [ckStructDecl, ckClassDecl, ckNamespace]
  if not fileScope and hasAutomaticStorage(v): return false
  for t in ctx.cursorTokens(v):
    if t in ["thread_local", "_Thread_local", "__thread"]: return false
    if t == "=": break
  true

proc sectionAt(ctx: Ctx, c: CXCursor): tuple[found: int, name, lock: string] =
  ## The `@lock_start` section the expression is in. Where several overlap, which of their locks
  ## protects the data is not said: `found` counts them.
  if ctx.sections.len == 0: return
  let line = startLine(c)
  let file = fileOf(clang_getCursorLocation(c))
  for s in ctx.sections:
    if s.file == file and line > s.first and line <= s.last:
      inc result.found
      if result.found == 1: (result.name, result.lock) = (s.name, s.lock)
      else: result.lock.add "' or '" & s.lock

proc lockOperand(ctx: Ctx, lock: string): string =
  ## The key of a lock named in an annotation, as far as the names in scope give one.
  if lock in ctx.lockClasses: return lock
  let l = resolveInvLValue(ctx.curLockNames, lock)
  if l.ok: ctx.varClass.getOrDefault(l.key, l.key) else: ""

proc declaredUse(ctx: Ctx, decl: CXCursor, at: CXCursor):
    tuple[use: FieldUse, lockDisp, lockKey: string] =
  ## What the sections say about a field or variable that has no declaration of its own.
  let data = usr(decl)
  let here = ctx.sectionAt(at)
  if here.found > 1: return (fuGuarded, here.lock, "")
  if here.found == 1:
    for o in ctx.sectionData.getOrDefault(data, @[]):    # two locks for one field protect nothing
      if o.lock != here.name: return (fuGuarded, o.lock, o.key)
    let k = ctx.lockOperand(here.lock)
    return (fuGuarded, here.lock, (if k.len > 0: k else: "=" & here.lock))
  if data in ctx.sectionData:
    let o = ctx.sectionData[data][0]
    return (fuGuarded, o.lock, o.key)
  (fuNone, "", "")

proc fieldUse(ctx: Ctx, c: CXCursor):
    tuple[use: FieldUse, key, disp, lockDisp, lockKey, base, typeKey: string] =
  ## What the lock check has to know about the access `c` to a field or to a shared variable.
  let decl = clang_getCursorReferenced(c)
  if clang_getCursorKind(c) == ckDeclRefExpr:
    if not ctx.threadScope and ctx.sections.len == 0 and usr(decl) notin ctx.guardedMember: return
    if not ctx.isSharedStorage(decl) or needsNoLock(decl): return
    result.key = usr(decl)
    result.disp = spelling(c)
    result.base = result.key
    if result.key in ctx.guardedMember:
      result.use = fuGuarded
      result.lockDisp = ctx.guardedMember[result.key]
      result.lockKey = ctx.lockOperand(result.lockDisp)
      return
    if result.key in ctx.setOnceMember:
      result.use = fuSetOnce
      return
    if result.key in ctx.confined:
      if result.key in ctx.confinedBad:
        result.use = fuConfinedVar
        result.typeKey = ctx.confinedBad[result.key]
      return
    if clang_Location_isInSystemHeader(clang_getCursorLocation(decl)) != 0: return
    let d = ctx.declaredUse(decl, c)
    if d.use != fuNone: (result.use, result.lockDisp, result.lockKey) = d
    elif ctx.threadScope:
      result.use = fuVariable
      result.typeKey = result.key
    return
  if clang_getCursorKind(c) != ckMemberRefExpr: return
  let field = decl
  if clang_getCursorKind(field) != ckFieldDecl or spelling(field).len == 0: return
  let kids = collectChildren(c)
  let path = (if kids.len == 0: ("this", "this", "this") else: ctx.lockPath(kids[0]))
  let (base, baseDisp, owner) = path
  let name = spelling(c)
  result.base = owner
  result.key = (if base.len > 0: base & "::" & name else: "?::" & name)
  result.disp = (if baseDisp.len > 0: baseDisp & "->" & name else: name)
  if base.len > 0 and result.key in ctx.curGuarded:       # `@guarded_by(field: lock)`
    let g = ctx.curGuarded[result.key]
    result.use = fuGuarded
    result.lockDisp = g.lockDisp
    result.lockKey = g.lockKey
    return
  let declUsr = usr(field)
  let rec = ownerRecord(field)
  if declUsr in ctx.guardedMember:                        # `@guarded_by(lock)` on the member
    result.use = fuGuarded
    let lock = ctx.guardedMember[declUsr]
    var sibling = false
    proc look(r: CXCursor) =
      for f in collectChildren(r):
        if clang_getCursorKind(f) == ckFieldDecl and spelling(f) == lock: sibling = true
        elif clang_getCursorKind(f) in [ckStructDecl, ckUnionDecl] and isAnonymousRecord(f): look(f)
    look(rec)
    if sibling:
      result.lockDisp = (if baseDisp.len > 0: baseDisp & "->" & lock else: lock)
      if base.len > 0: result.lockKey = base & "::" & lock
    else:                                                 # a global lock, or a lock class
      result.lockDisp = lock
      if lock in ctx.lockClasses: result.lockKey = lock
      elif lock in ctx.globalVars:
        let g = ctx.globalVars[lock]
        result.lockKey = ctx.varClass.getOrDefault(g, g)
    return
  if declUsr in ctx.setOnceMember:
    result.use = fuSetOnce
    return
  if needsNoLock(field): return
  if kids.len > 0 and (isTemporary(kids[0]) or owner in ctx.lambdaOwn[]): return
  let recName = spelling(rec)
  if ctx.isConfined(rec):
    result.use = fuConfined
    result.typeKey = recName
    return
  # a member of a struct that is itself a member (`o->in.n`) is part of `in`, which is asked
  # about instead — unless the inner struct brings its own lock
  result.lockDisp = ctx.heldLockName(rec)
  if result.lockDisp.len == 0 and kids.len > 0:
    var b = unwrap(kids[0])
    while clang_getCursorKind(b) == ckArraySubscriptExpr and
          isArrayType(unwrap(collectChildren(b)[0])): b = unwrap(collectChildren(b)[0])
    if clang_getCursorKind(b) == ckMemberRefExpr and
       clang_getCanonicalType(clang_getCursorType(b)).kind != tyPointer: return
  if result.lockDisp.len > 0:
    result.use = fuUndeclared
    return
  let d = ctx.declaredUse(field, c)
  if d.use != fuNone: (result.use, result.lockDisp, result.lockKey) = d
  elif ctx.threadScope:
    result.use = fuUndeclared
    result.typeKey = (if recName.len > 0: recName else: "<unnamed>")

proc seenKey(c: CXCursor): string = $startOffset(c) & ":" & $endOffset(c) & ":" & spelling(c)

proc recordOf(v: CXCursor): tuple[rec: CXCursor, pointer, found: bool] =
  ## The struct a variable or expression is, or points to.
  var t = clang_getCanonicalType(clang_getCursorType(v))
  if isArrayType(v): t = clang_getCanonicalType(clang_getArrayElementType(t))
  elif t.kind == tyPointer:
    result.pointer = true
    t = clang_getCanonicalType(clang_getPointeeType(t))
  result.rec = clang_getTypeDeclaration(t)
  result.found = clang_getCursorKind(result.rec) in
    [ckStructDecl, ckUnionDecl, ckClassDecl, ckClassTemplate]

proc isLocalVar(ctx: Ctx, d: CXCursor): bool =
  clang_getCursorKind(d) == ckVarDecl and hasAutomaticStorage(d) and
    ctx.globalVars.getOrDefault(spelling(d)) != usr(d)

proc followed(ctx: Ctx, e: CXCursor): string =
  ## The variable `e` names, or whose address it takes, when the lock check follows whether its
  ## object is shared: one declared `@unshared`, or a local that holds or points to a struct.
  var u = unwrap(e)
  if clang_getCursorKind(u) == ckUnaryOperator and ctx.firstTokenSpelling(u) == "&":
    let kids = collectChildren(u)
    if kids.len == 1: u = unwrap(kids[0])
    if clang_getCursorKind(u) == ckDeclRefExpr and recordOf(u).pointer: return ""
  if clang_getCursorKind(u) != ckDeclRefExpr: return ""
  let key = referencedUsr(u)
  if key in ctx.curUnshared: return key
  let d = clang_getCursorReferenced(u)
  if ctx.threadScope and clang_getCursorKind(d) in [ckVarDecl, ckParmDecl] and
     (clang_getCursorKind(d) == ckParmDecl or ctx.isLocalVar(d)) and recordOf(d).found: key else: ""

proc rebindOf(ctx: Ctx, v, value: CXCursor, hasValue, certain: bool, line: int,
              outp: var seq[Stmt]) =
  ## `v = value`: the lock check follows what the pointer `v` designates.
  let declares = clang_getCursorKind(v) == ckVarDecl
  let key = (if declares: usr(v) else: referencedUsr(v))
  if key.len == 0: return
  let mine = key in ctx.curUnshared
  if not mine and not ctx.threadScope: return
  # only a pointer or an index can come to designate something else: `&s` of a struct or a lock
  # leaves it the object it is
  let t = clang_getCanonicalType(clang_getCursorType(v))
  if t.kind != tyPointer and (not isIntegerType(v) or namesType(clang_getCursorType(v), lockTypes)):
    return
  var source = ""
  if hasValue and certain:
    let u = unwrap(value)
    if clang_getCursorKind(u) == ckCXXNewExpr or
       (clang_getCursorKind(u) == ckCallExpr and
        (spelling(u) in allocators or spelling(u) in ctx.customAllocRes)):
      let d = (if declares: v else: clang_getCursorReferenced(v))
      if spelling(u) != "realloc" and (mine or (ctx.threadScope and ctx.isLocalVar(d))):
        outp.add emit(ikLockRebind, line, aKey = key)
        outp.add emit(ikUnsharedStart, line, aKey = key)  # a new object, which nobody else has
        return
    else: source = ctx.lockPath(u).key
  outp.add emit(ikLockRebind, line, a = spelling(v), aKey = key, bKey = source)

const deallocatorNames = ["free", "realloc"]
const keepsNothing = ["memset", "memcpy", "memmove", "memcmp", "free", "realloc",
                      "pthread_mutex_init", "pthread_mutex_destroy", "pthread_cond_init",
                      "pthread_cond_destroy", "pthread_rwlock_init", "pthread_rwlock_destroy",
                      "pthread_spin_init", "pthread_spin_destroy", "mtx_init", "mtx_destroy",
                      "cnd_init", "cnd_destroy", "pthread_cond_wait", "pthread_cond_signal",
                      "pthread_cond_broadcast", "pthread_cond_timedwait", "cnd_wait",
                      "cnd_signal", "cnd_broadcast", "pthread_join", "thrd_join", "printf",
                      "fprintf", "snprintf", "puts", "strlen", "strcmp", "strcpy", "strncpy"]
  ## Functions that keep no pointer they are given, start no thread, and assign no pointer field.

proc keepsParam(ctx: Ctx, callee: CXCursor, idx: int, depth = 0): bool =
  ## May the function store its parameter where it outlives the call, or give it to a thread? A
  ## body in view answers; so does `@borrows`, which the function is checked against. A library
  ## function of the system headers is taken not to. Anything else may.
  if clang_Cursor_isNull(callee) != 0: return true
  if spelling(callee) in keepsNothing: return false
  if spelling(callee) in threadStarters: return true
  for (i, instr, accessor) in ctx.bodyContracts.getOrDefault(spelling(callee), @[]):
    if i == idx and instr == ikBorrow and accessor.len == 0: return false
  for n in ctx.unshared.getOrDefault(spelling(callee), @[]):
    let ps = collectChildren(callee).filterIt(clang_getCursorKind(it) == ckParmDecl)
    if idx < ps.len and spelling(ps[idx]) == n: return false      # checked at its exits
  let def = clang_getCursorDefinition(callee)
  if clang_Cursor_isNull(def) != 0:
    return clang_Location_isInSystemHeader(clang_getCursorLocation(callee)) == 0
  if depth > 6: return true
  let ps = collectChildren(def).filterIt(clang_getCursorKind(it) == ckParmDecl)
  if idx >= ps.len: return true
  let p = usr(ps[idx])
  proc names(e: CXCursor): bool =
    let u = unwrap(e)
    clang_getCursorKind(u) == ckDeclRefExpr and referencedUsr(u) == p
  proc kept(c: CXCursor): bool =
    let kids = collectChildren(c)
    case clang_getCursorKind(c)
    of ckCallExpr:
      for i in 1 ..< kids.len:
        if names(kids[i]) and ctx.keepsParam(clang_getCursorReferenced(c), i - 1, depth + 1):
          return true
    of ckBinaryOperator:
      if kids.len == 2 and ctx.binOperator(c) == "=" and names(kids[1]): return true
    of ckVarDecl:
      if kids.len > 0 and names(kids[^1]): return true            # a copy is not followed here
    of ckReturnStmt, ckInitListExpr, ckLambdaExpr:
      for k in kids:
        if names(k): return true
      if clang_getCursorKind(c) == ckLambdaExpr:
        proc inside(x: CXCursor): bool =
          if names(x): return true
          for y in collectChildren(x):
            if inside(y): return true
        if inside(c): return true
    else: discard
    for k in kids:
      if kept(k): return true
  kept(def)

proc threadObjects(ctx: Ctx, call: CXCursor):
    seq[tuple[key, disp: string, frame, single: bool, loop: string]] =
  ## What a call that starts a thread gives it: the objects its arguments lead to. `frame`: the
  ## object is a local of this function; `single`: it brings no protection of its own, so only
  ## one thread may have it.
  let kids = collectChildren(call)
  let first = (case spelling(call)
               of "pthread_create": 4
               of "thrd_create": 3
               else: 1)
  var found: seq[tuple[key, disp: string, frame, single: bool, loop: string]]
  proc add(u: CXCursor, byAddress: bool, loop = "") =
    let d = clang_getCursorReferenced(u)
    if clang_getCursorKind(d) notin [ckVarDecl, ckParmDecl]: return
    if ctx.isSharedStorage(d): return                      # asked about where it is declared
    let r = recordOf(u)
    let pointer = clang_getCanonicalType(clang_getCursorType(u)).kind == tyPointer
    if not byAddress and not pointer and not isArrayType(d): return      # a copy
    let auto = (byAddress or isArrayType(d)) and hasAutomaticStorage(d)
    found.add (referencedUsr(u), spelling(u), auto,
               loop.len == 0 and (not r.found or ctx.isConfined(r.rec)), loop)
  proc visit(e: CXCursor, captured: bool) =
    let u = unwrap(e)
    let k = clang_getCursorKind(u)
    if k == ckDeclRefExpr: add(u, captured)
    elif k == ckUnaryOperator and ctx.firstTokenSpelling(u) == "&":
      let uk = collectChildren(u)
      if uk.len == 1:
        var root = unwrap(uk[0])
        var each = ""                                     # `&args[i]`: one element per thread
        while clang_getCursorKind(root) in [ckMemberRefExpr, ckArraySubscriptExpr]:
          let rk = collectChildren(root)
          if rk.len == 0: break
          if clang_getCursorKind(root) == ckArraySubscriptExpr and rk.len == 2:
            for h in ctx.loopHeads:
              if h.index == referencedUsr(unwrap(rk[1])): each = h.id
          let up = unwrap(rk[0])
          if clang_getCanonicalType(clang_getCursorType(up)).kind == tyPointer and
             not isArrayType(up):
            add(up, false, each)
            return
          root = up
        if clang_getCursorKind(root) == ckDeclRefExpr: add(root, true, each)
    elif k == ckLambdaExpr:
      for ch in collectChildren(u): visit(ch, true)
    elif captured:
      for ch in collectChildren(u): visit(ch, true)
    elif k == ckCallExpr:                                  # `std::ref(x)`
      for ch in collectChildren(u): visit(ch, spelling(u) in ["ref", "cref"])
  for i in first ..< kids.len: visit(kids[i], false)
  found

proc threadHandle(ctx: Ctx, e: CXCursor): string =
  ## The variable a thread handle is kept in. One kept in an array by a loop over the whole array
  ## stands for all of them: the key then names the loop's header, and a loop with the same
  ## header joins them all.
  let u = unwrap(e)
  var x = u
  if clang_getCursorKind(u) == ckUnaryOperator and ctx.firstTokenSpelling(u) == "&":
    let k = collectChildren(u)
    if k.len == 1: x = unwrap(k[0])
  if clang_getCursorKind(x) == ckArraySubscriptExpr:
    let k = collectChildren(x)
    if k.len == 2:
      let i = unwrap(k[1])
      if clang_getCursorKind(i) == ckDeclRefExpr:
        let b = ctx.lockPath(k[0])
        for h in ctx.loopHeads:
          if h.index == referencedUsr(i) and b.key.len > 0: return b.key & "[" & h.text & "]"
        return ""
  ctx.lockPath(x).key

proc unsharedParams(ctx: Ctx, call: CXCursor): seq[tuple[idx: int, name: string]] =
  ## What the callee declares `@unshared`: parameters by position, globals by name (idx -1).
  let callee = clang_getCursorReferenced(call)
  if clang_Cursor_isNull(callee) != 0: return
  var names = ctx.unshared.getOrDefault(spelling(callee), @[])
  if names.len == 0: names = ctx.unshared.getOrDefault(qualName(callee), @[])
  if names.len == 0: return
  let params = collectChildren(callee).filterIt(clang_getCursorKind(it) == ckParmDecl)
  for n in names:
    var at = -1
    for i, p in params:
      if spelling(p) == n: at = i
    if at >= 0: result.add (at, n)
    elif n in ctx.globalVars: result.add (-1, n)

type PtrSource = tuple[kind: int, v, lock, disp, field: string]
  ## Where a pointer value comes from: `kind` -1 = the variable `v`, else as ikPtrLoad's `off`

proc pointsToData(e: CXCursor): bool =
  ## A pointer (or array) whose target is no struct: a struct answers for itself, by its type.
  let t = clang_getCanonicalType(clang_getCursorType(e))
  if t.kind != tyPointer and not isArrayType(e): return false
  let p = (if t.kind == tyPointer: clang_getCanonicalType(clang_getPointeeType(t))
           else: clang_getCanonicalType(clang_getArrayElementType(t)))
  clang_getCursorKind(clang_getTypeDeclaration(p)) notin [ckStructDecl, ckUnionDecl, ckClassDecl] and
    clang_getResultType(p).kind == 0                      # nor a function

proc nameOf(ctx: Ctx, e: CXCursor, key: string): string =
  ## The spelling of the variable `key` inside `e`.
  if clang_getCursorKind(e) == ckDeclRefExpr and referencedUsr(e) == key: return spelling(e)
  for ch in collectChildren(e):
    let n = ctx.nameOf(ch, key)
    if n.len > 0: return n

proc pointerSources(ctx: Ctx, e: CXCursor): seq[PtrSource] =
  ## The protected data the value of the pointer expression `e` leads to.
  var c = e
  for _ in 0 ..< 8:                                        # a cast from a number, before unwrapping
    let k = clang_getCursorKind(c)
    if k notin [ckUnexposedExpr, ckParenExpr, ckCStyleCastExpr]: break
    let kids = collectChildren(c)
    if kids.len == 0: break
    if k == ckCStyleCastExpr and clang_getCanonicalType(clang_getCursorType(c)).kind == tyPointer and
       isIntegerType(unwrap(kids[^1])):
      let v = constIntValue(unwrap(kids[^1]))
      if not (v.known and v.value == 0): return @[(2, "", "", "", "")]
      return
    c = kids[^1]
  let u = unwrap(e)
  let kids = collectChildren(u)
  case clang_getCursorKind(u)
  of ckDeclRefExpr, ckMemberRefExpr:
    if not pointsToData(u): return
    let d = clang_getCursorReferenced(u)
    if clang_getCursorKind(u) == ckDeclRefExpr and not ctx.isSharedStorage(d):
      return @[(-1, referencedUsr(u), "", "", "")]
    let f = ctx.fieldUse(u)
    if f.use == fuGuarded: return @[(0, "", f.lockKey, f.lockDisp, f.key)]
    if f.use == fuSetOnce and clang_isConstQualifiedType(clang_getPointeeType(
         clang_getCanonicalType(clang_getCursorType(u)))) == 0:
      return @[(1, "", "", f.disp, f.key)]
  of ckUnaryOperator:
    if ctx.firstTokenSpelling(u) == "&" and kids.len == 1:
      let o = unwrap(kids[0])
      if clang_getCursorKind(o) == ckArraySubscriptExpr:
        let ok = collectChildren(o)
        if ok.len == 2: return ctx.pointerSources(ok[0])
    elif ctx.incDecDelta(u) != 0 and kids.len == 1: return ctx.pointerSources(kids[0])
    elif ctx.firstTokenSpelling(u) == "*" and kids.len == 1 and pointsToData(u):
      return ctx.pointerSources(kids[0])                   # `*pp`: protected as `pp` is
  of ckArraySubscriptExpr:
    if kids.len == 2 and pointsToData(u): return ctx.pointerSources(kids[0])
  of ckBinaryOperator:
    let op = ctx.binOperator(u)
    if op in ["+", "-"]:
      for k in kids:
        if pointsToData(unwrap(k)): result.add ctx.pointerSources(k)
    elif op in [",", "="] and kids.len == 2: return ctx.pointerSources(kids[1])
  of ckConditionalOperator:
    if kids.len == 3: return ctx.pointerSources(kids[1]) & ctx.pointerSources(kids[2])
  of ckCallExpr:
    # `strchr(s->buf, c)`: a result may point into what an argument points to, unless the call
    # makes something new
    if spelling(u) in allocators or spelling(u) in ctx.customAllocRes or not pointsToData(u): return
    for i in 1 ..< kids.len:
      if pointsToData(unwrap(kids[i])): result.add ctx.pointerSources(kids[i])
  else: discard

proc usePointer(ctx: Ctx, e: CXCursor, how, line: int, outp: var seq[Stmt]) =
  ## What `e` points to is read (`how` 0), written (1), or handed on for keeps (2). Reading the
  ## field itself already needs the lock; a pointer taken from it earlier is checked here.
  if not ctx.threadScope: return
  for s in ctx.pointerSources(e):
    let v = unwrap(e)
    let name = (if spelling(v).len > 0: spelling(v) else: "the pointer")
    case s.kind
    of -1: outp.add emit(ikPtrUse, line, a = ctx.nameOf(e, s.v), aKey = s.v, off = how)
    else:
      if (s.kind == 0 and how == 2) or (s.kind == 1 and how == 1) or s.kind == 2:
        let tmp = "\x05" & $startOffset(e)
        outp.add emit(ikPtrLoad, line, a = name, aKey = tmp, b = s.disp, bKey = s.lock,
                      cKey = s.field, off = s.kind)
        outp.add emit(ikPtrUse, line, a = name, aKey = tmp, off = how)

proc loadPointer(ctx: Ctx, key, name: string, value: CXCursor, line: int, outp: var seq[Stmt]) =
  ## `key = value` for a pointer to plain data: it is protected as what it was taken from is.
  if not ctx.threadScope: return
  for s in ctx.pointerSources(value):
    if s.kind >= 0:
      outp.add emit(ikPtrLoad, line, a = name, aKey = key, b = s.disp, bKey = s.lock,
                    cKey = s.field, off = s.kind, off2 = 1)
    elif s.v != key and referencedUsr(unwrap(value)) != s.v:    # `q = p + 1`; a plain copy is a rebind
      outp.add emit(ikPtrLoad, line, a = name, aKey = key, bKey = s.v, off = 3, off2 = 1)

proc mayStartThread(ctx: Ctx, callee: CXCursor, depth = 0): bool =
  ## May a call of this function leave a thread running, which can reach every global?
  if clang_Cursor_isNull(callee) != 0: return true
  if spelling(callee) in threadStarters: return true
  if spelling(callee) in keepsNothing or spelling(callee) in ctx.unshared: return false
  let def = clang_getCursorDefinition(callee)
  if clang_Cursor_isNull(def) != 0:
    return clang_Location_isInSystemHeader(clang_getCursorLocation(callee)) == 0
  if depth > 6: return true
  proc visit(c: CXCursor): bool =
    if clang_getCursorKind(c) == ckCallExpr and
       ctx.mayStartThread(clang_getCursorReferenced(c), depth + 1): return true
    for ch in collectChildren(c):
      if visit(ch): return true
  visit(def)

proc scanLockCall(ctx: Ctx, c: CXCursor, kids: seq[CXCursor], outp, post: var seq[Stmt]) =
  ## What a call does to who can reach the objects it is given.
  let callee = spelling(c)
  let line = startLine(c)
  let demands = ctx.unsharedParams(c)
  for d in demands:
    if d.idx < 0:
      outp.add emit(ikUnsharedCall, line, a = callee, b = d.name, cKey = ctx.globalVars[d.name])
    elif d.idx + 1 < kids.len:
      let arg = kids[d.idx + 1]
      let p = ctx.lockPath(arg)
      outp.add emit(ikUnsharedCall, line, a = callee,
                    b = (if p.disp.len > 0: p.disp else: "the argument for '" & d.name & "'"),
                    cKey = p.owner)
  if not ctx.threadScope: return
  if callee in ["pthread_join", "thrd_join"] and kids.len >= 2:
    let h = ctx.threadHandle(kids[1])
    if h.len > 0 and not h.endsWith("\x04]"): post.add emit(ikThreadJoin, line, bKey = h)
    return
  if callee == "join" and kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckMemberRefExpr:
    let on = collectChildren(unwrap(kids[0]))            # `t.join()`
    if on.len == 1 and "thread" in $clang_getTypeSpelling(clang_getCursorType(unwrap(on[0]))):
      let h = ctx.lockPath(on[0]).key
      if h.len > 0: post.add emit(ikThreadJoin, line, bKey = h)
      return
  if callee in threadStarters:
    let h = (if callee in ["pthread_create", "thrd_create"] and kids.len >= 2:
               ctx.threadHandle(kids[1]) else: ctx.threadVar)
    for i in 1 ..< kids.len:
      let r = recordOf(unwrap(kids[i]))
      if r.found and ctx.isConfined(r.rec):
        outp.add emit(ikConfinedShared, line, a = ctx.lockPath(kids[i]).disp, b = spelling(r.rec),
                      cKey = (let o = ctx.threadObjects(c); if o.len > 0: o[0].key else: ""))
    for i, o in ctx.threadObjects(c):
      post.add emit(ikThreadStart, line, a = o.disp, aKey = o.key, bKey = h,
                    off = ord(o.frame), off2 = ord(o.single), off3 = ord(i == 0), cKey = o.loop)
    for g in ctx.curUnshared:                            # every thread can reach a global
      if g in toSeq(ctx.globalVars.values):
        post.add emit(ikThreadStart, line, a = "a global", aKey = g, bKey = h)
    return
  let known = callee in lockAcquirers or callee in lockReleasers or callee in lockTryAcquirers
  if not known and callee notin deallocatorNames:
    # a pointer to plain data passed on: used during the call, or for longer
    let to = clang_getCursorReferenced(c)
    let ps = (if clang_Cursor_isNull(to) != 0: @[]
              else: collectChildren(to).filterIt(clang_getCursorKind(it) == ckParmDecl))
    for i in 1 ..< kids.len:
      if not pointsToData(unwrap(kids[i])): continue
      let writes = i - 1 >= ps.len or clang_isConstQualifiedType(clang_getPointeeType(
        clang_getCanonicalType(clang_getCursorType(ps[i - 1])))) == 0
      ctx.usePointer(kids[i], (if ctx.keepsParam(to, i - 1): 2
                               elif writes and i - 1 < ps.len: 1 else: 0), line, outp)
  if not known:
    let target = clang_getCursorReferenced(c)
    for i in 1 ..< kids.len:
      let v = ctx.followed(kids[i])
      if v.len > 0 and ctx.keepsParam(target, i - 1):
        # given to a function that may keep it: the object can be found from now on
        post.add emit(ikUnsharedEnd, line, aKey = v, off = 1)
    if ctx.curUnshared.len > 0 and ctx.mayStartThread(target):
      for g in ctx.curUnshared:
        if g in toSeq(ctx.globalVars.values): post.add emit(ikUnsharedEnd, line, aKey = g, off = 1)
  if ctx.threadScope and not known: post.add emit(ikLockCall, line, a = callee)

proc keepOwnLocals(ctx: Ctx, lambda: CXCursor) =
  ## The structs a lambda declares and uses only through their members, or returns: each run of
  ## the lambda has its own, which nothing else can find.
  var own, left: HashSet[string]
  proc visit(c, parent: CXCursor) =
    let k = clang_getCursorKind(c)
    if k in [ckVarDecl, ckParmDecl] and hasAutomaticStorage(c) and
       clang_getCanonicalType(clang_getCursorType(c)).kind == tyRecord: own.incl usr(c)
    elif k == ckDeclRefExpr:
      let pk = clang_getCursorKind(parent)
      if not (pk == ckReturnStmt or
              (pk == ckMemberRefExpr and
               clang_getCanonicalType(clang_getCursorType(c)).kind == tyRecord)):
        left.incl referencedUsr(c)
    for ch in collectChildren(c):
      visit(ch, (if k in [ckUnexposedExpr, ckParenExpr] or
                    (k == ckCallExpr and collectChildren(c).len == 1 and
                     clang_getCursorKind(clang_getCursorReferenced(c)) == ckConstructor): parent
                 else: c))
  for ch in collectChildren(lambda): visit(ch, lambda)
  ctx.lambdaOwn[] = ctx.lambdaOwn[] + (own - left)

proc collectLambdaLocals(ctx: Ctx, c: CXCursor) =
  if clang_getCursorKind(c) == ckLambdaExpr: ctx.keepOwnLocals(c)
  for ch in collectChildren(c): ctx.collectLambdaLocals(ch)

proc scanLockUse(ctx: Ctx, c: CXCursor, outp, post: var seq[Stmt], seen: var HashSet[string],
                 mode: AccessMode, constView, certain, later, viaDot: bool,
                 asCallee = false, element = "") =
  ## Emit what the lock check needs of the expression `c`: each access to data that a lock
  ## protects, might protect, or that is `@set_once`; and, into `post`, what the expression makes
  ## of the pointers the locks are reached through. `mode` says what happens to the value of `c`;
  ## `constView`, that an array decays to a pointer that cannot write it; `certain`, that `c` is
  ## evaluated whenever the statement is; `later`, that it runs at another time (a lambda body);
  ## `viaDot`, that only a member of `c` is accessed.
  let k = clang_getCursorKind(c)
  if k == ckSizeOfExpr: return
  let kids = collectChildren(c)
  template sub(x: CXCursor, m = amRead, cv = false, sure = certain, lt = later, dot = false) =
    ctx.scanLockUse(x, outp, post, seen, m, cv, sure, lt, dot)
  case k
  of ckLambdaExpr:
    for ch in kids: sub(ch, sure = false, lt = true)
    return
  of ckUnexposedExpr, ckParenExpr, ckCStyleCastExpr:
    var cv = constView
    let t = clang_getCursorType(c)
    if t.kind == tyPointer and clang_isConstQualifiedType(clang_getPointeeType(t)) != 0: cv = true
    for ch in kids:
      ctx.scanLockUse(ch, outp, post, seen, mode, cv, certain, later, viaDot, asCallee, element)
    return
  of ckUnaryOperator:
    let op = ctx.firstTokenSpelling(c)
    let d = ctx.incDecDelta(c)
    if op == "*" and d == 0 and kids.len == 1 and mode != amAddress:
      ctx.usePointer(kids[0], ord(mode == amWrite), startLine(c), outp)
    for ch in kids:
      sub(ch, (if op == "&": amAddress elif d != 0: amWrite else: amRead))
    if kids.len == 1 and (d != 0 or op == "&"):
      let o = unwrap(kids[0])
      if clang_getCursorKind(o) == ckDeclRefExpr:         # `s++`, or `&s` handed out
        ctx.rebindOf(o, o, false, false, startLine(c), post)
      elif clang_getCursorKind(o) == ckMemberRefExpr and ctx.threadScope and
           clang_getCanonicalType(clang_getCursorType(o)).kind == tyPointer:
        post.add emit(ikLockRebind, startLine(c), aKey = "*::~" & spelling(o))
    return
  of ckBinaryOperator, ckCompoundAssign:
    let op = (if k == ckBinaryOperator: ctx.binOperator(c) else: "")
    if kids.len == 2 and (k == ckCompoundAssign or op == "="):
      sub(kids[1])
      sub(kids[0], amWrite)
      let lhs = unwrap(kids[0])
      let target = (if pointsToData(lhs): ctx.fieldUse(lhs) else: (fuNone, "", "", "", "", "", ""))
      if clang_getCursorKind(lhs) == ckDeclRefExpr and not ctx.isSharedStorage(clang_getCursorReferenced(lhs)):
        ctx.rebindOf(lhs, kids[1], op == "=", certain, startLine(c), post)
        if op == "=" and pointsToData(lhs):
          ctx.loadPointer(referencedUsr(lhs), spelling(lhs), kids[1], startLine(c), post)
      elif op == "=" and pointsToData(lhs) and ctx.threadScope:
        # a pointer stored in shared data: what the data held is taken out, and what is stored is
        # protected by the data's lock from here on
        if target.key.len > 0: post.add emit(ikPtrTaken, startLine(c), cKey = target.key)
        for src in ctx.pointerSources(kids[1]):
          if src.kind == -1 and target.use == fuGuarded:
            post.add emit(ikPtrLoad, startLine(c), a = ctx.nameOf(kids[1], src.v), aKey = src.v,
                          b = target.lockDisp, bKey = target.lockKey, cKey = target.key, off2 = 1)
          elif not (src.kind == 0 and target.use == fuGuarded and src.lock == target.lockKey):
            ctx.usePointer(kids[1], 2, startLine(c), outp)
            break
      if clang_getCursorKind(lhs) == ckDeclRefExpr and ctx.isSharedStorage(clang_getCursorReferenced(lhs)):
        ctx.rebindOf(lhs, kids[1], op == "=", certain, startLine(c), post)
      elif clang_getCursorKind(lhs) == ckMemberRefExpr and ctx.threadScope and
           clang_getCanonicalType(clang_getCursorType(lhs)).kind == tyPointer:
        # whatever object the field belongs to, a path through a field of this name may now
        # lead elsewhere
        post.add emit(ikLockRebind, startLine(c), aKey = "*::~" & spelling(lhs))
      # an object stored where another thread can find it
      let given = ctx.followed(kids[1])
      if given.len > 0 and op == "=":
        var root = lhs
        var through = false                               # reached through a pointer
        for _ in 0 ..< 8:
          if clang_getCursorKind(root) notin
             [ckMemberRefExpr, ckArraySubscriptExpr, ckUnaryOperator]: break
          let rk = collectChildren(root)
          if rk.len == 0: break
          root = unwrap(rk[0])
          if clang_getCanonicalType(clang_getCursorType(root)).kind == tyPointer: through = true
        let rootUsr = (if clang_getCursorKind(root) == ckDeclRefExpr: referencedUsr(root) else: "")
        let rootDecl = clang_getCursorReferenced(root)
        let local = rootUsr.len > 0 and not through and
                    (clang_getCursorKind(rootDecl) == ckParmDecl or ctx.isLocalVar(rootDecl))
        let copies = recordOf(kids[1]).found and not recordOf(kids[1]).pointer and
                     clang_getCursorKind(unwrap(kids[1])) == ckDeclRefExpr
        if rootUsr == given: discard                      # `s->self = s`
        elif copies:                                      # `d = c`: d holds what c does
          post.add emit(ikUnsharedEnd, startLine(c), aKey = given,
                        bKey = (if local: rootUsr else: ""), off = 2)
        elif not local:
          # stored in an object nobody else has yet, it is shared when that one is
          post.add emit(ikUnsharedEnd, startLine(c), aKey = given,
                        bKey = (if clang_equalCursors(root, lhs) != 0: "" else: rootUsr))
        elif clang_equalCursors(root, lhs) == 0:          # in a local struct or array
          post.add emit(ikUnsharedEnd, startLine(c), aKey = given, bKey = rootUsr)
      return
    let short = k == ckBinaryOperator and op in ["&&", "||"]
    for i, ch in kids: sub(ch, sure = certain and not (short and i > 0))
    return
  of ckConditionalOperator:
    for i, ch in kids: sub(ch, sure = certain and i == 0)
    return
  of ckArraySubscriptExpr:
    if kids.len == 2:
      # an element of an array member is part of the member; of a pointer member, it is not
      let whole = isArrayType(unwrap(kids[0]))
      if not whole and mode != amAddress:
        ctx.usePointer(kids[0], ord(mode == amWrite), startLine(c), outp)
      var loop = ""
      let i = unwrap(kids[1])
      if whole and clang_getCursorKind(i) == ckDeclRefExpr:
        for h in ctx.loopHeads:
          if h.index == referencedUsr(i): loop = h.id
      ctx.scanLockUse(kids[0], outp, post, seen, (if whole: mode else: amRead), true, certain, later,
                      whole and viaDot, element = loop)
      sub(kids[1])
      return
  of ckCallExpr:
    let direct = clang_Cursor_isNull(clang_getCursorReferenced(c)) == 0
    let starts = spelling(c) in threadStarters
    for i, ch in kids:
      ctx.scanLockUse(ch, outp, post, seen,
                      (if starts and i > 0: amAddress else: amRead), false, certain, later, false,
                      asCallee = direct and i == 0)
    ctx.scanLockCall(c, kids, outp, post)                # what the call does follows its arguments
    return
  of ckInitListExpr:                                      # `struct Args a = { &s };`
    for ch in kids:
      let v = ctx.followed(ch)
      # the variable it initialises holds the object from here on, as after an assignment
      if v.len > 0: post.add emit(ikUnsharedEnd, startLine(c), aKey = v,
                                  bKey = ctx.initListOf.getOrDefault(startOffset(c)))
  of ckDeclRefExpr, ckMemberRefExpr:
    var u = ctx.fieldUse(c)
    let r = recordOf(c)
    if viaDot and r.found and not r.pointer:
      # only a member is accessed: it answers for itself when its struct has a lock, and when
      # the object is a variable
      if ctx.heldLockName(r.rec).len > 0 or
         (k == ckDeclRefExpr and not ctx.isConfined(r.rec)): u.use = fuNone
    if k == ckDeclRefExpr and not asCallee:
      let d = clang_getCursorReferenced(c)
      if spelling(d) in ctx.unshared and clang_getCursorKind(d) in [ckFunctionDecl, ckCXXMethod]:
        outp.add emit(ikUnsharedCall, startLine(c), a = spelling(c),
                      b = "whatever it is called with through a pointer")
      if referencedUsr(c) in ctx.threadGiven and mode != amAddress and not viaDot and
         (not r.found or r.pointer == false):
        outp.add emit(ikLentUse, startLine(c), a = spelling(c), aKey = referencedUsr(c),
                      bKey = element)
    if u.use != fuNone:
      ctx.lockSeen[].incl seenKey(c)
      let address = mode == amAddress
      let writes = mode != amRead or
                   (isArrayType(clang_getCursorReferenced(c)) and not constView)
      let id = u.key & (if u.use == fuSetOnce and writes: "=" elif address: "&" else: "")
      if id notin seen or u.key.startsWith("?"):
        seen.incl id
        let line = startLine(c)
        let base = (if later: "" else: u.base)
        case u.use
        of fuGuarded:
          if address: outp.add emit(ikGuardedEscape, line, a = u.disp, aKey = u.key, cKey = base)
          else:
            outp.add emit(ikGuardedAccess, line, a = u.disp, aKey = u.key, b = u.lockDisp,
                          bKey = (if later: "" else: u.lockKey), cKey = base)
        of fuUndeclared, fuVariable:
          outp.add emit(ikSharedUndeclared, line, a = u.disp, aKey = u.key, b = u.lockDisp,
                        bKey = u.typeKey, off = ord(u.use == fuVariable), cKey = base)
        of fuConfinedVar:
          outp.add emit(ikConfinedShared, line, a = u.disp, aKey = u.key, cKey = u.typeKey)
        of fuConfined:
          var loop = ""                                  # `arg[i].n` in a loop over `i`
          if kids.len > 0:
            let b = unwrap(kids[0])
            if clang_getCursorKind(b) == ckArraySubscriptExpr:
              let bk = collectChildren(b)
              if bk.len == 2 and isArrayType(unwrap(bk[0])):
                for h in ctx.loopHeads:
                  if h.index == referencedUsr(unwrap(bk[1])): loop = h.id
          outp.add emit(ikConfinedUse, line, a = u.disp, aKey = u.key, b = u.typeKey, bKey = loop,
                        cKey = base)
        of fuSetOnce:
          outp.add emit(ikSetOnceAccess, line, a = u.disp, aKey = u.key, off = ord(writes),
                        cKey = base)
        of fuNone: discard
    for ch in kids:
      # `s->in.n`: what is done to `n` is done to `in`; through a pointer it is done elsewhere
      let inside = clang_getCanonicalType(clang_getCursorType(unwrap(ch))).kind != tyPointer
      sub(ch, (if inside: mode else: amRead), cv = true, dot = inside)
    return
  else: discard
  for ch in kids: sub(ch)

proc isNullLit(ctx: Ctx, c: CXCursor): bool =
  ## Is `c` a null-pointer constant? `NULL` expands to `((void*)0)`, so peel
  ## wrappers (UnexposedExpr / ParenExpr / CStyleCastExpr) down to an integer
  ## literal; token-match `0` / `NULL` / `nullptr` as a fallback for the bare
  ## forms (the macro expansion's tokens are empty).
  if ctx.firstTokenSpelling(c) in ["0", "NULL", "nullptr"]: return true
  var cur = c
  for _ in 0 ..< 16:
    let k = clang_getCursorKind(cur)
    if k == ckIntegerLiteral: return true
    if k in [ckUnexposedExpr, ckParenExpr, ckCStyleCastExpr]:
      let kids = collectChildren(cur)
      if kids.len == 0: return false
      cur = kids[^1]
    else: return false
  false

proc nullCondTarget(c: CXCursor): tuple[key, disp: string] =
  ## The handle a null test is ABOUT: a plain variable, or a one-level field path
  ## (`b->blob`, `arr[2]`) — which the engine tracks under exactly the same kind of key, so
  ## everything downstream of the narrowing works unchanged. Only the recogniser was
  ## variable-only, and the asymmetry showed:
  ##     if (p == NULL)       p       = malloc(n);   /* clean */
  ##     if (b->blob == NULL) b->blob = malloc(n);   /* a false overwrite-leak */
  ## The second is ImageMagick's `AcquireVirtualMemory`, whose fall-back allocations are each
  ## guarded by the field still being NULL.
  if clang_getCursorKind(c) == ckDeclRefExpr:
    return (referencedUsr(c), spelling(c))
  fieldPath(c)

proc scanStableScalars(ctx: var Ctx, fn: CXCursor) =
  ## The integer / enum LOCALS and PARAMETERS this function never assigns after their
  ## declaration and never takes the address of. Such a value cannot change between two tests of
  ## it, so a branch that learns one is a fact every later statement on that path keeps.
  ##
  ## Restricted to locals and parameters on purpose. A FIELD (`c->verbose`) looks just as stable
  ## in the source and is not: any call in between can write it through the pointer, and koichiro
  ## would have to prove none does. A local's value can only change by an assignment here or
  ## through a pointer to it, and both are visible in this body.
  ctx.stableScalars = initHashSet[string]()
  var cands: HashSet[string]
  for parm in collectChildren(fn):
    if clang_getCursorKind(parm) == ckParmDecl and isIntegerType(parm):
      cands.incl usr(parm)
  var written: HashSet[string]
  proc walk(ctx: Ctx, n: CXCursor, cands, written: var HashSet[string]) =
    let k = clang_getCursorKind(n)
    if k == ckVarDecl and isIntegerType(n) and
       clang_Cursor_getStorageClass(n) notin [scStatic, scExtern]:
      cands.incl usr(n)                            # its initialiser is not an assignment
    elif k == ckBinaryOperator or k == ckCompoundAssign:
      let kids = collectChildren(n)
      if kids.len == 2 and (k == ckCompoundAssign or ctx.binOperator(n) == "="):
        let lhs = unwrap(kids[0])
        if clang_getCursorKind(lhs) == ckDeclRefExpr: written.incl referencedUsr(lhs)
    elif k == ckUnaryOperator:
      let toks = ctx.cursorTokens(n)
      if toks.len > 0 and (toks[0] in ["&", "++", "--"] or toks[^1] in ["++", "--"]):
        let kids = collectChildren(n)
        if kids.len == 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
          written.incl referencedUsr(unwrap(kids[0]))
    for ch in collectChildren(n): ctx.walk(ch, cands, written)
  for ch in collectChildren(fn):
    if clang_getCursorKind(ch) == ckCompoundStmt: ctx.walk(ch, cands, written)
  for k in cands:
    if k notin written: ctx.stableScalars.incl k

proc stablePredKey(ctx: Ctx, c: CXCursor): string =
  ## `c` as a test of a stable scalar, or "" — a bare read of a local / parameter the function
  ## never writes. Deliberately narrow: anything else is a condition koichiro cannot correlate.
  let u = unwrap(c)
  if clang_getCursorKind(u) != ckDeclRefExpr: return ""
  let k = referencedUsr(u)
  if k in ctx.stableScalars: k else: ""

proc parsePredCond(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## `if (x)` / `if (!x)` on a stable scalar: record which branch is the non-zero one, so a
  ## LATER test of the same scalar on this path takes only the branch that can still happen.
  let cu = unwrap(cond)
  let direct = ctx.stablePredKey(cu)
  if direct.len > 0:
    s.predKey = direct; s.predThenNonZero = true
    return
  if clang_getCursorKind(cu) == ckUnaryOperator and ctx.firstTokenSpelling(cu) == "!":
    let kids = collectChildren(cu)
    if kids.len == 1:
      let inner = ctx.stablePredKey(kids[0])
      if inner.len > 0:
        s.predKey = inner; s.predThenNonZero = false

proc parseNullCond(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## Recognise `p`, `!p`, `p == NULL`, `p != NULL` — on a variable or a one-level field path —
  ## so the engine can narrow the branch. Anything else leaves condKey empty (no narrowing).
  let cu = unwrap(cond)
  let k = clang_getCursorKind(cu)
  let direct = nullCondTarget(cu)
  if direct.key.len > 0:
    s.condKey = direct.key; s.condDisp = direct.disp; s.condThenNonNull = true
  elif k == ckUnaryOperator and ctx.firstTokenSpelling(cu) == "!":
    let kids = collectChildren(cu)
    if kids.len >= 1:
      let o = nullCondTarget(unwrap(kids[0]))
      if o.key.len > 0:
        s.condKey = o.key; s.condDisp = o.disp; s.condThenNonNull = false
  elif k == ckBinaryOperator:
    let op = ctx.binOperator(cu)
    if op == "==" or op == "!=":
      let kids = collectChildren(cu)
      if kids.len == 2:
        let l = nullCondTarget(unwrap(kids[0]))
        let r = nullCondTarget(unwrap(kids[1]))
        var v: tuple[key, disp: string]
        var ok = false
        if l.key.len > 0 and ctx.isNullLit(kids[1]): v = l; ok = true
        elif r.key.len > 0 and ctx.isNullLit(kids[0]): v = r; ok = true
        if ok:
          s.condKey = v.key; s.condDisp = v.disp
          s.condThenNonNull = (op == "!=")

proc collectNonNullFacts(ctx: Ctx, cond: CXCursor, s: Stmt, negated: bool) =
  ## Every pointer a condition proves NON-NULL, per branch, recursing `&&` / `||`. A compound
  ## guard cannot say which operand is null, so only the non-null side is recorded — and that
  ## side is all that is needed: C allocates several buffers and guards them together
  ## (`if ((a == NULL) || (b == NULL)) { cleanup; return; }`), after which both are non-null.
  ## Without these facts every later use of them was a possibly-null dereference (47 such
  ## claims in ImageMagick's draw.c, whose extend-the-path macro is exactly this shape).
  ## `negated` tracks whether we are under a `!`, which swaps the branches.
  let cu = unwrap(cond)
  let k = clang_getCursorKind(cu)
  proc add(key, disp: string, onThen: bool) =
    if key.len == 0: return
    if onThen != negated: s.nonNullThen.add (key, disp)
    else: s.nonNullElse.add (key, disp)
  let direct = nullCondTarget(cu)
  if direct.key.len > 0:
    add(direct.key, direct.disp, true)                  # `if (p)` / `if (b->f)` -> THEN
  elif k == ckUnaryOperator and ctx.firstTokenSpelling(cu) == "!":
    let kids = collectChildren(cu)
    if kids.len >= 1: ctx.collectNonNullFacts(kids[0], s, not negated)
  elif k == ckBinaryOperator:
    let op = ctx.binOperator(cu)
    let kids = collectChildren(cu)
    if op == "&&" or op == "||":
      # `A && B` proves both on THEN; `A || B` proves both negations on ELSE. Under a `!` the
      # roles swap, which `negated` already carries into the recursion.
      for kid in kids: ctx.collectNonNullFacts(kid, s, negated)
    elif (op == "==" or op == "!=") and kids.len == 2:
      let l = nullCondTarget(unwrap(kids[0]))
      let r = nullCondTarget(unwrap(kids[1]))
      var v: tuple[key, disp: string]
      var ok = false
      if l.key.len > 0 and ctx.isNullLit(kids[1]): v = l; ok = true
      elif r.key.len > 0 and ctx.isNullLit(kids[0]): v = r; ok = true
      if ok: add(v.key, v.disp, op == "!=")

proc parsePtrCmpCond(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## CONCURRENCY (v3 stage 3): recognise an address comparison of two pointer variables
  ## (`if (a < b)`) so the lock-balance pass knows a canonical ordering between them holds on each
  ## branch. This is what legalises locking two same-class instances: `if (a<b) {lock(a);lock(b);}
  ## else {lock(b);lock(a);}` acquires the lower-addressed lock first on both paths. Only a bare
  ## `var <rel> var` is recognised (the recognisable discipline); anything else leaves it unset.
  let cu = unwrap(cond)
  if clang_getCursorKind(cu) != ckBinaryOperator: return
  let op = ctx.binOperator(cu)
  if op notin ["<", ">", "<=", ">="]: return
  let kids = collectChildren(cu)
  if kids.len != 2: return
  let l = unwrap(kids[0])
  let r = unwrap(kids[1])
  if clang_getCursorKind(l) == ckDeclRefExpr and clang_getCursorKind(r) == ckDeclRefExpr:
    s.condPtrL = referencedUsr(l); s.condPtrR = referencedUsr(r); s.condPtrOp = op

proc trylockOf(ctx: Ctx, c: CXCursor): tuple[isTry: bool, key, disp: string] =
  ## If `c` is a recognised `trylock(&m)` call, the lock's identity (key/display); else isTry=false.
  let cu = unwrap(c)
  if clang_getCursorKind(cu) == ckCallExpr and spelling(cu) in lockTryAcquirers:
    let kids = collectChildren(cu)                 # kids[0] = callee ref, kids[1] = &lock
    if kids.len >= 2:
      let (k, d, _, _) = ctx.lockKeyOf(kids[1])
      if k.len > 0: return (true, k, d)
  (false, "", "")

proc isZeroLit(c: CXCursor): bool =
  let v = constIntValue(c)
  v.known and v.value == 0

proc parseTrylockCond(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## Recognise a `trylock` test so the engine knows the lock is HELD only on the SUCCESS branch
  ## (trylock returns 0 on success, nonzero on failure). Forms, with the branch that HOLDS:
  ##   `trylock(&m) == 0` / `!trylock(&m)`            -> success on THEN
  ##   `trylock(&m) != 0` / bare `if (trylock(&m))`   -> success on ELSE (nonzero = failure)
  ## Anything else leaves condLockKey empty (no acquire recognised).
  let cu = unwrap(cond)
  let bare = ctx.trylockOf(cu)                      # bare `if (trylock(&m))`: truthy = failure
  if bare.isTry:
    s.condLockKey = bare.key; s.condLockDisp = bare.disp; s.condLockOnThen = false
    return
  let k = clang_getCursorKind(cu)
  if k == ckUnaryOperator and ctx.firstTokenSpelling(cu) == "!":
    let kids = collectChildren(cu)
    if kids.len >= 1:
      let t = ctx.trylockOf(kids[0])               # `!trylock(&m)`: success on THEN
      if t.isTry:
        s.condLockKey = t.key; s.condLockDisp = t.disp; s.condLockOnThen = true
  elif k == ckBinaryOperator:
    let op = ctx.binOperator(cu)
    if op == "==" or op == "!=":
      let kids = collectChildren(cu)
      if kids.len == 2:
        var t = ctx.trylockOf(kids[0]); var lit = kids[1]
        if not t.isTry:
          t = ctx.trylockOf(kids[1]); lit = kids[0]
        if t.isTry and isZeroLit(lit):
          s.condLockKey = t.key; s.condLockDisp = t.disp
          s.condLockOnThen = (op == "==")          # == 0 success on THEN; != 0 on ELSE

proc subPlus(a, b: int, plus1: bool): tuple[ok: bool, v: int] =
  ## `a - b (+1 if plus1)`, REFUSING (ok=false) if it would overflow `int`. Bound
  ## offsets come from real C integer literals, so an extreme constant (INT64_MAX,
  ## 0x7fff…, common in real code) can overflow the offset arithmetic. Refusing then
  ## places NO bound — sound (undecidable → stays RED) — instead of crashing.
  if b < 0 and a > high(int) + b: return (false, 0)   # a - b overflows high
  if b > 0 and a < low(int) + b: return (false, 0)    # a - b underflows low
  var r = a - b
  if plus1:
    if r == high(int): return (false, 0)
    inc r
  (true, r)

proc boundWhenTrue(ctx: Ctx, op: string, lhs, rhs: CXCursor): tuple[has: bool, eff: BoundEffect] =
  ## SPATIAL: given a relational `lhs op rhs` is TRUE, the bound it places on its variable.
  ## UPPER bound (the variable on the SMALLER side): `v OP limit` with OP in {<,<=} or
  ## `limit OP v` with OP in {>,>=}, normalised to `value < limit` (const) / `value < sym +
  ## off` (symbolic). LOWER bound (the variable on the LARGER side, CONSTANT limit only):
  ## `v >= c` / `v > c` / `c <= v` / `c < v`, normalised to `value >= constLimit` — used to
  ## discharge the signed-index lower-bound requirement (`i >= 0`).
  if op notin ["<", "<=", ">", ">="]: return (false, BoundEffect())
  let ll = ctx.parseLinear(lhs)
  let rr = ctx.parseLinear(rhs)
  if not ll.ok or not rr.ok: return (false, BoundEffect())
  var varLin, limLin: tuple[ok: bool, key, disp: string, off: int]
  var varCur, limCur: CXCursor                           # cursors of the variable / limit sides
  var nonStrict: bool
  if (op == "<" or op == "<=") and ll.key.len > 0:
    varLin = ll; limLin = rr; nonStrict = (op == "<="); varCur = lhs; limCur = rhs
  elif (op == ">" or op == ">=") and rr.key.len > 0:
    varLin = rr; limLin = ll; nonStrict = (op == ">="); varCur = rhs; limCur = lhs
  else:
    # The variable is on the LARGER side -> a LOWER bound. Track it only for a CONSTANT
    # limit (`i >= 0` is the case that matters): `var + varOff >= limConst` -> `var >=
    # limConst - varOff`; `>` adds 1. `varKey OP constKey` is `v >`/`>=` c here.
    var vLin, cLin: tuple[ok: bool, key, disp: string, off: int]
    var strict: bool
    if (op == ">" or op == ">=") and ll.key.len > 0 and rr.key.len == 0:
      vLin = ll; cLin = rr; strict = (op == ">")          # v > / >= const
    elif (op == "<" or op == "<=") and rr.key.len > 0 and ll.key.len == 0:
      vLin = rr; cLin = ll; strict = (op == "<")          # const < / <= v
    else:
      return (false, BoundEffect())                       # symbolic lower bound: not tracked
    let (okL, lowLimit) = subPlus(cLin.off, vLin.off, strict)
    if not okL: return (false, BoundEffect())
    return (true, BoundEffect(key: vLin.key, isLower: true, constLimit: lowLimit))
  # `var + varOff <REL> lim + limOff`  ->  `var < lim + (limOff - varOff [+1 if <=])`
  let (okR, rawOff) = subPlus(limLin.off, varLin.off, nonStrict)
  if not okR: return (false, BoundEffect())
  # OVERFLOW-SAFETY (spatial soundness): the ℤ rewrite above is unsound where the guard's
  # OWN arithmetic misbehaves at runtime. Two hazards, marked and carried to the sink (which
  # knows the access offset and the limit's tracked lower bound) rather than refused here:
  #  (1) UNTRUSTED-variable positive offset `var + k`. Whether `var + k` overflows is an
  #      unverified property of an untrusted value, so it is NOT creditable — default-red.
  #      UNSIGNED: `var + k` WRAPS near the type max (`i = 0xFFFFFFFE`, `i + 4 == 2 <= size`
  #      passes yet `buf[i]` is ~4GB OOB), landing at a SMALL value the check catches — so the
  #      bound is still sound for an access at exactly `k`; the sink drops only a SMALLER
  #      offset. SIGNED (option B, `wrapVarStrict`): overflow is UB and `var` near INT_MAX
  #      wraps to INT_MIN — a large NEGATIVE that passes `< limit` yet is far OOB. No access
  #      offset is safe (the `j == gk` neighbour form is unsafe too), so the sink drops EVERY
  #      access. Signed is stricter than unsigned, not weaker.
  #  (2) LIMIT-side negative offset `sym - k`. UNSIGNED: `sym - k` UNDERFLOWS to a huge value
  #      when `sym < k` (fail-OPEN), making the bound vacuous — the sink requires the companion
  #      `sym >= k`. SIGNED needs no companion: `sym - k` goes NEGATIVE, so `var <= sym - k`
  #      is false and the branch is not taken (fail-CLOSED) — already safe.
  # The overflow-safe forms are `lim >= k && var <= lim - k` or `var < lim && lim - var >= k`.
  let varUnsigned = isUnsignedInteger(unwrap(varCur))
  let wrapVar = varLin.off > 0
  let wrapVarStrict = varLin.off > 0 and not varUnsigned
  let wrapLimNeed = (if limLin.key.len > 0 and limLin.off < 0 and
                        isUnsignedInteger(unwrap(limCur)): -limLin.off else: 0)
  if limLin.key.len == 0:                            # constant limit
    return (true, BoundEffect(key: varLin.key, isConst: true, constLimit: rawOff,
                              wrapVar: wrapVar, wrapGuardOff: varLin.off,
                              wrapVarStrict: wrapVarStrict))
  return (true, BoundEffect(key: varLin.key, isConst: false,
                            symKey: limLin.key, symDisp: limLin.disp, symOff: rawOff,
                            wrapVar: wrapVar, wrapGuardOff: varLin.off,
                            wrapVarStrict: wrapVarStrict, wrapLimNeed: wrapLimNeed))

proc negateRel(op: string): string =
  case op
  of "<": ">="
  of "<=": ">"
  of ">": "<="
  of ">=": "<"
  else: ""

proc neqBound(ctx: Ctx, lhs, rhs: CXCursor): tuple[has: bool, eff: BoundEffect] =
  ## SPATIAL: `value != const` (or `const != value`) — a DISEQUALITY that, combined with a
  ## known lower bound of exactly that constant, lifts it by 1 (`x != -1` ∧ `x >= -1` ⟹
  ## `x >= 0`). It asserts no bound on its own (the value could be anywhere but the constant),
  ## so it is sound: it only tightens an EXISTING declared lower bound at the analyzer.
  let ll = ctx.parseLinear(lhs)
  let rr = ctx.parseLinear(rhs)
  var vLin, cLin: tuple[ok: bool, key, disp: string, off: int]
  if ll.ok and ll.key.len > 0 and rr.ok and rr.key.len == 0: vLin = ll; cLin = rr
  elif rr.ok and rr.key.len > 0 and ll.ok and ll.key.len == 0: vLin = rr; cLin = ll
  else: return (false, BoundEffect())
  # `value + vOff != cConst`  ->  `value != cConst - vOff`
  let (ok, lim) = subPlus(cLin.off, vLin.off, false)
  if not ok: return (false, BoundEffect())
  # an UNSIGNED value `!= 0` is `>= 1` outright: its type already gives `>= 0`
  let vCur = (if vLin.key == ll.key and ll.key.len > 0: lhs else: rhs)
  if lim == 0 and vLin.off == 0 and isUnsignedInteger(unwrap(vCur)):
    return (true, BoundEffect(key: vLin.key, isLower: true, isConst: true, constLimit: 1))
  (true, BoundEffect(key: vLin.key, isNeq: true, constLimit: lim))

proc subHeadroomBound(ctx: Ctx, op: string, lhs, rhs: CXCursor): tuple[has: bool, eff: BoundEffect] =
  ## SPATIAL overflow-SAFE idiom: `(A - B) >= c` / `(A - B) > c` (or the const on the left),
  ## the parser "remaining bytes" check `end - p >= k`. It bounds the SUBTRAHEND `B` by the
  ## minuend `A`: `A - B >= c` ⟹ `B <= A - c` ⟹ `B < A + (1 - c)`. The arithmetic is on the
  ## TRUSTED limit `A`, so the untrusted `B` never wraps — the overflow-safe counterpart to the
  ## wrap-prone `B + c <REL> A`. The remaining hazard is that `A - B` UNDERFLOWS when `B > A`
  ## (unsigned): then it is huge and `>= c` passes with `B` unbounded. So an UNSIGNED `B` needs
  ## the companion `B <= A` (`p < end`), verified among the sibling conjuncts
  ## (`needsLtCompanion`); a SIGNED `B` fails CLOSED (`A - B` goes negative → `>= c` false →
  ## branch skipped), so it needs no companion. Recognises `A`, `B` as bare scalar terms.
  if op notin ["<", "<=", ">", ">="]: return (false, BoundEffect())
  proc asSub(cur: CXCursor): tuple[ok: bool, aKey, aDisp, bKey, bDisp: string, bUns: bool] =
    let u = unwrap(cur)
    if clang_getCursorKind(u) == ckBinaryOperator and ctx.binOperator(u) == "-":
      let kids = collectChildren(u)
      if kids.len == 2:
        let a = ctx.scalarTerm(unwrap(kids[0]))
        let b = ctx.scalarTerm(unwrap(kids[1]))
        if a.ok and b.ok:
          return (true, a.key, a.disp, b.key, b.disp, isUnsignedInteger(unwrap(kids[1])))
    (false, "", "", "", "", false)
  let lc = constIntValue(unwrap(lhs)); let rc = constIntValue(unwrap(rhs))
  var sub: tuple[ok: bool, aKey, aDisp, bKey, bDisp: string, bUns: bool]
  var c: int
  var rel: string
  if rc.known:                                     # `(A - B) op c`
    sub = asSub(lhs); c = int(rc.value); rel = op
  elif lc.known:                                   # `c op (A - B)`  ->  `(A - B) swap(op) c`
    sub = asSub(rhs); c = int(lc.value)
    rel = (case op
           of "<": ">"
           of "<=": ">="
           of ">": "<"
           of ">=": "<="
           else: "")
  else:
    return (false, BoundEffect())
  if not sub.ok or c < 1: return (false, BoundEffect())   # only positive headroom is useful
  var symOff: int
  if rel == ">=": symOff = 1 - c                   # B <= A - c  ->  B < A + (1 - c)
  elif rel == ">": symOff = -c                     # B <  A - c  ->  B < A + (-c)
  else: return (false, BoundEffect())              # `A - B <= c` lower-bounds B — not tracked
  return (true, BoundEffect(key: sub.bKey, isConst: false,
                            symKey: sub.aKey, symDisp: sub.aDisp, symOff: symOff,
                            needsLtCompanion: sub.bUns))

proc reconcileHeadroom(bounds: seq[BoundEffect]): seq[BoundEffect] =
  ## SPATIAL: resolve `sym - key >= k` two-variable bounds (`needsLtCompanion`) against their
  ## sibling conjuncts. A pending bound is credited only when another conjunct on the SAME
  ## branch establishes `key <= sym` (a symbolic upper bound of the same key by the same symbol
  ## with `symOff <= 1`, itself not pending) — otherwise `sym - key` may underflow and the bound
  ## is unsound, so it is dropped. Credited bounds are appended LAST so, under the analyzer's
  ## last-writer-wins per key, the tighter headroom bound wins regardless of source order.
  var credited: seq[BoundEffect]
  for b in bounds:
    if not b.needsLtCompanion: result.add b
  for b in bounds:
    if not b.needsLtCompanion: continue
    var found = false
    for c in result:                               # search the non-pending (normal) bounds
      if c.key == b.key and not c.isConst and not c.isLower and not c.isNeq and
         c.symKey.len > 0 and c.symKey == b.symKey and c.symOff <= 1 and c.onThen == b.onThen:
        found = true; break
    if found:
      var bb = b; bb.needsLtCompanion = false; credited.add bb
  result.add credited

proc addThenBound(ctx: Ctx, c: CXCursor, s: Stmt) =
  ## SPATIAL: add the THEN-branch upper bound(s) of a (sub)condition. Recurses through
  ## `&&` so every conjunct of `if (i >= 0 && i < n)` contributes; never adds an ELSE
  ## bound (the negation of one conjunct is not the if's else). A `!=` conjunct contributes
  ## its disequality lift (`s->cur != -1 && s->cur < 256`). The caller reconciles any
  ## `needsLtCompanion` (two-variable `end - p >= k`) bounds after all conjuncts are collected.
  let cu = unwrap(c)
  if clang_getCursorKind(cu) != ckBinaryOperator: return
  let op = ctx.binOperator(cu)
  let kids = collectChildren(cu)
  if op == "&&":
    for k in kids: ctx.addThenBound(k, s)
    return
  if kids.len != 2: return
  if op == "!=":
    let (has, eff) = ctx.neqBound(kids[0], kids[1])
    if has:
      var e = eff; e.onThen = true; s.condBounds.add e
    return
  let (hasT, effT) = ctx.boundWhenTrue(op, kids[0], kids[1])
  if hasT:
    var e = effT; e.onThen = true; s.condBounds.add e
  else:
    let (hasH, effH) = ctx.subHeadroomBound(op, kids[0], kids[1])   # `end - p >= k`
    if hasH:
      var e = effH; e.onThen = true; s.condBounds.add e

proc addElseBound(ctx: Ctx, c: CXCursor, s: Stmt) =
  ## SPATIAL: add the ELSE-branch bound(s) of a `||` disjunction. By De Morgan the
  ## disjunction is FALSE on the else only when every disjunct is false, so each
  ## disjunct's NEGATED when-true bound holds — `if (i < 0 || i >= n) return;` leaves
  ## `i < n` (and `i >= 0`, a lower bound we don't track) on the fall-through. Recurses
  ## through nested `||`; never adds a THEN bound (the disjunction's then is ambiguous).
  let cu = unwrap(c)
  if clang_getCursorKind(cu) != ckBinaryOperator: return
  let op = ctx.binOperator(cu)
  let kids = collectChildren(cu)
  if op == "||":
    for k in kids: ctx.addElseBound(k, s)
    return
  if kids.len != 2: return
  if op == "==":                          # false on the else: `value != c`
    let (has, eff) = ctx.neqBound(kids[0], kids[1])
    if has:
      var e = eff; e.onThen = false; s.condBounds.add e
    return
  let nop = negateRel(op)
  if nop.len == 0: return
  let (has, eff) = ctx.boundWhenTrue(nop, kids[0], kids[1])
  if has:
    var e = eff; e.onThen = false; s.condBounds.add e

proc fillBounds(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## SPATIAL: collect the relational bounds a condition places on a value, per branch.
  ## A `&&` conjunction contributes only THEN bounds (one per conjunct); a `||`
  ## disjunction contributes only ELSE bounds (the negation of each disjunct — so the
  ## reject-guard `if (i < 0 || i >= n) return;` validates the fall-through). A single
  ## relational contributes its THEN bound AND the negated ELSE bound (so `if (x >= N)
  ## return;` validates x on the fall-through). Recognises `v OP lim`, `lim OP v`, and a
  ## `±k` offset on either side; unrecognised shapes add no effect (sound: stays RED).
  let cu = unwrap(cond)
  if clang_getCursorKind(cu) != ckBinaryOperator: return
  let op = ctx.binOperator(cu)
  let kids = collectChildren(cu)
  if op == "&&":
    ctx.addThenBound(cu, s)
    s.condBounds = reconcileHeadroom(s.condBounds)   # credit `end - p >= k` if `p < end` present
    return
  if op == "||":
    ctx.addElseBound(cu, s)
    return
  if kids.len != 2: return
  if op == "!=":                          # `if (x != c)`: lift a known lower bound on the THEN
    let (has, eff) = ctx.neqBound(kids[0], kids[1])
    if has:
      var e = eff; e.onThen = true; s.condBounds.add e
    return
  if op == "==":                          # `if (x == c) return;`: `x != c` on the fall-through
    let (has, eff) = ctx.neqBound(kids[0], kids[1])
    if has:
      var e = eff; e.onThen = false; s.condBounds.add e
    return
  let (hasT, effT) = ctx.boundWhenTrue(op, kids[0], kids[1])
  if hasT:
    var e = effT; e.onThen = true; s.condBounds.add e
  let nop = negateRel(op)
  if nop.len > 0:
    let (hasE, effE) = ctx.boundWhenTrue(nop, kids[0], kids[1])
    if hasE:
      var e = effE; e.onThen = false; s.condBounds.add e

proc fillTagFacts(ctx: Ctx, cond: CXCursor, s: Stmt) =
  ## TYPE-CONFUSION: collect each `field == const` equality a condition proves on its THEN
  ## branch (a discriminant guard `if (n->tag == 0)`). A `&&` contributes each conjunct. The
  ## type-confusion pass uses these to know a `@variant` member is the active one.
  let cu = unwrap(cond)
  if clang_getCursorKind(cu) != ckBinaryOperator: return
  let op = ctx.binOperator(cu)
  let kids = collectChildren(cu)
  if op == "&&":
    for k in kids: ctx.fillTagFacts(k, s)
    return
  if op == "==" and kids.len == 2:
    let l = unwrap(kids[0]); let r = unwrap(kids[1])
    let lc = constIntValue(l); let rc = constIntValue(r)
    var memberC: CXCursor
    var val = 0
    var ok = false
    if clang_getCursorKind(l) == ckMemberRefExpr and rc.known: memberC = l; val = int(rc.value); ok = true
    elif clang_getCursorKind(r) == ckMemberRefExpr and lc.known: memberC = r; val = int(lc.value); ok = true
    if ok:
      let (k, _) = deepMemberKey(memberC)
      if k.len > 0: s.tagFacts.add (k, val, true)

proc lowerScalarAssign(ctx: Ctx, name, key: string, rhs: CXCursor, line: int,
                       outp: var seq[Stmt], lhsSigned = false) =
  ## SPATIAL: classify a scalar-integer assignment / initializer RHS into a
  ## validated-state event so the bounds pass can follow values through locals:
  ##   * a compile-time constant, or `x % n` / `x & mask`  -> VALIDATED (bounded)
  ##   * `term - k` (k >= 1 const) into a SIGNED target     -> VALIDATED `value < term`
  ##   * a copy of another scalar `m`                       -> inherit m's state
  ##   * anything else (a parameter, a call return, a deref / field read, or other
  ##     arithmetic)                                         -> TAINTED (unvalidated)
  let v = unwrap(rhs)
  let cv = constIntValue(v)
  if cv.known:                                   # value == c  ->  c <= value < c+1
    let c = int(cv.value)
    if c != high(int):                           # skip the (unrepresentable) c+1 upper bound at
      outp.add emit(ikValidate, line, a = name, aKey = key, off = c + 1)  # INT64_MAX — trivial anyway
    outp.add emit(ikLowBound, line, a = name, aKey = key, off = c); return
  let vk = clang_getCursorKind(v)
  if vk == ckBinaryOperator and ctx.binOperator(v) in ["%", "&"]:
    let kids = collectChildren(v)
    let m = (if kids.len == 2: constIntValue(unwrap(kids[1])) else: (known: false, value: 0'i64))
    if m.known:                                  # x % m < m ;  x & mask <= mask < mask+1
      let isMod = ctx.binOperator(v) == "%"
      let mv = int(m.value)
      if isMod:
        outp.add emit(ikValidate, line, a = name, aKey = key, off = mv)
      else:
        if mv != high(int):                      # skip the unrepresentable mask+1 (trivial upper)
          outp.add emit(ikValidate, line, a = name, aKey = key, off = mv + 1)
        # `x & mask` (mask >= 0) is non-negative even for negative x; `x % m` can be negative
        # for a signed x, so only the mask form supplies a lower bound.
        outp.add emit(ikLowBound, line, a = name, aKey = key, off = 0)
      return
    # SYMBOLIC mask `x & mask` where `mask` is an UNSIGNED variable / field (the power-of-two
    # ring-buffer idiom `i & buffer_mask`). ANDing only clears bits, so for a non-negative mask
    # `0 <= x & mask <= mask`, i.e. `result < mask + 1` AND `result >= 0`. The mask IS the
    # runtime bounds check, so recognising it is consistent with the existing `& const` / `% const`
    # validation (koichiro confirms a present check; it never proves one unnecessary). A runtime `%`
    # is NOT bounded this way (left tainted). The named operand must be unsigned (>= 0).
    if ctx.binOperator(v) == "&" and kids.len == 2:
      for mi in [1, 0]:                          # prefer the right operand (the usual `x & mask`)
        let mt = ctx.scalarTerm(unwrap(kids[mi]))
        if mt.ok and isUnsignedInteger(unwrap(kids[mi])):
          outp.add emit(ikValidate, line, a = name, aKey = key,
                        b = mt.disp, bKey = mt.key, off = 1)   # result < mask + 1
          outp.add emit(ikLowBound, line, a = name, aKey = key, off = 0)
          return
    outp.add emit(ikTaint, line, a = name, aKey = key); return   # non-const modulus / unbounded mask
  if vk == ckDeclRefExpr:
    outp.add emit(ikValueCopy, line, a = name, b = spelling(v),
                  aKey = key, bKey = referencedUsr(v)); return
  # `value = term - k` (k >= 1) into a SIGNED target establishes the SYMBOLIC upper bound
  # `value < term + (off + 1)` (off <= -1): value = term + off <= term - 1 < term. Sound for
  # a signed target — even if `term - k` underflows an unsigned `term` to a negative, the
  # signed value is still mathematically < term (the loop/guard supplies the lower bound,
  # the same deferred concern as every signed index). An UNSIGNED target could wrap to a
  # huge value, so it is NOT derived here (left tainted — no false green). This is the
  # reverse-loop idiom `i = toknext - 1` and the `toksuper = toknext - 1` cursor step.
  block:                                         # `v = v ± k`: a step, like `v += k`
    let lin = ctx.parseLinear(v)
    if lin.ok and lin.key.len > 0 and lin.key == key and abs(lin.off) < int(high(int32)):
      outp.add emit(ikScalarStep, line, a = name, aKey = key, off = lin.off,
                    cKey = (if lhsSigned: "" else: "u")); return
  if lhsSigned:
    let lin = ctx.parseLinear(v)
    if lin.ok and lin.key.len > 0 and lin.off <= -1:
      outp.add emit(ikValidate, line, a = name, aKey = key,
                    b = lin.disp, bKey = lin.key, off = lin.off + 1); return
  outp.add emit(ikTaint, line, a = name, aKey = key)

proc scanGuarded(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## CONCURRENCY: what the lock check needs of the expression `c`, see scanLockUse. Deduped per
  ## statement.
  var seen = initHashSet[string]()
  var post: seq[Stmt]
  ctx.scanLockUse(c, outp, post, seen, amRead, false, true, false, false)
  outp.add post

proc unplacedLockUses(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## The accesses in a function body that the lowering gave to the lock check at no point of the
  ## flow. Which locks are held there is unknown, so they are reported rather than dropped.
  let at = startOffset(c)
  for (first, last) in ctx.deadRanges:
    if at >= first and at < last: return
  if clang_getCursorKind(c) == ckSizeOfExpr: return
  if clang_getCursorKind(c) in [ckMemberRefExpr, ckDeclRefExpr] and
     seenKey(c) notin ctx.lockSeen[]:
    let u = ctx.fieldUse(c)
    case u.use
    of fuGuarded:
      outp.add emit(ikGuardedAccess, startLine(c), a = u.disp, aKey = u.key, b = u.lockDisp)
    of fuUndeclared:
      outp.add emit(ikSharedUndeclared, startLine(c), a = u.disp, aKey = u.key, b = u.lockDisp,
                    bKey = u.typeKey, cKey = u.base)
    of fuVariable, fuConfined, fuConfinedVar, fuSetOnce, fuNone: discard
  for ch in collectChildren(c): ctx.unplacedLockUses(ch, outp)

proc addrTakenWritten(ctx: Ctx, line: int, outp: var seq[Stmt]) =
  ## A call or a store through a pointer: each uninitialised local whose address was taken may be
  ## written by it, so from here it counts as assigned.
  for key, name in ctx.initAddrTaken[]:
    outp.add emit(ikInitWrite, line, a = name, aKey = key)
  ctx.initAddrTaken[].clear()

proc scanInitEffects(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## INIT (definite-assignment): emit ikInitRead for a READ of a declared-uninit local and
  ## ikInitWrite where one becomes assigned. Reads are emitted in evaluation order BEFORE the
  ## write of an assignment (`v = rhs` reads rhs, then assigns v). Taking `&v` assigns nothing
  ## by itself: from there a call (which may write through the pointer) or a store through a
  ## pointer counts as assigning `v`, and a read before either is still a read of an
  ## uninitialised `v`. A compound `v += …` / `v++` reads then writes.
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  case k
  of ckDeclRefExpr:
    let key = referencedUsr(c)
    if key in ctx.uninitLocals:
      outp.add emit(ikInitRead, startLine(c), a = spelling(c), aKey = key)
  of ckUnaryOperator:
    if ctx.firstTokenSpelling(c) == "&" and kids.len >= 1:
      let o = unwrap(kids[0])                    # `&v`: may be written through from here on
      if clang_getCursorKind(o) == ckDeclRefExpr and referencedUsr(o) in ctx.uninitLocals:
        ctx.initAddrTaken[][referencedUsr(o)] = spelling(o)
        return
    let d = ctx.incDecDelta(c)
    if d != 0 and kids.len >= 1:                 # `v++`/`--v`: a read then a write
      let o = unwrap(kids[0])
      if clang_getCursorKind(o) == ckDeclRefExpr and referencedUsr(o) in ctx.uninitLocals:
        let key = referencedUsr(o)
        outp.add emit(ikInitRead, startLine(c), a = spelling(o), aKey = key)
        outp.add emit(ikInitWrite, startLine(c), a = spelling(o), aKey = key)
        return
    for ch in kids: ctx.scanInitEffects(ch, outp)
  of ckSizeOfExpr: discard                       # `sizeof v` does not evaluate (read) `v`
  of ckCallExpr:                                 # the arguments are read, then the callee may
    for ch in kids: ctx.scanInitEffects(ch, outp) # write what an address was taken of
    ctx.addrTakenWritten(startLine(c), outp)
  of ckBinaryOperator:
    if ctx.binOperator(c) == "=" and kids.len == 2:
      ctx.scanInitEffects(kids[1], outp)         # RHS reads first
      let lhs = unwrap(kids[0])
      if clang_getCursorKind(lhs) == ckDeclRefExpr and referencedUsr(lhs) in ctx.uninitLocals:
        outp.add emit(ikInitWrite, startLine(c), a = spelling(lhs), aKey = referencedUsr(lhs))
      else:
        ctx.scanInitEffects(kids[0], outp)       # `arr[i]=` / `*p=` / `s->f=` have their own reads
        if clang_getCursorKind(lhs) != ckDeclRefExpr:
          ctx.addrTakenWritten(startLine(c), outp)   # a store through a pointer may reach one
    else:
      for ch in kids: ctx.scanInitEffects(ch, outp)
  of ckCompoundAssign:
    if kids.len == 2:
      ctx.scanInitEffects(kids[1], outp)
      let lhs = unwrap(kids[0])
      if clang_getCursorKind(lhs) == ckDeclRefExpr and referencedUsr(lhs) in ctx.uninitLocals:
        let key = referencedUsr(lhs)             # `v += …`: read then write
        outp.add emit(ikInitRead, startLine(c), a = spelling(lhs), aKey = key)
        outp.add emit(ikInitWrite, startLine(c), a = spelling(lhs), aKey = key)
      else:
        ctx.scanInitEffects(kids[0], outp)
    else:
      for ch in kids: ctx.scanInitEffects(ch, outp)
  else:
    for ch in kids: ctx.scanInitEffects(ch, outp)

proc scanInit(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## INIT: emit definite-assignment effects for a statement. No-op (zero cost) until the
  ## function has declared an uninitialised local.
  if ctx.uninitLocals.len == 0: return
  ctx.scanInitEffects(c, outp)

proc scanVariantAccess(ctx: Ctx, c: CXCursor, outp: var seq[Stmt], seen: var HashSet[string]) =
  ## TYPE-CONFUSION: emit ikVariantAccess for each read/write of a `@variant` union member in an
  ## expression subtree, so the pass requires its discriminant proven. Deduped per statement.
  if clang_getCursorKind(c) == ckMemberRefExpr:
    let (k, d) = deepMemberKey(c)
    if k.len > 0 and k in ctx.curVariants and k notin seen:
      seen.incl k
      let v = ctx.curVariants[k]
      outp.add emit(ikVariantAccess, startLine(c), a = d, aKey = k,
                    b = v.tagDisp, bKey = v.tagKey, off = v.value)
  for ch in collectChildren(c): ctx.scanVariantAccess(ch, outp, seen)

proc scanVariant(ctx: Ctx, c: CXCursor, outp: var seq[Stmt]) =
  ## TYPE-CONFUSION: emit variant-access sinks for a statement. No-op until the function
  ## declares a `@variant`.
  if ctx.curVariants.len == 0: return
  var seen = initHashSet[string]()
  ctx.scanVariantAccess(c, outp, seen)

proc ownerTypeName(ctx: Ctx, c: CXCursor): tuple[name, raw: string] =
  ## The owner class a declaration's type names: the type as WRITTEN, or — when that is
  ## `auto` or an alias — its canonical form (`auto up = std::make_unique<int>(1)` is a
  ## unique_ptr; a typedef of an `@raii` class is that class). `raw` is the spelling of the
  ## form that matched, keeping the reference decorations for the parameter-ownership rule.
  let t = clang_getCursorType(c)
  let spelled = $clang_getTypeSpelling(t)
  if usr(c) in ctx.moveCandidates: return (movedValueType, spelled)
  let n1 = raiiBaseName(spelled)
  if n1 in ctx.raiiTypes or n1 in ctx.structOwnerFields: return (n1, spelled)
  let canon = $clang_getTypeSpelling(clang_getCanonicalType(t))
  let n2 = raiiBaseName(canon)
  if n2 in ctx.raiiTypes or n2 in ctx.structOwnerFields: return (n2, canon)
  (n1, spelled)

proc leavesLoop(c: CXCursor): bool =
  if clang_getCursorKind(c) in [ckBreakStmt, ckContinueStmt, ckReturnStmt, ckGotoStmt]: return true
  for ch in collectChildren(c):
    if leavesLoop(ch): return true

proc wholeLoop(ctx: Ctx, c: CXCursor, kids: seq[CXCursor], bodyCur: CXCursor, hasBody: bool):
    tuple[index, text: string] =
  ## A `for` that counts through a fixed range: its index, and its header as a text two loops over
  ## the same range share. Nothing else in the header may change during the function.
  if kids.len < 4 or not hasBody or leavesLoop(bodyCur): return
  let init = unwrap(kids[0])
  var index, from0: string
  if clang_getCursorKind(init) == ckDeclStmt:
    let ds = collectChildren(init)
    if ds.len != 1: return
    let vs = collectChildren(ds[0])
    if vs.len == 0: return
    index = usr(ds[0])
    let v = constIntValue(unwrap(vs[^1]))
    if not v.known: return
    from0 = $v.value
  elif clang_getCursorKind(init) == ckBinaryOperator and ctx.binOperator(init) == "=":
    let ik = collectChildren(init)
    if ik.len != 2 or clang_getCursorKind(unwrap(ik[0])) != ckDeclRefExpr: return
    index = referencedUsr(unwrap(ik[0]))
    let v = constIntValue(unwrap(ik[1]))
    if not v.known: return
    from0 = $v.value
  else: return
  let test = unwrap(kids[1])
  if clang_getCursorKind(test) != ckBinaryOperator or ctx.binOperator(test) notin ["<", "<=", "!="]:
    return
  let tk = collectChildren(test)
  if tk.len != 2 or clang_getCursorKind(unwrap(tk[0])) != ckDeclRefExpr or
     referencedUsr(unwrap(tk[0])) != index: return
  let limit = unwrap(tk[1])
  let lv = constIntValue(limit)
  var to: string
  if lv.known: to = $lv.value
  elif clang_getCursorKind(limit) == ckDeclRefExpr and referencedUsr(limit) in ctx.stableScalars:
    to = referencedUsr(limit)
  else: return
  let step = unwrap(kids[2])
  if clang_getCursorKind(step) != ckUnaryOperator or ctx.incDecDelta(step) != 1 or
     referencedUsr(unwrap(collectChildren(step)[0])) != index: return
  proc assigned(x: CXCursor): bool =                       # the body leaves the index alone
    let xk = collectChildren(x)
    case clang_getCursorKind(x)
    of ckCompoundAssign, ckUnaryOperator, ckBinaryOperator:
      let op = (if clang_getCursorKind(x) == ckBinaryOperator: ctx.binOperator(x) else: "")
      if xk.len > 0 and clang_getCursorKind(unwrap(xk[0])) == ckDeclRefExpr and
         referencedUsr(unwrap(xk[0])) == index and
         (clang_getCursorKind(x) == ckCompoundAssign or op == "=" or ctx.incDecDelta(x) != 0 or
          ctx.firstTokenSpelling(x) == "&"): return true
    else: discard
    for y in xk:
      if assigned(y): return true
  if assigned(bodyCur): return
  (index, from0 & ctx.binOperator(test) & to & "\x04")

proc joinedHandles(ctx: Ctx, body: CXCursor, head: tuple[index, text: string]): seq[string] =
  ## The handle arrays every element of which the loop joins: a join among the statements it runs
  ## each time.
  let stmts = (if clang_getCursorKind(body) == ckCompoundStmt: collectChildren(body) else: @[body])
  for st in stmts:
    let u = unwrap(st)
    if clang_getCursorKind(u) == ckCallExpr and spelling(u) in ["pthread_join", "thrd_join"]:
      let k = collectChildren(u)
      if k.len < 2: continue
      let x = unwrap(k[1])
      if clang_getCursorKind(x) == ckArraySubscriptExpr:
        let xk = collectChildren(x)
        if xk.len == 2 and clang_getCursorKind(unwrap(xk[1])) == ckDeclRefExpr and
           referencedUsr(unwrap(xk[1])) == head.index:
          let b = ctx.lockPath(xk[0])
          if b.key.len > 0: result.add b.key & "[" & head.text & "]"

proc isLoopTest(c: CXCursor): bool =
  ## Is this header expression of a `for` its test? The increment has the same form as a child,
  ## so an assignment or a step is taken for the increment.
  let u = unwrap(c)
  case clang_getCursorKind(u)
  of ckCompoundAssign, ckUnaryOperator, ckCallExpr: false
  else: true

proc handsOut(ctx: Ctx, lhs: CXCursor): bool =
  ## Is `lhs` the pointee of a `@owns(*p)` out-parameter, the declared hand-out to the caller?
  if clang_getCursorKind(lhs) != ckUnaryOperator or ctx.firstTokenSpelling(lhs) != "*": return
  let kids = collectChildren(lhs)
  kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr and
    ctx.ownsOutParams.getOrDefault(referencedUsr(unwrap(kids[0])), "-") == "*"

proc allocatedResource(ctx: Ctx, rhs: CXCursor, owner: string, line: int):
    tuple[allocates: bool, res: string] =
  ## Does `rhs` allocate, and which declared resource is it when `owner` receives it?
  let rk = clang_getCursorKind(rhs)
  if rk == ckCallExpr and spelling(rhs) in ctx.customAllocRes:
    return (true, ctx.customAllocRes[spelling(rhs)])
  if rk == ckCXXNewExpr or (rk == ckCallExpr and spelling(rhs) in allocators):
    return (true, ctx.resourceFor(owner, line))

proc lowerSlotAlloc(ctx: var Ctx, lhs, rhs: CXCursor, line: int, outp: var seq[Stmt]):
    tuple[key, disp: string] =
  ## `*out = malloc(n)`, `a[i] = malloc(n)`, `x.in.f = malloc(n)`: an allocation stored where no
  ## tracked path leads, lowered as if it went through a variable first (`t = malloc(n);`).
  ## Empty when `rhs` allocates nothing.
  let toks = ctx.cursorTokens(lhs)
  var owner = ""
  for t in toks:                       # the name an `@mem … { owner: … }` would give it
    if t.len > 0 and t[0] in {'a'..'z', 'A'..'Z', '_'}:
      owner = t
      if clang_getCursorKind(lhs) == ckArraySubscriptExpr: break
  let al = ctx.allocatedResource(rhs, owner, line)
  if not al.allocates: return
  result = ("slot:" & $startOffset(rhs), toks.join(""))
  outp.add emit(ikAlloc, line, a = result.disp, b = al.res, aKey = result.key)

proc lowerInitList(ctx: var Ctx, d, init: CXCursor, outp: var seq[Stmt]) =
  ## `struct S s = { make(), p };` / `T *a[2] = { make(), p };`: each member the list names is
  ## initialized as `s.f = value` would assign it — an allocation belongs to the variable's
  ## member, a followed pointer moves into it. Nested lists hold members no path names.
  if clang_getCursorKind(init) != ckInitListExpr: return
  let base = usr(d)
  let isLocal = hasAutomaticStorage(d)
  var names: seq[string]                         # the members, in order; an array's by index
  let t = clang_getCanonicalType(clang_getCursorType(d))
  let isArray = isArrayType(d)
  if not isArray:
    let rec = clang_getTypeDeclaration(t)
    if clang_getCursorKind(rec) notin [ckStructDecl, ckClassDecl]: return   # a union: one member
    for m in collectChildren(rec):
      if clang_getCursorKind(m) == ckFieldDecl: names.add spelling(m)
  var pos = 0
  for item in collectChildren(init):
    var value = item
    var member = ""
    let parts = collectChildren(item)
    if clang_getCursorKind(item) == ckUnexposedExpr and parts.len >= 2:   # a designator
      if clang_getCursorKind(parts[0]) == ckMemberRef:
        member = spelling(parts[0])
        let at = names.find(member)
        if at < 0: return
        pos = at
      elif isArray:
        let ix = constIntValue(unwrap(parts[0]))
        if not ix.known: return
        pos = int(ix.value)
      else: return
      value = parts[^1]
    if isArray: member = "[" & $pos & "]"
    elif member.len == 0:
      if pos >= names.len: return
      member = names[pos]
    inc pos
    let rhs = unwrap(value)
    let rk = clang_getCursorKind(rhs)
    let key = base & "::" & member
    let disp = spelling(d) & (if isArray: member else: "->" & member)
    let line = startLine(value)
    if rk == ckCXXNewExpr or (rk == ckCallExpr and
       (spelling(rhs) in allocators or spelling(rhs) in ctx.customAllocRes)):
      outp.add emit(ikFieldAlloc, line, a = disp,
                    b = (if rk == ckCallExpr and spelling(rhs) in ctx.customAllocRes:
                           ctx.customAllocRes[spelling(rhs)]
                         else: ctx.resourceFor(member, line)),
                    aKey = key, cKey = base, off = (if isLocal: 1 else: 0))
    elif rk == ckDeclRefExpr and ctx.tracked.getOrDefault(referencedUsr(rhs), false):
      outp.add emit(ikFieldStore, line, a = spelling(rhs), aKey = referencedUsr(rhs), b = disp,
                    bKey = key, cKey = base, off = (if isLocal: 1 else: 0))
      ctx.declaredMove(rhs, disp, key, line, outp)
    else: continue
    ctx.tracked[key] = true
    if isLocal: ctx.fieldBaseVars.incl base

proc rcCountedExpr(ctx: Ctx, e: CXCursor): string      # cfront_counts.nim

proc ownedReturn(ctx: var Ctx, value: CXCursor, line: int, outp: var seq[Stmt], outParam = "") =
  ## What an `@owns` function hands back, for the engine to hold against the contract: a variable
  ## or member it follows, something it can judge by itself (a string literal, static storage), or
  ## something whose owner is not known. An allocation, the result of another `@owns` function and
  ## null are what the contract asks for. `outParam` names the out-parameter (`*out`) the value is
  ## handed out through, for a function declared `@owns(*out)`.
  let r = givesBack(value)
  let k = clang_getCursorKind(r)
  let text = ctx.cursorTokens(r).join("")
  template say(how: int, what: string) =
    outp.add emit(ikOwnedReturn, line, b = what, off = how, cKey = outParam)
  # the shares of a counted object are checked, and a pointer into a local is DANGLING_RETURN
  if ctx.rcCountedExpr(r).len > 0 or ctx.pointsIntoLocal(r).yes:
    say(3, "")
    return
  case k
  of ckCXXNewExpr: return
  of ckStringLiteral: say(1, "a string literal, which nobody can release")
  of ckConditionalOperator:
    let parts = collectChildren(r)
    if parts.len == 3:
      ctx.ownedReturn(parts[1], line, outp, outParam)
      ctx.ownedReturn(parts[2], line, outp, outParam)
    else: say(2, "'" & text & "'")
  of ckCallExpr:
    let callee = spelling(r)
    let decl = clang_getCursorReferenced(r)
    let qualified = (if clang_Cursor_isNull(decl) == 0: qualName(decl) else: "")
    if callee in allocators or callee in ctx.customAllocRes or callee in ctx.customRealloc or
       callee in ctx.freeReturnsNull or callee in ctx.arenaCreate: return
    for name in [qualified, callee]:
      if name.len > 0 and ctx.returnContracts.hasKey(name):
        if ctx.returnContracts[name].kind == rcOwned: return
        say(1, "an object of an arena, which is released with it")
        return
    if callee in ctx.arenaAlloc:
      say(1, "an object of an arena, which is released with it")
      return
    if clang_Cursor_isNull(decl) == 0 and "@N@std@" in usr(decl):
      if callee == "release": return               # a smart pointer gives its object up
      if callee == "get":
        say(1, "what a smart pointer holds, which the smart pointer releases")
        return
    say(2, "it is the result of '" & callee & "', which declares nothing about it. Declare `@owns` " &
           "on '" & callee & "' if its caller has to release it")
  of ckDeclRefExpr, ckMemberRefExpr, ckArraySubscriptExpr:
    let target = clang_getCursorReferenced(r)
    if k != ckArraySubscriptExpr and isArrayType(target):
      say(1, "'" & text & "', an array that is part of static storage or of another object")
      return
    let key = (if k == ckDeclRefExpr: referencedUsr(r) else: fieldPath(r).key)
    if key.len > 0 and ctx.tracked.getOrDefault(key, false):
      outp.add emit(ikOwnedReturn, line, cKey = outParam, a = (if k == ckDeclRefExpr: spelling(r) else: fieldPath(r).disp),
                    aKey = key)
    elif k == ckDeclRefExpr and not hasAutomaticStorage(target) and
         clang_getCursorKind(target) == ckVarDecl:
      say(2, "'" & text & "' outlives the call and still holds it")
    elif k == ckDeclRefExpr and clang_getCursorKind(target) == ckParmDecl:
      say(2, "'" & text & "' is a parameter about which nothing is declared. `@frees` on it says " &
             "that the function takes it over")
    else:
      say(2, "nothing here says where '" & text & "' comes from. If it is the result of a " &
             "function, declare that function `@owns`")
  of ckUnaryOperator:
    if ctx.firstTokenSpelling(r) == "&":
      let parts = collectChildren(r)
      let inner = (if parts.len == 1: unwrap(parts[0]) else: r)
      # the address of the first member stands for the whole block (see the return itself)
      if clang_getCursorKind(inner) == ckMemberRefExpr:
        let base = collectChildren(inner)
        if base.len >= 1 and clang_getCursorKind(unwrap(base[0])) == ckDeclRefExpr and
           ctx.tracked.getOrDefault(referencedUsr(unwrap(base[0])), false):
          outp.add emit(ikOwnedReturn, line, cKey = outParam, a = spelling(unwrap(base[0])),
                        aKey = referencedUsr(unwrap(base[0])))
          return
        say(2, "'" & text & "' is a part of another object")
      else: say(1, "'" & text & "', the address of static storage")
    else: say(2, "nothing here says who owns '" & text & "'")
  else:
    let zero = constIntValue(r)
    if (zero.known and zero.value == 0) or text in ["NULL", "nullptr", "0"]: return
    # a step from a pointer this function follows lies inside its block
    let parts = collectChildren(r)
    if k == ckBinaryOperator and parts.len == 2:
      for p in parts:
        let b = unwrap(p)
        if clang_getCursorKind(b) == ckDeclRefExpr and
           ctx.tracked.getOrDefault(referencedUsr(b), false):
          say(1, "'" & text & "', which points into the middle of a block that has to be " &
                 "released from its start")
          return
    say(2, "nothing here says who owns '" & text & "'")

proc outParamStored(ctx: var Ctx, lhs, rhs: CXCursor, line: int, outp: var seq[Stmt]) =
  ## A store into a `@owns(*p)` out-parameter's pointee, or into a `@owns(p)` reference parameter:
  ## what is stored is held to the contract like what an `@owns` function returns.
  var key, disp: string
  if clang_getCursorKind(lhs) == ckDeclRefExpr and
     ctx.ownsOutParams.getOrDefault(referencedUsr(lhs), "-") == "":
    key = referencedUsr(lhs)
    disp = spelling(lhs)
  elif ctx.handsOut(lhs):
    let inner = unwrap(collectChildren(lhs)[0])
    key = referencedUsr(inner)
    disp = "*" & spelling(inner)
  else: return
  ctx.outStored.incl key
  ctx.ownedReturn(rhs, line, outp, disp)

proc outParamsHandedOut(ctx: var Ctx, body: CXCursor, line: int,
                        params: seq[tuple[name, key: string]], outp: var seq[Stmt]) =
  ## A `@owns(*p)` out-parameter that the body never stores into, and never passes to a function
  ## declared to store into it, hands nothing out: the caller is told to release what it holds.
  type Look = tuple[ctx: ptr Ctx, key: string, passed: bool, to: string]
  proc visit(c, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let w = cast[ptr Look](client)
    if clang_getCursorKind(c) == ckCallExpr:
      let callee = spelling(c)
      for i in 0 ..< int(clang_Cursor_getNumArguments(c)):
        let a = unwrap(clang_Cursor_getArgument(c, cuint(i)))
        if clang_getCursorKind(a) == ckDeclRefExpr and referencedUsr(a) == w.key:
          var declared = false
          for (idx, _) in w.ctx[].ownsOut.getOrDefault(callee, @[]):
            if idx == i: declared = true
          if declared: w.passed = true
          elif w.to.len == 0: w.to = callee
    cvrRecurse
  for key, acc in ctx.ownsOutParams:
    if key in ctx.outStored: continue
    var w: Look = (ctx: addr ctx, key: key, passed: false, to: "")
    discard clang_visitChildren(body, visit, addr w)
    if w.passed: continue
    var disp = key
    for p in params:
      if p.key == key: disp = (if acc == "*": "*" & p.name else: p.name)
    if w.to.len > 0:
      outp.add emit(ikOwnedReturn, line, cKey = disp, off = 2,
                    b = "it is passed to '" & w.to & "', which declares nothing about storing into it")
    else:
      outp.add emit(ikOwnedReturn, line, cKey = disp, off = 1,
                    b = "nothing (no path of the function stores into it)")

proc placeInitLists(ctx: var Ctx, init: CXCursor, holder: string) =
  ## The braces in the initialiser of `holder` whose values become its members.
  let u = unwrap(init)
  if clang_getCursorKind(u) != ckInitListExpr: return
  ctx.initListOf[startOffset(u)] = holder
  for ch in collectChildren(u): ctx.placeInitLists(ch, holder)

type OwnerDeref = tuple[key, disp: string, line: int, unordered: bool]

proc ownerDerefs(ctx: Ctx, c: CXCursor, acc: var seq[OwnerDeref]) =
  ## Every followed owner an expression dereferences (`*up`, `up->f`, `up[i]`), wherever in it
  ## that is: under an assignment, in an argument, in an initialiser. `unordered` — the owner is
  ## also moved into a parameter of the same call, `f(up->n, std::move(up))`: the arguments of a
  ## call are evaluated in no given order, so the move may come first. (A parameter that is a
  ## reference takes nothing until the call runs, and a braced list goes from left to right.)
  let k = clang_getCursorKind(c)
  if k == ckLambdaExpr: return
  let kids = collectChildren(c)
  if k != ckCallExpr:
    for ch in kids: ctx.ownerDerefs(ch, acc)
    return
  if spelling(c) in ["operator*", "operator->", "operator[]"]:
    for ch in kids:
      let o = ownerRef(ch)
      if o.has and ctx.tracked.getOrDefault(o.key, false):
        acc.add (o.key, o.disp, startLine(c), false)
        break
  var moved: seq[tuple[at: int, key: string]]
  var found: seq[tuple[at, first, last: int]]
  for i, ch in kids:
    let first = acc.len
    ctx.ownerDerefs(ch, acc)
    found.add (i, first, acc.len)
    let e = unwrap(ch)
    if clang_getCursorKind(e) == ckCallExpr and
       clang_getCursorKind(clang_getCursorReferenced(e)) == ckConstructor:
      for arg in collectChildren(e):
        let sm = stdMoveOperand(arg)
        if sm.has: moved.add (i, sm.key)
  if moved.len > 0 and ctx.cursorTokens(c)[^1] != "}":
    for m in moved:
      for f in found:
        if f.at == m.at: continue
        for i in f.first ..< f.last:
          if acc[i].key == m.key: acc[i].unordered = true

proc addOwnerDerefs(ctx: Ctx, c: CXCursor, mark: int, outp: var seq[Stmt]) =
  ## The owners `c` dereferences are used by the statements from `mark` on, which are what `c` was
  ## lowered to. Those the lowering has not recorded are entered here.
  var found: seq[OwnerDeref]
  ctx.ownerDerefs(c, found)
  for d in found:
    var at = mark
    var seen = false
    for i in mark ..< outp.len:
      if outp[i].kind != stInstr or outp[i].aKey != d.key: continue
      if outp[i].ik == ikUse: seen = true
      if outp[i].ik in {ikMove, ikRaiiMove}:
        if d.unordered: at = i + 1
        if d.unordered: seen = false
    if not seen: outp.insert(emit(ikUse, d.line, a = d.disp, aKey = d.key), at)

proc lowerStmt(ctx: var Ctx, c: CXCursor, outp: var seq[Stmt]) =
  let k = clang_getCursorKind(c)
  # SCOPE (C++, for longjmp): a declaration puts its objects in scope for the rest of the
  # enclosing block; every other statement — a block, a loop, an `if` with an init — ends the
  # scope of whatever was declared inside it.
  ctx.flushPendingLocals()
  let scopeMark = ctx.liveLocals.len
  # LONGJMP: what this statement uses and changes of the locals a jump can leave indeterminate
  var jmpPost: seq[Stmt]
  if ctx.jmpLocals.len > 0: ctx.jmpLocalStmtEvents(c, outp, jmpPost)
  # REFERENCES: what this statement uses, invalidates and binds of the locals that refer into
  # storage another object manages
  if ctx.refActive: ctx.refStmtEvents(c, outp, jmpPost)
  let mark = outp.len
  defer:
    if ctx.isCpp and (k in [ckDeclStmt, ckReturnStmt] or (k >= 100 and k < 200 and k != ckConditionalOperator)):
      ctx.addOwnerDerefs(c, mark, outp)
    outp.add jmpPost
    if k == ckDeclStmt: ctx.flushPendingLocals()
    elif k notin [ckLabelStmt, ckCaseStmt, ckDefaultStmt] and ctx.liveLocals.len > scopeMark:
      ctx.pendingLocal.setLen(0)
      ctx.liveLocals.setLen(scopeMark)
  case k
  of ckDeclStmt:
    for d in collectChildren(c):
      if clang_getCursorKind(d) == ckVarDecl:
        # an object is in scope once its initializer has run (`T a = f();` — a jump out of f
        # skips nothing of a): the previous declarator of this statement is, this one is not yet
        ctx.flushPendingLocals()
        if hasAutomaticStorage(d):
          let ty = ctx.destructibleType(d)
          if ty.len > 0:
            let init = collectChildren(d)
            if init.len > 0: ctx.scanLongjmpCalls(init[^1], outp)
            ctx.pendingLocal.add (spelling(d), ty, $clang_getTypeSpelling(clang_getCursorType(d)),
                                  startLine(d))
        # record stack locals so a later `&d` / `return d` escape is decidable.
        if hasAutomaticStorage(d):
          ctx.localVars.incl usr(d)
          if isArrayType(d): ctx.localArrayVars.incl usr(d)
          if isPointerType(d): ctx.prog.localPtrVars.incl usr(d)
        if ctx.threadScope and ctx.isLocalVar(d):
          let r = recordOf(d)
          if r.found and not r.pointer:
            outp.add emit(ikUnsharedStart, startLine(d), aKey = usr(d))
            let init = collectChildren(d)
            if init.len > 0:
              ctx.placeInitLists(init[^1], usr(d))
              if clang_getCursorKind(unwrap(init[^1])) == ckDeclRefExpr and ctx.followed(init[^1]).len > 0:
                outp.add emit(ikUnsharedEnd, startLine(d), aKey = ctx.followed(init[^1]), bKey = usr(d),
                              off = 2)                     # `struct S d = c;`
          ctx.curLockNames[spelling(d)] = usr(d)
        ctx.varKeys[spelling(d)] = usr(d)   # so `@drains(head)` reaches this handle by name
        let pn = pointeeRecordName(d)       # so `@list <Type>` reaches its allocations
        if pn.len > 0: ctx.varTypes[usr(d)] = pn
        let kids = collectChildren(d)
        if kids.len > 0 and clang_getCursorKind(unwrap(kids[^1])) != ckDeclRefExpr:
          ctx.valueReadsOutsideCalls(kids[^1], outp)
        # `auto v = [..]{ ... }` — the body runs at each `v()`, not here: lower it into
        # lambdaBodies and emit nothing at the definition (see the lambdaCall block).
        if kids.len > 0 and clang_getCursorKind(unwrap(kids[^1])) == ckLambdaExpr:
          let lam = unwrap(kids[^1])
          let lb = collectChildren(lam)
          if lb.len >= 1:
            let l = unwrap(kids[^1])
            ctx.lambdaSpans.add (startOffset(l), endOffset(l))
            ctx.lambdaBodies[usr(d)] = ctx.lowerBody(@[lb[^1]])
            if ctx.holdsMemoryOp(lam): ctx.lambdaMemOp.incl usr(d)
          continue
        # A C++ REFERENCE local bound to a variable (`char *&dataRef = data;`) IS that variable
        # for its whole lifetime (never reseated): its uses resolve to the referred variable's
        # key (keyAlias) — `dataRef = malloc()` allocates `data`, `q = dataRef` copies it.
        if kids.len > 0 and "&" in $clang_getTypeSpelling(clang_getCursorType(d)) and
           clang_getCursorKind(unwrap(kids[^1])) == ckDeclRefExpr:
          keyAlias[usr(d)] = referencedUsr(unwrap(kids[^1]))
          continue
        # INIT (definite-assignment): a scalar/pointer local declared WITHOUT an initializer is
        # a candidate — its reads are checked until it is definitely assigned. (Its candidacy is
        # implicit: reads are instrumented only for uninitLocals, so no decl marker is needed.)
        if hasAutomaticStorage(d) and (isIntegerType(d) or isPointerType(d)) and not isArrayType(d):
          let hasInit = kids.len > 0 and clang_getCursorKind(kids[^1]) notin {ckTypeRef, ckParmDecl}
          if not hasInit: ctx.uninitLocals.incl usr(d)
        var movedIn: HashSet[string]        # what the owner fields of `d` have taken over
        # RAII (`@raii` class): constructing a local of a declared owner type creates an owned
        # origin its destructor releases at scope exit — the construction IS the allocation, so
        # the ordinary initializer lowering is skipped (ctor arguments are not a pointer store).
        if hasAutomaticStorage(d) and ctx.raiiTypes.len > 0:
          let tn = ctx.ownerTypeName(d).name
          if tn in ctx.raiiTypes:
            if kids.len > 0: ctx.scanMayThrow(kids[^1], outp)   # a throwing factory / `new`
            let mvs = (if kids.len > 0: ctx.ownedOperandsIn(kids[^1]) else: @[])
            ctx.tracked[usr(d)] = true
            ctx.raiiVars[usr(d)] = tn
            if mvs.len > 0: ctx.addOwnerEdge(kids[^1], startLine(d))
            elif kids.len > 0:                  # what the calls in the initializer take
              let init = unwrap(kids[^1])
              if clang_getCursorKind(init) == ckCallExpr and
                 clang_getCursorKind(clang_getCursorReferenced(init)) == ckConstructor:
                for ch in collectChildren(init): ctx.lowerExprCalls(ch, outp)   # not the copy itself
              else: ctx.lowerExprCalls(init, outp)
            if mvs.len == 1 and ctx.raiiVars.getOrDefault(mvs[0].key, "") == tn:
              # `T y = std::move(x)` between owners of the same class: the resource stays in
              # view — y holds it now (a borrow taken from x stays valid); only the handle x is
              # moved-from. Not a fresh origin.
              outp.add emit(ikRaiiMove, startLine(d), a = mvs[0].disp, b = spelling(d),
                            aKey = mvs[0].key, bKey = usr(d))
              continue
            # what the new owner takes: a RAW handle (`unique_ptr<T> up(p)`) is moved out of its
            # own origin and re-pointed as a BORROW of the new owner (`*p` stays valid; `free(p)`
            # is FREE_INTERIOR — the owner releases it); an owner of another class is moved out.
            for mv in mvs: ctx.moveOwner(mv.key, mv.disp, startLine(d), outp)
            outp.add emit(ikRaiiAlloc, startLine(d), a = spelling(d), b = tn, aKey = usr(d))
            for mv in mvs:
              if mv.key notin ctx.raiiVars and mv.key notin ctx.structOwnerVars and
                 ctx.tracked.getOrDefault(mv.key, false):
                outp.add emit(ikInterior, startLine(d), a = mv.disp, b = spelling(d),
                              aKey = mv.key, bKey = usr(d))
            continue
          if tn in ctx.structOwnerFields:
            # a local STRUCT that holds owner fields: each owner field is its own RAII origin,
            # keyed as the field path (`h->p`) and released by the struct's destructor (never a
            # leak). A move-initialisation from another such struct moves every owner field of
            # the source first. The ordinary initializer lowering still runs for call arguments.
            var fields: seq[tuple[key, disp: string]]
            for f in ctx.structOwnerFields[tn]:
              let fk = usr(d) & "::" & f.name
              ctx.tracked[fk] = true
              ctx.raiiVars[fk] = f.cls
              fields.add (fk, spelling(d) & "->" & f.name)
            ctx.structOwnerVars[usr(d)] = fields
            let mvs = (if kids.len > 0: ctx.ownedOperandsIn(kids[^1]) else: @[])
            if mvs.len > 0: ctx.addOwnerEdge(kids[^1], startLine(d))
            if mvs.len == 1 and mvs[0].key in ctx.structOwnerVars and
               ctx.structOwnerVars[mvs[0].key].len == fields.len:
              # `Holder g = std::move(h)`: each owner field of h moves into the same field of g —
              # the resources stay in view, only h's handles are moved-from.
              let src = ctx.structOwnerVars[mvs[0].key]
              for i, f in fields:
                outp.add emit(ikRaiiMove, startLine(d), a = src[i].disp, b = f.disp,
                              aKey = src[i].key, bKey = f.key)
              continue
            let from0 = outp.len
            for mv in mvs: ctx.moveOwner(mv.key, mv.disp, startLine(d), outp)
            for i in from0 ..< outp.len: movedIn.incl outp[i].aKey
            for f in fields:
              outp.add emit(ikRaiiAlloc, startLine(d), a = f.disp, b = ctx.raiiVars[f.key], aKey = f.key)
        # initializer is the last expression child, if any
        if kids.len > 0:
          let init = kids[^1]
          let ik = clang_getCursorKind(init)
          if ik != ckParmDecl:
            let from0 = outp.len
            ctx.lowerAssign(spelling(d), usr(d), init, startLine(d), outp)
            # what the initialiser moves into the owner fields of `d` was moved out above
            for i in countdown(outp.high, from0):
              if outp[i].kind == stInstr and outp[i].ik == ikMove and outp[i].aKey in movedIn:
                outp.delete(i)
            ctx.lowerInitList(d, init, outp)
            if clang_getCursorKind(unwrap(init)) in [ckUnaryOperator, ckMemberRefExpr, ckArraySubscriptExpr]:
              ctx.lowerDiscarded(init, outp)
            ctx.scanDerefs(init, outp)
            ctx.scanInvariantWrites(init, outp)
            ctx.threadVar = (if "thread" in $clang_getTypeSpelling(clang_getCursorType(d)): usr(d) else: "")
            ctx.scanGuarded(init, outp)
            ctx.threadVar = ""
            ctx.rebindOf(d, init, true, true, startLine(d), outp)
            if pointsToData(d): ctx.loadPointer(usr(d), spelling(d), init, startLine(d), outp)
            ctx.scanInit(init, outp)             # reads of an uninit local in the initializer
            ctx.scanVariant(init, outp)
            if isIntegerType(d):    # SPATIAL: follow scalar-integer dataflow
              ctx.lowerScalarAssign(spelling(d), usr(d), init, startLine(d), outp,
                                    lhsSigned = not isUnsignedInteger(d))
        # a decl-marker annotation (@nullable / @nonnull) on this line -> its IR
        let dl = startLine(d)
        if dl in ctx.declMarkers: outp.add emit(ctx.declMarkers[dl], dl, a = spelling(d), aKey = usr(d))
  of ckBinaryOperator, ckCompoundAssign:
    let op = ctx.binOperator(c)
    # A PROTECTED field's spatial re-taint is DEFERRED until after the invariant maintains check
    # below reads the pre-write guard bound (`len = len + 1` under `if (len < cap)`): the taint
    # clears stale guard bounds, which must happen AFTER, not before, the maintains verification.
    var deferFk, deferFd: string
    var deferRhs: CXCursor
    var deferSigned = false
    if op == "=":
      let kids = collectChildren(c)
      if kids.len == 2:
        let lhs = unwrap(kids[0])
        if ctx.ownsOutParams.len > 0: ctx.outParamStored(lhs, kids[1], startLine(c), outp)
        if clang_getCursorKind(lhs) == ckDeclRefExpr:
          ctx.lowerAssign(spelling(lhs), referencedUsr(lhs), kids[1], startLine(c), outp)
          if ctx.ownsOutParams.getOrDefault(referencedUsr(lhs), "-") == "":
            # `data = malloc(...)` on a `@owns(data)` reference parameter: the declared hand-out
            # to the caller — the obligation leaves through the parameter, not a leak here.
            ctx.prog.escapesLines.incl startLine(c)
            outp.add emit(ikEscape, startLine(c), a = spelling(lhs), aKey = referencedUsr(lhs))
          if isIntegerType(lhs):   # SPATIAL: follow scalar-integer dataflow — AFTER the
            # statement's own sinks, which read the value from before the assignment
            # (`i = tab[i] % 8` indexes with the old `i`)
            deferFk = referencedUsr(lhs); deferFd = spelling(lhs); deferRhs = kids[1]
            deferSigned = not isUnsignedInteger(lhs)
        elif ctx.containerStoreTarget(lhs).has:
          # `m[k] = p` on a STANDARD associative container: the container takes the owned
          # pointer into its element slot, exactly like `v.push_back(p)` (Juliet 74).
          let tgt = ctx.containerStoreTarget(lhs)
          let rhs = unwrap(kids[1])
          if clang_getCursorKind(rhs) == ckDeclRefExpr and
             ctx.tracked.getOrDefault(referencedUsr(rhs), false) and
             not ctx.isCopied(referencedUsr(rhs)):
            let isLocal = tgt.baseKey in ctx.localVars
            outp.add emit(ikFieldStore, startLine(c), a = spelling(rhs), aKey = referencedUsr(rhs),
                          b = tgt.slotDisp, bKey = tgt.slotKey,
                          cKey = tgt.baseKey, off = (if isLocal: 1 else: 0))
            ctx.tracked[tgt.slotKey] = true
            ctx.slotRes[tgt.slotKey] = ctx.resourceFor(spelling(rhs), startLine(c))
            if isLocal: ctx.fieldBaseVars.incl tgt.baseKey
          else:
            let slot = ctx.lowerSlotAlloc(lhs, rhs, startLine(c), outp)   # `m[k] = new T`
            if slot.key.len > 0:
              let isLocal = tgt.baseKey in ctx.localVars
              outp.add emit(ikFieldStore, startLine(c), a = slot.disp, aKey = slot.key,
                            b = tgt.slotDisp, bKey = tgt.slotKey,
                            cKey = tgt.baseKey, off = (if isLocal: 1 else: 0))
              ctx.tracked[tgt.slotKey] = true
              ctx.slotRes[tgt.slotKey] = outp[^2].b
              if isLocal: ctx.fieldBaseVars.incl tgt.baseKey
        elif ctx.addrStoreTarget(lhs).has:
          # `*dataPtr = x` with `dataPtr = &data`: an assignment to the local `data` itself
          let at = ctx.addrStoreTarget(lhs)
          ctx.lowerAssign(at.disp, at.key, kids[1], startLine(c), outp)
        else:
          let (fk, fd) = fieldPath(lhs)
          let rhs = unwrap(kids[1])
          let rk = clang_getCursorKind(rhs)
          # `base->field = realloc(base->field, n)` CONTINUES the field's obligation (realloc
          # extends or moves the SAME buffer) — it is NOT a fresh allocation, so it must not
          # overwrite-leak the field. Only a SELF-realloc is exempt; `field = realloc(other, n)`
          # genuinely orphans the old field buffer (a real leak) and falls through unchanged.
          var reallocSelf = false
          # A project's OWN resize (`@allocator … { realloc: ResizeQuantumMemory }`) is a
          # realloc like the builtin — the plain-variable path already treats the two alike.
          # The field path checked the builtin NAME only, so `b->f = ResizeQuantumMemory(b->f,…)`
          # lowered as a FRESH allocation into a field that (per the flow-insensitive tracking)
          # already owned something, and the overwrite rule called the growth a leak of the old
          # buffer. Every hand-rolled grow-in-place on a struct field read that way.
          if fk.len > 0 and rk == ckCallExpr and
             (spelling(rhs) == "realloc" or spelling(rhs) in ctx.customRealloc):
            let rkids = collectChildren(rhs)
            if rkids.len >= 2:
              let a = unwrap(rkids[1])
              let ak = (if clang_getCursorKind(a) == ckDeclRefExpr: referencedUsr(a)
                        elif clang_getCursorKind(a) == ckMemberRefExpr: fieldPath(a).key
                        else: "")
              reallocSelf = ak.len > 0 and ak == fk
          if reallocSelf:
            # `b->field = realloc(b->field, n)`: the field keeps its obligation across the in-place
            # realloc (success path), but the self-assignment hides the OOM failure path — on NULL
            # the only handle to the original field block is overwritten and it leaks. Flag it when
            # the field is tracked here (its origin is known); an untracked / caller-owned field
            # stays deferred (#2). REALLOC_SELF_REASSIGN, same as the plain-variable twin.
            if fk.len > 0 and ctx.tracked.getOrDefault(fk, false):
              outp.add emit(ikRealloc, startLine(c), a = fd, aKey = fk)
          elif fk.len > 0 and (rk == ckCXXNewExpr or (rk == ckCallExpr and
                 (spelling(rhs) in allocators or spelling(rhs) in ctx.customAllocRes))):
            # `base->field = malloc(...)`: track the field path for double-free / UAF.
            let bi = fieldBaseInfo(lhs)
            # ...unless the field IS the declared `link:` of the base's record type. Then this is
            # not a field the base owns, it is the NEXT ELEMENT of the intrusive collection the
            # base is already part of (`cur->next = Acquire(...); cur = cur->next;` — how every
            # hand-built C list grows). The collection's origin already stands for the whole
            # chain and is discharged by its declared `@drains` loop, so appending to it creates
            # no second obligation. Without this the append read as a field the local owned, and
            # every list-building loop leaked once per node.
            let baseTy = ctx.varTypes.getOrDefault(bi.key, "")
            let isLinkAppend = baseTy.len > 0 and
                               ctx.listTypes.getOrDefault(baseTy, "") == spelling(lhs)
            if isLinkAppend:
              ctx.tracked[fk] = true      # the link still reads as a handle into the collection
            else:
              outp.add emit(ikFieldAlloc, startLine(c), a = fd,
                            b = (if rk == ckCallExpr and spelling(rhs) in ctx.customAllocRes:
                                   ctx.customAllocRes[spelling(rhs)]
                                 else: ctx.resourceFor(spelling(lhs), startLine(c))), aKey = fk,
                            cKey = bi.key, off = (if bi.isLocal: 1 else: 0))
              ctx.tracked[fk] = true
              if bi.isLocal: ctx.fieldBaseVars.incl bi.key
          elif fk.len == 0 and ctx.allocatedResource(rhs, "", startLine(c)).allocates:
            let slot = ctx.lowerSlotAlloc(lhs, rhs, startLine(c), outp)
            if ctx.handsOut(lhs): ctx.prog.escapesLines.incl startLine(c)
            outp.add emit(ikEscape, startLine(c), a = slot.disp, aKey = slot.key)
          elif rk == ckDeclRefExpr and ctx.tracked.getOrDefault(referencedUsr(rhs), false):
            if fk.len > 0:
              # `b->buf = p`: the FIELD takes ownership of the tracked pointer. Re-key the origin
              # to the field so double-free / use-after-free THROUGH `b->buf` is checked (like a
              # direct `b->buf = malloc`), instead of dropping tracking with an advisory.
              let bi = fieldBaseInfo(lhs)
              outp.add emit(ikFieldStore, startLine(c), a = spelling(rhs),
                            aKey = referencedUsr(rhs), b = fd, bKey = fk,
                            cKey = bi.key, off = (if bi.isLocal: 1 else: 0))
              ctx.declaredMove(rhs, fd, fk, startLine(c), outp)
              ctx.tracked[fk] = true
              if bi.isLocal: ctx.fieldBaseVars.incl bi.key
            else:
              # stored into a non-field untracked location (`*p` / `arr[i]`) -> escape
              # (not a false leak; the obligation leaves our view -> advisory). Through the
              # pointee of a `@owns(*p)` out-parameter it is the DECLARED hand-out to the caller.
              if ctx.handsOut(lhs): ctx.prog.escapesLines.incl startLine(c)
              outp.add emit(ikEscape, startLine(c), a = spelling(rhs), aKey = referencedUsr(rhs))
          elif fk.len > 0 and isIntegerType(lhs):   # SPATIAL: an integer field is reassigned
            # follow the field's scalar dataflow so a guard's validation does not persist
            # stale across `s->len = <untrusted>` (a re-tainted field stays default-red). For a
            # PROTECTED field, defer this until after the maintains check (see above) — UNLESS it
            # is a SELF inc/dec (`len = len ± k`), where the maintains check itself sets the new
            # bound (a re-taint would discard the tightened post-decrement `len < cap`).
            let selfMod = block:
              let l = ctx.parseLinear(kids[1]); l.ok and l.key == fk
            if (fk in ctx.curProtected or fk in ctx.curProtectedLow) and not selfMod:
              deferFk = fk; deferFd = fd; deferRhs = kids[1]; deferSigned = not isUnsignedInteger(lhs)
            elif fk notin ctx.curProtected and fk notin ctx.curProtectedLow:
              deferFk = fk; deferFd = fd; deferRhs = kids[1]; deferSigned = not isUnsignedInteger(lhs)
    else:
      # `p += n` / `p -= n` on a tracked pointer advances it -> interior pointer.
      let adv = ctx.advancesTrackedPointer(c)
      if adv.key.len > 0:
        outp.add emit(ikInterior, startLine(c), a = adv.name, b = adv.name,
                      aKey = adv.key, bKey = adv.key, off = ctx.advanceStep(c))
      else:
        # ...and a CALL on the right of a compound assignment still passes its arguments across
        # the boundary: `status &= AppendValueToLinkedList(cache, log_info);` hands the object to
        # the container exactly as the plain-statement form does. Without this the escape went
        # unreported and the pointer looked abandoned — a false LEAK, and worse, an ownership
        # hand-off koichiro never asked about (ImageMagick's log.c / locale.c build their caches
        # this way).
        if clang_getCursorKind(c) == ckCompoundAssign:      # a REAL `&=` / `+=` …, by kind:
          for kid in collectChildren(c)[1 .. ^1]:            # an unreadable operator inside a
            ctx.lowerExprCalls(kid, outp)                    # macro must not land here
        elif op == ",":
          # A comma at statement level is a sequence: each operand is evaluated, left to right,
          # as if it were a statement of its own (`free(p), p = NULL;`).
          for kid in collectChildren(c): ctx.lowerStmt(kid, outp)
        elif ctx.holdsMemoryOp(c):
          # Any other operator at statement level — a comparison, or an operator koichiro could
          # not read — is not lowered here, so an allocation or a release inside it would vanish
          # with it. Refuse it instead.
          outp.add emit(ikUnsupportedConstruct, startLine(c), a = "expression")
    for kid in collectChildren(c):                # `*make() = 0;`, `n = make()->n;`
      if clang_getCursorKind(unwrap(kid)) in [ckUnaryOperator, ckMemberRefExpr, ckArraySubscriptExpr]:
        ctx.lowerDiscarded(kid, outp)
    ctx.scanDerefs(c, outp)
    ctx.scanInvariantWrites(c, outp)
    if deferFk.len > 0:                          # the scalar assignment's effect, AFTER its sinks / maintains check
      ctx.lowerScalarAssign(deferFd, deferFk, deferRhs, startLine(c), outp, lhsSigned = deferSigned)
    ctx.scanGuarded(c, outp)
    ctx.scanInit(c, outp)
    ctx.scanVariant(c, outp)
  of ckCStyleCastExpr:
    # `(void) f(p);` — C's way of saying "I am deliberately discarding this result", used on
    # nearly every call in some codebases. The statement was DROPPED whole, so a declared
    # `@frees` on that call never applied and the release that followed read as the only one:
    # a missed double free. The call's effects are lowered exactly as a bare call's; the
    # discard is explicit here, so it is not an UNUSED_MUST_USE.
    let inner = unwrap(c)
    if clang_getCursorKind(inner) == ckCallExpr:
      ctx.lowerCall(inner, startLine(c), outp)
    else:
      ctx.lowerExprCalls(c, outp)
    ctx.lowerDiscarded(inner, outp)
    ctx.scanDerefs(c, outp)
    ctx.scanInvariantWrites(c, outp)
    ctx.scanGuarded(c, outp)
    ctx.scanInit(c, outp)
    ctx.scanVariant(c, outp)
  of ckCallExpr:
    # a call standing alone as a statement discards its result; if the callee is
    # declared `@must_use`, dropping it is the finding (ignored error code, leaked
    # allocation, …). Nested calls (assigned / returned / passed as args) reach
    # the front-end through lowerAssign / lowerCall, never here, so they're safe.
    if spelling(c) in ctx.funcFlags:
      outp.add emit(ikMustUse, startLine(c), a = spelling(c))
    ctx.scanGuarded(c, outp)        # the arguments are evaluated before the call takes a lock
    ctx.lowerCall(c, startLine(c), outp)
    ctx.lowerDiscarded(c, outp)
    ctx.scanDerefs(c, outp)
    ctx.scanInvariantWrites(c, outp)
    ctx.scanInit(c, outp)
    ctx.scanVariant(c, outp)
  of ckReturnStmt:
    ctx.scanDerefs(c, outp)
    ctx.scanInvariantWrites(c, outp)
    ctx.scanGuarded(c, outp)
    if ctx.threadScope:
      for v in collectChildren(c):
        if pointsToData(unwrap(v)): ctx.usePointer(v, 2, startLine(c), outp)
        if clang_getCursorKind(unwrap(v)) == ckDeclRefExpr and
           referencedUsr(unwrap(v)) in ctx.threadGiven and
           clang_getCanonicalType(clang_getCursorType(unwrap(v))).kind == tyPointer:
          outp.add emit(ikLentUse, startLine(c), a = spelling(unwrap(v)),
                        aKey = referencedUsr(unwrap(v)))    # the caller gets it while it is lent
    ctx.scanInit(c, outp)
    ctx.scanVariant(c, outp)
    let kids = collectChildren(c)
    # a call in the RETURN expression (`return take(p);`, `return check(use(p));`) lowers its
    # argument effects before the exit — otherwise an owned arg it moves/escapes is left owned
    # and FALSE-LEAKs at this very return. The returned VALUE itself is handled below.
    if kids.len >= 1:
      ctx.lowerExprCalls(kids[0], outp)
      if clang_getCursorKind(unwrap(kids[0])) in [ckUnaryOperator, ckMemberRefExpr, ckArraySubscriptExpr]:
        ctx.lowerDiscarded(kids[0], outp)       # `return make()->n;`
      if clang_getCursorKind(unwrap(kids[0])) == ckCXXNewExpr and ctx.newMayThrow(unwrap(kids[0])):
        outp.add emit(ikMayThrow, startLine(c), a = "new")
    if ctx.curOwnsReturn and kids.len >= 1: ctx.ownedReturn(kids[0], startLine(c), outp)
    if kids.len >= 1:
      let r = unwrap(kids[0])
      let local = ctx.pointsIntoLocal(r)
      if local.yes:
        # returning a pointer into a local: synthesise a localAddr temp and
        # return it so the engine reports DANGLING_RETURN at this line.
        let tk = "$ret@" & $startLine(c)
        outp.add emit(ikLocalAddr, startLine(c), a = local.disp, aKey = tk)
        outp.add emit(ikReturn, startLine(c), a = local.disp, aKey = tk)
        return
      let mc = memberCallOn(r)
      if mc.has and mc.meth == "get" and ctx.raiiVars.getOrDefault(mc.key) == "unique_ptr" and
         callsStd(r) and not ctx.curOwnsReturn and
         deletesItsObject(unwrap(containerObjectOf(r))) and
         ctx.ownsAtExit(unwrap(containerObjectOf(r)), c):
        # `return p.get();` of an owner that ends with the function, and releases the object
        let tk = "$ret@" & $startLine(c)
        outp.add emit(ikLocalAddr, startLine(c), a = mc.disp & ".get()", aKey = tk)
        outp.add emit(ikReturn, startLine(c), a = mc.disp & ".get()", aKey = tk)
        return
      let g = ctx.handedBack(r)
      if g.key.len > 0:                         # `return strcpy(p, s);` returns p
        outp.add emit(ikReturn, startLine(c), a = g.disp, aKey = g.key)
        return
      if clang_getCursorKind(r) == ckDeclRefExpr:
        # returning a named tracked pointer: the engine checks it for a freed
        # (dangling) return and discharges the transferred owned obligation.
        let key = referencedUsr(r)
        if ctx.tracked.getOrDefault(key, false):
          outp.add emit(ikReturn, startLine(c), a = spelling(r), aKey = key)
          return
        if key in ctx.fieldBaseVars:
          # `return b` of a whole struct that owns fields: a self-evident transfer — the
          # container carries its fields' obligations to the caller, so they don't leak (#2b).
          outp.add emit(ikFieldBaseEscape, startLine(c), a = spelling(r), aKey = key)
          outp.add emit(ikReturn, startLine(c))
          return
      if clang_getCursorKind(r) == ckMemberRefExpr:
        # returning a field path `return b->buf`: the field VALUE transfers to the caller,
        # so discharge the field origin (else it would false-leak at scope exit, #2b). A
        # freed field returned is still a dangling return (checkReturn decides).
        let (fk, fd) = fieldPath(r)
        if fk.len > 0 and ctx.tracked.getOrDefault(fk, false):
          outp.add emit(ikReturn, startLine(c), a = fd, aKey = fk)
          return
      if clang_getCursorKind(r) == ckUnaryOperator and ctx.firstTokenSpelling(r) == "&":
        # `return &b->member` / `return &b.member` where `b` is a tracked allocation: handing
        # out the address of a MEMBER is how C hands out a handle to the whole block — the
        # public view is the first member and the caller releases the object through that
        # pointer (ImageMagick's XMLTreeRoot behind XMLTreeInfo, GObject, every embedded-struct
        # "inheritance" in C). The block is reachable from what the caller now holds, so this
        # is the same transfer `return b` is, fields included; calling it a leak was wrong.
        let kids2 = collectChildren(r)
        if kids2.len >= 1:
          let m = unwrap(kids2[0])
          if clang_getCursorKind(m) == ckMemberRefExpr:
            let mk = collectChildren(m)
            if mk.len >= 1:
              let base = unwrap(mk[0])
              if clang_getCursorKind(base) == ckDeclRefExpr:
                let bkey = referencedUsr(base)
                if ctx.tracked.getOrDefault(bkey, false):
                  # the container's own fields travel with it, exactly as for `return b`
                  outp.add emit(ikFieldBaseEscape, startLine(c), a = spelling(base), aKey = bkey)
                  outp.add emit(ikReturn, startLine(c), a = spelling(base), aKey = bkey)
                  return
    outp.add emit(ikReturn, startLine(c))
  of ckUnaryOperator, ckArraySubscriptExpr, ckMemberRefExpr:
    let adv = ctx.advancesTrackedPointer(c)
    if adv.key.len > 0:
      outp.add emit(ikInterior, startLine(c), a = adv.name, b = adv.name,
                    aKey = adv.key, bKey = adv.key, off = ctx.advanceStep(c))
    ctx.scanDerefs(c, outp)
    ctx.scanInvariantWrites(c, outp)
    ctx.scanGuarded(c, outp)
    ctx.scanInit(c, outp)
    ctx.scanVariant(c, outp)
  of ckCXXDeleteExpr:
    # `delete p` / `delete[] p` -> free of the operand variable, or of a tracked field path
    # (`delete this->data` in a destructor, `delete s.p`, `delete arr[2]`)
    for k in collectChildren(c):
      let a = unwrap(k)
      # Deleting an object through a pointer to a base class whose destructor is not virtual is
      # undefined behaviour: the derived destructor does not run, and whatever it releases leaks.
      # Definite when the object was constructed here as a derived class; when its dynamic type
      # is not in view, unverifiable if the class is a base of any class (default-red).
      let cls = classDefOfPointee(a)
      if clang_Cursor_isNull(cls) == 0 and not hasVirtualDestructor(cls):
        let dyn = (if clang_getCursorKind(a) == ckDeclRefExpr:
                     ctx.newClass.getOrDefault(referencedUsr(a), "") else: "")
        let disp = (if clang_getCursorKind(a) == ckDeclRefExpr: spelling(a) else: fieldPath(a)[1])
        if dyn.len > 0 and dyn != usr(cls):
          outp.add emit(ikNonVirtualDelete, startLine(c), a = disp, b = spelling(cls), off = 1)
        elif dyn.len == 0 and usr(cls) in ctx.baseClasses:
          outp.add emit(ikNonVirtualDelete, startLine(c), a = disp, b = spelling(cls), off = 0)
      if clang_getCursorKind(a) == ckDeclRefExpr:
        let key = referencedUsr(a)
        if ctx.tracked.getOrDefault(key, false):
          outp.add emit(ikFree, startLine(c), a = spelling(a), b = "delete", aKey = key)
        # A release of something koichiro cannot account for is default-red whichever spelling it
        # has. `free(p)` on an untracked operand already lowered to the intake ladder — an
        # undeclared incoming parameter to UNCONTRACTED_RELEASE, any other untracked handle to
        # ikUnaccountedFree — but `delete p` emitted NOTHING, so the engine never saw a release
        # at all and the strongest guarantee in the checker did not apply to half of C++.
        elif key in ctx.incomingPtrs:
          outp.add emit(ikFree, startLine(c), a = spelling(a), aKey = key)
        elif key.len > 0:
          outp.add emit(ikUnaccountedFree, startLine(c), a = spelling(a), aKey = key)
      else:
        let (fk, fd) = fieldPath(a)
        if fk.len > 0 and ctx.tracked.getOrDefault(fk, false):
          outp.add emit(ikFree, startLine(c), a = fd, b = "delete", aKey = fk)
  of ckUnexposedExpr, ckParenExpr:
    let u = unwrap(c)
    if clang_getCursorKind(u) != k:
      ctx.lowerStmt(u, outp)
  of ckIfStmt, ckConditionalOperator:        # `c ? free(p) : keep(p);`: the same three parts
    let kids = collectChildren(c)
    # a landing site: its setjmp is modelled here, not refused as a call
    let site = ctx.landingSiteAt(startOffset(c))
    if site >= 0: ctx.longjmpEmitted.incl ctx.landingSites[site].callOff
    # IfStmt children: [cond, then, (else)]
    if kids.len >= 1:
      ctx.scanDerefs(kids[0], outp)   # derefs in the condition run before the branch
      ctx.scanGuarded(kids[0], outp)
      ctx.lowerExprCalls(kids[0], outp)  # and any call in the condition escapes/contracts its args
      ctx.lowerDiscarded(kids[0], outp)
      if ctx.isCpp: ctx.addOwnerDerefs(kids[0], mark, outp)
    # Constant-condition fold: `if(1)` / `if(0)` / `if(5==5)` / a `const` flag has
    # a dead branch. Lower ONLY the live branch inline so the impossible path's
    # (non-)free is not analysed — otherwise `if(1){ free(p); }` looks like a leak
    # on the never-taken else path (a false positive on Juliet's flow variants).
    let cond = ctx.foldCond(kids[0])
    if cond.known:
      let dead = (if cond.value != 0: 2 else: 1)
      if dead < kids.len: ctx.deadRanges.add (startOffset(kids[dead]), endOffset(kids[dead]))
      if cond.value != 0:
        if kids.len >= 2:
          for st in ctx.lowerBody(@[kids[1]]): outp.add st
      elif kids.len >= 3:
        for st in ctx.lowerBody(@[kids[2]]): outp.add st
      return
    var s = Stmt(line: startLine(c), kind: stIf)
    if kids.len >= 1:
      ctx.parseNullCond(kids[0], s)
      ctx.parsePredCond(kids[0], s)   # CORRELATED BRANCHES: a stable scalar this tests
      ctx.collectNonNullFacts(kids[0], s, false)
    if kids.len >= 1: ctx.fillBounds(kids[0], s)
    if kids.len >= 1: ctx.fillTagFacts(kids[0], s)
    if kids.len >= 1: ctx.parseTrylockCond(kids[0], s)
    if kids.len >= 1: ctx.parsePtrCmpCond(kids[0], s)
    if kids.len >= 2:
      s.thenBody = ctx.lowerBody(@[kids[1]])
    if kids.len >= 3:
      s.elseBody = ctx.lowerBody(@[kids[2]])
    if site >= 0:
      # LANDING SITE: one branch runs when the setjmp first returns, the other each time a
      # longjmp returns into it — lowered again once the whole body has been
      let ls = ctx.landingSites[site]
      s.landingId = ls.id
      s.landingThen = ls.thenLands
      let landIdx = (if ls.thenLands: 1 else: 2)
      var rec = LandingRec(site: s, siteIdx: site, live: ctx.liveLocals)
      rec.parts.add ((if landIdx < kids.len: @[kids[landIdx]] else: @[]), -1, false)
      ctx.landingRecs.add rec
    outp.add s
  of ckSwitchStmt:
    # SwitchStmt children: [cond, body(CompoundStmt)]. Group the body's statements
    # into per-case bodies (a CaseStmt's child begins a group; following siblings
    # append until the next label). Each case — a group and the groups it falls through
    # into — becomes an independent branch.
    let kids = collectChildren(c)
    let site = ctx.landingSiteAt(startOffset(c))
    if site >= 0: ctx.longjmpEmitted.incl ctx.landingSites[site].callOff
    if kids.len >= 1:
      ctx.scanDerefs(kids[0], outp)   # derefs in the condition
      ctx.scanGuarded(kids[0], outp)
      ctx.lowerExprCalls(kids[0], outp)  # a call in `switch (f(p))` escapes/contracts its args
      ctx.lowerDiscarded(kids[0], outp)
      if ctx.isCpp: ctx.addOwnerDerefs(kids[0], mark, outp)
    var bodyCur: CXCursor
    var hasBody = false
    for ch in kids:
      if clang_getCursorKind(ch) == ckCompoundStmt: bodyCur = ch; hasBody = true
    if hasBody:
      var s = Stmt(line: startLine(c), kind: stSwitch)
      # TYPE-CONFUSION: the discriminant the switch is on (`switch (n->tag)`), so each
      # `case VALUE:` proves `n->tag == VALUE` in its body.
      if kids.len >= 1:
        let condc = unwrap(kids[0])
        if clang_getCursorKind(condc) == ckMemberRefExpr:
          let (k, d) = deepMemberKey(condc)
          s.switchKey = k; s.switchDisp = d
        # CORRELATED BRANCHES: a switch on a STABLE scalar constrains every later switch on it.
        # ImageMagick's `AcquireKernelBuiltIn` has two `switch (type)` in a row, and analysing
        # the second without the first left an allocation live on a path that cannot reach it.
        s.switchPredKey = ctx.stablePredKey(condc)
      var groups: seq[seq[CXCursor]]
      var groupVals: seq[int]
      var groupIsDefault: seq[bool]
      var cur: seq[CXCursor]
      var pendingVal = low(int)                # the single const value of the group accumulating
      var pendingDefault = false               # the group accumulating carries a `default:` label
      # LANDING SITE: which groups a setjmp's 0 (first return) and non-zero (a longjmp's
      # return) can enter — a label that does not evaluate counts as either
      var groupZero, groupOther: seq[bool]
      var pendingZero, pendingOther = false
      for child in collectChildren(bodyCur):
        let ck = clang_getCursorKind(child)
        if ck == ckCaseStmt or ck == ckDefaultStmt:
          if ck == ckDefaultStmt: s.hasDefault = true
          if cur.len > 0:
            groups.add cur; groupVals.add pendingVal; groupIsDefault.add pendingDefault
            groupZero.add pendingZero; groupOther.add pendingOther
          cur = @[]
          pendingDefault = (ck == ckDefaultStmt)
          pendingZero = false
          pendingOther = false
          var cs = child                       # unwrap (possibly nested) labels
          var labelCount = 0
          var caseVal = low(int)
          while clang_getCursorKind(cs) == ckCaseStmt or clang_getCursorKind(cs) == ckDefaultStmt:
            if clang_getCursorKind(cs) == ckCaseStmt:
              inc labelCount
              let lk = collectChildren(cs)
              if lk.len >= 1:
                let v = constIntValue(unwrap(lk[0]))
                if v.known: caseVal = int(v.value)
                if not v.known or v.value == 0: pendingZero = true
                if not v.known or v.value != 0: pendingOther = true
            let cks = collectChildren(cs)
            if cks.len == 0: break
            cs = cks[^1]                        # the wrapped statement (value is first)
          cur.add cs
          # a single CONSTANT case label proves a single tag value; fall-through / default => none
          pendingVal = (if ck == ckCaseStmt and labelCount == 1 and caseVal != low(int): caseVal
                        else: low(int))
        else:
          cur.add child
      if cur.len > 0:
        groups.add cur; groupVals.add pendingVal; groupIsDefault.add pendingDefault
        groupZero.add pendingZero; groupOther.add pendingOther
      # Constant-condition fold: `switch (6)` (a literal / `const` value) selects ONE group — the
      # case whose single constant label equals it, else the `default:` group, else none. Only
      # that group is live; lowering the others (as the join of every case does) analyses paths
      # the program cannot take (`case 7: /* no free */` next to `default: free(data)`) — a
      # false LEAK. The same fold `if (1)` already gets. Kept only when the selected group ends in
      # a `break` / `return` (no fall-through into a sibling), so no reachable code is dropped.
      let cv = (if kids.len >= 1: ctx.foldCond(kids[0]) else: (known: false, value: 0'i64))
      if cv.known and groups.len > 0:
        var sel = -1
        for i, v in groupVals:
          if v != low(int) and v == int(cv.value): sel = i
        if sel < 0:
          for i, d in groupIsDefault:
            if d: sel = i
        if sel < 0:
          ctx.deadRanges.add (startOffset(bodyCur), endOffset(bodyCur))
          return                               # no case matches the constant: the body is dead
        let lastKind = clang_getCursorKind(groups[sel][^1])
        if lastKind == ckBreakStmt or lastKind == ckReturnStmt:
          for i, g in groups:
            if i != sel: ctx.deadRanges.add (startOffset(g[0]), endOffset(g[^1]))
          s.cases.add ctx.lowerBody(groups[sel])
          s.caseValues = @[groupVals[sel]]
          s.hasDefault = true                  # no no-match path: the constant selects this group
          outp.add s
          return
      # FALL-THROUGH: a group that may reach its end runs the next one, so the case entered at a
      # label is its group followed by every group it falls into, up to one that ends in a jump.
      var own: seq[seq[Stmt]]
      for g in groups: own.add ctx.lowerBody(g)
      var fallsInto = newSeq[bool](groups.len)  # group i may run on into group i + 1
      for i in 0 ..< groups.high: fallsInto[i] = mayFallOff(own[i])
      s.cases = newSeq[seq[Stmt]](groups.len)
      for i in countdown(groups.high, 0):
        s.cases[i] = (if fallsInto[i]: own[i] & s.cases[i + 1] else: own[i])
      s.caseValues = groupVals
      if site >= 0:
        # LANDING SITE: 0 enters the group labelled 0, else `default:`, else none; a longjmp's
        # non-zero value any other labelled group or `default:`, else none. The groups it can
        # enter, with those they fall into, are lowered again once the whole body has been.
        var anyZero = false
        for z in groupZero: anyZero = anyZero or z
        s.switchLandingId = ctx.landingSites[site].id
        s.firstNoMatch = not anyZero and not s.hasDefault
        s.landingNoMatch = not s.hasDefault
        var rec = LandingRec(site: s, siteIdx: site, live: ctx.liveLocals)
        for i in 0 ..< groups.len:
          let first = groupZero[i] or (groupIsDefault[i] and not anyZero)
          let lands = groupOther[i] or groupIsDefault[i]
          s.caseFirst.add first
          s.caseLanding.add false
          if lands:
            var run = groups[i]
            var j = i
            while fallsInto[j]:
              inc j
              run.add groups[j]
            rec.parts.add (run, i, first)
        ctx.landingRecs.add rec
      outp.add s
  of ckForStmt, ckWhileStmt, ckDoStmt:
    # Lower the loop body into a stLoop node. The for-init (a DeclStmt, run once
    # before the loop) is lowered into the enclosing scope. The cond/inc exprs are
    # lowered into the loop body (after it) so a pointer self-advance in the
    # increment (`for(...; data++)`) is modelled: it makes `data` interior, and the
    # loop's bounded fixpoint carries that to a post-loop free -> FREE_INTERIOR.
    let kids = collectChildren(c)
    var bodyCur: CXCursor
    var hasBody = false
    for ch in kids:
      if clang_getCursorKind(ch) == ckCompoundStmt: bodyCur = ch; hasBody = true
    if not hasBody and kids.len > 0 and k != ckDoStmt:
      bodyCur = kids[^1]; hasBody = true   # brace-less for/while: body is last child
    # The for-init runs ONCE before the loop, so lower it into the enclosing scope (not
    # the body). A DeclStmt init, OR an assignment-form init `i = …` as the FIRST child
    # (a for whose loop variable is declared earlier — `for (i = n-1; i >= 0; i--)`): the
    # latter was previously lowered into the body, so a bound it establishes (`i < n` from
    # `i = n-1`) was unavailable at the body's accesses. Hoisting it fixes the reverse-loop
    # idiom. The cond/inc stay in the body.
    var initCur: CXCursor
    var hasInit = false
    if kids.len > 0 and (not hasBody or clang_equalCursors(kids[0], bodyCur) == 0):
      let k0 = clang_getCursorKind(kids[0])
      if k0 == ckDeclStmt or k0 == ckCompoundAssign or
         (k0 == ckBinaryOperator and ctx.binOperator(kids[0]) == "="):
        initCur = kids[0]; hasInit = true
    for ch in kids:                         # for-init declarations run once, before
      if clang_getCursorKind(ch) == ckDeclStmt: ctx.lowerStmt(ch, outp)
    if hasInit and clang_getCursorKind(initCur) != ckDeclStmt:
      ctx.lowerStmt(initCur, outp)          # assignment-form init: hoist it before the loop
    if k != ckDoStmt:                       # the test also runs before the first iteration,
      for ch in kids:                       # with the locks held there
        if clang_getCursorKind(ch) == ckDeclStmt: continue
        if hasInit and clang_equalCursors(ch, initCur) != 0: continue
        if hasBody and clang_equalCursors(ch, bodyCur) != 0: continue
        if k == ckForStmt and not isLoopTest(ch): continue
        ctx.scanGuarded(ch, outp)
    let head = (if k == ckForStmt and ctx.threadScope: ctx.wholeLoop(c, kids, bodyCur, hasBody)
                else: (index: "", text: ""))
    let loopId = $startOffset(c)
    if head.index.len > 0: ctx.loopHeads.add (head.index, head.text, loopId)
    var lb: seq[Stmt]
    if hasBody: lb = ctx.lowerBody(@[bodyCur])
    if head.index.len > 0:
      discard ctx.loopHeads.pop()
      lb.insert(emit(ikLentRound, startLine(c), bKey = loopId), 0)
    var headerAt = lb.len                   # where the header's own statements start
    for ch in kids:                         # cond / increment header expressions
      if clang_getCursorKind(ch) == ckDeclStmt: continue      # init: already lowered
      if hasInit and clang_equalCursors(ch, initCur) != 0: continue  # hoisted init
      if hasBody and clang_equalCursors(ch, bodyCur) != 0: continue  # the body itself
      ctx.lowerStmt(ch, lb)
      # a call NESTED in a compound cond/inc (`while (step(p) != 0)`) is missed by lowerStmt
      # (which only lowers a BARE-call header via ckCallExpr) — descend for its arg escapes.
      let hu = unwrap(ch)
      if clang_getCursorKind(hu) != ckCallExpr:
        for gch in collectChildren(hu): ctx.lowerExprCalls(gch, lb)
        ctx.lowerDiscarded(hu, lb)
    # SPATIAL: a loop condition `i < N` (or `<=`, a symbol, a `±k` offset) bounds `i` for
    # the whole body — the loop only enters/continues when the test holds. Validate it at
    # the body's TOP so `for (i=0;i<N;i++) a[i]` does not flag the (bounded) index. The cond
    # may be COMPOUND: `for (; i < len && s[i] != 0; i++)` is the canonical parser loop, so
    # each conjunct's when-true bound is collected (addThenBound recurses `&&`), exactly as
    # an if-guard would — without this the `i < len` bound is lost on every such loop.
    for ch in kids:
      if clang_getCursorKind(ch) == ckDeclStmt: continue
      if hasBody and clang_equalCursors(ch, bodyCur) != 0: continue
      let cu = unwrap(ch)
      if clang_getCursorKind(cu) != ckBinaryOperator: continue
      var tmp = Stmt(line: startLine(c), kind: stIf)
      ctx.addThenBound(cu, tmp)
      tmp.condBounds = reconcileHeadroom(tmp.condBounds)   # `while (p < end && end - p >= k)`
      for be in tmp.condBounds:
        # OVERFLOW-SAFETY: a loop condition lowers to a plain `ikValidate`, which the sink
        # cannot wrap-gate (it has no access-offset / companion context there). So a wrap-prone
        # form (`i + k <REL> len`) or an underflow-prone limit (`i <= len - k`) as a LOOP bound
        # is dropped — the index stays unbounded (RED), sound. The overflow-safe forms
        # (`i < len`, and `len - i >= k` reconciled above) carry no hazard and are kept. (A
        # wrap-prone loop *condition* with an offset is near-nonexistent in real code — the
        # headroom check is an inner `if`, which the sink DOES wrap-gate.)
        if be.wrapVar or be.wrapLimNeed > 0: continue
        let bs = (if be.isLower:               # `for (; i >= 0; …)` -> i >= 0 in the body
                    emit(ikLowBound, startLine(c), aKey = be.key, off = be.constLimit)
                  elif be.isConst:
                    emit(ikValidate, startLine(c), aKey = be.key, off = be.constLimit)
                  else:
                    emit(ikValidate, startLine(c), aKey = be.key,
                         b = be.symDisp, bKey = be.symKey, off = be.symOff))
        if k == ckDoStmt:
          lb.add bs                            # a do-while tests AFTER the body: the first
        else:                                  # iteration runs without the bound
          lb.insert(bs, 0); inc headerAt
    let trips = ctx.loopTripFacts(c, k, kids, bodyCur, hasBody)
    outp.add Stmt(line: startLine(c), kind: stLoop, loopBody: lb, doWhile: trips.atLeastOnce,
                  contExits: trips.contExits, noBackEdge: trips.atMostOnce, headerAt: headerAt)
    for i, ch in kids:
      if (k == ckWhileStmt and i == 0) or (k == ckDoStmt and i == kids.high) or
         (k == ckForStmt and isLoopTest(ch)):
        var conjuncts: seq[CXCursor]
        ctx.flattenAnd(ch, conjuncts)
        for part in conjuncts:
          let test = Stmt(kind: stIf)
          ctx.parseNullCond(part, test)
          if test.condKey.len > 0 and not test.condThenNonNull:
            outp[^1].whileNull.add (test.condKey, test.condDisp)
    if startOffset(c) in ctx.programEnds: outp.add emit(ikNoReturn, startLine(c))
    if head.index.len > 0:
      for h in ctx.joinedHandles(bodyCur, head): outp.add emit(ikThreadJoin, endLine(c), bKey = h)
    # `@drains(head)` on the loop's line (or the line above it): this loop releases every
    # element of the collection rooted at `head`. Emitted AFTER the loop — the collection is
    # discharged at the loop's exit, and every cursor on it dangles from there.
    let dl = startLine(c)
    for probe in [dl, dl - 1]:
      if probe in ctx.drainLines:
        let h = ctx.drainLines[probe]
        outp.add emit(ikListDrain, dl, a = h, aKey = ctx.varKeys.getOrDefault(h, h))
        break
  of ckCompoundStmt:
    for child in collectChildren(c):
      ctx.lowerStmt(child, outp)
  of ckLabelStmt:
    # `label: stmt` — emit a join-point marker (stLabel) carrying the label name, then
    # lower the labeled statement so its body stays visible. The engine treats the
    # label as a join: it merges the fall-through state with every forward `goto` that
    # targets it (the cleanup-ladder idiom). A label nested below the function's top
    # level is not modelled — the engine then falls back to refusal for that function.
    let lblLine = startLine(c)
    # `@goto_finally` on this line or the line just above marks the label. (`@goto_noreturn`:
    # checkNoreturnLabels.)
    if lblLine in ctx.gotoFinallyLines or (lblLine - 1) in ctx.gotoFinallyLines:
      ctx.prog.finallyLabels.incl spelling(c)
    outp.add Stmt(line: lblLine, kind: stLabel, labelName: spelling(c))
    if startOffset(c) in ctx.noreturnBroken:
      let broken = ctx.noreturnBroken[startOffset(c)]
      outp.add emit(ikNoReturn, lblLine, a = spelling(c), b = broken.why, off = 1)
    for child in collectChildren(c):
      ctx.lowerStmt(child, outp)
  of ckGotoStmt:
    # `goto <label>` — emit a forward-goto instruction carrying the target label name.
    # The engine models it via join-merge when the jump is a modelable forward one
    # (top-level target, no back-edge); otherwise the whole function falls back to
    # UNSTRUCTURED_GOTO (refusal). If the target can't be resolved, refuse outright.
    let tgt = spelling(clang_getCursorReferenced(c))
    if tgt.len > 0:
      # a `@goto_backward`-marked goto carries the "@backward" tag in operand b so the
      # post-lowering pass can restructure its loop; an unmarked backward goto is refused.
      let back = startLine(c) in ctx.gotoBackwardLines
      outp.add emit(ikGoto, startLine(c), a = tgt, b = (if back: "@backward" else: ""))
    else:
      outp.add emit(ikUnsupportedGoto, startLine(c))
  of ckIndirectGotoStmt:
    # a computed / indirect goto (`goto *p`) has no static target — refuse (NOT a
    # silent drop): the engine reports UNSTRUCTURED_GOTO. Soundness by refusal.
    outp.add emit(ikUnsupportedGoto, startLine(c))
  of ckBreakStmt:
    # `break` leaves the innermost loop/switch — the engine routes its state to the
    # post-loop / post-switch join rather than the loop back edge (no silent drop,
    # which would erase a free/leak on the break path).
    outp.add emit(ikBreak, startLine(c))
  of ckContinueStmt:
    # `continue` jumps to the innermost loop head — routed to the loop back edge.
    outp.add emit(ikContinue, startLine(c))
  of ckCXXForRangeStmt:
    # `for (T x : range) { ... }` — children: [loop var decl, range expr, body]. Modelled as a
    # LOOP (0+ iterations, like a while): the body's effects and cross-iteration hazards are
    # analysed by the bounded fixpoint. Without this the whole body was DROPPED — a free inside
    # a range-for was invisible (a false GREEN).
    let kids = collectChildren(c)
    if kids.len >= 2:
      ctx.lowerExprCalls(kids[^2], outp)     # a call in the range expression
      ctx.scanGuarded(kids[^2], outp)
    var s = Stmt(line: startLine(c), kind: stLoop)
    # `for (auto q : v)` over a container that holds an owned element: each iteration yields ONE
    # element, which the loop variable names. Modelled as: the slot is re-armed at the top of the
    # body (a FRESH element per iteration — so releasing it every time is not a double free of
    # one object) and the loop variable aliases it (so `free(q)` discharges the container's
    # obligation: the idiomatic cleanup loop is clean, a read-only loop still leaks). The loop
    # runs at least once on this path — the slot is tracked precisely because something was put
    # in the container — so the state after it is the body's, not the never-ran entry state.
    var head: seq[Stmt]
    if kids.len >= 3 and clang_getCursorKind(kids[0]) == ckVarDecl:
      let slot = ctx.containerSlot(kids[^2])
      if slot.has and ctx.tracked.getOrDefault(slot.key, false):
        ctx.tracked[usr(kids[0])] = true
        head.add emit(ikReArm, startLine(c), a = slot.disp, aKey = slot.key)
        head.add emit(ikCopy, startLine(c), a = spelling(kids[0]), b = slot.disp,
                      aKey = usr(kids[0]), bKey = slot.key)
        s.doWhile = true
        s.contExits = true    # `continue` on the LAST element leaves the loop
    if kids.len >= 1: s.loopBody = head & ctx.refRangeBody(kids[^1], ctx.lowerBody(@[kids[^1]]))
    s.headerAt = s.loopBody.len             # no header statements of its own
    outp.add s
  of ckCXXThrowExpr:
    # `throw e;` — control leaves by unwinding: a call in the operand lowers its effects first,
    # then the exit. Inside a `try` the engine lands it in the handlers; otherwise it is a
    # function exit carrying nothing — every raw owner still held is a LEAK /
    # CONTRACT_NOT_HONORED on this path (an RAII owner is released by the unwinding itself).
    ctx.scanDerefs(c, outp)
    ctx.scanGuarded(c, outp)
    for kid in collectChildren(c): ctx.lowerExprCalls(kid, outp)
    outp.add emit(ikThrow, startLine(c), b = thrownType(c))   # b = the thrown type
  of ckCXXTryStmt:
    # `try { B } catch (T1) { H1 } ... catch (...) { Hn }`: B is the try body, each handler's
    # compound an alternative entered from the join of B's unwinding exits; `catch (...)` (the
    # `...` token) means nothing propagates past the handlers. Children: [B, CXXCatchStmt...],
    # each catch: [exception decl?, CompoundStmt] — the body is always the last child.
    let kids = collectChildren(c)
    var s = Stmt(line: startLine(c), kind: stTry)
    if kids.len >= 1: s.tryBody = ctx.lowerBody(@[kids[0]])
    for i in 1 ..< kids.len:
      if clang_getCursorKind(kids[i]) != ckCXXCatchStmt: continue
      let hk = collectChildren(kids[i])
      s.handlers.add (if hk.len > 0: ctx.lowerBody(@[hk[^1]]) else: @[])
      s.handlerTypes.add ctx.catchType(kids[i])
    outp.add s
  else:
    # A statement kind koichiro does not model. Dropping its subtree silently would hide any
    # allocation / release inside it (the false-GREEN failure), so: inert constructs stay
    # quiet, but one that CONTAINS a memory operation is refused (UNSUPPORTED_CONSTRUCT).
    if k >= 100 and k < 200: ctx.scanGuarded(c, outp)
    if k >= 200 and ctx.holdsMemoryOp(c):
      outp.add emit(ikUnsupportedConstruct, startLine(c), a = "construct")

proc lowerBody(ctx: var Ctx, body: seq[CXCursor]): seq[Stmt] =
  for c in body:
    if clang_getCursorKind(c) == ckCompoundStmt:
      for child in collectChildren(c):
        ctx.lowerStmt(child, result)
    else:
      ctx.lowerStmt(c, result)

# --- driver -----------------------------------------------------------------

proc collectLongjmps(body: seq[Stmt], acc: var seq[Stmt]) =
  ## Every ikMayLongjmp in a lowered body that carries in-scope objects.
  for s in body:
    case s.kind
    of stInstr:
      if s.ik == ikMayLongjmp and s.b.len > 0: acc.add s
    of stIf: collectLongjmps(s.thenBody, acc); collectLongjmps(s.elseBody, acc)
    of stLoop: collectLongjmps(s.loopBody, acc)
    of stSwitch:
      for cs in s.cases: collectLongjmps(cs, acc)
    of stTry:
      collectLongjmps(s.tryBody, acc)
      for h in s.handlers: collectLongjmps(h, acc)
    of stLabel: discard

proc trivialDestructors(idx: CXIndex, path: string, args: seq[string], text: string,
                        types: seq[string]): HashSet[string] =
  ## Which of these class types have a trivial destructor, answered by clang itself: the file is
  ## parsed again with one `__is_trivially_destructible(T)` constant per type appended, and each
  ## constant is evaluated. libclang does not expose the members of a template instantiation
  ## (`std::vector<int>`), so a structural answer would have to guess. A type whose constant
  ## does not evaluate is left out — it counts as non-trivial.
  var probe = text & "\nnamespace __koichiro_probe {\n"
  for i, t in types:
    probe.add "constexpr bool t" & $i & " = __is_trivially_destructible(" & t & ");\n"
  probe.add "}\n"
  var unsaved = CXUnsavedFile(filename: path.cstring, contents: probe.cstring,
                              length: probe.len.culong)
  var cargs = allocCStringArray(args)
  defer: deallocCStringArray(cargs)
  let tu = clang_parseTranslationUnit(idx, path.cstring, cargs, args.len.cint, addr unsaved, 1, 0)
  if tu.isNil: return
  defer: clang_disposeTranslationUnit(tu)
  for ns in collectChildren(clang_getTranslationUnitCursor(tu)):
    if spelling(ns) != "__koichiro_probe": continue
    for v in collectChildren(ns):
      let name = spelling(v)
      if name.len < 2 or name[0] != 't': continue
      var i = -1
      try: i = parseInt(name[1 .. ^1])
      except ValueError: continue
      if i < 0 or i >= types.len: continue
      let r = clang_Cursor_Evaluate(v)
      if r.isNil: continue
      if int(clang_EvalResult_getKind(r)) == 1 and clang_EvalResult_getAsLongLong(r) == 1:
        result.incl types[i]
      clang_EvalResult_dispose(r)

proc keepNontrivialLocals(ctx: Ctx, idx: CXIndex, path: string, args: seq[string],
                          text: string) =
  ## Drop, from every possible longjmp, the in-scope objects whose destructor is trivial — a jump
  ## that skips nothing is not undefined behaviour. What remains is what the jump skips.
  var sites: seq[Stmt]
  for f in ctx.prog.funcs & ctx.prog.reached: collectLongjmps(f.body, sites)
  for h in ctx.prog.headers:
    for f in h.funcs: collectLongjmps(f.body, sites)
  for b in ctx.lambdaBodies.values: collectLongjmps(b, sites)
  if sites.len == 0: return
  var types: seq[string]
  for s in sites:
    for entry in s.b.splitLines:
      let f = entry.split('\t')
      if f.len == 4 and not f[1].startsWith("!") and f[1] notin types: types.add f[1]
  let trivial = (if types.len > 0: trivialDestructors(idx, path, args, text, types)
                 else: initHashSet[string]())
  for s in sites:
    var kept = ""
    for entry in s.b.splitLines:
      let f = entry.split('\t')
      if f.len != 4 or f[1] in trivial: continue
      kept.add f[0] & "\t" & f[3] & "\t" & f[2] & "\n"   # what the user wrote, for the message
    s.b = kept

proc funcParams(c: CXCursor): seq[tuple[name, key: string]] =
  ## Ordered parameter (display name, USR) pairs of a function declaration.
  for k in collectChildren(c):
    if clang_getCursorKind(k) == ckParmDecl:
      result.add (spelling(k), usr(k))

proc pointerParams(c: CXCursor): seq[tuple[name, key: string]] =
  ## Pointer parameters only (`T *`), for seeding the undeclared-incoming-pointer
  ## origin (intake-side default-red). Non-pointer params carry no release obligation.
  for k in collectChildren(c):
    if clang_getCursorKind(k) == ckParmDecl and isPointerType(k):
      result.add (spelling(k), usr(k))

proc unsignedIntParamKeys(c: CXCursor): HashSet[string] =
  ## USRs of the function's UNSIGNED-integer parameters. The INVARIANT init/establish
  ## check (slice 4) consults this so `field = 0` can establish `field <= size` only
  ## when the size operand is unsigned (hence `>= 0`, so `0 <= size`).
  for k in collectChildren(c):
    if clang_getCursorKind(k) == ckParmDecl and isUnsignedInteger(k):
      result.incl usr(k)

proc recordContractDecl(ctx: var Ctx, fn: FuncSig, fkey, kw, param: string,
                        viaOverlay: bool) =
  ## Keep the resolved contract in the program's publishable contract surface. The same
  ## (function, effect, parameter) can be bound more than once — a declaration and its
  ## definition, or an overload set under one by-name contract — so entries are merged, and
  ## `hasBody` is the OR: seeing the implementation once is what makes verification possible.
  for c in ctx.prog.contracts.mitems:
    if c.fn == fkey and c.effect == kw and c.param == param:
      if fn.hasBody:
        c.hasBody = true
        c.file = fn.file      # prefer the definition's site: that is what was checked
        c.line = fn.line
      return
  var positions: seq[int]
  for i, p in fn.params:
    if param.len > 0 and (p.name == param or param == "$" & $(i + 1)): positions.add i
  # the parameter by position, with what the contract names behind it: `*p`, `p->f`, `p[2]`
  var at = ""
  let star = (if param.startsWith("*"): "*" else: "")
  let named = param[star.len .. ^1].strip
  var stop = 0
  while stop < named.len and named[stop] in IdentChars + {'$'}: inc stop
  for i, p in fn.params:
    if stop > 0 and (p.name == named[0 ..< stop] or named[0 ..< stop] == "$" & $(i + 1)):
      at = star & "$" & $(i + 1) & named[stop .. ^1]
  ctx.prog.contracts.add ContractDecl(fn: fkey, effect: kw, param: param, positions: positions,
                                      file: fn.file, line: fn.line, external: not fn.isStatic,
                                      symbol: fn.usr, at: at,
                                      hasBody: fn.hasBody, viaOverlay: viaOverlay)

proc applyContract(ctx: var Ctx, fn: FuncSig, kw, param: string,
                   globalUsr: Table[string, string],
                   viaOverlay = false): bool {.discardable.} =
  ## Bind ONE contract keyword + parameter name to one function signature, populating the
  ## resolved stores (argContracts / bodyContracts / ownsOut / returnContracts / funcFlags /
  ## funcFreesGlobal). Shared by both declaration forms — the inline `@frees(p)` above a
  ## declaration and the by-name `@contract F { frees: p }` — so the two cannot drift: a
  ## contract declared from an overlay carries the same body obligation, and is verified
  ## against the body exactly as the inline one is. Returns true if the named parameter (or
  ## global) matched, so the caller can say when a declaration found no subject.
  let ac = lookupArgContract(kw)
  let bc = lookupBodyContract(kw)
  let rc = lookupReturnContract(kw)
  let fl = lookupFuncFlag(kw)
  let fkey = (if fn.qual.len > 0: fn.qual else: fn.name)   # a member function's contracts live under `Class::method`
  var boundOut = false   # `@owns(p)` bound to a parameter: an out-param, not a return contract
  # An EMPTY param names no parameter — `@owns` on its own is a return contract, `@must_use` /
  # `@nothrow` are whole-function flags. Without this guard the empty name matched an UNNAMED
  # parameter (`char *make(int);` — the normal style in a C header), which bound `@owns` as an
  # out-parameter contract and dropped the return contract: the factory's result was not owned
  # and its leak went unreported. A false GREEN on the commonest way to declare a C prototype.
  if (ac.has or bc.has) and param.len > 0:
    # An arg contract may name a sub-object of the parameter, which the callee acts on:
    #   `@frees(*p)`  — the POINTEE of an out-parameter (`T**`); a `&var` arg transfers `var`.
    #   `@frees(p.f)` / `@frees(p->f)` — a struct FIELD; a struct-var arg transfers `arg.f`.
    # `accessor` carries "*" or the field name ("" = the arg itself). Match on the base name,
    # and skip the body-side obligation for an accessor form (verifying `free(*p)` / `free(p.f)`
    # inside the callee is future work — the callsite transfer is what the detection needs).
    var accessor = ""
    var pname = param
    if pname.startsWith("*"):
      accessor = "*"; pname = pname[1 .. ^1].strip
    elif '[' in pname:
      # `@frees(arr[2])`: the constant ELEMENT of an array parameter (accessor "[2]")
      let lb = pname.find('[')
      accessor = pname[lb .. ^1].strip; pname = pname[0 ..< lb].strip
    else:
      let sep = (if "->" in pname: pname.find("->") else: pname.find('.'))
      if sep > 0:
        let step = (if pname[sep] == '-': 2 else: 1)
        accessor = pname[sep + step .. ^1].strip; pname = pname[0 ..< sep].strip
    # A parameter may be named by POSITION (`$1`, 1-based) instead of by name. C headers are
    # written with unnamed parameters more often than not — ImageMagick declares
    # `DestroyKernelInfo(KernelInfo *)` — and the call sites that need the contract are in files
    # that see only that prototype. Without positions, a by-name contract could not reach them.
    var positional = -1
    block asPosition:
      let digits = (if pname.startsWith("$"): pname[1 .. ^1] else: pname)
      if digits.len > 0 and digits.allCharsInSet({'0'..'9'}):
        positional = parseInt(digits) - 1
    proc bindAt(ctx: var Ctx, idx: int) =
      if ac.has and (idx, ac.instr, accessor) notin ctx.argContracts.getOrDefault(fkey, @[]):
        ctx.argContracts.mgetOrPut(fkey, @[]).add (idx, ac.instr, accessor)
      if ac.has and ac.instr == ikOwnsOut:
        ctx.ownsOut.mgetOrPut(fkey, @[]).add (idx, accessor)
      # The ACCESSOR forms seed the body too, on the slot the contract names: `@frees(*p)` on
      # the `T**` out-parameter sink, `@frees(p.f)` on a struct field. Without that the contract
      # was visible at the callsite only — the callee's own `free(*p)` had nothing to discharge
      # and read as an unaccounted release, and a declared release could not be VERIFIED there.
      if bc.has and (idx, bc.instr, accessor) notin ctx.bodyContracts.getOrDefault(fkey, @[]):
        ctx.bodyContracts.mgetOrPut(fkey, @[]).add (idx, bc.instr, accessor)
      # `@moves` / `@adopts` open the same obligation as `@frees`; the finding names the contract
      if bc.has and kw in ["@moves", "@adopts"]:
        ctx.takenBy[fkey & "|" & $idx & "|" & accessor] = kw[1 .. ^1]
    if positional >= 0:
      if positional < fn.params.len:
        result = true
        ctx.bindAt(positional)
        if ac.has and ac.instr == ikOwnsOut: boundOut = true
    else:
      for idx, p in fn.params:
        if p.name == pname:
          result = true
          ctx.bindAt(idx)
          if ac.has and ac.instr == ikOwnsOut: boundOut = true
    if not result and accessor.len == 0 and ac.has and ac.instr == ikFree and
       pname in globalUsr:
      # `@frees(g)` where `g` is a file-scope GLOBAL, not a parameter: the function releases a
      # module-global handed to it through that global (the static-global source/sink form,
      # Juliet _45). Record it as a global free effect; every call to the fn frees the global's
      # origin in the caller (which `g = data` aliased there). No parameter carries it.
      ctx.funcFreesGlobal.mgetOrPut(fkey, @[]).add (globalUsr[pname], pname)
      result = true
  if rc.has and not boundOut: ctx.returnContracts[fkey] = ReturnContract(kind: rc.kind)
  if fl.has:
    if fl.name == "nothrow": ctx.nothrowFuncs.incl fkey
    elif fl.name == "longjmps": ctx.longjmpFuncs.incl fkey
    elif fl.name == "longjmps_to":
      ctx.longjmpFuncs.incl fkey
      ctx.longjmpTargets[fkey] = param.strip
    else: ctx.funcFlags.incl fkey
  if param.len == 0: result = true   # a whole-function contract has no parameter to match
  if result: ctx.recordContractDecl(fn, fkey, kw, param, viaOverlay)

proc collectFileScopeVars(tu: CXTranslationUnit): Table[string, string] =
  ## File-scope variable NAME -> USR, so `@frees(g)` naming a global rather than a parameter can
  ## be resolved to the object it names.
  ##
  ## "File scope" includes what a `namespace` or an `extern "C"` block encloses: those are
  ## containers, not scopes that hide a name from the file's annotations. Walking only the
  ## translation unit's immediate children found C's globals and none of C++'s — every Juliet
  ## testcase wraps its globals in a namespace — so a `@frees(g)` contract on a sink that
  ## releases through a module global bound to nothing, and the release went unseen at every
  ## caller. Function bodies are NOT descended into: a local is not a file-scope name.
  result = initTable[string, string]()
  proc gv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    case clang_getCursorKind(c)
    of ckVarDecl:
      cast[ptr Table[string, string]](client)[][spelling(c)] = usr(c)
      return cvrContinue
    of ckNamespace, ckLinkageSpec, ckUnexposedDecl:
      return cvrRecurse
    else: return cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(tu), gv, addr result)

proc resolveContracts(ctx: var Ctx) =
  ## Generic binding pass for every registered ownership contract. For each raw
  ## annotation site, find the function it documents — the nearest declaration at
  ## or below it within a 2-line window, in the same file — then populate the
  ## resolved stores by the keyword's registered category:
  ##   * arg / body contracts (`@frees`/`@moves`/`@borrows`) match the annotation's
  ##     param name to a parameter index of that function.
  ##   * return contracts (`@owns`/`@arena_alloc`) and func flags (`@must_use`)
  ##     bind to the function itself (no param).
  ## This single pass replaces the per-annotation resolve procs; a new contract is
  ## a one-line registration in annotations/ (see registry.nim) with no edit here.
  ## The binding itself lives in `applyContract`, shared with the by-NAME form
  ## (`@contract F { … }`, resolveNamedContracts) so the two cannot drift.
  var globalUsr = collectFileScopeVars(ctx.tu)
  for kw, sites in ctx.rawAnn:
    let fl = lookupFuncFlag(kw)
    for site in sites:
      if fl.has and fl.name == "nothrow" and site.param.len > 0:
        ctx.nothrowFuncs.incl site.param.strip   # `@nothrow(name)`: vouch by name, no binding
        continue
      if fl.has and fl.name == "longjmps" and site.param.len > 0:
        ctx.longjmpFuncs.incl site.param.strip   # `@longjmps(name)`: declare by name, no binding
        continue
      var bestLine = high(int)
      var best = -1
      for i, fn in ctx.funcSigs:
        if fn.file == site.file and fn.line >= site.line and
           fn.line <= site.line + annBindWindow and fn.line < bestLine:
          bestLine = fn.line; best = i
      if best < 0: continue
      discard ctx.applyContract(ctx.funcSigs[best], kw, site.param, globalUsr)

proc resolveNamedContracts(ctx: var Ctx) =
  ## Bind every `@contract <Fn> { … }` to the signatures of that name. The by-NAME form exists
  ## because the inline annotations have to sit above a declaration, and a project koichiro may not
  ## edit offers nowhere to put one; this form lives in a comment-only overlay header instead.
  ## It goes through exactly the same binding as the inline form — including the BODY obligation,
  ## so a `frees:` contract on a function whose body is in this translation unit is still
  ## verified against it (CONTRACT_NOT_HONORED if it does not free). Not a suppression switch.
  ##
  ## A name this translation unit never declares is silently skipped: one overlay covers a whole
  ## project, and most of it is irrelevant to any single file. A name it DOES declare, with a
  ## parameter the signature does not have, is an advisory — the boundary it was meant to clear
  ## simply stays RED, which is the safe direction, and the advisory says why.
  ##
  ## The name is matched against every signature that carries it, so a C++ OVERLOAD SET all
  ## takes the same contract (`Class::method` selects a member function, but not one overload of
  ## it). Where that is wrong, the inline form still binds to one declaration.
  if ctx.namedContracts.len == 0: return
  var globalUsr = collectFileScopeVars(ctx.tu)
  for nc in ctx.namedContracts:
    if nc.kw == "@nothrow" and nc.param.len == 0:
      ctx.nothrowFuncs.incl nc.fn          # vouch by name; no signature needed
      continue
    if nc.kw in ["@invalidates", "@preserves", "@returns_into"]: continue   # bound in resolveRefs
    if nc.kw == "@longjmps":
      ctx.longjmpFuncs.incl nc.fn          # a library function, declared by name
      if nc.param.len > 0: ctx.longjmpTargets[nc.fn] = nc.param   # `longjmps: <jmp_buf>`
      continue
    var sawFn = false
    var matched = false
    for fn in ctx.funcSigs:
      if fn.name != nc.fn and fn.qual != nc.fn: continue
      sawFn = true
      if ctx.applyContract(fn, nc.kw, nc.param, globalUsr, viaOverlay = true): matched = true
    if sawFn and nc.param.len > 0 and not matched:
      ctx.prog.advisories.add Advisory(line: 0, code: "CONTRACT_UNBOUND",
        msg: "`@contract " & nc.fn & "` names '" & nc.param & "', but '" & nc.fn &
             "' has no such parameter here — the contract is not applied, so the boundary it " &
             "was meant to declare stays uncontracted. Check the parameter name against the " &
             "declaration koichiro sees.")

proc bindSharedContracts(ctx: var Ctx) =
  ## Bind what other files of the run declare about functions this one has only a prototype of.
  ## The contracts are the other file's: they are not recorded as declared here.
  var defined = initHashSet[string]()
  var named = initTable[string, HashSet[string]]()       # the key contracts are stored under -> USRs
  template key(fn: FuncSig): string = (if fn.qual.len > 0: fn.qual else: fn.name)
  for fn in ctx.funcSigs:
    if fn.hasBody or fn.isStatic: defined.incl fn.usr
    named.mgetOrPut(key(fn), initHashSet[string]()).incl fn.usr
  for fn in ctx.funcSigs:
    if fn.usr.len > 0 and fn.usr notin defined: ctx.prog.prototypes.incl fn.usr
  if ctx.shared.isEmpty: return
  let missing = ctx.shared.missingIn(ctx.prog.contracts, toSeq(ctx.prog.resources.values),
                                     ctx.prog.prototypes)
  let declaredHere = ctx.prog.contracts
  var globals = initTable[string, string]()
  for c in missing.contracts:
    for fn in ctx.funcSigs:
      # contracts are stored by name: with overloads in view, one of them cannot be singled out
      if fn.usr != c.symbol or named[key(fn)].len != 1: continue
      ctx.applyContract(fn, c.effect, c.at, globals)
      break
  ctx.prog.contracts = declaredHere
  for f in missing.deepFrees: ctx.prog.deepFrees.incl f
  for r in missing.families:
    var r = r
    while r.name in ctx.prog.resources: r.name.add "'"
    ctx.prog.resources[r.name] = r
    if r.linkId.len > 0: ctx.linkFields.incl r.linkId
    for f in r.allocIds & r.reallocIds: ctx.customAllocRes[f] = r.name
    for f in r.reallocIds: ctx.customRealloc.incl f
    for f in r.freeIds: ctx.deallocators.incl f
    for f in r.nullingFreeIds: ctx.freeReturnsNull.incl f

proc definedAfterMove(ctx: Ctx, t0: CXType): bool =
  ## Is an object of this type in a state the language or a checked declaration defines once
  ## it has been moved from? A scalar, a pointer or plain old data keeps its value; a
  ## `unique_ptr` / `shared_ptr` is empty by the standard; a class declared `@valid_after_move`
  ## says so itself. Any other class is left "valid but unspecified".
  var t = clang_getCanonicalType(t0)
  while true:
    let el = clang_getCanonicalType(clang_getArrayElementType(t))
    if el.kind == 0: break                           # not an array
    t = el
  if t.kind != 105: return true                      # 105: a record (class / struct)
  if clang_isPODType(t) != 0: return true
  let name = raiiBaseName($clang_getTypeSpelling(t))
  name in ["unique_ptr", "shared_ptr"] or name in ctx.validAfterMoveTypes

proc sourceField(e: CXCursor, param: string): tuple[has: bool, field: CXCursor] =
  ## `other.f` / `other->f` for the move operation's source parameter `other`.
  let u = unwrap(e)
  if clang_getCursorKind(u) == ckMemberRefExpr:
    let kids = collectChildren(u)
    if kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr and
       referencedUsr(unwrap(kids[0])) == param:
      return (true, clang_getCursorReferenced(u))
  (false, u)

proc moveLeavesDefined(ctx: Ctx, cls: CXCursor, op: CXCursor): string =
  ## Does this move constructor / move assignment leave its source in a defined state? ""
  ## when it does, else the reason it cannot be established. Established means: no field
  ## whose type is unspecified after a move is moved from without being assigned again (at
  ## the top level of the body, after the move), and the source is never handed on whole or
  ## by a reference something else could move through.
  proc fieldsUndefined(ctx: Ctx, cls: CXCursor): string =
    for ch in collectChildren(cls):
      if clang_getCursorKind(ch) == ckCXXBaseSpecifier and
         not ctx.definedAfterMove(clang_getCursorType(ch)):
        return "its base class '" & spelling(ch) & "' is unspecified after a move"
      if clang_getCursorKind(ch) == ckFieldDecl and
         not ctx.definedAfterMove(clang_getCursorType(ch)):
        return "member '" & spelling(ch) & "' is of a type that is unspecified after a move"
    ""
  if clang_CXXMethod_isDefaulted(op) != 0:
    let why = ctx.fieldsUndefined(cls)
    return (if why.len > 0: "the defaulted move moves each member, and " & why else: "")
  let def = clang_getCursorDefinition(op)
  if isNull(def): return "its body is not in the analysed sources"
  let parts = collectChildren(def)
  var param = ""
  for ch in parts:
    if clang_getCursorKind(ch) == ckParmDecl: param = usr(ch)
  if parts.len == 0 or clang_getCursorKind(parts[^1]) != ckCompoundStmt or param.len == 0:
    return "its body is not in the analysed sources"
  var pending: seq[string]                           # moved-from members, in source order
  var why = ""
  proc isStd(c: CXCursor): bool = "@N@std@" in referencedUsr(c)
  proc scan(ctx: Ctx, c: CXCursor, top: bool, param: string, pending: var seq[string],
            why: var string) =
    let e = unwrap(c)
    let k = clang_getCursorKind(e)
    if k == ckDeclRefExpr and referencedUsr(e) == param:
      if why.len == 0: why = "it hands the source object on whole"
      return
    if k == ckMemberRefExpr and sourceField(e, param).has: return   # a member, read in place
    if k == ckCallExpr:
      let kids = collectChildren(e)
      let name = spelling(e)
      if name == "move" and isStd(e) and clang_Cursor_getNumArguments(e) == 1 and kids.len >= 2:
        let sf = sourceField(kids[1], param)
        if sf.has:
          if not ctx.definedAfterMove(clang_getCursorType(sf.field)) and
             spelling(sf.field) notin pending: pending.add spelling(sf.field)
          return
      if name == "swap" and isStd(e):
        # the member takes the value the other operand held: a value, not a moved-from state
        for kid in kids:
          if not sourceField(kid, param).has: ctx.scan(kid, false, param, pending, why)
        return
      # `other.f = v`, and for the standard library's classes `other.f.clear()` and the like
      if kids.len >= 1:
        var target = sourceField(kids[0], param)
        if not target.has and clang_getCursorKind(unwrap(kids[0])) == ckMemberRefExpr:
          let inner = collectChildren(unwrap(kids[0]))
          if inner.len >= 1: target = sourceField(inner[0], param)
        if target.has and (name == "operator=" or (name in movedValueResets and isStd(e))):
          if top:
            let at = pending.find(spelling(target.field))
            if at >= 0: pending.delete at
          for i in 1 ..< kids.len: ctx.scan(kids[i], false, param, pending, why)
          return
      # a member handed to something that takes it by a reference it could move through
      let decl = clang_getCursorReferenced(e)
      let na = int(clang_Cursor_getNumArguments(e))
      for i in 0 ..< na:
        let sf = sourceField(clang_Cursor_getArgument(e, cuint(i)), param)
        if not sf.has or ctx.definedAfterMove(clang_getCursorType(sf.field)): continue
        let pt = clang_getCursorType(clang_Cursor_getArgument(decl, cuint(i)))
        let spelled = $clang_getTypeSpelling(clang_getCanonicalType(pt))
        if pt.kind in [cint(103), cint(104)] and not spelled.startsWith("const "):
          if why.len == 0:
            why = "it hands member '" & spelling(sf.field) & "' to '" & name &
                  "' by a reference that could move from it"
    if k == ckBinaryOperator and top:
      # `other.f = v` on a scalar or pointer member: a plain assignment
      let kids = collectChildren(e)
      if kids.len == 2 and sourceField(kids[0], param).has:
        ctx.scan(kids[1], false, param, pending, why)
        return
    for ch in collectChildren(e): ctx.scan(ch, false, param, pending, why)
  for i, part in parts:
    if clang_getCursorKind(part) == ckParmDecl: continue
    if i == parts.high:
      for st in collectChildren(part): ctx.scan(st, true, param, pending, why)
    else:
      ctx.scan(part, false, param, pending, why)
  if why.len > 0: return why
  if pending.len > 0:
    return "it moves from member '" & pending[0] & "' and does not assign it again afterwards"
  ""

proc validAfterMoveReason(ctx: Ctx, cls: CXCursor): string =
  ## Why a class declared `@valid_after_move` cannot be shown to be so; "" when it can. Every
  ## move operation the class has must leave its source defined. A class that declares none
  ## is moved member by member (or copied), so each member's own type must be defined.
  var found = false
  for ch in collectChildren(cls):
    let k = clang_getCursorKind(ch)
    if k != ckConstructor and not (k == ckCXXMethod and spelling(ch) == "operator="): continue
    var params: seq[CXCursor]
    for pc in collectChildren(ch):
      if clang_getCursorKind(pc) == ckParmDecl: params.add pc
    if params.len != 1 or clang_getCanonicalType(clang_getCursorType(params[0])).kind != 104:
      continue                                       # 104: an rvalue reference
    found = true
    let why = ctx.moveLeavesDefined(cls, ch)
    if why.len > 0:
      return (if k == ckConstructor: "its move constructor" else: "its move assignment") &
             " does not establish it: " & why
  if not found:
    for ch in collectChildren(cls):
      let k = clang_getCursorKind(ch)
      if k in {ckCXXBaseSpecifier, ckFieldDecl} and
         not ctx.definedAfterMove(clang_getCursorType(ch)):
        return "it declares no move operation, so its members are moved one by one, and '" &
               spelling(ch) & "' is of a type that is unspecified after a move"
  ""

proc resolveRaiiTypes(ctx: var Ctx) =
  ## Bind each `@raii` marker to the class / struct / union / class template declared at or
  ## below it (nearest, within annBindWindow, same file): instances of that type OWN a resource
  ## their destructor releases at scope exit (unique_ptr / KIR's kir_owned_scalar). This is a
  ## DECLARED contract about the type — koichiro trusts the RAII release the class promises, it does
  ## not infer it from the class body. The bound bare class name feeds the local-decl lowering.
  ctx.raiiTypes = initHashSet[string]()
  ctx.structOwnerFields = initTable[string, seq[tuple[name, cls: string]]]()
  # std::unique_ptr is a BUILT-IN owner — a fixed vocabulary item like malloc/free, not an
  # inference: its destructor releases, std::move transfers, .get()/.release() are the seam.
  ctx.raiiTypes.incl "unique_ptr"
  # std::shared_ptr likewise: the last handle's destructor releases, std::move transfers (the
  # source is empty — use-after-move), a COPY is a second live handle (not a move), .get() is
  # the borrow seam. The template arguments (a custom deleter) are not the owner's identity.
  ctx.raiiTypes.incl "shared_ptr"
  # A standard-library value some `std::move` names (see `collectMoveCandidates`).
  ctx.raiiTypes.incl movedValueType
  for n in ctx.raiiNames: ctx.raiiTypes.incl n      # `@raii(Name)`: declared by name
  var decls: seq[tuple[file: string, line: int, name: string, cur: CXCursor]]
  proc rv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k == ckStructDecl or k == ckClassDecl or k == ckClassTemplate or k == ckUnionDecl:
      cast[ptr seq[tuple[file: string, line: int, name: string, cur: CXCursor]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), spelling(c), c)
      return cvrContinue
    if k == ckNamespace or k == ckLinkageSpec or k == ckUnexposedDecl: return cvrRecurse
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), rv, addr decls)
  for site in ctx.raiiSites:
    var bestLine = high(int)
    var best = ""
    for d in decls:
      if d.file == site.file and d.line >= site.line and d.line <= site.line + annBindWindow and
         d.line < bestLine and d.name.len > 0:
        bestLine = d.line; best = d.name
    if best.len > 0: ctx.raiiTypes.incl best
  ctx.validAfterMoveTypes = ctx.validAfterMoveNames
  for site in ctx.validAfterMoveSites:
    var bestLine = high(int)
    var best = ""
    for d in decls:
      if d.file == site.file and d.line >= site.line and d.line <= site.line + annBindWindow and
         d.line < bestLine and d.name.len > 0:
        bestLine = d.line; best = d.name
    if best.len > 0: ctx.validAfterMoveTypes.incl best
  # `@valid_after_move` is a claim about the class's move operations, and it is checked against
  # them. A class it cannot be shown for is followed like any other, with the reason given;
  # dropping one can undo another that relied on it, so repeat until nothing changes.
  var dropped = true
  while dropped:
    dropped = false
    for d in decls:
      if d.name notin ctx.validAfterMoveTypes or
         clang_isCursorDefinition(d.cur) == 0: continue
      let why = ctx.validAfterMoveReason(d.cur)
      if why.len == 0: continue
      ctx.validAfterMoveTypes.excl d.name
      dropped = true
      ctx.prog.advisories.add Advisory(line: d.line, code: "VALID_AFTER_MOVE_NOT_ESTABLISHED",
        msg: "'" & d.name & "' is declared @valid_after_move, but " & why &
             " — a moved-from '" & d.name & "' is still treated as unspecified")
  var defined = initHashSet[string]()
  for d in decls:
    if clang_isCursorDefinition(d.cur) != 0: defined.incl d.name
  var declared: seq[string]
  for name in ctx.validAfterMoveTypes: declared.add name
  for name in declared:
    if name in defined: continue
    ctx.validAfterMoveTypes.excl name
    ctx.prog.advisories.add Advisory(line: 0, code: "VALID_AFTER_MOVE_NOT_ESTABLISHED",
      msg: "'" & name & "' is declared @valid_after_move, but no definition of the class is " &
           "in the analysed sources — a moved-from '" & name & "' is still treated as unspecified")
  # Owner FIELDS: a struct / class whose fields include an owner type (an `@raii` class or the
  # built-in unique_ptr) HOLDS those owners — a local / parameter of that struct carries one RAII
  # origin per owner field, all released by the struct's destructor. One level deep.
  for d in decls:
    if d.name.len == 0: continue
    for ch in collectChildren(d.cur):
      if clang_getCursorKind(ch) != ckFieldDecl: continue
      let ft = ctx.ownerTypeName(ch).name
      if ft in ctx.raiiTypes:
        ctx.structOwnerFields.mgetOrPut(d.name, @[]).add (spelling(ch), ft)

proc collectBlocks(ctx: Ctx): seq[tuple[file: string, first, last: int]] =
  ## Every statement inside a function body that a `@koichiro` marker can cover: a compound
  ## statement and the control-flow statements that own one. Their line ranges are what
  ## block-level adoption is expressed in.
  var found: seq[tuple[file: string, first, last: int]]  # a closure cannot capture `var ctx`
  proc walk(n: CXCursor) =
    let k = clang_getCursorKind(n)
    if k in [ckCompoundStmt, ckIfStmt, ckForStmt, ckWhileStmt, ckDoStmt, ckSwitchStmt,
             ckCXXForRangeStmt, ckCXXTryStmt]:
      let f = fileOf(clang_getCursorLocation(n))
      if f.len > 0: found.add (file: f, first: startLine(n), last: endLine(n))
    for ch in collectChildren(n): walk(ch)
  for top in collectChildren(clang_getTranslationUnitCursor(ctx.tu)):
    walk(top)
  found

proc resolveKoichiroCoverage(ctx: var Ctx) =
  ## Bind each `@koichiro` opt-in marker to what it covers, at the granularity it was written at:
  ##   * the nearest FUNCTION at/below it within a 2-line window — function-level opt-in;
  ##   * failing that, the nearest STATEMENT at/below it in the same window — BLOCK-level
  ##     opt-in, for adopting one part of a function too large to clean up at once. The
  ##     findings inside that line range are kept while the rest of the function stays
  ##     neutral, and the function does NOT count as adopted: the coverage numbers must not
  ##     claim a function is under discipline when only a block of it is.
  ##   * failing both (a marker at the top of a file), file-level: every function in the TU.
  ctx.prog.coveredFuncs = initHashSet[string]()
  let blocks = ctx.collectBlocks()
  for site in ctx.koichiroSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i          # hasBody: a bare PROTOTYPE is not a coverage
    if best >= 0:
      ctx.prog.coveredFuncs.incl ctx.funcSigs[best].name       # target - binding to it
      continue
    var blkLine = high(int)
    var blk = -1
    for i, b in blocks:
      if b.file != site.file or b.first < site.line: continue
      if b.first > site.line + annBindWindow: continue
      # the NEAREST block below the marker, and the widest one starting on that line (an
      # `if` and its body start together; the marker means the whole statement)
      if b.first < blkLine or (b.first == blkLine and blk >= 0 and b.last > blocks[blk].last):
        blkLine = b.first; blk = i
    if blk >= 0: ctx.prog.coveredBlocks.add blocks[blk]
    else: ctx.prog.allCovered = true   # file-level marker (no function or block just below)

proc resolveSpatialCoverage(ctx: var Ctx) =
  ## Bind each `@spatial` opt-in marker to the function it covers, exactly like
  ## resolveKoichiroCoverage but for the independent bounds axis.
  ctx.prog.spatialFuncs = initHashSet[string]()
  for site in ctx.spatialSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i
    if best >= 0: ctx.prog.spatialFuncs.incl ctx.funcSigs[best].name
    else: ctx.prog.spatialAll = true   # file-level marker

proc resolveFieldPathExpr(byName: Table[string, string], expr: string):
    tuple[ok: bool, key, disp: string] =
  ## TYPE-CONFUSION: resolve a `@variant` operand — a possibly-NESTED field path `n->u.i`
  ## (keyed `<n-USR>::u.i`), a one-level `n->tag`, or a bare name — matching deepMemberKey.
  let arrow = expr.find("->")
  if arrow >= 0:
    let baseN = expr[0 ..< arrow].strip
    let path = expr[arrow + 2 .. ^1].strip       # `u.i` / `tag`
    if baseN notin byName or path.len == 0: return (false, "", "")
    (true, byName[baseN] & "::" & path, expr)
  else:
    if expr notin byName: return (false, "", "")
    (true, byName[expr], expr)

proc resolveInvLValue(byName: Table[string, string], expr: string):
    tuple[ok: bool, key, disp: string] =
  ## Resolve an `@invariant` / `@counted_by` / `@guarded_by` operand — a one-level field path
  ## `base->field` (keyed `<base-USR>::field`, the same key its writes / a bound on it use) or
  ## a bare parameter name — to its identity key + display. ok=false for anything else.
  if expr.contains("->"):
    let parts = expr.split("->")
    if parts.len != 2: return (false, "", "")
    let baseN = parts[0].strip
    let fld = parts[1].strip
    if baseN notin byName: return (false, "", "")
    (true, byName[baseN] & "::" & fld, expr)
  else:
    if expr notin byName: return (false, "", "")
    (true, byName[expr], expr)

proc resolveThreadsafeCoverage(ctx: var Ctx) =
  ## Bind each `@threadsafe` opt-in marker to the function it covers (the lock-discipline
  ## axis), exactly like resolveSpatialCoverage.
  ctx.prog.concurrentFuncs = initHashSet[string]()
  for site in ctx.concurrentSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i
    if best >= 0: ctx.prog.concurrentFuncs.incl ctx.funcSigs[best].name
    else: ctx.prog.concurrentAll = true   # file-level marker

proc resolveInitCoverage(ctx: var Ctx) =
  ## Bind each `@initcheck` opt-in marker to the function it covers (definite-assignment axis),
  ## exactly like resolveSpatialCoverage.
  ctx.prog.initFuncs = initHashSet[string]()
  for site in ctx.initSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i
    if best >= 0: ctx.prog.initFuncs.incl ctx.funcSigs[best].name
    else: ctx.prog.initAll = true   # file-level marker

proc resolveTypecheckCoverage(ctx: var Ctx) =
  ## Bind each `@typecheck` opt-in marker to the function it covers (type-confusion axis).
  ctx.prog.typecheckFuncs = initHashSet[string]()
  for site in ctx.typecheckSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i
    if best >= 0: ctx.prog.typecheckFuncs.incl ctx.funcSigs[best].name
    else: ctx.prog.typecheckAll = true   # file-level marker

proc siteFuncName(ctx: Ctx, file: string, line: int): string =
  ## The name of the function an annotation at (file, line) binds to: the nearest function
  ## decl below it within the bind window, in the SAME file (a header prototype OR a same-file
  ## definition). Operands are resolved later against the DEFINING function's params, so a
  ## header-declared contract binds to its implementation in another TU by NAME (cross-file).
  var bestLine = high(int)
  var best = -1
  for i, fn in ctx.funcSigs:
    if fn.file == file and fn.line >= line and
       fn.line <= line + annBindWindow and fn.line < bestLine:
      bestLine = fn.line; best = i
  if best >= 0: ctx.funcSigs[best].name else: ""

proc resolveGuardedBy(ctx: var Ctx) =
  ## Bind each `@guarded_by(field: lock)` to the function below it by NAME and STORE the raw
  ## operand exprs; fnVisitor resolves them to keys against the defining function's params, so
  ## the contract binds to the implementation even in another file (cross-file).
  ctx.guardedBy = initTable[string, seq[tuple[fieldExpr, lockExpr: string]]]()
  for site in ctx.guardedBySites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    let kv = site.spec.split(':')
    if kv.len != 2: continue
    ctx.guardedBy.mgetOrPut(fn, @[]).add (kv[0].strip, kv[1].strip)

proc isFuncContainer(c: CXCursor): bool
proc bodyOf(c: CXCursor): CXCursor
proc isBody(c: CXCursor): bool

proc checkConfinedVars(ctx: var Ctx) =
  ## A `@confined` variable is used by one thread. Which threads can use it follows from the calls:
  ## a function runs on the thread that calls it, and a function a thread is started with, or whose
  ## address is taken, is the beginning of another one.
  ctx.confinedBad = initTable[string, string]()
  if ctx.confined.len == 0: return
  var calls = initTable[string, HashSet[string]]()         # caller -> called
  var uses = initTable[string, HashSet[string]]()          # variable -> functions
  var starts = initTable[string, int]()                    # entry -> how many threads (2 = many)
  var names = initTable[string, string]()
  var called = initHashSet[string]()
  proc visit(ctx: Ctx, c: CXCursor, fn: string, inLoop, asCallee: bool) =
    let k = clang_getCursorKind(c)
    let kids = collectChildren(c)
    if k == ckDeclRefExpr:
      let d = clang_getCursorReferenced(c)
      if clang_getCursorKind(d) == ckFunctionDecl:
        if asCallee:
          calls.mgetOrPut(fn, initHashSet[string]()).incl spelling(d)
          called.incl spelling(d)
        else: starts[spelling(d)] = starts.getOrDefault(spelling(d)) + (if inLoop: 2 else: 1)
      elif usr(d) in ctx.confined:
        uses.mgetOrPut(usr(d), initHashSet[string]()).incl fn
        names[usr(d)] = spelling(d)
    if k == ckCallExpr:
      for i, ch in kids: visit(ctx, ch, fn, inLoop, i == 0)
      return
    let loop = inLoop or k in [ckForStmt, ckWhileStmt, ckDoStmt]
    for ch in kids:
      visit(ctx, ch, fn, loop, asCallee and k in [ckUnexposedExpr, ckParenExpr])
  var defined: seq[tuple[name: string, isStatic: bool]]
  proc functions(ctx: Ctx, at: CXCursor) =
    for ch in collectChildren(at):
      if isFuncContainer(ch): functions(ctx, ch)
      elif isBody(bodyOf(ch)):
        defined.add (spelling(ch), clang_Cursor_getStorageClass(ch) == scStatic)
        visit(ctx, bodyOf(ch), spelling(ch), false, false)
  functions(ctx, clang_getTranslationUnitCursor(ctx.tu))
  if uses.len == 0: return
  proc reach(root: string): HashSet[string] =
    var todo = @[root]
    while todo.len > 0:
      let f = todo.pop()
      if f in result: continue
      result.incl f
      for g in calls.getOrDefault(f, initHashSet[string]()): todo.add g
  var roots: seq[tuple[what: string, many: bool, fns: HashSet[string]]]
  for e, n in starts: roots.add ("a thread started with '" & e & "'", n > 1, reach(e))
  var outside = initHashSet[string]()
  for d in defined:
    if d.name in starts: continue
    if not d.isStatic or d.name notin called:
      for f in reach(d.name): outside.incl f
  roots.add ("its callers", false, outside)
  for v, fns in uses:
    var by: seq[string]
    for r in roots:
      if (r.fns * fns).len == 0: continue
      by.add r.what
      if r.many: by.add r.what & ", more than once,"
    if by.len > 1: ctx.confinedBad[v] = by[0] & " and " & by[1] & " reach it"

proc pairSections(ctx: var Ctx, bodies: seq[tuple[file: string, first, last: int]]) =
  ## Pair each `@lock_start(name: lock)` with the `@lock_end(name)` after it in the function. One
  ## without a partner leaves open what it covers, so the file is refused.
  ctx.sections = @[]
  var open: seq[tuple[file: string, line: int, name, lock: string, body: int]]
  proc refuse(file: string, line: int, what: string) =
    raise newException(CFrontError, file & ":" & $line & ": " & what)
  for site in ctx.sectionSites:
    var body = -1
    for i, b in bodies:
      if b.file == site.file and site.line > b.first and site.line <= b.last: body = i
    if body < 0: refuse(site.file, site.line, "a lock section is written inside a function")
    if site.name.len == 0:
      refuse(site.file, site.line, (if site.start: "@lock_start needs the lock: @lock_start(lock) or @lock_start(name: lock)"
                                    else: "@lock_end needs the name its @lock_start has: @lock_end(name)"))
    if site.start:
      if site.lock.len == 0: refuse(site.file, site.line, "@lock_start(name: lock) without the lock")
      for o in open:
        if o.body == body and o.name == site.name:
          refuse(site.file, site.line, "the section '" & site.name & "' is already open here")
      open.add (site.file, site.line, site.name, site.lock, body)
    else:
      var at = -1
      for i, o in open:
        if o.body == body and o.name == site.name: at = i
      if at < 0:
        refuse(site.file, site.line, "@lock_end(" & site.name & ") without a @lock_start of that " &
               "name before it in this function")
      let o = open[at]
      ctx.sections.add (o.file, o.line, site.line, o.name, o.lock)
      open.delete(at)
  if open.len > 0:
    refuse(open[0].file, open[0].line, "@lock_start of '" & open[0].name & "' without a @lock_end(" &
           open[0].name & ") in this function")

proc collectSectionData(ctx: var Ctx) =
  ## The fields and variables without a declaration of their own that each section uses. A named
  ## section is one protection wherever it appears, so within a file its name has to mean one lock.
  ctx.sectionData = initTable[string, seq[tuple[lock, key: string]]]()
  if ctx.sections.len == 0: return
  ctx.curLockNames = ctx.globalVars
  ctx.curGuarded = initTable[string, tuple[disp, lockKey, lockDisp: string]]()
  proc declNamed(at: CXCursor, name: string, found: var seq[CXCursor]) =
    for ch in collectChildren(at):
      if clang_getCursorKind(ch) in [ckParmDecl, ckVarDecl] and spelling(ch) == name: found.add ch
      declNamed(ch, name, found)
  proc identity(ctx: Ctx, inFn: bool, fn, at: CXCursor, lock: string): string =
    ## What the lock is, as far as it can be told in another file: a class or a global by itself,
    ## a member by the field of the struct it belongs to (`s->inner.lock` is the field `lock` of
    ## the struct `inner` is). A lock that cannot be told this way is unlike any other, so that a
    ## section naming it agrees with no section of another file.
    let unknown = "?" & fileOf(clang_getCursorLocation(at)) & ":" & $startLine(at) & ":" & lock
    let k = ctx.lockOperand(lock)
    if k.len > 0: return k
    var parts: seq[string]
    var word = ""
    var i = 0
    while i < lock.len:
      let ch = lock[i]
      if ch in {'a'..'z', 'A'..'Z', '0'..'9', '_'}: word.add ch
      elif ch == '.' or (ch == '-' and i + 1 < lock.len and lock[i + 1] == '>'):
        if word.len == 0: return unknown
        parts.add word
        word = ""
        if ch == '-': inc i
      elif ch != ' ': return unknown
      inc i
    if word.len == 0 or parts.len == 0: return unknown
    parts.add word
    var decls: seq[CXCursor]
    if inFn: declNamed(fn, parts[0], decls)
    if decls.len == 0:
      for ch in collectChildren(clang_getTranslationUnitCursor(ctx.tu)):
        if clang_getCursorKind(ch) == ckVarDecl and spelling(ch) == parts[0]: decls.add ch
    if decls.len == 0: return unknown
    var rec = recordOf(decls[0]).rec
    for d in decls:                  # one name for several variables: they have to be one struct
      let r = recordOf(d)
      if not r.found or usr(r.rec) != usr(rec): return unknown
    for j in 1 ..< parts.len:
      var fields: seq[CXCursor]
      for ch in collectChildren(rec):
        if clang_getCursorKind(ch) == ckFieldDecl and spelling(ch) == parts[j]: fields.add ch
      if fields.len != 1: return unknown
      let field = fields[0]
      if j == parts.len - 1: return "member " & usr(field)
      let r = recordOf(field)
      if not r.found: return unknown
      rec = r.rec
    unknown
  var fn: CXCursor
  var inFn = false
  proc visit(ctx: var Ctx, c: CXCursor) =
    let (outer, wasIn) = (fn, inFn)
    if clang_getCursorKind(c) in [ckFunctionDecl, ckCXXMethod, ckConstructor, ckDestructor,
                                  ckFunctionTemplate, ckLambdaExpr]:
      (fn, inFn) = (c, true)
    defer: (fn, inFn) = (outer, wasIn)
    if clang_getCursorKind(c) in [ckMemberRefExpr, ckDeclRefExpr]:
      let here = ctx.sectionAt(c)
      if here.found == 1 and ctx.fieldUse(c).use == fuGuarded:
        let data = usr(clang_getCursorReferenced(c))
        if data notin ctx.guardedMember:
          let one = (lock: here.name, key: ctx.lockOperand(here.lock))
          if one notin ctx.sectionData.getOrDefault(data, @[]):
            ctx.sectionData.mgetOrPut(data, @[]).add one
          let said = (name: here.name, lock: identity(ctx, inFn, fn, c, here.lock), data: data,
                      disp: spelling(c), file: fileOf(clang_getCursorLocation(c)),
                      line: startLine(c))
          if not ctx.prog.lockSections.anyIt(it.name == said.name and it.data == data and
                                             it.lock == said.lock):
            ctx.prog.lockSections.add said
    for ch in collectChildren(c): visit(ctx, ch)
  visit(ctx, clang_getTranslationUnitCursor(ctx.tu))

proc resolveLockScope(ctx: var Ctx) =
  ## The file-scope variables by name, and the `@set_once` / `@unshared` declarations.
  ctx.globalVars = initTable[string, string]()
  new ctx.lockRecords
  new ctx.lockSeen
  new ctx.lambdaOwn
  var fields: seq[tuple[file: string, line: int, usr: string]]
  proc globals(ctx: var Ctx, at: CXCursor) =
    for ch in collectChildren(at):
      let k = clang_getCursorKind(ch)
      if k == ckVarDecl: ctx.globalVars[spelling(ch)] = usr(ch)
      elif k in [ckNamespace, ckLinkageSpec, ckUnexposedDecl]: globals(ctx, ch)
  globals(ctx, clang_getTranslationUnitCursor(ctx.tu))
  ctx.unshared = initTable[string, seq[string]]()
  var bodies: seq[tuple[file: string, first, last: int]]
  proc collectBodies(at: CXCursor) =
    for ch in collectChildren(at):
      if isFuncContainer(ch): collectBodies(ch)
      else:
        let b = bodyOf(ch)
        if isBody(b):
          bodies.add (fileOf(clang_getCursorLocation(ch)), startLine(b), endLine(b))
  collectBodies(clang_getTranslationUnitCursor(ctx.tu))
  ctx.pairSections(bodies)
  for site in ctx.unsharedSites:
    if bodies.anyIt(it.file == site.file and site.line > it.first and site.line < it.last):
      raise newException(CFrontError, site.file & ":" & $site.line &
        ": @unshared is written on a function. Whether an object is shared at a statement is " &
        "followed, not declared")
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    for n in site.names.split(','): ctx.unshared.mgetOrPut(fn, @[]).add n.strip
  ctx.setOnceMember = initHashSet[string]()
  ctx.confined = initHashSet[string]()
  if ctx.setOnceSites.len == 0 and ctx.confinedSites.len == 0: return
  proc fv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if clang_getCursorKind(c) in [ckFieldDecl, ckVarDecl]:
      cast[ptr seq[tuple[file: string, line: int, usr: string]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), usr(c))
    cvrRecurse
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), fv, addr fields)
  for site in ctx.setOnceSites:
    var bestLine = high(int)
    var bestUsr = ""
    for f in fields:
      if f.file == site.file and f.line >= site.line and
         f.line <= site.line + annBindWindow and f.line < bestLine and f.usr.len > 0:
        bestLine = f.line; bestUsr = f.usr
    if bestUsr.len > 0: ctx.setOnceMember.incl bestUsr
  if ctx.confinedSites.len == 0: return
  var decls: seq[tuple[file: string, line: int, usr: string]]
  proc dv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if clang_getCursorKind(c) in [ckStructDecl, ckUnionDecl, ckClassDecl, ckClassTemplate,
                                  ckVarDecl]:
      cast[ptr seq[tuple[file: string, line: int, usr: string]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), usr(c))
    cvrRecurse
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), dv, addr decls)
  for site in ctx.confinedSites:
    var bestLine = high(int)
    var bestUsr = ""
    for d in decls:
      if d.file == site.file and d.line >= site.line and
         d.line <= site.line + annBindWindow and d.line < bestLine and d.usr.len > 0:
        bestLine = d.line; bestUsr = d.usr
    if bestUsr.len > 0: ctx.confined.incl bestUsr

proc resolveGuardedMembers(ctx: var Ctx) =
  ## Bind each single-arg `@guarded_by(lock)` (on a struct member) to that member's declaration
  ## USR, via the nearest field at/below the annotation. At an access `base->member`,
  ## scanGuardedAccess looks the member's decl USR up here and requires `base->lock` (the sibling)
  ## held — the per-instance, type-bound version of `@guarded_by(field: lock)`. Outside a
  ## `@threadsafe` scope it cannot gate, so it falls back to the GUARDED_BY advisory (prior behaviour).
  ctx.guardedMember = initTable[string, string]()
  if ctx.guardedMemberSites.len == 0: return
  if not (ctx.prog.concurrentAll or ctx.prog.concurrentFuncs.len > 0):
    for site in ctx.guardedMemberSites:
      ctx.prog.advisories.add Advisory(line: site.line, code: "GUARDED_BY",
        msg: "advisory: the annotated data must be accessed only while holding '" & site.lockName &
             "'. Reviewer: verify no read/write of it happens without that lock held. " &
             "(Mark the enclosing code `@threadsafe` to have koichiro verify this.)")
    return
  # Collect every field declaration in the TU (records can nest, so recurse).
  var fields: seq[tuple[file: string, line: int, usr: string]]
  proc fv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if clang_getCursorKind(c) in [ckFieldDecl, ckVarDecl]:
      cast[ptr seq[tuple[file: string, line: int, usr: string]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), usr(c))
    cvrRecurse
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), fv, addr fields)
  for site in ctx.guardedMemberSites:
    var bestLine = high(int)
    var bestUsr = ""
    for f in fields:                                  # the nearest field at/below the annotation
      if f.file == site.file and f.line >= site.line and
         f.line <= site.line + annBindWindow and f.line < bestLine and f.usr.len > 0:
        bestLine = f.line; bestUsr = f.usr
    if bestUsr.len > 0: ctx.guardedMember[bestUsr] = site.lockName

proc resolveLockClasses(ctx: var Ctx) =
  ## Bind each `@lock_class(X)` to the nearest lock DECLARATION at/below it, mapping that decl's USR
  ## to the class name (CHECKED: the mapping is derived from the decl, not trusted). Two decl kinds:
  ## a file-scope GLOBAL var -> `varClass` (keyed BY class, so the global's acquires/contracts use X
  ## directly; cross-file identity by class name); a struct FIELD -> `fieldClass` (the lock keys by
  ## INSTANCE and merely CARRIES X, so two instances of one class are the same-class pair stage 3
  ## requires a canonical order for). The class names also seed `lockClasses` so a contract operand
  ## naming a class (`@acquires(X)`) keys by it rather than being treated as a variable.
  ctx.varClass = initTable[string, string]()
  ctx.fieldClass = initTable[string, string]()
  ctx.lockClasses = initHashSet[string]()
  if ctx.lockClassSites.len == 0: return
  for site in ctx.lockClassSites: ctx.lockClasses.incl site.name
  var decls: seq[tuple[file: string, line: int, usr: string, isField: bool]]
  proc dv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k == ckVarDecl or k == ckFieldDecl:
      cast[ptr seq[tuple[file: string, line: int, usr: string, isField: bool]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), usr(c), k == ckFieldDecl)
    cvrRecurse                                          # recurse: fields nest inside records
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), dv, addr decls)
  for site in ctx.lockClassSites:
    var bestLine = high(int)
    var best: tuple[usr: string, isField: bool] = ("", false)
    for d in decls:                                     # the nearest decl (var OR field) at/below it
      if d.file == site.file and d.line >= site.line and
         d.line <= site.line + annBindWindow and d.line < bestLine and d.usr.len > 0:
        bestLine = d.line; best = (d.usr, d.isField)
    if best.usr.len > 0:
      if best.isField: ctx.fieldClass[best.usr] = site.name
      else: ctx.varClass[best.usr] = site.name

proc classOfAddrOf(ctx: Ctx, e: CXCursor): string =
  ## If `e` is `&<global>` where the global carries an `@lock_class`, the class name; else "".
  let u = unwrap(e)
  if clang_getCursorKind(u) == ckUnaryOperator and ctx.firstTokenSpelling(u) == "&":
    let kids = collectChildren(u)
    if kids.len >= 1:
      let o = unwrap(kids[0])
      if clang_getCursorKind(o) == ckDeclRefExpr:
        let ru = referencedUsr(o)
        if ru in ctx.varClass: return ctx.varClass[ru]
  ""

proc collectLockAliases(ctx: Ctx): Table[string, string] =
  ## The TU walk for resolveLockAliases (split out so the recursive closure captures a non-var Ctx).
  var cls = initTable[string, string]()              # candidate local USR -> class of its &classed writes
  var poison = initHashSet[string]()                 # locals disqualified from class membership
  proc note(usr, c: string) =
    if usr.len == 0 or usr in poison: return
    if c.len == 0: poison.incl usr; cls.del usr      # a write to a non-classed value
    elif usr in cls and cls[usr] != c: poison.incl usr; cls.del usr   # two different classes
    else: cls[usr] = c
  proc walk(n: CXCursor) =
    let k = clang_getCursorKind(n)
    if k == ckVarDecl:
      let kids = collectChildren(n)                  # an initializer is the last child, IF it is an expr
      if kids.len >= 1 and clang_getCursorKind(kids[^1]) >= ckUnexposedExpr:
        note(usr(n), ctx.classOfAddrOf(kids[^1]))
    elif k == ckBinaryOperator and ctx.binOperator(n) == "=":
      let kids = collectChildren(n)
      if kids.len == 2 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
        note(referencedUsr(unwrap(kids[0])), ctx.classOfAddrOf(kids[1]))
    elif k == ckUnaryOperator and ctx.firstTokenSpelling(n) == "&":
      let kids = collectChildren(n)                  # `&p` of a tracked local: the address escapes -> poison
      if kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
        let ru = referencedUsr(unwrap(kids[0]))
        if ru notin ctx.varClass: poison.incl ru; cls.del ru  # (don't poison the classed global itself)
    for ch in collectChildren(n): walk(ch)
  walk(clang_getTranslationUnitCursor(ctx.tu))
  for usr, c in cls:
    if usr notin poison: result[usr] = c

proc resolveLockAliases(ctx: var Ctx) =
  ## STAGE 2 (v3): a local pointer that is a VERIFIED alias of a classed lock JOINS that lock's
  ## class, so an acquire/release through the pointer (`pthread_mutex_lock(p)` where `p = &a`) keys
  ## by the class — cross-function order / double-lock now work THROUGH pointers, not just direct
  ## globals. The alias is CHECKED, not trusted: a pointer joins a class only if EVERY write to it
  ## is `&<classed-lock>` of the SAME class and its address is never taken (`&p`) — an unambiguous,
  ## single-class definition (the design's "p is class X because p = &g_lock", made falsifiable).
  ## Any other write (a different class, a non-classed value, an escaping `&p`) POISONS the pointer:
  ## it keeps the existing USR keying — sound for the BALANCE checks (a leaked/double-unlocked `p`
  ## is still caught by its own USR), and the cross-name identity it cannot pin stays exactly the
  ## documented pointer-aliasing residual, no WORSE than before. So stage 2 strictly ADDS hazard
  ## detection (verified aliases) and introduces no new false GREEN. Reuses no inference — only the
  ## declared `@lock_class` identity. Function-local USRs don't collide, so one TU-wide pass suffices.
  ctx.lockAliasClass = initTable[string, string]()
  if ctx.varClass.len == 0: return
  ctx.lockAliasClass = collectLockAliases(ctx)

proc resolveFnptrTargets(ctx: var Ctx) =
  ## STAGE 4 (v3): bind each `@calls(f, g, ...)` to the nearest function-pointer DECLARATION at/below
  ## it (a var, param, or struct field), mapping that decl's USR to the declared target-name set. An
  ## indirect call resolves through it; assignments and calls are then CHECKED against the set
  ## (declare-don't-infer: the implementer names the callable targets, koichiro verifies conformance).
  ctx.fnptrTargets = initTable[string, HashSet[string]]()
  if ctx.fnCallsSites.len == 0: return
  var decls: seq[tuple[file: string, line: int, usr, name: string]]
  proc dv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k == ckVarDecl or k == ckParmDecl or k == ckFieldDecl:
      cast[ptr seq[tuple[file: string, line: int, usr, name: string]]](client)[].add (
        fileOf(clang_getCursorLocation(c)), startLine(c), usr(c), spelling(c))
    cvrRecurse
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), dv, addr decls)
  for site in ctx.fnCallsSites:
    var bestLine = high(int)
    var bestUsr = ""
    for d in decls:                                   # the nearest fnptr decl at/below the annotation
      if d.file == site.file and d.line >= site.line and
         d.line <= site.line + annBindWindow and d.line < bestLine and d.usr.len > 0:
        bestLine = d.line; bestUsr = d.usr; ctx.fnptrNames[d.usr] = d.name
    if bestUsr.len > 0:
      var targets = initHashSet[string]()
      for t in site.spec.split(','):                  # `@calls(f, g)` — a comma-separated name list
        let n = t.strip
        if n.len > 0: targets.incl n
      if targets.len > 0: ctx.fnptrTargets[bestUsr] = targets

proc checkFnptrStores(ctx: var Ctx) =
  ## Every store into a function pointer with a declared `@calls` set, wherever it is written:
  ## an assignment, the initialiser of the declaration, a member of an initialiser list or of a
  ## constructor's, an argument passed for such a parameter, and taking its address. Each value
  ## stored is a function of the set, null, or another pointer whose own kept set lies within it.
  ## Anything else breaks the set (a function outside it), or leaves it unproven (a value whose
  ## targets are not known). The ownership and the lock checks both rely on the set, so both
  ## report what breaks it, and a call through a broken set relies on nothing.
  ctx.fnptrBroken = initTable[string, tuple[line: int, what: string]]()
  ctx.fnptrStores = @[]
  if ctx.fnptrTargets.len == 0: return
  type Store = tuple[file: string, offset, line: int, target: string, value: CXCursor, address: bool]
  var stores: seq[Store]
  proc refUsr(c: CXCursor): string =
    let u = unwrap(c)
    case clang_getCursorKind(u)
    of ckDeclRefExpr, ckMemberRefExpr, ckMemberRef: referencedUsr(u)
    else: ""
  proc isExpr(c: CXCursor): bool =
    let k = clang_getCursorKind(c).int
    k >= 100 and k < 200
  proc fieldsOf(t: CXType): seq[string] =
    let d = clang_getCursorDefinition(clang_getTypeDeclaration(clang_getCanonicalType(t)))
    if clang_Cursor_isNull(d) != 0: return
    for f in collectChildren(d):
      if clang_getCursorKind(f) == ckFieldDecl: result.add usr(f)
  type Walk = object
    ctx: ptr Ctx
    stores: ptr seq[Store]
  proc visit(c, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let w = cast[ptr Walk](client)
    let ctx = w.ctx
    if clang_Location_isInSystemHeader(clang_getCursorLocation(c)) != 0: return cvrContinue
    template add(target: string, value: CXCursor, address = false) =
      if target in ctx[].fnptrTargets:
        w.stores[].add (fileOf(clang_getCursorLocation(c)), startOffset(c), startLine(c), target,
                        value, address)
    let kids = collectChildren(c)
    case clang_getCursorKind(c)
    of ckBinaryOperator:
      if kids.len == 2 and ctx[].binOperator(c) == "=": add(refUsr(kids[0]), kids[1])
    of ckVarDecl, ckFieldDecl:
      if kids.len > 0 and isExpr(kids[^1]) and clang_getCursorKind(unwrap(kids[^1])) != ckInitListExpr:
        add(usr(c), kids[^1])
    of ckUnaryOperator:
      if kids.len == 1 and ctx[].firstTokenSpelling(c) == "&": add(refUsr(kids[0]), kids[0], true)
    of ckCallExpr:
      let callee = clang_getCursorReferenced(c)
      let def = clang_getCursorDefinition(callee)
      let decl = (if clang_Cursor_isNull(def) == 0: def else: callee)
      let n = clang_Cursor_getNumArguments(c)
      if n > 0 and clang_Cursor_isNull(decl) == 0:
        for i in 0 ..< n:
          let p = clang_Cursor_getArgument(decl, cuint(i))
          if clang_Cursor_isNull(p) == 0: add(usr(p), clang_Cursor_getArgument(c, cuint(i)))
    of ckInitListExpr:
      # positional members follow the record's fields; `.f = v` names one and goes on after it
      let fields = fieldsOf(clang_getCursorType(c))
      var at = 0
      for k in kids:
        let parts = collectChildren(k)
        if parts.len == 2 and clang_getCursorKind(parts[0]) == ckMemberRef:
          let f = refUsr(parts[0])
          add(f, parts[1])
          at = fields.find(f) + 1
          if at == 0: at = fields.len
        else:
          if at < fields.len: add(fields[at], k)
          inc at
    else: discard
    # a constructor's member initialisers: `cb(f)` is the member, then its value
    for i in 0 ..< kids.len - 1:
      if clang_getCursorKind(kids[i]) == ckMemberRef and clang_getCursorKind(c) != ckInitListExpr and
         isExpr(kids[i + 1]) and clang_getCursorKind(c).int notin 100 ..< 200:
        add(refUsr(kids[i]), kids[i + 1])
    cvrRecurse
  var walk = Walk(ctx: addr ctx, stores: addr stores)
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), visit, addr walk)
  # A pointer copied from another relies on that one's set: settle them together.
  var outcome = newSeq[tuple[how: int, what: string]](stores.len)
  var changed = true
  while changed:
    changed = false
    for i, st in stores:
      let set = ctx.fnptrTargets[st.target]
      var res = (how: -1, what: "")
      if st.address:
        res = (1, "its address, through which anything may be stored")
      else:
        let v = unwrap(st.value)
        let text = ctx.cursorTokens(v).join("")
        proc judge(ctx: Ctx, v: CXCursor, text: string): tuple[how: int, what: string] =
          let f = ctx.assignedFnName(v)
          if f.len > 0:
            return (if f in set: (-1, "") else: (0, f))
          let z = constIntValue(v)
          if (z.known and z.value == 0) or text in ["NULL", "nullptr", "0", "((void*)0)"]: return (-1, "")
          let k = clang_getCursorKind(v)
          if k == ckConditionalOperator:
            let parts = collectChildren(v)
            if parts.len == 3:
              let a = ctx.judge(unwrap(parts[1]), ctx.cursorTokens(parts[1]).join(""))
              if a.how >= 0: return a
              return ctx.judge(unwrap(parts[2]), ctx.cursorTokens(parts[2]).join(""))
          let source = refUsr(v)
          if source.len > 0 and source in ctx.fnptrTargets and source notin ctx.fnptrBroken:
            for t in ctx.fnptrTargets[source]:
              if t notin set:
                return (0, t)
            return (-1, "")
          (1, "'" & text & "', whose target koichiro cannot tell")
        res = ctx.judge(v, text)
      outcome[i] = res
      if res.how >= 0 and st.target notin ctx.fnptrBroken:
        ctx.fnptrBroken[st.target] = (st.line, (if res.how == 0: "'" & res.what & "'" else: res.what))
        changed = true
  for i, st in stores:
    if outcome[i].how >= 0:
      ctx.fnptrStores.add (st.file, st.offset, st.line, outcome[i].how,
                           ctx.fnptrNames.getOrDefault(st.target, "the pointer"), outcome[i].what)

proc resolveLockContracts(ctx: var Ctx) =
  ## Bind each `@acquires(lock)` / `@releases(lock)` to the function below it. Inside a
  ## `@threadsafe` scope it is a VERIFIED lock-balance contract — the raw operand is stored
  ## for key resolution in fnVisitor (cross-file, like @guarded_by). OUTSIDE one it stays an
  ## advisory (the engine doesn't run the lock-balance pass there), preserving the old behaviour
  ## for sparse-style contracts on bare prototypes.
  ctx.acquiresExprs = initTable[string, seq[string]]()
  ctx.releasesExprs = initTable[string, seq[string]]()
  proc covered(ctx: Ctx, fn: string): bool =
    fn.len > 0 and (ctx.prog.concurrentAll or fn in ctx.prog.concurrentFuncs)
  for site in ctx.acquireSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if ctx.covered(fn): ctx.acquiresExprs.mgetOrPut(fn, @[]).add site.expr
    else: ctx.prog.advisories.add Advisory(line: site.line, code: "ACQUIRES",
      msg: "advisory: this acquires '" & site.expr & "'. Reviewer: verify it is released on " &
           "every path (including early returns / errors) and not re-acquired while held. " &
           "(Mark the function `@threadsafe` to have koichiro verify this.)")
  for site in ctx.releaseSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if ctx.covered(fn): ctx.releasesExprs.mgetOrPut(fn, @[]).add site.expr
    else: ctx.prog.advisories.add Advisory(line: site.line, code: "RELEASES",
      msg: "advisory: this releases '" & site.expr & "'. Reviewer: verify the lock was held on " &
           "entry and is not used after release. (Mark the function `@threadsafe` to verify this.)")

proc resolveRequiresLock(ctx: var Ctx) =
  ## Bind each `@requires_lock(m)` to the callee below it by NAME and store the required lock's
  ## DISPLAY. lowerCall then emits an ikRequiredLockCall sink at every call to that callee, and
  ## the lock-balance pass (in a `@threadsafe` caller) verifies the lock is held. Display matching
  ## is exact for global / file-scope locks (the standard "hold the big lock first" precondition);
  ## field-lock preconditions need callee-param→call-arg resolution (a follow-up).
  ctx.requiresLockByCallee = initTable[string, seq[string]]()
  for site in ctx.requiresLockSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    ctx.requiresLockByCallee.mgetOrPut(fn, @[]).add site.expr

proc resolveVariants(ctx: var Ctx) =
  ## Bind each `@variant(member : tag == value)` to the function below it by NAME and store the
  ## raw operand exprs; fnVisitor resolves them against the defining function's params (cross-file).
  ctx.variants = initTable[string, seq[tuple[memberExpr, tagExpr: string, value: int]]]()
  for site in ctx.variantSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    let colon = site.spec.find(':')
    if colon < 0: continue
    let memberExpr = site.spec[0 ..< colon].strip
    let cond = site.spec[colon + 1 .. ^1].strip          # `n->tag == 0`
    let eq = cond.find("==")
    if eq < 0: continue
    let tagExpr = cond[0 ..< eq].strip
    var value: int
    try: value = parseInt(cond[eq + 2 .. ^1].strip)
    except ValueError: continue
    ctx.variants.mgetOrPut(fn, @[]).add (memberExpr, tagExpr, value)

proc splitConstOffset(expr: string): tuple[base: string, off: int] =
  ## Split a trailing `+ k` / `- k` constant offset off an operand (`buffer_mask + 1`).
  ## The `-` of a `->` arrow is not an offset operator, so only split on a top-level
  ## `+`/`-` that is followed by an integer literal. Returns (whole-expr, 0) if none.
  for i in countdown(expr.high, 1):
    let ch = expr[i]
    if ch != '+' and ch != '-': continue
    if expr[i-1] == '-' or expr[i-1] == '+': continue   # part of `->` / `++` etc
    let lhs = expr[0 ..< i].strip
    let rhs = expr[i+1 .. ^1].strip
    if lhs.len == 0: continue
    try:
      let k = parseInt(rhs)
      return (lhs, (if ch == '+': k else: -k))
    except ValueError: discard
  (expr.strip, 0)

proc resolveCountedBy(ctx: var Ctx) =
  ## Bind each `@counted_by(buf: size, …)` to the function below it and resolve the operands
  ## to keys, so lowering can seed the buffer's symbolic size. Relates a pointer to its length
  ## (the `(ptr, len)` C idiom) — without it a bound `pos < len` cannot be matched to the
  ## buffer `js`. Both operands may be a parameter name OR a one-level struct field path
  ## (`buffer->buffer: buffer->buffer_mask + 1`, the mask-based ring-buffer idiom), and the
  ## size may carry a constant `+ k` offset (the buffer holds `size + k` elements).
  ctx.countedBy = initTable[string, seq[tuple[bufExpr, sizeExpr: string, off: int]]]()
  for site in ctx.countedBySites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    for pair in site.spec.split(','):
      let kv = pair.split(':')
      if kv.len != 2: continue
      let (sizeBase, sizeOff) = splitConstOffset(kv[1].strip)
      ctx.countedBy.mgetOrPut(fn, @[]).add (kv[0].strip, sizeBase, sizeOff)


proc splitRel(spec: string): tuple[ok: bool, lhs, rel, rhs: string] =
  ## Split `lvalue REL rvalue` at its relational operator, returning the trimmed operands
  ## and the operator. Recognises `<`, `<=` (UPPER invariant) and `>`, `>=` (LOWER). The
  ## `>` inside a `->` field arrow is skipped so `parser->toksuper >= -1` splits at the real
  ## `>=` (and `parser->toksuper > c` at the real `>`). Longer operators are tried first.
  for rel in ["<=", ">=", "<", ">"]:
    var start = 0
    while true:
      let idx = spec.find(rel, start)
      if idx < 0: break
      if rel == ">" and idx > 0 and spec[idx-1] == '-':   # the `>` of a `->` arrow, not a rel
        start = idx + 1; continue
      return (true, spec[0 ..< idx].strip, rel, spec[idx + rel.len .. ^1].strip)
  (false, "", "", "")

proc resolveInvariants(ctx: var Ctx) =
  ## Bind each `@invariant(lvalue rel size)` to the function below it and resolve its
  ## operands. UPPER (`<` / `<=`): both operands are lvalues — the PROTECTED field/var
  ## (`parser->toknext` -> a field path key, the same key its writes use) and the SIZE
  ## operand it is bounded by (which may itself be a PROTECTED FIELD — slice 6 — letting the
  ## spatial pass chain MULTI-HOP). LOWER (`>=` / `>`, C2): the lvalue is bounded below by a
  ## CONSTANT (`@invariant(toksuper >= -1)`); `> c` normalises to `>= c+1`. A field may carry
  ## both (toksuper: `< toknext` AND `>= -1`).
  ctx.invariants = initTable[string, seq[tuple[lhsExpr, rel, rhsExpr: string]]]()
  ctx.lowInvariants = initTable[string, seq[tuple[fieldExpr: string, lowConst: int]]]()
  for site in ctx.invariantSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    let parts = splitRel(site.spec)
    if not parts.ok: continue
    if parts.rel in ["<", "<="]:                        # UPPER: store both operand exprs + rel
      ctx.invariants.mgetOrPut(fn, @[]).add (parts.lhs, parts.rel, parts.rhs)
    else:                                               # `>=` / `>`: LOWER bound by a constant
      var c: int
      try: c = parseInt(parts.rhs)
      except ValueError: continue                       # a non-constant lower bound: not tracked
      if parts.rel == ">": inc c                        # `field > c` == `field >= c+1`
      ctx.lowInvariants.mgetOrPut(fn, @[]).add (parts.lhs, c)

proc resolveUnique(ctx: var Ctx) =
  ## Bind each `@unique(p, q)` to the function below it.
  ctx.uniqueParams = initTable[string, seq[string]]()
  for site in ctx.uniqueSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    for name in site.spec.split(','):
      if name.strip.len > 0: ctx.uniqueParams.mgetOrPut(fn, @[]).add name.strip

proc resolveRefs(ctx: var Ctx) =
  ## Bind each `@invalidates(p, q)` / `@preserves(p)` to the function below it, take the same
  ## declarations made by name in a `@contract` block, and bind each `@refcheck` opt-in marker
  ## to the function it covers.
  ctx.invalidatesParams = initTable[string, seq[string]]()
  ctx.preservesParams = initTable[string, seq[string]]()
  for (sites, invalidates) in [(ctx.invalidatesSites, true), (ctx.preservesSites, false)]:
    for site in sites:
      let fn = ctx.siteFuncName(site.file, site.line)
      if fn.len == 0: continue
      # the declaration exists even with nothing in it: `@invalidates()` says "nothing"
      if invalidates: discard ctx.invalidatesParams.mgetOrPut(fn, @[])
      else: discard ctx.preservesParams.mgetOrPut(fn, @[])
      for name in site.spec.split(','):
        if name.strip.len == 0: continue
        if invalidates: ctx.invalidatesParams[fn].add name.strip
        else: ctx.preservesParams[fn].add name.strip
  ctx.distinctSets = initTable[string, seq[seq[string]]]()
  if ctx.distinctSites.len > 0: ctx.globalUsrs = collectFileScopeVars(ctx.tu)
  for site in ctx.distinctSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    var names: seq[string]
    for name in site.spec.split(','):
      if name.strip.len > 0: names.add name.strip
    if names.len >= 2: ctx.distinctSets.mgetOrPut(fn, @[]).add names
  ctx.returnsInto = initTable[string, seq[string]]()
  for site in ctx.returnsIntoSites:
    let fn = ctx.siteFuncName(site.file, site.line)
    if fn.len == 0: continue
    discard ctx.returnsInto.mgetOrPut(fn, @[])          # `@returns_into()`: into none
    for name in site.spec.split(','):
      if name.strip.len > 0: ctx.returnsInto[fn].add name.strip
  for nc in ctx.namedContracts:
    if nc.kw == "@invalidates":
      discard ctx.invalidatesParams.mgetOrPut(nc.fn, @[])
      if nc.param.len > 0: ctx.invalidatesParams[nc.fn].add nc.param
    elif nc.kw == "@preserves":
      discard ctx.preservesParams.mgetOrPut(nc.fn, @[])
      if nc.param.len > 0: ctx.preservesParams[nc.fn].add nc.param
    elif nc.kw == "@returns_into":
      discard ctx.returnsInto.mgetOrPut(nc.fn, @[])
      if nc.param.len > 0: ctx.returnsInto[nc.fn].add nc.param
  ctx.prog.refFuncs = initHashSet[string]()
  for site in ctx.refSites:
    var bestLine = high(int)
    var best = -1
    for i, fn in ctx.funcSigs:
      if fn.file == site.file and fn.line >= site.line and
         fn.line <= site.line + annBindWindow and fn.line < bestLine and fn.hasBody:
        bestLine = fn.line; best = i
    if best >= 0: ctx.prog.refFuncs.incl ctx.funcSigs[best].name
    else: ctx.prog.refAll = true   # file-level marker

proc countMarkedBack(stmts: seq[Stmt]): int =
  ## How many `@goto_backward`-tagged gotos (b == "@backward") the subtree holds.
  for s in stmts:
    case s.kind
    of stInstr:
      if s.ik == ikGoto and s.b == "@backward": inc result
    of stIf: result += countMarkedBack(s.thenBody) + countMarkedBack(s.elseBody)
    of stLoop: result += countMarkedBack(s.loopBody)
    of stSwitch: (for c in s.cases: result += countMarkedBack(c))
    of stTry:
      result += countMarkedBack(s.tryBody)
      for h in s.handlers: result += countMarkedBack(h)
    of stLabel: discard

proc firstMarkedBackHeader(stmts: seq[Stmt]): string =
  ## The target label of the first marked backward goto found (depth-first).
  for s in stmts:
    case s.kind
    of stInstr:
      if s.ik == ikGoto and s.b == "@backward": return s.a
    of stIf:
      result = firstMarkedBackHeader(s.thenBody)
      if result.len > 0: return
      result = firstMarkedBackHeader(s.elseBody)
      if result.len > 0: return
    of stLoop:
      result = firstMarkedBackHeader(s.loopBody)
      if result.len > 0: return
    of stTry:
      result = firstMarkedBackHeader(s.tryBody)
      if result.len > 0: return
      for h in s.handlers:
        result = firstMarkedBackHeader(h)
        if result.len > 0: return
    of stSwitch:
      for c in s.cases:
        result = firstMarkedBackHeader(c)
        if result.len > 0: return
    of stLabel: discard

proc countGotosTo(stmts: seq[Stmt], target: string): int =
  ## How many gotos (any kind) target `target` — used to ensure a candidate loop
  ## header is reached only by its single back-edge before we drop its label.
  for s in stmts:
    case s.kind
    of stInstr:
      if s.ik in {ikGoto, ikUnsupportedGoto} and s.a == target: inc result
    of stIf: result += countGotosTo(s.thenBody, target) + countGotosTo(s.elseBody, target)
    of stLoop: result += countGotosTo(s.loopBody, target)
    of stSwitch: (for c in s.cases: result += countGotosTo(c, target))
    of stTry:
      result += countGotosTo(s.tryBody, target)
      for h in s.handlers: result += countGotosTo(h, target)
    of stLabel: discard

proc rewriteBackwardLoop(body: seq[Stmt]): seq[Stmt] =
  ## A single `@goto_backward` to a top-level header, forming a simple do-while goto-loop,
  ## is restructured into an stLoop so the bounded fixpoint analyses it. The back-edge
  ## `if(cond) goto header;` becomes `if(cond) continue; else break;` (continue -> loop head,
  ## the not-taken exit -> break); a bare `goto header;` becomes `continue;` (an unconditional
  ## loop, exited via an inner break/return). Anything more complex is left unchanged — the
  ## marked backward goto then stays and the engine refuses it (UNSTRUCTURED_GOTO): sound.
  if countMarkedBack(body) != 1: return body
  let header = firstMarkedBackHeader(body)
  if header.len == 0: return body
  var hi = -1
  for i, s in body:
    if s.kind == stLabel and s.labelName == header: hi = i
  if hi < 0: return body                          # header is not a top-level label
  if countGotosTo(body, header) != 1: return body # header also reached by another goto
  # locate the back-goto's enclosing top-level statement (gi > hi): either a bare goto,
  # or `if(cond) goto header;` (then ends with the goto, no else).
  var gi = -1
  var conditional = false
  for i in hi+1 ..< body.len:
    let s = body[i]
    if s.kind == stInstr and s.ik == ikGoto and s.b == "@backward" and s.a == header:
      gi = i; conditional = false; break
    if s.kind == stIf and s.elseBody.len == 0 and s.thenBody.len >= 1:
      let t = s.thenBody[^1]
      if t.kind == stInstr and t.ik == ikGoto and t.b == "@backward" and t.a == header:
        gi = i; conditional = true; break
  if gi < 0: return body                          # back-goto nested deeper than v1 handles
  var loopBody: seq[Stmt]
  for i in hi+1 .. gi: loopBody.add body[i]
  if conditional:
    let theIf = loopBody[^1]                       # the `if(cond) goto header;`
    theIf.thenBody[^1] = Stmt(line: theIf.thenBody[^1].line, kind: stInstr, ik: ikContinue)
    theIf.elseBody = @[Stmt(line: theIf.line, kind: stInstr, ik: ikBreak)]
  else:
    loopBody[^1] = Stmt(line: loopBody[^1].line, kind: stInstr, ik: ikContinue)
  result = @[]
  for i in 0 ..< hi: result.add body[i]
  # a goto-loop runs its body at least once (the back-edge test follows the body), so the
  # synthetic loop is a do-while — its post-state must not include a 0-trip exit.
  result.add Stmt(line: body[hi].line, kind: stLoop, loopBody: loopBody, doWhile: true,
                  headerAt: loopBody.len)
  for i in gi+1 ..< body.len: result.add body[i]


proc isFuncContainer(c: CXCursor): bool =
  ## A declaration that NESTS function-like definitions as its children: a namespace, an
  ## `extern "C" { }` linkage block, a class / struct / union (inline member definitions), or a
  ## class template. The visitors must RECURSE into these — returning cvrContinue at the top
  ## level never sees the functions inside (the namespace / extern "C" / method / template
  ## silent-drop reproduced on real KIR-generated C++).
  ## `extern "C" { }` is reported by libclang as ckUnexposedDecl (1), not ckLinkageSpec — both
  ## are recursed into. Descending into an UnexposedDecl is safe: the visitors only ACT on
  ## function-like kinds, so it can only ever surface nested functions, never mis-lower.
  let k = clang_getCursorKind(c)
  k == ckNamespace or k == ckLinkageSpec or k == ckUnexposedDecl or k == ckStructDecl or
  k == ckClassDecl or k == ckUnionDecl or k == ckClassTemplate

proc isMainFunc(c: CXCursor): bool =
  isFuncLikeKind(clang_getCursorKind(c)) and
  inSubjectFile(clang_getCursorLocation(c))

proc bodyOf(c: CXCursor): CXCursor =
  ## The body of a function definition; a null cursor for a prototype. A body that is a `try`
  ## as a whole (`void f() try { … } catch (…) { … }`) is that statement.
  for k in collectChildren(c):
    if clang_getCursorKind(k) in [ckCompoundStmt, ckCXXTryStmt]: return k

proc isBody(c: CXCursor): bool = clang_getCursorKind(c) in [ckCompoundStmt, ckCXXTryStmt]

proc bodyStmts(body: CXCursor): seq[CXCursor] =
  if clang_getCursorKind(body) == ckCompoundStmt: collectChildren(body) else: @[body]

proc funcHasBody(c: CXCursor): bool =
  ## True iff this function decl is a DEFINITION (has a body), not a bare
  ## prototype. Checked directly rather than via `bodyOf` because a prototype's `bodyOf`
  ## returns a default-constructed cursor that `clang_Cursor_isNull` does not treat as null.
  for k in collectChildren(c):
    if isBody(k): return true

proc contractVisitor(c, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
  ## Pass 1: register each function's signature contract by name so callsites
  ## (which may precede the definition) can apply it.
  if isFuncContainer(c): return cvrRecurse        # descend into namespace / extern "C" / class
  if isFuncLikeKind(clang_getCursorKind(c)):
    let ctx = cast[ptr Ctx](client)
    # every function decl (incl. header prototypes) is recorded with its file and
    # ordered params so the generic resolver can bind cross-file contracts (e.g. a
    # `@arena_alloc` or `@moves` on a header prototype) to it by file + line window.
    ctx.funcSigs.add (fileOf(clang_getCursorLocation(c)), spelling(c),
                      startLine(c), funcParams(c), funcHasBody(c), qualName(c),
                      clang_Cursor_getStorageClass(c) == scStatic, usr(c))
  cvrContinue

proc scanFoldableStatics(ctx: var Ctx) =
  ## The TU's provably-constant `static` integer variables and constant-returning `static`
  ## functions (see foldCond). A variable qualifies only if it is initialised to a constant and
  ## NOTHING in the TU assigns it, increments / decrements it, or takes its address; a function
  ## only if its whole body is a single `return <constant>;`.
  ctx.foldedStatics = initTable[string, int64]()
  ctx.foldedFns = initTable[string, int64]()
  var cands = initTable[string, int64]()
  var funcs: seq[CXCursor]
  proc top(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k == ckNamespace or k == ckLinkageSpec or k == ckUnexposedDecl: return cvrRecurse
    if k == ckVarDecl and clang_Cursor_getStorageClass(c) == scStatic and isIntegerType(c):
      let kids = collectChildren(c)
      if kids.len > 0:
        let v = constIntValue(kids[^1])
        if v.known: cast[ptr Table[string, int64]](client)[][usr(c)] = v.value
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), top, addr cands)
  proc fv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if isFuncContainer(c): return cvrRecurse
    if isMainFunc(c) and isBody(bodyOf(c)):
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), fv, addr funcs)
  var written: HashSet[string]
  proc walk(ctx: Ctx, n: CXCursor, written: var HashSet[string]) =
    let k = clang_getCursorKind(n)
    if k == ckBinaryOperator or k == ckCompoundAssign:
      let kids = collectChildren(n)
      if kids.len == 2 and (k == ckCompoundAssign or ctx.binOperator(n) == "="):
        let lhs = unwrap(kids[0])
        if clang_getCursorKind(lhs) == ckDeclRefExpr: written.incl referencedUsr(lhs)
    elif k == ckUnaryOperator:
      let toks = ctx.cursorTokens(n)
      if toks.len > 0 and (toks[0] in ["&", "++", "--"] or toks[^1] in ["++", "--"]):
        let kids = collectChildren(n)
        if kids.len == 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
          written.incl referencedUsr(unwrap(kids[0]))
    for ch in collectChildren(n): ctx.walk(ch, written)
  for fn in funcs:
    ctx.walk(bodyOf(fn), written)
    # a `static` function whose body is exactly `return <const>;`
    if clang_Cursor_getStorageClass(fn) == scStatic:
      let stmts = collectChildren(bodyOf(fn))
      if stmts.len == 1 and clang_getCursorKind(stmts[0]) == ckReturnStmt:
        let rk = collectChildren(stmts[0])
        if rk.len == 1:
          let v = constIntValue(rk[0])
          if v.known: ctx.foldedFns[usr(fn)] = v.value
  for k, v in cands:
    if k notin written: ctx.foldedStatics[k] = v

proc scanCtorAllocs(ctx: var Ctx) =
  ## Every CONSTRUCTOR body's raw-member allocations: `data = malloc(...)` / `data = new T`
  ## where `data` is a member of the class (implicit or explicit `this`). An `@raii` class
  ## promises its destructor releases what its instances own — so the destructor's body is
  ## analysed entering with each such member owned (fnVisitor), and a destructor that does not
  ## release it leaks it: the declared RAII promise, verified against the implementation.
  ctx.ctorAllocs = initTable[string, seq[tuple[field: string, line: int, freed: bool, file: string]]]()
  ctx.ctorAllocSites = initTable[string, seq[tuple[ctor: string, found: seq[tuple[field: string, line: int, freed: bool, file: string]]]]]()
  var ctors: seq[CXCursor]
  proc cv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if isFuncContainer(c): return cvrRecurse
    if clang_getCursorKind(c) == ckConstructor and isBody(bodyOf(c)):
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), cv, addr ctors)
  for ctor in ctors:
    let cls = spelling(clang_getCursorSemanticParent(ctor))
    if cls.len == 0: continue
    var found: seq[tuple[field: string, line: int, freed: bool, file: string]]
    proc walk(ctx: Ctx, n: CXCursor, found: var seq[tuple[field: string, line: int, freed: bool, file: string]]) =
      let k = clang_getCursorKind(n)
      if k == ckBinaryOperator and ctx.binOperator(n) == "=":
        let kids = collectChildren(n)
        if kids.len == 2:
          let lhs = unwrap(kids[0])
          let (fk, _) = fieldPath(lhs)
          if fk.startsWith("this::"):
            let rhs = unwrap(kids[1])
            let rk = clang_getCursorKind(rhs)
            if rk == ckCXXNewExpr or (rk == ckCallExpr and
               (spelling(rhs) in allocators or spelling(rhs) in ctx.customAllocRes)):
              found.add (fk[6 .. ^1], startLine(n), false, fileOf(clang_getCursorLocation(n)))
      elif (k == ckCallExpr and spelling(n) in ctx.deallocators) or k == ckCXXDeleteExpr:
        # the constructor RELEASES the member it allocated (`free(data)` / `delete data`
        # after the allocation): the destructor then enters with it already freed
        for arg in collectChildren(n):
          let (fk, _) = fieldPath(unwrap(arg))
          if fk.startsWith("this::"):
            for i in 0 ..< found.len:
              if found[i].field == fk[6 .. ^1]: found[i].freed = true
      for kk in collectChildren(n): ctx.walk(kk, found)
    # the member initializer list (`A() : data(new char[10])`): a MemberRef followed by the
    # expression it is initialized with, both children of the constructor
    let inits = collectChildren(ctor)
    for i in 0 ..< inits.len - 1:
      if clang_getCursorKind(inits[i]) == ckMemberRef and
         isPointerType(clang_getCursorReferenced(inits[i])):   # a smart pointer releases its own
        let rhs = unwrap(inits[i + 1])
        let rk = clang_getCursorKind(rhs)
        if rk == ckCXXNewExpr or (rk == ckCallExpr and
           (spelling(rhs) in allocators or spelling(rhs) in ctx.customAllocRes)):
          found.add (spelling(inits[i]), startLine(inits[i]), false,
                     fileOf(clang_getCursorLocation(inits[i])))
    ctx.walk(bodyOf(ctor), found)
    if found.len > 0:
      ctx.ctorAllocSites.mgetOrPut(cls, @[]).add (usr(ctor), found)
      for f in found:
        var dup = false
        for g in ctx.ctorAllocs.getOrDefault(cls, @[]):
          if g.field == f.field: dup = true
        if not dup: ctx.ctorAllocs.mgetOrPut(cls, @[]).add f

  # a DEFAULT MEMBER INITIALIZER (`char *data = new char[10];` in the class) allocates in every
  # constructor that does not initialize the member itself, the compiler-generated one included
  var classes: seq[CXCursor]
  proc kv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k in [ckNamespace, ckLinkageSpec, ckUnexposedDecl]: return cvrRecurse
    if k in [ckClassDecl, ckStructDecl, ckClassTemplate] and clang_isCursorDefinition(c) != 0:
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), kv, addr classes)
  for cls in classes:
    let name = spelling(cls)
    if name.len == 0: continue
    var found: seq[tuple[field: string, line: int, freed: bool, file: string]]
    for m in collectChildren(cls):
      if clang_getCursorKind(m) != ckFieldDecl or not isPointerType(m): continue
      let kids = collectChildren(m)
      if kids.len == 0: continue
      let rhs = unwrap(kids[^1])
      let rk = clang_getCursorKind(rhs)
      if rk == ckCXXNewExpr or (rk == ckCallExpr and
         (spelling(rhs) in allocators or spelling(rhs) in ctx.customAllocRes)):
        found.add (spelling(m), startLine(m), false, fileOf(clang_getCursorLocation(m)))
        let al = ctx.allocatedResource(rhs, spelling(m), startLine(m))
        if al.res notin ctx.prog.resources and
           inSubjectFile(clang_getCursorLocation(m)):
          # it runs in every constructor, so it belongs to none: asked for in its own right
          ctx.prog.funcs.add Func(name: name & "::" & spelling(m), line: startLine(m),
            file: fileOf(clang_getCursorLocation(m)),
            body: @[emit(ikFieldAlloc, startLine(m), a = "this->" & spelling(m), b = al.res,
                         aKey = "this::" & spelling(m), cKey = "this")])
    if found.len == 0: continue
    for f in found:
      if not ctx.ctorAllocs.getOrDefault(name, @[]).anyIt(it.field == f.field):
        ctx.ctorAllocs.mgetOrPut(name, @[]).add f
    ctx.ctorAllocSites.mgetOrPut(name, @[]).add ("", found)

proc declaresDeleted(ctx: Ctx, c: CXCursor): bool =
  ## Is this member declared `= delete`? libclang before 16 has no `clang_CXXMethod_isDeleted`,
  ## so the declaration's own tokens answer it: `= delete` can only appear as the definition of
  ## the member being declared.
  var toks: ptr CXToken
  var cnt: cuint
  clang_tokenize(ctx.tu, clang_getCursorExtent(c), addr toks, addr cnt)
  defer: clang_disposeTokens(ctx.tu, toks, cnt)
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  var sawEq = false
  for i in 0 ..< int(cnt):
    let t = $clang_getTokenSpelling(ctx.tu, arr[i])
    if t == "=": sawEq = true
    elif sawEq and t == "delete": return true
    elif t != "delete": sawEq = sawEq and t == "="
  false

proc scanRaiiCopySafety(ctx: var Ctx) =
  ## THE RULE OF THREE, checked. A class declared `@raii` owns a resource its destructor
  ## releases. If the compiler is still allowed to copy it member-wise — no copy constructor,
  ## or no copy assignment operator, and neither deleted — then a copy hands two objects the
  ## same pointer and the second destructor releases it again. That is a double free the class
  ## carries with it to every caller, including ones in other translation units, so it is
  ## reported where the promise is made rather than at some copy site that may not exist yet.
  ##
  ## `= default` counts as NOT having one: a defaulted copy IS the member-wise copy. `= delete`
  ## resolves it — a class that cannot be copied cannot be copied wrongly.
  ##
  ## The finding is attached to the DESTRUCTOR, so the ordinary coverage gate and `@unsafe`
  ## apply to it exactly as to any other finding.
  if ctx.raiiTypes.len == 0: return
  ctx.copyGapClasses = initTable[string, seq[string]]()
  ctx.copyGaps = initTable[string, seq[tuple[cls, what: string, line: int]]]()
  var classes: seq[CXCursor]
  proc cv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k in [ckNamespace, ckLinkageSpec, ckUnexposedDecl]: return cvrRecurse
    if k in [ckClassDecl, ckStructDecl]:
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), cv, addr classes)
  for cls in classes:
    let name = spelling(cls)
    if name notin ctx.raiiTypes: continue
    var dtor = ""
    var hasCopyCtor, hasCopyAssign, copyCtorBlocked, copyAssignBlocked = false
    for m in collectChildren(cls):
      case clang_getCursorKind(m)
      of ckDestructor: dtor = spelling(m)
      of ckConstructor:
        if clang_CXXConstructor_isCopyConstructor(m) != 0:
          if ctx.declaresDeleted(m): copyCtorBlocked = true
          elif clang_CXXMethod_isDefaulted(m) == 0: hasCopyCtor = true
      of ckCXXMethod:
        if spelling(m) == "operator=" and funcParams(m).len == 1:
          if ctx.declaresDeleted(m): copyAssignBlocked = true
          elif clang_CXXMethod_isDefaulted(m) == 0: hasCopyAssign = true
      else: discard
    if dtor.len == 0: continue          # no destructor: nothing here releases, nothing to double
    if not hasCopyCtor and not copyCtorBlocked: ctx.copyGapClasses.mgetOrPut(name, @[]).add "copy constructor"
    if not hasCopyAssign and not copyAssignBlocked: ctx.copyGapClasses.mgetOrPut(name, @[]).add "copy assignment operator"

proc scanRaiiDestructors(ctx: var Ctx) =
  ## An `@raii` class whose constructor allocates into a member but that declares no destructor,
  ## or declares it `= default`: the destructor the compiler generates releases nothing, so every
  ## instance leaks what its constructor allocated. Reported at the allocation: in the
  ## constructor, or for a default member initializer in the generated destructor. A destructor
  ## declared here and defined in another file is checked there.
  if ctx.raiiTypes.len == 0: return
  var classes: seq[CXCursor]
  proc cv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    let k = clang_getCursorKind(c)
    if k in [ckNamespace, ckLinkageSpec, ckUnexposedDecl]: return cvrRecurse
    if k in [ckClassDecl, ckStructDecl, ckClassTemplate] and clang_isCursorDefinition(c) != 0:
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), cv, addr classes)
  for cls in classes:
    let name = spelling(cls)
    if name notin ctx.raiiTypes: continue
    var written = false            # a destructor with a body of its own (`= default` has none)
    var dtor: CXCursor
    var elsewhere: seq[string]     # constructors this file declares but does not define
    for m in collectChildren(cls):
      case clang_getCursorKind(m)
      of ckDestructor:                                # `A::~A() = default;` out of the class is
        written = clang_CXXMethod_isDefaulted(m) == 0 # a definition, checked as a destructor
        dtor = m
      of ckConstructor:
        if clang_CXXMethod_isDefaulted(m) == 0 and not ctx.declaresDeleted(m) and
           clang_Cursor_isNull(clang_getCursorDefinition(m)) != 0:
          elsewhere.add "'" & spelling(m) & "' declared at line " & $startLine(m)
      else: discard
    if written:
      # the destructor is checked against what the constructors allocate: where one of them is
      # defined in another file, what this destructor has to release is not known here
      let def = clang_getCursorDefinition(dtor)
      if elsewhere.len > 0 and clang_Cursor_isNull(def) == 0 and
         inSubjectFile(clang_getCursorLocation(def)):
        ctx.copyGaps.mgetOrPut(usr(dtor), @[]).add (name, "CTOR_ELSEWHERE " & elsewhere.join(", "),
                                                    startLine(def))
      continue
    if name notin ctx.ctorAllocSites: continue
    var implicit: seq[tuple[cls, what: string, line: int]]   # default member initializers
    for (ctor, found) in ctx.ctorAllocSites[name]:
      for f in found:
        if f.freed: continue
        if ctor.len > 0:
          ctx.copyGaps.mgetOrPut(ctor, @[]).add (name, "NO_DESTRUCTOR " & f.field, f.line)
        else:
          implicit.add (name, "NO_DESTRUCTOR_INIT " & f.field, f.line)
    if implicit.len > 0:
      # no constructor of this file is where the member is allocated: the finding belongs to the
      # destructor the compiler generates, which is what fails to release it
      ctx.prog.funcs.add Func(name: name & "::~" & name, line: startLine(cls),
                              file: fileOf(clang_getCursorLocation(cls)), copyGaps: implicit)

proc scanOwnerCopySites(ctx: var Ctx) =
  ## Where an `@raii` class that is MISSING a copy operation is actually copied. The finding
  ## belongs here, at the copy, and not on the class: a class that can be copied wrongly but
  ## never is has no double free, and saying otherwise on every owning class would be noise
  ## rather than a finding. A class copied in another translation unit is caught there, by this
  ## same scan — the class's `@raii` declaration travels in the header that TU includes.
  if ctx.copyGapClasses.len == 0 and ctx.selfAssignClasses.len == 0: return
  var fns: seq[CXCursor]
  proc fv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if isFuncContainer(c): return cvrRecurse
    if isBody(bodyOf(c)):
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), fv, addr fns)
  for fn in fns:
    var sites: seq[tuple[cls, what: string, line: int]]
    proc walk(ctx: Ctx, n: CXCursor, sites: var seq[tuple[cls, what: string, line: int]]) =
      let k = clang_getCursorKind(n)
      if k == ckCallExpr:
        let refd = clang_getCursorReferenced(n)
        let rk = clang_getCursorKind(refd)
        if rk == ckConstructor:
          # `X b(a);` / `X b = a;` — a construction of X taking an lvalue X: the copy
          # constructor. `std::move(a)` is a MOVE and never member-wise-copies.
          let cls = raiiBaseName($clang_getTypeSpelling(clang_getCursorType(n)))
          if "copy constructor" in ctx.copyGapClasses.getOrDefault(cls, @[]):
            for arg in collectChildren(n):
              if stdMoveOperand(arg).has: continue
              if raiiBaseName($clang_getTypeSpelling(clang_getCursorType(unwrap(arg)))) == cls:
                sites.add (cls, "copy constructor", startLine(n))
                break
        elif rk == ckCXXMethod and spelling(refd) == "operator=":
          let kids = collectChildren(n)
          if kids.len >= 1:
            let cls = raiiBaseName($clang_getTypeSpelling(clang_getCursorType(unwrap(kids[0]))))
            if "copy assignment operator" in ctx.copyGapClasses.getOrDefault(cls, @[]):
              sites.add (cls, "copy assignment operator", startLine(n))
            elif cls in ctx.selfAssignClasses and kids.len >= 3:
              # `x = x` written out, through an operator that releases before it reads its
              # source: not a latent hazard but this path, now. The operator is reported at
              # its own declaration too — that says where to fix it; this says what breaks.
              # the two operands name the same object. Resolved from the cursors directly:
              # this scan runs before lowering, so the owner tables are not populated yet.
              # an operator call's children are [object, callee-reference, argument...]:
              # the source is the LAST, not the second.
              let l = unwrap(kids[0])
              let r = unwrap(kids[^1])
              if clang_getCursorKind(l) == ckDeclRefExpr and
                 clang_getCursorKind(r) == ckDeclRefExpr and
                 referencedUsr(l).len > 0 and referencedUsr(l) == referencedUsr(r):
                sites.add (cls, "SELF", startLine(n))
      for ch in collectChildren(n): ctx.walk(ch, sites)
    ctx.walk(bodyOf(fn), sites)
    if sites.len > 0: ctx.copyGaps[usr(fn)] = sites

proc scanSelfAssignSafety(ctx: var Ctx) =
  ## SELF-ASSIGNMENT SAFETY, checked the way koichiro checks anything: is the check on the path?
  ##
  ## `x = x` is legal C++ and the assignment operator must survive it. An operator that
  ## RELEASES a member and only afterwards reads the source's members has, on self-assignment,
  ## read memory it just freed. The two ways to be safe are both visible in the body:
  ##   * guard the work with a comparison of `this` against the source (`if (&o != this)`), or
  ##   * do the reading first and release only once the new value is in hand (copy-and-swap,
  ##     allocate-then-release) — then the release is not followed by any read of the source.
  ## Neither present, and the operator is unsafe for a case the language allows.
  ##
  ## Scoped to `@raii` classes: the declaration that the class owns something its destructor
  ## releases is what makes the release here meaningful. Every `operator=` DEFINITION in the
  ## translation unit is scanned, inline or out of line.
  if ctx.raiiTypes.len == 0: return
  ctx.selfAssign = initTable[string, string]()
  ctx.selfAssignClasses = initHashSet[string]()
  var meths: seq[CXCursor]
  proc mv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if isFuncContainer(c): return cvrRecurse
    if clang_getCursorKind(c) == ckCXXMethod and spelling(c) == "operator=" and
       isBody(bodyOf(c)):
      cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), mv, addr meths)
  for m in meths:
    let cls = spelling(clang_getCursorSemanticParent(m))
    if cls notin ctx.raiiTypes: continue
    let ps = funcParams(m)
    if ps.len != 1: continue
    let pKey = ps[0].key
    let body = bodyOf(m)
    var guarded = false
    # SOURCE OFFSETS, not line numbers: an operator written on one line
    # (`{ delete[] d; d = new char[n]; copy(o.d); }`) has its release and its read of the source
    # on the same line, and a line comparison cannot order them.
    var releaseAt = high(int)
    var lastParamReadAt = -1
    var releaseLine = high(int)
    proc walk(ctx: Ctx, n: CXCursor) =
      let k = clang_getCursorKind(n)
      if k == ckIfStmt:
        # a condition mentioning both `this` and the source is the self-assignment check
        let kids = collectChildren(n)
        if kids.len >= 1:
          var sawThis, sawParam = false
          proc cond(ctx: Ctx, q: CXCursor) =
            if clang_getCursorKind(q) == ckCXXThisExpr: sawThis = true
            if clang_getCursorKind(q) == ckDeclRefExpr and referencedUsr(q) == pKey: sawParam = true
            for ch in collectChildren(q): ctx.cond(ch)
          ctx.cond(kids[0])
          if sawThis and sawParam: guarded = true
      elif (k == ckCallExpr and spelling(n) in ctx.deallocators) or k == ckCXXDeleteExpr:
        for arg in collectChildren(n):
          let (fk, _) = fieldPath(unwrap(arg))
          if fk.startsWith("this::"):
            if startOffset(n) < releaseAt:
              releaseAt = startOffset(n)
              releaseLine = startLine(n)
      elif k == ckDeclRefExpr and referencedUsr(n) == pKey:
        lastParamReadAt = max(lastParamReadAt, startOffset(n))
      for ch in collectChildren(n): ctx.walk(ch)
    ctx.walk(body)
    if not guarded and releaseAt < high(int) and lastParamReadAt > releaseAt:
      ctx.selfAssign[usr(m)] = cls
      ctx.selfAssignClasses.incl cls

include cfront_counts

proc mentionsUnshared(ctx: Ctx, c: CXCursor): bool =
  if clang_getCursorKind(c) in [ckDeclRefExpr, ckMemberRefExpr]:
    let d = clang_getCursorReferenced(c)
    if spelling(d) in ctx.unshared or qualName(d) in ctx.unshared: return true
  for ch in collectChildren(c):
    if ctx.mentionsUnshared(ch): return true

proc collectThreadGiven(ctx: var Ctx, c: CXCursor) =
  ## The variables of this function whose storage some thread is given.
  if clang_getCursorKind(c) == ckCallExpr and spelling(c) in threadStarters:
    for v in ctx.threadObjects(c): ctx.threadGiven.incl v.key
  for ch in collectChildren(c): ctx.collectThreadGiven(ch)

proc collectKeptAddresses(ctx: var Ctx, c: CXCursor, argument: bool) =
  ## The pointer and integer variables whose address goes anywhere but into a call: what is
  ## written through it later cannot be seen at the variable. (A call given the address may change
  ## the variable then, which scanLockUse reports.)
  let k = clang_getCursorKind(c)
  let kids = collectChildren(c)
  if k == ckUnaryOperator and ctx.firstTokenSpelling(c) == "&" and kids.len == 1 and not argument:
    let o = unwrap(kids[0])
    if clang_getCursorKind(o) == ckDeclRefExpr and not recordOf(o).found or
       clang_getCursorKind(o) == ckDeclRefExpr and recordOf(o).pointer:
      ctx.addressKept.incl referencedUsr(o)
  for ch in kids:
    ctx.collectKeptAddresses(ch, k == ckCallExpr or
      (argument and k in [ckUnexposedExpr, ckParenExpr, ckCStyleCastExpr]))

proc lowerMemberInits(ctx: var Ctx, ctor: CXCursor, outp: var seq[Stmt]) =
  ## The initialisers a constructor writes before its body: `A(char *p) : data(new char[n]), q(p)`
  ## is `data = new char[n]; q = p;` ahead of the first statement. They run in the order the class
  ## declares its bases and members, whatever order they are written in.
  let parts = collectChildren(ctor)
  var inits: seq[tuple[order: int, member, value: CXCursor]]
  for i in 0 ..< parts.len - 1:
    let k = clang_getCursorKind(parts[i])
    if k notin [ckMemberRef, ckTypeRef] or clang_isExpression(clang_getCursorKind(parts[i + 1])) == 0:
      continue
    inits.add ((if k == ckMemberRef: startOffset(clang_getCursorReferenced(parts[i])) else: -1),
               parts[i], parts[i + 1])
  inits.sort(proc (x, y: auto): int = cmp(x.order, y.order))
  for (order, m, value) in inits:
    let line = startLine(m)
    let key = "this::" & spelling(m)
    let disp = "this->" & spelling(m)
    var v = unwrap(value)
    if clang_getCursorKind(v) == ckInitListExpr and collectChildren(v).len == 1 and
       isPointerType(clang_getCursorReferenced(m)):
      v = unwrap(collectChildren(v)[0])                  # `q{p}`
    if ctx.refActive: ctx.refEvents(value, outp)
    if clang_getCursorKind(m) == ckMemberRef and isPointerType(clang_getCursorReferenced(m)):
      let al = ctx.allocatedResource(v, spelling(m), line)
      if al.allocates:
        for arg in collectChildren(v): ctx.lowerExprCalls(arg, outp)
        ctx.tracked[key] = true
        outp.add emit(ikFieldAlloc, line, a = disp, b = al.res, aKey = key, cKey = "this")
      elif clang_getCursorKind(v) == ckDeclRefExpr and ctx.tracked.getOrDefault(referencedUsr(v), false):
        outp.add emit(ikFieldStore, line, a = spelling(v), aKey = referencedUsr(v), b = disp,
                      bKey = key)
        ctx.declaredMove(v, disp, key, line, outp)
        ctx.tracked[key] = true
      else: ctx.lowerExprCalls(value, outp)
    elif clang_getCursorKind(m) == ckMemberRef and key in ctx.raiiVars:
      # an owner: it takes what it is built from, a raw pointer (`up(p)`) or another owner
      ctx.scanMayThrow(value, outp)
      let mvs = ctx.ownedOperandsIn(value)
      if mvs.len > 0: ctx.addOwnerEdge(value, line)
      else: ctx.lowerExprCalls(value, outp)
      for mv in mvs:
        ctx.moveOwner(mv.key, mv.disp, line, outp)
        if mv.key notin ctx.raiiVars and mv.key notin ctx.structOwnerVars and
           ctx.tracked.getOrDefault(mv.key, false):
          outp.add emit(ikInterior, line, a = mv.disp, b = disp, aKey = mv.key, bKey = key)
    else: ctx.lowerExprCalls(value, outp)
    ctx.scanDerefs(value, outp)
    ctx.scanInvariantWrites(value, outp)
    ctx.scanGuarded(value, outp)
    ctx.scanInit(value, outp)
    ctx.scanVariant(value, outp)

proc placePackParams(fn: CXCursor) =
  ## Tell apart the parameters of `fn` that one pack expands to.
  packParams = @[]
  var seen = initHashSet[string]()
  var repeated: seq[CXCursor]
  for p in collectChildren(fn):
    if clang_getCursorKind(p) == ckParmDecl and seen.containsOrIncl(usr(p)): repeated.add p
  packParams = repeated

proc trackLoopOwners(ctx: var Ctx, body: CXCursor) =
  ## The locals a loop both releases and allocates into, declared before it
  ## (`p = NULL; while (…) { free(p); p = malloc(n); }`). What they hold at the top of the body is
  ## what the end of it stored, so they are followed from their declaration on and not from the
  ## allocation, which comes later in the source than what releases it on the next turn.
  type Held = tuple[allocated, released: HashSet[string]]
  proc outerLocal(e: CXCursor, loopStart: int): string =
    let v = unwrap(e)
    if clang_getCursorKind(v) != ckDeclRefExpr: return ""
    let d = clang_getCursorReferenced(v)
    if clang_getCursorKind(d) == ckVarDecl and hasAutomaticStorage(d) and startOffset(d) < loopStart:
      return referencedUsr(v)
  proc walk(ctx: var Ctx, n: CXCursor, loopStart: int, held: var Held) =
    let k = clang_getCursorKind(n)
    if k == ckLambdaExpr: return
    let kids = collectChildren(n)
    if loopStart >= 0:
      if k == ckBinaryOperator and kids.len == 2:
        let rhs = unwrap(kids[1])
        let owned = clang_getCursorKind(rhs) == ckCallExpr and spelling(rhs) in ctx.returnContracts and
                    ctx.returnContracts[spelling(rhs)].kind == rcOwned
        if (owned or ctx.allocatedResource(rhs, "", 0).allocates) and ctx.binOperator(n) == "=":
          held.allocated.incl outerLocal(kids[0], loopStart)
      elif k == ckCXXDeleteExpr or (k == ckCallExpr and spelling(n) in ctx.deallocators):
        for arg in kids: held.released.incl outerLocal(arg, loopStart)
    if loopStart < 0 and k in [ckForStmt, ckWhileStmt, ckDoStmt, ckCXXForRangeStmt]:
      var inside: Held
      for ch in kids: ctx.walk(ch, startOffset(n), inside)
      for key in inside.allocated * inside.released:
        if key.len > 0: ctx.tracked[key] = true
    else:
      for ch in kids: ctx.walk(ch, loopStart, held)
  var none: Held
  ctx.walk(body, -1, none)

proc lowerFunction(ctx: ptr Ctx, c: CXCursor): Func =
  ## Lower a function definition's body into its own Func, seeding any `@frees` parameter as an
  ## incoming obligation so the body must discharge it.
  let body = bodyOf(c)
  placePackParams(c)
  var fn = Func(name: spelling(c), symbol: usr(c), line: startLine(c),
                file: fileOf(clang_getCursorLocation(c)),
                isStatic: clang_Cursor_getStorageClass(c) == scStatic,
                copyGaps: ctx.copyGaps.getOrDefault(usr(c), @[]),
                selfAssignCls: ctx.selfAssign.getOrDefault(usr(c), ""))
  # what the function declares about its result, for comparison across files
  for rkey in [spelling(c), qualName(c)]:
    if rkey.len > 0 and ctx.returnContracts.hasKey(rkey) and
       ctx.returnContracts[rkey].kind == rcOwned:
      fn.ownsReturn = true
  fn.nothrow = (spelling(c) in ctx.nothrowFuncs or qualName(c) in ctx.nothrowFuncs) and
               int(clang_getCursorExceptionSpecificationType(c)) notin [1, 4, 9]
  # the key this function's contracts live under: `Class::method` for a member function
  let fnKey = (let q = qualName(c); if q.len > 0 and (ctx.bodyContracts.hasKey(q) or ctx.ownsOut.hasKey(q) or
               ctx.countedBy.hasKey(q) or ctx.invariants.hasKey(q) or ctx.guardedBy.hasKey(q)): q else: spelling(c))
  ctx.callEdges = @[]   # accumulate this function's ownership-flow call edges
  # LONGJMP: what this function declares, whether it is a landing site, and the objects in
  # scope from the start — its by-value class parameters, whose destructors run on return.
  ctx.curOwnsReturn = fn.ownsReturn and
    clang_getCanonicalType(clang_getCursorResultType(c)).kind == tyPointer
  ctx.curFnLongjmps = spelling(c) in ctx.longjmpFuncs or qualName(c) in ctx.longjmpFuncs
  ctx.landingRecs = @[]
  ctx[].checkNoreturnLabels(body)
  ctx.resultOwns = not valueRefers(clang_getCursorResultType(c))
  ctx[].findLandingSites(body)
  ctx[].collectJmpLocals(c, body)
  ctx.curUnique = initHashSet[string]()
  # the `@distinct` sets of this function, its parameters by key and its globals by name
  ctx.curDistinct = @[]
  block:
    var sets = ctx.distinctSets.getOrDefault(spelling(c), @[])
    if qualName(c).len > 0: sets.add ctx.distinctSets.getOrDefault(qualName(c), @[])
    for set in sets:
      var members: seq[string]
      for name in set:
        var key = name
        for p in collectChildren(c):
          if clang_getCursorKind(p) == ckParmDecl and spelling(p) == name: key = usr(p)
        members.add key
      ctx.curDistinct.add members
  ctx[].collectUniqueFacts(c, body)
  ctx[].collectRefFacts(c, body, fnKey)
  # the declared jump target, with `$N` written as this definition's own parameter names, so
  # the longjmps in the body can be checked against it
  ctx.curFnTarget = ""
  for key in [spelling(c), qualName(c)]:
    if key in ctx.longjmpTargets:
      var names: seq[string]
      for p in collectChildren(c):
        if clang_getCursorKind(p) == ckParmDecl: names.add spelling(p)
      let t = ctx.longjmpTargets[key]
      var i = 0
      while i < t.len:
        if t[i] == '$' and i + 1 < t.len and t[i + 1].isDigit:
          var j = i + 1
          while j < t.len and t[j].isDigit: inc j
          let k = parseInt(t[i + 1 ..< j]) - 1
          ctx.curFnTarget.add (if k >= 0 and k < names.len: names[k] else: t[i ..< j])
          i = j
        elif t[i] in Whitespace: inc i
        else:
          ctx.curFnTarget.add t[i]; inc i
      break
  ctx.longjmpEmitted = initHashSet[int]()
  ctx.liveLocals = @[]
  ctx.pendingLocal = @[]
  for p in collectChildren(c):
    if clang_getCursorKind(p) == ckParmDecl:
      let ty = ctx[].destructibleType(p)
      if ty.len > 0:
        ctx.liveLocals.add (spelling(p), ty, $clang_getTypeSpelling(clang_getCursorType(p)),
                            startLine(p))
  # body param seeds (generic): @frees -> ikObligation (must be discharged ->
  # CONTRACT_NOT_HONORED), @borrows -> ikBorrow (non-owning; a stray free is
  # BORROW_FREED). Tracking is enabled so the body's free(p) is recognised.
  let params = funcParams(c)
  # The DEFINING function's param name -> key map. Declared contracts (@counted_by /
  # @invariant / @guarded_by) store their operands as raw exprs and are resolved HERE, against
  # THIS body's params — so a contract declared on a header prototype binds to its
  # implementation in another TU (cross-file: the operand `v->data` keys off THIS `v`).
  var implByName = initTable[string, string]()
  for p in params: implByName[p.name] = p.key
  # SPATIAL: seed declared `@counted_by` (ptr, len) pairs so a bound naming the size
  # parameter covers the buffer parameter (relates `js` to `len`, `tokens` to num_tokens).
  for pair in ctx.countedBy.getOrDefault(fnKey, @[]):
    let buf = resolveInvLValue(implByName, pair.bufExpr)
    let size = resolveInvLValue(implByName, pair.sizeExpr)
    if buf.ok and size.ok:
      ctx.bufSizeSym[buf.key] = (size.key, size.disp, pair.off)
  # INVARIANT: the protected fields of this function (write-barrier + @maintains targets).
  ctx.curProtected = initTable[string, tuple[disp, sizeKey, sizeDisp, rel: string,
                                             sizeUnsigned: bool]]()
  let unsignedKeys = unsignedIntParamKeys(c)
  for inv in ctx.invariants.getOrDefault(fnKey, @[]):
    let lhs = resolveInvLValue(implByName, inv.lhsExpr)
    let rhs = resolveInvLValue(implByName, inv.rhsExpr)
    if not lhs.ok or not rhs.ok: continue
    ctx.curProtected[lhs.key] = (lhs.disp, rhs.key, rhs.disp, inv.rel,
                                 rhs.key in unsignedKeys or rhs.key in ctx.fieldUnsigned)
    # carry the invariant to the engine so the spatial pass can CHAIN through it at an
    # index sink (`i < field` ∧ `field REL size` ⟹ `i < size`). symOff folds the
    # relation to a strict bound: `<=` is `field < size + 1`, `<` is `field < size`.
    fn.invariants.add (lhs.key, rhs.key, rhs.disp, (if inv.rel == "<=": 1 else: 0))
  # INVARIANT (C2): the LOWER invariants — a protected field known `>= lowConst`. Drives
  # the lower write-barrier check and seeds the field's known lower bound at index sinks.
  ctx.curProtectedLow = initTable[string, tuple[disp: string, lowConst: int]]()
  for lo in ctx.lowInvariants.getOrDefault(fnKey, @[]):
    let f = resolveInvLValue(implByName, lo.fieldExpr)
    if not f.ok: continue
    ctx.curProtectedLow[f.key] = (f.disp, lo.lowConst)
    fn.lowInvariants.add (f.key, lo.lowConst)
  # CONCURRENCY: the `@guarded_by(field: lock)` fields of this function — every access to
  # one emits an ikGuardedAccess sink requiring its lock to be held.
  var lockNames = ctx.globalVars           # a parameter hides a global of the same name
  for p in params: lockNames[p.name] = p.key
  ctx.curLockNames = lockNames
  fn.callsUnshared = ctx.unshared.len > 0 and ctx[].mentionsUnshared(body)
  ctx.threadScope = ctx.prog.concurrentAll or fn.name in ctx.prog.concurrentFuncs or
                    fn.callsUnshared
  ctx.threadGiven = initHashSet[string]()
  if ctx.threadScope:
    ctx[].collectThreadGiven(body)
    ctx[].collectLambdaLocals(body)
  ctx.loopHeads = @[]
  ctx.addressKept = initHashSet[string]()
  if ctx.threadScope: ctx[].collectKeptAddresses(body, false)
  ctx.deadRanges = @[]
  ctx.lockSeen[].clear()
  ctx.curUnshared = initHashSet[string]()
  let unsharedNames = ctx.unshared.getOrDefault(fnKey, ctx.unshared.getOrDefault(spelling(c), @[]))
  for i in 0 ..< unsharedNames.len:
    let name = unsharedNames[i]
    if name in implByName: ctx.curUnshared.incl implByName[name]
    elif name == "this": ctx.curUnshared.incl "this"
    elif name in ctx.globalVars: ctx.curUnshared.incl ctx.globalVars[name]
    else: continue
    fn.unsharedKeys.add (lockNames.getOrDefault(name, name), name)
  for key in ctx.curUnshared: fn.body.add emit(ikUnsharedStart, startLine(c), aKey = key)
  if ctx.threadScope:                       # a struct passed by value is this call's own copy
    for i in 0 ..< int(clang_Cursor_getNumArguments(c)):
      let p = clang_Cursor_getArgument(c, cuint(i))
      if clang_getCanonicalType(clang_getCursorType(p)).kind == tyRecord:
        fn.body.add emit(ikUnsharedStart, startLine(c), a = spelling(p), aKey = usr(p))
  for e in ctx.requiresLockByCallee.getOrDefault(fnKey, @[]):
    let lk = resolveInvLValue(lockNames, e)
    if e in ctx.lockClasses: fn.requiresLocks.add (e, e)
    elif lk.ok: fn.requiresLocks.add (ctx.varClass.getOrDefault(lk.key, lk.key), lk.disp)
  ctx.curGuarded = initTable[string, tuple[disp, lockKey, lockDisp: string]]()
  for g in ctx.guardedBy.getOrDefault(fnKey, @[]):
    let field = resolveInvLValue(lockNames, g.fieldExpr)
    var lock = resolveInvLValue(lockNames, g.lockExpr)
    if g.lockExpr in ctx.lockClasses: lock = (true, g.lockExpr, g.lockExpr)
    elif lock.ok and lock.key in ctx.varClass: lock.key = ctx.varClass[lock.key]
    if field.ok and lock.ok:
      ctx.curGuarded[field.key] = (field.disp, lock.key, lock.disp)
  # CONCURRENCY (lock-balance): the `@acquires` / `@releases` lock contracts of this function,
  # resolved to held-set keys (the same key lockKeyOf produces at an acquire/release call).
  for e in ctx.acquiresExprs.getOrDefault(fnKey, @[]):
    let lk = resolveInvLValue(implByName, e)
    if lk.ok: fn.acquiresLocks.add (lk.key, lk.disp)
    elif e in ctx.lockClasses: fn.acquiresLocks.add (e, e)   # `@acquires(X)` names a lock class
  for e in ctx.releasesExprs.getOrDefault(fnKey, @[]):
    let lk = resolveInvLValue(implByName, e)
    if lk.ok: fn.releasesLocks.add (lk.key, lk.disp)
    elif e in ctx.lockClasses: fn.releasesLocks.add (e, e)
  # TYPE-CONFUSION: the `@variant(member : tag == value)` members of this function.
  ctx.curVariants = initTable[string, tuple[disp, tagKey, tagDisp: string, value: int]]()
  for v in ctx.variants.getOrDefault(fnKey, @[]):
    let member = resolveFieldPathExpr(implByName, v.memberExpr)
    let tag = resolveFieldPathExpr(implByName, v.tagExpr)
    if member.ok and tag.ok:
      ctx.curVariants[member.key] = (member.disp, tag.key, tag.disp, v.value)
  ctx.uninitLocals = initHashSet[string]()   # INIT: per-function definite-assignment candidates
  ctx.initAddrTaken = new Table[string, string]
  ctx[].scanStableScalars(c)                # CORRELATED BRANCHES: what cannot change here
  ctx.rawHandedOut = initHashSet[string]()
  ctx.lambdaSpans = @[]
  var seeded = initHashSet[string]()   # param keys given an ownership-contract seed
  ctx.ownsOutParams = initTable[string, string]()   # `@owns(p)` / `@owns(*p)` out-params
  ctx.outStored = initHashSet[string]()
  for (idx, acc) in ctx.ownsOut.getOrDefault(fnKey, @[]):
    if idx < params.len: ctx.ownsOutParams[params[idx].key] = acc
  for (idx, instr, accessor) in ctx.bodyContracts.getOrDefault(fnKey, @[]):
    if idx >= params.len: continue
    let p = params[idx]
    if ctx.ownsOutParams.getOrDefault(p.key, "-") == "": continue   # an `@owns(p)` out-param carries nothing IN
    # An ACCESSOR contract binds the SLOT the contract names, not the parameter: `@frees(*p)`
    # owns the pointee, `@frees(p.f)` the field. Keyed like any other field path so the
    # existing read / release paths through `fieldPath` resolve it unchanged.
    let key = (if accessor.len == 0: p.key else: p.key & "::" & accessor)
    let disp = (if accessor.len == 0: p.name
                elif accessor == "*": "*" & p.name
                elif accessor.startsWith("["): p.name & accessor
                else: p.name & "->" & accessor)
    # The SAME contract declared in two places — the header prototype the file includes and
    # the definition, which is ordinary practice — must seed the parameter ONCE. Seeding it
    # twice created two obligations for one parameter, and the single `free(p)` discharged
    # only the second: a false CONTRACT_NOT_HONORED on a function that honours its contract.
    if key in seeded: continue
    if instr == ikObligation and accessor.len == 0:
      # taken by value: the parameter's destructor releases what it was given. A struct of the
      # program may hold a handle that is a plain number, so `@frees` on one is still checked.
      let t = clang_getCanonicalType(clang_getCursorType(clang_Cursor_getArgument(c, cuint(idx))))
      if t.kind == tyRecord and clang_isPODType(t) == 0 and releasesItself(t, ctx[]) and
         (raiiBaseName($clang_getTypeSpelling(t)) in ctx.raiiTypes or
          "@N@std@" in usr(clang_getTypeDeclaration(t)) or
          ctx.takenBy.getOrDefault(fnKey & "|" & $idx & "|" & accessor).len > 0): continue
    ctx.tracked[key] = true
    seeded.incl key
    let taken = ctx.takenBy.getOrDefault(fnKey & "|" & $idx & "|" & accessor)
    fn.body.add emit(instr, startLine(c), a = disp, aKey = key, b = taken)
    if taken.len > 0: continue                        # what the boundary compares is `@frees`
    if instr == ikObligation: fn.freesParams.add (key, disp)
    if accessor.len == 0 and instr in {ikObligation, ikBorrow}:
      fn.paramContracts.add (idx, (if instr == ikObligation: "frees" else: "borrows"))
  # Every OTHER pointer parameter enters as an undeclared incoming pointer. Using /
  # passing it stays inert (we don't claim ownership, so a pure reader/forwarder is
  # NOT memory-relevant); only RELEASING it is UNCONTRACTED_RELEASE (intake-side
  # default-red). It goes in `incomingPtrs`, NOT `tracked`, so lowerCall emits an
  # ikFree for it only on a deallocator / @frees call, not on a use / pass.
  for p in pointerParams(c):
    if p.key in seeded: continue
    ctx.incomingPtrs.incl p.key
    fn.body.add emit(ikIncomingPtr, startLine(c), a = p.name, aKey = p.key)
  # `@raii` OWNER PARAMETERS — the binding form declares the contract (what KIR emits for
  # every sink): by value (`T v`, moved in at the callsite) or rvalue ref (`T&& v`) -> the
  # callee OWNS it, released by its destructor (ikRaiiAlloc: movable, never a leak); lvalue
  # ref (`T& v` / `const T& v`) -> a BORROW, the caller still owns it (ikBorrow: moving it
  # away is BORROW_MOVED). Tracked so std::move / member uses on the parameter are seen.
  ctx[].collectMoveCandidates(c)
  if ctx.raiiTypes.len > 0:
    for parm in collectChildren(c):
      if clang_getCursorKind(parm) != ckParmDecl: continue
      let pkey = usr(parm)
      if pkey in seeded: continue
      let (tn, rawTy) = ctx[].ownerTypeName(parm)
      let owned = "&&" in rawTy or "&" notin rawTy
      if tn in ctx.raiiTypes:
        ctx.tracked[pkey] = true
        if owned:
          ctx.raiiVars[pkey] = tn
          fn.body.add emit(ikRaiiAlloc, startLine(c), a = spelling(parm), b = tn, aKey = pkey)
        else:
          fn.body.add emit(ikBorrow, startLine(c), a = spelling(parm), aKey = pkey,
                           b = (if tn == movedValueType: movedValueType else: ""))
      elif tn in ctx.structOwnerFields:
        # a struct parameter holding owner fields: by value / && the callee OWNS every field;
        # by lvalue reference every field is a BORROW (moving one away is BORROW_MOVED).
        var fields: seq[tuple[key, disp: string]]
        for f in ctx.structOwnerFields[tn]:
          let fk = pkey & "::" & f.name
          let fd = spelling(parm) & "->" & f.name
          ctx.tracked[fk] = true
          fields.add (fk, fd)
          if owned:
            ctx.raiiVars[fk] = f.cls
            fn.body.add emit(ikRaiiAlloc, startLine(c), a = fd, b = f.cls, aKey = fk)
          else:
            fn.body.add emit(ikBorrow, startLine(c), a = fd, aKey = fk)
        ctx.structOwnerVars[pkey] = fields
    # A MEMBER FUNCTION of a struct holding owner fields (inline or out-of-line: the semantic
    # parent is the class either way) enters owning every such field through `this` — keyed
    # `this::field`, the identity ownerRef gives `this->p` and the implicit-this `p`. Owned
    # like a by-value struct parameter: movable, released by the destructor (never a leak).
    let cls = spelling(clang_getCursorSemanticParent(c))
    if clang_getCursorKind(c) == ckDestructor and cls in ctx.raiiTypes and cls in ctx.ctorAllocs:
      # the DESTRUCTOR of an `@raii` class enters owning every raw member a constructor
      # allocated (ctorAllocs): the class's declared promise is that it releases them here —
      # a member the body never frees is a LEAK, one it frees twice a DOUBLE_FREE.
      for f in ctx.ctorAllocs[cls]:
        let fk = "this::" & f.field
        ctx.tracked[fk] = true
        fn.body.add emit(ikAlloc, startLine(c), a = "this->" & f.field,
                         b = ctx[].resourceFor(f.field, f.line, file = f.file), aKey = fk)
        if f.freed:   # the constructor already released it: a destructor free is a DOUBLE_FREE
          fn.body.add emit(ikFree, startLine(c), a = "this->" & f.field, aKey = fk)
    if cls in ctx.structOwnerFields:
      for f in ctx.structOwnerFields[cls]:
        let fk = "this::" & f.name
        ctx.tracked[fk] = true
        ctx.raiiVars[fk] = f.cls
        fn.body.add emit(ikRaiiAlloc, startLine(c), a = "this->" & f.name, b = f.cls, aKey = fk)
  block:
    var names = ctx.uniqueParams.getOrDefault(fnKey, @[])
    if names.len == 0: names = ctx.uniqueParams.getOrDefault(spelling(c), @[])
    var borrowed: seq[string]
    for (idx, instr, accessor) in ctx.bodyContracts.getOrDefault(fnKey, @[]):
      if instr == ikBorrow and accessor.len == 0 and idx < params.len:
        borrowed.add params[idx].name
    ctx[].keptEscapes(c, body, names, borrowed, fn.body)
    ctx[].keptPassedOn(body, fn.body)
    if ctx.refActive:
      var sets = ctx.distinctSets.getOrDefault(spelling(c), @[])
      if qualName(c).len > 0: sets.add ctx.distinctSets.getOrDefault(qualName(c), @[])
      for set in sets: fn.body.add emit(ikRefDistinct, startLine(c), a = set.join(";"))
  ctx[].rcLower(c, body, fn)
  # stores into a `@calls` pointer that its set does not allow, written in this function (after
  # the parameters' instructions, which a description takes as its `params`)
  block:
    let (first, last, file) = (startOffset(c), endOffset(c), fileOf(clang_getCursorLocation(c)))
    for st in ctx.fnptrStores:
      if st.file == file and st.offset >= first and st.offset < last:
        fn.body.add emit(ikFnAssign, st.line, a = st.pointer, b = st.what, off = st.how)
  ctx[].trackLoopOwners(body)
  if clang_getCursorKind(c) == ckConstructor: ctx[].lowerMemberInits(c, fn.body)
  for child in bodyStmts(body):
    ctx[].lowerStmt(child, fn.body)
  if ctx.ownsOutParams.len > 0:
    var named: seq[tuple[name, key: string]]
    for p in params: named.add (p.name, p.key)
    ctx[].outParamsHandedOut(body, startLine(c), named, fn.body)
  # LANDING PARTS, lowered again now that the whole body has been: the code a longjmp returns
  # into runs after code that comes later in the source — `rows = malloc(…)` below the setjmp
  # is what its `free(rows)` releases, and a first lowering at the setjmp saw `rows` as
  # untracked. Scope is restored to what it was at the setjmp. A site nested in a landing
  # part adds its own record as that part is lowered again.
  var ri = 0
  while ri < ctx.landingRecs.len:
    let rec = ctx.landingRecs[ri]
    inc ri
    let site = ctx.landingSites[rec.siteIdx]
    for part in rec.parts:
      var landBody: seq[Stmt]
      if part.stmts.len > 0:
        let first = startOffset(part.stmts[0])
        let last = endOffset(part.stmts[^1])
        var keep = initHashSet[int]()
        for o in ctx.longjmpEmitted:
          if o < first or o >= last: keep.incl o
        let savedEmitted = ctx.longjmpEmitted
        let savedLive = ctx.liveLocals
        ctx.longjmpEmitted = keep
        ctx.liveLocals = rec.live
        landBody = ctx[].lowerBody(part.stmts)
        for o in savedEmitted: ctx.longjmpEmitted.incl o
        ctx.liveLocals = savedLive
      if rec.site.kind == stIf:
        if rec.site.landingThen: rec.site.thenBody = landBody
        else: rec.site.elseBody = landBody
      elif part.dual:
        # entered on the first return too: keep that lowering, add this one for the landing
        rec.site.cases.add landBody
        rec.site.caseValues.add rec.site.caseValues[part.caseIdx]
        rec.site.caseFirst.add false
        rec.site.caseLanding.add true
      else:
        rec.site.cases[part.caseIdx] = landBody
        rec.site.caseLanding[part.caseIdx] = true
  # a call that may longjmp in a position the lowering never reached is refused, not dropped
  var unlowered: seq[tuple[line: int, callee: string]]
  var unloweredSeen = initHashSet[int]()
  ctx[].unloweredLongjmps(body, unlowered, unloweredSeen)
  for i in countdown(unlowered.high, 0):
    let u = unlowered[i]
    fn.body.insert(emit((if u.callee in setjmpCallees: ikSetjmp else: ikLongjmpUnmodeled),
                        u.line, a = u.callee), 0)
  ctx.liveLocals = @[]
  ctx.pendingLocal = @[]
  var unplaced: seq[Stmt]
  ctx[].unplacedLockUses(body, unplaced)
  for i in countdown(unplaced.high, 0): fn.body.insert(unplaced[i], 0)
  fn.body = rewriteBackwardLoop(fn.body)   # declared goto-loops -> stLoop (fixpoint)
  ctx[].rcFinish(fn)                       # the shares of `@refcounted` types leave this view
  fn.calls = ctx.callEdges
  fn

proc fnVisitor(c, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
  ## Pass 2: every function definition of the file.
  if isFuncContainer(c): return cvrRecurse        # descend into namespace / extern "C" / class
  if isMainFunc(c) and isBody(bodyOf(c)):
    let ctx = cast[ptr Ctx](client)
    let fn = ctx.lowerFunction(c)
    ctx.prog.funcs.add fn
  cvrContinue

proc paramFreeScan(ctx: var Ctx, c: CXCursor) =
  ## For a function DEFINITION, record which of its pointer parameters its visible
  ## body frees (via `free` / a declared deallocator, directly by name). This is a
  ## *possibility* scan (not all-paths): even a conditional free counts, because it
  ## only feeds the advisory "this callee may free the arg — declare @frees". It
  ## never asserts; confirmation is the @frees annotation.
  ##
  ## The scan also records whether the body RETURNS something it released (`returnsFreed`),
  ## which is a fact about the result, not about any parameter — so a parameterless factory
  ## that frees the pointer it hands back is scanned too. (An early `params.len == 0` exit
  ## had skipped those entirely: `int *f(void) { int *q = new int; delete q; return q; }`
  ## handed out a dangling pointer that no caller was warned about.)
  let body = bodyOf(c)
  if not isBody(body): return
  let params = funcParams(c)
  var idxByKey = initTable[string, int]()
  for i, p in params: idxByKey[p.key] = i
  let deallocs = ctx.deallocators   # local copy: a closure cannot capture `var ctx`
  let nullRet = ctx.freeReturnsNull # releases DECLARED to hand back NULL
  var freed = initHashSet[int]()
  let tu = ctx.tu                          # a closure cannot capture `var ctx`
  proc binOp(n: CXCursor): string =
    var toks: ptr CXToken
    var cnt: cuint
    clang_tokenize(tu, clang_getCursorExtent(n), addr toks, addr cnt)
    defer: clang_disposeTokens(tu, toks, cnt)
    let arr = cast[ptr UncheckedArray[CXToken]](toks)
    for i in 0 ..< int(cnt):
      if clang_getTokenKind(arr[i]) == tkPunctuation:
        let t = $clang_getTokenSpelling(tu, arr[i])
        if t == "=": return t
        if t in ["==", "!=", "<=", ">=", "+=", "-="]: return t
    ""
  var freedKeys: HashSet[string]           # every variable the body visibly frees OUTRIGHT
  var returnedKeys: HashSet[string]        # every variable the body returns
  var assignBack: HashSet[string]          # `x = release(x)` — x is the release's RESULT after
  proc walk(n: CXCursor) =
    # `x = release(x)` hands x whatever the release returns (NULL, by the usual convention):
    # x is not a dangling pointer afterwards, so returning it is not handing one out. Recorded
    # separately from an outright `release(x)`.
    if clang_getCursorKind(n) == ckBinaryOperator and binOp(n) == "=":
      let bk = collectChildren(n)
      if bk.len == 2 and clang_getCursorKind(unwrap(bk[0])) == ckDeclRefExpr:
        let lhsKey = referencedUsr(unwrap(bk[0]))
        let rhs = unwrap(bk[1])
        if clang_getCursorKind(rhs) == ckCallExpr and spelling(rhs) in deallocs:
          for ai in 1 ..< collectChildren(rhs).len:
            let a = unwrap(collectChildren(rhs)[ai])
            if clang_getCursorKind(a) == ckDeclRefExpr and referencedUsr(a) == lhsKey:
              assignBack.incl lhsKey
    if clang_getCursorKind(n) == ckCallExpr and spelling(n) in deallocs:
      let kids = collectChildren(n)
      for ai in 1 ..< kids.len:
        let a = unwrap(kids[ai])
        if clang_getCursorKind(a) == ckDeclRefExpr:
          let k = referencedUsr(a)
          if k in idxByKey: freed.incl idxByKey[k]
          freedKeys.incl k
    elif clang_getCursorKind(n) == ckCXXDeleteExpr:
      # `delete p` releases just as `free(p)` does, but it is an EXPRESSION, not a call — so a
      # scan that only looked for calls saw a C++ body that releases as a body that releases
      # nothing. Its callers then learned neither that it takes their pointer nor that what it
      # returns is dangling, and a second release at the caller was silent: the whole
      # new/delete half of a source-frees/sink-frees flow went unreported while the identical
      # malloc/free code was caught.
      for k in collectChildren(n):
        let a = unwrap(k)
        if clang_getCursorKind(a) == ckDeclRefExpr:
          let key = referencedUsr(a)
          if key in idxByKey: freed.incl idxByKey[key]
          freedKeys.incl key
    elif clang_getCursorKind(n) == ckReturnStmt:
      let kids = collectChildren(n)
      if kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckDeclRefExpr:
        returnedKeys.incl referencedUsr(unwrap(kids[0]))
      elif kids.len >= 1 and clang_getCursorKind(unwrap(kids[0])) == ckCallExpr and
           spelling(unwrap(kids[0])) in nullRet:
        # `return release(x);` where the release is DECLARED to hand back NULL: the error path
        # returns NULL, not the pointer it just released — the same reasoning as the
        # `x = release(x); return x;` assign-back one shape over, and licensed by the same
        # declaration rather than assumed. Without it a function with `return(Destroy(k));` on
        # its error paths and `return(k);` on its good ones looked like it hands out what it
        # freed, and every caller's use of the result became a use-after-free risk: 62 findings
        # in ImageMagick's morphology.c from one function.
        let rc = collectChildren(unwrap(kids[0]))
        for ai in 1 ..< rc.len:
          let a = unwrap(rc[ai])
          if clang_getCursorKind(a) == ckDeclRefExpr: assignBack.incl referencedUsr(a)
    for ch in collectChildren(n): walk(ch)
  walk(body)
  if freed.len > 0: ctx.bodyFreesParam[spelling(c)] = freed
  # a function that visibly frees a variable it also returns hands out a dangling pointer:
  # its callers' results are maybe-freed handles (ikMaybeFreedResult)
  for k in freedKeys:
    # ... so a value that is only ever released through the assign-back idiom is NOT a
    # dangling result: the release handed it its own return value (NULL) before it left.
    if k in returnedKeys and k notin assignBack: ctx.returnsFreed.incl spelling(c)

proc fieldUnsignedScan(ctx: var Ctx, c: CXCursor) =
  ## Record every `base->fld` whose member has an UNSIGNED integer type, keyed by the same
  ## field-path key its writes / bounds use, so the INVARIANT establish check can tell that a
  ## size operand that is a field (e.g. `toknext`) is >= 0. A reference reveals the member's
  ## type, so any one use of the field across the TU is enough.
  var found: seq[string]                   # collect locally: a closure cannot capture `var ctx`
  proc walk(n: CXCursor) =
    if clang_getCursorKind(n) == ckMemberRefExpr and isUnsignedInteger(n):
      let (fk, _) = fieldPath(n)
      if fk.len > 0: found.add fk
    for ch in collectChildren(n): walk(ch)
  walk(c)
  for fk in found: ctx.fieldUnsigned.incl fk

proc freeSummaryVisitor(c, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
  ## Pass 1.5: scan each main-file function definition for params it frees, so an
  ## uncontracted callsite can tell whether its callee *visibly* frees the arg; and collect
  ## unsigned-field signedness for the invariant establish check.
  if isFuncContainer(c): return cvrRecurse        # descend into namespace / extern "C" / class
  if isMainFunc(c):
    cast[ptr Ctx](client)[].paramFreeScan(c)
    cast[ptr Ctx](client)[].fieldUnsignedScan(c)
  cvrContinue

proc blankParallelPragmas*(src: string): tuple[text: string, count: int] =
  ## OpenMP / OpenACC directives are the one construct whose BODY libclang hides. With
  ## `-fopenmp` in the compile args — which is how these projects actually build — the parser
  ## attaches the loop to an `OMPParallelForDirective` cursor whose only children are the
  ## captured variable references, so the statement walk never reaches the loop: every
  ## allocation and release inside a `#pragma omp parallel for` body vanished from the IR and a
  ## double free across iterations came back GREEN. The construct cannot be reached through the
  ## cursor API at all, so the directive is removed BEFORE the parse: its text is replaced by
  ## spaces, byte for byte, so every offset, line and column in the AST still points at the
  ## untouched file on disk. The loop then lowers as an ordinary loop — the right reading for
  ## ownership, since a release that conflicts across iterations conflicts whether those
  ## iterations run in sequence or at once. (Races on shared state are the `@threadsafe` axis'
  ## subject; the pragma declares no lock discipline for it to verify.) Blanking happens whether
  ## or not `-fopenmp` reached us, so a file reads the same under either compile line.
  ## A trailing comment on the directive line is left in place (it may carry an annotation), and
  ## so is a comment delimiter, so a `#pragma` quoted inside a block comment cannot lose its
  ## terminator.
  var outp = src
  var count = 0
  let m = src.len
  var i = 0
  while i < m:
    # `# pragma omp …` — spaces are allowed both before the `#` and after it.
    var j = i
    while j < m and src[j] in {' ', '\t'}: inc j
    var isDirective = false
    if j < m and src[j] == '#':
      inc j
      while j < m and src[j] in {' ', '\t'}: inc j
      if src.continuesWith("pragma", j):
        j += 6
        while j < m and src[j] in {' ', '\t'}: inc j
        for w in ["omp", "acc"]:
          if src.continuesWith(w, j) and
             (j + w.len >= m or src[j + w.len] notin IdentChars): isDirective = true
    # the logical line: physical lines joined by a trailing backslash
    var e = i
    var lineStart = i
    while true:
      var le = lineStart
      while le < m and src[le] != '\n': inc le
      var t = le - 1
      while t >= lineStart and src[t] in {' ', '\t', '\r'}: dec t
      if t >= lineStart and src[t] == '\\' and le < m:
        lineStart = le + 1
        continue
      e = le
      break
    if isDirective:
      inc count
      var stop = e                        # do not blank into a comment
      for mark in ["//", "/*", "*/"]:
        let at = src.find(mark, i, e - 1)
        if at >= 0 and at < stop: stop = at
      for p in i ..< stop:
        if outp[p] != '\n': outp[p] = ' '
    i = (if e < m: e + 1 else: m)
  (outp, count)

proc checkContractPackages(ctx: var Ctx, args: seq[string]) =
  ## Check each `@contracts_for` package's `requires:` against the compile line koichiro was
  ## given. A requirement the build CONTRADICTS means the contracts may not describe this build
  ## at all; one the compile line does not settle (the macro comes from a config header, say) is
  ## recorded as unverified — never as satisfied. `version:` is not checkable from source and is
  ## carried as declared.
  var defined = initTable[string, string]()
  for a in args:
    if not a.startsWith("-D"): continue
    let body = a[2 .. ^1]
    let eq = body.find('=')
    if eq > 0: defined[body[0 ..< eq]] = body[eq+1 .. ^1]
    elif body.len > 0: defined[body] = "1"          # `-DNAME` defines it as 1
  for i in 0 ..< ctx.prog.contractPackages.len:
    for req in ctx.prog.contractPackages[i].requires:
      if req.name notin defined:
        ctx.prog.contractPackages[i].unverified.add req.name
      elif req.value.len > 0 and defined[req.name] != req.value:
        ctx.prog.contractPackages[i].mismatched.add(
          req.name & ": contracts assume " & req.value & ", this build has " & defined[req.name])

proc prepare(ctx: var Ctx, args: seq[string], isCpp, collectEffects: bool) =
  ## Everything that has to be known before a function body of the subject file is lowered: what
  ## the annotations declare and what it applies to.
  ctx.nothrowFuncs = initHashSet[string]()
  ctx.longjmpFuncs = initHashSet[string]()
  ctx.longjmpTargets = initTable[string, string]()
  ctx.ownsOut = initTable[string, seq[tuple[idx: int, accessor: string]]]()
  ctx.addrOf = initTable[string, tuple[key, disp: string]]()
  ctx.pointeeAlias = initTable[string, string]()
  ctx.dynType = initTable[string, string]()
  ctx.newClass = initTable[string, string]()
  ctx.baseClasses = initHashSet[string]()
  proc bv(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    if clang_getCursorKind(c) == ckCXXBaseSpecifier:
      let b = clang_getCursorDefinition(clang_getTypeDeclaration(
                clang_getCanonicalType(clang_getCursorType(c))))
      if clang_Cursor_isNull(b) == 0: cast[ptr HashSet[string]](client)[].incl usr(b)
    cvrRecurse
  if isCpp: discard clang_visitChildren(clang_getTranslationUnitCursor(ctx.tu), bv, addr ctx.baseClasses)
  ctx.slotRes = initTable[string, string]()
  ctx.lambdaBodies = initTable[string, seq[Stmt]]()
  ctx.lambdaMemOp = initHashSet[string]()
  ctx.prog.resources = initTable[string, Resource]()
  ctx.ownerRes = initTable[string, string]()
  ctx.tracked = initTable[string, bool]()
  ctx.fieldBaseVars = initHashSet[string]()
  ctx.bufSizeSym = initTable[string, tuple[symKey, symDisp: string, off: int]]()
  ctx.copyLines = initTable[int, string]()
  ctx.namedContracts = @[]
  ctx.drainLines = initTable[int, string]()
  ctx.linkFields = initHashSet[string]()
  ctx.listTypes = initTable[string, string]()
  ctx.varKeys = initTable[string, string]()
  ctx.varTypes = initTable[string, string]()
  ctx.localVars = initHashSet[string]()
  ctx.uninitLocals = initHashSet[string]()
  ctx.initAddrTaken = new Table[string, string]
  ctx.fieldUnsigned = initHashSet[string]()
  ctx.localArrayVars = initHashSet[string]()
  ctx.localAddrVars = initHashSet[string]()
  ctx.arenaCreate = initTable[string, string]()
  ctx.arenaAlloc = initHashSet[string]()
  ctx.prog.quarantined = initHashSet[int]()
  ctx.prog.escapesLines = initHashSet[int]()
  ctx.prog.reallocLines = initHashSet[int]()
  # These must be initialised BEFORE the comment scan: `@allocator` registers its family
  # (and its release functions) while parsing, and a later init would wipe what it stored.
  ctx.customAllocRes = initTable[string, string]()
  ctx.customRealloc = initHashSet[string]()
  ctx.freeReturnsNull = initHashSet[string]()
  ctx.deallocators = ["free"].toHashSet
  ctx.collectAnnotations()
  if subjectFile.len > 0:
    # an included file's functions are under the checks that file opts into
    template own(sites: untyped) = sites.keepItIf(it.file == subjectFile)
    own(ctx.koichiroSites)
    own(ctx.spatialSites)
    own(ctx.concurrentSites)
    own(ctx.initSites)
    own(ctx.typecheckSites)
    own(ctx.refSites)
  if not collectEffects and ctx.prog.effectMarkers.len > 0:
    raise newException(CFrontError, "@verify requires a --safety project; it cannot be ignored in ordinary analysis")
  ctx.checkContractPackages(args)   # do the shipped contracts describe THIS build?
  ctx.detectLockOrderConflicts()
  # recognise every declared `free:` deallocator (plus builtin free) as a release
  for r in ctx.prog.resources.values:
    if r.freeId.len > 0: ctx.deallocators.incl r.freeId
    for fid in r.freeIds: ctx.deallocators.incl fid
    # …and every declared `link:` field, so a walk along it lowers as a walk (ikLinkRead)
    if r.linkId.len > 0: ctx.linkFields.incl r.linkId
  for f in ctx.listTypes.values: ctx.linkFields.incl f
  let root = clang_getTranslationUnitCursor(ctx.tu)
  discard clang_visitChildren(root, contractVisitor, addr ctx)  # pass 1: collect contracts
  ctx.resolveContracts()                                        # bind ownership contracts (generic)
  ctx.resolveNamedContracts()                                   # `@contract F { … }` — by NAME
  ctx.bindSharedContracts()                                     # what other files declare
  ctx.resolveRaiiTypes()                                        # bind `@raii` owner classes
  ctx.scanCtorAllocs()                                          # raw members ctors allocate into
  ctx.scanRaiiCopySafety()                                      # the rule of three, per @raii class
  ctx.scanSelfAssignSafety()                                    # `x = x` must not read freed memory
  ctx.scanOwnerCopySites()                                      # ...and where either one is reached
  ctx.scanRaiiDestructors()                                     # an @raii class with no destructor
  ctx.scanFoldableStatics()                                     # provably-constant statics / fns
  ctx.resolveKoichiroCoverage()                                    # bind `@koichiro` opt-in markers
  ctx.resolveSpatialCoverage()                                  # bind `@spatial` opt-in markers
  ctx.resolveThreadsafeCoverage()                               # bind `@threadsafe` opt-in markers
  ctx.resolveInitCoverage()                                     # bind `@initcheck` opt-in markers
  ctx.resolveTypecheckCoverage()                                # bind `@typecheck` opt-in markers
  ctx.resolveVariants()                                         # bind `@variant(member: tag==v)`
  ctx.resolveCountedBy()                                        # bind `@counted_by` (ptr,len) pairs
  ctx.resolveUnique()
  ctx.resolveRefs()                                             # bind `@refcheck`, `@invalidates`, `@preserves`
  ctx.resolveInvariants()                                       # bind `@invariant` protected fields
  ctx.resolveGuardedBy()                                        # bind `@guarded_by(field: lock)`
  ctx.resolveLockScope()                                        # bind `@set_once`, `@unshared`
  ctx.resolveGuardedMembers()                                   # bind single-arg `@guarded_by(lock)`
  ctx.resolveLockClasses()                                      # bind `@lock_class(X)` lock identity
  ctx.resolveLockAliases()                                      # v3 stage 2: verified pointer-alias class
  ctx.resolveFnptrTargets()                                     # v3 stage 4: `@calls` fnptr target sets
  ctx.checkFnptrStores()                                        # ... and every store into them
  ctx.resolveLockContracts()                                    # bind `@acquires` / `@releases`
  ctx.resolveRequiresLock()                                     # bind `@requires_lock` preconditions
  ctx.checkConfinedVars()                                       # which threads use a `@confined` variable
  ctx.collectSectionData()                                      # what `@lock_start` .. `@lock_end` cover
  for lo in ctx.lockOrders: ctx.prog.lockOrder.add (lo.a, lo.b)  # declared @lock_order pairs
  ctx.bodyFreesParam = initTable[string, HashSet[int]]()
  ctx.returnsFreed = initHashSet[string]()
  discard clang_visitChildren(root, freeSummaryVisitor, addr ctx) # pass 1.5: visible-free summary

proc lowerReached(ctx: var Ctx, args: seq[string], isCpp, collectEffects: bool) =
  ## The verdict of a function rests on the functions it hands resources to. Those the file
  ## defines are checked with it; the others whose definition is in view are lowered here:
  ##   * the instances of its templates, with the types they are called with. A template's own
  ##     body leaves open which functions it calls;
  ##   * the functions of an included file that is itself under `@koichiro`, checked under that
  ##     file's annotations and lines. Where it is not, its functions stay unchecked, and the
  ##     coverage says so.
  var done = initHashSet[string]()
  for fn in ctx.prog.funcs: done.incl fn.symbol
  var order: seq[string]
  var headers = initTable[string, ref Ctx]()
  var queue = ctx.wanted
  var i = 0
  while i < queue.len:
    let def = clang_getCursorDefinition(queue[i])
    inc i
    if clang_Cursor_isNull(def) != 0 or not isBody(bodyOf(def)): continue
    if done.containsOrIncl(usr(def)): continue
    let loc = clang_getCursorLocation(def)
    if clang_Location_isInSystemHeader(loc) != 0: continue
    if clang_Location_isFromMainFile(loc) != 0:
      subjectFile = ""
      ctx.wanted = @[]
      let fn = lowerFunction(addr ctx, def)
      ctx.prog.reached.add fn
      queue.add ctx.wanted
      continue
    let file = fileOf(loc)
    if not ctx.koichiroSites.anyIt(it.file == file): continue
    subjectFile = file
    if file notin headers:
      let h = new Ctx
      h.tu = ctx.tu
      h.shared = ctx.shared
      h.exceptionsOn = ctx.exceptionsOn
      h.isCpp = isCpp
      h[].prepare(args, isCpp, collectEffects)
      h.prog.funcs = @[]
      headers[file] = h
      order.add file
    let h = headers[file]
    h.wanted = @[]
    let fn = lowerFunction(addr h[], def)
    h.prog.funcs.add fn
    queue.add h.wanted
  subjectFile = ""
  packParams = @[]
  for file in order: ctx.prog.headers.add headers[file].prog

proc parseCFile*(path: string, extraArgs: seq[string] = @[], collectEffects = false,
                 shared = SharedContracts()): Program =
  let idx = clang_createIndex(0, 0)
  if idx.isNil: raise newException(CFrontError, "clang_createIndex failed")
  let lower = path.toLowerAscii
  let isCpp = lower.endsWith(".cpp") or lower.endsWith(".cc") or
              lower.endsWith(".cxx") or lower.endsWith(".hpp") or lower.endsWith(".hh")
  var args = (if isCpp: @["-x", "c++", "-std=c++17"] else: @["-std=c11"]) & extraArgs
  # Where the target is Windows, clang leaves the body of a template unparsed until it is used,
  # and a body that is not in the tree cannot be checked. Last, so that no build option undoes it.
  if isCpp: args.add "-fno-delayed-template-parsing"
  let compileLine = args                          # what the project compiles with
  # clang's builtin headers, when the compile line does not say where they are: where they
  # are is a matter of this libclang's installation, not of the project
  var namesResources = false
  for a in args:
    if a == "-resource-dir" or a.startsWith("-resource-dir=") or a == "-nobuiltininc" or
       a == "-nostdinc": namesResources = true
  if not namesResources:
    let resources = clangResourceDir()
    if resources.len > 0: args.add ["-resource-dir", resources]
  workingDirectory = ""
  for i, a in args:
    if a.startsWith("-working-directory="): workingDirectory = a["-working-directory=".len .. ^1]
    elif a == "-working-directory" and i + 1 < args.len: workingDirectory = args[i + 1]
  if workingDirectory.len > 0: workingDirectory = absolutePath(workingDirectory)
  var cargs = allocCStringArray(args)
  defer: deallocCStringArray(cargs)
  # A parallel directive hides the loop it wraps from the cursor API (blankParallelPragmas):
  # hand clang an in-memory copy with the directive spaced out, same length, same lines.
  var srcText = ""
  var originalText = ""
  var unsaved: CXUnsavedFile
  var nUnsaved = 0.cuint
  try:
    originalText = readFile(path)
    let (text, nPragma) = blankParallelPragmas(originalText)
    if nPragma > 0:
      srcText = text
      unsaved = CXUnsavedFile(filename: path.cstring, contents: srcText.cstring,
                              length: srcText.len.culong)
      nUnsaved = 1
  except CatchableError:
    discard        # unreadable here is unreadable for clang too: let the parse report it
  let tu = clang_parseTranslationUnit(idx, path.cstring, cargs, args.len.cint,
                                      (if nUnsaved > 0: addr unsaved else: nil), nUnsaved, 0)
  if tu.isNil:
    clang_disposeIndex(idx)
    raise newException(CFrontError, "failed to parse " & path)
  defer:
    clang_disposeTranslationUnit(tu)
    clang_disposeIndex(idx)
  # A non-nil TU can still be a PARTIAL parse: libclang recovers from a missing include or a
  # type error and hands back an AST in which the affected functions simply never lower, so
  # the file then looks clean (nothing to check) and the gate passes it — a false pass. Read
  # the diagnostics and REFUSE: an error-severity diagnostic is a parse failure (PARSE_ERROR,
  # exit 2), never "ok". Sound by refusal: an AST we cannot trust is not analysed silently.
  var nErr = 0
  var firstErr = ""
  for i in 0 ..< int(clang_getNumDiagnostics(tu)):
    let d = clang_getDiagnostic(tu, cuint(i))
    if clang_getDiagnosticSeverity(d) >= (if collectEffects: 2 else: 3):
      # Mandatory effect mode also refuses compiler warnings, including ignored
      # attributes/options whose hidden effects cannot safely be assumed absent.
      inc nErr
      if firstErr.len == 0: firstErr = $clang_getDiagnosticSpelling(d)
    clang_disposeDiagnostic(d)
  if nErr > 0:
    raise newException(CFrontError, "parse of " & path & " produced " & $nErr &
      " error diagnostic(s), so the AST is partial and cannot be treated as analysed; first: " &
      firstErr)
  var ctx = Ctx(tu: tu, shared: shared)
  # C++ with exceptions on: a call without a nothrow guarantee is an unwinding exit
  # (ikMayThrow). C has none; `-fno-exceptions` in the compile args turns them off.
  ctx.exceptionsOn = isCpp and "-fno-exceptions" notin args
  ctx.isCpp = isCpp
  keyAlias = initTable[string, string]()
  subjectFile = ""
  packParams = @[]
  ctx.prepare(args, isCpp, collectEffects)
  let root = clang_getTranslationUnitCursor(tu)
  discard clang_visitChildren(root, fnVisitor, addr ctx)        # pass 2: lower bodies
  ctx.lowerReached(args, isCpp, collectEffects)
  if isCpp:                                                     # what a longjmp would skip
    ctx.keepNontrivialLocals(idx, path, args, (if nUnsaved > 0: srcText else: originalText))
  if collectEffects:
    var effectsCpp = isCpp
    for arg in args:
      if "c++" in arg: effectsCpp = true
    ctx.prog.effects = collectEffectFacts(tu, effectsCpp, compileLine, nUnsaved > 0,
      ctx.prog.effectMarkers, (path, originalText))
  result = ctx.prog
