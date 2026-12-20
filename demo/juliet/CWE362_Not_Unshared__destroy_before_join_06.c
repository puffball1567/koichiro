// @threadsafe file
/* STATE A — conn_destroy writes the object without a lock while the worker may still use it, and
   nothing is declared: UNDECLARED_SHARED_FIELD. Progression: undeclared -> destroy declares that
   it needs the object to itself -> destroyed after the join. */
/* CWE: 362 Race Condition (object torn down while another thread uses it) */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef unsigned long pthread_t;
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern int pthread_join(pthread_t t, void **ret);
extern void *worker(void *arg);
struct conn { pthread_mutex_t lock; int state; };
void conn_init(struct conn *c) { c->state = 0; }
void conn_destroy(struct conn *c) { c->state = -1; }
void CWE362_Not_Unshared__destroy_before_join_06_bad(void)
{
    struct conn c;
    pthread_t t;
    conn_init(&c);
    pthread_create(&t, 0, worker, &c);
    /* POTENTIAL FLAW: the worker has not been joined */
    conn_destroy(&c);
    pthread_join(t, 0);
}
