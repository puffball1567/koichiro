package safety

import "slices"

func (l *loader) protocolDocument(path string, operations set) {
	doc := l.read(path, "protocols")
	doc.keys(path, "schemaVersion", "kind", "id", "version", "machines", "artifacts", "compilation",
		"target", "marks", "regions", "mmio")
	l.registerDefinitions(doc, path)
	l.markDefinitions(doc, path)
	l.regionDefinitions(doc, path)
	l.bindings(doc, path)
	version := doc.word("version", path)
	if !doc.has("machines") && (doc.has("mmio") || doc.has("regions") || doc.has("marks")) {
		return
	}
	for _, n := range doc.list("machines", path+": machines must be a nonempty array") {
		n.keys(path, "id", "states", "initial", "terminal", "operations", "boundaries", "forbidWhile")
		p := &protocol{id: n.word("id", path), initial: n.word("initial", path),
			states: n.words("states", path), terminal: n.words("terminal", path),
			pkg: doc.word("id", path), version: version, origin: path,
			forbidWhile: make(map[string][]string)}
		l.machine(n, p, path, operations)
		l.protocols[p.id] = p
	}
}

func (l *loader) machine(n *node, p *protocol, path string, operations set) {
	if l.protocols[p.id] != nil {
		fail(path, ": conflicting protocol '", p.id, "'")
	}
	if !slices.Contains(p.states, p.initial) || len(p.terminal) == 0 {
		fail(path, ": invalid initial or empty terminal states")
	}
	for _, state := range p.terminal {
		if !slices.Contains(p.states, state) {
			fail(path, ": unknown terminal state '", state, "'")
		}
	}
	if guards := n.get("forbidWhile"); guards != nil {
		if !guards.is(objectNode) {
			fail(path, ": forbidWhile must map states to forbidden effect arrays")
		}
		for i, state := range guards.names {
			if !slices.Contains(p.states, state) {
				fail(path, ": unknown forbidWhile state '", state, "'")
			}
			forbid := &node{kind: objectNode, names: []string{"forbid"}, items: guards.items[i : i+1]}
			effects := forbid.effects("forbid", path)
			for _, effect := range effects {
				if slices.Contains(externalEffects, effect) {
					fail(path, ": forbidWhile cannot name '", effect, "'; forbid it in a profile")
				}
			}
			if state == p.initial && len(effects) > 0 {
				fail(path, ": initial-state prohibitions require an established resource; ",
					"use a transition into the guarded state")
			}
			p.forbidWhile[state] = effects
		}
	}
	acquires, releases := false, false
	for _, item := range n.list("operations", path+": operations must be a nonempty array") {
		o := readOperation(item, path)
		l.checkOperation(&o, p, path, operations)
		operations.add(o.symbol)
		p.operations = append(p.operations, o)
		for _, t := range o.transitions {
			acquires = acquires || t.borrowArgument > 0
			releases = releases || t.releaseBorrow
		}
	}
	if releases && !acquires {
		fail(path, ": borrow completion without any borrow acquisition")
	}
	if boundaries := n.get("boundaries"); boundaries != nil {
		if !boundaries.is(arrayNode) {
			fail(path, ": boundaries must be an array")
		}
		for _, item := range boundaries.items {
			b := readBoundary(item, p, path)
			for _, other := range l.boundaries[b.symbol] {
				if other.protocol == b.protocol && other.argument == b.argument {
					fail(path, ": conflicting/repeated boundary for protocol and resource argument")
				}
			}
			l.boundaries[b.symbol] = append(l.boundaries[b.symbol], b)
		}
	}
}

func readOperation(n *node, path string) operation {
	n.keys(path, "symbol", "argument", "from", "to", "borrow", "releaseBorrow", "outcomes")
	o := operation{symbol: n.word("symbol", path), argument: n.get("argument").argument(path),
		sources: n.words("from", path)}
	outcomes := n.get("outcomes")
	if outcomes == nil {
		o.transitions = []transition{readTransition(n, o.argument, path)}
		return o
	}
	for _, name := range []string{"to", "borrow", "releaseBorrow"} {
		if n.has(name) {
			fail(path, ": outcomes cannot be combined with unconditional transition fields")
		}
	}
	const message = ": outcomes must cover zero and nonzero exactly once"
	if !outcomes.is(arrayNode) || len(outcomes.items) != 2 {
		fail(path, message)
	}
	for i, item := range outcomes.items {
		item.keys(path, "result", "to", "borrow", "releaseBorrow")
		t := readTransition(item, o.argument, path)
		t.result = item.word("result", path)
		if t.result != "zero" && t.result != "nonzero" || i > 0 && t.result == o.transitions[0].result {
			fail(path, message)
		}
		o.transitions = append(o.transitions, t)
	}
	return o
}

