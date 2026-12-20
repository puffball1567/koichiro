// @threadsafe file
#include "table.h"
void give(struct entry *e) {
  // @lock_start(table: other_lock)
  pthread_mutex_lock(&other_lock);
  e->refs++;
  pthread_mutex_unlock(&other_lock);
  // @lock_end(table)
}
