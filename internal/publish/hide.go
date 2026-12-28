package publish

import (
	"cmp"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/safety"
)

var (
	variableType    = reflect.TypeFor[ir.Var]()
	descriptionType = reflect.TypeFor[ir.Description]()
)

type set map[string]bool

// known is what the sources say about the names of functions.
type known struct {
	public   set               // declared in a public header
	defined  set               // defined in one of the sources, for callers in all of them
	system   set               // so defined, and declared in a header of the system as well
	fields   set               // every name in the public headers
	words    set               // these and the words in their comments
	resource set               // the resources declared there
	taken    set               // texts that look like a symbol
	declared map[string]string // where a function no rule keeps is declared, for a message
}

// scope is what one source sees of functions.
type scope struct {
	declared, system, defined set
}

// hider replaces the names of descriptions. The same text is the same symbol in all of them.
type hider struct {
	known
	scope
	tag     string // follows the symbol of whatever is compared with other descriptions
	symbols map[string]string
	names   map[string]string // the original of each symbol
	next    int
	sites   map[int64]int64 // the serial number of each position, for one description
	kept    set             // the names of functions that were kept
	fieldOf set             // the members of public structs that were kept in a contract
}

func newHider(k known, tag string) *hider {
	return &hider{known: k, tag: "." + tag, symbols: map[string]string{}, names: map[string]string{}, kept: set{}, fieldOf: set{}}
}

type refusal struct{ error }

func refuse(format string, args ...any) { panic(refusal{fmt.Errorf(format, args...)}) }

// describe returns a description without the names. s is what its source sees.
func (h *hider) describe(d *ir.Description, s scope) (out *ir.Description, err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case refusal:
			err = e.error
		default:
			panic(e)
		}
	}()
	h.scope, h.sites = s, map[int64]int64{}
	copied := h.copy(reflect.ValueOf(*d)).Interface().(ir.Description)
	return &copied, nil
}

// copy returns a value with every member treated as its rule says.
func (h *hider) copy(v reflect.Value) reflect.Value {
	t := v.Type()
	out := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return out
		}
		inner := h.copy(v.Elem())
		if t.Kind() == reflect.Pointer {
			out.Set(reflect.New(t.Elem()))
			out.Elem().Set(inner)
		} else {
			out.Set(inner)
		}
	case reflect.Slice:
		if v.IsNil() {
			return out
		}
		out.Set(reflect.MakeSlice(t, v.Len(), v.Len()))
		for i := range v.Len() {
			out.Index(i).Set(h.copy(v.Index(i)))
		}
	case reflect.Struct:
		for _, i := range order(t) {
			m := member{t.Name(), t.Field(i).Name}
			rule, ruled := rules[m]
			switch {
			case ruled:
				out.Field(i).Set(h.apply(rule, m, v.Field(i)))
			case holdsData(t.Field(i).Type):
				panic(refusal{unruled(m)})
			default:
				out.Field(i).Set(h.copy(v.Field(i)))
			}
		}
		h.decide(v.Interface(), out.Addr().Interface())
	default: // a flag, or a word that has a type of its own
		out.Set(v)
	}
	return out
}

// order gives the fields of a type as they are to be visited. The functions come first: what is
// declared for the whole file is sorted by name, and numbering that first would tell the order.
func order(t reflect.Type) []int {
	var first, rest []int
	for i := range t.NumField() {
		if t == descriptionType && slices.Contains([]string{"Functions", "Reached", "Headers"}, t.Field(i).Name) {
			first = append(first, i)
		} else {
			rest = append(rest, i)
		}
	}
	return append(first, rest...)
}

func (h *hider) apply(rule class, m member, v reflect.Value) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	rule, sorted := class(strings.TrimPrefix(string(rule), setOf)), strings.HasPrefix(string(rule), setOf)
	switch rule {
	case number:
		out.Set(v)
		return out
	case site: // the distance between two positions would tell how long the names between them are
		if h.sites[v.Int()] == 0 {
			h.sites[v.Int()] = int64(len(h.sites)) + 1
		}
		out.SetInt(h.sites[v.Int()])
		return out
	case parent: // decide does it
		return out
	case drop:
		return out
	case absent:
		if !v.IsZero() {
			refuse("the description has the member %v, for which there is no rule in C", m)
		}
		return out
	}
	switch v.Kind() {
	case reflect.Slice:
		if v.IsNil() {
			return out
		}
		out.Set(reflect.MakeSlice(v.Type(), v.Len(), v.Len()))
		for i := range v.Len() {
			out.Index(i).Set(h.apply(rule, m, v.Index(i)))
		}
		if sorted {
			sortSymbols(out)
		}
	case reflect.String:
		out.SetString(h.text(rule, m, v.String()))
	case reflect.Struct:
		x := v.Interface().(ir.Var)
		out.Set(reflect.ValueOf(ir.Var{Name: h.name(x.Name), ID: ir.ID(h.key(string(x.ID)))}))
	default:
		panic("publish: no way to replace a " + v.Type().String())
	}
	return out
}

