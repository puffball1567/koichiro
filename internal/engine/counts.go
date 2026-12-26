package engine

import (
	"hash/maphash"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

const (
	rcMaxShares = 6   // shares of one object that are told apart
	rcMaxStates = 192 // states that are followed at one place
)

// What is known about a stored pointer; 0: nothing.
const (
	rcSlotEmpty    = 1 // it is null
	rcSlotDangling = 2 // its share was released, and it still points there
	rcSlotHolds    = 3 // it holds a pointer with its share
)

// rcObj is a counted object as the function sees it.
type rcObj struct {
	n        int  // the shares the function holds
	borrowed bool // the caller keeps it alive
	live     bool // something else is known to keep it alive
	raw      bool // its counter is not set yet
	mine     bool // it was made here
	gave     bool // a share was handed on
	dead     bool // it was freed
	nn       bool // it is known not to be null
	disp     string
	line     int
	why      string // why nothing keeps it alive any more
	outOf    string
}

// rcSt is the state of one path. It is shared by pointer and copied where paths separate.
type rcSt struct {
	objs     map[string]rcObj
	vars     map[string]string // the object a variable points to; empty: null
	slots    map[string]int
	slotLine map[string]int
	slotObj  map[string]string
	fresh    set[string]
	dang     map[string]int // roots through which a dangling pointer is reached, with the line
	dangIn   map[string]string
	swept    set[string]
	pendKey  string // a finding that the next event can still make void
	pendLine int
	pendMsg  string
	delta    int // the change of the counter in a retain or release function
	zero     int // 1: the counter was found to be zero, 2: not to be
}

type rcRun struct {
	prog           *program
	fn             *function
	fallback, decl ir.CountedType
	found          []Finding
	seen           set[Finding]
	breaks, conts  [][]*rcSt
	labels         map[string][]*rcSt
}

func (r *rcRun) diag(line int, code, msg string) {
	f := Finding{Line: line, Code: code, Message: msg}
	if !r.seen[f] {
		r.seen[f] = true
		r.found = append(r.found, f)
	}
}

func rcNewState() *rcSt {
	return &rcSt{objs: make(map[string]rcObj), vars: make(map[string]string),
		slots: make(map[string]int), slotLine: make(map[string]int), slotObj: make(map[string]string),
		fresh: make(set[string]), dang: make(map[string]int), dangIn: make(map[string]string),
		swept: make(set[string])}
}

func (st *rcSt) clone() *rcSt {
	c := *st
	c.objs, c.vars = maps.Clone(st.objs), maps.Clone(st.vars)
	c.slots, c.slotLine, c.slotObj = maps.Clone(st.slots), maps.Clone(st.slotLine), maps.Clone(st.slotObj)
	c.fresh, c.swept = maps.Clone(st.fresh), maps.Clone(st.swept)
	c.dang, c.dangIn = maps.Clone(st.dang), maps.Clone(st.dangIn)
	return &c
}

func rcCopies(sts []*rcSt) []*rcSt {
	copies := make([]*rcSt, len(sts))
	for i, st := range sts {
		copies[i] = st.clone()
	}
	return copies
}

// told is what tells an object of one state from that of another.
func (o rcObj) told() rcObj {
	o.disp, o.line, o.why, o.outOf = "", 0, "", ""
	return o
}

// same reports whether two states need not be told apart.
func (st *rcSt) same(other *rcSt) bool {
	return st.delta == other.delta && st.zero == other.zero && st.pendKey == other.pendKey &&
		maps.EqualFunc(st.objs, other.objs, func(x, y rcObj) bool { return x.told() == y.told() }) &&
		maps.Equal(st.vars, other.vars) && maps.Equal(st.slots, other.slots) &&
		maps.Equal(st.slotObj, other.slotObj) && maps.Equal(st.fresh, other.fresh) &&
		maps.Equal(st.swept, other.swept) && len(st.dang) == len(other.dang) &&
		!slices.ContainsFunc(slices.Collect(maps.Keys(st.dang)), func(k string) bool {
			return !has(other.dang, k) || st.dangIn[k] != other.dangIn[k]
		})
}

var rcSeed = maphash.MakeSeed()

// hash is equal for two states that are the same. The parts are added up, so that the order the
// maps are walked in does not matter.
func (st *rcSt) hash() uint64 {
	type part struct{ in, key, value string }
	sum := uint64(st.delta)<<8 + uint64(st.zero)
	add := func(in, key, value string) { sum += maphash.Comparable(rcSeed, part{in, key, value}) }
	for id, o := range st.objs {
		sum += maphash.Comparable(rcSeed, struct {
			id string
			o  rcObj
		}{id, o.told()})
	}
	for k, v := range st.vars {
		add("var", k, v)
	}
	for k, v := range st.slots {
		add("slot", k, strconv.Itoa(v))
	}
	for k, v := range st.slotObj {
		add("held", k, v)
	}
	for k := range st.fresh {
		add("fresh", k, "")
	}
	for k := range st.swept {
		add("swept", k, "")
	}
	for k := range st.dang {
		add("dangling", k, st.dangIn[k])
	}
	return sum
}

// rcKnown holds states by their hash.
type rcKnown map[uint64][]*rcSt

// find returns the hash of a state and whether it is known.
func (known rcKnown) find(st *rcSt) (uint64, bool) {
	h := st.hash()
	return h, slices.ContainsFunc(known[h], st.same)
}

func (r *rcRun) dedupe(sts []*rcSt, line int) []*rcSt {
	if len(sts) == 1 {
		return []*rcSt{sts[0]}
	}
	seen := rcKnown{}
	var kept []*rcSt
	for _, st := range sts {
		h, known := seen.find(st)
		if known {
			continue
		}
		seen[h] = append(seen[h], st)
		if len(kept) >= rcMaxStates {
			r.diag(line, "COUNT_UNPROVEN",
				"this function reaches more distinct reference-count states here than koichiro follows "+
					"("+strconv.Itoa(rcMaxStates)+"); the paths beyond that are not checked — split the function")
			break
		}
		kept = append(kept, st)
	}
	return kept
}

func rcIsSlot(key string) bool { return strings.HasPrefix(key, rcSlotMark) }

// rcTokens returns the tokens of the key of a stored pointer.
func rcTokens(key string) []string { return strings.Split(key[len(rcSlotMark):], rcTokSep) }

// rcSpell writes the key of a stored pointer as the source does.
func rcSpell(key string) string {
	return strings.ReplaceAll(key[len(rcSlotMark):], rcTokSep, "")
}

// rcSlotRoot is the variable a stored pointer is reached through.
func rcSlotRoot(key string) string {
	for _, t := range rcTokens(key) {
		if t != "" && (t[0] == '_' || t[0]|0x20 >= 'a' && t[0]|0x20 <= 'z') {
			return t
		}
	}
	return ""
}

func (st *rcSt) slotState(key string) int {
	if state, ok := st.slots[key]; ok {
		return state
	}
	if st.fresh[rcSlotRoot(key)] {
		return rcSlotEmpty
	}
	return 0
}

// givenUp reports whether a place holds no share any more.
func (st *rcSt) givenUp(place string) bool {
	if st.fresh[rcSlotRoot(rcSlotMark+place)] {
		return true
	}
	if strings.HasSuffix(place, "[") {
		for lead := range st.swept {
			if lead == place || strings.HasPrefix(lead, place+rcTokSep) {
				return true
			}
		}
		return false
	}
	state := st.slotState(rcSlotMark + place)
	return state == rcSlotEmpty || state == rcSlotDangling
}

func (st *rcSt) slotObject(key, disp string, line int) string {
	if id := st.slotObj[key]; id != "" && st.has(id) {
		return id
	}
	state := st.slotState(key)
	if state == rcSlotEmpty {
		return ""
	}
	id := "s:" + key
	if !st.has(id) {
		o := rcObj{disp: disp, line: line, live: state != rcSlotDangling}
		if state == rcSlotDangling {
			o.why = "its share was released at line " + strconv.Itoa(st.slotLine[key])
		}
		st.objs[id] = o
	}
	st.slotObj[key] = id
	return id
}

func (st *rcSt) has(id string) bool {
	_, ok := st.objs[id]
	return ok
}

func (st *rcSt) resolve(key, disp string, line int) string {
	if rcIsSlot(key) {
		return st.slotObject(key, disp, line)
	}
	return st.vars[key]
}

func (o rcObj) alive() bool {
	return !o.dead && (o.borrowed || o.n > 0 || o.live || (o.raw && !o.gave))
}

func (o rcObj) gone() string {
	if o.dead {
		return "it was freed"
	}
	if o.why != "" {
		return o.why
	}
	return "nothing is known to keep the object alive"
}

// forget is for an object that turns out to be null.
func (st *rcSt) forget(id string) {
	delete(st.objs, id)
	for k, v := range st.vars {
		if v == id {
			st.vars[k] = ""
		}
	}
	for k, v := range st.slotObj {
		if v == id {
			delete(st.slotObj, k)
			st.slots[k] = rcSlotEmpty
		}
	}
}

func (r *rcRun) settlePending(st *rcSt) {
	if st.pendKey != "" {
		r.diag(st.pendLine, "COUNT_NO_SHARE", st.pendMsg)
		st.pendKey = ""
	}
}

func (st *rcSt) heldByVar(key string) string {
	id := st.slotObj[key]
	if id == "" || !st.has(id) {
		return ""
	}
	for _, v := range st.vars {
		if v == id {
			return id
		}
	}
	return ""
}

// deleteSlots removes the slots drop is true for.
func (st *rcSt) deleteSlots(drop func(key string, state int) bool) {
	maps.DeleteFunc(st.slots, drop)
}

// apply is the effect of one event on a path.
func (r *rcRun) apply(st *rcSt, s *stmt) {
	fn := r.fn
	r.decl = r.fallback
	for _, key := range []string{s.aKey, s.bKey} {
		if d, ok := r.prog.Counted[fn.CountTypes[key]]; ok && fn.CountTypes[key] != "" {
			r.decl = d
			break
		}
	}
	if st.pendKey != "" && s.off != rcKill && s.off != rcFreshBase {
		if s.off == rcStore && s.aKey == st.pendKey && s.bKey == "" {
			st.pendKey = ""
			st.slots[s.aKey] = rcSlotEmpty
			delete(st.slotObj, s.aKey)
			return
		}
		r.settlePending(st)
	}
	role := fn.CountRole
	isSubject := role >= 1 && role <= 3 && s.aKey == string(fn.CountSubject.Key) && s.aKey != ""
	at := strconv.Itoa(s.line)
	notSet := func(o rcObj) string {
		if o.raw {
			return " (its counter is not set yet)"
		}
		return ""
	}
	switch s.off {
	case rcBind:
		switch s.off2 {
		case 0:
			if v, ok := st.vars[s.bKey]; ok {
				st.vars[s.aKey] = v
			} else {
				delete(st.vars, s.aKey)
			}
		case 1, 2:
			id := "e:" + s.aKey + ":" + at
			if o, ok := st.objs[id]; ok && o.n > 0 && !o.dead {
				r.diag(o.line, "COUNT_LEAK",
					"the share of '"+o.disp+"' taken here is still held when the same "+
						"statement runs again and takes another: the first is never given back")
			}
			o := rcObj{raw: s.off2 == 2, mine: s.off2 == 2, disp: s.a, line: s.line, outOf: s.b}
			if s.off2 == 1 {
				o.n = 1
			}
			st.objs[id] = o
			st.vars[s.aKey] = id
		case 3:
			if s.bKey != "" {
				st.vars[s.aKey] = st.slotObject(s.bKey, s.b, s.line)
			} else {
				id := "u:" + s.aKey + ":" + at
				st.objs[id] = rcObj{live: true, disp: s.a, line: s.line}
				st.vars[s.aKey] = id
			}
		default:
			st.vars[s.aKey] = ""
		}
	case rcAcquire:
		id := st.resolve(s.aKey, s.a, s.line)
		o, ok := st.objs[id]
		if id == "" || !ok {
			return
		}
		if o.raw {
			r.diag(s.line, "COUNT_UNPROVEN",
				"'"+s.a+"' is retained before its counter is set: a new object starts with the "+
					"count its creator assigns (`"+s.a+"->"+r.decl.Count+" = 1`)")
		} else if !o.alive() {
			r.diag(s.line, "COUNT_USE_AFTER_RELEASE",
				"'"+s.a+"' is retained here, but this function holds no share of it and "+
					o.gone()+": the object may already be gone. Take the share while something still "+
					"keeps it alive.")
		}
		if o.n >= rcMaxShares {
			r.diag(s.line, "COUNT_UNPROVEN",
				"this function holds more shares of '"+s.a+"' than koichiro follows ("+
					strconv.Itoa(rcMaxShares)+")")
		} else {
			if o.borrowed && o.n == 0 {
				o.line = s.line
			}
			o.n++
		}
		st.objs[id] = o
	case rcRelease:
		if s.off2 == 0 && rcIsSlot(s.aKey) {
			r.releaseSlot(st, s)
			return
		}
		id := st.resolve(s.aKey, s.a, s.line)
		o, ok := st.objs[id]
		if id == "" || !ok {
			return
		}
		if o.dead {
			r.diag(s.line, "COUNT_USE_AFTER_RELEASE", "'"+s.a+"' is used here after it was freed")
		} else if o.n > 0 {
			o.n--
			if s.off2 != 0 {
				o.gave = true
			}
			if o.n == 0 && !o.borrowed {
				o.live = false
				switch s.off2 {
				case 0:
					o.why = "its last share here was released at line " + at
				case 1:
					o.why = "its share was handed to '" + s.b + "' at line " + at
				default:
					o.why = "its share was returned"
				}
			}
		} else {
			switch s.off2 {
			case 0:
				if o.borrowed {
					r.diag(s.line, "COUNT_OVER_RELEASE",
						"'"+s.a+"' is released, but this function holds no share of it: the pointer "+
							"is borrowed from the caller, and this would give back the caller's share. Take "+
							"one with '"+r.decl.Retain+"' first, or declare `@frees("+s.a+")` if the "+
							"function is meant to take over the caller's.")
				} else {
					why := ""
					if o.why != "" {
						why = " (" + o.why + ")"
					}
					r.diag(s.line, "COUNT_OVER_RELEASE",
						"'"+s.a+"' is released, but this function holds no share of it here"+why+
							": this gives back a share that belongs to another holder")
				}
			case 1:
				r.diag(s.line, "COUNT_NO_SHARE",
					"'"+s.a+"' is handed to '"+s.b+"', which takes over a share, but this "+
						"function holds none to give"+notSet(o)+
						": take one with '"+r.decl.Retain+"' first")
			default:
				r.diag(s.line, "COUNT_NO_SHARE",
					"'"+s.a+"' is returned from a function declared `@owns`, so the caller receives "+
						"a share — but this function holds none to give"+notSet(o)+
						": take one with '"+r.decl.Retain+"' first")
			}
		}
		st.objs[id] = o
	case rcUse:
		id := st.resolve(s.aKey, s.a, s.line)
		o, ok := st.objs[id]
		if id == "" || !ok {
			return
		}
		if role == 2 && isSubject && st.delta < 0 && st.zero != 1 && !o.dead {
			r.diag(s.line, "COUNT_USE_AFTER_RELEASE",
				"'"+s.a+"' is "+s.b+" after its count was decremented: unless that was the "+
					"last share, another holder may free the object at any moment")
		} else if s.off2 == 1 && o.alive() && !(o.borrowed || o.n > 0 || (o.raw && !o.gave)) {
			r.diag(s.line, "COUNT_USE_AFTER_RELEASE",
				"'"+s.a+"' is "+s.b+" while this function holds no share of it: the object "+
					"is kept alive only by a pointer stored elsewhere, which the callee may release "+
					"while it is still using the object. Take a share with '"+r.decl.Retain+
					"' for the duration of the call.")
		} else if !o.alive() {
			r.diag(s.line, "COUNT_USE_AFTER_RELEASE",
				"'"+s.a+"' is "+s.b+" here, but this function holds no share of it and "+
					o.gone()+": the object may already be gone. Use it before giving the share up, "+
					"or take a share with '"+r.decl.Retain+"' while it is still known to be alive.")
		}
	case rcStore:
		r.store(st, s, notSet)
	case rcCall:
		r.call(st, s)
	case rcStep:
		if (role == 1 || role == 2) && isSubject {
			st.delta += s.off2
			return
		}
		r.diag(s.line, "COUNT_DIRECT_WRITE",
			"the counter of '"+s.a+"' is changed here, outside the retain and release "+
				"functions of its type ('"+r.decl.Retain+"', '"+r.decl.Release+"'): shares are "+
				"taken and given back only through them")
	case rcSet:
		id := st.vars[s.aKey]
		if o, ok := st.objs[id]; ok && id != "" && o.raw && !isSubject {
			if s.off2 < 0 {
				r.diag(s.line, "COUNT_UNPROVEN",
					"the counter of the new object '"+s.a+"' is set to a value that is not a "+
						"constant: koichiro cannot tell how many shares it starts with")
			} else {
				o.n = min(s.off2, rcMaxShares)
			}
			o.raw = false
			st.objs[id] = o
			return
		}
		r.diag(s.line, "COUNT_DIRECT_WRITE",
			"the counter of '"+s.a+"' is assigned here: only the function that allocates an "+
				"object sets its first count, and after that it changes only through '"+
				r.decl.Retain+"' and '"+r.decl.Release+"'")
	case rcDealloc:
		id := st.vars[s.aKey]
		o, ok := st.objs[id]
		if id == "" || !ok {
			return
		}
		switch {
		case o.dead:
			r.diag(s.line, "COUNT_DIRECT_FREE", "'"+s.a+"' is freed here a second time")
		case role == 3 && isSubject:
		case role == 2 && isSubject:
			if st.zero != 1 {
				r.diag(s.line, "COUNT_RELEASE_MISMATCH",
					"'"+s.a+"' is freed on a path where its count was not found to be zero: "+
						"another holder may still have a share. Free it only in the branch where the "+
						"decremented count is zero.")
			}
		case !(o.mine && !o.gave):
			r.diag(s.line, "COUNT_DIRECT_FREE",
				"'"+s.a+"' is deallocated with '"+s.b+"', but other holders may have shares "+
					"of it: give up this function's share with '"+r.decl.Release+"' instead, which "+
					"frees the object when the last share is gone")
		}
		o.dead = true
		o.n = 0
		st.objs[id] = o
	case rcHolderFreed:
		for _, place := range strings.Split(s.cKey, rcPathSep) {
			if place == "" || st.givenUp(place) {
				continue
			}
			toks := strings.Split(place, rcTokSep)
			if last := len(toks) - 1; toks[last] == "[" {
				r.diag(s.line, "COUNT_LEAK",
					"'"+s.a+"' is deallocated with '"+s.b+"' while the elements of '"+
						strings.Join(toks[:last], "")+"' may still hold pointers with their shares: "+
						"those shares are never given back. Release each element with '"+r.decl.Release+
						"' in a loop first.")
			} else {
				r.diag(s.line, "COUNT_LEAK",
					"'"+s.a+"' is deallocated with '"+s.b+"' while '"+strings.Join(toks, "")+
						"' may still hold a pointer with its share: that share is never given back. "+
						"Release it with '"+r.decl.Release+"' first.")
			}
		}
	case rcUnmodeled:
		if s.off2 == 1 && s.b != "" && st.fresh[s.b] {
			return
		}
		r.diag(s.line, "COUNT_UNPROVEN", s.a)
	case rcUnproven:
		r.diag(s.line, "COUNT_UNPROVEN",
			"'"+s.a+"' is passed to '"+s.b+"', which has no body in this translation unit "+
				"and no contract for that parameter: declare `@borrows(p)` on it if it only uses the "+
				"object during the call, or `@moves(p)` if it takes over a share")
	case rcKill:
		r.kill(st, s)
	case rcMovedOut:
		st.deleteSlots(func(key string, _ int) bool { return rcSlotRoot(key) == s.a })
	case rcFreshBase:
		st.fresh[s.a] = true
		st.deleteSlots(func(key string, _ int) bool { return rcSlotRoot(key) == s.a })
	}
}

// releaseSlot releases the share of a stored pointer.
func (r *rcRun) releaseSlot(st *rcSt, s *stmt) {
	id := st.slotObj[s.aKey]
	o, ok := st.objs[id]
	ok = ok && id != ""
	if ok && o.n > 0 {
		o.n--
		if o.n == 0 {
			o.live = true
		}
		st.objs[id] = o
		return
	}
	switch st.slotState(s.aKey) {
	case rcSlotEmpty:
	case rcSlotDangling:
		r.diag(s.line, "COUNT_OVER_RELEASE",
			"'"+s.a+"' is released again: the share it held was already released at line "+
				strconv.Itoa(st.slotLine[s.aKey])+", and it has not been assigned since")
	default:
		st.slots[s.aKey] = rcSlotDangling
		st.slotLine[s.aKey] = s.line
		if ok {
			o.live = false
			o.why = "the share '" + s.a + "' held was released at line " + strconv.Itoa(s.line)
			st.objs[id] = o
		}
	}
}

// store gives the stored pointer aKey the value bKey, with a share.
func (r *rcRun) store(st *rcSt, s *stmt, notSet func(rcObj) string) {
	holds := func(state int) bool { return state == 0 || state == rcSlotHolds }
	mayHold := holds(st.slotState(s.aKey))
	taken := ""
	if mayHold {
		taken = st.heldByVar(s.aKey)
	}
	if taken != "" {
		if o := st.objs[taken]; o.n < rcMaxShares {
			o.n++
			st.objs[taken] = o
		}
	}
	if s.bKey == "" {
		if mayHold && taken == "" {
			r.diag(s.line, "COUNT_SLOT_OVERWRITTEN",
				"'"+s.a+"' is set to NULL while it may still hold a pointer with its share: "+
					"that share is never given back. Release it first.")
		}
		st.slots[s.aKey] = rcSlotEmpty
		delete(st.slotObj, s.aKey)
		return
	}
	if mayHold && taken == "" {
		r.diag(s.line, "COUNT_SLOT_OVERWRITTEN",
			"'"+s.a+"' is assigned while it may still hold a pointer with its share: that "+
				"share is never given back. Release the old one first, or assign only where '"+s.a+
				"' is known to be NULL.")
	}
	id := st.resolve(s.bKey, s.b, s.line)
	o, ok := st.objs[id]
	if id == "" || !ok {
		if _, known := st.vars[s.bKey]; known && !rcIsSlot(s.bKey) {
			st.slots[s.aKey] = rcSlotEmpty
			delete(st.slotObj, s.aKey)
		} else {
			st.slots[s.aKey] = rcSlotHolds
		}
		return
	}
	if o.n > 0 {
		o.n--
		o.gave = true
		if o.n == 0 {
			o.live = true
		}
	} else {
		msg := "'" + s.b + "' is stored into '" + s.a + "', which then holds it — but no " +
			"share is given with it" + notSet(o) +
			", so nothing keeps the object alive for that holder. Take one with '" +
			r.decl.Retain + "' first."
		if rcIsSlot(s.bKey) && holds(st.slotState(s.bKey)) {
			st.pendKey, st.pendLine, st.pendMsg = s.bKey, s.line, msg
		} else {
			r.diag(s.line, "COUNT_NO_SHARE", msg)
		}
	}
	st.objs[id] = o
	st.slots[s.aKey] = rcSlotHolds
	st.slotObj[s.aKey] = id
}

// call is a call that may run any code.
func (r *rcRun) call(st *rcSt, s *stmt) {
	freed := s.bKey + rcTokSep
	for _, key := range sortedKeys(st.slots) {
		if st.slots[key] != rcSlotDangling {
			continue
		}
		if s.a != "" && rcSlotRoot(key) == s.a ||
			s.bKey != "" && strings.HasPrefix(key[len(rcSlotMark):], freed) {
			delete(st.slots, key)
			continue
		}
		r.diag(s.line, "COUNT_SLOT_DANGLING",
			"'"+rcSpell(key)+"' still holds the pointer "+
				"whose share was released at line "+strconv.Itoa(st.slotLine[key])+" while '"+
				s.b+"' is called: anything that reads it there uses a released object. Set it to "+
				"NULL or assign it right after the release.")
	}
	if s.a != "" {
		delete(st.dang, s.a)
		delete(st.dangIn, s.a)
	}
	if s.bKey != "" {
		for _, root := range sortedKeys(st.dangIn) {
			if path := st.dangIn[root]; path != "" && strings.HasPrefix(path+rcTokSep, freed) {
				delete(st.dang, root)
				delete(st.dangIn, root)
			}
		}
	}
	for _, root := range sortedKeys(st.dang) {
		r.diag(s.line, "COUNT_SLOT_DANGLING",
			"'"+root+"' still holds a pointer whose share was released at line "+
				strconv.Itoa(st.dang[root])+" while '"+s.b+"' is called")
	}
	mentioned := strings.Split(s.cKey, rcTokSep)
	for _, n := range mentioned {
		delete(st.fresh, n)
	}
	st.deleteSlots(func(key string, state int) bool {
		return state == rcSlotHolds && slices.Contains(mentioned, rcSlotRoot(key))
	})
	st.deleteSlots(func(key string, state int) bool {
		return state == rcSlotEmpty && !st.fresh[rcSlotRoot(key)]
	})
	maps.DeleteFunc(st.slotObj, func(key, _ string) bool { return !st.fresh[rcSlotRoot(key)] })
	for id, o := range st.objs {
		if !o.borrowed && o.n == 0 && o.live {
			o.live = false
			o.why = "'" + s.b + "', called at line " + strconv.Itoa(s.line) + ", may have released it"
			st.objs[id] = o
		}
	}
}

// kill is the assignment of a variable: what was named through it has no name any more.
func (r *rcRun) kill(st *rcSt, s *stmt) {
	delete(st.fresh, s.a)
	for _, key := range sortedKeys(st.slots) {
		toks := rcTokens(key)
		at := slices.Index(toks, s.a)
		if at < 0 {
			continue
		}
		if st.slots[key] == rcSlotDangling {
			line, known := st.slotLine[key]
			root := rcSlotRoot(key)
			if root == s.a {
				r.diag(s.line, "COUNT_SLOT_DANGLING",
					"'"+rcSpell(key)+"' still holds the "+
						"pointer whose share was released at line "+strconv.Itoa(line)+
						" when '"+s.a+"' is assigned: it can no longer be cleared through that name")
			} else {
				path := strings.Join(toks[:at], rcTokSep)
				if _, ok := st.dang[root]; ok && st.dangIn[root] != path {
					path = ""
				}
				st.dangIn[root] = path
				if !known {
					line = s.line
				}
				st.dang[root] = line
			}
		}
		delete(st.slots, key)
	}
	maps.DeleteFunc(st.slotObj, func(key, _ string) bool { return slices.Contains(rcTokens(key), s.a) })
}

// exit checks what a path still holds where the function returns; line is 0 at its end.
func (r *rcRun) exit(st *rcSt, line int) {
	fn := r.fn
	at, here := "", fn.CountEnd
	if line > 0 {
		at, here = " at line "+strconv.Itoa(line), line
	}
	r.settlePending(st)
	r.decl = r.fallback
	for _, id := range sortedKeys(st.objs) {
		o := st.objs[id]
		if o.dead || o.n == 0 {
			continue
		}
		out := ""
		if o.outOf != "" {
			out = ". ('" + o.outOf + "' writes it through an out-parameter: on a " +
				"path where it did not, the pointer is NULL — test the pointer itself, which is " +
				"what tells koichiro there is nothing to release.)"
		}
		r.diag(o.line, "COUNT_LEAK",
			"a share of '"+o.disp+"' is held from here and never given back on a path that "+
				"returns"+at+": release it with '"+r.decl.Release+"', store it, hand it to a "+
				"function that takes it over, or return it from a function declared `@owns`"+out)
	}
	ended := make(set[string])
	for _, alts := range fn.CountEnded {
		given := false
		for _, place := range alts {
			ended[rcSlotRoot(rcSlotMark+place)] = true
			if st.givenUp(place) {
				given = true
			}
		}
		if given || len(alts) == 0 {
			continue
		}
		toks := strings.Split(alts[0], rcTokSep)
		if last := len(toks) - 1; toks[last] == "[" {
			r.diag(here, "COUNT_LEAK",
				"the elements of '"+strings.Join(toks[:last], "")+"' may still hold pointers "+
					"with their shares when the object is destroyed"+at+": those shares are never "+
					"given back. Release each element with '"+r.decl.Release+"' in a loop first.")
		} else {
			r.diag(here, "COUNT_LEAK",
				"'"+strings.Join(toks, "")+"' may still hold a pointer with its share when the object is "+
					"destroyed"+at+": that share is never given back. Release it with '"+
					r.decl.Release+"' first.")
		}
	}
	for _, key := range sortedKeys(st.slots) {
		state, root := st.slots[key], rcSlotRoot(key)
		scoped := slices.Contains(fn.CountScoped, root)
		if state == rcSlotHolds && scoped {
			if id := st.slotObj[key]; id == "" || st.has(id) {
				r.diag(here, "COUNT_LEAK",
					"'"+rcSpell(key)+"' holds a pointer with "+
						"its share when '"+root+"' goes out of scope"+at+": that share "+
						"is never given back. Release it before the function returns.")
			}
		}
		if state != rcSlotDangling || scoped || ended[root] {
			continue
		}
		from, ok := st.slotLine[key]
		if !ok {
			from = here
		}
		r.diag(from, "COUNT_SLOT_DANGLING",
			"'"+rcSpell(key)+"' gives up its share here "+
				"and still holds the pointer when the function returns"+at+": the next reader "+
				"uses a released object. Set it to NULL or assign it.")
	}
	for _, root := range sortedKeys(st.dang) {
		if slices.Contains(fn.CountScoped, root) || ended[root] {
			continue
		}
		r.diag(st.dang[root], "COUNT_SLOT_DANGLING",
			"a pointer reached through '"+root+"' gives up its share here and is still stored "+
				"when the function returns"+at+": free '"+root+"', or clear its elements")
	}
	r.exitRole(st, at)
}

// exitRole checks that a retain or release function changes the counter by one.
func (r *rcRun) exitRole(st *rcSt, at string) {
	fn := r.fn
	if fn.CountRole != 1 && fn.CountRole != 2 || fn.CountSubject.Key == "" {
		return
	}
	id := st.vars[string(fn.CountSubject.Key)]
	o, ok := st.objs[id]
	if id == "" || !ok {
		return
	}
	field := fn.CountSubject.Disp + "->" + r.decl.Count
	switch {
	case fn.CountRole == 1:
		if st.delta != 1 {
			r.diag(fn.line, "COUNT_RETAIN_MISMATCH",
				"'"+fn.name+"' is declared the retain function of '"+r.decl.TypeName+
					"', but on a path that returns"+at+" it changes '"+field+"' by "+strconv.Itoa(st.delta)+
					", not by +1: every call must take exactly one share")
		}
	case st.delta != -1:
		r.diag(fn.line, "COUNT_RELEASE_MISMATCH",
			"'"+fn.name+"' is declared the release function of '"+r.decl.TypeName+
				"', but on a path that returns"+at+" it changes '"+field+"' by "+strconv.Itoa(st.delta)+
				", not by -1: every call must give back exactly one share")
	case st.zero == 1 && !o.dead:
		r.diag(fn.line, "COUNT_RELEASE_MISMATCH",
			"'"+fn.name+"' returns"+at+" with '"+field+"' at zero and the object "+
				"not freed: the last share is gone, so nothing will ever free it")
	case st.zero == 0:
		r.diag(fn.line, "COUNT_RELEASE_MISMATCH",
			"'"+fn.name+"' decrements '"+field+"' but, on a path that returns"+at+
				", never tests whether it reached zero: koichiro cannot see that the last release "+
				"frees the object. Test the decremented count in an `if` (`if (--"+field+
				" == 0) { … }`).")
	}
}

// nullSplit is the state on the side of a null test, or nil where that side cannot be reached.
func (st *rcSt) nullSplit(key string, nonNull bool) *rcSt {
	side := st.clone()
	if rcIsSlot(key) {
		state := st.slotState(key)
		if nonNull {
			if state == rcSlotEmpty {
				return nil
			}
		} else if state == 0 || state == rcSlotHolds {
			if id := st.slotObj[key]; id != "" && side.has(id) {
				side.forget(id)
			}
			side.slots[key] = rcSlotEmpty
			delete(side.slotObj, key)
		}
		return side
	}
	id, ok := st.vars[key]
	if !ok {
		return side
	}
	o, ok := st.objs[id]
	if id == "" || !ok {
		if nonNull {
			return nil
		}
		return side
	}
	if nonNull {
		o.nn = true
		side.objs[id] = o
	} else if o.nn {
		return nil
	} else {
		side.forget(id)
	}
	return side
}

// runBody follows body from the states in and returns those at its end.
func (r *rcRun) runBody(body []*stmt, in []*rcSt) []*rcSt {
	cur := in
	for _, s := range body {
		switch s.kind {
		case stInstr:
			switch s.ik {
			case ikCount:
				for _, st := range cur {
					r.apply(st, s)
				}
				if len(cur) > 1 {
					cur = r.dedupe(cur, s.line)
				}
			case ikReturn:
				for _, st := range cur {
					r.exit(st, s.line)
				}
				cur = nil
			case ikBreak:
				if n := len(r.breaks); n > 0 {
					r.breaks[n-1] = append(r.breaks[n-1], cur...)
				}
				cur = nil
			case ikContinue:
				if n := len(r.conts); n > 0 {
					r.conts[n-1] = append(r.conts[n-1], cur...)
				}
				cur = nil
			case ikGoto:
				r.labels[s.a] = append(r.labels[s.a], cur...)
				cur = nil
			}
		case stLabel:
			cur = r.dedupe(slices.Concat(cur, r.labels[s.labelName]), s.line)
			delete(r.labels, s.labelName)
		case stIf:
			var thenIn, elseIn []*rcSt
			for _, st := range cur {
				if s.condKey != "" {
					if t := st.nullSplit(s.condKey, s.condThenNonNull); t != nil {
						thenIn = append(thenIn, t)
					}
					if e := st.nullSplit(s.condKey, !s.condThenNonNull); e != nil {
						elseIn = append(elseIn, e)
					}
					continue
				}
				t, e := st.clone(), st.clone()
				if s.predKey == "rc:zero" {
					t.zero, e.zero = 1, 2
					if s.predThenNonZero {
						t.zero, e.zero = 2, 1
					}
				}
				thenIn, elseIn = append(thenIn, t), append(elseIn, e)
			}
			a := r.runBody(s.thenBody, thenIn)
			b := r.runBody(s.elseBody, elseIn)
			cur = r.dedupe(slices.Concat(a, b), s.line)
		case stLoop:
			cur = r.runLoop(s, cur)
		case stSwitch:
			r.breaks = append(r.breaks, nil)
			var outs []*rcSt
			for _, c := range s.cases {
				outs = append(outs, r.runBody(c, rcCopies(cur))...)
			}
			left := rcPop(&r.breaks)
			if !s.hasDefault {
				outs = append(outs, cur...)
			}
			cur = r.dedupe(append(outs, left...), s.line)
		}
	}
	return cur
}

func rcPop(stack *[][]*rcSt) []*rcSt {
	last := len(*stack) - 1
	top := (*stack)[last]
	*stack = (*stack)[:last]
	return top
}

// runLoop follows a loop until no turn brings a state that was not there before.
func (r *rcRun) runLoop(s *stmt, cur []*rcSt) []*rcSt {
	const maxTurns = 24
	headerAt := min(s.headerAt, len(s.loopBody))
	tailAt := max(headerAt, min(s.tailAt, len(s.loopBody)))
	seenHead := rcKnown{}
	work := r.dedupe(cur, s.line)
	var exits []*rcSt
	settled := false
	for range maxTurns {
		var fresh []*rcSt
		for _, st := range work {
			if h, known := seenHead.find(st); !known {
				seenHead[h] = append(seenHead[h], st.clone()) // the body changes st
				fresh = append(fresh, st)
			}
		}
		if len(fresh) == 0 {
			settled = true
			break
		}
		afterCond := r.runBody(s.loopBody[:headerAt], fresh)
		if !s.doWhile {
			exits = append(exits, rcCopies(afterCond)...)
		}
		r.breaks = append(r.breaks, nil)
		r.conts = append(r.conts, nil)
		afterBody := r.runBody(s.loopBody[headerAt:tailAt], afterCond)
		left, continued := rcPop(&r.breaks), rcPop(&r.conts)
		exits = append(exits, left...)
		afterTail := r.runBody(s.loopBody[tailAt:], r.dedupe(slices.Concat(afterBody, continued), s.line))
		if s.doWhile {
			exits = append(exits, rcCopies(afterTail)...)
		}
		work = afterTail
	}
	if !settled {
		r.diag(s.line, "COUNT_UNPROVEN",
			"the reference-count state of this loop does not settle: each iteration changes "+
				"how many shares are held, so koichiro cannot follow them to the exit")
	}
	swept := make(set[string])
	for _, st := range exits {
		for root, lead := range st.dangIn {
			if _, ok := st.dang[root]; ok && lead != "" {
				swept[lead] = true
			}
		}
	}
	for _, st := range exits {
		maps.Copy(st.swept, swept)
	}
	return r.dedupe(exits, s.line)
}

// analyzeCounts follows the shares a function takes and gives back of objects that are shared by
// counting references.
func analyzeCounts(prog *program, fn *function) []Finding {
	if len(fn.countBody) == 0 && fn.CountRole == 0 && len(fn.CountEnded) == 0 {
		return nil
	}
	r := &rcRun{prog: prog, fn: fn, seen: make(set[Finding]), labels: make(map[string][]*rcSt)}
	types := sortedKeys(prog.Counted)
	if len(types) > 0 {
		r.fallback = prog.Counted[types[0]]
	}
	for _, name := range types { // rather one the function has to do with
		if slices.Contains(slices.Collect(maps.Values(fn.CountTypes)), name) {
			r.fallback = prog.Counted[name]
			break
		}
	}
	for _, p := range fn.CountParams {
		if d, ok := prog.Counted[fn.CountTypes[string(p.Key)]]; ok {
			r.fallback = d
			break
		}
	}
	subject := string(fn.CountSubject.Key)
	if fn.CountRole != 0 {
		if d, ok := prog.Counted[fn.CountTypes[subject]]; ok {
			r.fallback = d
		} else {
			for _, name := range types {
				d := prog.Counted[name]
				if fn.name == d.Retain || fn.name == d.Release || fn.name == d.Destroy {
					r.fallback = d
				}
			}
		}
	}
	r.decl = r.fallback
	if fn.CountRole != 0 && subject == "" {
		r.diag(fn.line, "COUNT_UNPROVEN",
			"'"+fn.name+"' is named in `@refcounted "+r.decl.TypeName+" { … }` but has no "+
				"parameter of type '"+r.decl.TypeName+" *' for it to act on")
		return r.found
	}
	st := rcNewState()
	for _, p := range fn.CountParams {
		id := "p:" + string(p.Key)
		isSubject := fn.CountRole != 0 && string(p.Key) == subject
		o := rcObj{borrowed: isSubject || !p.Takes, disp: p.Disp, line: fn.line}
		if p.Takes && !isSubject {
			o.n = 1
		}
		st.objs[id] = o
		st.vars[string(p.Key)] = id
	}
	for _, end := range r.runBody(fn.countBody, []*rcSt{st}) {
		r.exit(end, 0)
	}
	return r.found
}
