// `y = x;  // @move`: the object is y's from here and the name x is given up, also when y is a
// member or is initialized. The object is still alive, but using, releasing or moving it through
// x is an error; x given a new object is a new name. A move in one branch, one `case` or before a
// `break` or `goto` counts where that path arrives, and nowhere else.
// @allocator demo::node { alloc: make_node, free: drop_node }
struct node { int value; };
struct box { struct node *first; };
// @owns
struct node *make_node(void);
// @frees(n)
void drop_node(struct node *n);
// @borrows(n)
int use_node(const struct node *n);

void used(void) {
  struct node *x = make_node();
  struct node *y = x;   // @move
  use_node(x);   //EXPECT USE_AFTER_MOVE
  drop_node(y);
}
void into_member(void) {
  struct node *x = make_node();
  struct box b;
  b.first = x;   // @move
  use_node(x);   //EXPECT USE_AFTER_MOVE
  drop_node(b.first);
}
void initializer(void) {
  struct node *x = make_node();
  struct box b = { x };   // @move
  use_node(x);   //EXPECT USE_AFTER_MOVE
  drop_node(b.first);
}
void copied(void) {
  struct node *x = make_node();
  struct node *y = x;   // @move
  struct node *z = x;   //EXPECT USE_AFTER_MOVE
  drop_node(y);
}
void renewed(void) {
  struct node *x = make_node();
  struct node *y = x;   // @move
  x = make_node();
  use_node(x);
  drop_node(x);
  drop_node(y);
}
void one_branch(int c) {
  struct node *x = make_node();
  struct node *y = 0;
  if (c) {
    y = x;   // @move
    drop_node(y);
  } else {
    use_node(x);
    drop_node(x);
  }
}
void one_case(int c) {
  struct node *x = make_node();
  struct node *y = 0;
  switch (c) {
    case 1:
      y = x;   // @move
      drop_node(y);
      break;
    default:
      use_node(x);
      drop_node(x);
  }
}
void before_break(int c) {
  struct node *x = make_node();
  struct node *y = 0;
  while (1) {
    if (c) {
      y = x;   // @move
      break;
    }
  }
  use_node(x);   //EXPECT USE_AFTER_MOVE
  drop_node(y);
}
