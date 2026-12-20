#include <stdlib.h>
// AN INITIALIZER LIST initializes members as assignments would: an allocation in it belongs to
// the variable's member, and a pointer named in it is the same object under a second name. Lists
// with designators, in another order than the members, and of arrays are the same.
// @allocator demo::node { alloc: make_node, free: drop_node }
struct node { int value; };
// @owns
struct node *make_node(void);
// @frees(n)
void drop_node(struct node *n);
// @borrows(n)
int use_node(const struct node *n);
struct box { int count; struct node *first; };

void leaked(void) {
  struct box b = { 1, make_node() };   //EXPECT LEAK
  use_node(b.first);
}
void released(void) {
  struct box b = { 1, make_node() };
  drop_node(b.first);
}
void designated(void) {
  struct box b = { .first = make_node(), .count = 1 };   //EXPECT LEAK
}
void twice(void) {
  struct node *n = make_node();
  struct box b = { .first = n };
  drop_node(b.first);
  drop_node(n);   //EXPECT DOUBLE_FREE
}
void after(void) {
  struct node *n = make_node();
  struct box b = { 0, n };
  drop_node(n);
  use_node(b.first);   //EXPECT USE_AFTER_FREE
}
void array_one_left(void) {
  struct node *a[2] = { make_node(), make_node() };   //EXPECT LEAK
  drop_node(a[0]);
}
void array_released(void) {
  struct node *a[2] = { [1] = make_node(), [0] = make_node() };
  drop_node(a[0]);
  drop_node(a[1]);
}
struct box returned(void) {
  struct box b = { 1, make_node() };
  return b;
}
