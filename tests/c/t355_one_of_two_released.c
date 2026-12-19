// ONE VARIABLE, TWO LIVE OBJECTS. After `if (c) z = x; else z = y;` releasing or returning z leaves
// the other object behind. Where each branch makes its own object there is only one.
// @allocator demo::node { alloc: make_node, free: drop_node }
struct node { int value; };
// @owns
struct node *make_node(void);
// @frees(n)
void drop_node(struct node *n);

void released_one(int c) {
  struct node *x = make_node();   //EXPECT LEAK
  struct node *y = make_node();
  struct node *z;
  if (c) z = x; else z = y;
  drop_node(z);
}
struct node *returned_one(int c) {
  struct node *x = make_node();   //EXPECT LEAK
  struct node *y = make_node();
  struct node *z;
  if (c) z = x; else z = y;
  return z;
}
void replaced(int c) {
  struct node *x = make_node();   //EXPECT LEAK
  struct node *z = x;
  if (c) z = make_node();
  drop_node(z);
}
void one_each(int c) {
  struct node *z;
  if (c) z = make_node(); else z = make_node();
  drop_node(z);
}
