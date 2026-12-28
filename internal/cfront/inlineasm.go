package cfront

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/clang"
)

// asmReading is what the lowering of asm statements needs of the packages that know assembly.
type asmReading interface {
	reads(asm.Arch) bool
	convention(asm.Target) (asm.Convention, bool)
	constraint(t asm.Target, text string, output bool) (asmConstraint, error)
	clobbers(t asm.Target, names []string) (asmClobbers, error)
	// source reads the template of a statement with operand lists. The operands are numbered in this
	// order: outputs, inputs, an unnamed input for each output with +, labels.
	source(template string, t asm.Target, d asm.Dialect, outputs, inputs []asmPlace, labels []string, line int) (asm.Source, error)
	basic(text string, t asm.Target, d asm.Dialect, line int) (asm.Source, error)
	program(asm.Source) (*asm.Program, error)
	// summary gives the events such that each comes after all that can happen before it, also in an
	// earlier turn of a loop.
	summary(*asm.Program, asm.Entry) asm.Summary
	// mayShare lists the operands that an early write to an output may destroy.
	mayShare(outputs, inputs []asmPlace) []asmShared
	// systemCallLoses is what a system call changes beside the registers of the Convention.
	systemCallLoses(asm.Target) ([]asm.RegUse, bool)
	// lost is what a call does not preserve.
	lost(asm.Target) []asm.RegUse
	lookup(t asm.Target, name string) (asm.RegUse, bool)
	name(asm.Target, asm.Reg) string
}

// readAssembly is nil where inline assembly is not read: every statement that can do something is
// then reported.
var readAssembly asmReading

// readsAssembly reports whether the assembly of the target is read. That of a processor nobody knows is
// refused by followAssembly, with the reason.
func (ctx *fnCtx) readsAssembly() bool {
	if readAssembly == nil {
		return false
	}
	t, known := asm.TargetOf(targetTriple(ctx.tu))
	return !known || readAssembly.reads(t.Arch)
}

type asmConstraint struct {
	choices      []asmChoice
	alternatives int
	inOut        bool
	commutative  bool // %
	flag         bool // the output is a condition
}

type asmChoice struct {
	alternative int
	class       asm.Class
	file        asm.File
	reg         asm.Reg
	address     bool
	early       bool // &
	match       int  // 1 + the output whose place it is
	matchName   string
}

// asmShared: the compiler may put With into the register of Output. always: it has to.
type asmShared struct {
	output, with int
	always       bool
}

type asmClobbers struct {
	regs          []asm.RegUse
	flags, memory bool
}

// asmPlace is an operand in one of the places that the compiler may choose.
type asmPlace struct {
	name    string
	binding asm.Binding
	float   bool
	address bool
	early   bool
	inOut   bool
	match   int
	flag    bool
}

// The constructs with a message of their own; what is wrong follows.
const (
	undeclaredClobber = "asm clobber"
	earlyClobber      = "asm order"
	undeclaredRead    = "asm memory"
)

const maxPlacements = 64

type asmOperand struct {
	expr       clang.CXCursor
	written    asmWritten
	constraint asmConstraint
	output     bool
	bits       int
	value      asm.Value // of an input, or the address
	object     asm.Value // the address of an lvalue
	at         asm.Value // the same in terms of the pointer it goes through, if located
	located    bool
	constant   tKnownValue
	fixed      asm.Reg // of a local register variable
}

// asmGiven is a pointer that a statement is given: Input of a Value is its index in asmLowering.given.
type asmGiven struct {
	object  clang.CXCursor // address: the lvalue it is the address of
	address bool
	array   bool // the object is an array, and the pointer goes to its elements

	key, disp string // the variable or member that holds it; empty: none
	base      clang.CXCursor
	index     clang.CXCursor // it is base + index
	indexed   bool
	unplaced  bool  // it is somewhere in the object of base
	step      int64 // the size of what index counts
	text      string
}

type asmLowering struct {
	ctx      *fnCtx
	line     int
	target   asm.Target
	conv     asm.Convention
	operands []asmOperand
	outputs  int
	given    []asmGiven
	labels   []string
	problem  string // the first reason to refuse
	isBlock  bool   // of the Microsoft syntax
	memory   bool   // changed without being the memory of an output
	clobbers asmClobbers
	changed  []string     // undeclared
	touched  set[string]  // what has been accessed on every way since the last call
	early    string       // an input that is used too late
	reads    []string     // through what it reads memory that is no operand
	wrote    map[int]bool // the operands in memory, by the input of their address, that are written on every way
	called   bool
	pointers bool // it reads a variable that may hold a pointer
}

func (l *asmLowering) refuse(format string, args ...any) {
	if l.problem == "" {
		l.problem = fmt.Sprintf(format, args...)
	}
}

// reasonOf gives the reason of an error; the line is that of the finding.
func reasonOf(err error) string {
	var e *asm.Error
	if errors.As(err, &e) {
		if e.Text == "" {
			return e.Reason
		}
		// a reader may pass on the error of a table, with the place in it
		reason := strings.TrimPrefix(e.Reason, fmt.Sprintf("line %d: %s: ", e.Line, e.Text))
		return "'" + strings.Join(strings.Fields(e.Text), " ") + "': " + reason
	}
	return err.Error()
}

// followAssembly lowers an asm statement to what it does. Anything that is not understood makes the
// whole statement one that is refused.
func (ctx *fnCtx) followAssembly(c clang.CXCursor, outp *[]*stmt) {
	l := &asmLowering{ctx: ctx, line: clang.StartLine(c)}
	var body []*stmt
	if clang.Clang_getCursorKind(c) == ckMSAsmStmt {
		l.block(c, &body)
	} else {
		l.statement(c, &body)
	}
	if l.problem != "" {
		*outp = append(*outp, emit(ikUnsupportedConstruct, l.line, inlineAssembly+": "+l.problem, "", 0, "", "", 0, "", 0))
		return
	}
	if len(l.changed) > 0 {
		*outp = append(*outp, emit(ikUnsupportedConstruct, l.line, undeclaredClobber+": "+strings.Join(l.changed, ", "), "", 0, "", "", 0, "", 0))
	}
	if l.early != "" {
		*outp = append(*outp, emit(ikUnsupportedConstruct, l.line, earlyClobber+": "+l.early, "", 0, "", "", 0, "", 0))
	}
	if len(l.reads) > 0 && !l.clobbers.memory && !l.isBlock && !slices.Contains(l.changed, "memory") {
		*outp = append(*outp, emit(ikUnsupportedConstruct, l.line, undeclaredRead+": "+strings.Join(l.reads, ", "), "", 0, "", "", 0, "", 0))
	}
	*outp = append(*outp, body...)
}

func (l *asmLowering) findTarget() bool {
	triple := targetTriple(l.ctx.tu)
	var ok bool
	if l.target, ok = asm.TargetOf(triple); ok {
		l.conv, ok = readAssembly.convention(l.target)
	}
	if strings.Contains(triple, "android") && l.target.Arch == asm.ARM64 {
		if x18, ok := readAssembly.lookup(l.target, "x18"); ok {
			l.conv.Reserved = append(slices.Clone(l.conv.Reserved), x18.Reg)
		}
	}
	if !ok {
		l.refuse("the target '%s' is not one whose assembly is read", triple)
	}
	return ok
}

func (l *asmLowering) statement(c clang.CXCursor, outp *[]*stmt) {
	ctx, read := l.ctx, readAssembly
	s, err := ctx.parseAssembly(c)
	if err != nil {
		l.refuse("%s", err)
		return
	}
	if !l.findTarget() {
		return
	}
	dialect := asm.GNU
	if l.target.Arch == asm.X8664 {
		dialect = asm.ATT
		for _, arg := range ctx.args {
			if d, ok := strings.CutPrefix(arg, "-masm="); ok {
				dialect = map[string]asm.Dialect{"att": asm.ATT, "intel": asm.Intel}[d]
			}
		}
	}
	exprs := collectChildren(c)
	if len(exprs) != len(s.outputs)+len(s.inputs) {
		l.refuse("its operands cannot be read")
		return
	}
	if len(exprs) > 0 {
		l.unfit()
	}
	l.labels, l.outputs = s.labels, len(s.outputs)
	for i, e := range exprs {
		if i < len(s.outputs) {
			l.operand(e, s.outputs[i], true, outp)
		} else {
			l.operand(e, s.inputs[i-len(s.outputs)], false, outp)
		}
	}
	if l.problem != "" {
		return
	}
	if l.clobbers, err = read.clobbers(l.target, s.clobbers); err != nil {
		l.refuse("%s", reasonOf(err))
		return
	}
	if !s.extended {
		source, err := read.basic(s.template, l.target, dialect, l.line)
		if err != nil {
			l.refuse("%s", reasonOf(err))
			return
		}
		*outp = append(*outp, l.lower(source, nil)...)
		return
	}
	// What the statement does is what it may do in any of the places.
	var ways [][]*stmt
	for _, places := range l.placements() {
		if l.problem != "" {
			return
		}
		source, err := read.source(s.template, l.target, dialect, places[:l.outputs], places[l.outputs:], s.labels, l.line)
		if err != nil {
			l.refuse("%s", reasonOf(err))
			return
		}
		way := l.lower(source, places)
		if !slices.ContainsFunc(ways, func(w []*stmt) bool { return reflect.DeepEqual(w, way) }) {
			ways = append(ways, way)
		}
	}
	if l.problem != "" || len(ways) == 0 {
		return
	}
	all := ways[0]
	for _, way := range ways[1:] {
		all = []*stmt{{line: l.line, kind: stIf, thenBody: way, elseBody: all}}
	}
	*outp = append(*outp, all...)
}

