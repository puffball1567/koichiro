// @koichiro file
// lib_release is defined in no analysed file: what it releases with is not known, so the
// declaration cannot be compared and nothing is reported about it.
extern "C" {
/* @owns */
int *make_node(void);
/* @frees(p) */
void lib_release(int *p);
}
// @allocator node { alloc: make_node, free: lib_release }

void use_it() {
    int *p = make_node();
    if (p == nullptr) return;
    lib_release(p);
}
