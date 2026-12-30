package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The expressions of C, tried in combination. Every way to write a pointer into an allocated object
// is put into every place where an expression may read, write or hand on what it points to, once
// before the object is released and once after. Each combination is a function of its own.

const expressionPrelude = `#include <stdint.h>
#include <stdlib.h>
#include <string.h>
// @koichiro file
/* @mem m { alloc: malloc, free: free } */
struct inner { char *f; };
struct holder { char *f; struct inner in; char *a[2]; };
struct head { int n; char c; char name[8]; };
static char still[64];
// @borrows(q)
static int look(const void *q) { return *(const char *)q; }
// @borrows(q)
static int second(int k, const void *q) { return k + *(const char *)q; }
static int same(int k) { return k; }
// @frees(q)
static void drop(void *q) { free(q); }
// @frees(q)
static int drop_value(int k, void *q) { free(q); return k; }
void unknown(void *q);
int unknown_value(const void *q);
// @borrows(h)
static void refill(struct holder *h) { h->f = still; }
static struct holder fresh(void) { struct holder h = { still }; return h; }
`

// What macros write, used below.
const expressionMacros = `#define OBJECT p
#define OBJECT_AT(i) (p + (i))
#define AS_HEAD(q) ((struct head *)(q))
#define NAME_OF(q) (((struct head *)(q))->name)
#define SAME(q) (q)
#define READ(q) (*(q))
#define READ_AT(q, i) ((q)[i])
#define WRITE(q, v) (*(q) = (v))
#define STORE(q, v) do { *(q) = (v); } while (0)
#define COUNT(q) (AS_HEAD(q)->n)
#define IS_SET(q) ((q) != NULL && *(q) != 0)
#define SCALE(k) ((k) * 2)
#define RELEASE(q) free(q)
#define RELEASE_NULL(q) do { if (q) { free(q); (q) = NULL; } } while (0)
#define RELEASE_NULL_VALUE(q) (free(q), (q) = NULL)
#define NEW(n) malloc(n)
#define NEW_OR_LEAVE(q, n) do { (q) = malloc(n); if ((q) == NULL) return 0; } while (0)
`

type written struct{ name, setup, text string }

