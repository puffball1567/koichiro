# Findings: what each means and what resolves it

A finding means koichiro could not show that the code does what it declares. Either the code is
wrong, or the intent is not declared: read the code and decide which, then fix that. The message
names the line and usually the fix. With the MCP server, `explain_finding(code)` gives a worked
example. Findings of `--safety` are in [safety-findings.md](safety-findings.md).

## Ownership

| code | what it means | what resolves it |
|---|---|---|
| `LEAK` | an obligation is never discharged on some path | release it on that path (early returns and error paths are the usual ones), or transfer it with a declared `@move` / `@moves` / return from an `@owns` function |
| `DOUBLE_FREE` / `USE_AFTER_FREE` | released twice, or used after release | remove the second release or reorder the use; if a callee releases it, declare `@frees` on the callee and drop the caller's release |
| `USE_AFTER_MOVE` / `DOUBLE_MOVE` / `FREE_AFTER_MOVE` | the handle was used after its obligation left | stop using the moved-from handle, or do not move it |
| `FREE_INTERIOR` / `FREE_NONHEAP` | a release through a pointer that is not the start of a heap block | release the owner, not the interior pointer |
| `WRONG_DEALLOCATOR` | released with a function other than the declared `free:` | call the declared deallocator; change `free:` only if the declaration was the mistake |
| `NULL_DEREF` | a `@nullable` pointer dereferenced without a check | check it on the path (`if (!p) return;`) |
| `DANGLING_RETURN` | returns a pointer into a local, or a released pointer | return an owned object or write into caller storage |
| `UNUSED_MUST_USE` | a `@must_use` result discarded | use or test the result |
| `STALE_UNSAFE` / `UNKNOWN_VAR` / `UNKNOWN_RESOURCE` | an annotation that matches nothing | remove or correct the annotation |
| `MOVE_AFTER_FREE` / `MOVE_INTERIOR` | a released pointer, or one into the middle of a block, is handed over | hand over the owner, before it is released |
| `POSSIBLE_DOUBLE_FREE` / `POSSIBLE_USE_AFTER_FREE` | one variable may hold either of two objects, or a callee visibly releases the argument without declaring it | one variable per object; declare the callee (`@frees`, `@borrows`) |
| `FINALLY_BYPASSED` | an exit that owns something does not go through the cleanup declared `@goto_finally` | `goto` that label instead of returning |
| `ESCAPE_UNCHECKED` | an owned pointer is stored where koichiro does not follow it (`*out`, `a[i]`, a nested member) | `@owns(*out)` on the function that hands it out; `// @escapes` on the line if another owner takes it; otherwise release it here |
| `REALLOC_SELF_REASSIGN` | `p = realloc(p, n)` loses the block when it fails | `tmp = realloc(p, n); if (!tmp) …; p = tmp;` |
| `REALLOC_UNVERIFIED` | the result of `realloc` goes to another variable, and what happens to the old one on failure is not declared | handle both outcomes, then state it with `// @realloc` on the line |
| `DEALLOCATOR_MISMATCH` | an object is released in another way than the function that made it allocated it, possibly in another file or language | correct the release, or the `free:` of the declaration |

## Contracts between functions

