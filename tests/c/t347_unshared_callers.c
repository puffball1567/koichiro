#include <stdlib.h>
// @threadsafe file
// WHO MAY CALL AN `@unshared` FUNCTION. It uses the object without a lock, so at the call nobody
// else may reach it: NOT_UNSHARED otherwise. That is followed, not taken on the author's word: an
// object this function made is its own until it is stored or given to a thread, and again once
// every thread that was given it has been joined.
typedef struct { int dummy; } pthread_mutex_t;
typedef unsigned long pthread_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern int pthread_join(pthread_t t, void **ret);
extern void *worker(void *arg);
// @mem app::conn { size: n, free: free, owner: p }
struct Conn {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  int state;
};
// @unshared(c)
// @borrows(c)
void conn_init(struct Conn *c) { c->state = 0; }
// @unshared(c)
void conn_destroy(struct Conn *c) { c->state = -1; }
void registry_add(struct Conn *c);      // may keep it: nothing is declared
// @borrows(c)
void conn_print(struct Conn *c);

void any_object(struct Conn *c) {
  conn_destroy(c);                     //EXPECT NOT_UNSHARED
}
// @unshared(c)
void passed_on(struct Conn *c) { conn_init(c); }

void local_object(void) {
  struct Conn c;
  conn_init(&c);
  c.state = 1;
}
// @owns
struct Conn *made_here(void) {
  struct Conn *c = malloc(sizeof *c);
  if (!c) return 0;
  conn_init(c);
  c->state = 1;
  return c;
}
void handed_out(void) {
  struct Conn c;
  conn_init(&c);
  conn_print(&c);
  c.state = 1;
  registry_add(&c);
  c.state = 2;                         //EXPECT UNGUARDED_ACCESS
}
static void keeps_nothing(struct Conn *c) { pthread_mutex_lock(&c->lock); pthread_mutex_unlock(&c->lock); }
void through_a_body(void) {
  struct Conn c;
  conn_init(&c);
  keeps_nothing(&c);
  conn_destroy(&c);
}
void joined(void) {
  struct Conn c;
  pthread_t t;
  conn_init(&c);
  pthread_create(&t, 0, worker, &c);
  c.state = 2;                         //EXPECT UNGUARDED_ACCESS
  pthread_join(t, 0);
  c.state = 3;
  conn_destroy(&c);
}
void not_joined(void) {
  struct Conn c;
  pthread_t t;
  conn_init(&c);
  pthread_create(&t, 0, worker, &c);
  conn_destroy(&c);                    //EXPECT NOT_UNSHARED
  return;                              //EXPECT LENT_TO_THREAD
}
void one_of_two(void) {
  struct Conn c;
  pthread_t t, u;
  conn_init(&c);
  pthread_create(&t, 0, worker, &c);
  pthread_create(&u, 0, worker, &c);
  pthread_join(t, 0);
  conn_destroy(&c);                    //EXPECT NOT_UNSHARED
  pthread_join(u, 0);
  conn_destroy(&c);
}
// The first thread's handle is overwritten: joining `t` joins the second only.
void handle_lost(void) {
  struct Conn c;
  pthread_t t;
  conn_init(&c);
  pthread_create(&t, 0, worker, &c);
  pthread_create(&t, 0, worker, &c);
  pthread_join(t, 0);
  conn_destroy(&c);                    //EXPECT NOT_UNSHARED
  return;                              //EXPECT LENT_TO_THREAD
}
void joined_on_one_path(int x) {
  struct Conn c;
  pthread_t t;
  conn_init(&c);
  pthread_create(&t, 0, worker, &c);
  if (x) pthread_join(t, 0);
  conn_destroy(&c);                    //EXPECT NOT_UNSHARED
  return;                              //EXPECT LENT_TO_THREAD
}
void pool(void) {
  struct Conn c;
  pthread_t t[4];
  conn_init(&c);
  for (int i = 0; i < 4; i++) pthread_create(&t[i], 0, worker, &c);
  for (int i = 0; i < 4; i++) pthread_join(t[i], 0);
  conn_destroy(&c);
}
void pool_joined_in_part(void) {
  struct Conn c;
  pthread_t t[4];
  conn_init(&c);
  for (int i = 0; i < 4; i++) pthread_create(&t[i], 0, worker, &c);
  for (int i = 0; i < 3; i++) pthread_join(t[i], 0);
  conn_destroy(&c);                    //EXPECT NOT_UNSHARED
  return;                              //EXPECT LENT_TO_THREAD
}

// A caller does not have to be under `@threadsafe`, and a call through a pointer has no caller to
// check.
void (*destroyer)(struct Conn *c);     // @confined
void by_pointer(void) {
  destroyer = conn_destroy;            //EXPECT NOT_UNSHARED
}

// A plain local whose address a thread has is followed the same way.
void local_number(void) {
  int n = 0;
  pthread_t t;
  pthread_create(&t, 0, worker, &n);
  n++;                                 //EXPECT LENT_TO_THREAD
  pthread_join(t, 0);
  n++;
}
// Every thread gets the same `i`, and the loop goes on reading and writing it.
void same_number_for_all(void) {
  pthread_t t[4];
  int i;
  for (i = 0; i < 4; i++)              //EXPECT LENT_TO_THREAD
    pthread_create(&t[i], 0, worker, &i);  //EXPECT LENT_TO_THREAD
  return;                              //EXPECT LENT_TO_THREAD
//EXPECT LENT_TO_THREAD@151
}
void a_number_each(void) {
  pthread_t t[4];
  int arg[4];
  for (int i = 0; i < 4; i++) {
    arg[i] = i;
    pthread_create(&t[i], 0, worker, &arg[i]);
  }
  for (int i = 0; i < 4; i++) pthread_join(t[i], 0);
  arg[0] = 1;
}

// Whoever is given an object can reach what it points to.
struct Args { struct Conn *conn; };
void inside_another(void) {
  struct Conn c;
  struct Args a;
  pthread_t t;
  a.conn = &c;
  c.state = 1;
  pthread_create(&t, 0, worker, &a);
  c.state = 2;                         //EXPECT UNGUARDED_ACCESS
  pthread_join(t, 0);
}
void in_initializer(void) {
  struct Conn c;
  struct Args a = { &c };
  pthread_t t;
  pthread_create(&t, 0, worker, &a);
  c.state = 2;                         //EXPECT UNGUARDED_ACCESS
  pthread_join(t, 0);
}
void in_array(void) {
  struct Conn c;
  void *a[1];
  pthread_t t;
  a[0] = &c;
  pthread_create(&t, 0, worker, a);
  c.state = 2;                         //EXPECT UNGUARDED_ACCESS
  pthread_join(t, 0);
}
