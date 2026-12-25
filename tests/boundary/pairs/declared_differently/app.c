// What this file declares about two functions is not what lib.c declares where it defines them.
// @koichiro file
// @mem m { free: free }
#include <stdlib.h>
// @borrows(p)
void done(char *p);
// @frees(p)
void look(char *p);
// @moves(q)
void same(char *q);
void twice(void) { char *p = malloc(1); done(p); free(p); }
void never(void) { char *p = malloc(1); look(p); }
void agreed(void) { char *p = malloc(1); same(p); }
