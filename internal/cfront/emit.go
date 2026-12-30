package cfront

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// inexpressible is something the description format has no place for.
type inexpressible string

func (e inexpressible) Error() string {
	return "not expressible in schemaVersion 0: " + string(e)
}

func emitCannot(what string) { panic(inexpressible(what)) }

// emitted recovers from emitCannot.
func emitted(err *error) {
	switch e := recover().(type) {
	case nil:
	case inexpressible:
		*err = e
	default:
		panic(e)
	}
}

func atLine(s *stmt) string { return " (line " + strconv.Itoa(s.line) + ")" }

func emitVar(disp, key string) ir.Var { return ir.Var{Name: disp, ID: ir.ID(key)} }

// emitOperand is a variable that must be one.
func emitOperand(disp, key string) ir.Var {
	if disp == "" && key == "" {
		emitCannot("an operand with neither a name nor an id")
	}
	if key == "" {
		key = disp
	}
	return emitVar(disp, key)
}

// emitFits refuses a statement with an operand outside slots (1 a, 2 aKey, 4 b, 8 bKey, 16 cKey) or
// with other bits in its numbers.
func emitFits(s *stmt, slots, off, off2, off3 int) {
	for i, text := range []string{s.a, s.aKey, s.b, s.bKey, s.cKey} {
		if text != "" && slots&(1<<i) == 0 {
			emitCannot(instrName(s.ik) + " with an operand its operation has no member for" + atLine(s))
		}
	}
	if s.off&^off != 0 || s.off2&^off2 != 0 || s.off3&^off3 != 0 {
		emitCannot(instrName(s.ik) + " with an operand its operation has no member for" + atLine(s))
	}
}

func emitWord(s *stmt, value, words int) int {
	if value < 0 || value >= words {
		emitCannot(instrName(s.ik) + " of an unknown form")
	}
	return value
}

func emitTakenOver(s *stmt) ir.TakenOver {
	switch s.b {
	case "":
		return ir.MustRelease
	case "moves":
		return ir.Moves
	case "adopts":
		return ir.Adopts
	}
	emitCannot(instrName(s.ik) + " of an unknown form")
	return 0
}

func emitList(text, sep string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, sep)
}

func emitPlaces(text string) [][]string {
	var places [][]string
	for _, p := range emitList(text, rcPathSep) {
		places = append(places, strings.Split(p, rcTokSep))
	}
	return places
}

func emitRecords(s *stmt, text, sep, sub string, members int) [][]string {
	var out [][]string
	for _, r := range emitList(text, sep) {
		parts := strings.Split(r, sub)
		if len(parts) > members {
			emitCannot(instrName(s.ik) + " with an unknown record")
		}
		for len(parts) < members {
			parts = append(parts, "")
		}
		out = append(out, parts)
	}
	return out
}

func emitDecimal(s *stmt, text string) ir.Decimal {
	n, err := strconv.Atoi(text)
	if err != nil {
		emitCannot(instrName(s.ik) + " with an unknown record")
	}
	return ir.Decimal(n)
}

func emitSkipped(s *stmt, text string) []ir.SkippedObject {
	var out []ir.SkippedObject
	for _, r := range emitRecords(s, strings.TrimSuffix(text, "\n"), "\n", "\t", 3) {
		out = append(out, ir.SkippedObject{Name: r[0], Type: r[1], Line: emitDecimal(s, r[2])})
	}
	return out
}

func emitLandings(s *stmt, text string) []ir.Landing {
	var out []ir.Landing
	for _, r := range emitRecords(s, text, ",", ":", 2) {
		out = append(out, ir.Landing{ID: emitDecimal(s, r[0]), Line: emitDecimal(s, r[1])})
	}
	return out
}

func emitInto(s *stmt, text string) []ir.Storage {
	var out []ir.Storage
	for _, r := range emitRecords(s, text, rcPathSep, rcTokSep, 5) {
		out = append(out, ir.Storage{Root: r[0], Steps: r[1], Name: r[2], Storage: r[3], Callee: r[4]})
	}
	return out
}

