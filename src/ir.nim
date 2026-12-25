## Core IR for the koichiro walking-skeleton.
##
## This hand-built IR is a deliberate stand-in for what libclang will later
## produce from real C/C++ source. The analysis engine (analyze.nim) is
## decoupled from the front-end so the parser can be swapped for libclang
## without touching the engine.

import std/[tables, sets, json]

const offsetUnknown* = high(int)
  ## A pointer-offset step, or a running total, that koichiro cannot evaluate — an advance by a
  ## non-constant amount, or two incoming paths that disagree. Carried in `Stmt.off` on an
  ## `ikInterior` step and absorbing into the engine's per-path total, which then never returns
  ## to 0: a later `p -= n` cannot be SHOWN to undo the `p += n` before it, and guessing that it
  ## does would turn a FREE_INTERIOR into a false GREEN.

type
  InstrKind* = enum
    ikAlloc      ## <var> := alloc(<resource>)
    ikCopy       ## <dst> := <src>           (pointer copy / alias to same origin)
    ikRealloc    ## a realloc assignment koichiro cannot model as a plain allocator. Two forms,
                 ## distinguished by whether `bKey` (the source) is present:
                 ##  * SELF-reassign `p = realloc(p, n)` (bKey empty, aKey = the var): on OOM the
                 ##    NULL result overwrites the ONLY handle to the original block, which then
                 ##    leaks irrecoverably. Unconditionally broken -> REALLOC_SELF_REASSIGN
                 ##    (default-red; only `@unsafe` silences it — no reconcile can save it).
                 ##  * FRESH-dest `q = realloc(p, n)` (aKey = dst, bKey = src): the result aliases
                 ##    the source origin (the SUCCESS-path model — "continues the obligation").
                 ##    That model cannot see the failure path (q NULL, original retained via p),
                 ##    and flat analysis cannot verify the reconciliation without the success /
                 ##    null-check correlation across a join. So without a `@realloc` vouch on the
                 ##    line it is REALLOC_UNVERIFIED (default-red); with the vouch koichiro trusts the
                 ##    reconciliation and still verifies the block is freed exactly once.
    ikInterior   ## <dst> := <src> + <off>   (interior pointer into the origin)
    ikLocalAddr  ## <dst> := &<local> / a local array — <dst> points into the
                 ## stack; returning it is a dangling-stack escape (DANGLING_RETURN)
    ikUse        ## read / deref <var>
    ikFree       ## free(<var>)
    ikMove       ## move <var> out (e.g. into a channel)
    ikAdopt      ## a declared consumer ADOPTS <var>: it takes over the release obligation while
                 ## the object stays valid. The container hand-off — `AppendValueToLinkedList(l,
                 ## v)`, `AddValueToSplayTree(t, k, v)`, a registry `Register(x)` — where the
                 ## collection frees the element when it is destroyed, but the element itself is
                 ## not invalidated by being put in. Distinct from `ikMove`, whose whole point is
                 ## that the handle is dead afterwards: reading `v->field` after the append is
                 ## ordinary C, not use-after-move. Distinct from `ikFree`, which would make that
                 ## read a use-after-free. After an adopt the caller may read the object and pass
                 ## it on, but must not release it (that is the consumer's job now) and does not
                 ## leak it at exit.
    ikNullable   ## <var> may be null (from `@nullable`)
    ikNonNull    ## <var> is asserted non-null (from `@nonnull`)
    ikDeref      ## dereference <var> (*p / p->x / p[i]) — null-deref check point
    ikReturn     ## control leaves the function here (divergence). When `a`/`aKey`
                 ## name the returned variable, the engine checks it for escape
                 ## (DANGLING_RETURN) and discharges a returned owned obligation.
    ikObligation ## <var> (a `@frees` param) enters owning an obligation to free it
    ikBorrow     ## <var> (a `@borrows` param) enters as a borrowed (non-owning)
                 ## reference: it must not be freed (BORROW_FREED) and is never a leak
    ikUnsupportedGoto ## a `goto` whose control flow koichiro cannot statically verify even
                 ## with the join-merge model: a *backward* jump (a goto-loop), a jump to a
                 ## label koichiro does not model (nested inside an if/loop), or a *computed* /
                 ## indirect goto with no static target. The front-end emits this instead of
                 ## silently dropping the jump (which would be a soundness hole — a free
                 ## reached only via the jump becomes invisible). In covered scope the engine
                 ## reports UNSTRUCTURED_GOTO (default-red): restructure into structured
                 ## control flow so ownership is trackable. (Sound by refusal.)
    ikBreak      ## `break` — control leaves the innermost loop or switch. In a loop the
                 ## engine routes the current state to the POST-loop join (not the back
                 ## edge), so a `free(p); break;` does not feed the freed state to the next
                 ## iteration (no false cross-iteration double-free). In a switch it routes
                 ## to the post-switch join (a normal case exit).
    ikContinue   ## `continue` — control jumps to the innermost LOOP head (the next
                 ## iteration), skipping the rest of the body. The engine routes the state
                 ## to the loop's back edge (the fixpoint head). A `continue` inside a
                 ## switch targets the enclosing loop, not the switch.
    ikGoto       ## a *forward* `goto <label>` (operand `a` = the target label name) that
                 ## koichiro CAN model: control transfers to a label later in a block the goto
                 ## stands in. The engine deposits the current ownership state into the
                 ## target label's join bucket and ends this straight-line path; the label
                 ## merges every incoming goto state with the fall-through (join-merge), so
                 ## the C cleanup-ladder idiom (`if(!p) goto fail; ... fail: free(...)`) is
                 ## analysed soundly. A goto that is NOT a modelable forward jump is lowered
                 ## as ikUnsupportedGoto instead (the whole function falls back to refusal).
    ikUnaccountedFree ## a deallocator is called on a pointer whose ownership koichiro cannot
                 ## account for: it is not a tracked allocation / @owns result, not a
                 ## contracted parameter — e.g. a local assigned from `*dataPtr` (an
                 ## out-parameter) or from a factory call with no `@owns`. In covered
                 ## scope this is UNCONTRACTED_RELEASE (default-red): declare where the
                 ## pointer comes from (@mem / @owns / @frees / @borrows) or @unsafe.
                 ## Generalises ikIncomingPtr's param case to any untracked release, so a
                 ## free koichiro can't see no longer slips (a soundness hole: an unseen
                 ## free can't be caught as a double-free even once correctly annotated).
    ikIncomingPtr ## <var> is a pointer PARAMETER with NO ownership contract. koichiro does
                 ## not know whether this function owns it, so: using / passing it is
                 ## fine and it is never a leak (the caller owns it), but FREEING it is
                 ## UNCONTRACTED_RELEASE (default-red, the intake-side boundary symmetric
                 ## to ikEscapeCall on the call side) — declare @frees / @borrows / @moves.
    ikArenaAlloc ## <dst> := arena_alloc(<arena>) — dst is owned by the arena <b>:
                 ## it shares the arena's lifetime (use after the arena is destroyed
                 ## = BORROW_OUTLIVES_OWNER), must not be individually freed
                 ## (BORROW_FREED), and is never itself a leak (the arena owns it).
    ikRaiiAlloc  ## <var> is constructed as a local of an `@raii` class (unique_ptr /
                 ## kir_owned_scalar): it OWNS a resource its destructor releases at scope
                 ## exit. Owned origin — `std::move` moves it out (later use = USE_AFTER_MOVE,
                 ## second move = DOUBLE_MOVE) — but never a leak (the dtor frees). `b` = the
                 ## class name (the declared resource). The RAII release is the guarantee
                 ## koichiro trusts, declared by `@raii`, not inferred from the class body.
    ikRaiiMove   ## <b> := std::move(<a>) between owners of the SAME class (`T y = std::move(x)`,
                 ## `y = std::move(x)`, field-wise for a struct of owners): the resource stays
                 ## in view — <b> now holds it (aliased to <a>'s origin, so a borrow taken from
                 ## <a> stays valid and <b>'s destructor releases it) and only the HANDLE <a> is
                 ## moved-from (use = USE_AFTER_MOVE, second move = DOUBLE_MOVE). Contrast
                 ## ikMove, where the resource leaves our view (a `@moves` sink, another class).
    ikMaybeFreedResult ## <var> := f(...) where f's VISIBLE body frees the pointer it returns and
                 ## declares no return contract: the result is a possibly-dangling handle — a
                 ## default-red advisory origin (a use is POSSIBLE_USE_AFTER_FREE, a free
                 ## POSSIBLE_DOUBLE_FREE, never a leak). The result-side sibling of the
                 ## uncontracted `visibly frees its argument` advisory. `b` = the callee.
    ikOwnsOut    ## contract tag for `@owns(p)` / `@owns(*p)`: the callee allocates a fresh owned
                 ## object INTO its out-parameter — a C++ `T*&` reference, or the pointee of a C
                 ## `T**`. At the callsite the argument variable becomes an owned origin (the
                 ## caller owns what it received); in the body the store into that parameter
                 ## is the declared hand-out (an escape, not a leak). Never executed as an
                 ## instruction — the front-end lowers both sides directly.
    ikMayThrow   ## control MAY leave the function here by unwinding: a call to a callee with
                 ## no nothrow guarantee (not `noexcept` / `throw()` / `@nothrow`), or a plain
                 ## `new` (bad_alloc). Every RAW owner still held here — a declared resource or
                 ## a `@frees` obligation; not an RAII owner, whose destructor runs during
                 ## unwinding — is lost on that path: LEAK_ON_THROW. `a` = the callee. Emitted
                 ## for C++ with exceptions on only (never for C or under `-fno-exceptions`).
    ikNoReturn   ## `@goto_noreturn`: `off` 0, the program ends here (`abort`, `exit`, a function
                 ## declared `noreturn`, a loop with no way out) in the code behind such a label, so
                 ## what is still owned is not leaked; `off` 1, stands behind the label `a`, whose
                 ## code does not end the program: `b` says where control gets away.
    ikMayLongjmp ## control MAY leave the function here by a non-local jump: a call to `longjmp`
                 ## / `siglongjmp` (always jumps) or to a function declared `@longjmps` (may
                 ## jump). Unlike unwinding, nothing runs on the way out: a raw owner still held is
                 ## LEAK_ON_LONGJMP, and an automatic object with a non-trivial destructor is
                 ## LONGJMP_SKIPS_DESTRUCTOR — C++ makes that jump undefined behaviour. `a` = the
                 ## callee; `b` = the in-scope locals whose destructors would be skipped, one
                 ## `name<TAB>type<TAB>line` per line; `off` = flags: 1 the call always jumps,
                 ## 2 the enclosing function is declared `@longjmps`, 4 the jump may return to
                 ## a landing site of this function (a `setjmp` on the same jmp_buf) — a path
                 ## into that site rather than an exit; the sites are listed in `bKey`, one
                 ## `id:line` per comma-separated entry, `line` bounding the locals the jump
                 ## leaves (those declared after it); 8 the jump's target is not declared, so
                 ## koichiro cannot tell (UNKNOWN_LONGJMP_TARGET); 16 the jump leaves for a target
                 ## other than the function declares (`cKey` = "declared<TAB>actual"); 32 the
                 ## jump may ALSO leave the function — no landing site on its jmp_buf is
                 ## certain to have run before it.
    ikSetjmp     ## a call to `setjmp` / `sigsetjmp` in a form koichiro does not model (anything
                 ## but the whole condition of an `if` or `switch`, or inside a `try`): refused.
    ikUniqueCheck ## EXCLUSIVITY at a call: the callee declares parameter `cKey` (`callee|param`)
                 ## `@unique`, this call passes `a` (key `aKey`) for it and `b` (key `bKey`) as
                 ## another pointer argument. `off`: 1 the two are the same object as written
                 ## (UNIQUE_ALIASED); 2 nothing shows them distinct (UNIQUE_UNPROVEN); 0 decided
                 ## from what the two pointer variables are bound to on this path — bound to
                 ## one allocation is aliased, to two distinct ones is distinct, anything else
                 ## unproven; 3 one of the two is a local object, and the other, a pointer
                 ## variable, is distinct from it when bound to a block this function allocated.
                 ## `off2` bit 0 / bit 1: `a` / `b` is a parameter of the caller that still holds
                 ## the value it was called with; bit 2: `a` is the local object of an `off` 3.
                 ## A third part in `cKey` (`callee|param|other`) makes it the check of a
                 ## `@distinct(param, other)` instead: DISTINCT_ALIASED / DISTINCT_UNPROVEN.
    ikUniqueEscape ## the body of a function lets `a`, which is or derives from its `@unique`
                 ## or `@borrows` (off2 = 1) parameter `b`, outlive the call: off 0 it stores it,
                 ## 1 it passes it to `cKey` (parameter `bKey`), which declares nothing about
                 ## keeping it, 2 to one declared to take it (UNIQUE_ESCAPES / BORROW_ESCAPES).
    ikRefDerive  ## the local `a` (key `aKey`) is assigned: it now holds a pointer, reference or
                 ## iterator reached through the pointers `bKey` names (each root, steps, display,
                 ## storage and — when a callee that declares nothing returned it — that callee,
                 ## separated by U+001F; several separated by U+001E), together with whatever
                 ## the locals `cKey` hold when it is a copy or an offset of them.
    ikRefDistinct ## the function declares the parameters and globals `a` names (separated by
                 ## `;`) to be different objects: storage reached through one is not storage
                 ## reached through another.
    ikRefReturn  ## the function returns `a`, which points into what its parameter `b` holds,
                 ## without declaring `@returns_into(b)` (off 1: it declares other parameters).
                 ## With `cKey`: only may, because `a` is the result of `cKey`, which declares
                 ## nothing about what its result points into and whose body is not checked.
                 ## off 1: one element of an array is assigned, so what the others hold stays.
    ikRefUse     ## a use of the local `a` (key `aKey`); off 1: by the range-`for` it stands for.
    ikRefInvalidate ## a call to `b` may have reallocated or released storage: everything at or
                 ## below the steps `bKey` of root `aKey` (off 0 declared or known to, 1 nothing
                 ## shows it does not), exactly the block that pointer holds (off 2, a release),
                 ## or anything reached from a global (off 3; `bKey` lists the globals the
                 ## callee declares it preserves, `cKey` those it declares it invalidates).
                 ## `a` is the argument or object as written.
    ikRefNotPreserved ## the body of a function that declares `b` `@preserves` passes `a` to
                 ## `cKey`, which may reallocate or release it (off as for ikRefInvalidate).
    ikCount      ## REFERENCE COUNTING: one event of the discipline of a type declared
                 ## `@refcounted`, read by the reference-count pass only (they live in
                 ## `Func.countBody`, never in `body`). `off` says which event (the `rc*`
                 ## constants below); a pointer is named by a DESIGNATOR key — a local or
                 ## parameter by its identity key, a stored pointer (a field, an array
                 ## element, a global) by `rcSlotMark` followed by its tokens.
    ikJmpLocalRead ## a use of the value of `a` (key `aKey`), a non-volatile automatic local or
                 ## parameter of a function with a landing site. On a path a longjmp took back
                 ## into the function, a local changed between the setjmp and the jump is
                 ## indeterminate (C11 7.13.2.1) until it is assigned again: SETJMP_CLOBBERED.
    ikJmpLocalWrite ## ... and a change of it. `off` bit 1: the local may have been changed here
                 ## (assigned, stepped, or exposed by `&` / array decay), which is what makes it
                 ## indeterminate after a later jump; bit 0: it certainly holds a fresh value
                 ## from here (a plain assignment or an initialised declaration).
    ikLongjmpUnmodeled ## a call that may longjmp, in an expression position the front-end does
                 ## not lower (e.g. inside a lambda passed to a callee): refused in covered scope
                 ## rather than dropped. `a` = the callee.
    ikSetNull    ## <var> is assigned a NULL constant (`p = NULL`, or the result of a release
                 ## declared to return NULL). It owns nothing from here, and RELEASING it is a
                 ## no-op — `free(NULL)` is defined to do nothing in C, and `free(p); p = NULL;`
                 ## is the standard defensive idiom: flagging the next release as a double free
                 ## would accuse correct code. Any later rebinding (an allocation, a copy) ends
                 ## it.
    ikRebind     ## <var> is ASSIGNED something koichiro cannot place — a pointer read out of an
                 ## untracked field (`nxt = cur->next`, the intrusive-list step), the result of
                 ## an uncontracted call, any RHS none of the binding forms above recognised.
                 ## The handle stops naming whatever it named before. Without this the old
                 ## binding SURVIVED the assignment, so the variable kept the identity of a
                 ## resource it no longer points at: the next release read as a DOUBLE_FREE and
                 ## every later dereference as a USE_AFTER_FREE — koichiro accusing correct code of
                 ## the very bug it exists to find (5 such claims on one 30-line linked-list
                 ## prune, 8 in ImageMagick's segment.c). Not silence: the origin it dropped is
                 ## still owed by someone (an orphaned one is a LEAK at exit) and the handle is
                 ## now of unknown provenance, so releasing it is UNCONTRACTED_RELEASE — the
                 ## default-red question "where did this come from?", which a contract answers.
    ikLinkRead   ## <a> := <b>-><link>   — a walk step along the declared `link:` field of a
                 ## resource that is an intrusive collection. <a> becomes a CURSOR on the same
                 ## collection: the same origin, so the walk is not a handle koichiro cannot place
                 ## (ikRebind), and not a second object either. `cKey` carries the field name
                 ## the source wrote, so the engine can check it against what the base's
                 ## resource actually declares — a `next` field on some unrelated struct is a
                 ## plain unplaceable read, exactly as before. Reading the link out of an
                 ## element that was just released is a USE_AFTER_FREE (the classic
                 ## `free(cur); cur = cur->next;`).
    ikListDrain  ## `@drains(<head>)` on a loop: the loop releases EVERY element of the
                 ## collection rooted at <a>. Emitted after the loop. The declaration is
                 ## verified, not trusted: a loop that releases nothing is CONTRACT_NOT_HONORED.
                 ## Once drained the collection is discharged (no leak) and every cursor on it
                 ## dangles (a later use is USE_AFTER_FREE), which is what makes the discipline
                 ## checkable rather than a suppression.
    ikReArm      ## the container yields its NEXT element into <a>'s slot: the slot's EXISTING
                 ## origin is owned again (one distinct object per iteration), so a release
                 ## every iteration is not a double free of one object — and the release does
                 ## discharge the element the container was holding. Emitted at the top of a
                 ## range-for body over a container that holds an owned element.
    ikUnsupportedConstruct ## a statement koichiro does not model whose subtree CONTAINS an
                 ## allocation or a release (a lambda body, a Windows `__try`, a statement
                 ## expression …). Dropping it silently would hide that free / alloc — the
                 ## false-GREEN failure — so the front-end emits this instead and the engine
                 ## refuses the function (UNSUPPORTED_CONSTRUCT). An unknown construct with no
                 ## memory operation in it stays inert. `a` = a short description.
    ikNonVirtualDelete ## `delete <a>` through a pointer to class <b> whose destructor is not
                 ## virtual. off = 1: the object was constructed here as a class derived from <b>
                 ## (undefined behaviour — the derived destructor never runs); off = 0: its dynamic
                 ## type is not in view and <b> is a base of some class, so it cannot be shown to be
                 ## a <b> (default-red).
    ikThrow      ## `throw e;` — control leaves by unwinding: inside a `try` it lands in the
                 ## handlers (deposited on the frame), else it is a function exit that carries
                 ## nothing (every raw owner still held leaks).
    ikMustUse    ## the result of a `@must_use` call at <a> is discarded (statement-expr)
    ikEscape     ## <var> is stored into an untracked location (a struct field /
                 ## `*p` / `arr[i]`): the obligation leaves our view, so it is not a
                 ## leak. Conservative: we stop tracking it (field ownership = #2).
    ikFieldAlloc ## <field-path> := alloc(...)  — a pointer stored directly into a
                 ## one-level field path (`b->buf = malloc()`). Tracked for
                 ## double-free / use-after-free THROUGH the field; never leak-scanned
                 ## (the base may escape, carrying the field's obligation with it).
    ikFieldStore ## <field-path> := <tracked owned var>  (`b->buf = p`) — an existing owned
                 ## pointer stored into a one-level field path. The field takes ownership: the
                 ## origin is re-keyed to the field and tracked for double-free / use-after-free
                 ## through it (like ikFieldAlloc), and excluded from the leak scan (the base may
                 ## escape carrying the obligation — full field lifetime is the deferred #2 work).
    ikFieldBaseEscape ## <base-var> escapes whole (`return b` of a struct that owns fields): the
                 ## container transfers, carrying its fields' obligations with it, so those fields
                 ## do not leak at scope exit. Discharges a self-evident whole-struct transfer; an
                 ## UNrecognised container escape stays default-red (its owned field leaks — declare
                 ## the transfer). `aKey` = the base var key.
    ikEscapeCallFrees ## like ikEscapeCall, but koichiro can SEE the callee's body
                 ## frees this argument (no @frees contract is declared, though).
                 ## Still UNCONTRACTED_ESCAPE (default-red — declare @frees), and the
                 ## engine additionally marks the pointer "maybe-freed" so a later
                 ## free / use is a POSSIBLE_DOUBLE_FREE / POSSIBLE_USE_AFTER_FREE
                 ## *advisory* (a hint, never an assertion — confirmation comes once
                 ## @frees is written, which makes it a confident DOUBLE_FREE).
    ikEscapeCall ## <var> is passed as an argument to an *uncontracted* callee <b>
                 ## (no @frees / @borrows / @moves contract, not a known-safe libc
                 ## borrow). koichiro cannot verify whether the callee frees / borrows /
                 ## stores it, so it must NOT silently infer a borrow (that would
                 ## bless a hidden free = a false-negative double-free). The engine
                 ## decides by ownership: an owned arg here is UNCONTRACTED_ESCAPE
                 ## (default-red, the cross-function discipline boundary). Behaves
                 ## like ikUse for the use-after-free / -move / arena checks too.
    ikIndex      ## SPATIAL sink: a value <a> is used to index / size a dangerous
                 ## operation (`arr[a]`, `memcpy(.., a)`). `off` = the destination buffer's
                 ## size if a fixed array (<0 = unknown); `bKey` = the buffer's symbolic
                 ## allocation-count identifier if it was `malloc(n)`/`calloc(n,..)` ("" = none),
                 ## so an `idx < n` bound naming the same identifier covers it. In spatial-covered scope the
                 ## spatial pass requires <a> to be VALIDATED (a runtime bound check is
                 ## present on the path: an if-guard / loop-cond / `%` / clamp / mask /
                 ## marked validator); an unvalidated value here is UNVALIDATED_INDEX
                 ## (default-red). koichiro confirms a check EXISTS — it never proves a
                 ## check unnecessary in order to remove it; what it establishes is that
                 ## the check physically exists.
    ikValidate   ## SPATIAL: value <a> becomes VALIDATED here (a bound check produced it:
                 ## `x % n`, a clamp/mask, a loop/if bound, or a @validates contract).
                 ## CONSTANT bound: `bKey` empty, `off` = the strict upper bound (value < off).
                 ## SYMBOLIC bound: `bKey` = the bound identifier's key (`value` is bounded by
                 ## that variable), `b` = its display name, `off` = the offset (`value < sym +
                 ## off`; 0 = `value < sym`, 1 = `value <= sym`). Covers a `malloc(sym)` buffer
                 ## by identity.
    ikTaint      ## SPATIAL: scalar value <a> becomes UNVALIDATED here — assigned from an
                 ## untrusted / unknown source (a parameter, a call return, a pointer
                 ## deref / field read, or non-bounding arithmetic). Must be re-validated
                 ## before a sink. Clears any prior validation (avoids a false negative
                 ## when a once-validated var is reassigned to untrusted data).
    ikScalarStep ## SPATIAL: scalar value <a> is changed in place by the constant `off` (`i++`,
                 ## `--i`, `i += 2`, `i = i - 1`). `cKey` = "u" when <a> is unsigned. Its bounds
                 ## move with it where that is certain: stepping up keeps an upper bound
                 ## (shifted by `off`) and, with it, the lower bound — a value with no upper
                 ## bound may wrap past the top of its type, so it then keeps neither. Stepping
                 ## down keeps both only when a lower bound shows it cannot wrap below the
                 ## bottom of its type (for an unsigned value, `>= |off|`).
    ikArgRelCheck ## INVARIANT at a call: the callee declares `@invariant(p REL q)` between two of
                 ## its parameters (`cKey` = the declaration as written, after the callee's
                 ## name and a `|`), and this call passes <a> + `off` for `p` and <b> + `off2`
                 ## for `q` (an empty key = a constant, its value in the offset). `off3` = 1
                 ## for `<=`, 0 for `<`; +2 when the `q` argument is unsigned. Every call must
                 ## establish the relation: the same variable on both sides, a bound on the
                 ## path (followed through the caller's own invariants), or constants.
                 ## `a` = "@opaque": an argument koichiro cannot read.
    ikArgLowCheck ## INVARIANT at a call: the callee <b> declares `@invariant(<bKey> >= off)` on
                 ## its parameter <bKey>, and this call passes <a> (+ `off2`) for it. The
                 ## declaration is the callee's assumption, so every call must establish it:
                 ## the argument is shown `>= off` by a check on the path, its own declared
                 ## invariant, or its unsigned type (`cKey` = "u"). `cKey` = "@const": a constant
                 ## below the limit; "@opaque": an argument koichiro cannot read.
    ikLowBound   ## SPATIAL (lower bound): scalar value <a> is known `>= off` on the path —
                 ## from a constant initializer (`i = 0`) or, inserted by the loop lowering,
                 ## a `>= 0` loop condition. Index sinks require a SIGNED index to have a
                 ## lower bound covering the access (`i + k >= 0`); an unsigned index gets
                 ## `>= 0` from its type. Without one, a signed index could be negative
                 ## (out of bounds below) — INDEX_MAYBE_NEGATIVE (default-red). `aKey`/`a` =
                 ## the value; `off` = the known lower limit.
    ikValueCopy  ## SPATIAL: scalar <a> := <b> — <a> inherits <b>'s validated-state (so a
                 ## copy of a checked value stays checked, and a copy of a tainted value
                 ## stays tainted). Distinct from ikCopy, which is pointer-origin aliasing.
    ikMaintainsCheck ## INVARIANT: a write to a protected field that IS `@maintains`-
                 ## annotated. The spatial pass VERIFIES the claim — that this write
                 ## preserves the declared relation `field REL size`. For an increment by
                 ## `off` (δ), preservation needs `field <= size - δ` BEFORE the write (the
                 ## guard establishes it); a decrement / no-op preserves an upper bound
                 ## unconditionally. A write that cannot be shown to preserve it is
                 ## INVARIANT_NOT_MAINTAINED (the @maintains claim is a lie — the
                 ## conformance check). `a`/`aKey` = field, `b`/`bKey` = the
                 ## size operand, `off` = the write's delta, `off2` = the relation
                 ## (0 = `<`, 1 = `<=`). Verified preservation is what later lets the
                 ## invariant green an access (slice 5).
    ikInvariantWrite ## INVARIANT: a write (`=`, `+=`, `++`/`--`) to a field/var declared
                 ## PROTECTED by an `@invariant`, on a line NOT carrying `@maintains`. In
                 ## covered scope this is UNGUARDED_INVARIANT_WRITE (default-red): every
                 ## write to a protected field must declare its effect (so a write that
                 ## could break the invariant cannot slip past — the write-barrier that
                 ## makes the invariant trustworthy). `a`/`aKey` name the field. The
                 ## front-end emits it only for an unannotated write to a protected field;
                 ## a `@maintains` write emits nothing (its preservation is checked
                 ## separately).
    ikEstablishCheck ## INVARIANT (slice 4 — init/establish): a SET write `field = rhs`
                 ## that IS `@maintains`-annotated. Unlike ikMaintainsCheck (an increment,
                 ## whose preservation depends on a prior guard), a set ESTABLISHES the
                 ## relation directly from its RHS — it is the induction base case (the
                 ## init leg). The spatial pass VERIFIES `rhs REL size` by a fixed
                 ## vocabulary: `rhs` a pure constant (`field = 0` keeps `field <= size`
                 ## iff size is unsigned, so `0 <= size`), or `rhs = size ± k` (keeps
                 ## `field <= size` iff k <= 0). An unverifiable RHS is
                 ## INVARIANT_NOT_MAINTAINED (declare-don't-infer: never assumed). `a`/`aKey`
                 ## = field, `b`/`bKey` = size operand, `cKey` = the RHS term's key (""=a
                 ## pure constant, "@opaque"=RHS koichiro cannot read as a linear form),
                 ## `off` = the RHS constant offset (`rhs = cKey + off`), `off2` packs the
                 ## relation in bit0 (0=`<`, 1=`<=`) and size-is-unsigned in bit1.
    ikLowInvariantCheck ## INVARIANT (C2 — the LOWER bound, symmetric to ikMaintainsCheck /
                 ## ikEstablishCheck): a write to a field declared under a LOWER invariant
                 ## `@invariant(field >= c)` that IS `@maintains`-annotated. The spatial pass
                 ## VERIFIES the write preserves `field >= c` (`c` looked up per-function by
                 ## field key). `a`/`aKey` = the field. `off2` bit0 = isSet (a `field = rhs`
                 ## set vs an `++`/`--`/`+=` delta); bit1 = the RHS term names an UNSIGNED
                 ## value (so it is `>= 0`). For a SET: `cKey` = the RHS linear term's key
                 ## (""=pure constant, "@opaque"=unreadable), `off` = the RHS constant offset
                 ## (`rhs = cKey + off`); preserved iff the value's known lower bound (the RHS
                 ## constant, or an unsigned term's `>= 0`, or a path-tracked `low[cKey]`) is
                 ## `>= c`. For a delta: `off` = δ; a non-negative δ preserves a lower bound,
                 ## a decrement cannot be shown to (RED). An unverifiable write is
                 ## INVARIANT_NOT_MAINTAINED (declare-don't-infer).

    ikLockAcquire ## CONCURRENCY: a lock becomes HELD here — a recognised acquire
                 ## (`pthread_mutex_lock(&m)` / spin / a declared `@acquires`). `aKey`/`a` =
                 ## the lock's identity key / display (the arg expression: `&s->lock` -> the
                 ## `s->lock` field-path key, `&g` -> the var key). The concurrency pass adds it
                 ## to the flow-sensitive held-set. No-op for the temporal / spatial passes.
                 ## v3 stage 3: for a FIELD-instance lock, `b` = its `@lock_class` name and `bKey` =
                 ## the base variable's USR — so the lock-balance pass can detect two distinct
                 ## instances of the SAME class held at once and require a canonical address order.
                 ## (Empty for class-keyed globals / pointer aliases, which collide by key already.)
    ikLockRelease ## CONCURRENCY: a lock becomes NOT-HELD here — a recognised release
                 ## (`pthread_mutex_unlock(&m)` / a declared `@releases`). Removes `aKey` from
                 ## the held-set. No-op for the temporal / spatial passes.
    ikOwnedReturn ## the function declares `@owns` and hands back, at the `return` that follows: `off`
                 ## 0 the variable or member `a` (key `aKey`), which has to hold an object this
                 ## function can give away; 1 something nobody can release (`b` says what);
                 ## 2 something whose owner is not known (`b` says what); 3 something another
                 ## check answers for (a counted object, a pointer into a local). With `cKey`: handed
                 ## out through that out-parameter of a function declared `@owns(*p)`.
    ikInitWrite  ## INIT (definite-assignment): the local `aKey` becomes DEFINITELY ASSIGNED
                 ## here — a plain `v = …`,
                 ## a compound `v += …` (after its read), `v++`, or `&v` (address taken; a
                 ## callee may initialise it, so koichiro assumes assigned — conservative toward
                 ## no false positive). Adds it to the assigned-set.
    ikVariantAccess ## TYPE-CONFUSION sink: a read/write of a tagged-union member declared
                 ## `@variant(member : tag == value)` — `aKey`/`a` = the member, `bKey`/`b` = the
                 ## discriminant (tag) field, `off` = the value the tag must equal for this member
                 ## to be the active variant. In typecheck-covered scope the pass requires the tag
                 ## to be PROVEN `== value` on the path (an `if (tag == value)` guard); accessing a
                 ## variant whose tag was not checked is TYPE_CONFUSION (default-red — reading the
                 ## wrong union member). The C analogue of a Rust enum's checked discriminant.
    ikInitRead   ## INIT sink: a READ of the local `aKey` (declared without an initializer).
                 ## In init-covered scope the pass requires it to be in the assigned-set on
                 ## every path reaching here; a read of a not-definitely-assigned local is
                 ## USE_OF_UNINITIALIZED (default-red — an indeterminate value / wild pointer).
    ikGuardedAccess ## CONCURRENCY sink: a read/write of a field declared
                 ## `@guarded_by(field: lock)` — `aKey`/`a` = the accessed field, `bKey`/`b` =
                 ## the lock that must be HELD. In thread-safe-covered scope the concurrency
                 ## pass requires `bKey` to be in the held-set on this path; an access without
                 ## the lock held is UNGUARDED_ACCESS (default-red — a data race). koichiro confirms
                 ## a lock is demonstrably held, never that one is unnecessary. No-op elsewhere.
    ikRequiredLockCall ## CONCURRENCY sink: a call to a callee declared `@requires_lock(m)` —
                 ## `a` = the callee name (for the message), `b` = the required lock's display.
                 ## The lock-balance pass requires `b` to be held (by display) on EVERY path to
                 ## the call; a call without it held is REQUIRED_LOCK_NOT_HELD (default-red — the
                 ## callee touches data the caller must have locked). A cross-function lock
                 ## precondition, the held-state analogue of `@frees`. No-op for other passes.
    ikIndirectCall ## CONCURRENCY sink (v3 stage 4): a call THROUGH a function pointer. `a` = the
                 ## pointer's display (for messages); `aKey` = "T" if the pointer has a declared
                 ## `@calls(...)` target set, "" if not; `b` = the ";"-joined lock DISPLAYS the
                 ## declared targets are `@acquires`-declared to take (for the order check). In a
                 ## `@threadsafe` scope the lock-balance pass gates it: NO declared targets while a
                 ## lock is held is UNDECLARED_INDIRECT_CALL (default-red — the callee's lock
                 ## behaviour is unverifiable, so a deadlock cannot be ruled out; resolve by declaring
                 ## `@calls`, NOT by `@unsafe`); with targets, acquiring one of their locks in the
                 ## reverse of a declared `@lock_order` is LOCK_ORDER_VIOLATION (AB-BA via the
                 ## callback). No-op for the other passes.
    ikFnAssign   ## CONCURRENCY sink (v3 stage 4): an assignment `fp = f` / `fp = &f` where `fp` has
                 ## a declared `@calls(...)` set and `f` is NOT in it — the front-end emits this ONLY
                 ## on a violation (the annotation-vs-implementation check, computed with the target
                 ## set in scope). `a` = the pointer's display, `b` = the offending function name. In
                 ## a `@threadsafe` scope this is UNDECLARED_FN_TARGET (default-red): the pointer may
                 ## call a function outside its declared set, so an indirect call through it cannot be
                 ## resolved. Add `f` to `@calls` or don't assign it.
                 ## `off` 1: what is stored cannot be checked against the set (`b` says what);
                 ## `off` 2: an indirect call through `a`, whose set is broken (`b` says where).
                 ## Reported by the ownership check and by the lock check alike: both rely on the set.
    ikGuardedEscape ## CONCURRENCY sink: the ADDRESS of a `@guarded_by` field is taken (`&c->data`),
                 ## so a pointer to the guarded data escapes the lock's reach — accesses through it
                 ## cannot be verified against the held-set (an alias can race after the lock is
                 ## dropped). `aKey`/`a` = the field. In a thread-safe scope this is GUARDED_ESCAPE
                 ## (default-red, unconditional — held or not): keep the access inline under the lock,
                 ## or declare a contract. The sound analogue of UNCONTRACTED_ESCAPE. No-op elsewhere.
                 ## Here and on the other field instructions below, `cKey` = the variable the object
                 ## is reached through, which an `@unshared` declaration can name.
    ikSharedUndeclared ## CONCURRENCY sink: an access to a field whose struct also holds a lock, with
                 ## nothing declared about the field. `aKey`/`a` = the field, `b` = the lock's name.
                 ## UNDECLARED_SHARED_FIELD in thread-safe scope.
                 ## `b` = "" when the struct holds no lock, or for a variable (`off` = 1) every thread
                 ## can reach; `bKey` = the type then, which is asked about once per function.
    ikConfinedUse ## CONCURRENCY sink: an access to an object of a type declared `@confined`: it
                 ## must not have been given to another thread through `cKey` before.
    ikConfinedShared ## CONCURRENCY sink: an object of a `@confined` type (`b`) is passed to a new
                 ## thread. `a` = the argument.
    ikUnsharedCall ## CONCURRENCY sink: a call to a function (`a`) that declares its parameter or
                 ## global `@unshared`. `b` = what is passed for it, `cKey` = its variable.
    ikThreadStart ## CONCURRENCY: a thread is started and given the object of the variable `aKey`.
                 ## `bKey` = the variable its handle is stored in ("" = one that is not followed),
                 ## `a` = the object for messages, `off` = 1 when it lives in this function's
                 ## frame, `off2` = 1 when one thread at a time may have it, `off3` = 1 on the first
                 ## object of one start.
    ikThreadJoin ## CONCURRENCY: the thread whose handle is in `bKey` has ended.
    ikLentUse    ## CONCURRENCY sink: a local variable is used that a thread may have been given.
                 ## `bKey` = the loop whose index selects the element used, when each thread
                 ## started by that loop is given an element of its own (also on ikThreadStart).
    ikLentRound  ## CONCURRENCY: the loop `bKey` begins another iteration.
    ikPtrLoad    ## CONCURRENCY: the pointer `aKey` (`a`) is given the value of protected data:
                 ## `off` 0 = of the field `cKey` (`b`), which the lock `bKey` guards; 1 = of a
                 ## `@set_once` field; 2 = of something whose origin is not known; 3 = of what the
                 ## pointer `bKey` may point to. `off2` = 1 adds to
                 ## what it may point to, instead of replacing it.
    ikPtrUse     ## CONCURRENCY sink: what the pointer `aKey` (`a`) points to is used; `off` = 1 for a
                 ## write, 2 when it is handed to something that may keep it.
    ikPtrTaken   ## CONCURRENCY: the field `cKey` is given another value: what it held before is no
                 ## longer found through it.
    ikLockUnknown ## CONCURRENCY sink: `b` acquires or releases a lock named by an expression that
                 ## koichiro does not follow: nothing about that lock can be checked.
    ikLockCall   ## CONCURRENCY: a call that may change which object a path through a field leads
                 ## to: a lock held through one is not known to be the same lock afterwards.
    ikSetOnceAccess ## CONCURRENCY sink: an access to a `@set_once` field. `off` = 1 for a write, or
                 ## for a pointer handed out that can write it: SET_ONCE_WRITTEN; 0 for a read.
    ikLockRebind ## CONCURRENCY: the pointer `aKey` is given a new value — the one of the variable
                 ## `bKey`, or an unknown one (""). A lock held through the old value is not the
                 ## lock the new one leads to.
    ikUnsharedStart ## CONCURRENCY: the object `aKey` designates is reachable by this thread only,
                 ## as declared by `@unshared`.
    ikUnsharedEnd ## CONCURRENCY: the object `aKey` designates may be shared from here on: it was
                 ## handed to a new thread, or stored where another one can find it.

