package engine

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// Dump writes the lowered form of every function of a file, one instruction a line: what the checks
// work on, for finding out what a construct has become. What other files declare is not known.
func Dump(w io.Writer, in Input) error {
	if in.Err != nil {
		return in.Err
	}
	p, err := lower(in, newCallContracts(), false)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(w)
	for _, fn := range p.funcs {
		fmt.Fprintf(out, "== %s @%d\n", fn.name, fn.line)
		dump(out, fn.body, 1)
	}
	return out.Flush()
}

func dump(w *bufio.Writer, stmts []*stmt, depth int) {
	pad := strings.Repeat("  ", depth)
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			fmt.Fprintf(w, "%s%d: %s", pad, s.line, instrNames[s.ik])
			for _, x := range []struct{ name, value string }{
				{"a", s.a}, {"b", s.b}, {"aKey", s.aKey}, {"bKey", s.bKey}, {"cKey", s.cKey}} {
				if x.value != "" {
					fmt.Fprintf(w, " %s=%s", x.name, x.value)
				}
			}
			if s.off != 0 {
				fmt.Fprintf(w, " off=%d", s.off)
			}
			w.WriteByte('\n')
		case stIf:
			fmt.Fprintf(w, "%s%d: if%s\n", pad, s.line, pick(s.condKey != "", " ("+s.condDisp+")", ""))
			dump(w, s.thenBody, depth+1)
			if len(s.elseBody) > 0 {
				fmt.Fprintf(w, "%selse\n", pad)
				dump(w, s.elseBody, depth+1)
			}
		case stLoop:
			fmt.Fprintf(w, "%s%d: loop\n", pad, s.line)
			dump(w, s.loopBody, depth+1)
		case stSwitch:
			fmt.Fprintf(w, "%s%d: switch\n", pad, s.line)
			for _, body := range s.cases {
				fmt.Fprintf(w, "%scase\n", pad)
				dump(w, body, depth+1)
			}
		case stLabel:
			fmt.Fprintf(w, "%s%d: label %s\n", pad, s.line, s.labelName)
		case stTry:
			fmt.Fprintf(w, "%s%d: try\n", pad, s.line)
			dump(w, s.tryBody, depth+1)
			for i, handler := range s.handlers {
				caught := "?"
				if i < len(s.handlerTypes) {
					caught = s.handlerTypes[i]
				}
				fmt.Fprintf(w, "%scatch (%s)\n", pad, caught)
				dump(w, handler, depth+1)
			}
		}
	}
}

var instrNames = [...]string{
	ikAlloc:                "ikAlloc",
	ikCopy:                 "ikCopy",
	ikRealloc:              "ikRealloc",
	ikInterior:             "ikInterior",
	ikLocalAddr:            "ikLocalAddr",
	ikUse:                  "ikUse",
	ikFree:                 "ikFree",
	ikMove:                 "ikMove",
	ikAdopt:                "ikAdopt",
	ikNullable:             "ikNullable",
	ikNonNull:              "ikNonNull",
	ikDeref:                "ikDeref",
	ikReturn:               "ikReturn",
	ikObligation:           "ikObligation",
	ikBorrow:               "ikBorrow",
	ikUnsupportedGoto:      "ikUnsupportedGoto",
	ikBreak:                "ikBreak",
	ikContinue:             "ikContinue",
	ikGoto:                 "ikGoto",
	ikUnaccountedFree:      "ikUnaccountedFree",
	ikIncomingPtr:          "ikIncomingPtr",
	ikArenaAlloc:           "ikArenaAlloc",
	ikRaiiAlloc:            "ikRaiiAlloc",
	ikRaiiMove:             "ikRaiiMove",
	ikMaybeFreedResult:     "ikMaybeFreedResult",
	ikOwnsOut:              "ikOwnsOut",
	ikMayThrow:             "ikMayThrow",
	ikNoReturn:             "ikNoReturn",
	ikMayLongjmp:           "ikMayLongjmp",
	ikSetjmp:               "ikSetjmp",
	ikUniqueCheck:          "ikUniqueCheck",
	ikUniqueEscape:         "ikUniqueEscape",
	ikRefDerive:            "ikRefDerive",
	ikRefDistinct:          "ikRefDistinct",
	ikRefReturn:            "ikRefReturn",
	ikRefUse:               "ikRefUse",
	ikRefInvalidate:        "ikRefInvalidate",
	ikRefNotPreserved:      "ikRefNotPreserved",
	ikCount:                "ikCount",
	ikJmpLocalRead:         "ikJmpLocalRead",
	ikJmpLocalWrite:        "ikJmpLocalWrite",
	ikLongjmpUnmodeled:     "ikLongjmpUnmodeled",
	ikSetNull:              "ikSetNull",
	ikRebind:               "ikRebind",
	ikLinkRead:             "ikLinkRead",
	ikListDrain:            "ikListDrain",
	ikReArm:                "ikReArm",
	ikUnsupportedConstruct: "ikUnsupportedConstruct",
	ikNonVirtualDelete:     "ikNonVirtualDelete",
	ikThrow:                "ikThrow",
	ikMustUse:              "ikMustUse",
	ikEscape:               "ikEscape",
	ikFieldAlloc:           "ikFieldAlloc",
	ikFieldStore:           "ikFieldStore",
	ikFieldBaseEscape:      "ikFieldBaseEscape",
	ikEscapeCallFrees:      "ikEscapeCallFrees",
	ikEscapeCall:           "ikEscapeCall",
	ikIndex:                "ikIndex",
	ikValidate:             "ikValidate",
	ikTaint:                "ikTaint",
	ikScalarStep:           "ikScalarStep",
	ikArgRelCheck:          "ikArgRelCheck",
	ikArgLowCheck:          "ikArgLowCheck",
	ikLowBound:             "ikLowBound",
	ikValueCopy:            "ikValueCopy",
	ikMaintainsCheck:       "ikMaintainsCheck",
	ikInvariantWrite:       "ikInvariantWrite",
	ikEstablishCheck:       "ikEstablishCheck",
	ikLowInvariantCheck:    "ikLowInvariantCheck",
	ikLockAcquire:          "ikLockAcquire",
	ikLockRelease:          "ikLockRelease",
	ikOwnedReturn:          "ikOwnedReturn",
	ikInitWrite:            "ikInitWrite",
	ikVariantAccess:        "ikVariantAccess",
	ikInitRead:             "ikInitRead",
	ikGuardedAccess:        "ikGuardedAccess",
	ikRequiredLockCall:     "ikRequiredLockCall",
	ikIndirectCall:         "ikIndirectCall",
	ikFnAssign:             "ikFnAssign",
	ikGuardedEscape:        "ikGuardedEscape",
	ikSharedUndeclared:     "ikSharedUndeclared",
	ikConfinedUse:          "ikConfinedUse",
	ikConfinedShared:       "ikConfinedShared",
	ikUnsharedCall:         "ikUnsharedCall",
	ikThreadStart:          "ikThreadStart",
	ikThreadJoin:           "ikThreadJoin",
	ikLentUse:              "ikLentUse",
	ikLentRound:            "ikLentRound",
	ikPtrLoad:              "ikPtrLoad",
	ikPtrUse:               "ikPtrUse",
	ikPtrTaken:             "ikPtrTaken",
	ikLockUnknown:          "ikLockUnknown",
	ikLockCall:             "ikLockCall",
	ikSetOnceAccess:        "ikSetOnceAccess",
	ikLockRebind:           "ikLockRebind",
	ikUnsharedStart:        "ikUnsharedStart",
	ikUnsharedEnd:          "ikUnsharedEnd",
}
