package engine

import (
	"maps"
	"slices"
	"strconv"

	"github.com/puffball1567/koichiro/internal/ir"
)

// refusal is a description that is well formed and still says nothing that could be checked.
type refusal struct{ where, message string }

func (r *refusal) Error() string { return r.where + ": " + r.message }

func refuse(where, message string) *refusal { return &refusal{where, message} }

// lowering is what the statements of a file are lowered with.
type lowering struct {
	prog         *program
	declared     *declared
	local, known *callContracts
	released     set[string]       // the functions that release a resource of the file
	allocated    map[string]string // those that make one, with the last such resource by name
	fn           *function
	fromBody     bool // not from a countBody
}

// lower brings a description into the form the checks work on. known is what the other files of the
// run declare. With contractsOnly the bodies are left out.
func lower(in Input, known callContracts, contractsOnly bool) (*program, error) {
	d := in.Description
	prog := &program{file: pick(d.File != "", d.File, in.Path), described: !in.FromSource,
		resources: map[string]ir.Resource{}, coveredFuncs: set[string]{}, all: map[axis]bool{},
		some: map[axis]set[string]{}}
	if in.FromSource {
		known = newCallContracts() // its front end has settled the calls
	} else {
		prog.source = prog.file
	}
	for _, r := range d.Resources {
		prog.resources[r.Name] = r
	}
	for _, m := range d.Imports {
		prog.imports = append(prog.imports, importDecl{name: m.Name, line: m.Line,
			params: slices.Clone(m.Params), ownsReturn: m.OwnsReturn})
	}
	notes, err := readComments(d.Comments, prog)
	if err != nil {
		return nil, err
	}
	local := newCallContracts()
	if err := bindDeclared(d, prog, notes, &local); err != nil {
		return nil, err
	}

	if d.Adopted {
		prog.allCovered = true
	}
	for a, c := range map[axis]ir.Selection{axBounds: d.Checks.Bounds, axLocks: d.Checks.Locks,
		axInit: d.Checks.Initialisation, axUnions: d.Checks.Unions, axRefs: d.Checks.References} {
		if c.All {
			prog.all[a] = true
		} else if len(c.Names) > 0 {
			prog.some[a] = setOf(c.Names...)
		}
	}
	prog.addFacts(d.Facts)
	if prog.allCovered || len(prog.coveredFuncs) > 0 || len(prog.CoveredBlocks) > 0 {
		prog.marker = true
	}

	l := &lowering{prog: prog, declared: notes, local: &local, known: &known,
		released: set[string]{}, allocated: map[string]string{}}
	for _, r := range prog.resources {
		l.index(r)
	}
	for i := range d.Functions {
		fn, err := l.function(&d.Functions[i], contractsOnly)
		if err != nil {
			return nil, err
		}
		prog.funcs = append(prog.funcs, fn)
	}
	if contractsOnly {
		return prog, nil
	}
	for i := range d.Reached {
		fn, err := l.function(&d.Reached[i], false)
		if err != nil {
			return nil, err
		}
		prog.reached = append(prog.reached, fn)
	}
	for i := range d.Headers {
		header := in
		header.Description = &d.Headers[i]
		h, err := lower(header, known, false)
		if err != nil {
			return nil, err
		}
		prog.headers = append(prog.headers, h)
	}
	return prog, nil
}

// bindDeclared settles what is declared about the functions of the file, by its comments and by the
// description itself.
func bindDeclared(d *ir.Description, prog *program, notes *declared, local *callContracts) error {
	var subjects []subject
	add := func(name string, line int, parameters ir.Arguments, imported bool) {
		s := subject{name: name, line: line, imported: imported}
		for _, p := range parameters {
			s.names = append(s.names, p.Name)
		}
		subjects = append(subjects, s)
	}
	for _, f := range d.Functions {
		if f.File == "" || f.File == prog.file { // the comments are of that file
			add(f.Name, f.Line, f.Parameters, false)
		}
	}
	for _, m := range d.Imports {
		add(m.Name, m.Line, m.Parameters, true)
	}
	if err := notes.bind(subjects, local); err != nil {
		return err
	}
	for _, s := range subjects {
		if c := local.functions[s.name]; c != nil {
			c.names = s.names
		}
	}
	for _, f := range d.Functions {
		for _, p := range f.Params {
			if p.Index != nil && p.Contract != ir.NoContract {
				local.of(f.Name).put(*p.Index, contractWord(p.Contract))
			}
		}
		if f.OwnsReturn {
			local.of(f.Name).ownsReturn = true
		}
	}
	for _, m := range d.Imports {
		for _, p := range m.Params {
			local.of(m.Name).put(p.Index, contractWord(p.Contract))
		}
		if m.OwnsReturn {
			local.of(m.Name).ownsReturn = true
		}
	}
	for i := range prog.imports {
		m := &prog.imports[i]
		c := local.functions[m.name]
		if c == nil {
			continue
		}
		m.ownsReturn = m.ownsReturn || c.ownsReturn
		for _, at := range sortedKeys(c.effects) {
			given := slices.ContainsFunc(m.params, func(p ir.ImportParam) bool { return p.Index == at })
			switch effect := c.effects[at]; {
			case given:
			case effect == "frees":
				m.params = append(m.params, ir.ImportParam{Index: at, Contract: ir.Frees})
			case effect == "borrows":
				m.params = append(m.params, ir.ImportParam{Index: at, Contract: ir.Borrows})
			}
		}
	}
	return nil
}

