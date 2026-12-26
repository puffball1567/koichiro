	.section	__TEXT,__text,regular,pure_instructions
	.build_version macos, 11, 0
	.globl	_int0                           ; -- Begin function int0
	.p2align	2
_int0:                                  ; @int0
; %bb.0:
	ret
                                        ; -- End function
	.globl	_int1                           ; -- Begin function int1
	.p2align	2
_int1:                                  ; @int1
; %bb.0:
	mov	x0, x1
	ret
                                        ; -- End function
	.globl	_int2                           ; -- Begin function int2
	.p2align	2
_int2:                                  ; @int2
; %bb.0:
	mov	x0, x2
	ret
                                        ; -- End function
	.globl	_int3                           ; -- Begin function int3
	.p2align	2
_int3:                                  ; @int3
; %bb.0:
	mov	x0, x3
	ret
                                        ; -- End function
	.globl	_int4                           ; -- Begin function int4
	.p2align	2
_int4:                                  ; @int4
; %bb.0:
	mov	x0, x4
	ret
                                        ; -- End function
	.globl	_int5                           ; -- Begin function int5
	.p2align	2
_int5:                                  ; @int5
; %bb.0:
	mov	x0, x5
	ret
                                        ; -- End function
	.globl	_int6                           ; -- Begin function int6
	.p2align	2
_int6:                                  ; @int6
; %bb.0:
	mov	x0, x6
	ret
                                        ; -- End function
	.globl	_int7                           ; -- Begin function int7
	.p2align	2
_int7:                                  ; @int7
; %bb.0:
	mov	x0, x7
	ret
                                        ; -- End function
	.globl	_int8                           ; -- Begin function int8
	.p2align	2
_int8:                                  ; @int8
; %bb.0:
	ldr	x0, [sp]
	ret
                                        ; -- End function
	.globl	_int9                           ; -- Begin function int9
	.p2align	2
