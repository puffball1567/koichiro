mov x0, #1+2<<3
mov x0, #1|2+4
mov x0, #6!1
mov x0, #7%2
mov x0, #010
mov x0, #5UL
mov x0, #'a'
mov x0, #0b11
mov x0, #- 4
mov x0, #~0
mov x0, #(1<<4)|3
mov x0, x31
fcmp d0, #0.0
fmov d0, #1.0
fmov d0, #-1.5e0
fmov d0, xzr
nop // comment
nop /* comment */
ldr x0, [x1, xzr]
ldr x0, [x1, x2]
ldr x0, [x1, w2, uxtw]
ldr x0, [x1, w2, uxtw 3]
ldr x0, [x1, w2, sxtw #3]
ldr x0, [x1, x2, lsl 3]
ldr x0, [x1, x2, sxtx #3]
ldr x0, [x1, #8*2]
ldr x0, [x1, #-8]!
ldr x0, [x1], #8
ldr x0, [sp], 16
ldp x29, lr, [sp], #16
stp fp, x30, [sp, #-16]!
LDR X0, [X1, X2, LSL #3]
ldr q0, [x0, #16]
prfm pldl1keep, [x0]
prfm #3, [x0]
prfum pldl1keep, [x0, #1]
dsb #15
dsb SY
dmb ish
isb
isb sy
msr S3_0_C1_C2_3, x0
mrs x0, s3_0_c1_c2_3
mrs x0, nzcv
mrs x0, TPIDR_EL0
msr fpcr, xzr
msr daifset, #2
sys #3, C7, C5, #1, x0
sys 3, c7, c5, 1
sysl x0, #3, C7, C5, #1
tlbi vae1is, x0
tlbi vmalle1
dc zva, x0
ic iallu
at s1e1r, x0
hint #7
bti c
bti jc
svc #0
brk #0xf000
incb x0, pow2, mul #3
incb x0
cntb x0, all, mul #4
ptrue p0.b, vl16
ld1w {z0.s}, p0/z, [x0, z1.s, uxtw #2]
ld1w {z0.s}, p0/z, [x0, #1, mul vl]
ld1w z0.s, p0/z, [x0]
ld1w {z0.s}, p0/z, [z1.s, #4]
ld1d {z0.d}, p0/z, [x0, z1.d, lsl #3]
ld1b {z0.b}, p0/z, [x0, x1]
ld2b {z0.b, z1.b}, p0/z, [x0]
ld4b {z0.b-z3.b}, p0/z, [x0, x1]
ldnt1b z0.s, p0/z, [z1.s, x2]
ldff1b {z0.b}, p0/z, [x0]
st1w z0.s, p0, [x0]
adr z0.d, [z1.d, z2.d, lsl #3]
fmla z0.s, p0/m, z1.s, z2.s
fmla z0.s, z1.s, z2.s[1]
mov z0.s, p0/m, w1
dup z0.s, z1.s[2]
prfb pldl1keep, p0, [x0, #1, mul vl]
ldr p0, [x0]
ldr z0, [x0, #3, mul vl]
rdffr p0.b
wrffr p0.b
sqdecp x0, p0.b, w0
ld1rqb {z0.b}, p0/z, [x0]
ld1b {za0h.b[w12, #1]}, p0/z, [x0]
st1w {za3v.s[w13, 2]}, p0, [x0, x1, lsl #2]
ldr za[w12, #3], [x0, #3, mul vl]
mova z0.b, p0/m, za0h.b[w12, #0]
zero {za0.d, za1.d}
zero {za}
zero {}
smstart
smstart za
smstop sm
psel p0, p1, p2.s[w12, #0]
fmopa za0.s, p0/m, p1/m, z0.s, z1.s
addha za1.s, p0/m, p1/m, z0.s
add x0, x1, w2, uxtw
add x0, x1, x2, uxtx #2
add x0, x1, x2, lsl #3
add x0, x1, x2, lsl #0
add x0, x1, #1, lsl #12
add x0, x1, #4096
add x0, x0, (1+2)
add x0, x0, #(4*2)+1
add x0, x0, +4
cmp w0, #1, lsl 12
eor x0, x1, x2, ror #7
bic w0, w1, w2, asr #3
movz x0, 1, lsl 16
movk x0, #5, lsl #48
movi v0.4s, #1, msl #8
movi v0.4s, #1, lsl #8
movi v0.2d, #0xff00ff00ff00ff00
ld1 {v0.16b-v3.16b}, [x0], x2
ld1 {v0.16b-v3.16b}, [x0], #64
ld1 {v0.s}[1], [x0]
ld1 {v30.16b-v0.16b}, [x0]
ld1 { v0.16b , v1.16b } , [ x0 ] , #32
ld3r {v0.4s, v1.4s, v2.4s}, [x0]
tbl v0.16b, {v1.16b, v2.16b}, v3.16b
mov v0.s[1], w1
mov v0.d[1], v2.d[0]
umov w0, v1.h[3]
fmla v0.4s, v1.4s, v2.s[3]
udot v0.4s, v1.16b, v2.4b[1]
pmull v0.1q, v1.1d, v2.1d
fcmla v0.4s, v1.4s, v2.4s, #90
sha256h q0, q1, v2.4s
csel x0, x1, x2, cs
ccmp x0, x1, #0, eq
CSEL X0, X1, X2, EQ
cinc x0, x1, none
ldxr w0, [x1]
stlxr w0, x1, [x2]
cas x0, x1, [x2]
casp x0, x1, x2, x3, [x4]
ldadd x0, x1, [x2]
stg x0, [x1], #16
ldraa x0, [x1, #8]!
ldapr x0, [x1]
br x3
blr x3
ret
ret x3
braa x0, sp
paciasp
wfe
yield
udf #0
add.4s v0, v1, v2
ld1.16b {v0-v3}, [x0], #64
ld1.s {v0}[1], [x0], #4
mov.s v0[1], w1
fmul.s s0, s1, v2[3]
sshll2.8h v0, v1, #1
b.eq target
beq target
b.none target
bl target
cbz x0, target
tbnz w0, #3, target
adr x0, target
adrp x0, target
ldr x0, target
ldrsw x0, target+4
prfm pldl1keep, target
adrp x0, :got:target
add x0, x0, :lo12:target
add x0, x0, #:lo12:target+8
ldr x0, [x0, :got_lo12:target]
ldr x0, [x0, #:lo12:target]
movz x0, #:abs_g3:target
add x0, x0, #:tprel_hi12:target, lsl #12
