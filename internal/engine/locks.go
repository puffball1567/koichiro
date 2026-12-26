package engine

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

const (
	lockSep      = "\x1f"
	unsharedMark = "\x01unshared:"
)

// lockHeld is a lock that may be held, with the place it was taken at.
type lockHeld struct{ key, at string }

// lockLent is a variable a thread may have been given. An empty thread is one that is no longer
// known by a handle.
type lockLent struct{ thread, v string }

// lockLoad is a pointer that was given the value of protected data.
type lockLoad struct {
	p                 string
	kind              int
	lock, disp, field string
}

// lockState is what is known about locks and shared objects at one place. Pairs of names are
// joined with lockSep.
type lockState struct {
	dead      bool // no path arrives here
	must      set[string]
	may       set[lockHeld]
	same      set[string]
	maybeSame set[string]
	given     set[string]
	holds     set[string]
	lent      set[lockLent]
	round     set[string]
	elements  set[string]
	loads     set[lockLoad]
	less      set[string]
}

func newLockState() *lockState {
	return &lockState{
		must: set[string]{}, may: set[lockHeld]{}, same: set[string]{}, maybeSame: set[string]{},
		given: set[string]{}, holds: set[string]{}, lent: set[lockLent]{}, round: set[string]{},
		elements: set[string]{}, loads: set[lockLoad]{}, less: set[string]{},
	}
}

func (st *lockState) clone() *lockState {
	return &lockState{
		dead: st.dead, must: maps.Clone(st.must), may: maps.Clone(st.may), same: maps.Clone(st.same),
		maybeSame: maps.Clone(st.maybeSame), given: maps.Clone(st.given), holds: maps.Clone(st.holds),
		lent: maps.Clone(st.lent), round: maps.Clone(st.round), elements: maps.Clone(st.elements),
		loads: maps.Clone(st.loads), less: maps.Clone(st.less),
	}
}

func (st *lockState) equal(o *lockState) bool {
	return st.dead == o.dead && maps.Equal(st.must, o.must) && maps.Equal(st.may, o.may) &&
		maps.Equal(st.same, o.same) && maps.Equal(st.maybeSame, o.maybeSame) &&
		maps.Equal(st.given, o.given) && maps.Equal(st.holds, o.holds) &&
		maps.Equal(st.lent, o.lent) && maps.Equal(st.round, o.round) &&
		maps.Equal(st.elements, o.elements) && maps.Equal(st.loads, o.loads) &&
		maps.Equal(st.less, o.less)
}

// lockWhere returns the entries of s for which keep holds, as a new set.
func lockWhere[T comparable](s set[T], keep func(T) bool) set[T] {
	r := make(set[T], len(s))
	for x := range s {
		if keep(x) {
			r[x] = true
		}
	}
	return r
}

func lockBoth[T comparable](x, y set[T]) set[T] {
	return lockWhere(x, func(k T) bool { return y[k] })
}

// join makes st hold what holds on either of two paths that meet.
func (st *lockState) join(y *lockState) {
	if y.dead {
		return
	}
	if st.dead {
		*st = *y.clone()
		return
	}
	st.must = lockBoth(st.must, y.must)
	st.same = lockBoth(st.same, y.same)
	st.less = lockBoth(st.less, y.less)
	maps.Copy(st.may, y.may)
	maps.Copy(st.given, y.given)
	maps.Copy(st.holds, y.holds)
	maps.Copy(st.lent, y.lent)
	maps.Copy(st.round, y.round)
	maps.Copy(st.elements, y.elements)
	maps.Copy(st.loads, y.loads)
	maps.Copy(st.maybeSame, y.maybeSame)
}

func (st *lockState) isLent(v string) bool {
	for l := range st.lent {
		if l.v == v {
			return true
		}
	}
	return false
}

func (st *lockState) isUnshared(v string) bool {
	return v != "" && st.must[unsharedMark+v] && !st.isLent(v)
}

func (st *lockState) mayHold() set[string] {
	r := make(set[string], len(st.may))
	for h := range st.may {
		r[h.key] = true
	}
	return r
}

// lockPartners returns what v is paired with, in order.
func lockPartners(pairs set[string], v string) []string {
	var r []string
	for _, p := range sortedKeys(pairs) {
		f := strings.Split(p, lockSep)
		if len(f) == 2 {
			if f[0] == v {
				r = append(r, f[1])
			} else if f[1] == v {
				r = append(r, f[0])
			}
		}
	}
	return r
}

// reachable returns v and everything that may be reached from it.
func (st *lockState) reachable(v string) []string {
	r := []string{v}
	for i := 0; i < len(r); i++ {
		x := r[i]
		for _, y := range lockPartners(st.maybeSame, x) {
			if !slices.Contains(r, y) {
				r = append(r, y)
			}
		}
		for _, p := range sortedKeys(st.holds) {
			f := strings.Split(p, lockSep)
			if f[0] == x && !slices.Contains(r, f[1]) {
				r = append(r, f[1])
			}
		}
	}
	return r
}

