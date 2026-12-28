package matrix

// Kind is what is wrong with a function.
type Kind uint8

const (
	UseAfterFree Kind = iota + 1
	UseAfterMove
	NullAccess
	OutOfBounds
	DoubleFree
	FreeAfterMove
	FreeInterior
	FreeNonHeap
	FreeBorrowed
	Escapes
	Leak
	UnknownCall
	ChangesRegister
	ChangesMemory
	ChangesFlags
	WritesEarly
)

var kindNames = [...]string{"", "use after free", "use after move", "null access", "out of bounds", "double free",
	"release after move", "release of an interior pointer", "release of what is not on the heap",
	"release of what is borrowed", "a borrowed pointer escapes", "leak", "call of an unknown function",
	"undeclared register", "undeclared memory", "undeclared flags", "early output"}

func (k Kind) String() string { return kindNames[k] }

// Codes are the findings that say what is wrong.
func (k Kind) Codes() []string {
	return map[Kind][]string{
		UseAfterFree: {"USE_AFTER_FREE"}, UseAfterMove: {"USE_AFTER_MOVE", "USE_AFTER_FREE"}, NullAccess: {"NULL_DEREF"},
		OutOfBounds: {"INAPPROPRIATE_BOUND", "INDEX_MAYBE_NEGATIVE", "UNVALIDATED_INDEX", "UNVALIDATED_SIZE"},
		DoubleFree:  {"DOUBLE_FREE"}, FreeAfterMove: {"FREE_AFTER_MOVE", "DOUBLE_FREE", "DOUBLE_MOVE"},
		FreeInterior: {"FREE_INTERIOR"}, FreeNonHeap: {"FREE_NONHEAP", "UNCONTRACTED_RELEASE"},
		FreeBorrowed: {"BORROW_FREED"}, Escapes: {"BORROW_ESCAPES"}, Leak: {"LEAK"},
		UnknownCall:     {"UNCONTRACTED_ESCAPE", "UNSUPPORTED_CONSTRUCT"},
		ChangesRegister: {"ASM_UNDECLARED_CLOBBER"}, ChangesMemory: {"ASM_UNDECLARED_CLOBBER"},
		ChangesFlags: {"ASM_UNDECLARED_CLOBBER"}, WritesEarly: {"ASM_EARLY_CLOBBER"},
	}[k]
}

// Spot is a line of the function that is written.
type Spot uint8

const (
	AtAllocation Spot = iota + 1
	AtStatement       // also the call of the function that the statement is in
	AtUse             // of the copy, or of the pointer afterwards
	AtRelease         // in C
	AtExtraRelease
)

// Fault is something wrong at a place.
type Fault struct {
	Kind Kind
	At   Spot
}

// Verdict is what is right to say about a Cell.
type Verdict struct {
	Faults []Fault // none: it is harmless
	// Unpromised: why koichiro does not promise to find it, in plain C either.
	Unpromised string
	// MustPass: a report about it would be a mistake, not only caution.
	MustPass bool
	// Unseen: why running the function does not show what is wrong.
	Unseen string
	// Ways tells for n = 0 and n = 1 whether the object is still to be released after the statement.
	Ways [2]bool
}

func (v Verdict) Bad() bool { return len(v.Faults) > 0 }

// object is the model: one object and what became of it.
type object struct {
	c        Cell
	released bool
	moved    bool
	owned    bool // the function has to release it
	faults   []Fault
	strange  bool // nothing can be said any more
}

func (o *object) wrong(k Kind, at Spot) { o.faults = append(o.faults, Fault{k, at}) }

func (o *object) access(offset int64, bytes int, at Spot) {
	switch {
	case o.c.State == Unchecked:
		o.wrong(NullAccess, at)
	case o.moved:
		o.wrong(UseAfterMove, at)
	case o.released:
		o.wrong(UseAfterFree, at)
	}
	start := offset
	if o.c.State == Interior {
		start += 8
	}
	if start < 0 || start+int64(bytes) > 64 {
		o.wrong(OutOfBounds, at)
	}
}

func (o *object) release(at Spot) {
	switch {
	case o.c.State == Unchecked: // free(NULL)
	case o.c.State == Local || o.c.State == Global:
		o.wrong(FreeNonHeap, at)
	case o.c.State == Borrowed:
		o.wrong(FreeBorrowed, at)
	case o.moved:
		o.wrong(FreeAfterMove, at)
	case o.released:
		o.wrong(DoubleFree, at)
	case o.c.State == Interior && at == AtStatement:
		o.wrong(FreeInterior, at)
	default:
		o.released, o.owned = true, false
	}
}

// act does once what the statement does. It returns true where it jumps out.
func (o *object) act() bool {
	c := o.c
	switch c.Act {
	case Read, Write, Update:
		if c.Count == Once || c.Count == RepOnce {
			o.access(c.offset(), c.bytes(), AtStatement)
		}
	case Store:
		if c.State == Borrowed {
			o.wrong(Escapes, AtStatement)
		}
	case Release:
		if c.Flow == Loop {
			o.access(0, 1, AtStatement)
		}
		o.release(AtStatement)
	case Borrow:
		o.access(0, 1, AtStatement)
	case Undeclared:
		o.wrong(UnknownCall, AtStatement)
		switch {
		case o.moved:
			o.wrong(UseAfterMove, AtStatement)
		case o.released:
			o.wrong(UseAfterFree, AtStatement)
		}
		o.strange = true
	case JumpOut:
		return true
	}
	return false
}

