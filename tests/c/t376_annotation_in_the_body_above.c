#include <stdlib.h>
// AN ANNOTATION IN A BODY BELONGS TO THAT FUNCTION. The next function starts a few lines below it and
// must not take it for its own.
// @koichiro file
// @mem m { free: free }

void short_one(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
}
// @frees(p)
void release(int *p) { free(p); }

void calls_it(void) {
  int *p = malloc(4); // @owns(m)
  release(p);
}

void short_two(void) {
  int *p = malloc(4); // @borrows(q)
  free(p);
}
void sink(int *q);
void hands_it_on(void) {
  int *p = malloc(4); // @owns(m)
  sink(p); //EXPECT UNCONTRACTED_ESCAPE
  free(p);
}

// @owns
int *declared(void);
void short_three(void) { int *p = declared(); free(p); } // @owns(m)
void leaks(void) {
  int *p = declared(); //EXPECT LEAK
}
