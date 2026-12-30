package publish

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/puffball1567/koichiro/internal/koir"
)

// class says what becomes of a member. Every member that can hold a text or a number has one, so that
// a member the format gains is refused until somebody has decided about it.
type class string

const (
	number   class = "number"   // stays: a line, a position, or a number a check compares
	word     class = "word"     // stays: a word of the format, one of those in vocabulary
	function class = "function" // the name of a function: stays where it is public
	resource class = "resource" // the name of a resource: stays where a public header declares it
	name     class = "name"     // any other name, or an expression as messages show it: a symbol
	shared   class = "shared"   // a name that is compared with those of other descriptions
	key      class = "key"      // the identity of a variable: a symbol for each part
	place    class = "place"    // a key that is compared with those of other descriptions
	variable class = "variable" // a name and a key
	identity class = "identity" // the identity of a function, variable or member in all files
	file     class = "file"     // a path: a symbol
	text     class = "text"     // words for a reader: a symbol, but for what koichiro itself says
	steps    class = "steps"    // a way through storage: a symbol for each name in it
	site     class = "site"     // a position in the text of the source: a serial number
	drop     class = "drop"     // is left out
	absent   class = "absent"   // the C front end does not write it
	parent   class = "parent"   // the object it is in decides
)

// setOf marks a list whose order says nothing. It is sorted again, because the front end sorts by the
// original names.
const setOf = "set:"

