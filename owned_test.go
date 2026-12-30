package main

import (
	"fmt"
	"strings"
	"testing"
)

// What a function declared `@owns` hands out has to be followed wherever it is put, and the functions
// that declare it have to hand out what they own.

const ownedPrelude = `#include <stdlib.h>
// @koichiro file
/* @mem m { alloc: malloc, free: free } */
struct in { char *f; };
struct h { char *f; struct in in; char *a[2]; };
// @owns(m)
char *make(void);
// @owns(m)
void *make_void(int n);
// @borrows(q)
int see(const char *q);
// @frees(q)
void eat(char *q);
// @owns(*q)
void fill(char **q);
// @owns(*q)
int fill_ok(char **q);
// @owns(q.f)
void fill_member(struct h *q);
// @owns(q[1])
void fill_element(char **q);
void any(char *q);
void any_all(char **q);
char *kept;
`

// ownedPlaces are ways to take the object over, and what names it then.
var ownedPlaces = []written{
	{"member_cond", "struct h s; s.f = n ? make() : make();", "s.f"},
	{"member_malloc", "struct h s; s.f = n ? malloc(4) : malloc(8);", "s.f"},
	{"member_comma", "struct h s; s.f = (n++, make());", "s.f"},
	{"member_stmt", "struct h s; s.f = ({ make(); });", "s.f"},
	{"member_deref", "struct h s, *h = &s; (*h).f = make();", "s.f"},
	{"init", "char *p = make();", "p"},
	{"assign", "char *p; p = make();", "p"},
	{"cast", "char *p = (char *)make_void(n);", "p"},
	{"void", "char *p = make_void(n);", "p"},
	{"comma", "char *p; p = (n++, make());", "p"},
	{"cond", "char *p = n ? make() : make();", "p"},
	{"stmt", "char *p = ({ make(); });", "p"},
	{"chain", "char *p, *t; t = p = make();", "p"},
	{"chain_other", "char *p, *t; t = p = make();", "t"},
	{"member", "struct h s; s.f = make();", "s.f"},
	{"nested", "struct h s; s.in.f = make();", "s.in.f"},
	{"list", "struct h s = { make() };", "s.f"},
	{"designated", "struct h s = { .f = make() };", "s.f"},
	{"element", "char *a[2]; a[1] = make();", "a[1]"},
	{"array_list", "char *a[2] = { make(), 0 };", "a[0]"},
	{"arrow", "struct h s, *h = &s; h->f = make();", "h->f"},
	{"slot", "char *p, **pp = &p; *pp = make();", "p"},
	{"slot_read", "char *p, **pp = &p; *pp = make();", "*pp"},
	{"tested", "char *p; if ((p = make()) == NULL) return 0;", "p"},
	{"tested_not", "char *p; if (!(p = make())) return 0;", "p"},
	{"null_left", "char *p = make(); if (NULL == p) return 0;", "p"},
	{"branches", "char *p; if (n) p = make(); else p = make();", "p"},
	{"pointer", "\n  // @calls(make)\n  char *(*mk)(void) = make;\n  char *p = mk();", "p"},
	{"deref_call", "char *p = (*make)();", "p"},
	{"paren_call", "char *p = (make)();", "p"},
	{"out", "char *p; fill(&p);", "p"},
	{"out_null", "char *p = 0; fill(&p);", "p"},
	{"out_var", "char *p, **pp = &p; fill(pp);", "p"},
	{"out_member", "struct h s; fill(&s.f);", "s.f"},
	{"out_nested", "struct h s; fill(&s.in.f);", "s.in.f"},
	{"out_element", "char *a[2]; fill(&a[1]);", "a[1]"},
	{"out_array", "char *a[2]; fill(a);", "a[0]"},
	{"out_result", "char *p; x = fill_ok(&p);", "p"},
	{"out_cast", "void *p; fill((char **)&p);", "((char *)p)"},
	{"out_test", "char *p; if (fill_ok(&p)) x = 1;", "p"},
	{"part", "struct h s; fill_member(&s);", "s.f"},
	{"part_var", "struct h s, *h = &s; fill_member(h);", "s.f"},
	{"part_arrow", "struct h s, *h = &s; fill_member(h);", "h->f"},
	{"slot_element", "char *a[2]; fill_element(a);", "a[1]"},
	{"slot_member", "struct h s; fill_element(s.a);", "s.a[1]"},
}

