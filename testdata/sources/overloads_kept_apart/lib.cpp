// @koichiro file
// @borrows(p)
void look(int *p) { *p = 2; }
// @borrows(p)
void one(int *p) noexcept { *p = 2; }
