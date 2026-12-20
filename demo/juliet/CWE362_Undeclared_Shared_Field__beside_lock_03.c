// @threadsafe file
/* STATE A — `data` sits beside a lock and nothing says whether the lock protects it. koichiro
   does not guess: UNDECLARED_SHARED_FIELD. Progression: undeclared -> declared, still racing ->
   locked. */
/* CWE: 362 Race Condition (unsynchronised access to shared data) */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef struct { pthread_mutex_t lock; int data; } counter;
void CWE362_Undeclared_Shared_Field__beside_lock_03_bad(counter *c)
{
    /* POTENTIAL FLAW: read-modify-write with no lock held */
    c->data++;
}
