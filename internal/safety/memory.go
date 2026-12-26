package safety

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/ir"
)

// wrote notes a memory write that a barrier has to follow.
func (o *orderCheck) wrote(p *path) {
	for _, kind := range o.barrierKinds {
		p.unfenced.add(kind)
		delete(p.unfenced, "?"+kind)
	}
}

func (o *orderCheck) fence(p *path, contract *contract) {
	if contract != nil {
		for _, kind := range contract.barrier {
			delete(p.unfenced, kind)
			delete(p.unfenced, "?"+kind)
		}
	}
}

// access checks that a storage may be read or written now.
func (o *orderCheck) access(p *path, origin, mode string, at place, operation, initialization bool) bool {
	if origin == "" {
		o.unproven("UNKNOWN_BORROW_ORIGIN", "memory access origin is not established", at)
		return false
	}
	if p.dead[origin] {
		o.violated("EXPIRED_BORROW_ORIGIN",
			"access uses an expired, released or relocated storage origin", at)
		return false
	}
	if mode == "write" && !operation && !initialization {
		permission, ok := p.permissions[origin]
		if !ok {
			permission = "unknown"
		}
		if permission != "writable" {
			code, status := "UNKNOWN_STORAGE_PERMISSION", "unverified"
			if permission == "readonly" {
				code, status = "READONLY_STORAGE_WRITE", "violation"
			}
			o.report(code, status, "write access requires writable storage", at, "memoryPermission",
				obj("origin", origin, "storagePermission", permission, "access", mode))
			return false
		}
	}
	for _, key := range sorted(p.loans) {
		if l := p.loans[key]; l.origin == origin && (mode != "read" || l.mode == "write") {
			o.violated("BORROW_ACCESS_CONFLICT", mode+" conflicts with active "+l.mode+" borrow", at,
				"borrow", l.report())
			return false
		}
	}
	if !operation && mode != "read" {
		for _, id := range o.selected {
			if _, ok := p.states[pair(id, origin)]; ok {
				o.unproven("UNMODELED_PROTOCOL_MUTATION",
					"raw memory access may change a protocol resource", at)
				return false
			}
		}
	}
	return true
}

// touch applies a read or write by the CPU to the marks of the bytes concerned.
func (o *orderCheck) touch(p *path, origin, mode string, bytes span, known bool, at place) bool {
	if origin == "" {
		return true
	}
	for _, name := range sorted(o.checker.marks) {
		spec := o.checker.marks[name]
		m, ok := p.marks[pair(origin, name)]
		if !ok {
			continue
		}
		if slices.Contains(spec.forbids, mode) {
			hit := known && m.definite.touches(bytes)
			maybe := m.possibleAll || known && m.possible.touches(bytes) || !known && len(m.possible) > 0
			if hit || maybe {
				code, status, carry := "UNKNOWN_MARK_ACCESS", "unverified", "may carry"
				if hit {
					code, status, carry = "MARK_FORBIDS_ACCESS", "violation", "carry"
				}
				o.report(code, status, "CPU "+mode+" of bytes that "+carry+" mark '"+name+"'", at,
					"markRequirement", obj("mark", name, "source", spec.origin, "access", mode,
						"byteRange", orNil(known, []any{bytes.lo, bytes.hi}), "status", status))
				return false
			}
		}
		if slices.Contains(spec.clearedBy, mode) {
			p.clearMark(origin, name, bytes, known)
		}
	}
	return true
}

// libraryAccesses returns what a function of the C library does to the storage it is given.
func libraryAccesses(symbol string, nullFirst bool) []memoryAccess {
	first := func(mode string) memoryAccess { return memoryAccess{argument: 1, mode: mode} }
	switch symbol {
	case free:
		if !nullFirst {
			return []memoryAccess{first("release")}
		}
	case realloc:
		if !nullFirst {
			return []memoryAccess{first("relocate")}
		}
	case cPrefix + "memcpy", cPrefix + "memmove":
		return []memoryAccess{first("write"), {argument: 2, mode: "read"}}
	case cPrefix + "memset":
		return []memoryAccess{first("write")}
	case cPrefix + "memcmp":
		return []memoryAccess{first("read"), {argument: 2, mode: "read"}}
	case cPrefix + "memchr", cPrefix + "strlen":
		return []memoryAccess{first("read")}
	}
	return nil
}

