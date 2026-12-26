package cfront

import ()

// Register every built-in annotation plugin. To add an annotation: create
// ann_<x>.go with a function register<X>, and call it here. Nothing else in the codebase changes.
func registerBuiltinAnnotations() {
	registerAdvisory()
	registerNullSafety()
	registerOwnership()
}
