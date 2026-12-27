// Package matrix makes C and C++ functions with an assembly statement, for every kind of thing the
// statement can do and every kind of place it can be in, together with the verdict that is right for
// each. The verdict follows from a small model of memory in this package, not from koichiro.
//
// A Cell is one combination. The rules in LeftOut say which make no sense or are not accepted by a
// compiler; Judge says what is wrong with the rest; Function writes it.
package matrix

import (
	"reflect"
	"strings"
)

// The dimensions. The first value of each is the plain one.
type (
	Act     uint8 // what the assembly does with the pointer
	State   uint8 // what the pointer is
	Entry   uint8 // how it gets into the assembly
	Flow    uint8 // the way to the act inside the assembly
	Place   uint8 // where the statement stands
	Width   uint8 // of an access
	Offset  uint8 // of an access
	Count   uint8 // how often an access is made
	Decl    uint8 // whether the statement declares what it does
	Target  uint8
	Dialect uint8
	Pic     uint8
	Lang    uint8
	After   uint8 // what the function does after the statement
	Spell   uint8 // other ways to write the same; no part of the matrix itself
)

const (
	Read Act = iota
	Write
	Update
	Copy       // the pointer goes to an output, and C uses that
	Store      // it is stored in a global variable
	Release    // it is given to free
	Borrow     // it is given to a function that is declared to borrow it
	Undeclared // it is given to a function that the file does not declare
	JumpOut    // to a label behind the release
	System     // a system call that has nothing to do with it
	Nothing
)

const (
	Live State = iota
	Freed
	MaybeFreed // on one of two ways
	Moved
	Unchecked // from a function that may return null
	Interior
	Borrowed // a parameter
	Local    // an array on the stack
	Global   // an array
)

const (
	InR        Entry = iota // "r"
	InM                     // "m" of what it points to
	OutM                    // "=m"
	InOutM                  // "+m"
	InOutR                  // "+r"
	Digit                   // "0"
	Fixed                   // a constraint for one register
	RegVar                  // a register variable
	Symbol                  // the name of a global variable in the text
	OtherReg                // "r", and copied to another register
	Field                   // "r" of a member
	ThroughMem              // "m" of the variable that holds it
)

const (
	Straight Flow = iota
	Conditional
	Loop // twice; a release comes after a read in each turn
	AfterJump
	Numeric // numeric labels, one of them defined twice
)

const (
	Statement Place = iota
	InIf
	InLoop
	InSwitch
	InExpression // ({ })
	InMacro
	InInline
	InLambda
	InTemplate
	InMethod
	InDestructor
	FileScope // a function of assembly alone
)

const (
	W8 Width = iota
	W1
	W2
	W4
	W16
	W32
	W64
)

const (
	First Offset = iota
	Before
	LastFit
	LastFitPlus1
	End
	Lowest
	Highest
)

const (
	Once Count = iota
	Never
	RepNever // rep stosb with a count of 0
	RepOnce
)

const (
	Complete   Decl = iota
	NoRegister      // a register changes and is not declared
	NoMemory
	NoFlags
	NoEarly // an output is written before the pointer is read, without &
	Shared  // an output without & is written after the pointer was read
)

const (
	LinuxX86 Target = iota
	LinuxArm
	MacX86
	MacArm
	WindowsX86
	WindowsArm
)

const (
	ATT Dialect = iota
	Intel
	MS
	GNU // arm64
)

const (
	NoPic Pic = iota
	WithPic
)

const (
	C Lang = iota
	CXX
)

const (
	Proper   After = iota // releases what is still to be released
	UsesIt                // reads through the pointer first
	Releases              // releases once more than right
)

const (
	Plain Spell = iota
	Named
	Permuted
	OtherNames // of registers
	Commented
	AsMacro // the whole statement
	PlainC  // no assembly at all
)

// Cell is a point of the matrix.
type Cell struct {
	Act     Act
	State   State
	Entry   Entry
	Flow    Flow
	Place   Place
	Width   Width
	Offset  Offset
	Count   Count
	Decl    Decl
	Target  Target
	Dialect Dialect
	Pic     Pic
	Lang    Lang
	After   After
	Spell   Spell
}

