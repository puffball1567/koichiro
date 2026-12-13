## Round trip of the effect facts through the IR interchange format: each C / C++ test is
## parsed by the libclang front end with the facts the configured checks (`--safety`) read,
## the facts are written out as the `effects` member of a description, and read back. What
## comes back has to be what went out — the configured checks are a function of these facts
## and the project configuration, so equal facts are equal results.
##
## The ordered protocol tree of a function is not part of schemaVersion 0; it is left out of
## the comparison, and a described function has none.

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

var compared, failed, functions, calls = 0
for path in names:
  var facts: EffectUnit
  try: facts = parseCFile(path, extraArgs(readFile(path)), collectEffects = true).effects
  except CFrontError: continue                # a test of a refused input
  for fn in facts.functions.mitems:
    fn.protocol = nil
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
     calls, " calls)"
if failed > 0 or compared - failed < minimum: quit(1)
