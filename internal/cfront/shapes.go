package cfront

import (
	"maps"
	"slices"

	"github.com/puffball1567/koichiro/internal/clang"
)

type tKeyDisp = struct {
	key  string
	disp string
}

type tKeyValueOnThen = struct {
	key    string
	value  int
	onThen bool
}

type tIndexContract = struct {
	index    int
	contract string
}

type tFieldKeySizeKeySizeDispSymOff = struct {
	fieldKey string
	sizeKey  string
	sizeDisp string
	symOff   int
}

type tFieldKeyLowConst = struct {
	fieldKey string
	lowConst int
}

type tClsWhatLine = struct {
	cls  string
	what string
	line int
}

type tKeyDispTakes = struct {
	key   string
	disp  string
	takes bool
}

type tNameValue = struct {
	name  string
	value string
}

type tPosKindSymbol = struct {
	pos    int
	kind   byte
	symbol string
}

type tPosKindValue = struct {
	pos   int
	kind  byte
	value string
}

type tLineReason = struct {
	line   int
	reason string
}

type tSymbolFn = struct {
	symbol string
	fn     bool
}

type tTargetKindSymbol = struct {
	target string
	kind   byte
	symbol string
}

type tSymbolProfile = struct {
	symbol  string
	profile string
}

type tPathDigest = struct {
	path   string
	digest string
}

type tCellKindSymbolFile = struct {
	cell   string
	kind   byte
	symbol string
	file   string
	line   int
}

type tFileProfileLineAfter = struct {
	file    string
	profile string
	line    int
	after   int
}

type tFileFirstLast = struct {
	file  string
	first int
	last  int
}

type tNameLockDataDisp = struct {
	name string
	lock string
	data string
	disp string
	file string
	line int
}

type tBeforeAfter = struct {
	before string
	after  string
}

type tFileDeclaredDefined = struct {
	file     int
	declared contractDecl
	defined  contractDecl
}

type rawSite = struct {
	file  string
	line  int
	param string
}

type tF0F1 = struct {
	f0 int
	f1 string
}

type tFnKwParam = struct {
	fn    string
	kw    string
	param string
}

type tLineAB = struct {
	line int
	a    string
	b    string
}

type tFileLine = struct {
	file string
	line int
}

type tFileLineSpec = struct {
	file string
	line int
	spec string
}

type tFileLineLockName = struct {
	file     string
	line     int
	lockName string
}

type tFileLineNames = struct {
	file  string
	line  int
	names string
}

type tFileLineNameLock = struct {
	file  string
	line  int
	name  string
	lock  string
	start bool
}

type tFileLineName = struct {
	file string
	line int
	name string
}

type tFileLineExpr = struct {
	file string
	line int
	expr string
}

type tNameKey = struct {
	name string
	key  string
}

type funcSig = struct {
	file     string
	name     string
	line     int
	params   []tNameKey
	hasBody  bool
	qual     string
	isStatic bool
	usr      string
	end      int // the last line
}

type tFirstLastLine = struct {
	first int
	last  int
	line  int
}

type tNameTypDispLine = struct {
	name string
	typ  string
	disp string
	line int
}

type tStmtsCaseIdxDual = struct {
	stmts   []clang.CXCursor
	caseIdx int
	dual    bool
}

type tLineWhy = struct {
	line int
	why  string
}

type tIdxAccessor = struct {
	idx      int
	accessor string
}

type tIdxInstrAccessor = struct {
	idx      int
	instr    instrKind
	accessor string
}

type tUsrName = struct {
	usr  string
	name string
}

type tSymKeySymDispOff = struct {
	symKey  string
	symDisp string
	off     int
}

type tFieldLineFreedFile = struct {
	field string
	line  int
	freed bool
	file  string
}

type tCtorFound = struct {
	ctor  string
	found []tFieldLineFreedFile
}

type tFirstLast = struct {
	first int
	last  int
}

type tNameCls = struct {
	name string
	cls  string
}

