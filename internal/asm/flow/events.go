package flow

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/asm"
)

// AnyLost in Summary.Changed stands for every register that a call does not preserve.
var AnyLost = asm.RegUse{}

// Lost returns what a call by c does not preserve of the registers in all, each given in full size.
func Lost(c asm.Convention, all []asm.RegUse) []asm.RegUse {
	var r []asm.RegUse
	for _, whole := range all {
		_, bound := whole.Reg.Bound()
		if bound || whole.Reg == asm.NoReg || whole.Reg == c.StackPointer || slices.Contains(c.Reserved, whole.Reg) {
			continue
		}
		if kept := keptBits(c, whole.Reg); kept < whole.Low+whole.Bits {
			low := max(kept, whole.Low)
			r = append(r, asm.RegUse{Reg: whole.Reg, Low: low, Bits: whole.Low + whole.Bits - low})
		}
	}
	return r
}

// keptBits is how many bits of r, from the first one on, a call preserves.
func keptBits(c asm.Convention, r asm.Reg) int {
	kept := 0
	for range c.Preserved {
		for _, u := range c.Preserved {
			if u.Reg == r && u.Low <= kept {
				kept = max(kept, u.Low+u.Bits)
			}
		}
	}
	return kept
}

// InOrder writes loops out: every event that can happen before another one, or before itself again, is
// before it in the list. What is repeated has Maybe, and Again is false everywhere. A reader that goes
// through the list once, and takes Maybe as a choice, sees every order of two events.
func InOrder(events []asm.Event) []asm.Event {
	var r []asm.Event
	for i := 0; i < len(events); {
		n := i
		for n < len(events) && events[n].Again == events[i].Again {
			n++
		}
		turns := 1
		if events[i].Again {
			turns = 2
		}
		for t := 0; t < turns; t++ {
			for _, e := range events[i:n] {
				e.Again = false
				e.Maybe = e.Maybe || t > 0
				r = append(r, e)
			}
		}
		i = n
	}
	return r
}

// MayBe says whether v can be, or be made from, the value given as input. What is Loaded can be it too if
// the surrounding code has put it into that memory, which is not known here.
func MayBe(v asm.Value, input int) bool {
	return v.Kind == asm.Unknown || v.Kind == asm.Given && v.Input == input
}

// MayReach says whether v can be made from input or from what is read through it.
func MayReach(v asm.Value, input int) bool {
	return MayBe(v, input) || v.Kind == asm.Loaded && v.Input == input
}
