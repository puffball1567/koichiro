// @threadsafe file
/* STATE A — struct entry holds no lock and nothing says how it is protected. koichiro asks:
   UNDECLARED_SHARED_DATA. Progression: undeclared -> declared by a lock section, one access left
   outside the lock -> every access under it. */
/* CWE: 362 Race Condition (unsynchronised access to shared data) */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
pthread_mutex_t table_lock;
struct entry { int refs; };
void entry_get(struct entry *e)
{
    pthread_mutex_lock(&table_lock);
    e->refs++;
    pthread_mutex_unlock(&table_lock);
}
void CWE362_Undeclared_Shared_Data__lock_elsewhere_05_bad(struct entry *e)
{
    /* POTENTIAL FLAW: the same counter, with no lock held */
    e->refs--;
}
