// Package asm describes assembly: the instructions of a piece of text, what each of them does, and
// what the whole does to the values it is given.
//
// It knows nothing of the language the assembly is found in. A front end hands it text together with
// what it knows about the registers, and gets a Summary in terms of the values it handed in. The same
// packages serve assembly inside another language and files of assembly alone.
//
//	template   the operands and escapes of a GCC style template -> Source
//	x86, arm64 Source -> Program, and the Effects of every instruction
//	abi        what a call reads, returns and preserves, for each Target
//	flow       Program -> Summary
//
// What is not known is an error or a Refusal, never an omission: an instruction without an entry in
// the tables, an operand that cannot be read and a jump that cannot be followed are all refused.
package asm

import (
	"fmt"
	"strings"
)

type Arch uint8

const (
	X8664 Arch = iota + 1
	ARM64
)

type OS uint8

const (
	Linux OS = iota + 1
	Darwin
	Windows
)

type Target struct {
	Arch Arch
	OS   OS
}

// TargetOf reads the target of a compiler triple. ok is false for a target that is not supported.
func TargetOf(triple string) (t Target, ok bool) {
	arch, rest, _ := strings.Cut(strings.ToLower(triple), "-")
	switch arch {
	case "x86_64", "x86_64h", "amd64":
		t.Arch = X8664
	case "aarch64", "arm64", "arm64e":
		t.Arch = ARM64
	}
	switch {
	case strings.HasSuffix(rest, "gnux32") || strings.HasSuffix(rest, "ilp32"):
		return Target{}, false // pointers of 32 bits
	case strings.Contains(rest, "linux"):
		t.OS = Linux
	case strings.Contains(rest, "darwin"), strings.Contains(rest, "macos"), strings.Contains(rest, "ios"):
		t.OS = Darwin
	case strings.Contains(rest, "windows"), strings.Contains(rest, "mingw"):
		t.OS = Windows
	}
	if t.Arch == 0 || t.OS == 0 {
		return Target{}, false
	}
	return t, true
}

// Reg is a whole architectural register: eax and al are the register of rax, w3 that of x3, and xmm1
// and ymm1 that of zmm1. The packages of the architectures number them from 1. Registers from
// FirstBound on stand for the operands of a Source whose register the compiler has yet to choose.
type Reg uint16

const (
	NoReg      Reg = 0
	FirstBound Reg = 0x8000
)

// BoundReg is the register that stands for operand n of a Source.
func BoundReg(n int) Reg { return FirstBound + Reg(n) }

// Bound returns the operand that a register stands for.
func (r Reg) Bound() (n int, ok bool) { return int(r) - int(FirstBound), r >= FirstBound }

// Class is where the compiler puts a bound operand.
type Class uint8

const (
	InRegister Class = iota + 1
	InMemory
	Immediate
	JumpLabel // the label of an `asm goto`
)

// File is the kind of register an operand is in.
type File uint8

const (
	AnyFile File = iota // not said
	General
	Vector
	Mask // the opmasks of x86, the predicates of arm64
	X87
	MMX
	Tile
)

// Binding is an operand that the surrounding language gives to the assembly.
type Binding struct {
	Class Class
	Bits  int   // the size of the value, or of the object in memory
	Reg   Reg   // the register, where the constraint names one; otherwise NoReg
	Known bool  // Immediate: Value is known
	Value int64 // Immediate
	File  File  // InRegister
	// Same is 1 + the operand that this one is in the same place as, for an input tied to an output;
	// 0 for none.
	Same int
}

// Dialect is how the text is written.
type Dialect uint8

const (
	ATT   Dialect = iota + 1 // x86, GNU
	Intel                    // x86, GNU with .intel_syntax noprefix
	MASM                     // x86, Microsoft
	GNU                      // arm64
)

// Source is the text of a piece of assembly. The places of bound operands are written with Placeholder.
type Source struct {
	Text    string
	Line    int // of the first line of Text
	Target  Target
	Dialect Dialect
	Bound   []Binding
}

const placeOpen, placeClose = "\u27e8", "\u27e9"

// Placeholder is the spelling of bound operand n in the text of a Source. modifier is the letter
// between % and the operand in a template, such as w in %w0, or empty.
func Placeholder(n int, modifier string) string {
	return fmt.Sprintf("%s%d:%s%s", placeOpen, n, modifier, placeClose)
}

// CutPlaceholder reads the Placeholder that s starts with.
func CutPlaceholder(s string) (n int, modifier, rest string, ok bool) {
	body, found := strings.CutPrefix(s, placeOpen)
	if !found {
		return 0, "", s, false
	}
	body, rest, found = strings.Cut(body, placeClose)
	if !found {
		return 0, "", s, false
	}
	number, modifier, found := strings.Cut(body, ":")
	if _, err := fmt.Sscanf(number, "%d", &n); err != nil || !found || n < 0 {
		return 0, "", s, false
	}
	return n, modifier, rest, true
}

