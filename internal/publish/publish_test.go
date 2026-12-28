package publish

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/ir"
)

// project writes files into a new directory, makes that the working directory, and gives the sources.
func project(t *testing.T, files map[string]string) (sources []Source) {
	t.Helper()
	needClang(t)
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".c") {
			sources = append(sources, Source{Path: name})
		}
	}
	t.Chdir(dir)
	slices.SortFunc(sources, func(a, b Source) int { return strings.Compare(a.Path, b.Path) })
	if runtime.GOOS == "windows" { // which has no pthread.h, and warns of fopen
		header := filepath.Join(t.TempDir(), "pthread.h")
		if err := os.WriteFile(header, []byte(threads), 0o600); err != nil {
			t.Fatal(err)
		}
		for i := range sources {
			sources[i].Args = []string{"-isystem", filepath.Dir(header), "-D_CRT_SECURE_NO_WARNINGS"}
		}
	}
	return sources
}

const threads = `#pragma once
typedef struct { void *held; } pthread_mutex_t;
int pthread_mutex_lock(pthread_mutex_t *mutex);
int pthread_mutex_unlock(pthread_mutex_t *mutex);
`

// annotated gives the files of tests/c, each with the arguments its first line asks for.
func annotated(t *testing.T) (sources []Source) {
	t.Helper()
	files, err := filepath.Glob("../../tests/c/*.c")
	if err != nil || len(files) < 300 {
		t.Fatal("the files to compare are missing", len(files), err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		source := Source{Path: file}
		first, _, _ := strings.Cut(string(data), "\n")
		if args, ok := strings.CutPrefix(first, "//ARGS "); ok {
			source.Args = strings.Fields(args)
		}
		sources = append(sources, source)
	}
	return sources
}

func publishAll(t *testing.T, sources []Source, public ...string) (*Result, []string) {
	t.Helper()
	r, err := Describe(sources, Options{Public: public, Tag: "lib"})
	if err != nil {
		t.Fatal(err)
	}
	written, err := r.Write()
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, w := range written {
		texts = append(texts, string(w))
	}
	return r, texts
}

func refused(t *testing.T, sources []Source, o Options, says ...string) {
	t.Helper()
	o.Tag = "lib"
	r, err := Describe(sources, o)
	if err == nil {
		_, err = r.Write()
	}
	if err == nil {
		t.Fatal("it was published")
	}
	for _, s := range says {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("'%s' is not in: %v", s, err)
		}
	}
}

// Whoever adds a member to the format has to say here what a published description does with it.
func TestEveryMemberHasARule(t *testing.T) {
	missing, unknown := unclassified()
	if len(missing) > 0 || len(unknown) > 0 {
		t.Errorf("without a rule: %v\nrules for members that do not exist: %v", missing, unknown)
	}
	classes := []class{number, word, function, resource, name, shared, key, place, variable, identity, file, text, steps, site, drop, absent, parent}
	for m, rule := range rules {
		rule = class(strings.TrimPrefix(string(rule), setOf))
		if !slices.Contains(classes, rule) {
			t.Errorf("%v: no such rule: '%s'", m, rule)
		}
		if rule == word && vocabulary[m] == nil {
			t.Errorf("%v: its words are not listed", m)
		}
	}
}

func TestMemberWithoutARule(t *testing.T) {
	m := member{"Label", "Name"}
	rule := rules[m]
	delete(rules, m)
	defer func() { rules[m] = rule }()
	if missing, _ := unclassified(); !slices.Equal(missing, []string{"Label.Name"}) {
		t.Errorf("missing: %v", missing)
	}
	refused(t, project(t, map[string]string{"a.c": "static int f(int x) { if (x) goto out; x = 2; out: return x; }"}), Options{}, "Label.Name")
}

func TestUnknownWord(t *testing.T) {
	h := newHider(known{}, "lib")
	d := ir.Description{File: "a.c", Facts: ir.FileFacts{Advisories: []ir.Advisory{{Line: 1, Code: "SECRET", Msg: "x"}}}}
	if _, err := h.describe(&d, scope{}); err == nil || !strings.Contains(err.Error(), "SECRET") {
		t.Errorf("a word that is not listed: %v", err)
	}
	d = ir.Description{File: "a.c", Imports: []ir.Import{{Name: "x"}}}
	if _, err := h.describe(&d, scope{}); err == nil || !strings.Contains(err.Error(), "Imports") {
		t.Errorf("a member that C does not have: %v", err)
	}
}

