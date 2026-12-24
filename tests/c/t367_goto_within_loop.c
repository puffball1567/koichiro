#include <stdlib.h>
// A FORWARD `goto` TO A LABEL OF AN ENCLOSING BLOCK only leaves blocks, wherever that block is:
// to the end of an outer loop's body it is the `continue` of that loop.
// @koichiro file
// @mem m { free: free }

void next_of_the_outer(int n) {
  for (int i = 0; i < n; i++) {
    char *x = malloc(4);                                //EXPECT LEAK
    while (x) {
      if (n > 2) goto next;
      break;
    }
    free(x);
  next:;
  }
}
void released_before(int n) {
  for (int i = 0; i < n; i++) {
    char *x = malloc(4);
    while (x) {
      if (n > 2) { free(x); goto next; }
      break;
    }
    free(x);
  next:;
  }
}
void released_after_too(int n) {
  for (int i = 0; i < n; i++) {
    char *x = malloc(4);
    if (n > 2) { free(x); goto done; }
  done:
    free(x);                                            //EXPECT DOUBLE_FREE
  }
}
void within_a_branch(int c, int d) {
  if (c) {
    char *x = malloc(4);
    if (d) goto clean;
    free(x);
    return;
  clean:
    free(x);
  }
}
void carried_into_the_next(int n) {
  char *x = malloc(4);
  for (int i = 0; i < n; i++) {
    if (i > 2) { free(x); goto next; }                  //EXPECT DOUBLE_FREE
    n--;
  next:;
  }
  free(x);                                              //EXPECT DOUBLE_FREE
}
void into_a_block(int c) {
  char *x = malloc(4);                                  //EXPECT LEAK
  if (c) goto inside;                                   //EXPECT UNSTRUCTURED_GOTO
  if (c == 0) {
    c = 1;
  inside:
    free(x);
  }
}
void back(int n) {
  for (;;) {
  again:
    if (n++ < 3) {
      if (n == 2) break;
      goto again;                                       //EXPECT UNSTRUCTURED_GOTO
    }
  }
}
