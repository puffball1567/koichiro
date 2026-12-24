## Minimal libclang FFI binding.
##
## Only the slice of the stable C API (`clang-c/Index.h`) that the front-end
## needs: parse a translation unit, walk cursors, read spellings / locations,
## and tokenize for comment annotations. The by-value structs (CXCursor,
## CXString, CXSourceLocation, CXToken) are laid out to match the C ABI exactly
## — see the struct comments. Verified against libclang-14.
##
## Loaded dynamically, at startup, so the binary needs no link-time libclang. Which library is
## loaded is decided when koichiro runs (see `libclangPath`): the environment variable
## `KOICHIRO_LIBCLANG` names it, or it is looked for under the names and in the places the
## platform's packages use. `-d:koichiroLibclang=...` at build time sets the default for a build.

import std/[os, dynlib, strutils]

const libclangBuild {.strdefine: "koichiroLibclang".} = ""

const libclangEnv* = "KOICHIRO_LIBCLANG"

proc libclangCandidates(): seq[string] =
  ## The names and paths tried when nothing says which libclang to load, in order. A bare name
  ## is looked up the way the platform's loader looks up any library.
  when defined(windows):
    result = @["libclang.dll"]
    for v in ["ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"]:
      let base = getEnv(v)
      if base.len > 0: result.add base / "LLVM" / "bin" / "libclang.dll"
  elif defined(macosx):
    result = @["libclang.dylib",
               "/opt/homebrew/opt/llvm/lib/libclang.dylib",
               "/usr/local/opt/llvm/lib/libclang.dylib",
               "/Library/Developer/CommandLineTools/usr/lib/libclang.dylib",
               "/Applications/Xcode.app/Contents/Developer/Toolchains/XcodeDefault.xctoolchain" &
                 "/usr/lib/libclang.dylib"]
  else:
    result = @["libclang.so", "libclang.so.1"]
    for v in ["20", "19", "18", "17", "16", "15", "14", "13"]:
      result.add "libclang-" & v & ".so"
      result.add "libclang-" & v & ".so.1"

var libclangLoaded: string       ## what `libclangPath` settled on (empty until it has run)
var libclangHandle: LibHandle    ## ... and the library itself

proc libclangPath*(): string =
  ## The libclang to load: `KOICHIRO_LIBCLANG` if it is set, else the build's default if it has
  ## one, else the first of the platform's candidates that loads. When none can be loaded
  ## koichiro cannot read C or C++ at all, so it says what it tried and stops.
  if libclangLoaded.len > 0: return libclangLoaded
  var tried: seq[string]
  let named = getEnv(libclangEnv)
  if named.len > 0: tried = @[named]
  elif libclangBuild.len > 0:
    # a build default may be a list `(a|b|c)`, as the loader pattern of earlier releases was
    for part in libclangBuild.strip(chars = {'(', ')'}).split('|'):
      if part.len > 0: tried.add part
  else: tried = libclangCandidates()
  for cand in tried:
    let h = loadLib(cand)
    if h != nil:
      # left loaded: the binding below opens the same library, and it stays for the whole run
      libclangLoaded = cand
      libclangHandle = h
      return cand
  stderr.writeLine "koichiro: could not load libclang. Tried: " & tried.join(", ")
  if named.len > 0:
    stderr.writeLine "  " & libclangEnv & " is set to '" & named & "': it must be the path of " &
      "the libclang shared library itself."
  else:
    stderr.writeLine "  Install libclang (see the README, \"Installing libclang per OS\"), or set " &
      libclangEnv & " to the path of the libclang shared library."
  quit(2)

