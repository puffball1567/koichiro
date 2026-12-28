package cfront

import (
	"slices"
	"strconv"
	"strings"

	annotations "github.com/puffball1567/koichiro/internal/strip"
)

// Reading annotations: the text of a comment to what it declares (declared.go).
// Nothing here knows the language the comment stands in.
// annotation plugins

// Parse `@mem <scoped::name> { size: , free: , owner: }` from a comment.
func parseMemComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@mem")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	// `find('}', -1)` would be out of range
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+4 : braceOpen])
	if len(head) < 1 {
		return
	}
	res := resource{name: head[0], declLine: line}
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		kv := strings.Split(f, ":")
		if len(kv) != 2 {
			continue
		}
		switch strip(kv[0]) {
		case "size":
			res.sizeId = strip(kv[1])
		case "free":
			res.freeId = strip(kv[1])
			res.freeIds = []string{res.freeId}
		case "owner":
			res.ownerId = strip(kv[1])
		case "link":
			res.linkId = strip(kv[1])
		default:
		}
	}
	put(&ctx.prog.resources, res.name, cloneResource(res))
	ctx.memByLine = append(ctx.memByLine, tF0F1{line, res.name})
	if len(res.ownerId) > 0 {
		put(&ctx.ownerRes, res.ownerId, res.name)
	}
}

// `@list <Type> { link: <field> }` — a record type whose instances form an intrusive
// collection chained through `<field>`. One declaration covers every allocation of that
// type, whatever made it.
func parseListComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@list")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+5 : braceOpen])
	if len(head) < 1 {
		return
	}
	var ty string
	if head[0] == "struct" && len(head) > 1 {
		ty = head[1]
	} else {
		ty = head[0]
	}
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		kv := strings.Split(f, ":")
		if len(kv) == 2 && strip(kv[0]) == "link" {
			put(&ctx.listTypes, ty, strip(kv[1]))
		}
	}
}

// `@contract` block key -> the contract keyword it means. The same vocabulary as the inline
// annotations, so both forms resolve through one code path and mean exactly the same thing.
var contractKeys = map[string]string{"adopts": "@adopts", "borrows": "@borrows", "frees": "@frees", "invalidates": "@invalidates", "longjmps": "@longjmps", "moves": "@moves", "must_use": "@must_use", "nothrow": "@nothrow", "owns": "@owns", "owns_out": "@owns", "preserves": "@preserves", "returns_into": "@returns_into"}

// the callee takes over the release; the object stays valid
// no value: the RETURN is a fresh owned object
// with a value: the callee allocates INTO that parameter

// `@contracts_for <library> { version: <v>, requires: NAME=VALUE … }` — who these contracts
// are for, and what build they were written against. Shipping contracts for a library is
// only useful if the receiver can tell which version and which build conditions they
// describe; `requires` is then checked against the compile line, and `version` is reported
// as declared (koichiro cannot read a library's version out of source).
func parseContractsForComment(ctx *declared, text string, file string, line int) {
	at := strings.Index(text, "@contracts_for")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	var t1_ int
	if braceOpen > 0 {
		t1_ = braceOpen
	} else {
		t1_ = len(text)
	}
	head := splitWhitespace(text[at+14 : t1_])
	if len(head) < 1 {
		return
	}
	pkg := contractPackage{name: head[0], file: file, line: line}
	if braceOpen > 0 {
		braceClose := findFrom(text, "}", braceOpen)
		if braceClose > 0 {
			for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
				kv := strings.SplitN(f, ":", 2)
				if len(kv) != 2 {
					continue
				}
				switch strip(kv[0]) {
				case "version":
					pkg.version = strip(kv[1])
				case "requires":
					for _, r := range splitWhitespace(kv[1]) {
						eq := strings.IndexByte(r, '=')
						if eq > 0 {
							pkg.requires = append(pkg.requires, tNameValue{r[:eq], r[eq+1:]})
						} else {
							// bare NAME: must be defined
							pkg.requires = append(pkg.requires, tNameValue{r, ""})
						}
					}
				default:
				}
			}
		}
	}
	ctx.prog.contractPackages = append(ctx.prog.contractPackages, cloneContractPackage(pkg))
}

