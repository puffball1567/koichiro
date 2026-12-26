package safety

import (
	"bytes"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/frontend"
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
)

const described = ".koir.json"

// checker holds a project and the facts of all its sources.
type checker struct {
	*config
	functions   map[string]*ir.EffectFunction
	unitIssues  map[string][]string // by function
	cellStores  map[string][]ir.CellStore
	digests     map[string]string // of every file read
	parsed      set               // the files the facts were taken from
	symbols     set               // everything defined or called
	compilation []object
	directory   string // the working directory
	clang       string // the version of Clang, or empty if there is none
}

func newChecker(cfg *config) *checker {
	c := &checker{
		config:     cfg,
		functions:  make(map[string]*ir.EffectFunction),
		unitIssues: make(map[string][]string),
		cellStores: make(map[string][]ir.CellStore),
		digests:    make(map[string]string),
		parsed:     make(set),
		symbols:    make(set),
		directory:  workingDirectory(),
	}
	version, err := frontend.ClangVersion()
	if err != nil && len(cfg.compilationBindings) > 0 {
		fail(cfg.compilationBindings[0].source, ": compilation Clang version unavailable: ", err)
	}
	c.clang = version
	for _, b := range cfg.compilationBindings {
		if b.clangVersion != version {
			fail(b.source, ": compilation Clang version mismatch")
		}
	}
	for _, i := range cfg.inputs {
		c.input(i, "configured input changed during loading")
	}
	for _, source := range cfg.sources {
		c.source(source)
	}
	for _, a := range cfg.artifacts {
		if a.role == "parsed-input" && !c.parsed[a.path] {
			fail(a.source, ": required artifact was not parsed: ", a.path)
		}
	}
	if len(c.checks) == 0 {
		fail("no configured checks or @verify regions; refusing vacuous success")
	}
	for _, symbol := range sorted(cfg.contracts) {
		if !c.symbols[symbol] && !cfg.contracts[symbol].library {
			fail("external contract matches no declaration/call: ", symbol)
		}
	}
	for _, symbol := range sorted(cfg.boundaries) {
		if !c.symbols[symbol] {
			fail("function boundary matches no definition/call: ", symbol)
		}
	}
	for _, path := range sorted(c.digests) {
		if currentDigest(path) != c.digests[path] {
			fail(path, ": parsed/configured input differs from current contents")
		}
	}
	return c
}

func (c *checker) input(i input, changed string) {
	if old, ok := c.digests[i.path]; ok && old != i.digest {
		fail(i.path, ": ", changed)
	}
	c.digests[i.path] = i.digest
}

// facts reads what a source says: a description as it is, C and C++ through the front end.
func (c *checker) facts(source string) *ir.Effects {
	if !strings.HasSuffix(strings.ToLower(source), described) {
		if !slices.Contains([]string{".c", ".cc", ".cpp", ".cxx"}, strings.ToLower(filepath.Ext(source))) {
			fail(source, ": safety checks require a C/C++ translation unit or a description (.koir.json)")
		}
		d, err := frontend.Effects(source, c.arguments)
		if err != nil {
			fail(err)
		}
		// Clang changes to the directory it is given last, and that is the one to report.
		last := c.arguments[len(c.arguments)-1]
		dir := strings.TrimPrefix(last, "-working-directory=")
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			c.directory = real
		}
		locate(d.Effects, filepath.Dir(source))
		return d.Effects
	}
	text := readFile(source)
	d, err := koir.Read(bytes.NewReader(text))
	if err != nil {
		fail(source, ": ", err)
	}
	facts := d.Effects
	if facts == nil {
		fail(source, ": the description carries no effect facts (no 'effects' member)")
	}
	locate(facts, filepath.Dir(source))
	if len(c.compilationBindings) > 0 {
		fail(source, ": compilation requirements cannot be established for a described unit")
	}
	facts.Inputs = append(facts.Inputs, ir.Input{Path: source, Sha1: digest(text)})
	return facts
}

