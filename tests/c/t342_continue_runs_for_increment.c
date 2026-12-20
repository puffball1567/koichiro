// @koichiro
// A `continue` in a `for` loop runs the increment before the next iteration, so what the
// increment does applies on that path as well as on the path that reaches the end of the body.
#include <stdlib.h>

/* @mem app::buf { alloc: malloc, free: free } */

int more(void);

// Released before `continue`, then again by the increment.
void released_twice(void) {
  char *p;
  for (;; free(p)) {   //EXPECT DOUBLE_FREE
    p = malloc(8);
    if (!p) return;
    if (more()) {
      free(p);
      continue;
    }
    if (!more()) { free(p); return; }
  }
}

// The increment is the only release on both paths: once each.
void released_once(void) {
  char *p;
  for (;; free(p)) {
    p = malloc(8);
    if (!p) return;
    if (more()) continue;
    if (!more()) { free(p); return; }
  }
}

// The end of the body releases and so does the increment: reported once, not once per path.
void end_of_body_released_twice(int n) {
  char *p;
  for (int i = 0; i < n; free(p), i++) {   //EXPECT DOUBLE_FREE
    p = malloc(8);
    if (!p) return;
    if (more()) continue;
    free(p);
  }
}
