package cfront

import (
	"fmt"
	"strings"
)

// Dump reads a C or C++ file and returns the statements its functions were lowered to, one on each
// line, for finding out what became of a construct.
func Dump(path string, args []string) (string, error) {
	prog, err := parseUnit(path, args, false, sharedContracts{}, nil)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i := range prog.funcs {
		fmt.Fprintf(&b, "== %s @%d\n", prog.funcs[i].name, prog.funcs[i].line)
		dump(&b, prog.funcs[i].body, "  ")
	}
	return b.String(), nil
}

func dump(b *strings.Builder, list []*stmt, indent string) {
	inner := indent + "  "
	for _, s := range list {
		say := func(format string, args ...any) {
			fmt.Fprintf(b, "%s%d: "+format+"\n", append([]any{indent, s.line}, args...)...)
		}
		switch s.kind {
		case stInstr:
			line := instrName(s.ik)
			for _, x := range [][2]string{{"a", s.a}, {"b", s.b}, {"aKey", s.aKey}, {"bKey", s.bKey}, {"cKey", s.cKey}} {
				if x[1] != "" {
					line += " " + x[0] + "=" + x[1]
				}
			}
			if s.off != 0 {
				line += fmt.Sprintf(" off=%d", s.off)
			}
			say("%s", line)
		case stIf:
			if s.condKey != "" {
				say("if (%s)", s.condDisp)
			} else {
				say("if")
			}
			dump(b, s.thenBody, inner)
			if len(s.elseBody) > 0 {
				fmt.Fprintf(b, "%selse\n", indent)
				dump(b, s.elseBody, inner)
			}
		case stLoop:
			say("loop")
			dump(b, s.loopBody, inner)
		case stSwitch:
			say("switch")
			for _, c := range s.cases {
				fmt.Fprintf(b, "%scase\n", indent)
				dump(b, c, inner)
			}
		case stLabel:
			say("label %s", s.labelName)
		case stTry:
			say("try")
			dump(b, s.tryBody, inner)
			for i, h := range s.handlers {
				catches := "?"
				if i < len(s.handlerTypes) {
					catches = s.handlerTypes[i]
				}
				fmt.Fprintf(b, "%scatch (%s)\n", indent, catches)
				dump(b, h, inner)
			}
		}
	}
}