type
  CXTargetInfo* = pointer
  CXIndex* = pointer
  CXTranslationUnit* = pointer
  CXFile* = pointer
  CXClientData* = pointer
  CXEvalResult* = pointer   ## opaque handle from clang_Cursor_Evaluate

  ## { const void* data; unsigned private_flags; }
  CXString* {.bycopy.} = object
    data: pointer
    private_flags: cuint

  ## { enum CXCursorKind kind; int xdata; const void* data[3]; }
  CXCursor* {.bycopy.} = object
    kind*: cint
    xdata: cint
    data: array[3, pointer]

  ## { const void* ptr_data[2]; unsigned int_data; }
  CXSourceLocation* {.bycopy.} = object
    ptr_data: array[2, pointer]
    int_data: cuint

  ## { const void* ptr_data[2]; unsigned begin_int_data; unsigned end_int_data; }
  CXSourceRange* {.bycopy.} = object
    ptr_data: array[2, pointer]
    begin_int_data: cuint
    end_int_data: cuint

  ## { unsigned int_data[4]; void* ptr_data; }
  CXToken* {.bycopy.} = object
    int_data: array[4, cuint]
    ptr_data: pointer

  ## { enum CXTypeKind kind; void* data[2]; }
  CXType* {.bycopy.} = object
    kind*: cint
    data: array[2, pointer]

  ## { const char *Filename; const char *Contents; unsigned long Length; }
  ## An in-memory replacement for a file on disk, handed to clang_parseTranslationUnit.
  CXUnsavedFile* {.bycopy.} = object
    filename*: cstring
    contents*: cstring
    length*: culong

  CXChildVisitResult* = enum
    cvrBreak = 0, cvrContinue = 1, cvrRecurse = 2

  CXCursorVisitor* = proc (cursor, parent: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.}
  CXInclusionVisitor* = proc (included: CXFile, stack: ptr CXSourceLocation,
                              stackLen: cuint, client: CXClientData) {.cdecl.}

const CXEval_Int* = 1.cint  ## CXEvalResultKind: the expression evaluated to an integer

# --- Cursor kinds we care about (CXCursorKind values are ABI-stable) ---
const
  ckFieldDecl*      = 6
  ckEnumConstantDecl* = 7
  ckFunctionDecl*   = 8
  # --- function-like definitions and the containers that nest them. Every one of these can
  # hold a body with dangerous operations; a collector that only looks at top-level
  # ckFunctionDecl silently DROPS them (a false GREEN by omission — the crown-jewel failure).
  ckUnexposedDecl*  = 1    ## libclang's catch-all for declarations it does not expose — and,
                          ## in practice, how an `extern "C" { ... }` block comes back (NOT as
                          ## ckLinkageSpec, which exists in the enum but is not what the
                          ## block cursor reports). Verified by dumping the TU: `<cstdlib>`'s
                          ## extern "C" region is `kind=1` with the C decls as its children.
  ckStructDecl*     = 2
  ckUnionDecl*      = 3
  ckClassDecl*      = 4
  ckCXXMethod*      = 21   ## a member function (definition inline in the class, or out-of-line)
  ckNamespace*      = 22   ## `namespace X { ... }` — functions inside are its children
  ckLinkageSpec*    = 23   ## `extern "C" { ... }` — functions inside are its children
  ckConstructor*    = 24
  ckDestructor*     = 25
  ckConversionFunction* = 26
  ckFunctionTemplate* = 30 ## a function template: its (uninstantiated) body is still an AST
  ckClassTemplate*  = 31
  ckVarDecl*        = 9
  ckParmDecl*       = 10
  ckCXXBaseSpecifier* = 44  ## `: public Base` in a class definition — references the base
  ckTypeRef*        = 43   ## a reference to a type in a decl (e.g. the `T` of `T *v;`) — not
                          ## an initializer expression, so its presence ≠ the var has an init
  ckMemberRef*      = 47   ## the member a constructor's initializer list initializes
  ckCallExpr*       = 103
  ckDeclRefExpr*    = 101
  ckMemberRefExpr*  = 102
  ckBinaryOperator* = 114
  ckCompoundAssign* = 115
  ckUnaryOperator*  = 112
  ckIfStmt*         = 205
  ckSwitchStmt*     = 206
  ckCaseStmt*       = 203
  ckDefaultStmt*    = 204
  ckWhileStmt*      = 207
  ckDoStmt*         = 208
  ckForStmt*        = 209
  ckCompoundStmt*   = 202
  ckLabelStmt*      = 201
  ckGotoStmt*       = 210
  ckIndirectGotoStmt* = 211
  ckContinueStmt*   = 212
  ckBreakStmt*      = 213
  ckReturnStmt*     = 214
  ckDeclStmt*       = 231
  ckParenExpr*           = 111
  ckUnexposedExpr*       = 100
  ckIntegerLiteral*      = 106
  ckStringLiteral*       = 109
  ckArraySubscriptExpr*  = 113
  ckCStyleCastExpr*      = 117
  ckCXXNewExpr*          = 134
  ckCXXThisExpr*         = 132   ## the `this` base of a member access inside a member function
  ckCXXThrowExpr*        = 133   ## `throw e;` / `throw;` — control leaves the function (unwinding)
  ckCXXCatchStmt*        = 223
  ckCXXTryStmt*          = 224
  ckConditionalOperator* = 116   ## `c ? a : b`
  ckSizeOfExpr*          = 136   ## `sizeof` / `alignof`: the operand is not evaluated
  ckInitListExpr*        = 119   ## `{ a, b }`
  ckLambdaExpr*          = 144   ## `[capture](params){ body }` — its child is the body
  ckCXXForRangeStmt*     = 225   ## `for (T x : range) { ... }` — children: the loop variable
                                 ## decl, the range expression, the body
  ckCXXDeleteExpr*       = 135