// ownedSequels are what happens to the object `@` then.
var ownedSequels = []sequence{
	{"nothing", "", "", true},
	{"use", "", "x = *@;", true},
	{"free", "", "free(@);", false},
	{"use_free", "", "x = *@; free(@);", false},
	{"use_after", "", "free(@); x = *@;", true},
	{"twice", "", "free(@); free(@);", true},
	{"eaten", "", "eat(@);", false},
	{"eaten_free", "", "eat(@); free(@);", true},
	{"lent", "", "see(@);", true},
	{"lent_free", "", "see(@); free(@);", false},
	{"one_side", "", "if (n) free(@);", true},
	{"guarded", "", "if (@) free(@);", false},
	{"unknown", "", "any(@);", true},
	{"copied", "", "char *u = @; free(u);", false},
	{"copied_twice", "", "char *u = @; free(u); free(@);", true},
	{"nulled", "", "@ = 0;", true},
	{"again", "", "@ = make(); free(@);", true},
	{"returns", "", "if (n) return 1; free(@);", true},
}

// ownedDirect are results that nothing names, and loops.
var ownedDirect = []sequence{
	{"turns_passed_on", "", "char *p = make(); while (n--) any(p); free(p);", true},
	{"turns_passed_on_new", "", "char *b = NULL; while (n--) { any(b); free(b); b = make(); } free(b);", true},
	{"turns_grown", "", "char *b = NULL, *p; do { p = realloc(b, 9); if (!p) { free(b); return 0; } b = p; } while (n--); free(b);", false},
	{"turns_grown_lost", "", "char *b = NULL, *p; do { p = realloc(b, 9); if (!p) { free(b); return 0; } b = p; } while (n--);", true},
	{"grown_from_null", "", "char *b = NULL; char *p = realloc(b, 9); if (!p) return 0; free(p);", false},
	{"grown_from_null_lost", "", "char *b = NULL; char *p = realloc(b, 9); if (!p) return 0; x = *p;", true},
	{"one_turn", "", "char *q = NULL; int i; for (i = 0; i < 1; i++) { char *p = make(); q = p; } free(q);", false},
	{"one_turn_leak", "", "char *q = NULL; for (int i = 0; i < 1; i++) q = make();", true},
	{"one_turn_not", "", "char *q = NULL; for (int i = 0; i < 1; i++) { q = make(); if (n-- > 0) i--; } free(q);", true},
	{"one_turn_address", "", "char *q = NULL; int i, *at = &i; for (i = 0; i < 1; i++) { q = make(); if (n-- > 0) *at = -1; } free(q);", true},
	{"two_turns", "", "char *q = NULL; for (int i = 0; i < 2; i++) q = make(); free(q);", true},
	{"turns_var_made_lost", "", "char *v = NULL; while (n--) v = make(); free(v);", true},
	{"turns_var_made_kept", "", "char *v = NULL; while (n--) { free(v); v = make(); } free(v);", false},
	{"turns_var_made_each", "", "char *v = NULL; while (n--) { v = make(); free(v); }", false},
	{"turns_var_made_end_only", "", "char *v = NULL; while (n--) { free(v); v = make(); }", true},
	{"turns_var_made_once", "", "char *v = NULL; for (int i = 0; i < n; i++) { v = make(); break; } free(v);", false},
	{"turns_var_made_twice", "", "char *v = NULL; while (n--) { v = make(); free(v); } free(v);", true},
	{"turns_var_made_nulled", "", "char *v = NULL; while (n--) { v = make(); free(v); v = NULL; } free(v);", false},
	{"turns_var_new_lost", "", "char *v = NULL; while (n--) v = malloc(4); free(v);", true},
	{"turns_var_new_kept", "", "char *v = NULL; while (n--) { free(v); v = malloc(4); } free(v);", false},
	{"turns_var_new_each", "", "char *v = NULL; while (n--) { v = malloc(4); free(v); }", false},
	{"turns_var_new_end_only", "", "char *v = NULL; while (n--) { free(v); v = malloc(4); }", true},
	{"turns_var_new_once", "", "char *v = NULL; for (int i = 0; i < n; i++) { v = malloc(4); break; } free(v);", false},
	{"turns_var_new_twice", "", "char *v = NULL; while (n--) { v = malloc(4); free(v); } free(v);", true},
	{"turns_var_new_nulled", "", "char *v = NULL; while (n--) { v = malloc(4); free(v); v = NULL; } free(v);", false},
	{"turns_member_made_lost", "", "struct h s; s.f = NULL; while (n--) s.f = make(); free(s.f);", true},
	{"turns_member_made_kept", "", "struct h s; s.f = NULL; while (n--) { free(s.f); s.f = make(); } free(s.f);", false},
	{"turns_member_made_each", "", "struct h s; s.f = NULL; while (n--) { s.f = make(); free(s.f); }", false},
	{"turns_member_made_end_only", "", "struct h s; s.f = NULL; while (n--) { free(s.f); s.f = make(); }", true},
	{"turns_member_made_once", "", "struct h s; s.f = NULL; for (int i = 0; i < n; i++) { s.f = make(); break; } free(s.f);", false},
	{"turns_member_made_twice", "", "struct h s; s.f = NULL; while (n--) { s.f = make(); free(s.f); } free(s.f);", true},
	{"turns_member_made_nulled", "", "struct h s; s.f = NULL; while (n--) { s.f = make(); free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_member_new_lost", "", "struct h s; s.f = NULL; while (n--) s.f = malloc(4); free(s.f);", true},
	{"turns_member_new_kept", "", "struct h s; s.f = NULL; while (n--) { free(s.f); s.f = malloc(4); } free(s.f);", false},
	{"turns_member_new_each", "", "struct h s; s.f = NULL; while (n--) { s.f = malloc(4); free(s.f); }", false},
	{"turns_member_new_end_only", "", "struct h s; s.f = NULL; while (n--) { free(s.f); s.f = malloc(4); }", true},
	{"turns_member_new_once", "", "struct h s; s.f = NULL; for (int i = 0; i < n; i++) { s.f = malloc(4); break; } free(s.f);", false},
	{"turns_member_new_twice", "", "struct h s; s.f = NULL; while (n--) { s.f = malloc(4); free(s.f); } free(s.f);", true},
	{"turns_member_new_nulled", "", "struct h s; s.f = NULL; while (n--) { s.f = malloc(4); free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_zeroed_made_lost", "", "struct h s = { 0 }; while (n--) s.f = make(); free(s.f);", true},
	{"turns_zeroed_made_kept", "", "struct h s = { 0 }; while (n--) { free(s.f); s.f = make(); } free(s.f);", false},
	{"turns_zeroed_made_each", "", "struct h s = { 0 }; while (n--) { s.f = make(); free(s.f); }", false},
	{"turns_zeroed_made_end_only", "", "struct h s = { 0 }; while (n--) { free(s.f); s.f = make(); }", true},
	{"turns_zeroed_made_once", "", "struct h s = { 0 }; for (int i = 0; i < n; i++) { s.f = make(); break; } free(s.f);", false},
	{"turns_zeroed_made_twice", "", "struct h s = { 0 }; while (n--) { s.f = make(); free(s.f); } free(s.f);", true},
	{"turns_zeroed_made_nulled", "", "struct h s = { 0 }; while (n--) { s.f = make(); free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_zeroed_new_lost", "", "struct h s = { 0 }; while (n--) s.f = malloc(4); free(s.f);", true},
	{"turns_zeroed_new_kept", "", "struct h s = { 0 }; while (n--) { free(s.f); s.f = malloc(4); } free(s.f);", false},
	{"turns_zeroed_new_each", "", "struct h s = { 0 }; while (n--) { s.f = malloc(4); free(s.f); }", false},
	{"turns_zeroed_new_end_only", "", "struct h s = { 0 }; while (n--) { free(s.f); s.f = malloc(4); }", true},
	{"turns_zeroed_new_once", "", "struct h s = { 0 }; for (int i = 0; i < n; i++) { s.f = malloc(4); break; } free(s.f);", false},
	{"turns_zeroed_new_twice", "", "struct h s = { 0 }; while (n--) { s.f = malloc(4); free(s.f); } free(s.f);", true},
	{"turns_zeroed_new_nulled", "", "struct h s = { 0 }; while (n--) { s.f = malloc(4); free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_through_made_lost", "", "struct h s; s.f = NULL; while (n--) { char *t = make(); s.f = t; } free(s.f);", true},
	{"turns_through_made_kept", "", "struct h s; s.f = NULL; while (n--) { free(s.f); { char *t = make(); s.f = t; } } free(s.f);", false},
	{"turns_through_made_each", "", "struct h s; s.f = NULL; while (n--) { { char *t = make(); s.f = t; } free(s.f); }", false},
	{"turns_through_made_end_only", "", "struct h s; s.f = NULL; while (n--) { free(s.f); { char *t = make(); s.f = t; } }", true},
	{"turns_through_made_once", "", "struct h s; s.f = NULL; for (int i = 0; i < n; i++) { { char *t = make(); s.f = t; } break; } free(s.f);", false},
	{"turns_through_made_twice", "", "struct h s; s.f = NULL; while (n--) { { char *t = make(); s.f = t; } free(s.f); } free(s.f);", true},
	{"turns_through_made_nulled", "", "struct h s; s.f = NULL; while (n--) { { char *t = make(); s.f = t; } free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_through_new_lost", "", "struct h s; s.f = NULL; while (n--) { char *t = malloc(4); s.f = t; } free(s.f);", true},
	{"turns_through_new_kept", "", "struct h s; s.f = NULL; while (n--) { free(s.f); { char *t = malloc(4); s.f = t; } } free(s.f);", false},
	{"turns_through_new_each", "", "struct h s; s.f = NULL; while (n--) { { char *t = malloc(4); s.f = t; } free(s.f); }", false},
	{"turns_through_new_end_only", "", "struct h s; s.f = NULL; while (n--) { free(s.f); { char *t = malloc(4); s.f = t; } }", true},
	{"turns_through_new_once", "", "struct h s; s.f = NULL; for (int i = 0; i < n; i++) { { char *t = malloc(4); s.f = t; } break; } free(s.f);", false},
	{"turns_through_new_twice", "", "struct h s; s.f = NULL; while (n--) { { char *t = malloc(4); s.f = t; } free(s.f); } free(s.f);", true},
	{"turns_through_new_nulled", "", "struct h s; s.f = NULL; while (n--) { { char *t = malloc(4); s.f = t; } free(s.f); s.f = NULL; } free(s.f);", false},
	{"turns_array_made_lost", "", "char *a[2] = { 0 }; while (n--) a[1] = make(); free(a[1]);", true},
	{"turns_array_made_kept", "", "char *a[2] = { 0 }; while (n--) { free(a[1]); a[1] = make(); } free(a[1]);", false},
	{"turns_array_made_each", "", "char *a[2] = { 0 }; while (n--) { a[1] = make(); free(a[1]); }", false},
	{"turns_array_made_end_only", "", "char *a[2] = { 0 }; while (n--) { free(a[1]); a[1] = make(); }", true},
	{"turns_array_made_once", "", "char *a[2] = { 0 }; for (int i = 0; i < n; i++) { a[1] = make(); break; } free(a[1]);", false},
	{"turns_array_made_twice", "", "char *a[2] = { 0 }; while (n--) { a[1] = make(); free(a[1]); } free(a[1]);", true},
	{"turns_array_made_nulled", "", "char *a[2] = { 0 }; while (n--) { a[1] = make(); free(a[1]); a[1] = NULL; } free(a[1]);", false},
	{"turns_array_new_lost", "", "char *a[2] = { 0 }; while (n--) a[1] = malloc(4); free(a[1]);", true},
	{"turns_array_new_kept", "", "char *a[2] = { 0 }; while (n--) { free(a[1]); a[1] = malloc(4); } free(a[1]);", false},
	{"turns_array_new_each", "", "char *a[2] = { 0 }; while (n--) { a[1] = malloc(4); free(a[1]); }", false},
	{"turns_array_new_end_only", "", "char *a[2] = { 0 }; while (n--) { free(a[1]); a[1] = malloc(4); }", true},
	{"turns_array_new_once", "", "char *a[2] = { 0 }; for (int i = 0; i < n; i++) { a[1] = malloc(4); break; } free(a[1]);", false},
	{"turns_array_new_twice", "", "char *a[2] = { 0 }; while (n--) { a[1] = malloc(4); free(a[1]); } free(a[1]);", true},
	{"turns_array_new_nulled", "", "char *a[2] = { 0 }; while (n--) { a[1] = malloc(4); free(a[1]); a[1] = NULL; } free(a[1]);", false},
	{"turns_two_names", "", "char *p, *q = NULL; while (n--) { p = make(); free(q); q = p; } free(q);", false},
	{"turns_two_names_lost", "", "char *p, *q = NULL; while (n--) { p = make(); q = p; } free(q);", true},
	{"pass_array_released", "", "char *a[2]; char *p = malloc(4); free(p); a[1] = p; any_all(a);", true},
	{"pass_array_released_after", "", "char *a[2]; a[1] = malloc(4); free(a[1]); any_all(a);", true},
	{"pass_array_released_alias", "", "char *a[2]; char *p = malloc(4); a[1] = p; free(p); any_all(a);", true},
	{"pass_array_nulled", "", "char *a[2] = { 0 }; a[1] = malloc(4); free(a[1]); a[1] = NULL; any_all(a);", false},
	{"turns_previous", "", "char *p = NULL, *c = malloc(4); while (n--) { free(p); p = c; c = malloc(4); } free(p); free(c);", false},
	{"turns_previous_both", "", "char *p = malloc(4), *c = malloc(4); while (n--) { free(p); p = c; c = malloc(4); } free(p); free(c);", false},
	{"turns_previous_lost", "", "char *p = NULL, *c = malloc(4); while (n--) { p = c; c = malloc(4); } free(p); free(c);", true},
	{"turns_previous_end", "", "char *p = malloc(4), *c = malloc(4); while (n--) { free(p); p = c; c = malloc(4); } free(p);", true},
	{"turns_previous_twice", "", "char *p = NULL, *c = malloc(4); while (n--) { p = c; c = malloc(4); free(p); } free(c); free(p);", true},
	{"turns_swap", "", "char *p = malloc(4), *q = malloc(4); while (n--) { char *t = p; p = q; q = t; } free(p); free(q);", false},
	{"turns_swap_lost", "", "char *p = malloc(4), *q = malloc(4); while (n--) { char *t = p; p = q; q = t; } free(p);", true},
	{"turns_replace", "", "char *o, *p = malloc(4); while (n--) { o = p; p = malloc(4); free(o); } free(p);", false},
	{"turns_three", "", "char *p = make(), *q = make(), *t; for (; n; n--) { t = make(); free(p); p = q; q = t; } free(p); free(q);", false},
	{"turns_three_use", "", "char *p = make(), *q = make(), *t; for (; n; n--) { t = make(); free(p); x = *p; p = q; q = t; } free(p); free(q);", true},
	{"loop_refill", "", "char *p = make(); while (p) { free(p); p = make(); }", false},
	{"loop_refill_lost", "", "char *p = make(); while (p) { p = make(); }", true},
	{"loop_refill_break", "", "char *p = make(); while (p) { if (n) break; free(p); p = make(); }", true},
	{"loop_for_break", "", "char *p; for (p = make(); p != NULL; p = make()) { if (n) { free(p); break; } free(p); }", false},
	{"loop_for_lost", "", "for (char *p = make(); p; p = make()) x++;", true},
	{"loop_for_after", "", "char *p; for (p = make(); p; p = make()) free(p); x = *p;", false},
	{"compare_drop", "", "x = make() == 0;", true},
	{"compare_init", "", "int y = make() != 0; x = y;", true},
	{"compare_return", "", "return make() != 0;", true},
	{"and_init", "", "int y = n && make(); x = y;", true},
	{"not_drop", "", "x = !make();", true},
	{"compare_argument", "", "x = abs(make() == 0);", true},
	{"param_member", "", "extern void add(struct h *h); struct h s; s.f = 0; add(&s);", false},
	{"dropped", "", "make();", true},
	{"dropped_void", "", "(void)make();", true},
	{"to_borrow", "", "see(make());", true},
	{"to_free", "", "free(make());", false},
	{"to_eat", "", "eat(make());", false},
	{"to_unknown", "", "any(make());", true},
	{"nested_borrow", "", "x = see(make()) + 1;", true},
	{"deref", "", "x = *make();", true},
	{"index", "", "x = make()[1];", true},
	{"cond_drop", "", "if (make()) x = 1;", true},
	{"and_drop", "", "x = n && make();", true},
	{"cond_eat", "", "eat(n ? make() : 0);", false},
	{"loop_lost", "", "char *p = 0; while (n--) p = make(); free(p);", true},
	{"loop", "", "while (n--) { char *p = make(); free(p); }", false},
	{"loop_cond", "", "char *p; while ((p = make())) free(p);", false},
	{"loop_for", "", "for (char *p = make(); p; p = make()) free(p);", false},
	{"loop_break", "", "char *p; while ((p = make())) { if (n) break; free(p); }", true},
	{"plus", "", "char *p = make() + 1; x = *p;", true},
	{"comma_drop", "", "make(), x = 1;", true},
	{"overwritten", "", "char *p = make(); p = make(); free(p);", true},
	{"static_kept", "", "static char *k; k = make();", true},
	{"fill_twice", "", "char *p; fill(&p); fill(&p); free(p);", true},
}

