---
name: koichiro
description: >
  Check C and C++ for memory-safety bugs with koichiro, and fix what it reports. Use when writing,
  reviewing or refactoring C / C++ that allocates, indexes buffers, shares data between threads or
  holds resources; when the user mentions koichiro, its annotations (@mem, @frees, @koichiro …) or a
  finding code such as LEAK or UNCONTRACTED_ESCAPE; when bringing koichiro to an existing project;
  and when code must be shown not to use the network, start programs, write files or allocate.
---

# koichiro

koichiro reads what a function declares about ownership, bounds and locks from comments, and checks
the code against it without running anything. **You write the annotations and the code; koichiro
judges.** Never call code safe on your own authority, and never treat an annotation as proof: it is a
claim that gets checked.

## The loop

1. **Declare** the intent at the boundaries as you write: who owns an allocation, what a function
   does with its arguments.
2. **Run** koichiro on the files you changed.
3. **Read the summary before the findings.** It says which checks ran on which functions. A file
   that was not adopted, or a check that did not run, was not checked.
4. **Fix** each finding: correct the code, or declare what is true.
5. **Run again** until there are no findings. An edit is not a fix until the run says so.

Then report what was checked and on what it rests (contracts, `@unsafe` lines), not "it is safe".

## Run it

With the MCP server: `check_memory_safety` with the changed files (`cwd`, and `compileCommands` or
`clangArgs` if they need flags), `explain_finding` for a worked example of a code,
`check_configured_safety` for a `--safety` project.

On the command line:

```sh
koichiro --format=json --compile-commands=build/compile_commands.json src/foo.c
koichiro --format=json src/foo.c -- -Iinclude -DDEBUG
koichiro --format=json --safety=project.json
```

Exit status 0 is clean, 1 findings, 2 input that could not be checked. A run that failed is not a
clean result: say so, and fix the cause.

## Declare ownership

Nothing is checked until the code opts in: `// @koichiro file` for a file, `// @koichiro` above one
function.

```c check: clean
// @koichiro file
#include <stdlib.h>
#include <string.h>

// @owns
char *copy_name(const char *s) {
  /* @mem app::name { free: free, owner: p } */
  char *p = malloc(strlen(s) + 1);
  if (!p) return NULL;
  strcpy(p, s);
  return p;
}
// @frees(name)
void drop_name(char *name) { free(name); }

int use_name(const char *s) {
  /* @mem app::name { free: drop_name, owner: n } */
  char *n = copy_name(s);
  if (!n) return -1;
  int length = (int)strlen(n);
  drop_name(n);
  return length;
}
```

| the function … | declare above it |
|---|---|
| returns an object the caller has to release | `// @owns` |
| releases its argument | `// @frees(p)` |
| only uses it during the call | `// @borrows(p)` |
| keeps it or passes it on | `// @moves(p)` |

Declare at the function, once. A missing release is found on every path, the early returns included:

```c check: LEAK
// @koichiro file
#include <stdlib.h>
int parse(char *out);
int load(int n) {
  /* @mem app::buf { free: free, owner: p } */
  char *p = malloc(n);
  if (!p) return -1;
  if (n < 4) return -2;      // p is still owned here
  free(p);
  return 0;
}
```

## Further checks, each with its own marker

| marker | checks |
|---|---|
| `// @spatial` | an index or length from outside has a bound check that covers the buffer |
| `// @initcheck` | a local has a value on every path before it is read |
| `// @refcheck` | a pointer into a buffer is not used after a call that may move it |
| `// @threadsafe` | shared data is used under its lock; locks are balanced and ordered |
| `// @typecheck` | a union member is used only where its tag is proven |

## What does not resolve a finding

Do none of these to get a clean run:

- add `// @unsafe`. It records that a person answers for a line koichiro cannot model. Propose it
  with the reason, and let the user decide;
- remove a marker or an annotation, or move code out of the checked files;
- write the baseline again to absorb a finding of your change;
- declare what is not true: a `@borrows` on a function that keeps the pointer, a `@counted_by`
  larger than the buffer, an `@invariant` no caller establishes;
- add a check that does not check: a looser bound, a null test after the use;
- change what the code does (drop an error path, leak instead of releasing) without saying so.

If a finding looks wrong after you have read the code, show the user the smallest example of it.

## References

Read the one you need:

- [annotations.md](references/annotations.md) — every annotation, its form and what is checked
- [findings.md](references/findings.md) — every finding code and what resolves it
- [adopting.md](references/adopting.md) — bringing koichiro to an existing project
- [safety.md](references/safety.md) — `--safety`: forbid network, processes, files, output,
  allocation, blocking; order of operations
- [safety-findings.md](references/safety-findings.md) — its finding codes

## Beyond the checks

Where koichiro has nothing to say — whether a function does the right thing, secrets left in freed
memory, a pointer valid only until the next call — review it yourself, and keep that apart from
koichiro's findings. Give a concrete sequence that fails, or say nothing. Do not repeat in prose what
an annotation already says.