# --- Type kinds (CXTypeKind, ABI-stable) — the array kinds decay to a pointer
#     into their storage, so returning a local one of these escapes the stack ---
const
  tyRecord*              = 105
  tyEnum*                = 106
  tyPointer*             = 101
  tyLValueReference*     = 103
  tyRValueReference*     = 104
  tyConstantArray*       = 112
  tyIncompleteArray*     = 114
  tyVariableArray*       = 115
  tyDependentSizedArray* = 116

# --- Storage classes (CX_StorageClass, ABI-stable). A local with static/extern
#     storage outlives the call, so its address does NOT dangle on return. ---
const
  scStatic* = 3
  scExtern* = 2

# --- Token kinds ---
const
  tkPunctuation* = 0
  tkKeyword*     = 1
  tkIdentifier*  = 2
  tkLiteral*     = 3
  tkComment*     = 4

{.push cdecl, dynlib: libclangPath(), importc.}

proc clang_createIndex*(excludeDeclarationsFromPCH, displayDiagnostics: cint): CXIndex
proc clang_disposeIndex*(index: CXIndex)
proc clang_parseTranslationUnit*(index: CXIndex, sourceFilename: cstring,
  cmdLineArgs: cstringArray, numArgs: cint, unsavedFiles: pointer,
  numUnsaved: cuint, options: cuint): CXTranslationUnit
proc clang_disposeTranslationUnit*(tu: CXTranslationUnit)
proc clang_getTranslationUnitTargetInfo*(tu: CXTranslationUnit): CXTargetInfo
proc clang_TargetInfo_dispose*(info: CXTargetInfo)
proc clang_TargetInfo_getTriple*(info: CXTargetInfo): CXString
proc clang_TargetInfo_getPointerWidth*(info: CXTargetInfo): cint
proc clang_getTranslationUnitCursor*(tu: CXTranslationUnit): CXCursor
# --- parse diagnostics. A translation unit with error-severity diagnostics (a missing include,
# a type error) still comes back non-nil as a PARTIAL AST — functions that depend on the
# missing pieces simply do not lower. Without reading these, such a parse looks like a clean
# file with nothing to check (exit 0): a false pass at the gate. Severity: 0 Ignored, 1 Note,
# 2 Warning, 3 Error, 4 Fatal.
proc clang_getNumDiagnostics*(tu: CXTranslationUnit): cuint
proc clang_getDiagnostic*(tu: CXTranslationUnit, index: cuint): pointer
proc clang_getDiagnosticSeverity*(diag: pointer): cint
proc clang_getDiagnosticSpelling*(diag: pointer): CXString
proc clang_disposeDiagnostic*(diag: pointer)
proc clang_visitChildren*(parent: CXCursor, visitor: CXCursorVisitor, client: CXClientData): cuint

proc clang_Cursor_getVarDeclInitializer*(c: CXCursor): CXCursor
proc clang_getCursorKind*(c: CXCursor): cint
proc clang_getCursorLinkage*(c: CXCursor): cint
proc clang_getCursorResultType*(c: CXCursor): CXType
proc clang_getClangVersion*(): CXString
proc clang_getCursorSpelling*(c: CXCursor): CXString
proc clang_getCursorType*(c: CXCursor): CXType
proc clang_getResultType*(t: CXType): CXType
proc clang_getCanonicalType*(t: CXType): CXType
proc clang_equalTypes*(a, b: CXType): cuint
proc clang_getCursorSemanticParent*(c: CXCursor): CXCursor  ## the class a member function belongs
                                                            ## to (also for an out-of-line def)
