//go:build ignore

// Runs instructions one at a time and writes down what they did: which bits of which registers and
// which bytes of memory changed, which of them the result depended on, and where memory was touched.
// It knows nothing of what an instruction is supposed to do. The output is a line of JSON for each.
//
// Every place in memory is a page with memory on both sides that nothing may touch. It is used at the
// lower end of the page, at the upper end, and, where nothing should be written, write protected.
#if defined(__linux__) && !defined(_GNU_SOURCE)
#define _GNU_SOURCE
#endif
#if defined(__APPLE__) && !defined(_XOPEN_SOURCE)
#define _XOPEN_SOURCE 700
#define _DARWIN_C_SOURCE
#endif

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "harness.h"

#if defined(_WIN32)
#define WIN32_LEAN_AND_MEAN
#define NOGDI
#define NOUSER
#define NOMINMAX
#include <windows.h>
#else
#include <signal.h>
#include <sys/mman.h>
#include <ucontext.h>
#include <unistd.h>
#endif
#if defined(__linux__) && defined(__aarch64__)
#include <sys/auxv.h>
#include <sys/prctl.h>
#endif

typedef uint8_t u8;
typedef uint64_t u64;

struct state {
    _Alignas(64) u8 b[KX_STATE];
};

struct state kx_in, kx_out;
void (*kx_target)(void);
int kx_level;     // x86-64: 0 SSE, 1 AVX, 2 AVX-512. arm64: 1 with SVE.
int kx_keeps_x27; // arm64: the register that this run leaves to the instruction

void kx_run(void);
void kx_recover(void);

// ---- registers

enum kind { GENERAL, POINTER, FLAGS, VECTOR, MASK, FAULTS, X87, STATUS, CONTROL };

struct reg {
    char name[8];
    int offset, size;
    enum kind kind;
    int fixed; // never given a value of its own
};

static struct reg regs[96];
static int nregs;
static int vector_bytes = 16;

static void add_reg(const char *name, int number, int offset, int size, enum kind kind) {
    struct reg *r = &regs[nregs++];
    if (number >= 0)
        snprintf(r->name, sizeof r->name, "%s%d", name, number);
    else
        snprintf(r->name, sizeof r->name, "%s", name);
    r->offset = offset;
    r->size = size;
    r->kind = kind;
}

static u64 get64(const struct state *s, int offset) {
    u64 v;
    memcpy(&v, s->b + offset, 8);
    return v;
}

static void put64(struct state *s, int offset, u64 v) { memcpy(s->b + offset, &v, 8); }

static int offset_of(int id) {
    return id < KX_VECTOR_ID ? id * 8 : KX_VECTORS + (id - KX_VECTOR_ID) * KX_VECTOR;
}

#if defined(__x86_64__)

#define GENERALS 16
#define EQUAL_ID 2 // with number 0, what cmpxchg16b compares
#define SP_ID 4
// The condition flags, and with them the direction, alignment and identification flags.
#define FLAG_BITS 0x240cd5ull
#define CONDITIONS 0x8d5ull
static const u64 each_flag[] = {0x1, 0x4, 0x10, 0x40, 0x80, 0x800};

static void cpuid(unsigned leaf, unsigned sub, unsigned r[4]) {
    __asm__ volatile("cpuid" : "=a"(r[0]), "=b"(r[1]), "=c"(r[2]), "=d"(r[3]) : "a"(leaf), "c"(sub));
}

static void find_registers(void) {
    static const char *const names[] = {"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi"};
    unsigned r[4], xcr0 = 0, high;
    cpuid(1, 0, r);
    if ((r[2] >> 27 & 1) && (r[2] >> 28 & 1)) {
        __asm__ volatile("xgetbv" : "=a"(xcr0), "=d"(high) : "c"(0));
        if ((xcr0 & 6) == 6)
            kx_level = 1;
        cpuid(0, 0, r);
        if (kx_level && r[0] >= 7) {
            cpuid(7, 0, r);
            // AVX512F and AVX512BW: the masks have 64 bits then
            if ((xcr0 & 0xe6) == 0xe6 && (r[1] >> 16 & 1) && (r[1] >> 30 & 1))
                kx_level = 2;
        }
    }
    vector_bytes = 16 << kx_level;
    for (int i = 0; i < 16; i++) {
        if (i < 8)
            add_reg(names[i], -1, 8 * i, 8, i == SP_ID ? POINTER : GENERAL);
        else
            add_reg("r", i, 8 * i, 8, GENERAL);
    }
    add_reg("flags", -1, KX_FLAGS, 8, FLAGS);
    for (int i = 0; i < (kx_level == 2 ? 32 : 16); i++)
        add_reg("zmm", i, KX_VECTORS + KX_VECTOR * i, vector_bytes, VECTOR);
    for (int i = 0; i < 8 && kx_level == 2; i++)
        add_reg("k", i, KX_MASKS + 8 * i, 8, MASK);
    for (int i = 0; i < 8; i++)
        add_reg("st", i, KX_FX + 32 + 16 * i, 10, X87);
    add_reg("fcw", -1, KX_FX, 2, CONTROL);
    add_reg("fsw", -1, KX_FX + 2, 2, STATUS);
    add_reg("ftw", -1, KX_FX + 4, 1, STATUS);
    add_reg("mxcsr", -1, KX_FX + 24, 4, CONTROL);
}

