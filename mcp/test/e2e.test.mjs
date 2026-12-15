// End-to-end: spawn the built MCP server over stdio and exercise it as a real
// MCP client. Requires `npm run build` and a built koichiro binary at <repo>/koichiro
// (or $KOICHIRO_BIN). Run with: node --test test/
import { test } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";
import { copyFileSync, mkdirSync } from "node:fs";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";

const here = dirname(fileURLToPath(import.meta.url)); // mcp/test
const repoRoot = resolve(here, "..", ".."); // koichiro/
const serverEntry = resolve(here, "..", "dist", "index.js");
const koichiroBin = resolve(repoRoot, "koichiro");

async function connect() {
  const transport = new StdioClientTransport({
    command: process.execPath,
    args: [serverEntry],
    env: { ...process.env, KOICHIRO_BIN: koichiroBin },
  });
  const client = new Client({ name: "koichiro-mcp-test", version: "0.0.0" });
  await client.connect(transport);
  return client;
}

const text = (r) => r.content.map((c) => c.text ?? "").join("\n");

test("lists the check_memory_safety tool", async () => {
  const c = await connect();
  const { tools } = await c.listTools();
  assert.ok(tools.some((t) => t.name === "check_memory_safety"), "tool present");
  await c.close();
});

test("flags a discarded @must_use result", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_memory_safety",
    arguments: { files: [resolve(repoRoot, "tests/c/t38_must_use_discarded.c")] },
  });
  assert.match(text(r), /UNUSED_MUST_USE/);
  await c.close();
});

test("flags a double free", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_memory_safety",
    arguments: { files: [resolve(repoRoot, "tests/c/t01_double_free.c")] },
  });
  assert.match(text(r), /DOUBLE_FREE/);
  await c.close();
});

test("follows the shares of a reference-counted type", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_memory_safety",
    arguments: { files: [resolve(repoRoot, "tests/c/t328_refcount_over_release.c")] },
  });
  assert.match(text(r), /COUNT_OVER_RELEASE/);
  assert.match(text(r), /COUNT_USE_AFTER_RELEASE/);
  const e = await c.callTool({ name: "explain_finding", arguments: { code: "COUNT_SLOT_OVERWRITTEN" } });
  assert.match(text(e), /C — the fix \(GREEN\)/);
  assert.match(text(e), /@refcounted/);
  await c.close();
});

test("resolves relative paths against the cwd option", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_memory_safety",
    arguments: { files: ["tests/c/t01_double_free.c"], cwd: repoRoot },
  });
  assert.match(text(r), /DOUBLE_FREE/);
  await c.close();
});

test("a file whose name starts with '-' is analysed, not taken for an option", async () => {
  const dir = resolve(repoRoot, "tmp", "mcp-dash-name");
  mkdirSync(dir, { recursive: true });
  copyFileSync(resolve(repoRoot, "tests/c/t01_double_free.c"), resolve(dir, "-double_free.c"));
  const c = await connect();
  try {
    const r = await c.callTool({
      name: "check_memory_safety",
      arguments: { files: ["-double_free.c"], cwd: dir },
    });
    assert.match(text(r), /DOUBLE_FREE/);
  } finally {
    await c.close();
  }
});

async function summaryOf(file) {
  const c = await connect();
  try {
    const r = await c.callTool({ name: "check_memory_safety", arguments: { files: [file] } });
    return r.content[0].text;
  } finally {
    await c.close();
  }
}

test("a finding-free result states its scope, never just 'clean'", async () => {
  const s = await summaryOf(resolve(repoRoot, "tests/c/t07_ok.c"));
  assert.match(s, /^koichiro: no findings in 1 file\(s\) from the checks that ran/);
  assert.doesNotMatch(s, /\bclean\b|\bsafe\b/);
  assert.match(s, /ownership, lifetime and null .*: checked in every function/);
  assert.match(s, /NOT checked anywhere: bounds \(`@spatial`\); locks \(`@threadsafe`\); initialisation/);
  assert.match(s, /no function is adopted with `@koichiro`, so nothing here is `verified`/);
});

test("functions outside @koichiro are named as unchecked", async () => {
  const s = await summaryOf(resolve(here, "fixtures", "partly_adopted.c"));
  assert.match(s, /^koichiro: no findings/);
  assert.match(s, /checked in 1 of 2 functions; NOT checked in partly_adopted\.c: not_adopted/);
});