proc clang_getCursorExceptionSpecificationType*(c: CXCursor): cint
  ## The exception specification of a function DECL cursor (CXCursor_ExceptionSpecificationKind):
  ## -1 not a function · 0 None (may throw) · 1 DynamicNone `throw()` · 2 Dynamic `throw(T)` ·
  ## 3 MSAny · 4 BasicNoexcept `noexcept` · 5 ComputedNoexcept `noexcept(expr)` ·
  ## 6 Unevaluated · 7 Uninstantiated · 8 Unparsed · 9 NoThrow (`__attribute__((nothrow))`).
proc clang_getTypeSpelling*(t: CXType): CXString   ## `kir_owned_scalar<std::uint32_t>` etc. — used
                                                    ## to match a local's type against `@raii` owners
proc clang_isConstQualifiedType*(t: CXType): cuint
proc clang_isVolatileQualifiedType*(t: CXType): cuint
proc clang_isExpression*(k: cint): cuint
proc clang_getTypeDeclaration*(t: CXType): CXCursor
proc clang_getCursorDefinition*(c: CXCursor): CXCursor
proc clang_getCanonicalCursor*(c: CXCursor): CXCursor
proc clang_isCursorDefinition*(c: CXCursor): cuint   ## the declaration with the body / members
proc clang_CXXMethod_isVirtual*(c: CXCursor): cuint
proc clang_CXXMethod_isConst*(c: CXCursor): cuint
proc clang_getPointeeType*(t: CXType): CXType
proc clang_isPODType*(t: CXType): cuint   ## plain old data: moving it is copying it
proc clang_getArrayElementType*(t: CXType): CXType
proc clang_Type_getAlignOf*(t: CXType): clonglong
proc clang_Type_getNumTemplateArguments*(t: CXType): cint
proc clang_Type_getTemplateArgumentAsType*(t: CXType, i: cuint): CXType
proc clang_getSpecializedCursorTemplate*(c: CXCursor): CXCursor
proc clang_Type_visitFields*(t: CXType, v: proc (c: CXCursor, data: pointer): cint {.cdecl.},
                             data: pointer): cuint
proc clang_Type_getSizeOf*(t: CXType): clonglong
proc clang_getArraySize*(t: CXType): clonglong
proc clang_Cursor_getStorageClass*(c: CXCursor): cint
proc clang_getCursorUSR*(c: CXCursor): CXString
proc clang_getCursorExtent*(c: CXCursor): CXSourceRange
proc clang_getCursorLocation*(c: CXCursor): CXSourceLocation
proc clang_CXXConstructor_isCopyConstructor*(c: CXCursor): cuint
  ## Is this constructor the class's COPY constructor (`X(const X&)` / `X(X&)`)?
proc clang_CXXMethod_isDefaulted*(c: CXCursor): cuint
  ## Is this member declared `= default`? A defaulted copy on a class that owns a raw pointer
  ## is the shallow copy, so it counts as NOT having written one. (`clang_CXXMethod_isDeleted`
  ## would be the companion, but it does not exist before libclang 16 — `= delete` is detected
  ## from the declaration's tokens instead, which works on every supported version.)
proc clang_Cursor_isNull*(c: CXCursor): cint
proc clang_getNullCursor*(): CXCursor
proc clang_getCursorLanguage*(c: CXCursor): cint  ## CXLanguageKind: 1 C, 2 ObjC, 3 C++
proc clang_equalCursors*(a, b: CXCursor): cuint
proc clang_Location_isFromMainFile*(loc: CXSourceLocation): cint

proc clang_getRangeStart*(r: CXSourceRange): CXSourceLocation
proc clang_getRangeEnd*(r: CXSourceRange): CXSourceLocation
proc clang_equalLocations*(a, b: CXSourceLocation): cuint
proc clang_getExpansionLocation*(loc: CXSourceLocation, file: ptr CXFile,
  line, column, offset: ptr cuint)
## Where a location is in a file: for one inside a macro expansion, where the macro was
## used, or where the argument was written when it comes from a macro argument. (This is what
## `clang_getSpellingLocation` answered up to libclang 18; from 19 on that function answers
## with the place inside the macro's definition, which is not where the code under analysis is.)
proc clang_getFileLocation*(loc: CXSourceLocation, file: ptr CXFile,
  line, column, offset: ptr cuint)

proc clang_tokenize*(tu: CXTranslationUnit, r: CXSourceRange,
  tokens: ptr ptr CXToken, numTokens: ptr cuint)
