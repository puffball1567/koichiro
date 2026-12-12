#!/usr/bin/env node
// koichiro MCP server — exposes the deterministic memory-safety checker as a
// callable tool, plus the annotation reference as a resource, so an agent checks C/C++
// while it writes it: the agent writes annotated C/C++, calls `check_memory_safety`, and
// fixes until koichiro reports no findings. The deterministic checker stays the judge;
// annotations are claims it verifies.

import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { z } from "zod";
import { runKoichiro } from "./koichiro.js";
import { summarize } from "./summary.js";
import { ANNOTATIONS } from "./annotations.js";
import { PATTERNS } from "./patterns.js";
import { FINDINGS, type FindingEntry } from "./generated/findings.js";
import { runKoichiroSafety, summarizeSafety, SAFETY_FIXES } from "./safety.js";
import { SAFETY_REFERENCE } from "./safety_reference.js";
import { SAFETY_FINDINGS, type SafetyEntry, type SafetyState } from "./generated/safety_findings.js";

const server = new McpServer({ name: "koichiro-mcp", version: "0.4.3" });

server.registerTool(
  "check_memory_safety",
  {
    title: "Check C/C++ memory safety (koichiro)",
    description:
      "Run the koichiro deterministic memory-safety checker on C/C++ source files and return its findings. " +
      "koichiro verifies the code against its `@`-annotations (ownership / free / move / copy / nullable / " +
      "must_use / frees-contract) — the annotations are NOT trusted; the implementation is checked against " +
      "them. Run this after writing or editing annotated C/C++ to confirm the declared intent holds, and " +
      "re-run until it reports no findings. A result without findings covers only the scope its summary " +
      "lists — which checks ran on which functions, and what it rests on without checking. Do not " +
      "repeat in ordinary comments what an annotation already declares: the annotation is checked, " +
      "the prose copy is not. Read the `koichiro://annotations` resource for how to annotate, and " +
      "`koichiro://patterns` for the canonical safe shapes koichiro declares GREEN (and the unsafe " +
      "ones it rejects) for each bug class.",
    inputSchema: {
      files: z
        .array(z.string())
        .min(1)
        .describe("Paths to C/C++ source files to check (.c/.cc/.cpp/.cxx)."),
      compileCommands: z
        .string()
        .optional()
        .describe("Path to a compile_commands.json for include paths/flags (auto-discovered upward if omitted)."),
      clangArgs: z
        .array(z.string())
        .optional()
        .describe("Extra clang arguments, e.g. ['-Iinclude'], passed after `--`."),
      cwd: z
        .string()
        .optional()
        .describe("Working directory to resolve relative file/compile-commands paths against (so the result does not depend on where the MCP client launched the server)."),
      timeoutMs: z
        .number()
        .int()
        .positive()
        .optional()
        .describe("Hard wall-clock limit in ms; a runaway analysis is killed instead of hanging the client (default 60000, or $KOICHIRO_TIMEOUT_MS)."),
    },
  },
  async ({ files, compileCommands, clangArgs, cwd, timeoutMs }) => {
    let result;
    try {
      result = runKoichiro(files, { compileCommands, clangArgs, cwd, timeoutMs });
    } catch (e) {
      return {
        isError: true,
        content: [{ type: "text", text: (e as Error).message }],
      };
    }
    const summary = summarize(result, files.length);
    return {
      content: [
        { type: "text", text: summary },
        { type: "text", text: "```json\n" + JSON.stringify(result, null, 2) + "\n```" },
      ],
    };
  }
);

