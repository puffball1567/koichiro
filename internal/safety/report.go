package safety

import (
	"slices"
	"strings"
)

const effectCapability = "source-effects.c.v1"

func (c *checker) report(v verdict, obligations, findings, depthEvidence []object,
	depthAssumptions []string) object {
	var inputs []object
	for _, path := range sorted(c.digests) {
		inputs = append(inputs, obj("path", path, "sha1", c.digests[path]))
	}
	contexts := object{}
	for _, id := range sorted(c.contexts) {
		contexts = append(contexts, member{id, c.contexts[id]})
	}
	boundaries := object{}
	for _, symbol := range sorted(c.boundaries) {
		boundaries = append(boundaries, member{symbol, boundariesReport(c.boundaries[symbol])})
	}
	return obj("schemaVersion", 1, "kind", "safety-result", "project", c.id,
		"tool", "koichiro", "toolVersion", Version,
		"capability", effectCapability, "capabilities", c.capabilities(),
		"clangVersion", textOrNil(c.clang),
		"workingDirectory", c.directory, "phase", "source",
		"status", v.status, "accepted", v.accepted,
		"obligations", obligations, "findings", findings, "inputs", inputs,
		"compilation", c.compilation, "executionContexts", contexts,
		"contracts", c.contractsReport(), "protocolSpecifications", c.protocolsReport(),
		"functionBoundaries", boundaries, "contractArtifacts", c.artifactsReport(),
		"contractCompilation", c.compilationReport(), "contractTargets", c.targetsReport(),
		"depthContractAssumptions", depthAssumptions, "depthContractEvidence", depthEvidence,
		"toolSha1", toolDigest(), "markDefinitions", c.marksReport(),
		"regionDefinitions", c.regionsReport(), "mmio", c.registersReport(),
		"placement", obj("automatic", orNil(c.automaticRegion != "",
			obj("region", c.automaticRegion, "source", c.automaticRegionOrigin))))
}

func (c *checker) contractsReport() []object {
	var result []object
	for _, symbol := range sorted(c.contracts) {
		k := c.contracts[symbol]
		var returns, allocates any
		if r := k.returns; r != nil {
			returns = obj("argument", r.argument, "byteOffset", r.offset, "nullable", r.nullable)
		}
		if a := k.allocates; a != nil {
			allocates = obj("sizeArgument", a.sizeArgument, "region", textOrNil(a.region),
				"capacity", orNil(a.capacity > 0, a.capacity),
				"countArgument", orNil(a.countArgument > 0, a.countArgument),
				"alignment", a.alignment, "nullable", a.nullable, "releasedBy", a.releasedBy)
		}
		var accesses []object
		for _, a := range k.accesses {
			accesses = append(accesses, obj("argument", a.argument, "minBytes", a.minBytes,
				"alignment", a.alignment, "mode", a.mode))
		}
		result = append(result, obj("symbol", symbol, "effects", k.effects, "assumption", k.assumption,
			"package", k.pkg, "versionDeclared", k.version, "source", k.origin,
			"preservesProtocols", k.preservesProtocols, "accessesDeclared", k.accessesDeclared,
			"returnPointer", returns, "allocates", allocates, "accesses", accesses,
			"contextsDeclared", k.contextsDeclared, "contexts", k.contexts,
			"implementationAvailable", c.functions[symbol] != nil,
			"maxCallDepth", orNil(k.maxCallDepth > 0, k.maxCallDepth), "barrier", k.barrier))
	}
	return result
}

func (c *checker) protocolsReport() []object {
	var result []object
	for _, id := range sorted(c.protocols) {
		p := c.protocols[id]
		guards := object{}
		for _, state := range sorted(p.forbidWhile) {
			guards = append(guards, member{state, p.forbidWhile[state]})
		}
		result = append(result, obj("id", id, "package", p.pkg, "versionDeclared", p.version,
			"source", p.origin, "initial", p.initial, "terminal", p.terminal, "forbidWhile", guards))
	}
	return result
}

func (c *checker) artifactsReport() []object {
	var result []object
	for _, a := range c.artifacts {
		result = append(result, obj("path", a.path, "role", a.role, "package", a.pkg,
			"versionDeclared", a.version, "source", a.source, "requiredSha1", a.sha1,
			"observedSha1", c.digests[a.path], "parsed", c.parsed[a.path]))
	}
	return result
}

func (c *checker) compilationReport() []object {
	var result []object
	for _, b := range c.compilationBindings {
		result = append(result, obj("package", b.pkg, "versionDeclared", b.version, "source", b.source,
			"requiredArguments", b.arguments, "requiredClangVersion", b.clangVersion,
			"requiredDirectory", b.directory, "checkedSources", c.sources))
	}
	return result
}

func (c *checker) targetsReport() []object {
	var result []object
	for _, b := range c.targetBindings {
		result = append(result, obj("package", b.pkg, "versionDeclared", b.version, "source", b.source,
			"requiredTriple", b.triple, "requiredPointerWidth", b.pointerWidth, "unit", "bits",
			"checkedSources", c.sources))
	}
	return result
}

func (c *checker) marksReport() []object {
	var result []object
	for _, id := range sorted(c.marks) {
		m := c.marks[id]
		result = append(result, obj("id", id, "source", m.origin, "clearedBy", m.clearedBy,
			"forbids", m.forbids))
	}
	return result
}