// block lowers a block in the syntax of Microsoft. The variables it names are operands in memory, and
// the compiler finds out itself what it changes.
func (l *asmLowering) block(c clang.CXCursor, outp *[]*stmt) {
	ctx := l.ctx
	if !l.findTarget() {
		return
	}
	if l.target.Arch != asm.X8664 {
		l.refuse("it is a block of the Microsoft syntax for another processor than x86")
		return
	}
	l.unfit()
	places := map[int]string{}
	var bound []asm.Binding
	number := map[string]int{}
	for _, e := range collectChildren(c) {
		d := clang.Clang_getCursorReferenced(e)
		at, name := clang.StartOffset(e), clang.Spelling(e)
		switch k := clang.Clang_getCursorKind(d); {
		case clang.Clang_getCursorKind(e) != clang.CkDeclRefExpr:
			l.refuse("its operands cannot be read")
		case k == clang.CkFunctionDecl:
			places[at] = clang.Clang_Cursor_getMangling(d)
		case k == clang.CkVarDecl, k == clang.CkParmDecl:
			usr := clang.Usr(d)
			if !has(number, usr) {
				size := clang.Clang_Type_getSizeOf(canonicalOf(e))
				if size <= 0 || canonicalOf(d).Kind == clang.TyLValueReference || canonicalOf(d).Kind == clang.TyRValueReference {
					l.refuse("the size of '%s' is not known", name)
				}
				if ctx.rcHoldsCounted(canonicalOf(e), 0) || len(ctx.rcCountedExpr(e)) > 0 {
					l.refuse("an operand leads to an object with a reference count")
				}
				number[usr] = len(bound)
				if clang.IsArrayType(e) { // its name is written as one element
					size = clang.Clang_Type_getSizeOf(clang.Clang_getArrayElementType(canonicalOf(e)))
				}
				bound = append(bound, asm.Binding{Class: asm.InMemory, Bits: int(size) * 8})
				l.operands = append(l.operands, asmOperand{expr: e, bits: int(size) * 8,
					object: l.give(asmGiven{object: e, address: true, array: clang.IsArrayType(e), base: e, step: 1, text: name})})
			}
			places[at] = asm.Placeholder(number[usr], "")
		default:
			l.refuse("what '%s' is in it is not known", name)
		}
	}
	text, err := ctx.blockText(c, places)
	if err != nil {
		l.refuse("%s", err)
	}
	if l.problem != "" {
		return
	}
	l.isBlock = true
	source := asm.Source{Text: text, Line: l.line, Target: l.target, Dialect: asm.MASM, Bound: bound}
	in := make([]asmPlace, len(bound))
	for i, b := range bound {
		in[i].binding = b
	}
	*outp = append(*outp, l.lower(source, in)...)
}

// unfit refuses where another check follows something that assembly could change behind its back.
func (l *asmLowering) unfit() {
	ctx := l.ctx
	switch {
	case ctx.threadScope:
		l.refuse("it is in a function checked for data races, and which lock protects what it accesses is not followed")
	case len(ctx.jmpLocals) > 0:
		l.refuse("it is in a function that a longjmp returns into")
	case ctx.refActive:
		l.refuse("it is in a function with references into containers")
	case len(ctx.curVariants) > 0 || len(ctx.curProtected) > 0 || len(ctx.curProtectedLow) > 0:
		l.refuse("it is in a function with declared invariants or variants, and whether it keeps them is not checked")
	}
}

func canonicalOf(c clang.CXCursor) clang.CXType {
	return clang.Clang_getCanonicalType(clang.Clang_getCursorType(c))
}

const tyVector = 113

func isNumberKind(k int32) bool {
	return k >= tyFirstInteger && k <= 23 || k == tyEnum || k == tyVector || k == 30 || k == 32 // _Float128, _Float16
}

func isFloatKind(k int32) bool { return k >= 21 && k <= 23 || k == 30 || k == 32 }

func isFunctionType(t clang.CXType) bool { return t.Kind == 110 || t.Kind == 111 }

// operand evaluates an operand as the language does before the statement runs.
func (l *asmLowering) operand(e clang.CXCursor, w asmWritten, output bool, outp *[]*stmt) {
	ctx := l.ctx
	constraint, err := readAssembly.constraint(l.target, w.constraint, output)
	if err != nil {
		l.refuse("%s", reasonOf(err))
		return
	}
	o := asmOperand{expr: e, written: w, constraint: constraint, output: output}
	if ctx.changesSomething(e) {
		l.refuse("an operand changes a variable")
	}
	o.at, o.located = l.reach(e, outp)
	ctx.lowerExprCalls(e, outp)
	u := unwrap(e)
	if !output || constraint.inOut || clang.Clang_getCursorKind(u) != clang.CkDeclRefExpr {
		ctx.scanInit(e, outp)
	}
	t := canonicalOf(e)
	size := clang.Clang_Type_getSizeOf(t)
	if isFunctionType(t) || clang.IsArrayType(e) {
		size = 8 // where it is in a register; the object of an array in memory is seen to below
	}
	if ctx.rcHoldsCounted(t, 0) || len(ctx.rcCountedExpr(e)) > 0 {
		l.refuse("an operand leads to an object with a reference count")
	}
	inMemory, inRegister := false, false
	for _, choice := range constraint.choices {
		inMemory = inMemory || choice.class == asm.InMemory
		inRegister = inRegister || choice.class != asm.InMemory
	}
	if inMemory && inRegister && clang.IsArrayType(u) {
		l.refuse("an array is in a register or in memory")
	}
	if inMemory && clang.IsArrayType(e) {
		size = clang.Clang_Type_getSizeOf(t)
		if size < 0 { // its length is not constant
			size = 0
		}
	}
	if size < 0 || size == 0 && !clang.IsArrayType(e) {
		l.refuse("the size of an operand is not known")
	}
	o.bits = int(size) * 8
	if inMemory {
		if l.castAway(e) {
			l.refuse("it cannot be told which pointer '%s' goes through", l.text(e))
		}
		o.object = l.give(asmGiven{object: u, address: true, array: clang.IsArrayType(u), text: l.text(e)})
	}
	if inRegister || constraint.flag {
		if r := clang.Clang_getCursorReferenced(u); clang.Clang_getCursorKind(u) == clang.CkDeclRefExpr &&
			clang.Clang_getCursorKind(r) == clang.CkVarDecl && isRegisterVar(ctx.tu, r) {
			for _, attr := range collectChildren(r) {
				if attr.Kind == ckAsmLabelAttr {
					use, ok := readAssembly.lookup(l.target, strings.TrimPrefix(clang.Clang_getCursorSpelling(attr), "%"))
					if !ok {
						l.refuse("the register of '%s' is not known", clang.Spelling(u))
					}
					o.fixed = use.Reg
				}
			}
		}
		switch {
		case isNumberKind(t.Kind), t.Kind == clang.TyPointer, isFunctionType(t), clang.IsArrayType(e):
		default:
			l.refuse("an operand of the type '%s' is in a register", clang.Clang_getTypeSpelling(clang.Clang_getCursorType(e)))
		}
		if size > 8 && t.Kind != tyVector && !isFloatKind(t.Kind) {
			l.refuse("an operand is larger than a register")
		}
		if !output || constraint.inOut {
			o.value = l.valueOf(e, &o.constant)
		}
	}
	l.operands = append(l.operands, o)
}

func (l *asmLowering) text(e clang.CXCursor) string {
	return strings.Join(l.ctx.cursorTokens(unwrap(e)), "")
}

func (l *asmLowering) give(g asmGiven) asm.Value {
	l.given = append(l.given, g)
	return asm.Value{Kind: asm.Given, Input: len(l.given) - 1, OffsetKnown: true}
}

// changesSomething reports whether an expression has an effect of its own beside calls.
func (ctx *fnCtx) changesSomething(e clang.CXCursor) bool {
	switch clang.Clang_getCursorKind(e) {
	case clang.CkCompoundAssign, clang.CkCXXNewExpr, clang.CkLambdaExpr, 121: // a statement expression
		return true
	case clang.CkBinaryOperator:
		if op := ctx.binOperator(e); op == "=" || op == "," || op == "" {
			return true
		}
	case clang.CkUnaryOperator:
		if ctx.incDecDelta(e) != 0 {
			return true
		}
	}
	return slices.ContainsFunc(collectChildren(e), ctx.changesSomething)
}

