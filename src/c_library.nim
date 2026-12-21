## What the ownership check knows of the C library without a declaration: which functions
## allocate, and which only use the pointers they are given.

import std/sets

const allocators* = ["malloc", "calloc", "realloc", "aligned_alloc", "strdup", "wcsdup", "strndup"]

const knownBorrowFns* = [
  ## libc functions that take a pointer but never take ownership of it (read /
  ## write / format only — they borrow). Passing an owned pointer to one of these
  ## is a use, not an escape. This is the seed of a builtin contract table: every
  ## other uncontracted callee is treated as an escape boundary (default-red), so
  ## user functions must declare @frees / @borrows / @moves (or the call is
  ## @unsafe). Extend this list as more libc contracts are catalogued.
  "printf", "fprintf", "sprintf", "snprintf", "vprintf", "vfprintf", "vsprintf",
  "vsnprintf", "scanf", "fscanf", "sscanf", "puts", "fputs", "fputc", "putc",
  "fwrite", "fread", "perror", "putchar",
  "strlen", "strnlen", "strcmp", "strncmp", "strcasecmp", "strncasecmp",
  "strcpy", "strncpy", "strcat", "strncat", "strchr", "strrchr", "strstr",
  "strspn", "strcspn", "strpbrk", "strtok", "strtol", "strtoul", "strtoll",
  "strtoull", "strtod", "strtof", "atoi", "atol", "atoll", "atof",
  "memcpy", "memmove", "memset", "memcmp", "memchr",
  # the wide-character mirrors (wchar.h): read / write / format only, like their char forms
  "wcslen", "wcsnlen", "wcscmp", "wcsncmp", "wcscasecmp", "wcsncasecmp",
  "wcscpy", "wcsncpy", "wcscat", "wcsncat", "wcschr", "wcsrchr", "wcsstr",
  "wcsspn", "wcscspn", "wcspbrk", "wcstok", "wcstol", "wcstoul", "wcstoll", "wcstoull",
  "wcstod", "wcstof", "wmemcpy", "wmemmove", "wmemset", "wmemcmp", "wmemchr",
  "wprintf", "fwprintf", "swprintf", "vwprintf", "vfwprintf", "vswprintf",
  "wscanf", "fwscanf", "swscanf", "fputws", "fputwc", "putwc", "putwchar", "fgetws",
].toHashSet