const table = `
Description: Language=drop File=file Comments=absent Imports=absent
Comment: Line=absent Text=absent
Selection: Names=set:function
Resource: Name=resource Free=function Alloc=function Line=number Owner=name Size=name Link=name Realloc=function NullingFree=function
Import: Name=absent Line=absent Parameters=absent
ImportParam: Index=absent
Function: Name=function Line=number File=file Parameters=absent
Param: Var=variable Index=number
CallEdge: Callee=function Symbol=identity Line=number
Handler: Catches=name
NullTest: Var=variable
NonNullOn: Then=variable Else=variable
SameValue: Var=variable
SkippedObject: Name=name Type=name Line=number
Landing: ID=number Line=number
Storage: Root=key Steps=steps Name=name Storage=parent Callee=function

Alloc: Var=variable Resource=resource Link=name
Copy: Dst=variable Src=variable
Use: Var=variable
Deref: Var=variable
Free: Var=variable By=function
Move: Var=variable
Return: Var=variable
Pass: Var=variable Argument=number Callee=function Parameter=name
Store: Var=variable
Adopt: Var=variable
Interior: Dst=variable Src=variable Offset=number
StackAddress: Var=variable
SetNull: Var=variable
Rebind: Var=variable
ReleaseUnaccounted: Var=variable
Nullable: Var=variable
NonNull: Var=variable
MayThrow: Callee=function
Discarded: Callee=function
Call: Callee=absent Arguments=absent Result=absent
Loop: WhileNull=variable AfterContinue=number
Goto: Label=name
Label: Name=name
Unsupported: What=text
Stmt: Line=number

Obligation: Var=variable
Borrow: Var=variable From=name
Incoming: Var=variable
Realloc: Var=variable Src=variable
FieldAlloc: Field=variable Resource=resource Owner=key
FieldStore: Src=variable Field=variable Owner=key
OwnerLeaves: Var=variable
OwnedReturn: Var=variable Why=text Through=name
Construct: Var=variable Class=name
MoveInto: Src=variable Dst=variable
ArenaAlloc: Var=variable Arena=variable
MaybeFreedResult: Var=variable Callee=function
NextElement: Dst=variable Src=variable Link=name
Drained: Var=variable
ElementAgain: Var=variable
DeleteThroughBase: Var=variable Class=name
Throw: What=name Type=name
NoReturn: Label=name Why=text
DistinctArguments: First=variable Second=variable Declaration=parent
ParameterKept: Var=variable Parameter=name Callee=function CalleeParameter=name
MayJump: Callee=function Targets=name
UnsupportedLanding: Callee=function
UnsupportedJump: Callee=function
LandingRead: Var=variable
LandingWrite: Var=variable
Count: Var=variable Other=variable Value=number Places=key

Index: Value=variable Count=parent Size=number Offset=number CountOffset=number Sign=word
Bounded: Value=variable Below=variable Offset=number
Unbounded: Value=variable
StepValue: Value=variable By=number Sign=word
AtLeast: Value=variable Limit=number
CopyValue: Dst=variable Src=variable
RelationArgument: First=variable Second=variable Declaration=parent FirstOffset=number SecondOffset=number
LimitArgument: Value=variable Callee=function Parameter=name Limit=number Offset=number Kind=word
Maintains: Field=variable Limit=variable By=number
ProtectedWrite: Field=variable
Establishes: Field=variable Limit=variable Value=key Offset=number
MaintainsLow: Field=variable Value=key Offset=number
Assigned: Var=variable
Read: Var=variable
Variant: Member=variable Tag=variable Value=number

Refer: Var=variable Like=key
Distinct: Names=name
ReferReturned: Var=variable Into=variable Through=function
ReferUsed: Var=variable
Invalidate: What=name Callee=function Root=key Steps=steps Storage=parent
NotPreserved: What=name Parameter=name Callee=function Form=number

Lock: Lock=variable Class=variable
Unlock: Lock=variable Class=variable
LockNotFollowed: What=name Callee=function
PathsMayChange: Callee=function
LockPathAssigned: Var=variable Src=key
GuardedAccess: Field=variable Lock=variable Through=key
GuardedAddress: Field=variable Through=key
LockedCall: Callee=function Lock=variable
IndirectCall: Pointer=parent Acquires=name
UndeclaredTarget: Pointer=name Function=function
UndeclaredShared: What=variable Lock=name Type=key Through=key
SetOnceAccess: Field=variable Through=key
ConfinedUse: What=variable Type=variable Through=key
ConfinedShared: What=variable Type=name Through=key
UnsharedCall: Callee=function Argument=name Var=key
Unshared: Var=variable
MayBeShared: Var=variable Handle=key
ThreadStart: Object=variable Handle=key EachOf=key
ThreadJoin: Handle=key
LentUse: Var=variable EachOf=key
NextRound: Loop=key
PointerLoad: Pointer=variable From=variable Field=key
PointerUse: Pointer=variable
FieldTaken: Field=key

Named: Key=key Disp=name
IfFacts: LandingID=number CondLockKey=key CondLockDisp=name CondPtrL=key CondPtrR=key CondPtrOp=word
TagFact: Key=key Value=number
BoundFact: Key=key ConstLimit=number SymKey=key SymDisp=name SymOff=number WrapGuardOff=number WrapLimNeed=number
SwitchFacts: SwitchKey=key SwitchDisp=name SwitchPredKey=key CaseValues=number SwitchLandingID=number
FunctionFacts: Symbol=identity CountRole=number CountScoped=set:name CountEnded=key CountEnd=number CountTypes=parent SelfAssignCls=name
ParamContract: Index=number Contract=word
Invariant: FieldKey=key SizeKey=key SizeDisp=name SymOff=number
LowInvariant: FieldKey=key LowConst=number
CopyGap: Cls=absent What=absent Line=absent
CountParam: Key=key Disp=name
FileFacts: NoreturnLabels=set:name FinallyLabels=set:name LocalPtrVars=set:key Quarantined=number Counted=parent DeepFrees=set:function EscapesLines=number ReallocLines=number DeclaredMoves=number
CountedType: TypeName=name Count=name Retain=function Release=function Destroy=function Line=number
Advisory: Line=number Code=word Msg=text
UnsupportedAt: Line=number File=file What=text
ContractPackage: Name=name Version=name File=file Line=number Mismatched=name Unverified=name
Requirement: Name=name Value=name
DeclaredContract: Fn=function Effect=word Param=parent Positions=number Symbol=identity At=parent File=file Line=number
Block: File=file First=number Last=number
LockOrder: Before=name After=name
LockSection: Name=shared Lock=place Data=place Disp=name File=file Line=number

Effects: Inputs=drop Arguments=drop Unsupported=text Requirements=drop
Input: Path=drop Sha1=drop
Target: Triple=word PointerWidth=number
ProfileRequest: Symbol=drop Profile=drop
CellStore: Cell=identity Symbol=identity File=file Line=number
EffectFunction: Symbol=identity Name=function File=file First=number Last=number NameLine=number BlockOf=identity AddressTaken=identity
EffectParam: Symbol=identity
EffectCall: Line=number Symbol=identity Name=parent File=file Pointer=identity
FunctionArgument: Position=number Symbol=identity
ConstantArgument: Position=number String=parent Integer=parent Variable=parent
UnsupportedEffect: Line=number Reason=text
PointerStore: Target=identity Symbol=identity
OrderParameter: Symbol=identity Alignment=number Bytes=number
Step: Line=number
StepDeclare: Symbol=identity StorageAlignment=number StorageBytes=number
StepCall: Symbol=identity Site=site
StepMemory: AccessBytes=number AccessAlignment=number
StepMMIO: Address=number Width=number Operation=word Value=number
StepPointerStore: Symbol=identity
StepScalarStore: Symbol=identity
StepUnknown: Reason=text
PointerAddress: Symbol=identity Offsets=number
PointerVariable: Symbol=identity Offsets=number
PointerLast: Offsets=number
PointerNone: Constant=number
ValueVariable: Symbol=identity
`

