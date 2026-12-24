// WHAT ENDS THE PROGRAM BEHIND A `@goto_noreturn` LABEL: a function declared `[[noreturn]]`, or a
// lambda called on the spot whose body never comes back.
// @koichiro file
// @mem m { free: free }
#include <cstdlib>
[[noreturn]] void panic(const char *why) noexcept;
void complain(const char *why) noexcept;

void declared(bool c) {
  void *p = std::malloc(1);
  if (c) goto fail;
  std::free(p);
  return;
  // @goto_noreturn
fail:
  panic("x");
}
void in_a_lambda(bool c) {
  void *p = std::malloc(1);
  if (c) goto fail;
  std::free(p);
  return;
  // @goto_noreturn
fail:
  ([&]() noexcept -> void { panic("x"); })();
}
void comes_back(bool c) {
  if (c) goto fail;
  return;
  // @goto_noreturn
fail:                                                   //EXPECT CONTRACT_NOT_HONORED
  complain("x");
}
void lambda_comes_back(bool c, bool d) {
  if (c) goto fail;
  return;
  // @goto_noreturn
fail:                                                   //EXPECT CONTRACT_NOT_HONORED
  ([&]() noexcept -> void { if (d) return; panic("x"); })();
}