type tMemberExprTagExprValue = struct {
	memberExpr string
	tagExpr    string
	value      int
}

type tDispTagKeyTagDispValue = struct {
	disp    string
	tagKey  string
	tagDisp string
	value   int
}

type tIndexTextId = struct {
	index string
	text  string
	id    string
}

type tFileFirstLastName = struct {
	file  string
	first int
	last  int
	name  string
	lock  string
}

type tLockKey = struct {
	lock string
	key  string
}

type tLineWhat = struct {
	line int
	what string
}

type tFileOffsetLineHow = struct {
	file    string
	offset  int
	line    int
	how     int
	pointer string
	what    string
}

type tFieldExprLockExpr = struct {
	fieldExpr string
	lockExpr  string
}

type tDispLockKeyLockDisp = struct {
	disp     string
	lockKey  string
	lockDisp string
}

type tBufExprSizeExprOff = struct {
	bufExpr  string
	sizeExpr string
	off      int
}

type tKeySteps = struct {
	key   string
	steps []string
}

type tSynthDispVarKeyVarDisp = struct {
	synth   string
	disp    string
	varKey  string
	varDisp string
	source  string
	line    int
}

type tParamBorrow = struct {
	param  string
	borrow bool
}

type tLhsExprRelRhsExpr = struct {
	lhsExpr string
	rel     string
	rhsExpr string
}

type tFieldExprLowConst = struct {
	fieldExpr string
	lowConst  int
}

type tDispLowConst = struct {
	disp     string
	lowConst int
}

type tDispSizeKeySizeDispRel = struct {
	disp         string
	sizeKey      string
	sizeDisp     string
	rel          string
	sizeUnsigned bool
}

type tLineThenNonZero = struct {
	line        int
	thenNonZero bool
}

type tHasInstr = struct {
	has   bool
	instr instrKind
}

type tHasKind = struct {
	has  bool
	kind returnKind
}

type tHasName = struct {
	has  bool
	name string
}

type tTuFiles = struct {
	tu    clang.CXTranslationUnit
	files *set[string]
}

type tNamePart = struct {
	name string
	part part
}

type shape = struct {
	kind     string
	required []tNamePart
	optional []tNamePart
}

type tF0F1F2 = struct {
	f0 string
	f1 string
	f2 part
}

type tF0F12 = struct {
	f0 string
	f1 []shape
}

type tTableKindMembers = struct {
	table   string
	kind    string
	members []string
}

type tFileOffsetAtDirect = struct {
	file   clang.CXFile
	offset int
	at     clang.CXSourceLocation
	direct bool
}

type tOkValue = struct {
	ok    bool
	value int64
}

type tOkAddressPointee = struct {
	ok      bool
	address int64
	pointee clang.CXType
}

type tFoundOkAddressWidth = struct {
	found   bool
	ok      bool
	address int64
	width   int64
	reason  string
}

type tOkNodes = struct {
	ok    bool
	nodes []*jsonNode
}

type tFoundCursor = struct {
	found  bool
	cursor clang.CXCursor
}

type tOkCallsPrefixValue = struct {
	ok     bool
	calls  bool
	prefix []*jsonNode
	value  *jsonNode
}

type tKindSymbol = struct {
	kind   byte
	symbol string
}

type tFoundValue = struct {
	found bool
	value clang.CXCursor
}

type tKnownValues = struct {
	known  bool
	values []tKindSymbol
}

type tKindValue = struct {
	kind  byte
	value string
}

type tPathText = struct {
	path string
	text string
}

type tCursorOwnerWhole = struct {
	cursor clang.CXCursor
	owner  effectFunction
	whole  bool
}

type tYesDisp = struct {
	yes  bool
	disp string
}

type tKeyIsLocal = struct {
	key     string
	isLocal bool
}

type tSymKeySymDisp = struct {
	symKey  string
	symDisp string
}

type tOkKeyDisp = struct {
	ok   bool
	key  string
	disp string
}

type tOkKeyDispOff = struct {
	ok   bool
	key  string
	disp string
	off  int
}