func contractWord(c ir.Contract) string {
	if c == ir.Frees {
		return "frees"
	}
	return "borrows"
}

// addFacts adds the facts of the description to those of its comments.
func (p *program) addFacts(f ir.FileFacts) {
	have := &p.FileFacts
	have.NoreturnLabels = slices.Concat(have.NoreturnLabels, f.NoreturnLabels)
	have.FinallyLabels = slices.Concat(have.FinallyLabels, f.FinallyLabels)
	have.LocalPtrVars = slices.Concat(have.LocalPtrVars, f.LocalPtrVars)
	have.Quarantined = slices.Concat(have.Quarantined, f.Quarantined)
	have.Counted = maps.Clone(f.Counted)
	have.DeepFrees = slices.Concat(have.DeepFrees, f.DeepFrees)
	have.EscapesLines = slices.Concat(have.EscapesLines, f.EscapesLines)
	have.ReallocLines = slices.Concat(have.ReallocLines, f.ReallocLines)
	have.DeclaredMoves = slices.Concat(have.DeclaredMoves, f.DeclaredMoves)
	have.Advisories = slices.Concat(have.Advisories, f.Advisories)
	have.Unsupported = slices.Concat(have.Unsupported, f.Unsupported)
	have.ContractPackages = slices.Concat(have.ContractPackages, f.ContractPackages)
	have.Contracts = slices.Concat(have.Contracts, f.Contracts)
	have.CoveredBlocks = slices.Concat(have.CoveredBlocks, f.CoveredBlocks)
	have.LockOrder = slices.Concat(have.LockOrder, f.LockOrder)
	have.LockSections = slices.Concat(have.LockSections, f.LockSections)
}

func variable(line int, ik instrKind, v ir.Var) *stmt {
	return &stmt{line: line, ik: ik, a: v.Name, aKey: string(v.ID)}
}

func pair(line int, ik instrKind, v, w ir.Var) *stmt {
	return &stmt{line: line, ik: ik, a: v.Name, aKey: string(v.ID), b: w.Name, bKey: string(w.ID)}
}

func namedVars(vars []ir.Var) []named {
	var out []named
	for _, v := range vars {
		out = append(out, named{string(v.ID), v.Name})
	}
	return out
}