// ownedResults are bodies of a function whose result is declared `@owns`.
var ownedResults = []sequence{
	{"malloc", "", "return malloc(4);", false},
	{"var", "", "char *p = malloc(4); return p;", false},
	{"hands_on", "", "return make();", false},
	{"tested", "", "char *p = malloc(4); if (!p) return NULL; return p;", false},
	{"cond", "", "return n ? malloc(4) : NULL;", false},
	{"cast", "", "return (char *)malloc(4);", false},
	{"comma", "", "return (n++, malloc(4));", false},
	{"stmt", "", "return ({ char *p = malloc(4); p; });", false},
	{"freed", "", "char *p = malloc(4); free(p); return p;", true},
	{"lost", "", "char *p = malloc(4); char *q = malloc(4); return p;", true},
	{"member", "", "struct h s; s.f = malloc(4); return s.f;", false},
	{"from_out", "", "char *p; fill(&p); return p;", false},
	{"param", "", "return arg;", true},
	{"param_plus", "", "return arg + 1;", true},
	{"literal", "", "return \"x\";", true},
	{"local", "", "char b[4]; return b;", true},
	{"interior", "", "char *p = malloc(4); return p + 1;", true},
	{"static", "", "static char b[4]; return b;", true},
	{"freed_side", "", "char *p = malloc(4); if (n) free(p); return p;", true},
	{"alias", "", "char *p = malloc(4); char *q = p; return q;", false},
	{"cond_param", "", "return n ? arg : malloc(4);", true},
	{"null", "", "return NULL;", false},
	{"realloc", "", "char *p = malloc(4); char *q = realloc(p, 8); if (!q) { free(p); return NULL; } return q;", false},
}

