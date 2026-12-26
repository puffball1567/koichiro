package safety

import (
	"os"
	"slices"
	"strings"
)

func (l *loader) contractDocument(path string) {
	doc := l.read(path, "contracts")
	doc.keys(path, "schemaVersion", "kind", "id", "version", "library", "effectVocabulary",
		"functions", "artifacts", "compilation", "target", "marks", "regions")
	common := contract{library: doc.flag("library", path+": library must be boolean"),
		origin: path, vocabulary: 1, maxStackBytes: -1}
	if v := doc.get("effectVocabulary"); v != nil {
		if !v.within(1, 2) {
			fail(path, ": effectVocabulary must be 1 or 2")
		}
		common.vocabulary = int(v.number)
	}
	l.markDefinitions(doc, path)
	l.regionDefinitions(doc, path)
	l.bindings(doc, path)
	common.version = doc.word("version", path)
	common.pkg = doc.word("id", path)
	functions := doc.get("functions")
	if !functions.is(arrayNode) {
		fail(path, ": functions must be an array")
	}
	for _, n := range functions.items {
		c := common
		l.contract(n, &c, path)
		if l.contracts[c.symbol] != nil {
			fail(path, ": conflicting/repeated contract for '", c.symbol, "'")
		}
		l.contracts[c.symbol] = &c
	}
}

func (l *loader) contract(n *node, c *contract, path string) {
	n.keys(path+": function", "symbol", "effects", "assumption", "preservesProtocols", "accesses",
		"contexts", "maxCallDepth", "returnPointer", "allocates", "marks", "maxStackBytes", "barrier")
	c.barrier = n.someWords("barrier", path, ": barrier must be a nonempty array of barrier kinds")
	for _, kind := range c.barrier {
		l.barrierKinds = addNew(l.barrierKinds, kind)
	}
	c.symbol = n.word("symbol", path)
	c.preservesProtocols = n.flag("preservesProtocols", path+": preservesProtocols must be boolean")
	c.effects = n.effects("effects", path)
	c.assumption = n.word("assumption", path)
	if c.vocabulary < 2 {
		for _, effect := range c.effects {
			if slices.Contains(externalEffects, effect) {
				fail(path, ": effect '", effect, "' needs \"effectVocabulary\": 2, with which every ",
					"entry of the document says whether it has the effects ",
					strings.Join(externalEffects, ", "))
			}
		}
	}
	if depth := n.get("maxCallDepth"); depth != nil {
		c.maxCallDepth = depth.callDepth(path)
	}
	if bytes := n.get("maxStackBytes"); bytes != nil {
		if !bytes.within(0, 1_000_000_000) {
			fail(path, ": function maxStackBytes must be an integer from 0 to 1000000000")
		}
		c.maxStackBytes = bytes.number
	}
	if r := n.get("returnPointer"); r != nil {
		r.keys(path+": returnPointer", "argument", "byteOffset", "nullable")
		c.returns = &returnedPointer{argument: r.get("argument").argument(path),
			nullable: r.flag("nullable", path+": returnPointer.nullable must be boolean")}
		if offset := r.get("byteOffset"); offset != nil {
			if !offset.within(-1000000000, 1000000000) {
				fail(path, ": returnPointer.byteOffset must be an integer from -1000000000 to 1000000000")
			}
			c.returns.offset = offset.number
		}
	}
	if a := n.get("allocates"); a != nil {
		c.allocates = l.allocator(a, path, n.has("returnPointer"))
	}
	if n.has("contexts") {
		c.contextsDeclared = true
		c.contexts = n.someWords("contexts", path, ": API contexts must be nonempty")
		for _, context := range c.contexts {
			if _, ok := l.contexts[context]; !ok {
				fail(path, ": unknown API context '", context, "'")
			}
		}
	}
	if accesses := n.get("accesses"); accesses != nil {
		c.accessesDeclared = true
		if !accesses.is(arrayNode) {
			fail(path, ": accesses must be an array")
		}
		for _, entry := range accesses.items {
			a := access(entry, path)
			for _, other := range c.accesses {
				if other.argument == a.argument && other.mode == a.mode {
					fail(path, ": duplicate memory access")
				}
			}
			c.accesses = append(c.accesses, a)
		}
	}
	if n.has("marks") {
		for _, entry := range n.list("marks", path+": function marks must be a nonempty array") {
			c.marks = append(c.marks, l.markEffect(entry, path))
		}
	}
}

