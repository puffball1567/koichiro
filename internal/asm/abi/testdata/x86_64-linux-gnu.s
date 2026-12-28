	.text
	.file	"calls.c"
	.globl	int0                            # -- Begin function int0
	.p2align	4, 0x90
	.type	int0,@function
int0:                                   # @int0
# %bb.0:
	movq	%rdi, %rax
	retq
.Lfunc_end0:
	.size	int0, .Lfunc_end0-int0
                                        # -- End function
	.globl	int1                            # -- Begin function int1
	.p2align	4, 0x90
	.type	int1,@function
int1:                                   # @int1
# %bb.0:
	movq	%rsi, %rax
	retq
.Lfunc_end1:
	.size	int1, .Lfunc_end1-int1
                                        # -- End function
	.globl	int2                            # -- Begin function int2
	.p2align	4, 0x90
	.type	int2,@function
int2:                                   # @int2
# %bb.0:
	movq	%rdx, %rax
	retq
.Lfunc_end2:
	.size	int2, .Lfunc_end2-int2
                                        # -- End function
	.globl	int3                            # -- Begin function int3
	.p2align	4, 0x90
	.type	int3,@function
int3:                                   # @int3
# %bb.0:
	movq	%rcx, %rax
	retq
.Lfunc_end3:
	.size	int3, .Lfunc_end3-int3
                                        # -- End function
	.globl	int4                            # -- Begin function int4
	.p2align	4, 0x90
	.type	int4,@function
int4:                                   # @int4
# %bb.0:
	movq	%r8, %rax
	retq
.Lfunc_end4:
	.size	int4, .Lfunc_end4-int4
                                        # -- End function
	.globl	int5                            # -- Begin function int5
	.p2align	4, 0x90
	.type	int5,@function
int5:                                   # @int5
# %bb.0:
	movq	%r9, %rax
	retq
.Lfunc_end5:
	.size	int5, .Lfunc_end5-int5
                                        # -- End function
	.globl	int6                            # -- Begin function int6
	.p2align	4, 0x90
	.type	int6,@function
int6:                                   # @int6
# %bb.0:
	movq	8(%rsp), %rax
	retq
.Lfunc_end6:
	.size	int6, .Lfunc_end6-int6
                                        # -- End function
	.globl	int7                            # -- Begin function int7
	.p2align	4, 0x90
	.type	int7,@function
int7:                                   # @int7
# %bb.0:
	movq	16(%rsp), %rax
	retq
.Lfunc_end7:
	.size	int7, .Lfunc_end7-int7
                                        # -- End function
	.globl	int8                            # -- Begin function int8
	.p2align	4, 0x90
	.type	int8,@function
int8:                                   # @int8
# %bb.0:
	movq	24(%rsp), %rax
	retq
.Lfunc_end8:
	.size	int8, .Lfunc_end8-int8
                                        # -- End function
	.globl	int9                            # -- Begin function int9
	.p2align	4, 0x90
	.type	int9,@function
int9:                                   # @int9
# %bb.0:
	movq	32(%rsp), %rax
	retq
.Lfunc_end9:
	.size	int9, .Lfunc_end9-int9
                                        # -- End function
	.globl	vec0                            # -- Begin function vec0
	.p2align	4, 0x90
	.type	vec0,@function
vec0:                                   # @vec0
# %bb.0:
	#APP
	# result %xmm0 
	#NO_APP
	retq
.Lfunc_end10:
	.size	vec0, .Lfunc_end10-vec0
                                        # -- End function
	.globl	vec1                            # -- Begin function vec1
	.p2align	4, 0x90
	.type	vec1,@function
vec1:                                   # @vec1
# %bb.0:
	#APP
	# result %xmm1 
	#NO_APP
	retq
.Lfunc_end11:
	.size	vec1, .Lfunc_end11-vec1
                                        # -- End function
	.globl	vec2                            # -- Begin function vec2
	.p2align	4, 0x90
	.type	vec2,@function
