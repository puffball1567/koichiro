package cfront

import (
	"slices"

	"github.com/puffball1567/koichiro/internal/clang"
)

// The comments of a C / C++ translation unit, handed to the annotation reader.

// Process one file's comment tokens.
func (ctx *fnCtx) scanCommentTokens(toks []clang.CXToken, n uint32) {
	arr := toks
	for i := range int(n) {
		if clang.Clang_getTokenKind(arr[i]) != clang.TkComment {
			continue
		}
		loc := clang.Clang_getTokenLocation(ctx.tu, arr[i])
		readAnnotations(&ctx.declared, commentBody(clang.Clang_getTokenSpelling(ctx.tu, arr[i])), clang.FileOf(loc), clang.LineOf(loc), clang.OffsetOf(clang.Clang_getRangeEnd(clang.Clang_getTokenExtent(ctx.tu, arr[i]))))
	}
}

// Forget the annotations recorded by line alone.
func (ctx *fnCtx) dropLineAnnotations() {
	ctx.moveLines = []int{}
	clear(ctx.copyLines)
	clear(ctx.drainLines)
	clear(ctx.declMarkers)
	clear(ctx.maintainsLines)
	clear(ctx.gotoNoreturnLines)
	clear(ctx.gotoFinallyLines)
	clear(ctx.gotoBackwardLines)
	clear(ctx.prog.quarantined)
	clear(ctx.prog.escapesLines)
	clear(ctx.prog.reallocLines)
}

// Scan every non-system source file in the TU — the main file AND included user
// headers — for annotations. Header prototypes' contracts (e.g. `@arena_alloc`)
// must be visible cross-file; tokenizing only the main file misses them, and
// libclang attaches only `///` / `/** */` doc comments to decls, not plain `//`.
func (ctx *fnCtx) collectAnnotations() {
	// idempotent: ensure annotation plugins are registered
	registerBuiltinAnnotations()
	files := set[string]{}
	for _, c := range collectChildren(clang.Clang_getTranslationUnitCursor(ctx.tu)) {
		loc := clang.Clang_getCursorLocation(c)
		if clang.Clang_Location_isInSystemHeader(loc) != 0 {
			continue
		}
		f := clang.FileOf(loc)
		if len(f) > 0 {
			incl(&files, f)
		}
	}
	// ... and every other file the TU includes. A file that DECLARES nothing has no cursor in
	// it, so the walk above never sees it — which silently ignored the declarations in a
	// project's annotation overlay (a comment-only header, force-included with `-include`).
	incState := tTuFiles{ctx.tu, &files}
	inclusion := func(included clang.CXFile, stack *clang.CXSourceLocation, stackLen uint32, client any) {

		if included == nil {
			return
		}
		st := client.(*tTuFiles)
		if clang.Clang_Location_isInSystemHeader(clang.Clang_getLocationForOffset(st.tu, included, 0)) != 0 {
			return
		}
		name := clang.FileName(included)
		if len(name) > 0 {
			incl(st.files, name)
		}
	}
	getInclusions(ctx.tu, inclusion, &incState)
	// Annotations that apply to the line they stand on are recorded by line alone, so they are kept
	// for the file analysed only: read from an included file they would act on whatever this file
	// has at the same line. That file is read last, after what the others left there is dropped.
	isAnalysed := func(ctx *fnCtx, path string) bool {

		// a file it includes, for itself
		if len(clang.SubjectFile) > 0 {
			return path == clang.SubjectFile
		}
		f := clang.Clang_getFile(ctx.tu, path)
		return !(f == nil) && clang.Clang_Location_isFromMainFile(clang.Clang_getLocationForOffset(ctx.tu, f, 0)) != 0
	}
	var ordered []string
	var own []string
	for _, path := range sortedKeys(files) {
		if isAnalysed(ctx, path) {
			own = append(own, path)
		} else {
			ordered = append(ordered, path)
		}
	}
	slices.Sort(ordered)
	for _, path := range slices.Concat(ordered, own) {
		if slices.Contains(own, path) {
			ctx.dropLineAnnotations()
		}
		cxfile := clang.Clang_getFile(ctx.tu, path)
		if cxfile == nil {
			continue
		}
		var size uint64
		clang.Clang_getFileContents(ctx.tu, cxfile, &size)
		if size == 0 {
			continue
		}
		rng := clang.Clang_getRange(clang.Clang_getLocationForOffset(ctx.tu, cxfile, 0), clang.Clang_getLocationForOffset(ctx.tu, cxfile, uint32(size)))
		var toks []clang.CXToken
		var n uint32
		tokenize(ctx.tu, rng, &toks, &n)
		ctx.scanCommentTokens(toks, n)
		if !slices.Contains(own, path) {
			put(&ctx.vouchedElsewhere, path, ctx.prog.quarantined)
			ctx.prog.quarantined = set[int]{}
			put(&ctx.memElsewhere, path, slices.Clone(ctx.memByLine))
			ctx.memByLine = []tF0F1{}
		}
		disposeTokens(ctx.tu, toks, n)
	}
}