// externalAccesses applies what a function that is not in view does to the storage it is given.
func (o *orderCheck) externalAccesses(p *path, symbol string, args arguments, at place) bool {
	contract := o.contracts[symbol]
	nullFirst := len(args.pointers) > 0 && args.pointers[0].kind == "null"
	accesses := libraryAccesses(symbol, nullFirst)
	releaser := symbol == free || symbol == realloc
	if contract != nil {
		for _, a := range contract.accesses {
			if !(nullFirst && releaser && a.argument == 1 && a.releases()) {
				accesses = append(accesses, a)
			}
		}
	}
	var invalidated, changed []string
	for _, a := range accesses {
		if a.argument > len(args.pointers) {
			o.unproven("MEMORY_ARGUMENT_MISMATCH", "memory contract argument is absent", at)
			return false
		}
		to := args.pointers[a.argument-1]
		if !o.accessFits(symbol, contract, a, to.extent, at) ||
			!o.access(p, to.origin, a.mode, at, false, false) {
			return false
		}
		if a.releases() {
			if !o.releasable(symbol, p.allocators[to.origin], a.mode, to.extent, at) {
				return false
			}
			invalidated = append(invalidated, to.origin)
		} else if !o.touch(p, to.origin, a.mode, span{}, false, at) {
			return false
		}
		if a.mode != "read" {
			changed = append(changed, to.origin)
		}
	}
	if o.needsAccess && (contract == nil || !contract.accessesDeclared) {
		o.unproven("MISSING_MEMORY_CONTRACT",
			"ordered memory verification requires a complete external access contract", at)
		return false
	}
	for _, origin := range changed {
		delete(p.values, origin)
	}
	if len(changed) > len(invalidated) {
		o.wrote(p)
	}
	for _, origin := range invalidated {
		p.dead.add(origin)
		p.dropMarks(origin)
	}
	return contract == nil || o.applyMarks(p, contract, args, at)
}

// accessFits checks the size and the alignment that a contract asks for.
func (o *orderCheck) accessFits(symbol string, contract *contract, a memoryAccess, e extent,
	at place) bool {
	established := e.established()
	if a.minBytes > 0 {
		status := e.holds(a.minBytes)
		requirement := obj("symbol", symbol, "source", contract.origin, "argument", a.argument,
			"access", a.mode, "requiredMinimumBytes", a.minBytes, "file", at.fn.File, "line", at.line,
			"callChain", at.chain, "status", status, "storageBytes", orNil(established, e.size),
			"byteOffset", orNil(established, e.offset), "availableBytes", orNil(established, e.size-e.offset),
			"unit", "c-sizeof-bytes")
		o.accessCapacity.add(requirement)
		if status != "verified" {
			code := "MEMORY_CAPACITY_REQUIREMENT"
			if e.invalid {
				code = "MEMORY_POINTER_RANGE"
			} else if !established {
				code = "UNKNOWN_MEMORY_CAPACITY"
			}
			o.report(code, status, "memory access capacity requirement is not satisfied or established", at,
				"capacityRequirement", requirement)
			return false
		}
	}
	if a.alignment > 0 {
		status := e.aligned(a.alignment)
		requirement := obj("symbol", symbol, "source", contract.origin, "argument", a.argument,
			"access", a.mode, "requiredAlignment", a.alignment,
			"baseAlignment", orNil(e.alignment > 0, e.alignment),
			"byteOffset", orNil(established, e.offset), "file", at.fn.File, "line", at.line,
			"callChain", at.chain, "status", status, "unit", "c-sizeof-bytes")
		o.accessAlignment.add(requirement)
		if status != "verified" {
			o.report(alignmentCode(e, status, "MEMORY"), status,
				"memory access alignment requirement is not satisfied or established", at,
				"alignmentRequirement", requirement)
			return false
		}
	}
	return true
}

