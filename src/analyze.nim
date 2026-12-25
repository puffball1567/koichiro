## Linear-typestate memory-safety analysis (temporal core).
##
## Each allocation is an "origin" carrying a free-once obligation. Variables map
## to origins; copies alias the same origin, interior pointers derive from it.
## Flow-sensitive state is tracked as a *set* of possible AllocStates per origin
## so that branches merge soundly (may-set: the union of both paths).

import std/[tables, algorithm, os, sets, sequtils, strutils]
import ir, contract_share

type
  AllocState* = enum asOwned, asFreed, asMoved, asMaybeFreed, asEscaped
    ## asMaybeFreed: the origin was passed to an uncontracted callee whose VISIBLE body frees
    ## it. A per-PATH fact like the others — the branch that does it is usually the branch that
    ## returns (`if (bad) return Destroy(k);`), and holding the fact world-wide made every later
    ## line of the function a use-after-free risk: 490 of ImageMagick's 1135 findings, nearly
    ## all of them on paths the release cannot reach.
    ## asEscaped: ownership left koichiro's view here (stored into a location it cannot follow, or
    ## handed to an uncontracted callee). The escape was already reported, so the origin is not
    ## also called a leak — but only ON THE PATH THAT ESCAPED IT. Held function-wide, an escape
    ## on one branch silenced a real leak on another: `if (c) { s->buf = p; return; }` and the
    ## fall-through that drops `p` came back GREEN.
    ##
    ## Which is why an escape CLEARS asOwned rather than sitting beside it. Adding the flag to a
    ## still-owned state made `{asOwned, asEscaped}` mean two different things — "escaped on this
    ## path" and "escaped on one incoming path, still held on another" — and the leak scan, which
    ## read the flag as a suppressor, could not tell them apart. So the same false GREEN came back
    ## in the merged form:
    ##     if (cond()) b->slot = p;      /* escapes here */
    ##     /* the fall-through drops p — and was silent */
    ## Now the escaping path carries {asEscaped} alone, a join with a path that still holds it
    ## carries asOwned too, and the leak scan needs no special case: asOwned means some reaching
    ## path still owes the release.

  NullKind = enum nkNonNull, nkMaybe, nkNull
    ## nkNonNull is the safe default (untracked vars too); nkMaybe is a declared `@nullable`
    ## or a merge of both; nkNull is a pointer KNOWN to be null (`p = NULL`, or a release
    ## declared to return NULL) — releasing one is the defined no-op. Kept in the per-path
    ## null state so a branch's knowledge never escapes the branch.
  NullState = Table[string, NullKind]

  Severity* = enum sevError, sevWarning, sevAdvisory

  Diag* = object
    line*: int
    file*: string       ## the file `line` is in, where it is not the one analysed (a description
                        ## can hold the functions of several)
    code*: string
    msg*: string
    sev*: Severity

  FlowInfo* = object
    ## One ownership *flow* rooted at an entry point (think of a web API
    ## handler). The most actionable view: is this flow fully safety-declared,
    ## and if not, which functions block it?
    entry*: string
    verified*: bool       ## the whole flow is covered + GREEN with no residue
    blockers*: seq[string] ## callees that keep it from being fully verified: an
                          ## uncontracted escape boundary, an uncovered contracted
                          ## callee (trusted frontier), or a RED covered callee

  Axis* = enum
    ## The independent checks koichiro runs on a function, each opted into separately.
    axOwnership = "ownership"       ## lifetime, ownership and null: `@koichiro`, or a file with no marker
    axBounds = "bounds"             ## `@spatial`
    axLocks = "locks"               ## `@threadsafe`
    axInit = "initialisation"       ## `@initcheck`
    axUnions = "taggedUnions"       ## `@typecheck`
    axRefs = "references"           ## `@refcheck`

  AxisCount* = tuple[checked, nothing, unchecked: int]
    ## Where the functions stand for one check. `checked`: the check ran on the function and
    ## the function holds something it looks at. `nothing`: the function holds nothing the
    ## check looks at, so whether it ran makes no difference. `unchecked`: the function holds
    ## something the check looks at and the check did not run there.

  CoverageStats* = object
    ## Adoption / safety coverage over memory-relevant functions. "Adopted" requires an explicit
    ## `@koichiro` marker — the no-marker convenience (a single file checked as
    ## all-covered) does NOT count as adopted, so a clean un-adopted file honestly
    ## reads 0%, not a misleading 100%.
    totalMem*: int     ## denominator: memory-relevant functions (alloc/free/own/pass)
    adopted*: int      ## memory-relevant funcs explicitly under `@koichiro`
    green*: int        ## adopted AND no RED finding — boundaries declared, modular-trust
                       ## GREEN (the *contracted* numerator: GREEN-capable).
    verified*: int     ## a subset of `green`: its whole contracted-dependency closure is
                       ## itself covered — NO trusted residue. GREEN that rests on nothing
                       ## unverified. `verified == green` ⟺ trustedFrontier is empty.
    red*: int          ## adopted but has a RED finding (needs fixing)
    blocks*: int       ## BLOCKS adopted by a `@koichiro` marker inside a function that is not
                       ## itself adopted. Counted separately, never folded into `adopted`:
                       ## a block under discipline does not put the function under it.
    trustedFrontier*: seq[string] ## uncovered callees that covered GREEN code currently
                       ## rests on via a trusted contract — "cover these to remove the
                       ## trust residue" (sorted, unique).
    contractPackages*: seq[ContractPackage]
                       ## the shipped contract sets this run applied (`@contracts_for`), with
                       ## their declared version and the result of checking their build
                       ## requirements. What a consumer needs to tell "contracts exist for this
                       ## library" from "contracts written for the build in front of me".
    unsafeVouches*: seq[tuple[fn: string, line: int, code: string]]
                       ## every `@unsafe` that actually suppressed a finding, with the function
                       ## it sits in. `@unsafe` is the strongest form of trust residue — the
                       ## author asserting what koichiro could not check — so a function carrying
                       ## one is GREEN (the boundary is declared) but never `verified`, and the
                       ## site is named here. Without this, annotating an operation koichiro cannot
                       ## verify read as 100% verified, which is the one thing the coverage
                       ## model exists to prevent.
    verifiedFuncs*: HashSet[string]
                       ## exactly which functions the `verified` count is made of, so a
                       ## per-function question — "is the implementation behind THIS contract
                       ## verified, or only declared?" — can be answered without re-deriving
                       ## the closure (see `koichiro --emit-contracts`). Keyed the way the walk
                       ## that produced it keys functions: the bare name inside one
                       ## translation unit, the merge key (`file::name` for a `static`) across
                       ## a project, where two files may each define a different `static f`.
    flows*: seq[FlowInfo] ## per-entry-point flows, sorted by entry name
    allFuncs*: int     ## every function analysed, memory-relevant or not: the denominator of
                       ## `axes` and `settled`
    axes*: array[Axis, AxisCount]
                       ## per check, how the functions divide (see AxisCount). A report, never a
                       ## gate: a function a check did not run on is not a finding.
    settled*: int      ## functions no check left unchecked: for each check it either ran or the
                       ## function holds nothing it looks at

  FuncStatus* = tuple[adopted, green, vouched: bool]

  ProjectUnit* = object
    ## What one analysed translation unit contributes to PROJECT-level coverage: its
    ## functions and, per function, whether it is adopted and GREEN. Merging these lets a
    ## call into another analysed file resolve to that file's verdict, so `verified` (a
    ## GREEN that rests on nothing unverified) can span the project instead of stopping at
    ## every file boundary.
    funcs*: seq[Func]
    source*: string            ## the file a description is about (`Program.source`)
    imports*: seq[ImportDecl]  ## functions defined elsewhere, as this file takes them to be
    status*: Table[string, FuncStatus]  ## by `funcKey`
    entries*: seq[string]   ## the functions no other adopted function of the file calls, by key
    reached*: seq[tuple[fn: Func, status: FuncStatus, finding: string]]
                            ## the template instances and the functions of included files its
                            ## functions call, with the first finding of each that has one
    unsafeVouches*: seq[tuple[fn: string, line: int, code: string]]   ## its `@unsafe` trust residue
    blocks*: int            ## its block-level `@koichiro` adoptions
    contractPackages*: seq[ContractPackage]  ## the shipped contract sets it applied
    resources*: Table[string, Resource]  ## the resources it declares
    lockSections*: typeof(Program().lockSections)  ## its `@lock_start` .. `@lock_end` sections
    returned*: Table[string, seq[string]]  ## function -> the resources whose objects it returns
    releases*: Table[string, seq[string]]  ## function -> what it releases the objects it is
                                           ## handed (its `frees` parameters) with
    allFuncs*: int          ## how many functions it defines
    axes*: array[Axis, AxisCount]  ## how they divide, per check
    settled*: int           ## those no check left unchecked

  StateMap = Table[int, set[AllocState]]
  PathState = tuple[st: StateMap, nst: NullState,
                    vo: Table[string, int], iv: Table[string, bool],
                    io: Table[string, int], uo, amb: HashSet[string],
                    tie: Table[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]],
                    stale: HashSet[string], mv: Table[string, int]]
    ## A path diverted by `break` / `continue`: its ownership state, its null state AND its
    ## variable -> origin bindings. The bindings travel with it because what is live on THAT
    ## path decides which origins still matter at the join (see dropOrphanedFreed). `uo` is
    ## the set of handles this path REBOUND to something koichiro cannot place (ikRebind) and
    ## `amb` the set that a join already found bound on one side and rebound on the other:
    ## both travel with the path, because a handle that may point at an unrelated object must
    ## not be identified with a resource at the next join either.

  PredFacts = Table[string, tuple[exact: bool, val: int]]
    ## CORRELATED BRANCHES: what THIS path has learned about the stable scalars it tested.
    ## `exact` — the value is known to be `val` (a `switch` case label, or the zero side of a
    ## truth test); otherwise all that is known is that it is non-zero. A stable scalar is one
    ## the function never assigns and never takes the address of (see `Ctx.stableScalars`), so
    ## the fact holds for the rest of the path and a later test of the same scalar takes only
    ## the branch that can still happen. Pruning a branch the path cannot reach is what makes
    ##     if (want) p = malloc(…);  …  if (want) free(p);
    ## come out clean instead of leaking, and it is sound in the direction that matters: the
    ## pruned branch is one the program cannot take.

  TryDeposit = tuple[st: StateMap, nst: NullState, ty: string]
    ## a state deposited on a `try` frame by an unwinding exit inside its body; `ty` = the
    ## thrown expression's type for a literal `throw e` ("" = unknown: a may-throw call)

  Analyzer = object
    prog: Program
    nextOrigin: int
    varOrigin: Table[string, int]    ## variable -> origin id (alias resolution)
    interiorVar: Table[string, bool] ## variable -> is it an interior pointer?
    interiorOff: Table[string, int]  ## variable -> its CONSTANT offset from the start of its
                                     ## block on THIS path, folded from the self-advance steps
                                     ## (`p += k` / `p -= k` / `p++` / `p--`). `interiorVar` is
                                     ## the MAY-fact gate — once advanced on any path a handle
                                     ## stays flagged — and this is what can ACQUIT it: an
                                     ## offset provably back at 0 addresses the start again, so
                                     ## releasing the handle releases the allocation. Absent, or
                                     ## `offsetUnknown`, means koichiro cannot show where the handle
                                     ## points and the gate stands. Merged at every join by the
                                     ## flat lattice (equal -> that value, anything else ->
                                     ## unknown), so `if (c) p += 8; else p -= 8;` is unknown on
                                     ## the far side rather than a phantom 0.
    unknownOrigin: HashSet[string]   ## handles REBOUND to something koichiro cannot place
                                     ## (ikRebind). Distinct from simply having no binding:
                                     ## this is a positive fact that survives a join.
    originLink: Table[int, string]   ## collection origin -> the field its elements chain
                                     ## through, so a walk is checked against what was
                                     ## DECLARED rather than any field spelled `next`
    listOrigins: HashSet[int]        ## origins declared to be a `link:`ed collection: the
                                     ## origin stands for the whole intrusive COLLECTION, not
                                     ## one object, so a release through a cursor removes an
                                     ## ELEMENT and only a declared `@drains` loop discharges it
    leftover: Table[int, int]        ## a merge (conflatedOrigins) of two objects that were both
                                     ## alive at the join -> the line the one left behind was
                                     ## allocated at: ONE release of the merge leaves the other one owned
    conflatedOrigins: HashSet[int]   ## origins that are a MERGE of two distinct allocations,
                                     ## made because one handle could name either at a join
                                     ## while ANOTHER live handle still told them apart. A
                                     ## verdict through such an origin is a may-fact: the merge
                                     ## is koichiro's approximation, not something the program did.
    listReleased: HashSet[int]       ## collections that have had at least one element released
                                     ## — what makes a `@drains` declaration checkable
    removedHandles: HashSet[string]  ## cursors whose element was just released and that have
                                     ## not been re-bound since: using one, or reading the link
                                     ## out of it, is the classic `free(cur); cur = cur->next;`
    ambiguousHandles: HashSet[string] ## handles that MAY be their bound origin and may be
                                     ## something unplaceable — one path rebound them, another
                                     ## did not. Their origin is still discharged by a release
                                     ## (so the path that does hold it does not leak), but no
                                     ## claim is made THROUGH them: a double free or a use
                                     ## after free reads as POSSIBLE_*, never as a verdict.
    localAddrVars: HashSet[string]   ## vars holding a pointer into a local (stack);
                                     ## returning one is a dangling-stack escape
    reallocTie: Table[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]]
                                     ## an UNRECONCILED fresh-dest realloc: result handle ->
                                     ## the source it resized. Which of the two names the live
                                     ## block depends on whether the result came back NULL, and
                                     ## until a path learns that, touching EITHER of them is
                                     ## unverifiable (REALLOC_UNVERIFIED). A per-path fact: the
                                     ## null-test's two branches learn opposite things.
    staleAfterRealloc: HashSet[string] ## source handles a SUCCESSFUL realloc invalidated: the
                                     ## block may have moved, so the old pointer is dangling
                                     ## until it is re-bound (`p = tmp`). Per-path for the same
                                     ## reason — only the success branch knows it.
    originRes: Table[int, string]    ## origin -> resource name
    originDecl: Table[int, int]      ## origin -> declaration line
    contractOrigins: HashSet[int]    ## origins seeded from a `@frees` param contract
    curNothrow: bool                 ## the current function is declared `@nothrow`
    contractKind: Table[int, string] ## ... or from `@moves` / `@adopts` (the word), else absent
    borrowedOrigins: HashSet[int]    ## origins seeded from a `@borrows` param (non-owning;
                                     ## never a leak, must not be freed)
    leakedOrigins: HashSet[int]      ## origins already reported leaked at some exit (dedup:
                                     ## a leak is reported once even if it survives several exits)
    throwReported: HashSet[int]      ## origins already reported LEAK_ON_THROW (dedup: once per
                                     ## origin, at its FIRST unwinding exposure)
    longjmpReported: HashSet[int]    ## origins already reported LEAK_ON_LONGJMP (same dedup)
    landingDeposits: Table[int, seq[PathState]] ## landing site -> the path state at every call
                                     ## that may longjmp into it (its incoming edges)
    skippedReported: HashSet[string] ## locals already reported LONGJMP_SKIPS_DESTRUCTOR
    landingLines: Table[int, int]    ## landing site -> the line of its setjmp
    clobberLine: Table[string, int]  ## local -> the setjmp line a jump back to which left it
                                     ## indeterminate (for the SETJMP_CLOBBERED message)
    clobberReported: HashSet[string] ## `local:line` uses already reported SETJMP_CLOBBERED
    curReturned: HashSet[string]     ## the resources whose objects this function returns
    curReleases: HashSet[string]     ## what this function releases its `frees` parameters with
    movedHandles: Table[string, int] ## owner HANDLES moved-from by an ikRaiiMove (var key ->
                                     ## the origin it held then): the resource is still owned,
                                     ## by the destination; using / moving / freeing / returning
                                     ## the handle is the use-after-move. Rebinding the handle
                                     ## to another origin (a fresh owner) clears it implicitly
    arenaObjects: HashSet[int]       ## origins allocated from an arena (`@arena`): owned by
                                     ## the region, must not be individually freed
    raiiOrigins: HashSet[int]        ## origins owned by an RAII object (a local of an `@raii`
                                     ## class, e.g. unique_ptr / kir_owned_scalar): released by
                                     ## its destructor at scope exit, so NEVER a leak; movable
                                     ## (std::move -> asMoved; a later use is USE_AFTER_MOVE)
    arenaOf: Table[int, int]         ## arena-object origin -> its arena's origin (lifetime owner)
    fieldOrigins: HashSet[int]       ## origins owned by a tracked field path (`b->buf`): checked
                                     ## for double-free / UAF, leak-scanned only when the base is a
                                     ## function-local that keeps the obligation here (see fieldBase)
    fieldBase: Table[int, string]    ## field origin -> its container's var key (`b` of `b->buf`).
                                     ## The exit leak scan resolves this to decide whether the
                                     ## container carries the obligation away (param / escaped base)
                                     ## or leaves the field to leak at scope exit (#2b)
    baseEscaped: HashSet[string]     ## base var keys whose container escaped WHOLE (`return b`):
                                     ## the transfer carries the fields, so they don't leak at
                                     ## exit. A MUST-fact, intersected at joins: a container that
                                     ## left on one path and was dropped on the other did NOT
                                     ## carry its fields away on the path that dropped it, and
                                     ## holding this union-style silenced the field leaks of every
                                     ## parser that appends its element on one branch only.
    predFacts: PredFacts             ## CORRELATED BRANCHES: see PredFacts. Per path, saved and
                                     ## restored around each branch like the bindings are.
    adoptedOrigins: HashSet[int]     ## origins a declared `@adopts` consumer took over: the
                                     ## container frees the element, so this is not a leak here,
                                     ## the object is still readable (unlike a move), and a
                                     ## release in this function is now a double free
    undeclaredParams: HashSet[int]   ## origins for pointer params with NO ownership contract
                                     ## (ikIncomingPtr): freeing one is UNCONTRACTED_RELEASE
                                     ## (intake default-red); never a leak (the caller owns it)
    maybeFreedBy: Table[int, tuple[callee: string, line: int]] ## origin -> (callee, call line)
    nulledByRelease: HashSet[string] ## handles a release DECLARED to hand back NULL set to NULL
                                     ## while releasing them (`p = destroy(p)`). On such a path
                                     ## the handle is NULL, so returning it returns NULL — not a
                                     ## dangling pointer — and the paths that did NOT release it
                                     ## still own the block. Normally the freed origin is simply
                                     ## dropped as orphaned at the join and none of this is
                                     ## needed; it is needed when some OTHER handle (an interior
                                     ## alias, `cs = base + i`) still names the origin, which
                                     ## keeps it alive for use-after-free detection and so leaves
                                     ## the join holding owned AND freed at once.
    originDisp: Table[int, string]   ## origin -> display name (for contract messages)
    curCovered: bool                 ## is the function being analyzed under `@koichiro`
                                     ## discipline? Within covered scope an un-declared
                                     ## resource is an ERROR (mandatory discipline);
                                     ## uncovered functions' findings are dropped entirely.
    hasFinally: bool                 ## the current function declares a `@goto_finally` funnel
    passedFinally: bool              ## the top-level scan has reached the funnel — exits past
                                     ## here route through cleanup; an owning exit BEFORE it
                                     ## bypasses the funnel (FINALLY_BYPASSED, not a bare LEAK)
    finallyName: string              ## the funnel label name (for the bypass diagnostic)
    gotoMode: bool                   ## top-level labels are join points (always, unless a
                                     ## top-level label name repeats)
    modelledGotos: HashSet[int]      ## identities of the gotos analysed via join-merge: forward
                                     ## jumps to top-level labels. Every other goto is refused
                                     ## where it stands (UNSTRUCTURED_GOTO), so the function stays
                                     ## red while its modelable gotos are still followed.
    pendingLabels: Table[string, seq[PathState]]
                                     ## label name -> states deposited by forward gotos
                                     ## not yet merged; drained when the label is reached.
    tryFrames: seq[seq[TryDeposit]]
                                     ## one frame per enclosing `try`: the states deposited by
                                     ## the unwinding exits inside its body (a throw, a
                                     ## may-throw call), joined at handler entry
    silent: bool                     ## suppress diagnostics: the loop fixpoint runs the
                                     ## body several times to reach a convergent loop-head
                                     ## state — only the final pass should emit findings.
    breakStates: seq[PathState]      ## states that hit a `break`
                                     ## in the innermost loop/switch — routed to its exit
                                     ## join. Reset by the enclosing loop (per pass) / switch.
    continueStates: seq[PathState]   ## states that hit a `continue`
                                     ## in the innermost loop — routed to the back edge
                                     ## (fixpoint head). Reset by the loop (not by switch, so
                                     ## a continue inside a switch reaches the enclosing loop).
    diags: seq[Diag]

  OriginWorld = object
    ## A snapshot of the analyzer's origin-allocation world. The loop fixpoint reruns
    ## the body from the same baseline each pass; restoring this between passes keeps
    ## origin IDs deterministic (an in-loop `malloc` gets the SAME origin every pass),
    ## so the state maps align across passes and merge correctly. Tables/HashSets are
    ## value types, so capture/restore is a copy.
    nextOrigin: int
    varOrigin: Table[string, int]
    interiorVar: Table[string, bool]
    interiorOff: Table[string, int]
    unknownOrigin, ambiguousHandles, removedHandles: HashSet[string]
    reallocTie: Table[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]]
    staleAfterRealloc: HashSet[string]
    predFacts: PredFacts
    leftover: Table[int, int]
    listOrigins, listReleased, conflatedOrigins: HashSet[int]
    originLink: Table[int, string]
    localAddrVars: HashSet[string]
    originRes: Table[int, string]
    originDecl: Table[int, int]
    originDisp: Table[int, string]
    fieldBase: Table[int, string]
    baseEscaped: HashSet[string]
    contractOrigins, borrowedOrigins, leakedOrigins, throwReported, longjmpReported, arenaObjects, raiiOrigins: HashSet[int]
    fieldOrigins, undeclaredParams, adoptedOrigins: HashSet[int]
    arenaOf: Table[int, int]
    maybeFreedBy: Table[int, tuple[callee: string, line: int]]
    nulledByRelease: HashSet[string]
    tryFrames: seq[seq[TryDeposit]]
    movedHandles: Table[string, int]
    pendingLabels: Table[string, seq[PathState]]
      ## goto-exit deposits are snapshot/restored across fixpoint passes too: a forward
      ## goto OUT of a loop must deposit once (from the final diag pass), not once per dry
      ## run — else the post-loop label would merge stale duplicate exit states.

const unstructuredGotoMsg =
  "control flow through `goto` here is not statically verifiable — a backward jump " &
  "(goto-loop), a jump into a nested block, or a computed goto, none of which koichiro " &
  "models. Such jumps are hard to follow for both analysis and review, so ownership " &
  "cannot be tracked across them. Restructure into structured control flow (a loop, " &
  "early returns, or a single forward cleanup ladder of labels) so the release / " &
  "lifetime of each pointer is checkable."

# LOCALS ACROSS A LONGJMP are kept in the per-path null state under reserved keys (which no
# variable can have), so they follow every branch, join, loop and deposited path as the null
# facts do — `nkMaybe` on either side of a join stays `nkMaybe`, a may-fact.
const
  jmpChangedPrefix = "@jmp-changed:"
    ## + `<landing site>:<local>`: the local may have been changed since that site's setjmp
    ## last ran
  jmpIndetPrefix = "@jmp-indeterminate:"
    ## + `<local>`: a longjmp returned on this path while the local was changed, and it has
    ## not been assigned since

proc dropRepeats(diags: var seq[Diag], mark, caseStart: int) =
  ## The cases of a switch share the statements of the groups they fall through into, so a
  ## finding there is met once per case that runs it. Each is kept once: a finding added since
  ## `caseStart` that repeats one an earlier case of the switch added (since `mark`) is dropped.
  var i = caseStart
  while i < diags.len:
    var dup = false
    for j in mark ..< caseStart:
      if diags[j].line == diags[i].line and diags[j].code == diags[i].code and
         diags[j].msg == diags[i].msg:
        dup = true
        break
    if dup: diags.delete(i) else: inc i

proc contractWord(a: Analyzer, name: string): string =
  ## How a message names a contract: as the C comment annotation, or — for a program read from
  ## an interchange description — by the name the description gives it.
  if a.prog.described: "`" & name & "`" else: "`@" & name & "`"

proc cw(a: Analyzer, name: string): string =
  ## A contract named inside a sentence: `@frees` for C, the description's own word otherwise.
  if a.prog.described: "`" & name & "`" else: "@" & name

proc orUnsafe(a: Analyzer, what: string): string =
  ## The closing advice to vouch for a line, which only a C or C++ source can do.
  if a.prog.described: "." else: ", or mark this " & what & " @unsafe."

const fnTargetCodes = ["UNDECLARED_FN_TARGET", "FN_TARGET_UNPROVEN", "FN_TARGETS_NOT_KEPT"]

proc fnTargetFinding(s: Stmt, calls: string): tuple[code, msg: string] =
  ## What a store into, or a call through, a pointer with a declared `@calls` set is reported as.
  ## Shared by the ownership and the lock checks, which both take where the call goes from the set.
  case s.off
  of 1: ("FN_TARGET_UNPROVEN", "'" & s.a & "' is declared " & calls & ", but what is stored " &
         "here is " & s.b & ". A call through it is then taken to reach only those functions " &
         "without it being known. Store a function of the set, or name its targets " & calls & ".")
  of 2: ("FN_TARGETS_NOT_KEPT", "the call through '" & s.a & "' cannot rely on its " & calls &
         " set: " & s.b & ", which the set does not allow. Where this call goes, and what it " &
         "does to its arguments, is not known.")
  else: ("UNDECLARED_FN_TARGET", "'" & s.a & "' is declared " & calls & " but it is assigned '" &
         s.b & "', which is not in its declared target set — an indirect call through it could " &
         "then reach an unverified function. Add '" & s.b & "' to " & calls & ", or do not " &
         "assign it here.")

proc addDiag(a: var Analyzer, line: int, code, msg: string, sev = sevError) =
  if a.silent: return            # a loop-fixpoint dry run — only the final pass emits
  a.diags.add Diag(line: line, code: code, msg: msg, sev: sev)

proc captureWorld(a: Analyzer): OriginWorld =
  OriginWorld(nextOrigin: a.nextOrigin, varOrigin: a.varOrigin,
    interiorVar: a.interiorVar, interiorOff: a.interiorOff,
    unknownOrigin: a.unknownOrigin,
    ambiguousHandles: a.ambiguousHandles, removedHandles: a.removedHandles,
    reallocTie: a.reallocTie, staleAfterRealloc: a.staleAfterRealloc,
    predFacts: a.predFacts,
    listOrigins: a.listOrigins, listReleased: a.listReleased, originLink: a.originLink,
    conflatedOrigins: a.conflatedOrigins, leftover: a.leftover,
    localAddrVars: a.localAddrVars,
    originRes: a.originRes, originDecl: a.originDecl, originDisp: a.originDisp,
    fieldBase: a.fieldBase, baseEscaped: a.baseEscaped,
    contractOrigins: a.contractOrigins, borrowedOrigins: a.borrowedOrigins,
    leakedOrigins: a.leakedOrigins, throwReported: a.throwReported,
    longjmpReported: a.longjmpReported,
    arenaObjects: a.arenaObjects, raiiOrigins: a.raiiOrigins,
    fieldOrigins: a.fieldOrigins,
    undeclaredParams: a.undeclaredParams, adoptedOrigins: a.adoptedOrigins,
    arenaOf: a.arenaOf, maybeFreedBy: a.maybeFreedBy, pendingLabels: a.pendingLabels,
    nulledByRelease: a.nulledByRelease,
    tryFrames: a.tryFrames, movedHandles: a.movedHandles)

proc restoreWorld(a: var Analyzer, w: OriginWorld) =
  a.nextOrigin = w.nextOrigin; a.varOrigin = w.varOrigin
  a.interiorVar = w.interiorVar; a.interiorOff = w.interiorOff
  a.unknownOrigin = w.unknownOrigin
  a.ambiguousHandles = w.ambiguousHandles; a.removedHandles = w.removedHandles
  a.reallocTie = w.reallocTie; a.staleAfterRealloc = w.staleAfterRealloc
  a.predFacts = w.predFacts
  a.listOrigins = w.listOrigins; a.listReleased = w.listReleased
  a.originLink = w.originLink; a.conflatedOrigins = w.conflatedOrigins
  a.leftover = w.leftover
  a.localAddrVars = w.localAddrVars
  a.originRes = w.originRes; a.originDecl = w.originDecl; a.originDisp = w.originDisp
  a.fieldBase = w.fieldBase; a.baseEscaped = w.baseEscaped
  a.contractOrigins = w.contractOrigins; a.borrowedOrigins = w.borrowedOrigins
  a.leakedOrigins = w.leakedOrigins; a.arenaObjects = w.arenaObjects
  a.throwReported = w.throwReported
  a.longjmpReported = w.longjmpReported
  a.raiiOrigins = w.raiiOrigins
  a.fieldOrigins = w.fieldOrigins
  a.undeclaredParams = w.undeclaredParams; a.adoptedOrigins = w.adoptedOrigins
  a.arenaOf = w.arenaOf; a.maybeFreedBy = w.maybeFreedBy
  a.nulledByRelease = w.nulledByRelease
  a.pendingLabels = w.pendingLabels
  a.tryFrames = w.tryFrames
  a.movedHandles = w.movedHandles

proc mergeStateInto(dst: var StateMap, src: StateMap) =
  ## may-set merge: a state is possible after a join if possible on EITHER incoming
  ## path (union). Used to merge if-branches and goto join-points (a label).
  for o, v in src: dst[o] = dst.getOrDefault(o) + v

proc mergeNullInto(dst: var NullState, src: NullState) =
  ## null merge: a var is non-null after a join only if non-null on every incoming path (an
  ## absent var defaults to non-null), and KNOWN-null only if known-null on every path — one
  ## branch setting `p = NULL` must not make p null after the join. Anything else is nkMaybe.
  for k, v in src:
    let d = dst.getOrDefault(k, nkNonNull)
    if v == d: continue
    dst[k] = (if v == nkMaybe or d == nkMaybe: nkMaybe
              elif v == nkNull or d == nkNull: nkMaybe   # null on one path only
              else: nkNonNull)
  for k, d in dst:
    if d == nkNull and src.getOrDefault(k, nkNonNull) != nkNull: dst[k] = nkMaybe

proc arenaDead(a: Analyzer, o: int, st: StateMap): bool =
  ## True if `o` is an arena object whose arena has been destroyed (freed) on the
  ## current path — using it then is a use-after-region-free (BORROW_OUTLIVES_OWNER).
  if o notin a.arenaOf: return false
  let r = a.arenaOf[o]
  r in st and asFreed in st[r]

proc keyA(s: Stmt): string =
  ## Identity of operand `a`: the stable key when present (clang USR), else the
  ## display name (mini-format fixtures carry no key). Variables that merely
  ## share a name in different scopes get distinct keys, so they don't alias.
  if s.aKey.len > 0: s.aKey else: s.a

proc keyB(s: Stmt): string =
  if s.bKey.len > 0: s.bKey else: s.b

proc sameOriginKind(a: Analyzer, o1, o2: int): bool =
  ## Two origins of the same kind (both plain owned resources, both borrows, ...): the
  ## per-origin property sets agree, so unifying them at a join loses no check.
  for s in [a.borrowedOrigins, a.arenaObjects, a.contractOrigins, a.raiiOrigins,
            a.undeclaredParams, a.fieldOrigins, a.adoptedOrigins,
            a.throwReported, a.longjmpReported]:
    if (o1 in s) != (o2 in s): return false
  (o1 in a.arenaOf) == (o2 in a.arenaOf)

proc handleMoved(a: Analyzer, key: string): bool =
  ## Is this owner HANDLE moved-from (ikRaiiMove) while still bound to the origin it gave away?
  key in a.movedHandles and key in a.varOrigin and a.movedHandles[key] == a.varOrigin[key]

proc undeclaredResource(a: var Analyzer, s: Stmt) =
  ## Mandatory discipline: in a covered (`@koichiro`) function every allocation must
  ## declare its intent with `@mem` — an un-declared resource is RED (you can't
  ## reach GREEN by skipping the "obvious" annotation). Outside covered scope it
  ## is only an advisory invitation (and is dropped with the rest anyway).
  if s.b in a.prog.resources: return
  if a.curCovered:
    a.addDiag(s.line, "UNKNOWN_RESOURCE",
      "allocation of undeclared resource '" & s.b & "' — declare it with @mem " &
      "(free / owner) so its intent is checkable")
  else:
    a.addDiag(s.line, "UNKNOWN_RESOURCE",
      "resource '" & s.b & "' is not declared with @mem", sevWarning)

proc untrackedRelease(a: var Analyzer, line: int, disp: string) =
  ## A deallocator called on a pointer koichiro cannot place: the default-red question, asked
  ## the same way whether the handle was never tracked or was REBOUND to something unplaceable.
  if a.prog.described:
    a.addDiag(line, "UNCONTRACTED_RELEASE",
      "'" & disp & "' is released here but nothing accounts for its ownership: it is not " &
      "allocated here, not the result of a function that hands ownership to its caller " &
      "(`ownsReturn`), and not a parameter with a contract. Describe where it comes from so " &
      "the release can be checked.")
    return
  a.addDiag(line, "UNCONTRACTED_RELEASE",
    "'" & disp & "' is freed here but koichiro cannot account for its ownership — its " &
    "origin is not tracked (not allocated here, not a declared @owns result, not a " &
    "contracted parameter). Declare where it comes from so the release is checkable: " &
    "@mem if it is allocated here; @owns on the function that returns it; @frees / " &
    "@borrows if it is a parameter; or mark this release @unsafe.")

proc originOf(a: var Analyzer, key, disp: string, line: int): int =
  if key notin a.varOrigin:
    # No binding: koichiro cannot say which resource this handle names, so it has nothing to
    # claim about it here. UNKNOWN_VAR is koichiro telling on ITSELF — a tripwire for a lost
    # binding in the front-end — not a finding about the code, so it is an ADVISORY: visible
    # while debugging, never gating, never counted among a file's findings. A handle rebound
    # to something unplaceable (ikRebind) has no binding on purpose and says nothing at all.
    # The sites that must not go silent (a release) ask their own question instead.
    if key notin a.unknownOrigin:
      a.addDiag(line, "UNKNOWN_VAR", "koichiro has no origin recorded for '" & disp &
        "' at this point, so nothing is checked here", sevAdvisory)
    return -1
  a.varOrigin[key]

