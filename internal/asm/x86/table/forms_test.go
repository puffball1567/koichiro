package table

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
	"github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

// Every form of the tables can be written and is then found, and what it writes is in its effects.
func TestEveryForm(t *testing.T) {
	refused, silent, total := map[string]bool{}, map[string]bool{}, 0
	for name, list := range parsed().names {
		for _, i := range list {
			f := parsed().forms[i]
			total++
			text := sample(name, f, choice{})
			e, err := New().Effects(text)
			if err != nil {
				refused[name] = true
				if !outside[name] && !((name == "enter" || name == "leave") && f.size == 16) &&
					!strings.Contains(err.Error(), "assemblers differ") {
					t.Errorf("%s %s: %v", name, strings.Split(forms, "\n")[i], err)
				}
				continue
			}
			var loads, stores bool
			for _, a := range e.Memory {
				loads, stores = loads || a.Read, stores || a.Write
				if a.Bytes == 0 && !a.Maybe && !a.Mem.Unknown && !strings.HasPrefix(name, "xsave") && !strings.HasPrefix(name, "xrstor") {
					t.Errorf("%s: an access without a size", name)
				}
			}
			if len(e.Writes)+len(e.Memory) == 0 && !e.WritesFlags && !e.System && e.Flow == asm.Next {
				silent[name] = true
			}
			hint := f.tags["hint"] || f.tags["nop"] || strings.Contains(name, "pf0") || strings.Contains(name, "pf1")
			for _, o := range f.operands {
				if (o.kind == memory || o.kind == vectorMemory) && !hint && !stops[name] &&
					(o.access&read != 0 && !loads && name != "invlpg" || o.access&write != 0 && !stores) {
					t.Errorf("%s: an access to memory is missing: %s", name, show(e))
				}
			}
			for i, o := range text.Operands {
				if o.Kind != asm.OperandReg || i != 0 || f.tags["nop"] {
					continue
				}
				writes := slices.ContainsFunc(e.Writes, func(u asm.RegUse) bool { return u.Reg == o.Reg.Reg || u.Reg == reg.Other })
				if first := f.operands[slices.IndexFunc(f.operands, func(o operand) bool { return !o.hidden })]; first.access&write != 0 && !writes {
					t.Errorf("%s: the destination is not written: %s", name, show(e))
				}
			}
		}
	}
	t.Logf("%d mnemonics, %d forms, %d different", len(parsed().names), total, len(parsed().forms))
	for n := range outside {
		if !refused[n] {
			t.Errorf("%s is not refused", n)
		}
	}
	// The instructions that do nothing but read registers: each has been looked at.
	want := strings.Fields(`bndcl bndcn bndcu cldemote endbr32 endbr64 fcom fdisi8087 feni8087 fnop fsetpm287 fucom fwait ibhf lfence mfence
		nop pause prefetch prefetchit0 prefetchit1 prefetchnta prefetchrst2 prefetcht0 prefetcht1 prefetcht2 prefetchw
		prefetchwt1 serialize sfence xend`)
	var got []string
	for n := range silent {
		got = append(got, n)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("without an effect:\n got %v\nwant %v", got, want)
	}
}
