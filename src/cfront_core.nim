## Shared foundation for the libclang front-end: the parse-time context `Ctx`,
## the allocator vocabulary, and the small cursor / comment helpers used across
## the front-end modules (annotations / lowering / contracts). Keeping `Ctx` and
## these utilities here lets the front-end be split by responsibility without
## circular imports — see frontend_c.nim for the driver.

import std/[tables, strutils, sets]
import ir, clang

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

  FuncSig* = tuple[file, name: string, line: int,
                   params: seq[tuple[name, key: string]], hasBody: bool, qual: string]
    ## one function declaration with its ordered parameters. `hasBody` = false for a bare
    ## prototype; `qual` = `Class::method` for a member function ("" otherwise) — the key its
    ## contracts are stored under.

  LandingSite* = object
    ## A setjmp a longjmp can return to: the whole condition of an `if` or a `switch`, at any
    ## depth of the function body (not inside a `try`).
    id*: int                ## its number in the translation unit (the IR's landing id)
    stmtOff*: int           ## offset of the `if` / `switch` statement
    callOff*: int           ## offset of the setjmp call
    line*: int              ## line of the setjmp call
    buf*: string            ## its jmp_buf as written, whitespace dropped
    thenLands*: bool        ## `if`: the THEN branch is where a longjmp returns
    regionEnd*: int         ## every path to an offset in [callOff, regionEnd) runs this setjmp
                            ## first: the rest of its block, up to the next `case` label of a
                            ## switch body or a label a `goto` from outside can reach
    loops*: seq[tuple[first, last, line: int]] ## the loops around it (a `goto` back edge
                            ## included): code before it in one of them may run after it

  LandingRec* = object
    ## A lowered landing site, waiting for its landing part to be lowered again after the whole
    ## body: that part runs after code later in the source, whose allocations it releases.
    site*: Stmt             ## the stIf / stSwitch
    siteIdx*: int           ## index into `landingSites`
    live*: seq[tuple[name, typ, disp: string, line: int]] ## C++ objects in scope at the setjmp
    parts*: seq[tuple[stmts: seq[CXCursor], caseIdx: int, dual: bool]]
                            ## the code a longjmp returns into: the landing branch of an `if`
                            ## (`caseIdx` -1), or each case group of a `switch` a non-zero value
                            ## can enter (`dual`: the first return can enter it too), followed
                            ## by the groups it falls through into

