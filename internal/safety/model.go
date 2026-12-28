package safety

import (
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// callEffects are found by following calls. externalEffects are what a program does to the world
// around it; a contract speaks of them only from effectVocabulary 2 on.
var (
	callEffects     = []string{"heap_allocate", "block", "wait", "recurse"}
	externalEffects = []string{"network", "process", "file_write", "output"}
)

// cPrefix begins the symbol of a C function.
const cPrefix = "c:@F@"

const (
	free    = cPrefix + "free"
	realloc = cPrefix + "realloc"
)

// heapPrimitives allocate, whatever a contract says.
var heapPrimitives = setOf(cPrefix+"malloc", cPrefix+"calloc", realloc, cPrefix+"aligned_alloc",
	cPrefix+"posix_memalign", cPrefix+"strdup", cPrefix+"strndup")

// modelled is what is known about a function of the C library.
type modelled struct {
	known bool
	does  []string
	may   []string
	open  string // why may is not settled
}

func names(list string) set { return setOf(strings.Fields(list)...) }

// Functions with the same effect wherever they are called.
var (
	networkFunctions = names(`
	socket connect bind listen accept accept4 send sendto sendmsg sendmmsg recv recvfrom recvmsg
	recvmmsg getaddrinfo getnameinfo gethostbyname gethostbyname2 gethostbyaddr gethostbyname_r
	gethostbyaddr_r res_query res_search`)
	processFunctions = names(`
	system popen fork vfork execl execlp execle execv execvp execve execvpe fexecve posix_spawn
	posix_spawnp`)
	fileFunctions = names(`
	creat creat64 unlink unlinkat remove rename renameat renameat2 mkdir mkdirat rmdir truncate
	truncate64 ftruncate ftruncate64 link linkat symlink symlinkat chmod fchmod fchmodat chown
	fchown lchown fchownat mknod mknodat mkfifo mkfifoat mkstemp mkstemp64 mkostemp mkdtemp
	tmpfile tmpfile64 utime utimes utimensat futimens`)
	outputFunctions = names(`
	printf vprintf puts putchar putchar_unlocked perror syslog vsyslog`)
	quietFunctions = names(`
	malloc calloc realloc free aligned_alloc posix_memalign strdup strndup memcpy memmove memset
	memcmp memchr strlen strnlen strcmp strncmp strcasecmp strncasecmp strcpy strncpy strcat
	strncat strchr strrchr strstr strspn strcspn strpbrk strtok strtok_r strerror snprintf
	vsnprintf sprintf vsprintf sscanf vsscanf strtol strtoul strtoll strtoull strtod strtof atoi
	atol atoll atof abs labs llabs isalpha isdigit isalnum isspace isupper islower isxdigit
	ispunct isprint iscntrl isgraph toupper tolower getenv time clock clock_gettime gettimeofday
	fclose close fflush feof ferror clearerr fileno fseek ftell rewind lseek stat fstat lstat
	access getchar scanf vscanf __acrt_iob_func`)
)

// Functions whose effect depends on an argument, with the position of that argument: the mode, the
// flags, or the stream or descriptor.
var (
	modeFunctions  = map[string]int{"fopen": 1, "fopen64": 1, "freopen": 1, "freopen64": 1}
	flagFunctions  = map[string]int{"open": 1, "open64": 1, "openat": 2, "openat64": 2}
	writeFunctions = map[string]int{"fwrite": 3, "fputs": 1, "fputc": 1, "putc": 1, "fprintf": 0, "vfprintf": 0, "write": 0, "pwrite": 0, "pwrite64": 0, "writev": 0, "dprintf": 0, "vdprintf": 0}
	readFunctions  = map[string]int{"fread": 3, "fgets": 2, "fgetc": 0, "getc": 0, "fscanf": 0, "getline": 2, "getdelim": 3, "read": 0, "pread": 0, "pread64": 0, "readv": 0}
	outputStreams  = names("stdout stderr __stdoutp __stderrp")
	inputStreams   = names("stdin __stdinp")
)

// modelOf returns what a call of symbol with the given constant arguments does.
func modelOf(symbol string, constants []ir.ConstantArgument) modelled {
	name, ok := strings.CutPrefix(symbol, cPrefix)
	if !ok {
		return modelled{}
	}
	at := func(position int) ir.ConstantArgument {
		for _, c := range constants {
			if c.Position == position {
				return c
			}
		}
		return ir.ConstantArgument{}
	}
	const noStream = "what the stream or descriptor leads to is not settled at the call"
	does := func(effects ...string) modelled { return modelled{known: true, does: effects} }
	switch {
	case networkFunctions[name]:
		return does("network")
	case processFunctions[name]:
		return modelled{known: true, does: []string{"process"},
			may:  []string{"network", "file_write", "output"},
			open: "what the program it starts does is not in view"}
	case fileFunctions[name]:
		return does("file_write")
	case outputFunctions[name]:
		return does("output")
	case quietFunctions[name]:
		return does()
	}
	mayWrite := func(open string) modelled {
		return modelled{known: true, may: []string{"file_write"}, open: open}
	}
	if position, ok := modeFunctions[name]; ok {
		mode := at(position).String
		switch {
		case mode == nil:
			return mayWrite("the mode is not a constant string")
		case *mode == "" || !strings.Contains("rwa", (*mode)[:1]):
			return mayWrite("the mode \"" + *mode + "\" is not one of the C library's")
		case (*mode)[0] != 'r' || strings.Contains(*mode, "+"):
			return does("file_write")
		}
		return does()
	}
	if position, ok := flagFunctions[name]; ok {
		flags := at(position).Integer
		switch {
		case flags == nil || *flags < 0:
			return mayWrite("the flags are not a constant")
		case *flags&3 != 0:
			return does("file_write")
		case *flags&0x740 != 0:
			return mayWrite("the flags may create or empty the file")
		}
		return does()
	}
	if position, ok := writeFunctions[name]; ok {
		to := at(position)
		if outputStreams[to.Variable] || to.Integer != nil && (*to.Integer == 1 || *to.Integer == 2) {
			return does("output")
		}
		return modelled{known: true, may: []string{"file_write", "output", "network"}, open: noStream}
	}
	if position, ok := readFunctions[name]; ok {
		from := at(position)
		if inputStreams[from.Variable] || from.Integer != nil && *from.Integer == 0 {
			return does()
		}
		return modelled{known: true, may: []string{"network"}, open: noStream}
	}
	return modelled{}
}

// KnownFunction reports whether the effects of name, a function of the C library, are known.
func KnownFunction(name string) bool { return modelOf(cPrefix+name, nil).known }

// Deciding says which of the constant arguments of a call decides what the call does.
type Deciding uint8

const (
	NotDeciding    Deciding = iota
	DecidingMode            // the mode of fopen
	DecidingFlags           // the flags of open
	DecidingStream          // a standard stream, or its descriptor
)

// DecidingArgument says what modelOf reads of the argument at position in a call of symbol.
func DecidingArgument(symbol string, position int) Deciding {
	name, ok := strings.CutPrefix(symbol, cPrefix)
	if !ok {
		return NotDeciding
	}
	for _, by := range []struct {
		functions map[string]int
		is        Deciding
	}{{modeFunctions, DecidingMode}, {flagFunctions, DecidingFlags}, {writeFunctions, DecidingStream}, {readFunctions, DecidingStream}} {
		if at, ok := by.functions[name]; ok && at == position {
			return by.is
		}
	}
	return NotDeciding
}

// StandardStream reports whether name is one of the standard streams of the C library.
func StandardStream(name string) bool { return outputStreams[name] || inputStreams[name] }

// constantKey tells calls with different constant arguments apart.
func constantKey(c ir.ConstantArgument) string {
	key := "\x1f" + strconv.Itoa(c.Position)
	switch {
	case c.String != nil:
		return key + "s" + *c.String
	case c.Integer != nil:
		return key + "i" + decimal(*c.Integer)
	}
	return key + "v" + c.Variable
}
