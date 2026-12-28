// Package flow says what a Program does to the values it is given. It works on the Effects of the
// instructions alone: it knows no instruction and no architecture, and takes what it has to know of
// the target from the Convention.
//
// The values of the registers and of the stack frame are followed to a fixpoint over the control flow
// graph. Where ways meet, a value is what covers both.
//
// # Values
//
// A Value with OffsetKnown is exact. Without it, the value is made by addition from the value given (or
// the address, or the stack pointer) and numbers, or is a number itself: a pointer or null is still that
// pointer. Loaded is anything computed from what was read through such a value, at any depth; its
// Offset is never known. Where a number may stand in place of the pointer, Loaded includes what is at that
// number. Unknown is anything else. WHOEVER GETS Unknown HAS TO ASSUME THE WORST: that it
// is, or points into, any value given, and that an access through it touches any of them.
//
//   - Adding a number to a pointer keeps the pointer. The sum of two pointers, and all other arithmetic
//     on a pointer (a shift, an exclusive or, a difference, a scaled index), is Unknown.
//   - A pointer that is written or read in part, or cut to less than 64 bits, stays the pointer with an
//     offset that is not known. Such a part added to what is certainly another pointer counts
//     as a number, because it cannot make one pointer into another without the rest of it.
//   - Numbers in place of some of the bits of a pointer leave the pointer, with an offset not known.
//     Parts of two pointers in one register are Unknown.
//   - A register written without a Move is a number if all that the instruction reads is, else Unknown.
//   - What is read from a symbol is Unknown: a variable may hold a pointer that is given as well.
//   - What was put into memory by the text may be read back through any other pointer.
//   - What a condition tells about a pointer is a number: a pointer that is taken apart into conditions
//     bit by bit is not followed. An instruction that mixes flags made from pointers with registers, as an
//     addition with carry does, gives Unknown.
//
// # The stack
//
// A place in the text's own part of the frame is followed like a register, and nothing (ReadsMemory and
// WritesMemory included) is reported of it, unless the address of the frame is given away: then what the frame holds is reported as Stores.
//
// Whoever is given an address in the frame, by a call, by the system or by finding it in memory, is taken
// to stay inside the object it is the address of, whose size is not known. So anything in the frame may
// change at a call or at a write through a pointer that came back, except what cannot be part of such an
// object: the return address, and the places where a Preserved register or the ReturnReg is saved whole and
// unchanged. A place is not excepted if an address inside of it was given away, and none is after one with
// an unknown offset was. A callee that writes beyond the object is wrong whoever calls it, and has to be
// found there. A function that hands out a saved register as a part of a local object, by the address of an
// earlier part, and wants to see it changed, is not understood.
//
// The own part is below the stack pointer at entry; for part of a
// function it starts below the red zone, in which the surrounding code may keep its variables. Everything
// else on the stack is reported with On of kind Frame, and what is read there is Unknown.
//
// Refused are: a write at an unknown offset from the stack pointer, or through Unknown that
// may be made from an address in the frame; a use of memory further below the
// stack pointer than the red zone; in part of a function, a write to the red zone or a call that would
// overwrite it, and a memory operand after the stack pointer has moved, because its address may be
// relative to it. When the stack pointer itself is not known the content of the frame is forgotten.
// That is so after it has been rounded down: Effects say only that it is made from what it was. A write at
// an index is refused whatever was compared before, because Effects do not tell what is compared or masked.
//
// # Calls
//
// Args of Calls are the registers of Convention.Ints followed by those of Convention.Vectors. Arguments
// on the stack are not reported: a caller must not accept a callee that has any, or that is variadic
// with VariadicOnStack. A call loses every register but Preserved, Reserved and bound ones; results are
// Unknown. Because the registers that exist are not known here, Exit and Changed only have those that the
// text or the Convention names, and Changed has the entry AnyLost beside them; Lost turns it into registers.
// A bound operand survives a call because the compiler keeps it out of the registers that are declared as
// changed.
//
// A jump to a symbol outside the text is, in a whole function, Calls and then the end of the function.
//
// # Events
//
// An event is never listed before one that always happens before it, nor before one that can happen
// before it but not after it. Events of one loop can come in any order: a release late in the body comes
// before a use early in the next turn. They are listed next to each other and all have Again, also
// Leaves, which happens once but after events that are listed later. InOrder gives a list in which every
// order that is possible can be read from front to back.
//
// Maybe is false only for what happens on every way to an end of the text. Ways that never end, and
// callees that do not come back, are not counted. NeverReturns stands where an instruction does not go on,
// and at the end of the list without Maybe if no way leads to an end.
//
// Every write to memory is one Uses. After it there is one Stores for each value in Access.Stored, numbers
// excepted, with the place it is put at. Without Stored there is one, with Maybe, for each value that what is
// written may be made from: all that is read except by registers in Addressing.
//
// # What is taken from Effects
//
//   - Addresses and the sources of Moves are in terms of the registers before the instruction: a push
//     writes at the stack pointer - 8 and has Stack -8. Stack of a call is not used: it returns.
//   - Where a Move covers less than what is written of its register, the rest is zero, the sign or a
//     repetition of the value.
//   - The size of a load is that of the Access that holds its address.
//   - A signature on a pointer is a Move of the pointer: it is still the same value. A return address that is
//     signed and not checked before the return is not noticed.
//   - A register that always reads as zero does not appear, and neither does the program counter.
//   - A Return reads the return address from the stack, or where the Convention has a ReturnReg from a
//     register, which is in Reads.
//
// # Refused
//
// Jumps through registers and tables, transfers to places not said, calls into the text itself, a return
// or a jump to a symbol from part of a function, running off the end of a whole one, instructions no way
// leads to, a write to a Reserved register, and a way out on which the stack pointer, a Preserved register
// or the return address is not what it was.
package flow