func readTransition(n *node, resource int, path string) transition {
	t := transition{target: n.word("to", path)}
	if loan := n.get("borrow"); loan != nil {
		loan.keys(path, "argument", "mode", "minBytes", "alignment", "lengthArgument", "requireMarks",
			"requireRegion", "marksOnRelease")
		t.requireRegion = loan.someWords("requireRegion", path, ": requireRegion must be nonempty")
		if length := loan.get("lengthArgument"); length != nil {
			t.lengthArgument = length.argument(path)
		}
		t.requireMarks = loan.someWords("requireMarks", path, ": requireMarks must be nonempty")
		t.marksOnRelease = loan.someWords("marksOnRelease", path, ": marksOnRelease must be nonempty")
		if loan.has("alignment") {
			t.alignment = loan.get("alignment").alignment(path)
		}
		if bytes := loan.get("minBytes"); bytes != nil {
			if !bytes.within(1, 1000000000) {
				fail(path, ": minBytes must be an integer from 1 to 1000000000")
			}
			t.minBytes = bytes.number
		}
		t.borrowArgument = loan.get("argument").argument(path)
		t.borrowMode = loan.word("mode", path)
		if t.borrowMode != "read" && t.borrowMode != "write" {
			fail(path, ": borrow mode must be read or write")
		}
		if t.borrowArgument == resource {
			fail(path, ": resource cannot borrow itself")
		}
		if t.lengthArgument > 0 && (t.lengthArgument == t.borrowArgument || t.lengthArgument == resource) {
			fail(path, ": lengthArgument must name a separate argument")
		}
	}
	t.releaseBorrow = n.flag("releaseBorrow", path+": releaseBorrow must be boolean")
	if t.releaseBorrow && t.borrowArgument != 0 {
		fail(path, ": cannot acquire and end a borrow in one operation")
	}
	return t
}

func (l *loader) checkOperation(o *operation, p *protocol, path string, operations set) {
	if len(o.sources) == 0 {
		fail(path, ": invalid transition")
	}
	for _, t := range o.transitions {
		if !slices.Contains(p.states, t.target) {
			fail(path, ": invalid transition target")
		}
		for _, name := range extend(t.requireMarks, t.marksOnRelease...) {
			l.markReferences = append(l.markReferences, reference{name, path})
		}
		for _, name := range t.requireRegion {
			l.propertyReferences = append(l.propertyReferences, reference{name, path})
		}
		if len(t.marksOnRelease) > 0 && t.borrowArgument == 0 {
			fail(path, ": marksOnRelease belongs to the operation that starts the borrow")
		}
	}
	for _, state := range o.sources {
		if !slices.Contains(p.states, state) {
			fail(path, ": unknown source state '", state, "'")
		}
	}
	if operations[o.symbol] {
		fail(path, ": conflicting protocol operation '", o.symbol, "'")
	}
	switch c := l.contracts[o.symbol]; {
	case c == nil:
		fail(path, ": protocol operation requires external effect contract '", o.symbol, "'")
	case c.preservesProtocols:
		fail(path, ": protocol operation cannot preserve all protocols")
	case c.returns != nil:
		fail(path, ": returnPointer cannot be combined with a protocol operation")
	case c.allocates != nil:
		fail(path, ": allocates cannot be combined with a protocol operation")
	}
}

func readBoundary(n *node, p *protocol, path string) boundary {
	n.keys(path, "symbol", "argument", "entry", "exit", "outcomes")
	b := boundary{symbol: n.word("symbol", path), protocol: p.id,
		argument: n.get("argument").argument(path), origin: path}
	if !n.has("entry") {
		fail(path, ": boundary requires entry")
	}
	b.entry = readBoundaryState(n.get("entry"), p, b.argument, path)
	outcomes := n.get("outcomes")
	if outcomes == nil {
		if !n.has("exit") {
			fail(path, ": boundary requires exit or outcomes")
		}
		b.exit = readBoundaryState(n.get("exit"), p, b.argument, path)
		return b
	}
	if n.has("exit") {
		fail(path, ": boundary outcomes conflict with unconditional exit")
	}
	const message = ": boundary outcomes must cover zero and nonzero exactly once"
	if !outcomes.is(arrayNode) || len(outcomes.items) != 2 {
		fail(path, message)
	}
	for i, item := range outcomes.items {
		item.keys(path, "result", "exit")
		result := item.word("result", path)
		if result != "zero" && result != "nonzero" || i > 0 && result == b.outcomes[0].result {
			fail(path, message)
		}
		if !item.has("exit") {
			fail(path, ": boundary outcome requires exit")
		}
		b.outcomes = append(b.outcomes,
			boundaryOutcome{result, readBoundaryState(item.get("exit"), p, b.argument, path)})
	}
	return b
}

