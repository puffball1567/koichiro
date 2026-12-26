package cfront

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/clang"
)

var rcAtomicOps = map[string]tF0F19{"__atomic_add_fetch": tF0F19{1, true}, "__atomic_fetch_add": tF0F19{1, false}, "__atomic_fetch_sub": tF0F19{-1, false}, "__atomic_sub_fetch": tF0F19{-1, true}, "__sync_add_and_fetch": tF0F19{1, true}, "__sync_fetch_and_add": tF0F19{1, false}, "__sync_fetch_and_sub": tF0F19{-1, false}, "__sync_sub_and_fetch": tF0F19{-1, true}, "atomic_fetch_add": tF0F19{1, false}, "atomic_fetch_add_explicit": tF0F19{1, false}, "atomic_fetch_sub": tF0F19{-1, false}, "atomic_fetch_sub_explicit": tF0F19{-1, false}}

type rcDesigKind int

const (
	rdNone rcDesigKind = iota
	rdVar
	rdSlot
	rdNull
	rdRaw
	rdUnowned
)

var rcDesigKindNames = []string{"rdNone", "rdVar", "rdSlot", "rdNull", "rdRaw", "rdUnowned"}

func (x rcDesigKind) String() string { return rcDesigKindNames[x] }

type rcFn struct {
	role       int
	subject    string
	countField string
	vars       map[string]string
	names      map[string]string
	types      map[string]string
	rawVars    set[string]
	slotKeys   set[string]
	fnOwns     bool
	bodies     set[string]
	labelsSeen set[string]
	scoped     set[string]
	zeroIfs    []tLineThenNonZero
	any        bool
}

func rcEmit(rc *rcFn, op int, line int, a string, aKey string, b string, bKey string, cKey string, off2 int) *stmt {
	rc.any = true
	return &stmt{line: line, kind: stInstr, ik: ikCount, a: a, aKey: aKey, b: b, bKey: bKey, cKey: cKey, off: op, off2: off2}
}

func (ctx *fnCtx) rcTypeName(t clang.CXType) string {
	if len(ctx.prog.counted) == 0 {
		return ""
	}
	ct := clang.Clang_getCanonicalType(t)
	if ct.Kind != 101 {
		return ""
	}
	pointee_ := clang.Clang_getPointeeType(ct)
	declName := clang.Spelling(clang.Clang_getTypeDeclaration(pointee_))
	if has(ctx.prog.counted, declName) {
		return declName
	}
	written := clang.Clang_getTypeSpelling(clang.Clang_getPointeeType(t))
	for _, q := range []string{"const ", "volatile ", "struct "} {
		written = strings.ReplaceAll(written, q, "")
	}
	written = strip(written)
	if has(ctx.prog.counted, written) {
		return written
	}
	return ""
}

func (ctx *fnCtx) rcCountedExpr(e clang.CXCursor) (result string) {
	result = ctx.rcTypeName(clang.Clang_getCursorType(e))
	if len(result) == 0 {
		result = ctx.rcTypeName(clang.Clang_getCursorType(refStrip(e)))
	}
	return result
}

func rcIdentTokens(toks []string) (result []string) {
	for _, t := range toks {
		if len(t) > 0 && (isAlphaAscii(t[0]) || t[0] == '_') {
			result = append(result, t)
		}
	}
	return result
}

func (ctx *fnCtx) rcDesig2(rc *rcFn, e clang.CXCursor) (result rcDesig) {
	u := refStrip(e)
	k := clang.Clang_getCursorKind(u)
	if k == 132 {
		if has(rc.vars, "this") {
			return rcDesig{rdVar, "this", "this"}
		}
		return result
	}
	if k == 101 {
		key := clang.ReferencedUsr(u)
		if has(rc.vars, key) {
			return rcDesig{rdVar, key, clang.Spelling(u)}
		}
		if clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) == 9 && len(ctx.rcCountedExpr(u)) > 0 {
			incl(&rc.slotKeys, key)
			put(&rc.types, rcSlotMark+clang.Spelling(u), ctx.rcCountedExpr(u))
			return rcDesig{rdSlot, rcSlotMark + clang.Spelling(u), clang.Spelling(u)}
		}
		return result
	}
	if (int(k) == 102 || int(k) == 113) || k == 112 && ctx.firstTokenSpelling(u) == "*" {
		if len(ctx.rcCountedExpr(u)) > 0 {
			toks := ctx.cursorTokens(u)
			for _, key := range []string{fieldPath(u).key, deepMemberKey(u).key} {
				if len(key) > 0 {
					incl(&rc.slotKeys, key)
				}
			}
			if len(toks) > 0 {
				put(&rc.types, rcSlotMark+strings.Join(toks, rcTokSep), ctx.rcCountedExpr(u))
				return rcDesig{rdSlot, rcSlotMark + strings.Join(toks, rcTokSep), strings.Join(toks, "")}
			}
		}
		return result
	}
	if clang.Clang_getCursorType(e).Kind == 101 || len(ctx.rcCountedExpr(e)) > 0 {
		if ctx.isNullLit(u) {
			return rcDesig{rdNull, "", "NULL"}
		}
	}
	return result
}

func (ctx *fnCtx) rcCounterOf(rc *rcFn, e clang.CXCursor) (result rcDesig) {
	u := refStrip(e)
	if clang.Clang_getCursorKind(u) != 102 {
		return result
	}
	kids := collectChildren(u)
	if len(kids) == 0 || clang.Clang_getCursorKind(refStrip(kids[0])) == 132 {
		tn := rc.vars["this"]
		if len(tn) > 0 && ctx.prog.counted[tn].count == clang.Spelling(u) && clang.Clang_getCursorKind(clang.Clang_getCursorReferenced(u)) == 6 {
			return rcDesig{rdVar, "this", "this"}
		}
		return result
	}
	tn := ctx.rcCountedExpr(kids[0])
	if len(tn) == 0 || ctx.prog.counted[tn].count != clang.Spelling(u) {
		return result
	}
	result = ctx.rcDesig2(rc, kids[0])
	if result.kind == rdNone {
		result = rcDesig{rdSlot, "", strings.Join(ctx.cursorTokens(kids[0]), "")}
	}
	return result
}

var rcSourceCache map[string]string

func (ctx *fnCtx) rcWrittenCall(e clang.CXCursor, extra int) (result []string) {
	path := clang.FileOf(clang.Clang_getCursorLocation(e))
	if len(path) == 0 {
		return result
	}
	if !has(rcSourceCache, path) {
		var t1_ string
		if !tried(func() {
			t1_ = readFile(path)
		}) {
			t1_ = ""
		}
		put(&rcSourceCache, path, t1_)
	}
	text := rcSourceCache[path]
	i := clang.StartOffset(e)
	depth := 0
	for i >= 0 && i < len(text) {
		c := text[i]
		if isAlphaAscii(c) || c == '_' || isDigit(c) {
			j := i
			for j < len(text) && (isAlphaNumeric(text[j]) || text[j] == '_') {
				j++
			}
			result = append(result, text[i:j])
			i = j
		} else if c == ' ' || c == '\t' || c == '\x0b' || c == '\r' || c == '\n' || c == '\x0c' {
			i++
		} else if c == '-' && i+1 < len(text) && text[i+1] == '>' {
			result = append(result, "->")
			i += 2
		} else {
			result = append(result, string(rune(c)))
			i++
			if c == '(' {
				depth++
			} else if c == ')' {
				depth--
				if depth <= 0 {
					break
				}
			} else if c == ';' {
				break
			}
		}
		if len(result) == 1 && (len(text) <= i || text[i] != '(') {
			return []string{}
		}
		if len(result) > 64 {
			break
		}
	}
	left := extra
	for left > 0 && i < len(text) {
		if slices.Contains([]byte{' ', '\t', '\x0b', '\r', '\n', '\x0c'}, text[i]) {
			i++
			continue
		}
		j := i
		if isAlphaNumeric(text[i]) || text[i] == '_' {
			for j < len(text) && (isAlphaNumeric(text[j]) || text[j] == '_') {
				j++
			}
		} else {
			j++
			if j < len(text) && text[j] == '=' && slices.Contains([]byte{'=', '!', '<', '>'}, text[i]) {
				j++
			}
		}
		result = append(result, text[i:j])
		i = j
		left--
	}
	return result
}

