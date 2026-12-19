typedef struct { int dummy; } pthread_mutex_t;
extern int pthread_mutex_lock(pthread_mutex_t *m);
extern int pthread_mutex_unlock(pthread_mutex_t *m);
struct entry { int refs; };
extern pthread_mutex_t table_lock;
extern pthread_mutex_t other_lock;