func (st *lockState) lentConflict(v, loop string) bool {
	if !st.isLent(v) {
		return false
	}
	if loop == "" || st.round[v+lockSep+loop] {
		return true
	}
	for e := range st.elements {
		if strings.HasPrefix(e, v+lockSep) && e != v+lockSep+loop {
			return true
		}
	}
	return false
}

func (st *lockState) unsharedBase(field string) bool {
	for k := range st.must {
		if base, ok := strings.CutPrefix(k, unsharedMark); ok &&
			strings.HasPrefix(field, base+"::") && st.isUnshared(base) {
			return true
		}
	}
	return false
}

// lockUnder reports whether k names x or something reached through it.
func lockUnder(k, x string) bool {
	return k == x || strings.HasPrefix(k, x+"::") || strings.HasPrefix(k, x+"[") || k == unsharedMark+x
}

// lockOfVar is lockUnder, or k has x as an index.
func lockOfVar(k, x string) bool { return lockUnder(k, x) || strings.Contains(k, "["+x+"]") }

// lockAliases returns the other names of the lock k, by the pairs of variables that are the same.
func lockAliases(k string, pairs set[string]) []string {
	var r []string
	if strings.Index(k, "::") > 0 && !strings.HasPrefix(k, unsharedMark) {
		for _, p := range sortedKeys(pairs) {
			f := strings.Split(p, lockSep)
			for _, xy := range [][2]string{{f[0], f[1]}, {f[1], f[0]}} {
				if strings.HasPrefix(k, xy[0]+"::") {
					r = append(r, xy[1]+k[len(xy[0]):])
				}
			}
		}
	}
	return append(r, lockPartners(pairs, k)...)
}

func lockSortedHeld(s set[lockHeld]) []lockHeld {
	return slices.SortedFunc(maps.Keys(s), func(x, y lockHeld) int {
		return cmp.Or(cmp.Compare(x.key, y.key), cmp.Compare(x.at, y.at))
	})
}

func lockSortedLent(s set[lockLent]) []lockLent {
	return slices.SortedFunc(maps.Keys(s), func(x, y lockLent) int {
		return cmp.Or(cmp.Compare(x.thread, y.thread), cmp.Compare(x.v, y.v))
	})
}

func lockSortedLoads(s set[lockLoad]) []lockLoad {
	return slices.SortedFunc(maps.Keys(s), func(x, y lockLoad) int {
		return cmp.Or(cmp.Compare(x.p, y.p), cmp.Compare(x.kind, y.kind), cmp.Compare(x.lock, y.lock),
			cmp.Compare(x.disp, y.disp), cmp.Compare(x.field, y.field))
	})
}

// lockRun is the lock check of one function.
type lockRun struct {
	fn          *function
	vouched     set[int]
	diags       []Finding
	said        set[string]
	quiet       int // > 0: nothing is reported
	acquiresSet set[string]
	releasesSet set[string]
	dispOf      map[string]string
	orderSet    set[string]
	frame       map[string]string // locals a thread was given
	lentAt      map[string]int
	classOf     map[string]string
	baseOf      map[string]string
	gotoIn      map[string]*lockState
	tryDepth    int
}

// analyzeLocks checks that locks are balanced, taken in order, and held where shared data is
// accessed. The lines in vouched have their findings silenced later.
func analyzeLocks(fn *function, lockOrder []ir.LockOrder, vouched set[int]) []Finding {
	r := &lockRun{
		fn: fn, vouched: vouched, said: set[string]{}, acquiresSet: set[string]{},
		releasesSet: set[string]{}, dispOf: map[string]string{}, orderSet: set[string]{},
		frame: map[string]string{}, lentAt: map[string]int{}, classOf: map[string]string{},
		baseOf: map[string]string{}, gotoIn: map[string]*lockState{},
	}
	for _, l := range fn.AcquiresLocks {
		r.acquiresSet[string(l.Key)] = true
		r.dispOf[string(l.Key)] = l.Disp
	}
	for _, l := range fn.ReleasesLocks {
		r.releasesSet[string(l.Key)] = true
		r.dispOf[string(l.Key)] = l.Disp
	}
	for _, l := range fn.RequiresLocks {
		r.dispOf[string(l.Key)] = l.Disp
	}
	for _, o := range lockOrder {
		r.orderSet[o.Before+lockSep+o.After] = true
	}
	entry := newLockState()
	for _, locks := range [][]ir.Named{fn.ReleasesLocks, fn.RequiresLocks} {
		for _, l := range locks {
			k := string(l.Key)
			entry.must[k] = true
			entry.may[lockHeld{k, "entry:" + k}] = true
		}
	}
	// What arrives at a label is settled first, without reporting.
	r.quiet++
	before := -1
	for range 24 {
		var b, c []*lockState
		r.walk(fn.body, entry.clone(), &b, &c)
		size := 0
		for _, g := range r.gotoIn {
			size += len(g.may) + len(g.maybeSame) + 1000 - len(g.must) - len(g.same)
		}
		if size == before {
			break
		}
		before = size
	}
	r.quiet--
	st := entry
	var b, c []*lockState
	r.walk(fn.body, st, &b, &c)
	if !st.dead {
		r.checkExit(fn.line, st)
	}
	return r.diags
}