func (ctx *fnCtx) rcAtomic(rc *rcFn, e clang.CXCursor) (result tHasDDeltaAfter) {
	toks := ctx.cursorTokens(e)
	if len(toks) == 0 && clang.Clang_getCursorKind(e) == 100 {
		toks = ctx.rcWrittenCall(e, 0)
	}
	if len(toks) < 8 || toks[1] != "(" || toks[2] != "&" {
		return result
	}
	setter := slices.Contains([]string{"atomic_init", "atomic_store", "atomic_store_explicit"}, toks[0])
	if !has(rcAtomicOps, toks[0]) && !setter {
		return result
	}
	j := 3
	depth := 0
	for j < len(toks) && !(depth == 0 && toks[j] == ",") {
		if toks[j] == "(" {
			depth++
		} else if toks[j] == ")" {
			depth--
		}
		j++
	}
	{
		d := 0
		close_ := -1
		for i, end_ := 1, len(toks); i < end_; i++ {
			if toks[i] == "(" {
				d++
			} else if toks[i] == ")" {
				d--
				if d == 0 {
					close_ = i
					break
				}
			}
		}
		if close_ != len(toks)-1 {
			return result
		}
	}
	if j != 6 || toks[4] != "->" || len(toks) <= j+1 {
		return result
	}
	if !setter && toks[j+1] != "1" {
		return result
	}
	key := rc.names[toks[3]]
	if len(key) == 0 || ctx.prog.counted[rc.vars[key]].count != toks[5] {
		return result
	}
	if setter {
		v := -2
		if allIn(toks[j+1], "0123456789") && (len(toks) <= j+2 || slices.Contains([]string{")", ","}, toks[j+2])) {
			v = parseInt(toks[j+1])
		}
		return tHasDDeltaAfter{true, rcDesig{rdVar, key, toks[3]}, 0, false, v}
	}
	op := rcAtomicOps[toks[0]]
	return tHasDDeltaAfter{true, rcDesig{rdVar, key, toks[3]}, op.f0, op.f1, -1}
}

func (ctx *fnCtx) rcCalleeTakes(callee string, pos int) (result int) {
	for _, el1_ := range get(ctx.argContracts, callee, []tIdxInstrAccessor{}) {
		idx := el1_.idx
		instr := el1_.instr
		accessor := el1_.accessor
		if idx != pos || len(accessor) > 0 {
			continue
		}
		if instr == ikFree || instr == ikMove || instr == ikAdopt {
			return 2
		}
		if instr == ikBorrow {
			result = 1
		}
	}
	for _, el2_ := range get(ctx.bodyContracts, callee, []tIdxInstrAccessor{}) {
		idx := el2_.idx
		instr := el2_.instr
		accessor := el2_.accessor
		if idx == pos && len(accessor) == 0 && instr == ikBorrow && result == 0 {
			result = 1
		}
	}
	return result
}

func (ctx *fnCtx) rcHoldsCounted(t clang.CXType, depth int) (result bool) {
	if depth > 6 || len(ctx.prog.counted) == 0 {
		return false
	}
	ct := clang.Clang_getCanonicalType(t)
	if ct.Kind != 105 {
		if slices.Contains([]int{112, 114}, int(ct.Kind)) {
			return ctx.rcHoldsCounted(clang.Clang_getArrayElementType(ct), depth+1)
		}
		return false
	}
	for _, f := range collectChildren(clang.Clang_getTypeDeclaration(ct)) {
		if clang.Clang_getCursorKind(f) != 6 {
			continue
		}
		ft := clang.Clang_getCursorType(f)
		if len(ctx.rcTypeName(ft)) > 0 || ctx.rcHoldsCounted(ft, depth+1) {
			return true
		}
	}
	return result
}

func rcOwnDestructor(t clang.CXType) (result bool) {
	ct := clang.Clang_getCanonicalType(t)
	if ct.Kind != 105 {
		return false
	}
	for _, ch := range collectChildren(clang.Clang_getTypeDeclaration(ct)) {
		if clang.Clang_getCursorKind(ch) == 25 && clang.Clang_CXXMethod_isDefaulted(ch) == 0 {
			return true
		}
	}
	return result
}

func (ctx *fnCtx) rcHeldPlaces(t clang.CXType, lead []string, places *[]string, depth int) {
	if depth > 6 {
		return
	}
	ct := clang.Clang_getCanonicalType(t)
	if ct.Kind != 105 {
		return
	}
	for _, f := range collectChildren(clang.Clang_getTypeDeclaration(ct)) {
		if clang.Clang_getCursorKind(f) == 44 {
			bt := clang.Clang_getCursorType(f)
			if !rcOwnDestructor(bt) {
				ctx.rcHeldPlaces(bt, lead, places, depth+1)
			}
			continue
		}
		if clang.Clang_getCursorKind(f) != 6 {
			continue
		}
		ft := clang.Clang_getCanonicalType(clang.Clang_getCursorType(f))
		here := slices.Concat(lead, []string{clang.Spelling(f)})
		if len(ctx.rcTypeName(ft)) > 0 {
			*places = append(*places, strings.Join(here, rcTokSep))
		} else if slices.Contains([]int{112, 114}, int(ft.Kind)) {
			et := clang.Clang_getArrayElementType(ft)
			if len(ctx.rcTypeName(et)) > 0 || ctx.rcHoldsCounted(et, 0) {
				*places = append(*places, strings.Join(slices.Concat(here, []string{"["}), rcTokSep))
			}
		} else if ft.Kind == 105 && !rcOwnDestructor(ft) {
			ctx.rcHeldPlaces(ft, slices.Concat(here, []string{"."}), places, depth+1)
		}
	}
}

func (ctx *fnCtx) rcHolderFreed2(rc *rcFn, arg clang.CXCursor, name string, line int, outp *[]*stmt) {
	if len(ctx.prog.counted) == 0 {
		return
	}
	u := refStrip(arg)
	t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(u))
	if t.Kind != 101 {
		return
	}
	pointee_ := clang.Clang_getPointeeType(t)
	toks := ctx.cursorTokens(u)
	if len(toks) == 0 {
		return
	}
	var places []string
	if len(ctx.rcTypeName(pointee_)) > 0 {
		places = append(places, strings.Join(slices.Concat(toks, []string{"["}), rcTokSep))
	} else if !rcOwnDestructor(pointee_) {
		ctx.rcHeldPlaces(pointee_, slices.Concat(toks, []string{"->"}), &places, 0)
	}
	if len(places) > 0 {
		*outp = append(*outp, rcEmit(rc, rcHolderFreed, line, strings.Join(toks, ""), "", name, "", strings.Join(places, rcPathSep), 0))
	}
}

func (ctx *fnCtx) rcAggregateCopy(rc *rcFn, value clang.CXCursor, line int, outp *[]*stmt) {
	u := refStrip(value)
	if slices.Contains([]int32{int32(119), 103}, clang.Clang_getCursorKind(u)) {
		return
	}
	if !ctx.rcHoldsCounted(clang.Clang_getCursorType(u), 0) {
		return
	}
	*outp = append(*outp, rcEmit(rc, 10, line, "'"+strings.Join(ctx.cursorTokens(u), "")+"' is copied whole, and it holds pointers to "+"reference-counted objects: the copy holds each of them without a share of its own. "+"Copy the members, taking a share for each pointer.", "", "", "", "", 0))
}

