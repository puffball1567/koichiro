// @koichiro file
#include <stddef.h>
// A DECLARED `@calls` SET IS CHECKED WHEREVER THE POINTER IS WRITTEN. The ownership check takes
// from the set what a call through the pointer does (its argument contracts, whether it may jump),
// so every store into the pointer has to keep the set: a function of the set, null, or another
// pointer whose kept set lies within it. A function outside the set is UNDECLARED_FN_TARGET; a
// value whose targets are not known is FN_TARGET_UNPROVEN; and a call through a pointer whose set
// is broken anywhere in the file relies on nothing (FN_TARGETS_NOT_KEPT).
static void ordinary(void) { }
static void quiet(void) { }
static void other(void) { }
extern void (*lookup(int n))(void);

// --- kept: functions of the set, null, a pointer whose set lies within -----------------------
// @calls(ordinary, quiet)
static void (*kept)(void) = ordinary;
// @calls(ordinary)
static void (*narrow)(void);
void keep(int n) {
  kept = quiet;
  kept = NULL;
  kept = n ? ordinary : quiet;
  narrow = ordinary;
  kept = narrow;
  kept();
}

// --- broken by an assignment, in a function --------------------------------------------------
// @calls(ordinary)
static void (*hook)(void);
void set_hook(void) { hook = other; }   //EXPECT UNDECLARED_FN_TARGET
void run_hook(void) { hook(); }   //EXPECT FN_TARGETS_NOT_KEPT

// --- broken by the initialiser of the declaration ---------------------------------------------
// @calls(ordinary)
static void (*initialised)(void) = other;
void run_initialised(void) { initialised(); }   //EXPECT FN_TARGETS_NOT_KEPT

// --- members: an initialiser list, by name and by position, and an assignment ----------------
struct ops {
  int n;
  // @calls(ordinary)
  void (*cb)(void);
};
static struct ops by_name = { .cb = other };
void run_member(struct ops *o) { o->cb(); }   //EXPECT FN_TARGETS_NOT_KEPT

struct ops2 {
  int n;
  // @calls(ordinary)
  void (*cb)(void);
};
static struct ops2 by_position = { 1, other };
void store_member(struct ops2 *o) { o->cb = other; }   //EXPECT UNDECLARED_FN_TARGET
void run_member2(struct ops2 *o) { o->cb(); }   //EXPECT FN_TARGETS_NOT_KEPT

// --- a parameter: what each caller passes ----------------------------------------------------
// @calls(ordinary)
void with_callback(void (*cb)(void)) { cb(); }   //EXPECT FN_TARGETS_NOT_KEPT
void pass_other(void) { with_callback(other); }   //EXPECT UNDECLARED_FN_TARGET

// --- values whose targets are not known ------------------------------------------------------
// @calls(ordinary)
static void (*looked_up)(void);
void set_looked_up(int n) { looked_up = lookup(n); }   //EXPECT FN_TARGET_UNPROVEN
// @calls(ordinary)
static void (*widened)(void);
void set_widened(void) { widened = kept; }   //EXPECT UNDECLARED_FN_TARGET
// @calls(ordinary)
static void (*addressed)(void);
void set_through(void (**slot)(void));
void take_address(void) { set_through(&addressed); }   //EXPECT FN_TARGET_UNPROVEN
