//ARGS --target=x86_64-linux-gnu
// Statements of the kinds that are common in real projects, and the mistakes that are easy in them.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
typedef unsigned long size_t;
typedef unsigned u32;
typedef unsigned long u64;
void *malloc(size_t n);
void free(void *p);

void good_cpuid(u32 leaf, u32 r[static 4]) {
  u32 a, b, c, d;
  __asm__ volatile("cpuid" : "=a"(a), "=b"(b), "=c"(c), "=d"(d) : "a"(leaf), "c"(0));
  r[0] = a, r[1] = b, r[2] = c, r[3] = d;
}
u32 bad_cpuid(u32 leaf) {
  u32 a;
  __asm__ volatile("cpuid" : "=a"(a) : "a"(leaf)); //EXPECT ASM_UNDECLARED_CLOBBER rbx
  return a;
}
u32 good_cpuid_clobbers(u32 leaf) {
  u32 a;
  __asm__ volatile("cpuid" : "=a"(a) : "a"(leaf) : "ebx", "ecx", "edx");
  return a;
}

u64 good_rdtsc(void) {
  u32 low, high;
  __asm__ volatile("lfence; rdtsc" : "=a"(low), "=d"(high));
  return (u64)high << 32 | low;
}
u64 bad_rdtsc(void) {
  u32 low;
  __asm__ volatile("rdtsc" : "=a"(low)); //EXPECT ASM_UNDECLARED_CLOBBER rdx
  return low;
}
u64 good_rdtscp(void) {
  u32 low, high;
  __asm__ volatile("rdtscp" : "=a"(low), "=d"(high) : : "ecx");
  return (u64)high << 32 | low;
}
u64 bad_rdtscp(void) {
  u32 low, high;
  __asm__ volatile("rdtscp" : "=a"(low), "=d"(high)); //EXPECT ASM_UNDECLARED_CLOBBER rcx
  return (u64)high << 32 | low;
}

void good_pause(const volatile int *flag) {
  while (*flag) __asm__ volatile("pause");
}
void good_fences(void) { //SPARE memory
  __asm__ volatile("mfence" : : : "memory");
  __asm__ volatile("sfence" : : : "memory");
}
void good_fence_locked(void) { //SPARE memory
  int here = 0;
  __asm__ volatile("lock; addl $0, %0" : "+m"(here) : : "memory", "cc");
}
void bad_fence_locked(void) {
  __asm__ volatile("lock; addl $0, -4(%%rsp)" : : : "memory", "cc"); //EXPECT UNSUPPORTED_CONSTRUCT writes below the stack pointer
}

_Bool good_cmpxchg(int *p, int *old, int new) { //SPARE memory
  _Bool ok;
  __asm__ volatile("lock; cmpxchgl %3, %1" : "=@cce"(ok), "+m"(*p), "+a"(*old) : "r"(new) : "memory");
  return ok;
}
_Bool good_cmpxchg_sete(int *p, int old, int new) { //SPARE memory
  unsigned char ok;
  __asm__ volatile("lock; cmpxchgl %3, %0; sete %1" : "+m"(*p), "=q"(ok), "+a"(old) : "r"(new) : "memory", "cc");
  return ok;
}
_Bool bad_cmpxchg(int *p, int old, int new) {
  unsigned char ok;
  __asm__ volatile("lock; cmpxchgl %3, %0; sete %1" : "+m"(*p), "=q"(ok) : "a"(old), "r"(new) : "memory", "cc"); //EXPECT ASM_UNDECLARED_CLOBBER rax
  return ok;
}
void bad_cmpxchg_freed(int old, int new) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("lock; cmpxchgl %2, %1" : "+a"(old), "+m"(*p) : "r"(new) : "memory"); //EXPECT USE_AFTER_FREE 'p'
}

u32 good_xadd(u32 *p, u32 n) { //SPARE memory
  __asm__ volatile("lock; xaddl %0, %1" : "+r"(n), "+m"(*p) : : "memory", "cc");
  return n;
}
u32 bad_xadd(u32 *p, u32 n) {
  __asm__ volatile("lock; xaddl %1, %0" : "+m"(*p) : "r"(n) : "memory", "cc"); //EXPECT ASM_UNDECLARED_CLOBBER 'n'
  return n;
}

void good_wipe(void) { //SPARE free memory
  char *p = malloc(16); // @owns(m)
  if (!p) return;
  __asm__ volatile("" : : "r"(p) : "memory");
  free(p);
}
void bad_wipe(void) {
  char *p = malloc(16); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movb $0, (%0)" : : "r"(p) : "memory"); //EXPECT USE_AFTER_FREE 'p'
}

u64 good_bswap(u64 x) { __asm__("bswap %0" : "+r"(x)); return x; }
u64 bad_bswap(u64 x) { __asm__ volatile("bswap %0" : : "r"(x)); return x; } //EXPECT ASM_UNDECLARED_CLOBBER 'x'