func (ctx *fnCtx) rcNewCount(tn string, t clang.CXType) (result int) {
	field := ctx.prog.counted[tn].count
	cls := clang.Clang_getTypeDeclaration(clang.Clang_getPointeeType(clang.Clang_getCanonicalType(t)))
	default_ := -1
	var ctors []clang.CXCursor
	for _, m := range collectChildren(cls) {
		mk := clang.Clang_getCursorKind(m)
		if mk == 6 && clang.Spelling(m) == field {
			for _, ch := range collectChildren(m) {
				u := refStrip(ch)
				if clang.Clang_getCursorKind(u) == 106 {
					default_ = ctx.intLiteralValue(u)
				}
			}
		} else if mk == 24 {
			ctors = append(ctors, m)
		}
	}
	result = default_
	for _, c := range ctors {
		def := clang.Clang_getCursorDefinition(c)
		if clang.IsNull(def) {
			toks := ctx.cursorTokens(c)
			if slices.Contains(toks, "default") {
				continue
			}
			return -1
		}
		toks := ctx.cursorTokens(def)
		mine := default_
		for i, t := range toks {
			if t != field {
				continue
			}
			if i+3 < len(toks) && slices.Contains([]string{"(", "{"}, toks[i+1]) && allIn(toks[i+2], "0123456789") && slices.Contains([]string{")", "}"}, toks[i+3]) {
				mine = parseInt(toks[i+2])
			} else if i+3 < len(toks) && toks[i+1] == "=" && allIn(toks[i+2], "0123456789") && toks[i+3] == ";" {
				mine = parseInt(toks[i+2])
			} else {
				return -1
			}
		}
		if mine < 0 {
			return -1
		}
		if result >= 0 && len(ctors) > 0 && mine != result && c != ctors[0] {
			return -1
		}
		result = mine
	}
	return result
}

func (ctx *fnCtx) rcIsAlloc(e clang.CXCursor) bool {
	u := refStrip(e)
	k := clang.Clang_getCursorKind(u)
	if k == 134 {
		return true
	}
	if k != 103 {
		return false
	}
	name := clang.Spelling(u)
	return slices.Contains(allocators, name) || has(ctx.customAllocRes, name)
}

func (ctx *fnCtx) rcCall2(rc *rcFn, call clang.CXCursor, outp *[]*stmt) {
	line := clang.StartLine(call)
	name := clang.Spelling(call)
	nargs := max(0, int(clang.Clang_Cursor_getNumArguments(call)))
	decl := clang.Clang_getCursorReferenced(call)
	roleOf := 0
	for _, tn := range sortedKeys(ctx.prog.counted) {
		d := ctx.prog.counted[tn]
		_ = tn
		if len(name) > 0 {
			if name == d.retain {
				roleOf = 1
			} else if name == d.release {
				roleOf = 2
			} else if name == d.destroy {
				roleOf = 3
			}
		}
	}
	isMethod := slices.Contains(refMethodKinds, int(clang.Clang_getCursorKind(decl)))
	if roleOf != 0 && !isMethod && nargs == 0 {
		*outp = append(*outp, rcEmit(rc, 10, line, "'"+name+"' is called without the object it acts on", "", "", "", "", 0))
		return
	}
	if roleOf == 1 || roleOf == 2 {
		var d rcDesig
		if isMethod {
			o := ctx.refObject(call)
			if o.has && o.implicitThis && has(rc.vars, "this") {
				d = rcDesig{rdVar, "this", "this"}
			} else if o.has && o.arrow {
				d = ctx.rcValue(rc, o.obj, outp)
			} else {
				*outp = append(*outp, rcEmit(rc, 10, line, "'"+name+"' is called on an object that is not reached through a pointer: "+"a reference-counted object is handled through pointers to it", "", "", "", "", 0))
				return
			}
		} else {
			d = ctx.rcValue(rc, clang.Clang_Cursor_getArgument(call, 0), outp)
		}
		if slices.Contains([]rcDesigKind{rdVar, rdSlot}, d.kind) && len(d.key) > 0 {
			var t1_ int
			if roleOf == 1 {
				t1_ = 2
			} else {
				t1_ = 3
			}
			*outp = append(*outp, rcEmit(rc, t1_, line, d.disp, d.key, name, "", "", 0))
		} else if !(d.kind == rdNull) {
			*outp = append(*outp, rcEmit(rc, 10, line, "'"+name+"' is called on an expression koichiro cannot name as one pointer", "", "", "", "", 0))
		}
		return
	}
	isDealloc := name == "free" || has(ctx.deallocators, name)
	if ((roleOf == 3 || isDealloc) && nargs >= 1) && len(ctx.rcCountedExpr(clang.Clang_Cursor_getArgument(call, 0))) > 0 {
		d := ctx.rcValue(rc, clang.Clang_Cursor_getArgument(call, 0), outp)
		if d.kind == rdVar {
			ctx.rcHolderFreed2(rc, clang.Clang_Cursor_getArgument(call, 0), name, line, outp)
			*outp = append(*outp, rcEmit(rc, 9, line, d.disp, d.key, name, "", "", 0))
			*outp = append(*outp, rcEmit(rc, rcCall, line, d.disp, "", name, "", "", 0))
		} else if d.kind != rdNull {
			*outp = append(*outp, rcEmit(rc, 10, line, "'"+d.disp+"' is deallocated directly; a stored pointer to a counted object "+"is given up with its release function", "", "", "", "", 0))
		}
		return
	}
	holdsCounted := func(ctx *fnCtx, arg clang.CXCursor) bool {

		t := clang.Clang_getCanonicalType(clang.Clang_getCursorType(refStrip(arg)))
		if t.Kind == 101 {
			pointee_ := clang.Clang_getPointeeType(t)
			return len(ctx.rcTypeName(pointee_)) > 0 || ctx.rcHoldsCounted(pointee_, 0)
		}
		return ctx.rcHoldsCounted(t, 0)
	}
	if (name == "memcpy" || name == "memmove" || name == "__builtin_memcpy" || name == "__builtin_memmove") && nargs >= 2 {
		if holdsCounted(ctx, clang.Clang_Cursor_getArgument(call, 1)) || holdsCounted(ctx, clang.Clang_Cursor_getArgument(call, 0)) {
			*outp = append(*outp, rcEmit(rc, 10, line, "'"+name+"' copies storage that holds pointers to reference-counted "+"objects: each copy holds its pointer without a share of its own, and a pointer "+"it overwrites loses the share it held. Move the pointers one by one, taking and "+"giving back the shares.", "", "", "", "", 0))
		}
	}
	if (name == "memset" || name == "__builtin_memset" || name == "bzero") && nargs >= 1 {
		if holdsCounted(ctx, clang.Clang_Cursor_getArgument(call, 0)) {
			dst := refStrip(clang.Clang_Cursor_getArgument(call, 0))
			if clang.Clang_getCursorKind(dst) == 112 && ctx.firstTokenSpelling(dst) == "&" {
				inner := collectChildren(dst)
				if len(inner) == 1 {
					dst = refStrip(inner[0])
				}
			}
			var base string
			if clang.Clang_getCursorKind(dst) == 101 {
				base = clang.Spelling(dst)
			} else {
				base = ""
			}
			*outp = append(*outp, rcEmit(rc, 10, line, "'"+name+"' writes over storage that holds pointers to reference-counted "+"objects: a pointer it overwrites loses the share it held. Release each pointer "+"first, or clear them one by one.", "", base, "", "", 1))
		}
	}
	var names []string
	var freshAfter []rcDesig
	freedBase := ""
	freedPath := ""
	for i := range nargs {
		arg := clang.Clang_Cursor_getArgument(call, uint32(i))
		u := refStrip(arg)
		for _, t := range rcIdentTokens(ctx.cursorTokens(arg)) {
			names = append(names, t)
		}
		if isDealloc && i == 0 && clang.Clang_getCursorKind(u) == 101 {
			freedBase = clang.Spelling(u)
		}
		if isDealloc && i == 0 && slices.Contains([]int{102, 113}, int(clang.Clang_getCursorKind(u))) {
			freedPath = strings.Join(ctx.cursorTokens(u), rcTokSep)
		}
		if len(ctx.rcCountedExpr(arg)) > 0 {
			d := ctx.rcValue(rc, arg, outp)
			if slices.Contains([]rcDesigKind{rdVar, rdSlot}, d.kind) {
				takes := ctx.rcCalleeTakes(name, i)
				if takes == 2 {
					*outp = append(*outp, rcEmit(rc, 3, line, d.disp, d.key, name, "", "", 1))
				} else {
					var t3_ int
					if has(knownBorrowFns, name) {
						t3_ = 0
					} else {
						t3_ = 1
					}
					*outp = append(*outp, rcEmit(rc, 4, line, d.disp, d.key, "passed to '"+name+"'", "", "", t3_))
					if takes == 0 && !has(rc.bodies, name) && !has(knownBorrowFns, name) {
						*outp = append(*outp, rcEmit(rc, 12, line, d.disp, "", name, "", "", 0))
					}
				}
			}
			continue
		}
		if clang.Clang_getCursorKind(u) == 112 && ctx.firstTokenSpelling(u) == "&" {
			kids := collectChildren(u)
			if len(kids) == 1 {
				d := ctx.rcDesig2(rc, kids[0])
				if d.kind == rdVar {
					declared_ := false
					for _, el4_ := range get(ctx.ownsOut, name, []tIdxAccessor{}) {
						idx := el4_.idx
						if idx == i {
							declared_ = true
						}
					}
					if declared_ {
						freshAfter = append(freshAfter, d)
					} else {
						*outp = append(*outp, rcEmit(rc, 10, line, "the address of '"+d.disp+"' is passed to '"+name+"', which does "+"not declare `@owns(…)` for that parameter: what it stores there is unknown", "", "", "", "", 0))
					}
					continue
				}
			}
		}
		ctx.rcExpr(rc, arg, outp)
	}
	if nargs == 0 || len(name) == 0 {
		for _, ch := range collectChildren(call) {
			if clang.Clang_getCursorKind(refStrip(ch)) == 103 {
				ctx.rcExpr(rc, ch, outp)
			}
		}
	}
	if isDealloc && nargs >= 1 {
		ctx.rcHolderFreed2(rc, clang.Clang_Cursor_getArgument(call, 0), name, line, outp)
	}
	if !has(knownBorrowFns, name) {
		var t5_ string
		if len(name) > 0 {
			t5_ = name
		} else {
			t5_ = "a call"
		}
		*outp = append(*outp, rcEmit(rc, rcCall, line, freedBase, "", t5_, freedPath, strings.Join(names, rcTokSep), 0))
	}
	for _, d := range freshAfter {
		*outp = append(*outp, rcEmit(rc, 1, line, d.disp, d.key, name, "", "", 1))
	}
}

