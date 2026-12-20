// @threadsafe file
// THE LOCK IS NOT BESIDE THE FIELD: a global, a lock class, or a member of another struct. And
// the functions that run with the lock already held, by contract.
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);

pthread_mutex_t table_lock;
static pthread_mutex_t disk;           // @lock_class(disk_table)

struct Entry {
  // @guarded_by(table_lock)
  int refs;
  // @guarded_by(disk_table)
  int sector;
};
void global_held(struct Entry *e) {
  pthread_mutex_lock(&table_lock);
  e->refs++;
  pthread_mutex_unlock(&table_lock);
}
void global_not_held(struct Entry *e) {
  e->refs++;                           //EXPECT UNGUARDED_ACCESS
}
void class_held(struct Entry *e) {
  pthread_mutex_lock(&disk);
  e->sector = 1;
  e->refs = 1;                         //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&disk);
}

struct Group { pthread_mutex_t lock; };
struct Member { int score; };
// @guarded_by(m->score: g->lock)
void other_struct_held(struct Group *g, struct Member *m) {
  pthread_mutex_lock(&g->lock);
  m->score++;
  pthread_mutex_unlock(&g->lock);
}
// @guarded_by(m->score: g->lock)
void other_struct_not_held(struct Group *g, struct Member *m) {
  m->score++;                          //EXPECT UNGUARDED_ACCESS
}

struct Queue {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  int len;
};
// The caller holds the lock: for the whole call, or until it is released here.
// @requires_lock(q->lock)   //EXPECT REQUIRES_LOCK
void grow(struct Queue *q) { q->len++; }
// @requires_lock(table_lock)   //EXPECT REQUIRES_LOCK
void ref(struct Entry *e) { e->refs++; }
// @releases(q->lock)
void finish(struct Queue *q) {
  q->len++;
  pthread_mutex_unlock(&q->lock);
  q->len++;                            //EXPECT UNGUARDED_ACCESS
}
void callers(struct Queue *q) {
  pthread_mutex_lock(&q->lock);
  grow(q);
  pthread_mutex_unlock(&q->lock);
  grow(q);                             //EXPECT REQUIRED_LOCK_NOT_HELD
}
