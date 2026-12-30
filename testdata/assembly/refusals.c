//ARGS --target=x86_64-linux-gnu -fgnu89-inline
// What is refused, each with a twin that is followed.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
typedef unsigned long size_t;
void *malloc(size_t n);
void free(void *p);
void takes(int *p); // @frees(p)
void any(const char *text, ...);
void one(int *p);
#define LOST "rax", "rcx", "rdx", "rsi", "rdi", "r8", "r9", "r10", "r11", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", \
  "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15", "memory", "cc"

struct pair { int *a, *b; };
struct node { long n; struct node *next; };
union word { long number; int *pointer; };

// the text

#define ARGUMENT(op) __asm__(op " %0" : "+r"(n))
int bad_macro_argument(int n) { ARGUMENT("incl"); return n; } //EXPECT UNSUPPORTED_CONSTRUCT the argument of a macro is part of its text

#define SPELLED(op) __asm__(#op " %0" : "+r"(n))
int bad_spelled(int n) { SPELLED(incl); return n; } //EXPECT UNSUPPORTED_CONSTRUCT its text depends on the preprocessor

#define FIXED() __asm__("incl %0" : "+r"(n))
int good_macro_argument(int n) { FIXED(); return n; }
int good_spelled(int n) { FIXED(); return n; }

#define STEP "decl"
int good_macro_defined_once(int n) { __asm__(STEP " %0" : "+r"(n)); return n; }
#define INC "incl"
#undef INC
#define INC "decl"
int bad_macro_defined_once(int n) { __asm__(INC " %0" : "+r"(n)); return n; } //EXPECT UNSUPPORTED_CONSTRUCT 'INC'

int bad_directive(int n) {
  __asm__("incl %0\n" //EXPECT UNSUPPORTED_CONSTRUCT its text depends on the preprocessor
#ifdef __OTHER__
          "incl %0\n"
#endif
          : "+r"(n));
  return n;
}
int good_directive(int n) {
#ifdef __OTHER__
  __asm__("incl %0; incl %0" : "+r"(n));
#else
  __asm__("incl %0" : "+r"(n));
#endif
  return n;
}

int bad_expression(int n) { return (int)sizeof(int[({ __asm__("incl %0" : "+r"(n)); n; })]); } //EXPECT UNSUPPORTED_CONSTRUCT it is in an expression
int good_expression(int n) { return ({ __asm__("incl %0" : "+r"(n)); n; }); }

// the operands

int bad_changing(int n) { __asm__ volatile("" : : "r"(n++)); return n; } //EXPECT UNSUPPORTED_CONSTRUCT an operand changes a variable
int good_changing(int n) { __asm__ volatile("" : : "r"(n + 1)); return n; }

void bad_struct(struct pair *p) { __asm__ volatile("" : : "r"((union word){1})); } //EXPECT UNSUPPORTED_CONSTRUCT 'union word' is in a register
void good_struct(union word w) { __asm__ volatile("" : : "r"(w.number)); }

int *bad_choice(int *a, int *b, int n) {
  int *r = 0;
  __asm__("mov %1, %0" : "=r"(r) : "r"(n ? a : b)); //EXPECT UNSUPPORTED_CONSTRUCT it cannot be told which pointer 'n?a:b' is
  return r;
}
int *good_choice(int *a, int *b, int n) {
  int *r, *c = n ? a : b;
  __asm__("mov %1, %0" : "=r"(r) : "r"(c));
  return r;
}

void bad_allocates(void) { __asm__ volatile("" : : "r"(malloc(4))); } //EXPECT UNSUPPORTED_CONSTRUCT an operand allocates
void good_allocates(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("" : : "r"(p));
  free(p);
}

// memory

int bad_pointer_table(int **t) {
  int r;
  __asm__("mov (%1), %%rax; mov (%%rax), %0" : "=r"(r) : "r"(t) : "rax", "memory"); //EXPECT UNVALIDATED_INDEX an offset from t
  return r;
}
int good_pointer_table(int **t) {
  int r, *p = *t;
  __asm__("mov (%1), %0" : "=r"(r) : "r"(p) : "memory");
  return r;
}

int counter;
void bad_global(void) { __asm__ volatile("incl counter(%%rip)" : : : "memory", "cc"); } //EXPECT UNSUPPORTED_CONSTRUCT it writes to 'counter', which is not an operand
void good_global(void) { __asm__ volatile("incl %0" : "+m"(counter) : : "cc"); }

int bad_fixed_address(void) { int r; __asm__("mov 0x1000, %0" : "=r"(r)); return 0; } //EXPECT UNSUPPORTED_CONSTRUCT it uses memory at an address that is not followed
int good_fixed_address(const int *at) { int r; __asm__("mov (%1), %0" : "=r"(r) : "r"(at) : "memory"); return r; }

int bad_outside(int n) { int r; __asm__("mov 4+%1, %0" : "=r"(r) : "m"(n)); return 0; } //EXPECT UNSUPPORTED_CONSTRUCT it uses memory outside of 'n'
int good_outside(int n) { int r; __asm__("mov %1, %0" : "=r"(r) : "m"(n)); return r; }