const secretHeader = `#ifndef VENDOR_H
#define VENDOR_H
typedef struct vendor vendor;
struct vendor_buffer { char *data; int size; };
/* @mem vendor { free: vendor_close } */
// @owns
vendor *vendor_open(const char *path); // @borrows(path)
// @frees(v)
void vendor_close(vendor *v);
// @frees(b->data)
// @borrows(b)
void vendor_clear(struct vendor_buffer *b);
#endif
`

// Every internal name, path and text in here contains "secret".
var secretFiles = map[string]string{
	"include/vendor.h": strings.Replace(secretHeader, "// @owns\n", "// @owns\n// @borrows(path)\n", 1),
	"secret_dir/secret_internal.h": `#include <stdio.h>
#include <stdlib.h>
#include <pthread.h>
#include "../include/vendor.h"
struct secret_node { struct secret_node *secret_next; char *secret_text; void (*secret_callback)(int); };
struct vendor { struct secret_node *secret_head; pthread_mutex_t secret_mutex; int secret_shared; /* @guarded_by(secret_mutex) */ };
#define SECRET_MACRO(secret_x) ((secret_x) + 7)
/* @mem secret_resource { free: secret_release, alloc: secret_make } */
// @owns
struct secret_node *secret_make(const char *secret_name);
// @frees(secret_n)
void secret_release(struct secret_node *secret_n);
// @borrows(secret_n)
int secret_count(struct secret_node *secret_n);
extern int secret_global;
`,
	"secret_dir/secret_a.c": `#include "secret_internal.h"
int secret_global;
static char secret_table[] = "secret text \" with quotes";
// @threadsafe
static void secret_lock(vendor *secret_v) {
  pthread_mutex_lock(&secret_v->secret_mutex);
  secret_v->secret_shared++;
  pthread_mutex_unlock(&secret_v->secret_mutex);
}
static void secret_noop(int secret_i) { secret_global = secret_i; }
vendor *vendor_open(const char *path) {
  FILE *secret_log = fopen("/secret/log.txt", "a");
  if (!secret_log) { fprintf(stderr, "secret message %d\n", 4711); return NULL; }
  fprintf(secret_log, "secret %s\n", path);
  fclose(secret_log);
  vendor *secret_result = calloc(1, sizeof *secret_result);
  if (!secret_result) goto secret_out;
  secret_result->secret_head = secret_make("secret_literal");
  if (secret_result->secret_head) secret_result->secret_head->secret_callback = secret_noop;
  secret_lock(secret_result);
secret_out:
  return secret_result;
}
void vendor_close(vendor *v) {
  if (!v) return;
  secret_release(v->secret_head);
  free(v);
}
void vendor_clear(struct vendor_buffer *b) { free(b->data); b->data = 0; b->size = SECRET_MACRO(1); }
// a use after free, to have a finding
static int secret_broken(void) {
  struct secret_node *secret_bad = secret_make(secret_table);
  if (!secret_bad) return 0;
  secret_release(secret_bad);
  return secret_count(secret_bad);
}
int (*secret_pointer)(void) = secret_broken;
`,
	"secret_dir/secret_b.c": `#include "secret_internal.h"
#include <string.h>
struct secret_node *secret_make(const char *secret_name) {
  struct secret_node *secret_new = malloc(sizeof *secret_new);
  if (!secret_new) return 0;
  secret_new->secret_next = 0;
  secret_new->secret_text = 0;
  secret_new->secret_callback = 0;
  (void)secret_name;
  return secret_new;
}
void secret_release(struct secret_node *secret_n) {
  while (secret_n) { struct secret_node *secret_next = secret_n->secret_next; free(secret_n->secret_text); free(secret_n); secret_n = secret_next; }
}
int secret_count(struct secret_node *secret_n) {
  int secret_sum = 0;
  for (; secret_n; secret_n = secret_n->secret_next) secret_sum++;
  return secret_sum;
}
`,
}

