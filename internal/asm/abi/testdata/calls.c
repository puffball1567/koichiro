/* Input of TestCompilers. The assembly files beside it are what clang makes of it for each target. */
#if defined(__x86_64__)
#define VECTOR "x"
#else
#define VECTOR "w"
#endif
typedef long long i64;
i64 int0(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a0; }
i64 int1(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a1; }
i64 int2(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a2; }
i64 int3(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a3; }
i64 int4(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a4; }
i64 int5(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a5; }
i64 int6(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a6; }
i64 int7(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a7; }
i64 int8(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a8; }
i64 int9(i64 a0, i64 a1, i64 a2, i64 a3, i64 a4, i64 a5, i64 a6, i64 a7, i64 a8, i64 a9) { return a9; }
void vec0(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a0)); }
void vec1(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a1)); }
void vec2(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a2)); }
void vec3(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a3)); }
void vec4(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a4)); }
void vec5(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a5)); }
void vec6(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a6)); }
void vec7(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a7)); }
void vec8(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a8)); }
void vec9(double a0, double a1, double a2, double a3, double a4, double a5, double a6, double a7, double a8, double a9) { __asm__ volatile("/* result %0 */" :: VECTOR(a9)); }
i64 mix0(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { return a0; }
i64 mix2(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { return a2; }
i64 mix4(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { return a4; }
i64 mix6(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { return a6; }
void mix1(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { __asm__ volatile("/* result %0 */" :: VECTOR(a1)); }
void mix3(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { __asm__ volatile("/* result %0 */" :: VECTOR(a3)); }
void mix5(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { __asm__ volatile("/* result %0 */" :: VECTOR(a5)); }
void mix7(i64 a0, double a1, i64 a2, double a3, i64 a4, double a5, i64 a6, double a7) { __asm__ volatile("/* result %0 */" :: VECTOR(a7)); }
struct pair { i64 first, second; };
struct pair pair(void) { struct pair p = {11, 22}; return p; }
void variadic(i64 named, ...);
void unnamed(void) { variadic(7, 8LL, 9LL); }
void variadicdouble(i64 named, ...);
void unnameddouble(double d) { variadicdouble(7, d); }
void small(i64 i) { volatile char a[128]; a[i] = 1; }
void large(i64 i) { volatile char a[136]; a[i] = 1; }
void changes(void) {
#if defined(__x86_64__)
  __asm__ volatile("" ::: "rax", "rbx", "rcx", "rdx", "rsi", "rdi", "rbp", "r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15", "xmm0", "xmm1", "xmm2", "xmm3", "xmm4", "xmm5", "xmm6", "xmm7", "xmm8", "xmm9", "xmm10", "xmm11", "xmm12", "xmm13", "xmm14", "xmm15");
#else
  __asm__ volatile("" ::: "x0", "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x8", "x9", "x10", "x11", "x12", "x13", "x14", "x15", "x16", "x17", "x19", "x20", "x21", "x22", "x23", "x24", "x25", "x26", "x27", "x28", "x29", "x30", "v0", "v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15", "v16", "v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24", "v25", "v26", "v27", "v28", "v29", "v30", "v31");
#endif
}
#if defined(__aarch64__)
/* So many values at once that every register is used that may be. */
void platform(i64 a) {
  __asm__ volatile("/* result %0 %1 %2 %3 %4 %5 %6 %7 %8 %9 %10 %11 %12 %13 %14 %15 %16 %17 %18 %19 %20 %21 %22 %23 */" ::
    "r"(a + 0), "r"(a + 1), "r"(a + 2), "r"(a + 3), "r"(a + 4), "r"(a + 5), "r"(a + 6), "r"(a + 7), "r"(a + 8), "r"(a + 9), "r"(a + 10), "r"(a + 11), "r"(a + 12), "r"(a + 13), "r"(a + 14), "r"(a + 15), "r"(a + 16), "r"(a + 17), "r"(a + 18), "r"(a + 19), "r"(a + 20), "r"(a + 21), "r"(a + 22), "r"(a + 23));
}
#endif