#else

#define GENERALS 31
#define EQUAL_ID 1 // with number 0, what casp compares when it is given them
#define SP_ID 31
#define FLAG_BITS 0xf0000000ull
#define CONDITIONS 0xf0000000ull
static const u64 each_flag[] = {0x10000000, 0x20000000, 0x40000000, 0x80000000};

#if defined(__linux__)
u64 kx_sve_bytes(void);
#endif

static void find_registers(void) {
#if defined(__linux__)
    if (getauxval(AT_HWCAP) & (1ul << 22)) {
        // Vectors wider than the harness keeps are made narrower for this process.
        if (kx_sve_bytes() > KX_VECTOR)
            prctl(50 /* PR_SVE_SET_VL */, KX_VECTOR);
        if (kx_sve_bytes() <= KX_VECTOR) {
            kx_level = 1;
            vector_bytes = (int)kx_sve_bytes();
        }
    }
#endif
    for (int i = 0; i < 31; i++) {
        add_reg("x", i, 8 * i, 8, GENERAL);
#if defined(__APPLE__) || defined(_WIN32)
        if (i == 18) // belongs to the system
            nregs--;
#endif
    }
    add_reg("sp", -1, KX_SP, 8, POINTER);
    add_reg("nzcv", -1, KX_FLAGS, 8, FLAGS);
    for (int i = 0; i < 32; i++)
        add_reg("z", i, KX_VECTORS + KX_VECTOR * i, vector_bytes, VECTOR);
    for (int i = 0; i < 16 && kx_level; i++)
        add_reg("p", i, KX_MASKS + 8 * i, vector_bytes / 8, MASK);
    if (kx_level)
        add_reg("ffr", -1, KX_FFR, vector_bytes / 8, FAULTS);
    add_reg("fpcr", -1, KX_FPCR, 8, CONTROL);
    add_reg("fpsr", -1, KX_FPSR, 8, STATUS);
}

#endif

// ---- memory

#define SLOT ((size_t)64 << 20) // memory that nothing may touch, with one window in the middle
#define STACK KX_WINDOWS        // the window of the stack pointer, where no other has it
#define SLOTS (KX_WINDOWS + 1)
#define TRAP_STEP 0x20000
#define LARGEST 65536

static u8 *reserved, *trap;
static size_t page;

struct memory {
    u8 *start;
    size_t size;
    u8 before[LARGEST];
    u8 *target; // what base + index*scale is
    int used;
};
static struct memory mem[SLOTS];

static void fail(const char *what) {
    fprintf(stderr, "harness: %s\n", what);
    exit(3);
}

#if defined(_WIN32)
static u8 *reserve(size_t n) { return VirtualAlloc(NULL, n, MEM_RESERVE, PAGE_NOACCESS); }
static int commit(u8 *p, size_t n) { return VirtualAlloc(p, n, MEM_COMMIT, PAGE_READWRITE) != NULL; }
static void protect(u8 *p, size_t n, int readonly) {
    DWORD old;
    if (!VirtualProtect(p, n, readonly ? PAGE_READONLY : PAGE_READWRITE, &old))
        fail("VirtualProtect");
}
static size_t page_size(void) {
    SYSTEM_INFO info;
    GetSystemInfo(&info);
    return info.dwPageSize;
}
#else
#if !defined(MAP_NORESERVE)
#define MAP_NORESERVE 0
#endif
static u8 *reserve(size_t n) {
    void *p = mmap(NULL, n, PROT_NONE, MAP_PRIVATE | MAP_ANON | MAP_NORESERVE, -1, 0);
    return p == MAP_FAILED ? NULL : p;
}
static int commit(u8 *p, size_t n) { return mprotect(p, n, PROT_READ | PROT_WRITE) == 0; }
static void protect(u8 *p, size_t n, int readonly) {
    if (mprotect(p, n, readonly ? PROT_READ : PROT_READ | PROT_WRITE) != 0)
        fail("mprotect");
}
static size_t page_size(void) { return (size_t)sysconf(_SC_PAGESIZE); }
#endif

static void find_memory(void) {
    page = page_size();
    if (page > LARGEST)
        fail("the pages are too large");
    reserved = reserve(SLOT * (SLOTS + 1));
    if (!reserved)
        fail("no memory");
    trap = reserved + SLOT * SLOTS + SLOT / 2;
}

// Windows writes the record of a fault to the stack of the code that caused it: a window with the
// stack pointer has room for it there, and the stack pointer stays in the middle.
static void open_window(int w, int stack) {
#if defined(_WIN32)
    size_t size = stack ? LARGEST : page;
#else
    size_t size = page;
    (void)stack;
#endif
    u8 *start = reserved + SLOT * w + SLOT / 2;
    if (mem[w].size < size && !commit(start, size))
        fail("no memory");
    if (mem[w].size < size)
        mem[w].size = size;
    mem[w].start = start;
}

// ---- faults

enum fault { NONE, ILLEGAL, ARITHMETIC, PROTECTION, ALIGNMENT, ACCESS, OTHER };

struct outcome {
    enum fault fault;
    u64 address;
    int left; // the fault was not at the instruction
};

static volatile int running;
static volatile struct outcome last;

