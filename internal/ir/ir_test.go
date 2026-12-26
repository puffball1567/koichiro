package ir

import (
	"slices"
	"testing"
)

func TestStoredPointer(t *testing.T) {
	seen := map[ID]bool{}
	for _, tokens := range [][]string{{"s", ".", "f"}, {"s", ".f"}, {"s.f"}, {""}, {"", ""}} {
		id := StoredPointer(tokens)
		if got, ok := id.Tokens(); !ok || !slices.Equal(got, tokens) {
			t.Errorf("%q came back as %q, %v", tokens, got, ok)
		}
		if seen[id] {
			t.Errorf("%q has the identity of another pointer", tokens)
		}
		seen[id] = true
	}
	if tokens, ok := ID("p").Tokens(); ok {
		t.Errorf("a variable has the tokens %q", tokens)
	}
}