proc clang_getTokenKind*(t: CXToken): cint
proc clang_getTokenSpelling*(tu: CXTranslationUnit, t: CXToken): CXString
proc clang_getTokenLocation*(tu: CXTranslationUnit, t: CXToken): CXSourceLocation
proc clang_getTokenExtent*(tu: CXTranslationUnit, t: CXToken): CXSourceRange
proc clang_disposeTokens*(tu: CXTranslationUnit, tokens: ptr CXToken, n: cuint)

proc clang_getFileName*(file: CXFile): CXString
proc clang_getFile*(tu: CXTranslationUnit, filename: cstring): CXFile
proc clang_getInclusions*(tu: CXTranslationUnit, visitor: CXInclusionVisitor,
                          client: CXClientData)
  ## Every file the translation unit includes, with its inclusion stack. Needed because a
  ## file that DECLARES nothing (a project's annotation overlay, force-included with
  ## `-include`) has no cursor located in it, so walking cursors never finds it — and its
  ## declarations would be silently ignored.
proc clang_getFileContents*(tu: CXTranslationUnit, file: CXFile, size: ptr csize_t): cstring
proc clang_getLocationForOffset*(tu: CXTranslationUnit, file: CXFile, offset: cuint): CXSourceLocation
proc clang_getRange*(rangeBegin, rangeEnd: CXSourceLocation): CXSourceRange
proc clang_Location_isInSystemHeader*(loc: CXSourceLocation): cint
proc clang_getCString*(s: CXString): cstring
proc clang_disposeString*(s: CXString)

# Compile-time constant evaluation (CXEvalResult is an opaque handle). Used to
# fold constant branch conditions (`if(1)` / `if(5==5)` / a const flag) so the
# dead branch is not analysed as a live path.
proc clang_Cursor_Evaluate*(c: CXCursor): CXEvalResult
proc clang_EvalResult_getKind*(e: CXEvalResult): cint
proc clang_EvalResult_getAsLongLong*(e: CXEvalResult): clonglong
proc clang_EvalResult_isUnsignedInt*(e: CXEvalResult): cuint
proc clang_EvalResult_getAsUnsigned*(e: CXEvalResult): culonglong
proc clang_EvalResult_dispose*(e: CXEvalResult)
proc clang_Cursor_getOffsetOfField*(c: CXCursor): clonglong  ## bits; negative when not a field
proc clang_Cursor_isBitField*(c: CXCursor): cuint

{.pop.}

proc rawReferenced(c: CXCursor): CXCursor
  {.cdecl, dynlib: libclangPath(), importc: "clang_getCursorReferenced".}
proc rawNumArguments(c: CXCursor): cint
  {.cdecl, dynlib: libclangPath(), importc: "clang_Cursor_getNumArguments".}
proc rawArgument(c: CXCursor, index: cuint): CXCursor
  {.cdecl, dynlib: libclangPath(), importc: "clang_Cursor_getArgument".}

# --- Ergonomic Nim wrappers -------------------------------------------------

proc `$`*(s: CXString): string =
  ## Copy a CXString into a Nim string and dispose the libclang buffer.
  let c = clang_getCString(s)
  result = if c.isNil: "" else: $c
  clang_disposeString(s)

# ---- clang's builtin headers ----------------------------------------------------------------
# `stddef.h`, `stdarg.h`, `stdatomic.h` and the like are clang's own, kept in its resource
# directory, `<prefix>/lib/clang/<version>`. A libclang that is not where it was built to be
# does not find them by itself, so they are looked for next to the library that was loaded.

when defined(windows):
  proc GetModuleFileNameW(h: pointer, buf: WideCString, size: int32): int32
    {.stdcall, dynlib: "kernel32", importc.}
else:
  {.passC: "-D_GNU_SOURCE".}                      # glibc declares dladdr only with it
  type DlInfo {.importc: "Dl_info", header: "<dlfcn.h>".} = object
    dli_fname: cstring
  proc dladdr(address: pointer, info: ptr DlInfo): cint {.importc, header: "<dlfcn.h>".}

proc libclangFile*(): string =
  ## The path the loaded libclang was opened by, or "" when the system does not say.
  if libclangHandle == nil: return ""
  when defined(windows):
    var buf = newWideCString(32768)
    let n = GetModuleFileNameW(libclangHandle, buf, 32768)
    if n <= 0: return ""
    result = $buf
  else:
    let sym = symAddr(libclangHandle, "clang_createIndex")
    var info: DlInfo
    if sym == nil or dladdr(sym, addr info) == 0 or info.dli_fname == nil: return ""
    result = $info.dli_fname
  if not result.isAbsolute: return ""

