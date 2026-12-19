## Round trip through the IR interchange format: each C / C++ test is lowered by the libclang
## front end, written out as an interchange description, read back, and analysed again. The
## findings of the description have to be the findings of the original — the engine reads
## nothing but the IR.
##
## A test the format cannot express (schemaVersion 0 covers ownership only) is counted as such
## and not compared. The count of tests that do round-trip must not drop below `minimum`.

import std/[os, strutils, algorithm, json]
import "../src/frontend_c", "../src/analyze", "../src/cfront_core", "../src/ir_json"

const minimum = 200  # 220 with libclang 14; the count may differ a little between versions

proc extraArgs(src: string): seq[string] =
  for line in src.splitLines():
    let s = line.strip()
    if s.startsWith("//ARGS"): result.add s.splitWhitespace()[1 .. ^1]

proc findings(diags: seq[Diag]): seq[string] =
  for d in diags: result.add d.code & "@" & $d.line
  result.sort()

let root = currentSourcePath().parentDir()
var names: seq[string]
for sub in ["c", "cpp"]:
  for _, path in walkDir(root / sub):
    if path.endsWith(".c") or path.endsWith(".cpp"): names.add path
names.sort()

var compared, failed, inexpressible = 0
let verbose = "--why" in commandLineParams()
for path in names:
  var prog = default(typeof(parseCFile(path, @[])))
  try: prog = parseCFile(path, extraArgs(readFile(path)))
  except CFrontError: continue                # a test of a refused input
  var description: JsonNode
  try: description = emitIr(prog, path)
  except IrFormatError as e:
    inc inexpressible
    if verbose: echo "SKIP  ", extractFilename(path), ": ", e.msg
    continue
  inc compared
  let before = findings(analyze(prog))
  var after: seq[string]
  try: after = findings(analyze(parseIr($description, path)))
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
if failed > 0 or compared - failed < minimum: quit(1)
