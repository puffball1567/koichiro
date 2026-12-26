#include <pthread.h>

// @threadsafe
// @spatial
// @initcheck

static pthread_mutex_t m = PTHREAD_MUTEX_INITIALIZER;

// @counted_by(a: n)
// @spatial
int sum(const int *a, int n) {
  int s = 0;
  for (int i = 0; i < n; i++) s += a[i];
  return s;
}

// @initcheck
int uninitialised(int c) {
  int x;
  if (c) x = 1;
  switch (c) {
  case 1:
  case 2: x = 3; break;
  default: break;
  }
  return x;
}

// @threadsafe
void locked(int *p) {
  pthread_mutex_lock(&m);
  *p = 1;
  pthread_mutex_unlock(&m);
}
