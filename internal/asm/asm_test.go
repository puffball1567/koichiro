package asm

import "testing"

func TestTargetOf(t *testing.T) {
	for triple, want := range map[string]Target{
		"x86_64-pc-linux-gnu": {X8664, Linux}, "aarch64-unknown-linux-gnu": {ARM64, Linux},
		"arm64-apple-macosx15.0.0": {ARM64, Darwin}, "x86_64-apple-darwin24": {X8664, Darwin},
		"x86_64-pc-windows-msvc": {X8664, Windows}, "aarch64-pc-windows-msvc": {ARM64, Windows},
		"x86_64-w64-mingw32": {X8664, Windows}, "x86_64-linux-gnux32": {}, "riscv64-linux-gnu": {}, "": {},
	} {
		if got, ok := TargetOf(triple); got != want || ok != (want != Target{}) {
			t.Errorf("%q: %v %v, want %v", triple, got, ok, want)
		}
	}
}

func TestPlaceholder(t *testing.T) {
	n, modifier, rest, ok := CutPlaceholder(Placeholder(12, "w") + ", 1")
	if n != 12 || modifier != "w" || rest != ", 1" || !ok {
		t.Error(n, modifier, rest, ok)
	}
	if _, _, rest, ok := CutPlaceholder("%0"); ok || rest != "%0" {
		t.Error("not a placeholder")
	}
}
