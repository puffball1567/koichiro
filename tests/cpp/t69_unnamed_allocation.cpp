// `new` WHERE NO VARIABLE HOLDS THE RESULT: an owner class takes it, anything else has to say so.
// @koichiro file
// @mem m { free: delete }
#include <memory>
struct Part { int n = 0; int count() const noexcept { return n; } };
// @borrows(p)
void look(const Part *p) noexcept;
// @moves(p)
void take(Part *p) noexcept;
void keep(std::unique_ptr<Part> p) noexcept;
// @owns
Part *make() noexcept;

void lent() { look(new Part); }                         //EXPECT LEAK
int read_through() { return make()->n; }                //EXPECT LEAK
int called_on() { int n = make()->count(); return n; }  //EXPECT LEAK

void given() { take(new Part); }
void owned() { std::unique_ptr<Part> p(new Part); }
void owned_at_once() { keep(std::unique_ptr<Part>(new Part)); }
void owned_result() { std::unique_ptr<Part> p(make()); }
void owned_later() { std::unique_ptr<Part> p; p.reset(new Part); }
void shared() { auto p = std::shared_ptr<Part>(new Part); }