func (r *lockRun) report(line int, code, msg string) {
	if r.quiet > 0 {
		return
	}
	id := strconv.Itoa(line) + lockSep + code + lockSep + msg
	if r.said[id] {
		return
	}
	r.said[id] = true
	r.diags = append(r.diags, Finding{Line: line, Code: code, Message: msg, Severity: Error})
}

func (r *lockRun) disp(k string) string {
	if d, ok := r.dispOf[k]; ok {
		return d
	}
	return k
}

func (r *lockRun) checkExit(line int, st *lockState) {
	fn := r.fn
	if fn.name != "main" {
		for _, l := range lockSortedLent(st.lent) {
			if d, ok := r.frame[l.v]; ok {
				r.report(line, "LENT_TO_THREAD",
					"this returns while a thread that was given '"+d+"' may still be running: "+
						"'"+d+"' is gone with the function. Join the thread before returning, or "+
						"give it an object from the heap.")
			}
		}
	}
	for _, u := range fn.UnsharedKeys {
		if d := u.Disp; !st.isUnshared(string(u.Key)) {
			r.report(line, "NOT_UNSHARED",
				"this function declares `@unshared("+d+")`, and its callers go on using '"+d+
					"' without a lock after it returns, but here '"+d+"' may have been handed to "+
					"another thread. Hand it out in a function that does not declare it, after this one.")
		}
	}
	told := set[string]{}
	for _, k := range sortedKeys(st.mayHold()) {
		names := append([]string{k}, lockAliases(k, st.same)...)
		if slices.ContainsFunc(names, func(n string) bool {
			return r.acquiresSet[n] || told[n] ||
				slices.ContainsFunc(fn.RequiresLocks, func(l ir.Named) bool { return string(l.Key) == n })
		}) {
			continue
		}
		told[k] = true
		d := r.disp(k)
		if r.releasesSet[k] {
			r.report(line, "LOCK_LEAKED",
				"'"+d+"' is declared `@releases("+d+")` (held by the caller at entry), "+
					"but it is still held at this exit — release it before returning.")
		} else {
			r.report(line, "LOCK_LEAKED",
				"'"+d+"' is acquired in this function but still held at this exit — a leaked "+
					"lock (deadlock on the next acquire). Release it on every path, or declare "+
					"`@acquires("+d+")` if the caller takes it held.")
		}
	}
	for _, l := range fn.AcquiresLocks {
		if d := l.Disp; !st.must[string(l.Key)] {
			r.report(line, "LOCK_NOT_ACQUIRED",
				"'"+d+"' is declared `@acquires("+d+")` but it is not provably held on "+
					"this exit path — acquire it on every path, or drop the `@acquires`.")
		}
	}
}

