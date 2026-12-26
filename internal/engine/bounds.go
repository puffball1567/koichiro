package engine

import (
	"maps"
	"math"
	"strconv"
	"strings"
)

// spNoLow stands for a lower bound that is not known.
const spNoLow = math.MinInt

// spBound is an upper bound: below a constant, or below symKey + symOff. The wrap members say how
// the arithmetic of the condition it comes from can wrap around.
type spBound struct {
	hasConst      bool
	constB        int
	symKey        string
	symDisp       string
	symOff        int
	wrapVar       bool
	wrapGuardOff  int
	wrapVarStrict bool
	wrapLimNeed   int
}

func (b spBound) wraps() bool { return b.wrapVar || b.wrapLimNeed != 0 }

// spState holds the bounds known at one place: upper bounds in valid, lower ones in low.
type spState struct {
	valid map[string]spBound
	low   map[string]int
}

func newSpState() *spState { return &spState{map[string]spBound{}, map[string]int{}} }

func (st *spState) clone() *spState { return &spState{maps.Clone(st.valid), maps.Clone(st.low)} }

func (st *spState) equal(o *spState) bool {
	return maps.Equal(st.valid, o.valid) && maps.Equal(st.low, o.low)
}

func (st *spState) lowOf(key string) int { return spGet(st.low, key) }

func (st *spState) drop(key string) {
	delete(st.valid, key)
	delete(st.low, key)
}

func spGet(m map[string]int, key string) int {
	if x, ok := m[key]; ok {
		return x
	}
	return spNoLow
}

// spJoin returns the bounds that hold on both of two paths.
func spJoin(x, y *spState) *spState {
	r := newSpState()
	for k, v := range x.valid {
		w, ok := y.valid[k]
		if !ok {
			continue
		}
		if v.symKey != "" && v.symKey == w.symKey {
			r.valid[k] = spBound{
				symKey: v.symKey, symDisp: v.symDisp, symOff: max(v.symOff, w.symOff),
				wrapVar:       v.wrapVar || w.wrapVar,
				wrapGuardOff:  max(v.wrapGuardOff, w.wrapGuardOff),
				wrapVarStrict: v.wrapVarStrict || w.wrapVarStrict,
				wrapLimNeed:   max(v.wrapLimNeed, w.wrapLimNeed),
			}
		} else if v.symKey == "" && w.symKey == "" && v.hasConst && w.hasConst {
			r.valid[k] = spBound{
				hasConst: true, constB: max(v.constB, w.constB),
				wrapVar:       v.wrapVar || w.wrapVar,
				wrapGuardOff:  max(v.wrapGuardOff, w.wrapGuardOff),
				wrapVarStrict: v.wrapVarStrict || w.wrapVarStrict,
			}
		}
	}
	for k, v := range x.low {
		if w, ok := y.low[k]; ok {
			r.low[k] = min(v, w)
		}
	}
	return r
}

func spLeaves(s *stmt) bool {
	if s.kind != stInstr {
		return false
	}
	switch s.ik {
	case ikReturn, ikBreak, ikContinue, ikGoto:
		return true
	}
	return false
}

// spDiverges reports whether control does not run off the end of stmts.
func spDiverges(stmts []*stmt) bool { return len(stmts) > 0 && spLeaves(stmts[len(stmts)-1]) }

// spComputedGoto reports whether a jump in body has a target that is not known.
func spComputedGoto(body []*stmt) bool {
	for _, s := range body {
		if s.kind == stInstr && s.ik == ikUnsupportedGoto {
			return true
		}
		if spComputedGoto(s.thenBody) || spComputedGoto(s.elseBody) || spComputedGoto(s.loopBody) ||
			spComputedGoto(s.tryBody) {
			return true
		}
		for _, parts := range [][][]*stmt{s.cases, s.handlers} {
			for _, p := range parts {
				if spComputedGoto(p) {
					return true
				}
			}
		}
	}
	return false
}

type spInvariant struct {
	sizeKey, sizeDisp string
	symOff            int
}

// spRun is the bounds check of one function.
type spRun struct {
	diags       []Finding
	inv         map[string]spInvariant // declared upper bounds of fields
	lowInv      map[string]int         // declared lower bounds of fields
	breakFrames [][]*spState
	contFrames  [][]*spState
	labelIn     map[string]*spState // not changed once stored
	computed    bool
}

