package template

import "github.com/puffball1567/koichiro/internal/asm"

// Shared says that a write of an output may destroy the value of another operand.
type Shared struct {
	Output int // its number
	// With is the number of the other operand: an input; or an output with +, whose old value it is; or an
	// output in memory, whose address it is.
	With int
	// Address: the register shared is one that the address of With is made of, not one that holds With.
	Address bool
	// Always: the two are in one register by their constraints. Otherwise the compiler is free to do so.
	Always bool
}

// MayShare lists the operands that the compiler may put in the register of an output, in the order of the
// numbers. It takes that liberty for every output without &, because it expects that all inputs have been
// read before any output is written: also for the registers of addresses, and for an output with + where
// another input has the same value. A text that writes Output and reads With, or accesses memory through
// it, afterwards is wrong, unless Always is set and the value read is meant to be the new one.
//
// & excludes sharing except where the constraints name the same register for both, which GCC accepts, and
// a matching constraint, which asks for it.
//
// An output with + is no pair with itself. A flag output is written after the text and shares nothing. The
// operands have to be in places of the same alternative.
func MayShare(outputs, inputs []Operand) []Shared {
	var shared []Shared
	operands := append(append([]Operand(nil), outputs...), inputs...)
	for n, o := range outputs {
		if o.Flag || o.Binding.Class != asm.InRegister {
			continue
		}
		for i, other := range operands {
			output := i < len(outputs)
			if i == n || other.Flag || output && !other.InOut && other.Binding.Class != asm.InMemory {
				continue
			}
			pair := Shared{Output: n, With: i}
			a, b := o.Binding, other.Binding
			switch {
			case !output && other.Match == n+1:
				pair.Always = true
			case b.Class == asm.InMemory:
				if o.Early || !overlap(a.File, asm.General) {
					continue
				}
				pair.Address = true
			case b.Class != asm.InRegister, !overlap(a.File, b.File):
				continue
			case a.Reg != asm.NoReg && b.Reg != asm.NoReg:
				if a.Reg != b.Reg {
					continue
				}
				pair.Always = true
			case o.Early:
				continue
			}
			shared = append(shared, pair)
		}
	}
	return shared
}

// overlap: registers of both kinds can be the same one. Those of MMX are parts of those of the x87.
func overlap(a, b asm.File) bool {
	x87 := func(f asm.File) bool { return f == asm.X87 || f == asm.MMX }
	return a == b || a == asm.AnyFile || b == asm.AnyFile || x87(a) && x87(b)
}
