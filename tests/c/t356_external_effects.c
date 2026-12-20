// What the configured checks (`--safety`) see of the world outside the program: network traffic,
// other processes, files, output. Run by tests/run_tests_external_effects.py; on its own the file
// holds nothing for the ownership check.
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <unistd.h>

extern int system(const char *command);
extern void device_poke(int value);

static int connected(void) { return socket(AF_INET, SOCK_STREAM, 0); }
int talks(void) { return connected(); }
int computes(const char *a, const char *b) { return (int)strlen(a) + strcmp(a, b); }
int runs_command(void) { return system("true"); }
int deletes(const char *path) { return unlink(path); }
int prints(int n) { return printf("%d\n", n); }
int reports(int n) { return fprintf(stderr, "%d\n", n); }

int reads_file(const char *path) {
  FILE *f = fopen(path, "rb");
  if (!f) return -1;
  fclose(f);
  return 0;
}
int writes_file(const char *path) {
  FILE *f = fopen(path, "w");
  if (!f) return -1;
  fclose(f);
  return 0;
}
int updates_file(const char *path) {
  FILE *f = fopen(path, "r+");
  if (!f) return -1;
  fclose(f);
  return 0;
}
int opens_either(const char *path, const char *mode) {
  FILE *f = fopen(path, mode);
  if (!f) return -1;
  fclose(f);
  return 0;
}
int opens_for_reading(const char *path) { return open(path, O_RDONLY); }
int opens_for_writing(const char *path) { return open(path, O_WRONLY | O_CREAT, 0600); }
int opens_with(const char *path, int flags) { return open(path, flags); }
int opens_with_local(const char *path) {
  int flags = O_RDONLY;
  flags = O_WRONLY;
  return open(path, flags);
}

long writes_standard(const char *s) { return (long)write(1, s, strlen(s)); }
long writes_to(int fd, const char *s) { return (long)write(fd, s, strlen(s)); }
int both_ways(const char *path) {
  FILE *a = fopen(path, "r");
  FILE *b = fopen(path, "a");
  if (a) fclose(a);
  if (b) fclose(b);
  return 0;
}
void pokes(void) { device_poke(1); }
