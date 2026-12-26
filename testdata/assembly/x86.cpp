//ARGS --target=x86_64-linux-gnu -std=c++20
// Where C++ differs: methods, destructors, lambdas, templates, constexpr functions, new and delete.
// @koichiro file
// @spatial file
// @initcheck file
// @mem m { free: free }
// @mem n { free: delete }
extern "C" void *malloc(unsigned long n);
extern "C" void free(void *p);

struct counter {
  int n;
  int good_method(int by) {
    asm volatile("lock; addl %1, %0" : "+m"(n) : "ri"(by) : "cc");
    return n;
  }
  void bad_method(int by) {
    asm volatile("mov %0, %%ecx" : : "r"(by)); //EXPECT ASM_UNDECLARED_CLOBBER rcx
  }
};

struct good_destructor {
  int n = 0;
  ~good_destructor() { asm volatile("movl $0, %0" : "=m"(n)); }
};
struct bad_destructor {
  int n = 0;
  ~bad_destructor() { asm volatile("movl $0, (%0)" : : "r"(&n)); } //EXPECT ASM_UNDECLARED_CLOBBER memory
};

int good_new() {
  int *p = new int(1); // @owns(n)
  asm volatile("incl %0" : "+m"(*p) : : "cc");
  int n = *p;
  delete p;
  return n;
}
void bad_new() {
  int *p = new int(1); // @owns(n)
  delete p;
  asm volatile("incl %0" : "+m"(*p) : : "cc"); //EXPECT USE_AFTER_FREE 'p'
}

void good_cast() {
  void *p = malloc(4); // @owns(m)
  if (!p) return;
  asm volatile("movl $1, %0" : "=m"(*(int *)p));
  free(p);
}
void bad_cast() {
  void *p = malloc(4); // @owns(m)
  if (!p) return;
  free(p);
  asm volatile("movl $1, %0" : "=m"(*(int *)p)); //EXPECT USE_AFTER_FREE 'p'
}
void bad_cast_named() {
  void *p = malloc(4); // @owns(m)
  if (!p) return;
  asm volatile("movl $1, %0" : "=m"(*static_cast<int *>(p))); //EXPECT UNSUPPORTED_CONSTRUCT it cannot be told which pointer
  free(p);
}

int good_reference(int &n) {
  asm("incl %0" : "+m"(n) : : "cc");
  return n;
}
void bad_reference(int &n) {
  asm volatile("incl (%0)" : : "r"(&n) : "cc"); //EXPECT ASM_UNDECLARED_CLOBBER memory
}

template <class T> int good_template(T *, int n) {
  asm("incl %0" : "+r"(n) : : "cc");
  return n;
}
template <class T> T bad_template(T n) {
  asm("" : "+r"(n)); //EXPECT UNSUPPORTED_CONSTRUCT the size of an operand is not known
  return n;
}
int good_instances(int n) { return good_template<int>(&n, n) + bad_template<int>(n); }

constexpr int good_constexpr(int n) {
  if (__builtin_is_constant_evaluated()) return n + 1;
  asm("incl %0" : "+r"(n) : : "cc");
  return n;
}
constexpr int bad_constexpr(int n) {
  if (__builtin_is_constant_evaluated()) return n + 1;
  asm volatile("incl %0" : : "r"(n) : "cc"); //EXPECT ASM_UNDECLARED_CLOBBER 'n'
  return n;
}

int good_lambda(int n) {
  auto f = [](int k) { asm("incl %0" : "+r"(k) : : "cc"); return k; };
  return f(n);
}
int bad_lambda(int n) {
  auto f = [](int k) { asm volatile("incl %0" : : "r"(k) : "cc"); return k; };
  return f(n); // the body is followed where it is called //EXPECT ASM_UNDECLARED_CLOBBER 'k'
}

int good_raw(int n) { asm(R"(incl %0)" : "+r"(n) : : "cc"); return n; }
int bad_raw(int n) { asm volatile(R"(incl %0)" : : "r"(n) : "cc"); return n; } //EXPECT ASM_UNDECLARED_CLOBBER 'n'