type member struct{ object, field string }

func (m member) String() string { return m.object + "." + m.field }

var rules = readTable()

func readTable() map[member]class {
	all := map[member]class{}
	for _, line := range strings.Split(table, "\n") {
		object, members, _ := strings.Cut(line, ": ")
		for _, m := range strings.Fields(members) {
			field, is, _ := strings.Cut(m, "=")
			all[member{object, field}] = class(is)
		}
	}
	return all
}

// vocabulary holds what the members of class word can say. Anything else is refused.
var vocabulary = map[member]*regexp.Regexp{
	{"Index", "Sign"}:              words(`u?`),
	{"StepValue", "Sign"}:          words(`u?`),
	{"LimitArgument", "Kind"}:      words(`|u|@const|@opaque`),
	{"IfFacts", "CondPtrOp"}:       words(`|==|!=|<|>|<=|>=`),
	{"ParamContract", "Contract"}:  words(`frees|borrows|moves|adopts`),
	{"DeclaredContract", "Effect"}: words(`@(frees|borrows|moves|adopts|owns|must_use|nothrow|longjmps|invalidates|preserves|returns_into)`),
	{"Advisory", "Code"}: words(`ACQUIRES|RELEASES|REQUIRES_LOCK|GUARDED_BY|LOCK_ORDER|LOCK_ORDER_CONFLICT|` +
		`CONTRACT_UNBOUND|UNKNOWN_CONTRACT_KEY|LLM_REVIEW|VALID_AFTER_MOVE_NOT_ESTABLISHED`),
	{"StepMMIO", "Operation"}: words(`|step|=|(\+|-|\*|/|%|&|\||\^|<<|>>)=`),
	{"Target", "Triple"}:      words(`[A-Za-z0-9_.]+(-[A-Za-z0-9_.]+)*`),
}

