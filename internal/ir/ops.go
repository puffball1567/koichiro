package ir

// Op names an operation. The list is complete: a check says for each one whether it handles it.
type Op uint8

const (
	OpAlloc Op = iota
	OpCopy
	OpUse
	OpDeref
	OpFree
	OpMove
	OpReturn
	OpPass
	OpStore
	OpAdopt
	OpInterior
	OpStackAddress
	OpSetNull
	OpRebind
	OpReleaseUnaccounted
	OpNullable
	OpNonNull
	OpMayThrow
	OpDiscarded
	OpCall
	OpIf
	OpLoop
	OpTry
	OpSwitch
	OpBreak
	OpContinue
	OpGoto
	OpLabel
	OpUnsupportedGoto
	OpUnsupported
	OpObligation
	OpBorrow
	OpIncoming
	OpRealloc
	OpFieldAlloc
	OpFieldStore
	OpOwnerLeaves
	OpOwnedReturn
	OpConstruct
	OpMoveInto
	OpArenaAlloc
	OpMaybeFreedResult
	OpNextElement
	OpDrained
	OpElementAgain
	OpDeleteThroughBase
	OpThrow
	OpNoReturn
	OpDistinctArguments
	OpParameterKept
	OpMayJump
	OpUnsupportedLanding
	OpUnsupportedJump
	OpLandingRead
	OpLandingWrite
	OpCount
	OpIndex
	OpBounded
	OpUnbounded
	OpStepValue
	OpAtLeast
	OpCopyValue
	OpRelationArgument
	OpLimitArgument
	OpMaintains
	OpProtectedWrite
	OpEstablishes
	OpMaintainsLow
	OpAssigned
	OpRead
	OpVariant
	OpRefer
	OpDistinct
	OpReferReturned
	OpReferUsed
	OpInvalidate
	OpNotPreserved
	OpLock
	OpUnlock
	OpLockNotFollowed
	OpPathsMayChange
	OpLockPathAssigned
	OpGuardedAccess
	OpGuardedAddress
	OpLockedCall
	OpIndirectCall
	OpUndeclaredTarget
	OpUndeclaredShared
	OpSetOnceAccess
	OpConfinedUse
	OpConfinedShared
	OpUnsharedCall
	OpUnshared
	OpMayBeShared
	OpThreadStart
	OpThreadJoin
	OpLentUse
	OpNextRound
	OpPointerLoad
	OpPointerUse
	OpFieldTaken

	numOps
)

