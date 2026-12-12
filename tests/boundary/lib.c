// @koichiro file
// The C side of a boundary: what each function does with its argument is declared here and
// checked against its body.
#include <stdlib.h>

// @allocator lib::heap { alloc: malloc, free: free }

// @frees(p)
void lib_release(char *p) { free(p); }

// @borrows(p)
int lib_peek(const char *p) { return p[0]; }

// @owns
char *lib_make(int n) { return malloc(n); }

// @borrows(p)
const char *lib_view(const char *p) { return p; }
