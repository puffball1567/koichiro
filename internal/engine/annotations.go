package engine

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
	annotations "github.com/puffball1567/koichiro/internal/strip"
)

const (
	spaces = " \t\v\r\n\f"
	// annotationWindow is how many lines below an annotation its function may start.
	annotationWindow = 6
	// fileMark is the line of an annotation about the whole file.
	fileMark = math.MinInt / 2
)

// directives are the annotations koichiro knows in C and C++. Those that can stand in the comments
// of a description are in understood: another one is refused, so that it does not look checked.
var (
	directives = setOf("@koichiro", "@verify", "@spatial", "@threadsafe", "@initcheck", "@typecheck",
		"@variant", "@counted_by", "@invariant", "@maintains", "@mem", "@move", "@goto_noreturn",
		"@goto_finally", "@goto_backward", "@copy", "@unsafe", "@escapes", "@realloc", "@raii",
		"@valid_after_move", "@arena", "@allocator", "@lock_order", "@drains", "@list", "@contract",
		"@contracts_for", "@unique", "@refcheck", "@invalidates", "@preserves", "@returns_into",
		"@distinct", "@refcounted", "@frees", "@moves", "@adopts", "@borrows", "@owns", "@arena_alloc",
		"@must_use", "@nothrow", "@longjmps", "@longjmps_to", "@nullable", "@nonnull", "@confined",
		"@lock_start", "@lock_end", "@set_once", "@unshared", "@guarded_by", "@requires_lock",
		"@acquires", "@releases", "@lock_class", "@calls", "@llm")
	understood = setOf("@koichiro", "@spatial", "@threadsafe", "@initcheck", "@typecheck", "@refcheck",
		"@mem", "@allocator", "@contract", "@frees", "@borrows", "@moves", "@adopts", "@owns",
		"@must_use", "@unsafe", "@escapes", "@realloc", "@move", "@llm")
	argumentEffects = map[string]string{"@frees": "frees", "@borrows": "borrows", "@moves": "moves",
		"@adopts": "adopts"}
	contractKeys = map[string]string{"frees": "@frees", "borrows": "@borrows", "moves": "@moves",
		"adopts": "@adopts", "owns": "@owns", "owns_out": "@owns", "must_use": "@must_use",
		"nothrow": "@nothrow", "longjmps": "@longjmps", "invalidates": "@invalidates",
		"preserves": "@preserves", "returns_into": "@returns_into"}
	markerAxes = map[string]axis{"@koichiro": axOwnership, "@spatial": axBounds, "@threadsafe": axLocks,
		"@initcheck": axInit, "@typecheck": axUnions, "@refcheck": axRefs}
)

func trim(s string) string { return strings.Trim(s, spaces) }

func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(spaces, r) })
}

type (
	contractSite struct {
		kw, param string
		line      int
	}
	namedContract struct{ fn, kw, param string }
	markerSite    struct {
		axis axis
		line int
	}
	memSite struct {
		line     int
		resource string
	}
)

// declared is what the comments of a file say, before it is bound to the functions.
type declared struct {
	prog         *program
	sites        []contractSite
	named        []namedContract
	markers      []markerSite
	mems         []memSite
	ownerRes     map[string]string
	deallocators set[string]
	moveLines    set[int]
}

func readComments(comments []ir.Comment, prog *program) (*declared, error) {
	d := &declared{prog: prog, ownerRes: map[string]string{}, deallocators: setOf("free"), moveLines: set[int]{}}
	for i, c := range comments {
		body := commentBody(c.Text)
		w := words(body)
		if len(w) == 0 {
			continue
		}
		kw, _, _ := strings.Cut(w[0], "(")
		if !directives[kw] {
			continue // an ordinary comment
		}
		for _, one := range annotations.Contracts(body) {
			w := words(one)
			kw, _, _ := strings.Cut(w[0], "(")
			if !understood[kw] {
				return nil, refuse("comments["+strconv.Itoa(i)+"]", "the annotation `"+kw+"` (line "+
					strconv.Itoa(c.Line)+") is not read in a description")
			}
			d.read(kw, w, one, c.Line)
		}
	}
	return d, nil
}