// `@contract <Fn> { frees: p, borrows: q r, owns }` — the ownership contract of a function
// named BY NAME. The inline forms (`@frees(p)` above the declaration) cannot reach a project
// you may not edit: there is nowhere to put the comment. This form can live in a
// comment-only overlay header, like `@allocator` and `@list`.
//
// Keys may repeat and may list several parameters (`borrows: image exception`); a key with no
// value is the whole-function form (`owns` = the return is owned; `must_use`; `nothrow`).
// Parameter names are matched against the signature koichiro collects, and the accessor forms
// the inline annotations accept (`*p`, `p->f`, `arr[2]`) work here too.
func parseContractComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@contract")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+9 : braceOpen])
	if len(head) < 1 {
		return
	}
	fn := head[0]
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		kv := strings.SplitN(f, ":", 2)
		key := strip(kv[0])
		if len(key) == 0 {
			continue
		}
		if !has(contractKeys, key) {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: line, code: "UNKNOWN_CONTRACT_KEY", msg: "`@contract " + fn + "` names '" + key + "', which is not a contract koichiro " + "knows. Keys: frees, borrows, moves, adopts, owns, owns_out, must_use, nothrow, longjmps, " + "invalidates, preserves, returns_into."})
			continue
		}
		kw := contractKeys[key]
		if len(kv) == 1 || len(strip(kv[1])) == 0 {
			// whole-function form
			ctx.namedContracts = append(ctx.namedContracts, tFnKwParam{fn, kw, ""})
		} else if key == "longjmps" {
			// a jmp_buf expression, kept whole
			ctx.namedContracts = append(ctx.namedContracts, tFnKwParam{fn, kw, strip(kv[1])})
		} else {
			for _, p := range splitWhitespace(kv[1]) {
				ctx.namedContracts = append(ctx.namedContracts, tFnKwParam{fn, kw, p})
			}
		}
	}
}

// Parse `@allocator <scoped::name> { alloc: f g h, free: r, realloc: z }` — a project's OWN
// allocator family, declared once (in the header everyone includes) instead of a `@mem` at
// every call site. Nearly every C project wraps malloc; until its wrappers are declared,
// koichiro has no vocabulary for them and says nothing about that memory. Several names may be
// listed per field, whitespace-separated. `free:` also registers the deallocator, so the
// resource's declared release is checked (a different release fn is WRONG_DEALLOCATOR).
func parseAllocatorComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@allocator")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+10 : braceOpen])
	if len(head) < 1 {
		return
	}
	res := resource{name: head[0], declLine: line}
	var allocFns []string
	var reallocFns []string
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		sep := strings.IndexByte(f, ':')
		if sep < 0 {
			continue
		}
		key := strip(f[:sep])
		vals := splitWhitespace(f[sep+1:])
		switch key {
		case "alloc":
			allocFns = append(allocFns, vals...)
		case "realloc":
			reallocFns = append(reallocFns, vals...)
		case "free":
			if len(vals) > 0 && len(res.freeId) == 0 {
				res.freeId = vals[0]
			}
			// every declared release is accepted, not just the first
			res.freeIds = append(res.freeIds, vals...)
			for _, v := range vals {
				incl(&ctx.deallocators, v)
			}
		case "frees_fields":
			// a typed destroy wrapper releases the object's owned FIELDS too, so freeing the
			// container is not abandoning them. Listed names must also appear in `free:` /
			// `free_returns_null:` to be recognised as releases at all.
			for _, v := range vals {
				incl(&ctx.prog.deepFrees, v)
			}
		case "free_returns_null":
			// `p = release(p)` — the release hands back NULL (ImageMagick's whole memory API, and a
			// common house style). Declaring it lets koichiro see that p owns nothing afterwards
			// instead of treating the next release of p as a double free.
			if len(vals) > 0 && len(res.freeId) == 0 {
				res.freeId = vals[0]
			}
			// every declared release is accepted, not just the first
			res.freeIds = append(res.freeIds, vals...)
			for _, v := range vals {
				incl(&ctx.deallocators, v)
				incl(&ctx.freeReturnsNull, v)
				res.nullingFreeIds = append(res.nullingFreeIds, v)
			}
		default:
		}
	}
	if len(allocFns) == 0 && len(reallocFns) == 0 {
		return
	}
	res.allocIds = slices.Clone(allocFns)
	res.reallocIds = slices.Clone(reallocFns)
	put(&ctx.prog.resources, res.name, cloneResource(res))
	for _, f := range allocFns {
		put(&ctx.customAllocRes, f, res.name)
	}
	for _, f := range reallocFns {
		incl(&ctx.customRealloc, f)
		// `p = resize(NULL, n)` is a fresh allocation
		put(&ctx.customAllocRes, f, res.name)
	}
}