// valueOf is what an operand in a register holds.
func (l *asmLowering) valueOf(e clang.CXCursor, constant *tKnownValue) asm.Value {
	ctx, u := l.ctx, unwrap(e)
	number := asm.Value{Kind: asm.Number}
	if v := constIntValue(e); v.known {
		*constant = v
		return asm.Value{Kind: asm.Number, Offset: v.value, OffsetKnown: true}
	}
	// a cast to an integer that can hold the pointer keeps it
	t := canonicalOf(u)
	pointer := t.Kind == clang.TyPointer || clang.IsArrayType(u) || isFunctionType(t)
	if whole := canonicalOf(e); isNumberKind(whole.Kind) && clang.Clang_Type_getSizeOf(whole) < 8 {
		return number
	}
	if !pointer {
		if r := ownerRef(u); r.has && ctx.tracked[r.key] {
			return l.give(asmGiven{key: r.key, disp: r.disp, base: u, step: 1, text: r.disp})
		}
		if !isNumberKind(t.Kind) {
			l.refuse("what '%s' holds is not known", l.text(e))
		}
		if l.hides(u) {
			l.refuse("'%s' is made from a pointer", l.text(e))
		}
		return number
	}
	return l.pointer(u, canonicalOf(e))
}

// hides reports whether a tracked pointer is somewhere in an expression, except in what a call is given.
func (l *asmLowering) hides(e clang.CXCursor) bool {
	k, number := clang.Clang_getCursorKind(e), isNumberKind(canonicalOf(e).Kind)
	switch {
	case k == clang.CkCallExpr:
		return false
	case number && (k == clang.CkArraySubscriptExpr || k == clang.CkUnaryOperator && l.ctx.firstTokenSpelling(e) == "*"):
		return false // a number that is read through a pointer
	}
	if r := ownerRef(e); r.has && (l.ctx.tracked[r.key] || has(l.ctx.incomingPtrs, r.key)) {
		return true
	}
	if number && k == clang.CkMemberRefExpr {
		return false
	}
	return slices.ContainsFunc(collectChildren(e), l.hides)
}

// castAway reports whether an lvalue goes through a named cast of C++ of a pointer that is followed.
func (l *asmLowering) castAway(e clang.CXCursor) bool {
	if k := clang.Clang_getCursorKind(e); k >= 124 && k <= 128 {
		return l.hides(e)
	}
	return slices.ContainsFunc(collectChildren(e), l.castAway)
}

func (l *asmLowering) pointer(u clang.CXCursor, t clang.CXType) asm.Value {
	ctx := l.ctx
	step := clang.Clang_Type_getSizeOf(clang.Clang_getPointeeType(t))
	if t.Kind != clang.TyPointer || step < 1 {
		step = 1
	}
	symbol := func(f clang.CXCursor) asm.Value {
		return asm.Value{Kind: asm.Address, Symbol: clang.Clang_Cursor_getMangling(f), OffsetKnown: true}
	}
	kids := collectChildren(u)
	switch k := clang.Clang_getCursorKind(u); {
	case isFunctionType(canonicalOf(u)):
		return symbol(clang.Clang_getCursorReferenced(u))
	case k == clang.CkStringLiteral:
		return l.give(asmGiven{text: aString, step: step})
	case clang.IsArrayType(u):
		return l.give(asmGiven{object: u, address: true, array: true, base: u, step: step, text: l.text(u)})
	case k == clang.CkUnaryOperator && len(kids) == 1 && ctx.firstTokenSpelling(u) == "&":
		o := unwrap(kids[0])
		inner := collectChildren(o)
		switch ok := clang.Clang_getCursorKind(o); {
		case isFunctionType(canonicalOf(o)):
			return symbol(clang.Clang_getCursorReferenced(o))
		case ok == clang.CkUnaryOperator && len(inner) == 1 && ctx.firstTokenSpelling(o) == "*":
			return l.pointer(unwrap(inner[0]), canonicalOf(inner[0]))
		case ok == clang.CkArraySubscriptExpr && len(inner) == 2:
			return l.indexed(inner[0], inner[1], clang.Clang_Type_getSizeOf(canonicalOf(o)), false)
		case ok == clang.CkDeclRefExpr, ok == clang.CkMemberRefExpr:
			return l.give(asmGiven{object: o, address: true, array: clang.IsArrayType(o), base: o, step: step, text: l.text(u)})
		}
	case k == clang.CkDeclRefExpr, k == clang.CkMemberRefExpr:
		if r := ownerRef(u); r.has {
			return l.give(asmGiven{key: r.key, disp: r.disp, base: u, step: step, text: r.disp})
		}
		return l.give(asmGiven{base: u, step: step, text: l.text(u)})
	case k == clang.CkBinaryOperator && len(kids) == 2:
		op := ctx.binOperator(u)
		at := canonicalOf(u)
		size := clang.Clang_Type_getSizeOf(clang.Clang_getPointeeType(at))
		if op == "+" && !clang.IsIntegerType(kids[0]) {
			return l.indexed(kids[0], kids[1], size, false)
		} else if op == "+" {
			return l.indexed(kids[1], kids[0], size, false)
		} else if op == "-" {
			return l.indexed(kids[0], kids[1], size, true)
		}
	case k == clang.CkCallExpr:
		if al := ctx.ownedResult(u); al.owned {
			l.refuse("an operand allocates '%s', which no variable holds", l.text(u))
		}
		return l.give(asmGiven{step: step, text: l.text(u)})
	}
	if l.hides(u) {
		l.refuse("it cannot be told which pointer '%s' is", l.text(u))
	}
	return l.give(asmGiven{step: step, text: l.text(u)})
}

func (l *asmLowering) indexed(base, index clang.CXCursor, step int64, minus bool) asm.Value {
	v := l.pointer(unwrap(base), canonicalOf(base))
	if v.Kind != asm.Given {
		l.refuse("an operand is an address in a function")
		return v
	}
	g := &l.given[v.Input]
	if step < 1 {
		step = 1
	}
	if n := constIntValue(index); n.known {
		if minus {
			n.value = -n.value
		}
		v.Offset += n.value * step
	} else if g.indexed || minus || v.Offset != 0 || g.step != step && !g.array {
		g.unplaced = true
	} else {
		g.index, g.indexed, g.step = index, true, step
	}
	return v
}

// placements gives the operands in every combination of places the compiler may choose.
func (l *asmLowering) placements() (all [][]asmPlace) {
	alternatives := 1
	for _, o := range l.operands {
		alternatives = max(alternatives, o.constraint.alternatives)
	}
	named := func(name string) int {
		for i, o := range l.operands[:l.outputs] {
			if name != "" && o.written.name == name {
				return i + 1
			}
		}
		return 0
	}
	for a := range alternatives {
		ways := [][]asmPlace{nil}
		for n := range l.operands {
			o := &l.operands[n]
			base := asmPlace{name: o.written.name, inOut: o.constraint.inOut, flag: o.constraint.flag,
				float: isFloatKind(canonicalOf(o.expr).Kind)}
			var places []asmPlace
			for _, c := range o.constraint.choices {
				if o.constraint.alternatives > 1 && c.alternative != a {
					continue
				}
				p := base
				p.address, p.early = c.address, c.early
				p.binding = asm.Binding{Class: c.class, Bits: o.bits, Reg: c.reg, File: c.file}
				p.match = c.match
				if c.matchName != "" {
					p.match = named(c.matchName)
				}
				if (c.match != 0 || c.matchName != "") && (o.output || p.match < 1 || p.match > l.outputs) {
					l.refuse("an operand is in the place of one that is not there")
					return nil
				}
				switch {
				case p.match != 0:
				case c.class == asm.Immediate:
					if !o.constant.known {
						if len(o.constraint.choices) == 1 {
							l.refuse("the constant '%s' is not known", l.text(o.expr))
							return nil
						}
						continue
					}
					p.binding.Known, p.binding.Value = true, o.constant.value
				case c.class == asm.InRegister && o.fixed != asm.NoReg:
					p.binding.Reg = o.fixed
				}
				if !slices.Contains(places, p) {
					places = append(places, p)
				}
			}
			if o.constraint.flag {
				places = []asmPlace{base}
			}
			var next [][]asmPlace
			for _, w := range ways {
				for _, p := range places {
					if p.match != 0 {
						m := w[p.match-1]
						if m.flag || m.inOut {
							l.refuse("an operand is in the place of one that has another value")
							return nil
						}
						p.binding.Class, p.binding.Reg, p.binding.File = m.binding.Class, m.binding.Reg, m.binding.File
						p.binding.Same = p.match
						if m.binding.Class == asm.InMemory && !l.sameText(n, p.match-1) {
							l.refuse("an operand is in the memory of another")
							return nil
						}
					}
					next = append(next, append(slices.Clone(w), p))
				}
			}
			if ways = next; len(ways) == 0 {
				l.refuse("no place is allowed for the operand '%s'", l.text(o.expr))
				return nil
			}
			if len(ways) > maxPlacements {
				l.refuse("its operands can be in too many places")
				return nil
			}
		}
		all = append(all, ways...)
	}
	for n, o := range l.operands {
		// % lets the compiler exchange two inputs. Where they are the same kind of value nothing changes.
		if o.constraint.commutative && (n+1 >= len(l.operands) || o.value.Kind != asm.Number ||
			l.operands[n+1].value.Kind != asm.Number) {
			l.refuse("the compiler may exchange '%s' with the next operand", l.text(o.expr))
		}
	}
	if len(all) > maxPlacements {
		l.refuse("its operands can be in too many places")
	}
	return all
}

