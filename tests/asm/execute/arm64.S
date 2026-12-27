//go:build ignore

// Loads kx_in, runs the instruction at kx_target and stores kx_out. Memory is only reached through a
// register, so there are two of everything: one needs x28 for itself, the other x27, and what is
// said of either register comes from the runs that leave it alone.
#include "state.h"

#define IN KX_SYM(kx_in)
#define OUT KX_SYM(kx_out)

#if defined(__APPLE__)
#define PAGE(name) name@PAGE
#define OFFSET(name) name@PAGEOFF
#else
#define PAGE(name) name
#define OFFSET(name) :lo12:name
#endif

// Windows keeps the thread block in x18 and macOS clears it at will.
#if defined(__APPLE__) || defined(_WIN32)
#define KX_X18(...)
#else
#define KX_X18(...) __VA_ARGS__
#endif

// The registers of SVE are only loaded and stored on Linux.
#if defined(__linux__)
    .arch_extension sve
#endif

    .text

.macro load base
    adrp \base, PAGE(IN)
    add \base, \base, OFFSET(IN)
    ldr x9, [\base, #KX_SP]
    mov sp, x9
    ldr x9, [\base, #KX_FLAGS]
    msr nzcv, x9
    ldp x0, x1, [\base, #0]
    ldp x2, x3, [\base, #16]
    ldp x4, x5, [\base, #32]
    ldp x6, x7, [\base, #48]
    ldp x8, x9, [\base, #64]
    ldp x10, x11, [\base, #80]
    ldp x12, x13, [\base, #96]
    ldp x14, x15, [\base, #112]
    ldp x16, x17, [\base, #128]
    KX_X18(ldr x18, [\base, #144])
    ldr x19, [\base, #152]
    ldp x20, x21, [\base, #160]
    ldp x22, x23, [\base, #176]
    ldp x24, x25, [\base, #192]
    ldr x26, [\base, #208]
    ldp x29, x30, [\base, #232]
.endm

.macro save base
    adrp \base, PAGE(OUT)
    add \base, \base, OFFSET(OUT)
    stp x0, x1, [\base, #0]
    stp x2, x3, [\base, #16]
    stp x4, x5, [\base, #32]
    stp x6, x7, [\base, #48]
    stp x8, x9, [\base, #64]
    stp x10, x11, [\base, #80]
    stp x12, x13, [\base, #96]
    stp x14, x15, [\base, #112]
    stp x16, x17, [\base, #128]
    KX_X18(str x18, [\base, #144])
    str x19, [\base, #152]
    stp x20, x21, [\base, #160]
    stp x22, x23, [\base, #176]
    stp x24, x25, [\base, #192]
    str x26, [\base, #208]
    stp x29, x30, [\base, #232]
.endm

    .globl KX_SYM(kx_run)
    .p2align 4
KX_SYM(kx_run):
    sub sp, sp, #176
    stp x19, x20, [sp, #0]
    stp x21, x22, [sp, #16]
    stp x23, x24, [sp, #32]
    stp x25, x26, [sp, #48]
    stp x27, x28, [sp, #64]
    stp x29, x30, [sp, #80]
    stp d8, d9, [sp, #96]
    stp d10, d11, [sp, #112]
    stp d12, d13, [sp, #128]
    stp d14, d15, [sp, #144]
    mrs x9, fpcr
    str x9, [sp, #160]
    adrp x9, PAGE(host_sp)
    add x9, x9, OFFSET(host_sp)
    mov x10, sp
    str x10, [x9]

    adrp x11, PAGE(IN)
    add x11, x11, OFFSET(IN)
    adrp x12, PAGE(KX_SYM(kx_level))
    add x12, x12, OFFSET(KX_SYM(kx_level))
    ldr w12, [x12]
    add x9, x11, #KX_VECTORS
    cbnz w12, 1f
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    ldr q\n, [x9, #KX_VECTOR*\n]
    .endr
    b 2f
1:
#if defined(__linux__)
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    ldr z\n, [x9]
    add x9, x9, #KX_VECTOR
    .endr
    add x9, x11, #KX_FFR
    ldr p0, [x9]
    wrffr p0.b
    add x9, x11, #KX_MASKS
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    ldr p\n, [x9]
    add x9, x9, #8
    .endr
#endif
2:
    ldr x9, [x11, #KX_FPCR]
    msr fpcr, x9
    ldr x9, [x11, #KX_FPSR]
    msr fpsr, x9
    adrp x9, PAGE(KX_SYM(kx_keeps_x27))
    add x9, x9, OFFSET(KX_SYM(kx_keeps_x27))
    ldr w9, [x9]
    cbz w9, 3f

    load x28
    ldr x27, [x28, #216]
    adrp x28, PAGE(KX_SYM(kx_target))
    add x28, x28, OFFSET(KX_SYM(kx_target))
    ldr x28, [x28]
    br x28
3:
    load x27
    ldr x28, [x27, #224]
    adrp x27, PAGE(KX_SYM(kx_target))
    add x27, x27, OFFSET(KX_SYM(kx_target))
    ldr x27, [x27]
    br x27

    .globl KX_SYM(kx_save_x27)
KX_SYM(kx_save_x27):
    save x28
    str x27, [x28, #216]
    mov x11, x28
    b store

    .globl KX_SYM(kx_save_x28)
KX_SYM(kx_save_x28):
    save x27
    str x28, [x27, #224]
    mov x11, x27

store:
    mrs x9, nzcv
    str x9, [x11, #KX_FLAGS]
    mov x9, sp
    str x9, [x11, #KX_SP]
    adrp x9, PAGE(host_sp)
    add x9, x9, OFFSET(host_sp)
    ldr x9, [x9]
    mov sp, x9
    mrs x9, fpcr
    str x9, [x11, #KX_FPCR]
    mrs x9, fpsr
    str x9, [x11, #KX_FPSR]
    adrp x12, PAGE(KX_SYM(kx_level))
    add x12, x12, OFFSET(KX_SYM(kx_level))
    ldr w12, [x12]
    add x9, x11, #KX_VECTORS
    cbnz w12, 1f
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    str q\n, [x9, #KX_VECTOR*\n]
    .endr
    b restore
1:
#if defined(__linux__)
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    str z\n, [x9]
    add x9, x9, #KX_VECTOR
    .endr
    add x9, x11, #KX_MASKS
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    str p\n, [x9]
    add x9, x9, #8
    .endr
    rdffr p0.b
    add x9, x11, #KX_FFR
    str p0, [x9]
#endif
    b restore

// Where a run goes on after a fault.
    .globl KX_SYM(kx_recover)
KX_SYM(kx_recover):
    adrp x9, PAGE(host_sp)
    add x9, x9, OFFSET(host_sp)
    ldr x9, [x9]
    mov sp, x9
restore:
    ldr x9, [sp, #160]
    msr fpcr, x9
    ldp x19, x20, [sp, #0]
    ldp x21, x22, [sp, #16]
    ldp x23, x24, [sp, #32]
    ldp x25, x26, [sp, #48]
    ldp x27, x28, [sp, #64]
    ldp x29, x30, [sp, #80]
    ldp d8, d9, [sp, #96]
    ldp d10, d11, [sp, #112]
    ldp d12, d13, [sp, #128]
    ldp d14, d15, [sp, #144]
    add sp, sp, #176
    ret

#if defined(__linux__)
// The bytes of a vector of SVE.
    .globl kx_sve_bytes
kx_sve_bytes:
    cntb x0
    ret
#endif

    .data
    .p2align 3
host_sp:
    .quad 0

#if defined(__ELF__)
    .section .note.GNU-stack, "", %progbits
#endif
