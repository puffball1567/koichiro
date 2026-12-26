#include <stdlib.h>
// A FUNCTION WHOSE NAME A MACRO MAKES is a function of this file like any other, and so is one that a
// macro makes as a whole. Both used to be left out, and the file was reported as clean.
// @koichiro file
// @mem m { free: free }

#define LIB(name) lib_##name
#define OTHER lib_other
#define NOTHING

void LIB(twice)(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
  free(p); //EXPECT DOUBLE_FREE
}

void LIB(once)(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
}

void OTHER(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
  free(p); //EXPECT DOUBLE_FREE
}

NOTHING void plain(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
  free(p); //EXPECT DOUBLE_FREE
}

// @frees(p)
void LIB(release)(int *p) { free(p); }

void uses_it(void) {
  int *p = malloc(4); // @owns(m)
  lib_release(p);
  if (p) *p = 1; //EXPECT USE_AFTER_FREE
}

#define DEFINE_BAD(name) void name(int *p) { free(p); free(p); }
#define DEFINE_GOOD(name) int name(int a) { return a + 1; }
// @frees(p)
DEFINE_BAD(whole_bad) //EXPECT DOUBLE_FREE
DEFINE_GOOD(whole_good)
