package ir

// Effects is what the configured checks read: for each function, the calls it makes and what it
// does with function pointers. Paths are relative to the description.
type Effects struct {
	Inputs       []Input // at least one
	Target       *Target
	Arguments    []string
	Unsupported  []string
	Requirements []ProfileRequest
	CellStores   []CellStore
	Functions    []EffectFunction
}

// Input is a file the facts were taken from.
type Input struct {
	Path string
	Sha1 string // 40 hexadecimal digits, in either case
}

// Target is what a unit was built for.
type Target struct {
	Triple       string
	PointerWidth int
}

// ProfileRequest is a check the source asks for.
type ProfileRequest struct {
	Symbol  string
	Profile string
}

// FunctionValue says what a value of function-pointer type is.
type FunctionValue uint8

const (
	NamedFunction     FunctionValue = iota // the function Symbol
	FunctionParameter                      // a parameter of the enclosing function, passed on
	NullFunction
	OtherFunction
)

// CellStore is a store into a field or variable of function-pointer type.
type CellStore struct {
	Cell   string
	Kind   FunctionValue
	Symbol string
	File   string
	Line   int
}

// EffectFunction is a function as the configured checks see it.
type EffectFunction struct {
	Symbol        string // its identity across all sources
	Name          string
	File          string
	First         int
	Last          int
	NameLine      int
	External      bool // it can be called from outside the described sources
	BlockOf       string
	Params        []EffectParam
	Calls         []EffectCall
	Unsupported   []UnsupportedEffect
	AddressTaken  []string
	PointerStores []PointerStore
	Order         *Order
}

// EffectParam is a parameter of an EffectFunction.
type EffectParam struct {
	Symbol   string
	Function bool // it is of function-pointer type
}

// EffectCall is a call. Symbol is empty only where it is Indirect.
type EffectCall struct {
	Line              int
	Symbol            string
	Name              string
	File              string
	Indirect          bool
	Pointer           string
	FunctionArguments []FunctionArgument
	ConstantArguments []ConstantArgument
}

// FunctionArgument is an argument of function-pointer type.
type FunctionArgument struct {
	Position int
	Kind     FunctionValue
	Symbol   string
}

// ConstantArgument is an argument that is a constant: exactly one of the three is given.
type ConstantArgument struct {
	Position int
	String   *string
	Integer  *int64
	Variable string
}

// UnsupportedEffect is something that could not be turned into facts.
type UnsupportedEffect struct {
	Line   int
	Reason string
}

// PointerStore is an assignment to a parameter of function-pointer type.
type PointerStore struct {
	Target string
	Kind   FunctionValue
	Symbol string
}

// Order is what a function does, step by step.
type Order struct {
	Parameters     []OrderParameter
	ReturnsInt     bool
	ReturnsPointer bool
	Body           Step
}

// OrderParameter is a parameter of a function with an Order.
type OrderParameter struct {
	Symbol     string
	Kind       ParameterKind
	Permission Permission
	Alignment  int64
	Bytes      int64
}

// ParameterKind is the type of an OrderParameter.
type ParameterKind uint8

const (
	IntParameter ParameterKind = iota
	ScalarParameter
	PointerParameter
	OtherParameter
)

// Permission says whether storage may be written.
type Permission uint8

const (
	Writable Permission = iota
	ReadOnly
	UnknownPermission
)

// AccessMode says how storage is accessed.
type AccessMode uint8

const (
	ReadAccess AccessMode = iota
	WriteAccess
	UpdateAccess
)

// Condition says which way a branch goes.
type Condition uint8

const (
	AlwaysTrue Condition = iota
	AlwaysFalse
	UnknownCondition
)

// Truth is a constant as a condition sees it.
type Truth uint8

const (
	Zero Truth = iota
	NonZero
)

// Comparison is an operator that compares two pointers.
type Comparison uint8

const (
	Equal Comparison = iota
	NotEqual
	Less
	Greater
	LessOrEqual
	GreaterOrEqual
)

// Step is one step of an Order.
type Step struct {
	Line int
	Do   StepKind
}

// StepKind is what a step does: one of the Step types.
type StepKind interface{ step() }

