package publish

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/puffball1567/koichiro/internal/cfront"
	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/safety"
)

// words of a C text without its comments.
type lexed struct {
	names    []string
	literals []string // what is between the quotes, and the files it includes
}

var cToken = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*|"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|(?m:^[ \t]*#[ \t]*include[ \t]*<[^>\n]*>)|[\pL_$][\pL\pN_$]*|[0-9][\pL\pN_.]*`)

func lex(source string) (out lexed) {
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\\\r\n", ""), "\\\n", "")
	for _, t := range cToken.FindAllString(source, -1) {
		switch {
		case strings.HasPrefix(t, "/"), t[0] == '\'', t[0] >= '0' && t[0] <= '9':
		case t[0] == '"':
			out.literals = append(out.literals, t[1:len(t)-1])
		case strings.HasSuffix(t, ">"):
			out.literals = append(out.literals, t[strings.IndexByte(t, '<')+1:len(t)-1])
		default:
			out.names = append(out.names, t)
		}
	}
	return out
}

// searcher looks for what must not be published in the text of a description. It does not rely on the
// rules having been applied: it reads the text again and wants a reason for every name in it.
type searcher struct {
	symbols  map[string]string // the original of each symbol that was given out
	tag      string
	kept     set // functions
	fields   set // members in contracts
	resource set
	words    set      // of the public headers, in the resources they declare
	internal set      // every name in the sources and their internal headers
	texts    []string // paths, and strings that are no plain name
}

func newSearcher(h *hider, units []cfront.Unit, header set) searcher {
	s := searcher{symbols: h.names, tag: h.tag, kept: h.kept, fields: h.fieldOf, resource: h.resource, words: h.words, internal: set{}}
	texts := set{}
	for _, u := range units {
		for _, f := range u.Interface.Files {
			if f.System || header[f.Path] {
				continue
			}
			texts[f.Path], texts[filepath.Base(f.Path)] = true, true
			words := lex(f.Text)
			for _, name := range words.names {
				s.internal[name] = true
			}
			for _, l := range words.literals {
				if len(l) >= 4 && !plainName.MatchString(l) {
					texts[l] = true
				}
			}
		}
		for _, f := range u.Interface.Functions { // a macro can have made the name
			if !f.System && !header[f.File] {
				s.internal[f.Name] = true
			}
		}
	}
	for t := range texts {
		s.texts = append(s.texts, t)
	}
	return s
}

func (s *searcher) check(text []byte) error {
	d, err := koir.Read(bytes.NewReader(text))
	if err != nil {
		return fmt.Errorf("the description that was made cannot be read: %w", err)
	}
	for _, r := range d.Resources {
		if s.resource[r.Name] {
			for _, word := range []string{r.Owner, r.Size, r.Link} {
				if word != "" && !s.words[word] {
					return fmt.Errorf("the resource '%s' is declared in a public header, and with other words in a source: '%s'", r.Name, word)
				}
			}
		}
	}
	return s.visit(reflect.ValueOf(*d), member{})
}

func (s *searcher) visit(v reflect.Value, m member) error {
	switch v.Kind() {
	case reflect.String:
		return s.value(v.String(), m)
	case reflect.Interface, reflect.Pointer:
		if !v.IsNil() {
			return s.visit(v.Elem(), m)
		}
	case reflect.Slice:
		for i := range v.Len() {
			if err := s.visit(v.Index(i), m); err != nil {
				return err
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			if err := s.value(it.Key().String(), m); err != nil {
				return err
			}
			if err := s.visit(it.Value(), m); err != nil {
				return err
			}
		}
	case reflect.Struct:
		if x, ok := v.Interface().(ir.Var); ok {
			if err := s.value(x.Name, m); err != nil {
				return err
			}
			return s.value(string(x.ID), m)
		}
		for i := range v.NumField() {
			if err := s.visit(v.Field(i), member{v.Type().Name(), v.Type().Field(i).Name}); err != nil {
				return err
			}
		}
	}
	return nil
}

var classLetter = regexp.MustCompile(`^[pgaxs](n\d+)?$`)

var structure = regexp.MustCompile(`^c:@F@|@param:\d*|#block@|::<block@\d+>$`)

// value wants a reason for each name in a text. The words of the format that have a type of their own,
// such as the names of the operations, do not come here, so a variable called `op` is no hit there.
func (s *searcher) value(v string, m member) error {
	left := func(what string) error {
		return fmt.Errorf("the description would still hold '%s', in the member %v; nothing was written", what, m)
	}
	if v == "" || reserved.MatchString(v) || s.wordOf(m, v) {
		return nil
	}
	if rules[m] == text { // only the parts from the source are of interest
		var parts []string
		if _, ok := phrased(v, func(_ byte, part string) string { parts = append(parts, part); return "" }); ok {
			v = strings.Join(parts, " ")
		}
	}
	for _, t := range s.texts {
		if strings.Contains(v, t) && !s.kept[v] && !s.resource[v] {
			return left(t)
		}
	}
	if m.object == "Resource" || m.field == "Resource" {
		if s.resource[v] {
			return nil
		}
	}
	if m.field == "Storage" { // a letter for the class goes before the name
		v = classLetter.ReplaceAllString(v, "$1")
	}
	v = structure.ReplaceAllString(v, " ")
	for _, name := range anyName.FindAllString(strings.ReplaceAll(v, s.tag, " "), -1) {
		switch _, given := s.symbols[name]; {
		case given && s.internal[name]:
			return left(name)
		case given, s.kept[name]:
		case m.object == "Resource" && s.words[name] && (m.field == "Owner" || m.field == "Size" || m.field == "Link"):
		case m.object == "DeclaredContract" && (s.fields[name] || digits.MatchString(name)):
		default:
			return left(name)
		}
	}
	return nil
}

var digits = words(`\$?\d+`)

// wordOf reports whether v is a word that can stand in a member whatever the source says.
func (s *searcher) wordOf(m member, v string) bool {
	switch m {
	case member{"Index", "Count"}:
		return v == "size" || v == "rsize"
	case member{"IndirectCall", "Pointer"}:
		return v == "T"
	case member{"ConstantArgument", "String"}:
		return accessMode.MatchString(v)
	case member{"ConstantArgument", "Variable"}:
		return safety.StandardStream(v)
	}
	if allowed := vocabulary[m]; allowed != nil {
		return allowed.MatchString(v)
	}
	return false
}
