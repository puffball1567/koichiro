## Boundaries between files that state their side separately. Each `tests/boundary/*.koir.json`
## describes a caller written in another language; it is analysed together with
## `tests/boundary/lib.c`, the C side, and what is reported against the description has to be
## what the `.expect` file beside it lists (`CODE@LINE` per line; empty: nothing).
##
## `tests/boundary/pairs/*/` are cases whose two sides are both source files (C and C++, or a
## description): how an object is released has to agree with how it was allocated.

import std/[os, strutils, algorithm, tables, sequtils]
import "../src/frontend_c", "../src/analyze", "../src/ir_json"
import "../src/ir", "../src/contract_share"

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

# Calls: descriptions that write each call as a call. What it does to its arguments comes from the
# contracts of lib.c, of the description's own comments, and of the C library.
var shared: CallContracts
shared.gather(parseCFile(dir / "lib.c"))
names.setLen(0)
for _, path in walkDir(dir / "calls"):
  if path.endsWith(".koir.json"): names.add path
names.sort()
for path in names:
  inc ran
  var expected, got: seq[string]
  for line in readFile(path[0 ..< path.len - ".koir.json".len] & ".expect").splitLines():
    if line.strip().len > 0: expected.add line.strip()
  try:
    let app = analyzeFull(parseIrFile(path, shared))
    for d in app.diags: got.add d.code & "@" & $d.line
    for (unit, d) in boundaryFindings(@[app.unit, lib.unit]).diags: got.add d.code & "@" & $d.line
  except IrFormatError as e: got = @["ERROR " & e.msg]
  expected.sort()
  got.sort()
  let refused = expected.len == 1 and expected[0].startsWith("ERROR ")
  if (if refused: got.len == 1 and expected[0]["ERROR ".len .. ^1] in got[0] else: expected == got):
    echo "PASS  calls/", extractFilename(path)
  else:
    inc failed
    echo "FAIL  calls/", extractFilename(path)
    echo "  expected: ", expected
    echo "  got:      ", got

# Pairs: each directory under `tests/boundary/pairs` is one case — the files of both sides,
# analysed together, and an `expect` file listing `file: CODE@LINE` for everything reported.
# An empty `expect` also requires every function of the case to be GREEN.
var cases: seq[string]
for kind, path in walkDir(dir / "pairs"):
  if kind == pcDir: cases.add path
cases.sort()
for caseDir in cases:
  inc ran
  var files: seq[string]
  for _, path in walkDir(caseDir):
    if path.endsWith(".c") or path.endsWith(".cpp") or path.endsWith(".koir.json"): files.add path
  files.sort()
  var expected: seq[string]
  for line in readFile(caseDir / "expect").splitLines():
    if line.strip().len > 0: expected.add line.strip()
  var got: seq[string]
  var units: seq[ProjectUnit]
  var progs: seq[Program]
  var others: SharedContracts
  for f in files:
    progs.add (if f.endsWith(".koir.json"): parseIrFile(f) else: parseCFile(f))
    others.gather(progs[^1].contracts, toSeq(progs[^1].resources.values), progs[^1].deepFrees,
                  (if f.endsWith(".koir.json"): progs[^1].funcs else: @[]))
  for i, f in files:
    let r = analyzeFull(if f.endsWith(".koir.json"): progs[i] else: parseCFile(f, shared = others))
    for d in r.diags: got.add extractFilename(f) & ": " & d.code & "@" & $d.line
    units.add r.unit
  for (unit, d) in boundaryFindings(units).diags:
    got.add extractFilename(files[unit]) & ": " & d.code & "@" & $d.line
  for (unit, d) in contractDisagreements(progs.mapIt(it.contracts)):
    got.add extractFilename(files[unit]) & ": " & d.code & "@" & $d.line
  # a case that is to be clean has to be GREEN, not merely silent: every function of both
  # sides adopted and without findings
  if expected.len == 0:
    for i, u in units:
      for name, st in u.status:
        if not (st.adopted and st.green):
          got.add extractFilename(files[i]) & ": '" & name & "' is not GREEN"
  expected.sort()
  got.sort()
  if expected == got: echo "PASS  pairs/", extractFilename(caseDir)
  else:
    inc failed
    echo "FAIL  pairs/", extractFilename(caseDir)
    echo "  expected: ", expected
    echo "  got:      ", got

echo "---"
echo ran - failed, "/", ran, " passed"
if failed > 0: quit(1)