// sortSymbols sorts a list of texts of any type.
func sortSymbols(v reflect.Value) {
	var all []string
	for i := range v.Len() {
		all = append(all, v.Index(i).String())
	}
	slices.SortFunc(all, compare)
	for i, s := range all {
		v.Index(i).SetString(s)
	}
}

// compare sorts by the number of a symbol, and names that were kept before them.
func compare(a, b string) int {
	numberOf := func(s string) int {
		digits := strings.TrimLeft(s, "#n\x03")
		if end := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			digits = digits[:end]
		}
		n, _ := strconv.Atoi(digits)
		return n
	}
	return cmp.Or(cmp.Compare(numberOf(a), numberOf(b)), cmp.Compare(a, b))
}

func (h *hider) text(rule class, m member, s string) string {
	switch rule {
	case word:
		allowed := vocabulary[m]
		if allowed == nil || !allowed.MatchString(s) {
			refuse("%v is '%s', which is none of the words that may be published there", m, s)
		}
		return s
	case function:
		return h.function(s)
	case resource:
		if h.resource[s] {
			return s
		}
		return h.symbol(s)
	case name:
		return h.name(s)
	case shared:
		return h.tagged(s)
	case key:
		return h.key(s)
	case place:
		return h.tagged(s)
	case identity:
		return h.identity(s)
	case file:
		return h.tagged(s)
	case text:
		if said, ok := phrased(s, func(slot byte, part string) string {
			if slot == 'F' {
				return h.function(part)
			}
			return h.name(part)
		}); ok {
			return said
		}
		return h.symbol(s)
	case steps:
		return anyName.ReplaceAllStringFunc(s, h.symbol)
	}
	panic("publish: no rule '" + string(rule) + "'")
}

var (
	anyName    = regexp.MustCompile(`[\pL\pN_$]+`)
	fieldName  = regexp.MustCompile(`[\pL_$][\pL\pN_$]*`)
	plainName  = words(`[\pL_$][\pL\pN_$]*`)
	looksTaken = regexp.MustCompile(`\bn[0-9]+\b`)
)

// symbol returns what stands for a text.
func (h *hider) symbol(s string) string {
	if s == "" {
		return ""
	}
	if is, ok := h.symbols[s]; ok {
		return is
	}
	for {
		h.next++
		is := "n" + strconv.Itoa(h.next)
		if h.taken[is] { // the source has a name like that
			continue
		}
		h.symbols[s], h.names[is] = is, s
		return is
	}
}

// tagged is a symbol that differs from those of another run: the numbers begin at 1 in each, and two
// functions of two libraries must not be taken for one.
func (h *hider) tagged(s string) string {
	if s == "" {
		return ""
	}
	return h.symbol(s) + h.tag
}

func (h *hider) name(s string) string {
	if reserved.MatchString(s) || !anyName.MatchString(s) {
		return s
	}
	return h.symbol(s)
}

// key replaces the parts of an identity and leaves what the checks take it apart by: `::` before a
// member, brackets around an index, and control characters between tokens.
func (h *hider) key(s string) string {
	if reserved.MatchString(s) {
		return s
	}
	var out strings.Builder
	part := 0
	flush := func(to int) {
		atom := s[part:to]
		if rest, ok := strings.CutPrefix(atom, "~"); ok { // a member that holds a pointer
			out.WriteByte('~')
			atom = rest
		}
		if rest, ok := strings.CutPrefix(atom, "="); ok { // any lock with that name
			out.WriteByte('=')
			atom = rest
		}
		if !anyName.MatchString(atom) {
			out.WriteString(atom)
			return
		}
		if c := atom[0] | 0x20; c != '_' && c != 0x7f && (c < 'a' || c > 'z') {
			out.WriteByte('#') // what is no variable must not look like one
		}
		out.WriteString(h.symbol(atom))
	}
	for i := 0; i < len(s); {
		size := 0
		switch {
		case s[i] < ' ' || s[i] == '[' || s[i] == ']':
			size = 1
		case strings.HasPrefix(s[i:], "::"):
			size = 2
		}
		if size == 0 {
			i++
			continue
		}
		flush(i)
		out.WriteString(s[i : i+size])
		i += size
		part = i
	}
	flush(len(s))
	return out.String()
}