proc clangResourceDir*(): string =
  ## The resource directory that belongs to the loaded libclang: the one directory under
  ## `lib/clang` beside it that has the builtin headers. "" when there is none, or more than
  ## one and no saying which (then libclang's own choice stands).
  let file = libclangFile()
  if file.len == 0: return ""
  # beside the name it was opened by, then beside the file that name is a link to
  var dirs = @[file.parentDir]
  try:
    let real = expandFilename(file).parentDir
    if real notin dirs: dirs.add real
  except CatchableError: discard
  for dir in dirs:
    var found: seq[string]
    for base in [dir / "clang", dir.parentDir / "lib" / "clang", dir.parentDir / "lib64" / "clang"]:
      if not dirExists(base): continue
      for kind, path in walkDir(base):
        if kind in {pcDir, pcLinkToDir} and fileExists(path / "include" / "stddef.h") and
           path notin found:
          found.add path
      if found.len > 0: break
    if found.len == 1: return found[0]
    if found.len > 1: return ""
  ""

# ---- Fortified library calls --------------------------------------------------------------
# A C library may spell its string and memory functions as macros over the compiler's checked
# builtins: with the headers of macOS, `memcpy(d, s, n)` is
# `__builtin___memcpy_chk(d, s, n, __builtin_object_size(d, 0))`. The checked builtin does what
# the function does and stops the program when the object is too small, so such a call is read
# as the call the source wrote: the function's own name, and its own arguments.

const fortifiedLast = ["memcpy", "memmove", "mempcpy", "memset", "memccpy", "strcpy", "stpcpy",
                       "strncpy", "stpncpy", "strcat", "strncat", "strlcpy", "strlcat"]
  ## checked builtins whose one added argument, the object's size, is the last

proc fortifiedPlain(name: string): string =
  ## The library function a checked builtin stands for (`__builtin___memcpy_chk` -> `memcpy`),
  ## or "" when the name is not one of the checked builtins read this way.
  const pre = "__builtin___"
  const post = "_chk"
  if name.len <= pre.len + post.len or not name.startsWith(pre) or not name.endsWith(post):
    return ""
  let plain = name[pre.len ..< name.len - post.len]
  if plain in fortifiedLast or
     plain in ["sprintf", "vsprintf", "snprintf", "vsnprintf", "fprintf", "vfprintf", "printf",
               "vprintf"]: plain
  else: ""

proc fortifiedAdded(plain: string, written: int): seq[int] =
  ## The positions, among the arguments of the checked builtin, that the function itself does
  ## not have: the object's size, and for the formatted-output functions a flag before it.
  case plain
  of "sprintf", "vsprintf": @[1, 2]
  of "snprintf", "vsnprintf": @[2, 3]
  of "fprintf", "vfprintf": @[1]
  of "printf", "vprintf": @[0]
  else: @[written - 1]

proc fortifiedCall*(c: CXCursor): seq[int] =
  ## For a call of a checked builtin: the argument positions the function itself does not
  ## have. Empty for every other cursor.
  if clang_getCursorKind(c) != 103: return @[]                   # a call expression
  let plain = fortifiedPlain($clang_getCursorSpelling(c))
  if plain.len == 0: return @[]
  let n = int(rawNumArguments(c))
  for i in fortifiedAdded(plain, n):
    if i >= 0 and i < n: result.add i

proc clang_Cursor_getNumArguments*(c: CXCursor): cint =
  let n = rawNumArguments(c)
  if n <= 0: return n
  cint(int(n) - fortifiedCall(c).len)

proc clang_Cursor_getArgument*(c: CXCursor, index: cuint): CXCursor =
  let added = fortifiedCall(c)
  if added.len == 0: return rawArgument(c, index)
  var at = -1
  for i in 0 ..< int(rawNumArguments(c)):
    if i in added: continue
    inc at
    if at == int(index): return rawArgument(c, cuint(i))
  rawArgument(c, cuint(rawNumArguments(c)))                      # past the end: the null cursor

proc firstChild(c: CXCursor): CXCursor =
  ## The first child of `c`: the operand of a parenthesis or of a unary operator, a call's callee.
  result = clang_getNullCursor()
  proc first(c, p: CXCursor, client: CXClientData): CXChildVisitResult {.cdecl.} =
    cast[ptr CXCursor](client)[] = c
    cvrBreak
  discard clang_visitChildren(c, first, addr result)

