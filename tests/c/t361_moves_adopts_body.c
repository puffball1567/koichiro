// @koichiro file
#include <stdlib.h>
// `@moves(p)` AND `@adopts(p)` ARE CHECKED AGAINST THE BODY. The caller gives the object up at
// the call, so the body has to take it over: release it, hand it on, return it, or store it where
// it is followed. A body that does nothing with it, or does so on one path only, breaks the
// contract.
struct box { char *data; };
struct holder { struct box *b; };
// @moves(p)
void ignored(char *p) { (void)p; }   //EXPECT CONTRACT_NOT_HONORED
// @adopts(p)
void dropped(char *p) { (void)p; }   //EXPECT CONTRACT_NOT_HONORED
// @moves(p)
void one_path(char *p, int n) { if (n) free(p); }   //EXPECT CONTRACT_NOT_HONORED
// @moves(p)
void released(char *p) { free(p); }
// @adopts(v)
void stored(struct box *b, char *v) { b->data = v; }
// @moves(p)
void handed_on(struct box *b, char *p) { stored(b, p); }
// @moves(p)
char *returned(char *p) { return p; }