test("a GREEN resting on trust names what it rests on", async () => {
  const s = await summaryOf(resolve(here, "fixtures", "trusted.c"));
  assert.match(s, /verified \(nothing taken on trust\): 0 of 2/);
  assert.match(s, /bodies were not analysed: release_elsewhere/);
  assert.match(s, /`@unsafe` \(asserted by the author, not checked\): vouched \(line 17: [A-Z_]+\)/);
});

test("code a check looks at but did not run on is counted over every function", async () => {
  const s = await summaryOf(resolve(repoRoot, "tests/c/t340_checks_over_all_functions.c"));
  assert.match(s, /2 of 4 function\(s\) hold code a check looks at but did not run on: bounds in 1; initialisation in 1/);
});

test("with the checks a file needs enabled, no function is left unchecked", async () => {
  const s = await summaryOf(resolve(repoRoot, "tests/c/t341_checks_all_enabled.c"));
  assert.match(s, /all 3 function\(s\): every check either ran or had nothing to look at/);
});

test("a result with findings carries the scope too", async () => {
  const s = await summaryOf(resolve(repoRoot, "tests/c/t01_double_free.c"));
  assert.match(s, /DOUBLE_FREE/);
  assert.match(s, /Scope — the result covers only this:/);
});

test("exposes the annotations resource", async () => {
  const c = await connect();
  const { resources } = await c.listResources();
  assert.ok(resources.some((r) => r.uri === "koichiro://annotations"), "resource listed");
  const r = await c.readResource({ uri: "koichiro://annotations" });
  assert.match(r.contents[0].text, /@must_use/);
  await c.close();
});

test("tells the agent not to restate annotations in ordinary comments", async () => {
  const c = await connect();
  try {
    const { tools } = await c.listTools();
    const tool = tools.find((t) => t.name === "check_memory_safety");
    assert.match(tool.description, /Do not repeat in ordinary comments what an annotation already declares/);
    const r = await c.readResource({ uri: "koichiro://annotations" });
    assert.match(r.contents[0].text, /not `free\(p\);  \/\* release the buffer \*\/`/);
  } finally {
    await c.close();
  }
});

test("exposes the safe-patterns resource", async () => {
  const c = await connect();
  const { resources } = await c.listResources();
  assert.ok(resources.some((r) => r.uri === "koichiro://patterns"), "patterns resource listed");
  const r = await c.readResource({ uri: "koichiro://patterns" });
  assert.match(r.contents[0].text, /FREE_INTERIOR/);
  // the resource is the curated intro/deep-dive + the generated intent-indexed catalogue
  // (single corpus); it grounds the agent for every axis/class, indexed by intent.
  assert.match(r.contents[0].text, /indexed by intent/);
  assert.match(r.contents[0].text, /Hand ownership to a callee that frees it/); // an intent header
  assert.match(r.contents[0].text, /LOCK_ORDER_VIOLATION/); // concurrency, generated
  assert.match(r.contents[0].text, /UNVALIDATED_SIZE/); // spatial size sink, generated
  assert.match(r.contents[0].text, /real: CVE-2014-0160/); // Heartbleed surfaced as a real CVE
  await c.close();
});

test("lists the explain_finding tool", async () => {
  const c = await connect();
  const { tools } = await c.listTools();
  assert.ok(tools.some((t) => t.name === "explain_finding"), "explain_finding present");
  await c.close();
});

test("explain_finding returns an A/B/C example for a finding code", async () => {
  const c = await connect();
  const r = await c.callTool({ name: "explain_finding", arguments: { code: "WRONG_DEALLOCATOR" } });
  const t = text(r);
  assert.match(t, /Fixing `WRONG_DEALLOCATOR`/);
  assert.match(t, /A — what triggers it \(RED\)/);
  assert.match(t, /B — why a half-fix stays RED/);
  assert.match(t, /C — the fix \(GREEN\)/);
  assert.match(t, /g_free/); // the C shape uses the declared deallocator
  await c.close();
});

test("explain_finding surfaces real-CVE provenance", async () => {
  const c = await connect();
  const r = await c.callTool({ name: "explain_finding", arguments: { code: "USE_AFTER_FREE" } });
  const t = text(r);
  assert.match(t, /Provenance:/);      // a real-CVE entry carries provenance
  assert.match(t, /CVE-2018-16840/);   // curl Curl_close use-after-free
  await c.close();
});

