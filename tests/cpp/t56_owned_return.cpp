// @koichiro file
// `@owns` checked against the body in C++: what a smart pointer gives up is owned, what it still
// holds is not.
#include <cstdlib>
#include <memory>
// @allocator t::i { alloc: make, free: delete }
struct Item { int v; static Item shared; Item *self() { return this; } };
// @owns
Item *bad_static() { static Item one; return &one; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
Item *bad_member() { return &Item::shared; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
Item *bad_get(std::unique_ptr<Item> p) { return p.get(); }   //EXPECT CONTRACT_NOT_HONORED
// @owns
Item *ok_new() { return new Item(); }
// @owns
Item *ok_new_var() { /* @mem t::n { free: delete, owner: p } */ Item *p = new Item(); p->v = 1; return p; }
// @owns
Item *ok_release() { auto p = std::make_unique<Item>(); return p.release(); }
// @owns
Item *ok_null() { return nullptr; }
// @owns
template <typename T> T *ok_tpl() { return new T(); }
// @owns
std::unique_ptr<Item> ok_unique() { return std::make_unique<Item>(); }
// @owns
Item *ok_lambda() { auto f = [](Item *q) { return q; }; (void)f; return new Item(); }
// @owns
Item *ok_paren(int c) { return (c ? (new Item()) : (nullptr)); }
// @owns
void *ok_void(std::size_t n) { return std::malloc(n); }