func (l *lowering) function(f *ir.Function, contractsOnly bool) (*function, error) {
	fn := &function{FunctionFacts: f.Facts, name: f.Name, file: f.File, line: f.Line}
	if fn.file == "" {
		fn.file = l.prog.file
	}
	fn.ParamContracts = slices.Clone(fn.ParamContracts)
	declared := l.local.functions[f.Name]
	if declared == nil {
		declared = &calleeContract{}
	}
	enter := func(v ir.Var, effect string) {
		s := variable(f.Line, ikIncomingPtr, v)
		switch effect {
		case "frees":
			s.ik = ikObligation
			fn.freesParams = append(fn.freesParams, named{string(v.ID), v.Name})
		case "borrows":
			s.ik = ikBorrow
		case "moves", "adopts": // the body has to store, release or hand on what the caller gives up
			s.ik = ikObligation
			s.b = effect
		}
		fn.body = append(fn.body, s)
	}
	for i, p := range f.Parameters {
		if p.IsZero() {
			continue // it cannot refer to a resource
		}
		effect := declared.effects[i]
		enter(p, effect)
		if effect == "frees" || effect == "borrows" {
			fn.ParamContracts = append(fn.ParamContracts, ir.ParamContract{Index: i, Contract: effect})
		}
	}
	for _, p := range f.Params {
		effect := ""
		if p.Contract != ir.NoContract {
			effect = contractWord(p.Contract)
			if p.Index != nil {
				fn.ParamContracts = append(fn.ParamContracts, ir.ParamContract{Index: *p.Index, Contract: effect})
			}
		}
		enter(p.Var, effect)
	}
	fn.ownsReturn = f.OwnsReturn || declared.ownsReturn
	if contractsOnly {
		return fn, nil
	}
	fn.calls = slices.Clone(f.Calls)
	l.fn = fn
	l.fromBody = true
	body, err := l.statements(f.Body)
	if err == nil {
		fn.body = append(fn.body, body...)
		l.fromBody = false
		fn.countBody, err = l.statements(f.CountBody)
	}
	if err != nil {
		err.where = "function '" + f.Name + "': " + pick(l.fromBody, "body", "countBody") + err.where
		return nil, err
	}
	if f.Adopted {
		l.prog.coveredFuncs[f.Name] = true
		l.prog.marker = true
	}
	return fn, nil
}

