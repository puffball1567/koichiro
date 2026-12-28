// Package abi says what a call and a system call do by the rules of each system.
//
// The rules are taken from these documents, which were read for it:
//
//	[SysV]    x86-64 psABI, gitlab.com/x86-psABIs/x86-64-ABI, low-level-sys-info.tex and kernel.tex
//	[AAPCS]   Procedure Call Standard for the Arm 64-bit Architecture, github.com/ARM-software/abi-aa, aapcs64.rst
//	[Apple]   Writing ARM64 code for Apple platforms, developer.apple.com/documentation/xcode
//	[Win64]   x64 calling convention, learn.microsoft.com/en-us/cpp/build/x64-calling-convention
//	[WinARM]  Overview of ARM64 ABI conventions, learn.microsoft.com/en-us/cpp/build/arm64-windows-abi-conventions
//	[Man]     syscall(2) of the Linux man-pages
//	[Linux]   Documentation/arch/arm64/sve.rst and sme.rst, and arch/arm64/kernel/entry.S, of the Linux kernel
//	[XNU]     bsd/dev/i386/systemcalls.c and bsd/dev/arm/systemcalls.c of apple-oss-distributions/xnu
//	[Android] source.android.com/docs/security/test/shadow-call-stack
//
// The tests compare arguments, results, preserved registers and the red zone of x86-64 with the output
// of clang. No compiler shows the system calls and the red zones of arm64: these rest on the documents
// alone. What rests on neither is marked "not checked" below.
//
// A Convention has no place for some rules, and whoever uses it has to know them:
//
//   - The direction flag of x86-64 is clear at a call and at a return ([SysV]; not checked for Windows).
//   - The control bits of mxcsr and of the x87 control word ([SysV], [Win64]) and of fpcr ([WinARM]) are
//     preserved.
//   - A variadic function of [WinARM] gets floating point arguments in the integer registers. One of
//     [Win64] gets those of the first four in both kinds. One of [SysV] gets in al the number of vector
//     registers used.
//   - A result too large for the registers is written through a pointer: a hidden first argument on
//     x86-64, x8 on arm64.
//   - Functions that take or return scalable vectors preserve all of z8 to z23 and p4 to p15 ([AAPCS]),
//     and functions marked with another calling convention, such as vectorcall, have rules of their own.
//   - A call loses every register that is not in Preserved, and the condition flags.
//   - What a system call loses besides SyscallConvention is in SystemCallLoses.
package abi

