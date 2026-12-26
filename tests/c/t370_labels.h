#ifndef T370_LABELS_H
#define T370_LABELS_H
#define LINKED_AS(name) __asm__(name)
void labelled_in_header(int *p) LINKED_AS("free");
#endif
