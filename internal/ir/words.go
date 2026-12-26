package ir

// ReturnedValue says what an OwnedReturn hands back.
type ReturnedValue uint8

const (
	ReturnedVariable ReturnedValue = iota
	ReturnedNotOwned
	ReturnedUnknown
	ReturnedCheckedElsewhere
)

// NoReturnKind says what stands behind the label of a NoReturn.
type NoReturnKind uint8

const (
	NoReturnEnds NoReturnKind = iota
	NoReturnBroken
)

// ArgumentRelation says how two arguments relate that have to be different objects.
type ArgumentRelation uint8

const (
	RelationByBinding ArgumentRelation = iota
	RelationSame
	RelationUnproven
	RelationLocalObject
)

// KeptHow says how a ParameterKept outlives the call.
type KeptHow uint8

const (
	KeptStored KeptHow = iota
	KeptPassed
	KeptTaken
)

// CountEvent is what happens to a reference count. There is no event 0.
type CountEvent uint8

const (
	CountBind CountEvent = iota + 1
	CountAcquire
	CountRelease
	CountUse
	CountStore
	CountCall
	CountStep
	CountSet
	CountDeallocate
	CountUnmodeled
	CountAssigned
	CountUnproven
	CountFreshStorage
	CountMovedOut
	CountHolderFreed
)

// InvalidateHow says why storage may have moved.
type InvalidateHow uint8

const (
	InvalidateDeclared InvalidateHow = iota
	InvalidatePossible
	InvalidateReleased
	InvalidateGlobals
)

// TargetProblem says what is wrong with an UndeclaredTarget.
type TargetProblem uint8

const (
	TargetOutside TargetProblem = iota
	TargetUnproven
	TargetCallRelies
)

// PointerOrigin says where the value of a PointerLoad comes from.
type PointerOrigin uint8

const (
	OriginGuarded PointerOrigin = iota
	OriginSetOnce
	OriginUnknown
	OriginPointer
)

// PointerUseHow says what is done with what a pointer to protected data points to.
type PointerUseHow uint8

const (
	PointerUseRead PointerUseHow = iota
	PointerUseWrite
	PointerUseKept
)

// TakenOver says how a function takes over what an Obligation is about.
type TakenOver uint8

const (
	MustRelease TakenOver = iota
	Moves
	Adopts
)

// Contract is what is declared about a parameter.
type Contract uint8

const (
	Frees Contract = iota
	Borrows
	NoContract
)

// CallKind says what is known about the function a call hands a resource to.
type CallKind uint8

const (
	KnownCall        CallKind = iota // an operation of the language or its library
	ContractedCall                   // a function that declares what it does with the argument
	UncontractedCall                 // a function about which nothing is declared
)

// Branch is a side of an If.
type Branch uint8

const (
	ThenBranch Branch = iota
	ElseBranch
)