func (ctx *fnCtx) rcValue(rc *rcFn, e clang.CXCursor, outp *[]*stmt) (result rcDesig) {
	u := refStrip(e)
	k := clang.Clang_getCursorKind(u)
	if k == 103 {
		name := clang.Spelling(u)
		nargs := int(clang.Clang_Cursor_getNumArguments(u))
		ctx.rcCall2(rc, u, outp)
		for _, tn := range sortedKeys(ctx.prog.counted) {
			d := ctx.prog.counted[tn]
			_ = tn
			if name == d.retain && nargs >= 1 {
				var sink []*stmt
				return ctx.rcValue(rc, clang.Clang_Cursor_getArgument(u, 0), &sink)
			}
		}
		if ctx.rcIsAlloc(u) {
			return rcDesig{rdRaw, "", name}
		}
		if len(ctx.rcCountedExpr(u)) > 0 && len(name) > 0 && has(ctx.returnContracts, name) && ctx.returnContracts[name].kind == rcOwned {
			key := "\x02t" + strconv.Itoa(clang.StartOffset(u))
			put(&rc.types, key, ctx.rcCountedExpr(u))
			*outp = append(*outp, rcEmit(rc, 1, clang.StartLine(u), "the result of '"+name+"'", key, "", "", "", 1))
			return rcDesig{rdVar, key, "the result of '" + name + "'"}
		}
		var t1_ string
		if len(name) > 0 {
			t1_ = "the result of '" + name + "'"
		} else {
			t1_ = "a call's result"
		}
		return rcDesig{rdUnowned, "", t1_}
	}
	if k == 134 {
		ctx.rcExpr(rc, u, outp)
		return rcDesig{rdRaw, "", "new"}
	}
	result = ctx.rcDesig2(rc, e)
	if result.kind == rdNone {
		ctx.rcExpr(rc, e, outp)
		result = rcDesig{rdUnowned, "", strings.Join(ctx.cursorTokens(u), "")}
	} else if result.kind == rdSlot {
		for _, ch := range collectChildren(u) {
			ctx.rcExpr(rc, ch, outp)
		}
	}
	return result
}

func (ctx *fnCtx) rcAssign(rc *rcFn, target rcDesig, value clang.CXCursor, line int, outp *[]*stmt) {
	v := ctx.rcValue(rc, value, outp)
	if target.kind == rdVar {
		switch v.kind {
		case rdVar:
			if strings.HasPrefix(v.key, "\x02t") && len(*outp) > 0 && (*outp)[len((*outp))-1].kind == stInstr && (*outp)[len((*outp))-1].ik == ikCount && (*outp)[len((*outp))-1].off == 1 && (*outp)[len((*outp))-1].aKey == v.key {
				(*outp)[len((*outp))-1].a = target.disp
				(*outp)[len((*outp))-1].aKey = target.key
			} else {
				*outp = append(*outp, rcEmit(rc, 1, line, target.disp, target.key, "", v.key, "", 0))
			}
		case rdSlot:
			*outp = append(*outp, rcEmit(rc, 1, line, target.disp, target.key, v.disp, v.key, "", 3))
		case rdNull:
			*outp = append(*outp, rcEmit(rc, 1, line, target.disp, target.key, "", "", "", 4))
		case rdRaw:
			incl(&rc.rawVars, target.key)
			*outp = append(*outp, rcEmit(rc, 1, line, target.disp, target.key, "", "", "", 2))
			if v.disp == "new" && has(rc.vars, target.key) {
				n := ctx.rcNewCount(rc.vars[target.key], clang.Clang_getCursorType(value))
				if n >= 0 {
					*outp = append(*outp, rcEmit(rc, 8, line, target.disp, target.key, "", "", "", n))
				}
			}
		default:
			*outp = append(*outp, rcEmit(rc, 1, line, target.disp, target.key, v.disp, "", "", 3))
		}
	} else {
		switch v.kind {
		case rdVar, rdSlot:
			*outp = append(*outp, rcEmit(rc, 5, line, target.disp, target.key, v.disp, v.key, "", 0))
		case rdNull:
			*outp = append(*outp, rcEmit(rc, 5, line, target.disp, target.key, "", "", "", 0))
		default:
			key := "\x02t" + strconv.Itoa(clang.StartOffset(value))
			var t1_ int
			if v.kind == rdRaw {
				t1_ = 2
			} else {
				t1_ = 3
			}
			*outp = append(*outp, rcEmit(rc, 1, line, v.disp, key, "", "", "", t1_))
			*outp = append(*outp, rcEmit(rc, 5, line, target.disp, target.key, v.disp, key, "", 0))
		}
	}
}

func (ctx *fnCtx) rcStepOf(rc *rcFn, d rcDesig, delta int, line int, outp *[]*stmt) {
	if d.kind == rdVar {
		*outp = append(*outp, rcEmit(rc, 7, line, d.disp, d.key, "", "", "", delta))
	} else {
		*outp = append(*outp, rcEmit(rc, 10, line, "the counter of '"+d.disp+"' is changed through a stored pointer", "", "", "", "", 0))
	}
}

