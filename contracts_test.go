package main

import (
	"fmt"
	"strings"
	"testing"
)

// What a contract says about a parameter or a part of it has to hold however the function is called and
// however its body is written: each contract in each form is combined with each argument, each way of
// going on, each place in the control flow and each body.

const contractPrelude = `#include <stdlib.h>
// @koichiro file
/* @mem m { alloc: malloc, free: free } */
struct in { char *f; };
struct h { char *f; struct in in; char *a[2]; };
char *kept;
// @frees(q)
void eat(char *q);
// @borrows(q)
int see(char *q);
void any(char *q);
`

type contractForm struct {
	name, about, param string
	arguments          []written
}

var contractForms = []contractForm{
	{"name", "q", "char *q", []written{
		{"plain", "", "p"},
		{"cast", "", "(char *)(void *)p"},
		{"alias", "char *t = p;", "t"},
		{"member", "struct h s; s.f = p;", "s.f"},
		{"element", "char *a[2]; a[1] = p;", "a[1]"},
		{"comma", "", "(n++, p)"},
		{"cond", "", "(n ? p : p)"},
		{"slot", "char **pp = &p;", "*pp"},
		{"stmt", "", "({ p; })"},
	}},
	{"deref", "*q", "char **q", []written{
		{"address", "", "&p"},
		{"variable", "char **pp = &p;", "pp"},
		{"member", "struct h s; s.f = p;", "&s.f"},
		{"element", "char *a[2]; a[0] = p;", "&a[0]"},
		{"array", "char *a[2]; a[0] = p;", "a"},
		{"cast", "", "(char **)(void *)&p"},
		{"comma", "", "(n++, &p)"},
	}},
	{"member", "q.f", "struct h *q", []written{
		{"address", "struct h s; s.f = p;", "&s"},
		{"variable", "struct h s, *h = &s; s.f = p;", "h"},
		{"arrow", "struct h s, *h = &s; h->f = p;", "h"},
		{"list", "struct h s = { p };", "&s"},
		{"copied", "struct h r, s; r.f = p; s = r;", "&s"},
		{"cast", "struct h s; s.f = p;", "(struct h *)(void *)&s"},
		{"array", "struct h s[1]; s[0].f = p;", "s"},
	}},
	{"value", "q.f", "struct h q", []written{
		{"plain", "struct h s; s.f = p;", "s"},
		{"list", "struct h s = { p };", "s"},
		{"literal", "", "(struct h){ p }"},
		{"deref", "struct h s, *h = &s; s.f = p;", "*h"},
	}},
	{"nested", "q.in.f", "struct h *q", []written{
		{"address", "struct h s; s.in.f = p;", "&s"},
		{"variable", "struct h s, *h = &s; h->in.f = p;", "h"},
	}},
	{"index", "q[1]", "char **q", []written{
		{"array", "char *a[2]; a[1] = p;", "a"},
		{"list", "char *a[2] = { 0, p };", "a"},
		{"member", "struct h s; s.a[1] = p;", "s.a"},
	}},
}

// contractSequels are what follows the call; the contracts under which that is right come last.
var contractSequels = []struct{ name, text, right string }{
	{"nothing", "", "frees moves adopts"},
	{"use", "x = *p;", "adopts"},
	{"free", "free(p);", "borrows"},
	{"use_free", "x = *p; free(p);", "borrows"},
	{"again", "CALL", ""},
	{"again_free", "CALL free(p);", "borrows"},
}

// contractFlows are ways to reach the call, for the contracts that end the ownership.
var contractFlows = []sequence{
	{"both", "", "if (n) CALL else CALL", false},
	{"other_frees", "", "if (n) CALL else free(p);", false},
	{"one_side", "", "if (n) CALL", true},
	{"returns", "", "if (n) { CALL return 1; } free(p);", false},
	{"then_again", "", "if (n) CALL CALL", true},
	{"then_free", "", "if (n) CALL free(p);", true},
	{"cases", "", "switch (n) { case 1: CALL break; case 2: CALL break; default: free(p); }", false},
	{"case_left", "", "switch (n) { case 1: CALL break; case 2: break; default: free(p); }", true},
	{"fallthrough", "", "switch (n) { case 1: CALL case 2: CALL break; default: free(p); }", true},
	{"loop", "", "while (n--) CALL", true},
	{"loop_break", "", "for (;;) { CALL break; }", false},
	{"do_once", "", "do { CALL } while (0);", false},
	{"goto_out", "", "if (n) goto out; free(p); return 0; out: CALL", false},
	{"nulled", "", "CALL p = 0; free(p);", false},
	{"renewed", "", "CALL p = malloc(4); free(p);", false},
	{"renewed_lost", "", "CALL p = malloc(4); if (!p) return 0;", true},
	{"and_value", "", "if (n && (x = 1)) CALL else CALL", false},
}

// contractParts are the forms of a contract as the body of the function reads them.
var contractParts = []struct{ name, about, param, text string }{
	{"name", "q", "char *q", "q"},
	{"deref", "*q", "char **q", "*q"},
	{"member", "q.f", "struct h *q", "q->f"},
	{"value", "q.f", "struct h q", "q.f"},
	{"nested", "q.in.f", "struct h *q", "q->in.f"},
	{"index", "q[1]", "char **q", "q[1]"},
	{"deref_index", "*q", "char **q", "q[0]"},
	{"member_deref", "q.f", "struct h *q", "(*q).f"},
	{"arrow", "q->f", "struct h *q", "q->f"},
	{"member_index", "q.a[1]", "struct h *q", "q->a[1]"},
}

