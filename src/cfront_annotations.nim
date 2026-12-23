## The comments of a C / C++ translation unit, handed to the annotation reader.

import std/[algorithm, sets, tables]
import clang, cfront_core, read_annotations
import annotations/all
export read_annotations

proc scanCommentTokens(ctx: var Ctx, toks: ptr CXToken, n: cuint) =
  ## Process one file's comment tokens.
  let arr = cast[ptr UncheckedArray[CXToken]](toks)
  for i in 0 ..< int(n):
    if clang_getTokenKind(arr[i]) != tkComment: continue
    let loc = clang_getTokenLocation(ctx.tu, arr[i])
    ctx.readAnnotation(commentBody($clang_getTokenSpelling(ctx.tu, arr[i])), fileOf(loc),
                       lineOf(loc), offsetOf(clang_getRangeEnd(clang_getTokenExtent(ctx.tu, arr[i]))))

proc dropLineAnnotations(ctx: var Ctx) =
  ## Forget the annotations recorded by line alone.
  ctx.moveLines = @[]
  ctx.copyLines.clear()
  ctx.drainLines.clear()
  ctx.declMarkers.clear()
  ctx.maintainsLines.clear()
  ctx.gotoNoreturnLines.clear()
  ctx.gotoFinallyLines.clear()
  ctx.gotoBackwardLines.clear()
  ctx.prog.quarantined.clear()
  ctx.prog.escapesLines.clear()
  ctx.prog.reallocLines.clear()

proc collectAnnotations*(ctx: var Ctx) =
  ## Scan every non-system source file in the TU — the main file AND included user
  ## headers — for annotations. Header prototypes' contracts (e.g. `@arena_alloc`)
  ## must be visible cross-file; tokenizing only the main file misses them, and
  ## libclang attaches only `///` / `/** */` doc comments to decls, not plain `//`.
  registerBuiltinAnnotations()   # idempotent: ensure annotation plugins are registered
  var files = initHashSet[string]()
  for c in collectChildren(clang_getTranslationUnitCursor(ctx.tu)):
    let loc = clang_getCursorLocation(c)
    if clang_Location_isInSystemHeader(loc) != 0: continue
    let f = fileOf(loc)
    if f.len > 0: files.incl f
  # ... and every other file the TU includes. A file that DECLARES nothing has no cursor in
  # it, so the walk above never sees it — which silently ignored the declarations in a
  # project's annotation overlay (a comment-only header, force-included with `-include`).
  var incState = (tu: ctx.tu, files: addr files)
  proc inclusion(included: CXFile, stack: ptr CXSourceLocation,
                 stackLen: cuint, client: CXClientData) {.cdecl.} =
    if included.isNil: return
    let st = cast[ptr tuple[tu: CXTranslationUnit, files: ptr HashSet[string]]](client)
    if clang_Location_isInSystemHeader(clang_getLocationForOffset(st.tu, included, 0)) != 0: return
    let name = fileName(included)
    if name.len > 0: st.files[].incl name
  clang_getInclusions(ctx.tu, inclusion, addr incState)
  # Annotations that apply to the line they stand on are recorded by line alone, so they are kept
  # for the file analysed only: read from an included file they would act on whatever this file
  # has at the same line. That file is read last, after what the others left there is dropped.
  proc isAnalysed(ctx: Ctx, path: string): bool =
    if subjectFile.len > 0: return path == subjectFile      # a file it includes, for itself
    let f = clang_getFile(ctx.tu, path.cstring)
    not f.isNil and clang_Location_isFromMainFile(clang_getLocationForOffset(ctx.tu, f, 0)) != 0
  var ordered, own: seq[string]
  for path in files:
    if ctx.isAnalysed(path): own.add path else: ordered.add path
  ordered.sort()
  for path in ordered & own:
    if path in own: ctx.dropLineAnnotations()
    let cxfile = clang_getFile(ctx.tu, path.cstring)
    if cxfile.isNil: continue
    var size: csize_t
    discard clang_getFileContents(ctx.tu, cxfile, addr size)
    if size == 0: continue
    let rng = clang_getRange(clang_getLocationForOffset(ctx.tu, cxfile, 0),
                             clang_getLocationForOffset(ctx.tu, cxfile, cuint(size)))
    var toks: ptr CXToken
    var n: cuint
    clang_tokenize(ctx.tu, rng, addr toks, addr n)
    ctx.scanCommentTokens(toks, n)
    if path notin own:
      ctx.memElsewhere[path] = ctx.memByLine
      ctx.memByLine = @[]
    clang_disposeTokens(ctx.tu, toks, n)
