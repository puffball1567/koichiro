# Findings of `--safety`

Three kinds of result matter more than the single code:

- **violation** — the code may do what the profile forbids, or contradicts a contract. Change the code.
- **unverified** — koichiro could not decide. Not a pass. Give it what it lacks: the source, a constant, a declaration.
- **conditional** — holds under the assumptions listed. Accepting one is a person's decision; do not add to `acceptedAssumptions` on your own.

## What a function reaches

| code | what resolves it |
|---|---|
| `FORBIDDEN_EFFECT`, `STATE_FORBIDDEN_EFFECT` | follow `callChain` to the call, and remove it from the closure or move the work elsewhere |
| `MISSING_EFFECT_CONTRACT`, `INCOMPLETE_EFFECT_CONTRACT`, `UNRESOLVED_EFFECT_CALL` | add the source of the callee, or a contract for it (or for the function pointer named) |
| `UNSETTLED_EFFECT` | write the mode, flags or stream as a constant at the call, or state the call's effects in a contract |
| `UNSTATED_EFFECT` | the contract predates `network`, `process`, `file_write` and `output`: review its document and add `"effectVocabulary": 2` |
| `CONTRACT_EFFECT_MISMATCH`, `CONTRACT_BODY_UNVERIFIED`, `CONTRACT_STORE_UNKNOWN`, `CONTRACT_CONTEXT_MISMATCH` | the contract is checked against the body it describes: correct whichever is wrong |
| `UNSUPPORTED_EFFECT_MODEL` | move the construct out of the checked closure |
| `FORBIDDEN_CONTEXT_CALL`, `MISSING_CONTEXT_CONTRACT`, `MISSING_EXECUTION_CONTEXT` | call only functions allowed in this context, and declare the contexts of external ones |
| `UNACCEPTED_ASSUMPTION` | show the assumption to the user; they accept it or not |

## Order of operations, borrows and memory

| code | what resolves it |
|---|---|
| `PROTOCOL_PRECONDITION`, `PROTOCOL_EXIT_STATE` | put the operations in the declared order, and end in a terminal state on every path |
| `MISSING_PROTOCOL_CONTRACT`, `MISSING_BOUNDARY_PROTOCOL`, `MISSING_MEMORY_CONTRACT`, `BOUNDARY_BODY_UNAVAILABLE` | declare what the external function does to the resource, or add its source |
| `BORROW_ACCESS_CONFLICT`, `BORROW_ALREADY_ACTIVE`, `BORROW_NOT_ACTIVE`, `BORROW_NOT_ENDED`, `BORROW_OUTLIVES_BUFFER` | end the loan before touching or leaving the buffer, and start it once |
| `BORROW_ALIGNMENT_REQUIREMENT`, `BORROW_CAPACITY_REQUIREMENT`, `BORROW_POINTER_RANGE`, `BORROW_REGION_REQUIREMENT`, `BORROW_MARK_REQUIRED`, `MARK_FORBIDS_ACCESS` | give the operation a buffer with the size, alignment, region and state it asks for |
| `EXPIRED_BORROW_ORIGIN`, `EXPIRED_POINTER_RETURN`, `NULL_POINTER_ACCESS`, `NULL_POINTER_ARITHMETIC`, `READONLY_STORAGE_WRITE`, `POINTER_DIFFERENT_STORAGE` | the pointer is dead, null, read-only or of another object at that line |
| `MEMORY_ALIGNMENT_REQUIREMENT`, `MEMORY_CAPACITY_REQUIREMENT`, `MEMORY_POINTER_RANGE`, `SOURCE_ACCESS_ALIGNMENT`, `SOURCE_ACCESS_RANGE`, `SOURCE_POINTER_RANGE` | the access or pointer leaves its object, or is misaligned |
| `RELEASE_ALLOCATOR_MISMATCH`, `RELEASE_NOT_ALLOCATED`, `RELEASE_NOT_ALLOCATION_START` | release the start of an allocation, with the function of its allocator |
| `POINTER_RETURN_CONTRACT_MISMATCH`, `MEMORY_CONTRACT_BODY_UNVERIFIED`, `PROTOCOL_IMPLEMENTATION_UNVERIFIED` | a declared behaviour and the body do not agree, or were not compared |

## Limits: stack, depth, time, heap, registers

| code | what resolves it |
|---|---|
| `STACK_LIMIT_EXCEEDED`, `CALL_DEPTH_LIMIT`, `CONTRACT_CALL_DEPTH_MISMATCH`, `HEAP_BUDGET_EXCEEDED`, `ALLOCATION_CAPACITY`, `EXECUTION_TIME_EXCEEDED` | the bound is over the limit: shorten the chain, shrink the frame, or have a person raise the limit |
| `RECURSIVE_CALL_DEPTH`, `RECURSIVE_STACK_USAGE`, `DYNAMIC_STACK_FRAME` | no bound exists while there is recursion or a variable-length array |
| `MISSING_STACK_EVIDENCE`, `STALE_STACK_EVIDENCE`, `MISSING_STACK_CONTRACT`, `MISSING_CALL_DEPTH_CONTRACT`, `MISSING_TIMING_EVIDENCE`, `MEASUREMENT_IS_NOT_A_BOUND` | produce the evidence again from this build; a measurement is not a worst case |
| `MMIO_ACCESS_WIDTH`, `MMIO_READ_ONLY_WRITE`, `MMIO_WRITE_ONLY_READ`, `MMIO_BARRIER_REQUIRED`, `MMIO_RESERVED_BITS`, `MMIO_READ_TO_CLEAR_UPDATE`, `MMIO_WRITE_ONE_TO_CLEAR_UPDATE`, `MMIO_UNDECLARED_REGISTER` | access the register as the register map declares it |

## Codes that begin with `UNKNOWN_`, `UNSUPPORTED_`, `UNRESOLVED_` or `UNMODELED_`, or end in `_ANALYSIS_LIMIT`

A fact the check needs is not established: the origin, size, position, alignment or permission of a
pointer, an address, a bound, a call. The message says which. Write the code so that the fact is
visible where it is used, or declare it. `SAFETY_INPUT_ERROR` is an error in the project file or a
source that does not parse: nothing was checked. Codes that end in `_ARGUMENT_MISMATCH` are calls that
do not have the argument a contract names.