var opNames = [numOps]string{
	OpAlloc:              "alloc",
	OpCopy:               "copy",
	OpUse:                "use",
	OpDeref:              "deref",
	OpFree:               "free",
	OpMove:               "move",
	OpReturn:             "return",
	OpPass:               "pass",
	OpStore:              "store",
	OpAdopt:              "adopt",
	OpInterior:           "interior",
	OpStackAddress:       "stackAddress",
	OpSetNull:            "setNull",
	OpRebind:             "rebind",
	OpReleaseUnaccounted: "releaseUnaccounted",
	OpNullable:           "nullable",
	OpNonNull:            "nonNull",
	OpMayThrow:           "mayThrow",
	OpDiscarded:          "discarded",
	OpCall:               "call",
	OpIf:                 "if",
	OpLoop:               "loop",
	OpTry:                "try",
	OpSwitch:             "switch",
	OpBreak:              "break",
	OpContinue:           "continue",
	OpGoto:               "goto",
	OpLabel:              "label",
	OpUnsupportedGoto:    "unsupportedGoto",
	OpUnsupported:        "unsupported",
	OpObligation:         "obligation",
	OpBorrow:             "borrow",
	OpIncoming:           "incoming",
	OpRealloc:            "realloc",
	OpFieldAlloc:         "fieldAlloc",
	OpFieldStore:         "fieldStore",
	OpOwnerLeaves:        "ownerLeaves",
	OpOwnedReturn:        "ownedReturn",
	OpConstruct:          "construct",
	OpMoveInto:           "moveInto",
	OpArenaAlloc:         "arenaAlloc",
	OpMaybeFreedResult:   "maybeFreedResult",
	OpNextElement:        "nextElement",
	OpDrained:            "drained",
	OpElementAgain:       "elementAgain",
	OpDeleteThroughBase:  "deleteThroughBase",
	OpThrow:              "throw",
	OpNoReturn:           "noReturn",
	OpDistinctArguments:  "distinctArguments",
	OpParameterKept:      "parameterKept",
	OpMayJump:            "mayJump",
	OpUnsupportedLanding: "unsupportedLanding",
	OpUnsupportedJump:    "unsupportedJump",
	OpLandingRead:        "landingRead",
	OpLandingWrite:       "landingWrite",
	OpCount:              "count",
	OpIndex:              "index",
	OpBounded:            "bounded",
	OpUnbounded:          "unbounded",
	OpStepValue:          "stepValue",
	OpAtLeast:            "atLeast",
	OpCopyValue:          "copyValue",
	OpRelationArgument:   "relationArgument",
	OpLimitArgument:      "limitArgument",
	OpMaintains:          "maintains",
	OpProtectedWrite:     "protectedWrite",
	OpEstablishes:        "establishes",
	OpMaintainsLow:       "maintainsLow",
	OpAssigned:           "assigned",
	OpRead:               "read",
	OpVariant:            "variant",
	OpRefer:              "refer",
	OpDistinct:           "distinct",
	OpReferReturned:      "referReturned",
	OpReferUsed:          "referUsed",
	OpInvalidate:         "invalidate",
	OpNotPreserved:       "notPreserved",
	OpLock:               "lock",
	OpUnlock:             "unlock",
	OpLockNotFollowed:    "lockNotFollowed",
	OpPathsMayChange:     "pathsMayChange",
	OpLockPathAssigned:   "lockPathAssigned",
	OpGuardedAccess:      "guardedAccess",
	OpGuardedAddress:     "guardedAddress",
	OpLockedCall:         "lockedCall",
	OpIndirectCall:       "indirectCall",
	OpUndeclaredTarget:   "undeclaredTarget",
	OpUndeclaredShared:   "undeclaredShared",
	OpSetOnceAccess:      "setOnceAccess",
	OpConfinedUse:        "confinedUse",
	OpConfinedShared:     "confinedShared",
	OpUnsharedCall:       "unsharedCall",
	OpUnshared:           "unshared",
	OpMayBeShared:        "mayBeShared",
	OpThreadStart:        "threadStart",
	OpThreadJoin:         "threadJoin",
	OpLentUse:            "lentUse",
	OpNextRound:          "nextRound",
	OpPointerLoad:        "pointerLoad",
	OpPointerUse:         "pointerUse",
	OpFieldTaken:         "fieldTaken",
}

// String is the name of the operation in the interchange format.
func (o Op) String() string {
	if o < numOps {
		return opNames[o]
	}
	return "unknown operation"
}

// Ops lists every operation.
func Ops() []Op {
	all := make([]Op, numOps)
	for i := range all {
		all[i] = Op(i)
	}
	return all
}

// Operation is what a statement does: one of the types below, with its operands.
type Operation interface {
	Op() Op
}

// Stmt is a statement of a function.
type Stmt struct {
	Line int
	Do   Operation
}

// Alloc: Var now holds a new Resource, or one the source declares nothing about.
type Alloc struct {
	Var        Var
	Resource   string
	Undeclared bool   // the source declares no resource for it
	Link       string // it is the first element of a list linked through this field
}

// Copy: Dst now names what Src names.
type Copy struct {
	Dst Var
	Src Var
}

// Use: The value of Var is used: passed on, compared, stored.
type Use struct {
	Var Var
}

// Deref: What Var names is read or written through it.
type Deref struct {
	Var Var
}

// Free: What Var names is released, by the operation By where it is named.
type Free struct {
	Var Var
	By  string
}

// Move: What Var names is handed over, and Var is dead afterwards.
type Move struct {
	Var Var
}

// Return: The function returns, handing back what Var names if there is one.
type Return struct {
	Var Var
}

// Pass: Var is passed to a function about which nothing is declared.
type Pass struct {
	Var             Var
	Argument        int    // position, from 0
	Callee          string // empty where it is not settled which function is called
	Parameter       string // the name the callee gives it
	VisiblyReleases bool   // the callee has been seen to release it
}

// Store: What Var names is stored where the description does not follow it.
type Store struct {
	Var      Var
	Declared bool // the source declares the place to own it
}

