package cfront

import (
	"slices"
	"testing"

	annotations "github.com/puffball1567/koichiro/internal/strip"
)

// What is stripped is what is recognised.
func TestDirectives(t *testing.T) {
	if known := sortedKeys(allKoichiroDirectives()); !slices.Equal(known, annotations.Directives) {
		t.Errorf("the front end knows\n%q\nand strip removes\n%q", known, annotations.Directives)
	}
}
