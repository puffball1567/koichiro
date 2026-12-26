// Of two overloads only one is defined, and annotated, in lib.cpp. The other stays undeclared.
// @koichiro file
// @mem m { free: delete }
void look(int *);
void look(int *, int);
void one(int *) noexcept;
void unknown() { int *p = new int(1); look(p, 1); }
void known() { int *p = new int(1); one(p); delete p; }