func TestNothingInternalRemains(t *testing.T) {
	sources := project(t, secretFiles)
	dir, _ := os.Getwd()
	for _, effects := range []bool{false, true} {
		r, err := Describe(sources, Options{Public: []string{"include/vendor.h"}, Tag: "lib", Effects: effects})
		if err != nil {
			t.Fatal(err)
		}
		for i, d := range r.Descriptions {
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			for _, secret := range []string{"secret", dir, filepath.Base(filepath.Dir(dir)), "vendor.h", "stdio.h", "4711", "log.txt", "a.c", "@F@n"} {
				if at := strings.Index(strings.ToLower(text), strings.ToLower(secret)); at >= 0 && secret != "@F@n" {
					t.Errorf("effects %v, source %d: '%s' is in …%s…", effects, i, secret, text[max(0, at-80):min(len(text), at+80)])
				}
			}
			if err := r.search.visit(reflect.ValueOf(*d), member{}); err != nil {
				t.Error(err)
			}
		}
		if effects {
			if d := r.Descriptions[0].Effects; len(d.Inputs)+len(d.Arguments)+len(d.Requirements) > 0 {
				t.Error("inputs, arguments or requirements remain")
			}
		}
	}

	r, texts := publishAll(t, sources, "include/vendor.h")
	for _, public := range []string{"vendor_open", "vendor_close", "vendor_clear", "fprintf", "free", "$1->data"} {
		if !strings.Contains(texts[0], `"`+public+`"`) {
			t.Errorf("the public name '%s' is missing", public)
		}
	}
	// each symbol has an original, and one that is used in both files is the same in both
	for _, text := range texts {
		for _, s := range regexp.MustCompile(`\bn\d+\b`).FindAllString(text, -1) {
			if r.Names[s] == "" {
				t.Errorf("'%s' has no original", s)
			}
		}
	}
	for symbol, original := range r.Names {
		if original == "secret_make" && !(strings.Contains(texts[0], `"`+symbol+`.lib"`) && strings.Contains(texts[1], `"`+symbol+`.lib"`)) {
			t.Error("secret_make is not the same in both files")
		}
	}
}

func TestAlwaysTheSame(t *testing.T) {
	sources := project(t, secretFiles)
	first, texts := publishAll(t, sources, "include/vendor.h")
	for range 4 {
		again, now := publishAll(t, sources, "include/vendor.h")
		if !slices.Equal(now, texts) || !reflect.DeepEqual(again.Names, first.Names) {
			t.Fatal("the result differs from run to run")
		}
	}
}

// The numbers must not tell the order of the names, so other names give the same result.
func TestNamesDoNotShow(t *testing.T) {
	other := map[string]string{}
	for name, text := range secretFiles {
		for i, word := range []string{"secret_make", "secret_release", "secret_count", "secret_lock", "secret_broken", "secret_n", "secret_noop",
			"secret_next", "secret_text", "secret_head", "secret_mutex", "secret_new", "secret_result", "secret_resource"} {
			text = regexp.MustCompile(`\b`+word+`\b`).ReplaceAllString(text, fmt.Sprintf("%cq%d", 'z'-i, i))
		}
		other[name] = text
	}
	for _, effects := range []bool{false, true} {
		var texts [2][]string
		for i, files := range []map[string]string{secretFiles, other} {
			r, err := Describe(project(t, files), Options{Public: []string{"include/vendor.h"}, Tag: "lib", Effects: effects})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range r.Descriptions {
				text, err := json.MarshalIndent(d, "", " ")
				if err != nil {
					t.Fatal(err)
				}
				texts[i] = append(texts[i], strings.Split(string(text), "\n")...)
			}
		}
		for k := range min(len(texts[0]), len(texts[1])) {
			if texts[0][k] != texts[1][k] {
				t.Errorf("effects %v, line %d: %s / %s", effects, k+1, texts[0][k], texts[1][k])
				break
			}
		}
	}
}