// Notes a fault and says whether it was one of the instruction under test. A second one in the same run
// is of the harness, on its way back from the first: to go on from there again would never end.
static int note_fault(enum fault fault, u64 address, u64 pc) {
    if (!running || last.fault != NONE)
        return 0;
    last.fault = fault;
    last.address = address;
    last.left = pc - (u64)(uintptr_t)kx_target > 15;
    return 1;
}

#if defined(_WIN32)

static LONG CALLBACK on_exception(EXCEPTION_POINTERS *e) {
    EXCEPTION_RECORD *r = e->ExceptionRecord;
    enum fault fault = OTHER;
    u64 address = 0, pc;
    switch (r->ExceptionCode) {
    case EXCEPTION_ILLEGAL_INSTRUCTION:
        fault = ILLEGAL;
        break;
    case EXCEPTION_PRIV_INSTRUCTION:
        fault = PROTECTION;
        break;
    case EXCEPTION_DATATYPE_MISALIGNMENT:
        fault = ALIGNMENT;
        break;
    case EXCEPTION_INT_DIVIDE_BY_ZERO:
    case EXCEPTION_INT_OVERFLOW:
        fault = ARITHMETIC;
        break;
    case EXCEPTION_ACCESS_VIOLATION:
        address = r->ExceptionInformation[1];
        // a general protection fault of x86-64 has no address
        fault = address == ~(u64)0 ? PROTECTION : ACCESS;
        break;
    }
#if defined(__x86_64__)
    pc = e->ContextRecord->Rip;
#else
    pc = e->ContextRecord->Pc;
#endif
    if (!note_fault(fault, address, pc))
        return EXCEPTION_CONTINUE_SEARCH;
#if defined(__x86_64__)
    e->ContextRecord->Rip = (u64)(uintptr_t)kx_recover;
#else
    e->ContextRecord->Pc = (u64)(uintptr_t)kx_recover;
#endif
    return EXCEPTION_CONTINUE_EXECUTION;
}

static void catch_faults(void) {
    if (!AddVectoredExceptionHandler(1, on_exception))
        fail("AddVectoredExceptionHandler");
}

#else

#if defined(__linux__) && defined(__x86_64__)
#define PC(uc) ((uc)->uc_mcontext.gregs[REG_RIP])
#define TRAPNO(uc) ((uc)->uc_mcontext.gregs[REG_TRAPNO])
#elif defined(__linux__)
#define PC(uc) ((uc)->uc_mcontext.pc)
#elif defined(__x86_64__)
#define PC(uc) ((uc)->uc_mcontext->__ss.__rip)
#define TRAPNO(uc) ((uc)->uc_mcontext->__es.__trapno)
#else
#define PC(uc) ((uc)->uc_mcontext->__ss.__pc)
#endif

// A fault that is not of the instruction under test ends the program, but not by the signal: that would
// be logged as a crash by the system. The exit status is 100 and the number of the signal.
static void give_up(int sig, u64 address) {
    char text[] = "signal 00 at 0x0000000000000000, outside of the instruction\n";
    text[7] = (char)('0' + sig / 10 % 10);
    text[8] = (char)('0' + sig % 10);
    for (int i = 0; i < 16; i++)
        text[15 + i] = "0123456789abcdef"[address >> (60 - 4 * i) & 15];
    if (write(2, text, sizeof text - 1) < 0)
        _exit(99);
    _exit(100 + sig);
}

static void on_signal(int sig, siginfo_t *info, void *context) {
    ucontext_t *uc = context;
    enum fault fault = OTHER;
    u64 address = (u64)(uintptr_t)info->si_addr;
    switch (sig) {
    case SIGILL:
        fault = ILLEGAL;
        break;
    case SIGFPE:
        fault = ARITHMETIC;
        break;
    case SIGSEGV:
    case SIGBUS:
        fault = ACCESS;
#if defined(__x86_64__)
        if (TRAPNO(uc) != 14) // anything but a page fault has no address
            fault = PROTECTION;
#if defined(__APPLE__)
        address = uc->uc_mcontext->__es.__faultvaddr;
#endif
#elif defined(__APPLE__)
        address = uc->uc_mcontext->__es.__far;
        if ((uc->uc_mcontext->__es.__esr & 0x3f) == 0x21 || uc->uc_mcontext->__es.__esr >> 26 == 0x26)
            fault = ALIGNMENT;
#else
        if (sig == SIGBUS && info->si_code == BUS_ADRALN)
            fault = ALIGNMENT;
#endif
        break;
    }
    if (sig == SIGABRT || !note_fault(fault, address, (u64)PC(uc)))
        give_up(sig, address);
    PC(uc) = (uintptr_t)kx_recover;
}

static void catch_faults(void) {
    static const int signals[] = {SIGILL, SIGFPE, SIGSEGV, SIGBUS, SIGTRAP, SIGSYS, SIGABRT};
    stack_t stack;
    struct sigaction action;
    memset(&stack, 0, sizeof stack);
    stack.ss_size = 1 << 18;
    stack.ss_sp = malloc(stack.ss_size);
    if (!stack.ss_sp || sigaltstack(&stack, NULL) != 0)
        fail("sigaltstack");
    memset(&action, 0, sizeof action);
    action.sa_sigaction = on_signal;
    action.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_NODEFER;
    for (size_t i = 0; i < sizeof signals / sizeof *signals; i++)
        if (sigaction(signals[i], &action, NULL) != 0)
            fail("sigaction");
}

