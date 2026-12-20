// @threadsafe file
/* STATE C — the object is torn down after the join, which is where it stops being shared. GREEN. */
/* CWE: 362 Race Condition — fixed by joining the worker first. */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef unsigned long pthread_t;
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern int pthread_join(pthread_t t, void **ret);
extern void *worker(void *arg);
struct conn {
    pthread_mutex_t lock;
    // @guarded_by(lock)
    int state;
};
// @unshared(c)
void conn_init(struct conn *c) { c->state = 0; }
// @unshared(c)
void conn_destroy(struct conn *c) { c->state = -1; }
void CWE362_Not_Unshared__destroy_before_join_06_good(void)
{
    struct conn c;
    pthread_t t;
    conn_init(&c);
    pthread_create(&t, 0, worker, &c);
    pthread_join(t, 0);
    conn_destroy(&c);
}