proc fieldOrphanLeak(a: var Analyzer, o: int, st: StateMap,
                     dropped: HashSet[string], reason: string) =
  ## Report field origin `o` as a leak IF the event whose site called us *provably* orphans
  ## it — dropping the handles in `dropped` (the field paths that stop reaching it here) is
  ## its last tie to the program. Field origins are deliberately excluded from the exit leak
  ## scan (`scanLeaks`) because the base struct may escape carrying the obligation; this is
  ## the counterpart that catches the leak once the field can no longer carry it.
  ##
  ## Fires only when `o` is provably orphaned, so it never over-accuses:
  ##  - MUST-owned here (`st[o] == {asOwned}`; a free / move on ANY merged path drops it),
  ##  - a tracked field origin, not already escaped or reported,
  ##  - no live key OTHER than the `dropped` handles still reaches `o` (an out-of-struct
  ##    alias — e.g. the `p` in `b->buf = p` — could still free it; that case stays deferred).
  ## Reported once at `o`'s allocation line (like `scanLeaks`), and only for a DECLARED
  ## resource (an undeclared malloc already drew UNKNOWN_RESOURCE — no double accusation).
  if st.getOrDefault(o) != {asOwned}: return
  if o notin a.fieldOrigins: return
  if asEscaped in st.getOrDefault(o) or o in a.leakedOrigins: return
  for k, v in a.varOrigin:
    if v == o and k notin dropped: return     # another live handle reaches it — not orphaned
  let resName = a.originRes.getOrDefault(o, "")
  if resName in a.prog.resources:
    a.leakedOrigins.incl o
    a.addDiag(a.originDecl.getOrDefault(o, 0), "LEAK",
      "leak: '" & a.originDisp.getOrDefault(o, "?") & "' still owns '" & resName & "' " & reason)

proc fieldOverwriteLeak(a: var Analyzer, fieldKey: string, st: StateMap) =
  ## `b->buf = <new>` where `b->buf` already holds an owned field origin: the store overwrites
  ## the field's only handle to it, orphaning the resource it held (unless an alias survives —
  ## deferred). The dropped handle is exactly `fieldKey`.
  if fieldKey notin a.varOrigin: return
  a.fieldOrphanLeak(a.varOrigin[fieldKey], st, [fieldKey].toHashSet,
    "when it is overwritten here — free it before reassigning")

proc freeBaseOrphansFields(a: var Analyzer, baseKey, baseDisp: string, st: var StateMap,
                           releasedBy: string) =
  ## `free(b)` releases the container: after it, any field path `b->…` is inaccessible, so a
  ## field that still owns a resource is orphaned by this free — you freed the struct without
  ## releasing its owned member. Report each such field (provably orphaned; an out-of-struct
  ## alias defers it). The dropped handles are every field key of THIS base.
  let prefix = baseKey & "::"
  var dropped: HashSet[string]
  for k in a.varOrigin.keys:
    if k.startsWith(prefix): dropped.incl k
  if dropped.len == 0: return
  if releasedBy in a.prog.deepFrees:
    # a release DECLARED to free the object's owned fields as well (`frees_fields:`): the
    # fields are discharged here, not abandoned. Trusted like any contract at a boundary whose
    # body is not covered, and verified once it is.
    for fk in dropped:
      let o = a.varOrigin[fk]
      if o in st: st[o] = {asFreed}
      a.varOrigin.del fk
    return
  for fk in dropped:
    a.fieldOrphanLeak(a.varOrigin[fk], st, dropped,
      "when its container '" & baseDisp & "' is freed here — free the field before freeing the struct")

proc checkNothrow(a: var Analyzer, line: int, how: string) =
  ## An exception can leave the function here. Its callers were checked without that path if it
  ## is declared `@nothrow`.
  if not a.curNothrow or not a.curCovered: return
  a.addDiag(line, "CONTRACT_NOT_HONORED", "this function is declared " & a.cw("nothrow") &
    ", so its callers are checked as if no exception came out of it, but " & how & " here and " &
    "nothing in the function catches it. Catch it, declare " & a.cw("nothrow") & " on the callee " &
    "if it never throws, or remove " & a.cw("nothrow") & " from this function.")

proc scanThrowLeaks(a: var Analyzer, s: Stmt, st: StateMap) =
  ## ikMayThrow: control may leave the function here by unwinding — a callee without a
  ## nothrow guarantee, or a throwing `new`. Every RAW owner still held is lost on that
  ## path: a declared resource (malloc / new / `@owns`; not an RAII owner, whose destructor
  ## runs during unwinding), or a `@frees` obligation not yet discharged. The same exclusions
  ## as the exit leak scan (a borrow, an escape, a maybe-freed handoff, an undeclared
  ## incoming pointer, a field origin never leak). Reported once per origin at its FIRST
  ## exposure (throwReported), so the fix site is the earliest call to guard.
  for o in 0 ..< a.nextOrigin:
    if o notin st or asOwned notin st[o]: continue
    if o in a.leakedOrigins or o in a.throwReported: continue
    if o in a.borrowedOrigins or asMaybeFreed in st[o] or
       o in a.undeclaredParams or o in a.raiiOrigins or o in a.fieldOrigins or
       o in a.arenaObjects:
      continue
    let disp = a.originDisp.getOrDefault(o, "?")
    if o in a.contractOrigins:
      a.throwReported.incl o
      a.addDiag(s.line, "LEAK_ON_THROW",
        "'" & disp & "' is declared " & a.contractWord(a.contractKind.getOrDefault(o, "frees")) & " but is still owned when '" &
        s.a & "' may throw — " &
        "on that path it is never freed and the contract is not honoured. Release it before " &
        "the call" & (if a.prog.described: "."
                      else: ", or prove the callee cannot throw (`noexcept`, or vouch it `@nothrow`)."))
    else:
      let resName = a.originRes.getOrDefault(o, "")
      if resName notin a.prog.resources: continue   # undeclared: UNKNOWN_RESOURCE already said so
      a.throwReported.incl o
      a.addDiag(s.line, "LEAK_ON_THROW",
        "'" & resName & "' (" & disp & ") is owned here but '" & s.a & "' may throw — on that " &
        "path it is never released. " &
        (if a.prog.described: "Release it before the call."
         else: "Hold it in an RAII owner (unique_ptr / an `@raii` class), " &
        "release it before the call, or prove the callee cannot throw (`noexcept`, or vouch " &
        "it `@nothrow`; `-fno-exceptions` turns the axis off for a no-exception build)."))

proc reportSkippedDestructors(a: var Analyzer, s: Stmt, jumps: string, afterLine = 0)

proc scanLongjmp(a: var Analyzer, s: Stmt, st: StateMap, nst: NullState) =
  ## ikMayLongjmp: control may leave the function here by a non-local jump. Nothing runs on the
  ## way out — no cleanup code, no destructor — so, unlike an unwinding exit, an RAII owner is
  ## lost too. Reported as two codes: every RAW owner still held (a declared resource or an
  ## undischarged `@frees` obligation, with the exit leak scan's exclusions) is LEAK_ON_LONGJMP,
  ## once per origin; every in-scope automatic object with a non-trivial destructor (an RAII
  ## owner among them, which is why RAII origins are left to this second report) is
  ## LONGJMP_SKIPS_DESTRUCTOR, once per object. A jump back to a setjmp of this function is
  ## instead a path into that landing site, analysed from there after the function.
  let callee = s.a
  if (s.off and 4) != 0:
    # a jump back into this function's landing sites: an incoming edge of each, not an exit
    if (s.off and 8) != 0 and a.curCovered:
      a.addDiag(s.line, "UNKNOWN_LONGJMP_TARGET",
        "'" & callee & "' may longjmp, but koichiro cannot tell whether it jumps back to this " &
        "function's setjmp or out of it. Declare where it jumps: `@longjmps_to(<jmp_buf>)` on " &
        "its declaration, or `longjmps: <jmp_buf>` in `@contract`.")
    for cand in s.bKey.split(','):
      let f = cand.split(':')
      if f.len != 2: continue
      a.landingDeposits.mgetOrPut(parseInt(f[0]), @[]).add (st, nst, a.varOrigin,
        a.interiorVar, a.interiorOff, a.unknownOrigin, a.ambiguousHandles, a.reallocTie,
        a.staleAfterRealloc, a.movedHandles)
      a.reportSkippedDestructors(s, "'" & callee & "' may longjmp back to this function's setjmp",
                                 parseInt(f[1]))
    if (s.off and 32) == 0: return
    # ... and, with no setjmp on its jmp_buf certain to have run, it may also leave the function
  let always = (s.off and 1) != 0
  let jumps = (if always: "'" & callee & "' jumps out of this function"
               else: "'" & callee & "' may longjmp")
  if (s.off and 16) != 0 and a.curCovered:
    let t = s.cKey.split('\t')
    a.addDiag(s.line, "LONGJMP_TARGET_MISMATCH",
      "this function is declared to longjmp to `" & t[0] & "`, but " &
      (if always: "'" & callee & "' jumps" else: "'" & callee & "' may jump") & " to " &
      (if t.len > 1 and t[1].len > 0: "`" & t[1] & "`" else: "a target it does not declare") &
      ". Correct the declaration, or the jump.")
  if (s.off and 2) == 0 and a.curCovered:
    a.addDiag(s.line, "UNDECLARED_LONGJMP",
      (if always: "this function calls '" & callee & "'" else: jumps) &
      ", so a call to this function may longjmp, but it is not declared `@longjmps`. Declare " &
      "it, so that every caller treats a call to it as a possible jump (or catch the jump here " &
      "with setjmp).")
  for o in 0 ..< a.nextOrigin:
    if o notin st or asOwned notin st[o]: continue
    if o in a.leakedOrigins or o in a.longjmpReported: continue
    if o in a.borrowedOrigins or asMaybeFreed in st[o] or
       o in a.undeclaredParams or o in a.raiiOrigins or o in a.fieldOrigins or
       o in a.arenaObjects:
      continue
    let disp = a.originDisp.getOrDefault(o, "?")
    if o in a.contractOrigins:
      a.longjmpReported.incl o
      a.addDiag(s.line, "LEAK_ON_LONGJMP",
        "'" & disp & "' is declared " & a.contractWord(a.contractKind.getOrDefault(o, "frees")) & " but is still owned when " & jumps & " — " &
        "on that path it is never freed and the contract is not honoured. Release it " &
        "before the call.")
    else:
      let resName = a.originRes.getOrDefault(o, "")
      if resName notin a.prog.resources: continue   # undeclared: UNKNOWN_RESOURCE already said so
      a.longjmpReported.incl o
      a.addDiag(s.line, "LEAK_ON_LONGJMP",
        "'" & resName & "' (" & disp & ") is owned here but " & jumps & " — " &
        "on that path it is never released. Release it before the call.")
  a.reportSkippedDestructors(s, jumps)

proc reportSkippedDestructors(a: var Analyzer, s: Stmt, jumps: string, afterLine = 0) =
  ## The objects in `s.b` — in scope at the jump, with a non-trivial destructor the jump skips;
  ## for a jump back to a setjmp of this function, those declared after line `afterLine` (the
  ## others are still in scope where it lands). Recorded as reported only on a reporting pass:
  ## a silent dry run (a loop or landing-site fixpoint) must not use up the one report.
  if not a.curCovered or a.silent: return
  for entry in s.b.splitLines:
    let f = entry.split('\t')
    if f.len != 3: continue        # name, the type as written, line
    if parseInt(f[2]) <= afterLine: continue
    let id = f[0] & "@" & f[2]
    if id in a.skippedReported: continue
    a.skippedReported.incl id
    a.addDiag(s.line, "LONGJMP_SKIPS_DESTRUCTOR",
      "'" & f[0] & "' (" & f[1] & ", line " & f[2] & ") is in scope when " & jumps &
      ": the jump skips its destructor, which C++ makes undefined behaviour. " &
      "Keep objects with a destructor out of the scopes a longjmp can leave, or report the " &
      "error with an exception instead.")

proc dropJmpChanged(nst: var NullState, id: int) =
  ## Landing site `id`'s setjmp runs (its first return): nothing has changed since it yet.
  let prefix = jmpChangedPrefix & $id & ":"
  var gone: seq[string]
  for k in nst.keys:
    if k.startsWith(prefix): gone.add k
  for k in gone: nst.del k

proc collectLandingLines(body: seq[Stmt], acc: var Table[int, int]) =
  ## Every landing site of a function body, with the line of its setjmp.
  for s in body:
    case s.kind
    of stIf:
      if s.landingId > 0: acc[s.landingId] = s.line
      collectLandingLines(s.thenBody, acc)
      collectLandingLines(s.elseBody, acc)
    of stSwitch:
      if s.switchLandingId > 0: acc[s.switchLandingId] = s.line
      for c in s.cases: collectLandingLines(c, acc)
    of stLoop: collectLandingLines(s.loopBody, acc)
    else: discard        # never inside a `try`: the front-end refuses a setjmp there

proc landingPart(s: Stmt, mask: seq[bool], noMatch: bool): Stmt =
  ## The switch of a landing site as one of its returns sees it: only the cases that return can
  ## enter (`mask`), with the no-match path only when it can match no label.
  result = Stmt(line: s.line, kind: stSwitch, hasDefault: not noMatch)
  for i, c in s.cases:
    if i < mask.len and mask[i]:
      result.cases.add c
      result.caseValues.add (if i < s.caseValues.len: s.caseValues[i] else: low(int))

proc predSays(a: Analyzer, key: string): tuple[known: bool, nonZero: bool] =
  ## What this path already knows about the truth of a stable scalar, if anything.
  if key.len == 0 or key notin a.predFacts: return (false, false)
  let f = a.predFacts[key]
  (true, (if f.exact: f.val != 0 else: true))

proc predRulesOutCase(a: Analyzer, key: string, caseVal: int): bool =
  ## Can this path NOT be in that case group? Only when the scalar's exact value is known and
  ## differs. A group with no single constant label (`low(int)`: default, or fall-through) is
  ## never ruled out — the value could be anything the earlier groups did not claim.
  if key.len == 0 or caseVal == low(int) or key notin a.predFacts: return false
  let f = a.predFacts[key]
  f.exact and f.val != caseVal

proc mergePredInto(dst: var PredFacts, src: PredFacts) =
  ## A fact survives a join only when both incoming paths carry it, and agree.
  var keep: PredFacts
  for k, v in dst:
    if k in src and src[k] == v: keep[k] = v
  dst = keep

proc settleRealloc(a: var Analyzer, key: string, nonNull: bool, nst: var NullState) =
  ## This path has just learned whether a fresh-dest realloc's RESULT came back null, which is
  ## precisely what decides which of the two handles names the live block:
  ##   non-null -> the resize succeeded; the result owns the block and the SOURCE handle is
  ##               dangling (realloc may have moved the block) until it is re-bound (`p = tmp`);
  ##   null     -> the resize failed; the result is nothing and the SOURCE still owns the block.
  ## Either way the pair is settled and checkable again. This is the whole reason the standard
  ## idiom is safe, and the reason koichiro can now verify it instead of asking for a vouch.
  if key notin a.reallocTie: return
  let t = a.reallocTie[key]
  if not t.isResult: return   # a null test of the SOURCE decides nothing: the source is not what
                              # realloc returns, so its value says nothing about whether the
                              # resize succeeded
  a.reallocTie.del key        # the pair is tied under BOTH names; settling frees both
  a.reallocTie.del t.other
  # Record what the branch learned. The null case matters as much as the other: a release of a
  # result this path knows is NULL is the defined no-op, so it must NOT discharge the block —
  # which is still the source's, and is a leak if nothing else releases it.
  nst[key] = (if nonNull: nkNonNull else: nkNull)
  if nonNull: a.staleAfterRealloc.incl t.other

proc reallocUnsettled(a: var Analyzer, key, disp: string, line: int, verb: string): bool =
  ## Is `key` one half of a realloc pair this path has not settled — either the result, which
  ## may be NULL (so releasing it leaks the original), or a source whose block a successful
  ## realloc may have moved (so touching it is a dangling access)? Default-red either way.
  if key in a.reallocTie:
    let t = a.reallocTie[key]
    let res = t.resDisp   # the handle realloc returned
    let src = t.srcDisp   # the handle it was asked to resize
    a.addDiag(line, "REALLOC_UNVERIFIED",
      "'" & disp & "' is one half of `" & res & " = realloc(" & src & ", …)` at line " & $t.line &
      ", whose result has not been null-checked: on OOM realloc returns NULL and the block is " &
      "still the one '" & src & "' holds, while on success the block is '" & res & "' and '" &
      src & "' is dangling. Which of them names it here is therefore not known. Reconcile first " &
      "— `if (" & res & ") " & src & " = " & res & ";` — before it is " & verb &
      ", or mark this @unsafe.")
    return true
  if key in a.staleAfterRealloc:
    a.addDiag(line, "REALLOC_UNVERIFIED",
      "'" & disp & "' was resized by a realloc that succeeded, so the block may have moved and " &
      "'" & disp & "' is a dangling handle to the old one. Use the realloc result instead, or " &
      "re-bind '" & disp & "' to it (`" & disp & " = <result>;`) before it is " & verb & ".")
    return true
  false

proc checkOwnedReturn(a: var Analyzer, s: Stmt, st: StateMap, nst: NullState)

proc leakOne(a: var Analyzer, o: int, st: StateMap, atExit = true)