import (
	"github.com/puffball1567/koichiro/internal/asm"
	arm "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86 "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Of returns the rules of a Target. The result shares no memory with other results.
//
// iOS is Darwin and Android is Linux, but Android reserves x18 on arm64: its system libraries keep the
// address of the shadow call stack there [Android]. A Target does not tell Android from other systems with
// Linux, so x18 is not in Reserved, and whoever knows that the target is Android has to add it.
func Of(t asm.Target) (asm.Convention, bool) {
	var c asm.Convention
	switch t {
	case asm.Target{Arch: asm.X8664, OS: asm.Linux}:
		c = systemV()
		c.Reserved = []asm.Reg{x86.FS} // the thread pointer
		// [SysV]: the kernel destroys rcx and r11 and preserves all other registers but rax. The flags come back
		// from r11, as a call of getpid with the flags set and cleared confirms.
		c.Syscall = asm.SyscallConvention{
			Number: x86.RAX, Args: systemCallArgs(), Result: x86.RAX,
			Changed: []asm.Reg{x86.RCX, x86.R8 + 3},
		}
	case asm.Target{Arch: asm.X8664, OS: asm.Darwin}:
		c = systemV()
		c.Reserved = []asm.Reg{x86.GS} // the thread pointer; not checked
		// Bits 24 and up of rax are the class of the call: 1 for Mach, 2 for BSD, 3 for the machine (the
		// numbers are not checked). [XNU] writes a second result, or zero, to rdx, and an error into the carry
		// flag. rcx and r11 are changed by the instruction itself.
		c.Syscall = asm.SyscallConvention{
			Number: x86.RAX, Args: systemCallArgs(), Result: x86.RAX,
			Changed: []asm.Reg{x86.RCX, x86.RDX, x86.R8 + 3}, ChangesFlags: true,
		}
	case asm.Target{Arch: asm.X8664, OS: asm.Windows}:
		c = asm.Convention{
			Ints:         []asm.Reg{x86.RCX, x86.RDX, x86.R8, x86.R8 + 1},
			Vectors:      sequence(x86.ZMM0, 4),
			Shared:       true,
			Results:      []asm.Reg{x86.RAX},
			StackPointer: x86.RSP,
			// r30 and r31 exist only with APX.
			Preserved: append(parts(64, x86.RBX, x86.RBP, x86.RSI, x86.RDI, x86.R8+4, x86.R8+5, x86.R8+6, x86.R8+7,
				x86.R31-1, x86.R31), parts(128, sequence(x86.ZMM0+6, 10)...)...),
			Reserved:    []asm.Reg{x86.GS}, // the thread environment block
			ShadowSpace: 32,
		}
		// The rest of Syscall is empty: the numbers and registers are not public and change between versions.
		c.Syscall.ChangesFlags = true
	case asm.Target{Arch: asm.ARM64, OS: asm.Linux}:
		c = aapcs64()
		// The kernel gives back x1 to x30 and the flags as they were ([Linux], entry.S).
		c.Syscall = asm.SyscallConvention{Number: arm.X0 + 8, Args: sequence(arm.X0, 6), Result: arm.X0}
	case asm.Target{Arch: asm.ARM64, OS: asm.Darwin}:
		c = aapcs64()
		c.Reserved = []asm.Reg{arm.X0 + 18}
		c.RedZone = 128
		c.VariadicOnStack = true
		// [XNU] writes a second result, or zero, to x1, and an error into the carry flag. Number 0 takes the
		// number from x0 and the arguments from x1 on. Not checked: that the number is in x16, which [XNU] names
		// only by a constant, that a negative one is a Mach call, and that all other registers come back.
		c.Syscall = asm.SyscallConvention{
			Number: arm.X0 + 16, Args: sequence(arm.X0, 8), Result: arm.X0, Changed: []asm.Reg{arm.X0 + 1}, ChangesFlags: true,
		}
	case asm.Target{Arch: asm.ARM64, OS: asm.Windows}:
		c = aapcs64()
		c.Reserved = []asm.Reg{arm.X0 + 18} // the thread environment block
		// [WinARM] keeps these bytes for tools that patch code; no interrupt overwrites them.
		c.RedZone = 16
		c.Syscall.ChangesFlags = true // the rest is empty, as on x86-64
	default:
		return asm.Convention{}, false
	}
	c.Target = t
	return c, true
}

// SystemCallLoses returns the parts of registers that a system call loses, or for which no promise was
// found, and that are not in SyscallConvention: programs do not declare them, so that a statement with a
// system call is no error for their sake. But a text that has a value in one of them across a system call
// cannot rely on it and has to be refused. ok is false where nothing is known of system calls.
func SystemCallLoses(t asm.Target) (lost []asm.RegUse, ok bool) {
	above := func(first asm.Reg, low, bits int) {
		for _, r := range sequence(first, 32) {
			lost = append(lost, asm.RegUse{Reg: r, Low: low, Bits: bits - low})
		}
	}
	switch t {
	case asm.Target{Arch: asm.X8664, OS: asm.Linux}:
		return nil, true // [SysV]
	case asm.Target{Arch: asm.X8664, OS: asm.Darwin}:
		// Not checked: no document read speaks of the vector registers.
		above(x86.ZMM0, 0, 512)
		return append(lost, parts(64, sequence(x86.K0, 8)...)...), true
	case asm.Target{Arch: asm.ARM64, OS: asm.Linux}:
		// [Linux]: all bits of the vector registers above 128, the predicates and ffr become zero, and
		// streaming mode ends; ZA and ZT0 stay.
		above(arm.Z0, 128, 2048)
		return append(lost, parts(256, sequence(arm.P0, 17)...)...), true
	case asm.Target{Arch: asm.ARM64, OS: asm.Darwin}:
		// Not checked, as on x86-64.
		above(arm.Z0, 0, 2048)
		lost = append(lost, parts(256, sequence(arm.P0, 17)...)...)
		return append(lost, asm.RegUse{Reg: arm.ZA, Bits: 256 * 256 * 8}, asm.RegUse{Reg: arm.ZT0, Bits: 512}), true
	}
	return nil, false
}

func systemV() asm.Convention {
	return asm.Convention{
		Ints:         []asm.Reg{x86.RDI, x86.RSI, x86.RDX, x86.RCX, x86.R8, x86.R8 + 1},
		Vectors:      sequence(x86.ZMM0, 8),
		Results:      []asm.Reg{x86.RAX, x86.RDX},
		StackPointer: x86.RSP,
		Preserved:    parts(64, x86.RBX, x86.RBP, x86.R8+4, x86.R8+5, x86.R8+6, x86.R8+7),
		RedZone:      128,
	}
}

func systemCallArgs() []asm.Reg {
	return []asm.Reg{x86.RDI, x86.RSI, x86.RDX, x86.R8 + 2, x86.R8, x86.R8 + 1}
}

func aapcs64() asm.Convention {
	return asm.Convention{
		Ints:         sequence(arm.X0, 8),
		Vectors:      sequence(arm.Z0, 8),
		Results:      sequence(arm.X0, 2),
		StackPointer: arm.SP,
		ReturnReg:    arm.X30,
		// x19 to x28, the frame pointer x29, and only the low halves of v8 to v15.
		Preserved: append(parts(64, sequence(arm.X0+19, 11)...), parts(64, sequence(arm.Z0+8, 8)...)...),
	}
}

func sequence(first asm.Reg, n int) []asm.Reg {
	regs := make([]asm.Reg, n)
	for i := range regs {
		regs[i] = first + asm.Reg(i)
	}
	return regs
}

// parts returns the low bits of each register.
func parts(bits int, regs ...asm.Reg) []asm.RegUse {
	uses := make([]asm.RegUse, len(regs))
	for i, r := range regs {
		uses[i] = asm.RegUse{Reg: r, Bits: bits}
	}
	return uses
}
