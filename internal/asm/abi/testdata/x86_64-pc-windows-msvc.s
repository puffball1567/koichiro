	.text
	.def	@feat.00;
	.scl	3;
	.type	0;
	.endef
	.globl	@feat.00
.set @feat.00, 0
	.file	"calls.c"
	.def	int0;
	.scl	2;
	.type	32;
	.endef
	.globl	int0                            # -- Begin function int0
	.p2align	4, 0x90
int0:                                   # @int0
# %bb.0:
	movq	%rcx, %rax
	retq
                                        # -- End function
	.def	int1;
	.scl	2;
	.type	32;
	.endef
	.globl	int1                            # -- Begin function int1
	.p2align	4, 0x90
int1:                                   # @int1
# %bb.0:
	movq	%rdx, %rax
	retq
                                        # -- End function
	.def	int2;
	.scl	2;
	.type	32;
	.endef
	.globl	int2                            # -- Begin function int2
	.p2align	4, 0x90
int2:                                   # @int2
# %bb.0:
	movq	%r8, %rax
	retq
                                        # -- End function
	.def	int3;
	.scl	2;
	.type	32;
	.endef
	.globl	int3                            # -- Begin function int3
	.p2align	4, 0x90
int3:                                   # @int3
# %bb.0:
	movq	%r9, %rax
	retq
                                        # -- End function
	.def	int4;
	.scl	2;
	.type	32;
	.endef
	.globl	int4                            # -- Begin function int4
	.p2align	4, 0x90
int4:                                   # @int4
# %bb.0:
	movq	40(%rsp), %rax
	retq
                                        # -- End function
	.def	int5;
	.scl	2;
	.type	32;
	.endef
	.globl	int5                            # -- Begin function int5
	.p2align	4, 0x90
int5:                                   # @int5
# %bb.0:
	movq	48(%rsp), %rax
	retq
                                        # -- End function
	.def	int6;
	.scl	2;
	.type	32;
	.endef
	.globl	int6                            # -- Begin function int6
	.p2align	4, 0x90
int6:                                   # @int6
# %bb.0:
	movq	56(%rsp), %rax
	retq
                                        # -- End function
	.def	int7;
	.scl	2;
	.type	32;
	.endef
	.globl	int7                            # -- Begin function int7
	.p2align	4, 0x90
int7:                                   # @int7
# %bb.0:
	movq	64(%rsp), %rax
	retq
                                        # -- End function
	.def	int8;
	.scl	2;
	.type	32;
	.endef
	.globl	int8                            # -- Begin function int8
	.p2align	4, 0x90
int8:                                   # @int8
# %bb.0:
	movq	72(%rsp), %rax
	retq
                                        # -- End function
	.def	int9;
	.scl	2;
	.type	32;
	.endef
	.globl	int9                            # -- Begin function int9
	.p2align	4, 0x90
int9:                                   # @int9
# %bb.0:
	movq	80(%rsp), %rax
	retq
                                        # -- End function
	.def	vec0;
	.scl	2;
	.type	32;
	.endef
	.globl	vec0                            # -- Begin function vec0
	.p2align	4, 0x90
vec0:                                   # @vec0
# %bb.0:
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec1;
	.scl	2;
	.type	32;
	.endef
	.globl	vec1                            # -- Begin function vec1
	.p2align	4, 0x90
vec1:                                   # @vec1
# %bb.0:
	#APP
	# result %xmm1 
	#NO_APP
	retq
                                        # -- End function
	.def	vec2;
	.scl	2;
	.type	32;
	.endef
	.globl	vec2                            # -- Begin function vec2
	.p2align	4, 0x90
vec2:                                   # @vec2
# %bb.0:
	#APP
	# result %xmm2 
	#NO_APP
	retq
                                        # -- End function
	.def	vec3;
	.scl	2;
	.type	32;
	.endef
	.globl	vec3                            # -- Begin function vec3
	.p2align	4, 0x90