test("explain_finding resolves a CWE id", async () => {
  const c = await connect();
  const r = await c.callTool({ name: "explain_finding", arguments: { code: "CWE-833" } });
  const t = text(r);
  // CWE-833 has two entries (self-deadlock + lock-order); both should surface
  assert.match(t, /DOUBLE_LOCK/);
  assert.match(t, /LOCK_ORDER_VIOLATION/);
  await c.close();
});

test("explain_finding on an unknown code lists what it covers (not an error)", async () => {
  const c = await connect();
  const r = await c.callTool({ name: "explain_finding", arguments: { code: "NOPE" } });
  assert.ok(!r.isError, "unknown code is not an error (must not derail the fix loop)");
  assert.match(text(r), /No worked A\/B\/C example/);
  await c.close();
});

test("lists the check_configured_safety tool and the safety reference", async () => {
  const c = await connect();
  const { tools } = await c.listTools();
  assert.ok(tools.some((t) => t.name === "check_configured_safety"), "tool present");
  const { resources } = await c.listResources();
  assert.ok(resources.some((r) => r.uri === "koichiro://safety"), "resource present");
  const ref = await c.readResource({ uri: "koichiro://safety" });
  assert.match(ref.contents[0].text, /@verify\(interrupt\)/);
  assert.match(ref.contents[0].text, /acceptedAssumptions/);
  await c.close();
});

test("reports a forbidden effect in a configured project, with its scope", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_configured_safety",
    arguments: { project: resolve(repoRoot, "demo/safety/project.json") },
  });
  const out = text(r);
  assert.match(out, /NOT ACCEPTED/);
  assert.match(out, /FORBIDDEN_EFFECT/);
  assert.match(out, /irq_entry \[interrupt/);
  // the function that holds is not listed as a violation
  assert.doesNotMatch(out, /- pure_entry \[/);
  // how to resolve it, and what the result covers
  assert.match(out, /To resolve:/);
  assert.match(out, /Scope — the result covers only this/);
  await c.close();
});

test("resolves a relative project path against cwd", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_configured_safety",
    arguments: { project: "project.json", cwd: resolve(repoRoot, "demo/safety") },
  });
  assert.match(text(r), /FORBIDDEN_EFFECT/);
  await c.close();
});

test("says that nothing was checked when the project file is refused", async () => {
  const c = await connect();
  const r = await c.callTool({
    name: "check_configured_safety",
    arguments: { project: resolve(repoRoot, "demo/safety/board.contracts.json") },
  });
  assert.match(text(r), /checked NOTHING/);
  await c.close();
});

test("explains a finding of the configured checks", async () => {
  const c = await connect();
  const r = await c.callTool({ name: "explain_finding", arguments: { code: "UNRESOLVED_EFFECT_CALL" } });
  assert.match(text(r), /function pointer/);
  assert.match(text(r), /koichiro:\/\/safety/);
  // the answer is a worked example: three projects, each with koichiro's own verdict
  assert.match(text(r), /A — what triggers it \(not accepted\)/);
  assert.match(text(r), /B — why a half-fix is still not accepted/);
  assert.match(text(r), /C — the fix \(accepted\)/);
  assert.match(text(r), /`project\.json`/);
  assert.match(text(r), /koichiro: not accepted \(unverified\): UNRESOLVED_EFFECT_CALL/);
  assert.match(text(r), /koichiro: accepted \(verified\)/);
  await c.close();
});

test("every finding of the configured checks it explains has a verified example", async () => {
  const c = await connect();
  for (const code of ["FORBIDDEN_EFFECT", "MISSING_EFFECT_CONTRACT", "INCOMPLETE_EFFECT_CONTRACT",
                      "UNSUPPORTED_EFFECT_MODEL", "CONTRACT_EFFECT_MISMATCH", "CONTRACT_BODY_UNVERIFIED",
                      "CONTRACT_STORE_UNKNOWN", "UNACCEPTED_ASSUMPTION", "SAFETY_INPUT_ERROR"]) {
    const r = await c.callTool({ name: "explain_finding", arguments: { code } });
    assert.match(text(r), /C — the fix \(accepted\)/, code);
    assert.match(text(r), new RegExp("koichiro: not accepted \\([a-z]+\\): " + code), code);
  }
  await c.close();
});

