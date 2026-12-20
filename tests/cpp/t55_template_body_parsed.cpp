//ARGS -fdelayed-template-parsing
#include <cstdlib>
// A TEMPLATE'S BODY IS CHECKED WHATEVER THE BUILD OPTIONS. For Windows targets clang leaves the
// body of a template that nothing uses out of the tree; koichiro asks for it all the same.

// @frees(p)
void release(void *p);

template <typename T> void twice(T value) {
  /* @mem t::buf { free: release, owner: p } */
  char *p = (char *)malloc(sizeof value);
  release(p);
  release(p);   //EXPECT DOUBLE_FREE
}

// which function a call on a value of the template's own type reaches is not settled here
template <typename T> void dependent(int n) {
  T *p = (T *)malloc(n);
  release(p);   //EXPECT UNCONTRACTED_ESCAPE
}

template <typename T> struct Box {
  void drop(int n) {
    T *p = (T *)malloc(n);   //EXPECT LEAK
  }
};
