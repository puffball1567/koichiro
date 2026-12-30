# Changelog

All notable changes to koichiro are recorded here. The project was named kenbi up to 0.3.4;
entries up to that release use the name of their time. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/); before 1.0 the interfaces, the annotation vocabulary
and the JSON output may change in any minor version.

## [Unreleased]

## [0.6.5] - 2026-12-30

### Added

- `rebind` in a description can carry `"released": true`: the member holds something new only where what it named was
  released or handed over before. See [the description format](docs/ir_interchange.md).

### Changed

- Inline assembly in a statement expression (`({ … })`) is checked where the order of what happens is known. Before, it was
  always refused with `UNSUPPORTED_CONSTRUCT`.
- The same finding is given once for a line of a function, not once for each way in which the line touches the object.

### Fixed

- **Uses after free, double frees and leaks were missed depending on how an expression was written.** A pointer is now
  followed through offsets and casts (`*(int *)(p + 4)`), members of local structs at any depth and copies of them,
  elements with a constant index, `?:`, the comma operator, assignments used as values, statement expressions, `_Generic`,
  compound literals, conversions to an integer and back, and macros. What an expression does is taken in the order in
  which it happens, also in conditions, loop headers, `&&` and `||`. Code that was reported as clean can get new findings.
- A pointer into an owned object (`p + 8`, `&p[8]`, an alias of them) or read through its address (`*pp`) that is given to a
  function without a contract is reported as `UNCONTRACTED_ESCAPE`, like the pointer itself.
- A `goto` that leaves a statement expression past the release is followed.
- False `LEAK` where the null test has the macro on the left: `if (NULL == p) return 0;`.
- False `LEAK` of a member whose struct was stored in an object of the caller through another name.
- A member still owned when its struct is freed is also reported if it was written through another name of the struct.
- **Contracts on a part of a parameter (`@frees(*p)`, `@moves(p.f)`, `@borrows(p[1])`, `@adopts(p.in.f)`) had no effect for many
  ways to pass the argument**, for instance `&s` for a struct with the member. They now apply for the address of a variable, member
  or element, a pointer to it, an array, a struct by value and a compound literal. `p.a[1]` can be named too, and in the
  body `p[0]` counts as `*p` and `(*p).f` as `p->f`.
- A function that keeps a borrowed part (`@borrows(*p)`) in a global or passes it to a function without a contract is reported as
  `BORROW_ESCAPES`, like one that keeps the parameter itself. Both are also found in `?:`, a comma expression and a statement expression.
- A parameter declared `@frees` that is only stored in a member and not released is reported as `CONTRACT_NOT_HONORED`.
- False `DOUBLE_FREE` where both branches of an `if` hand an object to an `@adopts` parameter.
- **The result of an `@owns` function was not followed when it was put into a member or an element** (`s.f = make();`, `struct s x = { make() };`),
  through `@owns(*q)` or `@owns(q.f)` into one (`fill(&s.f)`), or came through a function pointer with `@calls`. Its leaks were missed, and its
  release was reported as `UNCONTRACTED_RELEASE`.
- An allocation that is only compared (`x = make() == 0;`), and a member that is released on one path only, are reported as `LEAK`.
- What a function stores through `@owns(*q)` is followed until the function ends: an object that is overwritten (`*q = make(); *q = make();`) is
  reported as `LEAK`, and one that is released before or after it is stored is reported as well.
- **An object that a member, an element or `*q` held was forgotten in the next turn of a loop**: `while (n--) s.f = make();` is reported as `LEAK`.
- A pointer that is given to a function without a contract inside a loop is reported as `UNCONTRACTED_ESCAPE`, as it is outside of one.
- `realloc` of a null pointer is followed as an allocation.
- False findings for a loop that runs exactly once (`for (i = 0; i < 1; i++)`), which was taken to run any number of times.
- A member that was null once was taken for null after something else was stored in it, which hid a use after free.
- False `UNCONTRACTED_RELEASE` for a member, or for a variable that takes the object from another one, that a loop releases before it stores the
  next object (`while (n--) { free(s.f); s.f = make(); }`).
- False `LEAK` of a loop that ends with a null pointer: `for (p = make(); p; p = make()) free(p);`.
- False `DOUBLE_FREE`, and missed leaks, in loops that hand objects on from one variable to another
  (`while (n--) { free(prev); prev = cur; cur = malloc(4); }`, or a swap). Such loops no longer end in `LOOP_FIXPOINT_LIMIT`,
  however many variables take part.
- False `OWNED_RETURN_UNPROVEN` for a comma expression or a statement expression after `return`.
- `--emit=publish` turned `ASM_UNDECLARED_CLOBBER` for memory that is read into `UNSUPPORTED_CONSTRUCT`.

## [0.6.4] - 2026-12-29

### Added