#endif

// ---- states to start from

static u64 seed;

static u64 next(void) {
    seed ^= seed << 13;
    seed ^= seed >> 7;
    seed ^= seed << 17;
    return seed * 0x2545f4914f6cdd1dull;
}

// The registers are varied one after the other in the states up to VARIED.
enum { RANDOM, ZERO, NUMBERS, SMALL, EQUAL, EQUAL2, TRAPS, ONES, SPECIAL, RANDOM2, MIXED, STATES = MIXED + 10 };
#define VARIED EQUAL2
enum placement { UPPER, LOWER, PROTECTED, PLACEMENTS };

static const struct kx_item *item;
static u8 addressing[GENERALS + 1]; // the general registers that make up addresses and counts

static void fill(int state, u8 *p, size_t n, int salt) {
    static const uint32_t special[] = {0x7fc00000, 0xff800000, 0x80000000, 0x00000001,
                                       0x7f800001, 0x7f800000, 0x3f800000, 0x7fffffff};
    for (size_t i = 0; i + 4 <= n; i += 4) {
        uint32_t v = (uint32_t)(next() >> 32);
        float f;
        switch (state) {
        case ZERO:
            v = 0;
            break;
        case ONES:
            v = 0xffffffff;
            break;
        case NUMBERS: // floats, and doubles of a common size
            f = (float)(int)(v % 2000) / 8 - 100;
            memcpy(&v, &f, 4);
            break;
        case SMALL:
            v = i % 8 ? 0 : v % 16 + 1;
            break;
        case SPECIAL:
            v = special[(i / 4 + (size_t)salt) % 8];
            break;
        case EQUAL:
        case EQUAL2:
            v = 0x5a5a5a5a;
            break;
        }
        memcpy(p + i, &v, 4);
    }
}

// One of the numbers an index or a count has in the state.
static u64 small_number(int state) {
    static const u64 numbers[] = {2, 1, 3, 0};
    return numbers[state % 4];
}

static int window_of_sp(void) {
    for (int w = 0; w < item->windows; w++)
        if (item->window[w].base == SP_ID)
            return w;
    return STACK;
}

// Makes the state and the memory a run starts from. Returns 0 if the addresses cannot be made.
static int prepare(int state, enum placement placement) {
    seed = 0x9e3779b97f4a7c15ull * (u64)(state + 1) ^ 0xd1b54a32d192ed03ull;
    memset(&kx_in, 0, sizeof kx_in);
    for (int i = 0; i < nregs; i++) {
        struct reg *r = &regs[i];
        u8 *p = kx_in.b + r->offset;
        u8 bytes[KX_VECTOR];
        switch (r->kind) {
        case GENERAL:
            fill(state, bytes, 8, i);
            memcpy(p, bytes, 8);
            // A comparison with memory or a register succeeds, and what is stored then is different.
            if ((state == EQUAL && i != 0 && i != EQUAL_ID) || (state == EQUAL2 && i == 2))
                put64(&kx_in, r->offset, next());
            // The upper half of a dividend that lets a division succeed.
            if (state == NUMBERS)
                put64(&kx_in, r->offset, next() % 1000 + 1);
            // For any two registers there is a state where the first is small and the second is not,
            // as a shift needs that shows all of what it reads.
            if (state >= MIXED) {
                u64 v = next();
                int little = (r->offset / 8 >> (state - MIXED) / 2 & 1) ^ ((state - MIXED) & 1);
                put64(&kx_in, r->offset, !little ? next() : v & 1 ? v >> 8 & 3 : v >> 8 & 63);
            }
            if (state == TRAPS)
                put64(&kx_in, r->offset, (u64)(uintptr_t)(trap + r->offset / 8 * TRAP_STEP));
            break;
        case VECTOR:
        case MASK:
            fill(state, bytes, KX_VECTOR, i);
            memcpy(p, bytes, (size_t)r->size);
            break;
        case FAULTS: // only ones below zeros have a meaning
            put64(&kx_in, r->offset, ((1ull << (next() >> 8) % 8) - 1) & 0xff);
            break;
        case FLAGS:
            put64(&kx_in, r->offset,
                  (state == ZERO ? 0 : state == ONES ? ~0ull : next()) & CONDITIONS);
            break;
        default:
            break;
        }
    }
#if defined(__x86_64__)
    kx_in.b[KX_FLAGS] |= 2;
    kx_in.b[KX_FX] = 0x7f;
    kx_in.b[KX_FX + 1] = 3;
    kx_in.b[KX_FX + 24] = 0x80;
    kx_in.b[KX_FX + 25] = 0x1f;
    // Four numbers on the x87 stack and four free places; for MMX all are in use from number 0.
    kx_in.b[KX_FX + 3] = item->mmx ? 0 : 4 << 3;
    kx_in.b[KX_FX + 4] = item->mmx ? 0xff : 0xf0;
    for (int i = 0; i < 8; i++) {
        u64 v = next();
        u8 *p = kx_in.b + KX_FX + 32 + 16 * i;
        if (item->mmx)
            fill(state, (u8 *)&v, 8, i);
        else
            v |= 1ull << 63;
        memcpy(p, &v, 8);
        p[8] = item->mmx && state != RANDOM ? 0xff : (u8)(0xf8 + i);
        p[9] = item->mmx && state != RANDOM ? 0xff : 0x3f;
    }
    // A run leaves these as they are.
    if (kx_level < 2)
        memset(kx_in.b + KX_MASKS, 0, 64);
#endif

    int sp_window = window_of_sp();
    for (int w = 0; w < SLOTS; w++) {
        mem[w].used = w < item->windows || (w == STACK && sp_window == STACK);
        if (!mem[w].used)
            continue;
        open_window(w, w == sp_window);
        fill(state, mem[w].before, mem[w].size, w);
    }
    for (int i = 0; i < item->littles; i++)
        put64(&kx_in, offset_of(item->little[i]), small_number(state));

    for (int w = 0; w < SLOTS; w++) {
        struct memory *m = &mem[w];
        if (!m->used)
            continue;
        const struct kx_window *k = w < item->windows ? &item->window[w] : NULL;
        u8 *target = m->start + m->size / 2;
        int loose = !k || k->loose;
#if defined(_WIN32)
        loose |= w == sp_window;
        if (w == sp_window)
            target = m->start + m->size / 4 * 3;
#endif
        if (!loose) {
            if ((size_t)(k->hi - k->lo) > m->size)
                return 0;
            target = placement == LOWER ? m->start - k->lo : m->start + m->size - k->hi;
#if defined(__aarch64__)
            if (k->base == SP_ID) { // must be a multiple of 16
                uintptr_t t = (uintptr_t)target;
                target = (u8 *)(placement == LOWER ? (t + 15) & ~(uintptr_t)15 : t & ~(uintptr_t)15);
            }
#endif
        }
        m->target = target;
        if (!k) {
            put64(&kx_in, offset_of(SP_ID), (u64)(uintptr_t)target);
            continue;
        }
        u64 base = (u64)(uintptr_t)target;
        if (k->index >= KX_VECTOR_ID) {
            // the same number in every lane, whether they have 32 bits or 64
            for (int i = 0; i < KX_VECTOR; i += 8)
                put64(&kx_in, offset_of(k->index) + i, small_number(state));
            // lanes of 32 bits then hold 0 in between, which is within the window as well
            base -= small_number(state) * (u64)k->scale;
        } else if (k->index >= 0) {
            put64(&kx_in, offset_of(k->index), small_number(state));
            base -= small_number(state) * (u64)k->scale;
        }
        if (k->index >= 0 && k->index == k->base) { // the place is a multiple of it
            base = (u64)(uintptr_t)target / (u64)(1 + k->scale);
            m->target = (u8 *)(uintptr_t)(base * (u64)(1 + k->scale));
        }
        put64(&kx_in, offset_of(k->base), base);
    }
#if !defined(_WIN32)
    if (state == TRAPS && sp_window == STACK)
        put64(&kx_in, offset_of(SP_ID), (u64)(uintptr_t)(trap + SP_ID * TRAP_STEP));
#endif
    return 1;
}

