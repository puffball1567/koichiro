//go:build ignore

// What the generated list of instructions tells the harness. Nothing here says what an instruction
// is claimed to do, apart from the places in memory its addresses are made to point to.
#ifndef HARNESS_H
#define HARNESS_H

#include "state.h"

#define KX_WINDOWS 4
#define KX_TRACED 12

// Registers are numbered by their place in the state: general ones from 0, vectors from 100.
#define KX_VECTOR_ID 100

// A place in memory: [base + index*scale + lo, base + index*scale + hi).
struct kx_window {
    int base, index; // index is -1 for none
    int scale;
    int lo, hi;
    int loose;    // the bounds are not known: the place is in the middle of its page
    int readonly; // nothing is said to write there
};

struct kx_item {
    void (*code)(void);
    void (*other)(void); // arm64: the same instruction for the runs that keep x28
    int windows;
    struct kx_window window[KX_WINDOWS];
    int littles; // registers that hold a small number, such as the count of rep
    int little[4];
    int traced;
    int trace[KX_TRACED]; // the registers whose values are written out
    int mmx;              // the x87 registers start as those of MMX
    int uses_x27, uses_x28;
};

extern const struct kx_item kx_items[];
extern const int kx_item_count;

#endif
