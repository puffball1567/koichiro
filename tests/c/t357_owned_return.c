// @koichiro file
#include <stdlib.h>
// `@owns` IS CHECKED AGAINST THE BODY. The caller releases the result, so at every `return` the
// function has to hold an object it can give away, or null. Storage nobody can release, and an
// object that is somebody else's, break the contract; what nothing connects with an owner is
// OWNED_RETURN_UNPROVEN.
// @allocator t::b { alloc: malloc, free: free }
struct box { char *data; };
extern char *unknown(void);
static char g_buf[16];
static char *g_ptr;
// @owns
char *static_buffer(void) { static char buf[16]; return buf; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *global_array(void) { return g_buf; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *literal(void) { return "none"; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *parameter(char *p) { return p; }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
// @borrows(p)
char *borrowed_parameter(char *p) { return p; }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *unknown_result(void) { return unknown(); }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
char *unknown_result_in_variable(void) { char *p = unknown(); return p; }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
char *member(struct box *b) { return b->data; }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
char *global_pointer(void) { return g_ptr; }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
char *middle_of_block(int n) { char *p = malloc(n); if (!p) return NULL; return p + 1; }   //EXPECT CONTRACT_NOT_HONORED LEAK
// @owns
char *one_path_only(int n) { static char small[4]; if (n < 4) return small; return malloc(n); }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *alias_of_static(void) { static char s[4]; char *p = s; return p; }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns
char *one_arm_only(int c) { return c ? g_buf : malloc(4); }   //EXPECT CONTRACT_NOT_HONORED
// @owns
char *ok_direct(int n) { return malloc(n); }
// @owns
char *ok_var(int n) { char *p = malloc(n); if (!p) return NULL; p[0] = 0; return p; }
// @owns
char *ok_null(void) { return NULL; }
// @owns
char *ok_zero(void) { return 0; }
// @owns
char *ok_factory(int n) { return ok_var(n); }
// @owns
char *ok_factory_var(int n) { /* @mem t::v { free: free, owner: p } */ char *p = ok_var(n); return p; }
// @owns
// @frees(p)
char *ok_taken(char *p) { return p; }
// @owns
char *ok_cast(int n) { return (char *)malloc(n); }
// @owns
struct box *ok_struct(void) { struct box *b = malloc(sizeof *b); if (!b) return NULL; b->data = NULL; return b; }
// @owns
char *ok_null_var(int n) { char *p = NULL; if (n) p = malloc(n); return p; }
// @owns
char *ok_cond(int c) { return c ? malloc(4) : NULL; }
// @owns
char *taken_out_of_member(struct box *b) { char *p = b->data; b->data = NULL; return p; }   //EXPECT OWNED_RETURN_UNPROVEN
