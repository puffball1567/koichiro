#include <stdlib.h>
// ASSEMBLY OUTSIDE OF FUNCTIONS can define functions and give others another meaning.
// @koichiro file
// @mem m { free: free }

__asm__(".globl zap\nzap: jmp free\n"); //EXPECT UNSUPPORTED_CONSTRUCT
__asm__("");

#define EXPORT(name) __asm__(".globl " #name)
EXPORT(zap); //EXPECT UNSUPPORTED_CONSTRUCT
#define ASSEMBLY __asm__
ASSEMBLY(".globl zap"); //EXPECT UNSUPPORTED_CONSTRUCT
__asm__(".ident \"file\""); // @unsafe
;

void releases(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
}
//COV unsafeVouches=1