// rebind gives the variable v the value of source, or an unknown one where source is empty.
func (r *lockRun) rebind(st *lockState, v, source string) {
	if v == source {
		return
	}
	if strings.HasPrefix(v, "*::") {
		step := v[1:]
		st.must = lockWhere(st.must, func(k string) bool { return !strings.Contains(k, step+"::") })
		st.same = lockWhere(st.same, func(k string) bool { return !strings.Contains(k, step) })
		return
	}
	if st.given[source] {
		st.given[v] = true
	} else {
		delete(st.given, v)
	}
	kept := st.loads
	st.loads = lockWhere(kept, func(l lockLoad) bool { return l.p != v })
	if source != "" {
		for l := range kept {
			if l.p == source {
				l.p = v
				st.loads[l] = true
			}
		}
	}
	renamed := func(k string) string {
		switch k {
		case source:
			return v
		case unsharedMark + source:
			return unsharedMark + v
		}
		return v + k[len(source):]
	}
	must := set[string]{}
	for _, k := range sortedKeys(st.must) {
		if !lockOfVar(k, v) {
			must[k] = true
		}
		if source != "" && lockUnder(k, source) {
			must[renamed(k)] = true
			r.dispOf[renamed(k)] = r.disp(k)
		}
	}
	st.must = must
	may := set[lockHeld]{}
	for _, h := range lockSortedHeld(st.may) {
		if !lockOfVar(h.key, v) {
			may[h] = true
		} else {
			others := lockAliases(h.key, st.maybeSame)
			for _, o := range others {
				may[lockHeld{o, h.at}] = true
			}
			if len(others) == 0 { // still held, and no name leads to it any more
				lost := "\x02" + h.key
				r.dispOf[lost] = r.disp(h.key)
				may[lockHeld{lost, h.at}] = true
			}
		}
		if source != "" && lockUnder(h.key, source) {
			may[lockHeld{renamed(h.key), h.at}] = true
		}
	}
	st.may = may
	without := func(pairs set[string]) set[string] {
		return lockWhere(pairs, func(p string) bool {
			f := strings.Split(p, lockSep)
			return !lockOfVar(f[0], v) && !lockOfVar(f[1], v)
		})
	}
	thread := func(t string) string {
		if t != "" && lockOfVar(t, v) {
			return ""
		}
		return t
	}
	lent := set[lockLent]{}
	_, inFrame := r.frame[v]
	for l := range st.lent {
		if l.v != v || inFrame {
			lent[lockLent{thread(l.thread), l.v}] = true
		}
		if source != "" && l.v == source {
			lent[lockLent{thread(l.thread), v}] = true
		}
	}
	st.lent = lent
	st.same = without(st.same)
	st.maybeSame = without(st.maybeSame)
	st.less = without(st.less)
	if source != "" {
		for _, x := range lockPartners(st.same, source) {
			st.same[v+lockSep+x] = true
		}
		for _, x := range lockPartners(st.maybeSame, source) {
			st.maybeSame[v+lockSep+x] = true
		}
		st.same[v+lockSep+source] = true
		st.maybeSame[v+lockSep+source] = true
	}
}

func (r *lockRun) acquire(st *lockState, s *stmt) {
	if _, ok := r.dispOf[s.aKey]; !ok {
		r.dispOf[s.aKey] = s.a
	}
	heldSet := st.mayHold()
	if heldSet[s.aKey] || slices.ContainsFunc(lockAliases(s.aKey, st.same),
		func(k string) bool { return heldSet[k] }) {
		r.report(s.line, "DOUBLE_LOCK",
			"'"+s.a+"' is already held on a path reaching here — re-acquiring it "+
				"self-deadlocks a non-recursive mutex. Acquire it once, or mark this "+
				"`@unsafe` if it is a recursive lock.")
	}
	held := sortedKeys(heldSet)
	for _, hk := range held {
		if d := r.disp(hk); r.orderSet[s.a+lockSep+d] {
			r.report(s.line, "LOCK_ORDER_VIOLATION",
				"'"+s.a+"' is declared `@lock_order("+s.a+" < "+d+
					")` to be acquired BEFORE '"+d+"', but '"+d+
					"' is already held here — the reverse order, an AB-BA deadlock. Acquire "+
					"them in the declared order on every path.")
		}
	}
	if s.b != "" {
		r.classOf[s.aKey] = s.b
		r.baseOf[s.aKey] = s.bKey
		for _, hk := range held {
			if hk == s.aKey || r.classOf[hk] != s.b {
				continue
			}
			hb := r.baseOf[hk]
			if hb == "" || s.bKey == "" || !st.less[hb+lockSep+s.bKey] {
				r.report(s.line, "SAME_CLASS_NO_ORDER",
					"'"+s.a+"' and the already-held '"+r.disp(hk)+
						"' are two instances of lock class `"+s.b+"` — acquiring both without a "+
						"canonical order risks an AB-BA deadlock (another thread may take them in the "+
						"opposite order). Acquire them lower-address-first under an `if ("+
						"<lower> < <higher>)` guard (or `@unsafe` if a fixed order is otherwise "+
						"guaranteed).")
			}
		}
	}
	for _, k := range lockAliases(s.aKey, st.same) {
		st.must[k] = true
		if _, ok := r.dispOf[k]; !ok {
			r.dispOf[k] = s.a
		}
	}
	st.must[s.aKey] = true
	st.may[lockHeld{s.aKey, strconv.Itoa(s.line) + ":" + s.aKey}] = true
}

func (r *lockRun) release(st *lockState, s *stmt) {
	if !st.must[s.aKey] {
		r.report(s.line, "UNLOCK_WITHOUT_LOCK",
			"'"+s.a+"' is released here but it is not provably held on every path "+
				"reaching this point — undefined behaviour on an unlocked mutex (or a "+
				"double-unlock). Hold it unconditionally before releasing, or declare "+
				"`@releases("+s.a+")` if the caller holds it at entry.")
	}
	possible := lockAliases(s.aKey, st.maybeSame)
	for _, k := range possible {
		delete(st.must, k)
	}
	taken := set[string]{}
	for h := range st.may {
		if h.key == s.aKey {
			taken[h.at] = true
		}
	}
	certain := lockAliases(s.aKey, st.same)
	st.may = lockWhere(st.may, func(h lockHeld) bool {
		return !(h.key == s.aKey || slices.Contains(certain, h.key) ||
			taken[h.at] && slices.Contains(possible, h.key))
	})
	delete(st.must, s.aKey)
}