// pointers are expressions of type `char *` that lead into the object p points to.
var pointers = []written{
	{"plain", "", "p"},
	{"parens", "", "(p)"},
	{"cast", "", "((char *)(void *)p)"},
	{"plus", "", "(p + 8)"},
	{"plus_left", "", "(8 + p)"},
	{"plus_var", "", "(p + n)"},
	{"plus_twice", "", "(p + 4 + n)"},
	{"plus_minus", "", "(p + 8 - 4)"},
	{"cast_plus", "", "((char *)((int *)p + 1))"},
	{"address_index", "", "(&p[8])"},
	{"address_index_var", "", "(&p[n])"},
	{"address_deref", "", "(&*p)"},
	{"address_deref_plus", "", "(&*(p + 4))"},
	{"address_member", "", "(&((struct head *)p)->c)"},
	{"array_member", "", "(((struct head *)p)->name)"},
	{"array_member_plus", "", "(((struct head *)p)->name + 1)"},
	{"address_array_member", "", "(&((struct head *)p)->name[2])"},
	{"conditional", "", "(n ? p : still)"},
	{"conditional_other", "", "(n == 9 ? still : p)"},
	{"conditional_plus", "", "(n ? p + 4 : still)"},
	{"conditional_short", "", "(p ?: still)"},
	{"comma", "", "(n++, p)"},
	{"comma_plus", "", "(n++, p + 4)"},
	{"assigned", "char *t = 0;", "(t = p)"},
	{"assigned_plus", "char *t = 0;", "(t = p + 4)"},
	{"through_integer", "", "((char *)(uintptr_t)p)"},
	{"through_integer_plus", "", "((char *)((uintptr_t)p + 4))"},
	{"statement", "", "({ p; })"},
	{"statement_plus", "", "({ n++; p + 4; })"},
	{"statement_variable", "", "({ char *t = p; t; })"},
	{"generic", "", "_Generic(n, int: p, default: still)"},
	{"compound_literal", "", "((struct inner){ p }.f)"},
	{"compound_array", "", "((char *[]){ p, still }[0])"},
	{"alias", "char *t = p;", "t"},
	{"alias_plus", "char *t = p + 4;", "t"},
	{"alias_address", "char *t = &p[4];", "t"},
	{"alias_cast", "char *t = (char *)((int *)p + 1);", "t"},
	{"alias_member", "char *t = ((struct head *)p)->name;", "t"},
	{"alias_conditional", "char *t = n ? p : still;", "t"},
	{"alias_comma", "char *t = (n++, p);", "t"},
	{"alias_statement", "char *t = ({ p; });", "t"},
	{"alias_chain", "char *u, *t; t = u = p;", "t"},
	{"alias_chain_first", "char *u, *t; t = u = p;", "u"},
	{"alias_integer", "uintptr_t w = (uintptr_t)p;", "((char *)w)"},
	{"alias_later", "char *t; t = p + n;", "t"},
	{"stepped_after", "char *t = p;", "t++"},
	{"stepped_before", "char *t = p;", "(++t)"},
	{"stepped_by", "char *t = p;", "(t += 4)"},
	{"stepped_earlier", "char *t = p; t++; t += 2;", "t"},
	{"field", "struct holder s; s.f = p;", "s.f"},
	{"field_plus", "struct holder s; s.f = p;", "(s.f + 4)"},
	{"field_address", "struct holder s; s.f = p;", "(&s.f[4])"},
	{"field_interior", "struct holder s; s.f = p + 4;", "s.f"},
	{"field_initializer", "struct holder s = { p };", "s.f"},
	{"field_designated", "struct holder s = { .f = p };", "s.f"},
	{"field_nested", "struct holder s; s.in.f = p;", "s.in.f"},
	{"field_nested_initializer", "struct holder s = { still, { p } };", "s.in.f"},
	{"field_arrow", "struct holder s, *h = &s; h->f = p;", "h->f"},
	{"field_arrow_other", "struct holder s, *h = &s; s.f = p;", "h->f"},
	{"field_copied", "struct holder s, r; s.f = p; r = s;", "r.f"},
	{"field_copied_initializer", "struct holder s; s.f = p; struct holder r = s;", "r.f"},
	{"field_read", "struct holder s; s.f = p; char *t = s.f;", "t"},
	{"field_array", "struct holder s; s.a[1] = p;", "s.a[1]"},
	{"element", "char *a[2]; a[1] = p;", "a[1]"},
	{"element_var", "char *a[2]; a[0] = still; a[n] = p;", "a[n]"},
	{"element_initializer", "char *a[2] = { p, still };", "a[0]"},
	{"element_deref", "char *a[2]; a[0] = p;", "(*a)"},
	{"pointer_to_pointer", "char **pp = &p;", "(*pp)"},
	{"pointer_to_pointer_plus", "char **pp = &p;", "(*pp + 4)"},
	{"pointer_to_pointer_index", "char **pp = &p;", "(pp[0])"},
	{"deref_address", "", "(*&p)"},
	{"macro", "", "OBJECT"},
	{"macro_argument", "", "OBJECT_AT(4)"},
	{"macro_same", "", "SAME(p)"},
	{"macro_same_plus", "", "SAME(p + 4)"},
	{"macro_member", "", "NAME_OF(p)"},
	{"macro_nested", "", "NAME_OF(SAME(p))"},
}