type tHasKeyDisp = struct {
	has  bool
	key  string
	disp string
}

type tHasMethKeyDisp = struct {
	has  bool
	meth string
	key  string
	disp string
}

type tHasObjPointer = struct {
	has     bool
	obj     clang.CXCursor
	pointer clang.CXCursor
}

type tKnownValue = struct {
	known bool
	value int64
}

type tFoundAbsentCur = struct {
	found  bool
	absent bool
	cur    clang.CXCursor
}

type tAtLeastOnceContExitsAtMostOnce = struct {
	atLeastOnce bool
	contExits   bool
	atMostOnce  bool
}

type tHasSlotKeySlotDispBaseKey = struct {
	has      bool
	slotKey  string
	slotDisp string
	baseKey  string
}

type tIsIndirectUsrDisp = struct {
	isIndirect bool
	usr        string
	disp       string
}

type tOkCallThenLands = struct {
	ok        bool
	call      clang.CXCursor
	thenLands bool
}

type tF0F13 = struct {
	f0 clang.CXCursor
	f1 clang.CXCursor
}

type tOkCall = struct {
	ok   bool
	call clang.CXCursor
}

type tOffLine = struct {
	off  int
	line int
}

type tOffLastName = struct {
	off  int
	last int
	name string
}

type tF0F1F22 = struct {
	f0 bool
	f1 clang.CXCursor
	f2 bool
}

type tF0F14 = struct {
	f0 ptrRoot
	f1 ptrRoot
}

type tNameRoot = struct {
	name string
	root ptrRoot
}

type tTargetHasTargetTargetKeyValue = struct {
	target    clang.CXCursor
	hasTarget bool
	targetKey string
	value     clang.CXCursor
}

type tIdxKeepLine = struct {
	idx      int
	keepLine int
}

type tLineCallee = struct {
	line   int
	callee string
}

type tF0F15 = struct {
	f0 bool
	f1 returnKind
}

type tHasInstrAccessor = struct {
	has      bool
	instr    instrKind
	accessor string
}

type tHasAccessor = struct {
	has      bool
	accessor string
}

type tInstrAccessor = struct {
	instr    instrKind
	accessor string
}

type tHasArrowImplicitThisOperatorForm = struct {
	has          bool
	arrow        bool
	implicitThis bool
	operatorForm bool
	obj          clang.CXCursor
}

type tHasCall = struct {
	has  bool
	call clang.CXCursor
}

type tSourcesInherits = struct {
	sources  []string
	inherits []string
}

type tDeclValue = struct {
	decl  clang.CXCursor
	value clang.CXCursor
}

type tTargetValue = struct {
	target clang.CXCursor
	value  clang.CXCursor
}

type tDeclInit = struct {
	decl clang.CXCursor
	init clang.CXCursor
}

type tKeyRootStepsElement = struct {
	key     string
	root    string
	steps   []string
	element bool
}

type tKeyDispOwner = struct {
	key   string
	disp  string
	owner string
}

type tF0F16 = struct {
	f0 string
	f1 string
}

type tF0F1F23 = struct {
	f0 string
	f1 string
	f2 string
}

type tKeyDispClsBase = struct {
	key  string
	disp string
	cls  string
	base string
}

type tDispKey = struct {
	disp string
	key  string
}

type tOkBaseIdxIdxKey = struct {
	ok      bool
	base    clang.CXCursor
	idx     clang.CXCursor
	idxKey  string
	idxDisp string
	idxOff  int
}

type tOwnedRes = struct {
	owned bool
	res   string
}

type tHasKeyLifted = struct {
	has    bool
	key    string
	lifted int
}

type tFoundNameLock = struct {
	found int
	name  string
	lock  string
}

type tUseLockDispLockKey = struct {
	use      fieldUse
	lockDisp string
	lockKey  string
}

type tUseKeyDispLockDisp = struct {
	use      fieldUse
	key      string
	disp     string
	lockDisp string
	lockKey  string
	base     string
	typeKey  string
}

