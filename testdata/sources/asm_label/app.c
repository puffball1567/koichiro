#include <stdlib.h>
// The functions of lib.c under other names.
#define TEXT_OF(x) #x
#define TEXT(x) TEXT_OF(x)
#define NAMED(symbol) __asm__(TEXT(__USER_LABEL_PREFIX__) symbol)
// @koichiro file
// @mem m { free: free }
void done(int *p) NAMED("lib_release");
// @borrows(p)
void look(int *p) NAMED("lib_drop");

void released(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  done(p);
  *p = 1;
}