// Adopt: Another owner takes over the release of what Var names; Var can still be used.
type Adopt struct {
	Var Var
}

// Interior: Dst points into what Src names.
type Interior struct {
	Dst    Var
	Src    Var
	Offset *int64 // bytes from the start; nil: at an unknown place
}

// StackAddress: Var now points to a local variable of the function.
type StackAddress struct {
	Var Var
}

// SetNull: Var is now null.
type SetNull struct {
	Var Var
}

// Rebind: Var now holds a value the description does not follow. With Released, only where what it
// names was released: a function that was given the object Var is a member of may have stored
// something else there.
type Rebind struct {
	Var      Var
	Released bool
}

// ReleaseUnaccounted: Var is released, and the front end cannot tell where its value comes from.
// There is no Var where an expression is released.
type ReleaseUnaccounted struct {
	Var Var
}

// Nullable: Var may be null from here on.
type Nullable struct {
	Var Var
}

// NonNull: Var is not null here, as the source asserts.
type NonNull struct {
	Var Var
}

// MayThrow: A call that can leave the function by an exception.
type MayThrow struct {
	Callee string
}

// Discarded: A call whose result has to be used, and is not.
type Discarded struct {
	Callee string
}

// Call: A call written as a call. What it does to each argument is what the callee declares.
type Call struct {
	Callee    string
	Arguments Arguments
	Result    Var // no variable where the result is dropped
}

// If: A branch.
type If struct {
	Then      []Stmt
	Else      []Stmt
	NullTest  *NullTest  // the condition tests one variable for null
	NonNull   NonNullOn  // what a condition over several variables proves
	SameValue *SameValue // the condition tests a variable that does not change in the function
	Facts     IfFacts
}

// Loop: Body runs any number of times.
type Loop struct {
	Body          []Stmt
	Step          []Stmt // the loop's own statements after the body; a continue runs them
	AtLeastOnce   bool
	ContinueExits bool  // a continue can leave the loop: the test comes after the body
	Once          bool  // there is no second iteration
	WhileNull     []Var // null whenever the test lets the body run
	// AfterContinue, in a CountBody, is how many statements at the end of Step run only when the
	// body was left by its end. Nil is not 0: where nothing is said, that is all of Step.
	AfterContinue *int
}

// Try: Body runs, and an exception that leaves it enters one of Handlers.
type Try struct {
	Body     []Stmt
	Handlers []Handler
}

// Switch: One of Cases runs, each holding everything that runs when control enters there.
type Switch struct {
	Cases      [][]Stmt
	HasDefault bool // one of Cases always runs
	Facts      SwitchFacts
}

// Break: Leaves the innermost loop or switch.
type Break struct{}

// Continue: Goes on to the next iteration of the innermost loop.
type Continue struct{}

// Goto: Jumps to the label of that name in the same function.
type Goto struct {
	Label string
}

// Label: Where a goto arrives.
type Label struct {
	Name string
}

// UnsupportedGoto: A jump whose target is not known.
type UnsupportedGoto struct{}

// Unsupported: A construct the front end could not translate; What names it.
type Unsupported struct {
	What string
}

// Obligation: Var arrives in the function, which has to release it — or, with contract, take it
// over: release it, hand it on, or store it where it is followed.
type Obligation struct {
	Var      Var
	Contract TakenOver
}

// Borrow: Var is the caller's; from names what it was taken from.
type Borrow struct {
	Var  Var
	From string
}

// Incoming: Var arrives, with nothing declared about it.
type Incoming struct {
	Var Var
}

// Realloc: Var holds the resized block of src; without src, of itself, and the only handle is lost
// if that fails.
type Realloc struct {
	Var Var
	Src Var
}

// FieldAlloc: A new resource is stored straight into the member field of owner.
type FieldAlloc struct {
	Field        Var
	Resource     string
	Owner        ID
	OwnerIsLocal bool
}

// FieldStore: The member field of owner takes over what src names.
type FieldStore struct {
	Src          Var
	Field        Var
	Owner        ID
	OwnerIsLocal bool
}

// OwnerLeaves: Var leaves the function whole, with what its members hold.
type OwnerLeaves struct {
	Var Var
}

