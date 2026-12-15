// Every function is counted for every check, whether or not the check runs on it: the check
// ran and the function holds something it looks at, the function holds nothing it looks at, or
// the function holds something and the check did not run. Here no opt-in check is enabled, so
// the subscript in `pick` and the read in `late` are counted as not checked, and only `add`
// and `make` are left with nothing unchecked.
#include <stdlib.h>

int table[16];

int pick(int i) {
    return table[i];
}

int late(int flag) {
    int v;
    if (flag) v = 1;
    return v;
}

int add(int a, int b) {
    return a + b;
}

void make(void) {
    /* @mem demo::buf { free: free, owner: p } */
    char *p = malloc(8);
    free(p);
}
//COV functions=4 settled=2 check.ownership=2/2/0 check.bounds=0/3/1 check.locks=0/4/0 check.initialisation=0/3/1 check.taggedUnions=0/4/0 check.references=0/4/0
