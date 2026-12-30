# IR interchange format

koichiro's engine does not read source code. A front end reads the source and lowers each
function to koichiro's intermediate representation (IR), and the engine analyses that. The C/C++
front end is built in; the interchange format lets a front end for another language live outside
koichiro. Such a front end writes one JSON file per source file, and koichiro analyses it the way
it analyses a C file:

```sh
koichiro build/parser.koir.json
```

A file is read as an interchange file when its name ends in `.koir.json`. `--format=json` and
`--format=sarif` work as for C/C++ input, and the exit status is the same: 0 clean, 1 findings,
2 a description koichiro refuses to read.

> **Experimental.** This is `schemaVersion` 0, and it will change. It carries what the engine
> reads of a function — ownership, control flow, and the facts of the [other
> checks](#checks) — and the [effect facts](#effect-facts) the configured `--safety` checks
> read. A file written for one version is refused by a koichiro that reads another.

## Who is responsible for what

The findings are about the description. koichiro reports what the described functions do with
the resources they are said to hold; whether the description says what the source does is the
front end's responsibility, as it is the C/C++ front end's for C. Two rules keep the boundary
honest:

- **The front end says what it could not translate.** A construct it has no translation for is
  written as an [`unsupported`](#unsupported) operation, not left out. The engine reports it
  (`UNSUPPORTED_CONSTRUCT`), so the function is not clean. What it could not translate outside of
  functions is in the `unsupported` of the [file's facts](#facts), and is reported as well.
- **koichiro refuses what it does not understand.** An unknown `schemaVersion`, an unknown
  member or operation, a missing member, a value of the wrong type, or a `break` or `continue`
  with nothing to leave is an error (exit status 2), and nothing is analysed.

## The file

```json
{
  "schemaVersion": 0,
  "language": "example",
  "file": "src/parser.ex",
  "adopted": true,
  "resources": [
    { "name": "parser::node", "alloc": ["newNode"], "free": ["freeNode"] }
  ],
  "functions": [
    {
      "name": "parseOne",
      "line": 12,
      "body": [
        { "op": "alloc", "line": 13, "var": "n", "resource": "parser::node" },
        { "op": "use", "line": 14, "var": "n" },
        { "op": "free", "line": 15, "var": "n", "by": "freeNode" },
        { "op": "use", "line": 16, "var": "n" }
      ]
    }
  ]
}
```

```
src/parser.ex:16: error: use of 'n' after free [USE_AFTER_FREE]
```

| member | | |
|---|---|---|
| `schemaVersion` | required | `0` |
| `functions` | required | the [functions](#functions) of the source file |
| `language` | optional | the source language, for the reader of the file; koichiro does not interpret it |
| `file` | optional | the source file the description is about. Findings are reported against it; without it, against the interchange file |
| `adopted` | optional | `true`: every function is under koichiro's discipline, as with `// @koichiro file` in C. See [adoption](#adoption) |
| `resources` | optional | the [resources](#resources) the functions allocate |
| `imports` | optional | the functions defined elsewhere that this file calls, as it takes them to be. See [boundaries](#boundaries-with-other-files) |
| `comments` | optional | the comments of the source file, in which koichiro reads the annotations. See [comments and calls](#comments-and-calls) |
| `checks` | optional | the checks beside ownership the description carries the facts of. See [checks](#checks) |
| `facts` | optional | what is declared for the whole file. See [facts](#facts) |
| `effects` | optional | the calls each function makes, for the configured checks. See [effect facts](#effect-facts) |
| `reached` | optional | functions the ones in `functions` call that are not functions of the file in their own right, such as the instances of a template. See [what a verdict rests on](#what-a-verdict-rests-on) |
| `headers` | optional | descriptions of included files, each like this one. See [what a verdict rests on](#what-a-verdict-rests-on) |

Every `line` is a line of the source file.

## Resources

A resource is a kind of thing that is allocated and has to be released, as declared with
`@mem` or `@allocator` in C.

| member | | |
|---|---|---|
| `name` | required | a scoped name, unique in the file: `parser::node` |
| `free` | required | the names of the operations that release it, at least one. The first is the one messages name |
| `alloc` | optional | the names of the operations that produce it |
| `line` | optional | where it is declared |
| `link` | optional | the field that leads from one element of an intrusive list of this resource to the next |
| `realloc`, `nullingFree` | optional | the names of the operations that resize it, and of the releases that hand back null |
| `owner`, `size` | optional | the names the declaration gives for the owning variable and the size, as in `@mem … { owner: p, size: n }`. Recorded, not analysed |

## Functions

| member | | |
|---|---|---|
| `name` | required | unique in the file, unless marked `overload` |
| `line` | required | where the function is declared |
| `overload` | optional | `true`: another function before it has the same name |
| `file` | optional | the file it is in, where that is not the `file` of the description. Its findings are reported against it; `comments` are about the functions of the description's own file |
| `countBody` | optional | the events of its [reference counts](#reference-counts), as statements |
| `facts` | optional | what is declared about it. See [facts](#facts) |
| `body` | required | its [statements](#statements), in order |
| `parameters` | optional | all its parameters in order, where the contracts are in the `comments`: each a [variable](#variables), or `null` for one that cannot refer to a resource. Instead of `params` |
| `params` | optional | the parameters that carry a contract, each `{ "var": …, "contract": … }`, with an optional `"index"`: the parameter's position, counted from 0, which is what lets another file's view of the function be compared with it |
| `ownsReturn` | optional | `true`: the caller takes over what the function returns (`@owns`) |
| `adopted` | optional | `true`: this function is under koichiro's discipline, as with `// @koichiro` above it |
| `calls` | optional | the calls through which the function hands a resource on, each `{ "callee": …, "line": …, "kind": … }`, for the [coverage figures](#calls). `callee` is left out where it is not settled. Optional `symbol` and `unsettled`: see [what a verdict rests on](#what-a-verdict-rests-on) |

A parameter's `contract` is one of:

- `"frees"` — the function has to release it on every path (`@frees`). Not doing so is
  `CONTRACT_NOT_HONORED`.
- `"borrows"` — the function may use it and must not release it (`@borrows`). Releasing it is
  `BORROW_FREED`.
- `"none"` — a parameter that refers to a resource and about which nothing is declared. The
  function may use it, and it is never a leak there; releasing it is `UNCONTRACTED_RELEASE`.
  `var` is left out for a parameter without a name.

A parameter that cannot refer to a resource is not listed.

### Variables

A variable is written as its name: `"var": "n"`. The name identifies the variable within its
function. Where two variables of one function share a name, write each as an object — `name`
is what messages show, `id` tells them apart:

```json
{ "op": "alloc", "line": 4, "var": { "name": "n", "id": "n.2" }, "resource": "parser::node" }
```

A value without a name of its own has an `id` only. `"id"` may also be an array of tokens, which
names a stored pointer by the way it is reached: `["s", "->", "next"]`. A member of a variable
has the id of the variable, `::` and the member: `s::next`. The [facts](#facts) of the whole file
name a variable by its id, so one they mention needs an id no other variable of the file has.

## Statements

Each statement is an object with an `op` and a `line`.

| `op` | other members | meaning |
|---|---|---|
| `alloc` | `var`, `resource` or `undeclared`, optional `link` | `var` now holds a new `resource`. `"undeclared": true` where the source declares none (`UNKNOWN_RESOURCE`). `link`: it is the first element of a list linked through that field |
| `copy` | `dst`, `src` | `dst` now names what `src` names |
| `use` | `var` | the value of `var` is used: passed on, compared, stored |
| `deref` | `var` | what `var` names is read or written through it |
| `free` | `var`, optional `by` | what `var` names is released; `by` is the releasing operation |
| `move` | `var` | what `var` names is handed over, and `var` is dead afterwards |
| `return` | optional `var` | the function returns here, handing back what `var` names if given |
| `pass` | `var`, `argument`, optional `callee`, `parameter`, `visiblyReleases` | `var` is passed to a function about which nothing is declared. See [calls](#calls) |
| `store` | `var`, optional `declared` | what `var` names is stored where the description does not follow it. See [stores](#stores) |
| `adopt` | `var` | another owner takes over the release of what `var` names; `var` can still be used |
| `interior` | `dst`, `src`, optional `offset` | `dst` points into what `src` names, `offset` bytes from its start; without `offset`, at an unknown place |
| `stackAddress` | `var` | `var` now points to a local variable of the function |
| `setNull` | `var` | `var` is now null |
| `rebind` | `var`, optional `released` | `var` now holds a value the description does not follow. `"released": true`: only where what `var` names was released or handed over before, for a member of an object given to a function that may store something else in it |
| `releaseUnaccounted` | `var` | `var` is released, and the front end cannot tell where its value comes from. Always reported. `var` is left out where the release is of an expression |
| `nullable` | `var` | `var` may be null from here on: a `deref` needs a null test first |
| `nonNull` | `var` | `var` is not null here, as the source asserts |
| `mayThrow` | optional `callee` | a call that can leave the function by an exception. What is owned here leaks on that path |
| `discarded` | optional `callee` | a call whose result has to be used, and is not |
| `if` | optional `then`, `else`, `nullTest`, `nonNull`, `sameValue` | a branch; `then` and `else` are statement lists. See [conditions](#conditions) |
| `loop` | `body`, optional `step`, `atLeastOnce`, `continueExits`, `once` | `body` runs any number of times. See [loops](#loops) |
| `try` | `body`, `handlers` | `body` runs, and an exception that leaves it enters one of `handlers`: each `{ "body": …, "catches": … }`. `catches` is the type, or `"..."` for any; without it the type is not known, and the exception may pass the handler by |
| `switch` | `cases`, optional `hasDefault` | one of several statement lists runs. See [switch](#switch) |
| `break` | | leaves the innermost `loop` or `switch` |
| `continue` | | goes on to the next iteration of the innermost `loop` |
| `goto` | `label` | jumps to the `label` of that name in the same function. A forward jump to a label of a block the `goto` stands in is followed, at any depth: `continue` of an outer loop is a `goto` to a `label` at the end of that loop's `body` |
| `label` | `name` | where a `goto` arrives; unique in the function |
| `unsupportedGoto` | | a jump whose target is not known. The function is refused: `UNSTRUCTURED_GOTO` |
| `unsupported` | `what` | a construct the front end could not translate; `what` names it |

### Comments and calls

A front end does not have to interpret annotations, nor know what a function it calls does. It
copies the comments of the source, and writes a call as a call:

```json
{
  "schemaVersion": 0, "file": "src/app.ex",
  "comments": [
    { "line": 1, "text": "// @koichiro file" },
    { "line": 4, "text": "// @frees(n)" }
  ],
  "functions": [
    { "name": "discard", "line": 5, "parameters": ["n"], "body": [
      { "op": "call", "line": 6, "callee": "node_free", "arguments": ["n"] } ] },
    { "name": "run", "line": 9, "body": [
      { "op": "call", "line": 10, "callee": "node_new", "arguments": [null], "result": "p" },
      { "op": "call", "line": 11, "callee": "discard", "arguments": ["p"] },
      { "op": "call", "line": 12, "callee": "node_size", "arguments": ["p"], "result": null } ] }
  ]
}
```

`comments` holds each comment with its first line, with or without its delimiters. One that begins
with an annotation is read as in C, with further contracts directly after a contract
(`@owns @borrows(p)`): a contract belongs to the function at or just below it, also to
one of `imports` that gives its `parameters`; `@koichiro file` adopts the file. These are read:
`@koichiro`, `@spatial`, `@threadsafe`, `@initcheck`, `@typecheck`, `@refcheck`, `@mem`,
`@allocator`, `@contract`, `@frees`, `@borrows`, `@moves`, `@adopts`, `@owns`, `@must_use`,
`@unsafe`, `@escapes`, `@realloc`, `@move` and `@llm`. A description with another annotation is
refused, and so is one whose annotation names no parameter or stands above no function: what was
not read must not look as if it had been checked.

`call` has a `callee`, its `arguments` in order (a variable, or `null` for one that cannot refer to a
resource), and an optional `result`. What happens to each argument is what the callee declares. The
declaration is looked for in this order:

1. the functions and `imports` of the description, and its `@contract` comments;
2. the other files of the same run: `koichiro app.koir.json lib.c` takes the contracts of `lib.c`
   and of the headers it includes;
3. the C library: `malloc`, `free`, and the functions that only read or write through a pointer.

An argument about which nothing is declared is a `pass`, and reported. A result is a new object
where the callee declares `@owns` or a resource names it under `alloc`; a call that drops such a
result leaks it. Any other result is a value the description does not follow. `callee` is the name
the function is linked under.

### Calls written as what they do

Where the front end knows what a call does, it can write that instead: a call is then what it does to the caller's variables. A call to a function that releases
its argument is a `free` of that variable; a call that takes the value over is a `move`; a call
that only reads it is a `use`.

`calls` additionally lists those calls for the coverage figures, with `kind` `"contracted"` for
a function of the project that declares what it does with the argument, and `"known"` for an
operation of the language or its standard library, and `"uncontracted"` for a function about
which nothing is declared.

A resource handed to a function about which nothing is declared is a `pass`:

```json
{ "op": "pass", "line": 7, "var": "p", "callee": "keep", "argument": 0, "parameter": "item" }
```

`callee` is left out where the source does not settle which function is called.
`argument` is the position of the argument, counted from 0, and `parameter` the name the function
gives it. koichiro cannot tell who releases the resource afterwards, so it reports
`UNCONTRACTED_ESCAPE`. With `"visiblyReleases": true` — the front end has seen the function
release that parameter — a later use or release is reported as well.

### Stores

A `store` puts the resource where the rest of the function does not follow it: a field, an
element, a global. From there its release is unchecked, which is reported (`ESCAPE_UNCHECKED`).
`"declared": true` says that the source declares the place to own it. The declaration covers a
line: two stores on one line are both `declared` or neither is.

### Conditions

`nullTest` says that the condition tests a variable for null, see below. Two more members say
what else a condition establishes:

- `nonNull` — the variables that are not null on a branch, for a condition that tests several:
  `if (p && q)` is `"nonNull": { "then": ["p", "q"] }`.
- `sameValue` — the condition tests a variable that does not change in the function, so a later
  test of it takes the same side: `"sameValue": { "var": "keep", "nonZeroIn": "then" }`. Write it
  only for a variable that nothing in the function assigns and whose address is not taken.

### Loops

| member | meaning |
|---|---|
| `body` | the statements of the body |
| `step` | the loop's own statements after the body, such as the increment of a `for`. A `continue` runs them |
| `atLeastOnce` | the body runs at least once. Without `continueExits`, the loop is left only by a jump: `while (true)` |
| `continueExits` | a `continue` can leave the loop, because the test comes after the body: `do … while (c)`. Needs `atLeastOnce` |
| `once` | there is no second iteration |
| `whileNull` | the variables that are null whenever the test lets the body run: `["p"]` for `while (p == null) p = acquire();`. What an earlier turn allocated is then not lost when the next one allocates |
| `afterContinue` | in `countBody`: how many statements at the end of `step` run only when the body was left by its end, not by `continue` |

### Switch

`cases` holds one statement list for each label: everything that runs when control enters there,
so a case that falls through into the next repeats the statements of that one. A `break` ends it.
`"hasDefault": true` says that one of `cases` is the default, so one of them always runs;
without it, none may.

### Null tests

`nullTest` on an `if` says that its condition tests a variable for null, and on which branch
the variable is not null:

```json
{ "op": "if", "line": 3,
  "nullTest": { "var": "p", "nonNullIn": "else" },
  "then": [ { "op": "return", "line": 3 } ] }
```

This is `if (p == NULL) return;`. On the branch where `p` is null there is nothing to release,
so the return is not a leak.

### `unsupported`

```json
{ "op": "unsupported", "line": 21, "what": "closure" }
```

A statement the front end cannot express with the operations above. It is reported in a
function under koichiro's discipline, whatever else the function does.

## Operations of the checks

The statements above describe ownership and control flow. The ones below add to them. A member
in brackets may be left out: a flag is then false, a number 0.

### Ownership, in more detail

| `op` | members | meaning |
|---|---|---|
| `obligation` | `var`, [`contract`] (moves, adopts) | `var` arrives in the function, which has to release it — or, with `contract`, take it over: release it, hand it on, or store it where it is followed |
| `borrow` | `var`, [`from`] | `var` is the caller's; `from` names what it was taken from |
| `incoming` | `var` | `var` arrives, with nothing declared about it |
| `realloc` | `var`, [`src`] | `var` holds the resized block of `src`; without `src`, of itself, and the only handle is lost if that fails |
| `fieldAlloc` | `field`, [`resource`], [`owner`], [`ownerIsLocal`] | a new `resource` is stored straight into the member `field` of `owner` |
| `fieldStore` | `src`, `field`, [`owner`], [`ownerIsLocal`] | the member `field` of `owner` takes over what `src` names |
| `ownerLeaves` | `var` | `var` leaves the function whole, with what its members hold |
| `ownedReturn` | [`var`], `what` (variable, notOwned, unknown, checkedElsewhere), [`why`], [`through`] | stands before the `return` of a function with `ownsReturn`: what it hands back. For `notOwned` (a literal, static storage) and `unknown` there is no variable, and `why` says it in words; `checkedElsewhere` is for a counted object, whose shares are checked, and for a pointer into a local. With `through`, the value is not returned but stored through that out-parameter of a function declared `@owns(*out)`. A `return` with a `var` is checked without it |
| `construct` | `var`, [`class`] | `var` is an object of a `class` whose destructor releases what it holds |
| `moveInto` | `src`, `dst` | `dst` holds what `src` held, and the name `src` is given up |
| `arenaAlloc` | `var`, `arena` | `var` points to memory of `arena` and lives as long |
| `maybeFreedResult` | `var`, [`callee`] | `var` is the result of `callee`, which releases what it returns |
| `nextElement` | `dst`, `src`, `link` | `dst` is the element after `src`, through the field `link` |
| `drained` | `var` | the loop before released every element of the list `var` |
| `elementAgain` | `var` | `var` is another element of its container |
| `deleteThroughBase` | `var`, `class`, [`derived`] | `var` is deleted as a `class` without a virtual destructor; `derived`: it was made as a derived one |
| `throw` | [`what`], [`type`] | an exception of `type` is thrown |
| `distinctArguments` | `first`, `second`, [`declaration`], `relation` (byBinding, same, unproven, localObject), [`firstIsParameter`], [`secondIsParameter`], [`firstIsLocal`] | a call passes two pointers the callee declares to be different objects |
| `parameterKept` | `var`, `parameter`, `how` (stored, passed, taken), [`borrowed`], [`callee`], [`calleeParameter`] | `var`, reached from a `parameter` that is only lent, outlives the call |

### Non-local jumps

| `op` | members | meaning |
|---|---|---|
| `noReturn` | `what` (ends, broken), [`label`], [`why`] | behind a label declared `@goto_noreturn`. `ends`: the program ends here, and what is owned is not leaked. `broken`: the code behind `label` does not end the program, and `why` says so |
| `mayJump` | `callee`, [`always`], [`declared`], [`landsHere`], [`targetUnknown`], [`otherTarget`], [`mayLeave`], [`skipped`], [`landings`], [`targets`] | a call that can leave by a non-local jump: `always` does, and `declared` says the function declares it. `skipped`: the objects whose destructors do not run, each `name`, `type`, `line`. `landsHere`: it may return to one of `landings` in this function, each an `id` and the `line` up to which locals stay; `targetUnknown`: which one is not known; `mayLeave`: or leave all the same. `otherTarget`: not where the function declares, `targets` being the declared and the actual one |
| `unsupportedLanding` | `callee` | a landing site the front end could not place |
| `unsupportedJump` | `callee` | a jump in a place the front end could not translate |
| `landingRead` | `var` | the value of a local of a function with a landing site is read |
| `landingWrite` | `var`, [`certain`], [`changed`] | ... and is or may be changed |

### Reference counts

The statements of `countBody` are `count` events, with the branches and loops they stand in. The
types are declared in the [fact](#facts) `counted`. `event` is one of:

| `event` | meaning |
|---|---|
| `bind` | `var` is given a value. `value` 0: the pointer `other`; 1: a new share; 2: a new object whose counter is not set; 3: a pointer without a share; 4: null |
| `acquire`, `release` | a share of `var` is taken, or given up (`value` 1: to `other`; 2: to the caller) |
| `use` | the object is used; `value` 1: by a function that may run any code |
| `store` | the stored pointer `var` becomes `other` |
| `call` | a call that may run any code |
| `step`, `set` | the counter changes by `value`, or becomes it (-1: not a constant) |
| `deallocate`, `holderFreed` | the object, or storage that holds pointers at `places`, is released |
| `assigned`, `freshStorage`, `movedOut` | the variable is assigned; holds storage no pointer is in yet; is copied out whole |
| `unmodeled`, `unproven` | something the front end does not follow; a call to a function with no contract |

| `op` | members | meaning |
|---|---|---|
| `count` | `event`, [`var`], [`other`], [`value`], [`places`] | one event of a reference count, see [reference counts](#reference-counts) |

### Bounds

Read when `checks` names `bounds`.

| `op` | members | meaning |
|---|---|---|
| `index` | [`value`], [`count`], [`size`], [`offset`], [`countOffset`], [`sign`] | `value` + `offset` selects an element of storage with `size` elements (negative: not known), or with `count` + `countOffset`. `sign`: `"u"` for an unsigned value |
| `bounded` | `value`, [`below`], [`offset`] | `value` < `below` + `offset` from here on; without `below`, < `offset` |
| `unbounded` | `value` | `value` comes from where nothing bounds it |
| `stepValue` | `value`, [`by`], [`sign`] | `value` changes by `by` |
| `atLeast` | `value`, [`limit`] | `value` >= `limit` |
| `copyValue` | `dst`, `src` | `dst` has the value, and the bounds, of `src` |
| `relationArgument` | [`first`], [`second`], [`declaration`], [`firstOffset`], [`secondOffset`], [`inclusive`], [`secondUnsigned`] | a call passes two values the callee declares to be in a relation |
| `limitArgument` | [`value`], [`callee`], [`parameter`], [`limit`], [`offset`], [`kind`] | a call passes a value the callee declares to be at least `limit` |
| `maintains` | `field`, [`limit`], [`by`], [`inclusive`] | `field` changes by `by`, declared to keep its relation to `limit` |
| `protectedWrite` | `field` | a `field` under a declared relation is written, with nothing said about the relation |
| `establishes` | `field`, [`limit`], [`value`], [`offset`], [`inclusive`], [`limitUnsigned`] | `field` becomes `value` + `offset`, declared to be in relation to `limit` |
| `maintainsLow` | `field`, [`value`], [`offset`], [`assigns`], [`unsigned`] | a write to a `field` declared to be at least a constant |

### Initialisation and tagged unions

Read when `checks` names `initialisation` and `unions`.

| `op` | members | meaning |
|---|---|---|
| `assigned` | `var` | the local `var` has a value from here on |
| `read` | `var` | the local `var`, declared without a value, is read |
| `variant` | `member`, `tag`, [`value`] | `member` of a union is accessed, which is the one in use when `tag` is `value` |

### References into managed storage

Read when `checks` names `references`.

| `op` | members | meaning |
|---|---|---|
| `refer` | `var` | `var` points into the storage each entry of `into` names, or wherever the locals `like` point; `element`: one element of an array is assigned |
| `distinct` | [`names`] | the function declares these parameters and globals to be different objects |
| `referReturned` | `var`, [`into`], [`declaresOther`], [`through`] | the function returns `var`, which points into its parameter `into`, undeclared. With `through`: only may, because `var` is the result of the function `through`, which declares nothing about it |
| `referUsed` | `var`, [`byLoop`] | `var` is used; `byLoop`: by the loop that goes over it |
| `invalidate` | [`what`], [`callee`], [`root`], [`steps`], [`storage`], `how` (declared, possible, released, globals), [`namesGlobals`] | a call to `callee` may move or release the storage below `steps` of `root` |
| `notPreserved` | [`what`], [`parameter`], [`callee`], `how` (declared, possible, released, globals), [`form`] | a function that declares it preserves `parameter` hands it to a `callee` that may not |

### Locks

Read when `checks` names `locks`.

| `op` | members | meaning |
|---|---|---|
| `lock` | `lock`, [`class`] | the lock is taken |
| `unlock` | `lock`, [`class`] | the lock is released |
| `lockNotFollowed` | [`what`], [`callee`] | `callee` takes or releases a lock the front end cannot name |
| `pathsMayChange` | [`callee`] | a call after which a path through a field may lead elsewhere |
| `lockPathAssigned` | `var`, [`src`] | `var`, through which a lock may be reached, becomes `src` or something unknown |
| `guardedAccess` | `field`, [`lock`], [`through`] | `field`, declared guarded by `lock`, is read or written, in the object `through` leads to |
| `guardedAddress` | `field`, [`through`] | the address of such a field is taken |
| `lockedCall` | `callee`, [`lock`] | `callee` declares that `lock` is held when it is called |
| `indirectCall` | [`pointer`], [`acquires`] | a call through `pointer`. With an id, its targets are declared and take the locks `acquires` |
| `undeclaredTarget` | `pointer`, `function`, [`what`] (outside, unproven, callRelies) | `outside` (the default): `pointer` is given a `function` outside its declared targets. `unproven`: it is given a value whose targets are not known, and `function` says what. `callRelies`: a call through `pointer`, whose declared targets a store breaks, and `function` says which. Reported by the ownership check and the lock check alike |
| `undeclaredShared` | `what`, [`lock`], [`type`], [`through`], [`isVariable`] | data other threads can reach is accessed, with nothing declared about it |
| `setOnceAccess` | `field`, [`through`], [`writes`] | a field that is set once, before it is shared, is accessed |
| `confinedUse` | `what`, [`type`], [`through`] | an object of a `type` declared to stay in one thread is used |
| `confinedShared` | `what`, [`type`], [`through`] | ... is handed to another thread |
| `unsharedCall` | `callee`, [`argument`], [`var`] | `callee` declares that no other thread has its `argument` |
| `unshared` | `var` | no other thread has `var` |
| `mayBeShared` | `var`, [`handle`], [`certain`], [`copied`] | from here another thread may. With `handle`, a local struct it was put into: when that one may be shared. `copied`: `handle` is a copy of `var` and holds what `var` holds |
| `threadStart` | [`object`], [`handle`], [`eachOf`], [`inFrame`], [`oneAtATime`], [`first`] | a thread starts and is given `object` |
| `threadJoin` | [`handle`] | the thread of `handle` has ended |
| `lentUse` | `var`, [`eachOf`] | a local that a thread may have been given is used |
| `nextRound` | `loop` | the loop starts another iteration |
| `pointerLoad` | `pointer`, [`from`], [`field`], `origin` (guarded, setOnce, unknown, pointer), [`adds`] | `pointer` is given the value of protected data |
| `pointerUse` | `pointer`, `how` (read, write, kept) | what `pointer` points to is used |
| `fieldTaken` | `field` | the `field` is given another value |

## Checks

`checks` says which checks the description carries the facts of, each `true` for every function or
an array of function names:

```json
"checks": { "bounds": true, "locks": ["push", "pop"] }
```

| member | as in C |
|---|---|
| `bounds` | `@spatial` |
| `locks` | `@threadsafe` |
| `initialisation` | `@initcheck` |
| `unions` | `@typecheck` |
| `references` | `@refcheck` |

Naming a check is a promise: every access it looks at is in the description, or is written as
`unsupported`. A check that is not named does not run, and its operations may be left out.

## Facts

A `facts` member holds declarations and what conditions establish, as plain records. The names and
meanings are those of the fields in [`internal/ir/facts.go`](../internal/ir/facts.go); a field that is left out is
false, 0 or empty, and an unknown one is refused.

| on | fields |
|---|---|
| `if` | `landingId`, `landingThen`, `tagFacts`, `condBounds`, `condLockKey`, `condLockDisp`, `condLockOnThen`, `condPtrL`, `condPtrR`, `condPtrOp` |
| `switch` | `switchKey`, `switchDisp`, `switchPredKey`, `caseValues`, `switchLandingId`, `caseFirst`, `caseLanding`, `firstNoMatch`, `landingNoMatch` |
| a function | `mustUse`, `nothrow`, `isStatic`, `paramContracts`, `invariants`, `lowInvariants`, `copyGaps`, `countRole`, `countSubject`, `countParams`, `countScoped`, `countEnded`, `countEnd`, `countTypes`, `selfAssignCls`, `acquiresLocks`, `releasesLocks`, `callsUnshared`, `unsharedKeys`, `requiresLocks` |
| the file | `noreturnLabels`, `finallyLabels`, `localPtrVars`, `quarantined`, `counted`, `deepFrees`, `escapesLines`, `reallocLines`, `declaredMoves`, `advisories`, `unsupported`, `contractPackages`, `contracts`, `coveredBlocks`, `lockOrder`, `lockSections` |

A bound that a condition establishes, `if (i < 8)`:

```json
{ "op": "if", "line": 3, "facts": { "condBounds": [
    { "key": "i", "onThen": true, "isConst": true, "constLimit": 8 } ] } }
```

## Adoption

As for C: with no `adopted` member anywhere, the file is checked throughout as a single-file
check and counts as not adopted in the coverage figures. `"adopted": true` at the top level
adopts every function; on a function it adopts that function, and the other functions of the
file are then outside the discipline.

In the summary's count of checks over all functions, a described function is counted under
the ownership check and under the [checks](#checks) that run on it like any other. For the rest
it is counted as not checked: the description does not say what it holds for them.

## What a verdict rests on

A function is *verified* when it is clean and every function it hands a resource to is verified as
well. The `calls` of a function say which ones those are.

- `symbol`, among the `facts` of a function, identifies it where a name does not: two overloads,
  or the methods of two classes, can share a name. A call names the same `symbol`. Without one the
  name decides.
- `"unsettled": true` on a call says that which function runs is not known where the call is
  written, as with a virtual call or a call through a pointer. No function's verdict then stands
  for it, and the caller is not verified.
- `reached` holds functions, written as in `functions`, that are checked for the verdict of their
  callers and are not counted themselves: the instance of a template with the types a call uses it
  with. What is found in one is given as the reason its caller is not verified.
- `headers` holds one description for each included file whose functions are called and are to be
  checked, with that file's own `resources`, `facts` and adoption. Their findings are given in the
  same way.

A callee that is in none of these is trusted for what it declares, and the coverage names it.

## Boundaries with other files

A call into a function defined in another file is written as what it does to the caller's
variables — which is the caller's view of that function. In C both sides read the same header.
A description states its side on its own, so it says what that view is:

```json
"imports": [
  { "name": "lib_make", "line": 3, "ownsReturn": true },
  { "name": "lib_release", "line": 4, "params": [ { "index": 0, "contract": "frees" } ] }
]
```

| member | | |
|---|---|---|
| `name` | required | the function, by the name it is linked under |
| `line` | required | where the source declares it; findings about the boundary are reported here |
| `params` | optional | per argument position (from 0), `"frees"` — the function releases it — or `"borrows"` — the caller keeps it. A position not listed is `borrows` |
| `ownsReturn` | optional | `true`: the function hands its result over to the caller |

When the description is analysed together with the file that defines the function —

```sh
koichiro build/app.koir.json src/lib.c
```

— the two views are compared, and a disagreement is `BOUNDARY_CONTRACT_MISMATCH`:

```
example/app.ex:4: error: 'lib_release' is taken here to hold argument 1 as `borrows`, but its definition (src/lib.c:9) declares `frees` — the caller keeps the object and the function releases it: it is released twice, or used after the release [BOUNDARY_CONTRACT_MISMATCH]
```

Each side can be clean on its own while the pair is not; neither language's compiler sees the
other side. An import that no analysed file defines is not compared, and the summary says how
many were and were not:

```
  boundaries stated separately: 3  (2 compared with the definition, 1 with no definition analysed)
```

The way an object is released is compared as well. A resource of the description that names
a function of another analysed file among its `alloc` entries has to declare a `free` that
matches what that function's definition returns: `"alloc": ["make_node"], "free": ["delete"]`
against a C definition that returns `malloc`ed memory is `DEALLOCATOR_MISMATCH`, reported at
the resource's `line`.

## Publishing a description

A vendor can hand out descriptions beside a binary, so that customers check their own code together
with what the functions of the library do. The full description is not made for that: it holds the
names, the paths and some of the texts of the source. `--emit=publish` writes one without them. It
reads C; C++ is refused.

```sh
koichiro-c --emit=publish --public=include/vendor.h --names=map.json -o vendor.koir.json src/vendor.c
koichiro-c --emit=publish --public=include/vendor.h --names=map.json -o vendor-ir src/a.c src/b.c -- -Iinclude
```

A description is about one source. For several, `-o` names a directory, and it gets `1.koir.json`,
`2.koir.json` and so on in the order of the sources. Give all sources of a library in one run: they are read
together, so a contract in one holds for the callers in the others, and a name becomes the same symbol
in all of them. `--emit=full` is the description this document is about, and the default.

| option | |
|---|---|
| `--public=HEADER` | a header that is handed out as well; can be given several times. At least one source has to include it |
| `--names=FILE` | gets the original of each symbol, to read the findings of a customer. **Keep it to yourself.** Without the option no such file is written, and a note says so |
| `-o OUT` | required. The name of the output is a part of the symbols of functions, as in `n5.vendor`, so that those of two libraries are never taken for each other |

### What is hidden

- The names of functions that no public header declares, whether they are `static` or not.
- The names of all variables, parameters, struct members, labels, locks and resources, and the
  expressions made of them. Each becomes a symbol with a serial number (`n1`, `n2`, ...). The numbers follow
  the order of the code, not that of the names, and are no hashes that could be guessed.
- Paths, positions in the text, author notes, strings, and the constant arguments of calls.

### What stays visible

- **The shape of the code**: the number of functions, the branches, loops and calls of each, what it allocates,
  releases, reads and writes, the lines all this is in, and which contracts are declared.
- The names of the functions in the public headers, of the resources declared there, and of the struct
  members those headers contain where a contract of a public function names them (`@frees(b->data)`).
- The names of the functions that are called in the C library, in other system headers (`-isystem`) and
  in public headers. `main` keeps its name as well.
- Numbers the checks compare: sizes, bounds, offsets, limits, steps, and the values of `case` labels and of tags.
- Where the same symbol is used for the same thing.

### What is refused

Nothing is written, and the exit status is 2, when

- a **public function has a pointer parameter without a contract**. Who has only the description could not
  tell what the function does with it. The message gives the function, the parameter and the
  position, and the annotations to choose from: `@borrows(p)`, `@frees(p)`, `@moves(p)`, `@adopts(p)`, or
  `@owns(*p)` for a pointer through which the caller receives an object. Pointers to functions and `va_list` need none.
- a function is used that the given sources do not define and that neither a public nor a system
  header declares. It may be internal, so its name is not handed out silently.
- the description has a member or a word this mode has no rule for.
- the result, which is read again and searched, still holds a name, a path or a string of the source.
  Words of the format do not count as such: a variable `op` does not collide with the member `op`.
- the output or the map would be written over a file that is read, the map would be among the files
  that are handed out, or the directory holds files this run does not write.

A public function that returns a pointer without `@owns` is only noted: callers are told that they have nothing to
release, and there is no annotation that says so expressly.

### What a published description is not

- **It is no proof that it belongs to a binary.** Nothing in it is computed from one. Whoever receives
  it relies on the vendor for that, as for the contracts in the header.
- It is not input for the configured checks: `--effects` is refused with `--emit=publish`. `--safety`
  compares the [effect facts](#effect-facts) with the files they were taken from and needs at least one, and a
  published description names none.

The checks report the same findings, with the same codes at the same lines, as for the full description.
Messages show symbols, and in some of them the symbol of a longer text where the full one shows a short name.

## Effect facts

The configured checks (`koichiro --safety=project.json`) answer questions such as "can this
interrupt handler reach a heap allocation?". They read facts — which function calls which —
and not source text, so a description that carries those facts stands among a project's
`sources` next to C/C++ translation units:

```json
{
  "schemaVersion": 1, "kind": "project", "id": "firmware",
  "sources": ["hal.c", "build/worker.koir.json"],
  "profiles": { "irq": { "forbid": ["heap_allocate", "block"] } },
  "checks": [{ "file": "src/worker.ex", "function": "isr", "profile": "irq" }]
}
```

```json
{
  "schemaVersion": 0,
  "language": "example",
  "functions": [],
  "effects": {
    "inputs": [{ "path": "../src/worker.ex", "sha1": "2fd4e1c67a2d28fced849ee1bb76e7391b93eb12" }],
    "functions": [
      {
        "symbol": "example:worker.isr", "name": "isr", "file": "../src/worker.ex",
        "first": 10, "last": 14, "external": true,
        "calls": [{ "symbol": "c:@F@hal_alloc", "name": "hal_alloc", "line": 12 }]
      }
    ]
  }
}
```

If `hal_alloc` in `hal.c` calls `malloc`, the check of `isr` reports the forbidden effect with
the chain `example:worker.isr` → `c:@F@hal_alloc` → `c:@F@malloc`. A callee that no source
defines and no contract covers is not taken to be harmless: the check is `unverified`.

**Symbols.** A symbol is the identity of a function across all the sources: two units mean the
same function exactly when they write the same string. koichiro does not interpret it. The
C/C++ front end uses Clang's USRs — `c:@F@name` for a C function with external linkage — so a
description that calls into C names its callee that way, and a description's own functions
need symbols no other unit uses for something else.

**Inputs.** `inputs` lists the files the facts were taken from, each with the SHA-1 of its
contents at that time. koichiro compares them with the files on disk and refuses the run when
one differs, so a description cannot outlive the source it describes. At least one is
required. Paths in `effects` are relative to the description.

| member of `effects` | | |
|---|---|---|
| `inputs` | required | `[{ "path", "sha1" }]`, see above |
| `functions` | required | the functions, see below |
| `target` | optional | `{ "triple", "pointerWidth" }` — what the unit was built for; compared with a project's target requirement, which fails without it |
| `arguments` | optional | the build arguments the facts depend on, reported with the result |
| `unsupported` | optional | strings: what in the unit as a whole the front end could not turn into facts. Every check that reaches the unit is `unverified` |
| `requirements` | optional | `[{ "symbol", "profile" }]` — checks the source itself asks for, like `// @verify(profile)` in C |
| `cellStores` | optional | every store into a function-pointer field or variable: `{ "cell", "kind", "symbol"?, "file", "line" }` |

| member of a function | | |
|---|---|---|
| `symbol`, `name`, `file` | required | its identity, the name a project's `checks` use, and the file it is in |
| `first`, `last` | required | the lines it spans |
| `nameLine` | optional | the line of its name |
| `external` | optional | `true`: it can be called from outside the described sources |
| `calls` | optional | its calls, see below |
| `params` | optional | its parameters in order: `{ "symbol"?, "function"? }`, `function: true` for one of function-pointer type |
| `addressTaken` | optional | symbols of the functions it names other than by calling them |
| `pointerStores` | optional | what it assigns to its own function-pointer parameters: `{ "target", "kind", "symbol"? }` |
| `unsupported` | optional | `[{ "line", "reason" }]` — what in this function could not be turned into facts |
| `order` | optional | what it does, step by step. See order of operations below |
| `blockOf` | optional | for a block checked on its own: the symbol of the function it is part of |

| member of a call | | |
|---|---|---|
| `line` | required | |
| `symbol` | required unless `indirect` | the callee |
| `name`, `file` | optional | the callee's name and the file of the call, for messages |
| `indirect` | optional | `true`: a call through a pointer |
| `pointer` | optional | the symbol of the field, variable or parameter an indirect call goes through |
| `functionArguments` | optional | the arguments of function-pointer type: `{ "position", "kind", "symbol"? }` |
| `constantArguments` | optional | arguments that are constants, where they say what a C library function does (the mode of `fopen`, the flags of `open`, the stream of `fprintf`): `{ "position" }` with one of `"string"`, `"integer"` and `"variable"` (a global such as `stdout`). One that is not given counts as not constant |

A `kind` says what a function-pointer value is: `"function"` (a function named directly —
`symbol` is that function), `"parameter"` (a function-pointer parameter of the enclosing
function, passed on), `"null"`, or `"other"`.

**Order of operations.** The checks of protocols, states, borrows and memory follow what a
function does step by step. `order` gives them that:

```json
"order": {
  "parameters": [ { "symbol": "dev", "kind": "pointer", "permission": "writable", "alignment": 8, "bytes": 8 } ],
  "body": { "kind": "scope", "line": 4, "children": [
    { "kind": "call", "line": 5, "symbol": "c:@F@dev_start", "site": 1,
      "void": true, "returnsInt": false, "returnsPointer": false,
      "arguments": [ { "kind": "pointer", "symbol": "dev" } ],
      "argumentValues": [ { "kind": "unknown" } ] } ] } }
```

A parameter's `kind` is `"int"`, `"scalar"` (another number), `"pointer"` or `"other"`, and its
`permission` `"writable"`, `"readonly"` or `"unknown"`. `returnsInt` and `returnsPointer` on
`order` say what the function returns. A `symbol` inside `order` names a variable of the function;
on a `call` it is the symbol of the callee. Every node has a `kind`, and a statement a `line`.
Members in brackets may be left out, and any other shape is refused. Without `order`, the checks
that need it report the function as `unverified`.

A statement is one of:

| `kind` | members | meaning |
|---|---|---|
| `sequence` | `children` | statements one after the other |
| `scope` | `children` | ... whose variables end with it |
| `declare` | `symbol`, `pointer`, `storagePermission`, `storageAlignment`, `storageBytes`, `value` | a local variable. For a `pointer`, `value` is what it points to |
| `call` | `symbol`, `site`, `void`, `returnsInt`, `returnsPointer`, `arguments`, `argumentValues`, [`pointerResultUsed`] | `site` tells the calls of the function apart; `void`, `returnsInt`, `returnsPointer` say what it returns; `argumentValues` are the arguments as values |
| `memory` | `value`, `mode`, `optional`, `accessBytes`, `accessAlignment` | storage is read or written through `value`; `optional`: it may be storage no check follows |
| `mmio` | `mode`, `address`, `width`, `operation`, `value` | a volatile access to a constant `address` |
| `pointerStore` | `symbol`, `value` | the pointer variable `symbol` becomes `value` |
| `pointerValue` | `value` | the value of a pointer is read |
| `pointerFormation` | `value` | a pointer is computed, not used to access anything |
| `pointerResult` | `value` | the pointer an expression yields, for `lastPointer` |
| `pointerDifference` | `left`, `right` | two pointers are subtracted |
| `pointerComparison` | `operator`, `left`, `right` | two pointers are compared |
| `scalarStore` | `symbol`, `value`, [`initialization`] | the variable `symbol` becomes `value` |
| `scalarResult` | `value` | the value an expression yields, for `lastCall` |
| `if` | `condition`, `then`, `else`, [`conditionValue`] | `condition` is `"true"`, `"false"` or `"unknown"`; `conditionValue` says what it tests |
| `while` | `condition`, `conditionReads`, `body`, [`conditionValue`], [`increment`] | `conditionReads` run before each test, `increment` after each iteration |
| `doWhile` | `condition`, `conditionReads`, `body`, [`conditionValue`] | the test comes after `body` |
| `return` | [`value`], [`pointerReturn`] | `value` is what is returned, `pointerReturn` where a returned pointer points |
| `break` |  | leaves the innermost loop |
| `continue` |  | goes on to its next iteration |
| `unknown` | [`reason`] | what the front end could not translate. The check is `unverified` |

A pointer (`arguments`, and `value`, `left`, `right` of the nodes about pointers) is one of:

| `kind` | members | meaning |
|---|---|---|
| `address` | `symbol`, [`offsets`] | the address of a variable |
| `pointer` | `symbol`, [`offsets`] | what a pointer variable points to |
| `lastPointer` | [`offsets`] | what the last call or `pointerResult` yielded |
| `null` |  | the null pointer |
| `value` | [`constant`] | a value that is no pointer, with its `constant` if known |
| `unknown` |  | what the front end could not translate. The check is `unverified` |

A value (`conditionValue`, `argumentValues`, and what is stored or returned) is one of:

| `kind` | members | meaning |
|---|---|---|
| `constant` | `value` | `"zero"` or `"nonzero"` |
| `variable` | `symbol` | the value of a variable |
| `pointerTruth` | `value` | whether the pointer is not null |
| `lastCall` |  | what the last call or `scalarResult` yielded |
| `choice` | `condition`, `then`, `else` | `condition ? then : else` |
| `not` | `value` | negation |
| `==` | `left`, `right` | comparison or logic on two values |
| `!=` | `left`, `right` | comparison or logic on two values |
| `&&` | `left`, `right` | comparison or logic on two values |
| `\|\|` | `left`, `right` | comparison or logic on two values |
| `unknown` |  | what the front end could not translate. The check is `unverified` |

`offsets` are the steps, in bytes, taken from there one after the other; `null` is a step of
unknown size.

A project that pins the compilation of its sources (`compilation` in a contracts document)
refuses a described unit, whose build koichiro cannot compare.

## Checking the format against the engine

`koichiro` reads C and C++ through descriptions as well: `koichiro-c` lowers a file and writes the
description, and the engine analyses that. Each C/C++ test in `tests/` is therefore also a test
of the format. `internal/koir` writes every description of `testdata/` again after reading it and
requires the same meaning, and `testdata/format` holds every operation, member and word of the format.
`tests/run_tests_safety_descriptions.py` runs `--safety` on a project with a
C source and a described unit that calls into it.
