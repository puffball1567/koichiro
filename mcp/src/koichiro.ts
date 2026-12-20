// Locate and run the koichiro binary, returning its stable JSON findings.
//
// The MCP server is a thin, loosely-coupled wrapper: it never imports koichiro
// source, it only spawns the built binary and parses `--format=json`. The core
// checker therefore has zero dependency on this directory.

import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";

export interface Finding {
  file: string;
  line: number;
  code: string;
  severity: string;
  message: string;
}

export interface AxisScope {
  /** `file`: every function; `functions`: some (the rest are in `unchecked`); `off`: none. */
  mode: "file" | "functions" | "off";
  checked: number;
  unchecked: string[];
}

/** What koichiro checked in one analysed file, axis by axis. */
export interface FileScope {
  file: string;
  functions: number;
  axes: Record<string, AxisScope>;
  ownershipBlocks: { first: number; last: number }[];
}

export interface CheckCount {
  checked: number;
  nothingToCheck: number;
  notChecked: number;
}

export interface Coverage {
  /** Every function analysed; absent from a koichiro older than this field. */
  functions?: number;
  checks?: Record<string, CheckCount>;
  nothingLeftUnchecked?: number;
  memoryFunctions: number;
  green: number;
  verified: number;
  adopted: number;
  red: number;
  blocksAdopted: number;
  trustedFrontier: string[];
  unsafeVouches: { function: string; line: number; code: string }[];
}

export interface KoichiroResult {
  version: number;
  tool: string;
  findings: Finding[];
  coverage?: Coverage;
  scope?: FileScope[];
}

export interface RunOptions {
  compileCommands?: string;
  clangArgs?: string[];
  /** Working directory koichiro runs in; relative `files` resolve against it. */
  cwd?: string;
  /** Hard wall-clock limit in ms; the child is killed if it overruns. */
  timeoutMs?: number;
}

/** Default analysis timeout (ms); override per-call or via $KOICHIRO_TIMEOUT_MS. */
export function defaultTimeoutMs(): number {
  const env = Number(process.env.KOICHIRO_TIMEOUT_MS);
  return Number.isFinite(env) && env > 0 ? env : 60_000;
}

/** Resolve the koichiro binary: $KOICHIRO_BIN, then the repo-root build, then PATH. */
export function resolveKoichiroBin(): string {
  if (process.env.KOICHIRO_BIN) return process.env.KOICHIRO_BIN;
  // dist/index.js lives at <repo>/mcp/dist; the built binary at <repo>/koichiro.
  const here = dirname(fileURLToPath(import.meta.url)); // .../mcp/dist
  const repoBin = resolve(here, "..", "..", "koichiro"); // .../koichiro
  if (existsSync(repoBin)) return repoBin;
  return "koichiro"; // fall back to PATH
}

/**
 * Run koichiro over `files` and return the parsed JSON document. koichiro always
 * prints a complete JSON document on stdout — clean (exit 0), issues found
 * (exit 1) and even usage/parse failures (exit 2, surfaced as PARSE_ERROR
 * findings) — so the exit status is informational, not a parse gate.
 */
export function runKoichiro(files: string[], opts: RunOptions = {}): KoichiroResult {
  const bin = resolveKoichiroBin();
  const args = ["--format=json"];
  if (opts.compileCommands) args.push(`--compile-commands=${opts.compileCommands}`);
  // koichiro reads any argument that starts with `-` as an option, so a file named that way is
  // passed as a path (`./-x.c`) and can never be taken for a flag.
  args.push(...files.map((f) => (f.startsWith("-") ? `./${f}` : f)));
  if (opts.clangArgs && opts.clangArgs.length > 0) args.push("--", ...opts.clangArgs);

  const timeout = opts.timeoutMs && opts.timeoutMs > 0 ? opts.timeoutMs : defaultTimeoutMs();
  const res = spawnSync(bin, args, {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
    cwd: opts.cwd, // relative `files` resolve here; undefined => the server's cwd
    timeout, // kill a runaway analysis rather than hang the client
    killSignal: "SIGTERM",
  });
  if (res.error) {
    const code = (res.error as NodeJS.ErrnoException).code;
    if (code === "ETIMEDOUT") {
      throw new Error(`koichiro timed out after ${timeout}ms on ${files.length} file(s)`);
    }
    throw new Error(`failed to run koichiro (${bin}): ${res.error.message}`);
  }
  if (res.signal) {
    const why = res.signal === "SIGTERM" ? ` (likely the ${timeout}ms timeout)` : "";
    throw new Error(`koichiro was killed by signal ${res.signal}${why}`);
  }
  const out = (res.stdout ?? "").trim();
  if (out.length === 0) {
    const err = res.stderr ? `: ${res.stderr.trim()}` : "";
    throw new Error(`koichiro produced no output (exit ${res.status})${err}`);
  }
  try {
    return JSON.parse(out) as KoichiroResult;
  } catch (e) {
    throw new Error(`could not parse koichiro output: ${(e as Error).message}\n${out}`);
  }
}