// analyzeSpatial checks that every index and size is shown to be within its buffer, and that the
// declared relations between fields are kept.
func analyzeSpatial(fn *function) []Finding {
	r := &spRun{
		inv: map[string]spInvariant{}, lowInv: map[string]int{}, labelIn: map[string]*spState{},
		computed: spComputedGoto(fn.body),
	}
	for _, inv := range fn.Invariants {
		r.inv[string(inv.FieldKey)] = spInvariant{string(inv.SizeKey), inv.SizeDisp, int(inv.SymOff)}
	}
	for _, lo := range fn.LowInvariants {
		r.lowInv[string(lo.FieldKey)] = int(lo.LowConst)
	}
	// Repeated until what arrives at the labels no longer changes.
	for round := range 9 {
		before := maps.Clone(r.labelIn)
		r.diags = nil
		r.walk(fn.body, newSpState())
		if maps.EqualFunc(r.labelIn, before, (*spState).equal) {
			break
		}
		if round >= 3 {
			for name, at := range r.labelIn {
				if old, ok := before[name]; !ok && len(at.valid)+len(at.low) > 0 || ok && !old.equal(at) {
					r.labelIn[name] = newSpState()
				}
			}
		}
	}
	return r.diags
}

func (r *spRun) report(line int, code, msg string) {
	r.diags = append(r.diags, Finding{Line: line, Code: code, Message: msg, Severity: Error})
}

func (r *spRun) lowOf(st *spState, key string) int {
	return max(st.lowOf(key), spGet(r.lowInv, key))
}

// dropRepeats removes the findings from start on that are among those from mark to start.
func (r *spRun) dropRepeats(mark, start int) {
	kept := r.diags[:start:start]
	for _, d := range r.diags[start:] {
		repeated := false
		for _, e := range r.diags[mark:start] {
			if e.Line == d.Line && e.Code == d.Code && e.Message == d.Message {
				repeated = true
				break
			}
		}
		if !repeated {
			kept = append(kept, d)
		}
	}
	r.diags = kept
}

// pop removes the innermost frame and returns it.
func spPop(frames *[][]*spState) []*spState {
	last := len(*frames) - 1
	f := (*frames)[last]
	*frames = (*frames)[:last]
	return f
}

// follow leads the bound key + off through the relations between keys towards the key to.
func (r *spRun) follow(st *spState, key string, off int, to string) (string, int) {
	seen := set[string]{}
	for key != to && !seen[key] {
		seen[key] = true
		if inv, ok := r.inv[key]; ok {
			off += inv.symOff - 1
			key = inv.sizeKey
		} else if b, ok := st.valid[key]; ok && b.symKey != "" && !b.wraps() {
			off += b.symOff - 1
			key = b.symKey
		} else {
			break
		}
	}
	return key, off
}

func (r *spRun) walk(stmts []*stmt, st *spState) {
	gone := false
	for _, s := range stmts {
		if s.kind == stLabel {
			if r.computed {
				*st = *newSpState()
			} else if at, ok := r.labelIn[s.labelName]; ok {
				if gone {
					*st = *at.clone()
				} else {
					*st = *spJoin(st, at)
				}
			}
			gone = false
			continue
		}
		if spLeaves(s) {
			gone = true
		}
		switch s.kind {
		case stInstr:
			r.step(st, s)
		case stIf:
			r.branch(st, s)
		case stLoop:
			r.loop(st, s)
		case stSwitch:
			var acc *spState
			if !s.hasDefault {
				acc = st
			}
			add := func(x *spState) {
				if acc == nil {
					acc = x
				} else {
					acc = spJoin(acc, x)
				}
			}
			mark := len(r.diags)
			r.breakFrames = append(r.breakFrames, nil)
			for _, c := range s.cases {
				cv := st.clone()
				start := len(r.diags)
				r.walk(c, cv)
				r.dropRepeats(mark, start)
				if !spDiverges(c) {
					add(cv)
				}
			}
			for _, b := range spPop(&r.breakFrames) {
				add(b)
			}
			if acc != nil {
				*st = *acc.clone()
			}
		case stTry:
			tv := st.clone()
			r.walk(s.tryBody, tv)
			var acc *spState
			if !spDiverges(s.tryBody) {
				acc = tv
			}
			for _, h := range s.handlers {
				hv := st.clone()
				r.walk(h, hv)
				if spDiverges(h) {
					continue
				}
				if acc == nil {
					acc = hv
				} else {
					acc = spJoin(acc, hv)
				}
			}
			if acc != nil {
				*st = *acc.clone()
			}
		}
	}
}

