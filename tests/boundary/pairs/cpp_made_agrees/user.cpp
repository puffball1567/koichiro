// @koichiro file
struct Foo { int v; };
/* @owns */
Foo *make_foo();
// @allocator made { alloc: make_foo, free: delete }

void use_it() {
    Foo *p = make_foo();
    if (p == nullptr) return;
    delete p;
}
