// @threadsafe file
/* STATE C — every access holds the lock the section declares. GREEN. */
/* CWE: 362 Race Condition — fixed by holding the declared lock. */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
pthread_mutex_t table_lock;
struct entry { int refs; };
void entry_get(struct entry *e)
{
    // @lock_start(table_lock)
    pthread_mutex_lock(&table_lock);
    e->refs++;
    pthread_mutex_unlock(&table_lock);
    // @lock_end(table_lock)
}
void CWE362_Undeclared_Shared_Data__lock_elsewhere_05_good(struct entry *e)
{
    pthread_mutex_lock(&table_lock);
    e->refs--;
    pthread_mutex_unlock(&table_lock);
}