func (r *spRun) branch(st *spState, s *stmt) {
	then, els := st.clone(), st.clone()
	for _, be := range s.condBounds {
		side := els
		if be.OnThen {
			side = then
		}
		key, limit := string(be.Key), int(be.ConstLimit)
		switch {
		case be.IsNeq:
			if cur := r.lowOf(side, key); cur != spNoLow && cur == limit {
				side.low[key] = max(side.lowOf(key), limit+1)
			}
		case be.IsLower:
			side.low[key] = max(side.lowOf(key), limit)
		case be.IsConst:
			side.valid[key] = spBound{hasConst: true, constB: limit, wrapVar: be.WrapVar,
				wrapGuardOff: int(be.WrapGuardOff), wrapVarStrict: be.WrapVarStrict}
		default:
			side.valid[key] = spBound{symKey: string(be.SymKey), symDisp: be.SymDisp,
				symOff: int(be.SymOff), wrapVar: be.WrapVar, wrapGuardOff: int(be.WrapGuardOff),
				wrapVarStrict: be.WrapVarStrict, wrapLimNeed: int(be.WrapLimNeed)}
		}
	}
	r.walk(s.thenBody, then)
	r.walk(s.elseBody, els)
	td, ed := spDiverges(s.thenBody), spDiverges(s.elseBody)
	switch {
	case td && ed:
	case td:
		*st = *els
	case ed:
		*st = *then
	default:
		*st = *spJoin(then, els)
	}
}

func (r *spRun) loop(st *spState, s *stmt) {
	var header []*stmt
	if s.headerAt >= 0 && s.headerAt <= len(s.loopBody) {
		header = s.loopBody[s.headerAt:]
	}
	head := st.clone()
	for rounds := 0; ; {
		mark := len(r.diags)
		bv := head.clone()
		r.breakFrames = append(r.breakFrames, nil)
		r.contFrames = append(r.contFrames, nil)
		r.walk(s.loopBody, bv)
		spPop(&r.breakFrames)
		conts := spPop(&r.contFrames)
		next := spJoin(head, bv)
		for _, c := range conts {
			cv := c.clone()
			r.walk(header, cv)
			next = spJoin(next, cv)
		}
		r.diags = r.diags[:mark]
		if next.equal(head) {
			break
		}
		rounds++
		if rounds > 2 { // what still moves is given up, so that this ends
			for k, v := range next.valid {
				if head.valid[k] != v {
					delete(next.valid, k)
				}
			}
			for k, v := range next.low {
				if head.low[k] != v {
					delete(next.low, k)
				}
			}
		}
		head = next
	}
	bv := head.clone()
	r.breakFrames = append(r.breakFrames, nil)
	r.contFrames = append(r.contFrames, nil)
	mark := len(r.diags)
	r.walk(s.loopBody, bv)
	breaks := spPop(&r.breakFrames)
	for _, c := range spPop(&r.contFrames) {
		start := len(r.diags)
		r.walk(header, c.clone())
		r.dropRepeats(mark, start)
	}
	after := head
	for _, b := range breaks {
		after = spJoin(after, b)
	}
	*st = *after.clone()
}

