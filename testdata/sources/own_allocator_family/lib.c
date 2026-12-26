// @allocator pool { alloc: pool_get, free: pool_put }
#include <stdlib.h>
char *pool_get(void) { return malloc(8); }
// @frees(p)
void pool_put(char *p) { free(p); }
