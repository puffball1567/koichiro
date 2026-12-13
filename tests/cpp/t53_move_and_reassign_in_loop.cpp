// @koichiro file
// An object moved from and given a new value in every iteration of a loop is a value again
// when the next iteration starts and when the loop is left. One that is moved from and not
// given a value again on every path is moved from at the next iteration.
#include <memory>
#include <string>
#include <utility>

struct Item {
  std::string value;
  explicit Item(std::string s) : value(std::move(s)) {}
  Item(Item&&) noexcept = default;
  Item& operator=(Item&&) noexcept = default;
};

// accepted

Item replaced_each_turn(Item current, int n) {
  for (int i = 0; i < n; ++i) {
    Item old = std::move(current);
    current = Item(old.value + "x");
  }
  return current;
}

Item replaced_in_while(Item current, int n) {
  while (n-- > 0) {
    Item old = std::move(current);
    current = Item("x");
  }
  return current;
}

std::string string_replaced(std::string current, int n) {
  for (int i = 0; i < n; ++i) {
    std::string old = std::move(current);
    current = old + "x";
  }
  return current;
}

int owner_replaced(std::unique_ptr<int> current, int n) {
  for (int i = 0; i < n; ++i) {
    std::unique_ptr<int> old = std::move(current);
    current = std::make_unique<int>(*old + 1);
  }
  return *current;
}

// reported

Item never_replaced(Item current, int n) {
  for (int i = 0; i < n; ++i) {
    Item old = std::move(current);   //EXPECT DOUBLE_MOVE
  }
  return current;   //EXPECT USE_AFTER_MOVE
}

Item replaced_on_one_path(Item current, int n) {
  for (int i = 0; i < n; ++i) {
    Item old = std::move(current);   //EXPECT DOUBLE_MOVE
    if (i > 2) current = Item(old.value + "x");
  }
  return current;   //EXPECT USE_AFTER_MOVE
}

int owner_never_replaced(std::unique_ptr<int> current, int n) {
  int t = 0;
  for (int i = 0; i < n; ++i) {
    std::unique_ptr<int> old = std::move(current);   //EXPECT DOUBLE_MOVE
    t += *old;
  }
  return t;
}
