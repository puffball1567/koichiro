// `@nothrow` lets callers be checked as if no exception came out of a function. Where its body is
// there to be read, none may: a `throw`, a call to a function that may throw and a plain `new`
// have to be caught inside.
// @koichiro file
#include <new>
void may_throw();
void quiet() noexcept;
int number();

// @nothrow
void calls_a_quiet_one() { quiet(); }
// @nothrow
void catches_everything() { try { may_throw(); } catch (...) { quiet(); } }
// @nothrow
void declared_elsewhere();
// @nothrow
void relies_on_a_declaration() { declared_elsewhere(); }

// @nothrow
void calls_a_throwing_one() { may_throw(); }               //EXPECT CONTRACT_NOT_HONORED
// @nothrow
void throws(int x) { if (x) throw 1; }                     //EXPECT CONTRACT_NOT_HONORED
// @nothrow
int in_an_expression() { return number() + 1; }            //EXPECT CONTRACT_NOT_HONORED
// @nothrow
void catches_one_type() { try { may_throw(); } catch (int) {} }   //EXPECT CONTRACT_NOT_HONORED
// @nothrow
void throws_it_again() { try { may_throw(); } catch (...) { throw; } }  //EXPECT CONTRACT_NOT_HONORED
// @nothrow
int in_a_condition() { if (number()) quiet(); return 0; }  //EXPECT CONTRACT_NOT_HONORED
// @nothrow
int *in_an_allocation() { return new int(1); }             //EXPECT CONTRACT_NOT_HONORED
