// @threadsafe file
// A LOCK REACHED THROUGH A FIELD OR AN ELEMENT (`o->s->lock`, `v[i].lock`). It is the same lock
// at the access as long as the path leads to the same object: not after the index or the pointer
// was assigned, and, for a pointer field that is not `@set_once`, not after a call.
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
extern void anything(void);
struct S {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  int n;
};
// @confined
struct Outer {
  struct S *s;
  struct S in;
  // @set_once
  struct S *fixed;
};
void through_pointer(struct Outer *o) {
  pthread_mutex_lock(&o->s->lock);
  o->s->n++;
  pthread_mutex_unlock(&o->s->lock);
  o->s->n++;                           //EXPECT UNGUARDED_ACCESS
}
void embedded(struct Outer *o) {
  pthread_mutex_lock(&o->in.lock);
  o->in.n++;
  anything();
  o->in.n++;
  o->s->n++;                           //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&o->in.lock);
}
void element(struct S *v, int i, int j) {
  pthread_mutex_lock(&v[i].lock);
  v[i].n++;
  v[j].n++;                            //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&v[i].lock);
}
void index_changes(struct S *v, int i) {
  pthread_mutex_lock(&v[i].lock);
  i++;
  v[i].n++;                            //EXPECT UNGUARDED_ACCESS
  return;                              //EXPECT LOCK_LEAKED
}
void field_changes(struct Outer *o, struct S *t) {
  struct S *first = o->s;
  pthread_mutex_lock(&first->lock);
  o->s = t;
  o->s->n++;                           //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&first->lock);
}
void changed_through_alias(struct Outer *o, struct Outer *p, struct S *t) {
  pthread_mutex_lock(&o->s->lock);
  p->s = t;
  o->s->n++;                           //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&o->s->lock);   //EXPECT UNLOCK_WITHOUT_LOCK
}
void after_call(struct Outer *o) {
  pthread_mutex_lock(&o->s->lock);
  anything();
  o->s->n++;                           //EXPECT UNGUARDED_ACCESS
  pthread_mutex_unlock(&o->s->lock);   //EXPECT UNLOCK_WITHOUT_LOCK
}
void after_call_fixed(struct Outer *o) {
  pthread_mutex_lock(&o->fixed->lock);
  anything();
  o->fixed->n++;
  pthread_mutex_unlock(&o->fixed->lock);
}
void taken_first(struct Outer *o) {
  struct S *s = o->s;
  pthread_mutex_lock(&s->lock);
  anything();
  s->n++;
  pthread_mutex_unlock(&s->lock);
}
// The index can change through a pointer to it, so nothing says which lock this is. A lock that
// cannot be identified is reported, not passed over: it could be leaked or taken twice unseen.
void index_by_address(struct S *v, int i) {
  int *q = &i;
  pthread_mutex_lock(&v[i].lock);      //EXPECT LOCK_NOT_FOLLOWED
  *q = 2;
  v[i].n++;                            //EXPECT UNGUARDED_ACCESS
}
extern struct S *get(void);
void from_a_call(void) {
  pthread_mutex_lock(&get()->lock);    //EXPECT LOCK_NOT_FOLLOWED
}
