//ARGS -D_FILE_OFFSET_BITS=64
#if __has_include(<unistd.h>) // not on Windows
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/stat.h>
#include <unistd.h>
// THE ASM LABELS OF SYSTEM HEADERS choose between versions of a function and are not reported.
// @koichiro file
// @mem m { free: free }
int system_functions(const char *path) {
  struct stat s;
  int *p = malloc(4); // @owns(m)
  int fd = open(path, O_RDONLY);
  if (fd >= 0) {
    lseek(fd, 0, SEEK_SET);
    fstat(fd, &s);
    close(fd);
  }
  printf("%d\n", fd);
  free(p);
  return fd;
}
#endif
