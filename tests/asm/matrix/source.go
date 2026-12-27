package matrix

import (
	"fmt"
	"slices"
	"strings"
)

// Source is a function as written, and where the places of its Verdict are: Lines counts from 0.
type Source struct {
	Text  string
	Lines map[Spot][]int
	Names []string // of the variables that hold the pointer
}

// Head is what every file begins with.
const Head = `// @koichiro file
// @spatial file
// @mem m { free: free }
#ifdef __cplusplus
extern "C" {
#endif
typedef __SIZE_TYPE__ size_t;
void *malloc(size_t n);
void free(void *p);
// @borrows(p)
void borrow(char *p);
// @moves(p)
void take(char *p);
char *maybe(void);
extern char *keep;
extern volatile char sink;
typedef struct { char b[1]; } w1;
typedef struct { char b[2]; } w2;
typedef struct { char b[4]; } w4;
typedef struct { char b[8]; } w8;
typedef struct { char b[16]; } w16;
typedef struct { char b[32]; } w32;
typedef struct { char b[64]; } w64;
struct box { char *f; };
`

// PlainHead declares what the assembly calls without a declaration.
const PlainHead = "void stranger(char *p);\n"

// Between stands between two functions. A contract in a comment of one is taken for the next function
// where that begins within a few lines; the case is in TestGaps, and is kept out of all others.
const Between = "\n\n\n\n\n\n\n\n"

const Foot = `#ifdef __cplusplus
}
#endif
`

// writer makes the text of an assembly statement.
type writer struct {
	c         Cell
	id        string
	lines     []string
	outs, ins []operand
	clobbers  []string
	t1, t2    string // registers that the text uses
	labels    int
	basic     bool // no operands: registers have one % in AT&T syntax
}

type operand struct{ name, constraint, expr string }

func (w *writer) intel() bool { return w.c.Dialect == Intel || w.c.Dialect == MS }

func (w *writer) put(format string, args ...any) {
	w.lines = append(w.lines, fmt.Sprintf(format, args...))
}

func (w *writer) clobber(names ...string) {
	for _, n := range names {
		if !slices.Contains(w.clobbers, n) {
			w.clobbers = append(w.clobbers, n)
		}
	}
}

// reg spells a register that the text names. Operands are written {name} until the end.
func (w *writer) reg(name string) string {
	switch {
	case w.c.arm() || w.intel() || strings.HasPrefix(name, "{"):
		return name
	case w.basic:
		return "%" + name
	}
	return "%%" + name
}

// two writes an instruction with two operands, the destination first.
func (w *writer) two(op, to, from string) {
	if w.c.arm() || w.intel() {
		w.put("%s %s, %s", op, to, from)
	} else {
		w.put("%s %s, %s", op, from, to)
	}
}

