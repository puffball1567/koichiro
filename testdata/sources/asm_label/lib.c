#include <stdlib.h>
// @koichiro file
// @frees(p)
void lib_release(int *p) { free(p); }

// @frees(p)
void lib_drop(int *p) { free(p); }
