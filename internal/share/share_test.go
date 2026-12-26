package share

import (
	"testing"

	"github.com/puffball1567/koichiro/internal/ir"
)

func frees(symbol, effect string) ir.DeclaredContract {
	return ir.DeclaredContract{Symbol: symbol, External: true, Effect: effect, Param: "p", At: "$1"}
}

func TestMissing(t *testing.T) {
	const f, g = "c:@F@f", "c:@F@g"
	static, unnamed := frees(f, "@frees"), frees("", "@frees")
	static.External = false
	for _, c := range []struct {
		name          string
		declared, own []ir.DeclaredContract
		prototypes    []string
		want          int
	}{
		{"for a prototype that says nothing", []ir.DeclaredContract{frees(f, "@frees")}, nil, []string{f}, 1},
		{"not for a function the file does not know", []ir.DeclaredContract{frees(f, "@frees")}, nil, []string{g}, 0},
		{"not where the file says it itself", []ir.DeclaredContract{frees(f, "@frees")},
			[]ir.DeclaredContract{frees(f, "@borrows")}, []string{f}, 0},
		{"once", []ir.DeclaredContract{frees(f, "@frees"), frees(f, "@frees")}, nil, []string{f}, 1},
		{"neither of two that disagree, nor a third",
			[]ir.DeclaredContract{frees(f, "@frees"), frees(f, "@borrows"), frees(f, "@frees")}, nil, []string{f}, 0},
		{"not of a static function", []ir.DeclaredContract{static, unnamed}, nil, []string{f, ""}, 0},
	} {
		var p Pool
		for _, d := range c.declared {
			p.Add([]ir.DeclaredContract{d}, nil, nil, nil)
		}
		if got := p.Missing(c.own, nil, c.prototypes); len(got.Contracts) != c.want {
			t.Errorf("%s: %+v", c.name, got.Contracts)
		}
	}
}

func TestFunctionsOfADescription(t *testing.T) {
	var p Pool
	p.Add(nil, nil, []string{"drop", "drop"}, []Function{
		{Name: "make", OwnsReturn: true},
		{Name: "hidden", IsStatic: true, OwnsReturn: true},
	})
	got := p.Missing(nil, nil, []string{CSymbol("make"), CSymbol("hidden")})
	if len(got.Contracts) != 1 || got.Contracts[0].Effect != "@owns" || got.Contracts[0].Symbol != CSymbol("make") {
		t.Errorf("%+v", got.Contracts)
	}
	if len(got.DeepFrees) != 1 || got.Empty() {
		t.Errorf("%+v", got)
	}
}

func TestFamilies(t *testing.T) {
	var p Pool
	family := ir.Resource{Name: "m", Alloc: []string{"take", "other"}, Free: []string{"give"}}
	p.Add(nil, []ir.Resource{family, {Name: "no allocator", Free: []string{"give"}}}, nil, nil)
	p.Add(nil, []ir.Resource{family}, nil, nil)
	got := p.Missing(nil, nil, []string{CSymbol("take")}).Families
	if len(got) != 1 || len(got[0].Alloc) != 1 || got[0].Alloc[0] != "take" {
		t.Errorf("%+v", got)
	}
	if got := p.Missing(nil, []ir.Resource{{Alloc: []string{"take"}}}, []string{CSymbol("take")}).Families; len(got) != 0 {
		t.Errorf("the file has a family of its own: %+v", got)
	}
}
