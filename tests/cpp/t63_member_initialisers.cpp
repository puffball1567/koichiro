// MEMBER INITIALISERS run before the body, in the order of the members, and are checked with it.
// @koichiro file
#include <cstdlib>
#include <memory>
#include <string>
#include <utility>

// @frees(p)
void take(char *p) { free(p); }

struct Keeps { char *q;
  // @moves(p)
  Keeps(char *p) : q(p) {} };
struct Uses_after { std::unique_ptr<char> q;
  Uses_after(std::unique_ptr<char> p) : q(std::move(p)) { if (*p) {} } };        //EXPECT USE_AFTER_MOVE
struct Moves_a_borrowed { std::unique_ptr<char> q;
  Moves_a_borrowed(std::unique_ptr<char> &p) : q(std::move(p)) {} };             //EXPECT BORROW_MOVED
struct Releases_twice { int x;
  // @frees(p)
  Releases_twice(char *p) : x((take(p), 1)) { free(p); } };                      //EXPECT DOUBLE_FREE
struct Releases_undeclared { int x;
  Releases_undeclared(char *p) : x((free(p), 1)) {} };                           //EXPECT UNCONTRACTED_RELEASE
struct Two { std::string a, b;
  Two(std::string &&x, std::string &&y) : a(std::move(x)), b(std::move(y)) {} };