void good_adc(u64 r[static 2], u64 a, u64 b) {
  u64 low = r[0], high = r[1];
  __asm__("addq %2, %0; adcq %3, %1" : "+&r"(low), "+r"(high) : "r"(a), "r"(b) : "cc");
  r[0] = low, r[1] = high;
}
u64 bad_adc(u64 low, u64 high, u64 a, u64 b) {
  __asm__("addq %2, %0; adcq %3, %1" : "+r"(low), "+r"(high) : "r"(a), "r"(b) : "cc"); //EXPECT ASM_EARLY_CLOBBER 'low'
  return high;
}
u64 good_mul(u64 a, u64 b) {
  u64 low, high;
  __asm__("mulq %3" : "=a"(low), "=d"(high) : "a"(a), "r"(b) : "cc");
  return low ^ high;
}
u64 bad_mul(u64 a, u64 b) {
  u64 low;
  __asm__("mulq %2" : "=a"(low) : "a"(a), "r"(b) : "cc"); //EXPECT ASM_UNDECLARED_CLOBBER rdx
  return low;
}

void good_sse(float *to, const float *from) {
  __asm__ volatile("movups %1, %%xmm0; movups %%xmm0, %0" : "=m"(*(float(*)[4])to) : "m"(*(const float(*)[4])from) : "xmm0");
}
void bad_sse(float *to, const float *from) {
  __asm__ volatile("movups %1, %%xmm0; movups %%xmm0, %0" : "=m"(*(float(*)[4])to) : "m"(*(const float(*)[4])from)); //EXPECT ASM_UNDECLARED_CLOBBER xmm0
}
float good_sse_bounds(void) {
  float a[4] = {0}, r;
  __asm__("movups (%1), %0" : "=x"(r) : "r"(a) : "memory");
  return r;
}
float bad_sse_bounds(void) {
  float a[4] = {0}, r;
  __asm__("movups 4(%1), %0" : "=x"(r) : "r"(a) : "memory"); //EXPECT INAPPROPRIATE_BOUND the buffer
  return r;
}
float good_avx_bounds(void) {
  float a[8] = {0}, r;
  __asm__("vmovups (%1), %%ymm1; vmovss %%xmm1, %0; vzeroupper" : "=m"(r) : "r"(a)
          : "memory", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15");
  return r;
}
float bad_avx_bounds(void) {
  float a[4] = {0}, r;
  __asm__("vmovups (%1), %%ymm1; vmovss %%xmm1, %%xmm1, %0" : "=x"(r) : "r"(a) : "xmm1", "memory"); //EXPECT INAPPROPRIATE_BOUND the buffer
  return r;
}

// which bit of which word is not visible in the operand
int bad_bit(const u64 *p, long n) {
  __asm__ goto("btq %1, %0; jc %l[yes]" : : "m"(*p), "r"(n) : "cc" : yes); //EXPECT UNSUPPORTED_CONSTRUCT it uses memory at an address that is not followed
  return 0;
yes:
  return 1;
}
int good_bit(u64 word, long n) {
  __asm__ goto("btq %1, %0; jc %l[yes]" : : "r"(word), "r"(n) : "cc" : yes);
  return 0;
yes:
  return 1;
}

u64 good_stack_pointer(void) { u64 sp; __asm__("mov %%rsp, %0" : "=r"(sp)); return sp; }
void good_stack_switch(void *stack) {
  __asm__ volatile("mov %%rsp, %%rbx; mov %0, %%rsp; mov %%rbx, %%rsp" : : "r"(stack) : "rbx");
}
void bad_stack_switch(void *stack, void (*f)(void)) {
  __asm__ volatile("mov %%rsp, %%rbx; mov %0, %%rsp; call *%1; mov %%rbx, %%rsp" : : "r"(stack), "r"(f) : "rbx", "memory"); //EXPECT UNSUPPORTED_CONSTRUCT 'call *%1'
}

void good_store_loop(char *to) {
  __asm__ volatile("movb $0, (%0)" : : "r"(to) : "memory");
}
void bad_copy(void *to, const void *from, size_t n) {
  __asm__ volatile("rep movsb" : "+D"(to), "+S"(from), "+c"(n) : : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it stores something that may be a pointer
}
void good_copy(int *to, const int *from) { __asm__ volatile("movl (%1), %%eax; movl %%eax, (%0)" : : "r"(to), "r"(from) : "eax", "memory"); }
void bad_fill(void *to, size_t n) {
  __asm__ volatile("rep stosb" : "+D"(to), "+c"(n) : "a"(0) : "memory"); //EXPECT UNVALIDATED_INDEX an offset from to
}
void good_fill(int *to) { __asm__ volatile("movl $0, (%0)" : : "r"(to) : "memory"); }

long bad_getpid(void) {
  long r = 0;
  __asm__ volatile("syscall" : "=a"(r) : "a"(39L) : "rcx", "r11", "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it calls the system
  return r;
}
long getpid(void);
long good_getpid(void) { return getpid(); }