// ---- runs

struct result {
    struct outcome outcome;
    struct state out;
    u8 changed[SLOTS]; // whether after differs from before
    u8 after[SLOTS][LARGEST];
};

static struct result reference, varied, again;

static void run(struct result *r, int protect_them) {
    for (int w = 0; w < SLOTS; w++) {
        if (!mem[w].used)
            continue;
        memcpy(mem[w].start, mem[w].before, mem[w].size);
        if (protect_them && w < item->windows && item->window[w].readonly && w != window_of_sp())
            protect(mem[w].start, mem[w].size, 1);
    }
    kx_out = kx_in;
    last.fault = NONE;
    last.left = 0;
    last.address = 0;
    kx_target = kx_keeps_x27 || !item->other ? item->code : item->other;
    running = 1;
    kx_run();
    running = 0;
    r->outcome.fault = last.fault;
    r->outcome.address = last.address;
    r->outcome.left = last.left;
    put64(&kx_out, KX_FLAGS, get64(&kx_out, KX_FLAGS) & FLAG_BITS);
    r->out = kx_out;
    for (int w = 0; w < SLOTS; w++) {
        r->changed[w] = 0;
        if (!mem[w].used)
            continue;
        if (protect_them && w < item->windows && item->window[w].readonly && w != window_of_sp())
            protect(mem[w].start, mem[w].size, 0);
        if (r->outcome.fault != NONE || memcmp(mem[w].start, mem[w].before, mem[w].size) == 0)
            continue;
        r->changed[w] = 1;
        memcpy(r->after[w], mem[w].start, mem[w].size);
    }
}

static const u8 *memory_after(const struct result *r, int w, const u8 *before) {
    return r->changed[w] ? r->after[w] : before;
}

// ---- what was seen

static struct state changed, depends, kept, unsteady;
static u8 mem_changed[SLOTS][2 * LARGEST], mem_depends[SLOTS][2 * LARGEST];
static struct outcome accesses[4];
static int access_window[4], naccesses;
static long access_offset[4];
static int faults[OTHER + 1], completed, went_elsewhere;
static u64 sp_change[8];
static int nsp_change;

// arm64: the register that the harness needs in this run, which says nothing.
static int ours(const struct reg *r) {
#if defined(__aarch64__)
    return r->offset == 8 * (kx_keeps_x27 ? 28 : 27);
#else
    (void)r;
    return 0;
#endif
}