func (ctx *fnCtx) rcExpr(rc *rcFn, e clang.CXCursor, outp *[]*stmt) {
	u := refStrip(e)
	k := clang.Clang_getCursorKind(u)
	line := clang.StartLine(u)
	kids := collectChildren(u)
	{
		if (int(k) == 103 || int(k) == 100 || int(k) == 111) || len(kids) > 0 {
			at := ctx.rcAtomic(rc, u)
			if at.has {
				if at.setTo == (-1) {
					ctx.rcStepOf(rc, at.d, at.delta, line, outp)
				} else {
					var t1_ int
					if at.setTo >= 0 {
						t1_ = at.setTo
					} else {
						t1_ = -1
					}
					*outp = append(*outp, rcEmit(rc, 8, line, at.d.disp, at.d.key, "", "", "", t1_))
				}
				return
			}
		}
	}
	switch k {
	case 103:
		v := ctx.rcValue(rc, u, outp)
		_ = v
	case 135:
		if len(kids) == 1 && len(ctx.rcCountedExpr(kids[0])) > 0 {
			d := ctx.rcDesig2(rc, kids[0])
			if d.kind == rdVar {
				*outp = append(*outp, rcEmit(rc, 9, line, d.disp, d.key, "delete", "", "", 0))
				*outp = append(*outp, rcEmit(rc, rcCall, line, d.disp, "", "delete", "", "", 0))
			} else if d.kind != rdNull {
				*outp = append(*outp, rcEmit(rc, 10, line, "a reference-counted object is deleted directly through an expression koichiro cannot name as one pointer", "", "", "", "", 0))
			}
		} else {
			for _, ch := range kids {
				ctx.rcExpr(rc, ch, outp)
			}
			freedBase := ""
			freedPath := ""
			var names []string
			if len(kids) == 1 {
				du := refStrip(kids[0])
				if clang.Clang_getCursorKind(du) == 101 {
					freedBase = clang.Spelling(du)
				} else if slices.Contains([]int{102, 113}, int(clang.Clang_getCursorKind(du))) {
					freedPath = strings.Join(ctx.cursorTokens(du), rcTokSep)
				}
				names = rcIdentTokens(ctx.cursorTokens(kids[0]))
				ctx.rcHolderFreed2(rc, kids[0], "delete", line, outp)
			}
			*outp = append(*outp, rcEmit(rc, rcCall, line, freedBase, "", "delete", freedPath, strings.Join(names, rcTokSep), 0))
		}
	case 231:
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
	case 9:
		key := clang.Usr(u)
		ty := clang.Clang_getCanonicalType(clang.Clang_getCursorType(u))
		var init_ clang.CXCursor
		hasInit := false
		for _, ch := range kids {
			if !slices.Contains([]int{43, 10}, int(clang.Clang_getCursorKind(ch))) && clang.Clang_getCursorKind(ch) != 0 {
				init_ = ch
				hasInit = true
			}
		}
		if has(rc.vars, key) {
			if hasInit {
				ctx.rcAssign(rc, rcDesig{rdVar, key, clang.Spelling(u)}, init_, line, outp)
			}
		} else {
			if hasInit {
				ctx.rcExpr(rc, init_, outp)
				ctx.rcAggregateCopy(rc, init_, line, outp)
			}
			if ty.Kind != 101 {
				if clang.IsArrayType(u) || ty.Kind == 105 {
					if !rcOwnDestructor(ty) {
						incl(&rc.scoped, clang.Spelling(u))
					}
					*outp = append(*outp, rcEmit(rc, 13, line, clang.Spelling(u), "", "", "", "", 1))
				}
			} else if hasInit && ctx.rcIsAlloc(init_) {
				*outp = append(*outp, rcEmit(rc, 13, line, clang.Spelling(u), "", "", "", "", 0))
			}
		}
	case 114, 115:
		op := ctx.binOperator(u)
		if len(kids) == 2 && op == "=" {
			cnt := ctx.rcCounterOf(rc, kids[0])
			if cnt.kind != rdNone {
				ctx.rcExpr(rc, kids[1], outp)
				rhs := refStrip(kids[1])
				var v int
				if clang.Clang_getCursorKind(rhs) == 106 {
					v = ctx.intLiteralValue(rhs)
				} else {
					v = -1
				}
				if cnt.kind == rdVar {
					*outp = append(*outp, rcEmit(rc, 8, line, cnt.disp, cnt.key, "", "", "", v))
				} else {
					*outp = append(*outp, rcEmit(rc, 10, line, "the counter of '"+cnt.disp+"' is assigned through a stored pointer", "", "", "", "", 0))
				}
				return
			}
			target := ctx.rcDesig2(rc, kids[0])
			if slices.Contains([]rcDesigKind{rdVar, rdSlot}, target.kind) {
				if target.kind == rdSlot {
					for _, ch := range collectChildren(refStrip(kids[0])) {
						ctx.rcExpr(rc, ch, outp)
					}
				}
				ctx.rcAssign(rc, target, kids[1], line, outp)
				return
			}
			ctx.rcAggregateCopy(rc, kids[1], line, outp)
			v := ctx.rcDesig2(rc, kids[1])
			ctx.rcExpr(rc, kids[0], outp)
			if v.kind == rdVar {
				lt := ctx.cursorTokens(kids[0])
				*outp = append(*outp, rcEmit(rc, 5, line, strings.Join(lt, ""), rcSlotMark+strings.Join(lt, rcTokSep), v.disp, v.key, "", 0))
			} else {
				ctx.rcExpr(rc, kids[1], outp)
			}
			lu := refStrip(kids[0])
			if clang.Clang_getCursorKind(lu) == 101 {
				*outp = append(*outp, rcEmit(rc, 11, line, clang.Spelling(lu), "", "", "", "", 0))
				if ctx.rcIsAlloc(kids[1]) && has(ctx.uqLocals, clang.ReferencedUsr(lu)) {
					*outp = append(*outp, rcEmit(rc, 13, line, clang.Spelling(lu), "", "", "", "", 0))
				}
			}
			return
		}
		if len(kids) == 2 && (op == "+=" || op == "-=") {
			cnt := ctx.rcCounterOf(rc, kids[0])
			if cnt.kind != rdNone {
				rhs := refStrip(kids[1])
				if clang.Clang_getCursorKind(rhs) == 106 {
					n := ctx.intLiteralValue(rhs)
					var t3_ int
					if op == "+=" {
						t3_ = n
					} else {
						t3_ = -n
					}
					ctx.rcStepOf(rc, cnt, t3_, line, outp)
				} else {
					*outp = append(*outp, rcEmit(rc, 10, line, "the counter of '"+cnt.disp+"' is changed by an amount that is not a constant", "", "", "", "", 0))
				}
				return
			}
		}
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
		if len(kids) == 2 && strings.HasSuffix(op, "=") && (!(op == "==" || op == "!=" || op == "<=" || op == ">=")) {
			lu := refStrip(kids[0])
			if clang.Clang_getCursorKind(lu) == 101 {
				*outp = append(*outp, rcEmit(rc, 11, line, clang.Spelling(lu), "", "", "", "", 0))
			}
		}
	case 112:
		toks := ctx.cursorTokens(u)
		step := ctx.incDecDelta(u)
		if step != 0 && len(kids) == 1 {
			cnt := ctx.rcCounterOf(rc, kids[0])
			if cnt.kind != rdNone {
				ctx.rcStepOf(rc, cnt, step, line, outp)
				return
			}
			ctx.rcExpr(rc, kids[0], outp)
			lu := refStrip(kids[0])
			if clang.Clang_getCursorKind(lu) == 101 {
				*outp = append(*outp, rcEmit(rc, 11, line, clang.Spelling(lu), "", "", "", "", 0))
			}
			return
		}
		if len(toks) > 0 && toks[0] == "&" && len(kids) == 1 {
			d := ctx.rcDesig2(rc, kids[0])
			if d.kind == rdVar {
				*outp = append(*outp, rcEmit(rc, 10, line, "the address of '"+d.disp+"' is taken: what is done through it is not followed", "", "", "", "", 0))
				return
			}
		}
		if len(toks) > 0 && toks[0] == "*" && len(kids) == 1 {
			d := ctx.rcDesig2(rc, kids[0])
			if d.kind == rdVar {
				*outp = append(*outp, rcEmit(rc, 4, line, d.disp, d.key, "dereferenced", "", "", 0))
				return
			}
		}
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
	case 102:
		if len(kids) >= 1 {
			d := ctx.rcDesig2(rc, kids[0])
			if d.kind == rdVar && d.key == "this" {
				return
			}
			if d.kind == rdVar {
				tn := rc.vars[d.key]
				if ctx.prog.counted[tn].count != clang.Spelling(u) {
					*outp = append(*outp, rcEmit(rc, 4, line, d.disp, d.key, "dereferenced", "", "", 0))
				}
				return
			}
		}
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
	case 113:
		if len(kids) == 2 {
			d := ctx.rcDesig2(rc, kids[0])
			if d.kind == rdVar {
				*outp = append(*outp, rcEmit(rc, 4, line, d.disp, d.key, "dereferenced", "", "", 0))
				ctx.rcExpr(rc, kids[1], outp)
				return
			}
		}
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
	case 144:
		for _, t := range rcIdentTokens(ctx.cursorTokens(u)) {
			{
				if has(rc.names, t) {
					*outp = append(*outp, rcEmit(rc, 10, line, "'"+t+"' is used inside a lambda, which the reference-count pass does not read", "", "", "", "", 0))
					return
				}
			}
		}
	default:
		for _, ch := range kids {
			ctx.rcExpr(rc, ch, outp)
		}
	}
}