- **`koichiro-c --emit=publish` writes descriptions that can be handed out beside a binary.** Internal names,
  paths and texts of the C source are replaced by serial symbols; the functions of the headers given with `--public` keep their names.
  `--names=FILE` writes the originals to a separate file, which is not to be handed out. The findings
  are the same as for the full description. Control flow, line numbers, sizes and the calls to external functions stay visible, and
  a published description is no proof that it belongs to a binary. See
  [Publishing a description](docs/ir_interchange.md#publishing-a-description). Without the option the output is as before.

### Fixed

- **Several contracts in one comment were misread.** Of `// @owns @borrows(p)` only the first was read, and with the
  argument of the second, so that `@owns` said nothing about the result: a caller that lost it was not
  reported. Each contract is now read with its own argument, also behind a comma and on the next line of a block
  comment. Of `@borrows(a) @borrows(b)` the second counts too. Code with such comments can get new findings.
- `// @owns the result (see p)`: parentheses in the words after `@owns`, `@must_use`, `@nothrow` and `@longjmps` were
  taken for their argument.

## [0.6.3] - 2026-12-28

What koichiro checks and reports is the same as in 0.6.2.

### Fixed

- The tests that compare the effects of x86-64 instructions with what processors do run on Intel Macs too.

## [0.6.2] - 2026-12-28

### Added

- **Inline assembly of x86-64 is read**, for Linux, macOS and Windows: extended and basic `asm` statements in the
  AT&T and the Intel syntax, `asm goto`, and Microsoft `__asm` blocks. What the instructions do to the pointers they are given counts like
  the same in C: a use after free, a double free, a leak, an access outside of a buffer or a borrowed
  pointer that is kept is reported at the statement. What koichiro cannot follow is still
  `UNSUPPORTED_CONSTRUCT`, with the reason, and so is all assembly for arm64 and assembly outside of functions.
- `ASM_UNDECLARED_CLOBBER`: a statement changes a register or memory, or reads memory through a pointer, and does
  not say so with an operand or a clobber. `ASM_EARLY_CLOBBER`: an output is written before the last input
  is read, and is not marked with `&`.

### Changed

- **The MCP server is a part of koichiro: `koichiro mcp`.** The server for Node.js is gone, and with it Node.js,
  npm and the build in `mcp/`. **Change the configuration of your MCP client**, which starts
  `node .../mcp/dist/index.js` up to now:

  ```json
  "koichiro": { "command": "/absolute/path/to/koichiro", "args": ["mcp"] }
  ```

  or `claude mcp remove koichiro`, then `claude mcp add koichiro -- /absolute/path/to/koichiro mcp`. `KOICHIRO_BIN` is no longer
  needed; if it is set, it still names the koichiro that runs the checks. Tools, resources and results
  are the same. Error messages about wrong arguments are shorter, and a request that
  is not well formed is answered with an error where it was ignored.
- The archives of a release have one file for all third-party material, `THIRD_PARTY_NOTICES.md`, with the
  license texts at its end; the directory `licenses/` is no longer in them. It covers the examples the MCP
  server shows, which are now in the program and quote some of these projects.

### Fixed

- An assignment to a member in a macro (`s.f = p`) was not seen, and so neither was a use after free or a
  double free through that member.
- A leak was not reported where a member of a local struct holds the pointer too and only some ways release it.
- A pointer into the middle of an object lost that mark when it was stored in a member, and a release
  through the member was not `FREE_INTERIOR`.

## [0.6.1] - 2026-12-26

### Fixed

- Windows: a `koichiro-c.exe` in the working directory hid the one on `PATH`, and C and C++ files were
  refused as if there were none. The one on `PATH` is used; one in the working directory is never started.

## [0.6.0] - 2026-12-26

### Changed

- **koichiro is two programs.** `koichiro` checks and reports; `koichiro-c`, which it starts by itself, reads
  C and C++ with libclang. Keep them in the same directory, or `koichiro-c` on `PATH`. Without it C and
  C++ files are refused with exit status 2, and descriptions are still checked.
- Building from source needs Go 1.26 and a C compiler: `go build -o . . ./cmd/koichiro-c`.
- An unknown option, or an argument for the compiler without a C or C++ file, is refused.
- A number out of range in a description is refused.
- Lists in the output of `--safety` are in a fixed order.

### Removed

- The mini-format (`*.mc`), which only koichiro's own tests used.
- `koichiro.nimble`: koichiro is no longer built or installed with nimble. Use the archives of a release, or
  build from source as above.
- `-d:koichiroLibclang` at build time. `KOICHIRO_LIBCLANG` names the library.

### Added

- `--emit-contracts`: every contract has `symbol`, the identity of the declaration, and
  `parameter`, the parameter by position.
- [docs/known_gaps.md](docs/known_gaps.md) lists forms of code that pass although they contain a defect.

### Fixed

- **A function whose name is made by a macro was left out**, as in `void LIB(close)(…)`, and so was one that
  a macro makes as a whole. The file was reported as clean.
- **An annotation in the body of a function could count for the next function too.** `// @owns(m)` in a
  short function made the function below it one that returns an owned object, which gave false leaks,
  and `// @borrows(q)` could stand in for a contract that is missing.
- A function with a construct that is refused no longer counts under "nothing left unchecked" in the
  coverage.
- **Inline assembly was passed over without a word.** A use after free, a second handle or a jump past the
  release inside `asm` was not reported, and the function counted as checked. An assembly statement
  is now `UNSUPPORTED_CONSTRUCT`, unless it has no operands and no instruction but `nop`. Move it into a function with declared contracts, or mark the line
  `@unsafe`.
- **Assembly outside of functions was passed over without a word**, also in namespaces, `extern "C"`
  blocks and headers of the project. `__asm__(".globl zap\nzap: jmp free\n");` is now
  `UNSUPPORTED_CONSTRUCT`. Where only some functions are under `@koichiro`, it is reported if it names
  something that they use. `--safety` refuses it as well.
- **An asm label hid which function is called.** After `void safe_name(int *p) __asm__("free");` a call of
  `safe_name(p)` was not a release. A declaration whose label names a function that koichiro knows, or
  one the file declares, now counts as that function, also for contracts from other files. A label that
  contradicts the contracts on its declaration, or that names something unknown, is
  `UNSUPPORTED_CONSTRUCT` where the declaration is used; declare on it what is really called. Labels in
  system headers and labels that are the function's own symbol change nothing.
- `--dump-ir` of a file that cannot be read, and an `mmio` block of `--safety` without `base` or `size`
  or with addresses that overflow, ended with an unhandled exception. They are reported.
- **A contract written at a function's definition did not reach the callers in other C and C++
  files.** With declarations that say nothing, `koichiro app.c lib.c` reported no leak, no double
  free and no use after free of what `lib.c` hands out or takes. The contracts (`@owns`, `@frees`,
  `@borrows`, `@moves`, `@adopts`, `@must_use`) and `@allocator` families of all files of a run,
  descriptions included, now hold in every file that only declares the function. C++ overloads are
  told apart.
- **A declaration that contradicts the definition was not reported between C and C++ files.**
  `@borrows(p)` in one file and `@frees(p)` at the definition in another is
  `BOUNDARY_CONTRACT_MISMATCH`, as it was for descriptions.

## [0.5.6] - 2026-12-25

### Fixed

- **A call through parentheses was a call of nothing known.** `(malloc)(n)`, `(make)()` and
  `(free)(p)`, written so that a macro of the same name is not used, were not recognised: a leaked
  result was not reported, a release was `UNCONTRACTED_ESCAPE`, and a `[[noreturn]]` function called
  as `(stop)()` did not end the program behind `@goto_noreturn`. `(*f)(x)` and `(&f)(x)` are read
  as well.
- **An owner built in place from a pointer variable did not take it.** `v.push_back(Unique(q));`,
  `keep(Unique(q));` and `p = Unique(q);` were reported as `UNCONTRACTED_ESCAPE` or `LEAK` of `q`.

## [0.5.5] - 2026-12-25

### Fixed

- **A forward `goto` to a label inside an enclosing loop was refused** as `UNSTRUCTURED_GOTO`, and
  what followed was analysed as if the jump did not happen, which could add a false `DOUBLE_FREE`.
  A jump that only leaves blocks is now followed wherever the label's block is. In the interchange
  format this is how `continue` of an outer loop is written.
- **What holds at a label was read from the statement before it only.** The checks for uninitialised
  variables, bounds and tagged unions did not look at the `goto`s that arrive there: a variable one
  of them left unassigned, or an index one of them had not checked, was not reported, and
  `if (i >= n) goto out; use(a[i]);` was reported although the index is checked.

## [0.5.4] - 2026-12-24

### Fixed

- **An allocation no variable holds was not followed.** `look(malloc(n))` with a function that only
  borrows, `puts(strdup(s))`, `make();` for a function declared `@owns`, `if (malloc(n))` and
  `make()->n` lose the block, and nothing was reported. Such an allocation is now owned like one
  held in a variable: a `LEAK` unless something takes it, `UNCONTRACTED_ESCAPE` where the callee
  declares nothing.
- **What `c ? a : b` does on each side was not followed.** `c ? free(p) : (void)0; free(p);` was
  not reported, and `p = c ? malloc(n) : NULL; free(p);` was reported as a release of something
  unknown. Both are now checked like the `if` they stand for.
- **A copy into a container was taken for a move.** `if (c) v.push_back(std::move(x)); else
  v.push_back(x); return v;` was reported as `USE_AFTER_MOVE` of `v[]`. Naming a class value or a
  `std::shared_ptr` copies it, and leaves the variable what it holds.
- **`std::move` inside an initializer or on one side of `c ? a : b` was not seen.** After
  `auto b = wrap(std::move(a));` or `keep(c ? std::move(a) : nullptr);`, using `a` is now
  `USE_AFTER_MOVE`.
- **An owner class taken by value and declared `@moves`** was reported as not taken over. Its
  destructor releases what it was given.
- **`return p.get();` of a `std::unique_ptr` that ends with the function** is now
  `DANGLING_RETURN`, and `p.release();` whose result is dropped a `LEAK`. Swapping two owners is no
  longer reported.
- **`[[noreturn]]` in front of a declaration was not read**, so a `@goto_noreturn` label that calls
  such a function was reported as `CONTRACT_NOT_HONORED`. A lambda called on the spot is looked into
  as well.
- **The result of `strcpy`, `memcpy` and the others that return their first argument** was not
  known to be that argument: `return strcpy(p, s);` was reported as a leak of `p`, and
  `q = strcpy(p, s); free(p); free(q);` was not reported as a double free.

## [0.5.3] - 2026-12-24

### Fixed

- **A result returned by value was reported as leading into a parameter.** Under `@refcheck`,
  returning a `std::string`, a container of plain values or a record without a pointer got
  `REF_RETURN_UNDECLARED`. Whether a result has to be declared is now decided by what its type can
  hold: a pointer, a reference, a view, or a type with one in it.
- **Data that no other thread can reach was reported as undeclared.** Under `@threadsafe`,
  `UNDECLARED_SHARED_DATA` was raised for a member of a result returned by value or built in place,
  for a struct passed by value, and for a struct a lambda declares for itself. `@confined` above a
  class template was ignored; it now covers every instance of the template. A local put into
  another local struct by an initialiser (`struct View v = { &a };`) counted as shared at once, and
  no declaration helped; it is now shared when that struct is, as after an assignment. A copy of
  such a struct holds what the original held: publishing the copy was missed.
- **`@goto_noreturn` was believed, and for every label of that name in the file.** Neither the code
  behind the label nor what it did was looked at, so a leak or a double free there was reported
  clean. That code is now followed: it has to end the program on every path
  (`CONTRACT_NOT_HONORED` otherwise), and is checked up to that point.
- **`@nothrow` was not checked against the body.** An exception that can leave a function declared
  `@nothrow` is now `CONTRACT_NOT_HONORED`. `return new T(…)` counts as a place where an exception
  can come from.
- **What a constructor is given was not checked.** An owned pointer passed to a constructor —
  `Keep k(p);`, `Keep k{p};`, `submit(Keep(p))`, `new Keep(p)` — crossed the boundary unseen,
  because the first argument of a constructor call was taken for the callee. It is now handed to
  the constructor like to any other function: `UNCONTRACTED_ESCAPE` unless the constructor declares
  a contract (looked up under `Class::Class`). The implicit form `submit(p)`, which builds the
  parameter from `p`, is the same call and reports the same. A standard-library constructor that
  only reads what it is given (`std::string(const char *)`) is a use.
- **`@owns(*out)`, `@moves` and `@adopts` were not checked against the body.** A function declared
  `@owns(*out)` that stored a static buffer into `*out`, or nothing at all, and a function declared
  `@moves(p)` / `@adopts(p)` that did nothing with `p`, were reported clean while their callers
  relied on them. What is stored through an out-parameter is now held to the same rules as an
  `@owns` result, and a `@moves` / `@adopts` parameter has to be taken over —
  `CONTRACT_NOT_HONORED` otherwise.

- **Returning the result of an undeclared call was reported as a definite dependency.** A function
  returning what a callee returned got `REF_RETURN_UNDECLARED` (“points into what its parameter
  holds”) when the callee merely declared nothing, even where the callee's own body was checked
  and returned no such pointer. A callee this run checks for references is now held to its own
  declaration, and the result of one that is not checked is `REF_RETURN_UNPROVEN`, naming the
  callee to declare.
- **A declared `@calls` set was checked only by the lock check, and only at assignments.** The
  ownership check takes from the set what a call through the pointer does to its arguments and
  whether it may jump, so a wrong `@calls` gave a clean result when only ownership was checked.
  Every store into such a pointer is now checked wherever it is written — the initialiser of the
  declaration, an initialiser list, a constructor's member initialiser, an argument passed for a
  declared parameter, taking its address — by both checks. A value whose targets are not known is
  `FN_TARGET_UNPROVEN`, and a call through a pointer whose set a store breaks relies on nothing:
  `FN_TARGETS_NOT_KEPT`.
- **A block whose last pointer was overwritten on one side of a branch, or in a loop, was not
  reported.** `p = malloc(1); if (c) p = malloc(2); free(p);` loses the first block when `c`
  holds. It is a `LEAK` where the paths meet, and in a loop also for the block an earlier turn
  allocated. `while (!p) p = malloc(n);` loses nothing and stays clean.
- **Variables were not followed through a `goto`.** Where a jump met the other paths at a label,
  each path's variables were not brought together: `if (c) { free(p); p = malloc(2); goto out; }
  … out: free(p);` was reported as a leak and a double free.
- **A pointer released at the top of a loop and allocated further down was not followed.**
  `p = NULL; while (n--) { free(p); p = malloc(2); }` was reported as `UNCONTRACTED_RELEASE`.
- **An owner used after its content was moved out was missed in many places.** `p->n = 1`,
  `(*p).n = 1`, `int x = p->n;` and `f(p->n)` after `std::move(p)` were not seen as uses of `p`.
  Every `->`, `*` and `[]` on an owner now is. A class with an owner member that is built from
  `std::move(p)` was reported as moving `p` twice.
- **Member initialisers were not checked.** What `: q(std::move(p)), x((free(p), 1))` moves,
  releases and hands on is now checked with the constructor's body, in the order of the members.
- **A function whose body is a `try` block was not analysed at all.**
- **Annotations about a line acted on the wrong file.** `@unsafe`, `@escapes`, `@realloc` and the
  others that apply to the line they stand on were taken from included files as well, and acted on
  the same line number of the file analysed.
- **Functions of the same name shared one verdict.** Overloads, and methods of different classes,
  are now told apart, so that a clean one no longer stands for another.
- **Findings on a description that covers several files** were all reported under the first one.

### Added

- **Verdicts that follow a call into templates, member pointers and included files.** The
  constructor or function template a call selects is checked as the instance that is called, with
  `std::forward` and argument packs followed. `(obj.*method)(…)` is resolved where `method` is a
  constant. Functions of an included file that is itself under `@koichiro` are checked under that
  file's own annotations. A call whose target is only known at run time — a virtual call, a
  pointer to member that can change — is named in the coverage instead of being left blank.
- **In the interchange format:** `symbol` for functions and calls, `unsettled` for calls,
  `reached`, `headers`, and `whileNull` for loops.

## [0.5.2] - 2026-12-21

### Fixed

- **`@owns` was not checked against the body.** A function declared `@owns` that returned a static
  buffer, a string literal, a borrowed parameter or a pointer into the middle of a block was
  reported clean, although its caller is told to release the result. Each `return` now has to hand
  back an object the function owns, or null. What is provably something else is
  `CONTRACT_NOT_HONORED`, on one path or on all; what nothing connects with an owner — the result
  of an undeclared function, a member, a global pointer, an undeclared parameter — is
  `OWNED_RETURN_UNPROVEN`.

### Added

- **Comments and calls in the interchange format.** A front end can copy the comments of the source
  (`comments`) and write each call as a call (`op: call`). koichiro reads the annotations, and takes
  what a call does from what the callee declares: in the description, in the other files of the run,
  the headers of a C file included, or in the C library. A function written in another language is
  so checked against the contracts of the C functions it calls without stating them again. An
  annotation that is not read in a description is refused.

## [0.5.1] - 2026-12-21

### Added

- **Effects outside the program.** A `--safety` profile can forbid `network`, `process` (starting
  another program), `file_write` and `output`, in a function and everything it calls. The common
  functions of the C library are known, and where the arguments decide (`fopen`, `open`, `fprintf`,
  `write`) the constants of the call are read; a call they do not settle is `UNSETTLED_EFFECT`. A
  contracts document speaks about these effects when it has `"effectVocabulary": 2`; a contract
  from one without it is `UNSTATED_EFFECT` where a profile forbids one of them. Results of
  profiles that name none of the four are unchanged.
- Interchange format: `constantArguments` on a call of the effect facts.
- **The agent skill, rewritten** (`integrations/agent/koichiro/`, in the release archives under
  `skill/`). A short `SKILL.md` with the working loop, and references read when needed: every
  annotation, every finding code with what resolves it, `--safety`, and how to bring koichiro to an
  existing project. The test suite runs its examples through koichiro and fails when a code or an
  annotation is missing. It replaces the single file `integrations/agent/SKILL.md`; the skill's
  name is now `koichiro`.

## [0.5.0] - 2026-12-20

### Added

- **The IR interchange format carries every check.** A description can now hold all the engine
  reads: the rest of ownership (`switch`, jumps and labels, exceptions and their handlers,
  non-local jumps, stores, members, arenas, reallocation, owners that release in a destructor,
  reference counts) and the facts of the bounds, lock, initialisation, tagged-union and reference
  checks, which run on a described function when the description names them under `checks`.
  Every C/C++ test and demo goes through the format with the same findings and nothing lost;
  before, 53 tests did.
- **The order of operations in described units.** A function of a description can carry what it does
  step by step (`order`), so the protocol, state, borrow and memory checks of `--safety` follow it
  into the C functions it calls and back. A tree of any other shape is refused.
- `@set_once` on a struct member: written before the object is shared and only read afterwards.
  A write elsewhere in a `@threadsafe` scope is `SET_ONCE_WRITTEN`.
- `@unshared(<parameter>)` on a function: no other thread can reach the object during the call.
  Every call is checked (`NOT_UNSHARED`): which threads were given an object, and whether they
  have been joined, is followed.
- `LENT_TO_THREAD`: a local variable used, or left behind by a return, while a thread that was
  given its address may still be running.
- `@lock_start(<name>: <lock>)` … `@lock_end(<name>)` around code that works under a lock: the data
  it uses is protected by that lock, there and in the rest of the file. Files analysed together
  are compared by the name (`LOCK_SECTION_MISMATCH`).
- `@confined` on a struct or a variable: one thread at a time uses it. `CONFINED_SHARED` where that
  does not hold.
- A pointer taken from a `@guarded_by` or `@set_once` field is followed: using it after the lock is
  released is `UNGUARDED_ACCESS`, letting it out of the function `GUARDED_ESCAPE`.
- `@guarded_by` accepts a global lock or a `@lock_class`, for a lock that is not beside the field.
- **Checks counted over every function.** The summary now divides all analysed functions, for
  each check (ownership, bounds, locks, initialisation, tagged unions, references), into three
  groups: the check ran on the function, the function holds nothing the check looks at, or it
  holds something and the check did not run. `nothing left unchecked` gives the functions in
  the first two groups for every check. The counts add up across the files of a run. They
  report reach and never decide the result. A function read from an interchange description
  counts as not checked for the checks the description does not name. In the JSON output they are `coverage.functions`,
  `coverage.checks` and `coverage.nothingLeftUnchecked`; the MCP summary states them in one
  line.

### Fixed

- **`@raii` destructors that release nothing.** The destructor of an `@raii` class was checked
  only against members a constructor's body allocates, and only when the class wrote a destructor.
  Now:
  - a class with no destructor of its own (none written, or `= default`) is a `LEAK` at each
    member its constructors allocate: the compiler's destructor releases nothing;
  - a member allocated in a constructor's member initializer list, or by a default member
    initializer, has to be released like one allocated in the body;
  - a destructor whose class has a constructor defined in another file is
    `RAII_CONSTRUCTOR_ELSEWHERE`: what it has to release cannot be known in its own file.
- **Allocations stored without a variable in between.** `s->data = malloc(n)`, `*out = malloc(n)`,
  `a[i] = malloc(n)`, a C++ member initializer and a default member initializer were accepted
  undeclared. They are now `UNKNOWN_RESOURCE` like any other undeclared allocation, and one stored
  where no tracked path leads is `ESCAPE_UNCHECKED` unless declared `@owns(*out)` or `@escapes`.
- **Template bodies on Windows.** For Windows targets clang leaves the body of an unused template
  unparsed, and koichiro passed over it. It is now always parsed.
- **Initializer lists.** `struct S s = { make() };` and `T *a[2] = { p, make() };` are followed as
  the assignments they stand for, designators included: leaks, double frees and uses after free
  through such a member or element were not reported.
- **One variable, two live objects.** After `if (c) z = x; else z = y;`, releasing or returning
  only `z` leaves the other object behind and is now a `LEAK`.
- **`// @move` on an assignment** had no effect. It now gives the source name up.
- **`@initcheck` and `&v`.** Taking the address of an uninitialised variable counted as assigning
  it. A read before any call or store through a pointer is now `USE_OF_UNINITIALIZED`.
- **Accesses the lock check passed over.** In a `@threadsafe` scope these were reported clean,
  or counted as nothing to check:
  - a field of a struct that holds a lock, with nothing declared about it. It is now
    `UNDECLARED_SHARED_FIELD`, whether or not a lock is held. Declare the field `@guarded_by`
    or `@set_once`, and the functions that run before or after it is shared `@unshared`;
  - a struct that holds no lock and a variable every thread can reach, with nothing declared:
    `UNDECLARED_SHARED_DATA`;
  - a `@guarded_by` field read in the condition of an `if` or `switch`, or reached through
    anything but a plain variable (`o->s->n`, `v[i].n`, `get()->n`). A lock taken through the
    same path (`&o->s->lock`) is followed;
  - an access after a loop left by `break` with the lock released, after a `goto`, in a later
    iteration of a loop that releases the lock, or through a pointer that designates another
    object than the one locked.
- **Lock balance across loops.** `DOUBLE_LOCK`, `UNLOCK_WITHOUT_LOCK` and
  `REQUIRED_LOCK_NOT_HELD` are found in the second iteration of a loop, and through a second
  pointer to the same object.
- A lock named by an expression that is not followed (`&get()->lock`) was ignored, so it could
  be leaked unseen. It is `LOCK_NOT_FOLLOWED`.
- A function that declares `@requires_lock` or `@releases` starts with that lock held; its own
  accesses to the fields it guards were reported as unguarded.
- **A release in a `for` increment on the `continue` path** ([#48]). A `continue` runs the
  loop's increment before the next iteration, but what the increment does was applied only on
  the path that reaches the end of the body. A resource released before `continue` and again
  by the increment was not reported; it is now `DOUBLE_FREE`.

### Changed

- The coverage summary names the `@koichiro` marker only when every input is C or C++. With an
  interchange description among the inputs the lines read `adopted` and `blocks adopted`.

## [0.4.4] - 2026-12-14

### Added

- **Described units in `--safety` projects.** The interchange format carries the facts the
  configured checks read — the calls each function makes and what it does with function
  pointers — in a new `effects` member, and a `.koir.json` file can be listed among a
  project's `sources`. A function written in another language is then checked together with
  the C code it calls into: a forbidden effect two calls away in C is reported with the whole
  chain. The description names the files its facts were taken from with their digests, and a
  run is refused when one of them has changed. Checks that depend on the order of operations
  (protocols) report a described function as `unverified`.

- **Allocated on one side, released on the other.** How an object is released has to match
  how it was allocated, across files and languages. Where a function a resource names as its
  producer is defined in a file of the same run, what it really returns is compared with
  the releases the resource declares; a release that goes through functions defined in the
  run is followed to what it finally calls. `malloc`ed memory from a C file declared released
  with `delete` in a C++ file, an object made with `new` declared released with `free`, and
  `alloc: malloc, free: delete` in one file are `DEALLOCATOR_MISMATCH`. A release no
  analysed file defines cannot be compared and is not reported.

### Fixed

- An object moved from and given a new value in every iteration of a loop was reported:
  `Item old = std::move(current); current = Item(old.value + "x");` in a loop drew
  `DOUBLE_MOVE` at the move and `USE_AFTER_MOVE` after the loop. Where the loop's entry and its
  back edge meet, the origin that had been moved away — and that nothing named any more — was
  still carried into the next iteration. (#42)
- An owner moved to another owner in every iteration and never given a value again
  (`std::unique_ptr<int> old = std::move(current);` in a loop) was not reported: the record
  of the moved-from handle was not carried around the loop. It is `DOUBLE_MOVE` now.

## [0.4.3] - 2026-12-12

### Added

- **Boundaries between languages.** An interchange description states what it takes each
  function defined elsewhere to do with its arguments and its result (`imports`). Analysed
  together with the file that defines the function, the two views are compared, and a
  disagreement is `BOUNDARY_CONTRACT_MISMATCH`: the caller gives an object up that the function
  only borrows, keeps one the function releases, or the two disagree about who owns the
  result. The summary counts the imports that were compared and those no analysed file
  defines.

- **Reading a moved-from object is `USE_AFTER_MOVE`.** What an object of a class holds after
  it has been moved from is not defined by the language: reading it breaks no memory, but
  nothing can be expected of the read. A `std::string`, a container or an object of one of
  the program's classes that some `std::move` in the function names is followed from there,
  and reading it — a member call, passing it on, copying it, taking its address, walking it —
  before it is assigned again is reported (for the standard library's classes `clear()`,
  `assign()`, `reset()` and `emplace()` count as well). Moving it a second time is
  `DOUBLE_MOVE`, and moving a value received by lvalue reference is `BORROW_MOVED`. A copy is
  not a move, plain old data and scalars keep their value and are not followed, and neither
  is a value nothing moves.
- **`@valid_after_move`** above a class, or `@valid_after_move(Name)`, declares that the class
  defines the state a moved-from object is left in, so reading one is reading a defined value.
  The declaration is checked against the class's move constructor and move assignment: a
  member of a type that is unspecified after a move must be assigned again after it is moved
  from, a defaulted move needs every member to be defined after a move, and the body has to
  be in the analysed sources. A declaration that cannot be established has no effect, and the
  advisory `VALID_AFTER_MOVE_NOT_ESTABLISHED` gives the reason.

### Changed

- The list of `@unsafe` vouches names the finding each one suppressed: `f (line 6):
  UNCONTRACTED_ESCAPE` in the text summary, and a `code` member in each entry of
  `unsafeVouches` in the JSON output. The MCP server's summary shows it too.

### Fixed

- A use written in the left operand of an overloaded operator, or in the object of a member
  call, was not seen: `std::cout << *a << "\n"` after `a` was moved from reported nothing,
  because the outer `<<` has `std::cout << *a` as its left operand and calls there were not
  examined. They are examined now, so the use is `USE_AFTER_MOVE`. (#37)
- An owner that received its resource back was still treated as moved from: after
  `b = std::move(a); a = std::move(b);` a use of `a` was reported as `USE_AFTER_MOVE`.

## [0.4.2] - 2026-12-11

### Added

- **IR interchange format (experimental, `schemaVersion` 0).** A front end for another language
  can hand its functions to koichiro as a JSON file (`*.koir.json`), which is analysed like a C
  file by the same engine. Version 0 covers ownership: allocation, release, use, copies, moves,
  returns, branches and loops, with resources and `frees` / `borrows` / owned-return contracts.
  A description koichiro does not fully understand is refused, and a construct the front end
  could not translate is written as an `unsupported` operation and reported. See
  `docs/ir_interchange.md`.
- IR interchange format: `deref`, parameters with the contract `"none"` (nothing declared:
  releasing one is `UNCONTRACTED_RELEASE`), and the `owner` / `size` names of a resource.
- `tests/run_tests_ir_roundtrip.nim` writes each C/C++ test out as an interchange description,
  reads it back and compares the findings: 53 of the 388 tests are expressible in
  `schemaVersion` 0 and round-trip; the writer refuses the others with the reason.
- Findings about a program read from an interchange description name a contract the way the
  description does (`frees`, `borrows`) rather than as a C comment annotation, and do not
  suggest C-only remedies. Findings about C/C++ are unchanged.

## [0.4.1] - 2026-12-10

### Fixed

- Reference counting (C++): `delete` / `delete[]` of storage that still holds pointers to
  counted objects was not reported. It is `COUNT_LEAK`, as with `free`. A class that declares
  its own destructor gives its members up there: `delete` of such an object asks nothing of
  the caller, and the destructor is `COUNT_LEAK` where a member may still hold a pointer with
  its share when it returns. Code that 0.4.0 accepted with such a `delete` or destructor will
  draw the finding (#25).
- Reference counting (C++): a release in a destructor, or right before the `delete` of the
  object that stores the pointer, was reported as `COUNT_SLOT_DANGLING`. The storage cannot be
  read again (#26).

## [0.4.0] - 2026-12-10

### Changed

- **The project is renamed from kenbi to koichiro.** Everything that carried the old name
  carries the new one:
  - the executable is `koichiro` (`koichiro.exe`), and the release archives are
    `koichiro-<version>-<target>`;
  - the opt-in marker is `// @koichiro` (`// @koichiro file`). A file that still has a `@kenbi`
    marker is refused with a message that names the new spelling, rather than read as a file
    without a marker;
  - the environment variables are `KOICHIRO_LIBCLANG`, `KOICHIRO_BIN` and
    `KOICHIRO_TIMEOUT_MS`;
  - the MCP server is `koichiro-mcp`, and the nimble package is `koichiro`;
  - the repository is `github.com/puffball1567/koichiro`. Links to the old address are
    redirected.

  To move a project over: replace `@kenbi` with `@koichiro` in its comments, and the command
  and variable names in its scripts and CI.

### Fixed

- Reference counting: the `COUNT_LEAK` for an automatic struct that goes out of scope holding a
  pointer with its share was reported at line 0 when the function ends without a `return`
  statement. It is reported at the line the function body ends (#23).

## [0.3.4] - 2026-12-09

### Fixed

- Reference counting: freeing a table right after releasing the pointers it holds
  (`buf_release(a->table[i]); … free(a->table);`) was reported as `COUNT_SLOT_DANGLING`. The
  deallocated storage cannot be read again, as when the object itself is freed. A call before
  the table is freed, or the deallocation of other storage, is still reported (#16).
- Reference counting: storage that holds pointers to counted objects could be deallocated
  (`free(h)` with `h->buf` never released, `free(a->table)` with the elements never released)
  without a finding. It is `COUNT_LEAK` at the deallocation unless each pointer was released or
  is known to be null; the elements of an array or table count as released when a loop
  released them one by one. Code that 0.3.0 to 0.3.3 accepted with such a deallocation will
  draw the finding (#17).
- Reference counting: `memcpy` / `memmove` over a table of pointers to counted objects, and
  `memset` over storage that holds such pointers, were not reported. They are
  `COUNT_UNPROVEN`, as the copy of a struct holding such pointers already was: the copies hold
  no shares, and an overwritten pointer loses its own. Clearing storage nothing was stored
  into yet (`p = malloc(…); memset(p, 0, …)`) is accepted (#20).

## [0.3.3] - 2026-12-07

### Fixed

- Reference counting: a share taken with the retain function on a parameter the function
  borrows, and not given back on some path, was not reported. It is `COUNT_LEAK`, at the call
  that took it, like a share of an object the function created. Code that 0.3.0 to 0.3.2
  accepted with such a path will draw the finding.

## [0.3.2] - 2026-12-06

### Changed

- The README states what the prebuilt binaries need and where they are tested: glibc 2.35 or
  later for the Linux binary; no binary for macOS on Intel or Linux on arm64, which build from
  source; tested with libclang 14 to 20 on Linux, Homebrew's LLVM 18 on macOS and LLVM 20 on
  Windows, with the libclang of Xcode searched for but not part of those tests. The program
  itself is the same as 0.3.1.

## [0.3.1] - 2026-12-05

### Added

- Prebuilt binaries for Linux (x86-64), macOS (Apple silicon) and Windows (x86-64) are attached
  to each release, with their SHA-256 checksums. Every test suite is run on each of the three
  before its archive is made. libclang is not in the archives.
- kenbi runs on macOS and Windows, and the suites are run there in CI.
- The libclang to load is chosen when kenbi runs: the environment variable `KENBI_LIBCLANG`
  names it, and without it kenbi looks under the names and in the places each system's packages
  use (Homebrew's LLVM, the Xcode Command Line Tools and Xcode on macOS; the `PATH` and
  `C:\Program Files\LLVM\bin` on Windows). When none can be loaded kenbi lists what it tried.
  `-d:kenbiLibclang=...` at build time still sets a build's default.
- libclang 19 and 20 are supported, and are part of the CI matrix (14 to 20).

### Fixed

- A libclang that is not where it was built to be - Homebrew's, or one unpacked by hand - did
  not find clang's builtin headers (`stddef.h`, `stdarg.h`, `stdatomic.h`), and every file
  including one was refused. kenbi passes the resource directory beside the library it loaded,
  unless the compile line names one.
- With the headers of macOS, `memcpy`, `memset`, `strncpy`, `snprintf` and their relatives are
  macros over the compiler's checked builtins (`__builtin___memcpy_chk`), and the size and
  buffer checks (`UNVALIDATED_SIZE`, `INAPPROPRIATE_BOUND`) did not see them. Such a call is now
  read as the call the source wrote.
- A closure passed where a `std::function` is expected was not found inside the conversion
  libc++ makes, so `UNSUPPORTED_CONSTRUCT` was not reported for it.
- In C++, a call of a memory, string or conversion function of the C library is not a way out
  by unwinding. glibc says so on each declaration; with the libraries of macOS and Windows such
  calls drew `LEAK_ON_THROW`.
- With libclang 19 and 20, a finding in code that comes from a macro was reported at the
  macro's definition instead of where the macro is used, and `setjmp` and the atomic operations,
  which are macros, were not recognised.
- On Windows the console is set to UTF-8, which kenbi's messages are written in.

## [0.3.0] - 2026-12-01

### Added

- Reference counting. `// @refcounted T { count: field, retain: f, release: g }` (optionally
  `destroy: h`) declares a type whose objects are shared by counting references, and kenbi
  follows the shares each function holds along every path: a share given up that is not held
  (`COUNT_OVER_RELEASE`, `COUNT_NO_SHARE`), one never given back (`COUNT_LEAK`), an object
  used when nothing is known to keep it alive (`COUNT_USE_AFTER_RELEASE`), a stored pointer
  overwritten with its share still out or left behind after its release
  (`COUNT_SLOT_OVERWRITTEN`, `COUNT_SLOT_DANGLING`), the counter written or the object freed
  outside the type's own functions (`COUNT_DIRECT_WRITE`, `COUNT_DIRECT_FREE`). The retain
  and release functions are checked against the declaration (`COUNT_RETAIN_MISMATCH`,
  `COUNT_RELEASE_MISMATCH`), and what the check cannot follow is `COUNT_UNPROVEN`. Plain and
  atomic counters, free functions and C++ member functions (`p->AddRef()`, `delete this`).
  `explain_finding` (MCP) has a worked example for each of the eleven codes; the three-state
  corpus has 77 entries.
- `explain_finding` (MCP) answers a finding of the configured checks with a worked example,
  as it does for memory safety: three small projects — what triggers the finding, a half-fix
  that is still not accepted, and the fix — each with the answer `kenbi --safety` gives for
  it. The examples are in `demo/safety_three_state`, one per finding of the effect checks
  (ten), and `demo/verify_safety_three_state.py` runs every state; it is part of
  `nimble testall`.
- `// @distinct(a, b)` above a function declares the parameters and globals it names to be
  different objects for the length of a call. Each call is checked: the same object passed for
  two of them is `DISTINCT_ALIASED`, a pair nothing shows to differ is `DISTINCT_UNPROVEN`.
  Inside the function, storage reached through one is not storage reached through another.
- `// @invalidates()` with nothing between the parentheses declares that a function reallocates
  and releases nothing.
- `@refcheck` follows struct and class values that carry a pointer — a slice, a cursor, an
  iterator type of the program's own — when they are the result of a function or a copy of
  one. The type needs no declaration; `@returns_into` on the function says what the value
  refers into, and a function that returns such a value built from a parameter without
  declaring it is `REF_RETURN_UNDECLARED`.
- `explain_finding` (MCP) has worked examples for `UNIQUE_UNPROVEN`, `UNIQUE_ESCAPES`,
  `SETJMP_CLOBBERED`, `DISTINCT_ALIASED` and `DISTINCT_UNPROVEN`. The three-state corpus has
  66 entries.

- `--safety`: a call through a function-pointer parameter is followed to the functions passed
  for that parameter on the call path — by name, through a function that hands the pointer on,
  or assigned to the parameter in the body; a null pointer is nothing to call. A pointer whose
  value the source does not settle (a struct field, a parameter of an exported function, a
  value the function did not store itself) takes an effect contract on its own symbol, which
  the `UNRESOLVED_EFFECT_CALL` finding now names (`c:@S@config@FI@read`,
  `c:@F@walk@param:visit`). A callback a function keeps in a local of its own and reads back
  is resolved without one.
- `--safety`: a contract on a function pointer is checked against every function the analysed
  sources store in it — by assignment or initialiser. A stored function with an effect the
  contract does not declare is `CONTRACT_EFFECT_MISMATCH`, at the store; a store of something
  that is not a named function is `CONTRACT_STORE_UNKNOWN`.
- `contracts/c-library.contracts.json`: a contract package for the C string and memory
  functions and the compiler builtins, for `--safety` projects to opt into. A contract file
  marked `"library": true` may have entries a project does not use.
- `demo/freertos/`: a reproducible measurement of the execution-context check on the FreeRTOS
  kernel. For each of the 132 functions the kernel exports, kenbi is asked whether it may run
  in an interrupt, with the port layer declared by contract, and each verdict is compared
  with the compiler's call graph: on the released source and over 40 seeded faults, 5,412
  verdicts, none wrong. All 20 `…FromISR` functions are accepted. kenbi needed no change.
- `demo/littlefs/`: a reproducible measurement of the `--safety` effect check on littlefs
  against the compiler's call graph (2,774 verdicts over the released source and 40 seeded
  faults, none wrong).

- MCP: `check_configured_safety` runs the configured checks (`--safety`) on a project file and
  summarises the violations, what could not be decided, what resolves each finding and the
  assumptions a passing result rests on; `kenbi://safety` is the reference for the project
  file, `// @verify(profile)`, effect contracts and function pointers; `explain_finding`
  answers for the findings of the configured checks.

### Changed

- `@refcheck` follows storage a call is not handed. A function of the program that declares
  nothing may reallocate any storage behind a pointer — through a global, or another pointer
  to the same object — so a pointer kept across a call to it is `REF_UNPROVEN`, whether or not
  the object is among the arguments; a `const` parameter is no longer taken as a promise. An
  object that is reallocated may be the one another pointer points into, unless they are
  declared `@distinct`, one of them is an `@unique` parameter, or the storage is the calling
  function's own. Code that passed 0.2.0 by keeping a pointer across an undeclared function
  of the program, or across the reallocation of another parameter, will draw findings.
- `--safety`: a `sizeof` or `_Alignof` whose value is a constant no longer makes a function
  `unverified`; its operand is not evaluated. A `sizeof` of a variable length array type is
  still refused.
- A declaration of what a function reallocates is complete: with `@invalidates(...)` or
  `@preserves(...)` on it, a function reallocates and releases nothing beyond what
  `@invalidates` names, and its body is checked against that. Its callers no longer need a
  `@preserves` for each other parameter.

## [0.2.0] - 2026-11-24

### Added

- `// @unique(param)` above a function declares a pointer parameter exclusive for the call: no
  other argument reaches the object it points into. Every call is verified — the same object
  passed twice is `UNIQUE_ALIASED`, a pair nothing shows to be distinct is `UNIQUE_UNPROVEN` —
  and the body may not store the pointer where it outlives the call (`UNIQUE_ESCAPES`).
- `@borrows` and `@unique` parameters are checked for outliving the call: the body may not store
  the pointer or a copy of it in a global, a field or through another pointer, nor pass it to a
  function whose parameter is not itself `@borrows` / `@unique` (`BORROW_ESCAPES` /
  `UNIQUE_ESCAPES`). The C library's readers and writers and declared deallocators are known.
  A `@borrows` function that hands its pointer to an undeclared function will now draw a
  finding; declare the receiving parameter.
- A new opt-in check, `// @refcheck`: a pointer, reference, iterator or view into storage another
  object manages (`p = buf->data`, `&v[0]`, `v.begin()`, `s.c_str()`) may not be used after a
  call that may have reallocated or released that storage. Functions declare which they are
  with `// @invalidates(param)` / `// @preserves(param)` (also as `@contract` keys); a
  `@preserves` body is verified. `realloc`, `free` and the standard containers' methods are
  known. Findings: `REF_INVALIDATED`, `REF_UNPROVEN`, `REF_NOT_PRESERVED`. The scope reported
  with each result gains a `references` entry. Followed: pointer, reference and iterator
  variables, views (also built from their parts), pointers kept in members of local structs
  and in elements of local arrays, and closures (what a lambda captures, and what its body does where the
  closure is used).
- `// @returns_into(param)` (also a `@contract` key) declares that a function's result points
  into storage reached through a parameter, so a pointer obtained from an accessor is followed
  under `@refcheck` like one read out of the object. A function that returns such a pointer
  without declaring it is `REF_RETURN_UNDECLARED`; the result of a function that declares
  nothing is taken to point into what any of its pointer arguments may hold.
- `--format=sarif` writes the findings as a SARIF 2.1.0 log for code-scanning services. Each
  result carries a fingerprint that does not depend on its line.
- `--write-baseline=PATH` records the findings of a run, and `--baseline=PATH` reports only the
  findings that are not in that record; only those decide the exit code. Findings are matched
  by file, code and message, so they are followed as code moves. With a baseline, JSON findings
  carry `baseline` (`new` / `known`) and SARIF results `baselineState`.
- `explain_finding` (MCP) has worked examples for the new findings: `UNIQUE_ALIASED`,
  `BORROW_ESCAPES`, `REF_INVALIDATED` (C and C++), `REF_UNPROVEN`, `REF_NOT_PRESERVED` and
  `REF_RETURN_UNDECLARED`. The three-state corpus they are generated from has 61 entries.
- Every opt-in marker takes `file` — `// @kenbi file`, `// @spatial file`, `// @refcheck file` —
  to cover the whole file wherever it is written. Without it a marker still covers the function
  just below it, or the file when no function follows within a few lines.

### Changed

- Bounds (`@spatial`): an index or a length that is not a variable plus or minus a constant — a
  product, a call, two variables, a nested read — is now reported (`UNVALIDATED_INDEX` /
  `UNVALIDATED_SIZE`), since no bound check can be matched to it; previously such an access was
  not checked at all. Store the value in a variable and bound that. Code that passed only
  because its index was not read will now draw findings (#7).
- Bounds: a constant index or length, `x % K` and `x & K` are checked against a fixed-size
  buffer (`tab[8]` on an 8-element array, `memcpy(dst, src, 16)` into 8 bytes), and `*(p + i)`
  is checked as `p[i]` (#7).
- Bounds: a constant index or length into a buffer of variable size (`buf[0]` on
  `malloc(n * …)`, `memcpy(dst, src, 4)` into a `@counted_by` buffer) is reported unless the
  size is shown large enough, by a check on the path (`if (n >= 1)`, `if (n == 0) return;`) or
  by a declared `@invariant(n >= K)`.
- An `@invariant` on a function's parameters — `@invariant(param >= K)`, or a relation between
  two parameters such as `@invariant(next <= num)` — is verified at each call under `@spatial`:
  the arguments must be shown to satisfy it, else the call is `INVARIANT_NOT_MAINTAINED`.
  Previously it was assumed of every caller.
- Agent guidance (`integrations/agent/SKILL.md`): adds the opt-in axes (`@spatial`,
  `@initcheck`, `@typecheck`, `@threadsafe`, non-local jumps), the procedure for the kenbi MCP
  tools, a per-code table of what resolves each finding, and the changes that do not resolve
  one (`@unsafe` to silence, removing a marker, declaring what does not hold).

### Fixed

- Bounds: `i++`, `--i`, `i += k` and `i = i ± k` move the bounds of the value they change, as a
  statement or inside an expression (`buf[i++]`, `buf[++i]`), on variables and fields. Before,
  `if (i < n) { i++; buf[i]; }` passed. `i &= K` / `i %= K` bound the value to `K` instead of
  marking it as checked against any buffer (#8).
- Bounds: a bound checked before a `switch`, a loop or a `try` holds after it only if it holds
  on every path through it, and each loop iteration starts from what the previous one left. A
  `do … while (c)` no longer applies `c` to its first iteration, a `continue` in a `for` runs
  the increment, and an access in a statement reads its index as it was before that statement
  assigns it (`i = tab[i] % 8`) (#9).
- Fall-through between the cases of a `switch` is followed. A case that can reach its end runs
  on into the next one, and every check now analyses that path: a release repeated along it is a
  double free, a lock released before it is not held after it, and a `case VALUE:` no longer
  proves its value for code reached by falling into it. Previously each case was analysed as if
  entered only at its own label, so such a path was missed (#6).
- Lock checks: a `switch` case that returns no longer takes part in the state after the switch,
  so a release after the switch is not reported as `UNLOCK_WITHOUT_LOCK` because of it.
- `SETJMP_CLOBBERED`: a plain assignment to the local, where a jump lands, is no longer reported
  as a use of its value.
- `SETJMP_CLOBBERED` follows a local along the paths a longjmp takes instead of looking only
  inside the landing branch. A use after a landing branch that falls through, or after a
  `switch` on the setjmp that a landing case breaks out of, is reported; a local assigned again
  before the use, or not changed since the setjmp last ran, is not. A local array changed
  through an element or handed to a callee, and a struct changed through a member, count as
  changed (#5).

## [0.1.3] - 2026-11-17

### Added

- Landing sites in more forms: `switch (setjmp(b))` (case 0 is the first return, the other cases
  where a jump lands), and an `if` or `switch` on a setjmp at any depth of the function — inside a
  block, a branch, a case or a loop. A jump returns to the latest setjmp on its jmp_buf that ran
  before it, which can be one later in the source when a loop surrounds both; when none is
  certain to have run, the jump may also leave the function and is checked as an exit as well.

### Changed

- `UNSUPPORTED_SETJMP` remains for a setjmp as an expression statement, a loop condition or an
  assignment, or inside a `try` block.

## [0.1.2] - 2026-11-16

### Added

- Landing sites. `if (setjmp(b))` at the top level of a function (also `!setjmp(b)`,
  `setjmp(b) == 0` / `!= 0`) is analysed as the place a longjmp to `b` returns: every later call
  that may jump to `b` is a path into the landing branch, which is checked, with what follows it,
  from all of those paths — a release that does not match on one of them is reported like any
  other. A function's jmp_buf is declared with `@longjmps_to(<expr>)`, or `longjmps: <expr>` in
  `@contract`, where `$N` or a parameter name stands for the call's argument. New codes:
  `UNKNOWN_LONGJMP_TARGET` (a jump after a setjmp whose buffer is not declared),
  `LONGJMP_TARGET_MISMATCH` (a body that jumps somewhere other than it declares),
  `SETJMP_CLOBBERED` (a non-volatile local changed after the setjmp and read where the jump
  lands). In C++, an object declared after the setjmp and in scope at a jump back to it is
  `LONGJMP_SKIPS_DESTRUCTOR`.

### Changed

- `UNSUPPORTED_SETJMP` is now reported only for a setjmp in a form kenbi does not model.

## [0.1.1] - 2026-11-13

### Added

- Non-local jumps. A call to `longjmp` / `siglongjmp` is an exit that runs nothing on the way
  out, and a call to a function declared `@longjmps` a possible one: a raw owner still held there
  is `LEAK_ON_LONGJMP`, and in C++ an object in scope with a non-trivial destructor is
  `LONGJMP_SKIPS_DESTRUCTOR`. A function that can reach a longjmp without declaring `@longjmps` is
  `UNDECLARED_LONGJMP`, so the declaration travels up the call chain; a library function is
  declared by name (`@longjmps(name)`, or `longjmps` in `@contract`). A function that calls
  `setjmp` is reported as `UNSUPPORTED_SETJMP` until landing sites are modelled.

### Fixed

- `longjmp` was treated as a call that returns, so an allocation or a destructor it skipped was
  not reported (0.1.0 passed such code).
- A flow whose entry has findings of its own was listed as blocked by "its own `@unsafe`"; it now
  names its own findings unless an `@unsafe` on the entry is the reason.
- With libclang 17 or later, `--safety` crashed on a project whose `clangArgs` use relative
  include paths, and a function's file could be misidentified: those libclang versions name such
  a file relative to the parse's working directory. File names are now resolved the same way
  with every libclang.

### Changed

- SHA-1 comes from the `checksums` package instead of the deprecated `std/sha1` (a new nimble
  dependency, installed by `nimble build`).
- CI also runs the suites against libclang 15 to 18, and `nimble testall` now includes the
  project coverage suite.
- Issue templates for false positives, bugs and ideas.

## [0.1.0] - 2026-11-11

First version. Checks, each opted into separately:

- **Ownership and lifetime** — use after free, double free, leaks on every exit, use after move,
  wrong deallocator, dangling returns, borrow and arena lifetimes, function contracts checked
  against their bodies, C++ RAII owners, smart pointers, exception paths and deletes through a
  base class without a virtual destructor.
- **Null** — dereference of a possibly-null or known-null pointer (`@nullable` / `@nonnull`).
- **Bounds** (`@spatial`) — an untrusted index or size reaching a buffer needs a present,
  sufficient, overflow-safe bound check; `@counted_by` and declared invariants.
- **Initialisation** (`@initcheck`) and **tagged unions** (`@typecheck`).
- **Locks** (`@threadsafe`) — unguarded access, unbalanced locks, declared lock order.
- **Configured low-level properties** (`--safety=project.json`).

Also: `--project` closure over a `compile_commands.json`, `--emit-contracts`, `kenbi strip`,
`--version`, text and JSON output, and an MCP server (`mcp/`). Every result states its scope:
which checks ran on which functions, and what a result without findings rests on without
having checked it.

[#48]: https://github.com/puffball1567/koichiro/issues/48
[Unreleased]: https://github.com/puffball1567/koichiro/compare/v0.6.5...HEAD
[0.6.5]: https://github.com/puffball1567/koichiro/compare/v0.6.4...v0.6.5
[0.6.4]: https://github.com/puffball1567/koichiro/compare/v0.6.3...v0.6.4
[0.6.3]: https://github.com/puffball1567/koichiro/compare/v0.6.2...v0.6.3
[0.6.2]: https://github.com/puffball1567/koichiro/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/puffball1567/koichiro/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/puffball1567/koichiro/compare/v0.5.6...v0.6.0
[0.5.6]: https://github.com/puffball1567/koichiro/compare/v0.5.5...v0.5.6
[0.5.5]: https://github.com/puffball1567/koichiro/compare/v0.5.4...v0.5.5
[0.5.4]: https://github.com/puffball1567/koichiro/compare/v0.5.3...v0.5.4
[0.5.3]: https://github.com/puffball1567/koichiro/compare/v0.5.2...v0.5.3
[0.5.2]: https://github.com/puffball1567/koichiro/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/puffball1567/koichiro/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/puffball1567/koichiro/compare/v0.4.4...v0.5.0
[0.4.4]: https://github.com/puffball1567/koichiro/compare/v0.4.3...v0.4.4
[0.4.3]: https://github.com/puffball1567/koichiro/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/puffball1567/koichiro/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/puffball1567/koichiro/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/puffball1567/koichiro/compare/v0.3.4...v0.4.0
[0.3.4]: https://github.com/puffball1567/koichiro/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/puffball1567/koichiro/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/puffball1567/koichiro/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/puffball1567/koichiro/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/puffball1567/koichiro/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/puffball1567/koichiro/compare/v0.1.3...v0.2.0
[0.1.3]: https://github.com/puffball1567/koichiro/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/puffball1567/koichiro/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/puffball1567/koichiro/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/puffball1567/koichiro/releases/tag/v0.1.0