// places use what a pointer (written @) points to.
var places = []written{
	{"write", "", "*@ = 1;"},
	{"read", "", "x = *@;"},
	{"read_initializer", "", "int y = *@; x = y;"},
	{"index_write", "", "@[0] = 1;"},
	{"index_read", "", "x = @[n];"},
	{"index_swapped", "", "x = 0[@];"},
	{"cast_write", "", "*(int *)@ = 1;"},
	{"cast_index", "", "((int *)@)[1] = 1;"},
	{"cast_arrow", "", "x = ((struct head *)@)->n;"},
	{"cast_arrow_write", "", "((struct head *)@)->n = 1;"},
	{"cast_dot", "", "x = (*(struct head *)@).n;"},
	{"member_array", "", "x = ((struct head *)@)->name[1];"},
	{"struct_copy", "", "struct head v = *(struct head *)@; x = v.n;"},
	{"struct_assign", "", "struct head v; v = *(struct head *)@; x = v.n;"},
	{"compound", "", "*@ += 1;"},
	{"increment", "", "(*@)++;"},
	{"decrement", "", "--*@;"},
	{"negated", "", "x = -*@;"},
	{"operand", "", "x = 1 + *@ * 2;"},
	{"added_to", "", "x += *@;"},
	{"compared", "", "x = *@ == 3;"},
	{"and_right", "", "x = n && *@;"},
	{"or_right", "", "x = !n || *@;"},
	{"conditional_test", "", "x = *@ ? 1 : 2;"},
	{"conditional_side", "", "x = n ? *@ : 0;"},
	{"conditional_other_side", "", "x = n == 9 ? 0 : *@;"},
	{"comma_left", "", "x = (*@, 1);"},
	{"comma_right", "", "x = (n++, *@);"},
	{"subscript", "", "x = still[(int)*@];"},
	{"discarded", "", "(void)*@;"},
	{"if", "", "if (*@) x = 1;"},
	{"if_not", "", "if (!*@) x = 1;"},
	{"while", "", "while (*@) x = 1;"},
	{"do_while", "", "do { x = 1; } while (*@);"},
	{"for_first", "", "for (x = *@; x > 9; x--) { }"},
	{"for_test", "", "for (; *@; ) { x = 1; }"},
	{"for_step", "", "for (int i = 0; i < 1; i++, x = *@) { }"},
	{"switch", "", "switch (*@) { default: x = 1; }"},
	{"return", "", "if (!x) return *@;"},
	{"return_operand", "", "if (!x) return 1 + *@;"},
	{"array_initializer", "", "int v[2] = { 0, *@ }; x = v[1];"},
	{"struct_initializer", "", "struct head v = { .n = *@ }; x = v.n;"},
	{"literal", "", "x = ((struct head){ *@ }).n;"},
	{"statement", "", "x = ({ *@; });"},
	{"statement_inner", "", "x = ({ int y = *@; y; });"},
	{"statement_alone", "", "({ x = *@; });"},
	{"argument_value", "", "x = same(*@);"},
	{"argument", "", "look(@);"},
	{"argument_second", "", "second(1, @);"},
	{"argument_cast", "", "look((int *)@);"},
	{"argument_result", "", "x = look(@);"},
	{"argument_operand", "", "x = 1 + look(@);"},
	{"argument_nested", "", "x = same(look(@));"},
	{"argument_if", "", "if (look(@)) x = 1;"},
	{"argument_return", "", "if (!x) return look(@);"},
	{"argument_and", "", "x = n && look(@);"},
	{"argument_statement", "", "x = ({ look(@); });"},
	{"library_length", "", "x = (int)strlen(@);"},
	{"library_fill", "", "memset(@, 0, 4);"},
	{"library_from", "", "memcpy(still, @, 4);"},
	{"library_result", "", "x = *(char *)memset(@, 0, 4);"},
	{"builtin", "", "__builtin_memset(@, 0, 4);"},
	{"macro_read", "", "x = READ(@);"},
	{"macro_read_at", "", "x = READ_AT(@, 2);"},
	{"macro_write", "", "WRITE(@, 1);"},
	{"macro_store", "", "STORE(@, 1);"},
	{"macro_member", "", "x = COUNT(@);"},
	{"macro_cast", "", "x = AS_HEAD(@)->n;"},
	{"macro_test", "", "if (IS_SET(@)) x = 1;"},
	{"macro_operand", "", "x = SCALE(*@);"},
	{"macro_argument", "", "x = same(READ(@));"},
	{"macro_around_call", "", "x = SCALE(look(@));"},
	{"macro_return", "", "if (!x) return READ(@);"},
	{"function_pointer", "// @calls(look)\nint (*g)(const void *) = look;", "x = g(@);"},
}