func (l *asmLowering) sameText(a, b int) bool {
	return l.text(l.operands[a].expr) == l.text(l.operands[b].expr)
}

// lower gives what the statement does with its operands in the given places.
func (l *asmLowering) lower(source asm.Source, places []asmPlace) (body []*stmt) {
	program, err := readAssembly.program(source)
	if err != nil {
		l.refuse("%s", reasonOf(err))
		return nil
	}
	entry := asm.Entry{Registers: map[asm.Reg]asm.Value{}, Convention: l.conv}
	hold := func(n int, b asm.Binding, v asm.Value) {
		entry.Registers[asm.BoundReg(n)] = v
		if b.Reg != asm.NoReg && b.Class == asm.InRegister {
			if old, ok := entry.Registers[b.Reg]; ok && old != v {
				l.refuse("two operands are in one register")
			}
			entry.Registers[b.Reg] = v
		}
	}
	hidden := len(places)
	for n, p := range places {
		o := &l.operands[n]
		switch at := n; {
		case p.flag:
		case p.binding.Class == asm.InMemory:
			hold(n, p.binding, o.object)
			if p.inOut {
				hold(hidden, p.binding, o.object)
				hidden++
			}
		case p.match != 0:
			at = p.match - 1
			hold(at, p.binding, o.value)
			hold(n, p.binding, o.value)
		case !o.output:
			hold(n, p.binding, o.value)
		case p.inOut:
			hold(n, p.binding, o.value)
			hold(hidden, p.binding, o.value)
			hidden++
		}
	}
	l.sharedPlaces(program, places)
	l.systemCalls(program, places)
	summary := readAssembly.summary(program, entry)
	if len(summary.Refusals) > 0 {
		r := summary.Refusals[0]
		l.refuse("%s", reasonOf(&asm.Error{Line: r.Line, Text: r.Text, Reason: r.Reason}))
	}
	if summary.ChangesSystem {
		l.refuse("it changes a state of the machine that is not followed")
	}
	if l.problem != "" {
		return nil
	}
	l.memory, l.called, l.wrote, l.touched = false, false, map[int]bool{}, set[string]{}
	for _, g := range l.given {
		if g.address { // evaluating the operand has looked at its address
			l.touched["&"+g.text] = true
		}
	}
	for _, e := range summary.Events {
		if e.Maybe {
			s := &stmt{line: l.line, kind: stIf}
			l.event(e, places, &s.thenBody)
			if len(s.thenBody) > 0 {
				body = append(body, s)
			}
		} else {
			l.event(e, places, &body)
		}
	}
	l.results(summary, entry, places, &body)
	if !l.isBlock {
		l.undeclared(summary, places)
	}
	return body
}

// after gives the instructions that can run after one that holds; the last element is the end.
func after(p *asm.Program, holds func(*asm.Inst) bool) []bool {
	reached := make([]bool, len(p.Insts)+1)
	var walk func(i int)
	reach := func(i int) {
		if !reached[i] {
			reached[i] = true
			if i < len(p.Insts) {
				walk(i)
			}
		}
	}
	walk = func(i int) {
		e := &p.Insts[i].Effects
		if e.Flow != asm.Jump && e.Flow != asm.Return && e.Flow != asm.Stop {
			reach(i + 1)
		}
		if to, ok := p.Labels[e.Dest.Symbol]; ok && (e.Flow == asm.Jump || e.Flow == asm.Branch) {
			reach(to)
		}
	}
	for i := range p.Insts {
		if holds(&p.Insts[i]) {
			walk(i)
		}
	}
	return reached
}

// sharedPlaces finds an output that is written before the last use of an operand that the compiler may
// have put into the same register.
func (l *asmLowering) sharedPlaces(p *asm.Program, places []asmPlace) {
	for _, pair := range readAssembly.mayShare(places[:min(l.outputs, len(places))], places[min(l.outputs, len(places)):]) {
		in, out := &places[pair.with], &places[pair.output]
		if pair.always || in.binding.Class == asm.InMemory && !l.needsRegister(l.operands[pair.with].expr) {
			continue
		}
		is := func(place *asmPlace, n int) func(asm.RegUse) bool {
			return func(u asm.RegUse) bool {
				return u.Reg == asm.BoundReg(n) || place.binding.Class == asm.InRegister && u.Reg != asm.NoReg && u.Reg == place.binding.Reg
			}
		}
		late := after(p, func(i *asm.Inst) bool { return slices.ContainsFunc(i.Effects.Writes, is(out, pair.output)) })
		for i := range p.Insts {
			e := &p.Insts[i].Effects
			if late[i] && (slices.ContainsFunc(e.Reads, is(in, pair.with)) ||
				slices.ContainsFunc(e.Memory, func(a asm.Access) bool { return a.Mem.Bound == pair.with+1 })) {
				l.early = "'" + l.text(l.operands[pair.with].expr) + "' after it has written '" + l.text(l.operands[pair.output].expr) + "'"
				return
			}
		}
	}
}

// systemCalls refuses a text that relies on a register across a system call that may change it.
func (l *asmLowering) systemCalls(p *asm.Program, places []asmPlace) {
	enters := func(i *asm.Inst) bool { return i.Effects.Flow == asm.Syscall }
	if !slices.ContainsFunc(p.Insts, func(i asm.Inst) bool { return enters(&i) }) {
		return
	}
	lost, ok := readAssembly.systemCallLoses(l.target)
	if !ok {
		l.refuse("what a system call changes is not known for this target")
		return
	}
	if len(lost) == 0 {
		return
	}
	for n, place := range places {
		if place.binding.Class == asm.InRegister && place.binding.File != asm.General {
			l.refuse("'%s' is in a register that a system call may change", l.text(l.operands[n].expr))
		}
	}
	late := after(p, enters)
	for i := range p.Insts {
		for _, u := range p.Insts[i].Effects.Reads {
			if late[i] && slices.ContainsFunc(lost, func(x asm.RegUse) bool {
				return x.Reg == u.Reg && x.Low < u.Low+u.Bits && u.Low < x.Low+x.Bits
			}) {
				l.refuse("it uses a register after a system call that may have changed it")
			}
		}
	}
}

// needsRegister reports whether the address of an lvalue is made from a register other than that of
// the stack: not so for a variable and its members.
func (l *asmLowering) needsRegister(e clang.CXCursor) bool {
	o, whole := root(e)
	if !whole {
		return true
	}
	for u := unwrap(e); clang.Clang_getCursorKind(u) != clang.CkDeclRefExpr; {
		kids := collectChildren(u)
		if clang.Clang_getCursorKind(u) == clang.CkArraySubscriptExpr && !constIntValue(kids[1]).known {
			return true
		}
		u = unwrap(kids[0])
	}
	return clang.IsArrayType(o) && canonicalOf(o).Kind != clang.TyConstantArray
}

func (l *asmLowering) event(e asm.Event, places []asmPlace, outp *[]*stmt) {
	switch e.Kind {
	case asm.Uses:
		l.uses(e, places, outp)
	case asm.Stores:
		l.stores(e, outp)
	case asm.Calls:
		l.calls(e, outp)
	case asm.Leaves:
		// the labels are the last operands
		first := len(places)
		for _, p := range places {
			if p.inOut {
				first++
			}
			if p.binding.Class == asm.InRegister && p.inOut || p.flag {
				l.refuse("it has outputs in registers and can go to a label")
			}
		}
		for _, p := range places[:l.outputs] {
			if p.binding.Class != asm.InMemory {
				l.refuse("it has outputs in registers and can go to a label")
			}
		}
		n := e.Label - first
		if n < 0 || n >= len(l.labels) {
			l.refuse("it goes to a label that is not known")
			return
		}
		if len(l.ctx.prog.counted) > 0 {
			l.refuse("it goes to a label, which the check of reference counts does not follow")
		}
		back := ""
		if has(l.ctx.gotoBackwardLines, l.line) {
			back = "@backward"
		}
		*outp = append(*outp, emit(ikGoto, l.line, l.labels[n], back, 0, "", "", 0, "", 0))
	case asm.EntersKernel:
		l.memory = true
		for _, a := range e.Args {
			if a.Kind != asm.Number {
				l.refuse("it calls the system with something that may be a pointer")
			}
		}
	case asm.NeverReturns:
		*outp = append(*outp, emit(ikNoReturn, l.line, "", "", 0, "", "", 0, "", 0))
	default:
		l.refuse("it does something that is not known")
	}
}