proc applyInstr(a: var Analyzer, s: Stmt, st: var StateMap, nst: var NullState) =
  # A handle given a new identity here is of known provenance again, whatever an earlier
  # ikRebind said about it (`p = s->buf; p = malloc(8);` — the second assignment answers the
  # question the first one opened).
  if s.kind == stInstr and s.ik in bindingInstrs and s.keyA.len > 0:
    a.unknownOrigin.excl s.keyA
    a.ambiguousHandles.excl s.keyA
    a.removedHandles.excl s.keyA
  case s.ik
  of ikNullable: nst[s.keyA] = nkMaybe
  of ikNonNull:  nst[s.keyA] = nkNonNull
  of ikReturn:   discard           ## divergence handled by analyzeBody
  of ikOwnedReturn: a.checkOwnedReturn(s, st, nst)
  of ikFnAssign:
    # the declared targets of a function pointer decide what a call through it does to its
    # arguments and whether it may jump: what breaks the set is this check's business too
    if a.curCovered:
      let f = fnTargetFinding(s, a.cw("calls"))
      a.addDiag(s.line, f.code, f.msg)
  # SPATIAL sinks/sources — handled by analyzeSpatial (a separate bounds pass); the
  # temporal engine ignores them.
  of ikIndex, ikValidate, ikTaint, ikValueCopy, ikMaintainsCheck, ikEstablishCheck,
     ikLowBound, ikLowInvariantCheck, ikScalarStep, ikArgLowCheck, ikArgRelCheck,
     ikLockAcquire, ikLockRelease, ikGuardedAccess, ikRequiredLockCall, ikGuardedEscape,
     ikSharedUndeclared, ikSetOnceAccess, ikLockRebind, ikUnsharedStart, ikUnsharedEnd,
     ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall, ikLockUnknown,
     ikThreadStart, ikThreadJoin, ikLentUse, ikLentRound, ikPtrLoad, ikPtrUse, ikPtrTaken,
     ikIndirectCall,
     ikInitWrite, ikInitRead, ikVariantAccess,
     ikRefDerive, ikRefUse, ikRefInvalidate, ikRefNotPreserved, ikRefReturn, ikRefDistinct,
     ikCount: discard
  of ikMustUse:
    # the front-end emits this only at a statement-level call whose result is
    # discarded; the callee is declared `@must_use`, so dropping it is the bug.
    a.addDiag(s.line, "UNUSED_MUST_USE",
      "result of '" & s.a & "' is discarded but it is declared " &
      (if a.prog.described: "as a result that has to be used" else: "`@must_use`"))
  of ikInvariantWrite:
    # the front-end emits this only for an UNANNOTATED write to a field declared under
    # an `@invariant`. Every write to a protected field must declare its effect, or the
    # invariant cannot be trusted (a write that breaks it would slip past). This is the
    # write-barrier — default-red until the write is accounted for.
    a.addDiag(s.line, "UNGUARDED_INVARIANT_WRITE",
      "'" & s.a & "' is declared under an @invariant, but this write does not say what it " &
      "does to it. Every write to a protected field must be accounted for, else the invariant " &
      "is not trustworthy. Declare `@maintains(<the relation>)` on this write (koichiro verifies " &
      "it preserves the invariant), or mark it @unsafe.")
  of ikFieldBaseEscape:
    # `return b` of a struct that owns fields: the whole container transfers to the caller,
    # carrying its fields' obligations, so those fields do not leak at scope exit. Only a
    # self-evident whole-struct transfer is recorded here; an unrecognised container escape
    # stays default-red (its still-owned field leaks — declare the transfer / mark @unsafe).
    a.baseEscaped.incl s.aKey
  of ikEscape:
    # a container stored into an untracked location (`dest->state = copy`) carries its own
    # fields with it: their fate is the receiver's, so the exit leak scan must defer them
    a.baseEscaped.incl s.keyA
    # stored into an untracked location (`*p = q` / `arr[i] = q`) -> the obligation left our
    # view. koichiro stops tracking it, and does NOT assume some other owner will free it: an
    # unverifiable hand-off is default-red (declare-don't-infer). If the store intentionally
    # hands ownership to external code / a system boundary, `@escapes` on the line declares it;
    # otherwise it is an error (its leak / double-free is now unchecked — free it here, model
    # the destination's ownership, or `@escapes` / `@unsafe`). A `@borrows` value never owned it.
    if s.keyA in a.varOrigin:
      let o = a.varOrigin[s.keyA]
      st[o] = (st.getOrDefault(o) - {asOwned}) + {asEscaped}
      if o notin a.borrowedOrigins and s.line notin a.prog.escapesLines:
        a.addDiag(s.line, "ESCAPE_UNCHECKED",
          (if a.prog.described:
             "ownership of '" & s.a & "' is stored into a location that is not followed — from " &
             "here its release is unchecked. If another owner takes it, mark the store " &
             "`declared`; otherwise release it here."
           else:
          "ownership of '" & s.a & "' is stored into a location koichiro cannot follow (a raw " &
          "field / `*p` / `arr[i]`) — from here its release is unchecked. If an external owner " &
          "takes it, declare `@escapes` on this line; otherwise free it here (or `@unsafe`)."))
  of ikObligation:
    # a `@frees` parameter enters the function already owning an obligation to
    # free it; if the body doesn't, that's a contract violation (not a leak).
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.contractOrigins.incl o
    if s.b.len > 0: a.contractKind[o] = s.b else: a.contractKind.del o
    st[o] = {asOwned}
  of ikBorrow:
    # a `@borrows` parameter enters as a live but non-owning reference. It is
    # usable and returnable (passthrough), never a leak, but freeing it is a
    # contract violation (the owner is responsible for the free).
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    if s.b.len > 0: a.originRes[o] = s.b     # what kind of thing is borrowed, when stated
    a.borrowedOrigins.incl o
    st[o] = {asOwned}
  of ikGoto, ikBreak, ikContinue, ikThrow, ikOwnsOut, ikMayLongjmp, ikNoReturn:
    # control-flow instructions: handled in analyzeBody (deposit/route + divergence).
    # Never reached here — applyInstr is only called for non-control instructions.
    discard
  of ikUnsupportedGoto:
    # koichiro does not model this goto's control flow (backward / nested / computed).
    # Refusing (rather than silently dropping the jump) keeps soundness: a free reached
    # only via the jump can't slip past as a false GREEN. default-red in covered scope.
    if a.curCovered:
      a.addDiag(s.line, "UNSTRUCTURED_GOTO", unstructuredGotoMsg)
  of ikMaybeFreedResult:
    # `x = f()` where f visibly frees what it returns: a fresh maybe-freed origin — a use is
    # POSSIBLE_USE_AFTER_FREE, a free POSSIBLE_DOUBLE_FREE, never a leak (excluded from the
    # scan: it may indeed be gone). Advisory-strength (the callee declares no contract), like
    # the visibly-frees-its-argument case; the definite bug is f's own DANGLING_RETURN.
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.maybeFreedBy[o] = (callee: s.b, line: s.line)
    st[o] = {asOwned, asMaybeFreed}
  of ikRaiiMove:
    # `y = std::move(x)` between owners of the same class: the resource stays in view — y now
    # holds it (aliased to x's origin: a borrow taken from x stays valid, y's destructor
    # releases it) and only the HANDLE x is moved-from. The checks a move must pass are those
    # of ikMove (moving a moved / freed / borrowed / interior handle); the origin's state is
    # untouched, so nothing downstream mistakes the transfer for the resource leaving.
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    if a.handleMoved(s.keyA):
      a.addDiag(s.line, "DOUBLE_MOVE", "double move of '" & s.a & "'")
      return
    if a.interiorVar.getOrDefault(s.keyA, false):
      a.addDiag(s.line, "MOVE_INTERIOR", "cannot move via interior pointer '" & s.a & "'")
      return
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "MOVE_AFTER_FREE", "move of '" & s.a & "' after free")
      return
    if asMoved in cur:
      a.addDiag(s.line, "DOUBLE_MOVE", "double move of '" & s.a & "'")
      return
    if o in a.borrowedOrigins:
      a.addDiag(s.line, "BORROW_MOVED",
        "moves '" & s.a & "' which is only borrowed (" &
        (if a.prog.described: a.contractWord("borrows")
         else: "a `&` owner parameter / `@borrows`") & ") — the " &
        "caller still owns it, so taking its resource here steals it (the caller releases it too)")
      return
    a.varOrigin[s.keyB] = o
    a.interiorVar[s.keyB] = false
    a.movedHandles.del s.keyB          # the receiver holds the resource: `x = std::move(y)`
                                       # after `y = std::move(x)` gives x its own back
    a.movedHandles[s.keyA] = o
  of ikSetNull:
    # `p = NULL` (or a release declared to return NULL): p owns nothing from here and releasing
    # it is the defined no-op. Per PATH — a branch that nulls it must not silence the release
    # on a sibling branch — so it lives in the null state, which the joins merge. It also stops
    # NAMING whatever it held: returning it is returning NULL, not a dangling pointer, and the
    # origin it left behind is orphaned (dropOrphanedFreed clears it at the join).
    # A release that hands back NULL nulls the handle ON THE PATH THAT RELEASED IT. Record the
    # pairing while the binding is still there: it is what lets a later `return p` tell the
    # NULL-returning error convention from handing out a freed pointer, once the origin's freed
    # state survives a join because some other handle still names it.
    if s.keyA in a.varOrigin and asFreed in st.getOrDefault(a.varOrigin[s.keyA]):
      a.nulledByRelease.incl s.keyA
    nst[s.keyA] = nkNull
    a.varOrigin.del s.keyA
  of ikRebind:
    # The handle was assigned something koichiro cannot place, so it stops naming what it named
    # before. Keeping the old binding was how a linked-list walk turned into an accusation:
    # `cur = cur->next` left `cur` naming the node just freed, and every step after it read as
    # a double free / use-after-free. Dropping it is not silence — the origin, if nothing else
    # names it, is an orphan the exit leak scan still reports, and a release of the rebound
    # handle is UNCONTRACTED_RELEASE: koichiro asking where this pointer came from.
    a.varOrigin.del s.keyA
    a.interiorVar.del s.keyA
    a.movedHandles.del s.keyA
    a.unknownOrigin.incl s.keyA
    a.ambiguousHandles.excl s.keyA
    nst.del s.keyA
    # …and with it every FIELD reached through it (`b->buf` is keyed `<b>::buf`): if the base
    # points at an object koichiro cannot place, the resource it thought the field held is not
    # reachable through this handle either. Without this the base went unknown while its field
    # paths kept bindings from an allocation on some other path, and a later mention of the
    # field read as an unknown variable.
    var fieldKeys: seq[string]
    for k in a.varOrigin.keys:
      if k.startsWith(s.keyA & "::"): fieldKeys.add k
    for k in fieldKeys:
      a.varOrigin.del k
      a.interiorVar.del k
      a.unknownOrigin.incl k
      a.ambiguousHandles.excl k
  of ikLinkRead:
    # `cur = cur->next` along a declared `link:` field. The base's resource must actually
    # declare THIS field — a `next` on some unrelated struct is a read koichiro cannot place, and
    # falls through to the ordinary rebind, so declaring a link never widens what else aliases.
    let bo = a.varOrigin.getOrDefault(s.keyB, -1)
    let declaresLink = bo >= 0 and a.originLink.getOrDefault(bo, "") == s.cKey
    if not declaresLink:
      a.varOrigin.del s.keyA          # same as ikRebind: the target names something unplaceable
      a.interiorVar.del s.keyA
      a.unknownOrigin.incl s.keyA
      a.ambiguousHandles.excl s.keyA
      a.removedHandles.excl s.keyA
      nst.del s.keyA
      return
    if s.keyB in a.removedHandles:
      # `free(cur); cur = cur->next;` — the link is read out of the element just released.
      # The bug this discipline exists to catch, and it is a verdict, not a question.
      a.addDiag(s.line, "USE_AFTER_FREE",
        "reads '" & s.b & "->" & s.cKey & "' after '" & s.b & "' was freed — save the next " &
        "element before releasing this one")
      return
    if asFreed in st.getOrDefault(bo):
      a.addDiag(s.line, "USE_AFTER_FREE",
        "walks '" & s.b & "->" & s.cKey & "' after the collection was drained")
      return
    # another cursor on the same collection
    nst.del s.keyA
    a.varOrigin[s.keyA] = bo
    a.interiorVar[s.keyA] = a.interiorVar.getOrDefault(s.keyB, false)
    a.unknownOrigin.excl s.keyA
    a.ambiguousHandles.excl s.keyA
    a.removedHandles.excl s.keyA
  of ikListDrain:
    # `@drains(head)`: the loop just above released every element of this collection. Verified,
    # not trusted — a loop that released nothing does not drain anything, and a `@drains` on a
    # handle that is not a declared collection is a declaration with no subject.
    let o = a.varOrigin.getOrDefault(s.keyA, -1)
    if o < 0 or o notin a.listOrigins:
      a.addDiag(s.line, "CONTRACT_NOT_HONORED",
        "`@drains(" & s.a & ")` names no intrusive collection: '" & s.a & "' does not hold a " &
        "resource declared with `link:` here. Declare the node resource's link field with " &
        "`@mem … { link: <field> }`, or drop the annotation.")
      return
    if o notin a.listReleased:
      a.addDiag(s.line, "CONTRACT_NOT_HONORED",
        "`@drains(" & s.a & ")` declares that this loop releases every element of the " &
        "collection, but no element is released in it. Release each element (the loop body's " &
        "`" & (a.prog.resources.getOrDefault(a.originRes.getOrDefault(o, "")).freeId) &
        "`), or drop the annotation.")
      return
    st[o] = {asFreed}                 # drained: discharged, and every cursor on it dangles
    for k, v in a.varOrigin:
      if v == o: a.removedHandles.excl k
  of ikReArm:
    # one distinct element per iteration: the slot's origin is owned again at the top of the
    # body. Not a new origin — the release in the body must discharge the element the container
    # was actually holding (else it would leak while a phantom fresh one was freed).
    if s.keyA in a.varOrigin:
      let o = a.varOrigin[s.keyA]
      if o notin a.leakedOrigins: st[o] = {asOwned}
  of ikNonVirtualDelete:
    if a.curCovered:
      if s.off == 1:
        a.addDiag(s.line, "DELETE_NONVIRTUAL_BASE",
          "'" & s.a & "' is deleted through a pointer to '" & s.b & "', but the object is of a " &
          "class derived from it and '" & s.b & "' has no virtual destructor: this is undefined " &
          "behaviour, and the derived destructor — with whatever it releases — never runs. " &
          "Declare '" & s.b & "''s destructor virtual, or delete through the derived type.")
      else:
        a.addDiag(s.line, "DELETE_NONVIRTUAL_BASE",
          "'" & s.a & "' is deleted through a pointer to '" & s.b & "', which other classes derive " &
          "from and which has no virtual destructor. If the object is of a derived class this is " &
          "undefined behaviour and the derived destructor never runs; koichiro cannot see which " &
          "class it is. Declare '" & s.b & "''s destructor virtual, or delete through the type the " &
          "object was created as.")
  of ikSetjmp:
    # a setjmp in a form koichiro does not model: a later longjmp re-enters the function here,
    # along paths it cannot follow, so refused
    if a.curCovered:
      a.addDiag(s.line, "UNSUPPORTED_SETJMP",
        "a longjmp can return into this function here, and koichiro models that only for a setjmp " &
        "that is the whole condition of an `if` or a `switch` (`if (setjmp(b))`, " &
        "`if (!setjmp(b))`, `if (setjmp(b) == 0)`, `switch (setjmp(b))`), outside a `try` " &
        "block. Move it into one of those forms, or mark the line @unsafe if you take " &
        "responsibility.")
  of ikUniqueCheck:
    if a.curCovered:
      var verdict = s.off
      if verdict == 0:
        # two pointer variables: decided by what each is bound to on this path
        proc bound(a: Analyzer, key: string): int =
          if key in a.unknownOrigin or key in a.ambiguousHandles: -1
          else: a.varOrigin.getOrDefault(key, -1)
        proc fresh(a: Analyzer, o: int): bool =
          ## an allocation this function made itself: nothing it was handed can point into it
          o >= 0 and o notin a.contractOrigins and o notin a.borrowedOrigins and
            o notin a.undeclaredParams and o notin a.fieldOrigins and
            o notin a.conflatedOrigins and o notin a.listOrigins and o notin a.arenaObjects
        proc handedIn(a: Analyzer, o: int): bool =
          ## what a pointer parameter pointed to when the function was called
          o in a.contractOrigins or o in a.borrowedOrigins or o in a.undeclaredParams
        let (oa, ob) = (a.bound(s.aKey), a.bound(s.bKey))
        if oa >= 0 and oa == ob:
          verdict = (if oa in a.conflatedOrigins: 2 else: 1)
        elif a.fresh(oa) and a.fresh(ob): verdict = -1
        elif (a.fresh(oa) and a.handedIn(ob)) or (a.fresh(ob) and a.handedIn(oa)): verdict = -1
        elif a.fresh(oa) and ob < 0 and (s.off2 and 2) != 0: verdict = -1
        elif a.fresh(ob) and oa < 0 and (s.off2 and 1) != 0: verdict = -1
        else: verdict = 2
      elif verdict == 3:
        # a local object beside a pointer variable (the unique argument is the object when
        # off2 has bit 4): a block allocated in this function is not that local
        proc freshBlock(a: Analyzer, key: string): bool =
          if key in a.unknownOrigin or key in a.ambiguousHandles: return false
          let o = a.varOrigin.getOrDefault(key, -1)
          o >= 0 and o notin a.contractOrigins and o notin a.borrowedOrigins and
            o notin a.undeclaredParams and o notin a.fieldOrigins and
            o notin a.conflatedOrigins and o notin a.listOrigins and o notin a.arenaObjects
        verdict = (if a.freshBlock(if (s.off2 and 4) != 0: s.bKey else: s.aKey): -1 else: 2)
      let f = s.cKey.split('|')
      if f.len >= 3:
        # the check of a `@distinct(param, other)` declaration
        if verdict == 1:
          a.addDiag(s.line, "DISTINCT_ALIASED",
            "'" & f[0] & "' declares '" & f[1] & "' and '" & f[2] & "' `@distinct`, but here '" &
            s.a & "' and '" & s.b & "' are the same object. Pass different objects, or a copy.")
        elif verdict == 2:
          a.addDiag(s.line, "DISTINCT_UNPROVEN",
            "'" & f[0] & "' declares '" & f[1] & "' and '" & f[2] & "' `@distinct`, and nothing " &
            "shows that '" & s.a & "' and '" & s.b & "' are different objects here. koichiro can " &
            "tell for distinct variables, distinct members of one struct, separate allocations " &
            "made in this function, a local nothing else has the address of, and what this " &
            "function itself declares `@distinct` or `@unique`.")
      elif verdict == 1:
        a.addDiag(s.line, "UNIQUE_ALIASED",
          "'" & f[0] & "' declares its parameter '" & f[1] & "' `@unique`, but this call passes '" &
          s.a & "' for it and '" & s.b & "' as another argument, and both point into the same " &
          "object. Pass a separate object, or a copy.")
      elif verdict == 2:
        a.addDiag(s.line, "UNIQUE_UNPROVEN",
          "'" & f[0] & "' declares its parameter '" & f[1] & "' `@unique`, and nothing shows that '" &
          s.a & "', passed for it, and '" & s.b & "', another argument of this call, point to " &
          "different objects. koichiro can tell for distinct variables, distinct members of one " &
          "struct, separate allocations made in this function, and a parameter this function " &
          "itself declares `@unique`.")
  of ikUniqueEscape:
    if a.curCovered:
      let borrow = s.off2 == 1
      let code = (if borrow: "BORROW_ESCAPES" else: "UNIQUE_ESCAPES")
      let decl = (if borrow: "`@borrows`" else: "`@unique`")
      let what = "'" & s.a & "' is, or derives from, the " & decl & " parameter '" & s.b & "'"
      let why = (if borrow: "the caller may release the object as soon as this call returns, " &
                            "and the copy would dangle"
                 else: "the caller's exclusive access would end while the copy remains")
      if s.off == 0:
        a.addDiag(s.line, code,
          what & ", and is stored where it outlives the call: " & why & ". Keep it in locals, " &
          "or drop " & decl & " from the parameter" &
          (if borrow: " and declare what the function does take (`@moves` / `@adopts`)." else: "."))
      else:
        let callee = (if s.cKey.len > 0: "'" & s.cKey & "'" else: "the function called")
        let param = (if s.bKey.len > 0: "its parameter '" & s.bKey & "'" else: "that parameter")
        a.addDiag(s.line, code,
          what & ", and is passed to " & callee & ", which " &
          (if s.off == 2: "is declared to take it over"
           else: "does not declare that it gives it back") &
          ": if the pointer is kept there, " & why & ". " &
          (if s.off == 2: "Pass a pointer this function owns, or drop " & decl & " from '" & s.b & "'."
           else: "Declare " & param & " `@borrows` (or `@unique`) on " & callee &
                 " — its body is then checked the same way — or drop " & decl & " from '" & s.b & "'."))
  of ikJmpLocalRead:
    # a use of a local a longjmp left indeterminate on this path. Reported once per path:
    # the fix (volatile) is the same for every later use
    let k = jmpIndetPrefix & s.aKey
    if k in nst:
      nst.del k
      let tag = s.aKey & ":" & $s.line
      if a.curCovered and not a.silent and tag notin a.clobberReported:
        a.clobberReported.incl tag
        a.addDiag(s.line, "SETJMP_CLOBBERED",
          "'" & s.a & "' is changed after the setjmp on line " &
          $a.clobberLine.getOrDefault(s.aKey) & " and is not volatile: " &
          "when a longjmp returns there, its value is indeterminate, so this use may not see what " &
          "was stored. Declare it volatile.")
  of ikJmpLocalWrite:
    if (s.off and 1) != 0: nst.del jmpIndetPrefix & s.aKey   # a fresh value
    if (s.off and 2) != 0:
      # changed since the setjmp of every landing site: whichever a later jump returns to
      for id in a.landingLines.keys: nst[jmpChangedPrefix & $id & ":" & s.aKey] = nkMaybe
  of ikLongjmpUnmodeled:
    if a.curCovered:
      a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT",
        "'" & s.a & "' may longjmp, but it is called where koichiro does not follow control flow " &
        "(for example inside a lambda handed to another function), so what the jump skips " &
        "cannot be checked. Call it from the function body directly, or mark the line @unsafe " &
        "if you take responsibility.")
  of ikUnsupportedConstruct:
    # a construct koichiro does not model that CONTAINS an allocation / release: refuse rather than
    # drop it (a free koichiro cannot see can never be caught as a double free / leak later).
    if a.curCovered:
      if a.prog.described:
        a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT",
          "the front end could not describe this " & (if s.a.len > 0: s.a else: "construct") &
          ", so ownership cannot be tracked through it: what it allocates or releases is not " &
          "known, and ignoring it could hide a later double free or leak.")
      else:
        a.addDiag(s.line, "UNSUPPORTED_CONSTRUCT",
          "this " & (if s.a.len > 0: s.a else: "construct") & " contains an allocation or a " &
          "release that koichiro does not model, so ownership cannot be tracked through it. Move the " &
          "allocation / release out of it (or mark the line @unsafe if you take responsibility) — " &
          "silently ignoring it could hide a later double-free or leak.")
    # What the construct did to the objects held so far is unknown — it may have released any of
    # them — so none of them is asserted about from here (a LEAK claim on memory the construct
    # freed would be false). The refusal above keeps the function RED.
    for o in toSeq(st.keys):
      if st[o] * {asOwned, asMaybeFreed} != {}:
        st[o] = {asEscaped}
  of ikMayThrow:
    if a.tryFrames.len > 0:
      # inside a `try`: the unwinding exit lands in the handlers — deposit the state on the
      # frame (the handlers start from the join of every such exit); nothing is lost here.
      a.tryFrames[^1].add (st, nst, "")
    else:
      a.checkNothrow(s.line, "'" & s.a & "' may throw")
      a.scanThrowLeaks(s, st)
  of ikUnaccountedFree:
    if nst.getOrDefault(s.keyA, nkNonNull) == nkNull: return   # free(NULL) does nothing
    # a deallocator called on a pointer whose provenance koichiro cannot account for
    # (an untracked local: assigned from `*outparam`, a non-@owns factory return,
    # etc.). default-red in covered scope — symmetric to UNCONTRACTED_RELEASE on a
    # parameter, but here we don't even know the source. Honest: name it, ask for the
    # declaration. (Uncovered scope: dropped by the gate, like every other finding.)
    if a.curCovered:
      if s.keyA in a.localAddrVars:
        # the pointer holds the address of a function-local / stack object (`p =
        # localArray` / `p = &local`), not a heap allocation — freeing it is undefined
        # (CWE-590, free of non-heap memory). This is a specific, decidable bug, not a
        # generic "cannot account for ownership", so it gets its own diagnosis.
        a.addDiag(s.line, "FREE_NONHEAP",
          "frees '" & s.a & "' which points into stack / non-heap memory; only heap " &
          "allocations (malloc / calloc / realloc / new) may be freed. Allocate the " &
          "buffer on the heap, or do not free this pointer.")
      else:
        a.untrackedRelease(s.line, s.a)
  of ikIncomingPtr:
    # a pointer parameter with no ownership contract: koichiro does not know whether
    # this function owns it. It is usable / passable and never a leak (the caller
    # owns it), but freeing it is UNCONTRACTED_RELEASE (intake-side default-red).
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.undeclaredParams.incl o
    st[o] = {asOwned}
  of ikArenaAlloc:
    # dst is allocated from arena <b>: a non-owning, arena-lifetime-bound object.
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.borrowedOrigins.incl o    # never a leak; individual free = BORROW_FREED
    a.arenaObjects.incl o
    st[o] = {asOwned}
    if s.keyB in a.varOrigin:    # link to the arena's lifetime
      a.arenaOf[o] = a.varOrigin[s.keyB]
  of ikRaiiAlloc:
    nst.del s.keyA                  # rebound: no longer the null constant
    # a local of an `@raii` class type is constructed: it OWNS a resource that its destructor
    # releases at scope exit. An owned origin — so `std::move` turns it asMoved, a later use is
    # USE_AFTER_MOVE and a second move DOUBLE_MOVE — but never a leak: the dtor frees it, which
    # is exactly the RAII guarantee koichiro is trusting here (declared by `@raii` on the class).
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.movedHandles.del s.keyA     # given a value again: no longer the handle that was moved
                                  # from. Without this the record outlives the rebinding, and
                                  # where a loop's entry and back edge meet — the handle bound
                                  # to its first origin again — it read as still moved from
    a.interiorVar[s.keyA] = false
    a.interiorOff[s.keyA] = 0     # a fresh block: the handle addresses its start
    a.originRes[o] = s.b
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.raiiOrigins.incl o
    st[o] = {asOwned}
  of ikDeref:
    if a.reallocUnsettled(s.keyA, s.a, s.line, "dereferenced"): return
    case nst.getOrDefault(s.keyA, nkNonNull)
    of nkMaybe:
      a.addDiag(s.line, "NULL_DEREF",
        "dereference of possibly-null '" & s.a & "' (not null-checked)")
    of nkNull:
      # KNOWN null: the defensive `free(p); p = NULL;`, or a release declared to hand back NULL.
      # Dereferencing that is not a risk, it is the bug — and the silence was also what made the
      # fact unusable elsewhere: recording "this branch knows p is null" (which would rule out
      # the inner branches a cleanup macro guards with `if (p != NULL)`) cannot be worth doing
      # while a definite null dereference produces no finding at all.
      a.addDiag(s.line, "NULL_DEREF", "dereference of '" & s.a & "', which is null here")
    of nkNonNull: discard
    # a dereference (`*p` / `p[i]`) is a USE — the same liveness checks as ikUse. Without these,
    # a confirmed use-after-free / use-after-move through a subscript or star-deref was MISSED
    # (only the maybe-freed advisory fired); asFreed / asMoved are the definite cases.
    if s.keyA in a.varOrigin:
      let o = a.varOrigin[s.keyA]
      let cur = st.getOrDefault(o)
      if a.handleMoved(s.keyA):
        a.addDiag(s.line, "USE_AFTER_MOVE", "dereference of '" & s.a & "' after move")
      elif o in a.conflatedOrigins:
        if asFreed in cur:
          a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
            "'" & s.a & "' may already have been freed: two allocations reach this point " &
            "through one variable, so koichiro cannot tell which object this dereference " &
            "touches. Give each allocation its own handle" & a.orUnsafe("use"))
      elif s.keyA in a.removedHandles:
        a.addDiag(s.line, "USE_AFTER_FREE",
          "dereference of '" & s.a & "' after its element was freed")
      elif s.keyA in a.ambiguousHandles:
        # may be this origin, may be an object koichiro cannot place (see the ikFree twin)
        if asFreed in cur:
          a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
            "'" & s.a & "' may already have been freed: it is reassigned on one path and not " &
            "on another, so koichiro cannot tell which object this dereference touches. Give the " &
            "handle one identity (a separate variable per object)" & a.orUnsafe("use"))
      elif asFreed in cur:
        a.addDiag(s.line, "USE_AFTER_FREE", "dereference of '" & s.a & "' after free")
      elif asMoved in cur:
        a.addDiag(s.line, "USE_AFTER_MOVE", "dereference of '" & s.a & "' after move")
      elif a.arenaDead(o, st):
        a.addDiag(s.line, "BORROW_OUTLIVES_OWNER",
          "dereference of '" & s.a & "' after its arena was destroyed")
      elif asMaybeFreed in st.getOrDefault(o):
        let mb = a.maybeFreedBy.getOrDefault(o)
        a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
          "use-after-free risk: '" & s.a & "' may already have been freed by '" &
          mb.callee & "' at line " & $mb.line & " (its body frees it, but it declares no " & a.cw("frees") &
          " contract, so the ownership transfer is unverifiable). Declare " & a.cw("frees") &
          " there if it takes " &
          "ownership (then this use is a confirmed bug to fix), or " & a.cw("borrows") &
          " if it does not.")
  of ikAlloc:
    a.staleAfterRealloc.excl s.keyA
    nst.del s.keyA                  # rebound: no longer the null constant
    let o = a.nextOrigin
    inc a.nextOrigin
    # in a loop, `o` still stands for what this allocation gave on the turn before: if nothing
    # released it and no other name holds it, this is where it is lost
    var held = false
    for k, other in a.varOrigin:
      if other == o and k != s.keyA: held = true
    if not held and asOwned in st.getOrDefault(o) and o notin a.leakedOrigins and
       o notin a.fieldOrigins:
      a.originRes[o] = s.b
      a.originDecl[o] = s.line
      a.leakOne(o, st, atExit = false)
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originRes[o] = s.b
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a       # for messages that name the owner (e.g. a field's container)
    st[o] = {asOwned}
    # a declared `link:` field (on the resource, or on the target's record type) makes this an
    # intrusive COLLECTION: the origin stands for the whole chain, and only a declared
    # `@drains` loop discharges it
    if s.cKey.len > 0:
      a.listOrigins.incl o
      a.originLink[o] = s.cKey
    a.undeclaredResource(s)
  of ikFieldAlloc:
    # a pointer allocated directly into a one-level field path `b->buf`. Tracked
    # for double-free / UAF through the field; excluded from the leak scan (the
    # base struct may escape, carrying the field's free obligation with it).
    a.fieldOverwriteLeak(s.keyA, st)   # `b->buf = malloc()` over a still-owned `b->buf` leaks it
    let o = a.nextOrigin
    inc a.nextOrigin
    a.varOrigin[s.keyA] = o
    a.interiorVar[s.keyA] = false
    a.originRes[o] = s.b
    a.originDecl[o] = s.line
    a.originDisp[o] = s.a
    a.fieldOrigins.incl o
    if s.cKey.len > 0 and s.off == 1: a.fieldBase[o] = s.cKey  # only a function-LOCAL container
    st[o] = {asOwned}
    a.undeclaredResource(s)       # where the result is stored changes nothing about declaring it
  of ikFieldStore:
    if a.handleMoved(s.keyA) and s.line notin a.prog.declaredMoves:
      a.addDiag(s.line, "USE_AFTER_MOVE", "use of '" & s.a & "' after move")
    a.baseEscaped.incl s.keyA        # stored into a field: the container carries its own fields
    # `b->buf = p`: the field takes ownership of the tracked pointer `p` (keyA). Re-key its origin
    # to the field path (bKey) so a double-free / use-after-free THROUGH `b->buf` is checked (like
    # a direct `b->buf = malloc`), and add it to fieldOrigins so it is excluded from the leak scan
    # (the base struct carries the obligation — full field lifetime is the deferred #2 work).
    if s.bKey.len > 0:
      a.fieldOverwriteLeak(s.bKey, st)   # `b->buf = p` over a still-owned `b->buf` leaks the old field origin
    if s.keyA in a.varOrigin:
      let o = a.varOrigin[s.keyA]
      a.fieldOrigins.incl o
      if s.cKey.len > 0 and s.off == 1: a.fieldBase[o] = s.cKey  # only a function-LOCAL container
      if s.bKey.len > 0:
        a.varOrigin[s.bKey] = o
        a.interiorVar[s.bKey] = false
  of ikCopy:
    # a name given up by a declared move names nothing to copy (the move itself is checked as one)
    if a.handleMoved(s.keyB) and s.line notin a.prog.declaredMoves:
      a.addDiag(s.line, "USE_AFTER_MOVE", "use of '" & s.b & "' after move")
    a.staleAfterRealloc.excl s.keyA   # re-bound: `p = tmp` is the reconciliation itself
    nst.del s.keyA                  # rebound: no longer the null constant
    if nst.getOrDefault(s.keyB, nkNonNull) == nkNull:
      nst[s.keyA] = nkNull          # copying a null pointer: the target names nothing either
      a.varOrigin.del s.keyA
      return
    if s.keyB in a.unknownOrigin:
      a.varOrigin.del s.keyA          # the source names something unplaceable: so does the copy
      a.interiorVar.del s.keyA
      a.unknownOrigin.incl s.keyA
      return
    if s.keyB notin a.varOrigin:
      a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '" & s.b &
        "' at this point, so nothing is checked here", sevAdvisory)
      return
    a.varOrigin[s.keyA] = a.varOrigin[s.keyB]
    a.interiorVar[s.keyA] = a.interiorVar.getOrDefault(s.keyB, false)
    if s.keyB in nst: nst[s.keyA] = nst[s.keyB]   ## null-ness flows with the alias
    # …and so does an unsettled realloc: a second name for a handle whose block may have moved
    # is exactly as unusable as the first, and copying it must not launder it.
    if s.keyB in a.staleAfterRealloc: a.staleAfterRealloc.incl s.keyA
    if s.keyB in a.reallocTie: a.reallocTie[s.keyA] = a.reallocTie[s.keyB]
  of ikRealloc:
    if s.keyB.len == 0:
      # SELF-reassign `p = realloc(p, n)`: realloc's success model (the result continues the same
      # obligation) hides the OOM failure path — realloc returns NULL and this self-assignment
      # overwrites the ONLY handle to the original block, which then leaks, and no later null-check
      # can recover the lost handle. default-red, and unconditionally so (no `@realloc` vouch can
      # save it — the handle is already gone; only `@unsafe`). The origin is left owned so a
      # following `free(p)` still discharges it and no second finding is raised for the same path.
      if s.keyA in a.varOrigin:
        a.addDiag(s.line, "REALLOC_SELF_REASSIGN",
          "'" & s.a & "' is reallocated into itself (`" & s.a & " = realloc(" & s.a & ", …)`): if " &
          "realloc fails it returns NULL and overwrites the only handle to the original block, which " &
          "then leaks — and no later null-check can recover it (the handle is already gone). Assign " &
          "the result to a temporary and reconcile on success: `tmp = realloc(" & s.a & ", …); if " &
          "(tmp) " & s.a & " = tmp;` (or mark this @unsafe).")
    else:
      # FRESH-dest `q = realloc(p, n)`: alias the result to the source origin (the success-path
      # "continues the obligation" model), so a following free of exactly one handle discharges it
      # and the free-once discipline (leak / double-free) is still verified.
      if a.reallocUnsettled(s.keyB, s.b, s.line, "resized again"): return
      if s.keyB notin a.varOrigin:
        a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '" & s.b &
          "' at this point, so nothing is checked here", sevAdvisory)
        return
      a.varOrigin[s.keyA] = a.varOrigin[s.keyB]
      a.interiorVar[s.keyA] = a.interiorVar.getOrDefault(s.keyB, false)
      if s.keyB in nst: nst[s.keyA] = nst[s.keyB]
      a.staleAfterRealloc.excl s.keyA         # the result is a fresh binding
      # ...but the failure path is not settled HERE. realloc returns NULL on OOM, and until this
      # path learns whether it did, which of '`s.b`' and '`s.a`' names the block is open: freeing
      # the result would leak the original, and freeing (or reading) the source would touch a
      # block a successful realloc may have moved. So the pair is TIED, and the tie is settled by
      # the null test the idiom is built around — `if (tmp) p = tmp;` — on both of its branches
      # (see settleRealloc). Touching either handle while tied is REALLOC_UNVERIFIED, reported at
      # the touch rather than at the realloc, so the standard idiom needs no vouch at all. An
      # explicit `@realloc` still vouches for a reconciliation koichiro cannot see.
      if s.line notin a.prog.reallocLines:
        a.reallocTie[s.keyA] = (other: s.keyB, srcDisp: s.b, resDisp: s.a,
                                line: s.line, isResult: true)
        a.reallocTie[s.keyB] = (other: s.keyA, srcDisp: s.b, resDisp: s.a,
                                line: s.line, isResult: false)
        nst[s.keyA] = nkMaybe                 # …and the result may be NULL until checked
  of ikInterior:
    nst.del s.keyA                  # rebound: no longer the null constant
    if nst.getOrDefault(s.keyB, nkNonNull) == nkNull:
      nst[s.keyA] = nkNull
      a.varOrigin.del s.keyA
      return
    if s.keyB notin a.varOrigin:
      a.addDiag(s.line, "UNKNOWN_VAR", "koichiro has no origin recorded for '" & s.b &
        "' at this point, so nothing is checked here", sevAdvisory)
      return
    a.varOrigin[s.keyA] = a.varOrigin[s.keyB]
    a.interiorVar[s.keyA] = true          # may-fact, never cleared: see interiorOff
    if s.keyA == s.keyB:
      # a SELF-advance (`p += k`): fold the step into this path's running offset
      let prev = a.interiorOff.getOrDefault(s.keyA, 0)
      a.interiorOff[s.keyA] = (if prev == offsetUnknown or s.off == offsetUnknown: offsetUnknown
                               else: prev + s.off)
    else:
      # A non-self interior (`q = p.get()`, a field path, `q = p + k`): the handle is interior,
      # but these sites carry no offset — a 0 there means "not given", not "at the start". Only
      # a SELF-advance is folded, so only it can ever acquit the gate.
      a.interiorOff[s.keyA] = offsetUnknown
  of ikLocalAddr:
    # the var now points into a local (stack) object. This is monotonic within
    # the function (a local stays local), so it's tracked outside the flow state.
    a.localAddrVars.incl s.keyA
  of ikUse:
    if a.reallocUnsettled(s.keyA, s.a, s.line, "used"): return
    if nst.getOrDefault(s.keyA, nkNonNull) == nkNull: return   # a null pointer names nothing
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    if s.keyA in a.removedHandles:
      a.addDiag(s.line, "USE_AFTER_FREE", "use of '" & s.a & "' after its element was freed")
      return
    if a.handleMoved(s.keyA):
      a.addDiag(s.line, "USE_AFTER_MOVE", "use of '" & s.a & "' after move")
      return
    if o in a.conflatedOrigins:
      if asFreed in st.getOrDefault(o):
        a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
          "'" & s.a & "' may already have been freed: two allocations reach this point through " &
          "one variable, so koichiro cannot tell which object this use touches. Give each " &
          "allocation its own handle" & a.orUnsafe("use"))
      return
    if s.keyA in a.ambiguousHandles:
      # may be this origin, may be an object koichiro cannot place: a use is a risk to surface,
      # not a verdict to deliver (see the ikFree twin).
      if asFreed in st.getOrDefault(o):
        a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
          "'" & s.a & "' may already have been freed: it is reassigned on one path and not " &
          "on another, so koichiro cannot tell which object this use touches. Give the handle " &
          "one identity (a separate variable per object)" & a.orUnsafe("use"))
      return
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "USE_AFTER_FREE", "use of '" & s.a & "' after free")
    elif asMoved in cur:
      a.addDiag(s.line, "USE_AFTER_MOVE", "use of '" & s.a & "' after move")
    elif a.arenaDead(o, st):
      a.addDiag(s.line, "BORROW_OUTLIVES_OWNER",
        "use of '" & s.a & "' after its arena was destroyed")
    elif asMaybeFreed in st.getOrDefault(o):
      let mb = a.maybeFreedBy.getOrDefault(o)
      a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
        "use-after-free risk of '" & s.a & "': it may already have been freed by '" &
        mb.callee & "' at line " & $mb.line & " (its body frees it, but has no " & a.cw("frees") &
        " contract, so the ownership transfer is unverifiable). Declare " & a.cw("frees") &
        " there if it takes " &
        "ownership (then this use is a confirmed bug to fix), or " & a.cw("borrows") &
        " if it does not.")
  of ikEscapeCall, ikEscapeCallFrees:
    if a.reallocUnsettled(s.keyA, s.a, s.line, "passed on"): return
    a.baseEscaped.incl s.keyA        # a container handed to a callee carries its fields
    # An owned pointer passed to an uncontracted callee. First the ordinary use
    # checks (a freed / moved / region-dead pointer is still a bug here)...
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "USE_AFTER_FREE", "use of '" & s.a & "' after free")
      return
    elif asMoved in cur:
      a.addDiag(s.line, "USE_AFTER_MOVE", "use of '" & s.a & "' after move")
      return
    elif a.arenaDead(o, st):
      a.addDiag(s.line, "BORROW_OUTLIVES_OWNER",
        "use of '" & s.a & "' after its arena was destroyed")
      return
    # ...then the escape check: only a genuinely OWNED resource (a real
    # allocation we still own here) is an uncontracted escape. A borrow / arena
    # object / already-escaped / interior pointer is not (those are someone
    # else's obligation, or already out of view — store-escape of a borrow is the
    # deferred #2 work). default-red: koichiro cannot verify what the callee does.
    let isOwnedResource =
      asOwned in cur and o in a.originRes and
      o notin a.borrowedOrigins and o notin a.arenaObjects and
      asEscaped notin cur and (o notin a.fieldOrigins or o in a.fieldBase) and
      o notin a.contractOrigins and not a.interiorVar.getOrDefault(s.keyA, false)
      # a FIELD origin counts when its container is a function-local (fieldBase): the struct
      # channel `s.buf = data; sink(s)` hands an owned field across the boundary exactly like a
      # plain owned pointer — never a silent hand-off (t187, Juliet 66/67)
    if not isOwnedResource and asMaybeFreed in cur:
      # a possibly-freed value that is no allocation of ours (the result of a function that returns
      # what it freed) handed to an uncontracted callee is a use of it, exactly as at ikUse; without
      # this the hand-off said nothing at all (Juliet 416 `return_freed_ptr`: `printLine(r)`)
      let mb = a.maybeFreedBy.getOrDefault(o)
      a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
        "use-after-free risk of '" & s.a & "': it may already have been freed by '" &
        mb.callee & "' at line " & $mb.line & " (its body frees it, but has no " & a.cw("frees") &
        " contract, so the ownership transfer is unverifiable). Declare " & a.cw("frees") &
        " there if it takes " &
        "ownership (then this use is a confirmed bug to fix), or " & a.cw("borrows") &
        " if it does not.")
      return
    if isOwnedResource:
      # Name precisely WHERE / WHAT is missing: the callee, the parameter that
      # receives the owned pointer, and the contract kinds that would resolve it.
      let callee = (if s.b.len > 0: "'" & s.b & "'" else: "an uncontracted function")
      let param =
        if s.bKey.len > 0: "parameter '" & s.bKey & "' of " & callee
        elif s.b.len > 0: "argument " & $(s.off + 1) & " of " & callee
        else: "a parameter of " & callee
      let paramShort =
        if s.bKey.len > 0: "parameter '" & s.bKey & "'"
        elif s.b.len > 0: "argument " & $(s.off + 1)
        else: "that parameter"
      if s.ik == ikEscapeCallFrees:
        # koichiro can SEE the callee frees this arg — but no @frees is declared, so
        # the boundary is still uncontracted (red). Say so precisely, and mark the
        # pointer maybe-freed so a later free / use is a POSSIBLE_* advisory.
        a.addDiag(s.line, "UNCONTRACTED_ESCAPE",
          "'" & s.a & "' is owned here and " & callee & " appears to free " &
          paramShort & " (its body frees it) but declares no " & a.cw("frees") &
          " contract — " &
          "declare " & a.cw("frees") & " on " & paramShort & " so the ownership transfer is " &
          "explicit and koichiro can confirm any later double-free / use-after-free " &
          (if a.prog.described: "(or `borrows` if it does not take ownership)."
           else: "(or @borrows / @moves / @arena / @unsafe)."))
        st[o] = st.getOrDefault(o) + {asMaybeFreed}
        a.maybeFreedBy[o] = (s.b, s.line)
      else:
        a.addDiag(s.line, "UNCONTRACTED_ESCAPE",
          "'" & s.a & "' is owned here but " & param & " has no ownership contract, " &
          "so koichiro cannot verify whether " & callee & " frees / borrows / stores it " &
          "— safety is undecidable at this boundary. Declare what " & callee &
          " does with it " &
          (if a.prog.described: "(`frees` or `borrows` on " & paramShort & ")."
           else: "(@frees / @borrows / @moves on " & paramShort & "); " &
          "or put '" & s.a & "' under an @arena region; or mark this call @unsafe."))
        # The obligation has crossed an unverifiable boundary — stop tracking it so
        # we don't also report a LEAK for it at exit (the escape is the finding; the
        # caller resolves it, after which the declared contract resumes tracking).
        st[o] = (st.getOrDefault(o) - {asOwned}) + {asEscaped}
  of ikFree:
    if a.reallocUnsettled(s.keyA, s.a, s.line, "released"): return
    if nst.getOrDefault(s.keyA, nkNonNull) == nkNull: return   # free(NULL) does nothing
    if s.keyA in a.unknownOrigin:
      # the handle was rebound to something koichiro cannot place, so this release is the
      # default-red question — never a double free of the resource it used to name
      if a.curCovered: a.untrackedRelease(s.line, s.a)
      # (on another path into a loop it holds what an earlier turn allocated: released here)
      if s.keyA in a.varOrigin: st[a.varOrigin[s.keyA]] = {asFreed}
      return
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    if o in a.contractOrigins and s.b.len > 0: a.curReleases.incl s.b
    if o in a.listOrigins and asFreed notin st.getOrDefault(o):
      # a cursor on an intrusive collection: this releases ONE element, not "the" resource.
      # koichiro cannot count elements, so the collection's own state is unchanged and only a
      # declared `@drains` loop discharges it — but the CURSOR is now dangling, so a second
      # release through it, or any use of it before it is re-bound, is still a verdict.
      if s.keyA in a.removedHandles:
        a.addDiag(s.line, "DOUBLE_FREE",
          "double free of '" & s.a & "': this element was already released and '" & s.a &
          "' has not moved to the next one")
      else:
        a.removedHandles.incl s.keyA
        a.listReleased.incl o
      return
    if a.handleMoved(s.keyA):
      a.addDiag(s.line, "FREE_AFTER_MOVE", "free of '" & s.a & "' after move")
      return
    if o in a.conflatedOrigins:
      # this origin is koichiro's merge of two distinct allocations (see joinBindings): releasing
      # it discharges the merge, but which of the two objects this call frees is not something
      # koichiro knows, so a second release is a may-fact rather than a verdict
      if asFreed in st.getOrDefault(o):
        a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE",
          "'" & s.a & "' may already have been freed: two allocations reach this point through " &
          "one variable, so koichiro cannot tell which object this release frees. Give each " &
          "allocation its own handle" & a.orUnsafe("release"))
        a.leftover.del o       # the second of the two objects, as far as can be told
      st[o] = {asFreed}        # the merge is discharged: each object was released once
      return
    if s.keyA in a.ambiguousHandles:
      # one path rebound this handle, another did not: it MAY be this origin. Releasing it
      # discharges the origin — on the path that still holds the resource this is its release,
      # and calling it a leak would be a phantom — but no verdict is delivered THROUGH it: a
      # release of something already freed is POSSIBLE_DOUBLE_FREE, the default-red form.
      if asFreed in st.getOrDefault(o):
        a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE",
          "'" & s.a & "' may already have been freed: it is reassigned on one path and not " &
          "on another, so koichiro cannot tell which object this release frees. Give the handle " &
          "one identity (a separate variable per object, or release it before reassigning)" &
          a.orUnsafe("release"))
      st[o] = {asFreed}
      return
    if o in a.adoptedOrigins:
      a.addDiag(s.line, "DOUBLE_FREE",
        "double free of '" & s.a & "': it was handed to a consumer that took over its release " &
        (if a.prog.described: "(an `adopt`)" else: "(a declared `@adopts`)") &
        ", so releasing it here frees it a second time")
      return
    if a.interiorVar.getOrDefault(s.keyA, false) and
       a.interiorOff.getOrDefault(s.keyA, offsetUnknown) != 0:
      a.addDiag(s.line, "FREE_INTERIOR",
        "cannot free interior pointer '" & s.a & "' (free the owner)")
      return
    if o in a.undeclaredParams:
      # Intake-side default-red, symmetric to UNCONTRACTED_ESCAPE on the call side:
      # this function frees a pointer parameter it never declared it owns, so koichiro
      # cannot verify the release is sound (the caller may also free it; or it may be
      # a borrow the owner frees). Constructive menu: declare the intake.
      let cur = st.getOrDefault(o)
      if asFreed in cur:
        a.addDiag(s.line, "DOUBLE_FREE", "double free of '" & s.a & "'")
      else:
        if a.prog.described:
          a.addDiag(s.line, "UNCONTRACTED_RELEASE",
            "'" & s.a & "' is a parameter released here, but nothing is declared about it, so " &
            "koichiro cannot verify the release is sound (the caller may release it too, or " &
            "it may be borrowed). Declare it " & a.contractWord("frees") & " if this function " &
            "takes it over and releases it, or " & a.contractWord("borrows") & " if the " &
            "caller keeps it (then this release is the defect).")
        else: a.addDiag(s.line, "UNCONTRACTED_RELEASE",
          "'" & s.a & "' is a pointer parameter freed here, but this function does not " &
          "declare it owns '" & s.a & "' — koichiro cannot verify the release is sound " &
          "(the caller may free it too, or '" & s.a & "' may be borrowed). Declare the " &
          "intake contract: @frees(" & s.a & ") if this function takes ownership and " &
          "releases it; or @borrows(" & s.a & ") if the caller owns it (then this free " &
          "is a BORROW_FREED bug to fix); or @moves(" & s.a & "); or mark this release @unsafe.")
      st[o] = {asFreed}
      return
    if o in a.borrowedOrigins:
      if o in a.arenaObjects:
        a.addDiag(s.line, "BORROW_FREED",
          "frees arena-managed '" & s.a & "' individually — its arena owns it (free the arena)")
      else:
        a.addDiag(s.line, "BORROW_FREED",
          "frees '" & s.a & "' which is only borrowed (" & a.contractWord("borrows") &
          "); the owner frees it")
      return
    # annotation consistency: the deallocator used (s.b) must match the one the
    # resource declares (checked, not trusted). Empty either side => no claim.
    let res = a.originRes.getOrDefault(o, "")
    if res in a.prog.resources:
      # Every release the resource DECLARES is accepted — a family has as many entry points as
      # it declares (`free_returns_null: RelinquishMagickMemory DestroyKernelInfo`), and
      # comparing against only the first made every other name on its own list wrong.
      let accepted = a.prog.resources[res].freeIds
      if accepted.len > 0 and s.b.len > 0 and s.b notin accepted:
        a.addDiag(s.line, "WRONG_DEALLOCATOR",
          "'" & s.a & "' freed with '" & s.b & "' but '" & res &
          "' declares free: " & accepted.join(" / "))
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "DOUBLE_FREE", "double free of '" & s.a & "'")
    elif asMoved in cur:
      a.addDiag(s.line, "FREE_AFTER_MOVE", "free of '" & s.a & "' after move")
    elif asMaybeFreed in st.getOrDefault(o):
      # an uncontracted callee whose visible body frees this pointer was called earlier — so
      # this free MAY be a double free. Default-red (declare-don't-infer): the callee declares
      # no @frees contract, so the ownership transfer is unverifiable and koichiro will not guess
      # the intent. Declaring @frees turns it into a confident DOUBLE_FREE (or @borrows clears it).
      let mb = a.maybeFreedBy.getOrDefault(o)
      a.addDiag(s.line, "POSSIBLE_DOUBLE_FREE",
        "double-free risk of '" & s.a & "': it may already have been freed by '" &
        mb.callee & "' at line " & $mb.line & " (its body frees it, but has no " & a.cw("frees") &
        " contract, so the ownership transfer is unverifiable). Declare " & a.cw("frees") &
        " there if it takes " &
        "ownership (then this free is a confirmed double free to fix), or " & a.cw("borrows") &
        " if it does not.")
    st[o] = {asFreed}
    if asFreed notin cur and asMoved notin cur:
      # First clean release of the container: freeing `b` orphans any field `b->…` that
      # still owns a resource (after this the field is inaccessible). On a double-free /
      # free-after-move path the orphaning was already accounted at the real free.
      a.freeBaseOrphansFields(s.keyA, s.a, st, s.b)
  of ikMove:
    if nst.getOrDefault(s.keyA, nkNonNull) == nkNull: return   # a null pointer names nothing
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    if a.handleMoved(s.keyA):
      a.addDiag(s.line, "DOUBLE_MOVE", "double move of '" & s.a & "'")
      return
    if a.interiorVar.getOrDefault(s.keyA, false):
      a.addDiag(s.line, "MOVE_INTERIOR",
        "cannot move via interior pointer '" & s.a & "'")
      return
    if o in a.undeclaredParams:
      # Intake-side default-red, symmetric to UNCONTRACTED_RELEASE on ikFree: this function
      # hands a pointer parameter it never declared it owns to a `@moves` sink. koichiro cannot
      # verify the transfer is sound (the caller may still free it, or it may be a borrow).
      let cur = st.getOrDefault(o)
      if asMoved in cur:
        a.addDiag(s.line, "DOUBLE_MOVE", "double move of '" & s.a & "'")
      else:
        a.addDiag(s.line, "UNCONTRACTED_MOVE",
          "'" & s.a & "' is a pointer parameter moved here (handed to a `@moves` sink), but " &
          "this function does not declare it owns '" & s.a & "' — koichiro cannot verify the " &
          "transfer is sound (the caller may still free it, or '" & s.a & "' may be borrowed). " &
          "Declare the intake contract: @frees(" & s.a & ") if this function takes ownership and " &
          "discharges it (by freeing it, or by handing it to a consumer as here); or @borrows(" &
          s.a & ") if the caller owns it (then this move is a BORROW_MOVED bug to fix); or mark " &
          "this move @unsafe.")
      st[o] = {asMoved}
      return
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "MOVE_AFTER_FREE", "move of '" & s.a & "' after free")
    elif asMoved in cur:
      a.addDiag(s.line, "DOUBLE_MOVE", "double move of '" & s.a & "'")
    elif a.arenaDead(o, st):
      # moving a pointer into a destroyed arena: the region is freed, so the value handed
      # to the `@moves` sink dangles. A move reads its operand — the same use-after-region-
      # free that ikUse/ikDeref catch, completing the arenaDead ladder across every handler
      # that consumes an origin.
      a.addDiag(s.line, "BORROW_OUTLIVES_OWNER",
        "move of '" & s.a & "' after its arena was destroyed")
    elif o in a.borrowedOrigins:
      # moving a borrowed pointer to a `@moves` sink hands away ownership we do not have:
      # the sink now believes it owns the value (and will release it), while the real owner
      # still frees it — a double free. Symmetric to BORROW_FREED on the free side. The
      # borrow's state is unchanged (early return): the true owner keeps its obligation, so a
      # later BORROW_FREED / leak on the owner side is still reported. (An alive arena object
      # is borrowed too — its individual transfer is likewise illegal; the arena owns it.)
      if o in a.arenaObjects:
        a.addDiag(s.line, "BORROW_MOVED",
          "moves arena-managed '" & s.a & "' individually — its arena owns it; region memory " &
          "cannot be handed to a `@moves` sink (which would release it)")
      elif a.originRes.getOrDefault(o, "") == movedValueResource:
        a.addDiag(s.line, "BORROW_MOVED",
          "moves '" & s.a & "', a value received by reference — the caller still holds it " &
          "and is left with a moved-from value it may go on to read")
      else:
        a.addDiag(s.line, "BORROW_MOVED",
          "moves '" & s.a & "' which is only borrowed (" & a.contractWord("borrows") &
          ") — the owner still holds it, " &
          "so handing ownership to a " & a.contractWord("moves") &
          " sink risks a double free (the owner frees it too)")
      return
    elif asMaybeFreed in st.getOrDefault(o):
      # an uncontracted callee whose visible body frees this pointer ran earlier — moving it to a
      # `@moves` sink now hands a possibly-already-freed value on. Default-red advisory (the callee
      # declares no @frees, so the transfer is unverifiable), matching ikUse / ikDeref.
      let mb = a.maybeFreedBy.getOrDefault(o)
      a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
        "use-after-free risk: '" & s.a & "' may already have been freed by '" &
        mb.callee & "' at line " & $mb.line & " (its body frees it, but declares no " & a.cw("frees") &
        " contract, so the ownership transfer is unverifiable) — moving it now hands a possibly-" &
        "freed pointer to the sink. Declare " & a.cw("frees") &
        " there if it takes ownership (then this is a " &
        "confirmed bug to fix), or " & a.cw("borrows") & " if it does not.")
    st[o] = {asMoved}
  of ikAdopt:
    # A declared consumer TAKES OVER the release obligation while the object stays valid: the
    # container hand-off (`AppendValueToLinkedList(list, value)`), where the collection frees the
    # element when it is destroyed. Three things follow, and no existing contract gives all
    # three: the value is not a leak here (the consumer owes the release), it is still readable
    # (putting a pointer in a list does not invalidate it — which is why `@moves` is the wrong
    # word, and `@frees` wronger still), and releasing it in this function is now a double free.
    if nst.getOrDefault(s.keyA, nkNonNull) == nkNull: return   # a null pointer names nothing
    let o = a.originOf(s.keyA, s.a, s.line)
    if o < 0: return
    let cur = st.getOrDefault(o)
    if asFreed in cur:
      a.addDiag(s.line, "USE_AFTER_FREE",
        "'" & s.a & "' is handed to a consumer that takes over its release, but it has already " &
        "been freed here")
      return
    if o in a.adoptedOrigins:
      a.addDiag(s.line, "DOUBLE_FREE",
        "'" & s.a & "' is handed to a second consumer that also takes over its release — two " &
        "owners will each free it")
      return
    if o in a.borrowedOrigins:
      a.addDiag(s.line, "BORROW_MOVED",
        "hands '" & s.a & "' to a consumer that takes over its release, but this function only " &
        "borrows it (`@borrows`) — the real owner frees it too")
      return
    if o in a.undeclaredParams:
      # Intake-side default-red, symmetric to ikFree / ikMove: this function hands a pointer
      # parameter it never declared it owns to a consumer that will release it.
      a.addDiag(s.line, "UNCONTRACTED_MOVE",
        "'" & s.a & "' is a pointer parameter handed here to a consumer that takes over its " &
        "release, but this function does not declare it owns '" & s.a & "' — koichiro cannot " &
        "verify the transfer is sound (the caller may free it too). Declare the intake " &
        "contract: @frees(" & s.a & ") if this function takes ownership and discharges it (by " &
        "handing it on as here); or @borrows(" & s.a & ") if the caller owns it (then this is a " &
        "bug to fix); or mark this @unsafe.")
      a.adoptedOrigins.incl o
      st[o] = (st.getOrDefault(o) - {asOwned}) + {asEscaped}
      return
    a.adoptedOrigins.incl o
    a.baseEscaped.incl s.keyA          # the container carries its own fields with it
    st[o] = (st.getOrDefault(o) - {asOwned}) + {asEscaped}

