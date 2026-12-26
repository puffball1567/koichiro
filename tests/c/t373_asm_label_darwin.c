//ARGS -target x86_64-apple-darwin -ffreestanding
// THE SYMBOL OF A C FUNCTION HAS AN UNDERSCORE on Darwin. A name with a $ after it is another version
// of the same function.
// @koichiro file
// @mem m { free: free, alloc: malloc }
void *malloc(unsigned long n);
void free(void *p);
#define VERSION(name) __asm("_" name "$INODE64")

int stat_file(const char *path, void *out) VERSION("stat_file");
void same(int *p) __asm("_same");
void safe_name(int *p) __asm("_free");
void no_underscore(int *p) __asm("free");

void own_names(const char *path, int *p) {
  stat_file(path, p);
  same(p);
}
void released(void) {
  int *p = malloc(4); // @owns(m)
  if (!p) return;
  safe_name(p);
  *p = 1; //EXPECT USE_AFTER_FREE
}
void another_symbol(int *p) {
  no_underscore(p); //EXPECT UNSUPPORTED_CONSTRUCT
}