func (ctx *fnCtx) followsAny() bool {
	for _, tracked := range ctx.tracked {
		if tracked {
			return true
		}
	}
	return len(ctx.incomingPtrs) > 0
}

// isNumbers reports whether a type is a number or an array of numbers.
func isNumbers(t clang.CXType) bool {
	for t.Kind == clang.TyConstantArray || t.Kind == clang.TyIncompleteArray {
		t = clang.Clang_getCanonicalType(clang.Clang_getArrayElementType(t))
	}
	return isNumberKind(t.Kind)
}

// followedPart gives a followed object that is a member or an element of the one a key names.
func (ctx *fnCtx) followedPart(key string) bool {
	for k, tracked := range ctx.tracked {
		if tracked && key != "" && strings.HasPrefix(k, key+"::") {
			return true
		}
	}
	return false
}

func (l *asmLowering) uses(e asm.Event, places []asmPlace, outp *[]*stmt) {
	ctx := l.ctx
	switch e.On.Kind {
	case asm.Given, asm.Loaded:
	case asm.Address:
		v, ok := ctx.symbol(e.On.Symbol)
		l.pointers = l.pointers || !ok || !isNumbers(canonicalOf(v))
		switch {
		case e.Write:
			l.refuse("it writes to '%s', which is not an operand", e.On.Symbol)
		case !ok || clang.Clang_getCursorKind(v) != clang.CkVarDecl:
			l.refuse("it reads '%s', which is not declared here", e.On.Symbol)
		case clang.Clang_isConstQualifiedType(canonicalOf(v)) == 0:
			l.readsBeside(clang.Spelling(v))
		}
		return
	default:
		l.refuse("it uses memory at an address that is not followed")
		return
	}
	g := &l.given[e.On.Input]
	loaded := e.On.Kind == asm.Loaded
	on := e.On
	if loaded && g.address {
		// what the object holds is a pointer
		if v := l.pointerIn(g); v != nil {
			g, on = v, asm.Value{Kind: asm.Given}
		} else if l.holdsFollowed(g) {
			l.refuse("it uses memory through something that '%s' holds", g.text)
			return
		}
	} else if loaded && ctx.followedPart(g.key) {
		l.refuse("it uses memory through something that '%s' leads to", g.text)
		return
	}
	l.touch(g, on, e.Bytes, e.Maybe, outp)
	if e.Read && g.text != aString && !l.isOperand(e.On, e.Bytes, places, false) && !l.wrote[e.On.Input] {
		l.readsBeside(g.text)
	}
	if e.Write && !e.Maybe && !loaded && l.isOperand(e.On, e.Bytes, places, true) {
		l.wrote[e.On.Input] = true
	}
	if g.address && !loaded && e.Read {
		if o := g.object; clang.Clang_getCursorKind(o) == clang.CkDeclRefExpr {
			ctx.scanInit(o, outp)
		}
	}
	if !e.Write {
		return
	}
	if !l.isOperand(e.On, e.Bytes, places, true) {
		l.memory = true
	}
	if g.address && !loaded {
		l.overwrite(g.object, outp)
	} else {
		l.writtenThrough(g, outp)
	}
}

// pointerIn is the pointer in the object a given address leads to, if the object is one that has a name.
func (l *asmLowering) pointerIn(g *asmGiven) *asmGiven {
	if g.array || canonicalOf(g.object).Kind != clang.TyPointer {
		return nil
	}
	r := ownerRef(g.object)
	if !r.has {
		return nil
	}
	return &asmGiven{key: r.key, disp: r.disp, base: g.object, step: 1, unplaced: true, text: r.disp}
}

// holdsFollowed reports whether an object is or has a pointer that is followed.
func (l *asmLowering) holdsFollowed(g *asmGiven) bool {
	r := ownerRef(g.object)
	if p := l.throughVariable(g.object); !r.has && p.has {
		return l.ctx.followedPart(p.key)
	}
	return !r.has && l.hides(g.object) || r.has && (l.ctx.tracked[r.key] || has(l.ctx.incomingPtrs, r.key) || l.ctx.followedPart(r.key))
}

const aString = "a string"

func (l *asmLowering) readsBeside(what string) {
	if what = "'" + what + "'"; !slices.Contains(l.reads, what) {
		l.reads = append(l.reads, what)
	}
}

// isOperand reports whether the compiler knows from the operands in memory that the statement writes, or
// reads, what is there.
func (l *asmLowering) isOperand(v asm.Value, bytes int, places []asmPlace, write bool) bool {
	if v.Kind != asm.Given {
		return false
	}
	for n, p := range places {
		if p.binding.Class != asm.InMemory || write && n >= l.outputs || !write && n < l.outputs && !p.inOut {
			continue
		}
		o := &l.operands[n]
		if o.object.Input == v.Input {
			return true
		}
		// `"m"(*p)` declares what is accessed through `"r"(p)`
		if o.located && l.samePlace(&l.given[o.at.Input], &l.given[v.Input]) {
			whole := clang.IsArrayType(unwrap(o.expr)) || canonicalOf(o.expr).Kind == clang.TyConstantArray ||
				canonicalOf(o.expr).Kind == clang.TyIncompleteArray || canonicalOf(o.expr).Kind == clang.TyVariableArray
			if !v.OffsetKnown && whole || v.OffsetKnown && o.at.OffsetKnown && v.Offset >= o.at.Offset &&
				(o.bits == 0 || v.Offset+int64(bytes) <= o.at.Offset+int64(o.bits/8)) {
				return true
			}
		}
	}
	return false
}

func (l *asmLowering) samePlace(a, b *asmGiven) bool {
	return !a.unplaced && !b.unplaced && a.indexed == b.indexed && (!a.indexed || a.step == b.step && l.text(a.index) == l.text(b.index)) &&
		a.address == b.address && (a.key != "" && a.key == b.key || a.key == "" && b.key == "" && a.text != "" && a.text == b.text)
}

// isDereference tells *p from the other operators by the types: in a macro the tokens do not say it.
func isDereference(u clang.CXCursor) bool {
	kids := collectChildren(u)
	if clang.Clang_getCursorKind(u) != clang.CkUnaryOperator || len(kids) != 1 {
		return false
	}
	t := canonicalOf(kids[0])
	if clang.IsArrayType(kids[0]) {
		return !isPointerTo(canonicalOf(u), t)
	}
	return t.Kind == clang.TyPointer && clang.Clang_equalTypes(clang.Clang_getCanonicalType(clang.Clang_getPointeeType(t)), canonicalOf(u)) != 0
}

func isPointerTo(t, to clang.CXType) bool {
	return t.Kind == clang.TyPointer && clang.Clang_equalTypes(clang.Clang_getCanonicalType(clang.Clang_getPointeeType(t)), to) != 0
}

// location gives what an lvalue is at in terms of the pointer or the array it is reached through.
func (l *asmLowering) location(e clang.CXCursor) (v asm.Value, ok bool) {
	u := unwrap(e)
	kids := collectChildren(u)
	switch k := clang.Clang_getCursorKind(u); {
	case isDereference(u):
		v = l.pointer(unwrap(kids[0]), canonicalOf(kids[0]))
	case k == clang.CkArraySubscriptExpr && len(kids) == 2:
		base, index := kids[0], kids[1]
		if clang.IsIntegerType(base) {
			base, index = index, base
		}
		step := clang.Clang_Type_getSizeOf(canonicalOf(u))
		if n := constIntValue(index); n.known && clang.IsArrayType(unwrap(base)) {
			if v, ok = l.location(base); ok {
				v.Offset += n.value * step
				return v, true
			}
		}
		v = l.indexed(base, index, step, false)
	case k == clang.CkMemberRefExpr && len(kids) > 0:
		field := clang.Clang_Cursor_getOffsetOfField(clang.Clang_getCursorReferenced(u))
		if field < 0 {
			return v, false
		}
		if canonicalOf(kids[0]).Kind == clang.TyPointer {
			v = l.pointer(unwrap(kids[0]), canonicalOf(kids[0]))
		} else if v, ok = l.location(kids[0]); !ok {
			return v, false
		}
		v.Offset += field / 8
	default:
		return v, false
	}
	return v, v.Kind == asm.Given
}

