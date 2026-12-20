# integrations

Drop-in files for using **koichiro** in your own C/C++ project and agent workflow.
Nothing here runs as part of koichiro's own CI — copy what you need into your repo.

## agent/ — LLM / agent guidance

One canonical guide, plus thin wrappers per tool. The principle is the same
everywhere: the deterministic koichiro checker is the verdict; the agent *authors*
annotations and safer code and gives grounded, advisory-only review.

| file | where it goes in your repo | for |
|---|---|---|
| `koichiro/` (the directory) | `.claude/skills/koichiro/` | Claude Code, and other agents that read skills (canonical, full) |
| `AGENTS.md` | repo root `AGENTS.md` | Codex-style agents |
| `copilot-instructions.md` | `.github/copilot-instructions.md` | GitHub Copilot |

`koichiro/SKILL.md` is the source of truth; the others are thin wrappers that point to it,
so there is one place to update when the guidance changes.

```sh
cp -r integrations/agent/koichiro ~/.claude/skills/      # for every project
cp -r integrations/agent/koichiro .claude/skills/        # for this one
```

The skill is a short `SKILL.md` and references that are read when needed: every annotation, every
finding code, `--safety`, and how to bring koichiro to an existing project. Its examples are run
through koichiro by the test suite, which also fails when a code or an annotation is missing. The
release archives contain it under `skill/`.

## ci/ — continuous integration

| file | where it goes | does |
|---|---|---|
| `koichiro-review.yml` | `.github/workflows/koichiro-review.yml` | builds koichiro and runs it over your C/C++ on every PR |

The deterministic core can **gate** (fail the PR on findings — the default) or
run as a non-blocking **neutral check** (advisory) while you tune annotations.
See the comments in the file. It needs a `compile_commands.json` and koichiro
ownership annotations on the code you want checked.
