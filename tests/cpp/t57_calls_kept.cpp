// @koichiro file
// A declared `@calls` set in C++: a constructor's member initialiser is a store like any other.
static void ordinary() { }
static void other() { }
struct Ops {
  // @calls(ordinary)
  void (*cb)();
  Ops() : cb(other) { }   //EXPECT UNDECLARED_FN_TARGET
  void run() { cb(); }   //EXPECT FN_TARGETS_NOT_KEPT
};
struct Fine {
  // @calls(ordinary)
  void (*cb)();
  Fine() : cb(ordinary) { }
  void run() { cb(); }
};
