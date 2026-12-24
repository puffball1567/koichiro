#include <stdlib.h>
#include <stdio.h>
#include <string.h>
// AN ALLOCATION NO VARIABLE HOLDS is owned like any other: until something takes it.
// @koichiro file
// @mem m { free: free }

// @borrows(p)
void look(const char *p);
// @frees(p)
void take(char *p);
void silent(char *p);
// @owns
char *make(void);

void lent(void) { look(malloc(1)); }                    //EXPECT LEAK
void lent_result(void) { look(make()); }                //EXPECT LEAK
void to_the_library(void) { puts(calloc(2, 1)); }        //EXPECT LEAK
size_t in_a_return(void) { return strlen(calloc(2, 1)); } //EXPECT LEAK
void undeclared(void) { silent(malloc(1)); }            //EXPECT UNCONTRACTED_ESCAPE
void dropped(void) { malloc(1); }                       //EXPECT LEAK
void dropped_result(void) { make(); }                   //EXPECT LEAK
void dropped_on_purpose(void) { (void)make(); }         //EXPECT LEAK
void only_tested(void) { if (malloc(1)) {} }            //EXPECT LEAK
void written_through(void) { *(char *)malloc(1) = 0; }  //EXPECT LEAK
void on_one_side(int c) { c ? look(make()) : (void)0; } //EXPECT LEAK
void each_turn(int n) { while (n--) look(make()); }     //EXPECT LEAK

void given(void) { take(malloc(1)); }
void given_result(void) { take(make()); }
void released(void) { free(malloc(1)); }
void released_result(void) { free(make()); }
char *handed_out(void) { return make(); }

// `c ? a : b` is an `if`, as a statement and as a value.
void chosen(int c) { char *p = c ? malloc(1) : NULL; free(p); }
void chosen_lost(int c) { char *p = c ? malloc(1) : NULL; look(p); }        //EXPECT LEAK
void released_on_one_side(int c) {
  char *p = malloc(1);
  c ? free(p) : (void)0;
  free(p);                                              //EXPECT DOUBLE_FREE
}

// As an argument, each side is handed over on its own.
void lost_on_the_other_side(int c) { char *p = malloc(1); free(c ? p : NULL); }  //EXPECT LEAK
void given_on_one_side(int c) { take(c ? malloc(1) : NULL); }
void given_and_released(int c) {
  char *p = malloc(1);
  take(c ? p : NULL);
  free(p);                                              //EXPECT DOUBLE_FREE
}
void read_after_release(int c) {
  char *p = malloc(1);
  free(p);
  look(c ? p : NULL);                                   //EXPECT USE_AFTER_FREE
}

// These functions of the C library return their first argument.
char *filled(void) { return strcpy(malloc(2), "x"); }
char *filled_twice(void) { return strcat(strcpy(malloc(3), "x"), "y"); }
char *filled_named(void) { char *p = malloc(2); return strcpy(p, "x"); }
void filled_and_released(void) { char *p = strcpy(malloc(2), "x"); free(p); }
void filled_and_given(void) { take(strcpy(malloc(2), "x")); }
void filled_in_place(void) { char *p = malloc(2); p = strcpy(p, "x"); free(p); }
void filled_and_lost(void) { char *p = strcpy(malloc(2), "x"); look(p); }   //EXPECT LEAK
void one_block_two_names(void) {
  char *p = malloc(2);
  char *q = strcpy(p, "x");
  free(p);
  free(q);                                              //EXPECT DOUBLE_FREE
}
