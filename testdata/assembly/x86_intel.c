//ARGS --target=x86_64-linux-gnu
// The meanings of x86.c in the Intel syntax, switched on in the text and chosen in both spellings.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
void *malloc(unsigned long n);
void free(void *p);

void good_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  __asm__ volatile(".intel_syntax noprefix; mov dword ptr [rdi], 1; .att_syntax prefix" : : "D"(p) : "memory");
  free(p);
}

int good_both(const int *p) {
  int r;
  __asm__("mov{l}\t{%1, %0|%0, dword ptr %1}" : "=r"(r) : "m"(*p));
  return r;
}

void bad_both(void) {
  int r, *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__("mov{l}\t{%1, %0|%0, dword ptr %1}" : "=r"(r) : "m"(*p)); //EXPECT USE_AFTER_FREE 'p'
}

int good_register(void) {
  int r;
  __asm__(".intel_syntax noprefix; mov ecx, 5; mov eax, ecx; .att_syntax prefix" : "=a"(r) : : "ecx");
  return r;
}

int bad_register(void) {
  int r;
  __asm__(".intel_syntax noprefix; mov ecx, 5; mov eax, ecx; .att_syntax prefix" : "=a"(r)); //EXPECT ASM_UNDECLARED_CLOBBER rcx
  return r;
}

void bad_use(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  __asm__ volatile(".intel_syntax noprefix; mov dword ptr [rdi], 1; .att_syntax prefix" : : "D"(p) : "memory"); //EXPECT USE_AFTER_FREE 'p'
}