vec2:                                   # @vec2
# %bb.0:
	#APP
	# result %xmm2 
	#NO_APP
	retq
.Lfunc_end12:
	.size	vec2, .Lfunc_end12-vec2
                                        # -- End function
	.globl	vec3                            # -- Begin function vec3
	.p2align	4, 0x90
	.type	vec3,@function
vec3:                                   # @vec3
# %bb.0:
	#APP
	# result %xmm3 
	#NO_APP
	retq
.Lfunc_end13:
	.size	vec3, .Lfunc_end13-vec3
                                        # -- End function
	.globl	vec4                            # -- Begin function vec4
	.p2align	4, 0x90
	.type	vec4,@function
vec4:                                   # @vec4
# %bb.0:
	#APP
	# result %xmm4 
	#NO_APP
	retq
.Lfunc_end14:
	.size	vec4, .Lfunc_end14-vec4
                                        # -- End function
	.globl	vec5                            # -- Begin function vec5
	.p2align	4, 0x90
	.type	vec5,@function
vec5:                                   # @vec5
# %bb.0:
	#APP
	# result %xmm5 
	#NO_APP
	retq
.Lfunc_end15:
	.size	vec5, .Lfunc_end15-vec5
                                        # -- End function
	.globl	vec6                            # -- Begin function vec6
	.p2align	4, 0x90
	.type	vec6,@function
vec6:                                   # @vec6
# %bb.0:
	#APP
	# result %xmm6 
	#NO_APP
	retq
.Lfunc_end16:
	.size	vec6, .Lfunc_end16-vec6
                                        # -- End function
	.globl	vec7                            # -- Begin function vec7
	.p2align	4, 0x90
	.type	vec7,@function
vec7:                                   # @vec7
# %bb.0:
	#APP
	# result %xmm7 
	#NO_APP
	retq
.Lfunc_end17:
	.size	vec7, .Lfunc_end17-vec7
                                        # -- End function
	.globl	vec8                            # -- Begin function vec8
	.p2align	4, 0x90
	.type	vec8,@function
vec8:                                   # @vec8
# %bb.0:
	movsd	8(%rsp), %xmm0                  # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
.Lfunc_end18:
	.size	vec8, .Lfunc_end18-vec8
                                        # -- End function
	.globl	vec9                            # -- Begin function vec9
	.p2align	4, 0x90
	.type	vec9,@function
vec9:                                   # @vec9
# %bb.0:
	movsd	16(%rsp), %xmm0                 # xmm0 = mem[0],zero
	#APP
	# result %xmm0 
	#NO_APP
	retq
.Lfunc_end19:
	.size	vec9, .Lfunc_end19-vec9
                                        # -- End function
	.globl	mix0                            # -- Begin function mix0
	.p2align	4, 0x90
	.type	mix0,@function
mix0:                                   # @mix0
# %bb.0:
	movq	%rdi, %rax
	retq
.Lfunc_end20:
	.size	mix0, .Lfunc_end20-mix0
                                        # -- End function
	.globl	mix2                            # -- Begin function mix2
	.p2align	4, 0x90
	.type	mix2,@function
mix2:                                   # @mix2
# %bb.0:
	movq	%rsi, %rax
	retq
.Lfunc_end21:
	.size	mix2, .Lfunc_end21-mix2
                                        # -- End function
	.globl	mix4                            # -- Begin function mix4
	.p2align	4, 0x90
	.type	mix4,@function
mix4:                                   # @mix4
# %bb.0:
	movq	%rdx, %rax
	retq
.Lfunc_end22:
	.size	mix4, .Lfunc_end22-mix4
                                        # -- End function
	.globl	mix6                            # -- Begin function mix6
	.p2align	4, 0x90
	.type	mix6,@function
mix6:                                   # @mix6
# %bb.0:
	movq	%rcx, %rax
	retq
