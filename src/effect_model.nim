## What the functions of the C library do outside the program: network traffic, other processes,
## files, output. Used by the configured checks (`--safety`) where a call reaches a function
## without a body among the sources. A function that is not here is not assumed to do nothing:
## it needs a contract.

import std/[strutils, sets]

const
  callEffects* = ["heap_allocate", "block", "wait", "recurse"]
  externalEffects* = ["network", "process", "file_write", "output"]
    ## the effects a contracts document speaks about from `effectVocabulary` 2 on

type
  Modelled* = object
    known*: bool               ## the function is in the model
    does*: seq[string]         ## external effects a call has
    may*: seq[string]          ## ... and those the arguments leave open
    open*: string              ## what would settle them
  ArgConstant* = tuple[pos: int, kind: char, value: string]
    ## an argument that is a constant: 's' a string, 'i' an integer, 'v' a global variable by name

const
  usrPrefix = "c:@F@"
  networkFns = ["socket", "connect", "bind", "listen", "accept", "accept4", "send", "sendto",
    "sendmsg", "sendmmsg", "recv", "recvfrom", "recvmsg", "recvmmsg", "getaddrinfo",
    "getnameinfo", "gethostbyname", "gethostbyname2", "gethostbyaddr", "gethostbyname_r",
    "gethostbyaddr_r", "res_query", "res_search"]
  processFns = ["system", "popen", "fork", "vfork", "execl", "execlp", "execle", "execv",
    "execvp", "execve", "execvpe", "fexecve", "posix_spawn", "posix_spawnp"]
  fileFns = ["creat", "creat64", "unlink", "unlinkat", "remove", "rename", "renameat",
    "renameat2", "mkdir", "mkdirat", "rmdir", "truncate", "truncate64", "ftruncate",
    "ftruncate64", "link", "linkat", "symlink", "symlinkat", "chmod", "fchmod", "fchmodat",
    "chown", "fchown", "lchown", "fchownat", "mknod", "mknodat", "mkfifo", "mkfifoat",
    "mkstemp", "mkstemp64", "mkostemp", "mkdtemp", "tmpfile", "tmpfile64", "utime", "utimes",
    "utimensat", "futimens"]
  outputFns = ["printf", "vprintf", "puts", "putchar", "putchar_unlocked", "perror", "syslog",
    "vsyslog"]
  # none of the four
  quietFns = ["malloc", "calloc", "realloc", "free", "aligned_alloc", "posix_memalign", "strdup",
    "strndup", "memcpy", "memmove", "memset", "memcmp", "memchr", "strlen", "strnlen", "strcmp",
    "strncmp", "strcasecmp", "strncasecmp", "strcpy", "strncpy", "strcat", "strncat", "strchr",
    "strrchr", "strstr", "strspn", "strcspn", "strpbrk", "strtok", "strtok_r", "strerror",
    "snprintf", "vsnprintf", "sprintf", "vsprintf", "sscanf", "vsscanf", "strtol", "strtoul",
    "strtoll", "strtoull", "strtod", "strtof", "atoi", "atol", "atoll", "atof", "abs", "labs",
    "llabs", "isalpha", "isdigit", "isalnum", "isspace", "isupper", "islower", "isxdigit",
    "ispunct", "isprint", "iscntrl", "isgraph", "toupper", "tolower", "getenv", "time", "clock",
    "clock_gettime", "gettimeofday", "fclose", "close", "fflush", "feof", "ferror", "clearerr",
    "fileno", "fseek", "ftell", "rewind", "lseek", "stat", "fstat", "lstat", "access", "getchar",
    "scanf", "vscanf", "__acrt_iob_func"]
  # opens a file: what it may do with it is in the mode or the flags
  modeFns = [("fopen", 1), ("fopen64", 1), ("freopen", 1), ("freopen64", 1)]
  flagFns = [("open", 1), ("open64", 1), ("openat", 2), ("openat64", 2)]
  # writes to, or reads from, whatever the stream or descriptor at that position is
  writeFns = [("fwrite", 3), ("fputs", 1), ("fputc", 1), ("putc", 1), ("fprintf", 0),
    ("vfprintf", 0), ("write", 0), ("pwrite", 0), ("pwrite64", 0), ("writev", 0),
    ("dprintf", 0), ("vdprintf", 0)]
  readFns = [("fread", 3), ("fgets", 2), ("fgetc", 0), ("getc", 0), ("fscanf", 0),
    ("getline", 2), ("getdelim", 3), ("read", 0), ("pread", 0), ("pread64", 0), ("readv", 0)]
  outputStreams = ["stdout", "stderr", "__stdoutp", "__stderrp"]
  inputStreams = ["stdin", "__stdinp"]

proc named(table: openArray[(string, int)], name: string): int =
  for (n, pos) in table:
    if n == name: return pos
  -1

const argumentDependent = block:
  var s = initHashSet[string]()
  for t in @modeFns & @flagFns & @writeFns & @readFns: s.incl t[0]
  s

proc dependsOnArguments*(symbol: string): bool =
  ## Do the constant arguments of a call to this function say what it does?
  symbol.startsWith(usrPrefix) and symbol[usrPrefix.len .. ^1] in argumentDependent

proc modelOf*(symbol: string, constants: seq[ArgConstant]): Modelled =
  if not symbol.startsWith(usrPrefix): return
  let name = symbol[usrPrefix.len .. ^1]
  proc at(pos: int): ArgConstant =
    for c in constants:
      if c.pos == pos: return c
    (-1, '-', "")
  result.known = true
  if name in networkFns: result.does = @["network"]
  elif name in processFns:
    result.does = @["process"]
    result.may = @["network", "file_write", "output"]
    result.open = "what the program it starts does is not in view"
  elif name in fileFns: result.does = @["file_write"]
  elif name in outputFns: result.does = @["output"]
  elif name in quietFns: discard
  elif named(modeFns, name) >= 0:
    let mode = at(named(modeFns, name))
    if mode.kind != 's':
      result.may = @["file_write"]
      result.open = "the mode is not a constant string"
    elif mode.value.len == 0 or mode.value[0] notin {'r', 'w', 'a'}:
      result.may = @["file_write"]
      result.open = "the mode \"" & mode.value & "\" is not one of the C library's"
    elif mode.value[0] != 'r' or '+' in mode.value: result.does = @["file_write"]
  elif named(flagFns, name) >= 0:
    # The access mode is in the two lowest bits everywhere. The flags that create or empty a file
    # differ between systems; any bit that is one of them somewhere leaves the question open.
    let flags = at(named(flagFns, name))
    var value = -1
    if flags.kind == 'i':
      try: value = parseInt(flags.value)
      except ValueError: discard
    if value < 0:
      result.may = @["file_write"]
      result.open = "the flags are not a constant"
    elif (value and 3) != 0: result.does = @["file_write"]
    elif (value and 0x740) != 0:
      result.may = @["file_write"]
      result.open = "the flags may create or empty the file"
  elif named(writeFns, name) >= 0:
    let to = at(named(writeFns, name))
    if (to.kind == 'v' and to.value in outputStreams) or
       (to.kind == 'i' and to.value in ["1", "2"]): result.does = @["output"]
    else:
      result.may = @["file_write", "output", "network"]
      result.open = "what the stream or descriptor leads to is not settled at the call"
  elif named(readFns, name) >= 0:
    let source = at(named(readFns, name))
    if not ((source.kind == 'v' and source.value in inputStreams) or
            (source.kind == 'i' and source.value == "0")):
      result.may = @["network"]
      result.open = "what the stream or descriptor leads to is not settled at the call"
  else: result.known = false