type Ctx* = object  ## module-local state during a single parse (all fields public
                    ## so the responsibility-split modules can populate them)
  tu*: CXTranslationUnit
  exceptionsOn*: bool               ## C++ with exceptions enabled (not C, not `-fno-exceptions`):
                                    ## a call without a nothrow guarantee is an unwinding exit
  nothrowFuncs*: HashSet[string]    ## callees vouched `@nothrow` (by name). `noexcept` itself is
                                    ## read from the declaration — no annotation needed for it
  isCpp*: bool                      ## the translation unit is C++ (destructors exist)
  longjmpFuncs*: HashSet[string]    ## functions declared `@longjmps` (by name): a call to one is
                                    ## a possible non-local jump out of the caller
  curFnLongjmps*: bool              ## the function being lowered is itself declared `@longjmps`
  longjmpTargets*: Table[string, string] ## function -> the jmp_buf it jumps to, as declared
                                    ## (`@longjmps_to(e)` / `longjmps: e`); `$N` and parameter
                                    ## names stand for the call's arguments
  curFnTarget*: string              ## the jmp_buf the function being lowered declares it jumps
                                    ## to, in its own parameter names ("" = none declared)
  landingSites*: seq[LandingSite]   ## the landing sites of the function being lowered
  landingRecs*: seq[LandingRec]     ## ... and their lowered statements, whose landing branches
                                    ## are lowered again once the whole body has been
  jmpLocals*: HashSet[string]       ## the non-volatile automatic locals and parameters of that function
  landingCount*: int                ## landing sites numbered so far in this translation unit
  longjmpEmitted*: HashSet[int]     ## offsets of the calls already lowered as ikMayLongjmp
  liveLocals*: seq[tuple[name, typ, disp: string, line: int]] ## C++: the automatic objects of class
                                    ## type in scope at this point of the function (their
                                    ## destructors are what a longjmp would skip)
  pendingLocal*: seq[tuple[name, typ, disp: string, line: int]] ## declared by the statement being
                                    ## lowered: in scope only once its initializer has run
  ownsOut*: Table[string, seq[tuple[idx: int, accessor: string]]] ## funcname -> its `@owns(p)` /
                                    ## `@owns(*p)` out-parameters (index, "" = the param itself
                                    ## (a reference), "*" = its pointee)
  ownsOutParams*: Table[string, string] ## the CURRENT function's out-params: param key -> accessor
  pointeeAlias*: Table[string, string]
    ## a pointer variable's key -> the SLOT key its `*` denotes, when that slot carries an
    ## ownership contract seeded on another name. `void *v` cast into `char **p` still derefs
    ## to the same object, so `@frees(*v)` has to reach the `free(*p)` the body actually writes.
  addrOf*: Table[string, tuple[key, disp: string]] ## pointer local -> the LOCAL it currently points
                                    ## at (`char **dataPtr = &data;`): `*dataPtr = x` assigns `data`,
                                    ## `y = *dataPtr` copies it. Dropped on any other assignment.
  throwEmitted*: bool               ## lowerCallCore already emitted this call's ikMayThrow (an
                                    ## `@owns(p)` out-param: the exit precedes the new obligation)
  prog*: Program
  ownerRes*: Table[string, string]  ## owner var name -> resource name (from @mem)
  memByLine*: seq[(int, string)]    ## (decl line, resource name) for nearest-above fallback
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
  linkFields*: HashSet[string]      ## every field name some resource / type declares as `link:`
  listTypes*: Table[string, string] ## record type name -> its `link:` field, from
                                    ## `@list <Type> { link: <field> }`: the collection is a
                                    ## property of the TYPE, so it reaches allocations made
                                    ## through a project's own `@allocator` family too
  varTypes*: Table[string, string]  ## local / parameter key -> the RECORD NAME its pointer
                                    ## type points at ("Cluster" for `Cluster *c`), so an
                                    ## allocation can be recognised as a collection node
  varKeys*: Table[string, string]   ## local / parameter display name -> its identity key, so a
                                    ## by-NAME annotation (`@drains(head)`) reaches the handle
  declMarkers*: Table[int, InstrKind] ## decl line -> IR to emit on that decl (generic
                                      ## decl-marker store: @nullable -> ikNullable, etc.)
  # --- generic annotation-contract stores (plugin registry, annotations/) ----
  # Raw sites are appended by the generic collector; the resolver (frontend_c)
  # binds each site to its function, populating the resolved stores below. No
  # per-annotation field/case: adding a contract is a one-line registration.
  rawAnn*: Table[string, seq[RawSite]]  ## keyword -> raw annotation sites
  argContracts*: Table[string, seq[tuple[idx: int, instr: InstrKind, accessor: string]]] ## funcname -> callsite arg effect per arg index (@frees->ikFree, @moves->ikMove). `accessor` names WHAT the callee acts on relative to the arg: "" = the arg itself (`@frees(p)`); "*" = the POINTEE (`@frees(*p)`, so a `&var` arg transfers `var` — cross-file `T**`); a field name = that field (`@frees(p.f)`, so a struct-var arg transfers `arg.f` — cross-file struct source/sink).
  bodyContracts*: Table[string, seq[tuple[idx: int, instr: InstrKind, accessor: string]]]
    ## funcname -> body param seed per param index (@frees->ikObligation, @borrows->ikBorrow).
    ## `accessor` is "" for the parameter itself, "*" for its POINTEE (`@frees(*p)`, the
    ## `T**` out-parameter sink), or a field / constant element (`@frees(p.f)`, `@frees(p[2])`).
    ## An accessor form seeds the SLOT — keyed like any field path, `<param usr>::<accessor>` —
    ## so the declared release is verified inside the callee and not merely trusted at the
    ## callsite.
  funcFreesGlobal*: Table[string, seq[tuple[usr, name: string]]] ## funcname -> file-scope GLOBALs it frees. `@frees(g)` where `g` is a global (not a parameter): a zero-arg sink that releases a module-global handed to it through that global (the static-global source/sink form). At any call to the fn, the caller frees the global's origin — which `g = data` aliased in the caller's scope.
  returnContracts*: Table[string, ReturnContract] ## funcname -> return-value contract (@owns / @arena_alloc)
  funcFlags*: HashSet[string]       ## funcnames carrying a boolean flag (@must_use)
  funcSigs*: seq[FuncSig]           ## every function decl with its ordered params
  dynType*: Table[string, string]   ## a base pointer / reference local -> the class it was
                                    ## constructed as (`Base *b = new Derived`, `Base &b =
                                    ## Derived()`): a virtual call through it dispatches to
                                    ## `Derived::method`, whose contract is the one that applies
  newClass*: Table[string, string]  ## a pointer local -> USR of the class `new` constructed for it
                                    ## (`Base *b = new Derived` -> Derived), for `delete b`
  baseClasses*: HashSet[string]     ## USRs of every class some class in the TU derives from
  fieldUnsigned*: HashSet[string]   ## field-path keys (`<base-USR>::fld`) whose member has an
                                    ## UNSIGNED integer type, collected from every `base->fld`
                                    ## reference. The INVARIANT establish check consults this so a
                                    ## `field = -1` SET can establish `field < toknext` when the
                                    ## size operand `toknext` is an unsigned field (hence >= 0).
  localVars*: HashSet[string]       ## USRs of automatic-storage locals (stack vars)
  localArrayVars*: HashSet[string]  ## USRs of local array vars (name decays to a stack pointer)
  localAddrVars*: HashSet[string]   ## USRs of pointer vars currently holding a pointer into a local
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
  tracked*: Table[string, bool]     ## decl USRs that currently carry an obligation
  fieldBaseVars*: HashSet[string]   ## USRs of LOCAL vars used as a field-path container (`b` of
                                    ## `b->buf = malloc()`): a whole-struct `return b` of one is a
                                    ## self-evident transfer that discharges its fields (#2b)
  bufSizeSym*: Table[string, tuple[symKey, symDisp: string, off: int]] ## SPATIAL: buffer key ->
                                    ## the identifier giving its allocation element count, plus a
                                    ## constant OFFSET: the buffer holds `symKey + off` elements
                                    ## (`malloc(n)` -> off 0; a declared `@counted_by(buf: mask + 1)`
                                    ## -> off 1, the power-of-two ring-buffer idiom). A symbolic
                                    ## bound `idx < symKey + b` covers it iff `b <= off` (after the
                                    ## invariant chain). Keyed by a parameter USR or a struct
                                    ## field-path key (`<base-USR>::field`) for a field buffer.
  incomingPtrs*: HashSet[string]    ## USRs of pointer params with NO ownership contract
                                    ## (ikIncomingPtr). NOT `tracked`: using / passing one
                                    ## stays inert; only RELEASING it emits an ikFree, so a
                                    ## pure reader/forwarder is not memory-relevant. Freeing
                                    ## it is UNCONTRACTED_RELEASE (intake-side default-red).
  deallocators*: HashSet[string]    ## callee names that count as a release (free + declared free:)
  returnsFreed*: HashSet[string]    ## funcnames whose VISIBLE body frees a local it then returns
                                    ## (a dangling result): `x = f()` is a maybe-freed handle
  bodyFreesParam*: Table[string, HashSet[int]] ## funcname -> param indices its VISIBLE body
                                    ## frees (directly by name). Drives the "possible
                                    ## double-free" advisory at uncontracted callsites
                                    ## whose callee visibly frees but has no @frees.
  lockOrders*: seq[tuple[line: int, a, b: string]]  ## `@lock_order(a < b)` declarations
  initSites*: seq[tuple[file: string, line: int]] ## `@initcheck` opt-in marker locations
  raiiNames*: HashSet[string]        ## `@raii(Name)`: owner classes declared by NAME
  validAfterMoveNames*: HashSet[string] ## `@valid_after_move(Name)`: classes declared by NAME
  validAfterMoveSites*: seq[tuple[file: string, line: int]] ## `@valid_after_move` marker locations
  validAfterMoveTypes*: HashSet[string] ## the classes that DEFINE the state a moved-from object
                                     ## is left in (bare names): reading one after a move is
                                     ## reading a defined value, so it is not followed
  foldedStatics*: Table[string, int64] ## file-scope `static` integer vars PROVABLY constant in this
                                     ## TU (initialised, never assigned / incremented / address-taken
                                     ## anywhere in it): USR -> value, folded in conditions
  lambdaBodies*: Table[string, seq[Stmt]] ## a local bound to a LAMBDA -> its lowered body. The
                                     ## body runs where the lambda is CALLED, not where it is
                                     ## defined, so it is stored here and spliced at each `v()`
  lambdaMemOp*: HashSet[string]      ## those whose body allocates or releases (a lambda used in
                                     ## any other way — passed on, returned — is then refused)
  slotRes*: Table[string, string]    ## container element slot key -> the resource its elements
                                     ## hold (so a range-for can re-arm one element per iteration)
  foldedFns*: Table[string, int64]   ## `static` functions whose whole body is `return <const>;`:
                                     ## USR -> value, a call to one folds in conditions
  ctorAllocs*: Table[string, seq[tuple[field: string, line: int, freed: bool]]] ## class -> raw
                                     ## members a CONSTRUCTOR allocates into (`data = malloc(...)`):
                                     ## an `@raii` class's destructor must release each (else LEAK).
                                     ## `freed`: the constructor itself already released it (then
                                     ## the destructor's release is a DOUBLE_FREE)
  initAddrTaken*: ref Table[string, string] ## INIT: uninitialised locals whose address was taken,
                                     ## not yet passed a call or a store through a pointer
  ctorAllocSites*: Table[string, seq[tuple[ctor: string,
                   found: seq[tuple[field: string, line: int, freed: bool]]]]] ## class -> each
                                     ## constructor (USR) and the members it allocates into
  copyGapClasses*: Table[string, seq[string]] ## `@raii` class -> the copy operations it owes
                                     ## but does not have ("copy constructor" / "copy assignment
                                     ## operator"), from scanRaiiCopySafety
  copyGaps*: Table[string, seq[tuple[cls, what: string, line: int]]] ## USR of a function -> the
                                     ## places in it that COPY such a class. See `Func.copyGaps`.
  selfAssignClasses*: HashSet[string] ## the classes those operators belong to, so an explicit
                                     ## `x = x` at a call site can be recognised as reaching one
  selfAssign*: Table[string, string] ## USR of an `operator=` that releases a member and then
                                     ## reads the source, with no `this`-vs-source guard -> its
                                     ## class. `x = x` reads freed memory. See scanSelfAssignSafety.
  raiiSites*: seq[tuple[file: string, line: int]] ## `@raii` marker locations: the class / struct /
                                     ## class template declared just below each is an RAII OWNER
                                     ## type (unique_ptr / kir_owned_scalar) whose instances own a
                                     ## resource their destructor releases at scope exit
  moveCandidates*: HashSet[string]   ## decl USRs of the class-type VALUES (`std::string`, a
                                     ## container, a class of the program) that some `std::move`
                                     ## in their function names: each is followed as a movable
                                     ## value, so reading it after the move and before it is given
                                     ## a value again is USE_AFTER_MOVE. A value nothing moves is
                                     ## not followed
  raiiTypes*: HashSet[string]        ## the bound `@raii` owner class names (bare, no template
                                     ## args / namespace): a local of one of these types is an
                                     ## ikRaiiAlloc origin — movable, never a leak
  raiiVars*: Table[string, string]   ## decl USR -> owner class name for every RAII-owner
                                     ## variable lowered so far: a reassignment `y = std::move(x)`
                                     ## (an `operator=` call) re-owns y afresh and moves x out
  structOwnerFields*: Table[string, seq[tuple[name, cls: string]]] ## struct / class name -> its
                                     ## owner-typed fields (an `@raii` class or unique_ptr): a local /
                                     ## parameter of that struct carries one RAII origin per field
  structOwnerVars*: Table[string, seq[tuple[key, disp: string]]] ## struct variable USR -> the field-
                                     ## path keys of its owner fields, so `std::move(h)` moves them all
                                    ## (definite-assignment axis; resolved like spatialSites).
  typecheckSites*: seq[tuple[file: string, line: int]] ## `@typecheck` opt-in marker locations
                                    ## (tagged-union type-confusion axis; resolved like spatialSites).
  variantSites*: seq[tuple[file: string, line: int, spec: string]] ## `@variant(member : tag ==
                                    ## value)` sites — a union member is the active variant only when
                                    ## the discriminant `tag == value`. Resolved per function.
  variants*: Table[string, seq[tuple[memberExpr, tagExpr: string, value: int]]] ## funcname -> the
                                    ## RAW operand exprs of each `@variant`, resolved to keys in
                                    ## fnVisitor against the defining function's params (cross-file).
  curVariants*: Table[string, tuple[disp, tagKey, tagDisp: string, value: int]] ## member key ->
                                    ## (disp, the discriminant field + the value it must equal) for
                                    ## the function being lowered. scanVariantAccess consults it.
  stableScalars*: HashSet[string]
    ## CORRELATED BRANCHES: integer / enum locals and parameters this function never assigns
    ## after their declaration and never takes the address of. Their value cannot change between
    ## two tests of them, so a branch that learns one is a fact the whole rest of the path keeps —
    ## which is what makes `if (want) p = malloc(…); … if (want) free(p);` decidable, and the
    ## second of two `switch (type)` in a row analysable against the first.
  uninitLocals*: HashSet[string]    ## USRs of local scalar/pointer vars DECLARED without an
                                    ## initializer in the function being lowered — the reads of
                                    ## these are instrumented (ikInitRead) for the init pass.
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
  setOnceMember*: HashSet[string]   ## ... the USRs of the members so declared
  unsharedSites*: seq[tuple[file: string, line: int, names: string]] ## `@unshared(a, b)`
  unshared*: Table[string, seq[string]] ## ... function name -> the variable names
  curUnshared*: HashSet[string]     ## ... the keys of this function's own
  threadGiven*: HashSet[string]     ## the variables of this function some thread is given
  threadVar*: string                ## the `std::thread` variable being initialised
  loopHeads*: seq[tuple[index, text, id: string]] ## the enclosing loops that count through a range
  confinedSites*: seq[tuple[file: string, line: int]] ## `@confined` on a struct or a variable
  confined*: HashSet[string]        ## ... the USRs so declared
  confinedNames*: HashSet[string]   ## ... the struct names of `@confined(A, B)`
  sectionSites*: seq[tuple[file: string, line: int, name, lock: string, start: bool]]
                                    ## `@lock_start(name: lock)` / `@lock_end(name)`
  sections*: seq[tuple[file: string, first, last: int, name, lock: string]] ## ... paired
  confinedBad*: Table[string, string] ## `@confined` variable -> why more than one thread uses it
  sectionData*: Table[string, seq[tuple[lock, key: string]]] ## field or variable USR -> the locks
                                    ## of the sections it is used in (`key` "" = not a global)
  curLockNames*: Table[string, string] ## name -> key of what a lock operand can name here
  addressKept*: HashSet[string]     ## pointers and integers of this function whose address is kept
                                    ## in another variable: they can change at any later point
  threadScope*: bool                ## the function being lowered is under `@threadsafe`
  globalVars*: Table[string, string] ## file-scope variable name -> USR
  lockRecords*: ref Table[string, string] ## record USR -> the name of the lock it holds ("" = none)
  lockSeen*: ref HashSet[string]    ## the field accesses the lock check has been given, so that
                                    ## one the lowering never reached is reported, not dropped
  deadRanges*: seq[tuple[first, last: int]] ## source ranges dropped as unreachable (`if (0)`)
  guardedMember*: Table[string, string] ## field-decl USR -> the sibling lock field's NAME, from a
                                    ## single-arg `@guarded_by(lock)`. scanGuardedAccess looks up the
                                    ## accessed field's decl USR here and synthesises `base->lock`.
  lockClassSites*: seq[tuple[file: string, line: int, name: string]] ## `@lock_class(X)` sites — on a
                                    ## lock DECLARATION (a global var), naming the lock's identity
                                    ## CLASS. Resolves the USR<->class so every acquire/contract keys
                                    ## by the author's class string (no USR / no same-name collision).
  varClass*: Table[string, string] ## lock var DECL USR -> its `@lock_class` name. lockKeyOf keys a
                                    ## classed global by the class (CHECKED: the mapping is derived
                                    ## from the decl, not trusted). Cross-file identity by class name.
  lockClasses*: HashSet[string]    ## the set of declared `@lock_class` names — a contract operand
                                    ## (`@acquires(X)` / `@lock_order(X < Y)`) that names one keys by it.
  fnCallsSites*: seq[tuple[file: string, line: int, spec: string]] ## `@calls(f, g, ...)` sites — on
                                    ## a function-pointer DECLARATION (var / field / param), naming
                                    ## the exhaustive set of functions it may point to (v3 stage 4).
  fnptrTargets*: Table[string, HashSet[string]] ## fnptr DECL USR -> its declared target function
                                    ## names. An indirect call resolves through it (an empty/absent
                                    ## set while holding a lock = UNDECLARED_INDIRECT_CALL); an
                                    ## assignment of a function outside it = UNDECLARED_FN_TARGET
                                    ## (the annotation-vs-implementation check). CHECKED, not trusted.
  fieldClass*: Table[string, string] ## lock FIELD DECL USR -> its `@lock_class` name (v3 stage 3).
                                    ## Unlike a global (keyed BY class so all instances collide), a field
                                    ## lock keys by INSTANCE (`<base-USR>::lock`) and merely CARRIES the
                                    ## class — so two distinct instances of the same class (`a->lock`,
                                    ## `b->lock`) are recognised as the same-class pair that needs a
                                    ## canonical acquire order (address ordering), not silently undecidable.
  lockAliasClass*: Table[string, string] ## local-pointer USR -> the lock CLASS it is a VERIFIED alias
                                    ## of (v3 stage 2). A pointer JOINS a class only by being assigned
                                    ## `&<classed-lock>` (unambiguously: every write is the same class
                                    ## and its address never escapes), so acquire/release through it
                                    ## keys by the class — cross-function order works through pointers,
                                    ## not just direct globals. CHECKED, not trusted (single-class def);
                                    ## an ambiguous pointer keeps USR keying (the existing residual).
  guardedBy*: Table[string, seq[tuple[fieldExpr, lockExpr: string]]] ## funcname -> the RAW operand
                                    ## exprs of `@guarded_by(field: lock)`, resolved to keys in
                                    ## fnVisitor against the DEFINING function's params (cross-file).
  curGuarded*: Table[string, tuple[disp, lockKey, lockDisp: string]] ## guarded field key ->
                                    ## (disp, the lock that must be held) for the function being
                                    ## lowered. scanGuardedAccess consults it at each field access.
  acquireSites*: seq[tuple[file: string, line: int, expr: string]] ## `@acquires(lock)` sites — in a
                                    ## `@threadsafe` scope a VERIFIED lock-balance contract (the lock
                                    ## is left held at exit); outside one it stays advisory (t42).
  releaseSites*: seq[tuple[file: string, line: int, expr: string]] ## `@releases(lock)` sites — in a
                                    ## `@threadsafe` scope the lock is held at entry and must be
                                    ## released before return; outside one it stays advisory.
  acquiresExprs*: Table[string, seq[string]] ## funcname -> RAW `@acquires` lock exprs (in a
                                    ## @threadsafe scope), resolved to keys in fnVisitor (cross-file).
  releasesExprs*: Table[string, seq[string]] ## funcname -> RAW `@releases` lock exprs (in a
                                    ## @threadsafe scope), resolved to keys in fnVisitor (cross-file).
  requiresLockSites*: seq[tuple[file: string, line: int, expr: string]] ## `@requires_lock(m)`
                                    ## sites — a callee precondition: every call site in a
                                    ## `@threadsafe` caller must hold `m`. Bound to the callee below.
  requiresLockByCallee*: Table[string, seq[string]] ## callee name -> the required lock DISPLAY
                                    ## names (matched against the caller's held-set by display, exact
                                    ## for global / file-scope locks). lowerCall emits a sink per call.
  koichiroSites*: seq[tuple[file: string, line: int]]  ## `@koichiro` opt-in marker locations
                                    ## (resolved to a function below, or file-level)
  spatialSites*: seq[tuple[file: string, line: int]]  ## `@spatial` opt-in marker locations
                                    ## (bounds axis; resolved like koichiroSites)
  countedBySites*: seq[tuple[file: string, line: int, spec: string]] ## `@counted_by(buf: size,
                                    ## …)` sites: declares a pointer/array PARAMETER is sized by
                                    ## another parameter (the `(ptr, len)` pair ubiquitous in C
                                    ## APIs). Resolved to per-function (bufKey -> sizeKey) pairs.
  countedBy*: Table[string, seq[tuple[bufExpr, sizeExpr: string, off: int]]] ## funcname ->
                                    ## the RAW operand exprs (`v->data`, `v->cap`) of `@counted_by`,
                                    ## resolved to keys in fnVisitor against the DEFINING function's
                                    ## params — so a contract declared on a header prototype binds to
                                    ## the implementation in another TU (cross-file). off = `+ k` size.
  uniqueSites*: seq[tuple[file: string, line: int, spec: string]] ## `@unique(p, q)` sites
  uniqueParams*: Table[string, seq[string]] ## function -> the pointer parameters it declares
                                    ## exclusive: no other argument of a call may reach the
                                    ## same object, and the body may not keep the pointer
  uqAddrCount*: Table[string, int]  ## the function being lowered: variable -> how often its
                                    ## address is taken (`&x`, or an array used as a pointer)
  uqAssigned*: HashSet[string]      ## ... the variables it assigns or steps
  uqLocals*: HashSet[string]        ## ... its automatic locals
  uqParams*: HashSet[string]        ## ... its parameters
  uqLoops*: seq[tuple[first, last: int]] ## ... the source ranges of its loops
  curUnique*: HashSet[string]       ## ... and the parameters it declares `@unique` itself
  uqHasGoto*: bool                  ## ... and whether it has a `goto` (a possible loop)
  refSites*: seq[tuple[file: string, line: int]] ## `@refcheck` opt-in marker locations
  invalidatesSites*: seq[tuple[file: string, line: int, spec: string]] ## `@invalidates(p)` sites
  preservesSites*: seq[tuple[file: string, line: int, spec: string]]   ## `@preserves(p)` sites
  invalidatesParams*: Table[string, seq[string]] ## function -> what it may reallocate or release
                                    ## the storage of: parameter names, `$N`, `this`, globals
  preservesParams*: Table[string, seq[string]]   ## function -> what it declares it leaves in place
  returnsIntoSites*: seq[tuple[file: string, line: int, spec: string]] ## `@returns_into(p)` sites
  returnsInto*: Table[string, seq[string]] ## function -> the parameters whose storage its result
                                    ## points into (parameter names or `$N`); present and
                                    ## empty when it declares that it points into none
  refAggFields*: Table[string, seq[tuple[key: string, steps: seq[string]]]]
                                    ## in the function being lowered: a local struct or array ->
                                    ## the members of it that hold a reference into managed
                                    ## storage, each followed under a key of its own
  refLambdas*: Table[string, CXCursor] ## ... a local bound to a lambda -> the lambda
  distinctSites*: seq[tuple[file: string, line: int, spec: string]] ## `@distinct(a, b)` sites
  distinctSets*: Table[string, seq[seq[string]]] ## function -> each `@distinct(...)` on it: the
                                    ## parameters (names) and globals it declares to be
                                    ## different objects for the length of a call
  globalUsrs*: Table[string, string] ## file-scope variable name -> USR, for those declarations
  curDistinct*: seq[seq[string]]    ## the `@distinct` sets of the function being lowered, each
                                    ## member a parameter's key or a global's name
  refExclusive*: HashSet[string]    ## in the function being lowered: its `@unique` parameters
  refReferences*: HashSet[string]   ## ... its parameters and locals of reference type
  refDeclared*: bool                ## ... whether it declares what it may reallocate or release
  refMayInvalidate*: seq[string]    ## ... and the parameters and globals that declaration names
  refParamOf*: Table[string, string] ## in the function being lowered: a parameter, or a local
                                    ## that refers into what one holds -> that parameter's name
  refReturnsDeclared*: bool         ## ... whether it declares `@returns_into`
  refReturns*: seq[string]          ## ... and the parameters it names
  refActive*: bool                  ## the function being lowered emits reference events
  refTargets*: HashSet[string]      ## ... its locals that can hold a pointer, reference or
                                    ## iterator into storage something else manages
  refPromised*: Table[string, string] ## ... the variables through which it reaches what it
                                    ## declares `@preserves` -> the declared name
  refPromisedGlobals*: HashSet[string] ## ... and the globals it declares `@preserves`
  refRangeBodies*: Table[int, tuple[synth, disp, varKey, varDisp, source: string, line: int]]
                                    ## ... its range-`for` loops, by the start of the body: the
                                    ## key standing for the loop's own iterators, and the loop
                                    ## variable when it refers into the range
  curKept*: Table[string, tuple[param: string, borrow: bool]]
                                    ## the variables of the function being lowered that hold a
                                    ## pointer it may not keep — an `@unique` or `@borrows`
                                    ## parameter (`borrow` unless declared `@unique`) or a local
                                    ## copy of one — and the parameter each derives from
  invariantSites*: seq[tuple[file: string, line: int, spec: string]] ## `@invariant(lvalue rel
                                    ## expr)` sites: a declared data-structure invariant relating a
                                    ## PROTECTED field/var to a size (the jsmn `toknext <= num_tokens`).
  maintainsLines*: HashSet[int]     ## lines carrying `@maintains(...)` — a write here is a declared,
                                    ## invariant-preserving write (so it is not UNGUARDED_INVARIANT_WRITE).
  invariants*: Table[string, seq[tuple[lhsExpr, rel, rhsExpr: string]]] ## funcname -> the RAW
                                    ## operand exprs + relation (`<`/`<=`) of each UPPER `@invariant`,
                                    ## resolved to keys in fnVisitor against the DEFINING function's
                                    ## params (so a header-declared invariant binds to the impl).
  lowInvariants*: Table[string, seq[tuple[fieldExpr: string, lowConst: int]]]
                                    ## INVARIANT (C2): funcname -> LOWER invariants as the RAW field
                                    ## expr + constant (`@invariant(field >= c)` / `> c`). Resolved in
                                    ## fnVisitor (cross-file). A field may appear in both upper + lower.
  curProtectedLow*: Table[string, tuple[disp: string, lowConst: int]]
                                    ## protected field key -> (disp, the declared constant lower
                                    ## bound) for the function being lowered. The write-barrier and
                                    ## the lower @maintains preservation check (ikLowInvariantCheck)
                                    ## use this, in parallel with `curProtected` (upper).
  curProtected*: Table[string, tuple[disp, sizeKey, sizeDisp, rel: string,
                     sizeUnsigned: bool]] ## protected field key -> (disp, the size operand it
                                    ## is bounded by, the relation `<`/`<=`, and whether that
                                    ## size operand has an unsigned type) for the function being
                                    ## lowered. The write-barrier and the @maintains / @establish
                                    ## preservation checks use this. `sizeUnsigned` lets a
                                    ## `field = 0` SET establish `field <= size` (`0 <= size`).
  gotoNoreturnLines*: HashSet[int]  ## lines carrying `@goto_noreturn` — the label on (or
                                    ## just below) such a line is a non-returning terminus
  gotoFinallyLines*: HashSet[int]   ## lines carrying `@goto_finally` — the label on (or just
                                    ## below) such a line is the cleanup convergence funnel
  gotoBackwardLines*: HashSet[int]  ## lines carrying `@goto_backward` — the goto on that line
                                    ## is a declared loop back-edge (modelled via the fixpoint)
  rcKeep*: HashSet[string]          ## REFERENCE COUNTING, the function being lowered: its pointers
                                    ## to a counted type that the ownership view still describes
                                    ## (the object a constructor allocates, the parameter a
                                    ## release function frees). Every other one is a share.
  rcStrip*: HashSet[string]         ## ... and those it does not
  rcZeroIfs*: seq[tuple[line: int, thenNonZero: bool]] ## ... a release function's zero tests
  callEdges*: seq[CallEdge]         ## ownership-relevant call edges of the function
                                    ## currently being lowered (reset per function in
                                    ## fnVisitor, then attached to its Func.calls)