// releasable checks that symbol may release what allocator returned.
func (o *orderCheck) releasable(symbol, allocator, mode string, e extent, at place) bool {
	if allocator == "" {
		if symbol == free || symbol == realloc {
			o.violated("RELEASE_NOT_ALLOCATED", symbol+" of storage that no allocation contract produced", at)
			return false
		}
		return true
	}
	switch {
	case !slices.Contains(o.contracts[allocator].allocates.releasedBy, symbol):
		o.violated("RELEASE_ALLOCATOR_MISMATCH", "storage from "+allocator+" is "+mode+"d by "+symbol+
			", which its allocation contract does not name", at)
	case e.invalid || e.known && e.offset != 0:
		o.violated("RELEASE_NOT_ALLOCATION_START",
			symbol+" of a pointer that is not the start of its allocation", at)
	case !e.known && !e.atStart:
		o.unproven("UNKNOWN_RELEASE_POSITION",
			symbol+" of a pointer whose position in its allocation is not established", at)
	default:
		return true
	}
	return false
}

func (o *orderCheck) applyMarks(p *path, contract *contract, args arguments, at place) bool {
	for _, m := range contract.marks {
		if m.argument > len(args.pointers) || m.lengthArgument > len(args.pointers) {
			o.unproven("MARK_ARGUMENT_MISMATCH", "mark contract argument is absent", at)
			return false
		}
		to, length := args.pointers[m.argument-1], int64(wholeStorage)
		if m.lengthArgument > 0 {
			length = args.lengths[m.lengthArgument-1]
		}
		bytes, known := to.extent.marked(length)
		if to.origin == "" {
			o.unproven("UNKNOWN_MARK_TARGET", "mark operation addresses storage that is not established", at)
			return false
		}
		for _, name := range m.clear {
			p.clearMark(to.origin, name, bytes, known)
		}
		for _, name := range m.set {
			p.setMark(to.origin, name, bytes, known)
		}
	}
	return true
}

var modeNames = [...]string{ir.ReadAccess: "read", ir.WriteAccess: "write", ir.UpdateAccess: "update"}

// memory follows a memory access in the source and says whether the path goes on.
func (o *orderCheck) memory(m ir.StepMemory, p *path, at place) bool {
	to, mode := p.pointedBy(m.Value), modeNames[m.Mode]
	if o.checkMemory && to.kind == "null" {
		o.violated("NULL_POINTER_ACCESS", "memory access uses a known null pointer", at)
		return false
	}
	if to.origin == "" && m.Optional && !o.checkMemory {
		return true
	}
	if !o.access(p, to.origin, mode, at, false, false) {
		return false
	}
	e := to.extent
	if o.checkMemory && !o.sourceAccess(m, mode, e, at) {
		return false
	}
	known := e.established() && m.AccessBytes > 0
	bytes := span{}
	if known {
		bytes = span{e.offset, sum(e.offset, m.AccessBytes)}
	}
	if !o.touch(p, to.origin, mode, bytes, known, at) {
		return false
	}
	if mode != "read" {
		delete(p.values, to.origin)
		o.wrote(p)
	}
	return true
}

func (o *orderCheck) sourceAccess(m ir.StepMemory, mode string, e extent, at place) bool {
	known := e.established()
	status, code := "verified", ""
	switch {
	case e.invalid || known && m.AccessBytes > e.size-e.offset:
		status, code = "violation", "SOURCE_ACCESS_RANGE"
	case !known || m.AccessBytes <= 0 || m.AccessAlignment <= 0:
		status, code = "unverified", "UNKNOWN_SOURCE_ACCESS_RANGE"
	default:
		status = e.aligned(m.AccessAlignment)
		if status == "violation" {
			code = "SOURCE_ACCESS_ALIGNMENT"
		} else if status == "unverified" {
			code = "UNKNOWN_SOURCE_ACCESS_ALIGNMENT"
		}
	}
	found := obj("file", at.fn.File, "line", at.line, "callChain", at.chain, "access", mode,
		"accessBytes", m.AccessBytes, "requiredAlignment", m.AccessAlignment,
		"availableBytes", orNil(known, e.size-e.offset), "byteOffset", orNil(known, e.offset),
		"baseAlignment", e.alignment, "status", status, "unit", "c-sizeof-bytes")
	o.sourceAccesses.add(found)
	if status != "verified" {
		o.report(code, status, "source memory access range or alignment is not established", at,
			"capacityRequirement", found)
		return false
	}
	return true
}

