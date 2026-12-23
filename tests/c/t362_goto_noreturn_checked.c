// `@goto_noreturn` says that the code behind a label ends the program, so what is still owned
// there is no leak. That code is followed: it has to end the program on every path, and what it
// does before that is checked like any other code. The declaration belongs to the label it is
// written on, not to every label of that name.
// @koichiro file
#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
static jmp_buf out;
void quit(void) __attribute__((noreturn));
void log_it(void);

void ends_after_a_call(int e) {
  char *p = malloc(4);   /* @mem p { resource: heap, free: free } */
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:
  fputs("fatal\n", stderr);
  quit();
}
void ends_on_both_branches(int e) {
  char *p = malloc(4);
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:
  if (e == 2) abort(); else exit(1);
}
void ends_in_a_loop(int e) {
  char *p = malloc(4);
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:
  for (;;) log_it();
}
void ends_in_a_macro_wrapper(int e) {
  char *p = malloc(4);
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:
  do { quit(); } while (0);
}
void another_label_of_that_name(int e) {
  char *p = malloc(4);   //EXPECT LEAK
  if (e) goto die;
  free(p);
  return;
die:
  log_it();
}
void runs_on(int e) {
  char *p = malloc(4);   //EXPECT LEAK
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:                     //EXPECT CONTRACT_NOT_HONORED
  log_it();
}
void returns_on_one_path(int e) {
  char *p = malloc(4);   //EXPECT LEAK
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:                     //EXPECT CONTRACT_NOT_HONORED
  if (e == 2) return;
  abort();
}
void leaves_the_loop(int e) {
  char *p = malloc(4);   //EXPECT LEAK
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:                     //EXPECT CONTRACT_NOT_HONORED
  while (1) { if (e == 3) break; }
}
// @longjmps
void jumps_away(int e) {
  char *p = malloc(4);
  if (e) goto die;
  free(p);
  return;
  // @goto_noreturn
die:
  longjmp(out, 1);       //EXPECT LEAK_ON_LONGJMP
}
void released_twice_before_the_end(int e) {
  char *p = malloc(4);
  if (e) { free(p); goto die; }
  free(p);
  return;
  // @goto_noreturn
die:
  free(p);               //EXPECT DOUBLE_FREE
  abort();
}
