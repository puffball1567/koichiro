// The declarations here say nothing. The other file is a description, which states the contracts.
// @koichiro file
// @mem m { free: free }
struct Box { char *data; };
char *box_new(void);
void box_free(char *);
int box_len(const char *);
void leak(void) { char *p = box_new(); box_len(p); }
void twice(void) { char *p = box_new(); box_free(p); box_free(p); }
void after(void) { char *p = box_new(); box_free(p); box_len(p); }
void fine(void) { char *p = box_new(); box_len(p); box_free(p); }
