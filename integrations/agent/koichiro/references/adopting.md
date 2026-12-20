# Bringing koichiro to existing code

An existing project starts with many findings. The aim is to adopt it a file at a time, with the
adopted part always clean, and never to make findings disappear without an answer.

## 1. Get a file to parse

```sh
koichiro --compile-commands=build/compile_commands.json src/buffer.c
```

A file that does not parse was not checked. The database comes from the project's build; creating it
(`cmake -DCMAKE_EXPORT_COMPILE_COMMANDS=ON`) runs the project's own scripts, so for code you do not
trust pass the file and its flags directly (`koichiro src/buffer.c -- -Iinclude`).

## 2. Keep what was there apart from what is new

```sh
koichiro --project=build/compile_commands.json --write-baseline=koichiro-baseline.json
koichiro --project=build/compile_commands.json --baseline=koichiro-baseline.json
```

With a baseline, only new findings fail the run. Have the user agree to it once. Write it again only
to drop entries that were fixed.

## 3. Declare the project's own allocators first

Most projects wrap `malloc`. One declaration in a shared header settles every use:

```c check: clean
// @koichiro file
#include <stdlib.h>
// @allocator app::buf { alloc: buf_new, free: buf_free }
struct buf { int len; };
// @owns
struct buf *buf_new(int len);
// @frees(b)
void buf_free(struct buf *b);
// @borrows(b)
int buf_len(const struct buf *b);

int measure(void) {
  struct buf *b = buf_new(16);
  int n = buf_len(b);
  buf_free(b);
  return n;
}
```

For headers you cannot edit, use an `@contract <function> { … }` block; the annotation reference
gives its form.

## 4. Adopt one file

Start with a small file at the bottom of the call graph: what it declares serves every caller. Put
`// @koichiro file` at its top, run, and answer each finding:

1. Who releases this object? Read the callers and the existing comments. Declare it on the function
   (`@owns`, `@frees`, `@borrows`, `@moves`), not at each call.
2. Is the finding a bug? If a path really leaks or uses a dead object, say so to the user, with the
   path, before changing behaviour.
3. Where you cannot tell who owns it, ask. A guessed contract is checked against the body, but not
   against what the author meant.

Commit the file when it is clean. The coverage summary lists the functions without a declaration that
adopted code depends on: those are the next candidates.

## 5. Add checks where they pay

| the code … | marker |
|---|---|
| parses input, or indexes with values from outside | `// @spatial file` |
| keeps pointers into buffers that grow | `// @refcheck file` |
| is used from several threads | `// @threadsafe file` |
| has long functions with variables set on some paths | `// @initcheck file` |
| uses unions with a tag | `// @typecheck file` |

## 6. Keep it

Run it in CI with the baseline (`integrations/ci/koichiro-review.yml`). Report progress with the
figures of the summary: functions adopted, functions nothing was left unchecked on, `@unsafe` lines.