// reach evaluates an operand. Beside what an expression of C does, memory that is reached through a
// cast or with an offset is checked in its whole size.
func (l *asmLowering) reach(e clang.CXCursor, outp *[]*stmt) (v asm.Value, ok bool) {
	before := len(*outp)
	l.ctx.scanDerefs(e, outp)
	if v, ok = l.location(e); !ok {
		return v, ok
	}
	g := &l.given[v.Input]
	if g.address && !g.array {
		return v, ok
	}
	seen := (*outp)[before:]
	saw := func(kind instrKind) bool {
		return slices.ContainsFunc(seen, func(s *stmt) bool { return s.kind == stInstr && s.ik == kind })
	}
	index := saw(ikIndex)
	if !g.address && !slices.ContainsFunc(seen, func(s *stmt) bool {
		return s.kind == stInstr && (s.ik == ikDeref || s.ik == ikUse) && s.aKey == g.key
	}) {
		l.dereference(g, outp)
	}
	size := clang.Clang_Type_getSizeOf(canonicalOf(e))
	if index && (g.indexed || g.unplaced || !v.OffsetKnown || size <= l.elementOf(g)) || size <= 0 {
		return v, ok
	}
	l.bounds(g, v, int(size), outp)
	return v, ok
}

// touch is an access through a pointer.
func (l *asmLowering) touch(g *asmGiven, on asm.Value, bytes int, maybe bool, outp *[]*stmt) {
	what := g.key
	if g.address {
		what = "&" + g.text
	}
	again := has(l.touched, what)
	if !maybe {
		l.touched[what] = true
	}
	known := on.Kind == asm.Given && on.OffsetKnown && bytes > 0
	if g.address && !again {
		l.reach(g.object, outp)
	}
	if g.address && !g.array {
		size := clang.Clang_Type_getSizeOf(canonicalOf(g.object))
		if !known || on.Offset < 0 || on.Offset+int64(bytes) > size {
			l.refuse("it uses memory outside of '%s', or at a place in it that is not known", g.text)
		}
		return
	}
	if !again {
		l.dereference(g, outp)
	}
	l.bounds(g, on, bytes, outp)
}

func (l *asmLowering) dereference(g *asmGiven, outp *[]*stmt) {
	switch {
	case g.address, g.key == "":
	case strings.Contains(g.key, "::") && l.ctx.tracked[g.key]:
		*outp = append(*outp, emit(ikUse, l.line, g.disp, "", 0, g.key, "", 0, "", 0))
	default:
		*outp = append(*outp, emit(ikDeref, l.line, g.disp, "", 0, g.key, "", 0, "", 0))
	}
}

// pointedBy is the expression that names the buffer a pointer leads into.
func (g *asmGiven) pointedBy() clang.CXCursor {
	if g.address {
		return g.object
	}
	return g.base
}

// elementOf is the size of what an index into the buffer counts.
func (l *asmLowering) elementOf(g *asmGiven) int64 {
	if g.key == "" && !g.address {
		return g.step
	}
	base := g.pointedBy()
	if clang.IsArrayType(base) {
		return clang.Clang_Type_getSizeOf(clang.Clang_getArrayElementType(canonicalOf(base)))
	}
	if t := canonicalOf(base); t.Kind == clang.TyPointer {
		if size := clang.Clang_Type_getSizeOf(clang.Clang_getPointeeType(t)); size > 0 {
			return size
		}
	}
	return g.step
}