// contractBodies are bodies for `@`, and whether they break `@frees` or `@borrows`.
var contractBodies = []struct {
	name, text     string
	frees, borrows bool
}{
	{"nothing", "", true, false},
	{"frees", "free(@);", false, true},
	{"hands_on", "eat(@);", false, true},
	{"twice", "free(@); free(@);", true, true},
	{"use", "x = *@;", true, false},
	{"use_after", "free(@); x = *@;", true, true},
	{"one_side", "if (n) free(@);", true, true},
	{"both", "if (n) free(@); else eat(@);", false, true},
	{"alias", "char *t = @; free(t);", false, true},
	{"alias_use", "char *t = @; free(@); x = *t;", true, true},
	{"lends", "see(@); free(@);", false, true},
	{"lends_after", "free(@); see(@);", true, true},
	{"returns", "if (n) return 1; free(@);", true, true},
	{"null_test", "if (!@) return 0; free(@);", false, true},
	{"null_left", "if (NULL == @) return 0; free(@);", false, true},
	{"cond", "free(n ? @ : @);", false, true},
	{"plus_use", "free(@); x = *(@ + 1);", true, true},
	{"cast", "free((void *)@);", false, true},
	{"lend", "see(@);", true, false},
	{"stored_plus", "kept = @ + 4;", true, true},
	{"stored_cond", "kept = n ? @ : 0;", true, true},
	{"stored_other", "kept = n ? 0 : @;", true, true},
	{"stored_comma", "kept = (n++, @);", true, true},
	{"stored_stmt", "kept = ({ @; });", true, true},
	{"stored_member", "static struct h s; s.f = @;", true, true},
	{"stored_chain", "char *t; kept = t = @;", true, true},
	{"local_only", "char *t[2]; t[0] = @; free(t[0]);", false, true},
	{"unknown_plus", "any(@ + 4);", true, true},
	{"unknown_cond", "any(n ? @ : 0);", true, true},
	{"stored", "kept = @;", true, true},
	{"alias_unknown", "char *t = @; any(t);", true, true},
	{"alias_stored", "char *t = @; kept = t;", true, true},
	{"null_other", "if (@ != NULL) free(@);", false, true},
	{"nulled", "if (@) { free(@); @ = NULL; }", false, true},
	{"unknown", "any(@);", true, true},
	{"stmt", "({ free(@); });", false, true},
	{"comma", "(void)(n++, free(@));", false, true},
	{"loop", "while (n--) free(@);", true, true},
	{"goto_out", "if (n) goto out; x = 1; out: free(@);", false, true},
}

func TestContracts(t *testing.T) {
	needFrontEnd(t)
	for _, contract := range []string{"frees", "moves", "borrows", "adopts"} {
		t.Run(contract, func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			var list []combination
			b.WriteString(contractPrelude)
			line := strings.Count(contractPrelude, "\n") + 1
			faults := map[string]bool{}
			add := func(name, head, body string, fault bool) {
				if faults[name] = fault; head != "" {
					head += "\n"
				}
				text := head + body + "\n"
				b.WriteString(text)
				n := strings.Count(text, "\n")
				list = append(list, combination{name: name, first: line, last: line + n - 1})
				line += n
			}
			calling := func(name, setup, rest string, fault bool) {
				add(name, "", fmt.Sprintf("int %s(int n) { int x = 0; char *p = malloc(64); if (!p) return 0; %s %s return x; }", name, setup, rest), fault)
			}
			for _, form := range contractForms {
				callee := contract + "_" + form.name
				declared := fmt.Sprintf("// @%s(%s)\nvoid %s(%s);\n", contract, form.about, callee, form.param)
				b.WriteString(declared)
				line += strings.Count(declared, "\n")
				for i, arg := range form.arguments {
					call := callee + "(" + arg.text + ");"
					for _, next := range contractSequels {
						if contract == "adopts" && strings.HasPrefix(next.name, "again") {
							continue
						}
						right := strings.Contains(" "+next.right+" ", " "+contract+" ")
						calling(form.name+"__"+arg.name+"__"+next.name, arg.setup, call+" "+strings.ReplaceAll(next.text, "CALL", call), !right)
					}
					calling(form.name+"__"+arg.name+"__after_free", arg.setup, "free(p); "+call, true)
					if i == 0 && contract != "borrows" {
						for _, flow := range contractFlows {
							calling(form.name+"__flow__"+flow.name, arg.setup, strings.ReplaceAll(flow.text, "CALL", call), flow.fault)
						}
					}
				}
			}
			if contract == "frees" || contract == "borrows" {
				for _, part := range contractParts {
					for _, body := range contractBodies {
						name, fault := "body__"+part.name+"__"+body.name, body.borrows
						if contract == "frees" {
							fault = body.frees
						}
						add(name, fmt.Sprintf("// @%s(%s)", contract, part.about), fmt.Sprintf("int %s(%s, int n) { int x = 0; %s return x; }",
							name, part.param, strings.ReplaceAll(body.text, "@", "("+part.text+")")), fault)
					}
				}
			}
			compare(t, "contracts_"+contract, b.String(), list, func(name string) bool { return faults[name] })
		})
	}
}