// emitPlain refuses an operand beyond the first variable and, in b, a text.
func emitPlain(s *stmt, needB bool) {
	if s.cKey != "" || s.off != 0 && s.ik != ikRebind || s.off2 != 0 || s.off3 != 0 {
		emitCannot(instrName(s.ik) + " with an offset or a third operand" + atLine(s))
	}
	if s.a == "" && s.aKey == "" {
		switch s.ik {
		case ikReturn, ikBreak, ikContinue, ikUnsupportedGoto, ikUnsupportedConstruct, ikUnaccountedFree:
		default:
			emitCannot(instrName(s.ik) + " without an operand" + atLine(s))
		}
	}
	if !needB && s.bKey != "" {
		emitCannot(instrName(s.ik) + " with a second operand" + atLine(s))
	}
}

func emitSingle(s *stmt) {
	emitPlain(s, false)
	if s.b != "" {
		emitCannot(instrName(s.ik) + " with a second operand" + atLine(s))
	}
}

// emitter writes one program out.
type emitter struct {
	prog                  *program
	skipped               map[instrKind]bool // read only by checks the program does not ask for
	bounds, locks, unions bool               // the facts of these checks are left out
	declaredStores        map[int]bool
}

// newEmitter leaves out the facts of the checks that run on no function, unless all are wanted.
func newEmitter(prog *program, all bool) *emitter {
	e := &emitter{prog: prog, skipped: map[instrKind]bool{}, declaredStores: map[int]bool{}}
	if all {
		return e
	}
	skip := func(kinds ...instrKind) {
		for _, k := range kinds {
			e.skipped[k] = true
		}
	}
	if !prog.spatialAll && len(prog.spatialFuncs) == 0 {
		e.bounds = true
		skip(ikIndex, ikValidate, ikTaint, ikValueCopy, ikLowBound, ikScalarStep)
	}
	locks := prog.concurrentAll || len(prog.concurrentFuncs) > 0
	for i := range prog.funcs {
		locks = locks || prog.funcs[i].callsUnshared
	}
	if !locks {
		e.locks = true
		skip(ikLockAcquire, ikLockRelease, ikIndirectCall, ikGuardedAccess, ikGuardedEscape,
			ikSharedUndeclared, ikSetOnceAccess, ikLockRebind, ikUnsharedStart, ikUnsharedEnd,
			ikRequiredLockCall, ikConfinedUse, ikConfinedShared, ikUnsharedCall, ikLockCall,
			ikLockUnknown, ikThreadStart, ikThreadJoin, ikLentUse, ikLentRound, ikPtrLoad, ikPtrUse,
			ikPtrTaken)
	}
	if !prog.initAll && len(prog.initFuncs) == 0 {
		skip(ikInitWrite, ikInitRead)
	}
	e.unions = !prog.typecheckAll && len(prog.typecheckFuncs) == 0
	if !prog.refAll && len(prog.refFuncs) == 0 {
		skip(ikRefDerive, ikRefUse, ikRefInvalidate)
	}
	return e
}

func (e *emitter) statements(list []*stmt) []ir.Stmt {
	var out []ir.Stmt
	for _, s := range list {
		if s.kind == stInstr && e.skipped[s.ik] {
			continue
		}
		out = append(out, ir.Stmt{Line: s.line, Do: e.statement(s)})
	}
	return out
}

func (e *emitter) statement(s *stmt) ir.Operation {
	switch s.kind {
	case stInstr:
		return e.instruction(s)
	case stIf:
		return e.ifStatement(s)
	case stLoop:
		return e.loop(s)
	case stSwitch:
		x := ir.Switch{HasDefault: s.hasDefault, Facts: ir.SwitchFacts{SwitchPredKey: ir.ID(s.switchPredKey),
			SwitchLandingID: s.switchLandingId, CaseFirst: slices.Clone(s.caseFirst),
			CaseLanding: slices.Clone(s.caseLanding), FirstNoMatch: s.firstNoMatch,
			LandingNoMatch: s.landingNoMatch}}
		for _, c := range s.cases {
			x.Cases = append(x.Cases, e.statements(c))
		}
		if !e.unions {
			x.Facts.SwitchKey, x.Facts.SwitchDisp = ir.ID(s.switchKey), s.switchDisp
		}
		if slices.ContainsFunc(s.caseValues, func(v int) bool { return v != ir.NoCaseValue }) {
			for _, v := range s.caseValues {
				x.Facts.CaseValues = append(x.Facts.CaseValues, int64(v))
			}
		}
		return x
	case stLabel:
		if s.labelName == "" {
			emitCannot("a label without a name" + atLine(s))
		}
		return ir.Label{Name: s.labelName}
	}
	x := ir.Try{Body: e.statements(s.tryBody)}
	for i, h := range s.handlers {
		handler := ir.Handler{Body: e.statements(h)}
		if i < len(s.handlerTypes) {
			handler.Catches = s.handlerTypes[i]
		}
		x.Handlers = append(x.Handlers, handler)
	}
	return x
}