_int9:                                  ; @int9
; %bb.0:
	ldr	x0, [sp, #8]
	ret
                                        ; -- End function
	.globl	_vec0                           ; -- Begin function vec0
	.p2align	2
_vec0:                                  ; @vec0
; %bb.0:
	; InlineAsm Start
	; result v0 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec1                           ; -- Begin function vec1
	.p2align	2
_vec1:                                  ; @vec1
; %bb.0:
	; InlineAsm Start
	; result v1 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec2                           ; -- Begin function vec2
	.p2align	2
_vec2:                                  ; @vec2
; %bb.0:
	; InlineAsm Start
	; result v2 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec3                           ; -- Begin function vec3
	.p2align	2
_vec3:                                  ; @vec3
; %bb.0:
	; InlineAsm Start
	; result v3 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec4                           ; -- Begin function vec4
	.p2align	2
_vec4:                                  ; @vec4
; %bb.0:
	; InlineAsm Start
	; result v4 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec5                           ; -- Begin function vec5
	.p2align	2
_vec5:                                  ; @vec5
; %bb.0:
	; InlineAsm Start
	; result v5 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec6                           ; -- Begin function vec6
	.p2align	2
_vec6:                                  ; @vec6
; %bb.0:
	; InlineAsm Start
	; result v6 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec7                           ; -- Begin function vec7
	.p2align	2
_vec7:                                  ; @vec7
; %bb.0:
	; InlineAsm Start
	; result v7 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec8                           ; -- Begin function vec8
	.p2align	2
_vec8:                                  ; @vec8
; %bb.0:
	ldr	d0, [sp]
	; InlineAsm Start
	; result v0 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_vec9                           ; -- Begin function vec9
	.p2align	2
_vec9:                                  ; @vec9
; %bb.0:
	ldr	d0, [sp, #8]
	; InlineAsm Start
	; result v0 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_mix0                           ; -- Begin function mix0
	.p2align	2
_mix0:                                  ; @mix0
; %bb.0:
	ret
                                        ; -- End function
	.globl	_mix2                           ; -- Begin function mix2
	.p2align	2
_mix2:                                  ; @mix2
; %bb.0:
	mov	x0, x1
	ret
                                        ; -- End function
	.globl	_mix4                           ; -- Begin function mix4
	.p2align	2
_mix4:                                  ; @mix4
; %bb.0:
	mov	x0, x2
	ret
                                        ; -- End function
	.globl	_mix6                           ; -- Begin function mix6
	.p2align	2
_mix6:                                  ; @mix6
; %bb.0:
	mov	x0, x3
	ret
                                        ; -- End function
	.globl	_mix1                           ; -- Begin function mix1
	.p2align	2
_mix1:                                  ; @mix1
; %bb.0:
	; InlineAsm Start
	; result v0 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_mix3                           ; -- Begin function mix3
	.p2align	2
_mix3:                                  ; @mix3
; %bb.0:
	; InlineAsm Start
	; result v1 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_mix5                           ; -- Begin function mix5
	.p2align	2
_mix5:                                  ; @mix5
; %bb.0:
	; InlineAsm Start
	; result v2 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_mix7                           ; -- Begin function mix7
	.p2align	2
_mix7:                                  ; @mix7
; %bb.0:
	; InlineAsm Start
	; result v3 
	; InlineAsm End
	ret
                                        ; -- End function
	.globl	_pair                           ; -- Begin function pair
	.p2align	2
_pair:                                  ; @pair
; %bb.0:
	mov	w0, #11
	mov	w1, #22
	ret
                                        ; -- End function
	.globl	_unnamed                        ; -- Begin function unnamed
	.p2align	2
_unnamed:                               ; @unnamed
; %bb.0:
	sub	sp, sp, #32
	stp	x29, x30, [sp, #16]             ; 16-byte Folded Spill
	mov	w8, #9
	mov	w9, #8
	stp	x9, x8, [sp]
	mov	w0, #7
	bl	_variadic
	ldp	x29, x30, [sp, #16]             ; 16-byte Folded Reload
	add	sp, sp, #32
	ret
                                        ; -- End function
	.globl	_unnameddouble                  ; -- Begin function unnameddouble
	.p2align	2
_unnameddouble:                         ; @unnameddouble
; %bb.0:
	sub	sp, sp, #32
	stp	x29, x30, [sp, #16]             ; 16-byte Folded Spill
	str	d0, [sp]
	mov	w0, #7
	bl	_variadicdouble
	ldp	x29, x30, [sp, #16]             ; 16-byte Folded Reload
	add	sp, sp, #32
	ret
                                        ; -- End function
	.globl	_small                          ; -- Begin function small
	.p2align	2
_small:                                 ; @small
; %bb.0:
	sub	sp, sp, #128
	mov	x8, sp
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #128
	ret
                                        ; -- End function
	.globl	_large                          ; -- Begin function large
	.p2align	2
_large:                                 ; @large
; %bb.0:
	sub	sp, sp, #144
	add	x8, sp, #8
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #144
	ret
                                        ; -- End function
	.globl	_changes                        ; -- Begin function changes
	.p2align	2
_changes:                               ; @changes
; %bb.0:
	stp	d15, d14, [sp, #-160]!          ; 16-byte Folded Spill
	stp	d13, d12, [sp, #16]             ; 16-byte Folded Spill
	stp	d11, d10, [sp, #32]             ; 16-byte Folded Spill
	stp	d9, d8, [sp, #48]               ; 16-byte Folded Spill
	stp	x28, x27, [sp, #64]             ; 16-byte Folded Spill
	stp	x26, x25, [sp, #80]             ; 16-byte Folded Spill
	stp	x24, x23, [sp, #96]             ; 16-byte Folded Spill
	stp	x22, x21, [sp, #112]            ; 16-byte Folded Spill
	stp	x20, x19, [sp, #128]            ; 16-byte Folded Spill
	stp	x29, x30, [sp, #144]            ; 16-byte Folded Spill
	; InlineAsm Start
	; InlineAsm End
	ldp	x29, x30, [sp, #144]            ; 16-byte Folded Reload
	ldp	x20, x19, [sp, #128]            ; 16-byte Folded Reload
	ldp	x22, x21, [sp, #112]            ; 16-byte Folded Reload
	ldp	x24, x23, [sp, #96]             ; 16-byte Folded Reload
	ldp	x26, x25, [sp, #80]             ; 16-byte Folded Reload
	ldp	x28, x27, [sp, #64]             ; 16-byte Folded Reload
	ldp	d9, d8, [sp, #48]               ; 16-byte Folded Reload
	ldp	d11, d10, [sp, #32]             ; 16-byte Folded Reload
	ldp	d13, d12, [sp, #16]             ; 16-byte Folded Reload
	ldp	d15, d14, [sp], #160            ; 16-byte Folded Reload
	ret
                                        ; -- End function
	.globl	_platform                       ; -- Begin function platform
	.p2align	2
_platform:                              ; @platform
; %bb.0:
	stp	x24, x23, [sp, #-48]!           ; 16-byte Folded Spill
	stp	x22, x21, [sp, #16]             ; 16-byte Folded Spill
	stp	x20, x19, [sp, #32]             ; 16-byte Folded Spill
	add	x8, x0, #1
	add	x9, x0, #2
	add	x10, x0, #3
	add	x11, x0, #4
	add	x12, x0, #5
	add	x13, x0, #6
	add	x14, x0, #7
	add	x15, x0, #8
	add	x16, x0, #9
	add	x17, x0, #10
	add	x1, x0, #11
	add	x2, x0, #12
	add	x3, x0, #13
	add	x4, x0, #14
	add	x5, x0, #15
	add	x6, x0, #16
	add	x7, x0, #17
	add	x19, x0, #18
	add	x20, x0, #19
	add	x21, x0, #20
	add	x22, x0, #21
	add	x23, x0, #22
	add	x24, x0, #23
	; InlineAsm Start
	; result x0 x8 x9 x10 x11 x12 x13 x14 x15 x16 x17 x1 x2 x3 x4 x5 x6 x7 x19 x20 x21 x22 x23 x24 
	; InlineAsm End
	ldp	x20, x19, [sp, #32]             ; 16-byte Folded Reload
	ldp	x22, x21, [sp, #16]             ; 16-byte Folded Reload
	ldp	x24, x23, [sp], #48             ; 16-byte Folded Reload
	ret
                                        ; -- End function
.subsections_via_symbols
