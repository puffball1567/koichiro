// @threadsafe file
// WHERE THE LOCK IS HELD, followed through every way control moves: conditions, `break`,
// `continue`, `goto`, the next iteration of a loop, and a pointer that comes to designate another
// object. And accesses that do not go through a plain variable, where no lock can be matched.
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
struct S {
  pthread_mutex_t lock;
  // @guarded_by(lock)
  int n;
  // @guarded_by(lock)
  struct S *next;
};
// @confined
struct Outer { struct S *s; struct S in; };
extern struct S *get(void);

int conditions(struct S *s) {
  if (s->n) return 1;                  //EXPECT UNGUARDED_ACCESS
  if (s && s->n) return 1;             //EXPECT UNGUARDED_ACCESS
  switch (s->n) {                      //EXPECT UNGUARDED_ACCESS
    case 1: return 1;
  }
  return 0;
}
void first_test(struct S *s) {
  while (s->n) {                       //EXPECT UNGUARDED_ACCESS
    pthread_mutex_lock(&s->lock);
    s->n--;
    pthread_mutex_unlock(&s->lock);
  }
}
void after_break(struct S *s, int x) {
  pthread_mutex_lock(&s->lock);
  while (1) {
    pthread_mutex_unlock(&s->lock);
    if (x) break;
    pthread_mutex_lock(&s->lock);
  }
  s->n++;                              //EXPECT UNGUARDED_ACCESS
}
void held_at_break(struct S *s, int x) {
  while (1) {
    pthread_mutex_lock(&s->lock);
    if (x) break;
    pthread_mutex_unlock(&s->lock);
  }
  s->n++;
  pthread_mutex_unlock(&s->lock);
}
void next_iteration(struct S *s, int k) {
  pthread_mutex_lock(&s->lock);
  while (k--) {
    s->n++;                            //EXPECT UNGUARDED_ACCESS
    pthread_mutex_unlock(&s->lock);    //EXPECT UNLOCK_WITHOUT_LOCK
  }
  return;                              //EXPECT LOCK_LEAKED
}
void locked_again(struct S *s, int k) {
  while (k--) {
    pthread_mutex_lock(&s->lock);      //EXPECT DOUBLE_LOCK
    if (k == 3) continue;
    pthread_mutex_unlock(&s->lock);
  }
  return;                              //EXPECT LOCK_LEAKED
}
// The pointer is gone while the lock is held: nothing can release it any more.
void lost(struct S *s, struct S *t) {
  pthread_mutex_lock(&s->lock);
  s = t;
  return;                              //EXPECT LOCK_LEAKED
}
void twice_through_alias(struct S *s) {
  struct S *t = s;
  pthread_mutex_lock(&s->lock);
  pthread_mutex_lock(&t->lock);        //EXPECT DOUBLE_LOCK
  pthread_mutex_unlock(&s->lock);
}
void jumps(struct S *s, int x) {
  pthread_mutex_lock(&s->lock);
  if (x) {
    pthread_mutex_unlock(&s->lock);
    goto out;
  }
  s->n++;
  pthread_mutex_unlock(&s->lock);
out:
  s->n++;                              //EXPECT UNGUARDED_ACCESS
}
void another_object(struct S *s, struct S *t) {
  struct S *first = s;
  pthread_mutex_lock(&s->lock);
  s = t;
  s->n++;                              //EXPECT UNGUARDED_ACCESS
  first->n++;
  pthread_mutex_unlock(&first->lock);
}
void released_through_alias(struct S *s) {
  struct S *t = s;
  pthread_mutex_lock(&s->lock);
  t->n++;
  pthread_mutex_unlock(&t->lock);
  s->n++;                              //EXPECT UNGUARDED_ACCESS
}
void hand_over_hand(struct S *s) {
  pthread_mutex_lock(&s->lock);
  while (s->next) {
    struct S *nx = s->next;
    pthread_mutex_lock(&nx->lock);
    pthread_mutex_unlock(&s->lock);
    s = nx;
    s->n++;
  }
  pthread_mutex_unlock(&s->lock);
}
void not_a_variable(struct Outer *o, struct S *v, struct S **w, int i) {
  o->s->n = 1;                         //EXPECT UNGUARDED_ACCESS
  o->in.n = 1;                         //EXPECT UNGUARDED_ACCESS
  v[i].n = 1;                          //EXPECT UNGUARDED_ACCESS
  (*w)->n = 1;                         //EXPECT UNGUARDED_ACCESS
  get()->n = 1;                        //EXPECT UNGUARDED_ACCESS
}
void through_a_pointer(struct Outer *o) {
  struct S *s = o->s;
  pthread_mutex_lock(&s->lock);
  s->n = 1;
  (*s).n = 2;
  pthread_mutex_unlock(&s->lock);
}
int nested_expressions(struct S *s, int k) {
  k ? s->n : 0;                        //EXPECT UNGUARDED_ACCESS
  return !(k && s->n);                 //EXPECT UNGUARDED_ACCESS
}
void unreachable(struct S *s) {
  if (0) s->n = 1;
}
