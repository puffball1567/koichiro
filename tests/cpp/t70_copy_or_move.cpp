// NAMING A CLASS VALUE COPIES IT: only `std::move` takes from the variable what it holds.
// @koichiro file
#include <map>
#include <memory>
#include <string>
#include <utility>
#include <vector>
struct Value { std::string text; };
using Shared = std::shared_ptr<int>;
using Unique = std::unique_ptr<int>;
void keep(Unique p) noexcept;
Unique wrap(Unique p) noexcept;

std::vector<Value> collect(bool move) {
  std::vector<Value> values;
  Value item{"value"};
  if (move) {
    values.push_back(std::move(item));
  } else {
    values.push_back(item);
  }
  return values;
}
std::vector<Shared> collect_shared(bool move, Shared item) {
  std::vector<Shared> values;
  if (move) values.push_back(std::move(item));
  else values.push_back(item);
  return values;
}
std::map<int, Shared> by_key(bool move, Shared item) {
  std::map<int, Shared> values;
  if (move) values[1] = std::move(item);
  else values[1] = item;
  return values;
}
std::vector<Value> copied_then_moved(Value item) {
  std::vector<Value> values;
  values.push_back(item);
  values.push_back(std::move(item));
  return values;
}
std::vector<Value> moved_then_copied(Value item) {
  std::vector<Value> values;
  values.push_back(std::move(item));
  values.push_back(item);                               //EXPECT USE_AFTER_MOVE
  return values;
}

// One side of `c ? a : b` is evaluated.
Value chosen(bool move, Value item) { Value v = move ? std::move(item) : item; return v; }
Unique moved_on_one_side(Unique a, bool c) {
  Unique b = c ? std::move(a) : nullptr;
  return a;                                             //EXPECT USE_AFTER_MOVE
}
void given_on_one_side(Unique a, bool c) {
  keep(c ? std::move(a) : nullptr);
  keep(std::move(a));                                   //EXPECT DOUBLE_MOVE
}
Unique moved_into_the_initializer(Unique a) {
  Unique b = wrap(std::move(a));
  return a;                                             //EXPECT USE_AFTER_MOVE
}
