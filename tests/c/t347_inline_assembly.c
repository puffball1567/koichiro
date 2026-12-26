#include <stdlib.h>
// INLINE ASSEMBLY IS NOT READ. Any statement is refused, whatever it declares about itself, except one
// without operands that holds no instruction but nop.
// @koichiro file
// @mem m { free: free }

void nothing_to_know(void) {
  int *p = malloc(4); // @owns(m)
  __asm__("nop");
  __asm__ volatile("" ::: "memory");
  free(p);
}

int *held;
void undeclared_memory(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("mov held(%rip), %rdi; call free"); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
}

void given_a_number(int n) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("call free" : : "D"(n)); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
}

void through_an_operand(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, %0" : "=m"(*p)); //EXPECT UNSUPPORTED_CONSTRUCT
}

void through_the_address(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile("movl $1, (%0)" : : "r"(p)); //EXPECT UNSUPPORTED_CONSTRUCT
}

void second_handle(void) {
  int *p = malloc(4); // @owns(m)
  int *q;
  if (!p) return;
  __asm__ volatile("mov %1, %0" : "=r"(q) : "r"(p)); //EXPECT UNSUPPORTED_CONSTRUCT
}

void past_the_release(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ goto("jmp %l0" : : : : out); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
out:
  return;
}

void declared_memory(int n) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("syscall" : : "a"(n) : "memory"); //EXPECT UNSUPPORTED_CONSTRUCT
}

void writes_a_flag(int done) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("setz %0" : "=r"(done)); //EXPECT UNSUPPORTED_CONSTRUCT
}

#define STORE(at) __asm__ volatile("movl $1, (%0)" : : "r"(at))
void from_a_macro(void) {
  int *p = malloc(4); // @owns(m)
  STORE(p); //EXPECT UNSUPPORTED_CONSTRUCT
}

void nested(int n) {
  int *p = malloc(4); // @owns(m)
  if (n) {
    while (n--) __asm__ volatile("clflush %0" : : "m"(*p)); //EXPECT UNSUPPORTED_CONSTRUCT
  }
  free(p);
}

int in_an_expression(void) {
  int *p = malloc(4); // @owns(m)
  int v = ({ int r; __asm__ volatile("movl (%1), %0" : "=r"(r) : "r"(p)); r; }); //EXPECT UNSUPPORTED_CONSTRUCT
  free(p);
  return v;
}

void vouched(void) {
  int *p = malloc(4); // @owns(m)
  __asm__ volatile("clflush %0" : : "m"(*p)); // @unsafe
  free(p);
}