.Lfunc_end23:
	.size	mix6, .Lfunc_end23-mix6
                                        # -- End function
	.globl	mix1                            # -- Begin function mix1
	.p2align	4, 0x90
	.type	mix1,@function
mix1:                                   # @mix1
# %bb.0:
	#APP
	# result %xmm0 
	#NO_APP
	retq
.Lfunc_end24:
	.size	mix1, .Lfunc_end24-mix1
                                        # -- End function
	.globl	mix3                            # -- Begin function mix3
	.p2align	4, 0x90
	.type	mix3,@function
mix3:                                   # @mix3
# %bb.0:
	#APP
	# result %xmm1 
	#NO_APP
	retq
.Lfunc_end25:
	.size	mix3, .Lfunc_end25-mix3
                                        # -- End function
	.globl	mix5                            # -- Begin function mix5
	.p2align	4, 0x90
	.type	mix5,@function
mix5:                                   # @mix5
# %bb.0:
	#APP
	# result %xmm2 
	#NO_APP
	retq
.Lfunc_end26:
	.size	mix5, .Lfunc_end26-mix5
                                        # -- End function
	.globl	mix7                            # -- Begin function mix7
	.p2align	4, 0x90
	.type	mix7,@function
mix7:                                   # @mix7
# %bb.0:
	#APP
	# result %xmm3 
	#NO_APP
	retq
.Lfunc_end27:
	.size	mix7, .Lfunc_end27-mix7
                                        # -- End function
	.globl	pair                            # -- Begin function pair
	.p2align	4, 0x90
	.type	pair,@function
pair:                                   # @pair
# %bb.0:
	movl	$11, %eax
	movl	$22, %edx
	retq
.Lfunc_end28:
	.size	pair, .Lfunc_end28-pair
                                        # -- End function
	.globl	unnamed                         # -- Begin function unnamed
	.p2align	4, 0x90
	.type	unnamed,@function
unnamed:                                # @unnamed
# %bb.0:
	pushq	%rax
	movl	$7, %edi
	movl	$8, %esi
	movl	$9, %edx
	xorl	%eax, %eax
	callq	variadic@PLT
	popq	%rax
	retq
.Lfunc_end29:
	.size	unnamed, .Lfunc_end29-unnamed
                                        # -- End function
	.globl	unnameddouble                   # -- Begin function unnameddouble
	.p2align	4, 0x90
	.type	unnameddouble,@function
unnameddouble:                          # @unnameddouble
# %bb.0:
	pushq	%rax
	movl	$7, %edi
	movb	$1, %al
	callq	variadicdouble@PLT
	popq	%rax
	retq
.Lfunc_end30:
	.size	unnameddouble, .Lfunc_end30-unnameddouble
                                        # -- End function
	.globl	small                           # -- Begin function small
	.p2align	4, 0x90
	.type	small,@function
small:                                  # @small
# %bb.0:
	pushq	%rax
	movb	$1, -128(%rsp,%rdi)
	popq	%rax
	retq
.Lfunc_end31:
	.size	small, .Lfunc_end31-small
                                        # -- End function
	.globl	large                           # -- Begin function large
	.p2align	4, 0x90
	.type	large,@function
large:                                  # @large
# %bb.0:
	pushq	%rax
	movb	$1, -128(%rsp,%rdi)
	popq	%rax
	retq
.Lfunc_end32:
	.size	large, .Lfunc_end32-large
                                        # -- End function
	.globl	changes                         # -- Begin function changes
	.p2align	4, 0x90
	.type	changes,@function
changes:                                # @changes
# %bb.0:
	pushq	%rbp
	pushq	%r15
	pushq	%r14
	pushq	%r13
	pushq	%r12
	pushq	%rbx
	#APP
	#NO_APP
	popq	%rbx
	popq	%r12
	popq	%r13
	popq	%r14
	popq	%r15
	popq	%rbp
	retq
.Lfunc_end33:
	.size	changes, .Lfunc_end33-changes
                                        # -- End function
	.section	".note.GNU-stack","",@progbits
	.addrsig