const allocators* = ["malloc", "calloc", "realloc", "aligned_alloc", "strdup", "wcsdup", "strndup"]

const lockAcquirers* = ["pthread_mutex_lock", "pthread_spin_lock", "pthread_rwlock_wrlock",
                        "pthread_rwlock_rdlock", "mtx_lock"]
  ## CONCURRENCY: callee names that ACQUIRE the lock named by their first argument (`&m`).
  ## A recognised acquire makes the lock held on the path. (trylock is conditional — not here.)
const lockReleasers* = ["pthread_mutex_unlock", "pthread_spin_unlock", "pthread_rwlock_unlock",
                        "mtx_unlock"]
  ## CONCURRENCY: callee names that RELEASE the lock named by their first argument.
const lockTryAcquirers* = ["pthread_mutex_trylock", "pthread_spin_trylock",
                           "pthread_rwlock_trywrlock", "pthread_rwlock_tryrdlock", "mtx_trylock"]
  ## CONCURRENCY: callee names that CONDITIONALLY acquire the lock named by their first argument —
  ## they return 0 (success: lock HELD) or nonzero (failure: NOT held). The lock is therefore held
  ## only on the success branch, recognised via the enclosing `if` condition (parseTrylockCond),
  ## never as an unconditional ikLockAcquire. Re-trylocking a held lock does NOT deadlock (it
  ## returns EBUSY), so trylock is deliberately not a DOUBLE_LOCK site.

