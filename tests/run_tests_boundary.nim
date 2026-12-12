## Boundaries between files that state their side separately. Each `tests/boundary/*.koir.json`
## describes a caller written in another language; it is analysed together with
## `tests/boundary/lib.c`, the C side, and what is reported against the description has to be
## what the `.expect` file beside it lists (`CODE@LINE` per line; empty: nothing).

import std/[os, strutils, algorithm]
import "../src/frontend_c", "../src/analyze", "../src/ir_json"

let dir = currentSourcePath().parentDir() / "boundary"
let lib = analyzeFull(parseCFile(dir / "lib.c"))
var names: seq[string]
for _, path in walkDir(dir):
  if path.endsWith(".koir.json"): names.add path
names.sort()

var ran, failed = 0
if lib.diags.len > 0:
  inc failed
  echo "FAIL  lib.c is expected to be clean on its own"
for path in names:
  inc ran
  var expected: seq[string]
  for line in readFile(path[0 ..< path.len - ".koir.json".len] & ".expect").splitLines():
    if line.strip().len > 0: expected.add line.strip()
  let app = analyzeFull(parseIrFile(path))
  var got: seq[string]
  for d in app.diags: got.add d.code & "@" & $d.line
  let boundary = boundaryFindings(@[app.unit, lib.unit])
  for (unit, d) in boundary.diags:
    if unit == 0: got.add d.code & "@" & $d.line
    else: got.add "in lib.c: " & d.code & "@" & $d.line
  expected.sort()
  got.sort()
  if expected == got: echo "PASS  ", extractFilename(path)
  else:
    inc failed
    echo "FAIL  ", extractFilename(path)
    echo "  expected: ", expected
    echo "  got:      ", got

echo "---"
echo ran - failed, "/", ran, " passed"
if failed > 0: quit(1)
