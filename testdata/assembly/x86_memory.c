//ARGS --target=x86_64-linux-gnu
// Which memory an asm statement accesses, and what it says of that; and pointers that go through globals.
// @koichiro file
// @spatial file
// @mem m { free: free }
typedef unsigned long size_t;
void *malloc(size_t n);
void free(void *p);
char *maybe(void);
char *kept;
long number;
const long table[2] = {1, 2};
struct pair { int *a, *b; };
struct node { long n; long m[4]; };

// memory operands at an offset are checked like the pointer they go through
void good_offset(void) {
  char *p = malloc(64); // @owns(m)
  if (!p) return;
  __asm__ volatile("movl $1, %0" : "=m"(*(int *)(p + 60)));
  free(p);
}
void bad_offset(void) {
  char *p = malloc(64); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, %0" : "=m"(*(int *)(p + 60))); //EXPECT USE_AFTER_FREE 'p'
}
void bad_offset_null(void) {
  char *p = maybe(); // @nullable
  __asm__ volatile("movl $1, %0" : "=m"(*(int *)(p + 4))); //EXPECT NULL_DEREF 'p'
}
void bad_offset_member(void) {
  char *p = malloc(64); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movq $1, %0" : "=m"(((struct node *)(p + 8))->m[1])); //EXPECT USE_AFTER_FREE 'p'
}
void good_offset_array(void) {
  char b[64];
  __asm__ volatile("movq $1, %0" : "=m"(*(long *)(b + 56)));
}
void bad_offset_array(void) {
  char b[64];
  __asm__ volatile("movq $1, %0" : "=m"(*(long *)(b + 57))); //EXPECT INAPPROPRIATE_BOUND need '64 < 64'
}
void bad_offset_array_before(void) {
  char b[64];
  __asm__ volatile("movq $1, %0" : "=m"(*(long *)(b - 1))); //EXPECT UNVALIDATED_INDEX -(1) //EXPECT INDEX_MAYBE_NEGATIVE -1
}
void bad_offset_after_call(void) {
  long *p = malloc(8); // @owns(m)
  if (!p) return;
  __asm__ volatile("sub $128, %%rsp; call free; add $128, %%rsp; mov $0, %%eax" : "=a"(*p) : "D"(p) : "rcx", "rdx", "rsi", "r8", "r9", "r10", //EXPECT USE_AFTER_FREE 'p' //EXPECT ASM_UNDECLARED_CLOBBER rdi
    "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "memory");
}

// what is read has to be declared
long good_read(const long *p) { long n; __asm__("mov (%1), %0" : "=r"(n) : "r"(p) : "memory"); return n; }
long bad_read(const long *p) { long n; __asm__("mov (%1), %0" : "=r"(n) : "r"(p)); return n; } //EXPECT ASM_UNDECLARED_CLOBBER reads memory through 'p'
long good_read_operand(const long *p) { long n; __asm__("mov (%1), %0" : "=r"(n) : "r"(p), "m"(*p)); return n; }
long bad_read_operand(const long *p) { long n; __asm__("mov 8(%1), %0" : "=r"(n) : "r"(p), "m"(*p)); return n; } //EXPECT ASM_UNDECLARED_CLOBBER reads memory through 'p'
long good_read_array(const long *p) { long n; __asm__("mov 8(%1), %0" : "=r"(n) : "r"(p), "m"(*(const long (*)[2])p)); return n; }
long bad_read_output(long *p) { long n; __asm__("mov (%2), %0" : "=r"(n), "=m"(*p) : "r"(p)); return n; } //EXPECT ASM_UNDECLARED_CLOBBER reads memory through 'p'
long good_read_symbol(void) { long n; __asm__("mov number(%%rip), %0" : "=r"(n) : : "memory"); return n; }
long bad_read_symbol(void) { long n; __asm__("mov number(%%rip), %0" : "=r"(n)); return n; } //EXPECT ASM_UNDECLARED_CLOBBER reads memory through 'number'
long good_read_symbol_constant(void) { long n; __asm__("mov table+8(%%rip), %0" : "=r"(n)); return n; }

// a pointer that goes through a global
void good_global(int *p) { __asm__("" : : "r"(p)); }
void bad_global(void) {
  char *p = malloc(4), *q; // @owns(m)
  if (!p) return;
  kept = p;
  free(p);
  __asm__("mov kept(%%rip), %0" : "=r"(q) : : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT what 'q' gets is not known
  *q = 1;
}
void good_keeps(char *p) { char *q; __asm__("mov %1, %0" : "=r"(q) : "r"(p)); *q = 1; } // @borrows(p)
void bad_keeps(char *p) { __asm__("mov %1, %0" : "=m"(kept) : "r"(p)); } // @borrows(p) //EXPECT BORROW_ESCAPES 'p'
void bad_keeps_copy(char *p) { // @borrows(p)
  char *q;
  __asm__("mov %1, %0" : "=r"(q) : "r"(p));
  kept = q; //EXPECT BORROW_ESCAPES 'q'
}
void bad_keeps_static(char *p) { // @borrows(p)
  static char *s;
  __asm__("mov %1, %0" : "=r"(s) : "r"(p)); //EXPECT BORROW_ESCAPES 'p'
}

// a pointer in a struct
struct holder { char *f; };
#define STORE_THROUGH { struct holder s; s.f = p; __asm__ volatile("movb $1, (%0)" : : "r"(s.f) : "memory"); }
void good_member_in_macro(void) {
  char *p = malloc(4); // @owns(m)
  if (!p) return;
  STORE_THROUGH
  free(p);
}
void bad_member_in_macro(void) {
  char *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  STORE_THROUGH //EXPECT USE_AFTER_FREE after free
}
void good_goto_with_member(int n) {
  char *p = malloc(4); // @owns(m)
  if (!p) return;
  struct holder s;
  s.f = p;
  __asm__ goto("test %0, %0; jnz %l1" : : "r"(n) : "cc" : out);
  p[0] = 1;
out:
  free(p);
}
void bad_goto_with_member(int n) {
  char *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  if (!p) return;
  struct holder s;
  s.f = p;
  __asm__ goto("test %0, %0; jnz %l1" : : "r"(n) : "cc" : out);
  free(p);
out:
  return;
}
void good_interior_member(void) {
  char *p = malloc(4), *q; // @owns(m)
  if (!p) return;
  struct holder s;
  q = p;
  s.f = q;
  __asm__ volatile("mov %0, %%rdi; sub $128, %%rsp; call free; add $128, %%rsp" : : "r"(s.f) : "rax", "rdi", "rcx", "rdx", "rsi", "r8", "r9", "r10",
    "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "cc", "memory");
}
void bad_interior_member(void) {
  char *p = malloc(4), *q; // @owns(m)
  if (!p) return;
  struct holder s;
  q = p + 1;
  s.f = q;
  __asm__ volatile("mov %0, %%rdi; sub $128, %%rsp; call free; add $128, %%rsp" : : "r"(s.f) : "rax", "rdi", "rcx", "rdx", "rsi", "r8", "r9", "r10", //EXPECT FREE_INTERIOR s
    "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "cc", "memory");
  free(p);
}

// a function with a contract vouches for a statement that cannot be followed
long put(const char *p, size_t n) { // @borrows(p)
  long r;
  __asm__ volatile("syscall" : "=a"(r) : "a"(1), "D"(1), "S"(p), "d"(n) : "rcx", "r11", "memory"); // @unsafe
  return r;
}
void good_put(void) {
  char *p = malloc(4); // @owns(m)
  if (!p) return;
  put(p, 4);
  free(p);
}
void bad_put(void) {
  char *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  put(p, 4); //EXPECT USE_AFTER_FREE 'p'
}