type (
	// StepSequence is steps one after the other.
	StepSequence struct{ Children []Step }
	// StepScope is a sequence whose variables end with it.
	StepScope struct{ Children []Step }
	// StepDeclare declares a local variable. For a Pointer, Value is what it points to.
	StepDeclare struct {
		Symbol            string
		Pointer           bool
		StoragePermission Permission
		StorageAlignment  int64
		StorageBytes      int64
		Value             Pointer
	}
	// StepCall is a call. Site tells the calls of a function apart.
	StepCall struct {
		Symbol            string
		Site              int64
		Void              bool
		ReturnsInt        bool
		ReturnsPointer    bool
		Arguments         []Pointer
		ArgumentValues    []Value // the same arguments as values
		PointerResultUsed bool
	}
	// StepMemory reads or writes storage through Value. Optional: it may be storage no check follows.
	StepMemory struct {
		Value           Pointer
		Mode            AccessMode
		Optional        bool
		AccessBytes     int64
		AccessAlignment int64
	}
	// StepMMIO is a volatile access to a constant address.
	StepMMIO struct {
		Mode      AccessMode
		Address   int64
		Width     int64
		Operation string
		Value     *int64 // nil: not known
	}
	// StepPointerStore gives a pointer variable a value.
	StepPointerStore struct {
		Symbol string
		Value  Pointer
	}
	// StepPointerValue reads the value of a pointer.
	StepPointerValue struct{ Value Pointer }
	// StepPointerFormation computes a pointer without accessing anything.
	StepPointerFormation struct{ Value Pointer }
	// StepPointerResult is the pointer an expression yields, for PointerLast.
	StepPointerResult struct{ Value Pointer }
	// StepPointerDifference subtracts two pointers.
	StepPointerDifference struct{ Left, Right Pointer }
	// StepPointerComparison compares two pointers.
	StepPointerComparison struct {
		Operator    Comparison
		Left, Right Pointer
	}
	// StepScalarStore gives a variable a value.
	StepScalarStore struct {
		Symbol         string
		Value          Value
		Initialization bool
	}
	// StepScalarResult is the value an expression yields, for ValueLastCall.
	StepScalarResult struct{ Value Value }
	// StepIf is a branch. ConditionValue, where given, is what the condition tests.
	StepIf struct {
		Condition      Condition
		Then, Else     Step
		ConditionValue Value
	}
	// StepWhile is a loop. ConditionReads run before each test, Increment after each iteration.
	StepWhile struct {
		Condition      Condition
		ConditionReads []Step
		Body           Step
		ConditionValue Value
		Increment      *Step
	}
	// StepDoWhile is a loop whose test comes after its body.
	StepDoWhile struct {
		Condition      Condition
		ConditionReads []Step
		Body           Step
		ConditionValue Value
	}
	// StepReturn returns Value, or a pointer that points to PointerReturn.
	StepReturn struct {
		Value         Value
		PointerReturn Pointer
	}
	// StepBreak leaves the innermost loop.
	StepBreak struct{}
	// StepContinue goes on to the next iteration of the innermost loop.
	StepContinue struct{}
	// StepUnknown is what the front end could not translate.
	StepUnknown struct{ Reason string }
)

func (StepSequence) step()          {}
func (StepScope) step()             {}
func (StepDeclare) step()           {}
func (StepCall) step()              {}
func (StepMemory) step()            {}
func (StepMMIO) step()              {}
func (StepPointerStore) step()      {}
func (StepPointerValue) step()      {}
func (StepPointerFormation) step()  {}
func (StepPointerResult) step()     {}
func (StepPointerDifference) step() {}
func (StepPointerComparison) step() {}
func (StepScalarStore) step()       {}
func (StepScalarResult) step()      {}
func (StepIf) step()                {}
func (StepWhile) step()             {}
func (StepDoWhile) step()           {}
func (StepReturn) step()            {}
func (StepBreak) step()             {}
func (StepContinue) step()          {}
func (StepUnknown) step()           {}

// Pointer is a pointer as an Order sees it: one of the Pointer types. Offsets are steps in bytes
// taken one after the other; nil is a step of unknown size.
type Pointer interface{ pointer() }

type (
	// PointerAddress is the address of a variable.
	PointerAddress struct {
		Symbol  string
		Offsets []*int64
	}
	// PointerVariable is what a pointer variable points to.
	PointerVariable struct {
		Symbol  string
		Offsets []*int64
	}
	// PointerLast is what the last call or StepPointerResult yielded.
	PointerLast struct{ Offsets []*int64 }
	// PointerNull is the null pointer.
	PointerNull struct{}
	// PointerNone is a value that is no pointer.
	PointerNone struct{ Constant *int64 }
	// PointerUnknown is what the front end could not translate.
	PointerUnknown struct{}
)

func (PointerAddress) pointer()  {}
func (PointerVariable) pointer() {}
func (PointerLast) pointer()     {}
func (PointerNull) pointer()     {}
func (PointerNone) pointer()     {}
func (PointerUnknown) pointer()  {}

// Value is a value as an Order sees it: one of the Value types.
type Value interface{ value() }

type (
	// ValueConstant is a constant.
	ValueConstant struct{ Value Truth }
	// ValueVariable is the value of a variable.
	ValueVariable struct{ Symbol string }
	// ValuePointerTruth is whether a pointer is not null.
	ValuePointerTruth struct{ Value Pointer }
	// ValueLastCall is what the last call or StepScalarResult yielded.
	ValueLastCall struct{}
	// ValueChoice is Then or Else, by Condition.
	ValueChoice struct{ Condition, Then, Else Value }
	// ValueNot is a negation.
	ValueNot struct{ Value Value }
	// ValueEqual is Left == Right.
	ValueEqual struct{ Left, Right Value }
	// ValueNotEqual is Left != Right.
	ValueNotEqual struct{ Left, Right Value }
	// ValueAnd is Left && Right.
	ValueAnd struct{ Left, Right Value }
	// ValueOr is Left || Right.
	ValueOr struct{ Left, Right Value }
	// ValueUnknown is what the front end could not translate.
	ValueUnknown struct{}
)

func (ValueConstant) value()     {}
func (ValueVariable) value()     {}
func (ValuePointerTruth) value() {}
func (ValueLastCall) value()     {}
func (ValueChoice) value()       {}
func (ValueNot) value()          {}
func (ValueEqual) value()        {}
func (ValueNotEqual) value()     {}
func (ValueAnd) value()          {}
func (ValueOr) value()           {}
func (ValueUnknown) value()      {}