// before gives the object as the statement finds it.
func before(c Cell, n int) *object {
	o := &object{c: c}
	switch c.State {
	case Live, Interior:
		o.owned = true
	case Freed:
		o.released = true
	case MaybeFreed:
		o.released, o.owned = n == 1, n == 0
	case Moved:
		o.moved = true
	}
	return o
}

// statement runs the assembly for a value of n.
func (o *object) statement(n int) (left bool) {
	turns := 1
	switch {
	case o.c.Flow == Loop:
		turns = 2
	case o.c.Flow == Conditional && n == 0:
		turns = 0
	}
	for range turns {
		if o.act() {
			return true
		}
	}
	return false
}

// Judge follows a Cell for both values of n and says what is wrong.
func Judge(c Cell) Verdict {
	var v Verdict
	for n := range 2 {
		o := before(c, n)
		left := o.statement(n)
		v.Ways[n] = o.owned
		if !left && !o.strange {
			if c.Act == Copy {
				o.access(c.offset(), 1, AtUse)
			}
			if c.After == UsesIt {
				o.access(0, 1, AtUse)
			}
			if o.owned {
				o.release(AtRelease)
			}
			if c.After == Releases {
				o.release(AtExtraRelease)
			}
		}
		if o.owned && !o.strange {
			o.wrong(Leak, AtAllocation)
		}
		for _, f := range o.faults {
			v.add(f)
		}
	}
	switch {
	case c.Decl == NoRegister:
		v.add(Fault{ChangesRegister, AtStatement})
	case c.Decl == NoMemory:
		v.add(Fault{ChangesMemory, AtStatement})
	case c.Decl == NoFlags && c.arm(): // compilers for x86 take the flags as changed by every statement
		v.add(Fault{ChangesFlags, AtStatement})
	case c.Decl == NoEarly:
		v.add(Fault{WritesEarly, AtStatement})
	case c.Dialect == MS && c.call() && c.Spell != PlainC:
		// clang sees what the instructions of a block change, but not what a function called there does.
		v.add(Fault{ChangesRegister, AtStatement})
	}
	v.Unpromised, v.Unseen = unpromised(c, v), unseen(c, v)
	v.MustPass = !v.Bad() && c.plainEnough()
	return v
}

func (v *Verdict) add(f Fault) {
	for _, old := range v.Faults {
		if old == f {
			return
		}
	}
	v.Faults = append(v.Faults, f)
}

func (v Verdict) only(kinds ...Kind) bool {
	for _, f := range v.Faults {
		found := false
		for _, k := range kinds {
			found = found || f.Kind == k
		}
		if !found {
			return false
		}
	}
	return v.Bad()
}

func (v Verdict) at(spot Spot) bool {
	for _, f := range v.Faults {
		if f.At == spot {
			return true
		}
	}
	return false
}

// unpromised holds the faults that the documentation leaves to declarations these functions do not have.
func unpromised(c Cell, v Verdict) string {
	array := c.State == Local || c.State == Global
	copied := c.Act == Copy || c.Entry == Field || c.Entry == RegVar || c.Entry == Symbol ||
		c.Entry == Fixed && (c.call() || c.Count >= RepNever)
	direct := c.Entry != InOutR && c.Entry != ThroughMem && c.Entry != Symbol && c.Act != Copy
	switch {
	case v.only(OutOfBounds) && !array:
		return "the size of what a pointer leads to is checked where @counted_by gives it"
	case v.only(OutOfBounds) && (c.helper() || c.Place == InDestructor || c.Place == FileScope):
		return "a size does not follow a pointer into another function without @counted_by"
	case v.only(OutOfBounds) && !direct:
		return "a size does not follow a copy of the pointer"
	case v.only(UnknownCall) && !v.Ways[0] && !v.Ways[1]:
		return "a function without a contract is refused where it gets an object that has to be released"
	case v.only(NullAccess, OutOfBounds) && !v.at(AtRelease) && copied && (c.After != UsesIt || c.Act == JumpOut):
		return "null is followed for the variable that is declared @nullable, not for a copy"
	case v.only(NullAccess, OutOfBounds) && !v.at(AtUse) && (c.Act == Borrow || c.helper() || c.Place == InDestructor || c.Place == FileScope):
		return "whether a function accepts null is checked where @nonnull or @nullable says it"
	}
	return ""
}

func unseen(c Cell, v Verdict) string {
	why := ""
	for _, f := range v.Faults {
		switch f.Kind {
		case Escapes:
			why = "only the contract is broken"
		case UnknownCall:
			why = "what the function does is not known"
		case ChangesRegister, ChangesMemory, ChangesFlags, WritesEarly:
			why = "the harm depends on what the compiler does around the statement"
		case OutOfBounds:
			if c.State != Local && c.State != Global {
				return ""
			}
			why = "there is no guard page around arrays"
		default:
			if c.Act != Undeclared {
				return "" // one that shows is enough
			}
		}
	}
	return why
}

// plainEnough says that nothing about a harmless cell gives a reason for caution.
func (c Cell) plainEnough() bool {
	return (c.Act == Nothing || c.access() || c.Act == Release || c.Act == Borrow) &&
		(c.State == Live || c.State == Interior || c.State == Borrowed || c.State == Local || c.State == Global) &&
		(c.Entry == InR || c.memoryOperand()) && c.Flow == Straight && c.Place <= InMacro && c.Place != InExpression && c.Count == Once &&
		(c.Decl == Complete || c.Decl == Shared) && c.After != Releases && c.Dialect != MS
}
