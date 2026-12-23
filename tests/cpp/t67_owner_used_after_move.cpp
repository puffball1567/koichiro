// AN OWNER DEREFERENCED AFTER ITS CONTENT WAS MOVED OUT holds a null pointer. `->`, `*` and `[]`
// are uses wherever in an expression they stand.
// @koichiro file
#include <memory>
#include <utility>
struct Part { int n; Part *next; std::unique_ptr<int> in; void go() noexcept; };
using Held = std::unique_ptr<Part>;
void give(Held p) noexcept;
void see(int) noexcept;
void both(int, Held p) noexcept;
void refer(int, Held &&p) noexcept;
struct Keeps { Held h; explicit Keeps(Held &&p) noexcept : h(std::move(p)) {} };

void written(Held p) noexcept { give(std::move(p)); p->n = 1; }             //EXPECT USE_AFTER_MOVE
void starred(Held p) noexcept { give(std::move(p)); (*p).n = 1; }           //EXPECT USE_AFTER_MOVE
void counted(Held p) noexcept { give(std::move(p)); p->n++; }               //EXPECT USE_AFTER_MOVE
void initial(Held p) noexcept { give(std::move(p)); int x = p->n; see(x); } //EXPECT USE_AFTER_MOVE
void argument(Held p) noexcept { give(std::move(p)); see(p->n); }           //EXPECT USE_AFTER_MOVE
void further(Held p) noexcept { give(std::move(p)); p->next->n = 1; }       //EXPECT USE_AFTER_MOVE
void called(Held p) noexcept { give(std::move(p)); p->go(); }               //EXPECT USE_AFTER_MOVE
int  returned(Held p) noexcept { give(std::move(p)); return p->n; }         //EXPECT USE_AFTER_MOVE
void tested(Held p) noexcept { give(std::move(p)); if (p->n) {} }           //EXPECT USE_AFTER_MOVE
void built(Held p) noexcept { Keeps k(std::move(p)); p->n = 1; }            //EXPECT USE_AFTER_MOVE
// the parameter takes `p` when the arguments are evaluated, in no given order
void unordered(Held p) noexcept { both(p->n, std::move(p)); }               //EXPECT USE_AFTER_MOVE

void by_reference(Held p) noexcept { refer(p->n, std::move(p)); }
void before(Held p) noexcept { p->n = 1; int x = p->n; give(std::move(p)); see(x); }
void given_again(Held p) noexcept { give(std::move(p)); p = std::make_unique<Part>(); }
void moved_once(Held p) noexcept { Keeps k(std::move(p)); }
