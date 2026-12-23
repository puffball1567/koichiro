#include <stdlib.h>
// THE LAST POINTER TO A BLOCK, OVERWRITTEN IN A LOOP: the block from before the loop is lost on
// the first turn, and the one an earlier turn allocated on the next.
// @koichiro file
// @mem m { free: free }

void block_from_before(int n) {
  char *p = malloc(1);        //EXPECT LEAK
  while (n--) { p = NULL; }
  free(p);
}
void block_of_an_earlier_turn(int n) {
  char *p = NULL;
  while (n--) { p = malloc(2); }                      //EXPECT LEAK
  free(p);
}
void before_a_continue(int n) {
  char *p = malloc(1);        //EXPECT LEAK
  while (n--) { if (n == 3) { p = NULL; continue; } }
  free(p);
}
void before_a_break(int n) {
  char *p = malloc(1);        //EXPECT LEAK
  while (n--) { if (n == 3) { p = malloc(2); break; } }
  free(p);
}

// Each block is released before the variable is given the next.
void replaced(int n) {
  char *p = NULL;
  while (n--) { free(p); p = malloc(2); }
  free(p);
}
void replaced_if_any(int n) {
  char *p = NULL;
  while (n--) { if (p) free(p); p = malloc(2); }
  if (p) free(p);
}
void own_block_each_turn(int n) {
  while (n--) { char *p = malloc(2); free(p); }
}
// What `p` held at the top of the second turn was released at the end of the first.
void used_on_the_next_turn(int n) {
  char *p = NULL;
  while (n--) {
    if (p) p[0] = 1;          //EXPECT USE_AFTER_FREE
    p = malloc(2);
    free(p);
  }
}

// The test lets the loop run again only while `p` is null, so there is no earlier block to lose.
void until_it_succeeds(void) {
  char *p = NULL;
  while (!p) { p = malloc(2); }
  free(p);
}
void tried_at_least_once(void) {
  char *p;
  do { p = malloc(2); } while (p == NULL);
  free(p);
}
void a_few_times(int n) {
  char *p = NULL;
  for (; p == NULL && n > 0; n--) { p = malloc(2); }
  free(p);
}
// Here the test says nothing about `p`.
void tried_and_forgotten(int n) {
  char *p;
  do { p = malloc(2); } while (n--);                  //EXPECT LEAK
  free(p);
}
// The turn that allocates also ends the loop.
void one_turn(int c) {
  char *p = NULL;
  while (c) { p = malloc(2); c = 0; }
  free(p);
}
void maybe_another_turn(int c, int again) {
  char *p = NULL;
  while (c) {
    p = malloc(2);            //EXPECT LEAK
    c = 0;
    if (again--) c = 1;
  }
  free(p);
}
void set(int *flag);
void written_elsewhere(int c) {
  char *p = NULL;
  int *flag = &c;
  while (c) {
    p = malloc(2);            //EXPECT LEAK
    c = 0;
    set(flag);
  }
  free(p);
}
void skips_the_end(int c, int n) {
  char *p = NULL;
  while (c) {
    p = malloc(2);            //EXPECT LEAK
    if (n--) continue;
    c = 0;
  }
  free(p);
}