void bad_stores_unknown(int **at) {
  struct pair h;
  h.a = malloc(4); // @owns(m)
  __asm__ volatile("mov (%1), %%rax; mov %%rax, (%0)" : : "r"(at), "r"(&h) : "rax", "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it stores something that was read through '&h'
  free(h.a);
}
void good_stores_unknown(long *at, long n) { __asm__ volatile("mov %1, (%0)" : : "r"(at), "r"(n) : "memory"); }

void bad_stack(void) { __asm__ volatile("pushfq; pop %%rax" : : : "rax", "memory"); } //EXPECT UNSUPPORTED_CONSTRUCT writes below the stack pointer
void good_stack(void) { __asm__ volatile("lea -128(%%rsp), %%rsp; pushfq; pop %%rax; lea 128(%%rsp), %%rsp" : : : "rax", "memory", "cc"); }

void bad_moved_stack(void) { __asm__ volatile("sub $8, %%rsp" : :); } //EXPECT UNSUPPORTED_CONSTRUCT the stack pointer is not what it was at the start
void good_moved_stack(void) { __asm__ volatile("sub $8, %%rsp; add $8, %%rsp" : : : "cc"); }

// what comes out

int bad_never_written(void) { int r; __asm__("" : "=r"(r)); return 0; } //EXPECT UNSUPPORTED_CONSTRUCT the output 'r' is never written
int good_never_written(void) { int r; __asm__("xor %0, %0" : "=r"(r)); return r; }

struct node *good_loaded(struct node *n) {
  long r;
  __asm__("mov (%1), %0" : "=r"(r) : "r"(n) : "memory");
  return r ? n : 0;
}

struct node *bad_loaded(struct node *n) {
  struct pair h;
  int *r = 0;
  h.a = malloc(4); // @owns(m)
  __asm__("mov (%1), %0" : "=r"(r) : "r"(&h)); //EXPECT UNSUPPORTED_CONSTRUCT 'r' gets something that was read through '&h'
  free(h.a);
  return n;
}
int bad_unknown_instruction(int n) { __asm__("encls" : : "a"(n)); return n; } //EXPECT UNSUPPORTED_CONSTRUCT 'encls'
int good_unknown_instruction(int n) { __asm__("prefetcht0 %0" : : "m"(n)); return n; }

void bad_system_state(void) { __asm__ volatile("cli"); } //EXPECT UNSUPPORTED_CONSTRUCT it changes a state of the machine
void good_system_state(void) { __asm__ volatile("pause"); }

// calls

void bad_undeclared(int *p) {
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call elsewhere; add $128, %%rsp" : : "b"(p) : LOST); //EXPECT UNSUPPORTED_CONSTRUCT it calls 'elsewhere', which is not declared here
}
void good_undeclared(int *p) {
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call one; add $128, %%rsp" : : "b"(p) : LOST);
}

void bad_variadic(const char *text) {
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; xor %%eax, %%eax; call any; add $128, %%rsp" : : "b"(text) : LOST); //EXPECT UNSUPPORTED_CONSTRUCT it calls 'any', whose arguments are not all in registers
}
void good_variadic(const char *text) { any(text); }

void bad_argument_unknown(int **t) {
  __asm__ volatile("sub $128, %%rsp; mov (%0), %%rdi; call takes; add $128, %%rsp" : : "b"(t) : LOST); //EXPECT UNSUPPORTED_CONSTRUCT what it gives 'takes' is not known
}
void good_argument_unknown(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("sub $128, %%rsp; mov %0, %%rdi; call takes; add $128, %%rsp" : : "b"(p) : LOST);
}

void bad_indirect(void (*f)(void)) { __asm__ volatile("sub $128, %%rsp; call *%0; add $128, %%rsp" : : "b"(f) : LOST); } //EXPECT UNSUPPORTED_CONSTRUCT which function it calls is not known
void good_indirect(void (*f)(void)) { f(); }

void bad_red_zone(int *p) { __asm__ volatile("mov %0, %%rdi; call one" : : "b"(p) : LOST); } //EXPECT UNSUPPORTED_CONSTRUCT 'call one': writes below the stack pointer
void good_red_zone(int *p) { good_undeclared(p); }

long bad_system_call(int fd, const void *text, size_t n) {
  long r = 0;
  __asm__ volatile("syscall" : "=a"(r) : "a"(1L), "D"((long)fd), "S"(text), "d"(n) : "rcx", "r11", "memory"); //EXPECT UNSUPPORTED_CONSTRUCT it calls the system with something that may be a pointer
  return r;
}
long write(int fd, const void *text, size_t n);
long good_system_call(int fd, const void *text, size_t n) { return write(fd, text, n); }

// where they go to

void bad_jumps_away(void) { __asm__ volatile("jmp elsewhere"); } //EXPECT UNSUPPORTED_CONSTRUCT 'jmp elsewhere'
void good_jumps_away(void) { __asm__ volatile("jmp 1f; 1:"); }

void bad_returns(void) { __asm__ volatile("ret"); } //EXPECT UNSUPPORTED_CONSTRUCT returns from the surrounding function
void good_returns(void) { __asm__ goto("jmp %l0" : : : : out); out: return; }

void bad_directive_in_text(void) { __asm__ volatile(".byte 0x90"); } //EXPECT UNSUPPORTED_CONSTRUCT '.byte 0x90'
void good_directive_in_text(void) { __asm__ volatile(".p2align 4; nop"); }
