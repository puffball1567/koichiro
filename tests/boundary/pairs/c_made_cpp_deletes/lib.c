// @koichiro file
#include <stdlib.h>

/* @mem node { alloc: malloc, free: free } */

/* @owns */
int *make_node(void) {
    int *p = (int *)malloc(sizeof(int));
    return p;
}

/* @frees(p) */
void drop_node(int *p) {
    free(p);
}

/* @frees(p) */
void retire_node(int *p) {
    drop_node(p);
}