func (r *lockRun) step(st *lockState, s *stmt) {
	unshared := st.isUnshared(s.cKey)
	switch s.ik {
	case ikLockAcquire:
		r.acquire(st, s)
	case ikLockRelease:
		r.release(st, s)
	case ikLockRebind:
		r.rebind(st, s.aKey, s.bKey)
	case ikUnsharedStart:
		st.must[unsharedMark+s.aKey] = true
	case ikUnsharedEnd:
		if s.off&2 != 0 {
			for _, p := range sortedKeys(st.holds) {
				f := strings.Split(p, lockSep)
				if f[0] != s.aKey || f[1] == s.bKey {
					continue
				}
				if st.isUnshared(s.bKey) {
					st.holds[s.bKey+lockSep+f[1]] = true
				} else {
					for _, x := range st.reachable(f[1]) {
						delete(st.must, unsharedMark+x)
						st.given[x] = true
					}
				}
			}
			return
		}
		if st.isUnshared(s.bKey) {
			st.holds[s.bKey+lockSep+s.aKey] = true
			return
		}
		for _, x := range st.reachable(s.aKey) {
			delete(st.must, unsharedMark+x)
			if s.off == 0 {
				st.given[x] = true
			}
		}
	case ikThreadStart:
		if s.bKey != "" {
			for _, l := range lockSortedLent(st.lent) {
				if l.thread == s.bKey && s.off3 == 1 &&
					!(strings.HasSuffix(l.thread, "\x04]") && r.lentAt[l.thread+lockSep+l.v] == s.line) {
					delete(st.lent, l)
					st.lent[lockLent{"", l.v}] = true
				}
			}
		}
		for _, x := range st.reachable(s.aKey) {
			if s.off2 == 1 && x == s.aKey && st.isLent(x) {
				r.report(s.line, "LENT_TO_THREAD",
					"'"+s.a+"' is given to a thread here while another one may still have it, and "+
						"nothing protects it: the two threads race. Give each its own, join the first one "+
						"before starting the second, or put it in a struct with a lock.")
			}
			st.lent[lockLent{s.bKey, x}] = true
			r.lentAt[s.bKey+lockSep+x] = s.line
			loop := ""
			if x == s.aKey {
				loop = s.cKey
			}
			st.elements[x+lockSep+loop] = true
			st.round[x+lockSep+loop] = true
		}
		if s.off == 1 {
			r.frame[s.aKey] = s.a
		}
	case ikThreadJoin:
		st.lent = lockWhere(st.lent, func(l lockLent) bool { return l.thread != s.bKey })
		st.elements = lockWhere(st.elements, func(e string) bool {
			return st.isLent(strings.Split(e, lockSep)[0])
		})
	case ikLentRound:
		st.round = lockWhere(st.round, func(x string) bool { return !strings.HasSuffix(x, lockSep+s.bKey) })
	case ikPtrTaken:
		st.loads = lockWhere(st.loads, func(l lockLoad) bool { return l.field != s.cKey })
	case ikPtrLoad:
		if s.off2 == 0 {
			st.loads = lockWhere(st.loads, func(l lockLoad) bool { return l.p != s.aKey })
		}
		if s.off == 0 && st.unsharedBase(s.cKey) {
			return
		}
		if s.off == 3 {
			for _, l := range lockSortedLoads(st.loads) {
				if l.p == s.bKey {
					l.p = s.aKey
					st.loads[l] = true
				}
			}
			st.maybeSame[s.aKey+lockSep+s.bKey] = true
			return
		}
		pointers := []string{s.aKey}
		if s.off2 == 1 {
			pointers = append(pointers, lockPartners(st.maybeSame, s.aKey)...)
		}
		for _, p := range pointers {
			st.loads[lockLoad{p, s.off, s.bKey, s.b, s.cKey}] = true
		}
	case ikPtrUse:
		r.pointerUse(st, s)
	case ikLentUse:
		if st.lentConflict(s.aKey, s.bKey) {
			r.report(s.line, "LENT_TO_THREAD",
				"'"+s.a+"' is used here while a thread that was given its address may still be "+
					"running: the two race. Join the thread first, or give it a copy of its own.")
		}
	case ikLockUnknown:
		r.report(s.line, "LOCK_NOT_FOLLOWED",
			"'"+s.b+"' is called on a lock koichiro cannot identify here: whether it is released, "+
				"taken twice, or the one that protects an access cannot be checked. Take a pointer to the "+
				"lock or to its object first (`S *s = ...;`) and use it for the lock, the access and the "+
				"unlock.")
	case ikLockCall:
		settled := func(k string) bool { return !strings.Contains(k, "::~") }
		st.must = lockWhere(st.must, settled)
		st.same = lockWhere(st.same, settled)
	case ikUnsharedCall:
		if unshared {
			return
		}
		r.report(s.line, "NOT_UNSHARED",
			"'"+s.a+"' declares `@unshared`: it uses the object without a lock, so no other "+
				"thread may reach it during the call. Nothing shows that for '"+s.b+"' here: it was "+
				"not made in this function, or it was stored or given to a thread that has not been "+
				"joined. Call it before the object is handed out or after the threads are joined, or "+
				"declare `@unshared(<parameter>)` on this function, so that its callers are checked.")
	case ikConfinedUse:
		if unshared || !st.given[s.cKey] && !st.lentConflict(s.cKey, s.bKey) {
			return
		}
		r.report(s.line, "CONFINED_SHARED",
			"'"+s.a+"' is used here after the object was given to a thread that may still be "+
				"running, or stored where another one can find it. `"+s.b+"` is declared `@confined`: one thread at a time uses an object of it. "+
				"Finish with the object before handing it over, or join the thread first.")
	case ikConfinedShared:
		if s.b == "" {
			r.report(s.line, "CONFINED_SHARED",
				"'"+s.a+"' is declared `@confined`, but "+s.cKey+": more than one thread can "+
					"use it. Declare which lock protects it (`@guarded_by`), or make it an atomic.")
			return
		}
		if s.cKey != "" && st.must[unsharedMark+s.cKey] {
			return
		}
		r.report(s.line, "CONFINED_SHARED",
			"'"+s.a+"' is passed to a new thread, but `"+s.b+"` is declared `@confined` and "+
				"this function did not make the object: whoever it belongs to can go on using it. Give "+
				"the thread an object made here, or declare how the fields are protected.")
	case ikGuardedAccess:
		if unshared || s.bKey != "" && st.must[s.bKey] {
			return
		}
		if strings.HasPrefix(s.bKey, "=") {
			for k := range st.must {
				if !strings.HasPrefix(k, unsharedMark) && r.disp(k) == s.b {
					return
				}
			}
		}
		if s.bKey == "" {
			r.report(s.line, "UNGUARDED_ACCESS",
				"'"+s.a+"' is declared `@guarded_by("+s.b+")`, but koichiro cannot tell which "+
					"lock protects this access: the object is not reached through a plain variable here, "+
					"or the access runs at another time than the code around it. Take a pointer to the "+
					"object first, lock through that pointer and access the field through it, or mark "+
					"the access @unsafe.")
		} else {
			r.report(s.line, "UNGUARDED_ACCESS",
				"'"+s.a+"' is declared `@guarded_by("+s.b+")`, but it is read/"+
					"written here without '"+s.b+"' provably held on this path — a data "+
					"race. Acquire '"+s.b+"' before the access (and release it after), or "+
					"mark the access @unsafe.")
		}
	case ikGuardedEscape:
		if unshared {
			return
		}
		r.report(s.line, "GUARDED_ESCAPE",
			"the address of guarded field '"+s.a+"' is taken here — a pointer to it "+
				"escapes the lock's protection, so koichiro cannot verify accesses through it are "+
				"guarded (an alias can race after the lock is released). Keep the access inline "+
				"(`"+s.a+"`) under the lock, or restructure so the address does not escape.")
	case ikSharedUndeclared:
		if !unshared {
			r.undeclaredShared(s)
		}
	case ikSetOnceAccess:
		if s.off == 0 || unshared {
			return
		}
		r.report(s.line, "SET_ONCE_WRITTEN",
			"'"+s.a+"' is declared `@set_once`, but it is written here (or a pointer that can "+
				"write it is handed out) where the object may already be shared — a data race with "+
				"every reader that relies on the declaration. Write it only in a function that declares "+
				"`@unshared(<variable>)`, or declare the field `@guarded_by(<lock>)` instead.")
	case ikRequiredLockCall:
		held := false
		if s.bKey != "" {
			held = st.must[s.bKey]
		} else {
			for k := range st.must {
				if r.disp(k) == s.b {
					held = true
				}
			}
		}
		if !held {
			r.report(s.line, "REQUIRED_LOCK_NOT_HELD",
				"'"+s.a+"' is declared `@requires_lock("+s.b+")`, but '"+s.b+
					"' is not provably held on every path to this call — the callee accesses "+
					"state the caller must have locked (a data race). Acquire '"+s.b+
					"' before calling, or mark the call `@unsafe`.")
		}
	case ikIndirectCall:
		if s.aKey != "T" {
			if len(st.may) > 0 {
				r.report(s.line, "UNDECLARED_INDIRECT_CALL",
					"the call through '"+s.a+"' has no declared `@calls(...)` targets, so its "+
						"lock behaviour is unknown — calling it while holding a lock can deadlock "+
						"(the callee may take a lock in a conflicting order). Declare the callable "+
						"targets with `@calls(...)`; do not silence this with @unsafe.")
			}
			return
		}
		for _, la := range strings.Split(s.b, ";") {
			if la == "" {
				continue
			}
			for _, hk := range sortedKeys(st.mayHold()) {
				if d := r.disp(hk); r.orderSet[la+lockSep+d] {
					r.report(s.line, "LOCK_ORDER_VIOLATION",
						"the call through '"+s.a+"' may acquire '"+la+
							"', declared `@lock_order("+la+" < "+d+
							")` to precede the already-held '"+d+
							"' — an AB-BA deadlock via the callback. Reorder so the callback's lock "+
							"is taken first, or split the call out from the held region.")
				}
			}
		}
	case ikFnAssign:
		code, msg := fnTargetFinding(s, "`@calls(...)`")
		r.report(s.line, code, msg)
	}
}