func (c *checker) regionsReport() []object {
	var result []object
	for _, id := range sorted(c.regions) {
		r := c.regions[id]
		result = append(result, obj("id", id, "source", r.origin, "properties", r.properties))
	}
	return result
}

func (c *checker) registersReport() object {
	var registers, blocks []object
	for _, r := range c.registers {
		registers = append(registers, obj("id", r.id, "address", r.address, "width", r.width,
			"access", r.access, "reservedMask", r.reservedMask,
			"reservedWrite", textOrNil(r.reservedWrite), "reservedReadsAs", orNil(r.reservedReadsZero, "zero"),
			"writeOneToClear", r.writeOneToClear, "readToClear", r.readToClear,
			"requiresBarrier", textOrNil(r.requiresBarrier), "assumption", r.assumption, "source", r.origin))
	}
	for _, b := range c.blocks {
		blocks = append(blocks, obj("id", b.id, "base", b.base, "size", b.size, "source", b.origin))
	}
	return obj("registers", registers, "blocks", blocks)
}

// capabilities names the kinds of checks that this project needs.
func (c *checker) capabilities() []string {
	result := []string{effectCapability, "source-recursion.c.v1", "source-call-depth.c.v1"}
	add := func(when bool, names string) {
		if when {
			for _, name := range strings.Fields(names) {
				result = addNew(result, name)
			}
		}
	}
	external := func(lists map[string][]string) bool {
		for _, effects := range lists {
			for _, effect := range effects {
				if slices.Contains(externalEffects, effect) {
					return true
				}
			}
		}
		return false
	}
	add(external(c.profiles) || external(c.contexts), "source-external-effects.c.v1")
	add(len(c.targetBindings) > 0, "source-contract-target.v1")
	add(len(c.compilationBindings) > 0, "source-contract-compilation.v1")
	add(len(c.artifacts) > 0, "source-contract-artifacts.v1")
	add(len(c.boundaries) > 0, "source-function-boundaries.c.v1")
	add(len(c.marks) > 0, "source-buffer-marks.c.v1")
	add(len(c.regions) > 0, "source-memory-regions.c.v1")
	add(len(c.registers) > 0, "source-mmio-registers.c.v1")
	allocates, limits := false, len(c.heapBudgets) > 0
	for _, k := range c.contracts {
		allocates = allocates || k.allocates != nil
		limits = limits || k.allocates != nil && k.allocates.capacity > 0
	}
	add(limits, "source-allocation-limits.c.v1")
	add(len(c.stackBudgets) > 0, "source-stack-usage.c.v1")
	add(len(c.timeBudgets) > 0, "external-execution-time.v1")
	for _, symbol := range sorted(c.boundaries) {
		add(len(c.boundaries[symbol]) > 1, "source-boundary-composition.c.v1")
		for _, b := range c.boundaries[symbol] {
			add(len(b.outcomes) > 0, "source-boundary-results.c.v1")
		}
	}
	add(len(c.memoryProfiles) > 0, `source-memory-access.c.v1 source-pointer-formation.c.v1
		source-pointer-difference-gate.c.v1 source-pointer-comparison-gate.c.v1
		source-pointer-value-lifetime.c.v1 source-pointer-return-lifetime.c.v1
		source-null-pointer-tracking.c.v1 source-short-circuit-access.c.v1
		source-conditional-access.c.v1 source-conditional-calls.c.v1
		source-short-circuit-calls.c.v1`)
	add(c.requiresMemory() || len(c.protocolProfiles) > 0 || len(c.memoryProfiles) > 0,
		`source-identity-pointer-cast.c.v1 source-pointer-updates.c.v1
		source-visible-pointer-results.c.v1 source-conditional-pointer.c.v1
		source-conditional-pointer-calls.c.v1 source-pointer-result-conditions.c.v1
		source-pointer-result-read.c.v1 source-pointer-result-subscript.c.v1
		source-pointer-result-write.c.v1 source-pointer-result-arithmetic.c.v1
		source-pointer-result-address.c.v1 source-pointer-result-null-comparison.c.v1
		source-commuted-pointer.c.v1 source-return-pointer-contract.c.v1
		source-return-pointer-offset.c.v1 source-nullable-pointer-contract.c.v1
		source-fixed-type-query.c.v1 source-pointer-bindings.c.v1 source-do-while.c.v1
		source-for-loops.c.v1 source-unsigned-updates.c.v1 source-signed-for-counters.c.v1
		source-unsigned-compound.c.v1 source-integer-parameter-storage.c.v1`)
	add(allocates, "source-allocation-contract.c.v1")
	add(c.requiresAlignment(), "source-access-alignment.c.v1")
	add(c.requiresCapacity(), "source-access-capacity.c.v1")
	add(len(c.profileContexts) > 0, "source-contexts.c.v1")
	add(len(c.protocolProfiles) > 0, `source-protocols.c.v1 source-storage-permissions.c.v1
		source-scalar-arguments.c.v1 source-protocol-blocks.c.v1`)
	for _, id := range sorted(c.protocols) {
		add(len(c.protocols[id].forbidWhile) > 0, "source-state-effects.c.v1")
		for _, o := range c.protocols[id].operations {
			add(o.byResult(), "source-protocol-results.c.v1")
			for _, t := range o.transitions {
				add(t.alignment > 0, "source-borrow-alignment.c.v1")
				add(t.minBytes > 0, "source-borrow-capacity.c.v1")
				add(t.borrowArgument > 0, "source-async-borrows.c.v1")
			}
		}
	}
	return result
}