// OwnedReturn: Stands before the return of a function with ownsReturn: what it hands back. For
// notOwned (a literal, static storage) and unknown there is no variable, and why says it in words;
// checkedElsewhere is for a counted object, whose shares are checked, and for a pointer into a
// local. With through, the value is not returned but stored through that out-parameter of a
// function declared @owns(*out). A return with a var is checked without it.
type OwnedReturn struct {
	Var     Var
	What    ReturnedValue
	Why     string
	Through string
}

// Construct: Var is an object of a class whose destructor releases what it holds.
type Construct struct {
	Var   Var
	Class string
}

// MoveInto: Dst holds what src held, and the name src is given up.
type MoveInto struct {
	Src Var
	Dst Var
}

// ArenaAlloc: Var points to memory of arena and lives as long.
type ArenaAlloc struct {
	Var   Var
	Arena Var
}

// MaybeFreedResult: Var is the result of callee, which releases what it returns.
type MaybeFreedResult struct {
	Var    Var
	Callee string
}

// NextElement: Dst is the element after src, through the field link.
type NextElement struct {
	Dst  Var
	Src  Var
	Link string
}

// Drained: The loop before released every element of the list var.
type Drained struct {
	Var Var
}

// ElementAgain: Var is another element of its container.
type ElementAgain struct {
	Var Var
}

// DeleteThroughBase: Var is deleted as a class without a virtual destructor; derived: it was made
// as a derived one.
type DeleteThroughBase struct {
	Var     Var
	Class   string
	Derived bool
}

// Throw: An exception of type is thrown.
type Throw struct {
	What string
	Type string
}

// NoReturn: Behind a label declared @goto_noreturn. ends: the program ends here, and what is owned
// is not leaked. broken: the code behind label does not end the program, and why says so.
type NoReturn struct {
	What  NoReturnKind
	Label string
	Why   string
}

// DistinctArguments: A call passes two pointers the callee declares to be different objects.
type DistinctArguments struct {
	First             Var
	Second            Var
	Declaration       []string
	Relation          ArgumentRelation
	FirstIsParameter  bool
	SecondIsParameter bool
	FirstIsLocal      bool
}

// ParameterKept: Var, reached from a parameter that is only lent, outlives the call.
type ParameterKept struct {
	Var             Var
	Parameter       string
	How             KeptHow
	Borrowed        bool
	Callee          string
	CalleeParameter string
}

// MayJump: A call that can leave by a non-local jump: always does, and declared says the function
// declares it. skipped: the objects whose destructors do not run, each name, type, line.
// landsHere: it may return to one of landings in this function, each an id and the line up to
// which locals stay; targetUnknown: which one is not known; mayLeave: or leave all the same.
// otherTarget: not where the function declares, targets being the declared and the actual one.
type MayJump struct {
	Callee        string
	Always        bool
	Declared      bool
	LandsHere     bool
	TargetUnknown bool
	OtherTarget   bool
	MayLeave      bool
	Skipped       []SkippedObject
	Landings      []Landing
	Targets       []string
}

// UnsupportedLanding: A landing site the front end could not place.
type UnsupportedLanding struct {
	Callee string
}

// UnsupportedJump: A jump in a place the front end could not translate.
type UnsupportedJump struct {
	Callee string
}

// LandingRead: The value of a local of a function with a landing site is read.
type LandingRead struct {
	Var Var
}

// LandingWrite: The value of a local of a function with a landing site is or may be changed.
type LandingWrite struct {
	Var     Var
	Certain bool
	Changed bool
}

// Count: One event of a reference count, see CountEvent.
type Count struct {
	Event  CountEvent
	Var    Var
	Other  Var
	Value  int64
	Places [][]string
}

// Index: Value + offset selects an element of storage with size elements (negative: not known), or
// with count + countOffset. sign: "u" for an unsigned value.
type Index struct {
	Value       Var
	Count       Var
	Size        int64
	Offset      int64
	CountOffset int64
	Sign        string
}

// Bounded: Value < below + offset from here on; without below, < offset.
type Bounded struct {
	Value  Var
	Below  Var
	Offset int64
}

// Unbounded: Value comes from where nothing bounds it.
type Unbounded struct {
	Value Var
}

// StepValue: Value changes by by.
type StepValue struct {
	Value Var
	By    int64
	Sign  string
}

