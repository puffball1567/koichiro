// AN INCLUDED FILE UNDER `@koichiro` is checked with the functions that call into it, under its
// own annotations. An annotation about the line it stands on acts on that file's line only.
//COV functions=4 red=1 green=3 verified=1
#include "t62_included_file.hpp"
// @koichiro file
// @mem own { free: free }



void its_own_double_free() {
  char *p = (char *)malloc(1);
  free(p);
  free(p);                                  //EXPECT DOUBLE_FREE
}
void calls_the_clean_one() { char *p = (char *)malloc(1); clean(p); free(p); }
void calls_the_vouched_one() { char *p = (char *)malloc(1); vouched(p); free(p); }
void calls_the_broken_one() { char *p = (char *)malloc(1); releases_twice(p); free(p); }
