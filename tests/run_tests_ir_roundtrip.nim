## Round trip through the IR interchange format: each C / C++ test is lowered by the libclang
## front end, written out as an interchange description, read back, and analysed again. The
## findings of the description have to be the findings of the original — the engine reads
## nothing but the IR.
##
## The description read back is written out once more and has to be the same description, so no
## fact is lost on the way whether or not a finding depends on it. Every test has to be
## expressible. `KOICHIRO_SHARD=k/n` runs the k-th of n parts;
## `KOICHIRO_DIFF=dir` writes the two descriptions there where they differ.

import std/[os, strutils, algorithm, json]
import "../src/frontend_c", "../src/analyze", "../src/cfront_core", "../src/ir_json"

proc extraArgs(src: string): seq[string] =
  for line in src.splitLines():
    let s = line.strip()
    if s.startsWith("//ARGS"): result.add s.splitWhitespace()[1 .. ^1]

proc findings(diags: seq[Diag]): seq[string] =
  for d in diags: result.add d.code & "@" & $d.line & " " & $d.sev
  result.sort()

let root = currentSourcePath().parentDir()
var names: seq[string]
for sub in ["c", "cpp"]:
  for _, path in walkDir(root / sub):
    if path.endsWith(".c") or path.endsWith(".cpp"): names.add path
for sub in ["demo", "tests/project"]:
  for path in walkDirRec(root.parentDir() / sub):
    if path.endsWith(".c") or path.endsWith(".cpp"): names.add path
names.sort()
let shard = getEnv("KOICHIRO_SHARD", "1/1").split('/')

var compared, failed, inexpressible = 0
for at, path in names:
  if at mod parseInt(shard[1]) != parseInt(shard[0]) - 1: continue
  var prog = default(typeof(parseCFile(path, @[])))
  try: prog = parseCFile(path, extraArgs(readFile(path)))
  except CFrontError: continue                # a refused input
  var description: JsonNode
  try: description = emitIr(prog, path)
  except IrFormatError as e:
    inc inexpressible
    echo "SKIP  ", extractFilename(path), ": ", e.msg
    continue
  inc compared
  let before = findings(analyze(prog))
  var after: seq[string]
  try:
    let back = parseIr($description, path)
    after = findings(analyze(back))
    let again = emitIr(back, path)
    if again != description:
      for key in description.keys:
        if again{key} != description[key]:
          after.add "written out again, '" & key & "' differs"
          if getEnv("KOICHIRO_DIFF").len > 0:
            let to = getEnv("KOICHIRO_DIFF") / extractFilename(path)
            writeFile(to & ".a.json", description.pretty)
            writeFile(to & ".b.json", again.pretty)
  except IrFormatError as e: after = @["refused when read back: " & e.msg]
  if before == after: echo "PASS  ", extractFilename(path)
  else:
    inc failed
    echo "FAIL  ", extractFilename(path)
    echo "  lowered from source: ", before
    echo "  read back:           ", after

echo "---"
echo compared - failed, "/", compared, " round-tripped; ", inexpressible,
     " not expressible in schemaVersion ", irSchemaVersion
if failed > 0 or inexpressible > 0: quit(1)