type tRecPointerFound = struct {
	rec     clang.CXCursor
	pointer bool
	found   bool
}

type tKeyDispFrameSingle = struct {
	key    string
	disp   string
	frame  bool
	single bool
	loop   string
}

type tIdxName = struct {
	idx  int
	name string
}

type ptrSource = struct {
	kind  int
	v     string
	lock  string
	disp  string
	field string
}

type tIsTryKeyDisp = struct {
	isTry bool
	key   string
	disp  string
}

type tOkV = struct {
	ok bool
	v  int
}

type tHasEff = struct {
	has bool
	eff boundEffect
}

type tOkAKeyADispBKey = struct {
	ok    bool
	aKey  string
	aDisp string
	bKey  string
	bDisp string
	bUns  bool
}

type tNameRaw = struct {
	name string
	raw  string
}

type tIndexText = struct {
	index string
	text  string
}

type tAllocatesRes = struct {
	allocates bool
	res       string
}

type tCtxKeyPassedTo = struct {
	ctx    *fnCtx
	key    string
	passed bool
	to     string
}

type ownerDeref = struct {
	key       string
	disp      string
	line      int
	unordered bool
}

type tAtKey = struct {
	at  int
	key string
}

type tAtFirstLast = struct {
	at    int
	first int
	last  int
}

type tHasField = struct {
	has   bool
	field clang.CXCursor
}

type tFileLineNameCur = struct {
	file string
	line int
	name string
	cur  clang.CXCursor
}

type tF0F1F24 = struct {
	f0 bool
	f1 string
	f2 string
}

type tNameIsStatic = struct {
	name     string
	isStatic bool
}

type tWhatManyFns = struct {
	what string
	many bool
	fns  set[string]
}

type tFileLineNameLock2 = struct {
	file string
	line int
	name string
	lock string
	body int
}

type tF0F17 = struct {
	f0 clang.CXCursor
	f1 bool
}

type tFileLineUsr = struct {
	file string
	line int
	usr  string
}

type tFileLineUsrIsField = struct {
	file    string
	line    int
	usr     string
	isField bool
}

type tUsrIsField = struct {
	usr     string
	isField bool
}

type tFileLineUsrName = struct {
	file string
	line int
	usr  string
	name string
}

type tFileOffsetLineTarget = struct {
	file    string
	offset  int
	line    int
	target  string
	value   clang.CXCursor
	address bool
}

type tHowWhat = struct {
	how  int
	what string
}

type tBaseOff = struct {
	base string
	off  int
}

type tOkLhsRelRhs = struct {
	ok  bool
	lhs string
	rel string
	rhs string
}

type tF0F18 = struct {
	f0 []tFileLineSpec
	f1 bool
}

type tF0F19 = struct {
	f0 int
	f1 bool
}

type rcDesig = struct {
	kind rcDesigKind
	key  string
	disp string
}

type tHasDDeltaAfter = struct {
	has   bool
	d     rcDesig
	delta int
	after bool
	setTo int
}

type tOkZeroAt = struct {
	ok     bool
	zeroAt int
}

type tLabelIsDefaultStmt = struct {
	label     bool
	isDefault bool
	stmt      clang.CXCursor
}

type tOrderMemberValue = struct {
	order  int
	member clang.CXCursor
	value  clang.CXCursor
}

type tAllocatedReleased = struct {
	made      set[string] // variables that get an object in the loop
	given     [][2]string // a variable or member, and the variable stored in it
	allocated set[string]
	released  set[string]
}

type tTextCount = struct {
	text  string
	count int
}

