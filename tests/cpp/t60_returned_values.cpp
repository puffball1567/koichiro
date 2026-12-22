// What a function returns by value is an object of its own. Only a result that can refer into
// storage outside itself — a pointer, a reference, a view, or a type that holds one — has to be
// declared when it leads into what a parameter holds.
// @refcheck file
#include <array>
#include <functional>
#include <memory>
#include <string>
#include <string_view>
#include <vector>
struct Cell { int n; };
struct Record { std::string text; std::vector<std::string> history; };
struct Counter { unsigned long last; };
struct Identity { unsigned long id; unsigned policy; };
template <class A, class B> struct Both { A a; B b; };
template <class T> struct Slice { T *at; int n; };

Cell copy_of(Cell &&c) { return c; }
Cell snapshot(const Cell &c) { return c; }
std::string part_of(const std::string &t) { return t.substr(1); }
std::string member_of(Record r) { return r.text; }
Record changed(Record r) { r.text = "after"; return r; }
Both<Record, long> wrapped(const Record &r) { return Both<Record, long>{r, 0}; }
static Identity claim(Counter &c, unsigned policy) { ++c.last; return {c.last, policy}; }
Identity forwarded(Counter &c) { return claim(c, 0); }

const std::string &inside(const Record &r) { return r.text; }                 //EXPECT REF_RETURN_UNDECLARED
std::string_view view_of(const Record &r) { return r.text; }                  //EXPECT REF_RETURN_UNDECLARED
Slice<char> same(Slice<char> s) { return s; }                                 //EXPECT REF_RETURN_UNDECLARED
Both<Slice<char>, int> nested(const Both<Slice<char>, int> &s) { return s; }  //EXPECT REF_RETURN_UNDECLARED
std::vector<int *> pointers(const std::vector<int *> &v) { return v; }        //EXPECT REF_RETURN_UNDECLARED
std::array<std::string_view, 2> views(const std::array<std::string_view, 2> &v) { return v; }  //EXPECT REF_RETURN_UNDECLARED
std::function<int()> callable(const std::function<int()> &f) { return f; }    //EXPECT REF_RETURN_UNDECLARED