func (l *loader) allocator(n *node, path string, returnsPointer bool) *allocator {
	where := path + ": allocates"
	n.keys(where, "sizeArgument", "countArgument", "alignment", "nullable", "releasedBy", "region",
		"capacity")
	a := new(allocator)
	if capacity := n.get("capacity"); capacity != nil {
		if !capacity.within(1, 1_000_000) {
			fail(path, ": allocates.capacity must be an integer from 1 to 1000000")
		}
		a.capacity = int(capacity.number)
	}
	if n.has("region") {
		a.region = n.word("region", where)
		l.regionReferences = append(l.regionReferences, reference{a.region, path})
	}
	if returnsPointer {
		fail(path, ": allocates cannot be combined with returnPointer")
	}
	if !n.has("sizeArgument") {
		fail(path, ": allocates requires 'sizeArgument'")
	}
	a.sizeArgument = n.get("sizeArgument").argument(path + ": allocates.sizeArgument")
	if count := n.get("countArgument"); count != nil {
		a.countArgument = count.argument(path + ": allocates.countArgument")
		if a.countArgument == a.sizeArgument {
			fail(path, ": allocates.countArgument must name a separate argument")
		}
	}
	if !n.has("alignment") {
		fail(path, ": allocates requires 'alignment'")
	}
	a.alignment = n.get("alignment").alignment(where)
	a.nullable = n.flag("nullable", path+": allocates.nullable must be boolean")
	if !n.has("releasedBy") {
		fail(path, ": allocates requires 'releasedBy'")
	}
	a.releasedBy = n.words("releasedBy", where)
	if len(a.releasedBy) == 0 {
		fail(path, ": allocates.releasedBy must be nonempty")
	}
	return a
}

func access(n *node, path string) memoryAccess {
	n.keys(path, "argument", "mode", "minBytes", "alignment")
	a := memoryAccess{argument: n.get("argument").argument(path), mode: n.word("mode", path)}
	if !slices.Contains([]string{"read", "write", "release", "relocate"}, a.mode) {
		fail(path, ": unknown memory access mode '", a.mode, "'")
	}
	if bytes := n.get("minBytes"); bytes != nil {
		if !bytes.within(1, 1000000000) {
			fail(path, ": minBytes must be an integer from 1 to 1000000000")
		}
		if a.releases() {
			fail(path, ": minBytes requires read or write access")
		}
		a.minBytes = bytes.number
	}
	if n.has("alignment") {
		if a.releases() {
			fail(path, ": alignment requires read or write access")
		}
		a.alignment = n.get("alignment").alignment(path)
	}
	return a
}

func (l *loader) markEffect(n *node, path string) markEffect {
	n.keys(path+": function mark", "argument", "lengthArgument", "set", "clear")
	e := markEffect{argument: n.get("argument").argument(path)}
	if length := n.get("lengthArgument"); length != nil {
		e.lengthArgument = length.argument(path)
		if e.lengthArgument == e.argument {
			fail(path, ": lengthArgument must name a separate argument")
		}
	}
	e.set = n.words("set", path)
	e.clear = n.words("clear", path)
	if len(e.set) == 0 && len(e.clear) == 0 {
		fail(path, ": a function mark must set or clear at least one mark")
	}
	for _, name := range e.set {
		if slices.Contains(e.clear, name) {
			fail(path, ": a function cannot set and clear mark '", name, "'")
		}
	}
	for _, name := range extend(e.set, e.clear...) {
		l.markReferences = append(l.markReferences, reference{name, path})
	}
	return e
}

func (l *loader) markDefinitions(doc *node, path string) {
	if !doc.has("marks") {
		return
	}
	modes := func(n *node, name string) []string {
		result := n.words(name, path)
		for _, mode := range result {
			if mode != "read" && mode != "write" {
				fail(path, ": mark ", name, " accepts read and write only")
			}
		}
		return result
	}
	for _, n := range doc.list("marks", path+": marks must be a nonempty array") {
		n.keys(path+": mark", "id", "clearedBy", "forbids")
		id := n.word("id", path)
		m := mark{origin: path, clearedBy: modes(n, "clearedBy"), forbids: modes(n, "forbids")}
		if len(m.clearedBy) == 0 && len(m.forbids) == 0 {
			fail(path, ": mark '", id, "' must be cleared by or forbid a CPU access")
		}
		if old, ok := l.marks[id]; !ok {
			l.marks[id] = m
		} else if !slices.Equal(old.clearedBy, m.clearedBy) || !slices.Equal(old.forbids, m.forbids) {
			fail(path, ": conflicting definition of mark '", id, "' (also in ", old.origin, ")")
		}
	}
}

