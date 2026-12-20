// @threadsafe file
/* STATE C — each thread gets an element of its own, and the array is used again only after every
   thread has been joined. GREEN. */
/* CWE: 362 Race Condition — fixed by giving each thread its own argument. */
typedef struct { int dummy; } pthread_mutex_t;
typedef unsigned long pthread_t;
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern int pthread_join(pthread_t t, void **ret);
extern void *worker(void *arg);
int CWE362_Lent_To_Thread__loop_variable_07_good(void)
{
    pthread_t t[4];
    int arg[4];
    for (int i = 0; i < 4; i++) {
        arg[i] = i;
        pthread_create(&t[i], 0, worker, &arg[i]);
    }
    for (int i = 0; i < 4; i++)
        pthread_join(t[i], 0);
    return arg[0];
}