proc fieldExitLeak(a: var Analyzer, o: int, st: StateMap) =
  ## A field origin (`b->buf`) still owned at an exit. Field origins are not leak-scanned
  ## as ordinary locals because the container may carry the obligation away; this decides
  ## the one case where it demonstrably does NOT — a function-LOCAL container that keeps the
  ## obligation in scope — and leaks the field then. Everything else defers (sound default):
  ##  - unknown base, or a base with no tracked origin (a parameter — the caller's struct —
  ##    or a stack-value struct, not modelled in this slice) -> defer;
  ##  - a base whose origin is no longer owned here (returned / moved to a sink / freed /
  ##    escaped) -> the container left, carrying the field with it -> defer.
  ## Two local-container kinds leak their field: a heap-local container itself still owned here
  ## (it is leaking too), or a stack-VALUE local that simply dies at scope exit. Everything the
  ## container did to carry the obligation away is default-red-honest: a whole-struct `return b`
  ## is a self-evident transfer (recorded in baseEscaped) and defers; any OTHER unrecognised
  ## container escape is NOT assumed — its still-owned field leaks (declare the transfer / mark
  ## @unsafe). Provable-orphan + declared-resource gating is shared with the store / free cases via
  ## fieldOrphanLeak; the dropped handles are the base's field keys, so an out-of-struct alias
  ## (`p = b->buf`) still defers.
  let baseKey = a.fieldBase.getOrDefault(o, "")
  if baseKey.len == 0: return                    # non-local / parameter container -> defer
  if baseKey in a.baseEscaped: return            # container transferred whole (`return b`)
  var baseDisp: string
  if baseKey in a.varOrigin:
    # heap-local container: leak the field only when the container is itself still owned here
    # (not returned / moved / freed — those carried or released it).
    if st.getOrDefault(a.varOrigin[baseKey]) != {asOwned}: return
    baseDisp = a.originDisp.getOrDefault(a.varOrigin[baseKey], "?")
  else:
    # A local POINTER with no tracked origin points at an object koichiro cannot place — a tree
    # node, a pool entry, something a caller owns. Only the HANDLE dies at scope exit; the
    # object it points into outlives the frame, and what happens to the field is its owner's
    # business. Defer, exactly as for a pointer PARAMETER container (which returns above with
    # an empty base). Calling it a leak was reading `n = tree->root; n->buf = acquire()` as if
    # `n` were the object.
    if baseKey in a.prog.localPtrVars: return
    # stack-value local container: no heap origin, it dies at scope exit. Derive its display
    # from the field path (`b->buf` -> `b`).
    let fd = a.originDisp.getOrDefault(o, "")
    let arrow = (if fd.find("->") > 0: fd.find("->") else: fd.find('['))   # `a[0]` -> `a`
    baseDisp = if arrow > 0: fd[0 ..< arrow] else: baseKey
  # At function EXIT every local handle dies — the base's field paths AND any out-of-struct
  # alias (`p` of `s.buf = p`) — so no alias could still free the field afterwards: every key
  # counts as dropped. (A container that escaped, or was returned / freed, was handled above.)
  var dropped: HashSet[string]
  for k in a.varOrigin.keys: dropped.incl k
  a.fieldOrphanLeak(o, st, dropped,
    "when its container '" & baseDisp &
    "' goes out of scope still owning it — free the field before the container is lost")

proc scanLeftover(a: var Analyzer, st: StateMap) =
  ## `z` is one of two live objects (`if (c) z = x; else z = y;`) and the function ends after one
  ## release, or one hand-over, of "whatever z is": the other object is still owned.
  for o, line in a.leftover:
    if o in a.leakedOrigins or o notin st or st[o] == {} or st[o] - {asFreed, asMoved} != {}:
      continue
    a.leakedOrigins.incl o
    let resName = a.originRes.getOrDefault(o, "")
    if o in a.contractOrigins:
      a.addDiag(line, "CONTRACT_NOT_HONORED",
        "one variable names either this object or '" & a.originDisp.getOrDefault(o, "?") &
        "', and only one of the two is freed")
    elif resName in a.prog.resources:
      a.addDiag(line, "LEAK", "leak: '" & resName & "' allocated here is one of two objects that " &
        "one variable may name, and only one of the two is released")

proc scanLeaks(a: var Analyzer, st: StateMap) =
  ## Report every origin still Owned (neither freed nor transferred) at an exit
  ## point: a leak, or — for a `@frees` contract origin — CONTRACT_NOT_HONORED.
  ## Borrowed origins are owned elsewhere and never leak. This runs at EVERY exit
  ## (each `return` and the fall-through end), so an early return that abandons an
  ## obligation is caught, not just one at function end. Deduped per origin
  ## (reported once, at its declaration line) so multiple exits don't double-report.
  a.scanLeftover(st)
  for o in 0 ..< a.nextOrigin:
    if o in st and asOwned in st[o] and o notin a.leakedOrigins: a.leakOne(o, st)

proc leakOne(a: var Analyzer, o: int, st: StateMap, atExit = true) =
  ## Report one origin nothing will release any more: at an exit of the function, or — with
  ## `atExit` off — on a path that gave up the last name it had.
  if o in a.borrowedOrigins or
     asMaybeFreed in st[o] or o in a.undeclaredParams or o in a.raiiOrigins:
    discard
  elif o in a.fieldOrigins:
    a.fieldExitLeak(o, st)
  elif o in a.contractOrigins:
    a.leakedOrigins.incl o
    let kind = a.contractKind.getOrDefault(o, "frees")
    a.addDiag(a.originDecl[o], "CONTRACT_NOT_HONORED",
      "'" & a.originDisp.getOrDefault(o, "?") & "' is declared " & a.contractWord(kind) &
      (if kind == "frees": " but is not freed"
       else: " but nothing here is shown to take it over: it is not released, handed on, " &
             "or stored where koichiro follows it, and the caller has given it up"))
  elif atExit and a.hasFinally and not a.passedFinally:
    # opt-in single-funnel discipline: this path exits still owning the resource WITHOUT
    # routing through the declared `@goto_finally` cleanup — a bypass, not a bare leak.
    # The fix is to funnel the release (`goto <funnel>`), so say that precisely.
    a.leakedOrigins.incl o
    a.addDiag(a.originDecl[o], "FINALLY_BYPASSED",
      "'" & a.originRes.getOrDefault(o, "?") & "' is owned here but this path exits without " &
      "routing through the declared cleanup funnel '" & a.finallyName & "' — `goto " &
      a.finallyName & "` so the release happens at the funnel (declared `@goto_finally`).")
  else:
    a.leakedOrigins.incl o
    # Only a DECLARED resource can be a definite leak. If its ownership is undeclared
    # (a plain malloc with no `@mem`), the allocation site already emitted
    # UNKNOWN_RESOURCE ("declare it") — koichiro does NOT also assert LEAK: with the
    # ownership model undeclared, whether this must be freed HERE is unknown, so a
    # "definite leak" would be a false accusation on top of the honest refusal. Once
    # declared (`@mem`), the leak scan verifies it. (Every LEAK test declares its
    # resource, so this suppresses only the double-report, not real detection.)
    let resName = a.originRes.getOrDefault(o, "")
    if resName in a.prog.resources:
      a.addDiag(a.originDecl[o], "LEAK",
        "leak: '" & resName & "' allocated here is never freed or moved")

proc leakOrphans(a: var Analyzer, st: var StateMap) =
  ## Report what the path that ends here still owns and no longer names (`if (c) p = malloc(2);`
  ## over a `p` that holds a block): nothing on it can release that any more. It has to be said
  ## before the path joins others, where the variable names one object for all of them and the
  ## one left behind on this path cannot be told from what `p` holds on the rest.
  var named: HashSet[int]
  for _, o in a.varOrigin: named.incl o
  for o in 0 ..< a.nextOrigin:
    if o in named or asOwned notin st.getOrDefault(o) or o in a.fieldOrigins or
       o in a.raiiOrigins or o in a.borrowedOrigins or o in a.undeclaredParams: continue
    if o notin a.leakedOrigins: a.leakOne(o, st, atExit = false)
    st.del o

proc checkReturn(a: var Analyzer, s: Stmt, st: var StateMap, nst: NullState) =
  ## A `return <var>` leaves the function carrying that pointer. Two escape bugs
  ## are decidable here (low-FP): returning a pointer into a local (the value
  ## won't outlive the call), and returning a freed pointer. Otherwise, an owned
  ## pointer returned is *transferred* to the caller — discharge its obligation
  ## so the end-of-scope leak scan doesn't mistake the transfer for a leak.
  let key = s.keyA
  if key.len == 0: return                 # bare `return;` / `return <expr>` with no named var
  # returning a pointer KNOWN to be null is not handing out a dangling one — it is the
  # error convention (`p = release(p); return p;`), and the release already discharged it
  if nst.getOrDefault(key, nkNonNull) == nkNull: return
  if key in a.localAddrVars:
    a.addDiag(s.line, "DANGLING_RETURN",
      "returns '" & s.a & "', a pointer into a local that does not outlive the return")
    return
  if key in a.varOrigin:
    if a.handleMoved(key):
      a.addDiag(s.line, "DANGLING_RETURN",
        "returns '" & s.a & "' after its ownership was moved away (dangling pointer)")
      return
    let o = a.varOrigin[key]
    let cur = st.getOrDefault(o)
    if o in a.originRes and a.originRes[o].len > 0: a.curReturned.incl a.originRes[o]
    if asFreed in cur and key notin a.nulledByRelease:
      a.addDiag(s.line, "DANGLING_RETURN",
        "returns '" & s.a & "' after it has been freed (dangling pointer)")
    elif asFreed in cur:
      # The freed component comes from the path where a NULL-returning release nulled this very
      # handle (`if (c) p = destroy(p); return p;`), so on that path the return hands back NULL.
      # Any path that did not release it still owns the block, and returning it transfers that.
      if asOwned in cur: st[o] = {asMoved}
    elif asMoved in cur:
      # returning a moved-out pointer: its ownership was already handed to a `@moves`
      # sink, so the returned handle dangles (the receiver, not the caller, owns it). A
      # return is a USE — the same use-after-move that ikUse/ikDeref catch, here at the
      # exit. (May-set: flagged if ANY merged path moved it — a conditionally-dangling
      # return is still a bug.)
      a.addDiag(s.line, "DANGLING_RETURN",
        "returns '" & s.a & "' after its ownership was moved away (dangling pointer)")
    elif a.arenaDead(o, st):
      # returning a pointer into a destroyed arena: the region it points into is freed,
      # so the caller receives a dangling reference. Same use-after-region-free that
      # ikUse/ikDeref catch — a return is a use too. Checked BEFORE the asOwned transfer
      # because an arena object stays asOwned (its death is tracked via its arena's state).
      a.addDiag(s.line, "BORROW_OUTLIVES_OWNER",
        "returns '" & s.a & "' after its arena was destroyed (dangling into a freed region)")
    elif asMaybeFreed in st.getOrDefault(o):
      # an uncontracted callee whose visible body frees this pointer ran earlier — returning it
      # hands the caller a possibly-already-freed value. Default-red advisory (unverifiable
      # transfer), matching ikUse / ikDeref. The obligation still transfers out (it may be owned).
      let mb = a.maybeFreedBy.getOrDefault(o)
      a.addDiag(s.line, "POSSIBLE_USE_AFTER_FREE",
        "use-after-free risk: returns '" & s.a & "' which may already have been freed by '" &
        mb.callee & "' at line " & $mb.line & " (its body frees it, but declares no " & a.cw("frees") &
        " contract, so the transfer is unverifiable). Declare " & a.cw("frees") &
        " there if it takes ownership " &
        "(then this is a confirmed bug to fix), or " & a.cw("borrows") & " if it does not.")
      if asOwned in cur: st[o] = {asMoved}
    elif asOwned in cur:
      st[o] = {asMoved}                   # ownership transfers out to the caller

proc checkOwnedReturn(a: var Analyzer, s: Stmt, st: StateMap, nst: NullState) =
  ## `@owns`: the caller takes over the release of the result. So at each `return` the function has
  ## to hold an object it can give away, or null. What is provably something else breaks the
  ## contract; what cannot be placed is asked about, not believed.
  if not a.curCovered: return
  # `cKey`: handed out through an out-parameter (`@owns(*out)`) instead of returned
  let declared = (if s.cKey.len > 0: a.cw("owns") & "(" & s.cKey & ")" else: a.cw("owns"))
  let gives = (if s.cKey.len > 0: "hands out through '" & s.cKey & "'" else: "returns")
  let taken = (if s.cKey.len > 0: "what it receives there" else: "its result")
  template broken(what: string) =
    let handed = (if s.cKey.len > 0: "hands out " & what & " through '" & s.cKey & "'"
                  else: "returns " & what)
    a.addDiag(s.line, "CONTRACT_NOT_HONORED", "this function is declared " & declared &
      ", so the caller releases " & taken & ", but it " & handed & ". Hand out an " &
      "object allocated for the caller, or remove " & declared & " from the function.")
  template unproven(what: string) =
    a.addDiag(s.line, "OWNED_RETURN_UNPROVEN", "this function is declared " & declared &
      ", so the caller releases " & taken & ", but koichiro cannot tell that it owns what it " &
      gives & ": " & what & a.orUnsafe("return"))
  case s.off
  of 1: broken(s.b)
  of 2: unproven(s.b)
  of 3: discard
  else:
    let key = s.keyA
    if nst.getOrDefault(key, nkNonNull) == nkNull: return     # null is how a factory fails
    if key in a.localAddrVars: return                         # DANGLING_RETURN says it
    if key notin a.varOrigin or key in a.unknownOrigin or key in a.ambiguousHandles:
      unproven("nothing here says where '" & s.a & "' comes from. If it is the result of a " &
               "function, declare that function " & a.cw("owns"))
      return
    let o = a.varOrigin[key]
    let cur = st.getOrDefault(o)
    if a.interiorVar.getOrDefault(key, false):
      broken("'" & s.a & "', which points into the middle of a block that has to be released " &
             "from its start")
    elif o in a.arenaObjects or o in a.arenaOf:
      broken("'" & s.a & "', which belongs to an arena and is released with it")
    elif o in a.borrowedOrigins:
      broken("'" & s.a & "', which this function only borrows: whoever owns it releases it too")
    elif o in a.raiiOrigins:
      broken("'" & s.a & "', which a destructor here releases")
    elif o in a.undeclaredParams:
      unproven("'" & s.a & "' is a parameter about which nothing is declared. " & a.cw("frees") &
               " on it says that the function takes it over")
    elif cur * {asFreed, asMoved, asMaybeFreed} != {}: discard   # reported by the return itself
    elif asEscaped in cur:
      unproven("'" & s.a & "' was also stored where another owner may release it")
    else:
      for k, at in a.varOrigin:
        if at == o and k != key and "::" in k and o notin a.fieldBase:
          unproven("'" & s.a & "' is also held by a member of an object that outlives the call")
          return
      if "::" in key and o notin a.fieldBase:
        unproven("'" & s.a & "' stays in its object, which still holds it. Take it out first " &
                 "(set the member to null)")

proc dischargeNull(a: Analyzer, key: string, st: var StateMap) =
  ## On the branch where `key` is known null, a null pointer carries no free
  ## obligation — drop its owned state so it is not a false leak. Handles the very
  ## common allocation-failure pattern `p = malloc(); if (!p) return;`, where the
  ## null path returns with p owned-but-null (which is not a leak).
  ##
  ## The exception is the RESULT of an unreconciled realloc: it being null is exactly the OOM
  ## path on which the original block is still there, held by the source handle. Dropping the
  ## owned state there would lose the block — `settleRealloc` hands it back to the source.
  if key in a.reallocTie and a.reallocTie[key].isResult: return
  if key in a.varOrigin:
    let o = a.varOrigin[key]
    if o in st and asOwned in st[o]: st[o] = {}
  # …and so do the SLOTS hanging off it. A `@frees(n.name)` contract seeds an obligation on
  # `n`'s field; on the branch where `n` itself is null there is no field either, so the
  # obligation is discharged by the same fact. Without this the null guard every recursive
  # destructor opens with — `if (n == NULL) return;` — reported CONTRACT_NOT_HONORED for each
  # field the destructor honestly releases further down.
  let prefix = key & "::"
  for k, o in a.varOrigin:
    if k.startsWith(prefix) and o in st and asOwned in st[o]: st[o] = {}

proc dropOrphanedFreed(st: var StateMap, vo: Table[string, int]) =
  ## Remove origins that are FREED and that no live handle names any more. Such an origin can
  ## neither be used nor released again — nothing refers to it — so carrying its freed state
  ## into a join only invents hazards. The common shape is a buffer REPLACED inside a loop
  ## (`new = dup(old); free(old); old = new; p = old + k;`): the old origin is freed and
  ## unreferenced at the body exit, but merging it into the loop head made the (rebound)
  ## aliases look like uses of freed memory on the next iteration. An OWNED orphan is a leak
  ## and stays — that is the leak scan's business.
  ##
  ## The same holds for an origin that was MOVED away and that no handle names: an owner
  ## moved from and then given a new value inside a loop (`old = std::move(cur); cur = T(..);`)
  ## leaves its first origin moved and unreferenced at the body exit, and merging that into the
  ## head made the next iteration's move read as a second move of it.
  var live: HashSet[int]
  for _, o in vo: live.incl o
  var drop: seq[int]
  for o, s in st:
    if o notin live and asOwned notin s and (asFreed in s or asMoved in s): drop.add o
  for o in drop: st.del o

proc repeatsWhileNull(s: Stmt, st: var StateMap, vo: Table[string, int]) =
  ## The way back to the start of a loop tested at its end: it is taken only while the pointers
  ## `whileNull` names are null, and a null pointer owns nothing.
  if not s.doWhile: return
  for p in s.whileNull:
    let o = vo.getOrDefault(p.key, -1)
    if o >= 0 and asOwned in st.getOrDefault(o): st[o] = {}

proc joinBindings(a: var Analyzer, st: var StateMap,
                  other: Table[string, int], otherInterior: Table[string, bool],
                  otherOff: Table[string, int],
                  otherUnknown, otherAmbiguous: HashSet[string],
                  otherTie: Table[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]] = initTable[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]](),
                  otherStale: HashSet[string] = initHashSet[string](),
                  otherMoved: Table[string, int] = initTable[string, int]()) =
  ## Reconcile the variable -> origin bindings of another path (`other`) into the current
  ## ones at a join. A variable bound to DIFFERENT origins on the two paths keeps the current
  ## binding, whose origin takes on the other origin's states too (a state possible on either
  ## path is possible after the join — a use is a may-UAF, a free a may-double-free). When
  ## the two origins are of the same kind they are UNIFIED: every handle of the other origin
  ## now names the current one and the other is gone — one `free(data)` after the join
  ## releases "whatever data is", never a phantom leak. Origins of different kinds (a borrow
  ## vs an owner) stay separate (sound: a false leak at worst). A variable bound on the other
  ## path only keeps that binding.
  var unify = initTable[int, int]()
  # A name given up by a move on either path is given up after the join, unless this path moved
  # the object it holds here already (that record stands).
  for k, o in otherMoved:
    if not a.handleMoved(k) and other.getOrDefault(k, -1) == o: a.movedHandles[k] = o
  # INTERIOR-ness merges as a MAY-fact: a handle advanced off the start of its block on EITHER
  # incoming path is interior after the join, because the path that advanced it is one the
  # program can take. Letting the current path's value win instead lost the whole THEN branch —
  # `if (c) p += 8;  free(p);` was silent, a false GREEN in the FREE_INTERIOR class. Done for
  # every handle the other path knows, not only the ones it alone binds.
  for k, iv in otherInterior:
    if iv: a.interiorVar[k] = true
  # The OFFSET merges by the flat lattice: the same constant on both incoming paths survives,
  # anything else is unknown. `if (c) p += 8; else p -= 8;` is +8 on one path and -8 on the
  # other, so the far side knows only that the handle is somewhere — not that it is back at the
  # start, which a running total kept outside the join would wrongly conclude.
  for k in toSeq(a.interiorOff.keys) & toSeq(otherOff.keys):
    let mine = a.interiorOff.getOrDefault(k, offsetUnknown)
    let theirs = otherOff.getOrDefault(k, offsetUnknown)
    a.interiorOff[k] = (if mine == theirs: mine else: offsetUnknown)
  # An unreconciled realloc, and a handle a successful realloc invalidated, are MAY-facts: if
  # either holds on one incoming path it holds after the join, because that path is one the
  # program can take. The canonical idiom settles BOTH branches (one learns the result is
  # non-null and re-binds, the other learns it is null), so nothing survives the join there.
  for k, v in otherTie:
    if k notin a.reallocTie: a.reallocTie[k] = v
  for k in otherStale: a.staleAfterRealloc.incl k
  for k, o1 in other:
    if k notin a.varOrigin:
      a.varOrigin[k] = o1
      if not a.interiorVar.getOrDefault(k, false):
        a.interiorVar[k] = otherInterior.getOrDefault(k, false)
    elif a.varOrigin[k] != o1 and o1 in st:
      let o2 = a.varOrigin[k]
      let bothOwned = st.getOrDefault(o2) == {asOwned} and st[o1] == {asOwned}
      st[o2] = st.getOrDefault(o2) + st[o1]
      if a.sameOriginKind(o1, o2):
        unify[o1] = o2
        # Where one of the paths still names BOTH objects, they exist side by side on it, and
        # the variable is one of them: a single release leaves the other behind (scanLeftover).
        if bothOwned and o2 notin a.borrowedOrigins and o2 notin a.arenaObjects and
           o2 notin a.undeclaredParams and o2 notin a.raiiOrigins and o2 notin a.fieldOrigins and
           o2 notin a.listOrigins and o1 notin a.listOrigins:
          var behind = -1                    # the one another variable names beside `k`
          for kk, oo in other:
            if kk != k and oo == o2: behind = o2
          for kk, oo in a.varOrigin:
            if kk != k and oo == o1: behind = o1
          if behind >= 0: a.leftover[o2] = a.originDecl.getOrDefault(behind, 0)
        # Folding two allocations into one is an APPROXIMATION, and it is only invisible while
        # `k` is the sole handle on them. When another live handle still tells them apart —
        # `scanline = x_vector;` then `if (…) scanline = malloc(…);`, with `x_vector` naming the
        # first buffer throughout — the merged origin stands for two objects the program keeps
        # distinct, and freeing each of them once read as a double free of the merge. Record it:
        # verdicts through such an origin are may-facts (POSSIBLE_*), never accusations.
        for kk, oo in a.varOrigin:
          if kk != k and oo == o2: a.conflatedOrigins.incl o2
        for kk, oo in other:
          if kk != k and oo == o1: a.conflatedOrigins.incl o2
  if unify.len > 0:
    for kk, oo in a.varOrigin:
      if oo in unify: a.varOrigin[kk] = unify[oo]
    for kk, oo in a.movedHandles.mpairs:
      if oo in unify: oo = unify[oo]
    for o1 in unify.keys: st.del o1
  # A handle REBOUND on one path (`cur = cur->next`) and left alone on another is AMBIGUOUS
  # after the join: it may still be the origin the other path bound, and it may be an object
  # koichiro cannot place. Keeping the binding alone turned a list walk into a double-free
  # accusation; dropping it alone made the release on the path that DOES hold the resource
  # unaccountable and the resource a phantom leak. So the binding stays — a release through it
  # still discharges the origin — and the handle is marked ambiguous, which downgrades every
  # verdict made through it to a POSSIBLE_*. Unknown on BOTH paths stays unknown.
  for k in otherAmbiguous: a.ambiguousHandles.incl k
  for k in otherUnknown:
    if k in a.varOrigin:
      a.ambiguousHandles.incl k          # bound here, rebound there
    else:
      a.unknownOrigin.incl k
  var nowAmbiguous: seq[string]
  for k in a.unknownOrigin:
    if k in other: nowAmbiguous.add k    # rebound here, bound there
  for k in nowAmbiguous:
    a.unknownOrigin.excl k
    a.ambiguousHandles.incl k
    a.varOrigin[k] = other[k]
    a.interiorVar[k] = otherInterior.getOrDefault(k, false)
  for k in a.unknownOrigin:              # unknown on both paths: nothing to name
    a.varOrigin.del k
    a.interiorVar.del k

proc currentPath(a: Analyzer, st: StateMap, nst: NullState): PathState =
  (st, nst, a.varOrigin, a.interiorVar, a.interiorOff, a.unknownOrigin, a.ambiguousHandles,
   a.reallocTie, a.staleAfterRealloc, a.movedHandles)

proc enterJoin(a: var Analyzer, paths: seq[PathState], st: var StateMap, nst: var NullState) =
  ## Continue from the join of `paths` (at least one): states merged, bindings reconciled.
  st = paths[0].st
  nst = paths[0].nst
  a.varOrigin = paths[0].vo; a.interiorVar = paths[0].iv; a.interiorOff = paths[0].io
  a.unknownOrigin = paths[0].uo; a.ambiguousHandles = paths[0].amb
  a.reallocTie = paths[0].tie; a.staleAfterRealloc = paths[0].stale
  a.movedHandles = paths[0].mv
  for k in 1 ..< paths.len:
    mergeStateInto(st, paths[k].st)
    mergeNullInto(nst, paths[k].nst)
    a.joinBindings(st, paths[k].vo, paths[k].iv, paths[k].io, paths[k].uo, paths[k].amb,
                   paths[k].tie, paths[k].stale, paths[k].mv)

proc settled(ps: PathState): PathState =
  ## A path at a join, with what it released and no longer names dropped (see dropOrphanedFreed).
  result = ps
  dropOrphanedFreed(result.st, result.vo)

proc analyzeIteration(a: var Analyzer, s: Stmt, st: var StateMap, nst: var NullState): bool

