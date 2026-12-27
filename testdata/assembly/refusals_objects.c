//ARGS --target=x86_64-linux-gnu
// What is refused because of the objects and functions around a statement, each with a twin that is followed.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
typedef unsigned long size_t;
typedef unsigned long u64;
void *malloc(size_t n);
void free(void *p);
void takes(int *p); // @frees(p)
void one(int *p);
void looks(int **p); // @borrows(p)
#define LOST "rax", "rcx", "rdx", "rsi", "rdi", "r8", "r9", "r10", "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", \
  "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "memory", "cc"

struct pair { int *a, *b; };

void good_number_of_pointer(int *p) { __asm__ volatile("" : : "r"((u64)p)); }
void bad_number_of_pointer(int *p) { __asm__ volatile("" : : "r"((u64)p + 1)); } //EXPECT UNSUPPORTED_CONSTRUCT is made from a pointer

void good_wide(__int128 n) { __asm__ volatile("" : : "m"(n)); }
void bad_wide(__int128 n) { __asm__ volatile("" : : "r"(n)); } //EXPECT UNSUPPORTED_CONSTRUCT an operand is larger than a register

int good_array(void) { int a[4] = {0}, x; __asm__("mov %1, %0" : "=r"(x) : "m"(a)); return x; }
int bad_array(void) { int a[4] = {0}; __asm__ volatile("" : : "rm"(a)); return a[0]; } //EXPECT UNSUPPORTED_CONSTRUCT an array is in a register or in memory

int good_places(int a, int b) { __asm__("add %1, %0" : "+rm"(a) : "r"(b) : "cc"); return a; }
int bad_places(int a, int b, int c, int d) {
  __asm__ volatile("" : : "abcdSm"(a), "abcdSm"(b), "abcdSm"(c), "abcdSm"(d)); //EXPECT UNSUPPORTED_CONSTRUCT too many places
  return a;
}

int good_constant(int a) { __asm__("add %1, %0" : "+r"(a) : "i"(sizeof(struct pair)) : "cc"); return a; }
int counter;
void bad_constant(void) { __asm__ volatile("" : : "i"(&counter)); } //EXPECT UNSUPPORTED_CONSTRUCT the constant '&counter' is not known

void good_overwrites(void) {
  struct pair h;
  h.a = malloc(4); // @owns(m)
  free(h.a);
}
void bad_overwrites(void) {
  struct pair h;
  h.a = malloc(4); // @owns(m)
  __asm__ volatile("movups %%xmm0, %0" : "=m"(h)); //EXPECT UNSUPPORTED_CONSTRUCT it writes to 'h', a part of which is followed
  free(h.a);
}
void bad_overwrites_by_address(void) {
  struct pair h;
  h.a = malloc(4); // @owns(m)
  __asm__ volatile("movq $0, (%0)" : : "r"(&h) : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it writes to 'h', a part of which is followed
  free(h.a);
}

void good_address(int **at, int *p) { __asm__ volatile("mov %1, (%0)" : : "r"(at), "r"(p) : "memory"); }
void bad_address(int ***at) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("mov %1, (%0)" : : "r"(at), "r"(&p) : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it stores the address of
  free(p);
}

int good_through(int *p) { int x; __asm__("mov (%1), %0" : "=r"(x) : "r"(p) : "memory"); return x; }
int bad_through(void) {
  int x = 0, *p = malloc(4); // @owns(m)
  __asm__("mov (%1), %%rax; mov (%%rax), %0" : "=r"(x) : "r"(&p) : "rax", "memory"); //EXPECT UNVALIDATED_INDEX an offset from p
  free(p);
  return x;
}

void good_gives(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call takes; add $128, %%rsp" : : "b"(p) : LOST);
}
void bad_gives_number(void) {
  __asm__ volatile("sub $128, %%rsp; mov $8, %%rdi; call takes; add $128, %%rsp" : : : LOST); //EXPECT UNSUPPORTED_CONSTRUCT it gives 'takes' a number to release
}
void bad_gives_local(void) {
  int n = 0;
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call takes; add $128, %%rsp" : : "b"(&n) : LOST); //EXPECT UNSUPPORTED_CONSTRUCT it gives 'takes' the pointer '&n', which no variable holds
}
void good_gives_address(int *p) {
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call one; add $128, %%rsp" : : "b"(p) : LOST);
}
void bad_gives_address(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call looks; add $128, %%rsp" : : "b"(&p) : LOST); //EXPECT UNSUPPORTED_CONSTRUCT it gives 'looks' the address of
  free(p);
}

void good_register_variable(void) { register long n __asm__("rbx") = 1; __asm__ volatile("" : : "r"(n)); }

// @borrows(p)
void good_borrowed(int *p) { __asm__ volatile("" : : "r"(p)); }
// @borrows(p)
void bad_borrowed(int **at, int *p) { __asm__ volatile("mov %1, %0" : "=m"(*at) : "r"(p)); } //EXPECT BORROW_ESCAPES 'p'
