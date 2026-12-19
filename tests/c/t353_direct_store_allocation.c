#include <stdlib.h>
// AN ALLOCATION STORED WITHOUT A VARIABLE IN BETWEEN has to be declared like any other. In a
// member it is UNKNOWN_RESOURCE until an `@mem` names it. Where no tracked path leads (`*out`, an
// element, a nested member) it is also an ownership hand-over: ESCAPE_UNCHECKED, unless the
// function declares it (`@owns(*out)`) or the line does (`@escapes`).
struct in { char *d; };
struct s { char *data; char *name; struct in in; };

void member(struct s *s) { s->data = malloc(10); }   //EXPECT UNKNOWN_RESOURCE
void local_member(void) {
  struct s s;
  s.data = malloc(10);   //EXPECT UNKNOWN_RESOURCE
}
void out_parameter(char **out) { *out = malloc(10); }   //EXPECT UNKNOWN_RESOURCE ESCAPE_UNCHECKED
void element(char **a, int i) { a[i] = malloc(10); }   //EXPECT UNKNOWN_RESOURCE ESCAPE_UNCHECKED
void nested(struct s *s) { s->in.d = malloc(10); }   //EXPECT UNKNOWN_RESOURCE ESCAPE_UNCHECKED

void member_declared(struct s *s) {
  /* @mem t::name { free: free, owner: name } */
  s->name = malloc(10);
}
void handed_over_unsaid(char **dst) { *dst = malloc(10); }   //EXPECT ESCAPE_UNCHECKED
// @owns(*dst)
void handed_over(char **dst) { *dst = malloc(10); }
void handed_over_here(char **dst) { *dst = malloc(10); }   // @escapes
