// @koichiro file
// @mem m { free: free }
#include <stdlib.h>
struct Box { char *data; };
// @owns
char *box_new(void) { char *p = malloc(8); return p; }
// @frees(p)
void box_free(char *p) { free(p); }
// @moves(p)
void box_keep(struct Box *b, char *p) { b->data = p; }
// @borrows(p)
int box_len(const char *p) { return p != 0; }