func (ctx *fnCtx) rcNullTest(rc *rcFn, cond clang.CXCursor, s *stmt) {
	cu := refStrip(cond)
	k := clang.Clang_getCursorKind(cu)
	direct := ctx.rcDesig2(rc, cu)
	if slices.Contains([]rcDesigKind{rdVar, rdSlot}, direct.kind) {
		s.condKey = direct.key
		s.condDisp = direct.disp
		s.condThenNonNull = true
	} else if k == 112 && ctx.firstTokenSpelling(cu) == "!" {
		kids := collectChildren(cu)
		if len(kids) == 1 {
			d := ctx.rcDesig2(rc, kids[0])
			if slices.Contains([]rcDesigKind{rdVar, rdSlot}, d.kind) {
				s.condKey = d.key
				s.condDisp = d.disp
				s.condThenNonNull = false
			}
		}
	} else if k == 114 {
		op := ctx.binOperator(cu)
		kids := collectChildren(cu)
		if len(kids) == 2 && (op == "==" || op == "!=") {
			l := ctx.rcDesig2(rc, kids[0])
			r := ctx.rcDesig2(rc, kids[1])
			var d rcDesig
			if slices.Contains([]rcDesigKind{rdVar, rdSlot}, l.kind) && ctx.isNullLit(refStrip(kids[1])) {
				d = l
			} else if slices.Contains([]rcDesigKind{rdVar, rdSlot}, r.kind) && ctx.isNullLit(refStrip(kids[0])) {
				d = r
			}
			if d.kind != rdNone {
				s.condKey = d.key
				s.condDisp = d.disp
				s.condThenNonNull = op == "!="
			}
		}
	}
}

func (ctx *fnCtx) rcZeroTest(rc *rcFn, cond clang.CXCursor, s *stmt) {
	if rc.role != 2 {
		return
	}
	operand := func(ctx *fnCtx, rc *rcFn, e clang.CXCursor) (result tOkZeroAt) {

		u := refStrip(e)
		at := ctx.rcAtomic(rc, u)
		if at.has && at.setTo == (-1) && at.d.key == rc.subject && at.delta == (-1) {
			var t1_ int
			if at.after {
				t1_ = 0
			} else {
				t1_ = 1
			}
			return tOkZeroAt{true, t1_}
		}
		if clang.Clang_getCursorKind(u) == 112 && ctx.incDecDelta(u) == (-1) {
			kids := collectChildren(u)
			if len(kids) == 1 && ctx.rcCounterOf(rc, kids[0]).key == rc.subject {
				var t2_ int
				if ctx.firstTokenSpelling(u) == "--" {
					t2_ = 0
				} else {
					t2_ = 1
				}
				return tOkZeroAt{true, t2_}
			}
		}
		c := ctx.rcCounterOf(rc, u)
		if c.kind == rdVar && c.key == rc.subject {
			return tOkZeroAt{true, 0}
		}
		return result
	}
	cu := refStrip(cond)
	k := clang.Clang_getCursorKind(cu)
	found := false
	thenNonZero := false
	direct := operand(ctx, rc, cu)
	if direct.ok && direct.zeroAt == 0 {
		found = true
		thenNonZero = true
	} else if k == 112 && ctx.firstTokenSpelling(cu) == "!" {
		kids := collectChildren(cu)
		if len(kids) == 1 {
			o := operand(ctx, rc, kids[0])
			if o.ok && o.zeroAt == 0 {
				found = true
				thenNonZero = false
			}
		}
	} else if k == 114 {
		op := ctx.binOperator(cu)
		kids := collectChildren(cu)
		if len(kids) == 2 && clang.Clang_getCursorKind(refStrip(kids[1])) == 106 {
			o := operand(ctx, rc, kids[0])
			lit := ctx.intLiteralValue(refStrip(kids[1]))
			if o.ok && len(op) == 0 {
				w := ctx.rcWrittenCall(refStrip(kids[0]), 2)
				if len(w) >= 2 && allIn(w[len(w)-1], "0123456789") {
					op = w[len(w)-2]
					lit = parseInt(w[len(w)-1])
				} else {
					lit = -99
				}
			}
			if o.ok {
				if lit == o.zeroAt && (op == "==" || op == "<=") {
					found = true
					thenNonZero = false
				} else if lit == o.zeroAt && (op == "!=" || op == ">") {
					found = true
					thenNonZero = true
				} else if lit == o.zeroAt+1 && op == "<" {
					found = true
					thenNonZero = false
				} else if lit == o.zeroAt+1 && op == ">=" {
					found = true
					thenNonZero = true
				}
			}
		}
	}
	if found {
		s.predKey = "rc:zero"
		s.predThenNonZero = thenNonZero
		rc.zeroIfs = append(rc.zeroIfs, tLineThenNonZero{s.line, thenNonZero})
	}
}

func rcSwitchItems(c clang.CXCursor, items *[]tLabelIsDefaultStmt) {
	k := clang.Clang_getCursorKind(c)
	if int(k) == 203 || int(k) == 204 {
		*items = append(*items, tLabelIsDefaultStmt{true, k == 204, c})
		kids := collectChildren(c)
		if len(kids) > 0 {
			rcSwitchItems(kids[len(kids)-1], items)
		}
	} else {
		*items = append(*items, tLabelIsDefaultStmt{false, false, c})
	}
}