server.registerTool(
  "check_configured_safety",
  {
    title: "Check configured low-level rules (koichiro --safety)",
    description:
      "Run koichiro's configured checks on a project file: for each function or block the project " +
      "names (or the source marks with `// @verify(profile)`), verify that the function and " +
      "everything it calls stay clear of the effects its profile forbids — heap allocation, " +
      "recursion, blocking, waiting. Use it for interrupt handlers, no-heap code paths and " +
      "similar rules that are not memory safety. Contracts are not trusted where the sources can " +
      "settle them: a contract is checked against the function it describes and against every " +
      "function stored in a pointer it describes. `unverified` is NOT a pass, and `conditional` " +
      "holds only under the assumptions the summary lists. Read the `koichiro://safety` resource " +
      "for the project file, contracts and `@verify`; re-run after each change until the result " +
      "is accepted.",
    inputSchema: {
      project: z.string().describe("Path to the project JSON file (`kind: \"project\"`)."),
      cwd: z
        .string()
        .optional()
        .describe("Working directory to resolve a relative `project` path against."),
      timeoutMs: z
        .number()
        .int()
        .positive()
        .optional()
        .describe("Hard wall-clock limit in ms (default 60000, or $KOICHIRO_TIMEOUT_MS)."),
    },
  },
  async ({ project, cwd, timeoutMs }) => {
    let result;
    try {
      result = runKoichiroSafety(project, { cwd, timeoutMs });
    } catch (e) {
      return { isError: true, content: [{ type: "text", text: (e as Error).message }] };
    }
    // The summary is the part an agent reads; the full document can run to megabytes on a
    // real project, so only its decisions are attached.
    const compact = {
      project: result.project,
      status: result.status,
      accepted: result.accepted,
      obligations: (result.obligations ?? []).map((o) => ({
        file: o.file,
        function: o.function,
        profile: o.profile,
        status: o.status,
        assumptions: o.assumptions,
      })),
      findings: result.findings.slice(0, 200),
    };
    return {
      content: [
        { type: "text", text: summarizeSafety(result) },
        { type: "text", text: "```json\n" + JSON.stringify(compact, null, 2) + "\n```" },
      ],
    };
  }
);

server.registerResource(
  "safety",
  "koichiro://safety",
  {
    title: "koichiro configured checks reference (--safety, @verify)",
    description:
      "How to declare and check low-level rules that are not memory safety: profiles of forbidden " +
      "effects, `// @verify(profile)`, the project file, effect contracts and function pointers.",
    mimeType: "text/markdown",
  },
  async (uri) => ({
    contents: [{ uri: uri.href, mimeType: "text/markdown", text: SAFETY_REFERENCE }],
  })
);

server.registerResource(
  "annotations",
  "koichiro://annotations",
  {
    title: "koichiro annotation reference",
    description: "How to annotate C/C++ for koichiro (the directives the checker verifies).",
    mimeType: "text/markdown",
  },
  async (uri) => ({
    contents: [{ uri: uri.href, mimeType: "text/markdown", text: ANNOTATIONS }],
  })
);

server.registerResource(
  "patterns",
  "koichiro://patterns",
  {
    title: "koichiro-verified safe patterns (C/C++)",
    description:
      "Canonical memory-safe C/C++ idioms koichiro declares GREEN, paired with the unsafe shapes " +
      "it rejects and why, per bug class (double-free / use-after-free / leak / non-heap / " +
      "interior / cross-function ownership). Grounding for writing or fixing C/C++ that passes " +
      "check_memory_safety. Distilled from the three-state Juliet demonstration.",
    mimeType: "text/markdown",
  },
  async (uri) => ({
    contents: [{ uri: uri.href, mimeType: "text/markdown", text: PATTERNS }],
  })
);

// explain_finding — the write→check→FIX loop closer. Given a finding code from
// check_memory_safety (or a CWE), returns the verified A/B/C worked example for that class.
function renderEntry(code: string, e: FindingEntry): string {
  const state = (label: string, s: { code: string; why: string }) =>
    `## ${label}\n\`\`\`c\n${s.code}\`\`\`\nWhy: ${s.why}\n`;
  const prov = e.provenance
    ? `\nProvenance: ${e.provenance.cve} — ${e.provenance.project} (fix: ${e.provenance.url})`
    : "";
  return (
    `# Fixing \`${code}\`  (${e.cwe} · ${e.axis} axis · contracts: ${e.contracts.join(", ") || "none"})\n` +
    `Intent: ${e.intent}. ${e.title}.${prov}\n\n` +
    state("A — what triggers it (RED)", e.A) + "\n" +
    state("B — why a half-fix stays RED", e.B) + "\n" +
    state("C — the fix (GREEN)", e.C) +
    `\nApply the C shape, then re-run \`check_memory_safety\` to confirm GREEN.`
  );
}

