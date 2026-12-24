// AN OWNER TAKEN BY VALUE releases what it was given when the function ends, declared or not.
// @koichiro file
#include <memory>
#include <string>
#include <utility>
#include <vector>
using Unique = std::unique_ptr<int>;
struct NoDelete { void operator()(int *) const noexcept {} };
struct Raw { int *p; std::string name; };

// @moves(p)
Unique handed_back(Unique p) noexcept { return p; }
// @moves(p)
void left_to_its_destructor(Unique p) noexcept { }
// @moves(values)
std::vector<Unique> elements_too(std::vector<Unique> values) noexcept { return values; }
// @moves(p)
void only_referred_to(Unique &&p) noexcept { }          //EXPECT CONTRACT_NOT_HONORED
// @moves(r)
void raw_pointer_inside(Raw r) noexcept { }             //EXPECT CONTRACT_NOT_HONORED
// @moves(values)
void raw_elements(std::vector<int *> values) noexcept { } //EXPECT CONTRACT_NOT_HONORED

// `get()` lends, `release()` gives up.
int *dangling(Unique p) { return p.get(); }             //EXPECT DANGLING_RETURN
int *dangling_local() { auto p = std::make_unique<int>(1); return p.get(); } //EXPECT DANGLING_RETURN
int *of_the_caller(Unique &p) { return p.get(); }
int *kept_elsewhere(std::unique_ptr<int, NoDelete> p) { return p.get(); }
int through_a_lambda(Unique p) { auto f = [&p]() { return p.get(); }; return *f(); }
void given_up(Unique p) noexcept { p.release(); }       //EXPECT LEAK
void given_up_on_purpose(Unique p) noexcept { (void)p.release(); } //EXPECT LEAK
int *given_to_the_caller(Unique p) noexcept { return p.release(); }
void given_to_another(Unique p, std::vector<Unique> &v) { v.push_back(Unique(p.release())); }

Unique swapped(Unique p) { Unique q; q.swap(p); return q; }
void swapped_twice(Unique p, Unique q) { p.swap(q); std::swap(p, q); }