func (r *spRun) step(st *spState, s *stmt) {
	key := keyA(s)
	switch s.ik {
	case ikGoto:
		if at, ok := r.labelIn[s.a]; ok {
			r.labelIn[s.a] = spJoin(at, st)
		} else {
			r.labelIn[s.a] = st.clone()
		}
	case ikValidate:
		if s.bKey != "" {
			st.valid[key] = spBound{symKey: s.bKey, symDisp: s.b, symOff: s.off}
		} else {
			st.valid[key] = spBound{hasConst: true, constB: s.off}
		}
	case ikLowBound:
		st.low[key] = max(st.lowOf(key), s.off)
	case ikTaint:
		st.drop(key)
	case ikArgRelCheck:
		r.relationArgument(st, s)
	case ikArgLowCheck:
		r.limitArgument(st, s)
	case ikScalarStep:
		switch d := s.off; {
		case d > 0:
			kept := false
			if b, ok := st.valid[key]; ok && !b.wraps() {
				if b.symKey != "" {
					b.symOff += d
					kept = true
				} else if b.hasConst && b.constB <= math.MaxInt-d {
					b.constB += d
					kept = true
				}
				if kept {
					st.valid[key] = b
				}
			}
			if !kept {
				st.drop(key)
			} else if lo, ok := st.low[key]; ok {
				st.low[key] = lo + d
			}
		case d < 0:
			if lo := st.lowOf(key); lo != spNoLow && (s.cKey != "u" || lo >= -d) {
				st.low[key] = lo + d
			} else {
				st.drop(key)
			}
		}
	case ikValueCopy:
		from := keyB(s)
		if b, ok := st.valid[from]; ok {
			st.valid[key] = b
		} else {
			delete(st.valid, key)
		}
		if lo, ok := st.low[from]; ok {
			st.low[key] = lo
		} else {
			delete(st.low, key)
		}
	case ikMaintainsCheck:
		r.maintains(st, s)
	case ikEstablishCheck:
		r.establishes(st, s)
	case ikLowInvariantCheck:
		r.maintainsLow(st, s)
	case ikIndex:
		r.index(st, s)
	case ikBreak:
		if n := len(r.breakFrames); n > 0 {
			r.breakFrames[n-1] = append(r.breakFrames[n-1], st.clone())
		}
	case ikContinue:
		if n := len(r.contFrames); n > 0 {
			r.contFrames[n-1] = append(r.contFrames[n-1], st.clone())
		}
	}
}

func (r *spRun) relationArgument(st *spState, s *stmt) {
	base := s.off3 & 1
	xo, yo := s.off, s.off2
	ok := false
	switch {
	case s.a == "@opaque":
	case s.aKey == "" && s.bKey == "", s.aKey != "" && s.aKey == s.bKey:
		ok = xo < yo+base
	case s.aKey == "":
		yl := r.lowOf(st, s.bKey)
		if s.off3&2 == 2 && yo >= 0 {
			yl = max(yl, 0)
		}
		ok = yl != spNoLow && xo < yl+yo+base
	default:
		if b, has := st.valid[s.aKey]; has && !b.wraps() {
			if b.symKey != "" {
				if s.bKey != "" {
					k, off := r.follow(st, b.symKey, b.symOff, s.bKey)
					ok = k == s.bKey && off+xo <= yo+base
				}
			} else if b.hasConst {
				ok = s.bKey == "" && b.constB+xo <= yo+base
			}
		}
		if inv, has := r.inv[s.aKey]; has && !ok && s.bKey != "" {
			k, off := r.follow(st, inv.sizeKey, inv.symOff, s.bKey)
			ok = k == s.bKey && off+xo <= yo+base
		}
	}
	if ok {
		return
	}
	parts := strings.Split(s.cKey, "|")
	why := "nothing on this path relates the arguments it passes"
	if s.a == "@opaque" {
		why = "koichiro cannot read the arguments it passes as a variable plus or minus a constant"
	}
	r.report(s.line, "INVARIANT_NOT_MAINTAINED",
		"'"+parts[0]+"' declares `@invariant("+parts[len(parts)-1]+")`, but this call "+
			"is not shown to establish it — "+why+
			". Check the relation before the call, or declare the same invariant here.")
}

func (r *spRun) limitArgument(st *spState, s *stmt) {
	have := spNoLow
	if s.cKey != "@const" && s.cKey != "@opaque" {
		have = r.lowOf(st, keyA(s))
		if s.cKey == "u" {
			have = max(have, 0)
		}
	}
	if have != spNoLow && have+s.off2 >= s.off {
		return
	}
	limit := strconv.Itoa(s.off)
	why := "nothing on this path shows is >= " + limit
	switch s.cKey {
	case "@const":
		why = "is below " + limit
	case "@opaque":
		why = "koichiro cannot read as a variable plus or minus a constant"
	}
	r.report(s.line, "INVARIANT_NOT_MAINTAINED",
		"'"+s.b+"' declares `@invariant("+s.bKey+" >= "+limit+")`, but "+
			"this call passes '"+spPlus(s.a, s.off2)+"', which "+why+
			". Check the value before the call (if ("+s.a+" >= "+strconv.Itoa(s.off-s.off2)+
			") …), or declare the same invariant on it.")
}