const
  rcSlotMark* = "\x03"   ## starts the designator key of a stored pointer
  rcTokSep* = "\x1f"     ## separates the tokens of such a key
  rcBind* = 1        ## `a` (aKey) := a value. off2 0: the pointer `bKey` designates; 1: a
                     ## fresh share (the result of an `@owns` function); 2: a new allocation
                     ## whose counter is not set yet; 3: a pointer that comes with no share
                     ## (`bKey` = the stored pointer it was read from, if any); 4: null
  rcAcquire* = 2     ## the retain function is called on `aKey`
  rcRelease* = 3     ## a share of `aKey` is given up. off2 0: by the release function;
                     ## 1: handed to `b`, which takes it over; 2: returned to the caller
  rcUse* = 4         ## the object `aKey` points to is used (`b` says how). off2 1: by being
                     ## passed to a function that may run any code while it uses it
  rcStore* = 5       ## the stored pointer `aKey` := `bKey` ("" = null); a share moves there
  rcCall* = 6        ## a call to `b` that may run any code. `a`: the variable it deallocates,
                     ## if it is a deallocator; `cKey`: the names its arguments mention
  rcStep* = 7        ## the counter of `aKey` changes by off2
  rcSet* = 8         ## the counter of `aKey` is assigned off2 (-1: not a constant)
  rcDealloc* = 9     ## the object `aKey` points to is deallocated by `b`
  rcUnmodeled* = 10  ## something the pass does not follow (`a` says what). off2 1: only
                     ## where the storage named `b` may already hold a pointer
  rcKill* = 11       ## the variable named `a` is assigned: stored pointers named through it
                     ## are other locations from here on
  rcUnproven* = 12   ## `a` is passed to `b`, which has no body here and no contract
  rcFreshBase* = 13  ## the variable named `a` holds storage no pointer has been stored into
                     ## yet. off2 1: an automatic aggregate, gone when the function returns

  rcMovedOut* = 14   ## the automatic aggregate named `a` is returned or copied out whole:
                     ## what it holds leaves with it
  rcHolderFreed* = 15 ## `a` is deallocated by `b`, and the storage holds pointers to counted
                     ## objects. cKey: the places in it that hold one, separated by
                     ## rcPathSep, each as the tokens that name it; a place that ends in `[`
                     ## stands for the elements of an array or table
  rcPathSep* = "\x1e"
