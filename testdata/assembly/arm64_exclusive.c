//ARGS --target=aarch64-linux-gnu
// Loops of exclusive loads and stores. The monitor behind them is no state that a clobber could name.
// @koichiro file
// @spatial file
// @initcheck file
int good_add(int *p, int by) { //SPARE memory
  int old, sum, failed;
  __asm__ volatile("1: ldxr %w0, %3; add %w1, %w0, %w4; stlxr %w2, %w1, %3; cbnz %w2, 1b"
                   : "=&r"(old), "=&r"(sum), "=&r"(failed), "+Q"(*p) : "r"(by) : "memory");
  return old;
}
int bad_add(int *p, int by) {
  int old, sum;
  __asm__ volatile("1: ldxr %w0, %2; add %w1, %w0, %w3; stlxr w9, %w1, %2; cbnz w9, 1b" //EXPECT ASM_UNDECLARED_CLOBBER x9
                   : "=&r"(old), "=&r"(sum), "+Q"(*p) : "r"(by) : "memory");
  return old;
}
int bad_add_early(int *p, int by) {
  int old, sum, failed;
  __asm__ volatile("1: ldxr %w0, %3; add %w1, %w0, %w4; stlxr %w2, %w1, %3; cbnz %w2, 1b" //EXPECT ASM_EARLY_CLOBBER after it has written 'old'
                   : "=r"(old), "=&r"(sum), "=&r"(failed), "+Q"(*p) : "r"(by) : "memory");
  return old;
}