// spPlus spells name + off.
func spPlus(name string, off int) string {
	switch {
	case off > 0:
		return name + " + " + strconv.Itoa(off)
	case off < 0:
		return name + " - " + strconv.Itoa(-off)
	}
	return name
}

func (r *spRun) maintains(st *spState, s *stmt) {
	key, delta := keyA(s), s.off
	base, rel := 0, " < "
	if s.off2 == 1 {
		base, rel = 1, " <= "
	}
	preserved := true
	if delta != offsetUnknown && delta > 0 {
		b, ok := st.valid[key]
		preserved = ok && b.symKey != "" && b.symKey == s.bKey && b.symOff <= base-delta
		if !preserved {
			minus := ""
			if delta > 1 {
				minus = " - " + strconv.Itoa(delta)
			}
			r.report(s.line, "INVARIANT_NOT_MAINTAINED",
				"'"+s.a+"' is declared `@maintains("+s.a+rel+s.b+")`, but "+
					"this write (+"+strconv.Itoa(delta)+") is not shown to preserve it — nothing on this "+
					"path bounds '"+s.a+"' below '"+s.b+minus+"' first, so it can exceed '"+
					s.b+"'. Guard it (e.g. if ("+s.a+" >= "+s.b+") …) before the write.")
		}
	}
	if delta == offsetUnknown || s.bKey == "" {
		return
	}
	bound := spBound{symKey: s.bKey, symDisp: s.b, symOff: base}
	switch {
	case delta > 0:
		if preserved {
			st.valid[key] = bound
		} else {
			delete(st.valid, key)
		}
	case delta < 0:
		if lo := st.lowOf(key); lo != spNoLow && lo >= -delta {
			bound.symOff += delta
			st.valid[key] = bound
			st.low[key] = lo + delta
		} else {
			delete(st.valid, key)
		}
	default:
		st.valid[key] = bound
	}
}

func (r *spRun) establishes(st *spState, s *stmt) {
	base, rel := 0, " < "
	if s.off2&1 == 1 {
		base, rel = 1, " <= "
	}
	established := false
	switch {
	case s.cKey == "@mask":
		established = base == 1
	case s.cKey == "@opaque":
	case s.cKey == "":
		established = s.off2&2 == 2 && s.off < base
	case s.cKey == s.bKey:
		established = s.off < base
	default:
		if b, ok := st.valid[s.cKey]; ok && b.symKey == s.bKey {
			established = b.symOff+s.off <= base
		}
	}
	if !established {
		r.report(s.line, "INVARIANT_NOT_MAINTAINED",
			"'"+s.a+"' is declared `@maintains("+s.a+rel+s.b+")`, but "+
				"this set is not shown to establish it — koichiro cannot confirm the assigned "+
				"value is"+rel+"'"+s.b+"'. Assign a value bounded by '"+s.b+
				"' (e.g. 0 when '"+s.b+"' is unsigned, or '"+s.b+"' itself).")
	}
}

func (r *spRun) maintainsLow(st *spState, s *stmt) {
	limit := spGet(r.lowInv, keyA(s))
	if limit == spNoLow {
		return
	}
	preserved := false
	if s.off2&1 == 1 { // assigned, not stepped
		switch {
		case s.cKey == "@opaque":
		case s.cKey == "" || s.off2&2 == 2:
			preserved = s.off >= limit
		default:
			lo, ok := st.low[s.cKey]
			preserved = ok && lo+s.off >= limit
		}
	} else {
		preserved = s.off != offsetUnknown && s.off >= 0
	}
	if !preserved {
		c := strconv.Itoa(limit)
		r.report(s.line, "INVARIANT_NOT_MAINTAINED",
			"'"+s.a+"' is declared `@maintains("+s.a+" >= "+c+")`, but "+
				"this write is not shown to preserve it — koichiro cannot confirm the result "+
				"stays >= "+c+". Assign a value known >= "+c+" (a constant, "+
				"an unsigned term, or a variable guarded >= "+c+"), or only increase it.")
	}
}

