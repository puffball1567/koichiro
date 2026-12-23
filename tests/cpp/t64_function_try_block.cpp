// A FUNCTION WHOSE BODY IS A TRY BLOCK has a body like any other.
// @koichiro file
// @mem m { free: free }
#include <cstdlib>
void twice() try {
  char *p = (char *)malloc(3);
  free(p);
  free(p);                                  //EXPECT DOUBLE_FREE
} catch (...) {}
struct Built { int x;
  Built() try : x(1) {
    char *p = (char *)malloc(3);
    free(p);
    free(p);                                //EXPECT DOUBLE_FREE
  } catch (...) {} };
void once() try {
  char *p = (char *)malloc(3);
  free(p);
} catch (...) {}
