// The declarations here say nothing. What the functions do is stated where lib.c defines them.
// @koichiro file
// @mem m { free: free }
struct Box { char *data; };
char *box_new(void);
void box_free(char *);
void box_keep(struct Box *, char *);
int box_len(const char *);
void leak(void) { char *p = box_new(); box_len(p); }
void twice(void) { char *p = box_new(); box_free(p); box_free(p); }
void after(void) { char *p = box_new(); box_free(p); box_len(p); }
void fine(void) { char *p = box_new(); box_len(p); box_free(p); }
void kept(struct Box *b) { char *p = box_new(); box_keep(b, p); box_free(p); }