func (r *spRun) index(st *spState, s *stmt) {
	key := keyA(s)
	isSize := s.b == "size" || s.b == "rsize"
	bufN, bufSym, bufOff, j := s.off, s.bKey, s.off3, s.off2
	needOff, what, code, needRel := 0, "indexes", "UNVALIDATED_INDEX", " < "
	if isSize {
		needOff, what, code, needRel = 1, "sizes a write into", "UNVALIDATED_SIZE", " <= "
		if s.b == "rsize" {
			what = "sizes a read from"
		}
	}
	access := spPlus(s.a, j)

	inRange := func(b spBound) bool { // without regard to wrapping
		if b.symKey != "" {
			k, off := r.follow(st, b.symKey, b.symOff, bufSym)
			return bufSym != "" && k == bufSym && off+j <= needOff+bufOff
		}
		if bufN >= 0 {
			return b.constB+j <= bufN+needOff
		}
		size := r.lowOf(st, bufSym)
		return bufSym != "" && b.hasConst && size != spNoLow && b.constB+j <= size+bufOff+needOff
	}
	wrapsAtIndex := func(b spBound) bool {
		return b.wrapVar && (j < b.wrapGuardOff || b.wrapVarStrict && j == b.wrapGuardOff)
	}

	var candidates []spBound
	if b, ok := st.valid[key]; ok {
		candidates = append(candidates, b)
	}
	if inv, ok := r.inv[key]; ok {
		candidates = append(candidates, spBound{symKey: inv.sizeKey, symDisp: inv.sizeDisp, symOff: inv.symOff})
	}
	covered := false
	var wrapping *spBound
	for i, c := range candidates {
		if !inRange(c) {
			continue
		}
		if wrapsAtIndex(c) || c.wrapLimNeed > 0 && st.lowOf(c.symKey) < c.wrapLimNeed {
			if wrapping == nil {
				wrapping = &candidates[i]
			}
		} else {
			covered = true
			break
		}
	}
	needLow := -j
	low := r.lowOf(st, key)
	if s.cKey == "u" {
		low = max(low, 0)
	}
	lowerOk := low != spNoLow && low >= needLow

	switch {
	case s.aKey == "":
		r.report(s.line, code,
			"'"+s.a+"' "+what+" a buffer, but koichiro cannot read this expression "+
				"as a variable plus or minus a constant, so no bound check can be matched "+
				"to it. Store it in a variable and bound that before the use (if (v < N) …), "+
				"or mark the access @unsafe.")
	case len(candidates) == 0:
		r.report(s.line, code,
			"'"+access+"' "+what+" a buffer but no bound check is present on "+
				"this path — koichiro cannot confirm it is in range (it is an untrusted "+
				"value). Add a runtime bound before the use (if ("+s.a+" < N) …, a "+
				"clamp / mask, or "+s.a+" % N), or mark the access @unsafe.")
	case covered:
		if !lowerOk {
			r.report(s.line, "INDEX_MAYBE_NEGATIVE", spNegative(s, access, needLow))
		}
	case wrapping != nil:
		c := *wrapping
		if wrapsAtIndex(c) {
			gk := strconv.Itoa(c.wrapGuardOff)
			how := "WRAPS for an unsigned value near the maximum (it lands at a small " +
				"value that passes the check while the access is far out of range)"
			if c.wrapVarStrict {
				how = "OVERFLOWS for a signed value near INT_MAX (undefined behaviour; it " +
					"wraps to a large negative that passes the check yet indexes out of range)"
			}
			r.report(s.line, "INAPPROPRIATE_BOUND",
				"'"+access+"' is guarded by an overflow-UNSAFE check — the guard adds "+
					gk+" to the untrusted '"+s.a+"' (`"+s.a+" + "+gk+"`), which "+
					how+". Whether that arithmetic overflows is an unverified property of an "+
					"untrusted value. Keep the arithmetic on the trusted limit instead — "+
					"`if ("+s.a+" < LIMIT && LIMIT - "+s.a+" >= "+gk+")` or "+
					"`if (LIMIT >= "+gk+" && "+s.a+" <= LIMIT - "+gk+")`.")
		} else {
			k := strconv.Itoa(c.wrapLimNeed)
			r.report(s.line, "INAPPROPRIATE_BOUND",
				"'"+access+"' is bounded by '"+c.symDisp+" - "+k+"', but "+
					"that subtraction UNDERFLOWS to a huge value when '"+c.symDisp+
					"' < "+k+" (unsigned), leaving the bound vacuous. Prove the companion "+
					"first — `if ("+c.symDisp+" >= "+k+" && "+s.a+" <= "+
					c.symDisp+" - "+k+")`.")
		}
	case candidates[0].symKey != "":
		r.symbolicMiss(s, candidates[0], access, what, code, needRel, needOff)
	default:
		bound := candidates[0].constB
		switch {
		case bufN < 0 && bufSym != "":
			need := strconv.Itoa(bound + j - needOff)
			r.report(s.line, code,
				"'"+access+"' "+what+" a buffer whose size is a VARIABLE, but it "+
					"is bounded by a constant (< "+strconv.Itoa(bound)+") — koichiro cannot confirm a "+
					"constant covers a variable size. Bound '"+s.a+"' by the buffer's "+
					"own allocation count (the identifier passed to malloc/calloc), or "+
					"show the count is at least "+need+" first: "+
					"check it on the path (if (count >= "+need+
					") …) or declare it (`@invariant(count >= "+need+")`).")
		case bufN < 0:
			r.report(s.line, code,
				"'"+access+"' "+what+" a buffer and is bounded (< "+strconv.Itoa(bound)+
					"), but koichiro cannot see the buffer's size, so it cannot confirm the "+
					"bound covers it. Use a fixed-size buffer or declare its size.")
		case bound+j > bufN+needOff:
			r.report(s.line, "INAPPROPRIATE_BOUND",
				"'"+access+"' is bounded (< "+strconv.Itoa(bound+j)+") but that does not "+
					"cover the buffer, which holds "+strconv.Itoa(bufN)+" — the access can still go "+
					"out of range. Bound it to the buffer's size (need '"+access+
					needRel+strconv.Itoa(bufN)+"').")
		}
	}
}