func (e *emitter) instruction(s *stmt) ir.Operation {
	v := func() ir.Var {
		emitSingle(s)
		if s.a == "" && s.aKey == "" {
			return ir.Var{}
		}
		return emitOperand(s.a, s.aKey)
	}
	switch s.ik {
	case ikEscape:
		x := ir.Store{Var: v(), Declared: e.prog.escapesLines[s.line]}
		if x.Declared {
			e.declaredStores[s.line] = true
		}
		return x
	case ikLocalAddr:
		return ir.StackAddress{Var: v()}
	case ikSetNull:
		return ir.SetNull{Var: v()}
	case ikRebind:
		return ir.Rebind{Var: v(), Released: s.off == 1}
	case ikNullable:
		return ir.Nullable{Var: v()}
	case ikNonNull:
		return ir.NonNull{Var: v()}
	case ikAdopt:
		return ir.Adopt{Var: v()}
	case ikUnaccountedFree:
		return ir.ReleaseUnaccounted{Var: v()}
	case ikUse:
		return ir.Use{Var: v()}
	case ikDeref:
		return ir.Deref{Var: v()}
	case ikMove:
		return ir.Move{Var: v()}
	case ikReturn:
		return ir.Return{Var: v()}
	case ikFree:
		emitPlain(s, false)
		return ir.Free{Var: emitOperand(s.a, s.aKey), By: s.b}
	case ikCopy:
		emitPlain(s, true)
		return ir.Copy{Dst: emitOperand(s.a, s.aKey), Src: emitOperand(s.b, s.bKey)}
	case ikInterior:
		if s.cKey != "" || s.off2 != 0 || s.off3 != 0 {
			emitCannot("ikInterior with a third operand" + atLine(s))
		}
		x := ir.Interior{Dst: emitOperand(s.a, s.aKey), Src: emitOperand(s.b, s.bKey)}
		if s.off != offsetUnknown {
			offset := int64(s.off)
			x.Offset = &offset
		}
		return x
	case ikEscapeCall, ikEscapeCallFrees:
		if s.cKey != "" || s.off2 != 0 || s.off3 != 0 || s.off < 0 {
			emitCannot(instrName(s.ik) + " in a form the format has no place for" + atLine(s))
		}
		return ir.Pass{Var: emitOperand(s.a, s.aKey), Argument: s.off, Callee: s.b, Parameter: s.bKey,
			VisiblyReleases: s.ik == ikEscapeCallFrees}
	case ikMayThrow, ikMustUse:
		if s.aKey != "" {
			emitCannot(instrName(s.ik) + " without a plain callee" + atLine(s))
		}
		if s.a != "" {
			emitSingle(s)
		} else if s.b != "" || s.bKey != "" || s.cKey != "" || s.off != 0 || s.off2 != 0 || s.off3 != 0 {
			emitCannot(instrName(s.ik) + " with an operand but no callee" + atLine(s))
		}
		if s.ik == ikMayThrow {
			return ir.MayThrow{Callee: s.a}
		}
		return ir.Discarded{Callee: s.a}
	case ikBreak, ikContinue, ikUnsupportedGoto:
		if v() != (ir.Var{}) {
			emitCannot(instrName(s.ik) + " with an operand" + atLine(s))
		}
		switch s.ik {
		case ikBreak:
			return ir.Break{}
		case ikContinue:
			return ir.Continue{}
		}
		return ir.UnsupportedGoto{}
	case ikGoto:
		emitSingle(s)
		if s.aKey != "" || s.a == "" {
			emitCannot("ikGoto without a plain label" + atLine(s))
		}
		return ir.Goto{Label: s.a}
	case ikAlloc:
		if s.bKey != "" || s.off != 0 || s.off2 != 0 || s.off3 != 0 {
			emitCannot("ikAlloc with another operand" + atLine(s))
		}
		if _, ok := e.prog.resources[s.b]; s.b != "" && !ok {
			emitCannot("an allocation of the undeclared resource '" + s.b + "'" + atLine(s))
		}
		return ir.Alloc{Var: emitOperand(s.a, s.aKey), Resource: s.b, Undeclared: s.b == "", Link: s.cKey}
	case ikUnsupportedConstruct:
		emitPlain(s, false)
		if s.a == "" {
			return ir.Unsupported{What: "construct"}
		}
		return ir.Unsupported{What: s.a}
	}
	return emitOperation(s)
}

