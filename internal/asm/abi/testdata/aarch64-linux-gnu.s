	.text
	.file	"calls.c"
	.globl	int0                            // -- Begin function int0
	.p2align	2
	.type	int0,@function
int0:                                   // @int0
// %bb.0:
	ret
.Lfunc_end0:
	.size	int0, .Lfunc_end0-int0
                                        // -- End function
	.globl	int1                            // -- Begin function int1
	.p2align	2
	.type	int1,@function
int1:                                   // @int1
// %bb.0:
	mov	x0, x1
	ret
.Lfunc_end1:
	.size	int1, .Lfunc_end1-int1
                                        // -- End function
	.globl	int2                            // -- Begin function int2
	.p2align	2
	.type	int2,@function
int2:                                   // @int2
// %bb.0:
	mov	x0, x2
	ret
.Lfunc_end2:
	.size	int2, .Lfunc_end2-int2
                                        // -- End function
	.globl	int3                            // -- Begin function int3
	.p2align	2
	.type	int3,@function
int3:                                   // @int3
// %bb.0:
	mov	x0, x3
	ret
.Lfunc_end3:
	.size	int3, .Lfunc_end3-int3
                                        // -- End function
	.globl	int4                            // -- Begin function int4
	.p2align	2
	.type	int4,@function
int4:                                   // @int4
// %bb.0:
	mov	x0, x4
	ret
.Lfunc_end4:
	.size	int4, .Lfunc_end4-int4
                                        // -- End function
	.globl	int5                            // -- Begin function int5
	.p2align	2
	.type	int5,@function
int5:                                   // @int5
// %bb.0:
	mov	x0, x5
	ret
.Lfunc_end5:
	.size	int5, .Lfunc_end5-int5
                                        // -- End function
	.globl	int6                            // -- Begin function int6
	.p2align	2
	.type	int6,@function
int6:                                   // @int6
// %bb.0:
	mov	x0, x6
	ret
.Lfunc_end6:
	.size	int6, .Lfunc_end6-int6
                                        // -- End function
	.globl	int7                            // -- Begin function int7
	.p2align	2
	.type	int7,@function
int7:                                   // @int7
// %bb.0:
	mov	x0, x7
	ret
.Lfunc_end7:
	.size	int7, .Lfunc_end7-int7
                                        // -- End function
	.globl	int8                            // -- Begin function int8
	.p2align	2
	.type	int8,@function
int8:                                   // @int8
// %bb.0:
	ldr	x0, [sp]
	ret
.Lfunc_end8:
	.size	int8, .Lfunc_end8-int8
                                        // -- End function
	.globl	int9                            // -- Begin function int9
	.p2align	2
	.type	int9,@function
