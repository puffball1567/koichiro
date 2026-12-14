// @koichiro file
// The other file allocates with new. This side declares the result released with free.
#include <cstdlib>
struct Foo { int v; };
/* @owns */
Foo *make_foo();
// @allocator made { alloc: make_foo, free: free }

void use_it() {
    Foo *p = make_foo();
    if (p == nullptr) return;
    free(p);
}