func cloneStmt(x stmt) stmt {
	x.thenBody = slices.Clone(x.thenBody)
	x.elseBody = slices.Clone(x.elseBody)
	x.nonNullThen = slices.Clone(x.nonNullThen)
	x.nonNullElse = slices.Clone(x.nonNullElse)
	x.tagFacts = slices.Clone(x.tagFacts)
	x.condBounds = slices.Clone(x.condBounds)
	x.tryBody = slices.Clone(x.tryBody)
	x.handlers = cloneSSStmt(x.handlers)
	x.handlerTypes = slices.Clone(x.handlerTypes)
	x.loopBody = slices.Clone(x.loopBody)
	x.whileNull = slices.Clone(x.whileNull)
	x.cases = cloneSSStmt(x.cases)
	x.caseValues = slices.Clone(x.caseValues)
	x.caseFirst = slices.Clone(x.caseFirst)
	x.caseLanding = slices.Clone(x.caseLanding)
	return x
}

func cloneSSStmt(x [][]*stmt) [][]*stmt { return cloneSlice(x, slices.Clone) }

func cloneContractDecl(x contractDecl) contractDecl {
	x.positions = slices.Clone(x.positions)
	return x
}

func cloneResource(x resource) resource {
	x.freeIds = slices.Clone(x.freeIds)
	x.allocIds = slices.Clone(x.allocIds)
	x.reallocIds = slices.Clone(x.reallocIds)
	x.nullingFreeIds = slices.Clone(x.nullingFreeIds)
	return x
}

func cloneContractPackage(x contractPackage) contractPackage {
	x.requires = slices.Clone(x.requires)
	x.mismatched = slices.Clone(x.mismatched)
	x.unverified = slices.Clone(x.unverified)
	return x
}

func cloneShape(x shape) shape {
	x.required = slices.Clone(x.required)
	x.optional = slices.Clone(x.optional)
	return x
}

func cloneSshape(x []shape) []shape { return cloneSlice(x, cloneShape) }

func cloneEffectCall(x effectCall) effectCall {
	x.fnArgs = slices.Clone(x.fnArgs)
	x.constants = slices.Clone(x.constants)
	return x
}

func cloneEffectFunction(x effectFunction) effectFunction {
	x.calls = cloneSeffectCall(x.calls)
	x.unsupported = slices.Clone(x.unsupported)
	x.params = slices.Clone(x.params)
	x.addressTaken = slices.Clone(x.addressTaken)
	x.pointerStores = slices.Clone(x.pointerStores)
	return x
}

func cloneSeffectCall(x []effectCall) []effectCall { return cloneSlice(x, cloneEffectCall) }

func cloneTCursorOwnerWhole(x tCursorOwnerWhole) tCursorOwnerWhole {
	x.owner = cloneEffectFunction(x.owner)
	return x
}

func cloneSSstring(x [][]string) [][]string { return cloneSlice(x, slices.Clone) }

func cloneRefPath(x refPath) refPath {
	x.steps = slices.Clone(x.steps)
	return x
}

func cloneLandingSite(x landingSite) landingSite {
	x.loops = slices.Clone(x.loops)
	return x
}

func cloneLandingRec(x landingRec) landingRec {
	x.live = slices.Clone(x.live)
	x.parts = cloneStStmtsCaseIdxDual(x.parts)
	return x
}

func cloneTStmtsCaseIdxDual(x tStmtsCaseIdxDual) tStmtsCaseIdxDual {
	x.stmts = slices.Clone(x.stmts)
	return x
}

func cloneStStmtsCaseIdxDual(x []tStmtsCaseIdxDual) []tStmtsCaseIdxDual {
	return cloneSlice(x, cloneTStmtsCaseIdxDual)
}

func cloneScontractDecl(x []contractDecl) []contractDecl { return cloneSlice(x, cloneContractDecl) }

func cloneFunc(x func_) func_ {
	x.body = slices.Clone(x.body)
	x.freesParams = slices.Clone(x.freesParams)
	x.paramContracts = slices.Clone(x.paramContracts)
	x.calls = slices.Clone(x.calls)
	x.invariants = slices.Clone(x.invariants)
	x.lowInvariants = slices.Clone(x.lowInvariants)
	x.copyGaps = slices.Clone(x.copyGaps)
	x.countBody = slices.Clone(x.countBody)
	x.countParams = slices.Clone(x.countParams)
	x.countScoped = maps.Clone(x.countScoped)
	x.countEnded = cloneSSstring(x.countEnded)
	x.countTypes = maps.Clone(x.countTypes)
	x.acquiresLocks = slices.Clone(x.acquiresLocks)
	x.releasesLocks = slices.Clone(x.releasesLocks)
	x.unsharedKeys = slices.Clone(x.unsharedKeys)
	x.requiresLocks = slices.Clone(x.requiresLocks)
	return x
}

