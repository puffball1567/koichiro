#include <stdlib.h>
#include <string.h>

// @koichiro file
// @mem Buffer { free: free, owner: data }

struct buffer {
  char *data;
  size_t size;
};

// @owns
char *copy_text(const char *text /* borrowed */) {
  char *p = malloc(strlen(text) + 1);
  if (!p) return NULL;
  strcpy(p, text);
  return p;
}

// @frees(p)
void drop(char *p) { free(p); }

int fill(struct buffer *b, size_t n) {
  b->data = malloc(n);
  if (b->data == NULL) return -1;
  for (size_t i = 0; i < n; i++) b->data[i] = 0;
  b->size = n;
  return 0;
}

int leak_on_error(int fail) {
  char *p = copy_text("x");
  if (fail) return -1;
  drop(p);
  return 0;
}
