package x86

import (
	"errors"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// fakeTable knows a few instructions, and of those only where they go. It keeps the forms it is asked for.
type fakeTable struct {
	any   bool // every mnemonic is known
	forms []asm.Form
}

var fakeKnown = set(`mov add sub lea inc dec xor cmp test push pop nop ret call jmp je jne loop ud2 syscall movs stos
	cmpxchg xadd vaddps vaddpd vpgatherdd fadd bsf enter movabs shl set ccmp`)

func (t *fakeTable) Effects(f asm.Form) (asm.Effects, error) {
	t.forms = append(t.forms, f)
	m := f.Mnemonic
	if !t.any && !fakeKnown[m] && !(m != "" && strings.Contains("bwlqd", m[len(m)-1:]) && fakeKnown[m[:len(m)-1]]) {
		return asm.Effects{}, errors.New("instruction that is not known")
	}
	var e asm.Effects
	for _, o := range f.Operands {
		if o.Kind == asm.OperandTarget {
			e.Dest = o.Dest
			e.Flow = asm.Branch
			if strings.HasPrefix(m, "jmp") {
				e.Flow = asm.Jump
			} else if strings.HasPrefix(m, "call") {
				e.Flow = asm.Call
			}
		}
	}
	return e, nil
}

var linux = asm.Target{Arch: asm.X8664, OS: asm.Linux}

func readForms(text string, d asm.Dialect, bound ...asm.Binding) ([]asm.Form, *asm.Program, error) {
	t := &fakeTable{any: true}
	p, err := New(t).Read(asm.Source{Text: text, Line: 1, Target: linux, Dialect: d, Bound: bound})
	return t.forms, p, err
}

// template puts Placeholder where a GCC template has %0 or %w0, and % for %%.
func template(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if s[i] == '%' || s[i] == '{' || s[i] == '}' {
			b.WriteByte(s[i])
			continue
		}
		modifier := ""
		if !isDigit(s[i]) {
			modifier = s[i : i+1]
			i++
		}
		b.WriteString(asm.Placeholder(int(s[i]-'0'), modifier))
	}
	return b.String()
}
