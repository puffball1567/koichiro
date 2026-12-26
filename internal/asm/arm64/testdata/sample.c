typedef __SIZE_TYPE__ size_t;
void free(void *);
void *malloc(size_t);
extern int table[];
static int calls;

double sum(double *a, int n) {
  double r = 0.5;
  for (int i = 0; i < n; i++) r += a[i] * 1.25;
  return r;
}

int dot(int *p, int n) {
  int t = 0;
  for (int i = 0; i < n; i++) t += p[i] * table[i];
  calls += t;
  return t;
}

void *make(size_t n) {
  char *p = malloc(n + 8);
  if (!p) return 0;
  for (size_t i = 0; i < n; i++) p[i] = (char)(i * 3);
  __atomic_fetch_add(&calls, 1, __ATOMIC_SEQ_CST);
  return p;
}

int swap(int *p, int a, int b) {
  return __atomic_compare_exchange_n(p, &a, b, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
}

void drop(void *p, int c) {
  if (c & 4) free(p);
}
