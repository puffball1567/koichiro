// @threadsafe file
// A `@confined` VARIABLE IS USED BY ONE THREAD. That is checked against the calls: a function runs
// on the thread that calls it, and a function that a thread is started with, or whose address is
// taken, can run on another. CONFINED_SHARED when more than one of them reaches the variable.
typedef unsigned long pthread_t;
extern int pthread_create(pthread_t *t, void *attr, void *(*fn)(void *), void *arg);

static int ui_state;                   // @confined
static int worker_state;               // @confined
static int both;                       // @confined
static int many;                       // @confined

static void helper(void) { worker_state++; }
static void *worker(void *arg) {
  worker_state = 0;
  helper();
  both++;                              //EXPECT CONFINED_SHARED
  return arg;
}
static void *pool_worker(void *arg) {
  many++;                              //EXPECT CONFINED_SHARED
  return arg;
}
void ui(void) {
  pthread_t t, p;
  ui_state++;
  both++;                              //EXPECT CONFINED_SHARED
  pthread_create(&t, 0, worker, 0);
  for (int i = 0; i < 4; i++) pthread_create(&p, 0, pool_worker, 0);
}
