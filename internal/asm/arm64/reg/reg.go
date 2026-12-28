// Package reg numbers the registers of arm64.
package reg

import "github.com/puffball1567/koichiro/internal/asm"

const (
	X0  asm.Reg = 1 // to X0 + 30
	X30         = X0 + 30
	SP          = X30 + 1
	XZR         = SP + 1  // reads as zero; writes to it are lost
	Z0          = XZR + 1 // to Z0 + 31: b, h, s, d, q and v are parts of it
	P0          = Z0 + 32 // to P0 + 15
	FFR         = P0 + 16
	ZA          = FFR + 1
	ZT0         = ZA + 1
	PC          = ZT0 + 1
	// Other is all state of the processor that has no name here, such as fpcr or fpsr.
	Other = PC + 1
	Last  = Other
)