// Parse `@arena <name> { create: f, alloc: g, free: h }`. Registers a resource
// (the arena, owned and freed by `h`), records the create-fn (a factory for the
// arena) and the alloc-fn (whose result borrows from the arena passed as arg 1).
func parseArenaComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@arena")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	// `find('}', -1)` would be out of range
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+6 : braceOpen])
	if len(head) < 1 {
		return
	}
	res := resource{name: head[0], declLine: line}
	createFn := ""
	allocFn := ""
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		kv := strings.Split(f, ":")
		if len(kv) != 2 {
			continue
		}
		switch strip(kv[0]) {
		case "create":
			createFn = strip(kv[1])
		case "alloc":
			allocFn = strip(kv[1])
		case "free":
			res.freeId = strip(kv[1])
			res.freeIds = []string{res.freeId}
		default:
		}
	}
	// what produces the ARENA itself
	if len(createFn) > 0 {
		res.allocIds = append(res.allocIds, createFn)
	}
	put(&ctx.prog.resources, res.name, cloneResource(res))
	if len(createFn) > 0 {
		put(&ctx.arenaCreate, createFn, res.name)
	}
	if len(allocFn) > 0 {
		incl(&ctx.arenaAlloc, allocFn)
	}
}

// Parse `@refcounted <Type> { count: field, retain: f, release: g, destroy: h }` — a type
// whose objects are shared by counting references. The declaration names the counter and the
// functions that change it; koichiro then checks those functions against it and every other
// function against them. `destroy:` is optional.
func parseRefcountedComment(ctx *declared, text string, line int) {
	at := strings.Index(text, "@refcounted")
	if at < 0 {
		return
	}
	braceOpen := findFrom(text, "{", at)
	if braceOpen < 0 {
		return
	}
	braceClose := findFrom(text, "}", braceOpen)
	if braceClose < 0 {
		return
	}
	head := splitWhitespace(text[at+11 : braceOpen])
	if len(head) < 1 {
		return
	}
	var t1_ string
	if head[0] == "struct" && len(head) > 1 {
		t1_ = head[1]
	} else {
		t1_ = head[0]
	}
	d := countedDecl{typeName: t1_, line: line}
	for _, f := range strings.Split(text[braceOpen+1:braceClose], ",") {
		kv := strings.Split(f, ":")
		if len(kv) != 2 {
			continue
		}
		v := strip(kv[1])
		switch strip(kv[0]) {
		case "count":
			d.count = v
		case "retain":
			d.retain = v
		case "release":
			d.release = v
		case "destroy":
			d.destroy = v
		default:
		}
	}
	put(&ctx.prog.counted, d.typeName, d)
}

var engineCoreDirectives = []string{"@koichiro", "@verify", "@spatial", "@threadsafe", "@initcheck", "@typecheck", "@variant", "@counted_by", "@invariant", "@maintains", "@mem", "@move", "@goto_noreturn", "@goto_finally", "@goto_backward", "@copy", "@unsafe", "@escapes", "@realloc", "@raii", "@valid_after_move", "@arena", "@allocator", "@lock_order", "@drains", "@list", "@contract", "@contracts_for", "@unique", "@refcheck", "@invalidates", "@preserves", "@returns_into", "@distinct", "@refcounted"}

// The directive keywords handled INLINE by the `case kw` in scanCommentTokens
// (the engine-core half of the vocabulary; the other half is plugin-registered,
// queried via registeredKeywords()). KEEP IN SYNC with the `case kw` below.
// `allKoichiroDirectives()` unions both halves; `koichiro strip` uses it so it removes
// exactly the comments koichiro recognises. Internal IR tags (@mask/@opaque/
// @backward) are NOT here — they never appear in source comments.

// The COMPLETE set of directive keywords koichiro recognises as the first token of
// a comment body: the plugin-registered ones (registeredKeywords) ∪ the inline
// engine-core ones (engineCoreDirectives). The single source of truth for
// `koichiro strip`, so stripping matches recognition exactly (no drift as
// annotations are added/removed). Idempotently ensures plugins are registered.
func allKoichiroDirectives() (result set[string]) {
	registerBuiltinAnnotations()
	for _, k := range registeredKeywords() {
		incl(&result, k)
	}
	for _, k := range engineCoreDirectives {
		incl(&result, k)
	}
	return result
}

