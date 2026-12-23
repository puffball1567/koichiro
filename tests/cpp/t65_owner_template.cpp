// OWNERSHIP THROUGH A CLASS TEMPLATE. The constructor a call selects is an instance of a
// template: what it does with its arguments is followed in that instance.
//COV red=1 green=1 verified=1
// @koichiro file
#include <memory>
#include <utility>
struct Part { int n; };
template <class T> class Owner {
  T value;
public:
  template <class... Args>
  explicit Owner(std::in_place_t, Args &&...args) noexcept : value(std::forward<Args>(args)...) {}
  Owner(Owner &&) noexcept = default;
  T &get() noexcept { return value; }
};
using Held = std::unique_ptr<Part>;

Owner<Held> wrapped(Held p) noexcept { return Owner<Held>(std::in_place, std::move(p)); }
Owner<Held> used_after(Held p) noexcept {
  Owner<Held> made(std::in_place, std::move(p));
  p->n = 1;                                 //EXPECT USE_AFTER_MOVE
  return made;
}
