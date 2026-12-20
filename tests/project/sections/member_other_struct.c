// @threadsafe file
#include "table.h"
void keep(struct queue *b) {
  // @lock_start(slots: b->lock)
  pthread_mutex_lock(&b->lock);
  b->slot->refs++;
  pthread_mutex_unlock(&b->lock);
  // @lock_end(slots)
}
