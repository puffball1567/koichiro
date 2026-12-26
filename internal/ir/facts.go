package ir

import "math"

// Named is an id with the name messages show for it.
type Named struct {
	Key  ID
	Disp string
}

// IfFacts is what the condition of an If establishes for the checks beside ownership.
type IfFacts struct {
	LandingID      int  // > 0: the condition is this landing site
	LandingThen    bool // the then branch is the one a jump lands in
	TagFacts       []TagFact
	CondBounds     []BoundFact
	CondLockKey    ID // the lock the condition tries to take
	CondLockDisp   string
	CondLockOnThen bool
	CondPtrL       ID // two pointers the condition compares, with CondPtrOp
	CondPtrR       ID
	CondPtrOp      string
}

// TagFact says that a tag has a value on one branch.
type TagFact struct {
	Key    ID
	Value  int64
	OnThen bool
}

// BoundFact is a bound of Key on one branch.
type BoundFact struct {
	Key              ID
	OnThen           bool
	IsLower          bool
	IsNeq            bool
	IsConst          bool // the limit is ConstLimit, not SymKey + SymOff
	ConstLimit       int64
	SymKey           ID
	SymDisp          string
	SymOff           int64
	WrapVar          bool // the arithmetic of the condition can wrap around
	WrapGuardOff     int64
	WrapVarStrict    bool
	WrapLimNeed      int64
	NeedsLtCompanion bool
}

// NoCaseValue is the entry of CaseValues for a case that proves no single value.
const NoCaseValue = math.MinInt64

// SwitchFacts is what is known about a Switch. CaseValues, CaseFirst and CaseLanding have an entry
// for each case, or are not given.
type SwitchFacts struct {
	SwitchKey       ID
	SwitchDisp      string
	SwitchPredKey   ID
	CaseValues      []int64
	SwitchLandingID int
	CaseFirst       []bool
	CaseLanding     []bool
	FirstNoMatch    bool
	LandingNoMatch  bool
}

// FunctionFacts is what is declared about a function.
type FunctionFacts struct {
	Symbol         string // identifies it where a name does not
	MustUse        bool
	Nothrow        bool
	IsStatic       bool
	ParamContracts []ParamContract
	Invariants     []Invariant
	LowInvariants  []LowInvariant
	CopyGaps       []CopyGap
	CountRole      int // 1: retains a counted type, 2: releases it, 3: destroys it
	CountSubject   Named
	CountParams    []CountParam
	CountScoped    []string
	CountEnded     [][]string
	CountEnd       int               // the line the body ends at
	CountTypes     map[string]string // the counted type each pointer points to, by its id
	SelfAssignCls  string
	AcquiresLocks  []Named
	ReleasesLocks  []Named
	CallsUnshared  bool
	UnsharedKeys   []Named
	RequiresLocks  []Named
}

// ParamContract is the contract of a parameter by position.
type ParamContract struct {
	Index    int
	Contract string
}

// Invariant bounds a field: FieldKey < SizeKey + SymOff.
type Invariant struct {
	FieldKey ID
	SizeKey  ID
	SizeDisp string
	SymOff   int64
}

// LowInvariant bounds a field from below: FieldKey >= LowConst.
type LowInvariant struct {
	FieldKey ID
	LowConst int64
}

// CopyGap is a copy of an object whose class has no copy operation of its own.
type CopyGap struct {
	Cls  string
	What string
	Line int
}

// CountParam is a parameter that points to a counted type.
type CountParam struct {
	Key   ID
	Disp  string
	Takes bool // it takes over a share
}

// FileFacts is what is declared for the whole file.
type FileFacts struct {
	NoreturnLabels   []string
	FinallyLabels    []string
	LocalPtrVars     []ID
	Quarantined      []int // the lines whose findings are silenced
	Counted          map[string]CountedType
	DeepFrees        []string // releases that release what the fields hold as well
	EscapesLines     []int
	ReallocLines     []int
	DeclaredMoves    []int
	Advisories       []Advisory
	Unsupported      []UnsupportedAt
	ContractPackages []ContractPackage
	Contracts        []DeclaredContract
	CoveredBlocks    []Block
	LockOrder        []LockOrder
	LockSections     []LockSection
}

// CountedType is a type whose objects are shared by counting references.
type CountedType struct {
	TypeName string
	Count    string
	Retain   string
	Release  string
	Destroy  string
	Line     int
}

// Advisory is a remark that is no finding.
type Advisory struct {
	Line int
	Code string
	Msg  string
}

// UnsupportedAt is something outside of functions that a front end cannot describe.
type UnsupportedAt struct {
	Line    int
	File    string // empty: that of the description
	What    string
	Vouched bool // the source declares it to be harmless; for a line of File, where File is given
}

// ContractPackage says which library and which build contracts were written for.
type ContractPackage struct {
	Name       string
	Version    string
	File       string
	Line       int
	Requires   []Requirement
	Mismatched []string
	Unverified []string
}

// Requirement is a definition a ContractPackage needs.
type Requirement struct {
	Name  string
	Value string
}

// DeclaredContract is one contract of a function, as declared.
type DeclaredContract struct {
	Fn         string
	Effect     string
	Param      string
	Positions  []int
	Symbol     string
	At         string
	External   bool
	File       string
	Line       int
	HasBody    bool
	ViaOverlay bool
}

// Block is a range of lines under koichiro's discipline.
type Block struct {
	File  string
	First int
	Last  int
}

// LockOrder says that one lock is taken before another.
type LockOrder struct {
	Before string
	After  string
}

// LockSection declares which lock guards which data.
type LockSection struct {
	Name string
	Lock string
	Data string
	Disp string
	File string
	Line int
}
