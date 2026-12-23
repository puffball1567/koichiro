// FUNCTIONS OF ONE NAME are told apart: the verdict of a caller rests on the one it calls, and
// neither a clean namesake nor a broken one stands for it.
//COV green=4 red=2 verified=3 flow=uses_clean/true/-
// @koichiro file
// @mem m { free: free }
#include <cstdlib>
struct Clean {
  // @frees(p)
  static void drop(char *p) noexcept { free(p); }
};
struct Broken {
  // @frees(p)
  static void drop(char *p) noexcept { free(p); free(p); }        //EXPECT DOUBLE_FREE
};
// @frees(p)
void done(char *p, int) noexcept { free(p); }
// @frees(p)
void done(char *p, long) noexcept { free(p); free(p); }           //EXPECT DOUBLE_FREE

void uses_clean() noexcept { char *p = (char *)malloc(1); Clean::drop(p); }
void uses_broken() noexcept { char *p = (char *)malloc(1); Broken::drop(p); }