func (r *lockRun) pointerUse(st *lockState, s *stmt) {
	for _, l := range lockSortedLoads(st.loads) {
		if l.p != s.aKey {
			continue
		}
		switch l.kind {
		case 0:
			if s.off != 2 && l.lock != "" && st.must[l.lock] {
				continue
			}
			if s.off == 2 {
				r.report(s.line, "GUARDED_ESCAPE",
					"'"+s.a+"' points into data that '"+l.disp+"' protects, and here it goes "+
						"where it can be used after the lock is released. Copy what is needed while the "+
						"lock is held, or take the data out of the field first.")
			} else {
				r.report(s.line, "UNGUARDED_ACCESS",
					"'"+s.a+"' points into data that '"+l.disp+"' protects, and is used here "+
						"without '"+l.disp+"' provably held on this path — a data race. Use it while "+
						"the lock is held, copy the data, or take it out of the field first.")
			}
		case 1:
			if s.off == 1 {
				r.report(s.line, "SET_ONCE_WRITTEN",
					"'"+s.a+"' leads to the data of '"+l.disp+"', declared `@set_once`, and it "+
						"is written here where other threads may read it without a lock. Declare the field "+
						"`@guarded_by(<lock>)` instead, or write the data before the object is shared.")
			}
		default:
			r.report(s.line, "UNDECLARED_SHARED_DATA",
				"'"+s.a+"' is used here, and koichiro cannot tell what it points to: it was made "+
					"from a number. Nothing shows whether another thread uses the same memory.")
		}
	}
}

