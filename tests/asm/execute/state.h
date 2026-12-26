//go:build ignore

// The state of the processor as the harness loads and stores it. Shared by C and assembly.
#ifndef STATE_H
#define STATE_H

#define KX_CAT_(a, b) a##b
#define KX_CAT(a, b) KX_CAT_(a, b)
#define KX_SYM(name) KX_CAT(__USER_LABEL_PREFIX__, name)

#define KX_VECTOR 64 // bytes kept for each vector register

#if defined(__x86_64__)
#define KX_FLAGS 128 // after 16 general registers in the order of their encoding
#define KX_FX 192    // the area of fxsave: x87 and mxcsr
#define KX_MASKS 704 // k0 to k7
#define KX_VECTORS 768
#define KX_STATE 2816
#elif defined(__aarch64__)
#define KX_SP 248 // after x0 to x30
#define KX_FLAGS 256
#define KX_FPCR 264
#define KX_FPSR 272
#define KX_FFR 280
#define KX_MASKS 288 // p0 to p15
#define KX_VECTORS 448
#define KX_STATE 2496
#else
#error "not a processor of the harness"
#endif

#endif