// bounds checks an access against the size of the buffer.
func (l *asmLowering) bounds(g *asmGiven, on asm.Value, bytes int, outp *[]*stmt) {
	ctx := l.ctx
	known := on.Kind == asm.Given && on.OffsetKnown && bytes > 0
	count, symbol, symbolOff := -1, "", 0
	base, element := g.pointedBy(), l.elementOf(g)
	if g.key != "" || g.address {
		count, symbol, symbolOff = ctx.bufferOf(base)
	}
	anywhere := func() {
		*outp = append(*outp, emit(ikIndex, l.line, "an offset from "+g.text, "", count, "", symbol, 0, "", symbolOff))
	}
	switch {
	case !known || g.unplaced || element < 1:
		anywhere()
	case g.indexed:
		if on.Offset < 0 || on.Offset+int64(bytes) > g.step || g.step != element {
			anywhere()
			return
		}
		ctx.emitIndexSink(base, g.index, l.line, outp)
	default:
		first, last := floorDiv(on.Offset, element), floorDiv(on.Offset+int64(bytes)-1, element)
		if first == 0 && last == 0 {
			return
		}
		ctx.constantIndex(base, int(first), l.line, outp)
		if last != first {
			ctx.constantIndex(base, int(last), l.line, outp)
		}
	}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

// writtenThrough: memory changes that has no name here.
func (l *asmLowering) writtenThrough(g *asmGiven, outp *[]*stmt) {
	ctx := l.ctx
	if ctx.followedPart(g.key) || g.address && l.holdsFollowed(g) {
		l.refuse("it writes to the object of '%s', a member of which is followed", g.text)
	}
	if has(ctx.ownsOutParams, g.key) {
		l.refuse("it writes through '%s', which hands an object to the caller", g.text)
	}
	if at, ok := ctx.addrOf[g.key]; ok {
		if ctx.tracked[at.key] {
			l.refuse("it writes to '%s' through '%s'", at.disp, g.text)
		}
		*outp = append(*outp, emit(ikTaint, l.line, at.disp, "", 0, at.key, "", 0, "", 0))
	}
	ctx.addrTakenWritten(l.line, outp)
	seen := set[string]{}
	var fields func(c clang.CXCursor)
	fields = func(c clang.CXCursor) {
		if clang.Clang_getCursorKind(c) == clang.CkMemberRefExpr {
			if t := ctx.scalarTerm(c); t.ok && !has(seen, t.key) {
				seen[t.key] = true
				*outp = append(*outp, emit(ikTaint, l.line, t.disp, "", 0, t.key, "", 0, "", 0))
			}
		}
		for _, kid := range collectChildren(c) {
			fields(kid)
		}
	}
	fields(ctx.body)
}

// overwrite: an lvalue gets a content that is no pointer. A Stores event follows where it is one.
func (l *asmLowering) overwrite(target clang.CXCursor, outp *[]*stmt) {
	l.assign(target, asm.Value{Kind: asm.Number}, outp)
}

func (l *asmLowering) stores(e asm.Event, outp *[]*stmt) {
	if e.On.Kind == asm.Given && l.given[e.On.Input].address && !l.given[e.On.Input].array {
		if e.Stored.Kind == asm.Given && e.Stored.Input == e.On.Input && e.Maybe {
			return // the register of the address, which cannot be told from what is stored
		}
		l.assign(l.given[e.On.Input].object, e.Stored, outp)
		return
	}
	switch e.Stored.Kind {
	case asm.Number, asm.Address:
	case asm.Given:
		if e.On.Kind == asm.Given && e.On.Input == e.Stored.Input && e.Maybe {
			return
		}
		g := &l.given[e.Stored.Input]
		if l.escapes(g, outp) {
			return
		}
		if len(l.ctx.curKept) > 0 {
			l.refuse("it stores '%s' in a function with parameters declared @borrows or @unique", g.text)
		}
		if g.key != "" && l.ctx.tracked[g.key] {
			*outp = append(*outp, emit(ikEscape, l.line, g.disp, "", 0, g.key, "", 0, "", 0))
		} else if g.address {
			l.refuse("it stores the address of '%s'", g.text)
		}
	case asm.Loaded:
		if g := &l.given[e.Stored.Input]; l.leadsToFollowed(g) {
			l.refuse("it stores something that was read through '%s'", g.text)
		}
	default:
		l.refuse("it stores something that may be a pointer")
	}
}

// escapes reports a pointer that the function may not keep and that is put where it outlives the call.
func (l *asmLowering) escapes(g *asmGiven, outp *[]*stmt) bool {
	kept, ok := l.ctx.curKept[g.key]
	if ok {
		borrow := 0
		if kept.borrow {
			borrow = 1
		}
		*outp = append(*outp, emit(ikUniqueEscape, l.line, g.disp, kept.param, 0, "", "", borrow, "", 0))
	}
	return ok
}

// leadsToFollowed reports whether what is read through a pointer can be an object that is followed.
func (l *asmLowering) leadsToFollowed(g *asmGiven) bool {
	return g.address && l.holdsFollowed(g) || l.ctx.followedPart(g.key) || has(l.ctx.addrOf, g.key)
}

// results gives the outputs in registers what is in them at the end.
func (l *asmLowering) results(s asm.Summary, entry asm.Entry, places []asmPlace, outp *[]*stmt) {
	if slices.ContainsFunc(s.Events, func(e asm.Event) bool { return e.Kind == asm.NeverReturns && !e.Maybe }) {
		return
	}
	written := map[string]bool{}
	for n, p := range places[:min(l.outputs, len(places))] {
		if p.binding.Class == asm.InMemory {
			continue
		}
		o := &l.operands[n]
		value, ok := asm.Value{Kind: asm.Number}, true
		if !p.flag {
			value, ok = s.Exit[asm.BoundReg(n)]
			if p.binding.Reg != asm.NoReg {
				value, ok = s.Exit[p.binding.Reg]
			}
			if !ok {
				value, ok = entry.Registers[asm.BoundReg(n)]
			}
		}
		if !ok {
			l.refuse("the output '%s' is never written", l.text(o.expr))
			return
		}
		if value.Kind == asm.Given && written[l.given[value.Input].key] {
			l.refuse("the output '%s' is an operand that another output replaces", l.text(o.expr))
			return
		}
		if l.called { // the place was looked at before the call
			l.reach(o.expr, outp)
		}
		l.assign(o.expr, value, outp)
		if r := ownerRef(o.expr); r.has {
			written[r.key] = true
		}
	}
}

// assign gives an lvalue a value.
func (l *asmLowering) assign(target clang.CXCursor, v asm.Value, outp *[]*stmt) {
	ctx, u := l.ctx, unwrap(target)
	t := canonicalOf(target)
	at := ownerRef(u)
	if to := ctx.addrStoreTarget(u); to.has {
		at = to
	}
	size := clang.Clang_Type_getSizeOf(t)
	holdsPointer := t.Kind == clang.TyPointer || !isNumberKind(t.Kind) || size >= 8 && !isFloatKind(t.Kind)
	if !isNumberKind(t.Kind) && t.Kind != clang.TyPointer && l.hidesPart(u, at) {
		l.refuse("it writes to '%s', a part of which is followed", l.text(u))
		return
	}
	if at.has {
		if t.Kind == clang.TyPointer {
			delete(ctx.bufSizeSym, at.key)
			delete(ctx.addrOf, at.key)
			delete(ctx.dynType, at.key)
			delete(ctx.newClass, at.key)
			if ctx.followedPart(at.key) || has(ctx.ownsOutParams, at.key) {
				l.refuse("it changes '%s', through which another object is followed", at.disp)
				return
			}
		}
		if has(ctx.uninitLocals, at.key) {
			*outp = append(*outp, emit(ikInitWrite, l.line, at.disp, "", 0, at.key, "", 0, "", 0))
		}
		if isNumberKind(t.Kind) {
			*outp = append(*outp, emit(ikTaint, l.line, at.disp, "", 0, at.key, "", 0, "", 0))
		}
	}
	if clang.Clang_getCursorKind(u) != clang.CkDeclRefExpr {
		ctx.addrTakenWritten(l.line, outp)
	}
	if !holdsPointer {
		return
	}
	plain := at.has && !strings.Contains(at.key, "::")
	unknown := func() { // it holds nothing that is followed
		if !at.has || !ctx.tracked[at.key] {
			return
		}
		if !plain {
			l.refuse("it overwrites '%s', which is followed", at.disp)
			return
		}
		*outp = append(*outp, emit(ikRebind, l.line, at.disp, "", 0, at.key, "", 0, "", 0))
	}
	switch v.Kind {
	case asm.Number, asm.Address:
		unknown()
		return
	case asm.Loaded:
		g := &l.given[v.Input]
		if l.leadsToFollowed(g) {
			l.refuse("'%s' gets something that was read through '%s'", l.text(u), g.text)
			return
		}
		unknown()
		return
	case asm.Given:
	default:
		if slices.ContainsFunc(l.given, func(g asmGiven) bool { return g.key != "" || g.address }) ||
			(l.called || l.pointers) && ctx.followsAny() {
			l.refuse("what '%s' gets is not known", l.text(u))
			return
		}
		unknown()
		return
	}
	g := &l.given[v.Input]
	if at.has && g.key == at.key && v.OffsetKnown && v.Offset == 0 && !g.indexed && !g.unplaced {
		return // it keeps its value
	}
	if automatic := plain && has(ctx.uqLocals, at.key); len(ctx.curKept) > 0 && !automatic {
		if !l.escapes(g, outp) {
			l.refuse("it stores '%s' in a function with parameters declared @borrows or @unique", g.text)
		}
		return
	} else if kept, ok := ctx.curKept[g.key]; ok && !has(ctx.curKept, at.key) {
		if t.Kind != clang.TyPointer {
			l.refuse("it puts '%s', which the function may not keep, into a number", g.text)
			return
		}
		put(&ctx.asmKept, at.key, kept)
		put(&ctx.curKept, at.key, kept)
	}
	whole := v.OffsetKnown && v.Offset == 0 && !g.indexed && !g.unplaced
	local := g.address && ctx.pointsHere(g.object) || g.key != "" && has(ctx.localAddrVars, g.key)
	switch {
	case !plain:
		if g.key != "" && ctx.tracked[g.key] {
			if at.has && ctx.tracked[at.key] || ctx.handsOut(u) {
				l.refuse("it stores '%s' in '%s'", g.text, l.text(u))
				return
			}
			*outp = append(*outp, emit(ikEscape, l.line, g.disp, "", 0, g.key, "", 0, "", 0))
		} else {
			unknown()
			if local {
				l.refuse("it stores the address of '%s'", g.text)
			}
		}
	case local:
		unknown()
		*outp = append(*outp, emit(ikLocalAddr, l.line, at.disp, "", 0, at.key, "", 0, "", 0))
		incl(&ctx.localAddrVars, at.key)
	case g.address && !l.isGlobal(g.object):
		l.refuse("'%s' gets an address in '%s'", at.disp, g.text)
	case g.key != "" && ctx.tracked[g.key] && whole:
		*outp = append(*outp, emit(ikCopy, l.line, at.disp, g.disp, 0, at.key, g.key, 0, "", 0))
		put(&ctx.tracked, at.key, true)
	case g.key != "" && ctx.tracked[g.key]:
		by := offsetUnknown
		if size := clang.Clang_Type_getSizeOf(clang.Clang_getPointeeType(canonicalOf(g.base))); v.OffsetKnown &&
			!g.indexed && !g.unplaced && size > 0 && v.Offset%size == 0 {
			by = int(v.Offset / size)
		}
		*outp = append(*outp, emit(ikInterior, l.line, at.disp, g.disp, by, at.key, g.key, 0, "", 0))
		put(&ctx.tracked, at.key, true)
	default:
		unknown()
	}
}

// hidesPart reports whether a part of an object that is no scalar is followed.
func (l *asmLowering) hidesPart(u clang.CXCursor, at tHasKeyDisp) bool {
	if r := l.throughVariable(u); !at.has && r.has {
		return l.ctx.followedPart(r.key) || has(l.ctx.ownsOutParams, r.key)
	}
	return !at.has && l.hides(u) || at.has && (l.ctx.tracked[at.key] || l.ctx.followedPart(at.key) || has(l.ctx.raiiVars, at.key))
}

// throughVariable is the variable that holds the pointer in `*(T *)p`: what is meant is the object it
// points to, and not the variable.
func (l *asmLowering) throughVariable(u clang.CXCursor) (none tHasKeyDisp) {
	kids := collectChildren(u)
	if clang.Clang_getCursorKind(u) != clang.CkUnaryOperator || len(kids) != 1 || l.ctx.firstTokenSpelling(u) != "*" {
		return none
	}
	if p := unwrap(kids[0]); clang.Clang_getCursorKind(p) == clang.CkDeclRefExpr && canonicalOf(p).Kind == clang.TyPointer {
		return ownerRef(p)
	}
	return none
}

// root is the variable that an lvalue is a part of without going through a pointer.
func root(o clang.CXCursor) (clang.CXCursor, bool) {
	for range 16 {
		o = unwrap(o)
		kids := collectChildren(o)
		switch clang.Clang_getCursorKind(o) {
		case clang.CkDeclRefExpr:
			return o, canonicalOf(clang.Clang_getCursorReferenced(o)).Kind != clang.TyLValueReference
		case clang.CkMemberRefExpr, clang.CkArraySubscriptExpr:
			if len(kids) == 0 || canonicalOf(unwrap(kids[0])).Kind == clang.TyPointer {
				return o, false
			}
			o = kids[0]
		default:
			return o, false
		}
	}
	return o, false
}

// pointsHere reports whether an object is in the frame of this function.
func (ctx *fnCtx) pointsHere(o clang.CXCursor) bool {
	r, ok := root(o)
	d := clang.Clang_getCursorReferenced(r)
	return ok && (clang.Clang_getCursorKind(d) == clang.CkParmDecl ||
		has(ctx.localVars, clang.ReferencedUsr(r)) || has(ctx.localArrayVars, clang.ReferencedUsr(r)))
}

func (l *asmLowering) isGlobal(o clang.CXCursor) bool {
	r, ok := root(o)
	return ok && !l.ctx.pointsHere(r) && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(r)) == clang.CkVarDecl
}

