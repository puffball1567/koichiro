package x86

import (
	"strings"
	"testing"

	"github.com/puffball1567/koichiro/internal/asm"
)

// FuzzRead wants no panic, no endless loop, and a Program that holds together.
func FuzzRead(f *testing.F) {
	for i, s := range []string{
		"lock; addl %0, %1 # x", "1: dec %%ecx; jne 1b; jmp 2f; 2:", "mov 8(%0,%q5,%c9), %5", "jmp %l4",
		"mov eax, dword ptr fs:[rax+rbx*4+8]", "mov %5, [rip+%c3]", ".rept 3; .if 1 > 0; nop; .else; .endif; .endr",
		".pushsection .smp_locks,\"a\"; .long 1f - .; .popsection; 1: nop", ".set N, 5; mov $N*(2+'a'), %%eax",
		"__asm { mov eax, 0ffh ; c\n x: jmp X }", "f PROC\n mov al, byte ptr %1[rcx]\nf ENDP", ".data\nx db 1 dup(?)\n.code\ncall x",
		"vaddps {rn-sae}, %%zmm1, %%zmm2, %%zmm3%{%%k1%}%{z%}", "ccmpb {dfv=of,cf} %%rax, %%rbx", "call thunk_%V5; add%z1 $1, %1",
		"nop /* x \n */ // y", ".intel_syntax noprefix; mov rax, offset flat:foo; .att_syntax", "mov eax, foo[rax*2][rbx]-4",
	} {
		f.Add(template(s), byte(i%3))
	}
	f.Add("mov (\u27e810:q\u27e9), \u27e80:\u27e9; movups \u27e812:x\u27e9, \u27e811:\u27e9", byte(0))
	for i, s := range []string{"\u27e8", "\u27e80:", "\u27e89:V\u27e9", "'", "\"", "$'", "st(", "{", "a:", "}", "[[", "mov $" + strings.Repeat("(", 200)} {
		f.Add(s, byte(i%3))
	}
	f.Fuzz(func(t *testing.T, text string, which byte) {
		d := []asm.Dialect{asm.ATT, asm.Intel, asm.MASM}[which%3]
		os := []asm.OS{asm.Linux, asm.Darwin, asm.Windows}[which/3%3]
		table := &fakeTable{any: true}
		p, err := New(table).Read(asm.Source{Text: text, Line: 1, Dialect: d, Bound: testBound,
			Target: asm.Target{Arch: asm.X8664, OS: os}})
		if err != nil {
			if e, ok := err.(*asm.Error); !ok || e.Reason == "" || e.Line < 1 || e.Line > 1+strings.Count(text, "\n") {
				t.Fatalf("error %#v", err)
			}
			return
		}
		for name, at := range p.Labels {
			if at < 0 || at > len(p.Insts) {
				t.Fatalf("label %s at %d of %d", name, at, len(p.Insts))
			}
		}
		for _, form := range table.forms {
			if form.Mnemonic == "" || form.Line < 1 {
				t.Fatalf("form %#v", form)
			}
			for _, o := range form.Operands {
				if o.Kind == 0 || o.Kind == asm.OperandReg && (o.Reg.Reg == 0 || o.Reg.Bits == 0) ||
					o.Kind == asm.OperandTarget && o.Dest == (asm.Dest{}) || o.Mem.Index != 0 && o.Mem.Scale == 0 {
					t.Fatalf("%s: operand %#v", form.Text, o)
				}
				if m := o.Mem; m.Bound > len(testBound) || m.Bound > 0 && testBound[m.Bound-1].Class != asm.InMemory {
					t.Fatalf("%s: operand %#v", form.Text, o)
				}
			}
		}
	})
}
