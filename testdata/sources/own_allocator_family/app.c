// lib.c names its allocator family; here the functions are only declared.
// @koichiro file
char *pool_get(void);
void pool_put(char *);
void leak(void) { char *p = pool_get(); }
void twice(void) { char *p = pool_get(); pool_put(p); pool_put(p); }
void fine(void) { char *p = pool_get(); pool_put(p); }
