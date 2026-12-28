package main

import (
	"encoding/hex"

	"github.com/puffball1567/koichiro/internal/asm"
)

func judgeStored(memory []asm.Access, o observation, p plan, arch asm.Arch, find func(Kind, string, ...any), note func(string, ...any)) {
	place := map[asm.Reg]int{}
	for i, r := range p.traced {
		place[r] = i
	}
	for _, a := range memory {
		if len(a.Stored) == 0 {
			continue
		}
		checked := 0
		for _, t := range o.Trace {
			for n, w := range p.windows {
				if w.base != a.Mem.Base || w.index != index(arch, a.Mem) || n >= len(t.After) {
					continue
				}
				before, _ := hex.DecodeString(t.Memory[n])
				after, _ := hex.DecodeString(t.After[n])
				at := int(a.Mem.Disp) - w.lo
				var want []byte
				ok := true
				for _, s := range a.Stored {
					reg := func(r asm.Reg) (mask, bool) {
						if r == asm.NoReg {
							return mask{}, true
						}
						i, ok := place[r]
						if !ok || i >= len(t.In) {
							return mask{}, false
						}
						return decode(t.In[i]), true
					}
					var bytes mask
					if s.From.Kind == asm.ExprReg && s.From.Const == 0 {
						bytes, ok = reg(s.From.Reg)
					} else {
						v, good := evaluate(s.From, p, nil, func(r asm.Reg) (uint64, bool) { m, ok := reg(r); return part(m, 0), ok })
						ok = good
						for b := range bytes {
							bytes[b] = byte(int64(v) >> min(8*b, 63))
						}
					}
					want = append(want, bytes[:s.Bytes]...)
				}
				if !ok || at < 0 || at+len(want) > len(after) {
					continue
				}
				checked++
				got := string(after[at : at+len(want)])
				if got != string(want) && !(a.Maybe && string(after) == string(before)) {
					find("a store has another content", "%s: %x, not %x", address(arch, w), got, want)
				}
			}
		}
		if checked == 0 {
			note("the content of a store could not be compared")
		} else {
			note("the content of a store was compared")
		}
	}
}