// commentBody is the text of a comment without its delimiters.
func commentBody(text string) string {
	s := trim(text)
	if strings.HasPrefix(s, "//") {
		s = s[2:]
	} else if strings.HasPrefix(s, "/*") {
		s = strings.TrimSuffix(s[2:], "*/")
	}
	return trim(s)
}

func (d *declared) read(kw string, w []string, body string, line int) {
	param := ""
	if open, end := strings.Index(body, "("), strings.Index(body, ")"); open >= 0 && end > open && annotations.Argument(kw, body) {
		param = trim(body[open+1 : end])
	}
	facts := &d.prog.FileFacts
	switch kw {
	case "@mem":
		d.mem(body, line)
	case "@allocator":
		d.allocator(body, line)
	case "@contract":
		d.contract(body, line)
	case "@unsafe":
		facts.Quarantined = append(facts.Quarantined, line)
	case "@escapes":
		facts.EscapesLines = append(facts.EscapesLines, line)
	case "@realloc":
		facts.ReallocLines = append(facts.ReallocLines, line)
	case "@move":
		d.moveLines[line] = true
	case "@llm":
		facts.Advisories = append(facts.Advisories, ir.Advisory{Line: line, Code: "LLM_REVIEW",
			Msg: "advisory (author note for AI review): " + trim(body[len(w[0]):])})
	default:
		if a, ok := markerAxes[kw]; ok {
			if len(w) >= 2 && w[1] == "file" {
				line = fileMark
			}
			d.markers = append(d.markers, markerSite{a, line})
			if a == axOwnership {
				d.prog.marker = true
			}
		} else {
			d.sites = append(d.sites, contractSite{kw, param, line})
		}
	}
}

// block splits `@kw Name { a: b, … }` into the name and the entries.
func block(text, kw string) (name string, entries []string, ok bool) {
	rest := text[strings.Index(text, kw)+len(kw):]
	open := strings.Index(rest, "{")
	if open < 0 {
		return "", nil, false
	}
	end := strings.Index(rest[open:], "}")
	head := words(rest[:open])
	if end < 0 || len(head) == 0 {
		return "", nil, false
	}
	return head[0], strings.Split(rest[open+1:open+end], ","), true
}

func (d *declared) mem(text string, line int) {
	name, entries, ok := block(text, "@mem")
	if !ok {
		return
	}
	r := ir.Resource{Name: name, Line: line}
	for _, e := range entries {
		kv := strings.Split(e, ":")
		if len(kv) != 2 {
			continue
		}
		v := trim(kv[1])
		switch trim(kv[0]) {
		case "size":
			r.Size = v
		case "free":
			r.Free = []string{v}
		case "owner":
			r.Owner = v
		case "link":
			r.Link = v
		}
	}
	d.prog.resources[name] = r
	d.mems = append(d.mems, memSite{line, name})
	if r.Owner != "" {
		d.ownerRes[r.Owner] = name
	}
}

func (d *declared) allocator(text string, line int) {
	name, entries, ok := block(text, "@allocator")
	if !ok {
		return
	}
	r := ir.Resource{Name: name, Line: line}
	for _, e := range entries {
		key, value, ok := strings.Cut(e, ":")
		if !ok {
			continue
		}
		vals := words(value)
		switch trim(key) {
		case "alloc":
			r.Alloc = append(r.Alloc, vals...)
		case "realloc":
			r.Realloc = append(r.Realloc, vals...)
		case "free", "free_returns_null":
			r.Free = append(r.Free, vals...)
			for _, v := range vals {
				d.deallocators[v] = true
			}
			if trim(key) == "free_returns_null" {
				r.NullingFree = append(r.NullingFree, vals...)
			}
		case "frees_fields":
			d.prog.DeepFrees = append(d.prog.DeepFrees, vals...)
		}
	}
	if len(r.Alloc) > 0 || len(r.Realloc) > 0 {
		d.prog.resources[name] = r
	}
}

