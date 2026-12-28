# The MCP server

`koichiro mcp` is an [MCP](https://modelcontextprotocol.io) server on standard input and output. It exposes the
**koichiro** deterministic memory-safety checker as a callable tool, so an agent can verify
annotated C/C++ *while it writes it*.

The agent writes annotated C/C++, calls `check_memory_safety`, and fixes until
koichiro reports no findings. The deterministic checker stays the judge: annotations are claims it
verifies against the implementation, which catches mistakes (and LLM
hallucinations) a comment alone would hide.

It is a part of the program `koichiro`: there is nothing more to install or to build. Each check
runs in a koichiro process of its own, so that one that takes too long can be ended.

## Trust boundary

This server generates nothing for your code: `check_memory_safety` returns koichiro's
findings and nothing else, and `explain_finding` returns fixed worked examples whose every
state is checked against koichiro. Annotation *suggestions* and fix *proposals* for your code
are intentionally **not** here: writing them is the agent's job, and koichiro then checks what
the agent wrote, so the verdict stays deterministic. The `koichiro://annotations` resource is
reference documentation, not a suggestion engine.

## Tools

- **`check_memory_safety`** — run koichiro over C/C++ files and return its findings.
  - `files: string[]` — source paths (`.c/.cc/.cpp/.cxx`).
  - `compileCommands?: string` — path to a `compile_commands.json` (auto-discovered upward if omitted).
  - `clangArgs?: string[]` — extra clang args (e.g. `["-Iinclude"]`), passed after `--`.
  - `cwd?: string` — directory to resolve relative paths against, so results don't depend on where the client launched the server.
  - `timeoutMs?: number` — hard wall-clock limit; a runaway analysis is killed, not left hanging (default 60000, or `$KOICHIRO_TIMEOUT_MS`).

  The result is a text summary followed by koichiro's JSON document. The summary always
  states the scope of the result, with or without findings, because an agent may read
  only the summary:
  - which checks ran (ownership, bounds, locks, initialisation, tagged unions, references) and, where
    a check covered only some functions, which ones it did not cover;
  - how many adopted functions are `verified`, the functions whose contracts the result
    rests on without having analysed them, and every `@unsafe` that suppressed a finding;
  - that code the preprocessor excluded was not analysed.

  A result without findings is reported as "no findings from the checks that ran", never
  as "clean" or "safe".

- **`check_configured_safety`** — run the configured checks (`koichiro --safety`) on a project file:
  for each function or block the project names, or the source marks with `// @verify(profile)`,
  that the function and everything it calls stay clear of the effects its profile forbids
  (heap allocation, recursion, blocking, waiting).
  - `project: string` — path to the project JSON file.
  - `cwd?: string`, `timeoutMs?: number` — as above.

  The summary lists the violations and the obligations koichiro could not decide (`unverified` is
  not a pass), each finding with what resolves it, and the declared assumptions a `conditional`
  result rests on. The attached JSON holds the decisions and up to 200 findings; run the CLI
  for the full document.

- **`explain_finding`** — for a finding code (`"LEAK"`, `"WRONG_DEALLOCATOR"`) or a CWE id
  (`"CWE-415"`), return a worked example in three states: A what triggers it, B why a
  half-fix still fails, C the fix and the contract it declares. The examples come from the
  [three-state corpus](../demo/README_three_state.md); for a code it does not cover, the tool
  lists the codes it does. A finding of `check_configured_safety` (`"FORBIDDEN_EFFECT"`,
  `"UNRESOLVED_EFFECT_CALL"`, …) is answered the same way, with three small projects — project
  file, source, contracts — and the answer koichiro gives for each.
  - `code: string` — a koichiro finding code or a CWE id.

## Resources

- **`koichiro://annotations`** — the annotation reference (markdown): how to write
  the `@`-directives the checker verifies.
- **`koichiro://patterns`** — koichiro-verified safe C/C++ idioms (markdown): the canonical
  shapes koichiro declares GREEN, paired with the unsafe shapes it rejects and why, per
  bug class (double-free / use-after-free / leak / non-heap / interior / cross-function
  ownership). Grounding for writing or fixing C/C++ that passes the checker; distilled
  from the repo's three-state Juliet demonstration (`demo/juliet*`).

## Configure in an MCP client

Clients that read an `mcpServers` JSON config (Claude Desktop and others):

```json
{
  "mcpServers": {
    "koichiro": {
      "command": "/absolute/path/to/koichiro",
      "args": ["mcp"]
    }
  }
}
```

Claude Code:

```sh
claude mcp add koichiro -- /absolute/path/to/koichiro mcp
```

`koichiro` alone is enough where the program is on `PATH`. The programs `koichiro` and `koichiro-c` are in the
archives of a release, or are built with `go build -o . . ./cmd/koichiro-c`.

| variable | |
|---|---|
| `KOICHIRO_TIMEOUT_MS` | the time a check may take, where the call gives no `timeoutMs` (60000 without it) |
| `KOICHIRO_BIN` | another koichiro to run the checks with, instead of the one that is the server |

### From the Node.js server

Up to 0.6.1 the server was a program for Node.js, started with `node .../mcp/dist/index.js`. That
file no longer exists. In the configuration of the client, make `koichiro` the `command` and `["mcp"]` its
`args`, as above, and take out `KOICHIRO_BIN`. The tools and resources have the same names, arguments
and results.

## Protocol

Protocol versions 2024-10-07 to 2025-11-25, one JSON message to a line. Requests are answered one
after another, in the order they come. A line that cannot be answered, such as broken JSON, is
named on standard error. The server ends when its input does.
