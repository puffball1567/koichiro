package cfront

import ()

// Null-safety decl markers: `@nullable` / `@nonnull` tag a declaration's line so
// the lowering emits the matching null-state instruction. A self-contained
// decl-marker plugin — it writes straight into the generic declMarkers store, so
// the engine consumes it generically (no per-annotation field or case).
func nullable(ctx *declared, a annArgs) {
	put(&ctx.declMarkers, a.line, ikNullable)
}

func nonnull(ctx *declared, a annArgs) {
	put(&ctx.declMarkers, a.line, ikNonNull)
}

func registerNullSafety() {
	registerCollector("@nullable", nullable)
	registerCollector("@nonnull", nonnull)
}