// symbolicMiss reports an index whose bound is a variable that does not cover the buffer.
func (r *spRun) symbolicMiss(s *stmt, b spBound, access, what, code, needRel string, needOff int) {
	key, off, disp := b.symKey, b.symOff, b.symDisp
	seen := set[string]{}
	for key != s.bKey && !seen[key] {
		inv, ok := r.inv[key]
		if !ok {
			break
		}
		seen[key] = true
		off += inv.symOff - 1
		key, disp = inv.sizeKey, inv.sizeDisp
	}
	if s.bKey == "" || key != s.bKey {
		r.report(s.line, code,
			"'"+access+"' "+what+" a buffer and is bounded by a variable, but "+
				"koichiro cannot relate that variable to this buffer's size. Bound it by the "+
				"buffer's own allocation count (the identifier passed to malloc/calloc), or "+
				"use a fixed-size buffer / declare its size, or mark the access @unsafe.")
		return
	}
	if off+s.off2 <= needOff+s.off3 {
		return
	}
	r.report(s.line, "INAPPROPRIATE_BOUND",
		"'"+access+"' must be"+needRel+"'"+disp+"', but the "+
			"check only bounds '"+s.a+"' to '"+spPlus(disp, off)+
			"' — the access can still reach the end. Tighten it so '"+access+
			needRel+disp+"'.")
}

func spNegative(s *stmt, access string, needLow int) string {
	n := strconv.Itoa(needLow)
	if s.cKey == "u" {
		return "'" + access + "' is bounded above but not below — '" + s.a + "' is " +
			"unsigned and nothing on this path shows it is >= " + n + ", so the " +
			"subtraction could wrap around to a huge index. Add a lower-bound guard " +
			"(if (" + s.a + " >= " + n + ") …) before the use."
	}
	if needLow <= 0 {
		n = "0"
	}
	return "'" + access + "' is bounded above but not below — '" + s.a + "' is signed " +
		"and nothing on this path shows it is >= " + n +
		", so the access could go below the buffer. Make '" + s.a +
		"' unsigned, add a lower-bound guard (if (" + s.a + " >= " +
		n + ") …), or declare `@invariant(" + s.a + " >= 0)`."
}