// AtLeast: Value >= limit.
type AtLeast struct {
	Value Var
	Limit int64
}

// CopyValue: Dst has the value, and the bounds, of src.
type CopyValue struct {
	Dst Var
	Src Var
}

// RelationArgument: A call passes two values the callee declares to be in a relation.
type RelationArgument struct {
	First          Var
	Second         Var
	Declaration    []string
	FirstOffset    int64
	SecondOffset   int64
	Inclusive      bool
	SecondUnsigned bool
}

// LimitArgument: A call passes a value the callee declares to be at least limit.
type LimitArgument struct {
	Value     Var
	Callee    string
	Parameter string
	Limit     int64
	Offset    int64
	Kind      string
}

// Maintains: Field changes by by, declared to keep its relation to limit.
type Maintains struct {
	Field     Var
	Limit     Var
	By        int64
	Inclusive bool
}

// ProtectedWrite: A field under a declared relation is written, with nothing said about the
// relation.
type ProtectedWrite struct {
	Field Var
}

// Establishes: Field becomes value + offset, declared to be in relation to limit.
type Establishes struct {
	Field         Var
	Limit         Var
	Value         ID
	Offset        int64
	Inclusive     bool
	LimitUnsigned bool
}

// MaintainsLow: A write to a field declared to be at least a constant.
type MaintainsLow struct {
	Field    Var
	Value    ID
	Offset   int64
	Assigns  bool
	Unsigned bool
}

// Assigned: The local var has a value from here on.
type Assigned struct {
	Var Var
}

// Read: The local var, declared without a value, is read.
type Read struct {
	Var Var
}

// Variant: Member of a union is accessed, which is the one in use when tag is value.
type Variant struct {
	Member Var
	Tag    Var
	Value  int64
}

// Refer: Var points into the storage each entry of into names, or wherever the locals like point;
// element: one element of an array is assigned.
type Refer struct {
	Var     Var
	Into    []Storage
	Like    []string
	Element bool
}

// Distinct: The function declares these parameters and globals to be different objects.
type Distinct struct {
	Names []string
}

// ReferReturned: The function returns var, which points into its parameter into, undeclared. With
// through: only may, because var is the result of the function through, which declares nothing
// about it.
type ReferReturned struct {
	Var           Var
	Into          Var
	DeclaresOther bool
	Through       string
}

// ReferUsed: Var is used; byLoop: by the loop that goes over it.
type ReferUsed struct {
	Var    Var
	ByLoop bool
}

// Invalidate: A call to callee may move or release the storage below steps of root.
type Invalidate struct {
	What         string
	Callee       string
	Root         ID
	Steps        string
	Storage      string
	How          InvalidateHow
	NamesGlobals bool
}

// NotPreserved: A function that declares it preserves parameter hands it to a callee that may not.
type NotPreserved struct {
	What      string
	Parameter string
	Callee    string
	How       InvalidateHow
	Form      int64
}

// Lock: The lock is taken.
type Lock struct {
	Lock  Var
	Class Var
}

// Unlock: The lock is released.
type Unlock struct {
	Lock  Var
	Class Var
}

// LockNotFollowed: Callee takes or releases a lock the front end cannot name.
type LockNotFollowed struct {
	What   string
	Callee string
}

// PathsMayChange: A call after which a path through a field may lead elsewhere.
type PathsMayChange struct {
	Callee string
}

// LockPathAssigned: Var, through which a lock may be reached, becomes src or something unknown.
type LockPathAssigned struct {
	Var Var
	Src ID
}

// GuardedAccess: Field, declared guarded by lock, is read or written, in the object through leads
// to.
type GuardedAccess struct {
	Field   Var
	Lock    Var
	Through ID
}

// GuardedAddress: The address of such a field is taken.
type GuardedAddress struct {
	Field   Var
	Through ID
}

// LockedCall: Callee declares that lock is held when it is called.
type LockedCall struct {
	Callee string
	Lock   Var
}

// IndirectCall: A call through pointer. With an id, its targets are declared and take the locks
// acquires.
type IndirectCall struct {
	Pointer  Var
	Acquires []string
}

// UndeclaredTarget: Outside (the default): pointer is given a function outside its declared
// targets. unproven: it is given a value whose targets are not known, and function says what.
// callRelies: a call through pointer, whose declared targets a store breaks, and function says
// which. Reported by the ownership check and the lock check alike.
type UndeclaredTarget struct {
	Pointer  string
	Function string
	What     TargetProblem
}

