// A CALL THROUGH A POINTER TO MEMBER reaches the function the constant names. Where the pointer
// can change, or the call is dispatched at run time, which function runs is not known.
// @koichiro file
//COV green=8 verified=6
#include <memory>
#include <utility>
using Held = std::unique_ptr<int>;
class Box {
  Held held;
public:
  void put(Held &&in) & noexcept { held = std::move(in); }
  void put(int) & noexcept {}
  virtual void swap_in(Held in) noexcept { held = std::move(in); }
};
using Put = void (Box::*)(Held &&) & noexcept;

void named(Box &b, Held p) noexcept { b.put(std::move(p)); }
void constant(Box &b, Held p) noexcept {
  constexpr auto method = static_cast<Put>(&Box::put);
  (b.*method)(std::move(p));
}
void can_change(Box &b, Held p) noexcept {
  Put method = &Box::put;
  (b.*method)(std::move(p));
}
void dispatched(Box &b, Held p) noexcept { b.swap_in(std::move(p)); }
void qualified(Box &b, Held p) noexcept { b.Box::swap_in(std::move(p)); }
