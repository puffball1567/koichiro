#include <stdlib.h>
// `(f)(x)` CALLS f: it is how a function is called that a macro of the same name would hide.
// @koichiro file
// @mem m { free: free }

// @frees(p)
void take(char *p);
// @borrows(p)
void look(char *p);
void silent(char *p);
// @owns
char *make(void);
_Noreturn void stop(void);

void released_twice(void) {
  char *p = malloc(1);
  (free)(p);
  (free)(p);                                            //EXPECT DOUBLE_FREE
}
void allocated(void) { char *p = (malloc)(1); look(p); } //EXPECT LEAK
void declared_owned(void) { char *p = (make)(); look(p); } //EXPECT LEAK
void dropped(void) { (make)(); }                        //EXPECT LEAK
void declared_released(void) {
  char *p = malloc(1);
  (take)(p);
  free(p);                                              //EXPECT DOUBLE_FREE
}
void undeclared(void) { char *p = malloc(1); (silent)(p); } //EXPECT UNCONTRACTED_ESCAPE
void only_lent(void) { char *p = malloc(1); (look)(p); ((free))(p); }
void with_an_operator(void) {
  char *p = malloc(1);
  char *q = malloc(1);
  (*free)(p);
  (&free)(q);
}
void ends_the_program(int c) {
  char *p = malloc(1);
  if (c) goto fail;
  free(p);
  return;
  // @goto_noreturn
fail:
  (stop)();
}