static void note_registers(const struct result *r) {
    for (int i = 0; i < nregs; i++) {
        struct reg *g = &regs[i];
        if (ours(g))
            continue;
        for (int b = g->offset; b < g->offset + g->size; b++) {
            u8 before = kx_in.b[b];
            if (g->kind == FLAGS)
                before &= (u8)(FLAG_BITS >> 8 * (b - g->offset));
            changed.b[b] |= before ^ r->out.b[b];
        }
    }
    u64 d = get64(&r->out, offset_of(SP_ID)) - get64(&kx_in, offset_of(SP_ID));
    int k = 0;
    while (k < nsp_change && sp_change[k] != d)
        k++;
    if (k == nsp_change && k < 8)
        sp_change[nsp_change++] = d;
}

static void note_memory(const struct result *r) {
    for (int w = 0; w < SLOTS; w++) {
        if (!mem[w].used || !r->changed[w])
            continue;
        for (size_t i = 0; i < mem[w].size; i++)
            if (r->after[w][i] != mem[w].before[i])
                mem_changed[w][LARGEST + (mem[w].start + i - mem[w].target)] = 1;
    }
}

static void note_access(const struct outcome *o) {
    int window = -2;
    long offset = 0;
    u8 *p = (u8 *)(uintptr_t)o->address;
    if (p >= reserved && p < reserved + SLOT * SLOTS) {
        window = (int)((size_t)(p - reserved) / SLOT);
        offset = (long)(p - mem[window].target);
    } else if (p >= reserved && p < reserved + SLOT * (SLOTS + 1)) {
        window = -1;
        offset = (long)(p - trap);
    }
    for (int i = 0; i < naccesses; i++)
        if (access_window[i] == window && access_offset[i] == offset)
            return;
    if (naccesses == 4)
        return;
    accesses[naccesses] = *o;
    access_window[naccesses] = window;
    access_offset[naccesses++] = offset;
}

// Whether the results differ, apart from what is unsteady. With at >= 0 the bytes [at, at+n) of the
// state were varied, with window >= 0 those of a window: what merely stayed there is no difference.
static int differ(const struct result *a, const struct result *b, const struct state *in_a, int at,
                  int n, int window, const u8 *window_a, int mark) {
    int found = 0;
    if (a->outcome.fault != b->outcome.fault)
        return 1;
    if (a->outcome.fault != NONE)
        return 0;
    for (int i = 0; i < nregs; i++) {
        struct reg *g = &regs[i];
        if (ours(g) || memcmp(a->out.b + g->offset, b->out.b + g->offset, (size_t)g->size) == 0)
            continue;
        for (int k = g->offset; k < g->offset + g->size; k++) {
            u8 d = (a->out.b[k] ^ b->out.b[k]) & (u8)~unsteady.b[k];
            if (k >= at && k < at + n) {
                u8 input = in_a->b[k] ^ kx_in.b[k];
                u8 stayed = input & (u8)~(a->out.b[k] ^ in_a->b[k]) & (u8)~(b->out.b[k] ^ kx_in.b[k]);
                if (mark)
                    kept.b[k] |= stayed & (u8)~unsteady.b[k];
                d &= (u8)~stayed;
            }
            if (d)
                found = 1;
        }
    }
    for (int w = 0; w < SLOTS && !found; w++) {
        if (!mem[w].used || (!a->changed[w] && !b->changed[w]))
            continue;
        const u8 *before = w == window ? window_a : mem[w].before;
        const u8 *x = memory_after(a, w, before), *y = memory_after(b, w, mem[w].before);
        for (size_t k = 0; k < mem[w].size; k++)
            if (x[k] != y[k] && !(x[k] == before[k] && y[k] == mem[w].before[k]))
                found = 1;
    }
    return found;
}

// Runs again from the state in kx_in and memory, which were varied, and says whether the result
// depends on that. A difference counts if it is seen a second time between unchanged results.
static int depends_on(const struct state *in, int at, int n, int window, const u8 *window_in) {
    static u8 window_varied[LARGEST];
    run(&varied, 0);
    if (varied.outcome.fault == NONE)
        note_registers(&varied);
    if (!differ(&reference, &varied, in, at, n, window, window_in, 1))
        return 0;
    struct state varied_in = kx_in;
    kx_in = *in;
    if (window >= 0) {
        memcpy(window_varied, mem[window].before, mem[window].size);
        memcpy(mem[window].before, window_in, mem[window].size);
    }
    run(&again, 0);
    int steady = !differ(&reference, &again, in, -1, 0, -1, NULL, 0);
    kx_in = varied_in;
    if (window >= 0)
        memcpy(mem[window].before, window_varied, mem[window].size);
    run(&again, 0);
    return steady && !differ(&varied, &again, &varied_in, -1, 0, -1, NULL, 0) &&
           differ(&reference, &again, in, at, n, window, window_in, 0);
}

static const int pieces[] = {0, 1, 2, 4, 8, 12, 16, 32, 64}; // where the parts of a register begin

