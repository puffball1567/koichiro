## What the annotations of one file declare, before any of it is bound to the code below it.
##
## An annotation is text at a line. Reading it needs nothing of the language it stands in, so the
## readers (`read_annotations.nim` and the plugins here) fill this record for any front end. Which
## function or field a site belongs to is for the side that knows the code to say.

import std/[tables, strutils, sets]
import ../ir

type CFrontError* = object of CatchableError

type
  ReturnKind* = enum
    ## What a `return`-value contract makes the call result at the assignment.
    rcOwned        ## `@owns`: the call returns a fresh owned obligation (factory)
    rcArenaFromArg ## `@arena_alloc`: the result borrows from the arena passed as arg 1

  ReturnContract* = object
    kind*: ReturnKind

  RawSite* = tuple[file: string, line: int, param: string]
    ## one raw annotation site, before binding to a function (collectors append these)

type Declared* = object of RootObj
  prog*: Program
  ownerRes*: Table[string, string]  ## owner var name -> resource name (from @mem)
  memByLine*: seq[(int, string)]    ## (decl line, resource name) for nearest-above fallback
  memElsewhere*: Table[string, seq[(int, string)]] ## the same for the files included, by file
  moveLines*: seq[int]              ## lines carrying a `@move` annotation
  copyLines*: Table[int, string]    ## line carrying `@copy` -> resource name ("" if unspecified)
  drainLines*: Table[int, string]   ## line carrying `@drains(head)` -> the head handle's NAME:
                                    ## the loop at (or just below) that line releases every
                                    ## element of the intrusive collection rooted there
  namedContracts*: seq[tuple[fn, kw, param: string]]
                                    ## `@contract <Fn> { frees: p, borrows: q }` — an ownership
                                    ## contract declared BY NAME instead of above a declaration,
                                    ## so a project you may not edit can be contracted from a
                                    ## comment-only overlay header. Each entry is one (function,
                                    ## keyword, parameter) triple; the resolver binds them to
                                    ## every matching signature exactly as the inline form does,
                                    ## body obligation included — so it is checked, not trusted.
  listTypes*: Table[string, string] ## record type name -> its `link:` field, from
                                    ## `@list <Type> { link: <field> }`: the collection is a
                                    ## property of the TYPE, so it reaches allocations made
                                    ## through a project's own `@allocator` family too
  declMarkers*: Table[int, InstrKind] ## decl line -> IR to emit on that decl (generic
                                      ## decl-marker store: @nullable -> ikNullable, etc.)
  rawAnn*: Table[string, seq[RawSite]]  ## keyword -> raw annotation sites
  customAllocRes*: Table[string, string] ## `@allocator` alloc-fn name -> the resource its
                                    ## result owns. A project's own malloc wrappers declared
                                    ## ONCE become vocabulary: every call site is a tracked
                                    ## allocation of a DECLARED resource (so an unreleased one
                                    ## is a definite LEAK, and releasing it with the wrong
                                    ## function is WRONG_DEALLOCATOR) — no per-site `@mem`.
  customRealloc*: HashSet[string]   ## `@allocator ... { realloc: f }` — continues an obligation
  freeReturnsNull*: HashSet[string] ## release functions DECLARED to return NULL, so the
                                    ## `p = release(p)` idiom leaves p null (owning nothing,
                                    ## and releasing it again is the defined no-op)
  arenaCreate*: Table[string, string] ## arena create-fn name -> arena resource name (`@arena`)
  arenaAlloc*: HashSet[string]      ## arena alloc-fn names (`p = alloc(R,...)` borrows from R)
  deallocators*: HashSet[string]    ## callee names that count as a release (free + declared free:)
  lockOrders*: seq[tuple[line: int, a, b: string]]  ## `@lock_order(a < b)` declarations
  initSites*: seq[tuple[file: string, line: int]] ## `@initcheck` opt-in marker locations
  raiiNames*: HashSet[string]        ## `@raii(Name)`: owner classes declared by NAME
  validAfterMoveNames*: HashSet[string] ## `@valid_after_move(Name)`: classes declared by NAME
  validAfterMoveSites*: seq[tuple[file: string, line: int]] ## `@valid_after_move` marker locations
  raiiSites*: seq[tuple[file: string, line: int]] ## `@raii` marker locations: the class / struct /
                                     ## class template declared just below each is an RAII OWNER
                                     ## type (unique_ptr / kir_owned_scalar) whose instances own a
                                     ## resource their destructor releases at scope exit
  typecheckSites*: seq[tuple[file: string, line: int]] ## `@typecheck` opt-in marker locations
                                    ## (tagged-union type-confusion axis; resolved like spatialSites).
  variantSites*: seq[tuple[file: string, line: int, spec: string]] ## `@variant(member : tag ==
                                    ## value)` sites — a union member is the active variant only when
                                    ## the discriminant `tag == value`. Resolved per function.
  concurrentSites*: seq[tuple[file: string, line: int]] ## `@threadsafe` opt-in marker locations
                                    ## (lock-discipline axis; resolved like spatialSites — to a
                                    ## function below, or file-level). Gates `@guarded_by` access.
  guardedBySites*: seq[tuple[file: string, line: int, spec: string]] ## `@guarded_by(field: lock)`
                                    ## sites in the GATING form (a `:` present): the field is a data
                                    ## race unless `lock` is held at every access. Resolved per
                                    ## function. The single-arg form (`@guarded_by(lock)` on a struct
                                    ## member) is collected in guardedMemberSites and bound by type.
  guardedMemberSites*: seq[tuple[file: string, line: int, lockName: string]] ## single-arg
                                    ## `@guarded_by(lock)` sites — on a STRUCT MEMBER declaration, the
                                    ## sibling field `lock` guards it. resolveGuardedMembers binds each
                                    ## to the nearest field's decl USR; at an access `base->field` the
                                    ## lock `base->lock` must be held (the per-instance, type-bound
                                    ## version of the two-arg form). In a `@threadsafe` scope it GATES
                                    ## (UNGUARDED_ACCESS); otherwise it stays advisory.
  setOnceSites*: seq[tuple[file: string, line: int]] ## `@set_once` on a struct member
  unsharedSites*: seq[tuple[file: string, line: int, names: string]] ## `@unshared(a, b)`
  confinedSites*: seq[tuple[file: string, line: int]] ## `@confined` on a struct or a variable
  confinedNames*: HashSet[string]   ## ... the struct names of `@confined(A, B)`
  sectionSites*: seq[tuple[file: string, line: int, name, lock: string, start: bool]]
                                    ## `@lock_start(name: lock)` / `@lock_end(name)`
  lockClassSites*: seq[tuple[file: string, line: int, name: string]] ## `@lock_class(X)` sites — on a
                                    ## lock DECLARATION (a global var), naming the lock's identity
                                    ## CLASS. Resolves the USR<->class so every acquire/contract keys
                                    ## by the author's class string (no USR / no same-name collision).
  fnCallsSites*: seq[tuple[file: string, line: int, spec: string]] ## `@calls(f, g, ...)` sites — on
                                    ## a function-pointer DECLARATION (var / field / param), naming
                                    ## the exhaustive set of functions it may point to (v3 stage 4).
  acquireSites*: seq[tuple[file: string, line: int, expr: string]] ## `@acquires(lock)` sites — in a
                                    ## `@threadsafe` scope a VERIFIED lock-balance contract (the lock
                                    ## is left held at exit); outside one it stays advisory (t42).
  releaseSites*: seq[tuple[file: string, line: int, expr: string]] ## `@releases(lock)` sites — in a
                                    ## `@threadsafe` scope the lock is held at entry and must be
                                    ## released before return; outside one it stays advisory.
  requiresLockSites*: seq[tuple[file: string, line: int, expr: string]] ## `@requires_lock(m)`
                                    ## sites — a callee precondition: every call site in a
                                    ## `@threadsafe` caller must hold `m`. Bound to the callee below.
  koichiroSites*: seq[tuple[file: string, line: int]]  ## `@koichiro` opt-in marker locations
                                    ## (resolved to a function below, or file-level)
  spatialSites*: seq[tuple[file: string, line: int]]  ## `@spatial` opt-in marker locations
                                    ## (bounds axis; resolved like koichiroSites)
  countedBySites*: seq[tuple[file: string, line: int, spec: string]] ## `@counted_by(buf: size,
                                    ## …)` sites: declares a pointer/array PARAMETER is sized by
                                    ## another parameter (the `(ptr, len)` pair ubiquitous in C
                                    ## APIs). Resolved to per-function (bufKey -> sizeKey) pairs.
  uniqueSites*: seq[tuple[file: string, line: int, spec: string]] ## `@unique(p, q)` sites
  refSites*: seq[tuple[file: string, line: int]] ## `@refcheck` opt-in marker locations
  invalidatesSites*: seq[tuple[file: string, line: int, spec: string]] ## `@invalidates(p)` sites
  preservesSites*: seq[tuple[file: string, line: int, spec: string]]   ## `@preserves(p)` sites
  returnsIntoSites*: seq[tuple[file: string, line: int, spec: string]] ## `@returns_into(p)` sites
  distinctSites*: seq[tuple[file: string, line: int, spec: string]] ## `@distinct(a, b)` sites
  invariantSites*: seq[tuple[file: string, line: int, spec: string]] ## `@invariant(lvalue rel
                                    ## expr)` sites: a declared data-structure invariant relating a
                                    ## PROTECTED field/var to a size (the jsmn `toknext <= num_tokens`).
  maintainsLines*: HashSet[int]     ## lines carrying `@maintains(...)` — a write here is a declared,
                                    ## invariant-preserving write (so it is not UNGUARDED_INVARIANT_WRITE).
  gotoNoreturnLines*: HashSet[int]  ## lines carrying `@goto_noreturn` — the label on (or
                                    ## just below) such a line is a non-returning terminus
  gotoFinallyLines*: HashSet[int]   ## lines carrying `@goto_finally` — the label on (or just
                                    ## below) such a line is the cleanup convergence funnel
  gotoBackwardLines*: HashSet[int]  ## lines carrying `@goto_backward` — the goto on that line
                                    ## is a declared loop back-edge (modelled via the fixpoint)

