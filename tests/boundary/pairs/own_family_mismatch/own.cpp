// @koichiro file
// One file is enough: malloc'ed memory declared released with delete.
#include <cstdlib>
// @allocator buf { alloc: malloc, free: delete }

void use_it() {
    int *p = (int *)malloc(sizeof(int));
    if (p == nullptr) return;
    delete p;
}
