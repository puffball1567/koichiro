// @koichiro file
struct Foo { int v; };

/* @owns */
Foo *make_foo() {
    /* @mem foo { free: delete, owner: p } */
    Foo *p = new Foo{1};
    return p;
}
