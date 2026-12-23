// `@confined` above a class template covers every instance of it. An object only one expression or
// one call has — a result returned by value, a struct built in place, a struct a lambda declares
// for itself — cannot be shared and asks for no declaration.
// @threadsafe file
#include <string>
// @confined
template <class T> class Ref {
  const T *at = nullptr;
public:
  explicit Ref(const T *p) noexcept : at(p) {}
  bool has() const noexcept { return at != nullptr; }
  bool same(Ref other) const noexcept { return at == other.at; }
};
bool uses_an_instance(const std::string &s) { Ref<std::string> r(&s); return r.has() && r.same(r); }

template <class T> class Plain {
  const T *at = nullptr;
public:
  bool has() const noexcept { return at != nullptr; }   //EXPECT UNDECLARED_SHARED_DATA
};

struct Pair { int n; int *p; };
struct Outer { Pair in; Pair *far; };
Pair made();
Pair &found();
Outer outer();
void keep(Pair &p);
int of_a_result() { return made().n; }
int of_a_part() { return outer().in.n; }
int built_in_place() { return Pair{1, nullptr}.n; }
int in_a_lambda() { return [&]() { Pair r{}; r.n = 1; return r; }().n; }

int of_a_reference() { return found().n; }              //EXPECT UNDECLARED_SHARED_DATA
int through_a_pointer() { return outer().far->n; }      //EXPECT UNDECLARED_SHARED_DATA
int given_away() { return [&]() { Pair r{}; keep(r); return r.n; }(); }   //EXPECT UNDECLARED_SHARED_DATA