proc calledThroughParens(call: CXCursor): CXCursor =
  ## The function `(f)(x)`, `(*f)(x)` or `(&f)(x)` calls, which libclang does not name: the way to
  ## call a function that a macro of the same name would hide. Null when that is a variable.
  result = clang_getNullCursor()
  if clang_getCursorKind(call) != ckCallExpr: return
  var c = firstChild(call)
  while clang_getCursorKind(c) in [ckUnexposedExpr, ckParenExpr, ckUnaryOperator]: c = firstChild(c)
  if clang_getCursorKind(c) notin [ckDeclRefExpr, ckMemberRefExpr]: return
  let r = rawReferenced(c)
  if clang_getCursorKind(r) in [ckFunctionDecl, ckCXXMethod]: return r

proc clang_getCursorReferenced*(c: CXCursor): CXCursor =
  result = rawReferenced(c)
  if clang_Cursor_isNull(result) != 0: result = calledThroughParens(c)

proc spelling*(c: CXCursor): string =
  result = $clang_getCursorSpelling(c)
  if result.len == 0:
    let f = calledThroughParens(c)
    if clang_Cursor_isNull(f) == 0: result = $clang_getCursorSpelling(f)
  let plain = fortifiedPlain(result)
  if plain.len > 0: result = plain

import std/tables

var keyAlias*: Table[string, string]
  ## decl USR -> the USR it stands for: a C++ REFERENCE local bound to a variable
  ## (`char *&dataRef = data;`) IS that variable for its whole lifetime (never reseated), so
  ## every reference to it resolves to the referred variable's identity. Reset per parse.

var subjectFile*: string
  ## The file whose functions are being lowered, where that is not the main file: a header the
  ## main file includes and calls into. Reset per parse.

var packParams*: seq[CXCursor]
  ## The parameters one pack expands to in a template instance (`Args &&...args`). They are
  ## different objects that share one USR, so the ones after the first are listed here.

proc usr*(c: CXCursor): string =
  ## Unified Symbol Resolution: a stable, declaration-unique identifier. Unlike
  ## the spelling, it distinguishes shadowed / same-named decls in different
  ## scopes (it embeds the decl's location). Verified non-empty for locals on
  ## libclang-14. A checked builtin has the identity of the function it stands for.
  result = $clang_getCursorUSR(c)
  const pre = "c:@F@"
  if result.startsWith(pre & "__builtin___"):
    let plain = fortifiedPlain(result[pre.len .. ^1])
    if plain.len > 0: result = pre & plain
  for i, p in packParams:
    if clang_equalCursors(p, c) != 0: return result & "#" & $(i + 2)

proc referencedUsr*(c: CXCursor): string =
  ## USR of the declaration a reference (e.g. DeclRefExpr) resolves to — through a C++
  ## reference alias (keyAlias) to the variable it stands for.
  let u = usr(clang_getCursorReferenced(c))
  keyAlias.getOrDefault(u, u)

proc isArrayType*(c: CXCursor): bool =
  ## True if the cursor's type is an array (decays to a pointer into its own
  ## storage), so naming a local array as an rvalue yields a stack pointer.
  clang_getCursorType(c).kind in [tyConstantArray, tyIncompleteArray,
                                  tyVariableArray, tyDependentSizedArray]

proc isPointerType*(c: CXCursor): bool =
  ## True if the cursor's declared type is a raw pointer (`T *`). Used to seed an
  ## undeclared pointer parameter as an incoming-pointer origin (intake discipline).
  ## Arrays decay to pointers but are spatial, not ownership intake — excluded here.
  clang_getCursorType(c).kind == tyPointer

proc isIntegerType*(c: CXCursor): bool =
  ## True if the cursor's type is an integer (after resolving typedefs like size_t /
  ## uint32_t via the canonical type). CXTypeKind Bool..Int128 are 3..20; Enum is 106.
  ## Used by the SPATIAL axis to lower scalar-integer dataflow (index / size values) —
  ## pointers, floats and aggregates are excluded.
  let k = clang_getCanonicalType(clang_getCursorType(c)).kind
  (k >= 3 and k <= 20) or k == 106

