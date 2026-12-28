//go:build ignore

// Loads kx_in, runs the instruction at kx_target, which jumps to kx_save, and stores kx_out. The
// registers go to memory relative to rip, so that none is needed for the harness itself.
#include "state.h"

#define IN KX_SYM(kx_in)
#define OUT KX_SYM(kx_out)
#define LEVEL KX_SYM(kx_level)

// An instruction may change fs, which has the data of the thread on Linux. macOS does not use fs, and
// does not let a program read or write its base.
#if !defined(__APPLE__)
#define KEEPS_FS
#endif

    .text

    .globl KX_SYM(kx_run)
    .p2align 4
KX_SYM(kx_run):
    pushq %rbx
    pushq %rbp
    pushq %rdi
    pushq %rsi
    pushq %r12
    pushq %r13
    pushq %r14
    pushq %r15
    subq $168, %rsp
    movups %xmm6, 0(%rsp)
    movups %xmm7, 16(%rsp)
    movups %xmm8, 32(%rsp)
    movups %xmm9, 48(%rsp)
    movups %xmm10, 64(%rsp)
    movups %xmm11, 80(%rsp)
    movups %xmm12, 96(%rsp)
    movups %xmm13, 112(%rsp)
    movups %xmm14, 128(%rsp)
    movups %xmm15, 144(%rsp)
    stmxcsr 160(%rsp)
    fnstcw 164(%rsp)
    movq %rsp, host_rsp(%rip)
#if defined(KEEPS_FS)
    rdfsbase %rax
    movq %rax, host_fs(%rip)
#endif
    fxrstor IN+KX_FX(%rip)
    movl LEVEL(%rip), %eax
    cmpl $1, %eax
    je 1f
    ja 2f
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    movups IN+KX_VECTORS+64*\n(%rip), %xmm\n
    .endr
    jmp 3f
1:
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    vmovups IN+KX_VECTORS+64*\n(%rip), %ymm\n
    .endr
    jmp 3f
2:
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    vmovups IN+KX_VECTORS+64*\n(%rip), %zmm\n
    .endr
    .irp n, 0,1,2,3,4,5,6,7
    kmovq IN+KX_MASKS+8*\n(%rip), %k\n
    .endr
3:
    pushq IN+KX_FLAGS(%rip)
    popfq
    movq IN+0(%rip), %rax
    movq IN+8(%rip), %rcx
    movq IN+16(%rip), %rdx
    movq IN+24(%rip), %rbx
    movq IN+40(%rip), %rbp
    movq IN+48(%rip), %rsi
    movq IN+56(%rip), %rdi
    .irp n, 8,9,10,11,12,13,14,15
    movq IN+8*\n(%rip), %r\n
    .endr
    movq IN+32(%rip), %rsp
    jmp *KX_SYM(kx_target)(%rip)

    .globl KX_SYM(kx_save)
KX_SYM(kx_save):
    movq %rsp, OUT+32(%rip)
    movq host_rsp(%rip), %rsp
    pushfq
    popq OUT+KX_FLAGS(%rip)
    cld
    movq %rax, OUT+0(%rip)
    movq %rcx, OUT+8(%rip)
    movq %rdx, OUT+16(%rip)
    movq %rbx, OUT+24(%rip)
    movq %rbp, OUT+40(%rip)
    movq %rsi, OUT+48(%rip)
    movq %rdi, OUT+56(%rip)
    .irp n, 8,9,10,11,12,13,14,15
    movq %r\n, OUT+8*\n(%rip)
    .endr
    movl LEVEL(%rip), %eax
    cmpl $1, %eax
    je 1f
    ja 2f
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    movups %xmm\n, OUT+KX_VECTORS+64*\n(%rip)
    .endr
    jmp 3f
1:
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
    vmovups %ymm\n, OUT+KX_VECTORS+64*\n(%rip)
    .endr
    jmp 3f
2:
    .irp n, 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31
    vmovups %zmm\n, OUT+KX_VECTORS+64*\n(%rip)
    .endr
    .irp n, 0,1,2,3,4,5,6,7
    kmovq %k\n, OUT+KX_MASKS+8*\n(%rip)
    .endr
3:
    fxsave OUT+KX_FX(%rip)
    jmp restore

// Where a run goes on after a fault.
    .globl KX_SYM(kx_recover)
KX_SYM(kx_recover):
    movq host_rsp(%rip), %rsp
    cld
restore:
#if defined(KEEPS_FS)
    movq host_fs(%rip), %rax
    wrfsbase %rax
#endif
    fninit
    cmpl $0, LEVEL(%rip)
    je 1f
    vzeroupper
1:
    fldcw 164(%rsp)
    ldmxcsr 160(%rsp)
    movups 0(%rsp), %xmm6
    movups 16(%rsp), %xmm7
    movups 32(%rsp), %xmm8
    movups 48(%rsp), %xmm9
    movups 64(%rsp), %xmm10
    movups 80(%rsp), %xmm11
    movups 96(%rsp), %xmm12
    movups 112(%rsp), %xmm13
    movups 128(%rsp), %xmm14
    movups 144(%rsp), %xmm15
    addq $168, %rsp
    popq %r15
    popq %r14
    popq %r13
    popq %r12
    popq %rsi
    popq %rdi
    popq %rbp
    popq %rbx
    ret

    .data
    .p2align 3
host_rsp:
    .quad 0
#if defined(KEEPS_FS)
host_fs:
    .quad 0
#endif

#if defined(__ELF__)
    .section .note.GNU-stack, "", %progbits
#endif