type
  StmtKind* = enum stInstr, stIf, stLoop, stSwitch, stLabel, stTry

  Stmt* = ref object
    line*: int
    case kind*: StmtKind
    of stInstr:
      ik*: InstrKind
      a*, b*: string       ## operands: variable *display* names / resource name
      aKey*, bKey*: string ## stable identity keys for a/b (e.g. clang USR).
                           ## Empty => identity is the display name (mini-format).
      cKey*: string        ## a THIRD operand key, used by ikEstablishCheck for the
                           ## RHS term of a SET-form `@maintains` write (""=pure
                           ## constant, "@opaque"=unreadable RHS, else a variable/field
                           ## key compared against bKey to see if `rhs = size ± off`).
      off*: int            ## interior offset
      off2*: int           ## SPATIAL (ikIndex): the index/length expression's constant
                           ## offset from the tracked value — `buf[i + k]` carries k, so
                           ## the bound on `i` must cover `i + k` (need `i < size - k`).
      off3*: int           ## SPATIAL (ikIndex, SYMBOLIC buffer only): the buffer's size
                           ## offset — it holds `bKey + off3` elements (a declared
                           ## `@counted_by(buf: mask + 1)` gives off3 = 1, the power-of-two
                           ## ring-buffer idiom). The covering check needs `effOff + j <=
                           ## needOff + off3`. 0 for a plain `malloc(n)` buffer.
    of stIf:
      thenBody*: seq[Stmt]
      elseBody*: seq[Stmt]
      landingId*: int        ## > 0: the condition is a `setjmp`, and this is landing site N (at
                             ## any depth of the body) —
                             ## one branch runs when it first returns (0), the other each time
                             ## a longjmp returns into it. The latter is analysed from the
                             ## states of every call that may jump here, after the function.
      landingThen*: bool     ## the THEN branch is the one a longjmp lands in
      condKey*: string     ## if the condition is a null-test of a var: its key ("" = none)
      condDisp*: string    ## display name of that var
      condThenNonNull*: bool ## true: the THEN branch implies the var is non-null
      nonNullThen*, nonNullElse*: seq[tuple[key, disp: string]]
                             ## every pointer a COMPOUND condition proves non-null on that
                             ## branch: `if (a != NULL && b != NULL)` proves both on THEN,
                             ## `if (a == NULL || b == NULL) return;` proves both on the
                             ## fall-through. The single-test `condKey` above carries the
                             ## null side too (it discharges an owned-but-null pointer); a
                             ## compound condition cannot say WHICH operand is null, so only
                             ## the non-null facts are recorded — knowledge that only ever
                             ## adds checking. C guards the allocation of several buffers in
                             ## exactly this shape, and without it every later use of them
                             ## was a possibly-null dereference.
      tagFacts*: seq[tuple[key: string, value: int, onThen: bool]] ## TYPE-CONFUSION: each
                             ## `tag == value` equality the condition proves, per branch (a guard
                             ## `if (n->tag == 0)` proves `(n->tag, 0)` on its THEN branch). The
                             ## type-confusion pass uses these to know a variant member is safe.
      condBounds*: seq[BoundEffect] ## SPATIAL: every relational bound the condition places
                             ## on a value, per branch. A compound `&&` contributes one
                             ## effect per conjunct (`if (i >= 0 && i < n)`); a single
                             ## relational contributes the THEN bound and the negated ELSE
                             ## bound (so `if (x >= N) return;` validates the fall-through).
      predKey*: string       ## CORRELATED BRANCHES: the STABLE scalar this condition tests —
                             ## a local or parameter the function never assigns and never takes
                             ## the address of, so its value cannot change between two tests of
                             ## it. Empty when the condition is anything else (a call, a mutable
                             ## variable, a field a callee could change), which is most of them.
      predThenNonZero*: bool ## true: the THEN branch is the one where `predKey` is non-zero
                             ## (`if (x)`); false: THEN is where it is zero (`if (!x)`).
      condLockKey*: string   ## CONCURRENCY: a `trylock` whose SUCCESS branch holds this lock
                             ## (its identity key). "" = none. trylock returns 0 (success, lock
                             ## HELD) or nonzero (failure) — so it is a CONDITIONAL acquire,
                             ## recognised here via the `if` condition rather than as an
                             ## unconditional ikLockAcquire. The concurrency / lock-balance passes
                             ## add it to the held-set of the SUCCESS branch only.
      condLockDisp*: string  ## display name of that lock (for messages)
      condLockOnThen*: bool  ## true: success (lock HELD) is the THEN branch (`trylock()==0` /
                             ## `!trylock()`); false: success is the ELSE / fall-through
                             ## (`trylock()!=0`, or bare `if(trylock())` — nonzero = failure).
      condPtrL*, condPtrR*: string ## CONCURRENCY (v3 stage 3, same-class order): the USRs of the two
                             ## pointer variables compared in the condition (`if (a < b)`); "" = no
                             ## pointer comparison. Establishes a canonical address ordering per branch
                             ## so that locking two same-class instances in that order is legal.
      condPtrOp*: string     ## the comparison operator relating L and R ("<", ">", "<=", ">="). On the
                             ## THEN branch it holds as written; on the ELSE branch its negation holds
                             ## (for DISTINCT instances `!(a<b)` ⇒ `b<a`).
    of stTry:
      tryBody*: seq[Stmt]       ## `try { ... }`: every unwinding exit inside it (a throw, a
                                ## may-throw call) lands in the handlers, not the function exit
      handlers*: seq[seq[Stmt]] ## one body per `catch` clause — alternatives entered from the
                                ## JOIN of those unwinding exits
      handlerTypes*: seq[string] ## per handler: the caught type, canonical and stripped of
                                ## const / reference (`catch (const T&)` -> `T`), or "..." for
                                ## `catch (...)`. A deposit from a literal `throw e` carries e's
                                ## type and is consumed by the first handler naming EXACTLY it;
                                ## a deposit from a may-throw call carries none and reaches every
                                ## handler; whatever no handler consumes propagates
    of stLoop:
      loopBody*: seq[Stmt] ## a for/while/do body (the init/cond/inc are lowered
                           ## around it). Analyzed for in-body effects; cross-
                           ## iteration ownership is a discipline concern (@arena).
      doWhile*: bool       ## the body runs AT LEAST ONCE (a do-while, a `while (1)` / `for (;;)`,
                           ## or a restructured `@goto_backward` goto-loop): the loop exits only
                           ## via a break (the cond-false-after-iteration), never a 0-trip head,
                           ## so the post-loop state excludes the entry — avoids a false 0-trip leak.
      contExits*: bool     ## a `continue` in this body jumps to a test that MAY be false, so it
                           ## is an EXIT edge as well as a back edge. True for a bottom-tested
                           ## `do … while (cond)`; false when the controlling test is a non-zero
                           ## constant (`while (1)`), where `continue` always re-enters the body.
                           ## Only consulted when `doWhile` is set — otherwise the loop exits at
                           ## the head, which already joins every continue.
      headerAt*: int       ## index in `loopBody` where the loop header's own statements (the
                           ## condition's and the increment's effects) start. A `continue`
                           ## jumps there, not to the end of the loop.
      tailAt*: int         ## reference-count bodies only: where the statements a `continue`
                           ## jumps to start (a `for`'s increment, a `do`'s condition)
      noBackEdge*: bool    ## the body runs AT MOST ONCE: `do … while (0)`, the standard C
                           ## multi-statement macro wrapper. There is no second iteration, so no
                           ## fixpoint over the back edge — without this the release in a
                           ## `do { … free(p); } while (0)` read as a double free of itself.
      whileNull*: seq[tuple[key, disp: string]] ## the pointers the test holds null for the body
                           ## to run again (`while (!p) p = malloc(n);`): on the way back to it
                           ## they own nothing. With the test on top, on the first turn as well.
    of stSwitch:
      cases*: seq[seq[Stmt]] ## one body per case group: what runs when control enters at
                             ## its label — the group's own statements, followed by those of
                             ## every group it falls through into (a group that may reach its
                             ## end runs the next; see `mayFallOff`). Analyzed as independent
                             ## branches from the switch entry (may-set merged, plus the entry
                             ## state for the no-match path). A group run through from another
                             ## shares its statements with that case.
      hasDefault*: bool      ## a `default:` label exists — then there is no
                             ## no-match fall-through path.
      switchKey*: string     ## TYPE-CONFUSION: the discriminant the switch is on, if it is a
                             ## member-ref field (`switch (n->tag)` -> the `n->tag` key); "" else.
      switchDisp*: string    ## display name of the discriminant
      switchPredKey*: string ## CORRELATED BRANCHES: the STABLE scalar this switch is on (see
                             ## `predKey` on stIf). Separate from `switchKey`, which the
                             ## type-confusion pass owns and which only ever names a discriminant
                             ## FIELD: widening that one would change what that pass sees.
      caseValues*: seq[int]  ## TYPE-CONFUSION: parallel to `cases` — the single constant value a
                             ## case group's label proves (`case 0:` -> 0), so `n->tag == 0` is
                             ## known in that body. low(int) for default / multi-label (fall-through)
                             ## / non-const groups (no single proven value).
      switchLandingId*: int  ## > 0: the switch is on a `setjmp` (`switch (setjmp(b))`), landing
                             ## site N. Its first return (0) enters the cases marked in
                             ## `caseFirst`; a longjmp's return (non-zero) the cases marked in
                             ## `caseLanding`, analysed after the function from the states of the
                             ## calls that may jump here. A case run on both is present twice,
                             ## once lowered for each.
      caseFirst*: seq[bool]  ## parallel to `cases` (landing sites only)
      caseLanding*: seq[bool] ## parallel to `cases` (landing sites only)
      firstNoMatch*: bool    ## 0 matches no case label and there is no `default:`
      landingNoMatch*: bool  ## a non-zero value may match no case label (no `default:`)
    of stLabel:
      labelName*: string     ## a `goto` target. A JOIN point: the engine merges the
                             ## fall-through state with every ikGoto state targeting it
                             ## (join-merge). A jump forward to a label of a block the goto
                             ## stands in is modelled; any other is refused.

  BoundEffect* = object
    ## SPATIAL: one bound a condition places on a value. By default an UPPER bound
    ## normalised to the strict form `value < limit` — CONSTANT (`value < constLimit`) or
    ## SYMBOLIC (`value < symKey + symOff`, an identity bound naming a buffer's allocation
    ## count — `symOff` folds strictness and any `±k`). When `isLower`, it is instead a
    ## CONSTANT LOWER bound `value >= constLimit` (`i >= 0` from a guard / loop condition /
    ## negated `i < 0`), used to discharge the signed-index lower-bound requirement.
    ## When `isNeq`, it is instead a DISEQUALITY `value != constLimit` (`if (x != -1)`): it
    ## RAISES a known lower bound of exactly `constLimit` to `constLimit + 1` on its branch
    ## (a `!= c` only improves the lower bound when the value is already known `>= c`, e.g. a
    ## declared `@invariant(field >= -1)`). It asserts no bound on its own — sound.
    ## Applied to the THEN branch when `onThen`, else the ELSE branch.
    key*: string        ## the bounded value's key
    onThen*: bool       ## true: holds on the THEN branch; false: on the ELSE branch
    isLower*: bool      ## true: a LOWER bound `value >= constLimit`; false: an upper bound
    isNeq*: bool        ## true: a DISEQUALITY `value != constLimit` (lifts a known `>= c`)
    isConst*: bool      ## a constant bound (constLimit) vs a symbolic one (symKey + symOff)
    constLimit*: int    ## value < constLimit (upper) / value >= constLimit (when isLower)
    symKey*: string     ## value < symKey + symOff      (when not isConst)
    symDisp*: string    ## display name of the bound identifier
    symOff*: int        ## the offset added to the symbol in the normalised bound
    # OVERFLOW-SAFETY (spatial soundness). A guard whose arithmetic can WRAP at runtime is
    # credited in ℤ but is not sound under wraparound; these carry that hazard to the sink,
    # which drops coverage for the accesses the wrap actually exposes (see analyze.nim).
    wrapVar*: bool      ## the UNTRUSTED-variable side carried a positive offset `var + gk`:
                        ## `var + gk` can misbehave near the type extreme, so the ℤ bound is
                        ## unsound. UNSIGNED: `var + gk` wraps to a small value that the check
                        ## catches, so the bound is still sound for an access at EXACTLY `gk`
                        ## (only `j < gk` is exposed). Sink refuses when `j < wrapGuardOff`.
    wrapGuardOff*: int  ## `gk` — the positive offset on the variable side (when wrapVar)
    wrapVarStrict*: bool ## the variable side is SIGNED (option B): `var + gk` overflow is UB,
                        ## and for `var` near INT_MAX it wraps to INT_MIN — a large NEGATIVE
                        ## that passes `< limit` yet indexes far out of range. Unlike the
                        ## unsigned wrap (which lands at 0, in range) there is NO safe access
                        ## offset, so the sink refuses EVERY access (`j <= wrapGuardOff`),
                        ## including the `j == gk` neighbour form. Whether `var + gk` overflows
                        ## is an unverified property of an untrusted value — default-red.
    wrapLimNeed*: int   ## the LIMIT side carried a negative offset `sym - k` (unsigned sym):
                        ## `sym - k` UNDERFLOWS to a huge value when `sym < k`, making the
                        ## bound vacuous. Sink requires the companion `sym >= wrapLimNeed`
                        ## (a tracked lower bound) on the path; 0 = no limit-side hazard.
    needsLtCompanion*: bool ## the overflow-SAFE two-variable idiom `sym - key >= k` (the
                        ## parser "remaining bytes" check): bounds `key` by `sym` with headroom
                        ## `k`, keeping the arithmetic off the untrusted `key`. But `sym - key`
                        ## UNDERFLOWS when `key > sym` (unsigned), so it is creditable only when
                        ## a sibling conjunct establishes `key <= sym` (`p < end`). Resolved in
                        ## the frontend (reconcileHeadroom) — cleared when a companion is found,
                        ## the whole bound dropped otherwise; never reaches the analyzer set.

  CountedDecl* = object
    ## `@refcounted <Type> { count: f, retain: r, release: d, destroy: x }` — a type whose
    ## objects are shared by counting references. `count` is the counter field, `retain` the
    ## function that takes one more share, `release` the one that gives a share back and frees
    ## the object when none is left, `destroy` (optional) a helper the release function hands
    ## the object to at that point.
    typeName*, count*, retain*, release*, destroy*: string
    line*: int

  Resource* = object
    ## A declared logical resource (registry entry). The scoped, project-unique
    ## name (e.g. "lib::image") keys the registry; size/free/owner bind to it.
    name*: string
    sizeId*: string
    freeId*: string      ## the resource's PRIMARY release, named in messages
    freeIds*: seq[string] ## every release the resource accepts. A family legitimately has
                         ## several entry points — one allocator with typed destroy wrappers
                         ## around it (ImageMagick allocates a KernelInfo with
                         ## `AcquireQuantumMemory` and releases it with `DestroyKernelInfo`,
                         ## whose own body calls `RelinquishMagickMemory`) — and declaring them
                         ## all is what keeps WRONG_DEALLOCATOR a real check instead of a
                         ## complaint about the second name on the list.
    allocIds*: seq[string]  ## the entry points that PRODUCE this resource (`@allocator`'s
                         ## `alloc:` / `@arena`'s `create:`). Empty for a per-site `@mem`,
                         ## which hangs on one allocation rather than naming a family. Kept
                         ## so the alloc -> free pairing can be PUBLISHED (`--emit-contracts`):
                         ## a consumer that only learns the deallocators cannot tell which
                         ## call handed it the obligation.
    reallocIds*: seq[string] ## the family's resize entry points (`realloc:`)
    nullingFreeIds*: seq[string] ## the subset of `freeIds` declared `free_returns_null:` —
                         ## releases that hand back NULL, so `p = release(p)` leaves p owning
                         ## nothing instead of reading as a double free
    ownerId*: string
    linkId*: string      ## `link: <field>` — this resource is a NODE of an intrusive
                         ## collection whose elements are chained through that field
                         ## (`cur->next`). Declaring it is what lets koichiro read a walk
                         ## (`cur = cur->next`) as another element of the same collection
                         ## instead of an object it cannot place, and what makes a release
                         ## in the walk an ELEMENT removal rather than a release of "the"
                         ## resource. Empty = an ordinary single-object resource.
    declLine*: int

  CallKind* = enum
    ## How a call participates in the *ownership* flow (only calls that pass a
    ## tracked owned/borrowed pointer are recorded — the adoption unit is a flow).
    ckKnown        ## a libc deallocator / known-safe borrow (free / printf / …):
                   ## an ownership op, but not a user function to cover (flow leaf)
    ckContracted   ## a user callee with a declared @frees / @moves / @borrows
                   ## contract — the caller trusts that contract (modular trust).
                   ## If the callee's body is not itself covered, it is the
                   ## *trusted frontier*: GREEN here rests on an unverified body.
    ckUncontracted ## an uncontracted boundary (UNCONTRACTED_ESCAPE): the caller
                   ## cannot be GREEN until a contract / region / @unsafe resolves it

  CallEdge* = object
    callee*: string  ## the called function's name (a user function or a known libc op)
    symbol*: string  ## which function that is, where the front end knows (`Func.symbol`): two
                     ## overloads, or the methods of two classes, share a name
    unsettled*: bool ## which function runs is not known where the call is written (a virtual
                     ## call, a pointer to member): no function's verdict stands for it
    line*: int       ## the call site line
    kind*: CallKind

  ImportDecl* = object
    ## What one file takes a function defined ELSEWHERE to do with its arguments and its result:
    ## the contract the calls in this file were lowered under. In C both sides read one header,
    ## so they cannot disagree; a description written for another language states its side
    ## separately, and the two are compared when both files are analysed together.
    name*: string
    line*: int
    params*: seq[tuple[index: int, contract: string]]  ## by position, 0-based
    ownsReturn*: bool

  Func* = object
    ## One C/C++ function: its lowered body plus its declared signature contract.
    name*: string
    symbol*: string              ## what identifies it among functions of the same name. Empty
                                 ## where the front end gives none: the name is all there is
    file*: string                ## the translation unit it was defined in (project coverage)
    isStatic*: bool              ## `static` / anonymous-namespace linkage: invisible to other
                                 ## TUs, so a project merge must key it per file, never by name
    body*: seq[Stmt]
    freesParams*: seq[tuple[key, disp: string]] ## params declared `@frees` (must free them)
    ownsReturn*: bool            ## `@owns`: the return value carries an obligation
    paramContracts*: seq[tuple[index: int, contract: string]]
                                 ## the contracts of its parameters BY POSITION (`frees`,
                                 ## `borrows`), for comparing with what another file takes the
                                 ## function to do. The analysis of the body does not read it.
    nothrow*: bool               ## `@nothrow`: no exception may leave the body
    mustUse*: bool               ## `@must_use`: discarding the return is a finding
    line*: int                   ## declaration line (for contract diagnostics)
    calls*: seq[CallEdge]        ## ownership-relevant call edges (for per-flow coverage
                                 ## + trusted-frontier)
    invariants*: seq[tuple[fieldKey, sizeKey, sizeDisp: string, symOff: int]]
                                 ## INVARIANT (slice 5+): the declared `@invariant`s in scope
                                 ## for this function — a PROTECTED field key, the size operand
                                 ## it is bounded by (key + display), and `symOff` folding the
                                 ## relation to a strict upper bound (`field < sizeKey + symOff`:
                                 ## 1 for `<=`, 0 for `<`). The spatial pass CHAINS through these
                                 ## at an index sink: `i < field` ∧ `field < size` ⟹ `i < size`,
                                 ## greening `buf[i]` when `buf` is `@counted_by(size)`. The
                                 ## invariant is trusted here because slices 2-4 made every write
                                 ## to the field guarded/established (or RED).
    lowInvariants*: seq[tuple[fieldKey: string, lowConst: int]]
                                 ## INVARIANT (C2): the declared LOWER invariants in scope —
                                 ## a PROTECTED field key known `>= lowConst` (`toksuper >= -1`).
                                 ## At an index sink the field's known lower bound includes this
                                 ## (function-wide, like the upper invariant), discharging the
                                 ## signed-index lower-bound requirement once a `!= c` / `>= 0`
                                 ## guard lifts it. Trustworthy via the same write-barrier:
                                 ## every write preserves it (ikLowInvariantCheck) or is RED.
    copyGaps*: seq[tuple[cls, what: string, line: int]]
                                 ## RULE OF THREE: every place in this function that COPIES an
                                 ## `@raii` class which has no such copy operation of its own. The
                                 ## compiler's implicit member-wise copy hands the two objects the
                                 ## same pointer, and both destructors release it. Recorded at the
                                 ## copy rather than on the class, because a class that can be
                                 ## copied wrongly but never is has no double free.
    countBody*: seq[Stmt]        ## REFERENCE COUNTING: the function's `ikCount` events, with its
                                 ## branches, loops, switches and labels kept. Empty when the
                                 ## function touches no pointer to a `@refcounted` type.
    countRole*: int              ## 1: the retain function of a counted type; 2: its release
                                 ## function; 3: its destroy helper; 0: any other function
    countSubject*: tuple[key, disp: string] ## ... the parameter that role is about
    countParams*: seq[tuple[key, disp: string, takes: bool]] ## parameters that point to a
                                 ## counted type; `takes`: declared to take over a share
                                 ## (`@frees` / `@moves` / `@adopts`), otherwise borrowed
    countScoped*: HashSet[string] ## names of its automatic aggregates
    countEnded*: seq[seq[string]] ## the places holding pointers to counted objects inside the
                                 ## object whose lifetime this function ends (a destructor):
                                 ## each as the token spellings that may name it in the body
    countEnd*: int               ## the line its body ends at: where it returns without a
                                 ## `return` statement
    countTypes*: Table[string, string] ## designator key -> the counted type it points to
    selfAssignCls*: string       ## SELF-ASSIGNMENT: on an `@raii` class's `operator=` that
                                 ## releases a member and afterwards reads the source, with no
                                 ## guard comparing the source against `this` — the class name.
                                 ## `x = x` is legal C++, and on that path the read is of memory
                                 ## the operator just freed. Empty when the operator is safe
                                 ## (guarded, or reading before releasing).
    acquiresLocks*: seq[tuple[key, disp: string]]
                                 ## CONCURRENCY (lock-balance): locks this function is declared to
                                 ## leave HELD at every exit (`@acquires`) — an intentional hand-off
                                 ## to the caller, NOT a leak. Verified: a lock so declared must be
                                 ## provably held on every exit path (else LOCK_NOT_ACQUIRED).
    releasesLocks*: seq[tuple[key, disp: string]]
                                 ## CONCURRENCY (lock-balance): locks the caller's contract holds at
                                 ## ENTRY (`@releases`) — seeded into the held-set; the function must
                                 ## release each before it returns (a still-held one is LOCK_LEAKED).
    callsUnshared*: bool         ## CONCURRENCY: calls a function that declares `@unshared`: those
                                 ## calls are checked whether or not this function opted in
    unsharedKeys*: seq[tuple[key, disp: string]]
                                 ## CONCURRENCY: the objects it declares `@unshared`: still so when
                                 ## it returns, since its callers go on relying on it
    requiresLocks*: seq[tuple[key, disp: string]]
                                 ## CONCURRENCY: locks the caller holds for the whole call
                                 ## (`@requires_lock`): held at entry, and checked at each call.

  ContractPackage* = object
    ## `@contracts_for <library> { version: …, requires: NAME=VALUE … }` — the identity of a
    ## set of contracts shipped for a library, and the build conditions they were written
    ## against. A contract overlay is useless to a consumer without this: contracts describe a
    ## particular version built a particular way, and "these contracts apply here" is a claim
    ## like any other — declared, then checked as far as it can be.
    ##   * `version` is DECLARED only. koichiro cannot read a library's version out of the source,
    ##     so it is reported as declared and never as verified.
    ##   * `requires` IS checked, against the compile line koichiro was given: a requirement the
    ##     build contradicts is an error (the contracts may not describe this build at all), one
    ##     the compile line does not mention is reported as unverified, never as satisfied.
    name*, version*, file*: string
    line*: int
    requires*: seq[tuple[name, value: string]]
    mismatched*: seq[string]     ## "NAME: wanted X, build has Y"
    unverified*: seq[string]     ## requirement names the compile line does not settle

  ContractDecl* = object
    ## ONE ownership contract koichiro resolved onto ONE function declaration, recorded so the
    ## contract *surface* of a library can be published (`koichiro --emit-contracts`) next to
    ## what koichiro was actually able to verify about the implementation behind it.
    ##
    ## Both declaration forms land here — the inline `@frees(p)` above a prototype and the
    ## by-name `@contract F { frees: p }` from an overlay — because a consumer reading the
    ## published set should not be able to tell (and should not care) which form the library
    ## author used; what it must be able to tell is whether the implementation was checked,
    ## which is what `hasBody` feeds.
    fn*: string        ## the key the contract is stored under (`Class::method` for a member)
    effect*: string    ## the contract keyword as declared (`@frees`, `@owns`, `@must_use`, …)
    param*: string     ## the parameter it names, as written (`p`, `$1`, `*p`, `p->f`);
                       ## empty for the whole-function forms (`@owns`, `@must_use`, `@nothrow`)
    positions*: seq[int] ## the parameter's position, from 0. Empty when the contract names
                       ## something behind a parameter (`*p`, `p->f`), which a caller in another
                       ## file does not apply
    symbol*: string    ## the identity of the declaration (its USR), the same in every file
    at*: string        ## `param` by position, as another file can name it: `$1`, `*$1`, `$1->f`
    external*: bool    ## the function can be called from another file
    file*: string      ## the declaration the contract binds to
    line*: int
    hasBody*: bool     ## this run saw an IMPLEMENTATION of the function, not just a prototype.
                       ## A contract whose body koichiro never saw can only ever be published as
                       ## *declared* — there is nothing here to have verified it against.
    viaOverlay*: bool  ## declared by `@contract F { … }` in a comment-only overlay rather than
                       ## inline above the declaration. Recorded because it says who wrote the
                       ## contract — the library, or a consumer annotating from outside.

  Advisory* = object
    ## A note the deterministic engine does NOT decide — it carries an intent
    ## (lock discipline, lock order, acquire/release, freeform) that a human or
    ## an AI reviewer must verify against the code. Emitted as an advisory-
    ## severity finding; never gates.
    line*: int
    code*: string
    msg*: string

  EffectCall* = object
    symbol*, name*, file*: string
    line*: int
    indirect*: bool
    pointer*: string             ## an indirect call: the symbol of the function pointer it goes
                                 ## through — a struct field, a variable or a parameter — when the
                                 ## callee expression names one; "" otherwise
    fnArgs*: seq[tuple[pos: int, kind: char, symbol: string]]
                                 ## the arguments of function-pointer type: `f` a function named
                                 ## directly (its symbol), `p` a function-pointer parameter of the
                                 ## calling function passed on (its symbol), `n` a null pointer
                                 ## constant, `o` anything else
    constants*: seq[tuple[pos: int, kind: char, value: string]] ## its constant arguments, where
                                  ## they say what the callee does: 's' a string, 'i' an integer,
                                  ## 'v' a global variable by name (`stdout`)

  EffectFunction* = object
    protocolOwner*: string       ## enclosing definition for a required compound block
    protocol*: JsonNode         ## ordered source protocol tree; JSON has structural equality
    symbol*, name*, file*: string
    first*, last*: int
    nameLine*: int               ## line of the function's name, where compilers locate the function
    calls*: seq[EffectCall]
    unsupported*: seq[tuple[line: int, reason: string]]
    params*: seq[tuple[symbol: string, fn: bool]] ## its parameters; `fn`: of function-pointer type
    external*: bool              ## external linkage: it can be called from outside the sources
    addressTaken*: seq[string]   ## functions named in its body other than as the callee of a call
    pointerStores*: seq[tuple[target: string, kind: char, symbol: string]]
                                 ## what its body assigns to its own function-pointer parameters
                                 ## (kinds as for `fnArgs`); `o` also when a parameter's address
                                 ## is taken, after which anything may be stored in it

  EffectUnit* = object
    targetTriple*: string
    pointerWidth*: int
    functions*: seq[EffectFunction]
    requirements*: seq[tuple[symbol, profile: string]]
    inputs*: seq[tuple[path, digest: string]]
    arguments*: seq[string]
    unsupported*: seq[string]
    cellStores*: seq[tuple[cell: string, kind: char, symbol, file: string, line: int]]
                                 ## every store of a value into a function-pointer struct field or
                                 ## variable the unit contains — an assignment or an initialiser —
                                 ## by the symbol of that field or variable (kinds as for `fnArgs`)

  Program* = object
    effects*: EffectUnit         ## complete call inventory for configured effect checks
    effectMarkers*: seq[tuple[file, profile: string, line, after: int]]
    resources*: Table[string, Resource]
    noreturnLabels*: HashSet[string] ## labels declared `@goto_noreturn` — a terminus that
                                 ## does not return (abort / exit / longjmp). A path that
                                 ## reaches it terminates, so its still-owned obligations are
                                 ## discharged (the process dies; an abort path is not a leak).
                                 ## Suppresses false leaks on error-abort paths.
    finallyLabels*: HashSet[string] ## labels declared `@goto_finally` — the convergence /
                                 ## cleanup funnel where the function's error paths merge. Opt-in
                                 ## single-funnel discipline: an exit that still owns a resource
                                 ## WITHOUT routing through the funnel is FINALLY_BYPASSED (route
                                 ## it via `goto <funnel>`). Merge completeness (double-free /
                                 ## leak at the convergence) is the inferred analysis as usual.
    source*: string              ## the file a description is about, where the functions that say
                                 ## nothing else are. Empty for a program read from its source
    described*: bool             ## the program was read from an interchange description, not
                                 ## lowered from C/C++: messages name a contract the way the
                                 ## description does (`frees`), not as a C comment annotation
                                 ## (`@frees`), and do not suggest C-only remedies
    body*: seq[Stmt]             ## mini-format single body (legacy / engine fixtures)
    funcs*: seq[Func]            ## C/C++: one entry per function (per-function analysis)
    imports*: seq[ImportDecl]    ## functions defined elsewhere, as this file takes them to be
    localPtrVars*: HashSet[string] ## USRs of automatic-storage locals whose declared type is a
                                 ## POINTER. A field allocated through one (`n = tree->root;
                                 ## n->buf = acquire()`) is stored into an object that OUTLIVES
                                 ## this frame — only the handle dies at scope exit — so it is
                                 ## not a leak here, exactly as for a pointer PARAMETER. A stack
                                 ## VALUE struct (`S s; s.buf = acquire()`) really does die, and
                                 ## still leaks its field. The two are indistinguishable in the
                                 ## field's display name, which normalises both to `->`.
    quarantined*: HashSet[int]   ## lines carrying `@unsafe` — findings here are
                                 ## suppressed (the author takes responsibility)
    counted*: Table[string, CountedDecl] ## `@refcounted` types by name
    deepFrees*: HashSet[string]  ## releases declared `frees_fields:` — a typed destroy wrapper
                                 ## that releases the object's OWNED FIELDS as well as the
                                 ## object (`DestroyThresholdMap` frees map_id / description /
                                 ## levels before the map). Without the declaration, freeing the
                                 ## container while a field still owns is a LEAK — which is the
                                 ## right default for `free(s)`, and wrong for a destructor that
                                 ## exists precisely to release the graph. Declared, not
                                 ## inferred from the name.
    escapesLines*: HashSet[int]  ## lines carrying `@escapes` — a declared ownership hand-off out
                                 ## of koichiro's view (to external code / a system boundary): the
                                 ## store's ESCAPE_UNCHECKED is suppressed (narrow, unlike @unsafe)
    reallocLines*: HashSet[int]  ## lines carrying `@realloc` — the author declares this fresh-dest
                                 ## `q = realloc(p, n)` reconciles the result with the original handle
                                 ## on the failure path (the `if (q) p = q;` idiom). koichiro cannot
                                 ## verify that reconciliation flatly (it needs the realloc-success /
                                 ## null-check correlation across a join), so it is VOUCHED here; with
                                 ## the vouch koichiro still verifies the block is freed exactly once
                                 ## (leak / double-free). Without it a fresh-dest realloc is
                                 ## REALLOC_UNVERIFIED (default-red). Self-reassign is never vouched
                                 ## by this — it is unconditionally broken (REALLOC_SELF_REASSIGN).
    reached*: seq[Func]          ## the instances of this file's templates that its functions
                                 ## call: checked for the verdict of their callers, and not
                                 ## functions of the file in their own right
    headers*: seq[Program]       ## the functions of included files, under `@koichiro` there,
                                 ## that these call: each file with its own annotations
    advisories*: seq[Advisory]   ## advisory intents for the AI/human review layer
    contractPackages*: seq[ContractPackage] ## `@contracts_for` declarations seen in this TU
    prototypes*: HashSet[string] ## the functions this file declares and does not define, by USR
    contracts*: seq[ContractDecl] ## every ownership contract resolved onto a declaration in
                                 ## this TU — the publishable contract surface (see
                                 ## `koichiro --emit-contracts`). Analysis does not read this;
                                 ## it is a record of what was declared, kept so the declared
                                 ## set can be shipped without re-deriving it from comments.
    # --- coverage / opt-in (`@koichiro`)
    coveredFuncs*: HashSet[string] ## function names opted into koichiro discipline
                                 ## (a `@koichiro` marker above the function)
    allCovered*: bool            ## a file-level `@koichiro` marker covers every function
    coveredBlocks*: seq[tuple[file: string, first, last: int]]
                                 ## `@koichiro` above a STATEMENT inside a function body covers
                                 ## that block only: adoption at the granularity a large
                                 ## function actually gets cleaned up in. The findings inside
                                 ## the line range are kept even though the function around
                                 ## them is not adopted — and the function does NOT become
                                 ## `adopted`, because the rest of it is still unchecked and
                                 ## the coverage numbers must not say otherwise.
    hasKoichiroMarker*: bool        ## any `@koichiro` marker present. When false the file is
                                 ## un-adopted: analyze treats it as all-covered (a
                                 ## single-file / fixture check), so opt-in is what a
                                 ## marker turns ON, not a global default flip.
    # --- spatial (bounds) coverage — a SEPARATE opt-in axis (`@spatial`). Independent
    # of `@koichiro` so temporal-only files are never bounds-checked (no false positives on
    # ubiquitous array indexing); a file/function opts in explicitly.
    spatialFuncs*: HashSet[string] ## functions with a `@spatial` marker
    spatialAll*: bool              ## a file-level `@spatial` marker covers every function
    # --- concurrency (lock discipline) coverage — a SEPARATE opt-in axis (`@threadsafe`).
    # Independent of `@koichiro`/`@spatial` so non-concurrent files are never lock-checked; a
    # `@guarded_by(field: lock)` access without the lock held gates only when opted in.
    concurrentFuncs*: HashSet[string] ## functions with a `@threadsafe` marker
    declaredMoves*: HashSet[int]   ## lines whose assignment gives its source up (`// @move`)
    lockSections*: seq[tuple[name, lock, data, disp, file: string, line: int]]
                                      ## what each `@lock_start` .. `@lock_end` section says: the
                                      ## data (by declaration) it uses, under which lock, for
                                      ## comparison with the other files of a project
    concurrentAll*: bool              ## a file-level `@threadsafe` marker covers every function
    lockOrder*: seq[tuple[before, after: string]] ## declared `@lock_order(a < b)` pairs (display
                                 ## names). The lock-balance pass VERIFIES the code respects them:
                                 ## acquiring `before` while `after` is already held is an AB-BA
                                 ## deadlock (LOCK_ORDER_VIOLATION) — a guarantee Rust does NOT make.
    # --- uninitialized-use (definite-assignment) coverage — a SEPARATE opt-in axis
    # (`@initcheck`). A read of a local that is not definitely assigned on every path is
    # USE_OF_UNINITIALIZED. Opt-in so existing files are never init-checked.
    initFuncs*: HashSet[string]       ## functions with an `@initcheck` marker
    initAll*: bool                    ## a file-level `@initcheck` marker covers every function
    # --- type-confusion (tagged-union discriminant) coverage — a SEPARATE opt-in axis
    # (`@typecheck`). A `@variant(member : tag == value)` member read/written without the tag
    # proven `== value` on the path is TYPE_CONFUSION. Opt-in so other files are unaffected.
    typecheckFuncs*: HashSet[string]  ## functions with a `@typecheck` marker
    typecheckAll*: bool               ## a file-level `@typecheck` marker covers every function
    # --- reference-validity coverage — a SEPARATE opt-in axis (`@refcheck`). A pointer,
    # reference or iterator into storage another object manages, used after a call that may
    # have reallocated or released that storage, is REF_INVALIDATED / REF_UNPROVEN.
    refFuncs*: HashSet[string]        ## functions with a `@refcheck` marker
    refAll*: bool                     ## a file-level `@refcheck` marker covers every function