// One comment, without its delimiters. An annotation is only recognised when its keyword is the
// FIRST token of the comment body (`// @move x`, `/* @mem ... */`). Prose that merely mentions
// "@copy" or "@move" is not a directive and must not fire. `after`: the offset just behind the
// comment, for the annotations that apply to the block that follows. Contracts of a function can stand
// one after the other (`// @owns @borrows(p)`).
func readAnnotations(ctx *declared, body string, file string, line int, after int) {
	for _, one := range annotations.Contracts(body) {
		readAnnotation(ctx, one, file, line, after)
	}
}

func readAnnotation(ctx *declared, body string, file string, line int, after int) {
	words := splitWhitespace(body)
	if len(words) == 0 {
		return
	}
	// `@frees(p)` -> `@frees`
	kw := strings.Split(words[0], "(")[0]
	// paren argument from the whole body (may contain spaces)
	var pa string
	{
		op := strings.IndexByte(body, '(')
		cp := strings.IndexByte(body, ')')
		if op >= 0 && cp > op && annotations.Argument(kw, body) {
			pa = strip(body[op+1 : cp])
		} else {
			pa = ""
		}
	}
	// freeform text after the keyword token
	rest := strip(body[len(words[0]):])
	// `// @spatial file`: the marker covers the whole file wherever it is written. Without the
	// word it binds to the function just below it, when there is one within a few lines, and
	// to the file only otherwise — so a marker at the top of a short file can mean either.
	// Recorded far above any line so that nothing is "just below" it.
	var markLine int
	if len(words) >= 2 && words[1] == "file" {
		markLine = -4611686018427387904
	} else {
		markLine = line
	}
	// plugin annotations (ann_*.go) self-register and handle their keyword;
	// only the engine-core directives below remain inline.
	if runCollector(ctx, kw, annArgs{kw: kw, body: body, pa: pa, rest: rest, file: file, line: line}) {
		return
	}
	switch kw {
	case "@verify":
		if !strings.HasPrefix(body, "@verify(") || !strings.HasSuffix(body, ")") || len(pa) == 0 || strings.Contains(pa, "(") || strings.Contains(pa, ")") {
			panic(&cFrontError{msg: file + ":" + strconv.Itoa(line) + ": expected @verify(profile)"})
		}
		ctx.prog.effectMarkers = append(ctx.prog.effectMarkers, tFileProfileLineAfter{file, pa, line, after})
	case "@kenbi":
		// The marker's name before 0.4.0. Reading on without it would leave code its author put
		// under the discipline unchecked, so the file is refused instead.
		panic(&cFrontError{msg: file + ":" + strconv.Itoa(line) + ": the `@kenbi` marker was renamed `@koichiro` in 0.4.0: write `// " + strings.ReplaceAll(body, "@kenbi", "@koichiro") + "`"})
	case "@koichiro":
		// opt-in marker: this unit is under koichiro discipline. Resolved later to the
		// function below it (function-level) or, if none is near, the whole file.
		ctx.koichiroSites = append(ctx.koichiroSites, tFileLine{file, markLine})
		ctx.prog.hasKoichiroMarker = true
	case "@spatial":
		// opt-in marker for the SEPARATE bounds axis: this unit is bounds-checked
		// (an unvalidated value reaching an index / size sink is UNVALIDATED_INDEX).
		// Independent of @koichiro so temporal-only files are never bounds-checked.
		ctx.spatialSites = append(ctx.spatialSites, tFileLine{file, markLine})
	case "@threadsafe":
		// opt-in marker for the SEPARATE lock-discipline axis: this unit is lock-checked
		// (a `@guarded_by(field: lock)` access without the lock held is UNGUARDED_ACCESS).
		// Independent of the other axes so non-concurrent files are never lock-checked.
		ctx.concurrentSites = append(ctx.concurrentSites, tFileLine{file, markLine})
	case "@initcheck":
		// opt-in marker for the SEPARATE definite-assignment axis: a read of a local that is
		// not definitely assigned on every path is USE_OF_UNINITIALIZED. Independent opt-in so
		// existing files are never init-checked.
		ctx.initSites = append(ctx.initSites, tFileLine{file, markLine})
	case "@typecheck":
		// opt-in marker for the SEPARATE tagged-union type-confusion axis: a `@variant` member
		// accessed without its discriminant proven is TYPE_CONFUSION. Independent opt-in.
		ctx.typecheckSites = append(ctx.typecheckSites, tFileLine{file, markLine})
	case "@variant":
		// declare a tagged-union variant: `@variant(member : tag == value)` — `member` is the
		// active union member only when the discriminant `tag == value`.
		ctx.variantSites = append(ctx.variantSites, tFileLineSpec{file, line, pa})
	case "@counted_by":
		// declare a pointer/array PARAMETER's size as another parameter — the `(ptr, len)`
		// pair (`@counted_by(js: len, tokens: num_tokens)`). Resolved to the function below
		// it; seeds the buffer's symbolic size so a bound naming the size param covers it.
		ctx.countedBySites = append(ctx.countedBySites, tFileLineSpec{file, line, pa})
	case "@invariant":
		// declare a data-structure invariant relating a PROTECTED field/var to a size
		// (`@invariant(parser->toknext <= num_tokens)`). The protected field is then a
		// tracked resource: every write to it must be `@maintains`-annotated (or RED), and
		// the relation may green an access bounded by it.
		ctx.invariantSites = append(ctx.invariantSites, tFileLineSpec{file, line, pa})
	case "@unique":
		// declare pointer PARAMETERS of the function below exclusive (`@unique(dst)`): at every
		// call no other argument may reach the same object, and the body may not keep the pointer.
		ctx.uniqueSites = append(ctx.uniqueSites, tFileLineSpec{file, line, pa})
	case "@refcheck":
		// opt-in marker for the SEPARATE reference-validity axis: a pointer, reference or iterator
		// into storage another object manages, used after that object may have reallocated or
		// released it, is REF_INVALIDATED / REF_UNPROVEN. Independent opt-in.
		ctx.refSites = append(ctx.refSites, tFileLine{file, markLine})
	case "@invalidates":
		// the function below may reallocate or release storage reached through these parameters
		// (`@invalidates(buf)`): pointers taken into it before a call are invalid after it.
		ctx.invalidatesSites = append(ctx.invalidatesSites, tFileLineSpec{file, line, pa})
	case "@distinct":
		// the parameters and globals named are different objects for the length of a call to the
		// function below (`@distinct(dst, src)`, `@distinct(buf, current)`); checked at each call.
		ctx.distinctSites = append(ctx.distinctSites, tFileLineSpec{file, line, pa})
	case "@returns_into":
		// the result of the function below points into storage reached through these parameters
		// (`@returns_into(buf)`); `@returns_into()` declares that it points into none of them.
		ctx.returnsIntoSites = append(ctx.returnsIntoSites, tFileLineSpec{file, line, pa})
	case "@preserves":
		// the function below reallocates and releases nothing reached through these parameters
		// (`@preserves(buf)`); its body is verified against the declaration.
		ctx.preservesSites = append(ctx.preservesSites, tFileLineSpec{file, line, pa})
	case "@maintains":
		// this write (line) preserves a declared invariant — so it is not an unguarded
		// write. The preservation is VERIFIED, not trusted (a lie is CONTRACT_NOT_HONORED).
		incl(&ctx.maintainsLines, line)
	case "@mem":
		parseMemComment(ctx, body, line)
	case "@move":
		ctx.moveLines = append(ctx.moveLines, line)
	case "@goto_noreturn":
		// the label on this line (or just below it) is a non-returning terminus
		// (abort/exit/longjmp); paths reaching it terminate, so they are not leaks.
		incl(&ctx.gotoNoreturnLines, line)
	case "@goto_finally":
		// the label on this line (or just below it) is the cleanup convergence funnel:
		// owning exits that bypass it are FINALLY_BYPASSED (route them via `goto`).
		incl(&ctx.gotoFinallyLines, line)
	case "@goto_backward":
		// the goto on this line is a declared loop back-edge — modelled as a loop
		// (bounded fixpoint) instead of being refused as an unstructured goto-loop.
		incl(&ctx.gotoBackwardLines, line)
	case "@copy":
		var t3_ string
		if len(words) > 1 {
			t3_ = words[1]
		} else {
			t3_ = ""
		}
		put(&ctx.copyLines, line, t3_)
	case "@unsafe":
		incl(&ctx.prog.quarantined, line)
	case "@escapes":
		incl(&ctx.prog.escapesLines, line)
	case "@realloc":
		incl(&ctx.prog.reallocLines, line)
	case "@raii":
		if len(pa) > 0 {
			// the class / struct / class template declared just below is an RAII OWNER type: its
			// instances own a resource released by the destructor (unique_ptr / kir_owned_scalar).
			// Declared, not inferred from the class body. Resolved to the decl in resolveRaiiTypes.
			// `@raii(Name)` names the class directly (its declaration may live in a header this
			// comment cannot sit above — the binding wrapper's .cpp declares the discipline).
			incl(&ctx.raiiNames, strip(pa))
		} else {
			ctx.raiiSites = append(ctx.raiiSites, tFileLine{file, line})
		}
	case "@valid_after_move":
		if len(pa) > 0 {
			// the class declared just below (or named) DEFINES the state a moved-from object is left
			// in — empty, null, reset — so reading one after a move reads a defined value.
			incl(&ctx.validAfterMoveNames, strip(pa))
		} else {
			ctx.validAfterMoveSites = append(ctx.validAfterMoveSites, tFileLine{file, line})
		}
	case "@drains":
		if len(pa) > 0 {
			// `@drains(head)` on a loop: the loop releases EVERY element of the intrusive collection
			// rooted at `head` (a resource that declares `link:`). Verified, not trusted — a loop
			// that releases nothing is CONTRACT_NOT_HONORED, and after the drain every cursor on the
			// collection dangles. The marker may sit on the loop's own line or the line above it.
			put(&ctx.drainLines, line, strip(pa))
		} else if len(words) > 1 {
			put(&ctx.drainLines, line, words[1])
		}
	case "@contracts_for":
		// the identity of a shipped contract set: which library, which version, which build
		// conditions. `requires` is checked against the compile line; `version` is declared only.
		parseContractsForComment(ctx, body, file, line)
	case "@contract":
		// `@contract <Fn> { frees: p, … }` — an ownership contract declared by NAME, so a project
		// koichiro may not edit can be contracted from a comment-only overlay. Resolved through the
		// same binding as the inline form, body obligation included: still checked, not trusted.
		parseContractComment(ctx, body, line)
	case "@list":
		// `@list <Type> { link: <field> }` — objects of that record type are NODES of an
		// intrusive collection chained through that field. Declared on the TYPE rather than on
		// one `@mem` site, so it also covers allocations made through a project's own
		// `@allocator` family (where there is no per-site resource to hang it on).
		parseListComment(ctx, body, line)
	case "@arena":
		parseArenaComment(ctx, body, line)
	case "@refcounted":
		parseRefcountedComment(ctx, body, line)
	case "@allocator":
		parseAllocatorComment(ctx, body, line)
	case "@lock_order":
		// @lock_order also records state (ctx.lockOrders) for the conflict pass, so it
		// stays inline; the pure-advisory directives are plugins (ann_advisory.go).
		parts := strings.Split(pa, "<")
		if len(parts) == 2 {
			a := strip(parts[0])
			b := strip(parts[1])
			ctx.lockOrders = append(ctx.lockOrders, tLineAB{line, a, b})
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: line, code: "LOCK_ORDER", msg: "advisory: acquire '" + a + "' before '" + b + "'. Reviewer: verify no path " + "acquires them in the reverse order (deadlock risk)."})
		} else {
			ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: line, code: "LOCK_ORDER", msg: "advisory: lock order '" + pa + "' (expected form `a < b`)."})
		}
	default:
	}
}

// Deterministic bonus on the advisory `@lock_order` declarations: if one says
// `a < b` and another says `b < a`, that pair is a declared deadlock
// (the conflict is pairwise, no cycle search needed). Stays advisory
// (never a gate). Emitted once per conflicting pair, at the later line.
func detectLockOrderConflicts(ctx *declared) {
	for i := range len(ctx.lockOrders) {
		for j, end_ := i+1, len(ctx.lockOrders); j < end_; j++ {
			x := ctx.lockOrders[i]
			y := ctx.lockOrders[j]
			if x.a == y.b && x.b == y.a {
				ctx.prog.advisories = append(ctx.prog.advisories, advisory{line: max(x.line, y.line), code: "LOCK_ORDER_CONFLICT", msg: "advisory: declared lock orders conflict ('" + x.a + " < " + x.b + "' vs '" + y.a + " < " + y.b + "') — acquiring them concurrently in opposite orders deadlocks."})
			}
		}
	}
}
