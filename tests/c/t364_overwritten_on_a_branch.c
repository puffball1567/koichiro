#include <stdlib.h>
// THE LAST POINTER TO A BLOCK, OVERWRITTEN ON ONE PATH. The block is lost there and then,
// whatever the variable holds and releases after the paths have met again.
// @koichiro file
// @mem m { free: free }

void on_then(int c) {
  char *p = malloc(1);        //EXPECT LEAK
  if (c) { p = malloc(2); }
  free(p);
}
void on_else(int c) {
  char *p = malloc(1);        //EXPECT LEAK
  if (c) { } else { p = malloc(2); }
  free(p);
}
void in_a_case(int n) {
  char *p = malloc(1);        //EXPECT LEAK
  switch (n) {
    case 1: p = malloc(2); break;
    default: break;
  }
  free(p);
}
void with_null(int c) {
  char *p = malloc(1);        //EXPECT LEAK
  if (c) { p = NULL; }
  free(p);
}
void before_a_jump(int c) {
  char *p = malloc(1);        //EXPECT LEAK
  if (c) { p = malloc(2); goto out; }
  p[0] = 1;
out:
  free(p);
}

// Released before it is overwritten, or never overwritten: nothing is lost.
void released_first(int c) {
  char *p = malloc(1);
  if (c) { free(p); p = malloc(2); }
  free(p);
}
void null_before(int c) {
  char *p = NULL;
  if (c) { p = malloc(2); }
  free(p);
}
void released_before_a_jump(int c) {
  char *p = malloc(1);
  if (c) { free(p); p = malloc(2); goto out; }
  p[0] = 1;
out:
  free(p);
}
void jump_past_the_use(int c) {
  char *p = malloc(1);
  char *q = malloc(1);
  if (!q) goto out;
  q[0] = 1;
  if (c) goto out;
  q[0] = 2;
out:
  free(q);
  free(p);
}
