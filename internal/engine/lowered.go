package engine

import (
	"cmp"
	"maps"
	"slices"

	"github.com/puffball1567/koichiro/internal/ir"
)

// instrKind is the operation of an instruction in the lowered form the checks work on.
type instrKind uint8

const (
	ikAlloc instrKind = iota
	ikCopy
	ikRealloc
	ikInterior
	ikLocalAddr
	ikUse
	ikFree
	ikMove
	ikAdopt
	ikNullable
	ikNonNull
	ikDeref
	ikReturn
	ikObligation
	ikBorrow
	ikUnsupportedGoto
	ikBreak
	ikContinue
	ikGoto
	ikUnaccountedFree
	ikIncomingPtr
	ikArenaAlloc
	ikRaiiAlloc
	ikRaiiMove
	ikMaybeFreedResult
	ikOwnsOut
	ikMayThrow
	ikNoReturn
	ikMayLongjmp
	ikSetjmp
	ikUniqueCheck
	ikUniqueEscape
	ikRefDerive
	ikRefDistinct
	ikRefReturn
	ikRefUse
	ikRefInvalidate
	ikRefNotPreserved
	ikCount
	ikJmpLocalRead
	ikJmpLocalWrite
	ikLongjmpUnmodeled
	ikSetNull
	ikRebind
	ikLinkRead
	ikListDrain
	ikReArm
	ikUnsupportedConstruct
	ikNonVirtualDelete
	ikThrow
	ikMustUse
	ikEscape
	ikFieldAlloc
	ikFieldStore
	ikFieldBaseEscape
	ikEscapeCallFrees
	ikEscapeCall
	ikIndex
	ikValidate
	ikTaint
	ikScalarStep
	ikArgRelCheck
	ikArgLowCheck
	ikLowBound
	ikValueCopy
	ikMaintainsCheck
	ikInvariantWrite
	ikEstablishCheck
	ikLowInvariantCheck
	ikLockAcquire
	ikLockRelease
	ikOwnedReturn
	ikInitWrite
	ikVariantAccess
	ikInitRead
	ikGuardedAccess
	ikRequiredLockCall
	ikIndirectCall
	ikFnAssign
	ikGuardedEscape
	ikSharedUndeclared
	ikConfinedUse
	ikConfinedShared
	ikUnsharedCall
	ikThreadStart
	ikThreadJoin
	ikLentUse
	ikLentRound
	ikPtrLoad
	ikPtrUse
	ikPtrTaken
	ikLockUnknown
	ikLockCall
	ikSetOnceAccess
	ikLockRebind
	ikUnsharedStart
	ikUnsharedEnd
)

type stmtKind uint8

const (
	stInstr stmtKind = iota
	stIf
	stLoop
	stSwitch
	stLabel
	stTry
)

const (
	offsetUnknown = 1<<63 - 1 // an offset that cannot be evaluated
	noCaseValue   = -1 << 63  // a case that proves no single value
	rcSlotMark    = "\x03"    // starts the key of a stored pointer
	rcTokSep      = "\x1f"
	rcPathSep     = "\x1e"
)

// The events of a reference count, in the member off of an ikCount.
const (
	rcBind = iota + 1
	rcAcquire
	rcRelease
	rcUse
	rcStore
	rcCall
	rcStep
	rcSet
	rcDealloc
	rcUnmodeled
	rcKill
	rcUnproven
	rcFreshBase
	rcMovedOut
	rcHolderFreed
)

type named struct{ key, disp string }

// stmt is a statement in the lowered form. The operands of an instruction are in a to off3, as
// lower.go lays them out for each operation. A stmt is not changed once it is built.
type stmt struct {
	line int
	kind stmtKind

	ik                     instrKind
	a, aKey, b, bKey, cKey string
	off, off2, off3        int

	thenBody, elseBody            []*stmt
	landingId                     int
	landingThen                   bool
	condKey, condDisp             string
	condThenNonNull               bool
	nonNullThen, nonNullElse      []named
	tagFacts                      []ir.TagFact
	condBounds                    []ir.BoundFact
	predKey                       string
	predThenNonZero               bool
	condLockKey, condLockDisp     string
	condLockOnThen                bool
	condPtrL, condPtrR, condPtrOp string

	tryBody      []*stmt
	handlers     [][]*stmt
	handlerTypes []string

	loopBody   []*stmt // the body, then from headerAt on the statements a continue runs
	doWhile    bool
	contExits  bool
	headerAt   int
	tailAt     int
	noBackEdge bool
	whileNull  []named

	cases                                [][]*stmt
	hasDefault                           bool
	switchKey, switchDisp, switchPredKey string
	caseValues                           []int
	switchLandingId                      int
	caseFirst, caseLanding               []bool
	firstNoMatch, landingNoMatch         bool

	labelName string
}

// function is a function in the lowered form. The embedded facts are those of the description.
type function struct {
	ir.FunctionFacts
	name, file  string
	line        int
	ownsReturn  bool
	freesParams []named
	calls       []ir.CallEdge
	body        []*stmt
	countBody   []*stmt
}

// program is a description in the lowered form.
type program struct {
	ir.FileFacts
	file      string // the one a function without a file of its own is in
	source    string // the same for a description; empty for a program read from C or C++ source
	described bool   // by a front end outside koichiro, whose reader wrote no C annotations
	resources map[string]ir.Resource
	imports   []importDecl
	funcs     []*function
	reached   []*function
	headers   []*program

	allCovered, marker bool // marker: something in the file adopts koichiro
	coveredFuncs       set[string]
	all                map[axis]bool        // the checks that run on every function
	some               map[axis]set[string] // ... and on those named
}

type importDecl struct {
	name       string
	line       int
	params     []ir.ImportParam
	ownsReturn bool
}

type axis uint8

const (
	axOwnership axis = iota
	axBounds
	axLocks
	axInit
	axUnions
	axRefs
	numAxes
)

type set[T comparable] map[T]bool

func setOf[T comparable](items ...T) set[T] {
	s := make(set[T], len(items))
	for _, x := range items {
		s[x] = true
	}
	return s
}

// Severity is how much a finding weighs.
type Severity uint8

const (
	Error Severity = iota
	Warning
	Advisory
)

// Finding is one thing a check has to say.
type Finding struct {
	Line     int
	File     string // empty: that of the description
	Code     string
	Message  string
	Severity Severity
}

func keyA(s *stmt) string {
	if s.aKey != "" {
		return s.aKey
	}
	return s.a
}

func keyB(s *stmt) string {
	if s.bKey != "" {
		return s.bKey
	}
	return s.b
}

// sortedKeys gives the keys of a map in an order that is always the same.
func sortedKeys[K cmp.Ordered, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }
