package cfront

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/clang"
)

// Shared foundation for the libclang front-end: the parse-time context `Ctx`,
// the allocator vocabulary, and the small cursor / comment helpers used across
// the front-end modules (annotations / lowering / contracts). Keeping `Ctx` and
// these utilities here lets the front-end be split by responsibility without
// circular imports.

// one function declaration with its ordered parameters. `hasBody` = false for a bare
// prototype; `qual` = `Class::method` for a member function ("" otherwise) — the key its
// contracts are stored under.
type landingSite struct {
	// A setjmp a longjmp can return to: the whole condition of an `if` or a `switch`, at any
	// depth of the function body (not inside a `try`).
	id int
	// its number in the translation unit (the IR's landing id)
	stmtOff int
	// offset of the `if` / `switch` statement
	callOff int
	// offset of the setjmp call
	line int
	// line of the setjmp call
	buf string
	// its jmp_buf as written, whitespace dropped
	thenLands bool
	// `if`: the THEN branch is where a longjmp returns
	regionEnd int
	// every path to an offset in [callOff, regionEnd) runs this setjmp
	// first: the rest of its block, up to the next `case` label of a
	// switch body or a label a `goto` from outside can reach
	loops []tFirstLastLine
}

// the loops around it (a `goto` back edge
// included): code before it in one of them may run after it
type landingRec struct {
	// A lowered landing site, waiting for its landing part to be lowered again after the whole
	// body: that part runs after code later in the source, whose allocations it releases.
	site *stmt
	// the stIf / stSwitch
	siteIdx int
	// index into `landingSites`
	live []tNameTypDispLine
	// C++ objects in scope at the setjmp
	parts []tStmtsCaseIdxDual
}

// the code a longjmp returns into: the landing branch of an `if`
// (`caseIdx` -1), or each case group of a `switch` a non-zero value
// can enter (`dual`: the first return can enter it too), followed
// by the groups it falls through into
type fnCtx struct {
	declared
	// Module-local state during a single parse (all fields public so the responsibility-split
	// modules can populate them). What the annotations declare is in `Declared`.
	tu     clang.CXTranslationUnit
	shared sharedContracts
	// what other files of the run declare about functions this
	// one only sees a prototype of
	exceptionsOn bool
	// C++ with exceptions enabled (not C, not `-fno-exceptions`):
	// a call without a nothrow guarantee is an unwinding exit
	nothrowFuncs set[string]
	// callees vouched `@nothrow` (by name). `noexcept` itself is
	// read from the declaration — no annotation needed for it
	isCpp bool
	// the translation unit is C++ (destructors exist)
	longjmpFuncs set[string]
	// functions declared `@longjmps` (by name): a call to one is
	// a possible non-local jump out of the caller
	curFnLongjmps bool
	// the function being lowered is itself declared `@longjmps`
	longjmpTargets map[string]string
	// function -> the jmp_buf it jumps to, as declared
	// (`@longjmps_to(e)` / `longjmps: e`); `$N` and parameter
	// names stand for the call's arguments
	curFnTarget string
	// the jmp_buf the function being lowered declares it jumps
	// to, in its own parameter names ("" = none declared)
	landingSites []landingSite
	// the landing sites of the function being lowered
	landingRecs []landingRec
	// ... and their lowered statements, whose landing branches
	// are lowered again once the whole body has been
	jmpLocals set[string]
	// the non-volatile automatic locals and parameters of that function
	landingCount int
	// landing sites numbered so far in this translation unit
	initListOf map[int]string
	// offset of a `{…}` -> the local struct it initialises
	resultOwns bool
	// the function being lowered returns a value that refers into
	// nothing outside itself
	programEnds set[int]
	// offsets of the calls and loops behind a `@goto_noreturn`
	// label of the current function that end the program there
	noreturnBroken map[int]tLineWhy
	// offset of a `@goto_noreturn`
	// label whose code does not -> where control gets away
	longjmpEmitted set[int]
	// offsets of the calls already lowered as ikMayLongjmp
	liveLocals []tNameTypDispLine
	// C++: the automatic objects of class
	// type in scope at this point of the function (their
	// destructors are what a longjmp would skip)
	pendingLocal []tNameTypDispLine
	// declared by the statement being
	// lowered: in scope only once its initializer has run
	ownsOut map[string][]tIdxAccessor
	// funcname -> its `@owns(p)` /
	// `@owns(*p)` out-parameters (index, "" = the param itself
	// (a reference), "*" = its pointee)
	ownsOutParams map[string]string
	// the CURRENT function's out-params: param key -> accessor
	pointeeAlias map[string]string
	// a pointer variable's key -> the SLOT key its `*` denotes, when that slot carries an
	// ownership contract seeded on another name. `void *v` cast into `char **p` still derefs
	// to the same object, so `@frees(*v)` has to reach the `free(*p)` the body actually writes.
	addrOf map[string]tKeyDisp
	// the address each pointer was first given that way, and the pointers given more than one
	addrFirst  map[string]string
	addrVaries set[string]
	// a value is being bound, whose calls are lowered: the result of an `@owns` function is taken over
	takesResults bool
	// the parts of the statement being lowered whose effects are written already
	ran set[span]
	// pointer local -> the LOCAL it currently points
	// at (`char **dataPtr = &data;`): `*dataPtr = x` assigns `data`,
	// `y = *dataPtr` copies it. Dropped on any other assignment.
	throwEmitted bool
	// lowerCallCore already emitted this call's ikMayThrow (an
	// `@owns(p)` out-param: the exit precedes the new obligation)
	linkFields set[string]
	// every field name some resource / type declares as `link:`
	varTypes map[string]string
	// local / parameter key -> the RECORD NAME its pointer
	// type points at ("Cluster" for `Cluster *c`), so an
	// allocation can be recognised as a collection node
	varKeys map[string]string
	// local / parameter display name -> its identity key, so a
	// by-NAME annotation (`@drains(head)`) reaches the handle
	// --- generic annotation-contract stores (plugin registry, annotations/) ----
	// Raw sites are appended by the generic collector; the resolver (frontend_c)
	// binds each site to its function, populating the resolved stores below. No
	// per-annotation field/case: adding a contract is a one-line registration.
	argContracts map[string][]tIdxInstrAccessor
	// funcname -> callsite arg effect per arg index (@frees->ikFree, @moves->ikMove). `accessor` names WHAT the callee acts on relative to the arg: "" = the arg itself (`@frees(p)`); "*" = the POINTEE (`@frees(*p)`, so a `&var` arg transfers `var` — cross-file `T**`); a field name = that field (`@frees(p.f)`, so a struct-var arg transfers `arg.f` — cross-file struct source/sink).
	bodyContracts map[string][]tIdxInstrAccessor
	// funcname -> body param seed per param index (@frees->ikObligation, @borrows->ikBorrow).
	// `accessor` is "" for the parameter itself, "*" for its POINTEE (`@frees(*p)`, the
	// `T**` out-parameter sink), or a field / constant element (`@frees(p.f)`, `@frees(p[2])`).
	// An accessor form seeds the SLOT — keyed like any field path, `<param usr>::<accessor>` —
	// so the declared release is verified inside the callee and not merely trusted at the
	// callsite.
	funcFreesGlobal map[string][]tUsrName
	// funcname -> file-scope GLOBALs it frees. `@frees(g)` where `g` is a global (not a parameter): a zero-arg sink that releases a module-global handed to it through that global (the static-global source/sink form). At any call to the fn, the caller frees the global's origin — which `g = data` aliased in the caller's scope.
	returnContracts map[string]returnContract
	// funcname -> return-value contract (@owns / @arena_alloc)
	funcFlags set[string]
	// funcnames carrying a boolean flag (@must_use)
	funcSigs []funcSig
	// every function decl with its ordered params
	dynType map[string]string
	// a base pointer / reference local -> the class it was
	// constructed as (`Base *b = new Derived`, `Base &b =
	// Derived()`): a virtual call through it dispatches to
	// `Derived::method`, whose contract is the one that applies
	newClass map[string]string
	// a pointer local -> USR of the class `new` constructed for it
	// (`Base *b = new Derived` -> Derived), for `delete b`
	baseClasses set[string]
	// USRs of every class some class in the TU derives from
	fieldUnsigned set[string]
	// field-path keys (`<base-USR>::fld`) whose member has an
	// UNSIGNED integer type, collected from every `base->fld`
	// reference. The INVARIANT establish check consults this so a
	// `field = -1` SET can establish `field < toknext` when the
	// size operand `toknext` is an unsigned field (hence >= 0).
	localVars set[string]
	// USRs of automatic-storage locals (stack vars)
	localArrayVars set[string]
	// USRs of local array vars (name decays to a stack pointer)
	localAddrVars set[string]
	// USRs of pointer vars currently holding a pointer into a local
	tracked map[string]bool
	// decl USRs that currently carry an obligation
	fieldBaseVars set[string]
	// USRs of LOCAL vars used as a field-path container (`b` of
	// `b->buf = malloc()`): a whole-struct `return b` of one is a
	// self-evident transfer that discharges its fields (#2b)
	bufSizeSym map[string]tSymKeySymDispOff
	// SPATIAL: buffer key ->
	// the identifier giving its allocation element count, plus a
	// constant OFFSET: the buffer holds `symKey + off` elements
	// (`malloc(n)` -> off 0; a declared `@counted_by(buf: mask + 1)`
	// -> off 1, the power-of-two ring-buffer idiom). A symbolic
	// bound `idx < symKey + b` covers it iff `b <= off` (after the
	// invariant chain). Keyed by a parameter USR or a struct
	// field-path key (`<base-USR>::field`) for a field buffer.
	incomingPtrs set[string]
	// USRs of pointer params with NO ownership contract
	// (ikIncomingPtr). NOT `tracked`: using / passing one
	// stays inert; only RELEASING it emits an ikFree, so a
	// pure reader/forwarder is not memory-relevant. Freeing
	// it is UNCONTRACTED_RELEASE (intake-side default-red).
	returnsFreed set[string]
	// funcnames whose VISIBLE body frees a local it then returns
	// (a dangling result): `x = f()` is a maybe-freed handle
	bodyFreesParam map[string]set[int]
	// funcname -> param indices its VISIBLE body
	// frees (directly by name). Drives the "possible
	// double-free" advisory at uncontracted callsites
	// whose callee visibly frees but has no @frees.
	validAfterMoveTypes set[string]
	// the classes that DEFINE the state a moved-from object
	// is left in (bare names): reading one after a move is
	// reading a defined value, so it is not followed
	foldedStatics map[string]int64
	// file-scope `static` integer vars PROVABLY constant in this
	// TU (initialised, never assigned / incremented / address-taken
	// anywhere in it): USR -> value, folded in conditions
	lambdaBodies map[string][]*stmt
	// a local bound to a LAMBDA -> its lowered body. The
	// body runs where the lambda is CALLED, not where it is
	// defined, so it is stored here and spliced at each `v()`
	lambdaMemOp set[string]
	// those whose body allocates or releases (a lambda used in
	// any other way — passed on, returned — is then refused)
	slotRes map[string]string
	// container element slot key -> the resource its elements
	// hold (so a range-for can re-arm one element per iteration)
	foldedFns map[string]int64
	// `static` functions whose whole body is `return <const>;`:
	// USR -> value, a call to one folds in conditions
	ctorAllocs map[string][]tFieldLineFreedFile
	// class -> raw
	// members a CONSTRUCTOR allocates into (`data = malloc(...)`):
	// an `@raii` class's destructor must release each (else LEAK).
	// `freed`: the constructor itself already released it (then
	// the destructor's release is a DOUBLE_FREE)
	takenBy map[string]string
	// `fn|index|accessor` -> "moves" / "adopts": a body obligation
	// opened by that contract rather than by `@frees`
	outStored set[string]
	// the names of the `@owns(*p)` out-parameters
	outNames map[string]string
	// `@owns` out-parameters the function being lowered stores into
	curOwnsReturn bool
	// the function being lowered is declared `@owns`
	initAddrTaken map[string]string
	// INIT: uninitialised locals whose address was taken,
	// not yet passed a call or a store through a pointer
	ctorAllocSites map[string][]tCtorFound
	// class -> each
	// constructor (USR) and the members it allocates into
	copyGapClasses map[string][]string
	// `@raii` class -> the copy operations it owes
	// but does not have ("copy constructor" / "copy assignment
	// operator"), from scanRaiiCopySafety
	copyGaps map[string][]tClsWhatLine
	// USR of a function -> the
	// places in it that COPY such a class. See `Func.copyGaps`.
	selfAssignClasses set[string]
	// the classes those operators belong to, so an explicit
	// `x = x` at a call site can be recognised as reaching one
	selfAssign map[string]string
	// USR of an `operator=` that releases a member and then
	// reads the source, with no `this`-vs-source guard -> its
	// class. `x = x` reads freed memory. See scanSelfAssignSafety.
	moveCandidates set[string]
	// decl USRs of the class-type VALUES (`std::string`, a
	// container, a class of the program) that some `std::move`
	// in their function names: each is followed as a movable
	// value, so reading it after the move and before it is given
	// a value again is USE_AFTER_MOVE. A value nothing moves is
	// not followed
	raiiTypes set[string]
	// the bound `@raii` owner class names (bare, no template
	// args / namespace): a local of one of these types is an
	// ikRaiiAlloc origin — movable, never a leak
	lambdaSpans []tFirstLast
	// where the lambdas this function runs are written
	fillingContainer bool
	// lowering what a standard container is given to keep
	rawHandedOut set[string]
	// owners whose raw pointer (`p.get()`) this function handed on
	raiiVars map[string]string
	// decl USR -> owner class name for every RAII-owner
	// variable lowered so far: a reassignment `y = std::move(x)`
	// (an `operator=` call) re-owns y afresh and moves x out
	structOwnerFields map[string][]tNameCls
	// struct / class name -> its
	// owner-typed fields (an `@raii` class or unique_ptr): a local /
	// parameter of that struct carries one RAII origin per field
	structOwnerVars map[string][]tKeyDisp
	// struct variable USR -> the field-
	// path keys of its owner fields, so `std::move(h)` moves them all
	// (definite-assignment axis; resolved like spatialSites).
	variants map[string][]tMemberExprTagExprValue
	// funcname -> the
	// RAW operand exprs of each `@variant`, resolved to keys in
	// fnVisitor against the defining function's params (cross-file).
	curVariants map[string]tDispTagKeyTagDispValue
	// member key ->
	// (disp, the discriminant field + the value it must equal) for
	// the function being lowered. scanVariantAccess consults it.
	stableScalars set[string]
	// CORRELATED BRANCHES: integer / enum locals and parameters this function never assigns
	// after their declaration and never takes the address of. Their value cannot change between
	// two tests of them, so a branch that learns one is a fact the whole rest of the path keeps —
	// which is what makes `if (want) p = malloc(…); … if (want) free(p);` decidable, and the
	// second of two `switch (type)` in a row analysable against the first.
	uninitLocals set[string]
	// USRs of local scalar/pointer vars DECLARED without an
	// initializer in the function being lowered — the reads of
	// these are instrumented (ikInitRead) for the init pass.
	setOnceMember set[string]
	// ... the USRs of the members so declared
	unshared map[string][]string
	// ... function name -> the variable names
	curUnshared set[string]
	// ... the keys of this function's own
	threadGiven set[string]
	// the variables of this function some thread is given
	threadVar string
	// the `std::thread` variable being initialised
	loopHeads []tIndexTextId
	// the enclosing loops that count through a range
	confined set[string]
	// ... the USRs so declared
	sections []tFileFirstLastName
	// ... paired
	confinedBad map[string]string
	// `@confined` variable -> why more than one thread uses it
	sectionData map[string][]tLockKey
	// field or variable USR -> the locks
	// of the sections it is used in (`key` "" = not a global)
	curLockNames map[string]string
	// name -> key of what a lock operand can name here
	addressKept set[string]
	// pointers and integers of this function whose address is kept
	// in another variable: they can change at any later point
	threadScope bool
	// the function being lowered is under `@threadsafe`
	globalVars map[string]string
	// file-scope variable name -> USR
	lockRecords map[string]string
	// record USR -> the name of the lock it holds ("" = none)
	lambdaOwn set[string]
	// the structs declared in a lambda that never leave it
	lockSeen set[string]
	asmSeen  set[string] // the assembly statements of this function that were lowered
	body     clang.CXCursor
	// of the function being lowered
	macros map[string][]string
	// the texts of the macros, once assembly has asked for one
	symbols map[string]clang.CXCursor
	// likewise the functions and variables by the names of their symbols
	labels map[string]*asmLabel
	// by USR: the declarations an asm label makes something else
	outside []unsupported
	// the assembly outside of functions
	vouchedElsewhere map[string]set[int]
	// the lines of other files with `@unsafe`
	path string
	args []string
	// what the translation unit was read from
	// the field accesses the lock check has been given, so that
	// one the lowering never reached is reported, not dropped
	deadRanges []tFirstLast
	// source ranges dropped as unreachable (`if (0)`)
	guardedMember map[string]string
	// field-decl USR -> the sibling lock field's NAME, from a
	// single-arg `@guarded_by(lock)`. scanGuardedAccess looks up the
	// accessed field's decl USR here and synthesises `base->lock`.
	varClass map[string]string
	// lock var DECL USR -> its `@lock_class` name. lockKeyOf keys a
	// classed global by the class (CHECKED: the mapping is derived
	// from the decl, not trusted). Cross-file identity by class name.
	lockClasses set[string]
	// the set of declared `@lock_class` names — a contract operand
	// (`@acquires(X)` / `@lock_order(X < Y)`) that names one keys by it.
	fnptrBroken map[string]tLineWhat
	// fnptr DECL USR -> the first store into it that its `@calls` set
	// does not allow (or that koichiro cannot check): calls through it
	// do not rely on the set
	fnptrStores []tFileOffsetLineHow
	// every such store, reported in the function it is written in
	fnptrNames map[string]string
	// fnptr DECL USR -> its name, for messages
	fnptrTargets map[string]set[string]
	// fnptr DECL USR -> its declared target function
	// names. An indirect call resolves through it (an empty/absent
	// set while holding a lock = UNDECLARED_INDIRECT_CALL); an
	// assignment of a function outside it = UNDECLARED_FN_TARGET
	// (the annotation-vs-implementation check). CHECKED, not trusted.
	fieldClass map[string]string
	// lock FIELD DECL USR -> its `@lock_class` name (v3 stage 3).
	// Unlike a global (keyed BY class so all instances collide), a field
	// lock keys by INSTANCE (`<base-USR>::lock`) and merely CARRIES the
	// class — so two distinct instances of the same class (`a->lock`,
	// `b->lock`) are recognised as the same-class pair that needs a
	// canonical acquire order (address ordering), not silently undecidable.
	lockAliasClass map[string]string
	// local-pointer USR -> the lock CLASS it is a VERIFIED alias
	// of (v3 stage 2). A pointer JOINS a class only by being assigned
	// `&<classed-lock>` (unambiguously: every write is the same class
	// and its address never escapes), so acquire/release through it
	// keys by the class — cross-function order works through pointers,
	// not just direct globals. CHECKED, not trusted (single-class def);
	// an ambiguous pointer keeps USR keying (the existing residual).
	guardedBy map[string][]tFieldExprLockExpr
	// funcname -> the RAW operand
	// exprs of `@guarded_by(field: lock)`, resolved to keys in
	// fnVisitor against the DEFINING function's params (cross-file).
	curGuarded map[string]tDispLockKeyLockDisp
	// guarded field key ->
	// (disp, the lock that must be held) for the function being
	// lowered. scanGuardedAccess consults it at each field access.
	acquiresExprs map[string][]string
	// funcname -> RAW `@acquires` lock exprs (in a
	// @threadsafe scope), resolved to keys in fnVisitor (cross-file).
	releasesExprs map[string][]string
	// funcname -> RAW `@releases` lock exprs (in a
	// @threadsafe scope), resolved to keys in fnVisitor (cross-file).
	requiresLockByCallee map[string][]string
	// callee name -> the required lock DISPLAY
	// names (matched against the caller's held-set by display, exact
	// for global / file-scope locks). lowerCall emits a sink per call.
	countedBy map[string][]tBufExprSizeExprOff
	// funcname ->
	// the RAW operand exprs (`v->data`, `v->cap`) of `@counted_by`,
	// resolved to keys in fnVisitor against the DEFINING function's
	// params — so a contract declared on a header prototype binds to
	// the implementation in another TU (cross-file). off = `+ k` size.
	uniqueParams map[string][]string
	// function -> the pointer parameters it declares
	// exclusive: no other argument of a call may reach the
	// same object, and the body may not keep the pointer
	uqAddrCount map[string]int
	// the function being lowered: variable -> how often its
	// address is taken (`&x`, or an array used as a pointer)
	uqAssigned set[string]
	// ... the variables it assigns or steps
	uqLocals set[string]
	// ... its automatic locals
	uqParams set[string]
	// ... its parameters
	uqLoops []tFirstLast
	// ... the source ranges of its loops
	curUnique set[string]
	// ... and the parameters it declares `@unique` itself
	uqHasGoto bool
	// ... and whether it has a `goto` (a possible loop)
	invalidatesParams map[string][]string
	// function -> what it may reallocate or release
	// the storage of: parameter names, `$N`, `this`, globals
	preservesParams map[string][]string
	// function -> what it declares it leaves in place
	returnsInto map[string][]string
	// function -> the parameters whose storage its result
	// points into (parameter names or `$N`); present and
	// empty when it declares that it points into none
	refAggFields map[string][]tKeySteps
	// in the function being lowered: a local struct or array ->
	// the members of it that hold a reference into managed
	// storage, each followed under a key of its own
	refLambdas map[string]clang.CXCursor
	// ... a local bound to a lambda -> the lambda
	distinctSets map[string][][]string
	// function -> each `@distinct(...)` on it: the
	// parameters (names) and globals it declares to be
	// different objects for the length of a call
	globalUsrs map[string]string
	// file-scope variable name -> USR, for those declarations
	curDistinct [][]string
	// the `@distinct` sets of the function being lowered, each
	// member a parameter's key or a global's name
	refExclusive set[string]
	// in the function being lowered: its `@unique` parameters
	refReferences set[string]
	// ... its parameters and locals of reference type
	refDeclared bool
	// ... whether it declares what it may reallocate or release
	refMayInvalidate []string
	// ... and the parameters and globals that declaration names
	refParamOf map[string]string
	// in the function being lowered: a parameter, or a local
	// that refers into what one holds -> that parameter's name
	refReturnsDeclared bool
	// ... whether it declares `@returns_into`
	refReturns []string
	// ... and the parameters it names
	refActive bool
	// the function being lowered emits reference events
	refTargets set[string]
	// ... its locals that can hold a pointer, reference or
	// iterator into storage something else manages
	refPromised map[string]string
	// ... the variables through which it reaches what it
	// declares `@preserves` -> the declared name
	refPromisedGlobals set[string]
	// ... and the globals it declares `@preserves`
	refRangeBodies map[int]tSynthDispVarKeyVarDisp
	// ... its range-`for` loops, by the start of the body: the
	// key standing for the loop's own iterators, and the loop
	// variable when it refers into the range
	curKept map[string]tParamBorrow
	// Those of them that an asm statement put there.
	asmKept map[string]tParamBorrow
	// the variables of the function being lowered that hold a
	// pointer it may not keep — an `@unique` or `@borrows`
	// parameter (`borrow` unless declared `@unique`) or a local
	// copy of one — and the parameter each derives from
	invariants map[string][]tLhsExprRelRhsExpr
	// funcname -> the RAW
	// operand exprs + relation (`<`/`<=`) of each UPPER `@invariant`,
	// resolved to keys in fnVisitor against the DEFINING function's
	// params (so a header-declared invariant binds to the impl).
	lowInvariants map[string][]tFieldExprLowConst
	// INVARIANT (C2): funcname -> LOWER invariants as the RAW field
	// expr + constant (`@invariant(field >= c)` / `> c`). Resolved in
	// fnVisitor (cross-file). A field may appear in both upper + lower.
	curProtectedLow map[string]tDispLowConst
	// protected field key -> (disp, the declared constant lower
	// bound) for the function being lowered. The write-barrier and
	// the lower @maintains preservation check (ikLowInvariantCheck)
	// use this, in parallel with `curProtected` (upper).
	curProtected map[string]tDispSizeKeySizeDispRel
	// protected field key -> (disp, the size operand it
	// is bounded by, the relation `<`/`<=`, and whether that
	// size operand has an unsigned type) for the function being
	// lowered. The write-barrier and the @maintains / @establish
	// preservation checks use this. `sizeUnsigned` lets a
	// `field = 0` SET establish `field <= size` (`0 <= size`).
	rcKeep set[string]
	// REFERENCE COUNTING, the function being lowered: its pointers
	// to a counted type that the ownership view still describes
	// (the object a constructor allocates, the parameter a
	// release function frees). Every other one is a share.
	rcStrip set[string]
	// ... and those it does not
	rcZeroIfs []tLineThenNonZero
	// ... a release function's zero tests
	wanted []clang.CXCursor
	// the functions those edges lead to
	callEdges []callEdge
}