// releases end the life of the object p points to, whatever n is.
var releases = []written{
	{"plain", "", "free(p);"},
	{"parens", "", "(free)(p);"},
	{"address", "", "(*free)(p);"},
	{"void", "", "(void)(free(p), 0);"},
	{"builtin", "", "__builtin_free(p);"},
	{"declared", "", "drop(p);"},
	{"declared_second", "", "x = drop_value(1, p);"},
	{"declared_with_read", "", "x = drop_value(*p, p);"},
	{"comma", "", "free(p), n++;"},
	{"comma_after", "", "n++, free(p);"},
	{"comma_after_read", "", "x = (*p, free(p), 1);"},
	{"assigned", "", "x = (free(p), 1);"},
	{"added", "", "x += (free(p), 1);"},
	{"initializer", "", "int y = (free(p), 1); x = y;"},
	{"list", "", "struct head v = { (free(p), 1) }; x = v.n;"},
	{"subscript", "", "x = still[(free(p), 0)];"},
	{"argument", "", "x = same((free(p), 1));"},
	{"argument_operand", "", "x = same(1 + (free(p), 1));"},
	{"argument_nested", "", "x = same(1 + drop_value(1, p));"},
	{"statement", "", "({ free(p); });"},
	{"statement_value", "", "x = ({ free(p); 1; });"},
	{"statement_nested", "", "x = ({ int y = ({ free(p); 2; }); y; });"},
	{"statement_loop", "", "x = ({ do { free(p); } while (0); 1; });"},
	{"if", "", "if ((free(p), 1)) x = 1;"},
	{"if_call", "", "if (drop_value(0, p)) x = 1;"},
	{"else", "", "if (n) free(p); else free(p);"},
	{"switch", "", "switch ((free(p), 1)) { default: x = 1; }"},
	{"while", "", "while ((free(p), 0)) { }"},
	{"do_while", "", "do { } while ((free(p), 0));"},
	{"for_first", "", "for (free(p); x > 9; ) { }"},
	{"for_test", "", "for (; (free(p), 0); ) { }"},
	{"conditional", "", "n ? free(p) : free(p);"},
	{"conditional_value", "", "x = n ? (free(p), 1) : (free(p), 2);"},
	{"conditional_test", "", "x = (free(p), 1) ? 1 : 2;"},
	{"and_left", "", "x = (free(p), 1) && n;"},
	{"of_parens", "", "free((p));"},
	{"of_cast", "", "free((void *)p);"},
	{"of_integer", "", "free((void *)(uintptr_t)p);"},
	{"of_index", "", "free(&p[0]);"},
	{"of_zero", "", "free(p + 0);"},
	{"of_deref", "", "free(&*p);"},
	{"of_comma", "", "free((n++, p));"},
	{"of_conditional", "", "free(n ? p : p);"},
	{"of_assignment", "char *t;", "free(t = p);"},
	{"of_statement", "", "free(({ p; }));"},
	{"of_step", "char *t = p;", "free(t++);"},
	{"of_generic", "", "free(_Generic(n, int: p, default: still));"},
	{"of_alias", "char *t = p;", "free(t);"},
	{"of_field", "struct holder s; s.f = p;", "free(s.f);"},
	{"of_field_nested", "struct holder s; s.in.f = p;", "free(s.in.f);"},
	{"of_field_arrow", "struct holder s, *h = &s; h->f = p;", "free(h->f);"},
	{"of_field_array", "struct holder s; s.a[1] = p;", "free(s.a[1]);"},
	{"of_field_copied", "struct holder s, r; s.f = p; r = s;", "free(r.f);"},
	{"of_field_listed", "struct holder s = { p };", "free(s.f);"},
	{"of_literal", "", "free((struct inner){ p }.f);"},
	{"of_element", "char *a[2]; a[1] = p;", "free(a[1]);"},
	{"of_pointer_to_pointer", "char **pp = &p;", "free(*pp);"},
	{"of_deref_address", "", "free(*&p);"},
	{"of_result", "", "free(memset(p, 0, 4));"},
	{"macro", "", "RELEASE(p);"},
	{"macro_of_macro", "", "RELEASE(OBJECT);"},
	{"macro_inside", "", "x = SCALE((free(p), 1));"},
	{"macro_call_inside", "", "x = SCALE(drop_value(1, p));"},
	{"macro_if", "", "if (SCALE(drop_value(1, p))) x = 1;"},
}

