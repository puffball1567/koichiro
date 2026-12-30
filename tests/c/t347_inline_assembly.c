//ARGS -target x86_64-linux-gnu -ffreestanding
// INLINE ASSEMBLY of x86-64 is read. What the instructions do to a pointer counts like the same in C, and
// what a statement changes or reads without declaring it is reported. What cannot be followed is refused.
// @koichiro file
// @mem m { free: free }
typedef __SIZE_TYPE__ size_t;
void *malloc(size_t n);
void free(void *p);

void nothing_to_know(void) {
  int *p = malloc(4); // @owns(m)
  __asm__("nop");
  __asm__ volatile("" ::: "memory");
  free(p);
}

int *held;
void calls_into_the_red_zone(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("mov held(%rip), %rdi; call free"); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
}

void given_a_number(int n) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("call free" : : "r"(n)); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
}

void through_an_operand(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, %0" : "=m"(*p)); //EXPECT USE_AFTER_FREE
}

void through_the_address(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, (%0)" : : "r"(p) : "memory"); //EXPECT USE_AFTER_FREE
}

void second_handle(void) {
  int *p = malloc(4); // @owns(m)
  int *q;
  if (!p) return;
  __asm__ volatile("mov %1, %0" : "=r"(q) : "r"(p));
  free(p);
  *q = 1; //EXPECT USE_AFTER_FREE
}

void past_the_release(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK
  __asm__ goto("jmp %l0" : : : : out);
  free(p);
out:
  return;
}

void calls_the_system(int n) {
  int *p = malloc(4);
  __asm__ volatile("syscall" : : "r"(n) : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT
}

void writes_a_flag(void) {
  int *p = malloc(4); // @owns(m)
  unsigned char done;
  __asm__ volatile("test %1, %1; setz %0" : "=r"(done) : "r"(p) : "cc");
  free(p);
}

#define STORE(at) __asm__ volatile("movl $1, (%0)" : : "r"(at))
void from_a_macro(void) {
  int *p = malloc(4); // @owns(m)
  STORE(p); //EXPECT ASM_UNDECLARED_CLOBBER
  free(p);
}

void nested(int n) {
  int *p = malloc(4); // @owns(m)
  if (n) {
    while (n--) __asm__ volatile("clflush %0" : : "m"(*p));
  }
  free(p);
}

int in_an_expression_declared(void) {
  int *p = malloc(4); // @owns(m)
  int v = ({ int r; __asm__ volatile("movl %1, %0" : "=r"(r) : "m"(*p)); r; });
  free(p);
  return v;
}

int in_an_expression(void) {
  int *p = malloc(4); // @owns(m)
  int v = ({ int r; __asm__ volatile("movl (%1), %0" : "=r"(r) : "r"(p)); r; }); //EXPECT ASM_UNDECLARED_CLOBBER
  free(p);
  return v;
}

void vouched(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("syscall" : : "D"(p) : "memory"); // @unsafe
  free(p);
}
