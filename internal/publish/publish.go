// Package publish makes descriptions that can be handed out beside a binary: they say what the
// functions do with resources, for others to check, and hold none of the internal names, paths and
// texts of the source. The rules for each member of the format are in rules.go. What was written is
// read again and searched for what must not be there, see search.go.
package publish

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/cfront"
	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
)

// Source is a C file with the arguments for the compiler.
type Source struct {
	Path string
	Args []string
}

// Options says what may be published.
type Options struct {
	Public  []string // the headers that are handed out
	Tag     string   // tells the symbols from those of another library
	Effects bool     // the facts of the configured checks too. They are without the inputs the format asks for
}

// Result is what can be published of some sources.
type Result struct {
	Descriptions []*ir.Description // one for each source
	Names        map[string]string // the original of each symbol
	Notes        []string          // for the one who publishes
	search       searcher
}

// Describe reads the sources together, so that a contract in one holds for the callers in the others.
func Describe(sources []Source, o Options) (*Result, error) {
	units, err := read(sources, o.Effects)
	if err != nil {
		return nil, err
	}
	header := set{}
	for _, name := range o.Public {
		path, err := findFile(name, units)
		if err != nil {
			return nil, err
		}
		header[path] = true
	}
	k, scopes := learn(units, header)
	notes, err := contracted(units, header)
	if err != nil {
		return nil, err
	}
	r, err := hide(sources, units, header, k, scopes, o.Tag)
	if err != nil {
		return nil, err
	}
	r.Notes = notes
	return r, nil
}

func hide(sources []Source, units []cfront.Unit, header set, k known, scopes []scope, tag string) (*Result, error) {
	h := newHider(k, tag)
	r := &Result{}
	for i, u := range units {
		d, err := h.describe(u.Description, scopes[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sources[i].Path, err)
		}
		r.Descriptions = append(r.Descriptions, d)
	}
	r.Names = h.names
	r.search = newSearcher(h, units, header)
	return r, nil
}

// Write gives the text of each description, after a search for what must not be in it.
func (r *Result) Write() ([][]byte, error) {
	var all [][]byte
	for _, d := range r.Descriptions {
		var text bytes.Buffer
		if err := koir.Write(&text, d); err != nil {
			return nil, err
		}
		if err := r.search.check(text.Bytes()); err != nil {
			return nil, err
		}
		all = append(all, text.Bytes())
	}
	return all, nil
}

func read(sources []Source, effects bool) ([]cfront.Unit, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	units := make([]cfront.Unit, len(sources))
	describe := func(i int, o cfront.Options) error {
		s := sources[i]
		if cfront.IsCPlusPlus(s.Path, s.Args) {
			return fmt.Errorf("%s: only C can be published so far. The identities of C++ functions contain the names "+
				"of their classes and the types of their parameters", s.Path)
		}
		o.Interface, o.Effects = true, effects
		units[i], err = cfront.Describe(s.Path, s.Args, o)
		// clang makes the directory of a -working-directory argument that of the process
		return errors.Join(err, os.Chdir(dir))
	}
	inputs, prototypes := make([]engine.Input, len(sources)), make([][]string, len(sources))
	for i, s := range sources {
		if err := describe(i, cfront.Options{}); err != nil {
			return nil, err
		}
		inputs[i] = engine.Input{Path: s.Path, Description: units[i].Description, FromSource: true}
		prototypes[i] = units[i].Prototypes
	}
	if len(sources) == 1 {
		return units, nil
	}
	for i, missing := range engine.Missing(inputs, prototypes) {
		if !missing.Empty() {
			if err := describe(i, cfront.Options{Shared: missing}); err != nil {
				return nil, err
			}
		}
	}
	return units, nil
}

// findFile returns a public header as the compiler names it.
func findFile(name string, units []cfront.Unit) (string, error) {
	want, err := os.Stat(name)
	if err != nil {
		return "", err
	}
	for _, u := range units {
		for _, f := range u.Interface.Files {
			if have, err := os.Stat(f.Path); err == nil && os.SameFile(have, want) {
				return f.Path, nil
			}
		}
	}
	return "", fmt.Errorf("%s is given with --public, and none of the sources includes it", name)
}

var declaresResource = regexp.MustCompile(`@(?:mem|allocator)\s+([^\s{]+)`)

