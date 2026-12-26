	.section	__TEXT,__text,regular,pure_instructions
	.build_version macos, 11, 0
	.globl	_int0                           ## -- Begin function int0
	.p2align	4, 0x90
_int0:                                  ## @int0
## %bb.0:
	movq	%rdi, %rax
	retq
                                        ## -- End function
	.globl	_int1                           ## -- Begin function int1
	.p2align	4, 0x90
_int1:                                  ## @int1
## %bb.0:
	movq	%rsi, %rax
	retq
                                        ## -- End function
	.globl	_int2                           ## -- Begin function int2
	.p2align	4, 0x90
_int2:                                  ## @int2
## %bb.0:
	movq	%rdx, %rax
	retq
                                        ## -- End function
	.globl	_int3                           ## -- Begin function int3
	.p2align	4, 0x90
_int3:                                  ## @int3
## %bb.0:
	movq	%rcx, %rax
	retq
                                        ## -- End function
	.globl	_int4                           ## -- Begin function int4
	.p2align	4, 0x90
_int4:                                  ## @int4
## %bb.0:
	movq	%r8, %rax
	retq
                                        ## -- End function
	.globl	_int5                           ## -- Begin function int5
	.p2align	4, 0x90
_int5:                                  ## @int5
## %bb.0:
	movq	%r9, %rax
	retq
                                        ## -- End function
	.globl	_int6                           ## -- Begin function int6
	.p2align	4, 0x90
_int6:                                  ## @int6
## %bb.0:
	movq	8(%rsp), %rax
	retq
                                        ## -- End function
	.globl	_int7                           ## -- Begin function int7
	.p2align	4, 0x90
_int7:                                  ## @int7
## %bb.0:
	movq	16(%rsp), %rax
	retq
                                        ## -- End function
	.globl	_int8                           ## -- Begin function int8
	.p2align	4, 0x90
_int8:                                  ## @int8
## %bb.0:
	movq	24(%rsp), %rax
	retq
                                        ## -- End function
	.globl	_int9                           ## -- Begin function int9
	.p2align	4, 0x90
_int9:                                  ## @int9
## %bb.0:
	movq	32(%rsp), %rax
	retq
                                        ## -- End function
	.globl	_vec0                           ## -- Begin function vec0
	.p2align	4, 0x90
_vec0:                                  ## @vec0
## %bb.0:
	## InlineAsm Start
	## result %xmm0 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec1                           ## -- Begin function vec1
	.p2align	4, 0x90
_vec1:                                  ## @vec1
## %bb.0:
	## InlineAsm Start
	## result %xmm1 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec2                           ## -- Begin function vec2
	.p2align	4, 0x90
_vec2:                                  ## @vec2
## %bb.0:
	## InlineAsm Start
	## result %xmm2 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec3                           ## -- Begin function vec3
	.p2align	4, 0x90
_vec3:                                  ## @vec3
## %bb.0:
	## InlineAsm Start
	## result %xmm3 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec4                           ## -- Begin function vec4
	.p2align	4, 0x90
_vec4:                                  ## @vec4
## %bb.0:
	## InlineAsm Start
	## result %xmm4 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec5                           ## -- Begin function vec5
	.p2align	4, 0x90
_vec5:                                  ## @vec5
## %bb.0:
	## InlineAsm Start
	## result %xmm5 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec6                           ## -- Begin function vec6
	.p2align	4, 0x90
_vec6:                                  ## @vec6
## %bb.0:
	## InlineAsm Start
	## result %xmm6 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec7                           ## -- Begin function vec7
	.p2align	4, 0x90
_vec7:                                  ## @vec7
## %bb.0:
	## InlineAsm Start
	## result %xmm7 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec8                           ## -- Begin function vec8
	.p2align	4, 0x90
_vec8:                                  ## @vec8
## %bb.0:
	movsd	8(%rsp), %xmm0                  ## xmm0 = mem[0],zero
	## InlineAsm Start
	## result %xmm0 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_vec9                           ## -- Begin function vec9
	.p2align	4, 0x90
