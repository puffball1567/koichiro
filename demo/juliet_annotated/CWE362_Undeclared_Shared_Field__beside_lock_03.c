// @threadsafe file
/* STATE B — the field is declared honestly, and the access still holds no lock: the finding
   becomes the race itself, UNGUARDED_ACCESS. */
/* CWE: 362 Race Condition (unsynchronised access to shared data) */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef struct {
    pthread_mutex_t lock;
    // @guarded_by(lock)
    int data;
} counter;
void CWE362_Undeclared_Shared_Field__beside_lock_03_bad(counter *c)
{
    /* POTENTIAL FLAW: read-modify-write with no lock held */
    c->data++;
}
