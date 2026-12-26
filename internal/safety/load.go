package safety

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// loader reads the files of a project.
type loader struct {
	*config
	active, loaded set
	identities     map[string]string // the file that has an id

	contractPaths, protocolPaths, stackPaths, timingPaths []string

	argumentOwner string

	// Names that have to be declared somewhere, with the file that uses each.
	markReferences, regionReferences, propertyReferences []reference
}

type reference struct{ name, where string }

func loadConfig(name string) *config {
	l := &loader{
		config: &config{
			profiles:          make(map[string][]string),
			contexts:          make(map[string][]string),
			profileContexts:   make(map[string]string),
			depthLimits:       make(map[string]int),
			heapBudgets:       make(map[string]int64),
			stackBudgets:      make(map[string]int64),
			timeBudgets:       make(map[string]duration),
			memoryProfiles:    make(set),
			protocolProfiles:  make(map[string][]string),
			contracts:         make(map[string]*contract),
			protocols:         make(map[string]*protocol),
			boundaries:        make(map[string][]boundary),
			marks:             make(map[string]mark),
			regions:           make(map[string]region),
			stackFrames:       make(map[stackKey]stackFrame),
			staleStackSources: make(map[string]string),
			timingBounds:      make(map[timingKey][]timingBound),
		},
		active:     make(set),
		loaded:     make(set),
		identities: make(map[string]string),
	}
	l.project(resolved(workingDirectory(), name))
	if l.argumentOwner == "" {
		full := name // an absolute path is kept as it was given
		if !filepath.IsAbs(name) {
			full = filepath.Join(workingDirectory(), name)
		}
		l.arguments = []string{"-working-directory=" + directoryOf(full)}
	}
	for _, path := range l.contractPaths {
		l.contractDocument(path)
	}
	for _, path := range l.timingPaths {
		l.timingDocument(path)
	}
	for _, path := range l.stackPaths {
		l.stackDocument(path)
	}
	operations := make(set)
	for _, path := range l.protocolPaths {
		l.protocolDocument(path, operations)
	}
	l.checkNames(name, operations)
	return l.config
}

// resolved returns name as seen from the directory dir.
func resolved(dir, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, name)
}

// directoryOf gives the directory of an absolute path as it is written there.
func directoryOf(path string) string {
	end := len(path) - 1
	for end > 0 && !os.IsPathSeparator(path[end]) {
		end--
	}
	if end <= len(filepath.VolumeName(path)) { // the separator is all there is of a root
		end++
	}
	return path[:end]
}

func beside(file, name string) string { return resolved(filepath.Dir(file), name) }

func (l *loader) read(path, kind string) *node {
	source := readFile(path)
	doc := parseConfiguration(string(source), path)
	if !doc.is(objectNode) {
		fail(path, ": expected object")
	}
	if !doc.get("schemaVersion").within(1, 1) {
		fail(path, ": unsupported schemaVersion")
	}
	if doc.word("kind", path) != kind {
		fail(path, ": expected kind '", kind, "'")
	}
	id := doc.word("id", path)
	if other, ok := l.identities[id]; ok && other != path {
		fail(path, ": duplicate specification id '", id, "'")
	}
	l.identities[id] = path
	l.inputs = append(l.inputs, input{path, digest(source)})
	return doc
}

func (l *loader) paths(doc *node, name, path string, into *[]string) {
	for _, file := range doc.words(name, path) {
		*into = addNew(*into, beside(path, file))
	}
}