| code | what it means | what resolves it |
|---|---|---|
| `UNCONTRACTED_ESCAPE` / `UNCONTRACTED_RELEASE` / `UNCONTRACTED_MOVE` | an owned pointer crosses a function boundary that declares nothing | declare what the callee does on the callee: `@borrows`, `@frees`, `@moves`, `@adopts` (or `@contract` for code you cannot edit) |
| `CONTRACT_NOT_HONORED` / `BORROW_FREED` / `BORROW_MOVED` | the body does not do what its contract says | fix the body, or correct the contract if it was wrong — then every caller is re-checked against it |
| `BORROW_OUTLIVES_OWNER` | a borrow or arena object used after its owner died | shorten the use or lengthen the owner |
| `UNIQUE_ALIASED` / `UNIQUE_UNPROVEN` | an `@unique` parameter is passed an object another argument reaches, or may reach | pass a separate object or a copy; make the distinction visible (distinct variables or members, a fresh allocation, `@unique` on the caller's own parameter) |
| `UNIQUE_ESCAPES` / `BORROW_ESCAPES` | the body stores an `@unique` / `@borrows` pointer where it outlives the call, or passes it to a function that does not declare it gives it back | keep it in locals; declare `@borrows` (or `@unique`) on the receiving parameter if that function only uses it — its body is then checked too; drop the declaration if the function really keeps the pointer |
| `DISTINCT_ALIASED` / `DISTINCT_UNPROVEN` | objects a callee declares `@distinct` are, or may be, the same at this call | pass different objects; make the difference visible (distinct variables, a local nothing else points to), or declare `@distinct` on the caller for its own parameters |
| `BOUNDARY_CONTRACT_MISMATCH` | the caller's file takes a function to do something else than its definition declares | correct the side that is wrong; both are checked again |
| `CONTRACT_PACKAGE_MISMATCH` / `CONTRACT_PACKAGE_UNVERIFIED` | a contract package is for another build or version, or nothing shows that it fits | use the package for this configuration, or pass the macro it names on the compile line |
| `OWNED_RETURN_UNPROVEN` | an `@owns` function returns something koichiro cannot tell it owns: the result of an undeclared function, a member, a global, an undeclared parameter | declare where it comes from (`@owns` on the function that made it, `@frees` on the parameter taken over), or drop `@owns` if the caller must not release it |
| `FN_TARGET_UNPROVEN` / `FN_TARGETS_NOT_KEPT` | a `@calls` pointer is given a value whose targets are not known; a call goes through a pointer whose set a store breaks | store a function of the set, or name every target in `@calls`; fix the store the finding names |

## C++ classes, exceptions and jumps

| code | what it means | what resolves it |
|---|---|---|
| `LEAK_ON_THROW` / `LEAK_ON_LONGJMP` / `LONGJMP_SKIPS_DESTRUCTOR` | an owner is held where a call may unwind or jump | hold it in an RAII owner, release it before the call, or (longjmp) free it where the jump lands |
| `UNDECLARED_LONGJMP` / `UNKNOWN_LONGJMP_TARGET` | a function can reach a longjmp without declaring it, or its target | declare `@longjmps` / `@longjmps_to(<jmp_buf>)` |
| `SETJMP_CLOBBERED` | a local changed after the setjmp is read after a jump back | declare it `volatile`, or assign it again before the use |
| `UNSTRUCTURED_GOTO` / `UNSUPPORTED_SETJMP` / `UNSUPPORTED_CONSTRUCT` / `LOOP_FIXPOINT_LIMIT` | a construct koichiro refuses rather than guesses at | rewrite it in the form the message names |
| `ASM_UNDECLARED_CLOBBER` | an `asm` statement changes a register, an input, the flags or memory and does not declare it, so the compiler may go on with a value that is gone | add what the message names to the clobbers, or make it an output |
| `ASM_EARLY_CLOBBER` | an `asm` statement writes an output before the last use of an input, and the compiler may put both in one register | write the output as `"=&r"` |
| `RAII_CONSTRUCTOR_ELSEWHERE` | the destructor of an `@raii` class is here, a constructor in another file, so what to release is not in view | define constructors and destructor in one file |
| `MISSING_COPY_CONTROL` | an `@raii` class is copied and has no copy operation of its own: both copies release the same object | write the operation, or `= delete` it |
| `SELF_ASSIGN_UNSAFE` | `operator=` releases before it reads its source | test `&other != this`, or build the new value first |
| `DELETE_NONVIRTUAL_BASE` | a derived object is deleted through a base without a virtual destructor | make the base destructor `virtual` |
| `LONGJMP_TARGET_MISMATCH` | a jump goes to another `jmp_buf` than declared | correct `@longjmps_to`, or the jump |

## Reference counts (`@refcounted`)

| code | what it means | what resolves it |
|---|---|---|
| `COUNT_OVER_RELEASE` / `COUNT_NO_SHARE` | a share of a `@refcounted` object is released, stored, handed over or returned by a function that does not hold one | take a share first (the type's retain function), or remove the extra release; a parameter is borrowed unless the function declares `@frees(p)` / `@moves(p)` |
| `COUNT_LEAK` | a share is still held when the function returns | release it on every path, store it, hand it to a `@frees` / `@moves` parameter, or return it from an `@owns` function |
| `COUNT_USE_AFTER_RELEASE` | the object is used when nothing is known to keep it alive: after the last release, or a pointer read from storage used after a call (or passed to one) | use it before the release; for a pointer read from storage, take a share for as long as it is used |
| `COUNT_SLOT_OVERWRITTEN` / `COUNT_SLOT_DANGLING` | a stored pointer is replaced while it may hold a share, or left in place after its share was released | read the old pointer into a local, store the new one, release the old; set the location to NULL after releasing it |
| `COUNT_DIRECT_WRITE` / `COUNT_DIRECT_FREE` | the counter is changed, or the object freed, outside the type's retain / release functions | call the retain / release function instead |
| `COUNT_RETAIN_MISMATCH` / `COUNT_RELEASE_MISMATCH` | the declared retain or release function does not do one increment, or one decrement with the object freed exactly where the count is found zero | fix the function: `p->n++;` and `if (--p->n == 0) free(p);` (atomic: compare `fetch_sub` with 1) |
| `COUNT_UNPROVEN` | something the check cannot follow: an undeclared callee, the address of a counted pointer, a holder copied whole, a backward `goto` | declare the callee (`@borrows(p)` / `@moves(p)`); copy holders member by member, taking a share for each pointer |

## References into storage (`@refcheck`)

| code | what it means | what resolves it |
|---|---|---|
| `REF_INVALIDATED` | a pointer, reference or iterator into a buffer or container is used after a call that reallocates or releases it | take it again after the call (`p = buf->data;`, `it = v.erase(it);`), or use an index instead of a pointer |
| `REF_UNPROVEN` | the same, but nothing shows the storage stays: the callee declares nothing, or what it reallocates may be the same object | take the pointer after the call; or declare the callee (`@invalidates(...)`, empty if nothing — its body is checked); or, when two objects are in fact different, `@distinct(a, b)` on the function |
| `REF_RETURN_UNDECLARED` | a function returns a pointer into what a parameter holds without saying so | declare `@returns_into(param)` above it; its callers are then checked against reallocation of that object |
| `REF_RETURN_UNPROVEN` | a function returns the result of a callee that declares nothing about it and whose body is not checked | declare the callee: `@returns_into()` if its result points into none of its arguments (in a contract file if it is not yours) |
| `REF_NOT_PRESERVED` | a `@preserves` function releases or reallocates what the parameter holds, or passes it to a function that does not promise the same | change the declaration to `@invalidates`, or declare the function it calls |

## Bounds, initialisation, unions (`@spatial`, `@initcheck`, `@typecheck`)

| code | what it means | what resolves it |
|---|---|---|
| `UNVALIDATED_INDEX` / `UNVALIDATED_SIZE` | an index or length reaches a buffer with no bound check on the path, or in a form koichiro cannot read | add the check before the access; put a computed index in a variable and bound that |
| `INAPPROPRIATE_BOUND` | a check is present but does not cover the buffer | check against the buffer's real size |
| `INDEX_MAYBE_NEGATIVE` | a signed index with no lower bound | add `i >= 0`, or use an unsigned type |
| `INVARIANT_NOT_MAINTAINED` | a write breaks a declared invariant, or a call does not establish a parameter invariant | establish it before the write or the call (a check, or the caller's own `@invariant`) |
| `UNGUARDED_INVARIANT_WRITE` | a protected field written without `@maintains` | add `// @maintains(...)` on a write that keeps the invariant |
| `USE_OF_UNINITIALIZED` | a local read before it is assigned on some path | initialise it at the declaration or on the missing path |
| `TYPE_CONFUSION` | a union member used where its tag is not proven | test the tag on the path |

## Locks and threads (`@threadsafe`)

| code | what it means | what resolves it |
|---|---|---|
| `UNGUARDED_ACCESS` / `REQUIRED_LOCK_NOT_HELD` | a guarded field or a `@requires_lock` function reached without the lock | take the lock, or declare `@requires_lock` on the enclosing function |
| `LOCK_LEAKED` / `DOUBLE_LOCK` / `UNLOCK_WITHOUT_LOCK` | unbalanced locking on some path | release on every path; do not re-acquire a held lock |
| `LOCK_ORDER_VIOLATION` | locks taken against the declared order | take them in the declared order |
| `UNDECLARED_SHARED_FIELD` | a field beside a lock, with nothing declared about it | `@guarded_by(<lock>)`, or `@set_once` if it is written only before the object is shared |
| `UNDECLARED_SHARED_DATA` | data without a lock of its own that other threads can reach | use it inside `@lock_start(<name>: <lock>)` … `@lock_end(<name>)`, or declare it `@confined` |
| `SET_ONCE_WRITTEN` | a `@set_once` field is written where the object may be shared | write it before sharing, in a function declared `@unshared(<param>)`; otherwise guard it |
| `NOT_UNSHARED` | a function that needs the object to itself (`@unshared`) is called while another thread may have it | join the threads first, or call it before the object is handed out |
| `CONFINED_SHARED` | a `@confined` object is given to another thread while this one uses it | hand it over for good, or protect it with a lock |
| `LENT_TO_THREAD` | a local is used, or goes out of scope, while a thread that has its address may run | join first, or give the thread an object of its own |
| `GUARDED_ESCAPE` | the address of guarded data leaves the reach of its lock | copy the value out under the lock |
| `LOCK_NOT_ACQUIRED` | a function declared `@acquires` does not hold the lock at its end | take it on every path, or correct the declaration |
| `LOCK_NOT_FOLLOWED` | a lock named by an expression koichiro cannot follow (`&get()->lock`) | put the object in a variable and lock through that |
| `LOCK_SECTION_MISMATCH` | one section name stands for two locks, or the same data is used under two names | one name and one lock for each piece of data |
| `SAME_CLASS_NO_ORDER` | two locks of one class are held at once with no order between them | take them by address, lowest first |
| `UNDECLARED_INDIRECT_CALL` / `UNDECLARED_FN_TARGET` | a call through a pointer under a lock, with no declared targets, or a target outside them | `@calls(f, g)` on the pointer, naming every function it may hold |

## Refused input

| code | what it means | what resolves it |
|---|---|---|
| `PARSE_ERROR` | the file does not compile as given | pass the include paths and macros of the real build; nothing was checked |

## Advisory, outside `@threadsafe`

`GUARDED_BY`, `REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER` and `LLM_REVIEW` are not
verdicts and never fail a run. Each asks you to verify what its annotation says: read the code and
report a concrete sequence that breaks it, if there is one. `LOCK_ORDER_CONFLICT` means two declared
orders contradict each other, and `UNKNOWN_CONTRACT_KEY` that a `@contract` line has a word koichiro does
not know: correct it, since the contract does not hold as written. For `GUARDED_BY` and the like, propose `// @threadsafe`, with which
koichiro checks them itself.
