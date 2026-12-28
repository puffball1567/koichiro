package asm

// OperandKind is what an operand of an instruction is, as written.
type OperandKind uint8

const (
	OperandReg OperandKind = iota + 1
	OperandMem
	OperandImm    // Imm, or the address of Symbol + Imm
	OperandTarget // Dest: of a jump or a call
	OperandOther  // Name: a condition, a barrier option, a system register, a pattern
	OperandList   // List: the registers of a list, in order
)

// Operand is one operand of a Form.
type Operand struct {
	Kind   OperandKind
	Reg    RegUse
	Name   string // the register as written, in lower case, or the word of OperandOther
	Mem    Mem
	Bits   int // the size of memory, where the text gives it; otherwise 0
	Imm    int64
	Symbol string
	Dest   Dest
	List   []RegUse
	// Update: the address is written back to the base register, before the access or after it (arm64).
	Update Update
	// Arrangement of a vector, such as 16b or s, and Lane where one is named; otherwise -1 (arm64).
	Arrangement string
	Lane        int
	// Extend: the shift or extension of a register or an index, such as lsl or uxtw (arm64).
	Extend string
	Amount int64
	// Mask is the opmask or the governing predicate of the operand; Zeroing is {z} or /z.
	Mask      Reg
	Zeroing   bool
	Broadcast bool // {1toN} (x86)
}

type Update uint8

const (
	NoUpdate Update = iota
	PreIndex
	PostIndex
)

// Form is an instruction as written, before its meaning is looked up. A reader of text makes it and
// the tables of an architecture turn it into Effects.
type Form struct {
	Line     int
	Text     string
	Mnemonic string   // lower case; for AT&T syntax as written, suffix included
	Prefixes []string // lower case, such as lock or rep
	Dialect  Dialect
	// Operands are in the order of the manual of the architecture: the destination first. A reader of
	// AT&T syntax has turned them round.
	Operands []Operand
}

// Table gives the meaning of instructions.
type Table interface {
	// Effects returns an error for an instruction that the table does not hold, for operands that
	// match no form of it, and for text that leaves the size of an access open.
	Effects(Form) (Effects, error)
}