func (e *emitter) ifStatement(s *stmt) ir.Operation {
	x := ir.If{Then: e.statements(s.thenBody), Else: e.statements(s.elseBody)}
	side := func(then bool) ir.Branch {
		if then {
			return ir.ThenBranch
		}
		return ir.ElseBranch
	}
	if s.condKey != "" {
		x.NullTest = &ir.NullTest{Var: emitOperand(s.condDisp, s.condKey), NonNullIn: side(s.condThenNonNull)}
	}
	for _, f := range s.nonNullThen {
		x.NonNull.Then = append(x.NonNull.Then, emitOperand(f.disp, f.key))
	}
	for _, f := range s.nonNullElse {
		x.NonNull.Else = append(x.NonNull.Else, emitOperand(f.disp, f.key))
	}
	if s.predKey != "" {
		x.SameValue = &ir.SameValue{Var: emitOperand(s.predKey, s.predKey), NonZeroIn: side(s.predThenNonZero)}
	}
	x.Facts.LandingID, x.Facts.LandingThen = s.landingId, s.landingThen
	if !e.unions {
		for _, f := range s.tagFacts {
			x.Facts.TagFacts = append(x.Facts.TagFacts, ir.TagFact{Key: ir.ID(f.key), Value: int64(f.value), OnThen: f.onThen})
		}
	}
	if !e.bounds {
		for _, b := range s.condBounds {
			x.Facts.CondBounds = append(x.Facts.CondBounds, ir.BoundFact{Key: ir.ID(b.key), OnThen: b.onThen,
				IsLower: b.isLower, IsNeq: b.isNeq, IsConst: b.isConst, ConstLimit: int64(b.constLimit),
				SymKey: ir.ID(b.symKey), SymDisp: b.symDisp, SymOff: int64(b.symOff), WrapVar: b.wrapVar,
				WrapGuardOff: int64(b.wrapGuardOff), WrapVarStrict: b.wrapVarStrict,
				WrapLimNeed: int64(b.wrapLimNeed), NeedsLtCompanion: b.needsLtCompanion})
		}
	}
	if !e.locks {
		x.Facts.CondLockKey, x.Facts.CondLockDisp = ir.ID(s.condLockKey), s.condLockDisp
		x.Facts.CondLockOnThen = s.condLockOnThen
		x.Facts.CondPtrL, x.Facts.CondPtrR, x.Facts.CondPtrOp = ir.ID(s.condPtrL), ir.ID(s.condPtrR), s.condPtrOp
	}
	return x
}

func (e *emitter) loop(s *stmt) ir.Operation {
	if s.headerAt < 0 || s.headerAt > len(s.loopBody) {
		emitCannot("a loop whose own statements cannot be placed" + atLine(s))
	}
	if s.contExits && !s.doWhile {
		emitCannot("a loop a `continue` may leave without running at least once" + atLine(s))
	}
	x := ir.Loop{Body: e.statements(s.loopBody[:s.headerAt]), Step: e.statements(s.loopBody[s.headerAt:]),
		AtLeastOnce: s.doWhile, ContinueExits: s.contExits, Once: s.noBackEdge}
	if s.tailAt > 0 {
		if s.tailAt < s.headerAt || s.tailAt > len(s.loopBody) || len(x.Step) != len(s.loopBody)-s.headerAt {
			emitCannot("a loop whose own statements cannot be placed" + atLine(s))
		}
		after := len(s.loopBody) - s.tailAt
		x.AfterContinue = &after
	}
	for _, p := range s.whileNull {
		x.WhileNull = append(x.WhileNull, emitOperand(p.disp, p.key))
	}
	return x
}

func sorted[K interface{ ~int | ~string }](set map[K]bool) []K {
	return slices.Sorted(func(yield func(K) bool) {
		for k, in := range set {
			if in && !yield(k) {
				return
			}
		}
	})
}