// partly release the object p points to only where n is not 0.
var partly = []written{
	{"if", "", "if (n) free(p);"},
	{"and", "", "n && (free(p), 1);"},
	{"and_value", "", "x = n && (free(p), 1);"},
	{"and_call", "", "x = n && drop_value(1, p);"},
	{"and_twice", "", "x = n && x == 0 && drop_value(1, p);"},
	{"or", "", "x = !n || (free(p), 1);"},
	{"or_call", "", "if (!n || drop_value(1, p)) x = 1;"},
	{"conditional", "", "n ? free(p) : (void)0;"},
	{"conditional_other", "", "!n ? (void)0 : free(p);"},
	{"conditional_value", "", "x = n ? (free(p), 1) : 0;"},
	{"conditional_call", "", "x = n ? drop_value(1, p) : 0;"},
	{"argument", "", "x = same(n ? (free(p), 1) : 0);"},
	{"argument_and", "", "x = same(n && drop_value(1, p));"},
	{"statement", "", "x = ({ if (n) free(p); 1; });"},
	{"statement_and", "", "x = n && ({ free(p); 1; });"},
	{"goto_out", "", "x = ({ if (!n) goto out; 1; }); free(p); out:"},
	{"goto_out_call", "", "x = same(({ if (!n) goto out; 1; })); free(p); out:"},
	{"goto_out_condition", "", "if (({ if (!n) goto out; 1; })) free(p); out:"},
	{"return_out", "", "x = ({ if (!n) return 0; 1; }); free(p);"},
	{"break_out", "", "do { x = ({ if (!n) break; 1; }); free(p); } while (0);"},
	{"continue_out", "", "for (int i = 0; i < 1; i++) { x = ({ if (!n) continue; 1; }); free(p); }"},
	{"while_and", "", "while (n && drop_value(0, p)) { }"},
	{"initializer", "", "int y = n ? (free(p), 1) : 0; x = y;"},
	{"return", "", "if (!x) return n && drop_value(1, p);"},
}

// allocations give p a new object, or return where there is none.
var allocations = []written{
	{"plain", "", "p = malloc(64); if (!p) return 0;"},
	{"null_left", "", "p = malloc(64); if (NULL == p) return 0;"},
	{"null_left_not", "", "p = malloc(64); if (!(NULL != p)) return 0;"},
	{"macro", "", "p = NEW(64); if (!p) return 0;"},
	{"macro_leaves", "", "NEW_OR_LEAVE(p, 64);"},
	{"macro_tested", "", "if ((p = NEW(64)) == NULL) return 0;"},
	{"macro_named", "", "OBJECT = malloc(64); if (OBJECT == NULL) return 0;"},
	{"parens", "", "(p) = (malloc(64)); if (!p) return 0;"},
	{"builtin", "", "p = __builtin_malloc(64); if (!p) return 0;"},
	{"if_not", "", "if (!(p = malloc(64))) return 0;"},
	{"if_equal", "", "if ((p = malloc(64)) == NULL) return 0;"},
	{"if_equal_left", "", "if (NULL == (p = malloc(64))) return 0;"},
	{"if_or", "", "if (n > 9 || !(p = malloc(64))) return 0;"},
	{"if_comma", "", "if (p = malloc(64), !p) return 0;"},
	{"comma", "", "n++, p = malloc(64); if (!p) return 0;"},
	{"comma_value", "", "p = (n++, malloc(64)); if (!p) return 0;"},
	{"chain", "char *t;", "t = p = malloc(64); if (!p) return 0;"},
	{"chain_other", "char *t;", "p = t = malloc(64); if (!p) return 0;"},
	{"compared", "", "x = (p = malloc(64)) != NULL; if (!p) return 0;"},
	{"argument", "", "x = same((p = malloc(64)) != NULL); if (!p) return 0;"},
	{"statement", "", "p = ({ malloc(64); }); if (!p) return 0;"},
	{"statement_variable", "", "p = ({ char *t = malloc(64); t; }); if (!p) return 0;"},
	{"statement_inside", "", "x = ({ p = malloc(64); 1; }); if (!p) return 0;"},
	{"conditional", "", "p = n ? malloc(64) : malloc(32); if (!p) return 0;"},
	{"conditional_inside", "", "n ? (p = malloc(64)) : (p = malloc(32)); if (!p) return 0;"},
	{"pointer_to_pointer", "char **pp = &p;", "*pp = malloc(64); if (!p) return 0;"},
	{"field", "struct holder s;", "s.f = malloc(64); p = s.f; if (!p) return 0;"},
	{"field_nested", "struct holder s;", "s.in.f = malloc(64); p = s.in.f; if (!p) return 0;"},
	{"field_listed", "", "struct holder s = { malloc(64) }; p = s.f; if (!p) return 0;"},
	{"element", "char *a[2];", "a[0] = malloc(64); p = a[0]; if (!p) return 0;"},
	{"while", "", "while (!(p = malloc(64))) { }"},
	{"do_while", "", "do { p = malloc(64); } while (!p);"},
	{"for", "", "for (p = malloc(64); !p; p = malloc(64)) { }"},
}

