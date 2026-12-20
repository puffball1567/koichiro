// @threadsafe file
#include "table.h"
void take(struct entry *e) {
  // @lock_start(table: table_lock)
  pthread_mutex_lock(&table_lock);
  e->refs++;
  pthread_mutex_unlock(&table_lock);
  // @lock_end(table)
}