func selection(all bool, some map[string]bool) ir.Selection {
	if all {
		return ir.Selection{All: true}
	}
	return ir.Selection{Names: sorted(some)}
}

// emitIr is the description of a program. source is the file it is about; all asks for the facts of
// checks that run on no function as well.
func emitIr(prog *program, source string, all bool) (d *ir.Description, err error) {
	defer emitted(&err)
	return emitProgram(prog, source, all), nil
}

func emitProgram(prog *program, source string, all bool) *ir.Description {
	if len(prog.body) > 0 {
		emitCannot("the program's 'body'")
	}
	if len(prog.imports) > 0 {
		emitCannot("the program's 'imports'")
	}
	d := &ir.Description{File: source, Adopted: prog.allCovered, Checks: ir.Checks{
		Bounds:         selection(prog.spatialAll, prog.spatialFuncs),
		Locks:          selection(prog.concurrentAll, prog.concurrentFuncs),
		Initialisation: selection(prog.initAll, prog.initFuncs),
		Unions:         selection(prog.typecheckAll, prog.typecheckFuncs),
		References:     selection(prog.refAll, prog.refFuncs)}}
	e := newEmitter(prog, all)
	for _, name := range slices.Sorted(maps.Keys(prog.resources)) {
		r := prog.resources[name]
		free := r.freeIds
		if len(free) == 0 {
			free = []string{r.freeId}
		}
		d.Resources = append(d.Resources, ir.Resource{Name: name, Free: slices.Clone(free),
			Alloc: slices.Clone(r.allocIds), Line: r.declLine, Owner: r.ownerId, Size: r.sizeId,
			Link: r.linkId, Realloc: slices.Clone(r.reallocIds), NullingFree: slices.Clone(r.nullingFreeIds)})
	}
	defined := map[string]bool{}
	for i := range prog.funcs {
		f := e.function(&prog.funcs[i], source)
		f.Overload = defined[f.Name]
		defined[f.Name] = true
		d.Functions = append(d.Functions, f)
	}
	for i := range prog.reached {
		d.Reached = append(d.Reached, e.function(&prog.reached[i], source))
	}
	for i := range prog.headers {
		h := &prog.headers[i]
		file := source
		if len(h.funcs) > 0 {
			file = h.funcs[0].file
		}
		d.Headers = append(d.Headers, *emitProgram(h, file, all))
	}
	d.Facts = e.fileFacts()
	return d
}

func (e *emitter) function(fn *func_, source string) ir.Function {
	f := ir.Function{Name: fn.name, Line: fn.line, OwnsReturn: fn.ownsReturn,
		Adopted: e.prog.coveredFuncs[fn.name], Facts: functionFacts(fn)}
	if fn.file != source {
		f.File = fn.file
	}
	f.CountBody = e.statements(fn.countBody)
	body := fn.body
	for len(body) > 0 {
		s := body[0]
		if s.kind != stInstr || s.b != "" || s.line != fn.line {
			break
		}
		var p ir.Param
		switch s.ik {
		case ikObligation:
			p.Contract = ir.Frees
		case ikBorrow:
			p.Contract = ir.Borrows
		case ikIncomingPtr:
			p.Contract = ir.NoContract
		default:
			s = nil
		}
		if s == nil {
			break
		}
		if s.ik != ikIncomingPtr || s.a != "" || s.aKey != "" {
			emitSingle(s)
			p.Var = emitOperand(s.a, s.aKey)
		}
		f.Params = append(f.Params, p)
		body = body[1:]
	}
	f.Body = e.statements(body)
	for _, c := range fn.calls {
		f.Calls = append(f.Calls, ir.CallEdge{Callee: c.callee, Symbol: c.symbol, Unsettled: c.unsettled,
			Line: c.line, Kind: emitCallKind(c.kind)})
	}
	return f
}

func emitCallKind(k callKind) ir.CallKind {
	switch k {
	case ckKnown:
		return ir.KnownCall
	case ckContracted:
		return ir.ContractedCall
	}
	return ir.UncontractedCall
}