// Dimensions names the values, in the order of the fields of Cell; Spell is none of them.
var Dimensions = []struct {
	Name   string
	Values []string
}{
	{"act", strings.Fields("read write update copy store release borrow undeclared jump-out system nothing")},
	{"state", strings.Fields("live freed maybe-freed moved unchecked interior borrowed local global")},
	{"entry", strings.Fields("r m =m +m +r digit fixed register-variable symbol other-register field through-memory")},
	{"flow", strings.Fields("straight conditional loop after-jump numeric-labels")},
	{"place", strings.Fields("statement if loop switch statement-expression macro inline lambda template method destructor file-scope")},
	{"width", strings.Fields("8 1 2 4 16 32 64")},
	{"offset", strings.Fields("0 -1 size-width size-width+1 size int32-min int32-max")},
	{"count", strings.Fields("once never rep-0 rep-1")},
	{"declared", strings.Fields("complete no-register no-memory no-flags no-early-clobber shared")},
	{"target", strings.Fields("linux-x86 linux-arm macos-x86 macos-arm windows-x86 windows-arm")},
	{"dialect", strings.Fields("att intel ms gnu")},
	{"pic", strings.Fields("no-pic pic")},
	{"language", strings.Fields("c c++")},
	{"after", strings.Fields("proper uses releases")},
}

// Get and Set reach a dimension by its number.
func (c Cell) Get(dim int) int { return int(reflect.ValueOf(c).Field(dim).Uint()) }

func (c *Cell) Set(dim, value int) {
	reflect.ValueOf(c).Elem().Field(dim).SetUint(uint64(value))
	switch {
	case dim == 9 && c.arm(): // the dialect of arm64 goes with it
		c.Dialect = GNU
	case dim == 9 && c.Dialect == GNU:
		c.Dialect = ATT
	case dim == 10 && c.Dialect == GNU && !c.arm():
		c.Target = LinuxArm
	case dim == 10 && c.Dialect != GNU && c.arm():
		c.Target = LinuxX86
	case dim == 4 && c.Place >= InLambda && c.Place <= InDestructor:
		c.Lang = CXX
	}
}

func (c Cell) String() string {
	var s []string
	for d, dim := range Dimensions {
		if v := c.Get(d); v != 0 {
			s = append(s, dim.Name+"="+dim.Values[v])
		}
	}
	if c.Spell != Plain {
		s = append(s, "spelling="+strings.Fields("plain named permuted other-names commented macro plain-c")[c.Spell])
	}
	if s == nil {
		return "all plain"
	}
	return strings.Join(s, " ")
}

func (c Cell) arm() bool     { return c.Target == LinuxArm || c.Target == MacArm || c.Target == WindowsArm }
func (c Cell) windows() bool { return c.Target == WindowsX86 || c.Target == WindowsArm }
func (c Cell) mac() bool     { return c.Target == MacX86 || c.Target == MacArm }
func (c Cell) access() bool  { return c.Act <= Update }
func (c Cell) call() bool    { return c.Act == Release || c.Act == Borrow || c.Act == Undeclared }
func (c Cell) memoryOperand() bool {
	return c.Entry == InM || c.Entry == OutM || c.Entry == InOutM
}

// helper: the statement is in a function of its own, with the pointer as a parameter.
func (c Cell) helper() bool {
	return c.Place == InInline || c.Place == InTemplate || c.Place == InMethod
}

func (c Cell) bytes() int { return []int{8, 1, 2, 4, 16, 32, 64}[c.Width] }

// room is what is behind the pointer. All objects have 64 bytes.
func (c Cell) room() int {
	if c.State == Interior {
		return 56
	}
	return 64
}

func (c Cell) offset() int64 {
	return []int64{0, -1, int64(c.room() - c.bytes()), int64(c.room() - c.bytes() + 1), int64(c.room()), -1 << 31, 1<<31 - 1}[c.Offset]
}

