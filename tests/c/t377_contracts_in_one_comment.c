#include <stdlib.h>
// @koichiro file
// SEVERAL CONTRACTS IN ONE COMMENT.
//
// Each contract is read with its own argument. The one of `@borrows(name)` does not belong to the
// `@owns` before it, so that the result is owned by the caller, and the second `@borrows` counts too.

/* @mem t::item { alloc: malloc, free: free } */
struct item { int count; };

// @owns @borrows(name)
struct item *item_new(const char *name);

/* @borrows(name)
 * @owns */
struct item *item_find(const char *name);

// @owns the result, which has as many places as (count) says
struct item *item_sized(int count);

// @borrows(a), @borrows(b)
int item_compare(struct item *a, struct item *b);

// @borrows(a) @frees(b)
void item_join(struct item *a, struct item *b);

int lost_new(const char *name) { // @borrows(name)
    struct item *i = item_new(name); //EXPECT LEAK
    return i ? 1 : 0;
}

int lost_find(const char *name) { // @borrows(name)
    struct item *i = item_find(name); //EXPECT LEAK
    return i ? 1 : 0;
}

int lost_sized(void) {
    struct item *i = item_sized(4); //EXPECT LEAK
    return i ? 1 : 0;
}

void joined_twice(const char *name) { // @borrows(name)
    struct item *a = item_new(name);
    struct item *b = item_new(name);
    if (a && b) {
        item_join(a, b);
        free(b); //EXPECT DOUBLE_FREE
    } else {
        free(b);
    }
    free(a);
}

int compared(const char *name) { // @borrows(name)
    struct item *a = item_new(name);
    struct item *b = item_find(name);
    int same = a && b && item_compare(a, b) == 0;
    free(a);
    free(b);
    return same;
}