proc commentBody*(text: string): string =
  ## Strip the `//` or `/* */` delimiters, returning the trimmed inner text.
  var s = text.strip()
  if s.startsWith("//"): s = s[2 .. ^1]
  elif s.startsWith("/*"):
    s = s[2 .. ^1]
    if s.endsWith("*/"): s = s[0 .. ^3]
  s.strip()

const annBindWindow* = 6
  ## How many lines below an annotation comment its function may start. Each resolver
  ## binds an annotation to the NEAREST function below it (smallest fn.line >= site.line)
  ## within this window — the window only caps an orphan annotation from binding to a
  ## far-away function. 6 accommodates several STACKED annotations on one function (e.g.
  ## `@counted_by` + two `@invariant` lines on jsmn-style code), which a tight window dropped.

proc ownerTail*(varName: string): string =
  ## The last component of an owner path: `b->data` / `s.data` / `X::data` -> `data`. A `@mem`
  ## declares the FIELD it owns (`owner: data`) above `b->data = malloc(…)`, so the declaration
  ## and the allocation site spell the same object differently.
  var t = varName
  for sep in ["->", "::", "."]:
    let at = t.rfind(sep)
    if at >= 0: t = t[at + sep.len .. ^1]
  t

proc resourceFor*(ctx: Declared, varName: string, line: int, isNew = -1, file = ""): string =
  ## Resolve which declared resource an allocation belongs to: the nearest @mem ABOVE the line
  ## whose `owner` names this variable — by its full spelling or by its last path component, so
  ## `owner: data` covers `b->data = malloc(…)`. Nearest-above and not merely "any @mem naming
  ## it", because the same owner name recurs in every function of a file (`data` in every Juliet
  ## function) and picking the LAST one brought its deallocator with it: a false
  ## WRONG_DEALLOCATOR. Else any @mem naming it.
  ##
  ## Else the nearest @mem above whatever it owns — one declaration per resource KIND, several
  ## locals of that kind (`char *n = new char[8];` beside the member the class declares). That
  ## last step is a guess about identity, so it is held to the one thing the site does state:
  ## the allocation FLAVOUR. A `new` cannot belong to a resource released by `free`, nor a
  ## `malloc` to one released by `delete`. Without that check `Base *obj = new Base;` next to an
  ## unrelated `@mem … { free: free, owner: data }` took on THAT resource's identity and
  ## `delete obj` read as WRONG_DEALLOCATOR against a resource it has nothing to do with.
  ## An allocation nothing names at all resolves to "" — UNKNOWN_RESOURCE, declare it.
  ##
  ## `file`: the included file `line` is a line of, where it is not one of the file analysed.
  let declared = (if file in ctx.memElsewhere: ctx.memElsewhere[file] else: ctx.memByLine)
  var best = ""
  var bestLine = -1
  let tail = ownerTail(varName)
  for (l, name) in declared:
    if l <= line and l > bestLine:
      let owner = ctx.prog.resources.getOrDefault(name).ownerId
      if owner == varName or owner == tail:
        best = name; bestLine = l
  if best.len > 0: return best
  if varName in ctx.ownerRes: return ctx.ownerRes[varName]
  bestLine = -1
  for (l, name) in declared:
    if l <= line and l > bestLine:
      if isNew >= 0:
        let f = ctx.prog.resources.getOrDefault(name).freeId
        let byDelete = f.startsWith("delete")
        if byDelete != (isNew == 1): continue
      best = name; bestLine = l
  best