func (l *loader) regionDefinitions(doc *node, path string) {
	if !doc.has("regions") {
		return
	}
	for _, n := range doc.list("regions", path+": regions must be a nonempty array") {
		n.keys(path+": region", "id", "properties")
		if !n.has("properties") {
			fail(path, ": region requires 'properties' (may be empty)")
		}
		id := n.word("id", path)
		r := region{origin: path, properties: n.words("properties", path)}
		slices.Sort(r.properties)
		if old, ok := l.regions[id]; !ok {
			l.regions[id] = r
		} else if !slices.Equal(old.properties, r.properties) {
			fail(path, ": conflicting definition of region '", id, "' (also in ", old.origin, ")")
		}
	}
}

// bindings reads what a document requires of the files, the compilation and the target.
func (l *loader) bindings(doc *node, path string) {
	if doc.has("artifacts") {
		seen := make(set)
		for _, n := range doc.list("artifacts", path+": artifacts must be a nonempty array") {
			l.artifact(doc, n, path, seen)
		}
	}
	if n := doc.get("compilation"); n != nil {
		n.keys(path+": compilation", "clangArgs", "directory", "clangVersion")
		if !n.has("clangArgs") {
			fail(path, ": compilation requires clangArgs")
		}
		arguments := n.words("clangArgs", path)
		for _, a := range arguments {
			if strings.HasPrefix(a, "@") {
				fail(path, ": compilation response files are not supported")
			}
		}
		b := compilationBinding{directory: beside(path, n.word("directory", path)),
			clangVersion: n.word("clangVersion", path), source: path}
		b.arguments = append(arguments, "-working-directory="+b.directory)
		for _, other := range l.compilationBindings {
			if !slices.Equal(other.arguments, b.arguments) || other.clangVersion != b.clangVersion {
				fail(path, ": conflicting compilation requirements with ", other.source)
			}
		}
		b.pkg, b.version = doc.word("id", path), doc.word("version", path)
		l.compilationBindings = append(l.compilationBindings, b)
	}
	if n := doc.get("target"); n != nil {
		n.keys(path+": target", "triple", "pointerWidth")
		b := targetBinding{triple: n.word("triple", path), source: path}
		if !n.get("pointerWidth").within(1, 65536) {
			fail(path, ": target pointerWidth must be an integer from 1 to 65536 bits")
		}
		b.pointerWidth = int(n.get("pointerWidth").number)
		for _, other := range l.targetBindings {
			if other.triple != b.triple || other.pointerWidth != b.pointerWidth {
				fail(path, ": conflicting target requirements with ", other.source)
			}
		}
		b.pkg, b.version = doc.word("id", path), doc.word("version", path)
		l.targetBindings = append(l.targetBindings, b)
	}
}

func (l *loader) artifact(doc, n *node, path string, seen set) {
	n.keys(path+": artifact", "path", "sha1", "role")
	a := artifact{path: beside(path, n.word("path", path)), source: path,
		sha1: strings.ToUpper(n.word("sha1", path)), role: n.word("role", path)}
	if len(a.sha1) != 40 {
		fail(path, ": artifact sha1 must contain 40 hexadecimal digits")
	}
	if strings.Trim(a.sha1, "0123456789ABCDEF") != "" {
		fail(path, ": invalid artifact sha1")
	}
	if a.role != "parsed-input" && a.role != "external-artifact" {
		fail(path, ": unknown artifact role")
	}
	if seen[a.path] {
		fail(path, ": duplicate artifact path")
	}
	seen.add(a.path)
	for _, other := range l.artifacts {
		if other.path == a.path && other.sha1 != a.sha1 {
			fail(path, ": conflicting artifact digest for ", a.path)
		}
	}
	if info, err := os.Stat(a.path); err != nil || info.IsDir() {
		fail(path, ": artifact file is missing: ", a.path)
	}
	if digest(readFile(a.path)) != a.sha1 {
		fail(path, ": artifact content mismatch: ", a.path)
	}
	l.inputs = append(l.inputs, input{a.path, a.sha1})
	a.pkg, a.version = doc.word("id", path), doc.word("version", path)
	l.artifacts = append(l.artifacts, a)
}