// symbol finds what is declared under the name of a symbol.
func (ctx *fnCtx) symbol(name string) (clang.CXCursor, bool) {
	if ctx.symbols == nil {
		ctx.symbols = map[string]clang.CXCursor{}
		visitChildren(clang.Clang_getTranslationUnitCursor(ctx.tu), func(c, _ clang.CXCursor, _ any) clang.CXChildVisitResult {
			switch k := clang.Clang_getCursorKind(c); {
			case isFuncContainer(c):
				return clang.CvrRecurse
			case k == clang.CkFunctionDecl, k == clang.CkVarDecl:
				ctx.symbols[clang.Clang_Cursor_getMangling(c)] = c
			}
			return clang.CvrContinue
		}, nil)
	}
	name, _, _ = strings.Cut(name, "@PLT")
	c, ok := ctx.symbols[name]
	return c, ok
}

func (l *asmLowering) calls(e asm.Event, outp *[]*stmt) {
	ctx := l.ctx
	l.memory, l.called = true, true
	clear(l.touched)
	name := e.Callee
	if name == "" && e.On.Kind == asm.Address && e.On.OffsetKnown && e.On.Offset == 0 {
		name = e.On.Symbol
	}
	if name == "" {
		l.refuse("which function it calls is not known")
		return
	}
	f, ok := ctx.symbol(name)
	if !ok || clang.Clang_getCursorKind(f) != clang.CkFunctionDecl {
		l.refuse("it calls '%s', which is not declared here", name)
		return
	}
	callee := clang.Spelling(f)
	if label := ctx.labels[clang.Usr(f)]; label != nil && label.problem != "" {
		l.refuse("it calls '%s', and %s", callee, label.problem)
		return
	}
	if !hasCName(&asmLabel{usr: clang.Usr(f), name: callee}) && clang.Clang_Cursor_getStorageClass(f) != clang.ScStatic {
		l.refuse("it calls '%s', which is not a function of C", callee)
		return
	}
	spelling := clang.Clang_getTypeSpelling(clang.Clang_getCursorType(f))
	params := slices.DeleteFunc(collectChildren(f), func(c clang.CXCursor) bool { return clang.Clang_getCursorKind(c) != clang.CkParmDecl })
	result := clang.Clang_getCanonicalType(clang.Clang_getCursorResultType(f)).Kind
	if !plainArguments(f) || strings.Contains(spelling, "...") || strings.HasSuffix(spelling, "()") && !ctx.isCpp ||
		len(params) > len(l.conv.Ints) || len(params) > len(e.Args) || result != tyVoid && result != clang.TyPointer && !isNumberKind(result) {
		l.refuse("it calls '%s', whose arguments are not all in registers", callee)
		return
	}
	arguments := []string{instrKindNames[ikFree], instrKindNames[ikMove], instrKindNames[ikAdopt], instrKindNames[ikUse]}
	for _, known := range ctx.contractsOf(callee) {
		kind, rest, _ := strings.Cut(known, " ")
		if _, part, _ := strings.Cut(rest, " "); !slices.Contains(arguments, kind) || part != "" {
			l.refuse("it calls '%s', and what that does beside its arguments is not followed from here", callee)
			return
		}
	}
	if has(ctx.ownsOut, callee) || has(ctx.requiresLockByCallee, callee) || has(ctx.acquiresExprs, callee) || has(ctx.releasesExprs, callee) {
		l.refuse("it calls '%s', and what that does beside its arguments is not followed from here", callee)
		return
	}
	kind := ckKnown
	for i, p := range params {
		if t := canonicalOf(p); isNumberKind(t.Kind) && clang.Clang_Type_getSizeOf(t) < 8 {
			continue
		}
		if how, ok := l.argument(e.Args[i], callee, i, outp); ok {
			kind = max(kind, how)
		}
		if l.problem != "" {
			return
		}
	}
	ctx.addEdge(f, f, callee, l.line, kind, 0)
	ctx.addrTakenWritten(l.line, outp)
	if ctx.functionMayThrow(f) {
		*outp = append(*outp, emit(ikMayThrow, l.line, callee, "", 0, "", "", 0, "", 0))
	}
}

// argument hands a value to a function, as a call in C does.
func (l *asmLowering) argument(v asm.Value, callee string, pos int, outp *[]*stmt) (kind callKind, handed bool) {
	ctx := l.ctx
	contract := ctx.argContract(callee, pos)
	releases := contract.has && contract.instr == ikFree || has(ctx.deallocators, callee) && pos == 0
	switch v.Kind {
	case asm.Number:
		if releases && !(v.OffsetKnown && v.Offset == 0) {
			l.refuse("it gives '%s' a number to release", callee)
		}
		return ckKnown, false
	case asm.Address, asm.Frame:
		if releases || contract.has && contract.instr != ikUse {
			l.refuse("it gives '%s' an object that is not allocated", callee)
		}
		return ckKnown, false
	case asm.Given:
	default:
		l.refuse("what it gives '%s' is not known", callee)
		return ckKnown, false
	}
	g := &l.given[v.Input]
	key, disp := g.key, g.disp
	if g.address || key == "" {
		if releases || contract.has && contract.instr != ikUse {
			l.refuse("it gives '%s' the pointer '%s', which no variable holds", callee, g.text)
		} else if g.address && l.holdsFollowed(g) {
			l.refuse("it gives '%s' the address of '%s', which is followed", callee, g.text)
		}
		return ckKnown, false
	}
	if len(ctx.curKept) > 0 && !(contract.has && contract.instr == ikUse) && !has(knownBorrowFns, callee) {
		l.refuse("it gives '%s' to '%s' in a function with parameters declared @borrows or @unique", g.text, callee)
		return ckKnown, false
	}
	if !ctx.tracked[key] {
		switch {
		case has(ctx.incomingPtrs, key) && contract.has && contract.instr != ikUse:
			*outp = append(*outp, emit(contract.instr, l.line, disp, "", 0, key, "", 0, "", 0))
			return ckContracted, true
		case has(ctx.incomingPtrs, key) && releases:
			*outp = append(*outp, emit(ikFree, l.line, disp, callee, 0, key, "", 0, "", 0))
			return ckKnown, true
		case releases:
			*outp = append(*outp, emit(ikUnaccountedFree, l.line, disp, "", 0, key, "", 0, "", 0))
			return ckKnown, true
		}
		return ckKnown, false
	}
	if !v.OffsetKnown || v.Offset != 0 || g.indexed || g.unplaced {
		inner := fmt.Sprintf("%s::@asm%d:%d", key, l.line, pos)
		*outp = append(*outp, emit(ikInterior, l.line, g.text, disp, offsetUnknown, inner, key, 0, "", 0))
		key, disp = inner, g.text
	}
	by := func(ik instrKind, callee string) {
		*outp = append(*outp, emit(ik, l.line, disp, callee, 0, key, "", 0, "", 0))
	}
	switch {
	case contract.has:
		by(contract.instr, "")
		return ckContracted, true
	case releases:
		by(ikFree, callee)
		return ckKnown, true
	case has(knownBorrowFns, callee):
		by(ikUse, "")
		return ckKnown, true
	}
	escapes := ikEscapeCall
	if has(ctx.bodyFreesParam[callee], pos) {
		escapes = ikEscapeCallFrees
	}
	*outp = append(*outp, emit(escapes, l.line, disp, callee, pos, key, ctx.calleeParamName(callee, pos), 0, "", 0))
	return ckUncontracted, true
}

// undeclared collects what the statement changes and does not say.
func (l *asmLowering) undeclared(s asm.Summary, places []asmPlace) {
	add := func(what string) {
		if !slices.Contains(l.changed, what) {
			l.changed = append(l.changed, what)
		}
	}
	declared := slices.Clone(l.clobbers.regs)
	for _, p := range places[:min(l.outputs, len(places))] {
		if p.binding.Class == asm.InRegister && p.binding.Reg != asm.NoReg {
			declared = append(declared, asm.RegUse{Reg: p.binding.Reg, Bits: 1 << 16})
		}
	}
	changed := slices.Clone(s.Changed)
	if i := slices.Index(changed, asm.RegUse{}); i >= 0 {
		changed = append(slices.Delete(changed, i, i+1), readAssembly.lost(l.target)...)
	}
	for _, c := range changed {
		if _, bound := c.Reg.Bound(); !bound {
			if name := readAssembly.name(l.target, c.Reg); strings.Contains(name, " ") { // a state without a name
				l.refuse("it changes %s, which no clobber declares", name)
				continue
			}
		}
		if n, ok := c.Reg.Bound(); ok {
			if n >= l.outputs && (n >= len(places) || places[n].match == 0) && n < len(l.operands) {
				add("the register of the input '" + l.text(l.operands[n].expr) + "'")
			}
			continue
		}
		if !slices.ContainsFunc(declared, func(d asm.RegUse) bool {
			return d.Reg == c.Reg && d.Low <= c.Low && d.Low+d.Bits >= c.Low+c.Bits
		}) {
			add(readAssembly.name(l.target, c.Reg))
		}
	}
	// the compilers take the flags of x86 as changed by every statement
	if s.ChangesFlags && !l.clobbers.flags && l.target.Arch != asm.X8664 {
		add("the flags (cc)")
	}
	if l.memory && !l.clobbers.memory {
		add("memory")
	}
}