func (l *loader) project(path string) {
	if l.active[path] {
		fail(path, ": cyclic extends")
	}
	if l.loaded[path] {
		return
	}
	if len(l.active) >= 64 || len(l.loaded) >= 256 {
		fail(path, ": specification graph too large")
	}
	l.active.add(path)
	doc := l.read(path, "project")
	doc.keys(path, "schemaVersion", "kind", "id", "extends", "sources", "clangArgs", "contracts",
		"protocols", "contexts", "profiles", "checks", "acceptedAssumptions", "placement",
		"stackUsage", "timing", "interrupts")
	if doc.has("interrupts") {
		l.interrupts(doc.get("interrupts"), path)
	}
	l.paths(doc, "timing", path, &l.timingPaths)
	l.paths(doc, "stackUsage", path, &l.stackPaths)
	if placement := doc.get("placement"); placement != nil {
		where := path + ": placement"
		placement.keys(where, "automatic")
		name := placement.word("automatic", where)
		if l.automaticRegion != "" && l.automaticRegion != name {
			fail(path, ": placement.automatic conflicts with ", l.automaticRegionOrigin)
		}
		l.automaticRegion, l.automaticRegionOrigin = name, path
		l.regionReferences = append(l.regionReferences, reference{name, path})
	}
	for _, parent := range doc.words("extends", path) {
		l.project(beside(path, parent))
	}
	l.id = doc.word("id", path)
	l.paths(doc, "sources", path, &l.sources)
	if doc.has("clangArgs") {
		arguments := doc.words("clangArgs", path)
		for _, a := range arguments {
			if strings.HasPrefix(a, "@") {
				fail(path, ": compiler response files are not supported")
			}
		}
		arguments = append(arguments, "-working-directory="+filepath.Dir(path))
		if l.argumentOwner != "" && !slices.Equal(arguments, l.arguments) {
			fail(path, ": clangArgs conflict with ", l.argumentOwner)
		}
		l.arguments, l.argumentOwner = arguments, path
	}
	l.paths(doc, "contracts", path, &l.contractPaths)
	l.paths(doc, "protocols", path, &l.protocolPaths)
	for _, assumption := range doc.words("acceptedAssumptions", path) {
		l.acceptedNames = addNew(l.acceptedNames, assumption)
	}
	if contexts := doc.get("contexts"); contexts != nil {
		if !contexts.is(objectNode) {
			fail(path, ": contexts must be an object")
		}
		for i, id := range contexts.names {
			if blank(id) || strings.Contains(id, "\x00") {
				fail(path, ": invalid context id")
			}
			contexts.items[i].keys(path+": context "+id, "forbid")
			for _, effect := range contexts.items[i].effects("forbid", path) {
				l.contexts[id] = addNew(l.contexts[id], effect)
			}
			if l.contexts[id] == nil {
				l.contexts[id] = []string{}
			}
		}
	}
	if profiles := doc.get("profiles"); profiles != nil {
		if !profiles.is(objectNode) {
			fail(path, ": profiles must be an object")
		}
		for i, id := range profiles.names {
			if blank(id) {
				fail(path, ": empty profile id")
			}
			l.profile(id, profiles.items[i], path)
		}
	}
	if checks := doc.get("checks"); checks != nil {
		if !checks.is(arrayNode) {
			fail(path, ": checks must be an array")
		}
		for _, n := range checks.items {
			n.keys(path+": check", "file", "function", "symbol", "profile")
			c := check{file: beside(path, n.word("file", path)), function: n.word("function", path),
				profile: n.word("profile", path)}
			if n.has("symbol") {
				c.symbol = n.word("symbol", path)
			}
			if !slices.Contains(l.checks, c) {
				l.checks = append(l.checks, c)
			}
		}
	}
	delete(l.active, path)
	l.loaded.add(path)
}

func (l *loader) interrupts(n *node, path string) {
	if l.interruptNesting != "" {
		fail(path, ": interrupts are already declared in ", l.interruptOrigin)
	}
	where := path + ": interrupts"
	n.keys(where, "nesting", "entryBytes", "handlers")
	l.interruptNesting = n.word("nesting", where)
	if l.interruptNesting != "by-priority" && l.interruptNesting != "none" {
		fail(path, ": interrupts.nesting must be by-priority or none")
	}
	if !n.get("entryBytes").within(0, 4096) {
		fail(path, ": interrupts.entryBytes must be an integer from 0 to 4096")
	}
	l.interruptEntryBytes = n.get("entryBytes").number
	l.interruptOrigin = path
	for _, h := range n.list("handlers", path+": interrupts.handlers must be a nonempty array") {
		where := path + ": interrupt handler"
		h.keys(where, "symbol", "priority")
		symbol := h.word("symbol", where)
		if !h.get("priority").within(0, 1024) {
			fail(path, ": interrupt priority must be an integer from 0 to 1024 (larger preempts smaller)")
		}
		for _, other := range l.interruptHandlers {
			if other.symbol == symbol {
				fail(path, ": interrupt handler '", symbol, "' is declared twice")
			}
		}
		l.interruptHandlers = append(l.interruptHandlers,
			interruptHandler{symbol, int(h.get("priority").number)})
	}
}

// lower sets the limit of a profile, or keeps the one it has if that is lower.
func lower[T int | int64](limits map[string]T, id string, limit T) {
	if old, ok := limits[id]; ok {
		limit = min(limit, old)
	}
	limits[id] = limit
}

