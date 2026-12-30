package cfront

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/clang"
)

const (
	ckGCCAsmStmt = 215
	ckMSAsmStmt  = 229
)

// The constructs the engine has a message of its own for. A reason can follow after a colon.
const (
	inlineAssembly = "inline assembly"
	asmLabelled    = "asm label"
)

func (ctx *fnCtx) lowerAssembly(c clang.CXCursor, outp *[]*stmt) {
	incl(&ctx.asmSeen, seenKey(c))
	if !ctx.asmHasEffects(c) {
		return
	}
	if ctx.readsAssembly() {
		ctx.followAssembly(c, outp)
	} else {
		*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(c), inlineAssembly, "", 0, "", "", 0, "", 0))
	}
}

// unplacedAssembly reports the assembly in a function body that the lowering came past at no point
// of the flow, such as that in the size of an array type.
func (ctx *fnCtx) unplacedAssembly(c clang.CXCursor, outp *[]*stmt) {
	at := clang.StartOffset(c)
	for _, dead := range ctx.deadRanges {
		if at >= dead.first && at < dead.last {
			return
		}
	}
	if kind := clang.Clang_getCursorKind(c); kind == ckGCCAsmStmt || kind == ckMSAsmStmt {
		if !has(ctx.asmSeen, seenKey(c)) && ctx.asmHasEffects(c) {
			what := inlineAssembly
			if ctx.readsAssembly() {
				what += ": it is in an expression, where the order of what happens is not followed"
			}
			*outp = append(*outp, emit(ikUnsupportedConstruct, clang.StartLine(c), what, "", 0, "", "", 0, "", 0))
		}
		return
	}
	for _, child := range collectChildren(c) {
		ctx.unplacedAssembly(child, outp)
	}
}

// asmHasEffects reports whether an assembly statement can do something the checks have to know. Its
// instructions are not read, and what it declares about them is not checked by the compiler either.
// So it has none only where there is no operand and no instruction but nop, as in a compiler barrier.
func (ctx *fnCtx) asmHasEffects(c clang.CXCursor) bool {
	if clang.Clang_getCursorKind(c) != ckGCCAsmStmt || len(collectChildren(c)) > 0 {
		return true
	}
	tokens := ctx.cursorTokens(c)
	if len(tokens) == 0 || !slices.Contains([]string{"asm", "__asm", "__asm__"}, tokens[0]) {
		return true // comes from a macro: the statement is not in the source at this place
	}
	open := slices.Index(tokens, "(")
	if open < 0 || slices.Contains(tokens[:open], "goto") {
		return true
	}
	for _, token := range tokens[open+1:] {
		if token == ":" || token == "::" || token == ")" {
			return false
		}
		if token != `""` && token != `"nop"` {
			return true
		}
	}
	return true
}

// asmVariables gives the variables that are operands of an asm statement, or parts of one. Each may be
// written by it.
func asmVariables(c clang.CXCursor) (keys []string) {
	if k := clang.Clang_getCursorKind(c); k != ckGCCAsmStmt && k != ckMSAsmStmt {
		return nil
	}
	var walk func(c clang.CXCursor)
	walk = func(c clang.CXCursor) {
		if clang.Clang_getCursorKind(c) == clang.CkDeclRefExpr {
			keys = append(keys, clang.ReferencedUsr(c))
		}
		for _, kid := range collectChildren(c) {
			walk(kid)
		}
	}
	walk(c)
	return keys
}