_vec9:                                  ## @vec9
## %bb.0:
	movsd	16(%rsp), %xmm0                 ## xmm0 = mem[0],zero
	## InlineAsm Start
	## result %xmm0 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_mix0                           ## -- Begin function mix0
	.p2align	4, 0x90
_mix0:                                  ## @mix0
## %bb.0:
	movq	%rdi, %rax
	retq
                                        ## -- End function
	.globl	_mix2                           ## -- Begin function mix2
	.p2align	4, 0x90
_mix2:                                  ## @mix2
## %bb.0:
	movq	%rsi, %rax
	retq
                                        ## -- End function
	.globl	_mix4                           ## -- Begin function mix4
	.p2align	4, 0x90
_mix4:                                  ## @mix4
## %bb.0:
	movq	%rdx, %rax
	retq
                                        ## -- End function
	.globl	_mix6                           ## -- Begin function mix6
	.p2align	4, 0x90
_mix6:                                  ## @mix6
## %bb.0:
	movq	%rcx, %rax
	retq
                                        ## -- End function
	.globl	_mix1                           ## -- Begin function mix1
	.p2align	4, 0x90
_mix1:                                  ## @mix1
## %bb.0:
	## InlineAsm Start
	## result %xmm0 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_mix3                           ## -- Begin function mix3
	.p2align	4, 0x90
_mix3:                                  ## @mix3
## %bb.0:
	## InlineAsm Start
	## result %xmm1 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_mix5                           ## -- Begin function mix5
	.p2align	4, 0x90
_mix5:                                  ## @mix5
## %bb.0:
	## InlineAsm Start
	## result %xmm2 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_mix7                           ## -- Begin function mix7
	.p2align	4, 0x90
_mix7:                                  ## @mix7
## %bb.0:
	## InlineAsm Start
	## result %xmm3 
	## InlineAsm End
	retq
                                        ## -- End function
	.globl	_pair                           ## -- Begin function pair
	.p2align	4, 0x90
_pair:                                  ## @pair
## %bb.0:
	movl	$11, %eax
	movl	$22, %edx
	retq
                                        ## -- End function
	.globl	_unnamed                        ## -- Begin function unnamed
	.p2align	4, 0x90
_unnamed:                               ## @unnamed
## %bb.0:
	pushq	%rax
	movl	$7, %edi
	movl	$8, %esi
	movl	$9, %edx
	xorl	%eax, %eax
	callq	_variadic
	popq	%rax
	retq
                                        ## -- End function
	.globl	_unnameddouble                  ## -- Begin function unnameddouble
	.p2align	4, 0x90
_unnameddouble:                         ## @unnameddouble
## %bb.0:
	pushq	%rax
	movl	$7, %edi
	movb	$1, %al
	callq	_variadicdouble
	popq	%rax
	retq
                                        ## -- End function
	.globl	_small                          ## -- Begin function small
	.p2align	4, 0x90
_small:                                 ## @small
## %bb.0:
	pushq	%rax
	movb	$1, -128(%rsp,%rdi)
	popq	%rax
	retq
                                        ## -- End function
	.globl	_large                          ## -- Begin function large
	.p2align	4, 0x90
_large:                                 ## @large
## %bb.0:
	pushq	%rax
	movb	$1, -128(%rsp,%rdi)
	popq	%rax
	retq
                                        ## -- End function
	.globl	_changes                        ## -- Begin function changes
	.p2align	4, 0x90
_changes:                               ## @changes
## %bb.0:
	pushq	%rbp
	pushq	%r15
	pushq	%r14
	pushq	%r13
	pushq	%r12
	pushq	%rbx
	## InlineAsm Start
	## InlineAsm End
	popq	%rbx
	popq	%r12
	popq	%r13
	popq	%r14
	popq	%r15
	popq	%rbp
	retq
                                        ## -- End function
.subsections_via_symbols
