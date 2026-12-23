## Test runner for the IR interchange format: for each `tests/ir/*.koir.json`, compare what the
## engine reports with the `.expect` file beside it.
##
## An `.expect` file has one line per expected finding, `CODE@LINE`, or `CODE@FILE:LINE` where it
## is in another file than the one the description is about; an empty file means the
## description must be clean. A single line `ERROR <text>` means the description must be
## refused, with a message that contains `<text>`.
##
## No message about a described program may use a C annotation spelling (`@frees`, `@unsafe`
## …): the reader of the finding wrote no such comment.

import std/[os, strutils, algorithm]
import "../src/ir_json", "../src/analyze", "../src/protocol_tree"

let dir = currentSourcePath().parentDir() / "ir"
var names: seq[string]
for _, path in walkDir(dir):
  if path.endsWith(".koir.json"): names.add path
names.sort()

var ran, failed = 0
for path in names:
  inc ran
  var expected: seq[string]
  for line in readFile(path[0 ..< path.len - ".koir.json".len] & ".expect").splitLines():
    if line.strip().len > 0: expected.add line.strip()
  var got, cSpelling: seq[string]
  try:
    for d in analyze(parseIrFile(path)):
      got.add d.code & "@" & (if d.file.len > 0: d.file & ":" else: "") & $d.line
      if '@' in d.msg: cSpelling.add d.code & ": " & d.msg
  except IrFormatError as e:
    got = @["ERROR " & e.msg]
  expected.sort()
  got.sort()
  let ok =
    if expected.len == 1 and expected[0].startsWith("ERROR "):
      got.len == 1 and got[0].startsWith("ERROR ") and expected[0]["ERROR ".len .. ^1] in got[0]
    else: expected == got
  if ok and cSpelling.len == 0: echo "PASS  ", extractFilename(path)
  elif ok:
    inc failed
    echo "FAIL  ", extractFilename(path)
    echo "  a message uses a C annotation spelling: ", cSpelling
  else:
    inc failed
    echo "FAIL  ", extractFilename(path)
    echo "  expected: ", expected
    echo "  got:      ", got

# every operation of the table is in the document, with every member it has
let doc = readFile(dir.parentDir().parentDir() / "docs" / "ir_interchange.md").splitLines()
for (op, members) in tableOperations():
  inc ran
  var row = ""
  for line in doc:
    if line.startsWith("| `" & op & "` |"): row = line
  var missing: seq[string]
  for m in members:
    if "`" & m & "`" notin row: missing.add m
  if row.len == 0 or missing.len > 0:
    inc failed
    echo "FAIL  docs/ir_interchange.md: the row of '", op, "' is missing, or lacks ", missing

for (table, kind, members) in treeShapes():        # the nodes of `order` likewise
  inc ran
  var documented = false
  for line in doc:
    if line.startsWith("| `" & kind.replace("|", "\\|") & "` |"):
      var all = true
      for m in members:
        if "`" & m & "`" notin line: all = false
      if all: documented = true
  if not documented:
    inc failed
    echo "FAIL  docs/ir_interchange.md: the ", table, " '", kind, "' is missing, or lacks a member"

echo "---"
echo ran - failed, "/", ran, " passed"
if failed > 0: quit(1)