const (
	cFunction = "c:@F@"
	parameter = "@param:"
	block     = "#block@"
)

// identity replaces what identifies a function, variable or member in all files. That of a function
// with external linkage is made of its name, which others know it by.
func (h *hider) identity(s string) string {
	if base, offset, ok := strings.Cut(s, block); ok {
		return h.identity(base) + block + h.symbol(offset)
	}
	if base, of, ok := strings.Cut(s, parameter); ok {
		if _, err := strconv.Atoi(of); err != nil {
			of = h.symbol(of)
		}
		return h.identity(base) + parameter + of
	}
	fn, ok := strings.CutPrefix(s, cFunction)
	if !ok {
		return h.tagged(s)
	}
	if plainName.MatchString(fn) {
		return cFunction + h.function(fn)
	}
	if at := strings.IndexByte(fn, '#'); at > 0 {
		refuse("the function '%s' can be overloaded, and its identity contains types, which this mode does not replace", fn[:at])
	}
	return h.tagged(s) // a variable of the function
}

const blockName = "::<block@"

// function replaces the name of a function that is not public.
func (h *hider) function(s string) string {
	if base, line, ok := strings.Cut(s, blockName); ok {
		return h.function(base) + blockName + line
	}
	if s == "" {
		return ""
	}
	keep := func() string {
		h.kept[s] = true
		return s
	}
	library := engine.LibraryFunction(s) || safety.KnownFunction(s) || builtin.MatchString(s)
	switch {
	case s == "main" || h.public[s] || h.known.system[s] || h.scope.system[s]:
		return keep()
	case h.scope.defined[s] || h.known.defined[s]:
		return h.tagged(s)
	case library:
		return keep()
	case h.scope.declared[s]:
		refuse("'%s' (declared at %s) is used, and nothing says whether its name may be published: it is not "+
			"defined in the given sources, and it is declared neither in a header given with --public nor in one of the "+
			"system. If it is internal, give the source that defines it as well. If it belongs to another library, "+
			"include its header as one of the system (-isystem), or give the header with --public", s, h.known.declared[s])
	}
	return h.name(s) // a variable that holds a function, or an expression
}

var builtin = regexp.MustCompile(`^__(builtin|atomic|sync|c11)_`)

// decide fills in the members whose rule is parent.
func (h *hider) decide(from, into any) {
	switch in := from.(type) {
	case ir.Index:
		out := into.(*ir.Index)
		out.Count = ir.Var{Name: in.Count.Name, ID: ir.ID(h.key(string(in.Count.ID)))}
		if in.Count.Name != "size" && in.Count.Name != "rsize" { // words here: it is a length and no index
			out.Count.Name = h.name(in.Count.Name)
		}
	case ir.IndirectCall:
		out := into.(*ir.IndirectCall)
		out.Pointer = ir.Var{Name: h.name(in.Pointer.Name), ID: in.Pointer.ID}
		if in.Pointer.ID != "T" { // a word here: the targets are declared
			out.Pointer.ID = ir.ID(h.key(string(in.Pointer.ID)))
		}
	case ir.DistinctArguments:
		into.(*ir.DistinctArguments).Declaration = h.declaration(in.Declaration)
	case ir.RelationArgument:
		into.(*ir.RelationArgument).Declaration = h.declaration(in.Declaration)
	case ir.Storage:
		into.(*ir.Storage).Storage = h.classed(in.Storage)
	case ir.Invalidate:
		out := into.(*ir.Invalidate)
		if in.How == ir.InvalidateGlobals {
			var globals []string
			for _, g := range strings.Split(in.Storage, ";") {
				globals = append(globals, h.name(g))
			}
			out.Storage = strings.Join(globals, ";")
		} else {
			out.Storage = h.classed(in.Storage)
		}
	case ir.FunctionFacts:
		out := into.(*ir.FunctionFacts)
		out.CountTypes = renamed(in.CountTypes, h.key, h.name)
	case ir.FileFacts:
		out := into.(*ir.FileFacts)
		out.Counted = renamed(in.Counted, h.name, func(t ir.CountedType) ir.CountedType {
			return h.copy(reflect.ValueOf(t)).Interface().(ir.CountedType)
		})
	case ir.DeclaredContract:
		out := into.(*ir.DeclaredContract)
		out.Param = h.access(in.Param, h.public[in.Fn])
		out.At = h.access(in.At, h.public[in.Fn])
	case ir.EffectCall:
		out := into.(*ir.EffectCall)
		if in.Indirect {
			out.Name = h.name(in.Name)
		} else {
			out.Name = h.function(in.Name)
		}
		for i, a := range in.ConstantArguments {
			out.ConstantArguments[i] = h.constant(in.Symbol, a)
		}
	case ir.Resource: // whoever has the public header reads the same declaration there
		if h.resource[in.Name] {
			out := into.(*ir.Resource)
			out.Owner, out.Size, out.Link = in.Owner, in.Size, in.Link
		}
	case ir.Description:
		out := into.(*ir.Description)
		slices.SortStableFunc(out.Resources, func(a, b ir.Resource) int { return compare(a.Name, b.Name) })
	}
}