func (w *writer) number(n int64) string {
	if w.c.arm() {
		return fmt.Sprintf("#%d", n)
	}
	if w.intel() {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("$%d", n)
}

func (w *writer) move(to, from string) { w.two("mov", w.reg(to), w.reg(from)) }

func (w *writer) set(reg string, n int64) { w.two("mov", w.reg(reg), w.number(n)) }

var sizes = map[int]string{1: "byte", 2: "word", 4: "dword", 8: "qword", 16: "xmmword", 32: "ymmword", 64: "zmmword"}

// at spells memory at a register for x86.
func (w *writer) at(reg string, offset int64, bytes int) string {
	if !w.intel() {
		return fmt.Sprintf("%d(%s)", offset, w.reg(reg))
	}
	return fmt.Sprintf("%s ptr [%s%+d]", sizes[bytes], reg, offset)
}

func (w *writer) label(name string) string {
	name = "Lm" + w.id + name
	if !w.c.mac() {
		name = "." + name // what makes a label local to the file
	}
	if w.basic {
		return name
	}
	return name + "%="
}

func (w *writer) symbol(name string) string {
	if w.c.mac() {
		return "_" + name
	}
	return name
}

func (w *writer) jump(to string) {
	if w.c.arm() {
		w.put("b %s", to)
	} else {
		w.put("jmp %s", to)
	}
}

// part names the low bits of a register that is a temporary.
func part(reg string, bytes int, arm bool) string {
	if arm {
		if bytes == 8 {
			return reg
		}
		return "w" + reg[1:]
	}
	return reg + map[int]string{1: "b", 2: "w", 4: "d", 8: ""}[bytes]
}

// access reads, writes or updates memory: at register a, or the operand {m} where a is empty.
func (w *writer) access(a string) {
	n, offset := w.c.bytes(), w.c.offset()
	if w.c.arm() {
		w.accessArm(a, offset, n)
		return
	}
	where := "{m}"
	if w.intel() {
		where = sizes[n] + " ptr {m}"
	}
	if a != "" {
		where = w.at(a, offset, n)
	}
	if n <= 8 {
		suffix := ""
		if !w.intel() {
			suffix = map[int]string{1: "b", 2: "w", 4: "l", 8: "q"}[n]
		}
		switch w.c.Act {
		case Read:
			w.clobber(w.t2)
			w.two("mov"+suffix, w.reg(part(w.t2, n, false)), where)
		case Write:
			w.two("mov"+suffix, where, w.number(1))
		case Update:
			w.clobber("cc")
			w.two("add"+suffix, where, w.number(1))
		}
		return
	}
	op, v := "movups", "xmm0"
	if n > 16 {
		op, v = "vmovups", map[int]string{32: "ymm0", 64: "zmm0"}[n]
	}
	w.clobber("xmm0")
	if w.c.Act == Write {
		if n == 16 {
			w.two("xorps", w.reg("xmm0"), w.reg("xmm0"))
		} else {
			if w.intel() {
				w.put("vxorps xmm0, xmm0, xmm0")
			} else {
				w.put("vxorps %s, %s, %s", w.reg("xmm0"), w.reg("xmm0"), w.reg("xmm0"))
			}
		}
	} else {
		w.two(op, w.reg(v), where)
	}
	if w.c.Act != Read {
		w.two(op, where, w.reg(v))
	}
}

func (w *writer) accessArm(a string, offset int64, n int) {
	where := "{m}"
	if a != "" {
		where = "[" + a
		if n >= 32 || offset < -256 || offset > 255 {
			w.clobber(w.t1, w.t2)
			w.two("mov", w.t2, w.number(offset))
			w.put("add %s, %s, %s", w.t1, a, w.t2)
			where, offset = "["+w.t1, 0
		}
		if offset != 0 {
			where += fmt.Sprintf(", #%d", offset)
		}
		where += "]"
	}
	load, store, v := "ldur", "stur", part(w.t2, n, true)
	if where == "{m}" {
		load, store = "ldr", "str"
	}
	switch n {
	case 1:
		load, store = load+"b", store+"b"
	case 2:
		load, store = load+"h", store+"h"
	case 16:
		v = "q0"
	case 32:
		load, store, v = "ldp", "stp", "q0, q1"
	case 64:
		load, store, v = "ld1", "st1", "{{v0.16b, v1.16b, v2.16b, v3.16b}}"
	}
	if n > 8 {
		w.clobber([]string{"v0", "v1", "v2", "v3"}[:min(n/16, 4)]...)
	} else {
		w.clobber(w.t2)
	}
	if w.c.Act == Write {
		if n <= 8 {
			w.two("mov", v, "#1")
		} else {
			for i := range n / 16 {
				w.put("movi v%d.16b, #1", i)
			}
		}
	} else {
		w.put("%s %s, %s", load, v, where)
		if w.c.Act == Update && n <= 8 {
			w.put("add %s, %s, #1", v, v)
		}
	}
	if w.c.Act != Read {
		w.put("%s %s, %s", store, v, where)
	}
}

// argument is the register of the first argument.
func (w *writer) argument() string {
	switch {
	case w.c.arm():
		return "x0"
	case w.c.windows():
		return "rcx"
	}
	return "rdi"
}

func (w *writer) call(function, a string) {
	if a != w.argument() {
		w.move(w.argument(), a)
	}
	function = w.symbol(function)
	if w.c.arm() {
		w.put("bl %s", function)
		for i := range 18 {
			w.clobber(fmt.Sprintf("x%d", i))
		}
		if w.c.Target == LinuxArm {
			w.clobber("x18")
		}
		w.clobber("x30")
		for i := range 32 {
			w.clobber(fmt.Sprintf("v%d", i))
		}
		w.clobber("cc")
		return
	}
	// Windows wants room for four arguments; elsewhere a function may keep variables in the 128 bytes
	// below the stack pointer.
	room := int64(128)
	if w.c.windows() {
		room = 32
	}
	w.two(w.pick("subq", "sub"), w.reg("rsp"), w.number(room))
	w.put("call %s", function)
	w.two(w.pick("addq", "add"), w.reg("rsp"), w.number(room))
	w.clobber("rax", "rcx", "rdx", "r8", "r9", "r10", "r11")
	vectors := 6
	if !w.c.windows() {
		w.clobber("rsi", "rdi")
		vectors = 16
	}
	for i := range vectors {
		w.clobber(fmt.Sprintf("xmm%d", i))
	}
	w.clobber("cc")
}

func (w *writer) pick(att, intel string) string {
	if w.intel() {
		return intel
	}
	return att
}

func (w *writer) system() {
	switch w.c.Target { // getpid
	case LinuxX86:
		w.put("mov%s %s", w.pick("l", ""), map[bool]string{true: "eax, 39", false: "$39, " + w.reg("eax")}[w.intel()])
		w.put("syscall")
		w.clobber("rax", "rcx", "r11")
	case MacX86:
		w.put("mov%s %s", w.pick("l", ""), map[bool]string{true: "eax, 0x2000014", false: "$0x2000014, " + w.reg("eax")}[w.intel()])
		w.put("syscall")
		w.clobber("rax", "rcx", "rdx", "r11", "cc")
	case LinuxArm:
		w.put("mov x8, #172")
		w.put("svc #0")
		w.clobber("x0", "x8")
	case MacArm:
		w.put("mov x16, #20")
		w.put("svc #0x80")
		w.clobber("x0", "x1", "x16", "x17", "cc")
	}
}

// pointer brings the pointer into a register, and names it.
func (w *writer) pointer() string {
	switch w.c.Entry {
	case Fixed:
		return w.argument()
	case Symbol:
		w.clobber(w.t1, "memory")
		name, address := w.symbol("g"+w.id), w.c.State == Global
		switch {
		case w.c.arm():
			page, low := name, ":lo12:"+name
			if w.c.mac() {
				page, low = name+"@PAGE", name+"@PAGEOFF"
			}
			w.put("adrp %s, %s", w.t1, page)
			if address {
				w.put("add %s, %s, %s", w.t1, w.t1, low)
			} else {
				w.put("ldr %s, [%s, %s]", w.t1, w.t1, low)
			}
		case w.intel() && address:
			w.put("lea %s, [rip + %s]", w.t1, name)
		case w.intel():
			w.put("mov %s, qword ptr [rip + %s]", w.t1, name)
		case address:
			w.put("leaq %s(%%%%rip), %s", name, w.reg(w.t1))
		default:
			w.put("movq %s(%%%%rip), %s", name, w.reg(w.t1))
		}
		return w.t1
	case OtherReg:
		w.clobber(w.t1)
		w.move(w.t1, "{a}")
		return w.t1
	case ThroughMem:
		w.clobber(w.t1)
		if w.c.arm() {
			w.put("ldr %s, {a}", w.t1)
		} else {
			w.move(w.t1, "{a}")
		}
		return w.t1
	}
	return "{a}"
}

// act writes what the statement is for, once.
func (w *writer) act() {
	c := w.c
	if c.memoryOperand() {
		skip := w.never()
		w.access("")
		w.end(skip)
		return
	}
	switch c.Act {
	case Read, Write, Update:
		if c.Count >= RepNever {
			a := w.pointer()
			if a != "rdi" {
				w.move("rdi", a)
			}
			if c.Offset != First {
				w.two(w.pick("addq", "add"), w.reg("rdi"), w.number(c.offset()))
			}
			w.set("rcx", int64(c.Count-RepNever))
			w.put("rep stosb")
			w.clobber("rdi", "rcx", "cc")
			return
		}
		skip := w.never()
		w.access(w.pointer())
		w.end(skip)
	case Copy:
		w.move("{c}", w.pointer())
	case Store:
		if a := w.pointer(); c.arm() {
			w.put("str %s, {k}", a)
		} else {
			w.two("mov", "{k}", w.reg(a))
		}
	case Release:
		if c.Flow == Loop { // a read first
			read := c
			read.Act, read.Width = Read, W1
			w.c = read
			w.access(w.pointer())
			w.c = c
		}
		w.call("free", w.pointer())
	case Borrow:
		w.call("borrow", w.pointer())
	case Undeclared:
		w.call("stranger", w.pointer())
	case JumpOut:
		w.jump("%l[out]")
	case System:
		w.system()
	case Nothing:
		w.put("nop")
	}
}

// never jumps over an access that is made as often as a count of zero says.
func (w *writer) never() string {
	if w.c.Count != Never {
		return ""
	}
	skip := w.label("n")
	w.set(w.t2, 0)
	w.clobber(w.t2)
	if w.c.arm() {
		w.put("cbz %s, %s", w.t2, skip)
	} else {
		w.two("test", w.reg(w.t2), w.reg(w.t2))
		w.put("jz %s", skip)
		w.clobber("cc")
	}
	return skip
}

func (w *writer) end(label string) {
	if label != "" {
		w.put("%s:", label)
	}
}

// text writes the assembly with its flow.
func (w *writer) text() {
	c, arm := w.c, w.c.arm()
	switch c.Decl {
	case NoRegister:
		w.set(map[bool]string{true: "x22", false: "r14"}[arm], 0) // it is not declared
	case NoFlags:
		if arm {
			w.put("cmn xzr, xzr")
		} else {
			w.two("test", w.reg("rax"), w.reg("rax"))
		}
	case NoEarly:
		w.set("{u}", 0)
	}
	switch c.Flow {
	case Straight:
		w.act()
	case Conditional:
		skip := w.label("s")
		if arm {
			w.put("cbz {n:w}, %s", skip)
		} else {
			w.two("test", "{n}", "{n}")
			w.put("jz %s", skip)
			w.clobber("cc")
		}
		w.act()
		w.end(skip)
	case Loop:
		counter := map[bool]string{true: "x20", false: "r12"}[arm]
		again := w.label("a")
		w.clobber(counter)
		if c.Entry == Fixed && c.call() { // the call destroys the register
			w.clobber("r13")
			w.move("r13", w.argument())
		}
		w.set(counter, 2)
		w.end(again)
		if c.Entry == Fixed && c.call() {
			w.move(w.argument(), "r13")
		}
		w.act()
		if arm {
			w.put("sub %s, %s, #1", counter, counter)
			w.put("cbnz %s, %s", counter, again)
		} else {
			w.put("%s %s", w.pick("decq", "dec"), w.reg(counter))
			w.put("jnz %s", again)
			w.clobber("cc")
		}
	case AfterJump:
		over := w.label("o")
		w.jump(over)
		w.put("%s", map[bool]string{true: "udf #0", false: "ud2"}[arm])
		w.end(over)
		w.act()
	case Numeric:
		w.jump("1f")
		w.put("1:")
		w.act()
		w.jump("1f")
		w.put("1:")
	}
	if c.Decl == Shared {
		w.set("{u}", 0)
	}
	if c.touchesUndeclaredMemory() && c.Decl != NoMemory {
		w.clobber("memory")
	}
	if c.Decl == NoMemory {
		w.clobbers = slices.DeleteFunc(w.clobbers, func(s string) bool { return s == "memory" })
	}
	if c.Decl == NoFlags {
		w.clobbers = slices.DeleteFunc(w.clobbers, func(s string) bool { return s == "cc" })
	}
}

// block is the statement with what it needs, in braces and on one line. v is the variable with the pointer.
func (w *writer) block(v string) string {
	c, setup := w.c, ""
	at := v
	if c.offset() != 0 {
		at = fmt.Sprintf("(%s + (%dLL))", v, c.offset())
	}
	place := fmt.Sprintf("*(w%d *)%s", c.bytes(), at)
	in := func(constraint, expr string) { w.ins = append(w.ins, operand{"a", constraint, expr}) }
	switch c.Entry {
	case InR, OtherReg:
		in("r", v)
	case InM:
		w.ins = append(w.ins, operand{"m", "m", place})
	case OutM:
		w.outs = append(w.outs, operand{"m", "=m", place})
	case InOutM:
		w.outs = append(w.outs, operand{"m", "+m", place})
	case InOutR:
		w.outs = append(w.outs, operand{"a", "+r", v})
	case Digit:
		if c.Act != Copy {
			setup += "char *d; "
			w.outs = append(w.outs, operand{"a", "=r", "d"})
			w.ins = append(w.ins, operand{"", "0", v})
		} else {
			w.ins = append(w.ins, operand{"a", "0", v})
		}
	case Fixed:
		letter := map[bool]string{true: "c", false: "D"}[c.windows()]
		if c.call() || c.Count >= RepNever {
			setup += "char *t = " + v + "; "
			w.outs = append(w.outs, operand{"a", "+" + letter, "t"})
		} else {
			in(letter, v)
		}
	case RegVar:
		setup += fmt.Sprintf(`register char *r __asm__("%s") = %s; `, map[bool]string{true: "x19", false: "rbx"}[c.arm()], v)
		in("r", "r")
	case Symbol:
		if c.State != Global {
			setup += fmt.Sprintf("g%s = %s; ", w.id, v)
		}
	case Field:
		setup += "struct box s; s.f = " + v + "; "
		in("r", "s.f")
	case ThroughMem:
		in("m", v)
	}
	switch c.Act {
	case Copy:
		constraint := "=&r"
		if c.Entry == Digit {
			constraint = "=r"
		}
		w.outs = append([]operand{{"c", constraint, "c"}}, w.outs...)
	case Store:
		w.outs = append(w.outs, operand{"k", "=m", "keep"})
	}
	if c.Decl == NoEarly || c.Decl == Shared {
		setup += "size_t u; "
		w.outs = append(w.outs, operand{"u", "=r", "u"})
	}
	if c.Flow == Conditional {
		w.ins = append(w.ins, operand{"n", "r", "n"})
	}
	if c.Entry == Digit { // the digit counts the outputs
		n := slices.IndexFunc(w.outs, func(o operand) bool { return o.constraint == "=r" && (o.name == "a" || o.name == "c") })
		for i := range w.ins {
			if w.ins[i].constraint == "0" {
				w.ins[i].constraint = fmt.Sprint(n)
			}
		}
	}
	if c.Spell == Permuted {
		slices.Reverse(w.ins)
		if c.Entry != Digit {
			slices.Reverse(w.outs)
		}
	}
	w.text()

	// Rep and a call change the register of the pointer, which is an output then.
	for _, o := range w.outs {
		if letter := strings.TrimLeft(o.constraint, "+=&"); letter == "D" || letter == "c" {
			reg := map[string]string{"D": "rdi", "c": "rcx"}[letter]
			w.clobbers = slices.DeleteFunc(w.clobbers, func(s string) bool { return s == reg })
		}
	}
	text := w.lines
	if c.Spell == Commented {
		text = nil
		for _, l := range w.lines {
			text = append(text, "/* %% a \\\"comment\\\" */", "  "+strings.ReplaceAll(l, ", ", " ,\\t"), "")
		}
	}
	s := w.spell(strings.Join(text, `\n\t`))
	list := func(all []operand) string {
		var parts []string
		for _, o := range all {
			name := ""
			if c.Spell == Named && o.name != "" {
				name = "[" + o.name + "]"
			}
			parts = append(parts, fmt.Sprintf(`%s"%s"(%s)`, name, o.constraint, o.expr))
		}
		return strings.Join(parts, ", ")
	}
	clobbers := ""
	for i, name := range w.clobbers {
		if i > 0 {
			clobbers += ", "
		}
		clobbers += `"` + name + `"`
	}
	jumps, labels := "", ""
	if c.Act == JumpOut {
		jumps, labels = " goto", " : out"
	}
	statement := fmt.Sprintf(`__asm__ __volatile__%s("%s" : %s : %s : %s%s);`, jumps, s, list(w.outs), list(w.ins), clobbers, labels)
	if c.Act == JumpOut {
		statement = strings.Replace(statement, "__volatile__ goto", "goto", 1)
	}
	return "{ " + setup + statement + " }"
}

// spell puts the operands into the text.
func (w *writer) spell(s string) string {
	for i, o := range append(slices.Clone(w.outs), w.ins...) {
		if o.name == "" {
			continue
		}
		ref := fmt.Sprint(i)
		if w.c.Spell == Named {
			ref = "[" + o.name + "]"
		}
		s = strings.ReplaceAll(s, "{"+o.name+"}", "%"+ref)
		s = strings.ReplaceAll(s, "{"+o.name+":w}", "%w"+ref)
	}
	s = strings.ReplaceAll(s, "{{", "{")
	return strings.ReplaceAll(s, "}}", "}")
}

// microsoft writes a block with one instruction in each statement.
func (w *writer) microsoft(v string) string {
	w.basic = true
	w.move(w.t1, v)
	switch w.c.Act {
	case Copy:
		w.lines = []string{"mov " + w.t1 + ", " + v, "mov c, " + w.t1}
	case Store:
		w.put("mov keep, %s", w.t1)
	case Release:
		w.call("free", w.t1)
	case Borrow:
		w.call("borrow", w.t1)
	case Undeclared:
		w.call("stranger", w.t1)
	case Nothing:
		w.put("nop")
	default:
		w.access(w.t1)
	}
	for i, l := range w.lines {
		w.lines[i] = "__asm " + strings.Replace(l, "call _", "call ", 1)
	}
	return "{ " + strings.Join(w.lines, " ") + "\n }"
}

// outside writes a function in assembly.
func (w *writer) outside(name string) string {
	w.basic = true
	a := w.argument()
	jump := func(to string) { w.jump(w.symbol(to)) }
	w.put(".text")
	w.put(".p2align 4")
	w.put("%s:", w.symbol(name))
	switch w.c.Act {
	case Release:
		jump("free")
	case Borrow:
		jump("borrow")
	case Undeclared:
		jump("stranger")
	case System:
		w.system()
	case Nothing:
	default:
		w.access(a)
	}
	w.put("ret")
	s := strings.ReplaceAll(strings.ReplaceAll(strings.Join(w.lines, `\n\t`), "{{", "{"), "}}", "}")
	return fmt.Sprintf(`__asm__("%s");`, s)
}

// plain writes the same in C.
func plain(c Cell, v, id string) string {
	setup := ""
	if c.Place != FileScope {
		switch {
		case c.Entry == Field:
			setup, v = "struct box s; s.f = "+v+"; ", "s.f"
		case c.Entry == RegVar:
			setup, v = "char *r = "+v+"; ", "r"
		case c.Entry == Symbol && c.State != Global:
			setup, v = "g"+id+" = "+v+"; ", "g"+id
		}
	}
	at := v
	if c.offset() != 0 {
		at = fmt.Sprintf("(%s + (%dLL))", v, c.offset())
	}
	place, all := fmt.Sprintf("*(w%d *)%s", c.bytes(), at), fmt.Sprintf("w%d all", c.bytes())
	s := ""
	switch c.Act {
	case Read, Write, Update:
		if c.Width == W1 {
			place = fmt.Sprintf("%s[%d]", v, c.offset())
			s = map[Act]string{Read: "sink = " + place + ";", Write: place + " = 1;", Update: place + " += 1;"}[c.Act]
			break
		}
		s = map[Act]string{
			Read:   all + " = " + place + "; sink = all.b[0];",
			Write:  all + " = {{1}}; " + place + " = all;",
			Update: all + " = " + place + "; all.b[0] += 1; " + place + " = all;",
		}[c.Act]
	case Copy:
		s = "c = " + v + ";"
	case Store:
		s = "keep = " + v + ";"
	case Release:
		s = "free(" + v + ");"
		if c.Flow == Loop {
			s = "sink = " + v + "[0]; " + s
		}
	case Borrow:
		s = "borrow(" + v + ");"
	case Undeclared:
		s = "stranger(" + v + ");"
	case JumpOut:
		s = "goto out;"
	}
	if c.Count == Never || c.Count == RepNever {
		s = ""
	}
	switch c.Flow {
	case Conditional:
		s = "if (n) { " + s + " }"
	case Loop:
		s = "for (int i = 0; i < 2; i++) { " + s + " }"
	}
	return "{ " + setup + s + " }"
}

// Function writes a cell. The name of everything in it that is seen from outside ends in id.
func Function(c Cell, id string) Source {
	v := Judge(c)
	src := Source{Lines: map[Spot][]int{}}
	line := 0
	put := func(spot Spot, format string, args ...any) {
		s := fmt.Sprintf(format, args...)
		if spot != 0 {
			for i := range strings.Count(s, "\n") + 1 {
				src.Lines[spot] = append(src.Lines[spot], line+i)
			}
		}
		src.Text += s + "\n"
		line += strings.Count(s, "\n") + 1
	}

	name := "p"
	switch c.State {
	case Interior:
		name = "q"
	case Local:
		name = "b"
	case Global:
		name = "g" + id
	}
	array := c.State == Local || c.State == Global
	if array && (c.Entry == InOutR || c.Entry == ThroughMem) {
		name = "q" // an array is no variable that holds a pointer
	}
	src.Names = []string{name, "p", "q", "c", "r", "t", "s.f", "s->f", "d", "b", "g" + id}
	inner := name
	if c.helper() || c.Place == InDestructor {
		inner = "p"
	}

	w := &writer{c: c, id: id, t1: "r10", t2: "r11"}
	switch {
	case c.arm() && c.Spell == OtherNames:
		w.t1, w.t2 = "x11", "x12"
	case c.arm():
		w.t1, w.t2 = "x9", "x10"
	case c.Spell == OtherNames:
		w.t1, w.t2 = "r8", "r9"
	}
	var statement string
	switch {
	case c.Spell == PlainC:
		statement = plain(c, inner, id)
	case c.Dialect == MS:
		statement = w.microsoft(inner)
	case c.Place != FileScope:
		statement = w.block(inner)
	}

	// what stands before the function
	switch {
	case c.State == Global:
		put(0, "char g%s[64];", id)
	case c.Entry == Symbol:
		put(0, "char *g%s;", id)
	}
	contract := "// @borrows(p)"
	if c.Act == Release {
		contract = "// @frees(p)"
	}
	if c.Spell == AsMacro {
		put(0, "#define STATEMENT%s %s", id, statement)
		statement = "STATEMENT" + id
	}
	call := ""
	switch c.Place {
	case InMacro:
		put(0, "#define ACT%s(%s, n) %s", id, inner, statement)
		call = fmt.Sprintf("ACT%s(%s, n)", id, name)
	case InInline:
		put(0, "%s\nstatic inline void h%s(char *p, int n) {\n  (void)n;", contract, id)
		put(AtStatement, "  %s\n}", statement)
		call = fmt.Sprintf("h%s(%s, n);", id, name)
	case InTemplate:
		put(0, "}\n%s\ntemplate <class T> inline void h%s(T *p, int n) {\n  (void)n;", contract, id)
		put(AtStatement, "  %s\n}\nextern \"C\" {", statement)
		call = fmt.Sprintf("h%s(%s, n);", id, name)
	case InMethod:
		put(0, "struct M%s {\n%s\nvoid h(char *p, int n) {\n  (void)n;", id, contract)
		put(AtStatement, "  %s\n}\n};", statement)
		call = fmt.Sprintf("{ M%s o; o.h(%s, n); }", id, name)
	case InDestructor:
		put(0, "struct D%s {\n  char *f; int n;\n  D%s(char *a, int m) : f(a), n(m) {}\n  ~D%s() {\n  char *p = f; (void)p;", id, id, id)
		put(AtStatement, "  %s\n}\n};", statement)
		call = fmt.Sprintf("{ D%s o(%s, n); }", id, name)
	case FileScope:
		if c.Spell == PlainC {
			put(0, "%s\nstatic void h%s(char *p) {", contract, id)
			put(AtStatement, "  %s\n}", plain(c, "p", id))
		} else {
			put(AtStatement, "%s", w.outside("h"+id))
			put(0, "%s\nvoid h%s(char *p);", contract, id)
		}
		call = fmt.Sprintf("h%s(%s);", id, name)
	}

	// the function
	if c.State == Borrowed {
		put(0, "// @borrows(p)")
		put(0, "void f%s(int n, char *p) {", id)
	} else {
		put(0, "void f%s(int n) {", id)
	}
	put(0, "  (void)n;")
	switch c.State {
	case Live, Freed, MaybeFreed, Moved, Interior:
		put(AtAllocation, "  char *p = (char *)malloc(64); // @owns(m)")
		put(0, "  if (!p) return;")
	case Unchecked:
		put(0, "  char *p = maybe(); // @nullable")
	case Local:
		put(0, "  char b[64]; b[0] = 0;")
	}
	switch c.State {
	case Freed:
		put(0, "  free(p);")
	case MaybeFreed:
		put(0, "  if (n) free(p);")
	case Moved:
		put(0, "  take(p);")
	case Interior:
		put(0, "  char *q = p + 8;")
	}
	if name == "q" && array {
		put(0, "  char *q = %s;", map[bool]string{true: "b", false: "g" + id}[c.State == Local])
	}
	if c.Act == Copy {
		put(0, "  char *c;")
	}
	switch c.Place {
	case Statement:
		call = statement
	case InIf:
		call = "if (n) " + statement + " else " + statement
	case InLoop:
		call = "do " + statement + " while (0);"
	case InSwitch:
		call = "switch (n) { default: " + statement + " break; }"
	case InExpression:
		call = "(void)({ " + statement + " 0; });"
	case InLambda:
		call = "auto l = [&] " + statement + "; l();"
	}
	put(AtStatement, "  %s", call)

	owner := map[bool]string{true: name, false: "p"}[array]
	if c.Act == Copy {
		put(AtUse, "  sink = c[%d];", c.offset())
	}
	if c.After == UsesIt {
		put(AtUse, "  sink = %s[0];", name)
	}
	switch v.Ways {
	case [2]bool{true, true}:
		put(AtRelease, "  free(p);")
	case [2]bool{true, false}:
		put(AtRelease, "  if (!n) free(p);")
	case [2]bool{false, true}:
		put(AtRelease, "  if (n) free(p);")
	}
	if c.After == Releases {
		put(AtExtraRelease, "  free(%s);", owner)
	}
	if c.Act == JumpOut {
		put(0, "out:\n  return;")
	}
	put(0, "}")
	return src
}