func readBoundaryState(n *node, p *protocol, resource int, path string) boundaryState {
	n.keys(path, "state", "borrow")
	s := boundaryState{state: n.word("state", path)}
	if !slices.Contains(p.states, s.state) {
		fail(path, ": unknown boundary state")
	}
	loan := n.get("borrow")
	if loan == nil {
		fail(path, ": boundary must explicitly specify borrow (null for none)")
	}
	if !loan.is(nullNode) {
		loan.keys(path, "argument", "mode")
		s.bufferArgument = loan.get("argument").argument(path)
		s.mode = loan.word("mode", path)
		if s.mode != "read" && s.mode != "write" || s.bufferArgument == resource {
			fail(path, ": invalid boundary borrow")
		}
	}
	return s
}

const (
	minInt64 = -1 << 63
	maxInt64 = 1<<63 - 1
)

func (l *loader) registerDefinitions(doc *node, path string) {
	n := doc.get("mmio")
	if n == nil {
		return
	}
	where := path + ": mmio"
	n.keys(where, "assumption", "blocks", "registers")
	assumption := n.word("assumption", where)
	registers := n.list("registers", path+": mmio.registers must be a nonempty array")
	if n.has("blocks") {
		for _, item := range n.list("blocks", path+": mmio.blocks must be a nonempty array") {
			where := path + ": mmio block"
			item.keys(where, "id", "base", "size")
			b := registerBlock{id: item.word("id", where), origin: path,
				base: item.get("base").integer(where+" base", 0, maxInt64/2),
				size: item.get("size").integer(where+" size", 1, maxInt64/2)}
			for _, other := range l.blocks {
				if other.id == b.id || b.base < other.base+other.size && other.base < b.base+b.size {
					fail(path, ": mmio block '", b.id, "' repeats or overlaps '", other.id, "' (",
						other.origin, ")")
				}
			}
			l.blocks = append(l.blocks, b)
		}
	}
	for _, item := range registers {
		r := readRegister(item, path)
		r.assumption = assumption
		for _, other := range l.registers {
			if other.id == r.id || r.address < other.address+other.width && other.address < r.address+r.width {
				fail(path, ": register '", r.id, "': repeats or overlaps register '", other.id, "' (",
					other.origin, ")")
			}
		}
		l.registers = append(l.registers, r)
	}
}

func readRegister(n *node, path string) register {
	n.keys(path+": register", "id", "address", "width", "access", "reserved", "writeOneToClear",
		"readToClear", "requiresBarrier")
	r := register{id: n.word("id", path+": register"), origin: path}
	where := path + ": register '" + r.id + "'"
	if !n.has("address") {
		fail(where, ": missing 'address'")
	}
	r.address = n.get("address").integer(where+" address", 0, maxInt64/2)
	width := n.get("width")
	if !width.within(1, 8) || width.number&(width.number-1) != 0 {
		fail(where, ": width must be 1, 2, 4 or 8 bytes")
	}
	r.width = width.number
	if r.address%r.width != 0 {
		fail(where, ": address is not aligned to its width")
	}
	r.access = n.word("access", where)
	if !slices.Contains([]string{"read-write", "read-only", "write-only"}, r.access) {
		fail(where, ": access must be read-write, read-only or write-only")
	}
	mask := func(n *node, name, called string) int64 {
		x := n.get(name).integer(where+" "+called, minInt64, maxInt64)
		if r.width < 8 && x>>(8*r.width) != 0 {
			fail(where, ": ", called, " exceeds the register width")
		}
		return x
	}
	if reserved := n.get("reserved"); reserved != nil {
		reserved.keys(where+" reserved", "mask", "write", "readsAs")
		if reserved.has("readsAs") {
			if reserved.word("readsAs", where+" reserved") != "zero" {
				fail(where, ": reserved readsAs must be zero")
			}
			r.reservedReadsZero = true
		}
		if !reserved.has("mask") {
			fail(where, ": reserved requires 'mask'")
		}
		r.reservedMask = mask(reserved, "mask", "reserved mask")
		r.reservedWrite = reserved.word("write", where+" reserved")
		if r.reservedWrite != "zero" && r.reservedWrite != "preserve" {
			fail(where, ": reserved write must be zero or preserve")
		}
	}
	if n.has("requiresBarrier") {
		r.requiresBarrier = n.word("requiresBarrier", where)
		if r.access == "read-only" {
			fail(where, ": a read-only register is never written, so it needs no barrier")
		}
	}
	if n.has("writeOneToClear") {
		r.writeOneToClear = mask(n, "writeOneToClear", "writeOneToClear")
	}
	if n.has("readToClear") {
		r.readToClear = mask(n, "readToClear", "readToClear")
	}
	if r.access == "read-only" && r.writeOneToClear != 0 {
		fail(where, ": a read-only register has no write-one-to-clear bits")
	}
	if r.access == "write-only" && r.readToClear != 0 {
		fail(where, ": a write-only register has no read-to-clear bits")
	}
	return r
}