// ownership-relevant call edges of the function
// currently being lowered (reset per function in
// fnVisitor, then attached to its Func.calls)
var lockAcquirers = []string{"pthread_mutex_lock", "pthread_spin_lock", "pthread_rwlock_wrlock", "pthread_rwlock_rdlock", "mtx_lock"}

// CONCURRENCY: callee names that ACQUIRE the lock named by their first argument (`&m`).
// A recognised acquire makes the lock held on the path. (trylock is conditional — not here.)
var lockReleasers = []string{"pthread_mutex_unlock", "pthread_spin_unlock", "pthread_rwlock_unlock", "mtx_unlock"}

// CONCURRENCY: callee names that RELEASE the lock named by their first argument.
var lockTryAcquirers = []string{"pthread_mutex_trylock", "pthread_spin_trylock", "pthread_rwlock_trywrlock", "pthread_rwlock_tryrdlock", "mtx_trylock"}

// CONCURRENCY: callee names that CONDITIONALLY acquire the lock named by their first argument —
// they return 0 (success: lock HELD) or nonzero (failure: NOT held). The lock is therefore held
// only on the success branch, recognised via the enclosing `if` condition (parseTrylockCond),
// never as an unconditional ikLockAcquire. Re-trylocking a held lock does NOT deadlock (it
// returns EBUSY), so trylock is deliberately not a DOUBLE_LOCK site.
func collectChildren(parent clang.CXCursor) []clang.CXCursor {
	// Immediate children, in source order (visitor returns continue, no recurse).
	var kids []clang.CXCursor
	v := func(c clang.CXCursor, p clang.CXCursor, client any) clang.CXChildVisitResult {

		*client.(*[]clang.CXCursor) = append(*client.(*[]clang.CXCursor), c)
		return clang.CvrContinue
	}
	visitChildren(parent, v, &kids)
	// a call of a checked builtin: without the arguments the function itself does not have
	added := clang.FortifiedCall(parent)
	if len(added) > 0 {
		for i := len(added) - 1; i >= 0; i-- {
			if added[i]+1 < len(kids) {
				kids = slices.Delete(kids, added[i]+1, added[i]+1+1)
			}
		}
	}
	return kids
}

// Peel transparent wrappers (UnexposedExpr / ParenExpr) and C-style casts to
// the real node. A cast like `(char *)malloc(...)` / `free((void*)p)` is
// transparent to pointer identity here, so we track its operand — the last
// child (after an optional TypeRef for a non-builtin target type). Without this
// the ubiquitous `(T *)malloc(...)` idiom hides the allocation from the engine.
func unwrap(c clang.CXCursor) (result clang.CXCursor) {
	result = c
	for {
		k := clang.Clang_getCursorKind(result)
		if k == clang.CkUnexposedExpr || k == clang.CkParenExpr {
			kids := collectChildren(result)
			if len(kids) == 1 {
				result = kids[0]
			} else {
				break
			}
		} else if k == clang.CkCStyleCastExpr {
			kids := collectChildren(result)
			if len(kids) >= 1 {
				result = kids[len(kids)-1]
			} else {
				break
			}
		} else {
			break
		}
	}
	return result
}