func (l *lowering) statements(list []ir.Stmt) ([]*stmt, *refusal) {
	out := make([]*stmt, 0, len(list))
	for i := range list {
		line := list[i].Line
		if c, ok := list[i].Do.(ir.Call); ok {
			out = append(out, l.call(line, c)...)
			continue
		}
		s, err := l.statement(line, list[i].Do)
		if err != nil {
			err.where = "[" + strconv.Itoa(i) + "] (" + list[i].Do.Op().String() + ")" + err.where
			return nil, err
		}
		// what a function that owns its result returns is held against that
		if l.fromBody && l.fn.ownsReturn && s.kind == stInstr && s.ik == ikReturn && s.aKey != "" {
			said := false
			for k := len(out) - 1; k >= 0; k-- {
				if out[k].kind != stInstr || out[k].ik == ikReturn || out[k].line != line {
					break
				}
				said = said || out[k].ik == ikOwnedReturn
			}
			if !said {
				out = append(out, &stmt{line: line, ik: ikOwnedReturn, a: s.a, aKey: s.aKey})
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// block lowers a list inside a statement, which member names.
func (l *lowering) block(list []ir.Stmt, member string) ([]*stmt, *refusal) {
	out, err := l.statements(list)
	if err != nil {
		err.where = "." + member + err.where
	}
	return out, err
}

func (l *lowering) statement(line int, op ir.Operation) (*stmt, *refusal) {
	switch x := op.(type) {
	case ir.Alloc:
		if !x.Undeclared && !has(l.prog.resources, x.Resource) {
			return nil, refuse("", "resource '"+x.Resource+"' is not declared in 'resources'")
		}
		s := variable(line, ikAlloc, x.Var)
		s.b, s.cKey = x.Resource, x.Link
		return s, nil
	case ir.Copy:
		return pair(line, ikCopy, x.Dst, x.Src), nil
	case ir.Use:
		return variable(line, ikUse, x.Var), nil
	case ir.Deref:
		return variable(line, ikDeref, x.Var), nil
	case ir.Free:
		s := variable(line, ikFree, x.Var)
		s.b = x.By
		return s, nil
	case ir.Move:
		return variable(line, ikMove, x.Var), nil
	case ir.Return:
		return variable(line, ikReturn, x.Var), nil
	case ir.Pass:
		s := variable(line, pick(x.VisiblyReleases, ikEscapeCallFrees, ikEscapeCall), x.Var)
		s.b, s.bKey, s.off = x.Callee, x.Parameter, x.Argument
		return s, nil
	case ir.Store:
		if x.Declared {
			l.prog.EscapesLines = append(l.prog.EscapesLines, line)
		}
		return variable(line, ikEscape, x.Var), nil
	case ir.Adopt:
		return variable(line, ikAdopt, x.Var), nil
	case ir.Interior:
		s := pair(line, ikInterior, x.Dst, x.Src)
		s.off = offsetUnknown
		if x.Offset != nil {
			s.off = int(*x.Offset)
		}
		return s, nil
	case ir.StackAddress:
		return variable(line, ikLocalAddr, x.Var), nil
	case ir.SetNull:
		return variable(line, ikSetNull, x.Var), nil
	case ir.Rebind:
		s := variable(line, ikRebind, x.Var)
		s.off = pick(x.Released, 1, 0)
		return s, nil
	case ir.ReleaseUnaccounted:
		return variable(line, ikUnaccountedFree, x.Var), nil
	case ir.Nullable:
		return variable(line, ikNullable, x.Var), nil
	case ir.NonNull:
		return variable(line, ikNonNull, x.Var), nil
	case ir.MayThrow:
		return &stmt{line: line, ik: ikMayThrow, a: x.Callee}, nil
	case ir.Discarded:
		return &stmt{line: line, ik: ikMustUse, a: x.Callee}, nil
	case ir.Break:
		return &stmt{line: line, ik: ikBreak}, nil
	case ir.Continue:
		return &stmt{line: line, ik: ikContinue}, nil
	case ir.Goto:
		return &stmt{line: line, ik: ikGoto, a: x.Label}, nil
	case ir.UnsupportedGoto:
		return &stmt{line: line, ik: ikUnsupportedGoto}, nil
	case ir.Unsupported:
		return &stmt{line: line, ik: ikUnsupportedConstruct, a: x.What}, nil
	case ir.Label:
		return &stmt{line: line, kind: stLabel, labelName: x.Name}, nil
	case ir.If:
		return l.ifStatement(line, x)
	case ir.Loop:
		return l.loopStatement(line, x)
	case ir.Switch:
		return l.switchStatement(line, x)
	case ir.Try:
		s := &stmt{line: line, kind: stTry}
		var err *refusal
		if s.tryBody, err = l.block(x.Body, "body"); err != nil {
			return nil, err
		}
		for i, h := range x.Handlers {
			body, err := l.block(h.Body, "handlers["+strconv.Itoa(i)+"].body")
			if err != nil {
				return nil, err
			}
			s.handlers = append(s.handlers, body)
			s.handlerTypes = append(s.handlerTypes, h.Catches)
		}
		return s, nil
	}
	if s := operands(line, op); s != nil {
		return s, nil
	}
	return nil, refuse("", "unknown operation '"+op.Op().String()+"'")
}

func (l *lowering) ifStatement(line int, x ir.If) (*stmt, *refusal) {
	s := &stmt{line: line, kind: stIf}
	var err *refusal
	if s.thenBody, err = l.block(x.Then, "then"); err != nil {
		return nil, err
	}
	if s.elseBody, err = l.block(x.Else, "else"); err != nil {
		return nil, err
	}
	if t := x.NullTest; t != nil {
		s.condKey, s.condDisp, s.condThenNonNull = string(t.Var.ID), t.Var.Name, t.NonNullIn == ir.ThenBranch
	}
	s.nonNullThen, s.nonNullElse = namedVars(x.NonNull.Then), namedVars(x.NonNull.Else)
	if t := x.SameValue; t != nil {
		s.predKey, s.predThenNonZero = string(t.Var.ID), t.NonZeroIn == ir.ThenBranch
	}
	f := x.Facts
	s.landingId, s.landingThen = f.LandingID, f.LandingThen
	s.tagFacts, s.condBounds = f.TagFacts, f.CondBounds
	s.condLockKey, s.condLockDisp, s.condLockOnThen = string(f.CondLockKey), f.CondLockDisp, f.CondLockOnThen
	s.condPtrL, s.condPtrR, s.condPtrOp = string(f.CondPtrL), string(f.CondPtrR), f.CondPtrOp
	return s, nil
}

func (l *lowering) loopStatement(line int, x ir.Loop) (*stmt, *refusal) {
	s := &stmt{line: line, kind: stLoop, doWhile: x.AtLeastOnce, contExits: x.ContinueExits,
		noBackEdge: x.Once, whileNull: namedVars(x.WhileNull)}
	body, err := l.block(x.Body, "body")
	if err != nil {
		return nil, err
	}
	step, err := l.block(x.Step, "step")
	if err != nil {
		return nil, err
	}
	s.headerAt = len(body)
	s.loopBody = append(body, step...)
	if x.AfterContinue != nil {
		s.tailAt = len(s.loopBody) - *x.AfterContinue
	}
	return s, nil
}

func (l *lowering) switchStatement(line int, x ir.Switch) (*stmt, *refusal) {
	f := x.Facts
	s := &stmt{line: line, kind: stSwitch, hasDefault: x.HasDefault, switchKey: string(f.SwitchKey),
		switchDisp: f.SwitchDisp, switchPredKey: string(f.SwitchPredKey), switchLandingId: f.SwitchLandingID,
		caseFirst: f.CaseFirst, caseLanding: f.CaseLanding, firstNoMatch: f.FirstNoMatch,
		landingNoMatch: f.LandingNoMatch}
	for i, c := range x.Cases {
		body, err := l.block(c, "cases["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		s.cases = append(s.cases, body)
		value := noCaseValue
		if i < len(f.CaseValues) {
			value = int(f.CaseValues[i])
		}
		s.caseValues = append(s.caseValues, value)
	}
	return s, nil
}

// index makes the operations of a resource known to the calls.
func (l *lowering) index(r ir.Resource) {
	for _, f := range r.Free {
		l.released[f] = true
	}
	for _, f := range r.Alloc {
		if have, ok := l.allocated[f]; !ok || r.Name > have {
			l.allocated[f] = r.Name
		}
	}
}

// call lowers a call: what the contract of the callee says happens to each argument and the result.
func (l *lowering) call(line int, x ir.Call) []*stmt {
	var out []*stmt
	resources := l.prog.resources
	// the first that knows the function: this file, the other files of the run, the C library
	contract, declared := l.local.functions[x.Callee]
	if !declared {
		contract, declared = l.known.functions[x.Callee]
	}
	if contract == nil {
		contract = &calleeContract{}
	}
	releases := l.declared.deallocators[x.Callee] || l.known.releases[x.Callee] || l.released[x.Callee]
	resource, allocates := "", contract.ownsReturn
	for i, v := range x.Arguments {
		if v.IsZero() {
			continue // nothing that can refer to a resource
		}
		kind := ir.KnownCall
		var s *stmt
		switch effect := contract.effects[i]; {
		case declared && effect != "":
			kind = ir.ContractedCall
			switch effect {
			case "frees":
				s = variable(line, ikFree, v)
				if releases {
					s.b = x.Callee
				}
			case "moves":
				s = variable(line, ikMove, v)
			case "adopts":
				s = variable(line, ikAdopt, v)
			default:
				s = variable(line, ikUse, v)
			}
		case releases && i == 0 && !declared:
			s = variable(line, ikFree, v)
			s.b = x.Callee
		case !declared && libraryBorrows[x.Callee]:
			s = variable(line, ikUse, v)
		case l.declared.moveLines[line]:
			s = variable(line, ikMove, v)
			kind = ir.ContractedCall
		default:
			s = variable(line, ikEscapeCall, v)
			s.b, s.off = x.Callee, i
			if i < len(contract.names) {
				s.bKey = contract.names[i]
			}
			kind = ir.UncontractedCall
		}
		out = append(out, s)
		l.fn.calls = append(l.fn.calls, ir.CallEdge{Callee: x.Callee, Line: line, Kind: kind})
	}
	if contract.mustUse && x.Result.IsZero() {
		out = append(out, &stmt{line: line, ik: ikMustUse, a: x.Callee})
	}
	// the result: a new object of the resource the function produces, or unknown
	if name, ok := l.allocated[x.Callee]; ok {
		allocates, resource = true, name
	}
	if r, ok := l.known.produces[x.Callee]; ok && resource == "" && (declared || !allocates) {
		allocates, resource = true, r.Name
		if !has(resources, r.Name) {
			resources[r.Name] = r
			l.index(r)
		}
	}
	if !declared && libraryAllocators[x.Callee] {
		allocates = true
	}
	if contract.ownsReturn && resource == "" {
		// how the caller gives the result up is for the functions that declare they take it
		resource = x.Callee + "()"
		if !has(resources, resource) {
			resources[resource] = ir.Resource{Name: resource, Free: []string{"a function declared to take it"}}
			l.index(resources[resource])
		}
	}
	switch {
	case x.Result.IsZero() && allocates: // dropped where it is made: nothing can release it
		out = append(out, &stmt{line: line, ik: ikAlloc, a: "the result of '" + x.Callee + "'",
			aKey: "result:" + l.fn.name + ":" + strconv.Itoa(line), b: resource})
	case x.Result.IsZero():
	case allocates:
		if resource == "" {
			resource = l.declared.resourceFor(x.Result.Name, line)
		}
		s := variable(line, ikAlloc, x.Result)
		s.b = resource
		out = append(out, s)
	default:
		out = append(out, variable(line, ikRebind, x.Result))
	}
	return out
}
