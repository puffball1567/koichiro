// @threadsafe file
#include "table.h"
void give(struct entry *e) { e->refs--; }
