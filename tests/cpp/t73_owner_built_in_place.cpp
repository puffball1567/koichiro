// AN OWNER BUILT WHERE IT IS USED takes the object its pointer leads to. In a container the owner
// lives on, so the pointer may still be read; anywhere else the object ends with the expression.
// @koichiro file
// @mem m { free: delete }
#include <memory>
#include <utility>
#include <vector>
using Unique = std::unique_ptr<int>;
using Shared = std::shared_ptr<int>;
void keep(Unique p) noexcept;
void look(const Unique &p) noexcept;
[[noreturn]] void stop() noexcept;

void pushed(std::vector<Unique> &v) { int *q = new int(1); v.push_back(Unique(q)); *q = 2; }
void pushed_braces(std::vector<Unique> &v) { int *q = new int(1); v.push_back(Unique{q}); }
void pushed_shared(std::vector<Shared> &v) { int *q = new int(1); v.push_back(Shared(q)); }
void inserted(std::vector<Unique> &v) { int *q = new int(1); v.insert(v.end(), Unique(q)); }
void pushed_new(std::vector<Unique> &v) { v.push_back(Unique(new int(1))); }
void released_after(std::vector<Unique> &v) {
  int *q = new int(1);
  v.push_back(Unique(q));
  delete q;                                             //EXPECT DOUBLE_FREE
}
void pushed_twice(std::vector<Unique> &v) {
  int *q = new int(1);
  v.push_back(Unique(q));
  v.push_back(Unique(q));                               //EXPECT DOUBLE_FREE
}
void pushed_on_one_side(std::vector<Unique> &v, bool c) {
  int *q = new int(1);                                  //EXPECT LEAK
  if (c) v.push_back(Unique(q));
}
void given() { int *q = new int(1); keep(Unique(q)); }
void gone_with_the_expression() {
  int *q = new int(1);
  look(Unique(q));
  *q = 1;                                               //EXPECT USE_AFTER_MOVE
}
Unique returned() { int *q = new int(1); return Unique(q); }
void kept_here() { int *q = new int(1); Unique p = Unique(q); *q = 3; }
void assigned() { int *q = new int(1); Unique p; p = Unique(q); *q = 3; }
void kept_and_released() {
  int *q = new int(1);
  Unique p = Unique(q);
  delete q;                                             //EXPECT FREE_INTERIOR
}
void ends_the_program(bool c) {
  if (c) goto fail;
  return;
  // @goto_noreturn
fail:
  (::stop)();
}
