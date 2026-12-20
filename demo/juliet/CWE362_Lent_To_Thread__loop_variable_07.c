// @threadsafe file
/* STATE A — each thread is given the address of the loop variable. Nothing needs declaring:
   koichiro follows who has it and reports LENT_TO_THREAD. */
/* CWE: 362 Race Condition (loop variable shared with the threads the loop starts) */
typedef struct { int dummy; } pthread_mutex_t;
typedef unsigned long pthread_t;
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);
extern int pthread_join(pthread_t t, void **ret);
extern void *worker(void *arg);
void CWE362_Lent_To_Thread__loop_variable_07_bad(void)
{
    pthread_t t[4];
    int i;
    for (i = 0; i < 4; i++)
        /* POTENTIAL FLAW: every thread reads i while the loop goes on changing it */
        pthread_create(&t[i], 0, worker, &i);
    for (i = 0; i < 4; i++)
        pthread_join(t[i], 0);
}