func functionFacts(fn *func_) ir.FunctionFacts {
	f := ir.FunctionFacts{Symbol: fn.symbol, MustUse: fn.mustUse, Nothrow: fn.nothrow, IsStatic: fn.isStatic,
		CountRole: fn.countRole, CountSubject: ir.Named{Key: ir.ID(fn.countSubject.key), Disp: fn.countSubject.disp},
		CountScoped: sorted(fn.countScoped), CountEnd: fn.countEnd, CountTypes: maps.Clone(fn.countTypes),
		SelfAssignCls: fn.selfAssignCls, CallsUnshared: fn.callsUnshared}
	for _, p := range fn.paramContracts {
		f.ParamContracts = append(f.ParamContracts, ir.ParamContract{Index: p.index, Contract: p.contract})
	}
	for _, i := range fn.invariants {
		f.Invariants = append(f.Invariants, ir.Invariant{FieldKey: ir.ID(i.fieldKey), SizeKey: ir.ID(i.sizeKey),
			SizeDisp: i.sizeDisp, SymOff: int64(i.symOff)})
	}
	for _, i := range fn.lowInvariants {
		f.LowInvariants = append(f.LowInvariants, ir.LowInvariant{FieldKey: ir.ID(i.fieldKey), LowConst: int64(i.lowConst)})
	}
	for _, g := range fn.copyGaps {
		f.CopyGaps = append(f.CopyGaps, ir.CopyGap{Cls: g.cls, What: g.what, Line: g.line})
	}
	for _, p := range fn.countParams {
		f.CountParams = append(f.CountParams, ir.CountParam{Key: ir.ID(p.key), Disp: p.disp, Takes: p.takes})
	}
	for _, t := range fn.countEnded {
		f.CountEnded = append(f.CountEnded, slices.Clone(t))
	}
	for _, k := range fn.acquiresLocks {
		f.AcquiresLocks = append(f.AcquiresLocks, ir.Named{Key: ir.ID(k.key), Disp: k.disp})
	}
	for _, k := range fn.releasesLocks {
		f.ReleasesLocks = append(f.ReleasesLocks, ir.Named{Key: ir.ID(k.key), Disp: k.disp})
	}
	for _, k := range fn.unsharedKeys {
		f.UnsharedKeys = append(f.UnsharedKeys, ir.Named{Key: ir.ID(k.key), Disp: k.disp})
	}
	for _, k := range fn.requiresLocks {
		f.RequiresLocks = append(f.RequiresLocks, ir.Named{Key: ir.ID(k.key), Disp: k.disp})
	}
	return f
}

func (e *emitter) fileFacts() ir.FileFacts {
	p := e.prog
	f := ir.FileFacts{NoreturnLabels: sorted(p.noreturnLabels), FinallyLabels: sorted(p.finallyLabels),
		Quarantined: sorted(p.quarantined), DeepFrees: sorted(p.deepFrees), ReallocLines: sorted(p.reallocLines),
		DeclaredMoves: sorted(p.declaredMoves)}
	for _, k := range sorted(p.localPtrVars) {
		f.LocalPtrVars = append(f.LocalPtrVars, ir.ID(k))
	}
	for _, line := range sorted(p.escapesLines) {
		if !e.declaredStores[line] {
			f.EscapesLines = append(f.EscapesLines, line)
		}
	}
	for name, c := range p.counted {
		if f.Counted == nil {
			f.Counted = map[string]ir.CountedType{}
		}
		f.Counted[name] = ir.CountedType{TypeName: c.typeName, Count: c.count, Retain: c.retain,
			Release: c.release, Destroy: c.destroy, Line: c.line}
	}
	for _, a := range p.advisories {
		f.Advisories = append(f.Advisories, ir.Advisory{Line: a.line, Code: a.code, Msg: a.msg})
	}
	for _, u := range p.unsupported {
		f.Unsupported = append(f.Unsupported, ir.UnsupportedAt{Line: u.line, File: u.file, What: u.what, Vouched: u.vouched})
	}
	for _, c := range p.contractPackages {
		x := ir.ContractPackage{Name: c.name, Version: c.version, File: c.file, Line: c.line,
			Mismatched: slices.Clone(c.mismatched), Unverified: slices.Clone(c.unverified)}
		for _, r := range c.requires {
			x.Requires = append(x.Requires, ir.Requirement{Name: r.name, Value: r.value})
		}
		f.ContractPackages = append(f.ContractPackages, x)
	}
	for _, c := range p.contracts {
		f.Contracts = append(f.Contracts, ir.DeclaredContract{Fn: c.fn, Effect: c.effect, Param: c.param,
			Positions: slices.Clone(c.positions), Symbol: c.symbol, At: c.at, External: c.external, File: c.file,
			Line: c.line, HasBody: c.hasBody, ViaOverlay: c.viaOverlay})
	}
	for _, b := range p.coveredBlocks {
		f.CoveredBlocks = append(f.CoveredBlocks, ir.Block{File: b.file, First: b.first, Last: b.last})
	}
	for _, o := range p.lockOrder {
		f.LockOrder = append(f.LockOrder, ir.LockOrder{Before: o.before, After: o.after})
	}
	for _, s := range p.lockSections {
		f.LockSections = append(f.LockSections, ir.LockSection{Name: s.name, Lock: s.lock, Data: s.data,
			Disp: s.disp, File: s.file, Line: s.line})
	}
	return f
}