type sequence struct {
	name, setup, text string
	fault             bool
}

// sequences depend on the order in which the parts of an expression run, or on what a statement
// does to a pointer that was followed.
var sequences = []sequence{
	{"read_then_release", "", "x = *p; free(p);", false},
	{"steps", "char *t = p;", "while (x < 4) { *t++ = 1; x++; } free(p);", false},
	{"steps_released", "char *t = p;", "*t++ = 1; free(t);", true},
	{"steps_in_condition_released", "char *t = p;", "if (*t++) x = 1; free(t);", true},
	{"steps_in_argument_released", "char *t = p;", "look(t++); free(t);", true},
	{"steps_before_released", "char *t = p;", "x = *++t; free(t);", true},
	{"steps_by_released", "char *t = p;", "x = *(t += 2); free(t);", true},
	{"step_of_field_released", "struct holder s; s.f = p;", "s.f++; free(s.f);", true},
	{"released_inside", "", "free(p + 4);", true},
	{"released_inside_address", "", "free(&p[4]);", true},
	{"released_inside_member", "", "free(((struct head *)p)->name);", true},
	{"released_inside_conditional", "", "free(n ? p + 4 : p);", true},
	{"release_reads_itself", "", "x = drop_value(p[1], p);", false},
	{"next_after_release", "", "*(char **)p = still; free(p); p = *(char **)p; x = *p;", true},
	{"next_before_release", "", "*(char **)p = still; char *t = *(char **)p; free(p); p = t; x = *p;", false},
	{"next_in_order", "", "char *t; *(char **)p = still; t = *(char **)p, free(p), p = t; x = *p;", false},
	{"reused_variable", "", "free(p); p = still; x = *p;", false},
	{"reused_in_condition", "", "free(p); if ((p = still) != NULL) x = *p;", false},
	{"reused_in_comma", "", "free(p), p = still, x = *p;", false},
	{"reused_alias", "char *t = p;", "free(p); t = still; x = *t;", false},
	{"reused_field", "struct holder s; s.f = p;", "free(s.f); s.f = still; x = *s.f;", false},
	{"reused_field_nested", "struct holder s; s.in.f = p;", "free(s.in.f); s.in.f = still; x = *s.in.f;", false},
	{"reused_field_null", "struct holder s; s.f = p;", "free(s.f); s.f = NULL; if (s.f) x = *s.f;", false},
	{"reused_field_whole", "struct holder s; s.f = p;", "free(s.f); s = (struct holder){ still }; x = *s.f;", false},
	{"reused_field_zeroed", "struct holder s; s.f = p;", "free(s.f); memset(&s, 0, sizeof s); if (s.f) x = *s.f;", false},
	{"reused_field_call", "struct holder s; s.f = p;", "free(s.f); refill(&s); x = *s.f;", false},
	{"reused_field_of_call", "struct holder s; s.f = p;", "free(s.f); s = fresh(); x = *s.f;", false},
	{"reused_field_arrow", "struct holder s, *h = &s; h->f = p;", "free(h->f); h->f = still; x = *s.f;", false},
	{"other_field", "struct holder s; s.f = p; s.in.f = still;", "free(s.f); x = *s.in.f;", false},
	{"other_element", "char *a[2]; a[0] = p; a[1] = still;", "free(a[0]); x = *a[1];", false},
	{"other_struct", "struct holder s, r; s.f = p; r.f = still; struct holder *h = &s; h = &r;", "free(p); x = *h->f;", false},
	{"other_side", "", "free(p); x = *(n ? still : p);", true},
	{"right_side", "", "if (!n) { free(p); return 0; } free(p); x = *(n ? still : p);", false},
	{"swapped", "char *t = still;", "char *u = p; p = t; t = u; free(t); x = *p;", false},
	{"swapped_released", "char *t = still;", "char *u = p; p = t; t = u; free(t); x = *u;", true},
	{"size_after", "", "free(p); x = (int)sizeof(*p);", false},
	{"size_of_index_after", "", "free(p); x = (int)sizeof(p[2]);", false},
	{"size_of_member_after", "", "free(p); x = (int)sizeof(((struct head *)p)->name);", false},
	{"generic_other_after", "", "free(p); x = _Generic(n, int: 1, default: *p);", false},
	{"null_after", "", "free(p); p = NULL; x = p == NULL;", false},
	{"null_in_comma", "", "free(p), p = NULL; free(p);", false},
	{"null_in_macro", "", "do { if (p) { free(p); (p) = NULL; } } while (0); if (p) x = *p;", false},
	{"overwritten", "", "p = malloc(4); free(p);", true},
	{"overwritten_in_condition", "", "if ((p = malloc(4))) x = 1; free(p);", true},
	{"overwritten_in_argument", "", "x = same((p = malloc(4)) != NULL); free(p);", true},
	{"overwritten_field", "struct holder s; s.f = p;", "s.f = malloc(4); p = NULL; free(s.f);", true},
	{"macro_null", "", "RELEASE_NULL(p); if (p) x = *p;", false},
	{"macro_null_twice", "", "RELEASE_NULL(p); RELEASE_NULL(p);", false},
	{"macro_null_value", "", "RELEASE_NULL_VALUE(p); RELEASE_NULL(p);", false},
	{"macro_null_read", "", "char *t = p; RELEASE_NULL(p); x = *t;", true},
	{"macro_null_guarded", "", "RELEASE_NULL(p); x = p != NULL && READ(p);", false},
	{"macro_null_left", "", "RELEASE_NULL(p); x = NULL != p && READ(p);", false},
	{"member_of_freed", "", "struct inner *i = (struct inner *)p; i->f = malloc(4); free(p);", true},
	{"member_of_freed_part", "", "struct inner *i = (struct inner *)&p[8]; i->f = malloc(4); free(p);", true},
	{"member_released_first", "", "struct inner *i = (struct inner *)&p[8]; i->f = malloc(4); free(i->f); free(p);", false},
	{"member_null_then_new", "", "struct holder s; s.f = NULL; s.f = p; free(s.f); free(s.f);", true},
	{"member_null_then_allocated", "", "free(p); struct holder s; s.f = NULL; s.f = malloc(4); free(s.f); free(s.f);", true},
	{"member_null_then_read", "", "free(p); struct holder s = { 0 }; s.f = malloc(4); if (!s.f) return 0; free(s.f); x = *s.f;", true},
	{"member_null_again", "", "struct holder s; s.f = p; free(s.f); s.f = NULL; s.f = malloc(4); free(s.f); s.f = NULL; free(s.f);", false},
	{"and_guards_read", "", "free(p); p = NULL; x = p && *p;", false},
	{"or_guards_read", "", "free(p); p = NULL; x = !p || *p;", false},
}