proc collectChildren*(parent: CXCursor): seq[CXCursor] =
  ## Immediate children, in source order (visitor returns continue, no recurse).
  var kids: seq[CXCursor]
  proc v(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    cast[ptr seq[CXCursor]](client)[].add c
    cvrContinue
  discard clang_visitChildren(parent, v, addr kids)
  # a call of a checked builtin: without the arguments the function itself does not have
  let added = fortifiedCall(parent)
  if added.len > 0:
    for i in countdown(added.high, 0):
      if added[i] + 1 < kids.len: kids.delete(added[i] + 1)
  kids

proc unwrap*(c: CXCursor): CXCursor =
  ## Peel transparent wrappers (UnexposedExpr / ParenExpr) and C-style casts to
  ## the real node. A cast like `(char *)malloc(...)` / `free((void*)p)` is
  ## transparent to pointer identity here, so we track its operand — the last
  ## child (after an optional TypeRef for a non-builtin target type). Without this
  ## the ubiquitous `(T *)malloc(...)` idiom hides the allocation from the engine.
  result = c
  while true:
    let k = clang_getCursorKind(result)
    if k == ckUnexposedExpr or k == ckParenExpr:
      let kids = collectChildren(result)
      if kids.len == 1: result = kids[0]
      else: break
    elif k == ckCStyleCastExpr:
      let kids = collectChildren(result)
      if kids.len >= 1: result = kids[^1]
      else: break
    else: break

proc commentBody*(text: string): string =
  ## Strip the `//` or `/* */` delimiters, returning the trimmed inner text.
  var s = text.strip()
  if s.startsWith("//"): s = s[2 .. ^1]
  elif s.startsWith("/*"):
    s = s[2 .. ^1]
    if s.endsWith("*/"): s = s[0 .. ^3]
  s.strip()
