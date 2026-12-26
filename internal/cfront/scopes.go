package cfront

import (
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

func (ctx *fnCtx) lowerBody(body []clang.CXCursor) (result []*stmt) {
	for _, c := range body {
		if clang.Clang_getCursorKind(c) == clang.CkCompoundStmt {
			for _, child := range collectChildren(c) {
				ctx.lowerStmt(child, &result)
			}
		} else {
			ctx.lowerStmt(c, &result)
		}
	}
	return result
}

// --- driver -----------------------------------------------------------------

// Every ikMayLongjmp in a lowered body that carries in-scope objects.
func collectLongjmps(body []*stmt, acc *[]*stmt) {
	for _, s := range body {
		switch s.kind {
		case stInstr:
			if s.ik == ikMayLongjmp && len(s.b) > 0 {
				*acc = append(*acc, s)
			}
		case stIf:
			collectLongjmps(s.thenBody, acc)
			collectLongjmps(s.elseBody, acc)
		case stLoop:
			collectLongjmps(s.loopBody, acc)
		case stSwitch:
			for _, cs := range s.cases {
				collectLongjmps(cs, acc)
			}
		case stTry:
			collectLongjmps(s.tryBody, acc)
			for _, h := range s.handlers {
				collectLongjmps(h, acc)
			}
		case stLabel:
		}
	}
}

// Which of these class types have a trivial destructor, answered by clang itself: the file is
// parsed again with one `__is_trivially_destructible(T)` constant per type appended, and each
// constant is evaluated. libclang does not expose the members of a template instantiation
// (`std::vector<int>`), so a structural answer would have to guess. A type whose constant
// does not evaluate is left out — it counts as non-trivial.
func trivialDestructors(idx clang.CXIndex, path string, args []string, text string, types []string) (result set[string]) {
	probe := text + "\nnamespace __koichiro_probe {\n"
	for i, t := range types {
		probe += "constexpr bool t" + strconv.Itoa(i) + " = __is_trivially_destructible(" + t + ");\n"
	}
	probe += "}\n"
	unsaved := clang.CXUnsavedFile{Filename: path, Contents: probe}
	cargs := args
	tu := parseTranslationUnit(idx, path, cargs, int32(len(args)), &unsaved, 1, 0)
	if tu == nil {
		return result
	}
	defer clang.Clang_disposeTranslationUnit(tu)
	for _, ns := range collectChildren(clang.Clang_getTranslationUnitCursor(tu)) {
		if clang.Spelling(ns) != "__koichiro_probe" {
			continue
		}
		for _, v := range collectChildren(ns) {
			name := clang.Spelling(v)
			if len(name) < 2 || name[0] != 't' {
				continue
			}
			i := -1
			if !tried(func() {
				i = parseInt(name[1:])
			}) {
				continue
			}
			if i < 0 || i >= len(types) {
				continue
			}
			r := clang.Clang_Cursor_Evaluate(v)
			if r == nil {
				continue
			}
			if int(clang.Clang_EvalResult_getKind(r)) == 1 && clang.Clang_EvalResult_getAsLongLong(r) == 1 {
				incl(&result, types[i])
			}
			clang.Clang_EvalResult_dispose(r)
		}
	}
	return result
}

// Drop, from every possible longjmp, the in-scope objects whose destructor is trivial — a jump
// that skips nothing is not undefined behaviour. What remains is what the jump skips.
func (ctx *fnCtx) keepNontrivialLocals(idx clang.CXIndex, path string, args []string, text string) {
	var sites []*stmt
	for _, f := range slices.Concat(ctx.prog.funcs, ctx.prog.reached) {
		collectLongjmps(f.body, &sites)
	}
	for _, h := range ctx.prog.headers {
		for _, f := range h.funcs {
			collectLongjmps(f.body, &sites)
		}
	}
	for _, k1_ := range sortedKeys(ctx.lambdaBodies) {
		b := ctx.lambdaBodies[k1_]
		collectLongjmps(b, &sites)
	}
	if len(sites) == 0 {
		return
	}
	var types []string
	for _, s := range sites {
		for _, entry := range splitLines(s.b) {
			f := strings.Split(entry, "\t")
			if len(f) == 4 && !strings.HasPrefix(f[1], "!") && !slices.Contains(types, f[1]) {
				types = append(types, f[1])
			}
		}
	}
	var trivial set[string]
	if len(types) > 0 {
		trivial = trivialDestructors(idx, path, args, text, types)
	} else {
		trivial = set[string]{}
	}
	for _, s := range sites {
		kept := ""
		for _, entry := range splitLines(s.b) {
			f := strings.Split(entry, "\t")
			if len(f) != 4 || has(trivial, f[1]) {
				continue
			}
			// what the user wrote, for the message
			kept += f[0] + "\t" + f[3] + "\t" + f[2] + "\n"
		}
		s.b = kept
	}
}

// Ordered parameter (display name, USR) pairs of a function declaration.
func funcParams(c clang.CXCursor) (result []tNameKey) {
	for _, k := range collectChildren(c) {
		if clang.Clang_getCursorKind(k) == clang.CkParmDecl {
			result = append(result, tNameKey{clang.Spelling(k), clang.Usr(k)})
		}
	}
	return result
}

// Pointer parameters only (`T *`), for seeding the undeclared-incoming-pointer
// origin (intake-side default-red). Non-pointer params carry no release obligation.
func pointerParams(c clang.CXCursor) (result []tNameKey) {
	for _, k := range collectChildren(c) {
		if clang.Clang_getCursorKind(k) == clang.CkParmDecl && clang.IsPointerType(k) {
			result = append(result, tNameKey{clang.Spelling(k), clang.Usr(k)})
		}
	}
	return result
}

// USRs of the function's UNSIGNED-integer parameters. The INVARIANT init/establish
// check (slice 4) consults this so `field = 0` can establish `field <= size` only
// when the size operand is unsigned (hence `>= 0`, so `0 <= size`).
func unsignedIntParamKeys(c clang.CXCursor) (result set[string]) {
	for _, k := range collectChildren(c) {
		if clang.Clang_getCursorKind(k) == clang.CkParmDecl && clang.IsUnsignedInteger(k) {
			incl(&result, clang.Usr(k))
		}
	}
	return result
}

// Keep the resolved contract in the program's publishable contract surface. The same
// (function, effect, parameter) can be bound more than once — a declaration and its
// definition, or an overload set under one by-name contract — so entries are merged, and
// `hasBody` is the OR: seeing the implementation once is what makes verification possible.
func (ctx *fnCtx) recordContractDecl(fn funcSig, fkey string, kw string, param string, viaOverlay bool) {
	for i1_ := range ctx.prog.contracts {
		c := &ctx.prog.contracts[i1_]
		if c.fn == fkey && c.effect == kw && c.param == param {
			if fn.hasBody {
				c.hasBody = true
				// prefer the definition's site: that is what was checked
				c.file = fn.file
				c.line = fn.line
			}
			return
		}
	}
	var positions []int
	for i, p := range fn.params {
		if len(param) > 0 && (p.name == param || param == ("$"+strconv.Itoa(i+1))) {
			positions = append(positions, i)
		}
	}
	// the parameter by position, with what the contract names behind it: `*p`, `p->f`, `p[2]`
	at := ""
	var star string
	if strings.HasPrefix(param, "*") {
		star = "*"
	} else {
		star = ""
	}
	named := strip(param[len(star):])
	stop := 0
	for stop < len(named) && (func(c byte) bool {
		return c == '$' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c == '_' || c >= 'a' && c <= 'z'
	}(named[stop])) {
		stop++
	}
	for i, p := range fn.params {
		if stop > 0 && (p.name == named[:stop] || named[:stop] == ("$"+strconv.Itoa(i+1))) {
			at = star + "$" + strconv.Itoa(i+1) + named[stop:]
		}
	}
	ctx.prog.contracts = append(ctx.prog.contracts, contractDecl{fn: fkey, effect: kw, param: param, positions: slices.Clone(positions), file: fn.file, line: fn.line, external: !fn.isStatic, symbol: fn.usr, at: at, hasBody: fn.hasBody, viaOverlay: viaOverlay})
}

// Bind ONE contract keyword + parameter name to one function signature, populating the
// resolved stores (argContracts / bodyContracts / ownsOut / returnContracts / funcFlags /
// funcFreesGlobal). Shared by both declaration forms — the inline `@frees(p)` above a
// declaration and the by-name `@contract F { frees: p }` — so the two cannot drift: a
// contract declared from an overlay carries the same body obligation, and is verified
// against the body exactly as the inline one is. Returns true if the named parameter (or
// global) matched, so the caller can say when a declaration found no subject.
func (ctx *fnCtx) applyContract(fn funcSig, kw string, param string, globalUsr map[string]string, viaOverlay bool) (result bool) {
	ac := lookupArgContract(kw)
	bc := lookupBodyContract(kw)
	rc := lookupReturnContract(kw)
	fl := lookupFuncFlag(kw)
	// a member function's contracts live under `Class::method`
	var fkey string
	if len(fn.qual) > 0 {
		fkey = fn.qual
	} else {
		fkey = fn.name
	}
	// `@owns(p)` bound to a parameter: an out-param, not a return contract
	boundOut := false
	// An EMPTY param names no parameter — `@owns` on its own is a return contract, `@must_use` /
	// `@nothrow` are whole-function flags. Without this guard the empty name matched an UNNAMED
	// parameter (`char *make(int);` — the normal style in a C header), which bound `@owns` as an
	// out-parameter contract and dropped the return contract: the factory's result was not owned
	// and its leak went unreported. A false GREEN on the commonest way to declare a C prototype.
	if (ac.has || bc.has) && len(param) > 0 {
		// An arg contract may name a sub-object of the parameter, which the callee acts on:
		// `@frees(*p)`  — the POINTEE of an out-parameter (`T**`); a `&var` arg transfers `var`.
		// `@frees(p.f)` / `@frees(p->f)` — a struct FIELD; a struct-var arg transfers `arg.f`.
		// `accessor` carries "*" or the field name ("" = the arg itself). Match on the base name,
		// and skip the body-side obligation for an accessor form (verifying `free(*p)` / `free(p.f)`
		// inside the callee is future work — the callsite transfer is what the detection needs).
		accessor := ""
		pname := param
		if strings.HasPrefix(pname, "*") {
			accessor = "*"
			pname = strip(pname[1:])
		} else if strings.Contains(pname, "[") {
			// `@frees(arr[2])`: the constant ELEMENT of an array parameter (accessor "[2]")
			lb := strings.IndexByte(pname, '[')
			accessor = strip(pname[lb:])
			pname = strip(pname[:lb])
		} else {
			var sep int
			if strings.Contains(pname, "->") {
				sep = strings.Index(pname, "->")
			} else {
				sep = strings.IndexByte(pname, '.')
			}
			if sep > 0 {
				var step int
				if pname[sep] == '-' {
					step = 2
				} else {
					step = 1
				}
				accessor = strip(pname[sep+step:])
				pname = strip(pname[:sep])
			}
		}
		// A parameter may be named by POSITION (`$1`, 1-based) instead of by name. C headers are
		// written with unnamed parameters more often than not — ImageMagick declares
		// `DestroyKernelInfo(KernelInfo *)` — and the call sites that need the contract are in files
		// that see only that prototype. Without positions, a by-name contract could not reach them.
		positional := -1
		{
			var digits string
			if strings.HasPrefix(pname, "$") {
				digits = pname[1:]
			} else {
				digits = pname
			}
			if len(digits) > 0 && allIn(digits, "0123456789") {
				positional = parseInt(digits) - 1
			}
		}
		bindAt := func(ctx *fnCtx, idx int) {

			if ac.has && !slices.Contains(get(ctx.argContracts, fkey, []tIdxInstrAccessor{}), tIdxInstrAccessor{idx, ac.instr, accessor}) {
				v5_ := ctx.argContracts[fkey]
				v5_ = append(v5_, tIdxInstrAccessor{idx, ac.instr, accessor})
				put(&ctx.argContracts, fkey, v5_)
			}
			if ac.has && ac.instr == ikOwnsOut {
				v6_ := ctx.ownsOut[fkey]
				v6_ = append(v6_, tIdxAccessor{idx, accessor})
				put(&ctx.ownsOut, fkey, v6_)
			}
			// The ACCESSOR forms seed the body too, on the slot the contract names: `@frees(*p)` on
			// the `T**` out-parameter sink, `@frees(p.f)` on a struct field. Without that the contract
			// was visible at the callsite only — the callee's own `free(*p)` had nothing to discharge
			// and read as an unaccounted release, and a declared release could not be VERIFIED there.
			if bc.has && !slices.Contains(get(ctx.bodyContracts, fkey, []tIdxInstrAccessor{}), tIdxInstrAccessor{idx, bc.instr, accessor}) {
				v7_ := ctx.bodyContracts[fkey]
				v7_ = append(v7_, tIdxInstrAccessor{idx, bc.instr, accessor})
				put(&ctx.bodyContracts, fkey, v7_)
			}
			// `@moves` / `@adopts` open the same obligation as `@frees`; the finding names the contract
			if bc.has && (kw == "@moves" || kw == "@adopts") {
				put(&ctx.takenBy, fkey+"|"+strconv.Itoa(idx)+"|"+accessor, kw[1:])
			}
		}
		if positional >= 0 {
			if positional < len(fn.params) {
				result = true
				bindAt(ctx, positional)
				if ac.has && ac.instr == ikOwnsOut {
					boundOut = true
				}
			}
		} else {
			for idx, p := range fn.params {
				if p.name == pname {
					result = true
					bindAt(ctx, idx)
					if ac.has && ac.instr == ikOwnsOut {
						boundOut = true
					}
				}
			}
		}
		if !result && len(accessor) == 0 && ac.has && ac.instr == ikFree && has(globalUsr, pname) {
			// `@frees(g)` where `g` is a file-scope GLOBAL, not a parameter: the function releases a
			// module-global handed to it through that global (the static-global source/sink form,
			// Juliet _45). Record it as a global free effect; every call to the fn frees the global's
			// origin in the caller (which `g = data` aliased there). No parameter carries it.
			v8_ := ctx.funcFreesGlobal[fkey]
			v8_ = append(v8_, tUsrName{globalUsr[pname], pname})
			put(&ctx.funcFreesGlobal, fkey, v8_)
			result = true
		}
	}
	if rc.has && !boundOut {
		put(&ctx.returnContracts, fkey, returnContract{kind: rc.kind})
	}
	if fl.has {
		if fl.name == "nothrow" {
			incl(&ctx.nothrowFuncs, fkey)
		} else if fl.name == "longjmps" {
			incl(&ctx.longjmpFuncs, fkey)
		} else if fl.name == "longjmps_to" {
			incl(&ctx.longjmpFuncs, fkey)
			put(&ctx.longjmpTargets, fkey, strip(param))
		} else {
			incl(&ctx.funcFlags, fkey)
		}
	}
	// a whole-function contract has no parameter to match
	if len(param) == 0 {
		result = true
	}
	if result {
		ctx.recordContractDecl(fn, fkey, kw, param, viaOverlay)
	}
	return result
}