int9:                                   // @int9
// %bb.0:
	ldr	x0, [sp, #8]
	ret
.Lfunc_end9:
	.size	int9, .Lfunc_end9-int9
                                        // -- End function
	.globl	vec0                            // -- Begin function vec0
	.p2align	2
	.type	vec0,@function
vec0:                                   // @vec0
// %bb.0:
	//APP
	// result v0 
	//NO_APP
	ret
.Lfunc_end10:
	.size	vec0, .Lfunc_end10-vec0
                                        // -- End function
	.globl	vec1                            // -- Begin function vec1
	.p2align	2
	.type	vec1,@function
vec1:                                   // @vec1
// %bb.0:
	//APP
	// result v1 
	//NO_APP
	ret
.Lfunc_end11:
	.size	vec1, .Lfunc_end11-vec1
                                        // -- End function
	.globl	vec2                            // -- Begin function vec2
	.p2align	2
	.type	vec2,@function
vec2:                                   // @vec2
// %bb.0:
	//APP
	// result v2 
	//NO_APP
	ret
.Lfunc_end12:
	.size	vec2, .Lfunc_end12-vec2
                                        // -- End function
	.globl	vec3                            // -- Begin function vec3
	.p2align	2
	.type	vec3,@function
vec3:                                   // @vec3
// %bb.0:
	//APP
	// result v3 
	//NO_APP
	ret
.Lfunc_end13:
	.size	vec3, .Lfunc_end13-vec3
                                        // -- End function
	.globl	vec4                            // -- Begin function vec4
	.p2align	2
	.type	vec4,@function
vec4:                                   // @vec4
// %bb.0:
	//APP
	// result v4 
	//NO_APP
	ret
.Lfunc_end14:
	.size	vec4, .Lfunc_end14-vec4
                                        // -- End function
	.globl	vec5                            // -- Begin function vec5
	.p2align	2
	.type	vec5,@function
vec5:                                   // @vec5
// %bb.0:
	//APP
	// result v5 
	//NO_APP
	ret
.Lfunc_end15:
	.size	vec5, .Lfunc_end15-vec5
                                        // -- End function
	.globl	vec6                            // -- Begin function vec6
	.p2align	2
	.type	vec6,@function
vec6:                                   // @vec6
// %bb.0:
	//APP
	// result v6 
	//NO_APP
	ret
.Lfunc_end16:
	.size	vec6, .Lfunc_end16-vec6
                                        // -- End function
	.globl	vec7                            // -- Begin function vec7
	.p2align	2
	.type	vec7,@function
vec7:                                   // @vec7
// %bb.0:
	//APP
	// result v7 
	//NO_APP
	ret
.Lfunc_end17:
	.size	vec7, .Lfunc_end17-vec7
                                        // -- End function
	.globl	vec8                            // -- Begin function vec8
	.p2align	2
	.type	vec8,@function
vec8:                                   // @vec8
// %bb.0:
	ldr	d0, [sp]
	//APP
	// result v0 
	//NO_APP
	ret
.Lfunc_end18:
	.size	vec8, .Lfunc_end18-vec8
                                        // -- End function
	.globl	vec9                            // -- Begin function vec9
	.p2align	2
	.type	vec9,@function
vec9:                                   // @vec9
// %bb.0:
	ldr	d0, [sp, #8]
	//APP
	// result v0 
	//NO_APP
	ret
.Lfunc_end19:
	.size	vec9, .Lfunc_end19-vec9
                                        // -- End function
	.globl	mix0                            // -- Begin function mix0
	.p2align	2
	.type	mix0,@function
mix0:                                   // @mix0
// %bb.0:
	ret
.Lfunc_end20:
	.size	mix0, .Lfunc_end20-mix0
                                        // -- End function
	.globl	mix2                            // -- Begin function mix2
	.p2align	2
	.type	mix2,@function
mix2:                                   // @mix2
// %bb.0:
	mov	x0, x1
	ret
.Lfunc_end21:
	.size	mix2, .Lfunc_end21-mix2
                                        // -- End function
	.globl	mix4                            // -- Begin function mix4
	.p2align	2
	.type	mix4,@function
mix4:                                   // @mix4
// %bb.0:
	mov	x0, x2
	ret
.Lfunc_end22:
	.size	mix4, .Lfunc_end22-mix4
                                        // -- End function
	.globl	mix6                            // -- Begin function mix6
	.p2align	2
	.type	mix6,@function
mix6:                                   // @mix6
// %bb.0:
	mov	x0, x3
	ret
.Lfunc_end23:
	.size	mix6, .Lfunc_end23-mix6
                                        // -- End function
	.globl	mix1                            // -- Begin function mix1
	.p2align	2
	.type	mix1,@function
mix1:                                   // @mix1
// %bb.0:
	//APP
	// result v0 
	//NO_APP
	ret
.Lfunc_end24:
	.size	mix1, .Lfunc_end24-mix1
                                        // -- End function
	.globl	mix3                            // -- Begin function mix3
	.p2align	2
	.type	mix3,@function
mix3:                                   // @mix3
// %bb.0:
	//APP
	// result v1 
	//NO_APP
	ret
.Lfunc_end25:
	.size	mix3, .Lfunc_end25-mix3
                                        // -- End function
	.globl	mix5                            // -- Begin function mix5
	.p2align	2
	.type	mix5,@function
mix5:                                   // @mix5
// %bb.0:
	//APP
	// result v2 
	//NO_APP
	ret
.Lfunc_end26:
	.size	mix5, .Lfunc_end26-mix5
                                        // -- End function
	.globl	mix7                            // -- Begin function mix7
	.p2align	2
	.type	mix7,@function
mix7:                                   // @mix7
// %bb.0:
	//APP
	// result v3 
	//NO_APP
	ret
.Lfunc_end27:
	.size	mix7, .Lfunc_end27-mix7
                                        // -- End function
	.globl	pair                            // -- Begin function pair
	.p2align	2
	.type	pair,@function
pair:                                   // @pair
// %bb.0:
	mov	w0, #11
	mov	w1, #22
	ret
.Lfunc_end28:
	.size	pair, .Lfunc_end28-pair
                                        // -- End function
	.globl	unnamed                         // -- Begin function unnamed
	.p2align	2
	.type	unnamed,@function
unnamed:                                // @unnamed
// %bb.0:
	str	x30, [sp, #-16]!                // 8-byte Folded Spill
	mov	w0, #7
	mov	w1, #8
	mov	w2, #9
	bl	variadic
	ldr	x30, [sp], #16                  // 8-byte Folded Reload
	ret
.Lfunc_end29:
	.size	unnamed, .Lfunc_end29-unnamed
                                        // -- End function
	.globl	unnameddouble                   // -- Begin function unnameddouble
	.p2align	2
	.type	unnameddouble,@function
unnameddouble:                          // @unnameddouble
// %bb.0:
	str	x30, [sp, #-16]!                // 8-byte Folded Spill
	mov	w0, #7
	bl	variadicdouble
	ldr	x30, [sp], #16                  // 8-byte Folded Reload
	ret
.Lfunc_end30:
	.size	unnameddouble, .Lfunc_end30-unnameddouble
                                        // -- End function
	.globl	small                           // -- Begin function small
	.p2align	2
	.type	small,@function
small:                                  // @small
// %bb.0:
	sub	sp, sp, #128
	mov	x8, sp
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #128
	ret
.Lfunc_end31:
	.size	small, .Lfunc_end31-small
                                        // -- End function
	.globl	large                           // -- Begin function large
	.p2align	2
	.type	large,@function
large:                                  // @large
// %bb.0:
	sub	sp, sp, #144
	add	x8, sp, #8
	mov	w9, #1
	strb	w9, [x8, x0]
	add	sp, sp, #144
	ret
.Lfunc_end32:
	.size	large, .Lfunc_end32-large
                                        // -- End function
	.globl	changes                         // -- Begin function changes
	.p2align	2
	.type	changes,@function
changes:                                // @changes
// %bb.0:
	stp	d15, d14, [sp, #-160]!          // 16-byte Folded Spill
	stp	d13, d12, [sp, #16]             // 16-byte Folded Spill
	stp	d11, d10, [sp, #32]             // 16-byte Folded Spill
	stp	d9, d8, [sp, #48]               // 16-byte Folded Spill
	stp	x29, x30, [sp, #64]             // 16-byte Folded Spill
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
	ldp	x29, x30, [sp, #64]             // 16-byte Folded Reload
	ldp	d9, d8, [sp, #48]               // 16-byte Folded Reload
	ldp	d11, d10, [sp, #32]             // 16-byte Folded Reload
	ldp	d13, d12, [sp, #16]             // 16-byte Folded Reload
	ldp	d15, d14, [sp], #160            // 16-byte Folded Reload
	ret
.Lfunc_end33:
	.size	changes, .Lfunc_end33-changes
                                        // -- End function
	.globl	platform                        // -- Begin function platform
	.p2align	2
	.type	platform,@function
platform:                               // @platform
// %bb.0:
	str	x23, [sp, #-48]!                // 8-byte Folded Spill
	stp	x22, x21, [sp, #16]             // 16-byte Folded Spill
	add	x21, x0, #21
	stp	x20, x19, [sp, #32]             // 16-byte Folded Spill
	add	x19, x0, #19
	add	x20, x0, #20
	add	x22, x0, #22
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
	add	x18, x0, #11
	add	x1, x0, #12
	add	x2, x0, #13
	add	x3, x0, #14
	add	x4, x0, #15
	add	x5, x0, #16
	add	x6, x0, #17
	add	x7, x0, #18
	add	x23, x0, #23
	//APP
	// result x0 x8 x9 x10 x11 x12 x13 x14 x15 x16 x17 x18 x1 x2 x3 x4 x5 x6 x7 x19 x20 x21 x22 x23 
	//NO_APP
	ldp	x20, x19, [sp, #32]             // 16-byte Folded Reload
	ldp	x22, x21, [sp, #16]             // 16-byte Folded Reload
	ldr	x23, [sp], #48                  // 8-byte Folded Reload
	ret
.Lfunc_end34:
	.size	platform, .Lfunc_end34-platform
                                        // -- End function
	.section	".note.GNU-stack","",@progbits
	.addrsig
