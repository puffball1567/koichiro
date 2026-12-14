// @koichiro file
extern "C" {
/* @owns */
int *make_node(void);
/* @frees(p) */
void drop_node(int *p);
}
// @allocator node { alloc: make_node, free: drop_node free }

void through_the_library() {
    int *p = make_node();
    if (p == nullptr) return;
    drop_node(p);
}