proc mayFallOff*(body: seq[Stmt]): bool =
  ## Can control reach the end of `body`, and so run what follows it? Only a body that ends in a
  ## jump on every path cannot: a `break`, `continue`, `return`, forward `goto`, `throw` or
  ## `longjmp`, or an `if` both of whose branches end so. Anything else may fall off — an extra
  ## path, never a missing one.
  if body.len == 0: return true
  let s = body[^1]
  case s.kind
  of stInstr:
    case s.ik
    of ikBreak, ikContinue, ikReturn, ikGoto, ikThrow: false
    of ikMayLongjmp: (s.off and 1) == 0
    of ikNoReturn: s.off != 0
    else: true
  of stIf: mayFallOff(s.thenBody) or mayFallOff(s.elseBody)
  else: true

proc relined*(s: Stmt, ln: int): Stmt =
  ## A copy of `s` (and of everything nested in it) reported at line `ln`. Used when a body is
  ## SPLICED at a call site — a lambda's — so the finding names the call that ran it, the way a
  ## callee's declared effects are reported at their callsite rather than inside the callee.
  new(result)
  result[] = s[]
  result.line = ln
  case result.kind
  of stIf:
    result.thenBody = @[]
    result.elseBody = @[]
    for k in s.thenBody: result.thenBody.add relined(k, ln)
    for k in s.elseBody: result.elseBody.add relined(k, ln)
  of stLoop:
    result.loopBody = @[]
    for k in s.loopBody: result.loopBody.add relined(k, ln)
  of stSwitch:
    result.cases = @[]
    for c in s.cases:
      var nc: seq[Stmt]
      for k in c: nc.add relined(k, ln)
      result.cases.add nc
  of stTry:
    result.tryBody = @[]
    for k in s.tryBody: result.tryBody.add relined(k, ln)
    var nh: seq[seq[Stmt]]
    for h in s.handlers:
      var one: seq[Stmt]
      for k in h: one.add relined(k, ln)
      nh.add one
    result.handlers = nh
  else: discard

# The instructions that give an assignment target a NEW identity. Lowering an assignment that
# produced none of these for the target means the RHS was a shape koichiro cannot place, so the
# target is UNBOUND (ikRebind) rather than left naming what it named before; the engine uses
# the same set to decide when a handle stops being of unknown provenance.
const bindingInstrs* = {
  ikAlloc, ikCopy, ikRealloc, ikInterior, ikLocalAddr, ikArenaAlloc, ikRaiiAlloc,
  ikRaiiMove, ikMaybeFreedResult, ikSetNull, ikReArm, ikOwnsOut}

const movedValueResource* = "std value"
  ## The resource name a followed class-type VALUE (`std::string`, a container, a class) is
  ## entered under. A moved-from value of these types is valid but unspecified: reading it
  ## breaks no memory, but nothing can be expected of what it holds.
