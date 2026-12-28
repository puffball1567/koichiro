//ARGS --target=x86_64-linux-gnu
// What asm statements of x86-64 do to the objects around them.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
typedef unsigned long size_t;
void *malloc(size_t n);
void free(void *p);
void takes(int *p); // @frees(p)
void looks(int *p); // @borrows(p)
void unknown(int *p);

#define LOST "rax", "rcx", "rdx", "rsi", "rdi", "r8", "r9", "r10", "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", \
  "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "memory", "cc"
#define CALL(f, at) __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call " f "; add $128, %%rsp" : : "b"(at) : LOST)
#define STORE(at) __asm__ volatile("movl $1, (%0)" : : "r"(at) : "memory")

void good_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  __asm__ volatile("movl $1, %0" : "=m"(*p));
  STORE(p);
  free(p);
}

void bad_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, %0" : "=m"(*p)); //EXPECT USE_AFTER_FREE 'p'
}

void bad_use_plain(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  *p = 1; //EXPECT USE_AFTER_FREE 'p'
}

void bad_use_by_address(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  STORE(p); //EXPECT USE_AFTER_FREE 'p'
}

void bad_copy(void) {
  int *p = malloc(4); // @owns(m)
  int *q;
  __asm__("mov %1, %0" : "=r"(q) : "r"(p));
  free(q);
  free(p); //EXPECT DOUBLE_FREE 'p'
}

void bad_interior(void) {
  char *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  char *q;
  __asm__("lea 1(%1), %0" : "=r"(q) : "r"(p));
  free(q); //EXPECT FREE_INTERIOR 'q'
}

void good_copy(void) {
  int *p = malloc(4); // @owns(m)
  int *q;
  __asm__("mov %1, %0" : "=r"(q) : "r"(p));
  free(q);
}

void good_interior(void) { //SPARE free
  char *p = malloc(4); // @owns(m)
  char *q;
  __asm__("lea 1(%1), %0" : "=r"(q) : "r"(p));
  __asm__ volatile("" : : "r"(q));
  free(p);
}

void good_release(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call free; add $128, %%rsp" : : "b"(p) : LOST);
}

void bad_release(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call takes; add $128, %%rsp" : : "b"(p) : LOST);
  free(p); //EXPECT DOUBLE_FREE 'p'
}

void good_borrow(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call looks; add $128, %%rsp" : : "b"(p) : LOST);
  free(p);
}

void bad_borrow(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call unknown; add $128, %%rsp" : : "b"(p) : LOST); //EXPECT UNCONTRACTED_ESCAPE 'unknown'
  free(p);
}

void bad_borrow_macro(void) {
  int *p = malloc(4); // @owns(m)
  CALL("free", p); //EXPECT UNSUPPORTED_CONSTRUCT the argument of a macro
}

void good_borrow_macro(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  STORE(p);
  free(p);
}

void good_replaced(void) {
  int *p = malloc(4); // @owns(m)
  free(p);
  __asm__ volatile("xor %0, %0" : "=r"(p));
}

void good_jump(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ goto("jmp %l0" : : : : out);
  return;
out:
  free(p);
}

void good_store(int **at, int *p) { __asm__ volatile("mov %1, %0" : "=m"(*at) : "r"(p)); }

int good_index(int i) {
  int a[4] = {0}, x;
  if (i < 0 || i >= 4) return 0;
  __asm__("mov (%1), %0" : "=r"(x) : "r"(a + i) : "memory");
  return x;
}

int good_number_kept(unsigned i) {
  int a[4] = {0}, x;
  if (i >= 4) return 0;
  __asm__("mov %1, %0" : "=r"(x) : "r"(i));
  return a[i] + x;
}

int good_condition(int in) {
  int i = in, x;
  if (i) {
    x = 1;
    __asm__ volatile("pause");
    if (!i) free(&x);
    return x;
  }
  return 0;
}

void good_register(void) { __asm__("xor %%ebx, %%ebx" : : : "ebx", "cc"); }
void good_memory(int *p) { __asm__("movl $0, (%0)" : : "r"(p) : "memory"); }
int good_input(int n) { __asm__ volatile("dec %0" : "+r"(n)); return n; }
int good_input_clobbered(int n) { __asm__ volatile("mov %0, %%ecx; dec %%ecx" : : "r"(n) : "ecx", "cc"); return n; }
long good_kernel(long n) { __asm__ volatile("" : "+a"(n)); return n; } //SPARE output

void bad_replaced(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  __asm__ volatile("xor %0, %0" : "=r"(p));
}

void bad_jump(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  __asm__ goto("jmp %l0" : : : : out);
  free(p);
out:
  return;
}

int *held;
void bad_store(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  __asm__ volatile("mov %1, %0" : "=m"(held) : "r"(p));
}
void bad_store_plain(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  held = p;
}

int good_bounds(void) {
  int a[4] = {0}, x;
  __asm__("mov 12(%1), %0" : "=r"(x) : "r"(a) : "memory");
  return x;
}

int bad_bounds(void) {
  int a[4] = {0}, x;
  __asm__("mov 16(%1), %0" : "=r"(x) : "r"(a) : "memory"); //EXPECT INAPPROPRIATE_BOUND '4'
  return x;
}

int bad_index(int i) {
  int a[4] = {0}, x;
  __asm__("mov (%1), %0" : "=r"(x) : "r"(a + i) : "memory"); //EXPECT UNVALIDATED_INDEX 'i'
  return x;
}

int bad_number(unsigned i) {
  int a[4] = {0};
  if (i >= 4) return 0;
  __asm__("mov $9, %0" : "=r"(i));
  return a[i]; //EXPECT UNVALIDATED_INDEX 'i'
}

int bad_condition(int i) {
  int x;
  if (i) x = 1;
  __asm__("mov $9, %0" : "=r"(i));
  if (i) return x; //EXPECT USE_OF_UNINITIALIZED 'x'
  return 0;
}

int bad_uninitialised(void) {
  int x;
  __asm__("incl %0" : "+m"(x)); //EXPECT USE_OF_UNINITIALIZED 'x'
  return x;
}

int good_uninitialised(void) {
  int x;
  __asm__("movl $1, %0" : "=m"(x));
  return x;
}

void bad_register(void) {
  __asm__("xor %%ebx, %%ebx" : :); //EXPECT ASM_UNDECLARED_CLOBBER rbx
}

void bad_memory(int *p) {
  __asm__("movl $0, (%0)" : : "r"(p)); //EXPECT ASM_UNDECLARED_CLOBBER memory
}

void bad_input(int n) {
  __asm__ volatile("dec %0" : : "r"(n)); //EXPECT ASM_UNDECLARED_CLOBBER 'n'
}

int bad_early(int n) {
  int x;
  __asm__("mov $0, %0; add %1, %0" : "=r"(x) : "r"(n)); //EXPECT ASM_EARLY_CLOBBER uses 'n' after it has written 'x'
  return x;
}

int good_early(int n) {
  int x;
  __asm__("mov $0, %0; add %1, %0" : "=&r"(x) : "r"(n));
  return x;
}

unsigned good_number(void) {
  unsigned low, high;
  __asm__ volatile("rdtsc" : "=a"(low), "=d"(high));
  return low ^ high;
}

int good_exchange(int *p, int old, int new) { //SPARE memory
  __asm__ volatile("lock cmpxchg %2, %1" : "+a"(old), "+m"(*p) : "r"(new) : "memory");
  return old;
}

long bad_kernel(long n, int *p) {
  long r;
  __asm__ volatile("syscall" : "=a"(r) : "a"(n), "D"(p) : "rcx", "r11", "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it calls the system
  return n;
}
