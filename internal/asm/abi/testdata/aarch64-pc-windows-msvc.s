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
	.globl	int0                            // -- Begin function int0
	.p2align	2
int0:                                   // @int0
// %bb.0:
	ret
                                        // -- End function
	.def	int1;
	.scl	2;
	.type	32;
	.endef
	.globl	int1                            // -- Begin function int1
	.p2align	2
int1:                                   // @int1
// %bb.0:
	mov	x0, x1
	ret
                                        // -- End function
	.def	int2;
	.scl	2;
	.type	32;
	.endef
	.globl	int2                            // -- Begin function int2
	.p2align	2
int2:                                   // @int2
// %bb.0:
	mov	x0, x2
	ret
                                        // -- End function
	.def	int3;
	.scl	2;
	.type	32;
	.endef
	.globl	int3                            // -- Begin function int3
	.p2align	2
int3:                                   // @int3
// %bb.0:
	mov	x0, x3
	ret
                                        // -- End function
	.def	int4;
	.scl	2;
	.type	32;
	.endef
	.globl	int4                            // -- Begin function int4
	.p2align	2
int4:                                   // @int4
// %bb.0:
	mov	x0, x4
	ret
                                        // -- End function
	.def	int5;
	.scl	2;
	.type	32;
	.endef
	.globl	int5                            // -- Begin function int5
	.p2align	2
int5:                                   // @int5
// %bb.0:
	mov	x0, x5
	ret
                                        // -- End function
	.def	int6;
	.scl	2;
	.type	32;
	.endef
	.globl	int6                            // -- Begin function int6
	.p2align	2
int6:                                   // @int6
// %bb.0:
	mov	x0, x6
	ret
                                        // -- End function
	.def	int7;
	.scl	2;
	.type	32;
	.endef
	.globl	int7                            // -- Begin function int7
	.p2align	2
int7:                                   // @int7
// %bb.0:
	mov	x0, x7
	ret
                                        // -- End function
	.def	int8;
	.scl	2;
	.type	32;
	.endef
	.globl	int8                            // -- Begin function int8
	.p2align	2
int8:                                   // @int8
// %bb.0:
	ldr	x0, [sp]
	ret
                                        // -- End function
	.def	int9;
	.scl	2;
	.type	32;
	.endef
	.globl	int9                            // -- Begin function int9
	.p2align	2
