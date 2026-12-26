package strip

import "testing"

func TestAnnotations(t *testing.T) {
	for _, c := range []struct {
		src, want string
		removed   int
	}{
		{"int a; // @unsafe\nint b;\n", "int a;\nint b;\n", 1},
		{"int a;\n  // @frees(p)\nvoid f(int *p);\n", "int a;\nvoid f(int *p);\n", 1},
		{"/* @mem m {\n   free: free } */\nint a;", "int a;", 1},
		{"f(/* @borrows(p) */ x);", "f( x);", 1},
		{"f(a, /* @move */ x);", "f(a, x);", 1},
		{"int a; /* @unsafe */  \nint b;", "int a;\nint b;", 1},
		{"// @owns", "", 1},
		{"// prose about @frees\nint a; /* @unknown */\n", "// prose about @frees\nint a; /* @unknown */\n", 0},
		{`char *s = "// @owns \" /* @owns */"; char c = '"'; // @unsafe`, `char *s = "// @owns \" /* @owns */"; char c = '"';`, 1},
		{"/* @mem", "", 1},
		{"/* @owns */ /* @frees(p) */\nint a;", "\nint a;", 2},
	} {
		got, removed := Annotations(c.src)
		if got != c.want || removed != c.removed {
			t.Errorf("%q: got %q and %d, want %q and %d", c.src, got, removed, c.want, c.removed)
		}
	}
}
