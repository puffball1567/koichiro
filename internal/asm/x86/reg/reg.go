// Package reg numbers the registers of x86-64.
package reg

import "github.com/puffball1567/koichiro/internal/asm"

// The general registers are in the order of their encoding, the extended ones of APX included.
const (
	RAX asm.Reg = iota + 1
	RCX
	RDX
	RBX
	RSP
	RBP
	RSI
	RDI
	R8 // R8 + n is register 8 + n, up to R31
)

const (
	R31  = R8 + 23
	ZMM0 = R31 + 1 // to ZMM0 + 31: xmm, ymm and zmm are parts of it
	K0   = ZMM0 + 32
	TMM0 = K0 + 8
	ST0  = TMM0 + 8 // to ST0 + 7: the x87 stack as one names it; MM0 + n is a part of the same state
	RIP  = ST0 + 8
	FS   = RIP + 1
	GS   = FS + 1
	// Other is all state of the processor that has no name here, such as mxcsr or the x87 control word.
	Other = GS + 1
	Last  = Other
)