proc isUnsignedInteger*(c: CXCursor): bool =
  ## True if the cursor's canonical type is an UNSIGNED integer (Bool .. UInt128 are
  ## CXTypeKind 3 .. 12; the signed kinds Char_S .. Int128 are 13 .. 20). Used by the
  ## INVARIANT init/establish check: an unsigned size operand is known `>= 0`, so a
  ## `field = 0` write establishes `field <= size` (`0 <= size`). A SIGNED size cannot
  ## be assumed non-negative, so the same write is NOT establishable (default-red).
  let k = clang_getCanonicalType(clang_getCursorType(c)).kind
  k >= 3 and k <= 12

proc fixedArraySize*(c: CXCursor): int =
  ## The element count of a fixed-size array (`T buf[N]` -> N), via the canonical type
  ## so a typedef'd array resolves. Returns -1 if `c` is not a constant-size array.
  ## The SPATIAL axis uses this to check a bound is APPROPRIATE — that it actually
  ## covers the buffer being accessed, not merely that some check is present.
  let t = clang_getCanonicalType(clang_getCursorType(c))
  if t.kind != tyConstantArray: return -1
  int(clang_getArraySize(t))

proc hasAutomaticStorage*(c: CXCursor): bool =
  ## True for ordinary stack locals; false for `static` / `extern` ones whose
  ## storage outlives the call (their address is safe to return).
  clang_Cursor_getStorageClass(c) notin [scStatic, scExtern]

proc isNull*(c: CXCursor): bool =
  clang_Cursor_isNull(c) != 0

proc constIntValue*(c: CXCursor): tuple[known: bool, value: int64] =
  ## Evaluate `c` as a compile-time integer constant (`1`, `5==5`, a `const`/
  ## `#define` flag, `sizeof`…). Returns known=false for any non-constant
  ## expression (a parameter, a runtime pointer test, a function call), so a
  ## genuine runtime branch is never folded away.
  let e = clang_Cursor_Evaluate(c)
  if e.isNil: return (false, 0'i64)
  defer: clang_EvalResult_dispose(e)
  if clang_EvalResult_getKind(e) == CXEval_Int:
    return (true, int64(clang_EvalResult_getAsLongLong(e)))
  (false, 0'i64)

proc lineOf*(loc: CXSourceLocation): int =
  var line, col, off: cuint
  clang_getFileLocation(loc, nil, addr line, addr col, addr off)
  int(line)

var workingDirectory*: string
  ## The `-working-directory` the translation unit being analysed was parsed with ("" when
  ## none). libclang 17 and later name a file reached through a relative include path
  ## relative to it, where libclang 14 named it absolutely.

proc fileName*(f: CXFile): string =
  ## The path of a file in the translation unit, the same with every libclang: a name libclang
  ## gives relative to the working directory it parsed with is resolved against that directory,
  ## not against koichiro's own.
  if f.isNil: return ""
  result = $clang_getFileName(f)
  if result.len > 0 and workingDirectory.len > 0 and not result.isAbsolute:
    result = workingDirectory / result

proc fileOf*(loc: CXSourceLocation): string =
  ## The file path a location belongs to (so cross-file contract binding doesn't
  ## confuse same line numbers in different files).
  var f: CXFile
  clang_getFileLocation(loc, addr f, nil, nil, nil)
  fileName(f)

proc startLine*(c: CXCursor): int =
  ## The first line of the cursor's extent. libclang-14 gives some expressions no valid extent
  ## at all (an assignment from `new struct S`); the cursor's own location stands in for it.
  result = lineOf(clang_getRangeStart(clang_getCursorExtent(c)))
  if result == 0: result = lineOf(clang_getCursorLocation(c))

proc endLine*(c: CXCursor): int =
  lineOf(clang_getRangeEnd(clang_getCursorExtent(c)))

proc offsetOf*(loc: CXSourceLocation): int =
  var line, col, off: cuint
  clang_getFileLocation(loc, nil, addr line, addr col, addr off)
  int(off)

proc inSubjectFile*(loc: CXSourceLocation): bool =
  ## Is `loc` in the file whose functions are being lowered?
  if subjectFile.len == 0: clang_Location_isFromMainFile(loc) != 0
  else: fileOf(loc) == subjectFile

proc startOffset*(c: CXCursor): int =
  offsetOf(clang_getRangeStart(clang_getCursorExtent(c)))

proc endOffset*(c: CXCursor): int =
  offsetOf(clang_getRangeEnd(clang_getCursorExtent(c)))