func (l *loader) profile(id string, n *node, path string) {
	n.keys(path+": profile "+id, "forbid", "protocols", "context", "maxCallDepth", "memoryAccess",
		"maxLiveHeapBytes", "maxStackBytes", "maxExecutionTime")
	if limit := n.get("maxExecutionTime"); limit != nil {
		where := path + ": maxExecutionTime"
		limit.keys(where, "value", "unit")
		if !limit.get("value").within(1, 1<<63-1) {
			fail(path, ": maxExecutionTime.value must be a positive integer")
		}
		budget := duration{limit.get("value").number, limit.word("unit", where)}
		if budget.unit != "cycles" && budget.unit != "ns" {
			fail(path, ": maxExecutionTime.unit must be cycles or ns")
		}
		if old, ok := l.timeBudgets[id]; ok {
			if old.unit != budget.unit {
				fail(path, ": maxExecutionTime of profile '", id, "' is given in different units")
			}
			budget.value = min(budget.value, old.value)
		}
		l.timeBudgets[id] = budget
	}
	if limit := n.get("maxStackBytes"); limit != nil {
		if !limit.within(1, 1_000_000_000) {
			fail(path, ": maxStackBytes must be an integer from 1 to 1000000000")
		}
		lower(l.stackBudgets, id, limit.number)
	}
	var effects []string
	if n.has("forbid") {
		effects = n.effects("forbid", path)
	}
	protocols := n.words("protocols", path)
	if access := n.get("memoryAccess"); access != nil {
		if !access.is(boolNode) || !access.truth {
			fail(path, ": memoryAccess must be true; requirements cannot be disabled")
		}
		l.memoryProfiles.add(id)
	}
	if n.has("context") {
		context := n.word("context", path)
		if old, ok := l.profileContexts[id]; ok && old != context {
			fail(path, ": conflicting execution context for profile '", id, "'")
		}
		l.profileContexts[id] = context
	}
	if limit := n.get("maxCallDepth"); limit != nil {
		lower(l.depthLimits, id, limit.callDepth(path))
	}
	if limit := n.get("maxLiveHeapBytes"); limit != nil {
		if !limit.within(0, 1_000_000_000_000) {
			fail(path, ": maxLiveHeapBytes must be an integer from 0 to 1000000000000")
		}
		lower(l.heapBudgets, id, limit.number)
	}
	if len(effects) == 0 && len(protocols) == 0 && !n.has("context") && !n.has("maxCallDepth") &&
		!l.memoryProfiles[id] && !n.has("maxLiveHeapBytes") && !n.has("maxStackBytes") &&
		!n.has("maxExecutionTime") {
		fail(path, ": profile must require effects, protocols or a context")
	}
	if l.profiles[id] == nil {
		l.profiles[id] = []string{}
	}
	for _, protocol := range protocols {
		l.protocolProfiles[id] = addNew(l.protocolProfiles[id], protocol)
	}
	for _, effect := range effects {
		l.profiles[id] = addNew(l.profiles[id], effect)
	}
}

// checkNames refuses a project that uses a name nothing declares.
func (l *loader) checkNames(path string, operations set) {
	for _, symbol := range sorted(l.boundaries) {
		if operations[symbol] {
			fail(path, ": function boundary conflicts with external protocol operation")
		}
	}
	for _, profile := range sorted(l.profileContexts) {
		context := l.profileContexts[profile]
		if _, ok := l.contexts[context]; !ok {
			fail(path, ": unknown profile context '", context, "'")
		}
	}
	for _, profile := range sorted(l.protocolProfiles) {
		for _, name := range l.protocolProfiles[profile] {
			if l.protocols[name] == nil {
				fail(path, ": unknown protocol '", name, "'")
			}
		}
	}
	if len(l.sources) == 0 {
		fail(path, ": sources must be nonempty")
	}
	for _, c := range l.checks {
		if l.profiles[c.profile] == nil {
			fail(path, ": unknown profile '", c.profile, "'")
		}
	}
	assumptions := make(set)
	for _, c := range l.contracts {
		assumptions.add(c.assumption)
	}
	for _, r := range l.registers {
		assumptions.add(r.assumption)
	}
	for _, f := range l.stackFrames {
		assumptions.add(f.assumption)
	}
	for _, bounds := range l.timingBounds {
		for _, b := range bounds {
			assumptions.add(b.assumption)
		}
	}
	for _, name := range l.acceptedNames {
		if !assumptions[name] {
			fail(path, ": unknown accepted assumption '", name, "'")
		}
	}
	for _, r := range l.markReferences {
		if _, ok := l.marks[r.name]; !ok {
			fail(r.where, ": unknown mark '", r.name, "'")
		}
	}
	for _, r := range l.registers {
		if r.requiresBarrier != "" && !slices.Contains(l.barrierKinds, r.requiresBarrier) {
			fail(r.origin, ": register '", r.id, "' requires barrier '", r.requiresBarrier,
				"', which no function contract establishes")
		}
	}
	for _, r := range l.regionReferences {
		if _, ok := l.regions[r.name]; !ok {
			fail(r.where, ": unknown region '", r.name, "'")
		}
	}
	properties := make(set)
	for _, r := range l.regions {
		properties.add(r.properties...)
	}
	for _, r := range l.propertyReferences {
		if !properties[r.name] {
			fail(r.where, ": no declared region has property '", r.name, "'")
		}
	}
	for _, symbol := range sorted(l.contracts) {
		c := l.contracts[symbol]
		if c.allocates == nil {
			continue
		}
		for _, name := range c.allocates.releasedBy {
			releases := name == free || name == realloc
			if other := l.contracts[name]; other != nil {
				for _, a := range other.accesses {
					releases = releases || a.releases()
				}
			}
			if !releases {
				fail(c.origin, ": releasedBy '", name,
					"' is neither free/realloc nor a contract that releases or relocates")
			}
		}
	}
}

// releases says whether the storage is gone after the access.
func (a memoryAccess) releases() bool { return a.mode == "release" || a.mode == "relocate" }
