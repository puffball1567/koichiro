package engine

// libraryAllocators are the functions of the C library whose result has to be released.
var libraryAllocators = setOf("malloc", "calloc", "realloc", "aligned_alloc", "strdup", "wcsdup", "strndup")

// libraryBorrows are the functions of the C library that only read, write or format through their
// arguments.
var libraryBorrows = setOf(
	"printf", "fprintf", "sprintf", "snprintf", "vprintf", "vfprintf", "vsprintf", "vsnprintf",
	"scanf", "fscanf", "sscanf", "puts", "fputs", "fputc", "putc", "fwrite", "fread", "perror",
	"putchar", "strlen", "strnlen", "strcmp", "strncmp", "strcasecmp", "strncasecmp", "strcpy",
	"strncpy", "strcat", "strncat", "strchr", "strrchr", "strstr", "strspn", "strcspn", "strpbrk",
	"strtok", "strtol", "strtoul", "strtoll", "strtoull", "strtod", "strtof", "atoi", "atol",
	"atoll", "atof", "memcpy", "memmove", "memset", "memcmp", "memchr", "wcslen", "wcsnlen",
	"wcscmp", "wcsncmp", "wcscasecmp", "wcsncasecmp", "wcscpy", "wcsncpy", "wcscat", "wcsncat",
	"wcschr", "wcsrchr", "wcsstr", "wcsspn", "wcscspn", "wcspbrk", "wcstok", "wcstol", "wcstoul",
	"wcstoll", "wcstoull", "wcstod", "wcstof", "wmemcpy", "wmemmove", "wmemset", "wmemcmp",
	"wmemchr", "wprintf", "fwprintf", "swprintf", "vwprintf", "vfwprintf", "vswprintf", "wscanf",
	"fwscanf", "swscanf", "fputws", "fputwc", "putwc", "putwchar", "fgetws",
)

// LibraryFunction reports whether the checks know name as a function of the C library.
func LibraryFunction(name string) bool {
	return libraryAllocators[name] || libraryBorrows[name] || name == "free"
}