func cloneSharedContracts(x sharedContracts) sharedContracts {
	x.contracts = cloneScontractDecl(x.contracts)
	x.families = cloneSresource(x.families)
	x.deepFrees = maps.Clone(x.deepFrees)
	return x
}

func cloneSresource(x []resource) []resource { return cloneSlice(x, cloneResource) }

func cloneProgram(x program) program {
	x.effects = cloneEffectUnit(x.effects)
	x.effectMarkers = slices.Clone(x.effectMarkers)
	x.resources = cloneMstringResource(x.resources)
	x.noreturnLabels = maps.Clone(x.noreturnLabels)
	x.finallyLabels = maps.Clone(x.finallyLabels)
	x.body = slices.Clone(x.body)
	x.funcs = cloneSfunc(x.funcs)
	x.imports = cloneSimportDecl(x.imports)
	x.localPtrVars = maps.Clone(x.localPtrVars)
	x.quarantined = maps.Clone(x.quarantined)
	x.counted = maps.Clone(x.counted)
	x.deepFrees = maps.Clone(x.deepFrees)
	x.escapesLines = maps.Clone(x.escapesLines)
	x.reallocLines = maps.Clone(x.reallocLines)
	x.reached = cloneSfunc(x.reached)
	x.headers = cloneSprogram(x.headers)
	x.advisories = slices.Clone(x.advisories)
	x.unsupported = slices.Clone(x.unsupported)
	x.contractPackages = cloneScontractPackage(x.contractPackages)
	x.prototypes = maps.Clone(x.prototypes)
	x.contracts = cloneScontractDecl(x.contracts)
	x.coveredFuncs = maps.Clone(x.coveredFuncs)
	x.coveredBlocks = slices.Clone(x.coveredBlocks)
	x.spatialFuncs = maps.Clone(x.spatialFuncs)
	x.concurrentFuncs = maps.Clone(x.concurrentFuncs)
	x.declaredMoves = maps.Clone(x.declaredMoves)
	x.lockSections = slices.Clone(x.lockSections)
	x.lockOrder = slices.Clone(x.lockOrder)
	x.initFuncs = maps.Clone(x.initFuncs)
	x.typecheckFuncs = maps.Clone(x.typecheckFuncs)
	x.refFuncs = maps.Clone(x.refFuncs)
	return x
}

func cloneEffectUnit(x effectUnit) effectUnit {
	x.functions = cloneSeffectFunction(x.functions)
	x.requirements = slices.Clone(x.requirements)
	x.inputs = slices.Clone(x.inputs)
	x.arguments = slices.Clone(x.arguments)
	x.unsupported = slices.Clone(x.unsupported)
	x.cellStores = slices.Clone(x.cellStores)
	return x
}

func cloneSeffectFunction(x []effectFunction) []effectFunction {
	return cloneSlice(x, cloneEffectFunction)
}

func cloneMstringResource(x map[string]resource) map[string]resource {
	return cloneMap(x, cloneResource)
}

func cloneSfunc(x []func_) []func_ { return cloneSlice(x, cloneFunc) }

func cloneImportDecl(x importDecl) importDecl {
	x.params = slices.Clone(x.params)
	return x
}

func cloneSimportDecl(x []importDecl) []importDecl { return cloneSlice(x, cloneImportDecl) }

func cloneSprogram(x []program) []program { return cloneSlice(x, cloneProgram) }

func cloneScontractPackage(x []contractPackage) []contractPackage {
	return cloneSlice(x, cloneContractPackage)
}
