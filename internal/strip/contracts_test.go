package strip

import (
	"slices"
	"testing"
)

func TestContracts(t *testing.T) {
	for _, c := range []struct {
		body string
		want []string
	}{
		{"@owns", []string{"@owns"}},
		{"@owns @borrows(p)", []string{"@owns", "@borrows(p)"}},
		{"@owns, @borrows(p)", []string{"@owns", "@borrows(p)"}},
		{"@owns\n * @borrows(p)", []string{"@owns", "@borrows(p)"}},
		{"@borrows(a) @borrows(b) for the call", []string{"@borrows(a)", "@borrows(b) for the call"}},
		{"@frees(n)  @frees(n->name)  @frees (n->next)", []string{"@frees(n)", "@frees(n->name)", "@frees (n->next)"}},
		{"@longjmps_to(jmpbuf(p)) @borrows(p)", []string{"@longjmps_to(jmpbuf(p))", "@borrows(p)"}},
		{"@nothrow(operator*) @must_use", []string{"@nothrow(operator*)", "@must_use"}},
		{"@owns(*out) @borrows(p)", []string{"@owns(*out)", "@borrows(p)"}},
		// prose
		{"@borrows(a) and not @frees(a)", []string{"@borrows(a) and not @frees(a)"}},
		{"@borrows(a) @frees_later(a)", []string{"@borrows(a) @frees_later(a)"}},
		{"see @owns @borrows(p)", []string{"see @owns @borrows(p)"}},
		{"@borrows(a @frees(b)", []string{"@borrows(a @frees(b)"}},
		{"@mem heap { alloc: f, free: g } @owns", []string{"@mem heap { alloc: f, free: g } @owns"}},
		{"@borrows(a) @unsafe", []string{"@borrows(a) @unsafe"}},
		{"", []string{""}},
	} {
		if got := Contracts(c.body); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, not %q", c.body, got, c.want)
		}
	}
	for keyword := range contracts {
		if !slices.Contains(Directives, keyword) {
			t.Errorf("%s is no annotation", keyword)
		}
	}
}

func TestArgument(t *testing.T) {
	for body, want := range map[string]bool{"@owns(p)": true, "@owns (*p)": true, "@owns": false, "@owns, free it with (p)": false, "@owns the result (p)": false} {
		if got := Argument("@owns", body); got != want {
			t.Errorf("%q: %v", body, got)
		}
	}
	if !Argument("@borrows", "@borrows the buffer (p)") {
		t.Error("an annotation that needs an argument lost it")
	}
}
