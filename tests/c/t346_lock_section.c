// @threadsafe file
// DATA WHOSE STRUCT HOLDS NO LOCK. Nothing in the struct says that it is shared, so in a
// `@threadsafe` scope it is asked about: UNDECLARED_SHARED_DATA, once for each type and function.
// `@lock_start(lock)` .. `@lock_end(lock)` around the code that works under a lock declares what that
// code uses to be protected by it — there, where the lock has to be held, and everywhere else in
// the file. `@lock_start(name: lock)` gives the protection a name other files can use. `@confined` declares that one thread at a time uses an object of the struct.
typedef struct { int dummy; } pthread_mutex_t;
typedef unsigned long pthread_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern void *worker(void *arg);

pthread_mutex_t table_lock;
pthread_mutex_t other_lock;

struct Plain { int a; int b; };
void undeclared(struct Plain *p) {
  p->a = 1;                            //EXPECT UNDECLARED_SHARED_DATA
  p->b = 2;
}

struct Entry { int refs; int size; int note; };
int total;
void in_section(struct Entry *e) {
  // @lock_start(table_lock)
  pthread_mutex_lock(&table_lock);
  e->refs++;
  e->size = total;
  pthread_mutex_unlock(&table_lock);
  e->refs--;                           //EXPECT UNGUARDED_ACCESS
  // @lock_end(table_lock)
}
void elsewhere(struct Entry *e) {
  e->refs++;                           //EXPECT UNGUARDED_ACCESS
  total = 0;                           //EXPECT UNGUARDED_ACCESS
}
void elsewhere_held(struct Entry *e) {
  pthread_mutex_lock(&table_lock);
  e->refs++;
  total++;
  pthread_mutex_unlock(&table_lock);
}
void in_no_section(struct Entry *e) {
  e->note = 1;                         //EXPECT UNDECLARED_SHARED_DATA
}

// Two sections that name different locks for one field protect nothing.
struct Split { int n; };
void split_one(struct Split *s) {
  // @lock_start(table_lock)
  pthread_mutex_lock(&table_lock);
  s->n++;                              //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&table_lock);
  // @lock_end(table_lock)
}
void split_two(struct Split *s) {
  // @lock_start(other_lock)
  pthread_mutex_lock(&other_lock);
  s->n++;                              //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&other_lock);
  // @lock_end(other_lock)
}

// The lock can be a member of another object.
struct Pool { pthread_mutex_t lock; };
struct Item { int used; };
void pool_take(struct Pool *pool, struct Item *it) {
  // @lock_start(pool->lock)
  pthread_mutex_lock(&pool->lock);
  it->used = 1;
  pthread_mutex_unlock(&pool->lock);
  // @lock_end(pool->lock)
}
void pool_peek(struct Item *it) {
  it->used = 0;                        //EXPECT UNGUARDED_ACCESS
}

// @confined
struct Job { int step; struct Job *next; };
struct Work {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  struct Job *head;
};
void job_step(struct Job *j) { j->step++; }
void job_hand_over(struct Work *w, struct Job *j) {
  j->step = 0;
  pthread_mutex_lock(&w->lock);
  j->next = w->head;
  w->head = j;
  pthread_mutex_unlock(&w->lock);
  j->step = 1;                         //EXPECT CONFINED_SHARED
}
// Given to a thread, an object made here comes back when the thread is joined.
extern int pthread_join(pthread_t t, void **ret);
void job_lent(void) {
  struct Job job[2], one;
  pthread_t t[2], u;
  for (int i = 0; i < 2; i++) {
    job[i].step = i;
    pthread_create(&t[i], 0, worker, &job[i]);
  }
  for (int i = 0; i < 2; i++) pthread_join(t[i], 0);
  job[0].step = 5;
  pthread_create(&u, 0, worker, &one);
  one.step = 1;                        //EXPECT CONFINED_SHARED
  pthread_join(u, 0);
  one.step = 2;
}
void job_to_thread(struct Job *j) {
  pthread_t t;
  pthread_create(&t, 0, worker, j);    //EXPECT CONFINED_SHARED
}

// Variables every thread can reach are asked about in the same way.
int counter;
void count(void) {
  counter++;                           //EXPECT UNDECLARED_SHARED_DATA
}
int verbose;                           // @set_once
const int limit = 3;
_Atomic int hits;
static __thread int depth;
int reads(void) { hits++; depth++; return verbose + limit; }

// An object of this function's own is nobody else's.
int own(void) {
  struct Plain p;
  p.a = 1;
  p.b = 2;
  return p.a + p.b;
}

// Sections may overlap; the name says which one ends. What is used where two overlap is not
// assigned to either lock by guessing.
struct Over { int x; int y; int both; };
void overlap(struct Over *o) {
  // @lock_start(first: table_lock)
  pthread_mutex_lock(&table_lock);
  o->x++;
  // @lock_start(second: other_lock)
  pthread_mutex_lock(&other_lock);
  o->both++;                           //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&table_lock);
  // @lock_end(first)
  o->y++;
  pthread_mutex_unlock(&other_lock);
  // @lock_end(second)
}