static void vary_registers(const struct state *in) {
    for (int i = 0; i < nregs; i++) {
        struct reg *g = &regs[i];
        if (ours(g) || g->kind == STATUS || g->kind == CONTROL)
            continue;
        if (g->kind == FLAGS) {
            for (size_t f = 0; f < sizeof each_flag / sizeof *each_flag; f++) {
                kx_in = *in;
                put64(&kx_in, g->offset, get64(in, g->offset) ^ each_flag[f]);
                if (depends_on(in, g->offset, 8, -1, NULL))
                    put64(&depends, g->offset, get64(&depends, g->offset) | each_flag[f]);
            }
            continue;
        }
        if (g->kind == FAULTS) {
            kx_in = *in;
            put64(&kx_in, g->offset, get64(in, g->offset) ? 0 : 0xff);
            if (depends_on(in, g->offset, g->size, -1, NULL))
                memset(depends.b + g->offset, 0xff, (size_t)g->size);
            continue;
        }
        if (g->kind == POINTER) {
            kx_in = *in;
            put64(&kx_in, g->offset, get64(in, g->offset) ^ 0x40);
            if (depends_on(in, g->offset, 8, -1, NULL))
                memset(depends.b + g->offset, 0xff, 8);
            continue;
        }
        for (int p = 0; pieces[p] < g->size; p++) {
            int from = pieces[p], to = pieces[p + 1] < g->size ? pieces[p + 1] : g->size;
            if (g->kind == X87) { // the 64 bits of MMX, and all of a number
                if (from >= 8 || (p > 0 && !item->mmx))
                    break;
                if (!item->mmx)
                    to = 8;
            }
            kx_in = *in;
            if (g->kind == GENERAL && addressing[g->offset / 8]) {
                // An address moves, but not out of what the harness has reserved.
                static const u64 moves[] = {0x41, 0x1f00, 0x110000, 1ull << 50};
                put64(&kx_in, g->offset, get64(in, g->offset) ^ moves[p]);
            } else {
                for (int b = from; b < to; b++) {
                    u8 v = (u8)(next() >> 56);
                    kx_in.b[g->offset + b] ^= v ? v : 0xff;
                }
                if (g->kind == X87 && !item->mmx)
                    kx_in.b[g->offset + 7] |= 0x80;
            }
            if (depends_on(in, g->offset + from, to - from, -1, NULL))
                memset(depends.b + g->offset + from, 0xff, (size_t)(to - from));
        }
    }
    kx_in = *in;
}

static void vary_memory(const struct state *in) {
    static u8 before[LARGEST];
    for (int w = 0; w < SLOTS; w++) {
        struct memory *m = &mem[w];
        if (!m->used)
            continue;
        int lo = 0, hi = 0;
        if (w < item->windows)
            lo = item->window[w].lo, hi = item->window[w].hi;
        int step = hi - lo <= 16 ? 1 : (hi - lo) % 8 ? 4 : 8;
        memcpy(before, m->before, m->size);
        for (int at = lo - 16; at < hi + 16; at += step) {
            u8 *p = m->target + at;
            if (p < m->start || p + step > m->start + m->size)
                continue;
            for (int b = 0; b < step; b++) {
                u8 v = (u8)(next() >> 56);
                m->before[p - m->start + b] ^= v ? v : 0xff;
            }
            if (depends_on(in, -1, 0, w, before))
                memset(&mem_depends[w][LARGEST + at], 1, (size_t)step);
            memcpy(m->before, before, m->size);
            kx_in = *in;
        }
    }
}

// ---- output

static void put_hex(const u8 *p, int n) {
    for (int i = 0; i < n; i++)
        printf("%02x", p[i]);
}

// Bits as hexadecimal bytes, the lowest first, for each register that has any.
static void put_bits(const char *key, const struct state *s) {
    int any = 0;
    printf(",\"%s\":{", key);
    for (int i = 0; i < nregs; i++) {
        struct reg *g = &regs[i];
        int k = 0;
        while (k < g->size && !s->b[g->offset + k])
            k++;
        if (k == g->size)
            continue;
        printf("%s\"%s\":\"", any++ ? "," : "", g->name);
        put_hex(s->b + g->offset, g->size);
        printf("\"");
    }
    printf("}");
}

// The ranges of bytes in each window, relative to base + index*scale.
static void put_ranges(const char *key, u8 (*seen)[2 * LARGEST]) {
    int any = 0;
    printf(",\"%s\":[", key);
    for (int w = 0; w < SLOTS; w++)
        for (int i = 0; i < 2 * LARGEST; i++) {
            int from = i;
            while (i < 2 * LARGEST && seen[w][i])
                i++;
            if (i > from)
                printf("%s[%d,%d,%d]", any++ ? "," : "", w == STACK ? -1 : w, from - LARGEST,
                       i - LARGEST);
        }
    printf("]");
}

