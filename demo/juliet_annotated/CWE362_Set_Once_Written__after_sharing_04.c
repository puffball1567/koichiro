// @threadsafe file
/* STATE B — `id` is declared written once, before sharing, but this function does not run before
   sharing: SET_ONCE_WRITTEN. The declaration is checked, not trusted. */
/* CWE: 362 Race Condition (write to data other threads read without a lock) */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef struct {
    pthread_mutex_t lock;
    // @set_once
    int id;
} conn;
void CWE362_Set_Once_Written__after_sharing_04_bad(conn *c, int id)
{
    /* POTENTIAL FLAW: other threads may already be reading id */
    c->id = id;
}