// Program is the instructions of a Source in the order of the text.
type Program struct {
	Target Target
	Insts  []Inst
	Labels map[string]int // the index in Insts of the instruction a label stands before; may be len(Insts)
	Global map[string]bool
}

type Inst struct {
	Line     int
	Text     string // as written, for messages
	Mnemonic string // lower case, without prefixes
	Effects  Effects
}

// RegUse is a part of a register.
type RegUse struct {
	Reg  Reg
	Low  int // the first bit
	Bits int
}

// Mem is an address: Segment:[Base + Index*Scale + Disp], or Symbol in place of the registers, or both.
type Mem struct {
	Base, Index Reg
	Scale       int
	Disp        int64
	Symbol      string
	Segment     Reg // only one that moves the address: fs and gs
	Bound       int // 1 + the operand of class InMemory that this is; 0 for none
	// Unknown: the address is not one the other fields can say, as for a gather of a vector.
	// The registers it is made from are in Reads.
	Unknown bool
}

type Access struct {
	Mem   Mem
	Bytes int // 0: the size depends on values, as for rep movs or a scalable vector
	Read  bool
	Write bool
	Maybe bool // depends on a mask, a predicate, a count or a comparison
	// Stored is what a write puts there, in the order of memory. It is empty where that is not a plain
	// copy of registers or a constant, as for movbe or add to memory: the content is then not known.
	Stored []Stored
}

// Stored is a part of what a write puts into memory.
type Stored struct {
	Bytes int
	From  Expr // ExprConst, ExprReg or ExprAddress
}

// Move says that a register gets a value that is known in terms of others. A register that is written
// without a Move holds a value that is not known.
type Move struct {
	To   RegUse
	From Expr
	// Maybe: only under a condition, as for cmov; the register keeps its value otherwise.
	Maybe bool
}

type ExprKind uint8

const (
	ExprConst   ExprKind = iota + 1 // Const
	ExprReg                         // Reg + Const
	ExprAddress                     // the address of Mem, as for lea
	ExprLoad                        // what is at Mem
)

type Expr struct {
	Kind  ExprKind
	Reg   Reg
	Const int64
	Mem   Mem
}

type Flow uint8

const (
	Next     Flow = iota // goes on after the instruction
	Jump                 // to Dest
	Branch               // to Dest, or on
	Call                 // Dest, and then on
	Return               // to the caller
	Stop                 // never goes on, as for ud2
	Syscall              // enters the system, and then on
	Transfer             // to a place that is not said here, as for iret
)

// Dest is where a jump or a call goes: a symbol or label, a bound JumpLabel, or a value.
type Dest struct {
	Symbol string
	Bound  int // 1 + the operand of class JumpLabel; 0 for none
	Reg    Reg
	Mem    *Mem
}

// Effects is everything an instruction does that a program can observe. The lists are complete: what
// is not in them does not happen. An implementation returns an error where it cannot promise that.
type Effects struct {
	Reads []RegUse // the registers of addresses included
	// Addressing holds those of Reads that are used for nothing but the address of an access in Memory.
	Addressing []Reg
	Writes     []RegUse // those of Moves included
	Moves      []Move
	Memory     []Access
	Flow       Flow
	Dest       Dest
	Stack      int64 // what is added to the stack pointer, where it is a constant
	// ReadsFlags and WritesFlags: the condition flags.
	ReadsFlags, WritesFlags bool
	// System: changes state of the machine that is neither a general or vector register, the flags
	// nor memory in Memory, as wrmsr or msr do.
	System bool
}

// Reader reads the text for one architecture. An error names the line and what could not be read.
type Reader interface {
	Read(Source) (*Program, error)
	// RegName is the name of a whole register, and Lookup the part of a register that a name stands for.
	RegName(Reg) string
	Lookup(name string) (RegUse, bool)
}

// Error is what a Reader returns.
type Error struct {
	Line   int
	Text   string // the instruction or directive
	Reason string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s: %s", e.Line, e.Text, e.Reason) }

// Convention is what a call does by the rules of a Target.
type Convention struct {
	Target Target
	// Ints and Vectors: the registers of the first arguments, in order. Windows on x86-64 counts both
	// kinds together: Shared is then true.
	Ints, Vectors []Reg
	Shared        bool
	Results       []Reg // of integers and pointers, in order
	StackPointer  Reg
	// ReturnReg holds the address to return to when a function starts; NoReg where that is on the stack.
	ReturnReg   Reg
	Preserved   []RegUse // what a function leaves as it was
	Reserved    []Reg    // what no code may change, as x18 on some systems
	RedZone     int      // bytes below the stack pointer that a function may use
	ShadowSpace int      // bytes above the return address that belong to the callee
	// VariadicOnStack: the unnamed arguments of a variadic function are never in registers.
	VariadicOnStack bool
	Syscall         SyscallConvention
}

type SyscallConvention struct {
	Number  Reg
	Args    []Reg
	Result  Reg
	Changed []Reg
	// ChangesFlags: the condition flags are lost.
	ChangesFlags bool
}
