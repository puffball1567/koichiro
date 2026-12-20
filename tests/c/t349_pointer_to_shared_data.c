#include <stdlib.h>
#include <string.h>
// @threadsafe file
// A PLAIN POINTER INTO PROTECTED DATA. `int *p` has no struct to carry a declaration, so it is
// followed to where it came from: taken from a `@guarded_by` field, what it points to needs the
// same lock; from a `@set_once` field, it may only be read; made from a number, nothing is known.
// A parameter is the caller's to answer for: the pointer is checked where it is passed.
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
extern void keeps(int *p);
struct Buf {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  int *data;
  // @guarded_by(lock)
  int len;
  // @set_once
  int *table;
  // @set_once
  const char *name;
};
void used_under_lock(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  int *p = b->data;
  *p = 1;
  p[2] = 3;
  b->data[0] = 4;
  pthread_mutex_unlock(&b->lock);
}
void used_after_unlock(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  int *p = b->data;
  int *q = p + 1;
  pthread_mutex_unlock(&b->lock);
  *p = 1;                              //EXPECT UNGUARDED_ACCESS
  q[2] = 3;                            //EXPECT UNGUARDED_ACCESS
}
int read_after_unlock(struct Buf *b) {
  int *p;
  pthread_mutex_lock(&b->lock);
  p = &b->data[1];
  pthread_mutex_unlock(&b->lock);
  return *p;                           //EXPECT UNGUARDED_ACCESS
}
int *returned(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  int *p = b->data;
  pthread_mutex_unlock(&b->lock);
  return p;                            //EXPECT GUARDED_ESCAPE
}
void kept(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  keeps(b->data);                      //EXPECT GUARDED_ESCAPE
  memset(b->data, 0, 4);
  pthread_mutex_unlock(&b->lock);
}
static void fill(int *p, int n) { for (int i = 0; i < n; i++) p[i] = 0; }
void lent_for_the_call(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  fill(b->data, b->len);
  int *p = b->data;
  pthread_mutex_unlock(&b->lock);
  fill(p, 1);                          //EXPECT UNGUARDED_ACCESS
}
// Taken out of the field, the data is this thread's own.
void taken_out(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  int *p = b->data;
  b->data = 0;
  pthread_mutex_unlock(&b->lock);
  *p = 1;
}
// Put into it, it no longer is.
void put_in(struct Buf *b, int *p) {
  *p = 1;
  pthread_mutex_lock(&b->lock);
  b->data = p;
  *p = 2;
  pthread_mutex_unlock(&b->lock);
  *p = 3;                              //EXPECT UNGUARDED_ACCESS
}
int one_path(struct Buf *b, int *other, int c) {
  int *p = other;
  pthread_mutex_lock(&b->lock);
  if (c) p = b->data;
  pthread_mutex_unlock(&b->lock);
  return *p;                           //EXPECT UNGUARDED_ACCESS
}
int set_once_read(struct Buf *b) { return b->table[1] + b->name[0]; }
void set_once_written(struct Buf *b) {
  b->table[1] = 2;                     //EXPECT SET_ONCE_WRITTEN
  int *p = b->table;
  *p = 3;                              //EXPECT SET_ONCE_WRITTEN
}
int from_a_number(void) {
  volatile int *reg = (volatile int *)0x4000;
  return *reg;                         //EXPECT UNDECLARED_SHARED_DATA
}
int parameter(int *p, int n) { int s = 0; while (n--) s += *p++; return s; }
int own_array(void) { int a[3] = {0}; int *p = a; p[1] = 2; return a[1]; }
// Through an expression or a call, it is still the same data.
void through_a_call(struct Buf *b, int *other, int c) {
  pthread_mutex_lock(&b->lock);
  int *p = c ? b->data : other;
  void *q = memchr(b->data, c, 4);
  pthread_mutex_unlock(&b->lock);
  *p = 1;                              //EXPECT UNGUARDED_ACCESS
  *(char *)q = 1;                      //EXPECT UNGUARDED_ACCESS
}
void put_back(struct Buf *b) {
  pthread_mutex_lock(&b->lock);
  int *p = b->data;
  int *q = p;
  b->data = 0;
  b->data = q;
  pthread_mutex_unlock(&b->lock);
  *p = 1;                              //EXPECT UNGUARDED_ACCESS
}