// phrases are the texts koichiro itself writes. A letter in angle brackets is a part from the source:
// a function, a name or expression, or a number. A text that is none of them is replaced as a whole.
const phraseTable = `
unmodeled protocol syntax kind <D>
unmodeled expression/statement kind <D>
local declaration attribute may have implicit effects
parameter bounds or attributes require protocol entry modeling
parallel pragmas introduce runtime effects not represented in this call inventory
koichiro does not read assembly outside of functions
assembly outside of functions
inline assembly
expression
construct
asm label: <N>
asm clobber: <N>
asm order: <N>
asm memory: <N>
inline assembly: <N>
the "return" at line <D> leaves the code behind it
the code behind it can run on past its end: no call there is declared never to return ("abort", "exit", a function declared "noreturn")
a string literal, which nobody can release
an object of an arena, which is released with it
nothing (no path of the function stores into it)
it is passed to '<F>', which declares nothing about storing into it
it is the result of '<F>', which declares nothing about it. Declare "@owns" on '<F>' if its caller has to release it
'<N>', an array that is part of static storage or of another object
'<N>', the address of static storage
'<N>', which points into the middle of a block that has to be released from its start
'<N>' outlives the call and still holds it
'<N>' is a part of another object
'<N>' is a parameter about which nothing is declared. "@frees" on it says that the function takes it over
nothing here says where '<N>' comes from. If it is the result of a function, declare that function "@owns"
nothing here says who owns '<N>'
advisory (author note for AI review): <N>
advisory: callers must already hold '<N>' when calling this. Reviewer: verify every call site holds it.
advisory: acquire '<N>' before '<N>'. Reviewer: verify no path acquires them in the reverse order (deadlock risk).
advisory: the annotated data must be accessed only while holding '<N>'. Reviewer: verify no read/write of it happens without that lock held. (Mark the enclosing code "@threadsafe" to have koichiro verify this.)
advisory: this acquires '<N>'. Reviewer: verify it is released on every path (including early returns / errors) and not re-acquired while held. (Mark the function "@threadsafe" to have koichiro verify this.)
advisory: this releases '<N>'. Reviewer: verify the lock was held on entry and is not used after release. (Mark the function "@threadsafe" to verify this.)
"@contract <F>" names '<N>', but '<F>' has no such parameter here — the contract is not applied, so the boundary it was meant to declare stays uncontracted. Check the parameter name against the declaration koichiro sees.
`

type phrase struct {
	is    *regexp.Regexp
	slots string // the letter of each part from the source
}

var phrases = readPhrases()

func readPhrases() (all []phrase) {
	slot := regexp.MustCompile(`<([FND])>`)
	for _, line := range strings.Split(strings.TrimSpace(phraseTable), "\n") {
		var p phrase
		for _, m := range slot.FindAllStringSubmatch(line, -1) {
			p.slots += m[1]
		}
		pattern := regexp.QuoteMeta(strings.ReplaceAll(line, `"`, "`"))
		pattern = strings.NewReplacer("<F>", "(.*)", "<N>", "(.*)", "<D>", `(\d+)`).Replace(pattern)
		p.is = regexp.MustCompile(`(?s)^` + pattern + `$`)
		all = append(all, p)
	}
	return all
}

// phrased gives a text of koichiro with its parts from the source replaced. It reports false for any
// other text.
func phrased(s string, replace func(slot byte, part string) string) (string, bool) {
	for _, p := range phrases {
		at := p.is.FindStringSubmatchIndex(s)
		if at == nil {
			continue
		}
		var out strings.Builder
		end := 0
		for i := range p.slots {
			from, to := at[2*i+2], at[2*i+3]
			out.WriteString(s[end:from])
			if part := s[from:to]; p.slots[i] == 'D' {
				out.WriteString(part)
			} else {
				out.WriteString(replace(p.slots[i], part))
			}
			end = to
		}
		out.WriteString(s[end:])
		return out.String(), true
	}
	return "", false
}

var (
	reserved   = words(`@const|@opaque|@mask|rc:zero`) // what an operand can be instead of a variable
	accessMode = words(`[rwa][+btexmc]{0,4}`)
)

func words(pattern string) *regexp.Regexp { return regexp.MustCompile(`^(?:` + pattern + `)$`) }

// holdsData reports whether a value of the type is a text or a number, or a list or map of them.
func holdsData(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Int, reflect.Int64:
		return true
	case reflect.Slice, reflect.Pointer, reflect.Map:
		return holdsData(t.Elem()) || t.Kind() == reflect.Map
	case reflect.Struct:
		return t == variableType
	}
	return false
}

// unclassified returns the members of the format no rule speaks of, and the rules that speak of none.
func unclassified() (missing, unknown []string) {
	known := map[member]bool{}
	for _, t := range koir.Types() {
		if t == variableType { // the member that holds one has the rule
			continue
		}
		for i := range t.NumField() {
			m := member{t.Name(), t.Field(i).Name}
			known[m] = true
			if holdsData(t.Field(i).Type) && rules[m] == "" {
				missing = append(missing, m.String())
			}
		}
	}
	for m := range rules {
		if !known[m] {
			unknown = append(unknown, m.String())
		}
	}
	return missing, unknown
}

func unruled(m member) error {
	return fmt.Errorf("the format has the member %v, and nothing says whether it may be published", m)
}