// source adds the facts of one source.
func (c *checker) source(source string) {
	facts := c.facts(source)
	for _, b := range c.targetBindings {
		if facts.Target == nil {
			fail(b.source, ": target information unavailable for ", source)
		}
		if b.triple != facts.Target.Triple || b.pointerWidth != facts.Target.PointerWidth {
			fail(b.source, ": target requirements mismatch for ", source, "; required ", b.triple, "/",
				b.pointerWidth, " bits, observed ", facts.Target.Triple, "/", facts.Target.PointerWidth,
				" bits")
		}
	}
	for _, b := range c.compilationBindings {
		if !slices.Equal(b.arguments, facts.Arguments) {
			fail(b.source, ": compilation arguments mismatch for ", source)
		}
	}
	for _, r := range facts.Requirements {
		if c.profiles[r.Profile] == nil {
			fail(source, ": unknown @verify profile '", r.Profile, "'")
		}
		for _, fn := range facts.Functions {
			wanted := check{fn.File, fn.Name, fn.Symbol, r.Profile}
			if fn.Symbol == r.Symbol && !slices.Contains(c.checks, wanted) {
				c.checks = append(c.checks, wanted)
			}
		}
	}
	var target any
	if facts.Target != nil {
		target = obj("triple", facts.Target.Triple, "pointerWidth", facts.Target.PointerWidth,
			"unit", "bits")
	}
	c.compilation = append(c.compilation,
		obj("source", source, "arguments", facts.Arguments, "target", target))
	for _, i := range facts.Inputs {
		c.parsed.add(i.Path)
		c.input(input{i.Path, i.Sha1}, "input changed during analysis")
	}
	for i := range facts.Functions {
		c.function(&facts.Functions[i], facts.Unsupported)
	}
	for _, s := range facts.CellStores {
		c.symbols.add(s.Cell)
		if !slices.Contains(c.cellStores[s.Cell], s) {
			c.cellStores[s.Cell] = append(c.cellStores[s.Cell], s)
		}
	}
}

func (c *checker) function(fn *ir.EffectFunction, issues []string) {
	if old := c.functions[fn.Symbol]; old != nil && !same(reflect.ValueOf(*old), reflect.ValueOf(*fn)) {
		fail(fn.File, ": conflicting definitions/configurations for ", fn.Symbol)
	}
	c.functions[fn.Symbol] = fn
	c.symbols.add(fn.Symbol)
	for _, issue := range issues {
		c.unitIssues[fn.Symbol] = addNew(c.unitIssues[fn.Symbol], issue)
	}
	for _, call := range fn.Calls {
		if call.Symbol != "" {
			c.symbols.add(call.Symbol)
		}
		if call.Pointer != "" {
			c.symbols.add(call.Pointer)
		}
	}
	for _, p := range fn.Params {
		if p.Function {
			c.symbols.add(p.Symbol)
		}
	}
}

// locate makes the paths of a description in dir independent of where it is.
func locate(e *ir.Effects, dir string) {
	place := func(path *string) {
		if *path != "" && !filepath.IsAbs(*path) {
			*path = filepath.Join(dir, *path)
		}
	}
	for i := range e.Inputs {
		place(&e.Inputs[i].Path)
		e.Inputs[i].Sha1 = strings.ToUpper(e.Inputs[i].Sha1)
	}
	for i := range e.CellStores {
		place(&e.CellStores[i].File)
	}
	for i := range e.Functions {
		fn := &e.Functions[i]
		place(&fn.File)
		for j := range fn.Calls {
			place(&fn.Calls[j].File)
		}
	}
}

// same compares two values of a type, taking an absent list for an empty one.
func same(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !same(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			if !same(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return a.Elem().Type() == b.Elem().Type() && same(a.Elem(), b.Elem())
	}
	return a.Equal(b)
}
