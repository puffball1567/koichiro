package safety

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// extent is what is known about the position of a pointer in the storage it points to.
type extent struct {
	size, offset, alignment int64
	known                   bool
	invalid                 bool // it has left the storage
	atStart                 bool // it is the pointer that an allocation returned
}

func (e extent) shifted(delta int64) extent {
	if delta != 0 {
		e.atStart = false
	}
	if e.invalid || !e.known {
		return e
	}
	if delta < -e.offset || delta > e.size-e.offset {
		e.invalid = true
	} else {
		e.offset += delta
	}
	return e
}

// established says whether the position is known and within the storage.
func (e extent) established() bool { return e.known && !e.invalid }

// aligned returns the status of the requirement that the pointer is aligned.
func (e extent) aligned(required int64) string {
	if e.invalid {
		return "violation"
	}
	if e.known && e.alignment > 0 {
		common, rest := e.alignment, required
		for rest != 0 {
			common, rest = rest, common%rest
		}
		if e.offset%common != 0 {
			return "violation"
		}
		if e.alignment%required == 0 {
			return "verified"
		}
	}
	return "unverified"
}

// span is the bytes from lo up to hi.
type span struct{ lo, hi int64 }

// spans are in order and apart from each other. The operations return new ones.
type spans []span

func (s spans) plus(x span) spans {
	if x.hi <= x.lo {
		return s
	}
	var kept spans
	for _, t := range s {
		if t.hi < x.lo || t.lo > x.hi {
			kept = append(kept, t)
		} else {
			x = span{min(t.lo, x.lo), max(t.hi, x.hi)}
		}
	}
	kept = append(kept, x)
	slices.SortFunc(kept, func(a, b span) int { return cmp.Compare(a.lo, b.lo) })
	return kept
}

func (s spans) minus(x span) spans {
	var kept spans
	for _, t := range s {
		if t.hi <= x.lo || t.lo >= x.hi {
			kept = append(kept, t)
			continue
		}
		if t.lo < x.lo {
			kept = append(kept, span{t.lo, x.lo})
		}
		if t.hi > x.hi {
			kept = append(kept, span{x.hi, t.hi})
		}
	}
	return kept
}

func (s spans) covers(x span) bool {
	return x.hi <= x.lo || slices.ContainsFunc(s, func(t span) bool { return t.lo <= x.lo && t.hi >= x.hi })
}

func (s spans) touches(x span) bool {
	return slices.ContainsFunc(s, func(t span) bool { return t.lo < x.hi && x.lo < t.hi })
}

func (s spans) report() []any {
	var result []any
	for _, t := range s {
		result = append(result, []any{t.lo, t.hi})
	}
	return result
}

// markedBytes says which bytes of a storage carry a mark.
type markedBytes struct {
	definite, possible spans
	possibleAll        bool
}

// loan is a borrow of a buffer that lasts beyond the call that started it.
type loan struct {
	origin, resource, mode, protocol string
	at                               witness
	bytes                            span
	bytesKnown                       bool
	marksOnRelease                   []string
}

func (l loan) report() object {
	return obj("bufferOrigin", l.origin, "resourceOrigin", l.resource, "mode", l.mode,
		"protocol", l.protocol, "acquiredAt", obj("file", l.at.file, "line", l.at.line),
		"acquisitionCallChain", l.at.chain)
}

// pointed is a pointer that a call or a return yields. Kind is "origin", "null", "unknown" or, if
// there is none, "".
type pointed struct {
	origin, kind string
	extent       extent
}

// path is one way through a function and what holds at its end. An origin names a storage; storage
// that is not known has the origin "".
type path struct {
	env          map[string]string // the storage of "&" + variable, and of what a pointer points to
	null         set               // pointer variables
	extents      map[string]extent // by the names in env
	permissions  map[string]string // from here on by origin
	values       map[string]string // "zero" or "nonzero"
	dead         set
	allocators   map[string]string      // the function that allocated it
	allocated    map[string]int64       // bytes; negative: not known
	states       map[string]string      // by pair(protocol, origin)
	loans        map[string]loan        // by pair(protocol, origin of the resource)
	marks        map[string]markedBytes // by pair(origin, mark)
	outer        set                    // origins that callers can reach
	untracked    bool                   // storage may be live that no origin stands for
	unfenced     set                    // barriers missing since the last write; "?" + kind: perhaps
	last         pointed                // of the last call
	lastResult   string                 // of the last call: "zero", "nonzero" or "unknown"
	returned     pointed
	returnedLine int
	returnValue  string
	flow         string // "return", "break" or "continue" if it goes on elsewhere
}