proc analyzeBody(a: var Analyzer, body: seq[Stmt], st: var StateMap,
                 nst: var NullState): bool =
  ## Returns true if control definitely leaves the function at the end of this body
  ## (no fall-through), so the caller can drop a diverged branch from joins.
  ##
  ## `gone` tracks whether the current straight-line path has left (a return or a
  ## forward goto). Unlike a plain early-return, we KEEP iterating while `gone`: a
  ## later top-level label is a join point that a forward goto may re-enter, so the
  ## cleanup-ladder code after a success-path `return` must still be analysed. A
  ## `gone` non-label statement is unreachable by fall-through and skipped.
  var gone = false
  for s in body:
    if s.kind == stLabel:
      # a `@goto_noreturn` label is a terminus (abort/exit/longjmp): any path reaching it
      # leaves the program, so its still-owned obligations are discharged (not leaked) and
      # the rest is unreachable. Drop the path without a leak scan.
      if s.labelName in a.prog.noreturnLabels:
        gone = true
        continue
      if s.labelName in a.prog.finallyLabels:
        a.passedFinally = true   # entering the cleanup funnel: exits past here are legit
      # join point. Merge every incoming edge: the fall-through (unless this path is
      # already gone) plus every forward-goto state deposited for this label.
      if a.gotoMode:
        # As at an if-join, what a variable names on each edge is reconciled with the states.
        var incoming: seq[PathState]
        if not gone:
          a.leakOrphans(st)
          incoming.add settled(a.currentPath(st, nst))
        if s.labelName in a.pendingLabels:
          for p in a.pendingLabels[s.labelName]: incoming.add settled(p)
          a.pendingLabels.del s.labelName
        if incoming.len > 0:
          a.enterJoin(incoming, st, nst)
          gone = false
        # incoming.len == 0: a label nothing reaches (dead) — stay gone.
      # not gotoMode: the label is inert; its body was lowered inline after it.
      continue
    if gone: continue              # unreachable straight-line statement
    case s.kind
    of stLabel: discard            # handled above
    of stInstr:
      if s.ik == ikReturn:
        a.checkReturn(s, st, nst)  # discharge a returned (transferred) obligation first
        a.scanLeaks(st)          # then any OTHER obligation abandoned at this exit leaks
        gone = true              # keep iterating: a forward goto may re-enter a later label
      elif s.ik == ikThrow:
        # `throw`: inside a `try` the state lands in the handlers (deposited on the frame);
        # else it is a function exit carrying nothing — a raw owner still held leaks.
        if a.tryFrames.len > 0: a.tryFrames[^1].add (st, nst, s.b)   # b = the thrown type
        else:
          a.checkNothrow(s.line, "it throws")
          a.scanLeaks(st)
        gone = true
      elif s.ik == ikNoReturn:
        if s.off == 0: gone = true
        elif a.curCovered:
          a.addDiag(s.line, "CONTRACT_NOT_HONORED", "the label '" & s.a & "' is declared " &
            a.cw("goto_noreturn") & ", so what is still owned there counts as gone with the " &
            "program, but " & s.b & ". End the program there on every path, or remove " &
            a.cw("goto_noreturn") & " from the label.")
      elif s.ik == ikMayLongjmp:
        a.scanLongjmp(s, st, nst)
        if (s.off and 1) != 0: gone = true   # `longjmp` itself: nothing after it runs
      elif s.ik == ikBreak:
        a.leakOrphans(st)
        a.breakStates.add (st, nst, a.varOrigin, a.interiorVar, a.interiorOff, a.unknownOrigin, a.ambiguousHandles, a.reallocTie, a.staleAfterRealloc, a.movedHandles)  # routed to the loop/switch exit join
        gone = true
      elif s.ik == ikContinue:
        a.leakOrphans(st)
        a.continueStates.add (st, nst, a.varOrigin, a.interiorVar, a.interiorOff, a.unknownOrigin, a.ambiguousHandles, a.reallocTie, a.staleAfterRealloc, a.movedHandles) # routed to the loop back edge
        gone = true
      elif s.ik == ikGoto:
        if s.a in a.prog.noreturnLabels:
          # jump to a terminus: the path leaves the program here — no deposit, no leak.
          gone = true
        elif a.gotoMode and cast[int](s) in a.modelledGotos:
          # deposit the current state at the target's join bucket; this path leaves here.
          a.leakOrphans(st)
          a.pendingLabels.mgetOrPut(s.a, @[]).add a.currentPath(st, nst)
          gone = true
        elif a.curCovered:
          a.addDiag(s.line, "UNSTRUCTURED_GOTO", unstructuredGotoMsg)
      else:
        a.applyInstr(s, st, nst)
    of stIf:
      # CORRELATED BRANCHES: if this path already knows the truth of the stable scalar this
      # condition tests, only one branch can be reached from here — analyse that one alone. The
      # pruned branch is a path the program cannot take, so nothing checkable is lost, and
      # keeping it cost real findings: `if (want) p = malloc(…); … if (want) free(p);` read as a
      # leak because the merge kept the never-allocated and never-freed combinations alive.
      if s.landingId > 0:
        # a setjmp: on its first return only the non-landing branch runs. The landing branch is
        # reached by a longjmp, from states later in the function — analysed after it.
        let first = (if s.landingThen: s.elseBody else: s.thenBody)
        dropJmpChanged(nst, s.landingId)
        if a.analyzeBody(first, st, nst): gone = true
        continue
      let known = a.predSays(s.predKey)
      if known.known:
        let liveIsThen = (known.nonZero == s.predThenNonZero)
        let live = (if liveIsThen: s.thenBody else: s.elseBody)
        if a.analyzeBody(live, st, nst): gone = true
        continue
      # Tables are value types: these copy the incoming state per branch.
      var thenSt = st
      var thenN = nst
      # every pointer the condition proves non-null on THIS branch, including the compound
      # forms a single `condKey` cannot express (`if (a == NULL || b == NULL) return;`)
      # The realloc tie and the staleness it produces are per-path like the bindings below, and
      # this is the branch that settles them: each side learns the opposite thing about the
      # result's null-ness, which is exactly what the reconciliation idiom relies on.
      let t0 = a.reallocTie
      let sl0 = a.staleAfterRealloc
      let pf0 = a.predFacts
      let be0 = a.baseEscaped
      if s.predKey.len > 0:
        # THEN learns the scalar's truth; the ZERO side learns its exact value.
        a.predFacts[s.predKey] = (if s.predThenNonZero: (exact: false, val: 0)
                                  else: (exact: true, val: 0))
      for f in s.nonNullThen:
        thenN[f.key] = nkNonNull
        a.settleRealloc(f.key, true, thenN)
      if s.condKey.len > 0:
        if s.condThenNonNull:
          thenN[s.condKey] = nkNonNull
          a.settleRealloc(s.condKey, true, thenN)
        else:
          a.dischargeNull(s.condKey, thenSt)       # then-branch: condKey is null
          a.settleRealloc(s.condKey, false, thenN)
      # Variable -> origin BINDINGS are per path too: the else path starts from the bindings
      # at the branch point (not from what the then path rebound), and the join reconciles
      # them below. Without this `if (c) { p = malloc; free(p) } else { p = malloc }` left `p`
      # bound to the else path's origin only, and the freed one was forgotten — a use after
      # the join passed as GREEN.
      let v0 = a.varOrigin
      let i0 = a.interiorVar
      let o0 = a.interiorOff
      let u0 = a.unknownOrigin
      let m0 = a.ambiguousHandles
      let mv0 = a.movedHandles
      let thenDiv = a.analyzeBody(s.thenBody, thenSt, thenN)
      if not thenDiv: a.leakOrphans(thenSt)
      let mv1 = a.movedHandles
      let v1 = a.varOrigin
      let i1 = a.interiorVar
      let o1 = a.interiorOff
      let u1 = a.unknownOrigin
      let m1 = a.ambiguousHandles
      let t1 = a.reallocTie
      let sl1 = a.staleAfterRealloc
      let pf1 = a.predFacts
      let be1 = a.baseEscaped
      # an origin this branch released and then stopped referring to (the buffer it replaced)
      # carries nothing to the join: no handle can use or release it again
      dropOrphanedFreed(thenSt, v1)
      a.varOrigin = v0
      a.interiorVar = i0
      a.interiorOff = o0
      a.unknownOrigin = u0
      a.ambiguousHandles = m0
      a.movedHandles = mv0
      a.reallocTie = t0
      a.staleAfterRealloc = sl0
      a.predFacts = pf0
      a.baseEscaped = be0
      if s.predKey.len > 0:
        a.predFacts[s.predKey] = (if s.predThenNonZero: (exact: true, val: 0)
                                  else: (exact: false, val: 0))

      var elseSt = st
      var elseN = nst
      for f in s.nonNullElse:
        elseN[f.key] = nkNonNull
        a.settleRealloc(f.key, true, elseN)
      if s.condKey.len > 0:
        if not s.condThenNonNull:
          elseN[s.condKey] = nkNonNull
          a.settleRealloc(s.condKey, true, elseN)
        else:
          a.dischargeNull(s.condKey, elseSt)       # else-branch: condKey is null
          a.settleRealloc(s.condKey, false, elseN)
      let elseDiv = a.analyzeBody(s.elseBody, elseSt, elseN)
      if not elseDiv: a.leakOrphans(elseSt)
      dropOrphanedFreed(elseSt, a.varOrigin)

      if thenDiv and elseDiv:
        gone = true                  # both paths leave; fall-through is unreachable
      elif thenDiv:
        st = elseSt; nst = elseN     # only the else path reaches the join (its bindings stand)
      elif elseDiv:
        st = thenSt; nst = thenN
        a.varOrigin = v1; a.interiorVar = i1; a.interiorOff = o1   # only the then path reaches
        a.unknownOrigin = u1; a.ambiguousHandles = m1
        a.movedHandles = mv1
        a.reallocTie = t1; a.staleAfterRealloc = sl1; a.predFacts = pf1
        a.baseEscaped = be1
      else:
        # may-set merge: a state is possible after the join if possible on EITHER path
        var merged = thenSt
        mergeStateInto(merged, elseSt)
        st = merged
        var mn = thenN               # null: non-null only if non-null on BOTH paths
        mergeNullInto(mn, elseN)
        nst = mn
        mergePredInto(a.predFacts, pf1)   # a fact survives only if both branches carry it
        # "the container carried its fields away" is a MUST-fact: true after the join only if it
        # was true on both incoming paths. A union here let a parser that appends its element on
        # the `/>` branch silence the field leaks of the path where the file simply ended.
        # Built element by element: the standard `*` sizes its result from the operands' capacity
        # and rounds it up, so the capacity doubled at every join and a function with many
        # branches exhausted memory.
        var both = initHashSet[string]()
        for key in a.baseEscaped:
          if key in be1: both.incl key
        a.baseEscaped = both
        a.joinBindings(st, v1, i1, o1, u1, m1, t1, sl1, mv1)  # reconcile the then path's bindings into the else path's
    of stTry:
      # `try { B } catch ...`: every unwinding exit inside B — a throw, a call that may throw —
      # is deposited on this frame instead of leaving the function; the handlers are
      # alternatives entered from the JOIN of those deposits (may-set: a state possible at ANY
      # such exit is possible at handler entry, so a resource B released and then exposed
      # again is may-freed there — a handler's release of it is the double free it would be).
      # Which deposits a handler receives — C++ order, first match wins: a deposit from a
      # literal `throw e` carries e's canonical type and is consumed by the first handler
      # naming EXACTLY that type (`catch (T)` / `catch (const T&)`); an inexact relation (a
      # base class, a conversion) is not matched, so the deposit propagates — red, and sound.
      # A deposit from a may-throw call carries no type: it may reach every handler, and it
      # propagates too unless a `catch (...)` ends the chain. Whatever propagates is an
      # unwinding exit of the enclosing frame (each deposit keeps its type there) or of the
      # function (every raw owner still held leaks). A handler nothing reaches is not analysed.
      a.tryFrames.add @[]
      var bodySt = st
      var bodyN = nst
      let bodyDiv = a.analyzeBody(s.tryBody, bodySt, bodyN)
      let deposits = a.tryFrames.pop()
      var exits: seq[tuple[st: StateMap, nst: NullState]]   # states reaching the point after
      if not bodyDiv: exits.add (bodySt, bodyN)
      var unknown, unmatched: seq[TryDeposit]
      for d in deposits:
        if d.ty.len > 0: unmatched.add d else: unknown.add d
      for i, h in s.handlers:
        let ht = (if i < s.handlerTypes.len: s.handlerTypes[i] else: "")
        var entry: seq[TryDeposit]
        if ht == "...":
          entry = unknown & unmatched
          unknown = @[]; unmatched = @[]
        else:
          entry = unknown
          var rest: seq[TryDeposit]
          for d in unmatched:
            if d.ty == ht: entry.add d else: rest.add d
          unmatched = rest
        if entry.len == 0: continue
        var hSt = entry[0].st
        var hN = entry[0].nst
        for j in 1 ..< entry.len:
          mergeStateInto(hSt, entry[j].st)
          mergeNullInto(hN, entry[j].nst)
        if not a.analyzeBody(h, hSt, hN): exits.add (hSt, hN)
        if ht == "...": break
      let propagating = unknown & unmatched
      if propagating.len > 0:
        if a.tryFrames.len > 0:
          for d in propagating: a.tryFrames[^1].add d
        else:
          var pSt = propagating[0].st
          for j in 1 ..< propagating.len: mergeStateInto(pSt, propagating[j].st)
          a.checkNothrow(s.line, "an exception gets past the handlers of this `try`")
          a.scanLeaks(pSt)
      if exits.len == 0:
        gone = true
      else:
        var mst = exits[0].st
        var mn = exits[0].nst
        for i in 1 ..< exits.len:
          mergeStateInto(mst, exits[i].st)
          mergeNullInto(mn, exits[i].nst)
        st = mst; nst = mn
    of stLoop:
      # Bounded fixpoint over the may-state lattice. The loop head is a join of the
      # entry edge and the back edge (body-exit -> head), so we iterate
      #   head_{k+1} = head_k ⊔ body-exit(head_k)
      # to convergence. The lattice is finite (powerset of {Owned,Freed,Moved} per
      # origin) and the transfer function is monotone (alloc/free/move reset an origin;
      # everything else is union-merge), so the ascending chain converges — typically
      # in 2–4 passes; the cap is a backstop that should not fire.
      #
      # This makes in-body effects visible AND closes the cross-iteration hole: a free
      # of a carried-in resource (`p=malloc(); for{...} free(p);`) reaches the head as
      # may-freed, so the next iteration's free is a DOUBLE_FREE — previously missed. A
      # resource re-allocated each iteration (`for{ p=malloc(); free(p); }`) stays clean
      # because alloc resets its origin to Owned, clearing the carried-in freed state.
      #
      # restoreWorld() before each pass keeps origin IDs deterministic so the per-pass
      # state maps align; the dry runs are silent and only the final pass emits.
      let base = a.captureWorld()
      let savedBreak = a.breakStates      # this loop owns fresh break/continue collectors;
      let savedCont = a.continueStates    # restore the enclosing construct's after.
      var head = st
      var headN = nst
      # The head's UNKNOWN set travels the fixpoint with the state. A handle the body rebinds
      # (`cur = cur->next`) does not still name the entry node on the second iteration; without
      # this the head kept the entry bindings forever and the walk read as a double free of the
      # node the previous iteration released. Unknown and ambiguous handles travel alongside
      # the bindings; origin allocation still restarts from `base` on each pass.
      var headUnknown = a.unknownOrigin
      var headAmbiguous = a.ambiguousHandles
      # …and so do the BINDINGS. A resource allocated in one iteration and consumed in the NEXT
      # is the shape of every hand-rolled builder loop — ImageMagick's `ConvertPathToPolygon`
      # stores the previous round's point buffer into the edge array before allocating the next
      # one — and restoring the bindings from `base` on every pass left the handle unbound at the
      # head, so the store saw nothing to transfer and the allocation looked abandoned. The
      # body's exit bindings join into the head exactly as at any other join; each pass re-runs
      # the body from `base`, so an in-body allocation keeps the same origin id across passes and
      # the carried bindings stay aligned.
      var headBind = a.varOrigin
      var headInterior = a.interiorVar
      var headOff = a.interiorOff
      # …and the record of which owner HANDLES have been moved from. An owner moved to another
      # owner inside the body and not given a value again (`old = std::move(cur);`) is moved
      # from when the next iteration starts; restoring the record from `base` on every pass
      # forgot that, and the second iteration's move went unreported.
      var headMoved = a.movedHandles
      # `do … while (0)` has no back edge at all: the body runs exactly once, so the head is
      # the entry state and no fixpoint is needed. Iterating one anyway made the release in the
      # standard `do { … } while (0)` macro wrapper a double free of itself.
      const cap = 16
      var converged = s.noBackEdge
      for _ in 0 ..< (if s.noBackEdge: 0 else: cap):
        a.restoreWorld(base)
        a.varOrigin = headBind
        a.interiorVar = headInterior
        a.interiorOff = headOff
        a.movedHandles = headMoved
        for k in headAmbiguous: a.ambiguousHandles.incl k
        for k in headUnknown:
          if k in a.varOrigin:
            a.ambiguousHandles.incl k     # bound on the entry edge, rebound on the back edge
          else:
            a.unknownOrigin.incl k
        a.breakStates = @[]
        a.continueStates = @[]
        var bodySt = head
        var bodyN = headN
        let savedSilent = a.silent
        a.silent = true
        let bodyDiverged = a.analyzeIteration(s, bodySt, bodyN)
        a.silent = savedSilent
        # back edges into the head: the fall-through body exit (unless every path left
        # via break/continue/return) AND every `continue`.
        var newHead = head
        var newHeadN = headN
        var newMoved = headMoved
        if not bodyDiverged:
          for k, o in a.movedHandles: newMoved[k] = o
        if not bodyDiverged:
          dropOrphanedFreed(bodySt, a.varOrigin)  # a replaced-and-released buffer no handle names
          repeatsWhileNull(s, bodySt, a.varOrigin)
          mergeStateInto(newHead, bodySt)
          mergeNullInto(newHeadN, bodyN)
        for cs in a.continueStates:
          var cst = cs.st
          dropOrphanedFreed(cst, cs.vo)     # liveness as it was on THAT path
          repeatsWhileNull(s, cst, cs.vo)
          mergeStateInto(newHead, cst)
          mergeNullInto(newHeadN, cs.nst)
        # every back edge's unknowns join into the head's (unknown outranks a binding)
        var newUnknown = headUnknown
        var newAmbiguous = headAmbiguous
        if not bodyDiverged:
          for k in a.unknownOrigin: newUnknown.incl k
          for k in a.ambiguousHandles: newAmbiguous.incl k
        for cs in a.continueStates:
          for k in cs.uo: newUnknown.incl k
          for k in cs.amb: newAmbiguous.incl k
        # bindings on the back edge join into the head's, as at any other join: `joinBindings`
        # reconciles `other` INTO the analyzer's current world, which here is the body's exit.
        if not bodyDiverged:
          a.joinBindings(newHead, headBind, headInterior, headOff, headUnknown, headAmbiguous)
        else:
          # The analyzer may be sitting on a break/return path, which is NOT a back edge.
          # Start from the head, then merge only the explicit continue deposits below.
          a.varOrigin = headBind
          a.interiorVar = headInterior
          a.interiorOff = headOff
          a.unknownOrigin = headUnknown
          a.ambiguousHandles = headAmbiguous
        for cs in a.continueStates:
          a.joinBindings(newHead, cs.vo, cs.iv, cs.io, cs.uo, cs.amb, cs.tie, cs.stale, cs.mv)
        newUnknown = a.unknownOrigin
        newAmbiguous = a.ambiguousHandles
        let newBind = a.varOrigin
        let newInterior = a.interiorVar
        let newOff = a.interiorOff
        if newHead == head and newHeadN == headN and newUnknown == headUnknown and
           newAmbiguous == headAmbiguous and newBind == headBind and
           newInterior == headInterior and newOff == headOff and newMoved == headMoved:
          converged = true
          break                                            # fixpoint reached
        headMoved = newMoved
        head = newHead
        headN = newHeadN
        headUnknown = newUnknown
        headAmbiguous = newAmbiguous
        headBind = newBind
        headInterior = newInterior
        headOff = newOff
      # Without convergence the head may still be missing states a later iteration reaches, so
      # findings from it would be incomplete: refuse the loop rather than trust a truncated view.
      if not converged and a.curCovered:
        a.addDiag(s.line, "LOOP_FIXPOINT_LIMIT", "the analysis of this loop did not converge within " & $cap &
          " iterations, so states a later iteration reaches may be missing and the findings here are " &
          "incomplete. Split the loop body, or reduce how many variables hand ownership on per iteration.")
      # Final pass from the convergent head WITH diagnostics: reports in-body and
      # cross-iteration findings exactly once. Its origin allocations persist into the
      # post-loop world.
      a.restoreWorld(base)
      a.varOrigin = headBind
      a.interiorVar = headInterior
      a.interiorOff = headOff
      a.movedHandles = headMoved
      for k in headAmbiguous: a.ambiguousHandles.incl k
      for k in headUnknown:
        if k in a.varOrigin: a.ambiguousHandles.incl k
        else: a.unknownOrigin.incl k
      a.breakStates = @[]
      a.continueStates = @[]
      var ds = head
      var dn = headN
      let diagDiverged = a.analyzeIteration(s, ds, dn)
      # Post-loop state.
      var atLeastOnce: seq[PathState]
      if s.doWhile:
        # do-while / goto-loop / a range-for over a container that holds an owned element: the
        # body ran ≥1, so the loop exits through the body's own end (the cond-false edge) or a
        # break — NOT the never-ran entry state, which would produce a false leak.
        if not diagDiverged:
          atLeastOnce.add (ds, dn, a.varOrigin, a.interiorVar, a.interiorOff,
                           a.unknownOrigin, a.ambiguousHandles,
                           a.reallocTie, a.staleAfterRealloc, a.movedHandles)
        for bs in a.breakStates: atLeastOnce.add bs
        # A `continue` in a BOTTOM-tested loop jumps to the test, which may be false: that is an
        # exit edge, not only a back edge, and dropping it lost the resource the continue path
        # still holds (`do { if (c) continue; free(p); … } while (…)` went silent). In a
        # constant-true loop (`while (1)`) the test cannot be false, so `continue` always
        # re-enters and is not an exit.
        if s.contExits:
          for cs in a.continueStates: atLeastOnce.add cs
      if s.doWhile and atLeastOnce.len > 0:
        st = atLeastOnce[0].st
        nst = atLeastOnce[0].nst
        for i in 1 ..< atLeastOnce.len:
          mergeStateInto(st, atLeastOnce[i].st)
          mergeNullInto(nst, atLeastOnce[i].nst)
        # bindings: each of those exits is a join edge, exactly as at an if-join. Without this
        # the post-loop world is whatever the LAST path analysed happened to leave behind, so a
        # handle only one `break` path advanced off the start of its block would lose its
        # interior-ness and a later free of it would go unreported.
        for ps in atLeastOnce:
          a.joinBindings(st, ps.vo, ps.iv, ps.io, ps.uo, ps.amb, ps.tie, ps.stale, ps.mv)
      else:
        # while/for (0+ trips, exit at the head; the 0-trip entry state is ⊆ head, a sound
        # over-approx) OR a break-less do-while (post-loop unreachable; head is a sound
        # conservative fallback). Plus any `break` exits.
        st = head
        nst = headN
        for bs in a.breakStates:
          var bst = bs.st
          dropOrphanedFreed(bst, bs.vo)
          mergeStateInto(st, bst)
          mergeNullInto(nst, bs.nst)
          a.joinBindings(st, bs.vo, bs.iv, bs.io, bs.uo, bs.amb, bs.tie, bs.stale, bs.mv)
        # bindings: the loop exit is reached from the head, which joins the entry (0 trips —
        # a variable the body rebinds may still be what it was), the body's own end, and every
        # `continue`. Reconcile all of them, as at an if-join.
        a.joinBindings(st, base.varOrigin, base.interiorVar, base.interiorOff,
                     base.unknownOrigin, base.ambiguousHandles,
                     base.reallocTie, base.staleAfterRealloc, headMoved)
        for cs in a.continueStates: a.joinBindings(st, cs.vo, cs.iv, cs.io, cs.uo, cs.amb, cs.tie, cs.stale, cs.mv)
      a.breakStates = savedBreak
      a.continueStates = savedCont
    of stSwitch:
      if s.switchLandingId > 0:
        # a setjmp: on its first return (0) only the cases 0 can enter run. Those a longjmp's
        # return enters are reached from states later in the function — analysed after it.
        dropJmpChanged(nst, s.switchLandingId)
        if a.analyzeBody(@[landingPart(s, s.caseFirst, s.firstNoMatch)], st, nst): gone = true
        continue
      # Each case is an independent branch from the switch entry: the code entered at its
      # label, through every group it falls into (the front-end appends them), so a free in
      # two cases is a double free only on a path that runs both. The
      # post-switch state is the may-merge of every reaching case's exit (a case that
      # runs off the end of the switch OR ends in `break`), plus the entry state when there is no
      # `default` (the no-match path). The switch owns a fresh break collector — a
      # `break` here exits the switch, not any enclosing loop — restored after.
      let savedBreak = a.breakStates
      a.breakStates = @[]
      var merged: StateMap = (if s.hasDefault: initTable[int, set[AllocState]]() else: st)
      var anyReach = not s.hasDefault
      # bindings are per case too: each case starts from the bindings at the switch entry,
      # and every case that reaches the join (falls out or breaks) contributes its own —
      # reconciled below like an if-join (joinBindings)
      let v0 = a.varOrigin
      let i0 = a.interiorVar
      let o0 = a.interiorOff
      let u0 = a.unknownOrigin
      let m0 = a.ambiguousHandles
      let t0 = a.reallocTie
      let sl0 = a.staleAfterRealloc
      let mv0 = a.movedHandles
      var reached: seq[tuple[v: Table[string, int], i: Table[string, bool],
                            o: Table[string, int], u, m: HashSet[string],
                            t: Table[string, tuple[other: string, srcDisp: string, resDisp: string, line: int, isResult: bool]], sl: HashSet[string],
                            mv: Table[string, int]]]
      let mark = a.diags.len
      for caseBody in s.cases:
        let caseStart = a.diags.len
        a.varOrigin = v0
        a.interiorVar = i0
        a.interiorOff = o0
        a.unknownOrigin = u0
        a.ambiguousHandles = m0
        a.reallocTie = t0
        a.staleAfterRealloc = sl0
        a.movedHandles = mv0
        var cs = st
        var cn = nst
        let nBreaks = a.breakStates.len
        let d = a.analyzeBody(caseBody, cs, cn)
        if not d: a.leakOrphans(cs)
        dropRepeats(a.diags, mark, caseStart)
        dropOrphanedFreed(cs, a.varOrigin)
        if not d:
          anyReach = true
          for o, v in cs: merged[o] = merged.getOrDefault(o) + v
        if not d or a.breakStates.len > nBreaks:
          reached.add (a.varOrigin, a.interiorVar, a.interiorOff, a.unknownOrigin,
                       a.ambiguousHandles, a.reallocTie, a.staleAfterRealloc, a.movedHandles)
          for b in nBreaks ..< a.breakStates.len:     # moved on the way to a `break`
            for k, o in a.breakStates[b].mv: reached[^1].mv[k] = o
      for bs in a.breakStates:    # a `break` exits the switch to the post-switch join
        anyReach = true
        # liveness as it was on THAT path, like the fall-through exit above and like the loop's
        # break edges: an origin the case released and then stopped naming (`p = Relinquish(p)`,
        # which nulls the handle) carries nothing to the join. Merging the break states raw left
        # the freed state on an origin no handle referred to, so the release after the switch —
        # reached only from the cases that did NOT free — read as a double free.
        var bst = bs.st
        dropOrphanedFreed(bst, bs.vo)
        for o, v in bst: merged[o] = merged.getOrDefault(o) + v
      a.breakStates = savedBreak
      if not s.hasDefault: reached.add (v0, i0, o0, u0, m0, t0, sl0, mv0)  # no-match path: entry bindings
      if s.hasDefault and not anyReach:
        gone = true            # default present and every case diverges -> diverges
      else:
        if reached.len > 0:
          a.varOrigin = reached[0].v
          a.interiorVar = reached[0].i
          a.interiorOff = reached[0].o
          a.unknownOrigin = reached[0].u
          a.ambiguousHandles = reached[0].m
          a.reallocTie = reached[0].t
          a.staleAfterRealloc = reached[0].sl
          a.movedHandles = reached[0].mv
          for r in 1 ..< reached.len:
            a.joinBindings(merged, reached[r].v, reached[r].i, reached[r].o,
                           reached[r].u, reached[r].m, reached[r].t, reached[r].sl, reached[r].mv)
        st = merged
  return gone

proc modelledGotos(body: seq[Stmt], noreturn: HashSet[string]): tuple[ok: bool, gotos: HashSet[int]] =
  ## Which of this function's gotos the engine follows via join-merge. A goto is modelled when it
  ## jumps *forward* to a label of a block it stands in, at any depth: the C cleanup-ladder idiom,
  ## the error exit OUT of a loop / switch to a cleanup label of the function, and the jump to a
  ## label at the end of an enclosing loop's body (the `continue` of an outer loop). The state is
  ## deposited into the label's join, and the loop fixpoint snapshots pendingLabels so the exit is
  ## recorded once. Back-edges (goto-loops), jumps into a nested block, irreducible flow and
  ## computed gotos (ikUnsupportedGoto) are not modelled; each of those is refused where it
  ## stands, which keeps the function red, so a free reached only via an unmodelled jump cannot
  ## slip past as a false GREEN. One unmodelled goto no longer drags the function's modelable
  ## gotos into refusal with it. "Forward" = in the block that holds the label, the label comes
  ## after the statement the goto stands in. States meet by label name, so a jump to a name that
  ## occurs twice is not modelled; `ok` is false when a top-level name repeats, and then no goto is.
  var occurs = initCountTable[string]()
  var topNames = initHashSet[string]()
  for s in body:
    if s.kind == stLabel and topNames.containsOrIncl(s.labelName):
      return (false, initHashSet[int]())
  result.ok = true
  var found = initHashSet[int]()
  proc count(stmts: seq[Stmt]) =
    for s in stmts:
      case s.kind
      of stLabel: occurs.inc s.labelName
      of stInstr: discard
      of stIf: count(s.thenBody); count(s.elseBody)
      of stLoop: count(s.loopBody)
      of stSwitch:
        for c in s.cases: count(c)
      of stTry:
        count(s.tryBody)
        for h in s.handlers: count(h)
  count(body)
  proc scan(stmts: seq[Stmt], ahead: HashSet[string]) =
    ## `ahead`: the labels a goto in these statements can reach by jumping forward and outward.
    var later = initCountTable[string]()       # the labels of this block not passed yet
    for s in stmts:
      if s.kind == stLabel: later.inc s.labelName
    for s in stmts:
      var reach = ahead
      for name, n in later:
        if n > 0: reach.incl name
      case s.kind
      of stLabel: later.inc(s.labelName, -1)
      of stInstr:
        if s.ik == ikGoto and s.a notin noreturn and s.a in reach and occurs[s.a] == 1:
          found.incl cast[int](s)
      of stIf:
        scan(s.thenBody, reach)
        scan(s.elseBody, reach)
      of stLoop: scan(s.loopBody, reach)
      of stSwitch:
        for c in s.cases: scan(c, reach)
      of stTry:
        scan(s.tryBody, reach)
        for h in s.handlers: scan(h, reach)
  scan(body, initHashSet[string]())
  result.gotos = found

proc jumpsIn(body: seq[Stmt]): tuple[gotos, computed: bool] =
  ## Does the body hold a `goto`, and one whose target is not known?
  for s in body:
    var parts: seq[seq[Stmt]]
    case s.kind
    of stLabel: discard
    of stInstr:
      if s.ik == ikGoto: result.gotos = true
      elif s.ik == ikUnsupportedGoto: result = (true, true)
    of stIf: parts = @[s.thenBody, s.elseBody]
    of stLoop: parts = @[s.loopBody]
    of stSwitch: parts = s.cases
    of stTry: parts = @[s.tryBody] & s.handlers
    for p in parts:
      let inner = jumpsIn(p)
      result.gotos = result.gotos or inner.gotos
      result.computed = result.computed or inner.computed

proc containsLanding(body: seq[Stmt], id: int): bool
proc containsLanding(s: Stmt, id: int): bool =
  ## Is landing site `id` this statement, or inside it?
  case s.kind
  of stIf: s.landingId == id or containsLanding(s.thenBody, id) or containsLanding(s.elseBody, id)
  of stSwitch:
    if s.switchLandingId == id: return true
    for c in s.cases:
      if containsLanding(c, id): return true
    false
  of stLoop: containsLanding(s.loopBody, id)
  else: false        # never inside a `try`: the front-end refuses a setjmp there
proc containsLanding(body: seq[Stmt], id: int): bool =
  for s in body:
    if containsLanding(s, id): return true
  false

proc runLoopHeader(a: var Analyzer, s: Stmt, diverged: bool, st: var StateMap,
                   nst: var NullState): bool =
  ## The loop's own statements — a `for`'s increment, the effects of the condition — after the
  ## part of the body before them has been analysed (`diverged`: no path reached its end). A
  ## `continue` jumps to these statements, not past them, so they run on each such path too:
  ## the states the `continue`s deposited are joined, taken through the statements, and
  ## deposited again as what reaches the head. Without this a release in the increment was
  ## never applied on a `continue` path, and a double free there went unreported. Returns true
  ## when no path reaches the end of the iteration by falling through.
  let header = s.loopBody[s.headerAt .. ^1]
  let conts = a.continueStates
  a.continueStates = @[]
  var after: seq[PathState]
  let mark = a.diags.len
  if conts.len > 0:
    let here = a.currentPath(st, nst)
    var cs: StateMap
    var cn: NullState
    a.enterJoin(conts, cs, cn)
    if not a.analyzeBody(header, cs, cn): after.add a.currentPath(cs, cn)
    a.enterJoin(@[here], st, nst)
  let viaContinue = a.diags.len
  result = diverged or a.analyzeBody(header, st, nst)
  # a finding both walks of the statements drew is one finding
  var i = viaContinue
  while i < a.diags.len:
    var twice = false
    for k in mark ..< viaContinue:
      if a.diags[k].line == a.diags[i].line and a.diags[k].code == a.diags[i].code:
        twice = true
        break
    if twice: a.diags.delete i else: inc i
  # a `continue` inside the statements themselves cannot occur; what they deposited is kept
  a.continueStates.add after

proc analyzeIteration(a: var Analyzer, s: Stmt, st: var StateMap, nst: var NullState): bool =
  ## One iteration of the loop `s` from the head state. Returns true when no path reaches the
  ## end of the iteration by falling through (as analyzeBody does).
  if not s.doWhile:
    for p in s.whileNull:                        # the test let the body run, so they are null
      a.dischargeNull(p.key, st)
      nst[p.key] = nkNull
  if s.headerAt < 0 or s.headerAt >= s.loopBody.len:
    result = a.analyzeBody(s.loopBody, st, nst)      # no statements of the loop's own
  else:
    let diverged = a.analyzeBody(s.loopBody[0 ..< s.headerAt], st, nst)
    result = a.runLoopHeader(s, diverged, st, nst)
  if not result: a.leakOrphans(st)