func (r *lockRun) undeclaredShared(s *stmt) {
	if s.b != "" {
		r.report(s.line, "UNDECLARED_SHARED_FIELD",
			"'"+s.a+"' is accessed here, and its struct also holds the lock '"+s.b+
				"', but nothing declares whether that lock protects it — koichiro cannot tell a data "+
				"race from an intended access. Declare it on the field: `@guarded_by("+s.b+
				")` if it is only touched with the lock held, or `@set_once` if it is written before "+
				"the object is shared and only read afterwards. A function that runs before the "+
				"object is shared, or after it no longer is, declares `@unshared(<parameter>)`.")
		return
	}
	id := "asked" + lockSep + s.bKey // one question for each type
	if r.quiet > 0 || r.said[id] {
		return
	}
	if !r.vouched[s.line] {
		r.said[id] = true
	}
	what := "'" + s.a + "' is accessed here, and nothing declares whether objects of `" + s.bKey +
		"` are shared between threads, or which lock protects them. "
	place := "field"
	confined := "an object at a time, `@confined` on the struct."
	if s.off == 1 {
		what = "'" + s.a + "' is a variable every thread can reach, and nothing declares how it is " +
			"protected. "
		place = "variable"
		confined = "it, `@confined` on the variable."
	}
	r.report(s.line, "UNDECLARED_SHARED_DATA", what+
		"If a lock does, put the code that uses it under the lock between "+
		"`@lock_start(<lock>)` and `@lock_end`, or declare `@guarded_by(<lock>)` on the "+
		place+"; if it is written once before it is "+
		"shared, `@set_once`; if only one thread uses "+confined)
}

// lockToggles collects the locks taken and released anywhere in stmts, and whether a name of one
// may change.
func lockToggles(stmts []*stmt, acq, rel set[string], rebinds *bool) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			switch s.ik {
			case ikLockAcquire:
				acq[s.aKey] = true
			case ikLockRelease:
				rel[s.aKey] = true
			case ikLockRebind, ikUnsharedEnd:
				*rebinds = true
			}
		case stIf:
			if s.condLockKey != "" {
				acq[s.condLockKey] = true
			}
			lockToggles(s.thenBody, acq, rel, rebinds)
			lockToggles(s.elseBody, acq, rel, rebinds)
		case stLoop:
			lockToggles(s.loopBody, acq, rel, rebinds)
		case stSwitch:
			for _, c := range s.cases {
				lockToggles(c, acq, rel, rebinds)
			}
		case stTry:
			lockToggles(s.tryBody, acq, rel, rebinds)
			for _, h := range s.handlers {
				lockToggles(h, acq, rel, rebinds)
			}
		}
	}
}