int9:                                   // @int9
// %bb.0:
	ldr	x0, [sp, #8]
	ret
                                        // -- End function
	.def	vec0;
	.scl	2;
	.type	32;
	.endef
	.globl	vec0                            // -- Begin function vec0
	.p2align	2
vec0:                                   // @vec0
// %bb.0:
	//APP
	// result v0 
	//NO_APP
	ret
                                        // -- End function
	.def	vec1;
	.scl	2;
	.type	32;
	.endef
	.globl	vec1                            // -- Begin function vec1
	.p2align	2
vec1:                                   // @vec1
// %bb.0:
	//APP
	// result v1 
	//NO_APP
	ret
                                        // -- End function
	.def	vec2;
	.scl	2;
	.type	32;
	.endef
	.globl	vec2                            // -- Begin function vec2
	.p2align	2
vec2:                                   // @vec2
// %bb.0:
	//APP
	// result v2 
	//NO_APP
	ret
                                        // -- End function
	.def	vec3;
	.scl	2;
	.type	32;
	.endef
	.globl	vec3                            // -- Begin function vec3
	.p2align	2
vec3:                                   // @vec3
// %bb.0:
	//APP
	// result v3 
	//NO_APP
	ret
                                        // -- End function
	.def	vec4;
	.scl	2;
	.type	32;
	.endef
	.globl	vec4                            // -- Begin function vec4
	.p2align	2
vec4:                                   // @vec4
// %bb.0:
	//APP
	// result v4 
	//NO_APP
	ret
                                        // -- End function
	.def	vec5;
	.scl	2;
	.type	32;
	.endef
	.globl	vec5                            // -- Begin function vec5
	.p2align	2
vec5:                                   // @vec5
// %bb.0:
	//APP
	// result v5 
	//NO_APP
	ret
                                        // -- End function
	.def	vec6;
	.scl	2;
	.type	32;
	.endef
	.globl	vec6                            // -- Begin function vec6
	.p2align	2
vec6:                                   // @vec6
// %bb.0:
	//APP
	// result v6 
	//NO_APP
	ret
                                        // -- End function
	.def	vec7;
	.scl	2;
	.type	32;
	.endef
	.globl	vec7                            // -- Begin function vec7
	.p2align	2
vec7:                                   // @vec7
// %bb.0:
	//APP
	// result v7 
	//NO_APP
	ret
                                        // -- End function
	.def	vec8;
	.scl	2;
	.type	32;
	.endef
	.globl	vec8                            // -- Begin function vec8
	.p2align	2
vec8:                                   // @vec8
// %bb.0:
	ldr	d0, [sp]
	//APP
	// result v0 
	//NO_APP
	ret
                                        // -- End function
	.def	vec9;
	.scl	2;
	.type	32;
	.endef
	.globl	vec9                            // -- Begin function vec9
	.p2align	2
vec9:                                   // @vec9
// %bb.0:
	ldr	d0, [sp, #8]
	//APP
	// result v0 
	//NO_APP
	ret
                                        // -- End function
	.def	mix0;
	.scl	2;
	.type	32;
	.endef
	.globl	mix0                            // -- Begin function mix0
	.p2align	2
mix0:                                   // @mix0
// %bb.0:
	ret
                                        // -- End function
	.def	mix2;
	.scl	2;
	.type	32;
	.endef
	.globl	mix2                            // -- Begin function mix2
	.p2align	2
mix2:                                   // @mix2
// %bb.0:
	mov	x0, x1
	ret
                                        // -- End function
	.def	mix4;
	.scl	2;
	.type	32;
	.endef
	.globl	mix4                            // -- Begin function mix4
	.p2align	2
mix4:                                   // @mix4
// %bb.0:
	mov	x0, x2
	ret
                                        // -- End function
	.def	mix6;
	.scl	2;
	.type	32;
	.endef
	.globl	mix6                            // -- Begin function mix6
	.p2align	2
mix6:                                   // @mix6
// %bb.0:
	mov	x0, x3
	ret
                                        // -- End function
	.def	mix1;
	.scl	2;
	.type	32;
	.endef
	.globl	mix1                            // -- Begin function mix1
	.p2align	2
mix1:                                   // @mix1
// %bb.0:
	//APP
	// result v0 
	//NO_APP
	ret
                                        // -- End function
	.def	mix3;
	.scl	2;
	.type	32;
	.endef
	.globl	mix3                            // -- Begin function mix3
	.p2align	2
mix3:                                   // @mix3
// %bb.0:
	//APP
	// result v1 
	//NO_APP
	ret
                                        // -- End function
	.def	mix5;
	.scl	2;
	.type	32;
	.endef
	.globl	mix5                            // -- Begin function mix5
	.p2align	2
mix5:                                   // @mix5
// %bb.0:
	//APP
	// result v2 
	//NO_APP
	ret
                                        // -- End function
	.def	mix7;
	.scl	2;
	.type	32;
	.endef
	.globl	mix7                            // -- Begin function mix7
	.p2align	2
mix7:                                   // @mix7
// %bb.0:
	//APP
	// result v3 
	//NO_APP
	ret
                                        // -- End function
	.def	pair;
	.scl	2;
	.type	32;
	.endef
	.globl	pair                            // -- Begin function pair
	.p2align	2
pair:                                   // @pair
// %bb.0:
	mov	w0, #11
	mov	w1, #22
	ret
                                        // -- End function
	.def	unnamed;
	.scl	2;
	.type	32;
	.endef
	.globl	unnamed                         // -- Begin function unnamed
	.p2align	2
unnamed:                                // @unnamed
// %bb.0:
	str	x30, [sp, #-16]!                // 8-byte Folded Spill
	mov	w0, #7
	mov	w1, #8
	mov	w2, #9
	bl	variadic
	ldr	x30, [sp], #16                  // 8-byte Folded Reload
	ret
                                        // -- End function
	.def	unnameddouble;
	.scl	2;
	.type	32;
	.endef
	.globl	unnameddouble                   // -- Begin function unnameddouble
	.p2align	2
unnameddouble:                          // @unnameddouble
// %bb.0:
	str	x30, [sp, #-16]!                // 8-byte Folded Spill
	fmov	x1, d0
	mov	w0, #7
	bl	variadicdouble
	ldr	x30, [sp], #16                  // 8-byte Folded Reload
	ret
                                        // -- End function
	.def	small;
	.scl	2;
	.type	32;
	.endef
	.globl	small                           // -- Begin function small
	.p2align	2
small:                                  // @small
// %bb.0:
	sub	sp, sp, #128
	mov	x8, sp
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #128
	ret
                                        // -- End function
	.def	large;
	.scl	2;
	.type	32;
	.endef
	.globl	large                           // -- Begin function large
	.p2align	2
large:                                  // @large
// %bb.0:
	sub	sp, sp, #144
	add	x8, sp, #8
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #144
	ret
                                        // -- End function
	.def	changes;
	.scl	2;
	.type	32;
	.endef
	.globl	changes                         // -- Begin function changes
	.p2align	2
changes:                                // @changes
// %bb.0:
	stp	d15, d14, [sp, #-160]!          // 16-byte Folded Spill
	stp	d13, d12, [sp, #16]             // 16-byte Folded Spill
	stp	d11, d10, [sp, #32]             // 16-byte Folded Spill
	stp	d9, d8, [sp, #48]               // 16-byte Folded Spill
	stp	x30, x29, [sp, #64]             // 16-byte Folded Spill
	stp	x28, x27, [sp, #80]             // 16-byte Folded Spill
	stp	x26, x25, [sp, #96]             // 16-byte Folded Spill
	stp	x24, x23, [sp, #112]            // 16-byte Folded Spill
	stp	x22, x21, [sp, #128]            // 16-byte Folded Spill
	stp	x20, x19, [sp, #144]            // 16-byte Folded Spill
	//APP
	//NO_APP
	ldp	x20, x19, [sp, #144]            // 16-byte Folded Reload
	ldp	x22, x21, [sp, #128]            // 16-byte Folded Reload
	ldp	x24, x23, [sp, #112]            // 16-byte Folded Reload
	ldp	x26, x25, [sp, #96]             // 16-byte Folded Reload
	ldp	x28, x27, [sp, #80]             // 16-byte Folded Reload
	ldp	x30, x29, [sp, #64]             // 16-byte Folded Reload
	ldp	d9, d8, [sp, #48]               // 16-byte Folded Reload
	ldp	d11, d10, [sp, #32]             // 16-byte Folded Reload
	ldp	d13, d12, [sp, #16]             // 16-byte Folded Reload
	ldp	d15, d14, [sp], #160            // 16-byte Folded Reload
	ret
                                        // -- End function
	.def	platform;
	.scl	2;
	.type	32;
	.endef
	.globl	platform                        // -- Begin function platform
	.p2align	2
platform:                               // @platform
// %bb.0:
	stp	x24, x23, [sp, #-48]!           // 16-byte Folded Spill
	stp	x22, x21, [sp, #16]             // 16-byte Folded Spill
	add	x21, x0, #20
	stp	x20, x19, [sp, #32]             // 16-byte Folded Spill
	add	x19, x0, #18
	add	x20, x0, #19
	add	x22, x0, #21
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
	add	x23, x0, #22
	add	x24, x0, #23
	//APP
	// result x0 x8 x9 x10 x11 x12 x13 x14 x15 x16 x17 x1 x2 x3 x4 x5 x6 x7 x19 x20 x21 x22 x23 x24 
	//NO_APP
	ldp	x20, x19, [sp, #32]             // 16-byte Folded Reload
	ldp	x22, x21, [sp, #16]             // 16-byte Folded Reload
	ldp	x24, x23, [sp], #48             // 16-byte Folded Reload
	ret
                                        // -- End function
	.addrsig