func full(t *testing.T, sources []Source) (inputs []engine.Input) {
	t.Helper()
	units, err := read(sources, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, u := range units {
		inputs = append(inputs, engine.Input{Path: sources[i].Path, Description: u.Description})
	}
	return inputs
}

func TestSeveralSources(t *testing.T) {
	compare := func(sources []Source, public string, code string) {
		t.Helper()
		r, _ := publishAll(t, sources, public)
		want, _ := findings(full(t, sources), nil)
		got, _ := findings(published(t, r), r.Names)
		if !slices.Equal(got, want) {
			t.Errorf("published\n%s\nfull\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if !strings.Contains(strings.Join(want, "\n"), code) {
			t.Errorf("%s was expected:\n%s", code, strings.Join(want, "\n"))
		}
	}
	compare(project(t, secretFiles), "include/vendor.h", "USE_AFTER_FREE")

	// the contract stands only at the definition in the first file, the defect is in the second
	sources := project(t, map[string]string{
		"api.h": "// @borrows(p)\nint api(char *p);\n",
		"a.c":   "#include <stdlib.h>\n// @frees(gone)\nvoid drop(char *gone) { free(gone); }\n",
		"b.c": "#include <stdlib.h>\n#include \"api.h\"\nvoid drop(char *);\nint api(char *p) { return p != 0; }\n" +
			"int broken(void) { /* @mem r { free: drop } */ char *x = malloc(3); if (!x) return 0; drop(x); return *x; }\n"})
	compare(sources, "api.h", "USE_AFTER_FREE")
	// without the first file the name of the function would go out
	refused(t, sources[1:], Options{Public: []string{"api.h"}}, "'drop'", "b.c:3", "--public", "-isystem", "give the source")
}

// A source can use every name this mode or the format uses.
func TestCollidingNames(t *testing.T) {
	sources := project(t, map[string]string{
		"api.h": "// @borrows(p)\nint api(int *p);\n",
		"a.c": `#include <stdlib.h>
#include "api.h"
struct body { struct body *n1; int line; char *var; };
static int n2(int n1) { return n1; }
static void op(struct body *n3) { n3->line = n2(3); }
static int strlen_(int size) { return size; }
int kept(int n7) { return n7; }
// @frees(name)
static void callee(struct body *name) { free(name->var); free(name); }
int api(int *p) {
  /* @mem malloc { free: callee } */
  struct body *resource = calloc(1, sizeof *resource);
  int frees = *p, borrows = strlen_(frees), T = kept(borrows);
  if (!resource) return T;
  op(resource);
  if (borrows) goto free;
  callee(resource);
  return n2(frees);
free:
  return resource->line;
}
`})
	r, texts := publishAll(t, sources, "api.h")
	for symbol := range r.Names {
		if slices.Contains([]string{"n1", "n2", "n3", "n7"}, symbol) {
			t.Errorf("the source has a '%s', and it is a symbol as well", symbol)
		}
	}
	var list []string
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				walk(x, k)
			}
		case []any:
			for _, x := range v {
				walk(x, at)
			}
		case string:
			list = append(list, at+"="+v)
		}
	}
	var d any
	if err := json.Unmarshal([]byte(texts[0]), &d); err != nil {
		t.Fatal(err)
	}
	walk(d, "")
	words := []string{"op", "body", "line", "var", "size", "kept", "callee", "name", "resource", "T", "malloc", "strlen_", "n1", "n2", "n3", "n7"}
	for _, entry := range list {
		at, value, _ := strings.Cut(entry, "=")
		if at != "op" && slices.Contains(words, value) {
			t.Errorf("the name '%s' is still in '%s'", value, at)
		}
	}
	want, _ := findings(full(t, sources), nil)
	got, _ := findings(published(t, r), r.Names)
	if !slices.Equal(got, want) || len(want) == 0 {
		t.Errorf("published\n%s\nfull\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Static functions with one name in two files stay two functions.
func TestSameStaticName(t *testing.T) {
	sources := project(t, map[string]string{
		"api.h": "int one(int x);\nint two(int x);\n",
		"a.c":   "#include \"api.h\"\nstatic int help(int x) { return x; }\nint one(int x) { return help(x); }\n",
		"b.c":   "#include \"api.h\"\nstatic int help(int x) { return x + 1; }\nint two(int x) { return help(x); }\n"})
	r, _ := publishAll(t, sources, "api.h")
	var symbols []string
	for _, d := range r.Descriptions {
		for _, f := range d.Functions {
			if f.Facts.IsStatic {
				symbols = append(symbols, string(f.Facts.Symbol))
			}
		}
	}
	if len(symbols) != 2 || symbols[0] == symbols[1] {
		t.Errorf("the identities of the static functions: %v", symbols)
	}
	want, _ := findings(full(t, sources), nil)
	if got, _ := findings(published(t, r), r.Names); !slices.Equal(got, want) {
		t.Errorf("published %v, full %v", got, want)
	}
}

func TestPublicFunctionNeedsContracts(t *testing.T) {
	body := "#include \"api.h\"\nint f(int n, char *text, void (*done)(int)) { return n + !text + !done; }\n"
	for _, c := range []struct {
		header string
		wrong  bool
	}{
		{"int f(int n, char *text, void (*done)(int));", true},
		{"// @borrows(text)\nint f(int n, char *text, void (*done)(int));", false},
		{"// @frees(text)\nint f(int n, char *text, void (*done)(int));", false},
		{"// @moves(text)\nint f(int n, char *text, void (*done)(int));", false},
		{"// @adopts(text)\nint f(int n, char *text, void (*done)(int));", false},
	} {
		sources := project(t, map[string]string{"api.h": c.header + "\n", "a.c": body})
		if c.wrong {
			refused(t, sources, Options{Public: []string{"api.h"}}, "api.h:1", "parameter 2", "'text'", "'f'",
				"@borrows(text)", "@frees(text)", "@moves(text)", "@adopts(text)", "@owns(*text)")
		} else {
			publishAll(t, sources, "api.h")
		}
	}
	publishAll(t, project(t, map[string]string{"api.h": "// @owns(*out)\nvoid f(char **out);\n",
		"a.c": "#include <stdlib.h>\n#include \"api.h\"\nvoid f(char **out) { /* @mem r { free: free } */ *out = malloc(3); }\n"}), "api.h")
	publishAll(t, project(t, map[string]string{"api.h": "#include <stdarg.h>\nint f(int n, va_list rest);\n",
		"a.c": "#include \"api.h\"\nint f(int n, va_list rest) { return n + va_arg(rest, int); }\n"}), "api.h")
	// every parameter is named, not only the first
	refused(t, project(t, map[string]string{"api.h": "int f(char *a, int *b);\nint g(char c[]);\n",
		"a.c": "#include \"api.h\"\nint f(char *a, int *b) { return *a + *b; }\nint g(char c[]) { return *c; }\n"}),
		Options{Public: []string{"api.h"}}, "'a'", "'b'", "'c'")
}

func TestNotes(t *testing.T) {
	r, _ := publishAll(t, project(t, map[string]string{"api.h": "const char *version(void);\nint elsewhere(char *p);\n",
		"a.c": "#include \"api.h\"\nconst char *version(void) { return \"1\"; }\n"}), "api.h")
	notes := strings.Join(r.Notes, "\n")
	if !strings.Contains(notes, "'version' returns a pointer without @owns") || !strings.Contains(notes, "'elsewhere' is declared in api.h") {
		t.Errorf("the notes: %s", notes)
	}
}

func TestRefuses(t *testing.T) {
	cpp := project(t, map[string]string{"api.h": "int f(int);\n", "a.c": "#include \"api.h\"\nint f(int x) { return x; }\n",
		"b.cpp": "int g(int x) { return x; }\n"})
	refused(t, []Source{{Path: "b.cpp"}}, Options{}, "b.cpp", "only C")
	refused(t, []Source{{Path: "a.c", Args: []string{"-xc++"}}}, Options{}, "only C")
	refused(t, []Source{{Path: "a.c", Args: []string{"-x", "c++"}}}, Options{}, "only C")
	refused(t, cpp, Options{Public: []string{"missing.h"}}, "missing.h")
	if err := os.WriteFile("other.h", []byte("int f(int);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, cpp, Options{Public: []string{"other.h"}}, "none of the sources includes it")
	refused(t, project(t, map[string]string{"a.c": "__attribute__((overloadable)) int f(int x) { return x; }\n"}),
		Options{}, "'f'", "overloaded")
	refused(t, project(t, map[string]string{"in.h": "void vendor2(char *);\n", "a.c": "#include \"in.h\"\n#include <stdlib.h>\nvoid f(void) { /* @mem r { free: free } */ char *p = malloc(3); if (p) vendor2(p); }\n"}),
		Options{}, "'vendor2'", "in.h:1")
}

// A header of another library that the compiler finds as one of the system.
func TestSystemHeader(t *testing.T) {
	sources := project(t, map[string]string{"other/other.h": "void other_call(char *);\n",
		"a.c": "#include <other.h>\n#include <stdlib.h>\nvoid f(void) { /* @mem r { free: free } */ char *p = malloc(3); if (p) other_call(p); }\n"})
	sources[0].Args = []string{"-isystem", "other"}
	if _, texts := publishAll(t, sources); !strings.Contains(texts[0], `"other_call"`) {
		t.Error("the name of the other library is gone")
	}
}

// The search does not trust the rules: what a wrong rule leaves is found.
func TestSearchFindsWhatRulesLeave(t *testing.T) {
	for _, m := range []member{{"Label", "Name"}, {"Description", "File"}, {"Deref", "Var"}, {"Resource", "Link"}} {
		rule := rules[m]
		rules[m] = number // stays as it is
		sources := project(t, map[string]string{
			"in.h": "static inline int inner(int x) { return x; }\n",
			"a.c": "#include <stdlib.h>\n#include \"in.h\"\nstruct s { struct s *link; };\nint f(int x) {\n/* @mem res { free: free, link: link } */\n" +
				"struct s *p = malloc(sizeof *p); if (x) goto done; x = inner(2); done: if (p) p->link = 0; free(p); return x; }\n"})
		r, err := Describe(sources, Options{Tag: "lib"})
		if err == nil {
			_, err = r.Write()
		}
		rules[m] = rule
		if err == nil || !strings.Contains(err.Error(), "nothing was written") {
			t.Errorf("%v left as it is: %v", m, err)
		}
	}

	sources := project(t, secretFiles)
	r, _ := publishAll(t, sources, "include/vendor.h")
	for _, left := range []string{"secret_make", "secret text", "/secret/log.txt", "secret_a.c", "n1x", "unknown"} {
		if err := r.search.value(left, member{"Alloc", "Link"}); err == nil {
			t.Errorf("'%s' was not found", left)
		}
	}
}

func TestKey(t *testing.T) {
	h := newHider(known{taken: set{"n2": true}}, "lib")
	for _, c := range []struct{ in, out string }{
		{"c:a.c@12@F@f@p::next::~data", "n1::n3::~n4"},
		{"c:a.c@12@F@f@p[c:@i]::next", "n1[n5]::n3"},
		{"=lock", "=n6"}, {"*::next", "*::n3"}, {"", ""}, {"@const", "@const"}, {"rc:zero", "rc:zero"},
		{"a\x03b", "n7\x03n8"}, {"4", "#n9"}, {"p[]", "n10[]"},
	} {
		if got := h.key(c.in); got != c.out {
			t.Errorf("%q: %q, want %q", c.in, got, c.out)
		}
	}
}

func TestIdentity(t *testing.T) {
	h := newHider(known{public: set{"api": true}, defined: set{"inner": true}}, "lib")
	h.scope = scope{defined: set{"inner": true}}
	for _, c := range []struct{ in, out string }{
		{"c:@F@api", "c:@F@api"}, {"c:@F@inner", "c:@F@n1.lib"}, {"c:@F@api@param:p", "c:@F@api@param:n2"},
		{"c:@F@api@param:3", "c:@F@api@param:3"}, {"/x/a.c#c:a.c@F@s", "n3.lib"}, {"/x/a.c#c:a.c@F@s#block@77", "n3.lib#block@n4"}, {"", ""},
	} {
		if got := h.identity(c.in); got != c.out {
			t.Errorf("%q: %q, want %q", c.in, got, c.out)
		}
	}
	if got := h.function("inner::<block@7>"); got != "n1.lib::<block@7>" {
		t.Error(got)
	}
}

func TestConstants(t *testing.T) {
	h := newHider(known{}, "lib")
	text, n := func(s string) *string { return &s }, func(i int64) *int64 { return &i }
	constant := func(callee string, a ir.ConstantArgument) string {
		out, _ := json.Marshal(h.constant("c:@F@"+callee, a))
		return string(out)
	}
	for _, c := range []struct {
		callee string
		in     ir.ConstantArgument
		stays  bool
	}{
		{"fopen", ir.ConstantArgument{Position: 1, String: text("rb+")}, true},
		{"fopen", ir.ConstantArgument{Position: 1, String: text("secret")}, false},
		{"fopen", ir.ConstantArgument{Position: 0, String: text("r")}, false},
		{"other", ir.ConstantArgument{Position: 1, String: text("w")}, false},
		{"open", ir.ConstantArgument{Position: 1, Integer: n(577)}, true},
		{"open", ir.ConstantArgument{Position: 2, Integer: n(420)}, false},
		{"write", ir.ConstantArgument{Position: 0, Integer: n(1)}, true},
		{"write", ir.ConstantArgument{Position: 0, Integer: n(9)}, false},
		{"write", ir.ConstantArgument{Position: 2, Integer: n(1)}, false},
		{"fprintf", ir.ConstantArgument{Position: 0, Variable: "stderr"}, true},
		{"fprintf", ir.ConstantArgument{Position: 0, Variable: "secret_log"}, false},
		{"other", ir.ConstantArgument{Position: 0, Variable: "stderr"}, false},
	} {
		plain, _ := json.Marshal(c.in)
		if got := constant(c.callee, c.in); (got == string(plain)) != c.stays {
			t.Errorf("%s, %s: %s", c.callee, plain, got)
		}
	}
	if a, b := constant("f", ir.ConstantArgument{Integer: n(5)}), constant("f", ir.ConstantArgument{Integer: n(6)}); a == b {
		t.Error("two calls with different arguments are the same now")
	}
	wide := h.constant("c:@F@fopen", ir.ConstantArgument{Position: 1, String: text("r,ccs=UTF-8")})
	if wide.String == nil || *wide.String != "r" {
		t.Error("the mode before the comma")
	}
}

func TestPhrases(t *testing.T) {
	h := newHider(known{public: set{"api": true}}, "lib")
	for _, c := range []struct{ in, out string }{
		{"inline assembly", "inline assembly"},
		{"it is the result of 'api', which declares nothing about it. Declare `@owns` on 'api' if its caller has to release it",
			"it is the result of 'api', which declares nothing about it. Declare `@owns` on 'api' if its caller has to release it"},
		{"nothing here says who owns 'a['x']'", "nothing here says who owns 'n1'"},
		{"advisory (author note for AI review): ask the\nother team", "advisory (author note for AI review): n2"},
		{"something 'new'", "n3"},
	} {
		if got := h.text(text, member{}, c.in); got != c.out {
			t.Errorf("%q: %q, want %q", c.in, got, c.out)
		}
	}
}

func TestLex(t *testing.T) {
	got := lex("#include <sys/x.h>\n/* no */ int a = 0x1f; // nor this\nchar *s = \"it's \\\" b\"; char c = '\"'; int con\\\ntinued;")
	if want := []string{"int", "a", "char", "s", "char", "c", "int", "continued"}; !slices.Equal(got.names, want) {
		t.Errorf("names: %q", got.names)
	}
	if want := []string{"sys/x.h", `it's \" b`}; !slices.Equal(got.literals, want) {
		t.Errorf("literals: %q", got.literals)
	}
}

// No name of the sources in tests/c is left in a member that holds names, looking only at the text.
func TestNoNameRemains(t *testing.T) {
	needClang(t)
	formatWords := set{}
	for _, w := range strings.Fields("op how kind what sign effect contract code callee by msg why nonNullIn nonZeroIn") {
		formatWords[w] = true
	}
	hits := map[string]int{}
	for _, one := range annotated(t) {
		file := one.Path
		_, r, err := open([]Source{one}, false)
		if err != nil {
			t.Fatal(err)
		}
		texts, err := r.Write()
		if err != nil {
			t.Error(err)
			continue
		}
		source, _ := os.ReadFile(file)
		names := set{}
		for _, n := range lex(string(source)).names {
			names[n] = true
		}
		decoder := json.NewDecoder(bytes.NewReader(texts[0]))
		var d any
		if err := decoder.Decode(&d); err != nil {
			t.Fatal(err)
		}
		var walk func(v any, at string)
		walk = func(v any, at string) {
			switch v := v.(type) {
			case map[string]any:
				for k, x := range v {
					walk(x, k)
				}
			case []any:
				for _, x := range v {
					walk(x, at)
				}
			case string:
				for _, n := range anyName.FindAllString(strings.TrimPrefix(v, "c:@F@"), -1) {
					classLetter := at == "storage" && len(n) == 1
					if names[n] && !classLetter && n != "mask" && !r.search.kept[n] && !formatWords[at] {
						hits[filepath.Base(file)+" "+at+" "+n]++
					}
				}
			}
		}
		walk(d, "")
	}
	for hit := range hits {
		t.Error(hit)
	}
}