// walk runs stmts on st, which it changes. The states of the jumps out of a loop or switch are
// added to breaks and conts.
func (r *lockRun) walk(stmts []*stmt, st *lockState, breaks, conts *[]*lockState) {
	for _, s := range stmts {
		if st.dead && s.kind != stLabel {
			continue
		}
		switch s.kind {
		case stInstr:
			switch s.ik {
			case ikReturn:
				r.checkExit(s.line, st)
				st.dead = true
			case ikThrow:
				if r.tryDepth == 0 {
					r.checkExit(s.line, st)
				}
				st.dead = true
			case ikBreak:
				*breaks = append(*breaks, st.clone())
				st.dead = true
			case ikContinue:
				*conts = append(*conts, st.clone())
				st.dead = true
			case ikGoto:
				if at, ok := r.gotoIn[s.a]; ok {
					at.join(st)
				} else {
					r.gotoIn[s.a] = st.clone()
				}
				st.dead = true
			case ikUnsupportedGoto:
				st.dead = true
			default:
				r.step(st, s)
			}
		case stIf:
			other := st.clone()
			if s.condLockKey != "" {
				if _, ok := r.dispOf[s.condLockKey]; !ok {
					r.dispOf[s.condLockKey] = s.condLockDisp
				}
				taken := other
				if s.condLockOnThen {
					taken = st
				}
				taken.must[s.condLockKey] = true
				taken.may[lockHeld{s.condLockKey, strconv.Itoa(s.line) + ":try"}] = true
			}
			if s.condPtrOp != "" && s.condPtrL != "" && s.condPtrR != "" {
				lr := s.condPtrL + lockSep + s.condPtrR
				rl := s.condPtrR + lockSep + s.condPtrL
				if s.condPtrOp == "<" || s.condPtrOp == "<=" {
					st.less[lr] = true
					other.less[rl] = true
				} else {
					st.less[rl] = true
					other.less[lr] = true
				}
			}
			r.walk(s.thenBody, st, breaks, conts)
			r.walk(s.elseBody, other, breaks, conts)
			st.join(other)
		case stLoop:
			r.loop(s, st)
		case stSwitch:
			acc := st.clone()
			if s.hasDefault {
				acc = newLockState()
				acc.dead = true
			}
			var outs []*lockState
			for _, c := range s.cases {
				cv := st.clone()
				r.walk(c, cv, &outs, conts)
				acc.join(cv)
			}
			for _, o := range outs {
				acc.join(o)
			}
			*st = *acc
		case stTry:
			entry := st.clone()
			acq, rel := set[string]{}, set[string]{}
			rebinds := false
			lockToggles(s.tryBody, acq, rel, &rebinds)
			for k := range acq {
				entry.may[lockHeld{k, strconv.Itoa(s.line) + ":body:" + k}] = true
			}
			if rebinds || len(rel) > 0 {
				entry.must = set[string]{}
			}
			r.tryDepth++
			r.walk(s.tryBody, st, breaks, conts)
			r.tryDepth--
			for _, h := range s.handlers {
				hv := entry.clone()
				r.walk(h, hv, breaks, conts)
				st.join(hv)
			}
		case stLabel:
			if at, ok := r.gotoIn[s.labelName]; ok {
				st.join(at)
			}
		}
	}
}

func (r *lockRun) loop(s *stmt, st *lockState) {
	entry := st.clone()
	endless := s.doWhile && !s.contExits && !s.noBackEdge
	h := s.headerAt
	if h < 0 || h > len(s.loopBody) {
		h = len(s.loopBody)
	}
	iteration := func(top *lockState, outs *[]*lockState) *lockState {
		result := top.clone()
		var cs, late []*lockState
		r.walk(s.loopBody[:h], result, outs, &cs)
		for _, c := range cs {
			result.join(c)
		}
		r.walk(s.loopBody[h:], result, outs, &late)
		for _, c := range late {
			result.join(c)
		}
		return result
	}
	top := entry
	if !s.noBackEdge {
		r.quiet++
		settled := false
		for range 24 {
			var b []*lockState
			next := entry.clone()
			next.join(iteration(top, &b))
			next.join(top)
			if next.equal(top) {
				settled = true
				break
			}
			top = next
		}
		if !settled {
			top = top.clone()
			clear(top.must)
		}
		r.quiet--
	}
	var outs []*lockState
	after := iteration(top, &outs)
	if endless {
		after = newLockState()
		after.dead = true
	} else if !s.doWhile {
		after.join(top)
	}
	for _, o := range outs {
		after.join(o)
	}
	*st = *after
}