// writeSequences writes a function for each sequence.
func writeSequences(list []sequence) (string, []combination) {
	var b strings.Builder
	b.WriteString(expressionMacros + expressionPrelude)
	line := strings.Count(expressionMacros+expressionPrelude, "\n") + 1
	var all []combination
	for _, s := range list {
		text := fmt.Sprintf("int %s(int n) {\n\tint x = 0;\n\tchar *p = malloc(64);\n\tif (!p) return 0;\n\tmemset(p, 0, 64);\n\t%s\n\t%s\n\treturn x + n;\n}\n", s.name, s.setup, s.text)
		n := strings.Count(text, "\n")
		all = append(all, combination{s.name, line, line + n - 1})
		line += n
		b.WriteString(text)
	}
	return b.String(), all
}

func flows() []sequence {
	list := slices.Clone(sequences)
	for _, r := range releases {
		list = append(list,
			sequence{"release_" + r.name, r.setup, r.text, false},
			sequence{"release_twice_" + r.name, r.setup, r.text + " free(p);", true},
			sequence{"release_use_" + r.name, r.setup, r.text + " x = *p;", true},
			sequence{"use_release_" + r.name, r.setup, "*p = 0; " + r.text, false})
	}
	for _, r := range partly {
		list = append(list,
			sequence{"partly_" + r.name, r.setup, r.text + " x++;", true},
			sequence{"partly_twice_" + r.name, r.setup, r.text + " free(p);", true})
	}
	for _, a := range allocations {
		fresh := "free(p); "
		list = append(list,
			sequence{"allocation_" + a.name, a.setup, fresh + a.text + " free(p);", false},
			sequence{"allocation_used_" + a.name, a.setup, fresh + a.text + " *p = 1; x = *p; free(p);", false},
			sequence{"allocation_lost_" + a.name, a.setup, fresh + a.text + " x++;", true},
			sequence{"allocation_use_after_" + a.name, a.setup, fresh + a.text + " free(p); x = *p;", true},
			sequence{"allocation_twice_" + a.name, a.setup, fresh + a.text + " free(p); free(p);", true})
	}
	return list
}