// ownedHandedOut are bodies of a function that declares `@owns(*q)`.
var ownedHandedOut = []sequence{
	{"twice", "", "*q = malloc(4); *q = malloc(4);", true},
	{"twice_made", "", "*q = make(); *q = make();", true},
	{"twice_index", "", "q[0] = make(); q[0] = make();", true},
	{"twice_var", "", "char *p = malloc(4); *q = p; p = malloc(4); *q = p;", true},
	{"twice_on_one_way", "", "*q = make(); if (n) *q = make();", true},
	{"twice_released", "", "*q = make(); if (n) { free(*q); *q = make(); }", false},
	{"twice_tested", "", "*q = make(); if (!*q) *q = make();", false},
	{"twice_null", "", "*q = NULL; *q = make();", false},
	{"either", "", "if (n) *q = make(); else *q = malloc(4);", false},
	{"left_null", "", "*q = make(); if (n) { free(*q); *q = NULL; return 1; }", false},
	{"nulled", "", "*q = make(); *q = NULL;", true},
	{"used", "", "*q = make(); if (!*q) return 1; **q = 0;", false},
	{"loop", "", "while (n--) *q = make();", true},
	{"released_var", "", "char *p = malloc(4); *q = p; free(p);", true},
	{"malloc", "", "*q = malloc(4);", false},
	{"var", "", "char *p = malloc(4); *q = p;", false},
	{"freed", "", "*q = malloc(4); free(*q);", true},
	{"hands_on", "", "fill(q);", false},
	{"index", "", "q[0] = malloc(4);", false},
	{"made", "", "*q = make();", false},
	{"param", "", "*q = arg;", true},
	{"freed_before", "", "char *p = malloc(4); free(p); *q = p;", true},
	{"cond", "", "*q = n ? malloc(4) : malloc(8);", false},
}

