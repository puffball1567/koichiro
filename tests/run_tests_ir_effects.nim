## Round trip of the effect facts through the IR interchange format: each C / C++ test is
## parsed by the libclang front end with the facts the configured checks (`--safety`) read,
## the facts are written out as the `effects` member of a description, and read back. What
## comes back has to be what went out — the configured checks are a function of these facts
## and the project configuration, so equal facts are equal results.
##
## `KOICHIRO_SHARD=k/n` runs the k-th of n parts.

import std/[os, strutils, algorithm, json]
import "../src/frontend_c", "../src/cfront_core", "../src/ir", "../src/ir_json"

const minimum = 300   # translation units compared; a few tests are refused inputs

proc extraArgs(src: string): seq[string] =
  for line in src.splitLines():
    let s = line.strip()
    if s.startsWith("//ARGS"): result.add s.splitWhitespace()[1 .. ^1]

let root = currentSourcePath().parentDir()
var names: seq[string]
for sub in ["c", "cpp"]:
  for _, path in walkDir(root / sub):
    if path.endsWith(".c") or path.endsWith(".cpp"): names.add path
names.sort()

var compared, failed, functions, calls, ordered = 0
let shard = getEnv("KOICHIRO_SHARD", "1/1").split('/')
for at, path in names:
  if at mod parseInt(shard[1]) != parseInt(shard[0]) - 1: continue
  var facts: EffectUnit
  try: facts = parseCFile(path, extraArgs(readFile(path)), collectEffects = true).effects
  except CFrontError: continue                # a test of a refused input
  for fn in facts.functions.mitems:
    if not fn.protocol.isNil: inc ordered
    inc functions
    calls += fn.calls.len
  inc compared
  var back: EffectUnit
  var why = ""
  try:
    let description = %*{"schemaVersion": irSchemaVersion, "functions": [],
                         "effects": effectsNode(facts)}
    back = parseIr($description, path).effects
  except IrFormatError as e: why = e.msg
  if why.len == 0 and back != facts: why = "the facts read back differ"
  if why.len > 0:
    inc failed
    echo "FAIL  ", extractFilename(path), ": ", why

echo "---"
echo compared - failed, "/", compared, " units round-tripped (", functions, " functions, ",
     calls, " calls, ", ordered, " with the order of their operations)"
if failed > 0 or compared - failed < minimum div parseInt(shard[1]): quit(1)