func (o *orderCheck) formation(arg ir.Pointer, p *path, at place) bool {
	if !o.checkMemory {
		return true
	}
	to := p.pointedBy(arg)
	if to.kind == "null" {
		o.violated("NULL_POINTER_ARITHMETIC", "pointer arithmetic uses a known null pointer", at)
		return false
	}
	if p.dead[to.origin] {
		o.violated("EXPIRED_BORROW_ORIGIN", "pointer arithmetic uses an expired storage origin", at)
		return false
	}
	e := to.extent
	known := to.origin != "" && e.established()
	status, code := "verified", ""
	if e.invalid {
		status, code = "violation", "SOURCE_POINTER_RANGE"
	} else if !known {
		status, code = "unverified", "UNKNOWN_SOURCE_POINTER_RANGE"
	}
	found := obj("file", at.fn.File, "line", at.line, "callChain", at.chain, "status", status,
		"storageBytes", orNil(known, e.size), "byteOffset", orNil(known, e.offset),
		"unit", "c-sizeof-bytes")
	o.formations.add(found)
	if status != "verified" {
		o.report(code, status, "pointer formation must stay within storage or one past its end", at,
			"capacityRequirement", found)
		return false
	}
	return true
}

var comparisonNames = [...]string{ir.Equal: "==", ir.NotEqual: "!=", ir.Less: "<", ir.Greater: ">",
	ir.LessOrEqual: "<=", ir.GreaterOrEqual: ">="}

func (o *orderCheck) comparison(s ir.StepPointerComparison, p *path, at place) bool {
	if !o.checkMemory {
		return true
	}
	left, right := p.resolve(s.Left), p.resolve(s.Right)
	details := obj("operator", comparisonNames[s.Operator], "leftOrigin", textOrNil(left),
		"rightOrigin", textOrNil(right))
	if p.dead[left] || p.dead[right] {
		o.violated("EXPIRED_BORROW_ORIGIN", "comparison uses an expired storage origin", at,
			"pointerComparison", details)
		return false
	}
	if s.Operator != ir.Equal && s.Operator != ir.NotEqual {
		o.unproven("UNSUPPORTED_POINTER_ORDER",
			"pointer ordering needs array/subobject and language-specific verification", at,
			"pointerComparison", details)
		return false
	}
	return true
}

func (o *orderCheck) difference(s ir.StepPointerDifference, p *path, at place) bool {
	if !o.checkMemory {
		return true
	}
	left, right := p.resolve(s.Left), p.resolve(s.Right)
	details := obj("leftOrigin", textOrNil(left), "rightOrigin", textOrNil(right))
	switch {
	case p.dead[left] || p.dead[right]:
		o.violated("EXPIRED_BORROW_ORIGIN", "pointer difference uses an expired storage origin", at,
			"pointerDifference", details)
	case left != "" && right != "" && left != right:
		o.violated("POINTER_DIFFERENT_STORAGE",
			"pointer subtraction requires pointers into the same array object", at,
			"pointerDifference", details)
	default:
		o.unproven("UNSUPPORTED_POINTER_DIFFERENCE",
			"pointer difference needs array-layout and result-range verification", at,
			"pointerDifference", details)
	}
	return false
}

// mmio checks a volatile access against the register map.
func (o *orderCheck) mmio(s ir.StepMMIO, p *path, at place) bool {
	var r *register
	for i := range o.checker.registers {
		if k := &o.checker.registers[i]; s.Address < k.address+k.width && k.address < s.Address+s.Width {
			r = k
		}
	}
	block := ""
	var code, status, message string
	switch {
	case r != nil:
		code, status, message = registerAccess(r, s, p)
	default:
		for _, b := range o.blocks {
			if s.Address < b.base+b.size && b.base < s.Address+s.Width {
				block = b.id
			}
		}
		code, status = "UNKNOWN_MMIO_ADDRESS", "unverified"
		message = "volatile access at an address no register map declares"
		if block != "" {
			code, status = "MMIO_UNDECLARED_REGISTER", "violation"
			message = "access inside register block '" + block + "' where no register is declared"
		}
	}
	var value, id, source any
	if s.Value != nil {
		value = *s.Value
	}
	if r != nil {
		id, source = r.id, r.origin
	}
	if status == "" {
		status = "verified"
	}
	o.protocolResult.registers.add(obj("file", at.fn.File, "line", at.line, "callChain", at.chain,
		"address", s.Address, "width", s.Width, "access", modeNames[s.Mode], "operation", s.Operation,
		"value", value, "register", id, "block", textOrNil(block), "source", source, "status", status))
	if status != "verified" {
		o.report(code, status, message, at)
		return false
	}
	o.assumptions.add(r.assumption)
	return true
}

