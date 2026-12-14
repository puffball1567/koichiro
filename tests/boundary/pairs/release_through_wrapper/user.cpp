// @koichiro file
// retire_node releases through drop_node, which calls free: followed to the end, it agrees.
extern "C" {
/* @owns */
int *make_node(void);
/* @frees(p) */
void retire_node(int *p);
}
// @allocator node { alloc: make_node, free: retire_node }

void use_it() {
    int *p = make_node();
    if (p == nullptr) return;
    retire_node(p);
}