func pair(a, b string) string { return a + "\x00" + b }

func newPath() *path {
	return &path{env: make(map[string]string), null: make(set), extents: make(map[string]extent),
		permissions: make(map[string]string), values: make(map[string]string), dead: make(set),
		allocators: make(map[string]string), allocated: make(map[string]int64),
		states: make(map[string]string), loans: make(map[string]loan),
		marks: make(map[string]markedBytes), outer: make(set), unfenced: make(set)}
}

func (p *path) clone() *path {
	q := *p
	q.env, q.null, q.extents = maps.Clone(p.env), maps.Clone(p.null), maps.Clone(p.extents)
	q.permissions, q.values = maps.Clone(p.permissions), maps.Clone(p.values)
	q.dead, q.outer, q.unfenced = maps.Clone(p.dead), maps.Clone(p.outer), maps.Clone(p.unfenced)
	q.allocators, q.allocated = maps.Clone(p.allocators), maps.Clone(p.allocated)
	q.states, q.loans, q.marks = maps.Clone(p.states), maps.Clone(p.loans), maps.Clone(p.marks)
	return &q
}

// signature is the same for paths that a loop need not follow twice.
func (p *path) signature() string {
	var parts []string
	add := func(what string, values ...any) {
		for _, v := range values {
			what += " " + strconv.Quote(fmt.Sprint(v))
		}
		parts = append(parts, what)
	}
	for k, v := range p.extents {
		add("extent", k, v)
	}
	for k, v := range p.permissions {
		add("permission", k, v)
	}
	for k, v := range p.states {
		add("state", k, v)
	}
	for k, v := range p.env {
		add("binding", k, v)
	}
	for k, l := range p.loans {
		add("loan", k, l.origin, l.resource, l.mode)
	}
	for k, v := range p.allocators {
		add("allocator", k, v)
	}
	for k, v := range p.allocated {
		add("allocated", k, v)
	}
	for k, m := range p.marks {
		add("mark", k, m)
	}
	for k, v := range p.values {
		add("value", k, v)
	}
	for what, s := range map[string]set{"dead": p.dead, "unfenced": p.unfenced, "null": p.null,
		"outer": p.outer} {
		for k := range s {
			add(what, k)
		}
	}
	add("rest", p.untracked, p.lastResult, p.returnValue, p.returned, p.returnedLine, p.last, p.flow)
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

func (p *path) resolve(arg ir.Pointer) string {
	switch arg := arg.(type) {
	case ir.PointerAddress:
		return p.env["&"+arg.Symbol]
	case ir.PointerVariable:
		return p.env[arg.Symbol]
	case ir.PointerLast:
		return p.last.origin
	}
	return ""
}

func (p *path) extentOf(arg ir.Pointer) extent {
	var e extent
	var offsets []*int64
	switch arg := arg.(type) {
	case ir.PointerAddress:
		e, offsets = p.extents["&"+arg.Symbol], arg.Offsets
	case ir.PointerVariable:
		e, offsets = p.extents[arg.Symbol], arg.Offsets
	case ir.PointerLast:
		e, offsets = p.last.extent, arg.Offsets
	}
	for _, step := range offsets {
		if e.invalid {
			break
		}
		if step == nil {
			e.known, e.atStart = false, false
		} else {
			e = e.shifted(*step)
		}
	}
	return e
}

func (p *path) isNull(arg ir.Pointer) bool {
	switch arg := arg.(type) {
	case ir.PointerNull:
		return true
	case ir.PointerVariable:
		return p.null[arg.Symbol]
	case ir.PointerLast:
		return p.last.kind == "null"
	}
	return false
}

func (p *path) pointedBy(arg ir.Pointer) pointed {
	result := pointed{p.resolve(arg), "unknown", p.extentOf(arg)}
	if p.isNull(arg) {
		result.kind = "null"
	} else if result.origin != "" {
		result.kind = "origin"
	}
	return result
}

func negated(value string) string {
	switch value {
	case "zero":
		return "nonzero"
	case "nonzero":
		return "zero"
	}
	return "unknown"
}

// valueOf returns "zero", "nonzero" or "unknown".
func (p *path) valueOf(expr ir.Value) string {
	switch x := expr.(type) {
	case ir.ValueConstant:
		if x.Value == ir.Zero {
			return "zero"
		}
		return "nonzero"
	case ir.ValueVariable:
		if value, ok := p.values[p.env["&"+x.Symbol]]; ok {
			return value
		}
	case ir.ValuePointerTruth:
		to := p.pointedBy(x.Value)
		if to.kind == "null" {
			return "zero"
		}
		if to.origin != "" && !p.dead[to.origin] && to.extent.established() {
			return "nonzero"
		}
	case ir.ValueLastCall:
		if p.lastResult != "" {
			return p.lastResult
		}
	case ir.ValueChoice:
		condition := p.valueOf(x.Condition)
		yes, no := p.valueOf(x.Then), p.valueOf(x.Else)
		if condition == "nonzero" || condition != "zero" && yes == no {
			return yes
		}
		if condition == "zero" {
			return no
		}
	case ir.ValueNot:
		return negated(p.valueOf(x.Value))
	case ir.ValueAnd:
		left, right := p.valueOf(x.Left), p.valueOf(x.Right)
		if left == "zero" || right == "zero" {
			return "zero"
		}
		if left == "nonzero" && right == "nonzero" {
			return "nonzero"
		}
	case ir.ValueOr:
		left, right := p.valueOf(x.Left), p.valueOf(x.Right)
		if left == "nonzero" || right == "nonzero" {
			return "nonzero"
		}
		if left == "zero" && right == "zero" {
			return "zero"
		}
	case ir.ValueEqual:
		return equality(p.valueOf(x.Left), p.valueOf(x.Right))
	case ir.ValueNotEqual:
		return negated(equality(p.valueOf(x.Left), p.valueOf(x.Right)))
	}
	return "unknown"
}

// equality returns the value of left == right: two values that are not zero may be different.
func equality(left, right string) string {
	switch {
	case left == "zero" && right == "zero":
		return "nonzero"
	case left == "zero" && right == "nonzero", left == "nonzero" && right == "zero":
		return "zero"
	}
	return "unknown"
}

func (p *path) condition(written ir.Condition, value ir.Value) ir.Condition {
	switch p.valueOf(value) {
	case "zero":
		return ir.AlwaysFalse
	case "nonzero":
		return ir.AlwaysTrue
	}
	return written
}

func (p *path) setNull(symbol string, null bool) {
	if null {
		p.null.add(symbol)
	} else {
		delete(p.null, symbol)
	}
}

func (p *path) dropMarks(origin string) {
	maps.DeleteFunc(p.marks, func(key string, _ markedBytes) bool {
		return strings.HasPrefix(key, pair(origin, ""))
	})
}

func (p *path) setMark(origin, name string, x span, known bool) {
	m := p.marks[pair(origin, name)]
	if known {
		m.definite, m.possible = m.definite.plus(x), m.possible.plus(x)
	} else {
		m.possibleAll = true
	}
	p.marks[pair(origin, name)] = m
}

func (p *path) clearMark(origin, name string, x span, known bool) {
	m, ok := p.marks[pair(origin, name)]
	if !ok {
		return
	}
	if known {
		m.definite, m.possible = m.definite.minus(x), m.possible.minus(x)
	} else {
		m.definite = nil
	}
	p.marks[pair(origin, name)] = m
}

// referenced says whether anything still names origin.
func (p *path) referenced(origin string) bool {
	if p.outer[origin] || p.last.origin == origin || p.returned.origin == origin {
		return true
	}
	for _, to := range p.env {
		if to == origin {
			return true
		}
	}
	for _, l := range p.loans {
		if l.origin == origin || l.resource == origin {
			return true
		}
	}
	for key := range p.states {
		if strings.HasSuffix(key, pair("", origin)) {
			return true
		}
	}
	for key := range p.marks {
		if strings.HasPrefix(key, pair(origin, "")) {
			return true
		}
	}
	return false
}

// allocate returns the origin of new storage allocated at a site.
func (p *path) allocate(at string) string {
	origin := at
	for i := 2; p.referenced(origin); i++ {
		origin = at + "#" + strconv.Itoa(i)
	}
	if _, ok := p.allocators[origin]; ok && !p.dead[origin] {
		p.untracked = true
	}
	delete(p.dead, origin)
	delete(p.values, origin)
	p.dropMarks(origin)
	p.permissions[origin] = "writable"
	return origin
}

const (
	wholeStorage  = -2 // a length that is not limited
	unknownLength = -1
)

// marked returns the bytes from a pointer on that an operation with the given length concerns.
func (e extent) marked(length int64) (span, bool) {
	if !e.established() || length == unknownLength {
		return span{}, false
	}
	if length == wholeStorage || length > e.size-e.offset {
		return span{e.offset, e.size}, true
	}
	return span{e.offset, e.offset + max(0, length)}, true
}
