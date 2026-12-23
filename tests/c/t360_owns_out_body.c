// @koichiro file
#include <stdlib.h>
// `@owns(*out)` IS CHECKED AGAINST THE BODY. The caller releases what it receives through the
// out-parameter, so what the body stores there has to be an object it can give away, as for an
// `@owns` result. A body that never stores into it, and never hands it to a function declared to,
// hands out nothing. A path that stores nothing (`if (fail) return -1;`) is the usual error path.
// @allocator t::b { alloc: malloc, free: free }
// @owns(*out)
void static_buffer(char **out) { static char buf[8]; *out = buf; }   //EXPECT CONTRACT_NOT_HONORED
// @owns(*out)
void literal(const char **out) { *out = "none"; }   //EXPECT CONTRACT_NOT_HONORED
// @owns(*out)
void nothing(char **out) { (void)out; }   //EXPECT CONTRACT_NOT_HONORED
extern void fill(char **slot);
// @owns(*out)
void passed_on(char **out) { fill(out); }   //EXPECT OWNED_RETURN_UNPROVEN
// @owns(*out)
int allocated(char **out, int n) {
  if (n <= 0) return -1;
  *out = malloc(n);
  return *out ? 0 : -1;
}
// @owns(*out)
void handed_to_declared(char **out) { allocated(out, 4); }
// @owns(*out)
void nulled(char **out) { *out = NULL; }
