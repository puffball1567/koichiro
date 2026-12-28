package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// record is an instruction of the data files: one PATTERN with its OPERANDS and the fields around them.
type record struct {
	Where      string // file, for messages
	Class      string // ICLASS
	Name       string // UNAME: the record another file may delete
	Disasm     string // the mnemonic, where it differs from the class
	Category   string
	Attributes map[string]bool
	Flags      []string // such as cf-mod
	Pattern    []string
	Operands   []string
	Version    int
}

func (r *record) has(token string) bool {
	for _, t := range r.Pattern {
		if t == token {
			return true
		}
	}
	return false
}

// width is an operand width: bits for an operand size of 16, 32 and 64.
type width struct {
	Bits [3]int
	Type string // the element type
}

type nelemKey struct {
	Function        string
	Element, Vector int
}

type data struct {
	Records []*record
	Widths  map[string]width
	Types   map[string]int   // element type -> bits
	Nelem   map[nelemKey]int // the number of elements in memory
	Files   []string         // every file read, relative to the root
}

type loader struct {
	root string
	data *data
	read map[string]string
}

func (l *loader) text(name string) (string, error) {
	if s, ok := l.read[name]; ok {
		return s, nil
	}
	b, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(name)))
	if err != nil {
		return "", err
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	l.read[name] = s
	l.data.Files = append(l.data.Files, name)
	return s, nil
}

