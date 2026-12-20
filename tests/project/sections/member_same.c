// @threadsafe file
#include "table.h"
void keep(struct bucket *other) {
  // @lock_start(slots: other->lock)
  pthread_mutex_lock(&other->lock);
  other->slot->refs++;
  pthread_mutex_unlock(&other->lock);
  // @lock_end(slots)
}