proc analyzeFrom(a: var Analyzer, body: seq[Stmt], id: int, st: var StateMap,
                 nst: var NullState): bool =
  ## Analyse `body` as a longjmp back to landing site `id` runs it: from the site's landing part,
  ## through the rest of every statement around the site — the remaining cases of nothing (a
  ## case group ends the switch), the remaining iterations of a loop — and on to the end of
  ## `body`. The statements before the site do not run. Returns true when no path reaches the
  ## end of `body` (as analyzeBody does).
  var i = 0
  while i < body.len and not containsLanding(body[i], id): inc i
  if i == body.len: return true
  let s = body[i]
  var gone = false
  case s.kind
  of stIf:
    if s.landingId == id:
      gone = a.analyzeBody((if s.landingThen: s.thenBody else: s.elseBody), st, nst)
    else:
      gone = a.analyzeFrom((if containsLanding(s.thenBody, id): s.thenBody else: s.elseBody),
                           id, st, nst)
  of stSwitch:
    if s.switchLandingId == id:
      gone = a.analyzeBody(@[landingPart(s, s.caseLanding, s.landingNoMatch)], st, nst)
    else:
      # inside one case group: its end, and every `break` in it, leave the switch
      var k = s.cases.high
      while k >= 0 and not containsLanding(s.cases[k], id): dec k
      let savedBreak = a.breakStates
      a.breakStates = @[]
      var exits: seq[PathState]
      if not a.analyzeFrom(s.cases[k], id, st, nst): exits.add settled(a.currentPath(st, nst))
      for bs in a.breakStates: exits.add settled(bs)
      a.breakStates = savedBreak
      if exits.len == 0: gone = true
      else: a.enterJoin(exits, st, nst)
  of stLoop:
    # the rest of this iteration, then the loop as usual from its head: the end of the body
    # and every `continue` are its back edges, every `break` an exit
    let savedBreak = a.breakStates
    let savedCont = a.continueStates
    a.breakStates = @[]
    a.continueStates = @[]
    var heads, exits: seq[PathState]
    var d: bool
    if s.headerAt > 0 and s.headerAt < s.loopBody.len and
       containsLanding(s.loopBody[0 ..< s.headerAt], id):
      # the loop's own statements run after the rest of the body, on `continue` paths too
      let bodyGone = a.analyzeFrom(s.loopBody[0 ..< s.headerAt], id, st, nst)
      d = a.runLoopHeader(s, bodyGone, st, nst)
    else:
      d = a.analyzeFrom(s.loopBody, id, st, nst)
    let endPath = (if d: @[] else: @[settled(a.currentPath(st, nst))])
    var conts: seq[PathState]
    for cs in a.continueStates: conts.add settled(cs)
    for bs in a.breakStates: exits.add settled(bs)
    a.breakStates = savedBreak
    a.continueStates = savedCont
    heads = endPath & conts
    if s.noBackEdge:
      exits.add heads                     # `do { … } while (0)`: no second iteration
    else:
      if s.doWhile:
        # tested at the bottom: the end of this iteration may already be the exit (as the
        # loop's own analysis takes it), and so may a `continue` when the test can be false
        exits.add endPath
        if s.contExits: exits.add conts
      if heads.len > 0:
        var hs: StateMap
        var hn: NullState
        a.enterJoin(heads, hs, hn)
        if not a.analyzeBody(@[s], hs, hn): exits.add a.currentPath(hs, hn)
    if exits.len == 0: gone = true
    else: a.enterJoin(exits, st, nst)
  else:
    gone = true
  if gone: return true
  a.analyzeBody(body[i + 1 .. ^1], st, nst)

proc analyzeLandings(a: var Analyzer, fn: Func) =
  ## The paths a longjmp takes back into this function. A landing site is an `if` or a
  ## `switch` on a setjmp, anywhere in the body; every call that may jump to it deposited its
  ## path state while the body was analysed. From the join of those states the code the jump
  ## returns into runs, then everything after it, exactly as on a first pass: a leak, a double
  ## free or a use after free on any of those paths is reported like any other. Calls on these
  ## paths may jump back again — to the same site or another — so the entries are iterated
  ## together to a fixpoint (silent dry runs, then one reporting pass), as a loop head is.
  var ids: seq[int]
  for id in a.landingDeposits.keys: ids.add id
  if ids.len == 0: return
  ids.sort()
  var deps = a.landingDeposits
  let post = a.captureWorld()
  proc run(a: var Analyzer, fn: Func, id: int, paths: seq[PathState]) =
    a.restoreWorld(post)
    var st: StateMap
    var nst: NullState
    a.enterJoin(paths, st, nst)
    # what changed between this site's setjmp and the jump is indeterminate from here
    let prefix = jmpChangedPrefix & $id & ":"
    var changed: seq[string]
    for k in nst.keys:
      if k.startsWith(prefix): changed.add k[prefix.len .. ^1]
    for v in changed:
      nst[jmpIndetPrefix & v] = nkMaybe
      a.clobberLine[v] = a.landingLines.getOrDefault(id)
    a.landingDeposits = initTable[int, seq[PathState]]()
    if not a.analyzeFrom(fn.body, id, st, nst): a.scanLeaks(st)
  const cap = 16
  var converged = false
  for _ in 0 ..< cap:
    var grown = false
    var k = 0
    while k < ids.len:
      let id = ids[k]
      inc k
      let savedSilent = a.silent
      a.silent = true
      a.run(fn, id, deps[id])
      a.silent = savedSilent
      for nid, more in a.landingDeposits:
        if nid notin deps:
          deps[nid] = @[]
          ids.add nid
        for d in more:
          if d notin deps[nid]:
            deps[nid].add d
            grown = true
    if not grown:
      converged = true
      break
  if not converged and a.curCovered:
    a.addDiag(fn.line, "LOOP_FIXPOINT_LIMIT", "the paths a longjmp takes back into this " &
      "function's setjmp did not converge within " & $cap & " iterations, so the findings on " &
      "them are incomplete. Hold fewer resources across the calls that may jump back.")
  for id in ids:
    a.run(fn, id, deps[id])
  a.landingDeposits = initTable[int, seq[PathState]]()

proc analyzeFunc(a: var Analyzer, fn: Func, covered: bool) =
  ## Analyze one function with its own fresh origin/null/flow state, then scan
  ## for leaks. Per-function isolation matters now that `return` divergence and
  ## signature contracts are per-function concerns. `covered` = is this function
  ## under `@koichiro` discipline: if not, its findings are dropped (uncovered code is
  ## neutral — never RED), so adoption is gradual and never a wall of red.
  a.curCovered = covered
  a.curNothrow = fn.nothrow
  a.curReturned = initHashSet[string]()
  a.curReleases = initHashSet[string]()
  (a.gotoMode, a.modelledGotos) = modelledGotos(fn.body, a.prog.noreturnLabels)
  a.pendingLabels = initTable[string, seq[PathState]]()
  a.tryFrames = @[]
  a.movedHandles = initTable[string, int]()
  a.breakStates = @[]
  a.continueStates = @[]
  # the cleanup funnel (`@goto_finally`): owning exits before it are FINALLY_BYPASSED.
  a.hasFinally = false
  a.passedFinally = false
  a.finallyName = ""
  for s in fn.body:
    if s.kind == stLabel and s.labelName in a.prog.finallyLabels:
      a.hasFinally = true
      if a.finallyName.len == 0: a.finallyName = s.labelName
  let diagMark = a.diags.len
  # THE RULE OF THREE, and self-assignment safety. Both are facts the front-end established
  # about this function — a copy of an `@raii` class that has no copy operation of its own, and
  # an `operator=` that releases before it reads its source. Emitted after `diagMark` so the
  # ordinary coverage gate and `@unsafe` apply to them exactly as to every other finding.
  for g in fn.copyGaps:
    if g.what == "SELF":
      a.addDiag(g.line, "SELF_ASSIGN_UNSAFE",
        "this assigns a '" & g.cls & "' to itself, and '" & g.cls & "::operator=' releases a " &
        "member before it reads its source — so this assignment reads memory it just freed. " &
        "Guard the operator (`if (&other != this)`), or build the new value before releasing " &
        "the old one.")
    elif g.what.startsWith("NO_DESTRUCTOR"):
      let field = g.what.split(' ', 1)[1]
      a.addDiag(g.line, "LEAK",
        "'" & g.cls & "' is declared @raii and " &
        (if g.what.startsWith("NO_DESTRUCTOR_INIT "): "its default member initializer allocates into '"
         else: "this constructor allocates into '") & field &
        "', but the class declares no destructor of its own (none, or `= default`) — the one " &
        "the compiler generates releases nothing, so every instance leaks it. Write a " &
        "destructor that releases '" & field & "'.")
    elif g.what.startsWith("CTOR_ELSEWHERE "):
      a.addDiag(g.line, "RAII_CONSTRUCTOR_ELSEWHERE",
        "this destructor of the @raii class '" & g.cls & "' cannot be checked here: its " &
        "constructor " & g.what["CTOR_ELSEWHERE ".len .. ^1] & " is defined in another file, so " &
        "what the destructor has to release is not known in this one. Define the constructors " &
        "and the destructor in the same file.")
    else:
      a.addDiag(g.line, "MISSING_COPY_CONTROL",
        "this copies '" & g.cls & "', which owns a resource its destructor releases and declares " &
        "no " & g.what & " — the compiler-generated one copies the pointer, so both objects " &
        "release the same memory (double free). Write a " & g.what & " that copies the resource, " &
        "or declare it `= delete` if instances must not be copied.")
  if fn.selfAssignCls.len > 0:
    a.addDiag(fn.line, "SELF_ASSIGN_UNSAFE",
      "'" & fn.selfAssignCls & "::operator=' releases a member and then reads the source " &
      "object — on `x = x` the source IS this object, so that read is of memory just freed. " &
      "Guard the assignment (`if (&other != this)`), or build the new value before releasing " &
      "the old one (copy-and-swap).")
  a.varOrigin = initTable[string, int]()
  a.interiorVar = initTable[string, bool]()
  a.interiorOff = initTable[string, int]()
  a.localAddrVars = initHashSet[string]()
  a.originRes = initTable[int, string]()
  a.originDecl = initTable[int, int]()
  a.originDisp = initTable[int, string]()
  a.fieldBase = initTable[int, string]()
  a.baseEscaped = initHashSet[string]()
  a.contractOrigins = initHashSet[int]()
  a.borrowedOrigins = initHashSet[int]()
  a.leakedOrigins = initHashSet[int]()
  a.throwReported = initHashSet[int]()
  a.longjmpReported = initHashSet[int]()
  a.skippedReported = initHashSet[string]()
  a.arenaObjects = initHashSet[int]()
  a.raiiOrigins = initHashSet[int]()
  a.arenaOf = initTable[int, int]()
  a.fieldOrigins = initHashSet[int]()
  a.undeclaredParams = initHashSet[int]()
  a.adoptedOrigins = initHashSet[int]()
  a.predFacts = initTable[string, tuple[exact: bool, val: int]]()
  a.maybeFreedBy = initTable[int, tuple[callee: string, line: int]]()
  a.nulledByRelease = initHashSet[string]()
  a.unknownOrigin = initHashSet[string]()
  a.ambiguousHandles = initHashSet[string]()
  a.removedHandles = initHashSet[string]()
  a.listOrigins = initHashSet[int]()
  a.listReleased = initHashSet[int]()
  a.conflatedOrigins = initHashSet[int]()
  a.leftover = initTable[int, int]()
  a.originLink = initTable[int, string]()
  a.nextOrigin = 0
  var st: StateMap = initTable[int, set[AllocState]]()
  var nst: NullState = initTable[string, NullKind]()
  a.landingDeposits = initTable[int, seq[PathState]]()
  a.landingLines = initTable[int, int]()
  a.clobberLine = initTable[string, int]()
  a.clobberReported = initHashSet[string]()
  collectLandingLines(fn.body, a.landingLines)
  let diverged = a.analyzeBody(fn.body, st, nst)
  # The fall-through end is one more exit: scan it for abandoned obligations.
  # But if every path already returned (diverged), each return was scanned at
  # its own point and the post-divergence `st` is stale — skip it to avoid a
  # spurious leak for an obligation that was actually freed on all return paths.
  if not diverged:
    a.scanLeaks(st)
  a.analyzeLandings(fn)
  # Uncovered (not under `@koichiro`) code is neutral — drop everything this function
  # produced so it never shows RED. Its declared contracts are still usable by
  # covered callers (they live in the front-end, not here); only its body findings
  # are suppressed, and it is surfaced separately as a coverage gap (Phase 2).
  if not covered:
    # ...unless a `@koichiro` marker adopted a BLOCK of it: keep exactly the findings inside that
    # block's line range. Adoption at the granularity a large function is actually cleaned up
    # in — the rest of the function stays neutral, and the function does not count as adopted.
    var kept: seq[Diag]
    for i in diagMark ..< a.diags.len:
      for b in a.prog.coveredBlocks:
        if b.file == fn.file and a.diags[i].line >= b.first and a.diags[i].line <= b.last:
          kept.add a.diags[i]
          break
    a.diags.setLen(diagMark)
    for d in kept: a.diags.add d

proc memRelevant(fn: Func): bool =
  ## Does this function touch memory ownership — allocate, free, move, hold an
  ## ownership-contracted param, or pass a pointer to a callee? The coverage
  ## denominator. (A pure leaf reader that owns/transfers nothing is excluded.)
  proc scan(stmts: seq[Stmt]): bool =
    for s in stmts:
      case s.kind
      of stInstr:
        if s.ik in {ikAlloc, ikFieldAlloc, ikArenaAlloc, ikRaiiAlloc, ikRaiiMove, ikRealloc, ikFree, ikMove,
                    ikObligation, ikBorrow, ikEscapeCall, ikEscapeCallFrees,
                    ikUnaccountedFree}:
          return true
      of stIf:
        if scan(s.thenBody) or scan(s.elseBody): return true
      of stLoop:
        if scan(s.loopBody): return true
      of stSwitch:
        for c in s.cases:
          if scan(c): return true
      of stTry:
        if scan(s.tryBody): return true
        for h in s.handlers:
          if scan(h): return true
      of stLabel: discard
    false
  scan(fn.body)

const
  # What each opt-in check looks at. A function holding none of these has nothing for the
  # check to decide.
  axisSubject: array[axBounds .. axRefs, set[InstrKind]] = [
    axBounds: {ikIndex, ikArgRelCheck, ikArgLowCheck, ikMaintainsCheck, ikInvariantWrite,
               ikEstablishCheck, ikLowInvariantCheck},
    axLocks: {ikLockAcquire, ikLockRelease, ikGuardedAccess, ikGuardedEscape,
              ikSharedUndeclared, ikSetOnceAccess, ikConfinedUse, ikConfinedShared,
              ikUnsharedCall, ikLockUnknown, ikLentUse, ikThreadStart, ikPtrUse, ikRequiredLockCall, ikIndirectCall, ikFnAssign},
    axInit: {ikInitRead},
    axUnions: {ikVariantAccess},
    axRefs: {ikRefDerive, ikRefUse, ikRefInvalidate}]
  # Instructions the ownership check decides nothing on: plain control flow, and what belongs
  # to another check alone. Everything else counts as its subject, so an instruction missing
  # from this list makes a function "checked" or "not checked", never wrongly "nothing to
  # check".
  notOwnershipSubject = {ikReturn, ikBreak, ikContinue, ikGoto,
    ikValidate, ikTaint, ikScalarStep, ikLowBound, ikValueCopy, ikInitWrite, ikInitRead,
    ikIndex, ikArgRelCheck, ikArgLowCheck, ikMaintainsCheck, ikInvariantWrite,
    ikEstablishCheck, ikLowInvariantCheck, ikLockAcquire, ikLockRelease, ikGuardedAccess,
    ikGuardedEscape, ikSharedUndeclared, ikSetOnceAccess, ikLockRebind, ikUnsharedStart,
    ikUnsharedEnd, ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall,
    ikLockUnknown, ikThreadStart, ikThreadJoin, ikLentUse, ikLentRound,
    ikPtrLoad, ikPtrUse, ikPtrTaken, ikRequiredLockCall, ikVariantAccess, ikRefDerive, ikRefUse,
    ikRefInvalidate}

proc holdsSubject(fn: Func, ax: Axis): bool =
  ## Does `fn` hold anything the check `ax` looks at?
  proc scan(stmts: seq[Stmt]): bool =
    for s in stmts:
      case s.kind
      of stInstr:
        if ax == axOwnership:
          # (a returned value another check answers for, `off` 3, is not its subject either)
          if s.ik notin notOwnershipSubject and not (s.ik == ikOwnedReturn and s.off == 3):
            return true
        elif s.ik in axisSubject[ax]: return true
      of stIf:
        if scan(s.thenBody) or scan(s.elseBody): return true
      of stLoop:
        if scan(s.loopBody): return true
      of stSwitch:
        for c in s.cases:
          if scan(c): return true
      of stTry:
        if scan(s.tryBody): return true
        for h in s.handlers:
          if scan(h): return true
      of stLabel: discard
    false
  scan(fn.body)

proc countAxes(fn: Func, ran: set[Axis], described: bool,
               axes: var array[Axis, AxisCount], settled: var int) =
  ## Enter `fn` into the per-check counts, given the checks that ran on it. An interchange
  ## description says which checks it carries the facts of. For the others a described function
  ## cannot be shown to hold nothing: it counts as not checked.
  var left = false
  for ax in Axis:
    if described and ax != axOwnership and ax notin ran:
      inc axes[ax].unchecked
      left = true
    elif not holdsSubject(fn, ax): inc axes[ax].nothing
    elif ax in ran: inc axes[ax].checked
    else:
      inc axes[ax].unchecked
      left = true
  if not left: inc settled

proc funcKey*(fn: Func): string =
  ## What a function is known by when several files are merged: its symbol, or its name where the
  ## front end gives none. A `static` one is invisible outside its TU, so it is keyed per file and
  ## can never be confused with a same-named static elsewhere.
  let id = (if fn.symbol.len > 0: fn.symbol else: fn.name)
  if fn.isStatic and fn.file.len > 0: fn.file & "::" & id else: id

type
  CallNode = object
    shown: string            ## its name, with the finding that keeps it from being GREEN
    status: FuncStatus
    calls: seq[tuple[key, shown: string, kind: CallKind]]  ## `key` "" where nothing analysed is
                             ## the function called
  CallGraph = object
    nodes: Table[string, CallNode]

proc callGraph(units: seq[ProjectUnit]): CallGraph =
  ## The calls between the functions of `units`. A call names its function by symbol; the name
  ## alone decides only where one of the two sides has no symbol (a description written without
  ## them), and there only when a single function has it. A function reached through one file (a
  ## template instance, a function of an included file) is known to that file's calls only.
  var byName = initTable[string, seq[string]]()       # name, or file::name -> keys
  proc within(unit: int, symbol: string): string = "#" & $unit & "#" & symbol
  proc known(g: var CallGraph, key: string, fn: Func, status: FuncStatus, shown: string) =
    g.nodes[key] = CallNode(shown: shown, status: status)
  for i, u in units:
    for fn in u.funcs:
      let key = funcKey(fn)
      result.known(key, fn, u.status.getOrDefault(key), fn.name)
      let name = (if fn.isStatic and fn.file.len > 0: fn.file & "::" & fn.name else: fn.name)
      if key notin byName.getOrDefault(name): byName.mgetOrPut(name, @[]).add key
    for (fn, status, finding) in u.reached:
      result.known(within(i, fn.symbol), fn, status,
                   fn.name & (if finding.len > 0: " (" & finding & ")" else: ""))
  proc resolve(g: CallGraph, unit: int, caller: Func, e: CallEdge): string =
    if e.unsettled: return ""
    if e.symbol.len > 0:
      for key in [within(unit, e.symbol), caller.file & "::" & e.symbol, e.symbol]:
        if key in g.nodes: return key
    for name in [caller.file & "::" & e.callee, e.callee]:
      var keys = byName.getOrDefault(name)
      if e.symbol.len > 0:                          # a function with another symbol is another one
        keys.keepItIf(it == name)
      if keys.len == 1: return keys[0]
      if keys.len > 1: return ""
    ""
  proc connect(g: var CallGraph, unit: int, key: string, fn: Func) =
    for e in fn.calls:
      if e.kind == ckKnown: continue                # a libc operation: a leaf of the flow
      let callee = g.resolve(unit, fn, e)
      let name = (if callee.len > 0: g.nodes[callee].shown
                  elif e.callee.len > 0: e.callee
                  else: "call whose function is not known (line " & $e.line & ")")
      g.nodes[key].calls.add (callee, name, e.kind)
  for i, u in units:
    for fn in u.funcs: result.connect(i, funcKey(fn), fn)
    for (fn, _, _) in u.reached: result.connect(i, within(i, fn.symbol), fn)

proc covered(g: CallGraph, key: string): bool =
  let st = g.nodes.getOrDefault(key).status
  st.adopted and st.green and not st.vouched

proc flowCoverage(units: seq[ProjectUnit], cov: var CoverageStats) =
  ## Per-flow / trusted-frontier coverage.
  ## A GREEN function is *verified* when its whole **contracted**-call dependency
  ## closure is itself covered (adopted + GREEN) — no trusted residue. A contracted
  ## callee that is not covered is the **trusted frontier**: GREEN here rests on a
  ## body koichiro never verified (the honest "your GREEN depends on unverified X").
  ## Uncontracted edges are not trust — they are RED at the caller (UNCONTRACTED_
  ## ESCAPE), so a GREEN function has none and the closure walks contracted edges only.
  let g = callGraph(units)
  var frontier = initHashSet[string]()
  for u in units:
    for fn in u.funcs:
      let root = funcKey(fn)
      let st = g.nodes[root].status
      if not (st.adopted and st.green) or not memRelevant(fn): continue  # GREEN roots only
      var seen = [root].toHashSet
      var stack = @[root]
      var clean = not st.vouched     # its own `@unsafe` is residue before any callee is walked
      while stack.len > 0:
        for e in g.nodes[stack.pop()].calls:
          if e.kind != ckContracted: continue
          if e.key.len > 0 and g.covered(e.key):            # verified link — recurse in
            if not seen.containsOrIncl(e.key): stack.add e.key
          else:
            clean = false                                    # rests on something unverified
            if e.key.len == 0 or not g.nodes[e.key].status.adopted:
              # report the bare name: what the reader must cover / annotate next
              let at = e.shown.rfind("::")
              frontier.incl (if at >= 0: e.shown[at + 2 .. ^1] else: e.shown)
            # (an adopted-but-RED callee is the RED axis, not trust residue: skip it here)
      if clean:
        inc cov.verified
        cov.verifiedFuncs.incl root
  for x in frontier: cov.trustedFrontier.add x
  cov.trustedFrontier.sort()

  # --- per-flow view: entry points + their blockers --------------------
  for u in units:
    for entry in u.entries:
      # every ownership edge from the entry; what is not covered blocks it
      var blockers = initHashSet[string]()
      var seen = [entry].toHashSet
      var stack = @[entry]
      while stack.len > 0:
        for e in g.nodes[stack.pop()].calls:
          if e.kind != ckUncontracted and e.key.len > 0 and g.covered(e.key):
            if not seen.containsOrIncl(e.key): stack.add e.key
          else: blockers.incl e.shown
      var bl: seq[string]
      for b in blockers: bl.add b
      cov.flows.add FlowInfo(entry: g.nodes[entry].shown,
                             verified: g.covered(entry) and bl.len == 0, blockers: sorted(bl))
  cov.flows.sort(proc (x, y: FlowInfo): int = cmp(x.entry, y.entry))

proc entryPoints(unit: ProjectUnit): seq[string] =
  ## An entry point is an adopted, memory-relevant function that no *other* adopted function of
  ## the file calls (the root of an ownership flow — the WebAPI handler image).
  let g = callGraph(@[unit])
  var called = initHashSet[string]()
  for key, node in g.nodes:
    if not node.status.adopted: continue
    for e in node.calls:
      if e.key.len > 0: called.incl e.key
  for fn in unit.funcs:
    let key = funcKey(fn)
    if g.nodes[key].status.adopted and memRelevant(fn) and key notin called: result.add key

type SpBound = object
  ## SPATIAL: what a validated scalar value is known to satisfy on a path. Either a
  ## CONSTANT strict upper bound (`value < constB`) or a SYMBOLIC bound naming an
  ## identifier (`value < symKey + symOff`). A symbolic bound covers a buffer allocated
  ## `malloc(sym)` by identity match — no range arithmetic. `symOff` folds strictness and
  ## any `±k`: `i < n` is symOff 0, `i <= n` is symOff 1, `pos + 4 <= len` is symOff -3.
  hasConst: bool
  constB: int       ## value < constB (when hasConst and symKey == "")
  symKey: string    ## value < symKey + symOff; "" = no symbolic bound
  symDisp: string   ## display name of the bound identifier (for diagnostics)
  symOff: int       ## the offset added to the symbol in the normalised bound
  # OVERFLOW-SAFETY: a guard whose arithmetic can wrap is credited in ℤ but not under
  # wraparound. These carry that hazard from the guard (frontend BoundEffect) to the sink,
  # which drops the accesses the wrap actually exposes. See analyzeSpatial's ikIndex handler.
  wrapVar: bool     ## guard was `var + gk <REL> lim`: `var + gk` can overflow, so the bound is
                    ## unsound. Unsigned var: sound only for an access at exactly `gk` (`j < gk`
                    ## is OOB). Signed var (wrapVarStrict): no safe access offset.
  wrapGuardOff: int ## `gk` — the positive variable-side offset (when wrapVar)
  wrapVarStrict: bool ## the var was SIGNED (option B): `var + gk` wraps to INT_MIN, a large
                    ## negative that passes `< lim` yet is OOB — the sink drops EVERY access
                    ## (including `j == gk`), not just `j < gk`
  wrapLimNeed: int  ## guard was `var <REL> sym - k` (unsigned sym): `sym - k` underflows when
                    ## `sym < k`; the sink requires the companion lower bound `sym >= this`