vec3:                                   # @vec3
# %bb.0:
	#APP
	# result %xmm3 
	#NO_APP
	retq
                                        # -- End function
	.def	vec4;
	.scl	2;
	.type	32;
	.endef
	.globl	vec4                            # -- Begin function vec4
	.p2align	4, 0x90
vec4:                                   # @vec4
# %bb.0:
	movsd	40(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec5;
	.scl	2;
	.type	32;
	.endef
	.globl	vec5                            # -- Begin function vec5
	.p2align	4, 0x90
vec5:                                   # @vec5
# %bb.0:
	movsd	48(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec6;
	.scl	2;
	.type	32;
	.endef
	.globl	vec6                            # -- Begin function vec6
	.p2align	4, 0x90
vec6:                                   # @vec6
# %bb.0:
	movsd	56(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec7;
	.scl	2;
	.type	32;
	.endef
	.globl	vec7                            # -- Begin function vec7
	.p2align	4, 0x90
vec7:                                   # @vec7
# %bb.0:
	movsd	64(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec8;
	.scl	2;
	.type	32;
	.endef
	.globl	vec8                            # -- Begin function vec8
	.p2align	4, 0x90
vec8:                                   # @vec8
# %bb.0:
	movsd	72(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	vec9;
	.scl	2;
	.type	32;
	.endef
	.globl	vec9                            # -- Begin function vec9
	.p2align	4, 0x90
vec9:                                   # @vec9
# %bb.0:
	movsd	80(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	mix0;
	.scl	2;
	.type	32;
	.endef
	.globl	mix0                            # -- Begin function mix0
	.p2align	4, 0x90
mix0:                                   # @mix0
# %bb.0:
	movq	%rcx, %rax
	retq
                                        # -- End function
	.def	mix2;
	.scl	2;
	.type	32;
	.endef
	.globl	mix2                            # -- Begin function mix2
	.p2align	4, 0x90
mix2:                                   # @mix2
# %bb.0:
	movq	%r8, %rax
	retq
                                        # -- End function
	.def	mix4;
	.scl	2;
	.type	32;
	.endef
	.globl	mix4                            # -- Begin function mix4
	.p2align	4, 0x90
mix4:                                   # @mix4
# %bb.0:
	movq	40(%rsp), %rax
	retq
                                        # -- End function
	.def	mix6;
	.scl	2;
	.type	32;
	.endef
	.globl	mix6                            # -- Begin function mix6
	.p2align	4, 0x90
mix6:                                   # @mix6
# %bb.0:
	movq	56(%rsp), %rax
	retq
                                        # -- End function
	.def	mix1;
	.scl	2;
	.type	32;
	.endef
	.globl	mix1                            # -- Begin function mix1
	.p2align	4, 0x90
mix1:                                   # @mix1
# %bb.0:
	#APP
	# result %xmm1 
	#NO_APP
	retq
                                        # -- End function
	.def	mix3;
	.scl	2;
	.type	32;
	.endef
	.globl	mix3                            # -- Begin function mix3
	.p2align	4, 0x90
mix3:                                   # @mix3
# %bb.0:
	#APP
	# result %xmm3 
	#NO_APP
	retq
                                        # -- End function
	.def	mix5;
	.scl	2;
	.type	32;
	.endef
	.globl	mix5                            # -- Begin function mix5
	.p2align	4, 0x90
mix5:                                   # @mix5
# %bb.0:
	movsd	48(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	mix7;
	.scl	2;
	.type	32;
	.endef
	.globl	mix7                            # -- Begin function mix7
	.p2align	4, 0x90
mix7:                                   # @mix7
# %bb.0:
	movsd	64(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
                                        # -- End function
	.def	pair;
	.scl	2;
	.type	32;
	.endef
	.globl	pair                            # -- Begin function pair
	.p2align	4, 0x90
pair:                                   # @pair
# %bb.0:
	movq	%rcx, %rax
	movups	.L__const.pair.p(%rip), %xmm0
	movups	%xmm0, (%rcx)
	retq
                                        # -- End function
	.def	unnamed;
	.scl	2;
	.type	32;
	.endef
	.globl	unnamed                         # -- Begin function unnamed
	.p2align	4, 0x90
unnamed:                                # @unnamed
# %bb.0:
	subq	$40, %rsp
	movl	$7, %ecx
	movl	$8, %edx
	movl	$9, %r8d
	callq	variadic
	addq	$40, %rsp
	retq
                                        # -- End function
	.def	unnameddouble;
	.scl	2;
	.type	32;
	.endef
	.globl	unnameddouble                   # -- Begin function unnameddouble
	.p2align	4, 0x90
unnameddouble:                          # @unnameddouble
# %bb.0:
	subq	$40, %rsp
	movl	$7, %ecx
	movdqa	%xmm0, %xmm1
	movq	%xmm0, %rdx
	callq	variadicdouble
	addq	$40, %rsp
	retq
                                        # -- End function
	.def	small;
	.scl	2;
	.type	32;
	.endef
	.globl	small                           # -- Begin function small
	.p2align	4, 0x90
small:                                  # @small
# %bb.0:
	subq	$136, %rsp
	movb	$1, (%rsp,%rcx)
	addq	$136, %rsp
	retq
                                        # -- End function
	.def	large;
	.scl	2;
	.type	32;
	.endef
	.globl	large                           # -- Begin function large
	.p2align	4, 0x90
large:                                  # @large
# %bb.0:
	subq	$136, %rsp
	movb	$1, (%rsp,%rcx)
	addq	$136, %rsp
	retq
                                        # -- End function
	.def	changes;
	.scl	2;
	.type	32;
	.endef
	.globl	changes                         # -- Begin function changes
	.p2align	4, 0x90
changes:                                # @changes
# %bb.0:
	pushq	%r15
	pushq	%r14
	pushq	%r13
	pushq	%r12
	pushq	%rsi
	pushq	%rdi
	pushq	%rbp
	pushq	%rbx
	subq	$168, %rsp
	movaps	%xmm15, 144(%rsp)               # 16-byte Spill
	movaps	%xmm14, 128(%rsp)               # 16-byte Spill
	movaps	%xmm13, 112(%rsp)               # 16-byte Spill
	movaps	%xmm12, 96(%rsp)                # 16-byte Spill
	movaps	%xmm11, 80(%rsp)                # 16-byte Spill
	movaps	%xmm10, 64(%rsp)                # 16-byte Spill
	movaps	%xmm9, 48(%rsp)                 # 16-byte Spill
	movaps	%xmm8, 32(%rsp)                 # 16-byte Spill
	movaps	%xmm7, 16(%rsp)                 # 16-byte Spill
	movaps	%xmm6, (%rsp)                   # 16-byte Spill
	#APP
	#NO_APP
	movaps	(%rsp), %xmm6                   # 16-byte Reload
	movaps	16(%rsp), %xmm7                 # 16-byte Reload
	movaps	32(%rsp), %xmm8                 # 16-byte Reload
	movaps	48(%rsp), %xmm9                 # 16-byte Reload
	movaps	64(%rsp), %xmm10                # 16-byte Reload
	movaps	80(%rsp), %xmm11                # 16-byte Reload
	movaps	96(%rsp), %xmm12                # 16-byte Reload
	movaps	112(%rsp), %xmm13               # 16-byte Reload
	movaps	128(%rsp), %xmm14               # 16-byte Reload
	movaps	144(%rsp), %xmm15               # 16-byte Reload
	addq	$168, %rsp
	popq	%rbx
	popq	%rbp
	popq	%rdi
	popq	%rsi
	popq	%r12
	popq	%r13
	popq	%r14
	popq	%r15
	retq
                                        # -- End function
	.section	.rdata,"dr"
	.p2align	3                               # @__const.pair.p
.L__const.pair.p:
	.quad	11                              # 0xb
	.quad	22                              # 0x16

	.addrsig
	.globl	_fltused