type combination struct {
	name  string
	first int // the lines of the function
	last  int
}

// combined writes a function for each pointer, with the object released before the use or after it.
func combined(place written, released bool) (string, []combination) {
	var b strings.Builder
	b.WriteString(expressionMacros + expressionPrelude)
	line := strings.Count(expressionMacros+expressionPrelude, "\n") + 1
	var list []combination
	for _, p := range pointers {
		name := p.name + "__" + place.name
		before, after := "", "free(p);"
		if released {
			before, after = after, before
		}
		use := strings.ReplaceAll(place.text, "@", p.text)
		if strings.Contains(use, "return") {
			// the use may leave the function
			if !released {
				use = strings.Replace(use, "return ", "{ x = ", 1) + " free(p); return x; }"
			}
		}
		text := fmt.Sprintf("int %s(int n) {\n\tint x = 0;\n\tchar *p = malloc(64);\n\tif (!p) return 0;\n\tmemset(p, 0, 64);\n\t%s\n\t%s\n\t%s\n\t%s\n\t%s\n\treturn x + n;\n}\n",
			name, p.setup, place.setup, before, use, after)
		n := strings.Count(text, "\n")
		list = append(list, combination{name, line, line + n - 1})
		line += n
		b.WriteString(text)
	}
	return b.String(), list
}

// compare checks a generated file and compares what is reported in each function with whether the
// function has a fault.
func compare(t *testing.T, name, source string, list []combination, fault func(string) bool) {
	dir := os.Getenv("KOICHIRO_TEST_EXPRESSIONS") // keeps the files, to be compiled and run
	if dir == "" {
		dir = t.TempDir()
	}
	file := filepath.Join(dir, name+".c")
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	seen := map[string]bool{}
	for _, f := range check(t, file).Findings {
		if text := fmt.Sprint(f.Line, " ", f.Code, " ", f.Message); seen[text] {
			t.Errorf("TWICE %s at line %d: %s", f.Code, f.Line, f.Message)
		} else {
			seen[text] = true
		}
		if f.Severity == "advisory" { // does not fail a check
			continue
		}
		i := slices.IndexFunc(list, func(c combination) bool { return c.first <= f.Line && f.Line <= c.last })
		if i < 0 {
			t.Errorf("%s at line %d is outside the functions", f.Code, f.Line)
			continue
		}
		found[list[i].name] = append(found[list[i].name], f.Code+"@"+strconv.Itoa(f.Line-list[i].first))
	}
	for _, c := range list {
		switch codes := found[c.name]; {
		case fault(c.name) && len(codes) == 0:
			t.Errorf("MISSED %s", c.name)
		case !fault(c.name) && len(codes) > 0:
			t.Errorf("FALSE %s: %v", c.name, codes)
		}
	}
}

// reportedAnyway names the pointers that are reported wherever they are stored: which element of an array a
// variable index means is not followed, and koichiro says so instead of passing the function.
func reportedAnyway(name string) bool { return strings.HasPrefix(name, "element_var__") }

func TestExpressions(t *testing.T) {
	needFrontEnd(t)
	for _, place := range places {
		for _, released := range []bool{false, true} {
			name := place.name + map[bool]string{false: "_before", true: "_after"}[released]
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				source, list := combined(place, released)
				compare(t, name, source, list, func(name string) bool { return released || reportedAnyway(name) })
			})
		}
	}
	// a callee without a contract may do anything with what it is given
	for _, place := range []written{
		{"unknown_argument", "", "unknown(@);"},
		{"unknown_nested", "", "x = same(unknown_value(@));"},
		{"unknown_condition", "", "if (unknown_value(@)) x = 1;"},
	} {
		t.Run(place.name, func(t *testing.T) {
			t.Parallel()
			source, list := combined(place, false)
			compare(t, place.name, source, list, func(string) bool { return true })
		})
	}
	t.Run("zz_sequences", func(t *testing.T) {
		t.Parallel()
		all := flows()
		source, list := writeSequences(all)
		compare(t, "sequences", source, list, func(name string) bool {
			return all[slices.IndexFunc(all, func(s sequence) bool { return s.name == name })].fault
		})
	})
}