// LeftOut gives the reason why a combination is not written. It is empty for one that is.
func (c Cell) LeftOut() string {
	accessed := c.access() || c.Act == Copy
	switch {
	case c.arm() != (c.Dialect == GNU):
		return "the dialect belongs to the other architecture"
	case c.Lang == C && c.Place >= InLambda && c.Place <= InDestructor:
		return "the place exists only in C++"
	case !accessed && (c.Width != W8 || c.Offset != First):
		return "without an access there is no size and no offset"
	case !c.access() && c.Count != Once:
		return "only an access has a count"
	case c.Count >= RepNever && c.arm():
		return "arm64 has no repeated instruction"
	case c.Count >= RepNever && (c.Act != Write || c.Width != W1):
		return "rep stosb writes single bytes"
	case c.State == Interior && c.Width == W64 && c.Offset != First:
		return "the object is smaller than the access at every offset"
	}

	// the ways in
	switch {
	case c.memoryOperand() && !c.access():
		return "a memory operand is what the pointer points to: the pointer itself is not there"
	case c.Entry == InM && c.Act != Read:
		return "a memory input may not be written"
	case c.Entry == OutM && c.Act != Write:
		return "a memory output may not be read"
	case c.memoryOperand() && c.Count >= RepNever:
		return "a repeated instruction needs the address in a register"
	case c.memoryOperand() && c.Spell == OtherNames && c.Width != W1:
		return "the text names no register"
	case c.arm() && c.Entry == Fixed:
		return "arm64 has no constraint for one register; that is what register variables are for"
	case c.Entry == Symbol && c.State == Borrowed:
		return "the way in would break the contract of the parameter"
	case c.Entry == Symbol && c.helper():
		return "the way in would break the contract of the parameter"
	}

	// leaving over a label
	if c.Act == JumpOut {
		switch {
		case c.Entry == InOutR || c.Entry == Digit:
			return "not every compiler has outputs in asm goto"
		case c.Decl == NoEarly || c.Decl == Shared:
			return "not every compiler has outputs in asm goto"
		case c.helper() || c.Place == InLambda || c.Place == InDestructor || c.Place == FileScope:
			return "a statement cannot jump out of its function"
		case c.Dialect == MS:
			return "a Microsoft block has no declared labels"
		case c.Flow == Loop:
			return "a jump out ends the loop in the first turn"
		}
	}
	switch {
	case c.Act == Copy && c.Flow == Conditional:
		return "an output that is not always written has no value"
	case (c.Act == Copy || c.Act == Store) && (c.helper() || c.Place == InDestructor):
		return "the result would be out of reach of the function, or break the contract of the parameter"
	case c.Act == System && c.windows():
		return "Windows has no fixed numbers of system calls"
	}

	if c.Dialect == MS {
		switch {
		case c.Entry != ThroughMem:
			return "a Microsoft block names variables and has no operands"
		case c.Act == Undeclared:
			return "a Microsoft block can only name what is declared"
		case c.Flow != Straight:
			return "the flow in Microsoft blocks is not written here"
		case c.Decl != Complete:
			return "a Microsoft block declares nothing"
		case c.Count != Once || c.Act == System:
			return "the compiler finds out what a Microsoft block changes, and does not for this"
		case c.Place == InMacro || c.Place == InExpression || c.Place == InTemplate:
			return "a Microsoft block needs lines of its own"
		case c.Spell != Plain && c.Spell != PlainC:
			return "a Microsoft block has one spelling"
		}
	}
	if c.Place == FileScope {
		switch {
		case c.Entry != InR:
			return "assembly outside of functions has no operands"
		case c.Flow != Straight || c.Decl != Complete:
			return "assembly outside of functions declares nothing, and has its flow for itself"
		case c.Count != Once || c.Act == Copy || c.Act == Store:
			return "the function in assembly gets a pointer and returns nothing"
		case c.Dialect != ATT && c.Dialect != GNU:
			return "compilers differ in whether -masm counts outside of functions"
		case c.Spell != Plain && c.Spell != PlainC:
			return "assembly outside of functions has one spelling here"
		}
	}

	switch c.Decl {
	case NoMemory:
		if !c.touchesUndeclaredMemory() {
			return "no memory is touched beside the operands"
		}
	case NoEarly:
		switch c.Entry {
		case InOutR, Digit:
			return "two outputs never share a register"
		case InR, Fixed, OtherReg, Field, RegVar:
		default:
			return "whether the address needs a register is up to the compiler"
		}
		if c.Act == Nothing || c.Act == System {
			return "the pointer is not read"
		}
	}
	if c.Place == InMacro && c.Spell == AsMacro {
		return "it is a macro already"
	}
	return ""
}

// touchesUndeclaredMemory: "memory" has to be among the clobbers.
func (c Cell) touchesUndeclaredMemory() bool {
	return c.access() && !c.memoryOperand() || c.call() || c.Entry == Symbol && c.Act != Nothing && c.Act != System && c.Act != JumpOut
}
