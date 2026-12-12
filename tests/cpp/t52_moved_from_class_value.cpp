// @koichiro file
// A moved-from object of ANY class holds whatever the class's move operations left, which the
// language does not define. Reading it before it is assigned again is USE_AFTER_MOVE, for a
// class of the program as for the standard library's. Left out: plain old data (moving it is
// copying it), scalars, and a class declared `@valid_after_move`, which defines the state a
// moved-from object has. That declaration is checked against the class's move operations: one
// it cannot be shown for has no effect, and the reason is given.
#include <memory>
#include <string>
#include <utility>

class Buffer {
  std::string text;
  int used = 0;
public:
  Buffer() = default;
  Buffer(Buffer &&other) noexcept : text(std::move(other.text)), used(other.used) {}
  Buffer &operator=(Buffer &&other) noexcept {
    text = std::move(other.text);
    used = other.used;
    return *this;
  }
  int size() const { return used; }
  void clear() { text.clear(); used = 0; }
};

// @valid_after_move
class Slot {
  int *p = nullptr;
public:
  Slot() = default;
  Slot(Slot &&other) noexcept : p(other.p) { other.p = nullptr; }
  bool empty() const { return p == nullptr; }
};

class Named {
  int id = 0;
public:
  Named() = default;
  Named(Named &&other) noexcept : id(other.id) { other.id = 0; }
  int get() const { return id; }
};
// @valid_after_move(Named)

struct Point { int x; int y; };

void take(Buffer b);

int read_after_move() {
  Buffer a;
  Buffer b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}

int moved_into_call() {
  Buffer a;
  take(std::move(a));
  return a.size();   //EXPECT USE_AFTER_MOVE
}

// the name of a member function of the program's own class says nothing about what it does
int own_clear_is_a_read() {
  Buffer a;
  Buffer b = std::move(a);
  a.clear();   //EXPECT USE_AFTER_MOVE
  return b.size();
}

int by_value_parameter(Buffer a) {
  Buffer b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}

// accepted

int assigned_again() {
  Buffer a;
  Buffer b = std::move(a);
  a = Buffer();
  return a.size() + b.size();
}

int declared_above() {
  Slot a;
  Slot b = std::move(a);
  return (a.empty() ? 1 : 0) + (b.empty() ? 1 : 0);
}

int declared_by_name() {
  Named a;
  Named b = std::move(a);
  return a.get() + b.get();
}

int plain_data() {
  Point p{1, 2};
  Point q = std::move(p);
  return p.x + q.y;
}

int scalar() {
  int n = 3;
  int m = std::move(n);
  return n + m;
}

// --- `@valid_after_move` is checked ---

// @valid_after_move
class Reset {
  std::string text;
  int used = 0;
public:
  Reset() = default;
  Reset(Reset &&other) noexcept : text(std::move(other.text)), used(other.used) {
    other.text.clear();
    other.used = 0;
  }
  Reset &operator=(Reset &&other) noexcept {
    std::swap(text, other.text);
    used = other.used;
    return *this;
  }
  int size() const { return used; }
};

// @valid_after_move
class Handle {                     // every member is defined after a move
  std::unique_ptr<int> p;
  int n = 0;
public:
  Handle() = default;
  Handle(Handle &&) = default;
  bool empty() const { return !p; }
};

// @valid_after_move
class Forgets {   //EXPECT VALID_AFTER_MOVE_NOT_ESTABLISHED
  std::string text;
public:
  Forgets() = default;
  Forgets(Forgets &&other) noexcept : text(std::move(other.text)) {}
  int size() const { return (int)text.size(); }
};

// @valid_after_move
class Defaulted {   //EXPECT VALID_AFTER_MOVE_NOT_ESTABLISHED
  std::string text;
public:
  Defaulted() = default;
  Defaulted(Defaulted &&) = default;
  int size() const { return (int)text.size(); }
};

// @valid_after_move
class Elsewhere {   //EXPECT VALID_AFTER_MOVE_NOT_ESTABLISHED
  std::string text;
public:
  Elsewhere() = default;
  Elsewhere(Elsewhere &&other) noexcept;
  int size() const { return (int)text.size(); }
};

// @valid_after_move
class OnOnePath {   //EXPECT VALID_AFTER_MOVE_NOT_ESTABLISHED
  std::string text;
public:
  OnOnePath() = default;
  OnOnePath(OnOnePath &&other) noexcept : text(std::move(other.text)) {
    if (text.size() > 3) other.text.clear();
  }
  int size() const { return (int)text.size(); }
};

int reset_ok() {
  Reset a;
  Reset b = std::move(a);
  return a.size() + b.size();
}

int handle_ok() {
  Handle a;
  Handle b = std::move(a);
  return (a.empty() ? 1 : 0) + (b.empty() ? 1 : 0);
}

int forgets() {
  Forgets a;
  Forgets b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}

int defaulted() {
  Defaulted a;
  Defaulted b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}

int elsewhere() {
  Elsewhere a;
  Elsewhere b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}

int on_one_path() {
  OnOnePath a;
  OnOnePath b = std::move(a);
  return a.size() + b.size();   //EXPECT USE_AFTER_MOVE
}