// emitEffects is what the configured checks read; nil where nothing was collected.
func emitEffects(u *effectUnit) (x *ir.Effects, err error) {
	defer emitted(&err)
	if len(u.inputs) == 0 {
		return nil, nil
	}
	kind := func(c byte) ir.FunctionValue {
		switch c {
		case 'f':
			return ir.NamedFunction
		case 'p':
			return ir.FunctionParameter
		case 'n':
			return ir.NullFunction
		case 'o':
			return ir.OtherFunction
		}
		emitCannot("a function value of kind '" + string(c) + "'")
		return 0
	}
	x = &ir.Effects{Arguments: slices.Clone(u.arguments), Unsupported: slices.Clone(u.unsupported)}
	if u.targetTriple != "" {
		x.Target = &ir.Target{Triple: u.targetTriple, PointerWidth: u.pointerWidth}
	}
	for _, i := range u.inputs {
		x.Inputs = append(x.Inputs, ir.Input{Path: i.path, Sha1: i.digest})
	}
	for _, r := range u.requirements {
		x.Requirements = append(x.Requirements, ir.ProfileRequest{Symbol: r.symbol, Profile: r.profile})
	}
	for _, c := range u.cellStores {
		x.CellStores = append(x.CellStores, ir.CellStore{Cell: c.cell, Kind: kind(c.kind), Symbol: c.symbol,
			File: c.file, Line: c.line})
	}
	for i := range u.functions {
		fn := &u.functions[i]
		f := ir.EffectFunction{Symbol: fn.symbol, Name: fn.name, File: fn.file, First: fn.first, Last: fn.last,
			NameLine: fn.nameLine, External: fn.external, BlockOf: fn.protocolOwner,
			AddressTaken: slices.Clone(fn.addressTaken)}
		if fn.protocol != nil {
			if f.Order, err = emitOrder(fn.protocol); err != nil {
				return nil, fmt.Errorf("the order of operations of '%s': %w", fn.name, err)
			}
		}
		for _, p := range fn.params {
			f.Params = append(f.Params, ir.EffectParam{Symbol: p.symbol, Function: p.fn})
		}
		for _, x := range fn.unsupported {
			f.Unsupported = append(f.Unsupported, ir.UnsupportedEffect{Line: x.line, Reason: x.reason})
		}
		for _, p := range fn.pointerStores {
			f.PointerStores = append(f.PointerStores, ir.PointerStore{Target: p.target, Kind: kind(p.kind), Symbol: p.symbol})
		}
		for _, c := range fn.calls {
			call := ir.EffectCall{Line: c.line, Symbol: c.symbol, Name: c.name, File: c.file, Indirect: c.indirect, Pointer: c.pointer}
			for _, a := range c.fnArgs {
				call.FunctionArguments = append(call.FunctionArguments, ir.FunctionArgument{Position: a.pos, Kind: kind(a.kind), Symbol: a.symbol})
			}
			for _, a := range c.constants {
				arg := ir.ConstantArgument{Position: a.pos}
				switch a.kind {
				case 's':
					arg.String = &a.value
				case 'i':
					n, err := strconv.ParseInt(a.value, 10, 64)
					if err != nil {
						return nil, err
					}
					arg.Integer = &n
				default:
					arg.Variable = a.value
				}
				call.ConstantArguments = append(call.ConstantArguments, arg)
			}
			f.Calls = append(f.Calls, call)
		}
		x.Functions = append(x.Functions, f)
	}
	return x, nil
}