static void put_trace(int state, int first) {
    printf("%s{\"state\":%d,\"in\":[", first ? "" : ",", state);
    for (int i = 0; i < item->traced; i++) {
        printf("%s\"", i ? "," : "");
        put_hex(kx_in.b + offset_of(item->trace[i]), item->trace[i] < KX_VECTOR_ID ? 8 : vector_bytes);
        printf("\"");
    }
    printf("],\"out\":[");
    for (int i = 0; i < item->traced; i++) {
        printf("%s\"", i ? "," : "");
        put_hex(reference.out.b + offset_of(item->trace[i]),
                item->trace[i] < KX_VECTOR_ID ? 8 : vector_bytes);
        printf("\"");
    }
    printf("],\"memory\":[");
    for (int w = 0; w < item->windows; w++) {
        const struct kx_window *k = &item->window[w];
        u8 *p = mem[w].target + k->lo;
        int n = k->loose || k->hi - k->lo > 64 ? 64 : k->hi - k->lo;
        printf("%s\"", w ? "," : "");
        if (p >= mem[w].start && p + n <= mem[w].start + mem[w].size)
            put_hex(mem[w].before + (p - mem[w].start), n);
        printf("\"");
    }
    printf("],\"after\":[");
    for (int w = 0; w < item->windows; w++) {
        const struct kx_window *k = &item->window[w];
        u8 *p = mem[w].target + k->lo;
        int n = k->loose || k->hi - k->lo > 64 ? 64 : k->hi - k->lo;
        printf("%s\"", w ? "," : "");
        if (p >= mem[w].start && p + n <= mem[w].start + mem[w].size)
            put_hex(memory_after(&reference, w, mem[w].before) + (p - mem[w].start), n);
        printf("\"");
    }
    printf("]}");
}

static void examine(int number) {
    int first = 1, impossible = 0;
    item = &kx_items[number];
    memset(&changed, 0, sizeof changed);
    memset(&depends, 0, sizeof depends);
    memset(&kept, 0, sizeof kept);
    memset(&unsteady, 0, sizeof unsteady);
    memset(mem_changed, 0, sizeof mem_changed);
    memset(mem_depends, 0, sizeof mem_depends);
    memset(faults, 0, sizeof faults);
    memset(addressing, 0, sizeof addressing);
    naccesses = completed = went_elsewhere = nsp_change = 0;
    for (int w = 0; w < item->windows; w++) {
        addressing[item->window[w].base] = 1;
        if (item->window[w].index >= 0 && item->window[w].index < KX_VECTOR_ID)
            addressing[item->window[w].index] = 1;
    }
    for (int i = 0; i < item->littles; i++)
        addressing[item->little[i]] = 1;

    printf("{\"item\":%d,\"trace\":[", number);
    for (int placement = 0; placement < PLACEMENTS && !faults[ILLEGAL]; placement++) {
        for (int state = 0; state < STATES && !faults[ILLEGAL]; state++) {
            // Which register the harness needs changes from state to state and between placements.
            kx_keeps_x27 = item->uses_x27 || (!item->uses_x28 && ((state ^ placement) & 1));
            if ((placement == PROTECTED && state > VARIED) || (placement == LOWER && state >= MIXED))
                break;
            if (!prepare(state, placement)) {
                impossible = 1;
                break;
            }
            run(&reference, placement == PROTECTED);
            faults[reference.outcome.fault]++;
            if (reference.outcome.fault != NONE) {
                if (reference.outcome.left)
                    went_elsewhere = 1;
                if (reference.outcome.fault == ACCESS)
                    note_access(&reference.outcome);
                continue;
            }
            completed++;
            note_registers(&reference);
            note_memory(&reference);
            if (placement == PROTECTED)
                continue;
            struct state in = kx_in;
            run(&again, 0);
            for (int i = 0; i < nregs && again.outcome.fault == NONE; i++)
                if (memcmp(again.out.b + regs[i].offset, reference.out.b + regs[i].offset,
                           (size_t)regs[i].size) != 0)
                    memset(unsteady.b + regs[i].offset, 0xff, (size_t)regs[i].size);
            if (placement == UPPER && state < MIXED) {
                put_trace(state, first);
                first = 0;
            }
            if (state <= VARIED || state >= MIXED) {
                vary_registers(&in);
                if (state <= VARIED)
                    vary_memory(&in);
            }
        }
    }
    printf("],\"completed\":%d,\"illegal\":%d,\"arithmetic\":%d,\"protection\":%d,\"alignment\":%d,"
           "\"other\":%d,\"elsewhere\":%s,\"impossible\":%s",
           completed, faults[ILLEGAL], faults[ARITHMETIC], faults[PROTECTION], faults[ALIGNMENT],
           faults[OTHER], went_elsewhere ? "true" : "false", impossible ? "true" : "false");
    put_bits("changed", &changed);
    put_bits("depends", &depends);
    put_bits("kept", &kept);
    put_bits("unsteady", &unsteady);
    put_ranges("memoryChanged", mem_changed);
    put_ranges("memoryDepends", mem_depends);
    printf(",\"access\":[");
    for (int i = 0; i < naccesses; i++)
        printf("%s{\"window\":%d,\"offset\":%ld,\"address\":\"%llx\"}", i ? "," : "",
               access_window[i] == STACK ? -3 : access_window[i], access_offset[i],
               (unsigned long long)accesses[i].address);
    printf("],\"stack\":[");
    for (int i = 0; i < nsp_change; i++)
        printf("%s%lld", i ? "," : "", (long long)sp_change[i]);
    printf("]}\n");
    fflush(stdout);
}

int main(int argc, char **argv) {
    int from = argc > 1 ? atoi(argv[1]) : 0;
    find_registers();
    find_memory();
    catch_faults();
    printf("{\"vectorBytes\":%d,\"level\":%d,\"page\":%d}\n", vector_bytes, kx_level, (int)page);
    fflush(stdout); // before an instruction that may never end
    for (int i = from; i < kx_item_count; i++)
        examine(i);
    return 0;
}
