// @threadsafe file
// A FIELD BESIDE A LOCK, WITH NOTHING DECLARED ABOUT IT. Whether `n` may be touched without
// `lock` is something only the author knows. Passing over it would call a data race clean, so in
// a `@threadsafe` scope it is UNDECLARED_SHARED_FIELD until the field is declared:
// `@guarded_by(lock)`, or `@set_once` for one written before the object is shared. A function
// that runs while no other thread can reach the object declares `@unshared(s)`.
typedef struct { int dummy; } pthread_mutex_t;
typedef struct { int dummy; } pthread_cond_t;
typedef unsigned long pthread_t;
extern int pthread_mutex_init(pthread_mutex_t *m, void *attr);
extern int pthread_mutex_destroy(pthread_mutex_t *m);
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
extern int pthread_cond_signal(pthread_cond_t *c);
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern void print(const char *s);
extern void fill(char *s);
extern void *worker(void *arg);

struct Plain { pthread_mutex_t lock; int n; };

void race(struct Plain *s) {
  s->n++;                              //EXPECT UNDECLARED_SHARED_FIELD
}
// Held or not, koichiro does not guess that this lock is the one meant for `n`.
void undeclared_under_lock(struct Plain *s) {
  pthread_mutex_lock(&s->lock);
  s->n++;                              //EXPECT UNDECLARED_SHARED_FIELD
  pthread_mutex_unlock(&s->lock);
}
int in_condition(struct Plain *s) {
  if (s->n) return 1;                  //EXPECT UNDECLARED_SHARED_FIELD
  return (int)sizeof(s->n);            // not evaluated
}

struct Conn {
  pthread_mutex_t lock;
  pthread_cond_t ready;                // a synchronisation object needs no declaration
  _Atomic int hits;                    // nor does an atomic
  const int kind;                      // nor a const
  // @guarded_by(lock)
  int state;
  // @set_once
  int id;
  // @set_once
  char name[16];
};

// Before the object is shared: no lock, and the `@set_once` fields are written here.
// @unshared(c)
void conn_init(struct Conn *c, int id) {
  pthread_mutex_init(&c->lock, 0);
  c->state = 0;
  c->id = id;
  fill(c->name);
}
// After it no longer is.
// @unshared(c)
void conn_destroy(struct Conn *c) {
  c->state = -1;
  pthread_mutex_destroy(&c->lock);
}
int conn_use(struct Conn *c) {
  c->hits++;
  pthread_cond_signal(&c->ready);
  print(c->name);
  pthread_mutex_lock(&c->lock);
  c->state = c->id;
  pthread_mutex_unlock(&c->lock);
  return c->id + c->kind + c->name[0];
}
void set_once_written(struct Conn *c) {
  c->id = 3;                           //EXPECT SET_ONCE_WRITTEN
  c->name[0] = 'x';                    //EXPECT SET_ONCE_WRITTEN
  fill(c->name);                       //EXPECT SET_ONCE_WRITTEN
}

// `@unshared` ends where the object is handed to a thread. The callers rely on it after the
// function returns, so a function that hands the object out may not declare it.
// @unshared(c)
void started(struct Conn *c) {
  pthread_t t;
  c->state = 1;
  pthread_create(&t, 0, worker, c);
  c->state = 2;                        //EXPECT UNGUARDED_ACCESS
  return;                              //EXPECT NOT_UNSHARED
}
pthread_mutex_t current_lock;
struct Conn *current;                  // @guarded_by(current_lock)
// @unshared(c)
void published(struct Conn *c) {
  c->state = 1;
  pthread_mutex_lock(&current_lock);
  current = c;
  pthread_mutex_unlock(&current_lock);
  c->state = 2;                        //EXPECT UNGUARDED_ACCESS
  return;                              //EXPECT NOT_UNSHARED
}
// It is about the object, not the variable.
// @unshared(c)
void other_object(struct Conn *c, struct Conn *d) {
  c = d;
  c->state = 2;                        //EXPECT UNGUARDED_ACCESS
  return;                              //EXPECT NOT_UNSHARED
}
