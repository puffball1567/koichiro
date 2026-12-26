#include <stdlib.h>
// WHERE ONLY SOME FUNCTIONS ARE CHECKED, assembly outside of functions is reported if it names
// something that they use.
// @mem m { free: free }

__asm__(".globl zap\nzap: jmp release_all\n"); //EXPECT UNSUPPORTED_CONSTRUCT
__asm__(".globl other\nother: ret\n");
#define EXPORT(name) __asm__(".globl " #name)
EXPORT(other); //EXPECT UNSUPPORTED_CONSTRUCT

void zap(void);
void other(void);

// @koichiro
void checked(void) {
  int *p = malloc(4); // @owns(m)
  zap();
  free(p);
}

void not_checked(void) { other(); }