func (ctx *fnCtx) rcStmt(rc *rcFn, c clang.CXCursor, outp *[]*stmt) {
	k := clang.Clang_getCursorKind(c)
	kids := collectChildren(c)
	line := clang.StartLine(c)
	switch k {
	case 202:
		for _, ch := range kids {
			ctx.rcStmt(rc, ch, outp)
		}
	case 205:
		i := 0
		if len(kids) >= 3 && slices.Contains([]int{231, 9}, int(clang.Clang_getCursorKind(kids[0]))) {
			ctx.rcExpr(rc, kids[0], outp)
			i = 1
		}
		s := &stmt{line: line, kind: stIf}
		if i < len(kids) {
			ctx.rcExpr(rc, kids[i], outp)
			ctx.rcNullTest(rc, kids[i], s)
			ctx.rcZeroTest(rc, kids[i], s)
		}
		if i+1 < len(kids) {
			ctx.rcStmt(rc, kids[i+1], &s.thenBody)
		}
		if i+2 < len(kids) {
			ctx.rcStmt(rc, kids[i+2], &s.elseBody)
		}
		*outp = append(*outp, s)
	case 207:
		s := &stmt{line: line, kind: stLoop}
		if len(kids) >= 1 {
			ctx.rcExpr(rc, kids[0], &s.loopBody)
		}
		s.headerAt = len(s.loopBody)
		if len(kids) >= 2 {
			ctx.rcStmt(rc, kids[len(kids)-1], &s.loopBody)
		}
		s.tailAt = len(s.loopBody)
		*outp = append(*outp, s)
	case 208:
		s := &stmt{line: line, kind: stLoop, doWhile: true}
		if len(kids) >= 1 {
			ctx.rcStmt(rc, kids[0], &s.loopBody)
		}
		s.tailAt = len(s.loopBody)
		if len(kids) >= 2 {
			ctx.rcExpr(rc, kids[len(kids)-1], &s.loopBody)
		}
		*outp = append(*outp, s)
	case 209:
		s := &stmt{line: line, kind: stLoop}
		var body clang.CXCursor
		if len(kids) > 0 {
			body = kids[len(kids)-1]
		} else {
			body = c
		}
		var semiOffs []int
		{
			var tk []clang.CXToken
			var n uint32
			tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &tk, &n)
			arr := tk
			depth := 0
			for j := range int(n) {
				sp := clang.Clang_getTokenSpelling(ctx.tu, arr[j])
				if sp == "(" {
					depth++
				} else if sp == ")" {
					depth--
					if depth == 0 {
						break
					}
				} else if sp == ";" && depth == 1 {
					semiOffs = append(semiOffs, clang.OffsetOf(clang.Clang_getTokenLocation(ctx.tu, arr[j])))
				}
			}
			disposeTokens(ctx.tu, tk, n)
		}
		var tail []*stmt
		for j := range len(kids) - 1 {
			o := clang.StartOffset(kids[j])
			if len(semiOffs) < 2 || o < semiOffs[0] {
				ctx.rcExpr(rc, kids[j], outp)
			} else if o < semiOffs[1] {
				ctx.rcExpr(rc, kids[j], &s.loopBody)
			} else {
				ctx.rcExpr(rc, kids[j], &tail)
			}
		}
		s.headerAt = len(s.loopBody)
		if len(kids) > 0 {
			ctx.rcStmt(rc, body, &s.loopBody)
		}
		s.tailAt = len(s.loopBody)
		s.loopBody = append(s.loopBody, tail...)
		*outp = append(*outp, s)
	case 225:
		s := &stmt{line: line, kind: stLoop}
		for j := range len(kids) - 1 {
			ctx.rcExpr(rc, kids[j], outp)
		}
		if len(kids) > 0 {
			ctx.rcStmt(rc, kids[len(kids)-1], &s.loopBody)
		}
		s.tailAt = len(s.loopBody)
		*outp = append(*outp, s)
	case 206:
		i := 0
		if len(kids) >= 3 && slices.Contains([]int{231, 9}, int(clang.Clang_getCursorKind(kids[0]))) {
			ctx.rcExpr(rc, kids[0], outp)
			i = 1
		}
		if i < len(kids) {
			ctx.rcExpr(rc, kids[i], outp)
		}
		s := &stmt{line: line, kind: stSwitch}
		if i+1 < len(kids) {
			var items []tLabelIsDefaultStmt
			var t2_ []clang.CXCursor
			if clang.Clang_getCursorKind(kids[len(kids)-1]) == 202 {
				t2_ = collectChildren(kids[len(kids)-1])
			} else {
				t2_ = []clang.CXCursor{kids[len(kids)-1]}
			}
			for _, ch := range t2_ {
				rcSwitchItems(ch, &items)
			}
			for j := range len(items) {
				if !items[j].label {
					continue
				}
				if items[j].isDefault {
					s.hasDefault = true
				}
				if j+1 < len(items) && items[j+1].label {
					continue
				}
				var body []*stmt
				for m, end_ := j+1, len(items); m < end_; m++ {
					if !items[m].label {
						ctx.rcStmt(rc, items[m].stmt, &body)
					}
				}
				s.cases = append(s.cases, slices.Clone(body))
			}
		}
		*outp = append(*outp, s)
	case 201:
		incl(&rc.labelsSeen, clang.Spelling(c))
		*outp = append(*outp, &stmt{line: line, kind: stLabel, labelName: clang.Spelling(c)})
		for _, ch := range kids {
			ctx.rcStmt(rc, ch, outp)
		}
	case 210:
		tgt := clang.Spelling(clang.Clang_getCursorReferenced(c))
		if len(tgt) == 0 || has(rc.labelsSeen, tgt) {
			*outp = append(*outp, rcEmit(rc, 10, line, "a backward `goto` is not followed by the reference-count pass", "", "", "", "", 0))
		}
		*outp = append(*outp, &stmt{line: line, kind: stInstr, ik: ikGoto, a: tgt})
	case 211:
		*outp = append(*outp, rcEmit(rc, 10, line, "a computed `goto` is not followed", "", "", "", "", 0))
		*outp = append(*outp, &stmt{line: line, kind: stInstr, ik: ikReturn})
	case 213:
		*outp = append(*outp, &stmt{line: line, kind: stInstr, ik: ikBreak})
	case 212:
		*outp = append(*outp, &stmt{line: line, kind: stInstr, ik: ikContinue})
	case 214:
		if len(kids) == 1 && len(ctx.rcCountedExpr(kids[0])) > 0 {
			v := ctx.rcValue(rc, kids[0], outp)
			switch v.kind {
			case rdVar, rdSlot:
				if rc.fnOwns {
					*outp = append(*outp, rcEmit(rc, 3, line, v.disp, v.key, "", "", "", 2))
				} else {
					*outp = append(*outp, rcEmit(rc, 4, line, v.disp, v.key, "returned", "", "", 0))
				}
			case rdUnowned, rdRaw:
				if rc.fnOwns {
					key := "\x02t" + strconv.Itoa(clang.StartOffset(kids[0]))
					var t3_ int
					if v.kind == rdRaw {
						t3_ = 2
					} else {
						t3_ = 3
					}
					*outp = append(*outp, rcEmit(rc, 1, line, v.disp, key, "", "", "", t3_))
					*outp = append(*outp, rcEmit(rc, 3, line, v.disp, key, "", "", "", 2))
				}
			default:
			}
		} else {
			for _, ch := range kids {
				ctx.rcExpr(rc, ch, outp)
			}
			if len(kids) == 1 {
				for _, t := range rcIdentTokens(ctx.cursorTokens(kids[0])) {
					if has(rc.scoped, t) {
						*outp = append(*outp, rcEmit(rc, 14, line, t, "", "", "", "", 0))
					}
				}
			}
		}
		*outp = append(*outp, &stmt{line: line, kind: stInstr, ik: ikReturn})
	default:
		ctx.rcExpr(rc, c, outp)
	}
}

func (ctx *fnCtx) rcCollectVars(rc *rcFn, c clang.CXCursor) {
	k := clang.Clang_getCursorKind(c)
	if int(k) == 9 || int(k) == 10 {
		tn := ctx.rcTypeName(clang.Clang_getCursorType(c))
		if len(tn) > 0 && (k == 10 || has(ctx.uqLocals, clang.Usr(c))) {
			put(&rc.vars, clang.Usr(c), tn)
			put(&rc.names, clang.Spelling(c), clang.Usr(c))
		}
	}
	if k == 144 {
		return
	}
	for _, ch := range collectChildren(c) {
		ctx.rcCollectVars(rc, ch)
	}
}