// UndeclaredShared: Data other threads can reach is accessed, with nothing declared about it.
type UndeclaredShared struct {
	What       Var
	Lock       string
	Type       ID
	Through    ID
	IsVariable bool
}

// SetOnceAccess: A field that is set once, before it is shared, is accessed.
type SetOnceAccess struct {
	Field   Var
	Through ID
	Writes  bool
}

// ConfinedUse: An object of a type declared to stay in one thread is used.
type ConfinedUse struct {
	What    Var
	Type    Var
	Through ID
}

// ConfinedShared: An object of a type declared to stay in one thread is handed to another one.
type ConfinedShared struct {
	What    Var
	Type    string
	Through ID
}

// UnsharedCall: Callee declares that no other thread has its argument.
type UnsharedCall struct {
	Callee   string
	Argument string
	Var      ID
}

// Unshared: No other thread has var.
type Unshared struct {
	Var Var
}

// MayBeShared: From here another thread may. With handle, a local struct it was put into: when
// that one may be shared. copied: handle is a copy of var and holds what var holds.
type MayBeShared struct {
	Var     Var
	Handle  ID
	Certain bool
	Copied  bool
}

// ThreadStart: A thread starts and is given object.
type ThreadStart struct {
	Object     Var
	Handle     ID
	EachOf     ID
	InFrame    bool
	OneAtATime bool
	First      bool
}

// ThreadJoin: The thread of handle has ended.
type ThreadJoin struct {
	Handle ID
}

// LentUse: A local that a thread may have been given is used.
type LentUse struct {
	Var    Var
	EachOf ID
}

// NextRound: The loop starts another iteration.
type NextRound struct {
	Loop ID
}

// PointerLoad: Pointer is given the value of protected data.
type PointerLoad struct {
	Pointer Var
	From    Var
	Field   ID
	Origin  PointerOrigin
	Adds    bool
}

// PointerUse: What pointer points to is used.
type PointerUse struct {
	Pointer Var
	How     PointerUseHow
}

// FieldTaken: The field is given another value.
type FieldTaken struct {
	Field ID
}

