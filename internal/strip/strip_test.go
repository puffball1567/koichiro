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
		{"int a;\n// @koichiro\nint b;\n", "int a;\nint b;\n", 1},
		{"  // @frees(p)\n  free(p);\n", "  free(p);\n", 1},
		{"void rel(char *o) {   // @unsafe note\n  free(o);\n}\n", "void rel(char *o) {\n  free(o);\n}\n", 1},
		{"/* @counted_by(buf: len) */\nint sum(int *buf, int len);\n", "int sum(int *buf, int len);\n", 1},
		{"int x = f(/* @borrows(p) */ p);\n", "int x = f( p);\n", 1},
		{"int y = 1;  /* @invariant(y <= n) */\n", "int y = 1;\n", 1},
		{"const char *u = \"http://x//y\";\n// @spatial\n", "const char *u = \"http://x//y\";\n", 1},
		{"const char *u = \"/* not a comment */\"; // @unsafe\n", "const char *u = \"/* not a comment */\";\n", 1},
		{"char c = '\\\"'; // @unsafe\nint z;\n", "char c = '\\\"';\nint z;\n", 1},
		{"// this frees p\n// @frees(p)\nvoid rel(char*p);\n", "// this frees p\nvoid rel(char*p);\n", 1},
		{"int a;   //EXPECT LEAK\n//COV green=1\n// @koichiro\n", "int a;   //EXPECT LEAK\n//COV green=1\n", 1},
		{"// use @copy here when needed\nint a;\n", "// use @copy here when needed\nint a;\n", 0},
		{"// @threadsafe\nstruct S { int d; /* @guarded_by(lk) */ };\nvoid f(){} // @llm review\n", "struct S { int d; };\nvoid f(){}\n", 3},
		{"/* @arena R {\n   create: c, alloc: a, free: fr\n} */\nint main();\n", "int main();\n", 1},
		{"int a;\n// @koichiro", "int a;\n", 1},
		{"int a; // plain\n/* block */\n", "int a; // plain\n/* block */\n", 0},
	} {
		got, removed := Annotations(c.src)
		if got != c.want || removed != c.removed {
			t.Errorf("%q: got %q and %d, want %q and %d", c.src, got, removed, c.want, c.removed)
		}
		if again, more := Annotations(got); again != got || more != 0 {
			t.Errorf("%q: a second time removes %d and leaves %q", got, more, again)
		}
	}
}

func TestEveryKindOfAnnotation(t *testing.T) {
	for _, a := range []string{"@koichiro", "@spatial", "@threadsafe", "@initcheck", "@typecheck", "@frees", "@owns", "@borrows", "@arena", "@counted_by", "@invariant", "@variant", "@guarded_by", "@lock_class", "@calls", "@nullable", "@must_use", "@unsafe", "@lock_order", "@drains", "@list", "@contract"} {
		if got, removed := Annotations("// " + a + "\nint a;\n"); got != "int a;\n" || removed != 1 {
			t.Errorf("%s: got %q and %d", a, got, removed)
		}
	}
}
