// WHAT HOLDS AT A LABEL holds on every way to it: the end of the statement before, and each `goto`.
// @initcheck file
// @spatial file
// @typecheck file
int assigned_on_one_way(int c) {
  int x;
  if (c) goto out;
  x = 1;
out:
  return x;                                             //EXPECT USE_OF_UNINITIALIZED
}
int assigned_on_both(int c) {
  int x;
  if (c) { x = 2; goto out; }
  x = 1;
out:
  return x;
}
int jumped_past_the_check(int c, int i) {
  int a[4] = {0};
  if (c) goto use;
  if (i < 0 || i >= 4) return 0;
use:
  return a[i];                                          //EXPECT UNVALIDATED_INDEX
}
int checked_by_the_jump(int i) {
  int a[4] = {0};
  if (i < 0 || i >= 4) goto out;
  return a[i];
out:
  return 0;
}
int checked_before(int c, int i) {
  int a[4] = {0};
  if (i < 0 || i >= 4) return 0;
  if (c) goto use;
  a[0] = 1;
use:
  return a[i];
}
int changed_before_the_jump_back(int i) {
  int a[4] = {0};
  if (i < 0 || i >= 4) return 0;
again:
  a[i] = 1;                                             //EXPECT UNVALIDATED_INDEX
  i = i + 3;
  if (a[0]) goto again;                                 //EXPECT UNSTRUCTURED_GOTO
  return 0;
}
int in_a_loop(int n, int i) {
  int a[4] = {0};
  for (int k = 0; k < n; k++) {
    if (k == 2) goto next;
    if (i < 0 || i >= 4) return 0;
  next:
    a[i] = 1;                                           //EXPECT UNVALIDATED_INDEX
  }
  return 0;
}
struct V { int tag; union { int n; char *s; }; };
// @variant(v->n : v->tag == 1)
int jumped_past_the_tag(struct V *v, int c) {
  if (c) goto use;
  if (v->tag != 1) return 0;
use:
  return v->n;                                          //EXPECT TYPE_CONFUSION
}
