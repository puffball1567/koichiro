// @threadsafe file
/* STATE C — the write moves to the function that sets the object up, which declares that no other
   thread can reach it yet; later reads need no lock. GREEN. */
/* CWE: 362 Race Condition — fixed by writing before the object is shared. */
typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
typedef struct {
    pthread_mutex_t lock;
    // @set_once
    int id;
} conn;
// @unshared(c)
void conn_init(conn *c, int id)
{
    c->id = id;
}
int CWE362_Set_Once_Written__after_sharing_04_good(conn *c)
{
    return c->id;
}
