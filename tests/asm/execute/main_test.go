package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/puffball1567/koichiro/internal/asm"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

func runOwn(t *testing.T, cases []Case) []Result {
	t.Helper()
	target, err := hostTarget()
	if err != nil {
		t.Skip(err)
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("there is no clang")
	}
	results, _, err := Run(cases, target, "clang")
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func host(t *testing.T) asm.Arch {
	target, err := hostTarget()
	if err != nil {
		t.Skip(err)
	}
	return target.Arch
}

// The right claims agree with the processor, and every wrong one is found.
func TestOwnCases(t *testing.T) {
	count := map[Status]int{}
	for _, r := range runOwn(t, ownCases(host(t))) {
		count[r.Status]++
		switch {
		case r.Status == NotAssembled || r.Status == NotRun:
			if r.Wrong != "" {
				t.Errorf("%s: %s: %s", r.Text, r.Status, r.Reason)
			}
		case r.Wrong == "" && r.Status == Fails:
			t.Errorf("%s: %v", r.Text, r.Findings)
		case r.Wrong != "" && r.Status != NotSupported && !r.caught():
			t.Errorf("%s: not found: %s; found: %v", r.Text, r.Wrong, r.Findings)
		}
	}
	t.Log(count)
	if count[Agrees] == 0 {
		t.Error("nothing ran")
	}
}

// drop returns the case without one of its claims, for each of them.
func drop(c Case) (list []Case, what []string) {
	add := func(name string, change func(*asm.Effects)) {
		one := c
		one.Effects.Reads = append([]asm.RegUse(nil), c.Effects.Reads...)
		one.Effects.Writes = append([]asm.RegUse(nil), c.Effects.Writes...)
		one.Effects.Memory = append([]asm.Access(nil), c.Effects.Memory...)
		one.Effects.Moves = nil
		change(&one.Effects)
		list, what = append(list, one), append(what, name)
	}
	for i, u := range c.Effects.Reads {
		add(fmt.Sprintf("read of register %d", u.Reg), func(e *asm.Effects) { e.Reads = append(e.Reads[:i], e.Reads[i+1:]...) })
	}
	for i, u := range c.Effects.Writes {
		add(fmt.Sprintf("write of register %d", u.Reg), func(e *asm.Effects) {
			e.Writes = append(e.Writes[:i], e.Writes[i+1:]...)
		})
	}
	for i := range c.Effects.Memory {
		add(fmt.Sprintf("access %d", i), func(e *asm.Effects) { e.Memory = append(e.Memory[:i], e.Memory[i+1:]...) })
	}
	if c.Effects.ReadsFlags {
		add("read of the flags", func(e *asm.Effects) { e.ReadsFlags = false })
	}
	if c.Effects.WritesFlags {
		add("write of the flags", func(e *asm.Effects) { e.WritesFlags = false })
	}
	return list, what
}

// Nearly every claim that is left out of a right case is missed. The rest cannot be seen: a register
// that is only kept, one whose change Effects.Stack tells, control state that is read, and a hint.
func TestDroppedClaims(t *testing.T) {
	var cases []Case
	var what []string
	for _, c := range ownCases(host(t)) {
		if c.Wrong != "" {
			continue
		}
		list, names := drop(c)
		cases, what = append(cases, list...), append(what, names...)
	}
	ran, found := 0, 0
	for i, r := range runOwn(t, cases) {
		if r.Status != Agrees && r.Status != Fails {
			continue
		}
		ran++
		if r.Status == Fails {
			found++
			continue
		}
		t.Logf("not found: %s without its %s", r.Text, what[i])
	}
	t.Logf("%d of %d found", found, ran)
	if ran == 0 || found*100 < ran*85 {
		t.Error("too few")
	}
}

// An instruction that never ends is a failure, and those after it still run.
func TestContained(t *testing.T) {
	defer func(d time.Duration) { patience = d }(patience)
	patience = 5 * time.Second
	endless := Case{Form: asm.Form{Text: ".byte 0xeb, 0xfe", Mnemonic: ".byte", Dialect: asm.ATT}}
	if host(t) == asm.ARM64 {
		endless = Case{Form: asm.Form{Text: "b .", Mnemonic: ".", Dialect: asm.GNU}}
	}
	nop := Case{Form: asm.Form{Text: "nop", Mnemonic: "nop"}}
	results := runOwn(t, []Case{nop, endless, nop})
	for i, want := range []Status{Agrees, Fails, Agrees} {
		if results[i].Status != want {
			t.Errorf("%s: %s, not %s", results[i].Text, results[i].Status, want)
		}
	}
	if results[1].Wrong = Broke; !results[1].caught() {
		t.Error(results[1].Findings)
	}
}

func TestLeftOut(t *testing.T) {
	form := func(mnemonic string, names ...string) asm.Form {
		f := asm.Form{Mnemonic: mnemonic}
		for _, n := range names {
			f.Operands = append(f.Operands, asm.Operand{Kind: asm.OperandOther, Name: n})
		}
		return f
	}
	for _, c := range []struct {
		arch asm.Arch
		form asm.Form
		out  bool
	}{
		{asm.X8664, form("syscall"), true}, {asm.X8664, form("wrpkru"), true}, {asm.X8664, form("jne"), true},
		{asm.X8664, form("popcnt"), false}, {asm.X8664, form("insertps"), false}, {asm.X8664, form("movq"), false},
		{asm.ARM64, form("svc"), true}, {asm.ARM64, form("bic"), false}, {asm.ARM64, form("b.eq"), true},
		{asm.ARM64, form("br"), true}, {asm.ARM64, form("bl"), true}, {asm.ARM64, form("cbz"), true},
		{asm.ARM64, form("msr", "nzcv"), false}, {asm.ARM64, form("msr", "tpidr_el0"), true},
		{asm.ARM64, form("dc", "zva"), false}, {asm.ARM64, form("dc", "ivac"), true},
	} {
		if reason, out := leftOut(asm.Target{Arch: c.arch, OS: asm.Linux}, c.form); out != c.out {
			t.Errorf("%s: left out %v (%s)", c.form.Mnemonic, out, reason)
		}
	}
}

// On macOS, and only there, what changes gs is not run; what reads it is.
func TestLeftOutOnMacOS(t *testing.T) {
	gs := asm.Operand{Kind: asm.OperandReg, Reg: asm.RegUse{Reg: x86reg.GS, Bits: 16}}
	fs := asm.Operand{Kind: asm.OperandReg, Reg: asm.RegUse{Reg: x86reg.FS, Bits: 16}}
	ax := asm.Operand{Kind: asm.OperandReg, Reg: asm.RegUse{Reg: x86reg.RAX, Bits: 16}}
	for _, c := range []struct {
		form asm.Form
		out  bool
	}{
		{asm.Form{Mnemonic: "lgs", Dialect: asm.Intel, Operands: []asm.Operand{ax}}, true},
		{asm.Form{Mnemonic: "popw", Dialect: asm.ATT, Operands: []asm.Operand{gs}}, true},
		{asm.Form{Mnemonic: "movw", Dialect: asm.ATT, Operands: []asm.Operand{ax, gs}}, true},
		{asm.Form{Mnemonic: "mov", Dialect: asm.Intel, Operands: []asm.Operand{gs, ax}}, true},
		{asm.Form{Mnemonic: "movw", Dialect: asm.ATT, Operands: []asm.Operand{gs, ax}}, false},
		{asm.Form{Mnemonic: "mov", Dialect: asm.Intel, Operands: []asm.Operand{ax, gs}}, false},
		{asm.Form{Mnemonic: "pushw", Dialect: asm.ATT, Operands: []asm.Operand{gs}}, false},
		{asm.Form{Mnemonic: "popw", Dialect: asm.ATT, Operands: []asm.Operand{fs}}, false},
	} {
		for _, os := range []asm.OS{asm.Linux, asm.Darwin, asm.Windows} {
			_, out := leftOut(asm.Target{Arch: asm.X8664, OS: os}, c.form)
			if want := c.out && os == asm.Darwin; out != want {
				t.Errorf("%s %v on %v: left out %v", c.form.Mnemonic, c.form.Operands, os, out)
			}
		}
	}
}

// Both lists can be planned on every system, whichever machine this is.
func TestPlans(t *testing.T) {
	for _, target := range []asm.Target{{Arch: asm.X8664, OS: asm.Linux}, {Arch: asm.ARM64, OS: asm.Linux}, {Arch: asm.ARM64, OS: asm.Windows}} {
		for _, c := range ownCases(target.Arch) {
			if _, out := leftOut(target, c.Form); out {
				continue
			}
			p, err := makePlan(c, target)
			if err != nil {
				t.Errorf("%s: %v", c.Form.Text, err)
				continue
			}
			if s := p.initializer(target.Arch, "a", "b"); strings.Count(s, "{") != strings.Count(s, "}") {
				t.Errorf("%s: %s", c.Form.Text, s)
			}
		}
	}
}
