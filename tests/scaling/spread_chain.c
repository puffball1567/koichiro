/* Analysis input only (never compiled or run): the object of the first variable gets one variable
   further per iteration and is released twice in the end. A short chain converges within the loop
   analysis limit; a long one does not, and must then be refused rather than judged from an
   incomplete view. */
#include <stdlib.h>
// @koichiro file
/* @mem demo::block { alloc: malloc, free: free } */
int spread_6(int k) {
  char *p0 = malloc(8);
  char *p1 = malloc(8);
  char *p2 = malloc(8);
  char *p3 = malloc(8);
  char *p4 = malloc(8);
  char *p5 = malloc(8);
  char *p6 = malloc(8);
  for (int i = 0; i < k; i++) {
    free(p6);
    p6 = p5;
    p5 = p4;
    p4 = p3;
    p3 = p2;
    p2 = p1;
    p1 = p0;
  }
  free(p0);
  return 0;
}

int spread_20(int k) {
  char *p0 = malloc(8);
  char *p1 = malloc(8);
  char *p2 = malloc(8);
  char *p3 = malloc(8);
  char *p4 = malloc(8);
  char *p5 = malloc(8);
  char *p6 = malloc(8);
  char *p7 = malloc(8);
  char *p8 = malloc(8);
  char *p9 = malloc(8);
  char *p10 = malloc(8);
  char *p11 = malloc(8);
  char *p12 = malloc(8);
  char *p13 = malloc(8);
  char *p14 = malloc(8);
  char *p15 = malloc(8);
  char *p16 = malloc(8);
  char *p17 = malloc(8);
  char *p18 = malloc(8);
  char *p19 = malloc(8);
  char *p20 = malloc(8);
  for (int i = 0; i < k; i++) {
    free(p20);
    p20 = p19;
    p19 = p18;
    p18 = p17;
    p17 = p16;
    p16 = p15;
    p15 = p14;
    p14 = p13;
    p13 = p12;
    p12 = p11;
    p11 = p10;
    p10 = p9;
    p9 = p8;
    p8 = p7;
    p7 = p6;
    p6 = p5;
    p5 = p4;
    p4 = p3;
    p3 = p2;
    p2 = p1;
    p1 = p0;
  }
  free(p0);
  return 0;
}