func renamed[V, W any](in map[string]V, key func(string) string, value func(V) W) map[string]W {
	if in == nil {
		return nil
	}
	out := make(map[string]W, len(in))
	var names []string
	for k := range in {
		names = append(names, k)
	}
	slices.Sort(names) // so that the numbers are always the same
	for _, k := range names {
		out[key(k)] = value(in[k])
	}
	return out
}

// declaration is a function and what it declares, in words or by parameter.
func (h *hider) declaration(in []string) []string {
	var out []string
	for i, s := range in {
		if i == 0 {
			out = append(out, h.function(s))
		} else {
			out = append(out, h.name(s))
		}
	}
	return out
}

// classed is the name of storage behind a letter for its class.
func (h *hider) classed(s string) string {
	if s == "" {
		return ""
	}
	if !strings.Contains("pgaxs", s[:1]) {
		refuse("storage of the unknown class '%s'", s[:1])
	}
	return s[:1] + h.name(s[1:])
}

var position = regexp.MustCompile(`^(\**)(\$\d+)`)

// access replaces the names in what a contract is about, such as `p` or `$1.buf`. The members of a
// struct in the contract of a public function stay where a public header names them: a caller has no
// other way to say which one the function releases.
func (h *hider) access(s string, public bool) string {
	begin := position.FindString(s)
	if begin == "" { // the parameter by name
		if at := fieldName.FindStringIndex(s); at != nil {
			begin = s[:at[0]] + h.symbol(s[at[0]:at[1]])
			s = s[at[1]:]
		}
	} else {
		s = s[len(begin):]
	}
	return begin + fieldName.ReplaceAllStringFunc(s, func(field string) string {
		if public && h.fields[field] {
			h.fieldOf[field] = true
			return field
		}
		return h.symbol(field)
	})
}

// constant keeps an argument the effect of the call depends on. Any other is a symbol, which still
// tells calls with different arguments apart.
func (h *hider) constant(callee string, a ir.ConstantArgument) ir.ConstantArgument {
	hidden := func(s string) ir.ConstantArgument {
		return ir.ConstantArgument{Position: a.Position, Variable: h.symbol(s)}
	}
	decides := safety.DecidingArgument(callee, a.Position)
	switch {
	case a.String != nil:
		if decides != safety.DecidingMode {
			return hidden(`"` + *a.String + `"`)
		}
		mode, _, _ := strings.Cut(*a.String, ",") // what follows says how text is encoded
		if !accessMode.MatchString(mode) {
			return hidden(`"` + *a.String + `"`)
		}
		return ir.ConstantArgument{Position: a.Position, String: &mode}
	case a.Integer != nil:
		if decides == safety.DecidingFlags || decides == safety.DecidingStream && *a.Integer >= 0 && *a.Integer <= 2 {
			n := *a.Integer
			return ir.ConstantArgument{Position: a.Position, Integer: &n}
		}
		return hidden(strconv.FormatInt(*a.Integer, 10))
	}
	if decides == safety.DecidingStream && safety.StandardStream(a.Variable) {
		return a
	}
	return hidden(a.Variable)
}
