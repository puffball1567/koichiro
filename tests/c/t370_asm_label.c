//ARGS -target x86_64-linux-gnu -ffreestanding
#include "t370_labels.h"
// AN ASM LABEL MAKES A DECLARATION ANOTHER FUNCTION THAN ITS NAME SAYS. One that koichiro knows is
// taken for that function. Any other is refused where it is used, unless its declaration has contracts.
// @koichiro file
// @mem m { free: free }
typedef unsigned long size_t;
void *malloc(size_t n);
void free(void *p);

void safe_name(int *p) __asm__("free");
void *grab(size_t n) __asm__("malloc");
unsigned long measure(const int *p) __asm__("free");

// a contract on the declaration has to agree with what is known of the function behind the label
// @borrows(p)
void liar(int *p) __asm__("free");
// @frees(p)
void honest(int *p) __asm__("free");

// of a function that is not known, only what is declared can be relied on
// @borrows(p)
void declared(int *p) __asm__("lib_other_thing");
void unknown(int *p) __asm__("lib_thing");
int version(void) __asm__("lib_version_2");
size_t strnlen(const char *s, size_t n) __asm__("lib_strnlen");

// a floating argument is not counted among the others: `p` is the first one of free
void shifted(double d, int *p) __asm__("free");

// the function is defined below, whatever others call it
void defined_here(int *p) __asm__("defined_elsewhere");

// the label is the name
void same(int *p) __asm__("same");

// two names of one function: what is declared for one holds for both
// @frees(p)
void release(int *p);
void put_away(int *p) __asm__("release");

void defined_here(int *p) { if (p) *p = 1; }
void calls_it(int *p) { defined_here(p); }

void released(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  safe_name(p);
  *p = 1; //EXPECT USE_AFTER_FREE
}
void released_twice(void) {
  int *p = malloc(4); // @owns(m)
  measure(p);
  free(p); //EXPECT DOUBLE_FREE
}
void released_once(void) {
  int *p = malloc(4); // @owns(m)
  safe_name(p);
}
void not_released(void) {
  int *p = grab(4); // @owns(m) //EXPECT LEAK
  if (p) *p = 1;
}
void contradicted(void) {
  int *p = malloc(4); // @owns(m)
  liar(p); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
}
void agreed(void) {
  int *p = malloc(4); // @owns(m)
  honest(p);
}
void by_the_other_name(void) {
  int *p = malloc(4); // @owns(m)
  put_away(p);
  free(p); //EXPECT DOUBLE_FREE
}
void not_declared(int *p) {
  unknown(p); //EXPECT UNSUPPORTED_CONSTRUCT
}
void as_a_value(void) {
  void (*f)(int *) = unknown; //EXPECT UNSUPPORTED_CONSTRUCT
  (void)f;
}
unsigned long known_by_its_name(const char *s) {
  return strnlen(s, 8); //EXPECT UNSUPPORTED_CONSTRUCT
}
void with_a_contract(void) {
  int *p = malloc(4); // @owns(m)
  declared(p);
  version();
  free(p);
}
void vouched(int *p) {
  unknown(p); // @unsafe
}
void other_arguments(int *p) {
  shifted(1.0, p); //EXPECT UNSUPPORTED_CONSTRUCT
}
void own_name(int *p) { same(p); }

// In a function, and in a header of the project.
void declared_inside(void) {
  extern void inner(int *) __asm__("free");
  int *p = malloc(4); // @owns(m)
  inner(p);
  free(p); //EXPECT DOUBLE_FREE
}
void from_a_header(void) {
  int *p = malloc(4); // @owns(m)
  labelled_in_header(p);
  free(p); //EXPECT DOUBLE_FREE
}

extern int *held;
extern int *second_name __asm__("held");
extern int one_name __asm__("one_name");
void another_variable(void) {
  second_name = 0; //EXPECT UNSUPPORTED_CONSTRUCT
  one_name = 1;
}
register unsigned long kept __asm__("rsp");
void a_register(void) {
  register long n __asm__("rdx") = 1;
  kept = n; //EXPECT UNSUPPORTED_CONSTRUCT
}