func (Alloc) Op() Op              { return OpAlloc }
func (Copy) Op() Op               { return OpCopy }
func (Use) Op() Op                { return OpUse }
func (Deref) Op() Op              { return OpDeref }
func (Free) Op() Op               { return OpFree }
func (Move) Op() Op               { return OpMove }
func (Return) Op() Op             { return OpReturn }
func (Pass) Op() Op               { return OpPass }
func (Store) Op() Op              { return OpStore }
func (Adopt) Op() Op              { return OpAdopt }
func (Interior) Op() Op           { return OpInterior }
func (StackAddress) Op() Op       { return OpStackAddress }
func (SetNull) Op() Op            { return OpSetNull }
func (Rebind) Op() Op             { return OpRebind }
func (ReleaseUnaccounted) Op() Op { return OpReleaseUnaccounted }
func (Nullable) Op() Op           { return OpNullable }
func (NonNull) Op() Op            { return OpNonNull }
func (MayThrow) Op() Op           { return OpMayThrow }
func (Discarded) Op() Op          { return OpDiscarded }
func (Call) Op() Op               { return OpCall }
func (If) Op() Op                 { return OpIf }
func (Loop) Op() Op               { return OpLoop }
func (Try) Op() Op                { return OpTry }
func (Switch) Op() Op             { return OpSwitch }
func (Break) Op() Op              { return OpBreak }
func (Continue) Op() Op           { return OpContinue }
func (Goto) Op() Op               { return OpGoto }
func (Label) Op() Op              { return OpLabel }
func (UnsupportedGoto) Op() Op    { return OpUnsupportedGoto }
func (Unsupported) Op() Op        { return OpUnsupported }
func (Obligation) Op() Op         { return OpObligation }
func (Borrow) Op() Op             { return OpBorrow }
func (Incoming) Op() Op           { return OpIncoming }
func (Realloc) Op() Op            { return OpRealloc }
func (FieldAlloc) Op() Op         { return OpFieldAlloc }
func (FieldStore) Op() Op         { return OpFieldStore }
func (OwnerLeaves) Op() Op        { return OpOwnerLeaves }
func (OwnedReturn) Op() Op        { return OpOwnedReturn }
func (Construct) Op() Op          { return OpConstruct }
func (MoveInto) Op() Op           { return OpMoveInto }
func (ArenaAlloc) Op() Op         { return OpArenaAlloc }
func (MaybeFreedResult) Op() Op   { return OpMaybeFreedResult }
func (NextElement) Op() Op        { return OpNextElement }
func (Drained) Op() Op            { return OpDrained }
func (ElementAgain) Op() Op       { return OpElementAgain }
func (DeleteThroughBase) Op() Op  { return OpDeleteThroughBase }
func (Throw) Op() Op              { return OpThrow }
func (NoReturn) Op() Op           { return OpNoReturn }
func (DistinctArguments) Op() Op  { return OpDistinctArguments }
func (ParameterKept) Op() Op      { return OpParameterKept }
func (MayJump) Op() Op            { return OpMayJump }
func (UnsupportedLanding) Op() Op { return OpUnsupportedLanding }
func (UnsupportedJump) Op() Op    { return OpUnsupportedJump }
func (LandingRead) Op() Op        { return OpLandingRead }
func (LandingWrite) Op() Op       { return OpLandingWrite }
func (Count) Op() Op              { return OpCount }
func (Index) Op() Op              { return OpIndex }
func (Bounded) Op() Op            { return OpBounded }
func (Unbounded) Op() Op          { return OpUnbounded }
func (StepValue) Op() Op          { return OpStepValue }
func (AtLeast) Op() Op            { return OpAtLeast }
func (CopyValue) Op() Op          { return OpCopyValue }
func (RelationArgument) Op() Op   { return OpRelationArgument }
func (LimitArgument) Op() Op      { return OpLimitArgument }
func (Maintains) Op() Op          { return OpMaintains }
func (ProtectedWrite) Op() Op     { return OpProtectedWrite }
func (Establishes) Op() Op        { return OpEstablishes }
func (MaintainsLow) Op() Op       { return OpMaintainsLow }
func (Assigned) Op() Op           { return OpAssigned }
func (Read) Op() Op               { return OpRead }
func (Variant) Op() Op            { return OpVariant }
func (Refer) Op() Op              { return OpRefer }
func (Distinct) Op() Op           { return OpDistinct }
func (ReferReturned) Op() Op      { return OpReferReturned }
func (ReferUsed) Op() Op          { return OpReferUsed }
func (Invalidate) Op() Op         { return OpInvalidate }
func (NotPreserved) Op() Op       { return OpNotPreserved }
func (Lock) Op() Op               { return OpLock }
func (Unlock) Op() Op             { return OpUnlock }
func (LockNotFollowed) Op() Op    { return OpLockNotFollowed }
func (PathsMayChange) Op() Op     { return OpPathsMayChange }
func (LockPathAssigned) Op() Op   { return OpLockPathAssigned }
func (GuardedAccess) Op() Op      { return OpGuardedAccess }
func (GuardedAddress) Op() Op     { return OpGuardedAddress }
func (LockedCall) Op() Op         { return OpLockedCall }
func (IndirectCall) Op() Op       { return OpIndirectCall }
func (UndeclaredTarget) Op() Op   { return OpUndeclaredTarget }
func (UndeclaredShared) Op() Op   { return OpUndeclaredShared }
func (SetOnceAccess) Op() Op      { return OpSetOnceAccess }
func (ConfinedUse) Op() Op        { return OpConfinedUse }
func (ConfinedShared) Op() Op     { return OpConfinedShared }
func (UnsharedCall) Op() Op       { return OpUnsharedCall }
func (Unshared) Op() Op           { return OpUnshared }
func (MayBeShared) Op() Op        { return OpMayBeShared }
func (ThreadStart) Op() Op        { return OpThreadStart }
func (ThreadJoin) Op() Op         { return OpThreadJoin }
func (LentUse) Op() Op            { return OpLentUse }
func (NextRound) Op() Op          { return OpNextRound }
func (PointerLoad) Op() Op        { return OpPointerLoad }
func (PointerUse) Op() Op         { return OpPointerUse }
func (FieldTaken) Op() Op         { return OpFieldTaken }
