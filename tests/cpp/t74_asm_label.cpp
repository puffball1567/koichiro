//ARGS -target x86_64-linux-gnu -ffreestanding
// ASM LABELS AND ASSEMBLY OUTSIDE OF FUNCTIONS IN C++. The label of a function can be the symbol it
// would have anyway.
// @koichiro file
// @mem m { free: free }

extern "C" {
void *malloc(unsigned long n);
void free(void *p);
__asm__(".globl zap\nzap: jmp free\n"); //EXPECT UNSUPPORTED_CONSTRUCT
void c_name(int *p) __asm__("free");
void c_same(int *p) __asm__("c_same");
}
namespace lib {
asm(".globl other"); //EXPECT UNSUPPORTED_CONSTRUCT
void same(int *p) asm("_ZN3lib4sameEPi");
void overload(int *p) asm("_ZN3lib8overloadEPc");
void frees_it(int *p) asm("free");
struct Holder {
  void drop(int *p) asm("holder_drop");
  int *p;
};
}

void released() {
  int *p = (int *)malloc(4); // @owns(m)
  if (!p) return;
  c_name(p);
  *p = 1; //EXPECT USE_AFTER_FREE
}
void released_in_namespace() {
  int *p = (int *)malloc(4); // @owns(m)
  lib::frees_it(p);
  free(p); //EXPECT DOUBLE_FREE
}
void own_names(int *p) {
  c_same(p);
  lib::same(p);
}
void another_overload(int *p) {
  lib::overload(p); //EXPECT UNSUPPORTED_CONSTRUCT
}
void a_method(lib::Holder &h, int *p) {
  h.drop(p); //EXPECT UNSUPPORTED_CONSTRUCT
}
