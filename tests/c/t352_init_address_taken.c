// @initcheck file
#include <string.h>
// DEFINITE ASSIGNMENT AND `&v`. Taking a variable's address assigns nothing. From there a call,
// which may write through the pointer, or a store through a pointer counts as assigning it; a read
// before either still reads an uninitialised variable. `sizeof v` reads nothing.
void get(int *out);
int only_address(void) {
  int x;
  int *p = &x;
  int y = x;   //EXPECT USE_OF_UNINITIALIZED
  return p != 0 && y;
}
int read_before_call(void) {
  int x;
  int *p = &x;
  int y = x;   //EXPECT USE_OF_UNINITIALIZED
  get(p);
  return x + y;
}
int out_parameter(void) {
  int x;
  get(&x);
  return x;
}
int through_the_pointer(void) {
  int x;
  int *p = &x;
  *p = 1;
  return x;
}
int cleared(void) {
  int x;
  memset(&x, 0, sizeof x);
  return x;
}