// registerAccess returns what is wrong with an access to a register, or empty texts.
func registerAccess(r *register, s ir.StepMMIO, p *path) (code, status, message string) {
	reads, writes := s.Mode != ir.WriteAccess, s.Mode != ir.ReadAccess
	update := s.Mode == ir.UpdateAccess
	switch {
	case r.address != s.Address || r.width != s.Width:
		return "MMIO_ACCESS_WIDTH", "violation", "access of " + decimal(s.Width) + " bytes at offset " +
			decimal(s.Address-r.address) + " of " + decimal(r.width) + "-byte register '" + r.id + "'"
	case writes && r.access == "read-only":
		return "MMIO_READ_ONLY_WRITE", "violation", "write to read-only register '" + r.id + "'"
	case reads && r.access == "write-only":
		return "MMIO_WRITE_ONLY_READ", "violation", "read of write-only register '" + r.id + "'"
	case writes && r.requiresBarrier != "" && p.unfenced[r.requiresBarrier]:
		return "MMIO_BARRIER_REQUIRED", "violation", "write to '" + r.id +
			"' may overtake earlier memory writes: no '" + r.requiresBarrier +
			"' barrier since the last write on this path"
	case writes && r.requiresBarrier != "" && p.unfenced["?"+r.requiresBarrier]:
		return "UNKNOWN_MMIO_BARRIER", "unverified", "write to '" + r.id + "' needs a '" +
			r.requiresBarrier + "' barrier after any memory writes made before this function was entered"
	case update && r.writeOneToClear != 0:
		return "MMIO_WRITE_ONE_TO_CLEAR_UPDATE", "violation", "read-modify-write of '" + r.id +
			"' writes back set write-one-to-clear bits and clears them"
	case update && r.readToClear != 0:
		return "MMIO_READ_TO_CLEAR_UPDATE", "violation", "read-modify-write of '" + r.id +
			"' clears read-to-clear bits as a side effect of its read"
	case writes && r.reservedMask != 0:
		switch reservedBits(r, s) {
		case wrongBits:
			return "MMIO_RESERVED_BITS", "violation", "store to '" + r.id +
				"' does not keep its reserved bits (" + r.reservedWrite + ")"
		case unknownBits:
			return "UNKNOWN_MMIO_RESERVED_BITS", "unverified", "what the store to '" + r.id +
				"' leaves in its reserved bits is not established"
		}
	}
	return "", "", ""
}

type bitsVerdict uint8

const (
	unknownBits bitsVerdict = iota
	rightBits
	wrongBits
)

// reservedBits says whether a store leaves the reserved bits of a register as they have to be.
func reservedBits(r *register, s ir.StepMMIO) bitsVerdict {
	preserve := r.reservedWrite == "preserve"
	if s.Mode == ir.WriteAccess && preserve {
		return wrongBits
	}
	if s.Value == nil {
		return unknownBits
	}
	bits := *s.Value & r.reservedMask
	kept := preserve || r.reservedReadsZero // combining with zero bits leaves what has to be there
	switch {
	case s.Mode == ir.WriteAccess && bits == 0:
		return rightBits
	case s.Mode == ir.WriteAccess:
		return wrongBits
	case s.Operation == "|=" && bits != 0:
		return wrongBits
	case s.Operation == "|=" && kept:
		return rightBits
	case s.Operation == "&=" && preserve && bits == r.reservedMask:
		return rightBits
	case s.Operation == "&=" && !preserve && (bits == 0 || r.reservedReadsZero):
		return rightBits
	case s.Operation == "^=" && kept && bits != 0:
		return wrongBits
	case s.Operation == "^=" && kept:
		return rightBits
	}
	return unknownBits
}