proc analyzeSpatial(fn: Func): seq[Diag] =
  ## The bounds axis (validation-coverage). A scalar value reaching an index sink
  ## (ikIndex — an untrusted parameter used as an array subscript) must be VALIDATED
  ## on the path: a runtime bound check present (an if-guard `x < N`, a loop condition,
  ## `% n`, a mask, or a marked validator). koichiro only confirms a check EXISTS — it
  ## never proves one unnecessary in order to remove it: what it establishes is that the
  ## check physically exists on the path and can be traced. Default-red: an unvalidated value at a sink is
  ## UNVALIDATED_INDEX. Validated-state flows per branch (a guard validates only its
  ## branch) and is intersected at joins (validated-after only if validated on every path).
  ## The validated-state maps a scalar's key to a STRICT UPPER BOUND it is known to
  ## satisfy on the path (it holds `value < bound`). Absent = no bound (unvalidated).
  ## At a sink the bound must be APPROPRIATE for the buffer — it must actually cover
  ## the buffer's size, not merely be present: an index into `buf[N]` needs `bound <= N`
  ## (so `value < N`), a length into `buf[N]` needs `bound <= N+1` (so `value <= N`). A
  ## present-but-too-loose check (e.g. `if (len < 1000)` for a 64-byte buffer) is RED.
  var diags: seq[Diag]
  # INVARIANT (slice 5): protected field key -> the size it is bounded by + the relation
  # as a strict-bound offset (`field < sizeKey + symOff`). The index sink CHAINS through
  # this: a value bounded by a protected field is, transitively, bounded by that field's
  # size. Trusted because slices 2-4 force every write to the field to be guarded (or RED).
  var invByField = initTable[string, tuple[sizeKey, sizeDisp: string, symOff: int]]()
  for inv in fn.invariants:
    invByField[inv.fieldKey] = (inv.sizeKey, inv.sizeDisp, inv.symOff)
  # INVARIANT (C2): the declared LOWER bound of a protected field (`toksuper >= -1`),
  # available at every sink (function-wide, like the upper invariant). It discharges the
  # signed-index lower-bound requirement once a `!= c` / `>= 0` guard lifts it on the path.
  var lowInvByField = initTable[string, int]()
  for lo in fn.lowInvariants:
    lowInvByField[lo.fieldKey] = lo.lowConst
  proc diverges(stmts: seq[Stmt]): bool =
    # does `stmts` end by leaving: a `return`, or a `break` / `continue` / `goto`, whose state is
    # joined where it goes (breakFrames / contFrames / labelIn) rather than after `stmts`
    stmts.len > 0 and stmts[^1].kind == stInstr and stmts[^1].ik in {ikReturn, ikBreak, ikContinue,
                                                                                ikGoto}
  proc joinValid(x, y: Table[string, SpBound]): Table[string, SpBound] =
    ## The bounds that hold where two paths meet: a bound only if on BOTH paths and COMPATIBLE,
    ## and then the weaker one.
    for k, v in x:
      if k notin y: continue
      let w = y[k]
      if v.symKey.len > 0 and v.symKey == w.symKey:
        result[k] = SpBound(symKey: v.symKey, symDisp: v.symDisp,
                            symOff: max(v.symOff, w.symOff),    # weaker bound holds
                            # wrap hazards survive the join: keep the STRICTER of each
                            # (larger gk / larger companion need refuses more; signed-strict
                            # wins) so a merged bound never loses a wrap constraint one
                            # branch carried.
                            wrapVar: v.wrapVar or w.wrapVar,
                            wrapGuardOff: max(v.wrapGuardOff, w.wrapGuardOff),
                            wrapVarStrict: v.wrapVarStrict or w.wrapVarStrict,
                            wrapLimNeed: max(v.wrapLimNeed, w.wrapLimNeed))
      elif v.symKey.len == 0 and w.symKey.len == 0 and v.hasConst and w.hasConst:
        result[k] = SpBound(hasConst: true, constB: max(v.constB, w.constB),
                            wrapVar: v.wrapVar or w.wrapVar,
                            wrapGuardOff: max(v.wrapGuardOff, w.wrapGuardOff),
                            wrapVarStrict: v.wrapVarStrict or w.wrapVarStrict)
      # else: incompatible bounds (const vs symbolic, or different symbols) -> drop
  proc joinLow(x, y: Table[string, int]): Table[string, int] =
    ## A lower bound holds where two paths meet only if on BOTH; the weaker (smaller) one.
    for k, v in x:
      if k in y: result[k] = min(v, y[k])
  # The states a `break` / `continue` leaves with, collected for the innermost loop or switch
  # (`break`) and the innermost loop (`continue`): they join the state after it / at its head.
  var breakFrames: seq[seq[tuple[v: Table[string, SpBound], l: Table[string, int]]]]
  var contFrames: seq[seq[tuple[v: Table[string, SpBound], l: Table[string, int]]]]
  # What holds at every `goto` to a label, joined. A jump back is met again in the next round.
  var labelIn: Table[string, tuple[v: Table[string, SpBound], l: Table[string, int]]]
  let jumps = jumpsIn(fn.body)
  # `low[key]` = a known LOWER bound on a scalar (`value >= low[key]`). Tracked in parallel
  # with the upper-bound `valid` table so a signed index can be shown to be `>= 0` (the
  # access reads `i + k`, needing `i + k >= 0`). An unsigned index gets `>= 0` from its type
  # at the sink and needs no entry here.
  proc walk(stmts: seq[Stmt], valid: var Table[string, SpBound], low: var Table[string, int]) =
    var gone = false                               # the statement before does not run on into this one
    for s in stmts:
      if s.kind == stLabel:
        if jumps.computed: valid.clear(); low.clear()
        elif s.labelName in labelIn:
          let at = labelIn[s.labelName]
          valid = (if gone: at.v else: joinValid(valid, at.v))
          low = (if gone: at.l else: joinLow(low, at.l))
        gone = false
        continue
      if s.kind == stInstr and s.ik in {ikReturn, ikBreak, ikContinue, ikGoto}: gone = true
      case s.kind
      of stInstr:
        case s.ik
        of ikGoto:
          if s.a in labelIn:
            labelIn[s.a] = (joinValid(labelIn[s.a].v, valid), joinLow(labelIn[s.a].l, low))
          else: labelIn[s.a] = (valid, low)
        of ikValidate:
          if s.bKey.len > 0:                                     # symbolic: value < sym + off
            valid[s.keyA] = SpBound(symKey: s.bKey, symDisp: s.b, symOff: s.off)
          else:                                                  # constant: value < off
            valid[s.keyA] = SpBound(hasConst: true, constB: s.off)
        of ikLowBound:                                           # value >= off (tighter wins)
          low[s.keyA] = max(low.getOrDefault(s.keyA, low(int)), s.off)
        of ikTaint: valid.del s.keyA; low.del s.keyA             # untrusted: both bounds lost
        of ikArgRelCheck:
          # prove  x + xo < y + yo + base  (base 1 for `<=`)
          let base = s.off3 and 1
          let yUnsigned = (s.off3 and 2) == 2
          let xo = s.off
          let yo = s.off2
          var ok = false
          if s.a == "@opaque": ok = false
          elif s.aKey.len == 0 and s.bKey.len == 0: ok = xo < yo + base
          elif s.aKey.len == 0:
            # constant vs variable: needs a lower bound on the variable
            var yl = max(low.getOrDefault(s.bKey, low(int)), lowInvByField.getOrDefault(s.bKey, low(int)))
            if yUnsigned and yo >= 0: yl = max(yl, 0)
            ok = yl != low(int) and xo < yl + yo + base
          elif s.aKey == s.bKey: ok = xo < yo + base
          else:
            # the bound(s) known for x: on the path, and x's own declared invariant
            var starts: seq[tuple[key: string, off: int, isConst: bool]]
            if s.aKey in valid:
              let b = valid[s.aKey]
              if not b.wrapVar and b.wrapLimNeed == 0:
                if b.symKey.len > 0: starts.add (b.symKey, b.symOff, false)
                elif b.hasConst: starts.add ("", b.constB, true)
            if s.aKey in invByField:
              starts.add (invByField[s.aKey].sizeKey, invByField[s.aKey].symOff, false)
            for st in starts:
              if st.isConst:                         # x < C: against a constant y only
                if s.bKey.len == 0 and st.off + xo <= yo + base: ok = true
                continue
              if s.bKey.len == 0: continue
              var k = st.key                         # x < k + off: follow k up to y
              var off = st.off
              var seen = initHashSet[string]()
              while k != s.bKey and k notin seen:
                seen.incl k
                if k in invByField:
                  off = off + invByField[k].symOff - 1
                  k = invByField[k].sizeKey
                elif k in valid and valid[k].symKey.len > 0 and not valid[k].wrapVar and
                     valid[k].wrapLimNeed == 0:
                  off = off + valid[k].symOff - 1
                  k = valid[k].symKey
                else: break
              if k == s.bKey and off + xo <= yo + base: ok = true
              if ok: break
          if not ok:
            let parts = s.cKey.split('|')
            diags.add Diag(line: s.line, code: "INVARIANT_NOT_MAINTAINED",
              msg: "'" & parts[0] & "' declares `@invariant(" & parts[^1] & ")`, but this call " &
                   "is not shown to establish it — " &
                   (if s.a == "@opaque": "koichiro cannot read the arguments it passes as a " &
                      "variable plus or minus a constant"
                    else: "nothing on this path relates the arguments it passes") &
                   ". Check the relation before the call, or declare the same invariant here.",
              sev: sevError)
        of ikArgLowCheck:
          var have = low(int)
          if s.cKey notin ["@const", "@opaque"]:
            have = max(low.getOrDefault(s.keyA, low(int)),
                       lowInvByField.getOrDefault(s.keyA, low(int)))
            if s.cKey == "u": have = max(have, 0)
          if have == low(int) or have + s.off2 < s.off:
            let passed = (if s.off2 > 0: s.a & " + " & $s.off2
                          elif s.off2 < 0: s.a & " - " & $(-s.off2) else: s.a)
            diags.add Diag(line: s.line, code: "INVARIANT_NOT_MAINTAINED",
              msg: "'" & s.b & "' declares `@invariant(" & s.bKey & " >= " & $s.off & ")`, but " &
                   "this call passes '" & passed & "', which " &
                   (if s.cKey == "@const": "is below " & $s.off
                    elif s.cKey == "@opaque": "koichiro cannot read as a variable plus or minus a constant"
                    else: "nothing on this path shows is >= " & $s.off) &
                   ". Check the value before the call (if (" & s.a & " >= " & $(s.off - s.off2) &
                   ") …), or declare the same invariant on it.",
              sev: sevError)
        of ikScalarStep:
          # The value moves by a constant; a bound moves with it only where the step cannot
          # wrap. Up: an upper bound (one whose own guard cannot have wrapped) rules a wrap
          # out, and both bounds shift; without one, neither is kept. Down: a lower bound
          # rules it out — any for a signed value, `>= |step|` for an unsigned one — and the
          # upper bound stays (it only got looser); without one, neither is kept.
          let d = s.off
          if d > 0:
            var kept = false
            if s.keyA in valid:
              var b = valid[s.keyA]
              if not b.wrapVar and b.wrapLimNeed == 0:
                if b.symKey.len > 0:
                  b.symOff += d; kept = true
                elif b.hasConst and b.constB <= high(int) - d:
                  b.constB += d; kept = true
                if kept: valid[s.keyA] = b
            if kept:
              if s.keyA in low: low[s.keyA] = low[s.keyA] + d
            else:
              valid.del s.keyA; low.del s.keyA
          elif d < 0:
            let lo = low.getOrDefault(s.keyA, low(int))
            if lo != low(int) and (s.cKey != "u" or lo >= -d):
              low[s.keyA] = lo + d
            else:
              valid.del s.keyA; low.del s.keyA
        of ikValueCopy:
          if s.keyB in valid: valid[s.keyA] = valid[s.keyB] else: valid.del s.keyA
          if s.keyB in low: low[s.keyA] = low[s.keyB] else: low.del s.keyA
        of ikMaintainsCheck:
          # INVARIANT preservation: verify this `@maintains` write keeps `field REL size`.
          # A decrement / no-op (delta <= 0) preserves an upper bound given it held before.
          # An increment by δ needs `field <= size - δ` (`<=`) / `field < size - δ` (`<`)
          # BEFORE the write — established by a guard, recorded in `valid[field]` as a
          # symbolic bound `field < size + symOff`. It implies the precondition iff
          # symOff <= (1 - δ) for `<=`, or symOff <= -δ for `<`. An unverifiable delta
          # (a `set` / non-const compound) is left unchecked in this slice.
          let delta = s.off
          let relLE = s.off2 == 1
          let base = (if relLE: 1 else: 0)            # invariant: field < size + base
          var preserved = true
          if delta != high(int) and delta > 0:
            preserved = false
            if s.keyA in valid:
              let b = valid[s.keyA]
              if b.symKey.len > 0 and b.symKey == s.bKey:
                let need = (if relLE: 1 - delta else: -delta)
                if b.symOff <= need: preserved = true
            if not preserved:
              let relStr = (if relLE: " <= " else: " < ")
              diags.add Diag(line: s.line, code: "INVARIANT_NOT_MAINTAINED",
                msg: "'" & s.a & "' is declared `@maintains(" & s.a & relStr & s.b & ")`, but " &
                     "this write (+" & $delta & ") is not shown to preserve it — nothing on this " &
                     "path bounds '" & s.a & "' below '" & s.b &
                     (if delta > 1: " - " & $delta else: "") & "' first, so it can exceed '" &
                     s.b & "'. Guard it (e.g. if (" & s.a & " >= " & s.b & ") …) before the write.",
                sev: sevError)
          # POST-WRITE bound: an access right after the write uses the field's new bound (the
          # `arr[len-1]` idiom after `len = len - 1`). The invariant gives `field < size + base`;
          # a DECREMENT by k, with the field known `>= k` on the path (no unsigned underflow),
          # tightens it to `field < size + (base + δ)` — so `data[len]` after `len--` is `< cap`.
          if delta != high(int) and s.bKey.len > 0:
            if delta > 0:
              if preserved: valid[s.keyA] = SpBound(symKey: s.bKey, symDisp: s.b, symOff: base)
              else: valid.del s.keyA
            elif delta < 0:
              let lo = low.getOrDefault(s.keyA, low(int))
              if lo != low(int) and lo >= -delta:     # field >= k ⇒ no unsigned underflow
                valid[s.keyA] = SpBound(symKey: s.bKey, symDisp: s.b, symOff: base + delta)
                low[s.keyA] = lo + delta
              else: valid.del s.keyA
            else: valid[s.keyA] = SpBound(symKey: s.bKey, symDisp: s.b, symOff: base)
        of ikEstablishCheck:
          # INVARIANT init/establish (slice 4): a SET `field = rhs` establishes `field REL
          # size` directly from its RHS — the induction BASE CASE. Verify `rhs REL size` by
          # the fixed vocabulary; an unverifiable RHS is INVARIANT_NOT_MAINTAINED (never
          # assumed). This slice only adds RED (the access-side green is slice 5), so a
          # false invariant cannot be established silently.
          let relLE = (s.off2 and 1) == 1
          let sizeUnsigned = (s.off2 and 2) == 2
          let rhsOff = s.off
          var established = false
          if s.cKey == "@mask":
            # rhs is `X & size`: ANDing by the size operand yields a value `<= size`, so it
            # establishes the `<=` invariant (not `<` — the result can equal the mask). This is
            # the power-of-two ring-buffer write `idx = (idx+1) & buffer_mask`.
            established = relLE
          elif s.cKey == "@opaque":
            established = false                       # RHS koichiro cannot read as a linear form
          elif s.cKey.len == 0:
            # pure constant `rhsOff`: `rhsOff <= size` (`<=`) / `rhsOff < size` (`<`) is
            # provable only when size is unsigned (>= 0), so `field = 0` keeps `field <= size`.
            if sizeUnsigned: established = (if relLE: rhsOff <= 0 else: rhsOff < 0)
          elif s.cKey == s.bKey:
            # rhs = size + rhsOff: `size + off REL size` holds iff off <= 0 (`<=`) / off < 0 (`<`).
            established = (if relLE: rhsOff <= 0 else: rhsOff < 0)
          elif s.cKey in valid and valid[s.cKey].symKey == s.bKey:
            # FLOW-SENSITIVE: rhs is `var + rhsOff` and `var` is validated `var < size + symOff`
            # on this path (e.g. `toksuper = i` inside `for (i = toknext-1; …)`, where i is
            # bounded by toknext). Then `field = var + rhsOff <= size + symOff - 1 + rhsOff`, so
            # `field <= size` needs symOff + rhsOff <= 1, `field < size` needs symOff + rhsOff <= 0.
            let symOff = valid[s.cKey].symOff
            established = (if relLE: symOff + rhsOff <= 1 else: symOff + rhsOff <= 0)
          # else: rhs is some OTHER unbounded variable — cannot relate it to size — not established.
          if not established:
            let relStr = (if relLE: " <= " else: " < ")
            diags.add Diag(line: s.line, code: "INVARIANT_NOT_MAINTAINED",
              msg: "'" & s.a & "' is declared `@maintains(" & s.a & relStr & s.b & ")`, but " &
                   "this set is not shown to establish it — koichiro cannot confirm the assigned " &
                   "value is" & relStr & "'" & s.b & "'. Assign a value bounded by '" & s.b &
                   "' (e.g. 0 when '" & s.b & "' is unsigned, or '" & s.b & "' itself).",
              sev: sevError)
        of ikLowInvariantCheck:
          # INVARIANT (C2): verify this write preserves the LOWER bound `field >= c`. A SET
          # `field = rhs` keeps it iff rhs is known `>= c` — a pure constant, an unsigned term
          # (`>= 0`), or a path-tracked `low[rhs]`. An `++`/`+=` by a non-negative δ keeps it; a
          # decrement / unknown delta cannot be shown to (RED). A lie is INVARIANT_NOT_MAINTAINED
          # (declare-don't-infer — never assumed). Symmetric to the upper establish/maintains.
          let lowC = lowInvByField.getOrDefault(s.keyA, low(int))
          if lowC != low(int):
            let isSet = (s.off2 and 1) == 1
            let rhsUnsigned = (s.off2 and 2) == 2
            var preserved = false
            if isSet:
              let rhsOff = s.off
              if s.cKey == "@opaque": preserved = false        # RHS koichiro cannot read
              elif s.cKey.len == 0: preserved = rhsOff >= lowC  # pure constant: rhs = rhsOff
              elif rhsUnsigned: preserved = rhsOff >= lowC       # rhs = unsigned + rhsOff >= rhsOff
              elif s.cKey in low: preserved = low[s.cKey] + rhsOff >= lowC  # path-tracked low[rhs]
            else:
              let delta = s.off
              preserved = delta != high(int) and delta >= 0     # a non-negative δ keeps a lower bound
            if not preserved:
              diags.add Diag(line: s.line, code: "INVARIANT_NOT_MAINTAINED",
                msg: "'" & s.a & "' is declared `@maintains(" & s.a & " >= " & $lowC & ")`, but " &
                     "this write is not shown to preserve it — koichiro cannot confirm the result " &
                     "stays >= " & $lowC & ". Assign a value known >= " & $lowC & " (a constant, " &
                     "an unsigned term, or a variable guarded >= " & $lowC & "), or only increase it.",
                sev: sevError)
        of ikIndex:
          let isRead = s.b == "rsize"                            # a length that READS from a buffer
          let isSize = s.b == "size" or isRead                   # a length (write or read) vs an index
          let bufN = s.off                                       # const buffer size; <0 = unknown
          let bufSym = s.bKey                                    # symbolic buffer size; "" = none
          let bufOff = s.off3                                    # buffer holds `bufSym + bufOff` elems
          let j = s.off2                                         # the `± k` access offset
          let needOff = (if isSize: 1 else: 0)                   # index needs <size; length <=size
          let what = (if isRead: "sizes a read from" elif isSize: "sizes a write into" else: "indexes")
          let codeBase = (if isSize: "UNVALIDATED_SIZE" else: "UNVALIDATED_INDEX")
          # how the accessed value reads, with its offset: `i`, `i + 1`, `i - 1`.
          let access = (if j > 0: s.a & " + " & $j elif j < 0: s.a & " - " & $(-j) else: s.a)
          let needRel = (if isSize: " <= " else: " < ")
          # CHAIN composition `value < bufSym + effOff` from a symbolic bound, transitively
          # following protected-field invariants AND validated runtime scalar bounds. Returns the
          # final (key, off) reached. (`valid` is a var param — snapshot it for the closure.)
          let validSnap = valid
          let lowSnap = low            # immutable views for the closures (a `var` cannot be captured)
          proc chase(symKey: string, symOff: int): tuple[key: string, off: int] =
            var effKey = symKey
            var effOff = symOff
            var seen = initHashSet[string]()
            while effKey != bufSym and effKey notin seen:
              seen.incl effKey
              if effKey in invByField:
                let inv = invByField[effKey]
                effOff = effOff + inv.symOff - 1
                effKey = inv.sizeKey
              elif effKey in validSnap and validSnap[effKey].symKey.len > 0 and
                   not validSnap[effKey].wrapVar and validSnap[effKey].wrapLimNeed == 0:
                # `i < count` (this bound) composes with `count < n + off` (count's OWN validated
                # runtime bound) to `i < n + off` — the `i < count <= capacity` idiom. Only
                # WRAP-SAFE bounds chain: a wrap-prone `count` bound may not hold at runtime.
                let vb = validSnap[effKey]
                effOff = effOff + vb.symOff - 1
                effKey = vb.symKey
              else:
                break
            (effKey, effOff)
          proc coversZ(b: SpBound): bool =
            if b.symKey.len > 0:
              let (k, off) = chase(b.symKey, b.symOff)
              bufSym.len > 0 and k == bufSym and off + j <= needOff + bufOff
            elif bufN >= 0:
              b.constB + j <= bufN + needOff
            else:
              # a constant bound against a buffer of `bufSym + bufOff` elements: covered once
              # the path shows the size itself is large enough (`if (n >= 4)` before `buf[3]`)
              # — by a check on the path, or by its declared `@invariant(n >= K)`
              let szLow = max(lowSnap.getOrDefault(bufSym, low(int)),
                              lowInvByField.getOrDefault(bufSym, low(int)))
              bufSym.len > 0 and b.hasConst and szLow != low(int) and
                b.constB + j <= szLow + bufOff + needOff
          # OVERFLOW-SAFETY: a bound that covers in ℤ is still unsound where the guard's OWN
          # arithmetic wraps at runtime for THIS access. A variable-side `var + gk` (unsigned)
          # wraps near the type max, so it only bounds an access at exactly `gk` — any SMALLER
          # offset (`j < gk`) is exposed. A limit-side `sym - k` (unsigned) underflows to a huge
          # value unless the companion `sym >= k` is a tracked lower bound on the path.
          proc wrapBlocks(b: SpBound): bool =
            # variable-side: unsigned exposes `j < gk`; SIGNED (wrapVarStrict) exposes every
            # access including `j == gk` (the INT_MIN wrap passes `< lim` yet is OOB).
            (b.wrapVar and (j < b.wrapGuardOff or (b.wrapVarStrict and j == b.wrapGuardOff))) or
            (b.wrapLimNeed > 0 and lowSnap.getOrDefault(b.symKey, low(int)) < b.wrapLimNeed)
          proc covers(b: SpBound): bool = coversZ(b) and not wrapBlocks(b)
          # The value's known bound(s): a validated runtime check on the path AND/OR — when
          # the value is ITSELF a protected field — its own declared invariant (`toksuper <
          # toknext`). The access is covered if EITHER suffices, so a weak tracked bound (e.g.
          # a stale `toksuper = -1` const) does not shadow the invariant seed. The invariant
          # is trustworthy via the write-barrier/maintains/establish legs.
          var candidates: seq[SpBound]
          if s.keyA in valid: candidates.add valid[s.keyA]
          if s.keyA in invByField:
            let inv = invByField[s.keyA]
            candidates.add SpBound(symKey: inv.sizeKey, symDisp: inv.sizeDisp, symOff: inv.symOff)
          var covered = false
          var wrapHit = false                          # a candidate covers in ℤ but wraps here
          var wrapCand: SpBound
          for cand in candidates:
            if coversZ(cand):
              if wrapBlocks(cand):
                if not wrapHit: wrapHit = true; wrapCand = cand
              else:
                covered = true; break
          # LOWER bound: the access reads `value + j`, so it needs `value + j >= 0`, i.e.
          # `value >= -j`. An UNSIGNED index/length is `>= 0` by type (cKey == "u"); a SIGNED
          # one needs a tracked lower bound (a `>= 0` guard / loop cond / `= const` init /
          # mask / a `@invariant`-seeded `>= k`). Without it a signed value could be negative
          # (index below zero / a huge unsigned size after conversion). Reported only once
          # the UPPER bound holds, so a wholly-unbounded value gets the single upper message.
          let needLow = -j
          var effLow = low.getOrDefault(s.keyA, low(int))
          if s.keyA in lowInvByField:                           # declared lower invariant `>= c`
            effLow = max(effLow, lowInvByField[s.keyA])
          if s.cKey == "u": effLow = max(effLow, 0)              # unsigned: >= 0 by type
          let lowerOk = effLow != low(int) and effLow >= needLow
          if s.aKey.len == 0:
            # an index koichiro cannot read as `variable ± constant`: nothing can bound it
            diags.add Diag(line: s.line, code: codeBase,
              msg: "'" & s.a & "' " & what & " a buffer, but koichiro cannot read this expression " &
                   "as a variable plus or minus a constant, so no bound check can be matched " &
                   "to it. Store it in a variable and bound that before the use (if (v < N) …), " &
                   "or mark the access @unsafe.",
              sev: sevError)
          elif candidates.len == 0:
            diags.add Diag(line: s.line, code: codeBase,
              msg: "'" & access & "' " & what & " a buffer but no bound check is present on " &
                   "this path — koichiro cannot confirm it is in range (it is an untrusted " &
                   "value). Add a runtime bound before the use (if (" & s.a & " < N) …, a " &
                   "clamp / mask, or " & s.a & " % N), or mark the access @unsafe.",
              sev: sevError)
          elif covered and not lowerOk:
            diags.add Diag(line: s.line, code: "INDEX_MAYBE_NEGATIVE",
              msg: (if s.cKey == "u":
                      "'" & access & "' is bounded above but not below — '" & s.a & "' is " &
                      "unsigned and nothing on this path shows it is >= " & $needLow & ", so the " &
                      "subtraction could wrap around to a huge index. Add a lower-bound guard " &
                      "(if (" & s.a & " >= " & $needLow & ") …) before the use."
                    else:
                      "'" & access & "' is bounded above but not below — '" & s.a & "' is signed " &
                      "and nothing on this path shows it is " & (if needLow > 0: ">= " & $needLow
                      else: ">= 0") & ", so the access could go below the buffer. Make '" & s.a &
                      "' unsigned, add a lower-bound guard (if (" & s.a & " >= " &
                      (if needLow > 0: $needLow else: "0") & ") …), or declare `@invariant(" &
                      s.a & " >= 0)`."),
              sev: sevError)
          elif not covered and wrapHit:
            # OVERFLOW-SAFETY: a bound covered this access in ℤ but its guard arithmetic can
            # overflow. Emit an overflow-specific message naming the safe rewrite (declare-
            # don't-infer). `var + gk` overflowing is an unverified property of an untrusted
            # value, so it is not creditable.
            let gk = wrapCand.wrapGuardOff
            if wrapCand.wrapVar and (j < gk or (wrapCand.wrapVarStrict and j == gk)):
              let how = (if wrapCand.wrapVarStrict:
                           "OVERFLOWS for a signed value near INT_MAX (undefined behaviour; it " &
                           "wraps to a large negative that passes the check yet indexes out of range)"
                         else:
                           "WRAPS for an unsigned value near the maximum (it lands at a small " &
                           "value that passes the check while the access is far out of range)")
              diags.add Diag(line: s.line, code: "INAPPROPRIATE_BOUND",
                msg: "'" & access & "' is guarded by an overflow-UNSAFE check — the guard adds " &
                     $gk & " to the untrusted '" & s.a & "' (`" & s.a & " + " & $gk & "`), which " &
                     how & ". Whether that arithmetic overflows is an unverified property of an " &
                     "untrusted value. Keep the arithmetic on the trusted limit instead — " &
                     "`if (" & s.a & " < LIMIT && LIMIT - " & s.a & " >= " & $gk & ")` or " &
                     "`if (LIMIT >= " & $gk & " && " & s.a & " <= LIMIT - " & $gk & ")`.",
                sev: sevError)
            else:
              let k = wrapCand.wrapLimNeed
              diags.add Diag(line: s.line, code: "INAPPROPRIATE_BOUND",
                msg: "'" & access & "' is bounded by '" & wrapCand.symDisp & " - " & $k & "', but " &
                     "that subtraction UNDERFLOWS to a huge value when '" & wrapCand.symDisp &
                     "' < " & $k & " (unsigned), leaving the bound vacuous. Prove the companion " &
                     "first — `if (" & wrapCand.symDisp & " >= " & $k & " && " & s.a & " <= " &
                     wrapCand.symDisp & " - " & $k & ")`.",
                sev: sevError)
          elif not covered:
            let bnd = candidates[0]                     # emit a message from the primary bound
            if bnd.symKey.len > 0:
              # SYMBOLIC bound `value < sym + symOff`. Covers the access iff `sym` names the
              # buffer's OWN allocation count (identity) and `value + j` stays in range, i.e.
              # `symOff + j <= needOff`. If `sym` is itself a PROTECTED field whose invariant
              # relates it to this buffer's size, CHAIN: `value < field + a` ∧ `field < size + b`
              # ⟹ `value < size + (a + b - 1)` (strict-integer composition). Chaining is
              # TRANSITIVE (slice 6): `a < b`, `b <= c` follow to `a < c`, so interlocking
              # invariants compose (jsmn's `toksuper < toknext <= num_tokens`). The `seen`
              # set stops a declared cycle. Each invariant is itself made trustworthy by the
              # write-barrier/maintains/establish legs (slices 2-4).
              var effKey = bnd.symKey
              var effOff = bnd.symOff
              var effDisp = bnd.symDisp
              var seen = initHashSet[string]()
              while effKey != bufSym and effKey in invByField and effKey notin seen:
                seen.incl effKey
                let inv = invByField[effKey]
                effOff = effOff + inv.symOff - 1
                effKey = inv.sizeKey
                effDisp = inv.sizeDisp
              if bufSym.len > 0 and effKey == bufSym:
                if effOff + j > needOff + bufOff:
                  diags.add Diag(line: s.line, code: "INAPPROPRIATE_BOUND",
                    msg: "'" & access & "' must be" & needRel & "'" & effDisp & "', but the " &
                         "check only bounds '" & s.a & "' to '" & effDisp &
                         (if effOff == 0: "'" elif effOff > 0: " + " & $effOff & "'"
                          else: " - " & $(-effOff) & "'") &
                         " — the access can still reach the end. Tighten it so '" & access &
                         needRel & effDisp & "'.",
                    sev: sevError)
                # else: appropriate — clean
              else:
                diags.add Diag(line: s.line, code: codeBase,
                  msg: "'" & access & "' " & what & " a buffer and is bounded by a variable, but " &
                       "koichiro cannot relate that variable to this buffer's size. Bound it by the " &
                       "buffer's own allocation count (the identifier passed to malloc/calloc), or " &
                       "use a fixed-size buffer / declare its size, or mark the access @unsafe.",
                  sev: sevError)
            else:
              # CONSTANT bound `value < constB`: appropriate iff `constB + j <= bufN + needOff`.
              let bound = bnd.constB
              if bufN < 0:
                if bufSym.len > 0:
                  diags.add Diag(line: s.line, code: codeBase,
                    msg: "'" & access & "' " & what & " a buffer whose size is a VARIABLE, but it " &
                         "is bounded by a constant (< " & $bound & ") — koichiro cannot confirm a " &
                         "constant covers a variable size. Bound '" & s.a & "' by the buffer's " &
                         "own allocation count (the identifier passed to malloc/calloc), or " &
                         "show the count is at least " & $(bound + j - needOff) & " first: " &
                         "check it on the path (if (count >= " & $(bound + j - needOff) &
                         ") …) or declare it (`@invariant(count >= " &
                         $(bound + j - needOff) & ")`).",
                    sev: sevError)
                else:
                  diags.add Diag(line: s.line, code: codeBase,
                    msg: "'" & access & "' " & what & " a buffer and is bounded (< " & $bound &
                         "), but koichiro cannot see the buffer's size, so it cannot confirm the " &
                         "bound covers it. Use a fixed-size buffer or declare its size.",
                    sev: sevError)
              elif bound + j > bufN + needOff:
                diags.add Diag(line: s.line, code: "INAPPROPRIATE_BOUND",
                  msg: "'" & access & "' is bounded (< " & $(bound + j) & ") but that does not " &
                       "cover the buffer, which holds " & $bufN & " — the access can still go " &
                       "out of range. Bound it to the buffer's size (need '" & access &
                       needRel & $bufN & "').",
                  sev: sevError)
        of ikBreak:
          if breakFrames.len > 0: breakFrames[^1].add (valid, low)
        of ikContinue:
          if contFrames.len > 0: contFrames[^1].add (valid, low)
        else: discard
      of stIf:
        var thenV = valid
        var elseV = valid
        var thenLow = low
        var elseLow = low
        for be in s.condBounds:
          if be.isNeq:                              # `value != c`: lift a known `>= c` to `>= c+1`
            # The known lower bound includes the declared invariant baseline. `!= c` improves it
            # ONLY when the value is already known exactly `>= c` (else it asserts no bound).
            template lift(tab: untyped) =
              let cur = max(tab.getOrDefault(be.key, low(int)),
                            lowInvByField.getOrDefault(be.key, low(int)))
              if cur != low(int) and cur == be.constLimit:
                tab[be.key] = max(tab.getOrDefault(be.key, low(int)), be.constLimit + 1)
            if be.onThen: lift(thenLow) else: lift(elseLow)
          elif be.isLower:                          # `value >= constLimit` (tighter wins)
            if be.onThen: thenLow[be.key] = max(thenLow.getOrDefault(be.key, low(int)), be.constLimit)
            else: elseLow[be.key] = max(elseLow.getOrDefault(be.key, low(int)), be.constLimit)
          else:
            let b = (if be.isConst: SpBound(hasConst: true, constB: be.constLimit,
                       wrapVar: be.wrapVar, wrapGuardOff: be.wrapGuardOff,
                       wrapVarStrict: be.wrapVarStrict)
                     else: SpBound(symKey: be.symKey, symDisp: be.symDisp, symOff: be.symOff,
                       wrapVar: be.wrapVar, wrapGuardOff: be.wrapGuardOff,
                       wrapVarStrict: be.wrapVarStrict, wrapLimNeed: be.wrapLimNeed))
            if be.onThen: thenV[be.key] = b
            else: elseV[be.key] = b
        walk(s.thenBody, thenV, thenLow)
        walk(s.elseBody, elseV, elseLow)
        let td = diverges(s.thenBody)
        let ed = diverges(s.elseBody)
        if td and not ed: valid = elseV; low = elseLow
        elif ed and not td: valid = thenV; low = thenLow
        elif td and ed: discard
        else:                                       # merge: keep a bound only if on BOTH
          valid = joinValid(thenV, elseV)           # paths and COMPATIBLE; weaker holds
          low = joinLow(thenLow, elseLow)
      of stLoop:
        # Each iteration starts at the head: the entry joined with the state every iteration
        # ends or `continue`s with, iterated until it settles (a join only drops or weakens a
        # bound; one that is still weakening after two rounds is dropped, so it does). The
        # rounds before the last report nothing. After the loop: the head (where the condition fails) joined
        # with every `break`.
        let header = (if s.headerAt >= 0 and s.headerAt <= s.loopBody.len:
                        s.loopBody[s.headerAt .. ^1] else: @[])
        var head = valid
        var headLow = low
        var rounds = 0
        while true:
          let mark = diags.len
          var bv = head
          var bl = headLow
          breakFrames.add @[]
          contFrames.add @[]
          walk(s.loopBody, bv, bl)
          discard breakFrames.pop()
          let conts = contFrames.pop()
          diags.setLen(mark)
          var nh = joinValid(head, bv)
          var nl = joinLow(headLow, bl)
          for c in conts:
            var cv = c.v                    # a `continue` still runs the loop header
            var cl = c.l
            walk(header, cv, cl)
            nh = joinValid(nh, cv)
            nl = joinLow(nl, cl)
          diags.setLen(mark)
          if nh == head and nl == headLow: break
          inc rounds
          if rounds > 2:
            # a bound still moving after two rounds (a counter stepped every iteration) has
            # no limit the head can keep: drop it, so the rounds end
            var moving: seq[string]
            for k, v in nh:
              if head[k] != v: moving.add k
            for k in moving: nh.del k
            moving.setLen 0
            for k, v in nl:
              if headLow[k] != v: moving.add k
            for k in moving: nl.del k
          head = nh
          headLow = nl
        var bv = head
        var bl = headLow
        breakFrames.add @[]
        contFrames.add @[]
        let lmark = diags.len
        walk(s.loopBody, bv, bl)
        let brks = breakFrames.pop()
        for c in contFrames.pop():          # the header as reached by each `continue`
          var cv = c.v
          var cl = c.l
          let hstart = diags.len
          walk(header, cv, cl)
          dropRepeats(diags, lmark, hstart)
        valid = head
        low = headLow
        for b in brks:
          valid = joinValid(valid, b.v)
          low = joinLow(low, b.l)
      of stSwitch:
        # After the switch: every case that reaches its end, every `break`, and — without a
        # `default:` — the entry (no case matches), joined.
        var accV = valid
        var accL = low
        var have = not s.hasDefault
        let mark = diags.len
        breakFrames.add @[]
        for c in s.cases:
          var cv = valid
          var cLow = low
          let caseStart = diags.len
          walk(c, cv, cLow)
          dropRepeats(diags, mark, caseStart)
          if diverges(c): continue
          if have:
            accV = joinValid(accV, cv)
            accL = joinLow(accL, cLow)
          else:
            accV = cv
            accL = cLow
            have = true
        for b in breakFrames.pop():
          if have:
            accV = joinValid(accV, b.v)
            accL = joinLow(accL, b.l)
          else:
            accV = b.v
            accL = b.l
            have = true
        if have:
          valid = accV
          low = accL
      of stTry:
        # a handler is entered from an unknown point of the body: no bound the body established
        # is proven there — walk it from the ENTRY facts. After the try: the end of the body and
        # of every handler that reaches its end, joined.
        var tv = valid
        var tLow = low
        walk(s.tryBody, tv, tLow)
        var accV = tv
        var accL = tLow
        var have = not diverges(s.tryBody)
        for h in s.handlers:
          var hv = valid
          var hLow = low
          walk(h, hv, hLow)
          if diverges(h): continue
          if have:
            accV = joinValid(accV, hv)
            accL = joinLow(accL, hLow)
          else:
            accV = hv
            accL = hLow
            have = true
        if have:
          valid = accV
          low = accL
      of stLabel: discard
  for round in 0 .. 8:
    let before = labelIn
    var valid = initTable[string, SpBound]()
    var low = initTable[string, int]()
    diags.setLen 0
    walk(fn.body, valid, low)
    if labelIn == before: break
    if round >= 3:                                 # a bound that still moves has no limit to keep
      for name, at in labelIn.mpairs:
        if before.getOrDefault(name) != at: at.v.clear(); at.l.clear()
  diags

include analyze_locks

proc analyzeInit(fn: Func): seq[Diag] =
  ## Definite-assignment. A local READ (ikInitRead) must be in the ASSIGNED set on every path
  ## reaching it; an ikInitWrite adds it. MUST-analysis: branch join = INTERSECTION (assigned
  ## only if assigned on all paths). A read of a not-definitely-assigned local is
  ## USE_OF_UNINITIALIZED (default-red — an indeterminate value / wild pointer). Mirrors
  ## analyzeConcurrency; switch handles `default:` so an exhaustive switch is not a false red.
  var diags: seq[Diag]
  proc diverges(stmts: seq[Stmt]): bool =
    stmts.len > 0 and stmts[^1].kind == stInstr and stmts[^1].ik in {ikReturn, ikGoto}
  proc inter(x, y: HashSet[string]): HashSet[string] =
    for k in x:
      if k in y: result.incl k
  var labelIn: Table[string, HashSet[string]]      # what is assigned at every `goto` to a label
  let jumps = jumpsIn(fn.body)
  proc walk(stmts: seq[Stmt], asgn: var HashSet[string]) =
    var gone = false                               # the statement before does not run on into this one
    for s in stmts:
      if s.kind == stLabel:
        if jumps.computed: asgn.clear()
        elif s.labelName in labelIn:
          asgn = (if gone: labelIn[s.labelName] else: inter(asgn, labelIn[s.labelName]))
        gone = false
        continue
      if s.kind == stInstr and s.ik in {ikReturn, ikBreak, ikContinue, ikGoto}: gone = true
      case s.kind
      of stInstr:
        case s.ik
        of ikGoto:
          labelIn[s.a] = (if s.a in labelIn: inter(labelIn[s.a], asgn) else: asgn)
        of ikInitWrite: asgn.incl s.aKey
        of ikInitRead:
          if s.aKey notin asgn:
            diags.add Diag(line: s.line, code: "USE_OF_UNINITIALIZED",
              msg: "'" & s.a & "' is read here but is not definitely assigned on every path " &
                   "reaching this point — it may hold an indeterminate value (a wild pointer / " &
                   "garbage int). Assign it on every branch before use, or initialise it at its " &
                   "declaration.",
              sev: sevError)
            asgn.incl s.aKey                  # report once: treat as assigned after, no cascade
        else: discard
      of stIf:
        var thenA = asgn
        var elseA = asgn
        walk(s.thenBody, thenA)
        walk(s.elseBody, elseA)
        let td = diverges(s.thenBody)
        let ed = diverges(s.elseBody)
        if td and not ed: asgn = elseA
        elif ed and not td: asgn = thenA
        elif td and ed: discard
        else: asgn = inter(thenA, elseA)      # assigned after iff assigned on BOTH branches
      of stLoop:
        var bodyA = asgn                       # a var assigned only in the body is NOT assigned
        walk(s.loopBody, bodyA)                # after (0-trip) — keep the entry set unchanged
      of stSwitch:
        var acc = initHashSet[string]()
        var first = true
        let mark = diags.len
        for c in s.cases:
          var cv = asgn
          let caseStart = diags.len
          walk(c, cv)
          dropRepeats(diags, mark, caseStart)
          if diverges(c): continue             # a case that returns doesn't constrain the join
          if first: acc = cv; first = false
          else: acc = inter(acc, cv)
        # only an EXHAUSTIVE switch (a `default:`) has no no-match fall-through; otherwise a
        # path assigns nothing, so the entry set stands (sound — no false "assigned").
        if s.hasDefault and not first: asgn = acc
      of stTry:
        var bodyA = asgn
        walk(s.tryBody, bodyA)
        var acc = bodyA                        # assigned after iff on the body's completion AND
        for h in s.handlers:                   # on every handler's — a handler is entered from
          var hv = asgn                        # an unknown point, so only the entry set holds
          walk(h, hv)
          if diverges(h): continue
          acc = inter(acc, hv)
        asgn = acc
      of stLabel: discard
  while true:                                      # what a label keeps only shrinks: this ends
    let before = labelIn
    var asgn = initHashSet[string]()
    diags.setLen 0
    walk(fn.body, asgn)
    if labelIn == before: break
  diags

