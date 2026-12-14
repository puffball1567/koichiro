// @koichiro file
// The C side allocates with malloc. This side declares the result released with delete.
extern "C" {
/* @owns */
int *make_node(void);
}
// @allocator node { alloc: make_node, free: delete }

void use_it() {
    int *p = make_node();
    if (p == nullptr) return;
    delete p;
}