func rcStripped(stmts []*stmt, keys set[string]) (result []*stmt) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if slices.Contains([]instrKind{ikAlloc, ikCopy, ikRealloc, ikInterior, ikUse, ikFree, ikMove, ikAdopt, ikNullable, ikNonNull, ikDeref, ikObligation, ikBorrow, ikUnaccountedFree, ikIncomingPtr, ikMaybeFreedResult, ikSetNull, ikRebind, ikEscape, ikEscapeCall, ikEscapeCallFrees, ikFieldBaseEscape, ikMustUse}, s.ik) && (has(keys, s.aKey) || s.ik == ikCopy && has(keys, s.bKey)) {
				continue
			}
			if s.ik == ikReturn && has(keys, s.aKey) {
				c := &stmt{line: s.line, kind: stInstr}
				*c = cloneStmt(*s)
				c.a = ""
				c.aKey = ""
				result = append(result, c)
			} else {
				result = append(result, s)
			}
		case stIf:
			c := &stmt{line: s.line, kind: stIf}
			*c = cloneStmt(*s)
			c.thenBody = rcStripped(s.thenBody, keys)
			c.elseBody = rcStripped(s.elseBody, keys)
			if has(keys, c.condKey) {
				c.condKey = ""
			}
			result = append(result, c)
		case stLoop:
			c := &stmt{line: s.line, kind: stLoop}
			*c = cloneStmt(*s)
			c.loopBody = rcStripped(s.loopBody, keys)
			before := 0
			for i := range min(s.headerAt, len(s.loopBody)) {
				h := s.loopBody[i]
				if h.kind == stInstr && slices.Contains([]instrKind{ikAlloc, ikCopy, ikRealloc, ikInterior, ikUse, ikFree, ikMove, ikAdopt, ikNullable, ikNonNull, ikDeref, ikObligation, ikBorrow, ikUnaccountedFree, ikIncomingPtr, ikMaybeFreedResult, ikSetNull, ikRebind, ikEscape, ikEscapeCall, ikEscapeCallFrees, ikFieldBaseEscape, ikMustUse}, h.ik) && has(keys, h.aKey) {
					before++
				}
			}
			c.headerAt = s.headerAt - before
			result = append(result, c)
		case stSwitch:
			c := &stmt{line: s.line, kind: stSwitch}
			*c = cloneStmt(*s)
			c.cases = [][]*stmt{}
			for _, body := range s.cases {
				c.cases = append(c.cases, rcStripped(body, keys))
			}
			result = append(result, c)
		case stTry:
			c := &stmt{line: s.line, kind: stTry}
			*c = cloneStmt(*s)
			c.tryBody = rcStripped(s.tryBody, keys)
			c.handlers = [][]*stmt{}
			for _, h := range s.handlers {
				c.handlers = append(c.handlers, rcStripped(h, keys))
			}
			result = append(result, c)
		case stLabel:
			result = append(result, s)
		}
	}
	return result
}

func rcDischarge(stmts *[]*stmt, line int, thenNonZero bool, held []tKeyDisp) (result bool) {
	for _, s := range *stmts {
		switch s.kind {
		case stIf:
			if s.line == line {
				var moves []*stmt
				for _, h := range held {
					moves = append(moves, emit(ikMove, line, h.disp, "", 0, h.key, "", 0, "", 0))
				}
				if thenNonZero {
					s.thenBody = slices.Concat(moves, s.thenBody)
				} else {
					s.elseBody = slices.Concat(moves, s.elseBody)
				}
				return true
			}
			if rcDischarge(&s.thenBody, line, thenNonZero, held) {
				return true
			}
			if rcDischarge(&s.elseBody, line, thenNonZero, held) {
				return true
			}
		case stLoop:
			if rcDischarge(&s.loopBody, line, thenNonZero, held) {
				return true
			}
		default:
		}
	}
	return result
}

func (ctx *fnCtx) rcLower(fnCur clang.CXCursor, body clang.CXCursor, fn *func_) {
	ctx.rcKeep = set[string]{}
	ctx.rcStrip = set[string]{}
	ctx.rcZeroIfs = []tLineThenNonZero{}
	if len(ctx.prog.counted) == 0 {
		return
	}
	rc := rcFn{}
	for _, p := range collectChildren(fnCur) {
		if clang.Clang_getCursorKind(p) == 10 {
			ctx.rcCollectVars(&rc, p)
		}
	}
	ctx.rcCollectVars(&rc, body)
	name := clang.Spelling(fnCur)
	var cls string
	if slices.Contains([]int{21, 24, 25}, int(clang.Clang_getCursorKind(fnCur))) {
		cls = clang.Spelling(clang.Clang_getCursorSemanticParent(fnCur))
	} else {
		cls = ""
	}
	if has(ctx.prog.counted, cls) {
		put(&rc.vars, "this", cls)
		fn.countParams = append(fn.countParams, tKeyDispTakes{"this", "this", false})
	}
	for _, tn := range sortedKeys(ctx.prog.counted) {
		d := ctx.prog.counted[tn]
		var role int
		if name == d.retain {
			role = 1
		} else if name == d.release {
			role = 2
		} else if name == d.destroy {
			role = 3
		} else {
			role = 0
		}
		if role == 0 {
			continue
		}
		if cls == tn {
			rc.role = role
			rc.subject = "this"
			rc.countField = d.count
			fn.countRole = role
			fn.countSubject = tKeyDisp{"this", "this"}
			break
		}
		for _, p := range collectChildren(fnCur) {
			if clang.Clang_getCursorKind(p) == 10 && rc.vars[clang.Usr(p)] == tn {
				rc.role = role
				rc.subject = clang.Usr(p)
				rc.countField = d.count
				fn.countRole = role
				fn.countSubject = tKeyDisp{clang.Usr(p), clang.Spelling(p)}
				break
			}
		}
		if rc.role == 0 {
			fn.countRole = role
		}
	}
	for _, key := range []string{name, qualName(fnCur)} {
		if len(key) > 0 && has(ctx.returnContracts, key) && ctx.returnContracts[key].kind == rcOwned {
			rc.fnOwns = true
		}
	}
	for _, sig := range ctx.funcSigs {
		if sig.hasBody {
			incl(&rc.bodies, sig.name)
		}
	}
	var events []*stmt
	pos := 0
	for _, p := range collectChildren(fnCur) {
		if clang.Clang_getCursorKind(p) != 10 {
			continue
		}
		if has(rc.vars, clang.Usr(p)) {
			fn.countParams = append(fn.countParams, tKeyDispTakes{clang.Usr(p), clang.Spelling(p), ctx.rcCalleeTakes(name, pos) == 2})
		}
		for _, el3_ := range get(ctx.ownsOut, name, []tIdxAccessor{}) {
			idx := el3_.idx
			if idx == pos {
				events = append(events, rcEmit(&rc, 13, clang.StartLine(fnCur), clang.Spelling(p), "", "", "", "", 0))
			}
		}
		pos++
	}
	rc.any = false
	for _, ch := range collectChildren(body) {
		ctx.rcStmt(&rc, ch, &events)
	}
	if clang.Clang_getCursorKind(fnCur) == 25 && !has(ctx.prog.counted, cls) {
		var places []string
		ctx.rcHeldPlaces(clang.Clang_getCursorType(clang.Clang_getCursorSemanticParent(fnCur)), []string{}, &places, 0)
		for _, p := range places {
			fn.countEnded = append(fn.countEnded, []string{p, strings.Join([]string{"this", "->", p}, rcTokSep)})
		}
		if len(places) > 0 {
			rc.any = true
		}
	}
	if !rc.any && fn.countRole == 0 && len(fn.countParams) == 0 {
		return
	}
	fn.countBody = slices.Clone(events)
	fn.countScoped = maps.Clone(rc.scoped)
	fn.countEnd = clang.EndLine(body)
	fn.countTypes = maps.Clone(rc.types)
	for _, key := range sortedKeys(rc.vars) {
		tn := rc.vars[key]
		put(&fn.countTypes, key, tn)
	}
	for _, key := range sortedKeys(rc.vars) {
		tn := rc.vars[key]
		_ = tn
		if has(rc.rawVars, key) || slices.Contains([]int{2, 3}, rc.role) && key == rc.subject {
			incl(&ctx.rcKeep, key)
		} else {
			incl(&ctx.rcStrip, key)
		}
	}
	for _, key := range sortedKeys(rc.slotKeys) {
		incl(&ctx.rcStrip, key)
	}
	if rc.role == 2 {
		ctx.rcZeroIfs = slices.Clone(rc.zeroIfs)
	}
}

func (ctx *fnCtx) rcFinish(fn *func_) {
	if len(ctx.rcStrip) > 0 {
		fn.body = rcStripped(fn.body, ctx.rcStrip)
	}
	for _, z := range ctx.rcZeroIfs {
		rcDischarge(&fn.body, z.line, z.thenNonZero, fn.freesParams)
	}
}

func (ctx *fnCtx) rcSkipsArgument(arg clang.CXCursor) bool {
	if len(ctx.prog.counted) == 0 || len(ctx.rcCountedExpr(arg)) == 0 {
		return false
	}
	u := refStrip(arg)
	return !(clang.Clang_getCursorKind(u) == 101 && has(ctx.rcKeep, clang.ReferencedUsr(u)))
}