// learn gathers what the sources declare, for all of them and for each.
func learn(units []cfront.Unit, header set) (known, []scope) {
	k := known{public: set{}, defined: set{}, system: set{}, fields: set{}, words: set{}, resource: set{}, taken: set{}, declared: map[string]string{}}
	scopes := make([]scope, len(units))
	system := set{}
	for i, u := range units {
		s := scope{declared: set{}, system: set{}, defined: set{}}
		for _, f := range u.Interface.Functions {
			s.declared[f.Name] = true
			if header[f.File] {
				k.public[f.Name] = true
			}
			if f.System {
				s.system[f.Name], system[f.Name] = true, true
			}
			if f.Defined {
				s.defined[f.Name] = true
				if !f.Static {
					k.defined[f.Name] = true
				}
			}
			if looksTaken.MatchString(f.Name) {
				k.taken[f.Name] = true
			}
			if k.declared[f.Name] == "" {
				k.declared[f.Name] = f.File + ":" + strconv.Itoa(f.Line)
			}
		}
		scopes[i] = s
		for _, f := range u.Interface.Files {
			if f.System {
				continue
			}
			for _, taken := range looksTaken.FindAllString(f.Text, -1) {
				k.taken[taken] = true
			}
			if header[f.Path] {
				for _, m := range declaresResource.FindAllStringSubmatch(f.Text, -1) {
					k.resource[m[1]] = true
				}
				for _, word := range lex(f.Text).names {
					k.fields[word] = true
				}
				for _, word := range anyName.FindAllString(f.Text, -1) {
					k.words[word] = true
				}
			}
		}
	}
	for _, u := range units {
		for _, r := range u.Resources { // the functions that a public resource is released by, and so on
			if k.resource[r.Name] {
				for _, name := range slices.Concat(r.Free, r.Alloc, r.Realloc, r.NullingFree) {
					if k.words[name] {
						k.public[name] = true
					}
				}
			}
		}
	}
	for name := range k.defined {
		k.system[name] = system[name]
	}
	return k, scopes
}

var behindParameter = regexp.MustCompile(`\$(\d+)`)

// contracted refuses public functions with a pointer about which nothing is declared. Who has only
// the description could not tell what they do with it.
func contracted(units []cfront.Unit, header set) (notes []string, err error) {
	type at struct {
		fn    string
		index int
	}
	declared, owns := map[at]bool{}, set{}
	for _, u := range units {
		for _, c := range u.Facts.Contracts {
			if !slices.Contains([]string{"@frees", "@borrows", "@moves", "@adopts", "@owns"}, c.Effect) {
				continue
			}
			if c.Effect == "@owns" && c.At == "" {
				owns[c.Fn] = true
			}
			if m := behindParameter.FindStringSubmatch(c.At); m != nil {
				n, _ := strconv.Atoi(m[1])
				declared[at{c.Fn, n - 1}] = true
			}
		}
	}
	public, defined := set{}, set{}
	var functions []cfront.FunctionDeclaration
	for _, u := range units {
		for _, f := range u.Interface.Functions {
			if header[f.File] && !public[f.Name] {
				public[f.Name] = true
				functions = append(functions, f)
			}
			defined[f.Name] = defined[f.Name] || f.Defined
		}
	}
	var missing []string
	for _, f := range functions {
		if !defined[f.Name] {
			notes = append(notes, fmt.Sprintf("'%s' is declared in %s, and none of the given sources defines it: "+
				"nothing is published about it", f.Name, filepath.Base(f.File)))
			continue
		}
		for _, p := range f.Pointers {
			if declared[at{f.Name, p.Index}] {
				continue
			}
			by, called := p.Name, " ('"+p.Name+"')"
			if by == "" {
				by, called = "$"+strconv.Itoa(p.Index+1), ""
			}
			missing = append(missing, fmt.Sprintf("%s:%d: parameter %d%s of the public function '%s' is a pointer without "+
				"a contract. Declare above the function what it does with it: @borrows(%s) if the caller keeps the object, "+
				"@frees(%s) if the function releases it, @moves(%s) if the function takes it over, @adopts(%s) if it takes over only "+
				"the release and the caller may go on using it, or @owns(*%s) if the caller receives an object through it",
				f.File, f.Line, p.Index+1, called, f.Name, by, by, by, by, by))
		}
		if f.ReturnsPointer && !owns[f.Name] {
			notes = append(notes, fmt.Sprintf("the public function '%s' returns a pointer without @owns: a caller is "+
				"told that it has nothing to release", f.Name))
		}
	}
	if len(missing) > 0 {
		return nil, errors.New(strings.Join(missing, "\n"))
	}
	return notes, nil
}