// ownedByCaller put the object into something of the caller.
var ownedByCaller = []sequence{
	{"arrow", "", "h->f = make();", false},
	{"nested", "", "h->in.f = make();", false},
	{"cond", "", "h->f = n ? make() : 0;", false},
	{"comma", "", "h->f = (n++, make());", false},
	{"malloc_cond", "", "h->f = n ? malloc(4) : 0;", false},
	{"out", "", "fill(&h->f);", false},
	{"part", "", "fill_member(h);", false},
	{"element", "", "h->a[1] = make();", false},
	{"stmt", "", "h->f = ({ make(); });", false},
}

func TestOwnedResults(t *testing.T) {
	needFrontEnd(t)
	var b strings.Builder
	var list []combination
	b.WriteString(ownedPrelude)
	line := strings.Count(ownedPrelude, "\n") + 1
	faults := map[string]bool{}
	add := func(name, text string, fault bool) {
		faults[name] = fault
		b.WriteString(text + "\n")
		n := strings.Count(text, "\n") + 1
		list = append(list, combination{name: name, first: line, last: line + n - 1})
		line += n
	}
	for _, place := range ownedPlaces {
		for _, next := range ownedSequels {
			if strings.HasPrefix(place.text, "(") && strings.HasPrefix(next.text, "@ =") {
				continue // a cast cannot be assigned to
			}
			name := place.name + "__" + next.name
			add(name, fmt.Sprintf("int %s(int n) { int x = 0; %s %s return x; }", name, place.setup, strings.ReplaceAll(next.text, "@", place.text)), next.fault)
		}
	}
	for _, s := range ownedDirect {
		add("direct__"+s.name, fmt.Sprintf("int direct__%s(int n) { int x = 0; %s return x; }", s.name, s.text), s.fault)
	}
	for _, s := range ownedByCaller {
		add("caller__"+s.name, fmt.Sprintf("int caller__%s(struct h *h, int n) { int x = 0; %s return x; }", s.name, s.text), s.fault)
	}
	for _, s := range ownedResults {
		add("result__"+s.name, fmt.Sprintf("// @owns(m)\nchar *result__%s(char *arg, int n) { %s }", s.name, s.text), s.fault)
	}
	for _, s := range ownedHandedOut {
		add("handed__"+s.name, fmt.Sprintf("// @owns(*q)\nint handed__%s(char **q, char *arg, int n) { int x = 0; %s return x; }", s.name, s.text), s.fault)
	}
	compare(t, "owned", b.String(), list, func(name string) bool { return faults[name] })
}