// The same for a finding of the configured checks: each state is a small project (the project
// file, the source, the contract files), every one of them run through `koichiro --safety`.
function renderSafetyEntry(e: SafetyEntry, resolves: string): string {
  const lang = (name: string) => (name.endsWith(".json") ? "json" : "c");
  const state = (label: string, s: SafetyState) =>
    `## ${label}\n` +
    s.files.map((f) => `\`${f.name}\`\n\`\`\`${lang(f.name)}\n${f.text}\`\`\`\n`).join("") +
    `koichiro: ${s.verdict}\nWhy: ${s.why}\n`;
  return (
    `# Resolving \`${e.code}\`  (configured checks, \`check_configured_safety\`)\n` +
    `Intent: ${e.intent}. ${e.title}.\n\n${resolves}\n\n` +
    state("A — what triggers it (not accepted)", e.A) + "\n" +
    state("B — why a half-fix is still not accepted", e.B) + "\n" +
    state("C — the fix (accepted)", e.C) +
    `\nEvery state above was run through koichiro. Apply the C shape, then re-run ` +
    `\`check_configured_safety\` to confirm. See \`koichiro://safety\` for the project file, ` +
    `contracts and function pointers.`
  );
}

server.registerTool(
  "explain_finding",
  {
    title: "Explain & fix a koichiro finding",
    description:
      "Given a koichiro finding CODE from check_memory_safety (e.g. \"WRONG_DEALLOCATOR\", " +
      "\"LOCK_ORDER_VIOLATION\", \"UNVALIDATED_INDEX\") or a CWE id (\"CWE-762\"), return a worked " +
      "three-state example: A what triggers it (RED), B why a half-fix stays RED, C the fix " +
      "(GREEN), plus the contract to declare. Call this whenever check_memory_safety reports a " +
      "finding you need to resolve; write to the C shape and re-run check_memory_safety until " +
      "it reports no findings. The examples come from the three-state corpus, whose every state " +
      "is checked against koichiro; for a code the corpus does not cover it lists the codes it does. " +
      "A finding code of check_configured_safety (e.g. \"FORBIDDEN_EFFECT\") is answered the same " +
      "way, with three small projects that were each run through koichiro --safety.",
    inputSchema: {
      code: z
        .string()
        .describe("A koichiro finding code (e.g. \"NULL_DEREF\") or a CWE id (e.g. \"CWE-476\")."),
    },
  },
  async ({ code }) => {
    const key = code.trim().toUpperCase();
    let entries: FindingEntry[];
    if (key.startsWith("CWE")) {
      const cwe = key.replace(/^CWE-?/, "CWE-");
      const seen = new Set<string>();
      entries = [];
      for (const list of Object.values(FINDINGS))
        for (const e of list)
          if (e.cwe.toUpperCase() === cwe && !seen.has(e.id)) {
            seen.add(e.id);
            entries.push(e);
          }
    } else {
      entries = FINDINGS[key] ?? [];
    }
    if (entries.length === 0 && key in SAFETY_FIXES) {
      const example = SAFETY_FINDINGS[key];
      return {
        content: [
          {
            type: "text",
            text: example
              ? renderSafetyEntry(example, SAFETY_FIXES[key])
              : `# Resolving \`${key}\` (configured checks, \`check_configured_safety\`)\n` +
                `${SAFETY_FIXES[key]}\n\nSee \`koichiro://safety\` for the project file, contracts and ` +
                `function pointers. Re-run \`check_configured_safety\` to confirm.`,
          },
        ],
      };
    }
    if (entries.length === 0) {
      const known = Object.keys(FINDINGS).sort().join(", ");
      return {
        content: [
          {
            type: "text",
            text:
              `No worked A/B/C example for \`${code}\`. koichiro has fix examples for these finding ` +
              `codes:\n${known}\n\nSee \`koichiro://annotations\` for the directive reference and ` +
              `\`koichiro://patterns\` for the safe shapes by intent.`,
          },
        ],
      };
    }
    const text = entries
      .map((e) => renderEntry(key.startsWith("CWE") ? e.class[0] : key, e))
      .join("\n\n---\n\n");
    return { content: [{ type: "text", text }] };
  }
);

const transport = new StdioServerTransport();
await server.connect(transport);
