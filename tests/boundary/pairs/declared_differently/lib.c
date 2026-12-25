// @koichiro file
#include <stdlib.h>
// @frees(p)
void done(char *p) { free(p); }
// @borrows(p)
void look(char *p) { *p = 1; }
// @frees(p)
void same(char *p) { free(p); }
