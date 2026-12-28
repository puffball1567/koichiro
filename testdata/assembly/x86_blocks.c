//ARGS --target=x86_64-linux-gnu -fms-extensions -fasm-blocks
// Blocks in the syntax of Microsoft.
// @koichiro file
// @initcheck file
// @mem m { free: free }
void *malloc(unsigned long n);
void free(void *p);

int good_block(int a, int b) {
  int r;
  __asm {
    mov eax, a   ; the first
    add eax, b   // the second
    mov r, eax
  }
  return r;
}

int good_block_lines(int a) {
  int r;
  __asm mov eax, a
  __asm mov r, eax
  return r;
}

int bad_block(void) {
  int a, r;
  __asm {
    mov eax, a //EXPECT USE_OF_UNINITIALIZED 'a'
    mov r, eax
  }
  return r;
}

int good_use(int *p) {
  int r;
  __asm {
    mov rax, p
    mov eax, dword ptr [rax]
    mov r, eax
  }
  return r;
}

int bad_use(void) {
  int r, *p = malloc(4); // @owns(m)
  if (!p) return 0;
  free(p);
  __asm { //EXPECT USE_AFTER_FREE 'p'
    mov rax, p
    mov eax, dword ptr [rax]
    mov r, eax
  }
  return r;
}

void good_replaced(int *p) { __asm { mov p, 0 } }
void bad_replaced(void) {
  int *p = malloc(4); // @owns(m) //EXPECT LEAK 'm'
  __asm { mov p, 0 }
}

// @spatial
int good_bounds(void) {
  int r, a[4] = {0};
  __asm {
    mov eax, a[12]
    mov r, eax
  }
  return r;
}
// @spatial
int bad_bounds(void) {
  int r, a[4] = {0};
  __asm { //EXPECT INAPPROPRIATE_BOUND '4'
    mov eax, a[16]
    mov r, eax
  }
  return r;
}

#define ZERO 0
void good_macro(int n) { __asm { mov n, 0 } }
void bad_macro(int n) { __asm { mov n, ZERO } } //EXPECT UNSUPPORTED_CONSTRUCT the macro 'ZERO'
