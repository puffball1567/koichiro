package koir

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// path is where in a description something stands. It is put into words only for a message:
// spelling it out for every statement would take time that grows with the depth of the nesting.
type path struct {
	parent *path
	name   string // of a member; empty for an entry of an array
	index  int
	op     string // of a statement
	fn     string // of a function
}

func (p *path) member(name string) *path { return &path{parent: p, name: name} }
func (p *path) entry(index int) *path    { return &path{parent: p, index: index} }

func (p *path) String() string {
	const most = 12 // innermost steps; there can be thousands
	var steps []*path
	for ; p != nil; p = p.parent {
		steps = append(steps, p)
	}
	steps = steps[:len(steps)-1] // the description itself
	if len(steps) == 0 {
		return "top level"
	}
	var b strings.Builder
	for i := len(steps) - 1; i >= 0; i-- {
		s := steps[i]
		if s.fn != "" {
			b.Reset() // the name says more than the position
			b.WriteString("function " + quote(s.fn) + ": ")
			continue
		}
		if i == most && len(steps) > 2*most {
			b.WriteString(" … ")
		}
		if i >= most && len(steps) > 2*most {
			continue
		}
		if s.name != "" {
			if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
				b.WriteByte('.')
			}
			b.WriteString(s.name)
		} else {
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
		}
		if s.op != "" {
			b.WriteString(" (" + s.op + ")")
		}
	}
	return strings.TrimSuffix(b.String(), ": ")
}

func (p *path) errorf(format string, args ...any) error {
	return fmt.Errorf("%v: %s", p, fmt.Sprintf(format, args...))
}

// quote puts a text of the description into a message: on one line, and not at any length.
func quote(s string) string {
	const most = 100
	if len(s) > most {
		cut := most
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	q := strconv.Quote(s)
	return "'" + strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`) + "'"
}
