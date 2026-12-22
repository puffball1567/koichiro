// @koichiro file
// WHAT A CONSTRUCTOR IS GIVEN IS HANDED TO IT LIKE TO ANY OTHER CALL. An owned pointer passed to a
// constructor that declares nothing about it may be kept by the object built, so it is an
// uncontracted boundary — in a declaration, between braces, in a temporary, under `new`, and when
// a parameter of another type is built from it implicitly, which is the same call written short.
// A standard-library constructor that only reads it (`std::string(const char *)`) is a use.
#include <cstdlib>
#include <cstring>
#include <string>
struct Keep { Keep(char *q) noexcept : p(q) {} char *p; };
struct Copied { Copied(const std::string &s) noexcept : text(s) {} std::string text; };
struct Lent {
  // @borrows(q)
  Lent(char *q) noexcept : n(q ? 1 : 0) {}
  int n;
};
void submit(Keep k) noexcept;
void use(Keep &k) noexcept;
void declared() {
  /* @mem t::a { free: free, owner: p } */
  char *p = strdup("a");
  Keep k(p);   //EXPECT UNCONTRACTED_ESCAPE
  free(p);
  use(k);
}
void braces() {
  /* @mem t::b { free: free, owner: p } */
  char *p = strdup("a");
  Keep k{p};   //EXPECT UNCONTRACTED_ESCAPE
  free(p);
  use(k);
}
void temporary() {
  /* @mem t::c { free: free, owner: p } */
  char *p = strdup("a");
  submit(Keep(p));   //EXPECT UNCONTRACTED_ESCAPE
  free(p);
}
void implicit() {
  /* @mem t::d { free: free, owner: p } */
  char *p = strdup("a");
  submit(p);   //EXPECT UNCONTRACTED_ESCAPE
  free(p);
}
void read_by_std() {
  /* @mem t::e { free: free, owner: p } */
  char *p = strdup("a");
  try { std::string s(p); (void)s; } catch (...) { free(p); throw; }
  free(p);
}
void declared_borrow() {
  /* @mem t::f { free: free, owner: p } */
  char *p = strdup("a");
  Lent l(p);
  free(p);
  (void)l;
}
