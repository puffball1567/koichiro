//ARGS --target=aarch64-linux-gnu
// Statements for arm64.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
typedef unsigned long size_t;
typedef unsigned long u64;
void *malloc(size_t n);
void free(void *p);
#define LOST "x0", "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x8", "x9", "x10", "x11", "x12", "x13", "x14", "x15", "x16", \
  "x17", "x18", "x30", "v0", "v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15", \
  "v16", "v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24", "v25", "v26", "v27", "v28", "v29", "v30", "v31", "memory", "cc"

void good_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  __asm__ volatile("str wzr, %0" : "=m"(*p));
  free(p);
}
void good_use_by_address(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  __asm__ volatile("str wzr, [%0]" : : "r"(p) : "memory");
  free(p);
}
void bad_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("str wzr, %0" : "=m"(*p)); //EXPECT USE_AFTER_FREE 'p'
}
void bad_use_by_address(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("str wzr, [%0]" : : "r"(p) : "memory"); //EXPECT USE_AFTER_FREE 'p'
}
void bad_use_plain(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  *p = 0; //EXPECT USE_AFTER_FREE 'p'
}

void good_copy(void) {
  int *q, *p = malloc(4); // @owns(m)
  __asm__("mov %0, %1" : "=r"(q) : "r"(p));
  free(q);
}
void bad_copy(void) {
  int *q, *p = malloc(4); // @owns(m)
  __asm__("mov %0, %1" : "=r"(q) : "r"(p));
  free(q);
  free(p); //EXPECT DOUBLE_FREE 'p'
}

void good_release(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("mov x0, %0; bl free" : : "r"(p) : LOST);
}
void bad_release(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("mov x0, %0; bl free" : : "r"(p) : LOST);
  free(p); //EXPECT DOUBLE_FREE 'p'
}

int good_bounds(void) { int x, a[4] = {0}; __asm__("ldr %w0, [%1, #12]" : "=r"(x) : "r"(a)); return x; }
int bad_bounds(void) {
  int x, a[4] = {0};
  __asm__("ldr %w0, [%1, #16]" : "=r"(x) : "r"(a)); //EXPECT INAPPROPRIATE_BOUND '4'
  return x;
}

void good_register(void) { __asm__("mov x9, #1" : : : "x9"); }
void bad_register(void) { __asm__("mov x9, #1" : :); } //EXPECT ASM_UNDECLARED_CLOBBER x9
int good_flags(int a, int b) {
  int r;
  __asm__("cmp %w1, %w2; cset %w0, lt" : "=r"(r) : "r"(a), "r"(b) : "cc");
  return r;
}
int bad_flags(int a, int b) {
  int r;
  __asm__("cmp %w1, %w2; cset %w0, lt" : "=r"(r) : "r"(a), "r"(b)); //EXPECT ASM_UNDECLARED_CLOBBER flags
  return r;
}

void good_yield(const volatile int *flag) { while (*flag) __asm__ volatile("yield"); }
void good_barrier(void) { //SPARE memory
  __asm__ volatile("dmb ish" : : : "memory");
  __asm__ volatile("dmb ishld" : : : "memory");
}
u64 good_counter(void) { u64 r; __asm__ volatile("mrs %0, cntvct_el0" : "=r"(r)); return r; }

int good_cas(int *p, int old, int new) { //SPARE memory
  __asm__ volatile(".arch_extension lse; casal %w0, %w2, %1" : "+r"(old), "+Q"(*p) : "r"(new) : "memory");
  return old;
}

u64 good_rev(u64 x) { __asm__("rev %0, %0" : "+r"(x)); return x; }
u64 bad_rev(u64 x) { __asm__ volatile("rev %0, %0" : : "r"(x)); return x; } //EXPECT ASM_UNDECLARED_CLOBBER 'x'

u64 good_adc(u64 low, u64 high, u64 a, u64 b) {
  __asm__("adds %0, %0, %2; adc %1, %1, %3" : "+&r"(low), "+r"(high) : "r"(a), "r"(b) : "cc");
  return low ^ high;
}
u64 bad_adc(u64 low, u64 high, u64 a, u64 b) {
  __asm__("adds %0, %0, %2; adc %1, %1, %3" : "+&r"(low), "+r"(high) : "r"(a), "r"(b)); //EXPECT ASM_UNDECLARED_CLOBBER flags
  return low ^ high;
}

void good_neon(int *to, const int *from) {
  __asm__ volatile("ldr q0, [%1]; str q0, [%0]" : : "r"(to), "r"(from) : "v0", "memory");
}
void bad_neon(int *to, const int *from) {
  __asm__ volatile("ldr q0, [%1]; str q0, [%0]" : : "r"(to), "r"(from) : "memory"); //EXPECT ASM_UNDECLARED_CLOBBER v0
}
int good_neon_bounds(void) {
  int x, a[4] = {0};
  __asm__("ld1 {v0.4s}, [%1]; umov %w0, v0.s[0]" : "=r"(x) : "r"(a) : "v0");
  return x;
}
int bad_neon_bounds(void) {
  int x, a[3] = {0};
  __asm__("ld1 {v0.4s}, [%1]; umov %w0, v0.s[0]" : "=r"(x) : "r"(a) : "v0"); //EXPECT INAPPROPRIATE_BOUND the buffer
  return x;
}

void good_clear(void) {
  long a[2];
  __asm__ volatile("stp xzr, xzr, [%0]" : : "r"(a) : "memory");
}
void bad_clear(void) {
  long a[1];
  __asm__ volatile("stp xzr, xzr, [%0]" : : "r"(a) : "memory"); //EXPECT INAPPROPRIATE_BOUND the buffer
}

long bad_system_call(long fd, const void *text, size_t n) {
  register long x8 __asm__("x8") = 64;
  register long x0 __asm__("x0") = fd;
  register const void *x1 __asm__("x1") = text;
  register size_t x2 __asm__("x2") = n;
  __asm__ volatile("svc #0" : "+r"(x0) : "r"(x8), "r"(x1), "r"(x2) : "memory", "cc"); //EXPECT UNSUPPORTED_CONSTRUCT it calls the system
  return x0;
}
long write(int fd, const void *text, size_t n);
long good_system_call(int fd, const void *text, size_t n) { return write(fd, text, n); }

int good_goto(int n) {
  __asm__ goto("cbz %w0, %l[zero]" : : "r"(n) : : zero);
  return 1;
zero:
  return 0;
}
int bad_goto(int n) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  __asm__ goto("cbz %w0, %l[zero]" : : "r"(n) : : zero);
  free(p);
  return 1;
zero:
  return 0;
}

void bad_stack_switch(void *stack, void (*f)(void)) {
  __asm__ volatile("mov x19, sp; mov sp, %0; blr %1; mov sp, x19" : : "r"(stack), "r"(f) : "x19", LOST); //EXPECT UNSUPPORTED_CONSTRUCT which function it calls is not known
}
void good_stack_switch(void *stack) {
  __asm__ volatile("mov x19, sp; mov sp, %0; mov sp, x19" : : "r"(stack) : "x19");
}