func (d *declared) contract(text string, line int) {
	fn, entries, ok := block(text, "@contract")
	if !ok {
		return
	}
	for _, e := range entries {
		key, value, _ := strings.Cut(e, ":")
		key, value = trim(key), trim(value)
		if key == "" {
			continue
		}
		kw, known := contractKeys[key]
		switch {
		case !known:
			d.prog.Advisories = append(d.prog.Advisories, ir.Advisory{Line: line, Code: "UNKNOWN_CONTRACT_KEY",
				Msg: "`@contract " + fn + "` names '" + key + "', which is not a contract koichiro " +
					"knows. Keys: frees, borrows, moves, adopts, owns, owns_out, must_use, nothrow, longjmps, " +
					"invalidates, preserves, returns_into."})
		case value == "" || key == "longjmps":
			d.named = append(d.named, namedContract{fn, kw, value})
		default:
			for _, p := range words(value) {
				d.named = append(d.named, namedContract{fn, kw, p})
			}
		}
	}
}

// resourceFor is the resource declared for an allocation into a variable: the nearest one above
// that names it as its owner, else any that does, else the nearest one above.
func (d *declared) resourceFor(variable string, line int) string {
	tail := variable
	for _, sep := range []string{"->", "::", "."} {
		if at := strings.LastIndex(tail, sep); at >= 0 {
			tail = tail[at+len(sep):]
		}
	}
	nearest := func(ok func(ir.Resource) bool) string {
		best, bestLine := "", -1
		for _, m := range d.mems {
			if m.line <= line && m.line > bestLine && ok(d.prog.resources[m.resource]) {
				best, bestLine = m.resource, m.line
			}
		}
		return best
	}
	if r := nearest(func(r ir.Resource) bool { return r.Owner == variable || r.Owner == tail }); r != "" {
		return r
	}
	if r, ok := d.ownerRes[variable]; ok {
		return r
	}
	return nearest(func(ir.Resource) bool { return true })
}

// calleeContract is what is declared about a function, as a caller has to take it.
type calleeContract struct {
	effects             map[int]string // by position; "" where two files declare different things
	names               []string
	ownsReturn, mustUse bool
}

func (c *calleeContract) put(index int, effect string) {
	if c.effects == nil {
		c.effects = map[int]string{}
	}
	if have, ok := c.effects[index]; ok && have != effect {
		effect = ""
	}
	c.effects[index] = effect
}

// callContracts is what the files of a run declare about the functions they share.
type callContracts struct {
	functions map[string]*calleeContract
	produces  map[string]ir.Resource
	releases  set[string]
}

func newCallContracts() callContracts {
	return callContracts{map[string]*calleeContract{}, map[string]ir.Resource{}, set[string]{}}
}

func (c *callContracts) of(fn string) *calleeContract {
	if c.functions[fn] == nil {
		c.functions[fn] = &calleeContract{}
	}
	return c.functions[fn]
}

// gather adds what a file declares about functions other files can call.
func (c *callContracts) gather(p *program) {
	for _, d := range p.Contracts {
		if !d.External {
			continue
		}
		if effect, ok := argumentEffects[d.Effect]; ok {
			for _, at := range d.Positions {
				c.of(d.Fn).put(at, effect)
			}
		}
		if d.Effect == "@owns" && d.Param == "" {
			c.of(d.Fn).ownsReturn = true
		} else if d.Effect == "@must_use" {
			c.of(d.Fn).mustUse = true
		}
	}
	for _, name := range sortedKeys(p.resources) {
		r := p.resources[name]
		for _, f := range r.Alloc {
			c.produces[f] = r
		}
		for _, f := range r.Free {
			c.releases[f] = true
		}
	}
}

// subject is a function a comment can be about.
type subject struct {
	name     string
	line     int
	names    []string // its parameters; "" for one that cannot refer to a resource
	imported bool
}

