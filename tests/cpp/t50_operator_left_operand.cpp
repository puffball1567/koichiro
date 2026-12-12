// @koichiro file
// The left operand of an overloaded operator is an operand, not a callee. In
// `out << *a << 1` the outer `<<` has the call `out << *a` as its left operand, and a use
// written there is a use like any other. The same holds for the object of a member call.
#include <memory>
#include <utility>

struct Sink {
  Sink &operator<<(int v);                    // member operator
  Sink &then(int v);
};
Sink &operator<<(Sink &s, const char *text);  // free operator

int chained_member_then_free(Sink &out) {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  out << *a << "\n";   //EXPECT USE_AFTER_MOVE
  return *b;
}

int chained_three(Sink &out) {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  out << "v=" << *a << "\n" << 2;   //EXPECT USE_AFTER_MOVE
  return *b;
}

int object_of_member_call(Sink &out) {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  (out << *a).then(3);   //EXPECT USE_AFTER_MOVE
  return *b;
}

int chained_member_calls(Sink &out) {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  out.then(*a).then(4);   //EXPECT USE_AFTER_MOVE
  return *b;
}

// accepted: the owner that still holds the value is the one read, each call is seen once
int chained_live(Sink &out) {
  std::unique_ptr<int> a = std::make_unique<int>(1);
  std::unique_ptr<int> b = std::move(a);
  out << *b << "\n" << *b;
  out.then(*b).then(*b);
  return *b;
}
