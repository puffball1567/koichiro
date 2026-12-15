// @koichiro
// @spatial
// @initcheck
// With every check a function needs enabled for the file, no function is left unchecked: the
// count reaches every function. That says the checks ran, not that they passed: the findings
// are reported as usual.
#include <stdlib.h>

int table[16];

int pick(int i) {
    if (i < 0 || i >= 16) return 0;
    return table[i];
}

int late(int flag) {
    int v;
    if (flag) v = 1;
    return v;   //EXPECT USE_OF_UNINITIALIZED
}

int add(int a, int b) {
    return a + b;
}
//COV functions=3 settled=3 check.ownership=1/2/0 check.bounds=1/2/0 check.initialisation=1/2/0