// byLine returns the positions of the subjects in the order of their lines.
func byLine(subjects []subject) []int {
	order := make([]int, len(subjects))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return cmp.Compare(subjects[i].line, subjects[j].line) })
	return order
}

// nearestSubject returns the first subject at or below a line, or -1 where none is close.
func nearestSubject(subjects []subject, order []int, line int) int {
	at, _ := slices.BinarySearchFunc(order, line, func(i, line int) int { return cmp.Compare(subjects[i].line, line) })
	if at == len(order) || subjects[order[at]].line-line > annotationWindow {
		return -1
	}
	return order[at]
}

// bindContract enters a contract of s and returns the position of the parameter it names, or -1.
func (c *callContracts) bindContract(s subject, kw, param, where string) (int, error) {
	if param == "" {
		switch kw {
		case "@owns":
			c.of(s.name).ownsReturn = true
		case "@must_use":
			c.of(s.name).mustUse = true
		default:
			return -1, refuse(where, "`"+kw+"` of '"+s.name+"' does not name a parameter")
		}
		return -1, nil
	}
	effect, ok := argumentEffects[kw]
	if !ok {
		return -1, refuse(where, "`"+kw+"` of '"+s.name+"' names a parameter")
	}
	at := slices.Index(s.names, param)
	if number, ok := strings.CutPrefix(param, "$"); ok {
		n, err := strconv.Atoi(number)
		at = n - 1
		if err != nil {
			at = -1
		}
	}
	if at < 0 {
		return -1, refuse(where, "`"+kw+"("+param+")` names no parameter of '"+s.name+"'")
	}
	c.of(s.name).put(at, effect)
	return at, nil
}

// bind gives each annotation to the function it stands above.
func (d *declared) bind(subjects []subject, local *callContracts) error {
	order := byLine(subjects)
	sites := slices.Clone(d.sites)
	slices.SortStableFunc(sites, func(x, y contractSite) int { return strings.Compare(x.kw, y.kw) })
	for _, site := range sites {
		where := "comment at line " + strconv.Itoa(site.line)
		at := nearestSubject(subjects, order, site.line)
		if at < 0 {
			return refuse(where, "`"+site.kw+"` stands above no function")
		}
		s := subjects[at]
		position, err := local.bindContract(s, site.kw, site.param, where)
		if err != nil {
			return err
		}
		c := ir.DeclaredContract{Fn: s.name, Effect: site.kw, Param: site.param, File: d.prog.file,
			Line: s.line, HasBody: !s.imported, External: true, Symbol: "c:@F@" + s.name}
		if position >= 0 {
			c.Positions = []int{position}
			c.At = "$" + strconv.Itoa(position+1)
		}
		d.prog.Contracts = append(d.prog.Contracts, c)
	}
	named := map[string]subject{}
	for _, s := range subjects {
		named[s.name] = s
	}
	for _, n := range d.named {
		s, ok := named[n.fn]
		if !ok {
			s.name = n.fn
		}
		if _, err := local.bindContract(s, n.kw, n.param, "`@contract "+n.fn+"`"); err != nil {
			return err
		}
	}
	for _, m := range d.markers {
		at := -1
		if m.line >= 0 {
			at = nearestSubject(subjects, order, m.line)
		}
		if at >= 0 && !subjects[at].imported {
			d.prog.cover(m.axis, subjects[at].name)
		} else {
			d.prog.coverAll(m.axis)
		}
	}
	for _, line := range sortedKeys(d.moveLines) {
		d.prog.DeclaredMoves = append(d.prog.DeclaredMoves, line)
	}
	return nil
}

func (p *program) cover(a axis, fn string) {
	if a == axOwnership {
		p.coveredFuncs[fn] = true
		return
	}
	if p.some[a] == nil {
		p.some[a] = set[string]{}
	}
	p.some[a][fn] = true
}

func (p *program) coverAll(a axis) {
	if a == axOwnership {
		p.allCovered = true
	} else {
		p.all[a] = true
	}
}
