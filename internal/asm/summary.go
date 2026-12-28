package asm

// Value is what is known of the content of a register or of a place in memory.
type Value struct {
	Kind   ValueKind
	Input  int    // Given: the number of the value in Entry
	Symbol string // Address
	// Offset is added to the value given, the address or zero. It counts only where OffsetKnown is true.
	Offset      int64
	OffsetKnown bool
}

type ValueKind uint8

const (
	Unknown ValueKind = iota // may be anything, also a value given: whoever uses it must assume so
	Number                   // Offset, and no pointer
	Given                    // a value the front end handed in, with Offset
	Address                  // of Symbol, with Offset
	Frame                    // the stack pointer at entry, with Offset
	Loaded                   // read through the value given as Input
)

// Entry is what holds before the first instruction.
type Entry struct {
	// Registers holds the value of each register that has a known one, bound operands included.
	Registers map[Reg]Value
	// Function: the text is a whole function, that must return with the stack and the Preserved registers
	// as they were. Otherwise it is part of one, and must end by running past its last instruction.
	Function   bool
	Convention Convention
}

type EventKind uint8

const (
	Uses         EventKind = iota + 1 // reads or writes memory through On
	Calls                             // calls Callee with Args
	Stores                            // puts Stored into memory at On, where others may find it
	Leaves                            // goes to a label of the surrounding code
	EntersKernel                      // a system call with Args; Number is its number where it is known
	NeverReturns
)

// Event is something the surrounding code has to know, in the order it happens.
type Event struct {
	Kind   EventKind
	Line   int
	On     Value
	Bytes  int // of Uses and Stores; 0 where it is not known
	Read   bool
	Write  bool
	Stored Value
	Callee string // empty: through the value On
	Args   []Value
	Number Value
	Label  int // of Leaves: the bound operand
	// Maybe: not on every way through the text. Again: may happen more than once.
	Maybe, Again bool
}

// Refusal is a reason why nothing can be concluded from the Summary.
type Refusal struct {
	Line   int
	Text   string
	Reason string
}

// Summary is what a Program does, in terms of Entry. It is only complete if Refusals is empty.
type Summary struct {
	Events []Event
	// Exit is what each register that was written holds at the end, on every way that reaches it.
	Exit map[Reg]Value
	// Changed and what follows is what the surrounding code has to declare.
	Changed                   []RegUse
	ChangesFlags              bool
	ReadsMemory, WritesMemory bool
	ChangesSystem             bool
	Refusals                  []Refusal
}
