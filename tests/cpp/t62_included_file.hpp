#pragma once
#include <cstdlib>
// @koichiro file
// @mem included { free: free }

// @borrows(q)
inline void releases_twice(const char *q) noexcept {
  char *p = (char *)malloc(1);
  free(p);
  free(p);
}
// @borrows(q)
inline void vouched(const char *q) noexcept {
  char *p = (char *)malloc(1);
  free(p);
  free(p);   // @unsafe line 16, on which the file that includes this one releases twice too
}
// @borrows(q)
inline void clean(const char *q) noexcept {
  char *p = (char *)malloc(1);
  free(p);
}