// lines returns the lines of a file without comments and with continued lines joined.
func (l *loader) lines(name string) ([]string, error) {
	s, err := l.text(name)
	if err != nil {
		return nil, err
	}
	var out []string
	joined := ""
	for _, line := range strings.Split(s, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimRight(line, " \t")
		if head, ok := strings.CutSuffix(line, `\`); ok {
			joined += head + " "
			continue
		}
		if line = strings.TrimSpace(joined + line); line != "" {
			out = append(out, line)
		}
		joined = ""
	}
	return out, nil
}

// load reads the layers that the files.cfg of the root and of each directory name. All layers are
// taken together, as a build of XED for every processor does. Their order does not matter: a layer
// replaces instructions of another by name, with UDELETE, or by a higher VERSION of a class, and both
// hold wherever the replaced record stands. Whatever else two layers define twice has to agree.
func load(root string) (*data, error) {
	l := &loader{root: root, read: map[string]string{}, data: &data{
		Widths: map[string]width{}, Types: map[string]int{}, Nelem: map[nelemKey]int{},
	}}
	var configs []string
	err := filepath.WalkDir(filepath.Join(root, "datafiles"), func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".cfg") {
			name, _ := filepath.Rel(root, path)
			configs = append(configs, filepath.ToSlash(name))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(configs)
	files := map[string][]string{}
	seen := map[string]bool{}
	for _, config := range configs {
		lines, err := l.lines(config)
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			kind, name, ok := strings.Cut(line, ":")
			kind, name = strings.TrimSpace(kind), strings.TrimSpace(name)
			if !ok {
				return nil, fmt.Errorf("%s: cannot read %q", config, line)
			}
			switch kind {
			case "enc-instructions":
				kind = "dec-instructions"
			case "enc-dec-patterns":
				kind = "dec-patterns"
			case "extra-widths":
				kind = "" // the default type of a register: not needed
			case "add", "remove-source":
				continue
			}
			if strings.Contains(name, ":") || kind == "" {
				continue
			}
			name = config[:strings.LastIndex(config, "/")+1] + name
			if !seen[kind+name] {
				seen[kind+name] = true
				files[kind] = append(files[kind], name)
			}
		}
	}
	if err := l.widths(files["element-types"], files["widths"]); err != nil {
		return nil, err
	}
	for _, name := range files["dec-patterns"] {
		if !strings.Contains(name, "disp8") {
			continue
		}
		if err := l.elements(name); err != nil {
			return nil, err
		}
	}
	return l.data, l.instructions(files["dec-instructions"])
}

func (l *loader) widths(types, widths []string) error {
	for _, name := range types {
		lines, err := l.lines(name)
		if err != nil {
			return err
		}
		for _, line := range lines {
			f := strings.Fields(line)
			if len(f) != 3 {
				return fmt.Errorf("%s: cannot read %q", name, line)
			}
			n, err := strconv.Atoi(f[2])
			if err != nil {
				return fmt.Errorf("%s: %q: %v", name, line, err)
			}
			l.data.Types[f[0]] = n
		}
	}
	for _, name := range widths {
		lines, err := l.lines(name)
		if err != nil {
			return err
		}
		for _, line := range lines {
			f := strings.Fields(line)
			if len(f) != 3 && len(f) != 5 {
				return fmt.Errorf("%s: cannot read %q", name, line)
			}
			w := width{Type: f[1]}
			for i := range w.Bits {
				s := f[2]
				if len(f) == 5 {
					s = f[2+i]
				}
				digits, isBits := strings.CutSuffix(s, "bits")
				n, err := strconv.Atoi(digits)
				if err != nil {
					return fmt.Errorf("%s: %q: %v", name, line, err)
				}
				if !isBits {
					n *= 8
				}
				w.Bits[i] = n
			}
			if old, ok := l.data.Widths[f[0]]; ok && old.Bits != w.Bits {
				return fmt.Errorf("%s: width %s is %v and %v", name, f[0], old.Bits, w.Bits)
			}
			l.data.Widths[f[0]] = w
		}
	}
	return nil
}

var function = regexp.MustCompile(`^([A-Za-z0-9_]+)\(\)::?$`)

// elements reads how many elements the memory operand of a compressed displacement has.
func (l *loader) elements(name string) error {
	lines, err := l.lines(name)
	if err != nil {
		return err
	}
	current := ""
	for _, line := range lines {
		if m := function.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		left, right, ok := strings.Cut(line, "|")
		if !ok || !strings.HasPrefix(current, "NELEM_") || strings.Contains(left, "BCRC=0b1") || strings.Contains(left, "BCRC=1") {
			continue
		}
		key, count := nelemKey{Function: current}, 0
		for _, t := range strings.Fields(left) {
			if v, ok := strings.CutPrefix(t, "ELEMENT_SIZE="); ok {
				key.Element, _ = strconv.Atoi(v)
			} else if v, ok := strings.CutPrefix(t, "VL"); ok {
				key.Vector, _ = strconv.Atoi(strings.TrimPrefix(v, "="))
			}
		}
		for _, t := range strings.Fields(right) {
			if v, ok := strings.CutPrefix(t, "NELEM="); ok {
				count, _ = strconv.Atoi(v)
			}
		}
		if count == 0 {
			continue
		}
		if old, ok := l.data.Nelem[key]; ok && old != count {
			return fmt.Errorf("%s: %v is %d and %d", name, key, old, count)
		}
		l.data.Nelem[key] = count
	}
	return nil
}

func (l *loader) instructions(names []string) error {
	var all []*record
	deleted, deletedClass := map[string]bool{}, map[string]bool{}
	for _, name := range names {
		lines, err := l.lines(name)
		if err != nil {
			return err
		}
		var base *record
		first := 0 // the first record of the block: DISASM and FLAGS may come after a pattern
		var pattern []string
		for _, line := range lines {
			switch {
			case line == "{":
				base, first, pattern = &record{Where: name, Attributes: map[string]bool{}}, len(all), nil
				continue
			case line == "}":
				if base == nil || pattern != nil {
					return fmt.Errorf("%s: %s: a pattern without operands", name, base.Class)
				}
				for _, r := range all[first:] {
					p, o := r.Pattern, r.Operands
					*r = *base
					r.Pattern, r.Operands = p, o
				}
				base = nil
				continue
			case function.MatchString(line):
				continue
			}
			key, value, ok := strings.Cut(line, ":")
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			if !ok {
				return fmt.Errorf("%s: cannot read %q", name, line)
			}
			if base == nil {
				switch key {
				case "UDELETE":
					deleted[value] = true
				case "DELETE":
					deletedClass[value] = true
				default:
					return fmt.Errorf("%s: %q outside an instruction", name, line)
				}
				continue
			}
			switch key {
			case "ICLASS":
				base.Class = value
			case "UNAME":
				base.Name = value
			case "DISASM", "DISASM_INTEL":
				base.Disasm = strings.ToLower(value)
			case "CATEGORY":
				base.Category = value
			case "ATTRIBUTES":
				for _, a := range strings.Fields(value) {
					base.Attributes[strings.ToUpper(a)] = true
				}
			case "FLAGS":
				base.Flags = nil
				for _, f := range strings.Fields(strings.NewReplacer("[", " ", "]", " ", ",", " ").Replace(strings.ToLower(value))) {
					if strings.Contains(f, "-") {
						base.Flags = append(base.Flags, f)
					}
				}
			case "VERSION":
				if base.Version, err = strconv.Atoi(value); err != nil {
					return fmt.Errorf("%s: %q: %v", name, line, err)
				}
			case "PATTERN":
				if pattern != nil {
					return fmt.Errorf("%s: %s: a pattern without operands", name, base.Class)
				}
				pattern = strings.Fields(value)
			case "OPERANDS":
				if pattern == nil {
					return fmt.Errorf("%s: %s: operands without a pattern", name, base.Class)
				}
				all = append(all, &record{Pattern: pattern, Operands: strings.Fields(value)})
				pattern = nil
			case "CPL", "EXTENSION", "ISA_SET", "IFORM", "COMMENT", "EXCEPTIONS", "REAL_OPCODE", "DISASM_ATTSV":
			default:
				return fmt.Errorf("%s: unknown field %q", name, line)
			}
		}
	}
	newest := map[string]int{}
	for _, r := range all {
		if !deleted[r.Name] && !deletedClass[r.Class] {
			newest[r.Class] = max(newest[r.Class], r.Version)
		}
	}
	for _, r := range all {
		if !deleted[r.Name] && !deletedClass[r.Class] && r.Version == newest[r.Class] {
			l.data.Records = append(l.data.Records, r)
		}
	}
	return nil
}
