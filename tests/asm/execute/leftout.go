package main

import (
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
	armreg "github.com/puffball1567/koichiro/internal/asm/arm64/reg"
	x86reg "github.com/puffball1567/koichiro/internal/asm/x86/reg"
)

const (
	privileged  = "only the system may use it"
	entersOther = "it enters the system or a debugger"
	controlFlow = "it goes elsewhere"
	waits       = "it waits"
	process     = "it changes the state of the process that the harness itself needs"
	tiles       = "the harness does not look at the registers it changes"
	signatures  = "it traps on a pointer that is not signed"
	monitors    = "it hands memory to a device or another privilege level"
)

// What is not run, by mnemonic. A name that ends in * stands for all that begin so.
var x86LeftOut = map[string]string{
	"hlt cli sti in ins insb insw insd insl out outs outsb outsw outsd outsl clts invd wbinvd wbnoinvd invlpg* " +
		"invpcid lgdt lidt lldt ltr lmsw rdmsr* wrmsr* rdpmc swapgs sysexit* sysret* rsm xsaves* xrstors* xsetbv " +
		"invept invvpid vmcall vmmcall vmclear vmfunc vmlaunch vmresume vmptrld vmptrst vmread* vmwrite* vmxon vmxoff " +
		"vmrun vmload vmsave vmgexit skinit clgi stgi getsec encls enclu enclv pconfig loadiwkey hreset lkgs erets eretu " +
		"seamcall seamops seamret tdcall psmash pvalidate rmpadjust rmpupdate rmpquery invlpgb tlbsync monitor mcommit": privileged,
	"syscall sysenter int int1 int3 into icebp ud0 ud1 ud2 ud2a ud2b uiret": entersOther,
	"j* call* ret* lret* lcall* ljmp* iret* loop* xbegin* xabort xend":      controlFlow,
	"mwait mwaitx umwait tpause monitorx umonitor":                          waits,
	"wrfsbase* wrgsbase* wrpkru xrstor* arch_prctl popf* wrss* wruss* setssbsy clrssbsy rstorssp saveprevssp " +
		"incssp* clui stui senduipi": process,
	"tile* ldtilecfg sttilecfg tdp* tcmm* tcvt* t2rpntlv* tmmultf32ps ttdp* ttcmm* ttmm* ttransposed tconj*": tiles,
	"enqcmd*": monitors,
}

var armLeftOut = map[string]string{
	"svc hvc smc brk hlt udf dcps* drps tcancel":                                     entersOther,
	"eret* at tlbi tlbip sysp msrr mrrs gcs* sys sysl cfp cpp dvp cosp ic trcit brb": privileged,
	"b b.* bc.* bl blr* br* ret* cbz cbnz tbz tbnz cb* tstart tcommit":               controlFlow,
	"wfe wfi wfet wfit":                  waits,
	"aut* ldraa ldrab":                   signatures,
	"smstart smstop rdsvl addsvl addspl": tiles,
	"st64b*":                             monitors,
}

// leftOut says why an instruction is not run, if it is not.
func leftOut(target asm.Target, f asm.Form) (string, bool) {
	// macOS finds the data of the thread through gs, and gives no way to put its base back.
	if target.Arch == asm.X8664 && target.OS == asm.Darwin && loadsGS(f) {
		return process, true
	}
	list := x86LeftOut
	if target.Arch == asm.ARM64 {
		list = armLeftOut
		word := func(n int) string {
			if n < len(f.Operands) {
				return f.Operands[n].Name
			}
			return ""
		}
		switch f.Mnemonic {
		case "msr":
			switch word(0) {
			case "nzcv", "fpcr", "fpsr":
				return "", false
			}
			return process, true
		case "dc":
			if op := word(0); op == "zva" || strings.HasPrefix(op, "cva") {
				return "", false
			}
			return privileged, true
		}
		for _, o := range f.Operands {
			for _, u := range append([]asm.RegUse{o.Reg}, o.List...) {
				if u.Reg == armreg.ZA || u.Reg == armreg.ZT0 {
					return tiles, true
				}
			}
		}
	}
	for names, reason := range list {
		for _, name := range strings.Fields(names) {
			if begin, open := strings.CutSuffix(name, "*"); f.Mnemonic == name || open && strings.HasPrefix(f.Mnemonic, begin) {
				return reason, true
			}
		}
	}
	return "", false
}

// loadsGS says whether an instruction of x86-64 gives the segment register gs a value.
func loadsGS(f asm.Form) bool {
	if strings.HasPrefix(f.Mnemonic, "lgs") {
		return true
	}
	if !strings.HasPrefix(f.Mnemonic, "pop") && !strings.HasPrefix(f.Mnemonic, "mov") || len(f.Operands) == 0 {
		return false
	}
	to := f.Operands[0]
	if f.Dialect == asm.ATT {
		to = f.Operands[len(f.Operands)-1]
	}
	return to.Kind == asm.OperandReg && to.Reg.Reg == x86reg.GS
}