proc analyzeTypeConfusion(fn: Func): seq[Diag] =
  ## The tagged-union TYPE-CONFUSION axis. A read/write of a `@variant(member : tag == value)`
  ## member (ikVariantAccess) requires the discriminant proven `tag == value` on the path (an
  ## `if (tag == value)` guard). A MUST-analysis: known facts are the INTERSECTION across
  ## branches. Accessing a variant whose tag was not checked is TYPE_CONFUSION (default-red —
  ## reading the wrong union member). The C analogue of a Rust enum's checked discriminant.
  var diags: seq[Diag]
  proc diverges(stmts: seq[Stmt]): bool =
    stmts.len > 0 and stmts[^1].kind == stInstr and stmts[^1].ik in {ikReturn, ikGoto}
  proc inter(x, y: Table[string, int]): Table[string, int] =
    for k, v in x:
      if y.getOrDefault(k, low(int)) == v: result[k] = v   # held only if both agree on the value
  var labelIn: Table[string, Table[string, int]]   # what is known at every `goto` to a label
  let jumps = jumpsIn(fn.body)
  proc walk(stmts: seq[Stmt], known: var Table[string, int]) =
    var gone = false                               # the statement before does not run on into this one
    for s in stmts:
      if s.kind == stLabel:
        if jumps.computed: known.clear()
        elif s.labelName in labelIn:
          known = (if gone: labelIn[s.labelName] else: inter(known, labelIn[s.labelName]))
        gone = false
        continue
      if s.kind == stInstr and s.ik in {ikReturn, ikBreak, ikContinue, ikGoto}: gone = true
      case s.kind
      of stInstr:
        if s.ik == ikGoto:
          labelIn[s.a] = (if s.a in labelIn: inter(labelIn[s.a], known) else: known)
        elif s.ik == ikVariantAccess:
          if known.getOrDefault(s.bKey, low(int)) != s.off:
            diags.add Diag(line: s.line, code: "TYPE_CONFUSION",
              msg: "'" & s.a & "' is the `@variant` active only when '" & s.b & " == " & $s.off &
                   "', but that discriminant is not proven on this path — reading it here may " &
                   "interpret the wrong union member (type confusion). Guard the access with " &
                   "if (" & s.b & " == " & $s.off & ") …, or mark it @unsafe.",
              sev: sevError)
      of stIf:
        var thenK = known
        var elseK = known
        for f in s.tagFacts:                       # `tag == value` proven on a branch
          if f.onThen: thenK[f.key] = f.value else: elseK[f.key] = f.value
        walk(s.thenBody, thenK)
        walk(s.elseBody, elseK)
        let td = diverges(s.thenBody)
        let ed = diverges(s.elseBody)
        if td and not ed: known = elseK
        elif ed and not td: known = thenK
        elif td and ed: discard
        else: known = inter(thenK, elseK)
      of stLoop:
        var bodyK = known
        walk(s.loopBody, bodyK)
      of stSwitch:
        # a `case VALUE:` on the discriminant proves `tag == VALUE` in that case body (V2).
        let mark = diags.len
        for i, c in s.cases:
          var cv = known
          if s.switchKey.len > 0 and i < s.caseValues.len and s.caseValues[i] != low(int):
            cv[s.switchKey] = s.caseValues[i]
          let caseStart = diags.len
          walk(c, cv)
          dropRepeats(diags, mark, caseStart)
        # after the switch the discriminant is no longer a single proven value -> `known` stands
        # (a variant access past the switch needs its own guard).
      of stTry:
        var bodyK = known
        walk(s.tryBody, bodyK)
        for h in s.handlers:                   # entered from an unknown point: entry facts only
          var hv = known
          walk(h, hv)
        # after the try only the entry facts stand
      of stLabel: discard
  while true:                                      # what a label keeps only shrinks: this ends
    let before = labelIn
    var known = initTable[string, int]()
    diags.setLen 0
    walk(fn.body, known)
    if labelIn == before: break
  diags

proc analyzeRefs(fn: Func, axisOn: bool): seq[Diag] =
  ## Reference validity. A local that holds a pointer, reference or iterator into storage some
  ## other object manages (ikRefDerive) must not be used (ikRefUse) once a call may have
  ## reallocated or released that storage (ikRefInvalidate). MAY-analysis: what a local may
  ## refer into, and whether it may be invalid, are joined by union, so a use is reported when
  ## any path reaches it with the storage possibly gone. A loop body is walked twice so that
  ## what one iteration invalidates reaches the next, and the function twice so that a backward
  ## `goto` does. The promise of a function that declares `@preserves` (ikRefNotPreserved) is
  ## checked whether or not the axis is on: its callers rely on it.
  type
    Cause = tuple[line, kind: int, callee, obj, via, other: string, how: int]
    RefState = object
      dead: bool
      src: Table[string, HashSet[string]]
      bad: Table[string, Cause]
  var diags: seq[Diag]
  var seen = initHashSet[string]()
  var gotoIn = initTable[string, RefState]()
  var distinctSets: seq[seq[string]]         # what the function declares to be different objects
  for s in fn.body:
    if s.kind == stInstr and s.ik == ikRefDistinct: distinctSets.add s.a.split(';')
  proc declaredDistinct(x, y: string): bool =
    for set in distinctSets:
      if x in set and y in set and x != y: return true
  proc report(line: int, code, msg: string) =
    let k = $line & "|" & code & "|" & msg
    if k in seen: return
    seen.incl k
    diags.add Diag(line: line, code: code, msg: msg, sev: sevError)
  proc join(x: var RefState, y: RefState) =
    if y.dead: return
    if x.dead:
      x = y
      return
    for k, v in y.src:
      if k in x.src: x.src[k].incl v
      else: x.src[k] = v
    for k, v in y.bad:
      if k notin x.bad: x.bad[k] = v
  proc invalidate(st: var RefState, s: Stmt) =
    let region = (if s.off != 3 and s.bKey.len > 0: s.bKey.split('/') else: @[])
    var changes: seq[string]
    if s.off == 3:
      for c in s.cKey.split(';'):
        if c.len > 0: changes.add c
    let cls = (if s.off != 3 and s.cKey.len > 0: s.cKey[0] else: ' ')
    let regionDisp = (if s.off != 3 and s.cKey.len > 1: s.cKey[1 .. ^1] else: "")
    proc mayBeSame(x, y: char, xs, ys: seq[string]): bool =
      ## Can storage of class `x` and storage of class `y`, reached from different roots, be
      ## the same object? Not when either is private to this function; not an `@unique`
      ## parameter and another parameter; not two different global objects.
      if x == 'p' or y == 'p': return false
      if (x == 'x' and y in {'x', 'a'}) or (y == 'x' and x in {'x', 'a'}): return false
      if x == 'g' and y == 'g': return (xs.len > 0 and xs[0] == "*") or (ys.len > 0 and ys[0] == "*")
      true
    for p, sources in st.src:
      # of everything `p` may refer into, the most definite reason counts: the storage itself
      # before storage that may be the same
      var best: Cause
      var bestRank = -1
      for source in sources:
        let f = source.split("\x1f")
        if f.len < 4: continue
        let steps = (if f[1].len > 0: f[1].split('/') else: @[])
        let srcCls = (if f[3].len > 0: f[3][0] else: 's')
        var kind = -1
        var other = ""
        var how = 0            # 0 the storage itself; 1 storage that may be the same; 2 a callee
                               # that declares nothing
        case s.off
        of 3:
          if s.off2 == 1:
            # a callee that declares what it reallocates or releases: the globals it names,
            # and whatever may be the same object as one of them
            if srcCls == 'g' and f[2] in changes: kind = 0
            elif srcCls != 'p':
              for c in changes:
                if not declaredDistinct(f[2], c):
                  kind = 1; how = 1; other = c
                  break
          elif srcCls != 'p':
            kind = 1; how = 2
        of 2:
          # the block that pointer holds, and everything reached through it
          if f[0] == s.aKey and (steps == region or
             (steps.len > region.len and steps[0 .. region.len] == region & @["*"])): kind = 2
        else:
          if f[0] == s.aKey and region.len <= steps.len and steps[0 ..< region.len] == region:
            kind = s.off
        if kind < 0 and s.off != 3 and f[0] != s.aKey and mayBeSame(cls, srcCls, region, steps) and
           not declaredDistinct(f[2], regionDisp):
          kind = 1; how = 1; other = (if regionDisp.len > 0: regionDisp else: s.a)
        if kind >= 0:
          let via = (if f.len > 4: f[4] else: "")
          let rank = (if how == 0 and kind != 1: 3 elif how == 0: 2 else: 1)
          if rank > bestRank:
            bestRank = rank
            best = (s.line, (if via.len > 0: 1 else: kind), s.b, f[2], via, other, how)
      if bestRank >= 0: st.bad[p] = best
  proc walk(stmts: seq[Stmt], st: var RefState, breaks, conts: var seq[RefState]) =
    for s in stmts:
      case s.kind
      of stInstr:
        if st.dead: continue
        case s.ik
        of ikRefDerive:
          var now = initHashSet[string]()
          var inherited = false
          var cause: Cause
          for c in s.cKey.split('\x1e'):
            if c.len == 0: continue
            if c in st.src: now.incl st.src[c]
            if c != s.aKey and c in st.bad and not inherited:
              inherited = true
              cause = st.bad[c]
          for b in s.bKey.split('\x1e'):
            if b.len > 0: now.incl b
          if s.off == 1:
            # one element among several: the others keep what they hold
            if s.aKey in st.src: now.incl st.src[s.aKey]
            if inherited and s.aKey notin st.bad: st.bad[s.aKey] = cause
          elif inherited: st.bad[s.aKey] = cause
          else: st.bad.del s.aKey
          if now.len > 0: st.src[s.aKey] = now
          else: st.src.del s.aKey
        of ikRefUse:
          if s.aKey in st.bad:
            let c = st.bad[s.aKey]
            st.bad.del s.aKey                      # once per path: the fix is the same for every use
            if not axisOn: continue
            let what = (if s.off == 1: "This loop is still going over '" & s.a & "'"
                        else: "'" & s.a & "' refers into storage that '" & c.obj & "' manages") &
                       ", and "
            let callee = (if c.callee.len > 0: "'" & c.callee & "'" else: "a call")
            let again = (if s.off == 1: "Leave the loop after changing what it goes over, or " &
                                        "loop by index."
                         else: "Take '" & s.a & "' again after the call.")
            if c.kind == 1 and c.via.len > 0:
              report(s.line, "REF_UNPROVEN",
                "'" & s.a & "' was returned by '" & c.via & "', which does not declare what its " &
                "result points into, and " & callee & " at line " & $c.line & " may reallocate " &
                "or release what '" & c.obj & "' holds. Declare `@returns_into(<parameter>)` on '" &
                c.via & "' — with nothing between the parentheses if the result points into none " &
                "of its arguments. " & again)
            elif c.kind == 1 and c.how == 1:
              report(s.line, "REF_UNPROVEN",
                (if s.off == 1: "This loop is still going over '" & s.a & "'"
                 else: "'" & s.a & "' refers into storage reached through '" & c.obj & "'") &
                ", and " & callee & " at line " & $c.line & " may reallocate or release what '" &
                c.other & "' holds. Nothing shows that '" & c.obj & "' and '" & c.other &
                "' are different objects. If they are, declare it above this function — " &
                "`@distinct(" & c.obj & ", " & c.other & ")` — and each caller is checked. " & again)
            elif c.kind == 1 and c.how == 2:
              report(s.line, "REF_UNPROVEN",
                what & callee & " at line " & $c.line & " declares nothing about what it " &
                "reallocates or releases. A function of the program can reach storage it is not " &
                "handed — through a global, or another pointer to the same object. Declare it: " &
                "`@invalidates(...)` naming the parameters and globals it may reallocate or " &
                "release, with nothing between the parentheses if it does neither; its body is " &
                "then checked. " & again)
            elif c.kind == 1:
              report(s.line, "REF_UNPROVEN",
                what & "nothing shows that " & callee & " at line " & $c.line & " leaves that " &
                "storage in place. If it reallocates and releases nothing there, declare the " &
                "parameter `@preserves` on " & callee & " — its body is then checked; if it may, " &
                "declare it `@invalidates`. " & again)
            else:
              report(s.line, "REF_INVALIDATED",
                what & callee & " at line " & $c.line &
                (if c.kind == 2: " releases or moves it" else: " may reallocate or release it") &
                ": this use may reach storage that is gone. " & again)
        of ikRefInvalidate: invalidate(st, s)
        of ikRefNotPreserved:
          let callee = (if s.cKey.len > 0: "'" & s.cKey & "'" else: "a call")
          if s.off2 == 2:
            report(s.line, "REF_NOT_PRESERVED",
              "this function declares what it may reallocate or release, but calls " & callee &
              ", which declares nothing: it may reallocate or release storage this function " &
              "does not name. Declare " & callee & " too (`@invalidates(...)`, empty if it " &
              "does neither).")
            continue
          report(s.line, "REF_NOT_PRESERVED",
            "this function declares that it leaves '" & s.b & "' in place, but passes '" & s.a & "' to " &
            callee & ", which " &
            (if s.off == 2: "releases or moves the storage it holds"
             elif s.off == 0: "may reallocate or release what it holds"
             else: "does not declare that it leaves it in place") &
            ". Callers keep pointers into it across the call on the strength of the declaration. " &
            (if s.off == 1: "Declare the parameter `@preserves` on " & callee &
                            " if that holds there too, or declare"
             else: "Declare") & " this function `@invalidates(" & s.b & ")` instead.")
        of ikRefReturn:
          if s.cKey.len > 0 and (axisOn or s.off == 1):
            report(s.line, "REF_RETURN_UNPROVEN",
              "this function returns '" & s.a & "', the result of '" & s.cKey & "', which declares " &
              "nothing about what its result points into, and whose body is not checked here: it " &
              "may point into what the parameter '" & s.b & "' holds. Declare on '" & s.cKey &
              "' what it returns into (`@returns_into()` if into none of its arguments, in a " &
              "contract file if it is not yours), or declare `@returns_into(" & s.b &
              ")` above this function if it does.")
          elif axisOn or s.off == 1:
            report(s.line, "REF_RETURN_UNDECLARED",
              "this function returns '" & s.a & "', which points into what its parameter '" & s.b &
              "' holds, " & (if s.off == 1: "but its `@returns_into` does not name '" & s.b & "'"
                             else: "without declaring it") &
              ". A caller that keeps the result while that storage is reallocated or released " &
              "is left with a dangling pointer, and can only be checked if it is told. Declare " &
              "`@returns_into(" & s.b & ")` above the function.")
        of ikReturn, ikThrow: st.dead = true
        of ikBreak:
          breaks.add st
          st.dead = true
        of ikContinue:
          conts.add st
          st.dead = true
        of ikGoto:
          if s.a in gotoIn: join(gotoIn[s.a], st)
          else: gotoIn[s.a] = st
          st.dead = true
        else: discard
      of stIf:
        var other = st
        walk(s.thenBody, st, breaks, conts)
        walk(s.elseBody, other, breaks, conts)
        join(st, other)
      of stLoop:
        var acc = st                               # the loop may not run at all
        var cur = st
        for round in 0 ..< 2:
          var inner, innerConts: seq[RefState]
          var body = cur
          walk(s.loopBody, body, inner, innerConts)
          for c in innerConts: join(body, c)
          for b in inner: join(acc, b)
          join(acc, body)
          join(cur, body)
        st = acc
      of stSwitch:
        var acc = (if s.hasDefault: RefState(dead: true) else: st)
        var inner: seq[RefState]
        for c in s.cases:
          var cv = st
          walk(c, cv, inner, conts)
          join(acc, cv)
        for b in inner: join(acc, b)
        st = acc
      of stTry:
        var entry = st
        walk(s.tryBody, st, breaks, conts)
        join(entry, st)                            # a handler is entered from anywhere in the body
        for h in s.handlers:
          var hv = entry
          walk(h, hv, breaks, conts)
          join(st, hv)
      of stLabel:
        if s.labelName in gotoIn: join(st, gotoIn[s.labelName])
  for round in 0 ..< 2:
    var st: RefState
    var breaks, conts: seq[RefState]
    walk(fn.body, st, breaks, conts)
  diags

include analyze_counts

proc axesOf*(prog: Program, fn: Func): set[Axis] =
  ## Which checks run on `fn`. analyzeFull runs exactly these, and the reported scope of a
  ## result is read from here too, so what is reported as checked is what ran. A file with no
  ## `@koichiro` marker is un-adopted but checked for ownership throughout (a single-file check).
  if prog.allCovered or not prog.hasKoichiroMarker or fn.name in prog.coveredFuncs:
    result.incl axOwnership
  if prog.spatialAll or fn.name in prog.spatialFuncs: result.incl axBounds
  if prog.concurrentAll or fn.name in prog.concurrentFuncs: result.incl axLocks
  if prog.initAll or fn.name in prog.initFuncs: result.incl axInit
  if prog.typecheckAll or fn.name in prog.typecheckFuncs: result.incl axUnions
  if prog.refAll or fn.name in prog.refFuncs: result.incl axRefs

proc runChecks(a: var Analyzer, prog: Program, fn: Func, axes: set[Axis]) =
  ## Every check that applies to `fn`, its findings added to `a.diags`.
  a.analyzeFunc(fn, axOwnership in axes)
  # SPATIAL (bounds) axis — independent opt-in (`@spatial`), so temporal-only files
  # are never bounds-checked. Emitted findings join the gate like any other.
  if axBounds in axes:
    for d in analyzeSpatial(fn): a.diags.add d
  # CONCURRENCY (lock discipline) axis — independent opt-in (`@threadsafe`).
  if axLocks in axes:
    for d in analyzeLocks(fn, prog.lockOrder, prog.quarantined):
      # a declared `@calls` set is reported once, by the ownership check when it ran
      if axOwnership in axes and d.code in fnTargetCodes: continue
      a.diags.add d
  elif fn.callsUnshared:
    # what such a function relies on is for every caller to keep, opted in or not
    for d in analyzeLocks(fn, prog.lockOrder, prog.quarantined):
      if d.code == "NOT_UNSHARED": a.diags.add d
  # INIT (definite-assignment) axis — independent opt-in (`@initcheck`).
  if axInit in axes:
    for d in analyzeInit(fn): a.diags.add d
  # TYPE-CONFUSION (tagged union) axis — independent opt-in (`@typecheck`).
  if axUnions in axes:
    for d in analyzeTypeConfusion(fn): a.diags.add d
  # REFERENCE VALIDITY axis — independent opt-in (`@refcheck`). The promise of a function
  # that declares `@preserves` is checked on every function, opted in or not.
  for d in analyzeRefs(fn, axRefs in axes): a.diags.add d
  # REFERENCE COUNTING — the shares of the types declared `@refcounted`, part of the
  # ownership axis: a file that declares none has nothing to follow.
  if axOwnership in axes and prog.counted.len > 0:
    for d in analyzeCounts(prog, fn): a.diags.add d

proc verdictOf(found: seq[Diag], fn: Func, adopted: bool, vouches: HashSet[int]):
    tuple[fn: Func, status: FuncStatus, finding: string] =
  ## Where a function stands given the findings on it, with the first one no `@unsafe` answers for.
  result.fn = fn
  for d in found:
    if d.sev != sevError: continue
    if d.line in vouches: result.status.vouched = true
    elif result.finding.len == 0:
      result.finding = d.code & " at " & fn.file.extractFilename & ":" & $d.line
  result.status.adopted = adopted
  result.status.green = adopted and result.finding.len == 0

proc analyzeFull*(prog: Program): tuple[diags: seq[Diag], cov: CoverageStats, unit: ProjectUnit] =
  ## Analyze + compute adoption/safety coverage. `analyze*` is the diags-only view. `unit` is
  ## this file's contribution to PROJECT coverage (see projectCoverage).
  var a = Analyzer(prog: prog)
  var cov: CoverageStats
  var unit = ProjectUnit(funcs: prog.funcs, resources: prog.resources,
                         status: initTable[string, FuncStatus]())
  # A file with no `@koichiro` marker is un-adopted: treat it as all-covered for GATING
  # (a single-file / fixture check), but NOT as adopted for the coverage metric — a
  # marker turns opt-in ON.
  if prog.funcs.len > 0:
    for fn in prog.funcs:
      let axes = axesOf(prog, fn)
      let adopted = prog.allCovered or fn.name in prog.coveredFuncs  # explicit marker only
      let mark = a.diags.len
      a.runChecks(prog, fn, axes)
      let elsewhere = prog.source.len > 0 and fn.file.len > 0 and fn.file != prog.source
      if elsewhere:
        for i in mark ..< a.diags.len: a.diags[i].file = fn.file
      if a.curReturned.len > 0:
        var names: seq[string]
        for r in a.curReturned: names.add r
        unit.returned[fn.name] = names
      if a.curReleases.len > 0:
        var names: seq[string]
        for r in a.curReleases: names.add r
        unit.releases[fn.name] = names
      var hasRed = false
      var vouched = false
      for i in mark ..< a.diags.len:
        if a.diags[i].sev != sevError: continue
        if a.diags[i].line in prog.quarantined and not elsewhere:
          # an `@unsafe` that actually suppresses something: the author is asserting what
          # koichiro could not check. GREEN, because the boundary is declared — never `verified`.
          vouched = true
          cov.unsafeVouches.add (fn: fn.name, line: a.diags[i].line, code: a.diags[i].code)
        else: hasRed = true
      if fn.name.len > 0:
        unit.status[funcKey(fn)] = (adopted, adopted and not hasRed, vouched)
      inc cov.allFuncs
      countAxes(fn, axes, prog.described, cov.axes, cov.settled)
      if memRelevant(fn):
        inc cov.totalMem
        if adopted:
          inc cov.adopted
          if hasRed: inc cov.red else: inc cov.green
    # what these functions call outside the file's own: checked the same way, for the verdict
    # only. A finding there is reported where the file it is in is analysed.
    for fn in prog.reached:
      let mark = a.diags.len
      a.runChecks(prog, fn, axesOf(prog, fn))
      let adopted = prog.allCovered or fn.name in prog.coveredFuncs
      unit.reached.add verdictOf(a.diags[mark .. ^1], fn, adopted, prog.quarantined)
      a.diags.setLen(mark)
    for h in prog.headers:
      var other = Analyzer(prog: h)
      for fn in h.funcs:
        let mark = other.diags.len
        other.runChecks(h, fn, axesOf(h, fn))
        let adopted = h.allCovered or fn.name in h.coveredFuncs
        unit.reached.add verdictOf(other.diags[mark .. ^1], fn, adopted, h.quarantined)
    unit.entries = entryPoints(unit)
    flowCoverage(@[unit], cov)
    unit.allFuncs = cov.allFuncs
    unit.axes = cov.axes
    unit.settled = cov.settled
    cov.blocks = prog.coveredBlocks.len
    unit.unsafeVouches = cov.unsafeVouches
    unit.imports = prog.imports
    unit.source = prog.source
    unit.lockSections = prog.lockSections
    unit.blocks = cov.blocks
    unit.contractPackages = prog.contractPackages
  else:
    a.analyzeFunc(Func(body: prog.body), true)   # mini-format: a single anonymous body
  # `// unsafe` quarantine: drop findings on quarantined lines (the author takes
  # responsibility), and flag any `unsafe` that suppressed nothing as stale.
  if prog.quarantined.len > 0:
    var kept: seq[Diag]
    var covered = initHashSet[int]()
    for d in a.diags:
      if d.line in prog.quarantined and d.file.len == 0: covered.incl d.line
      else: kept.add d
    a.diags = kept
    for ln in prog.quarantined:
      if ln notin covered:
        a.diags.add Diag(line: ln, code: "STALE_UNSAFE",
          msg: "`@unsafe` here suppresses nothing", sev: sevWarning)

  # shipped contract sets: a requirement the build CONTRADICTS is an error (these contracts
  # may not describe this build), one the compile line cannot settle is an advisory. Reported
  # at line 0 with the package's own file named, since a finding carries only a line.
  cov.contractPackages = prog.contractPackages
  for pkg in prog.contractPackages:
    for m in pkg.mismatched:
      a.diags.add Diag(line: 0, code: "CONTRACT_PACKAGE_MISMATCH",
        msg: "the contracts for '" & pkg.name & "'" &
             (if pkg.version.len > 0: " (version " & pkg.version & ")" else: "") &
             " declare a build condition this build contradicts — " & m &
             ". They were written for a different build, so the contracts they make may not " &
             "hold here. Declared in " & pkg.file & ":" & $pkg.line & ".", sev: sevError)
    for u in pkg.unverified:
      a.diags.add Diag(line: 0, code: "CONTRACT_PACKAGE_UNVERIFIED",
        msg: "the contracts for '" & pkg.name & "' require '" & u & "', which this compile " &
             "line does not settle — koichiro cannot confirm they describe this build. Pass it " &
             "on the compile line (`-D" & u & "=…`) to have the assumption checked. Declared " &
             "in " & pkg.file & ":" & $pkg.line & ".", sev: sevAdvisory)

  # advisory intents (lock discipline, lock order, acquire/release, freeform):
  # surfaced for the AI/human review layer, not decided here and not quarantined.
  for adv in prog.advisories:
    a.diags.add Diag(line: adv.line, code: adv.code, msg: adv.msg, sev: sevAdvisory)

  if prog.described:
    # the contracts go by their names: the source described has no C comments to write them in
    for d in a.diags.mitems: d.msg = d.msg.replace("@", "")
  a.diags.sort(proc (x, y: Diag): int =
    result = cmp(x.file, y.file)
    if result == 0: result = cmp(x.line, y.line)
    if result == 0: result = cmp(x.code, y.code))
  (a.diags, cov, unit)

proc analyze*(prog: Program): seq[Diag] =
  ## Diags-only view (the test harness + callers that don't need coverage).
  analyzeFull(prog).diags

proc contractDisagreements*(files: seq[seq[ContractDecl]]): seq[tuple[unit: int, diag: Diag]] =
  ## `BOUNDARY_CONTRACT_MISMATCH` for the functions a file declares otherwise than the file that
  ## defines them.
  for (unit, here, there) in disagreements(files):
    let consequence =
      if here.effect == "@borrows": "the caller keeps the object and the function takes it: it " &
                                    "is released twice, or used after the release"
      else: "the caller gives the object up and the function does not take it: it is never released"
    result.add (unit, Diag(line: here.line, file: here.file, sev: sevError,
      code: "BOUNDARY_CONTRACT_MISMATCH", msg: "'" & here.fn & "' is declared `" & here.effect & "(" & here.param & ")` (" & here.file &
           ":" & $here.line & "), but its definition (" & there.file & ":" & $there.line &
           ") declares `" & there.effect & "(" & there.param & ")` — " & consequence))

proc boundaryFindings*(units: seq[ProjectUnit]):
    tuple[diags: seq[tuple[unit: int, diag: Diag]], matched, unmatched: int] =
  ## BOUNDARIES between files that state their side separately. Each import — a function one
  ## file takes to be defined elsewhere, with the contract its calls were lowered under — is
  ## compared with the definition another analysed file has of that name. A disagreement means
  ## the two sides were checked against different contracts: each can be clean on its own
  ## while the pair releases an object twice, or never.
  ##
  ## `matched` counts the imports a definition was found for, `unmatched` those nothing
  ## analysed defines (they stay on the trusted frontier).
  var defs = initTable[string, Func]()
  for u in units:
    for fn in u.funcs:
      if not fn.isStatic and fn.name.len > 0 and fn.name notin defs: defs[fn.name] = fn
  proc held(params: seq[tuple[index: int, contract: string]], index: int): string =
    for (i, c) in params:
      if i == index: return c
    "borrows"                    # nothing declared: the caller keeps what it passes
  for ui, u in units:
    for imp in u.imports:
      if imp.name notin defs:
        inc result.unmatched
        continue
      inc result.matched
      let def = defs[imp.name]
      var indexes: seq[int]
      for (i, _) in imp.params:
        if i notin indexes: indexes.add i
      for (i, _) in def.paramContracts:
        if i notin indexes: indexes.add i
      for i in indexes:
        let here = held(imp.params, i)
        let there = held(def.paramContracts, i)
        if here == there: continue
        let consequence =
          if here == "frees": "the caller gives the object up and the function does not " &
                              "release it: it is never released"
          else: "the caller keeps the object and the function releases it: it is released " &
                "twice, or used after the release"
        result.diags.add (ui, Diag(line: imp.line, code: "BOUNDARY_CONTRACT_MISMATCH",
          sev: sevError,
          msg: "'" & imp.name & "' is taken here to hold argument " & $(i + 1) & " as `" &
               here & "`, but its definition (" & def.file & ":" & $def.line &
               ") declares `" & there & "` — " & consequence))
      if imp.ownsReturn != def.ownsReturn:
        let consequence =
          if imp.ownsReturn: "the caller releases a result the function still owns: it is " &
                             "released twice"
          else: "the function hands its result over and the caller does not take it: it " &
                "is never released"
        result.diags.add (ui, Diag(line: imp.line, code: "BOUNDARY_CONTRACT_MISMATCH",
          sev: sevError,
          msg: "'" & imp.name & "' is taken here to " &
               (if imp.ownsReturn: "hand its result over" else: "keep its result") &
               ", but its definition (" & def.file & ":" & $def.line & ") " &
               (if def.ownsReturn: "hands it over" else: "keeps it") & " — " & consequence))

  # HOW an object is released has to agree across the boundary too. A resource names the
  # functions that produce it and the releases it accepts; where one of those functions is
  # defined in an analysed file, what it really returns — and what a releasing function
  # really calls — is known, and the declaration is compared with it. `malloc`ed memory
  # handed over a boundary and released there with `delete`, or the reverse, is each side
  # clean on its own and undefined behaviour together.
  const builtinRelease = {"malloc": "free", "calloc": "free", "realloc": "free",
                          "strdup": "free", "strndup": "free", "aligned_alloc": "free",
                          "new": "delete", "new[]": "delete[]"}.toTable
  const plainReleases = ["free", "delete", "delete[]"]
  var unitOf = initTable[string, int]()
  for ui, u in units:
    for fn in u.funcs:
      if not fn.isStatic and fn.name.len > 0 and fn.name notin unitOf: unitOf[fn.name] = ui
  proc ends(units: seq[ProjectUnit], unitOf: Table[string, int], by: string,
            seen: var HashSet[string]): tuple[known: bool, with: HashSet[string]] =
    ## What a release named `by` comes down to: itself for the language's own, and for a
    ## function an analysed file defines, what that function releases its parameter with.
    ## Not known for anything else — a library function nothing here defines.
    if by in plainReleases: return (true, [by].toHashSet)
    if by in seen or by notin unitOf: return (false, initHashSet[string]())
    seen.incl by
    let inner = units[unitOf[by]].releases.getOrDefault(by, @[])
    if inner.len == 0: return (false, initHashSet[string]())
    result.known = true
    for b in inner:
      let e = ends(units, unitOf, b, seen)
      if not e.known: return (false, initHashSet[string]())
      for x in e.with: result.with.incl x
  proc listed(names: HashSet[string]): string =
    var sorted: seq[string]
    for n in names: sorted.add n
    sorted.sort()
    "'" & sorted.join("' / '") & "'"
  for ui, u in units:
    var names: seq[string]
    for name in u.resources.keys: names.add name
    names.sort()
    for name in names:
      let r = u.resources[name]
      # what the declaration says the resource is released with, as far as it can be followed
      var declared: seq[tuple[by: string, with: HashSet[string]]]
      for by in r.freeIds:
        var seen = initHashSet[string]()
        let e = ends(units, unitOf, by, seen)
        if e.known: declared.add (by, e.with)
      if declared.len == 0: continue
      for producer in r.allocIds:
        # what the producer's objects have to be released with
        var required = initHashSet[string]()
        var origin = ""
        if producer in builtinRelease:
          required.incl builtinRelease[producer]
          origin = "'" & producer & "' allocates memory"
        elif producer in unitOf:
          let du = units[unitOf[producer]]
          var known = true
          for res in du.returned.getOrDefault(producer, @[]):
            if res notin du.resources: (known = false; break)
            for by in du.resources[res].freeIds:
              var seen = initHashSet[string]()
              let e = ends(units, unitOf, by, seen)
              if not e.known: (known = false; break)
              for x in e.with: required.incl x
          if not known or required.len == 0: continue
          var def = defs[producer]
          origin = "'" & producer & "' (" & def.file & ":" & $def.line & ") returns memory"
        else: continue
        for d in declared:
          var foreign = initHashSet[string]()
          for x in d.with:
            if x notin required: foreign.incl x
          if foreign.len == 0: continue
          result.diags.add (ui, Diag(line: r.declLine, code: "DEALLOCATOR_MISMATCH",
            sev: sevError,
            msg: "'" & name & "' is declared released with '" & d.by & "'" &
                 (if d.with == [d.by].toHashSet: "" else: ", which releases with " & listed(d.with)) &
                 ", but " & origin & " that is released with " & listed(required) &
                 " — releasing it any other way is undefined behaviour"))

proc sectionFindings*(units: seq[ProjectUnit]): seq[tuple[unit: int, diag: Diag]] =
  ## LOCK SECTIONS across files. Each file was checked against its own sections; here they are
  ## compared: the same data has to be under sections of one name everywhere, and one name has to
  ## mean one lock.
  type Said = tuple[unit: int, name, lock, file: string, line: int]
  var lockOf, nameOf = initTable[string, Said]()
  for ui, u in units:
    for s in u.lockSections:
      let here: Said = (ui, s.name, s.lock, s.file, s.line)
      let at = (if u.source.len > 0 and s.file != u.source: s.file else: "")
      if s.name notin lockOf: lockOf[s.name] = here
      elif lockOf[s.name].lock != s.lock:
        let o = lockOf[s.name]
        result.add (ui, Diag(line: s.line, file: at, code: "LOCK_SECTION_MISMATCH", sev: sevError,
          msg: "the section '" & s.name & "' names another lock here than at " & o.file & ":" &
               $o.line & ": threads that hold one do not keep out those that hold the other. " &
               "Give them different names, or declare `@lock_class` on the lock when it is one " &
               "lock reached in two ways."))
      if s.data.len == 0: continue
      if s.data notin nameOf: nameOf[s.data] = here
      elif nameOf[s.data].name != s.name:
        let o = nameOf[s.data]
        result.add (ui, Diag(line: s.line, file: at, code: "LOCK_SECTION_MISMATCH", sev: sevError,
          msg: "'" & s.disp & "' is used here in the section '" & s.name & "', and at " & o.file &
               ":" & $o.line & " in the section '" & o.name & "': two locks for the same data " &
               "protect it from neither side."))

proc projectCoverage*(units: seq[ProjectUnit]): CoverageStats =
  ## PROJECT coverage over several analysed translation units. Each file's verdicts are its
  ## own (annotations are file-scoped, and so is the analysis); what this adds is the
  ## CLOSURE: a contracted call into a function defined in another analysed file resolves to
  ## that file's verdict, so a GREEN function whose dependencies are all analysed and GREEN
  ## counts as `verified` — and `trustedFrontier` narrows to the names nothing in the project
  ## defines (the genuine outside: a library shipped as a binary, the OS, an FFI edge).
  for u in units:
    for fn in u.funcs:
      if not memRelevant(fn): continue
      inc result.totalMem
      let st = u.status.getOrDefault(funcKey(fn))
      if st.adopted:
        inc result.adopted
        if st.green: inc result.green else: inc result.red
    for v in u.unsafeVouches: result.unsafeVouches.add v
    result.blocks += u.blocks
    result.allFuncs += u.allFuncs
    result.settled += u.settled
    for ax in Axis:
      result.axes[ax].checked += u.axes[ax].checked
      result.axes[ax].nothing += u.axes[ax].nothing
      result.axes[ax].unchecked += u.axes[ax].unchecked
    for pk in u.contractPackages:      # the same package reaches every file that includes it
      var seen = false
      for have in result.contractPackages:
        if have.name == pk.name and have.file == pk.file and have.line == pk.line:
          seen = true; break
      if not seen: result.contractPackages.add pk
  flowCoverage(units, result)
