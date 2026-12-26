package engine

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// refCause is why a reference can no longer be relied on. kind: 0 its storage may be gone, 1 that
// is not known, 2 its storage was released. how, for kind 1: 0 the callee does not say, 1 two
// objects are not shown to be different, 2 the callee declares nothing at all.
type refCause struct {
	line, kind              int
	callee, obj, via, other string
	how                     int
}

// refState is what is known on a path: what each reference points into, and which are bad.
type refState struct {
	dead bool
	src  map[string]set[string]
	bad  map[string]refCause
}

func refNewState() *refState {
	return &refState{src: make(map[string]set[string]), bad: make(map[string]refCause)}
}

func (x *refState) clone() *refState {
	c := &refState{dead: x.dead, src: make(map[string]set[string], len(x.src)), bad: maps.Clone(x.bad)}
	for k, v := range x.src {
		c.src[k] = maps.Clone(v)
	}
	return c
}

// join adds what holds on the path y.
func (x *refState) join(y *refState) {
	if y.dead {
		return
	}
	if x.dead {
		*x = *y.clone()
		return
	}
	for k, v := range y.src {
		if x.src[k] == nil {
			x.src[k] = make(set[string])
		}
		maps.Copy(x.src[k], v)
	}
	for k, v := range y.bad {
		if _, ok := x.bad[k]; !ok {
			x.bad[k] = v
		}
	}
}

func refSteps(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

// refMayBeSame reports whether storage of two classes, reached by the given steps, can be the same.
func refMayBeSame(x, y byte, xs, ys []string) bool {
	if x == 'p' || y == 'p' {
		return false
	}
	if (x == 'x' && (y == 'x' || y == 'a')) || (y == 'x' && x == 'a') {
		return false
	}
	if x == 'g' && y == 'g' {
		return (len(xs) > 0 && xs[0] == "*") || (len(ys) > 0 && ys[0] == "*")
	}
	return true
}

// refRun is the analysis of one function.
type refRun struct {
	axisOn       bool
	found        []Finding
	seen         set[Finding]
	gotoIn       map[string]*refState
	distinctSets [][]string
}

// analyzeRefs reports references that are used after the storage they point into may have moved or
// been released. Without axisOn only what a declaration of the function itself promises is checked.
func analyzeRefs(fn *function, axisOn bool) []Finding {
	r := &refRun{axisOn: axisOn, seen: make(set[Finding]), gotoIn: make(map[string]*refState)}
	for _, s := range fn.body {
		if s.kind == stInstr && s.ik == ikRefDistinct {
			r.distinctSets = append(r.distinctSets, strings.Split(s.a, ";"))
		}
	}
	for range 2 {
		var breaks, conts []*refState
		r.walk(fn.body, refNewState(), &breaks, &conts)
	}
	return r.found
}

func (r *refRun) declaredDistinct(x, y string) bool {
	return x != y && slices.ContainsFunc(r.distinctSets, func(set []string) bool {
		return slices.Contains(set, x) && slices.Contains(set, y)
	})
}

func (r *refRun) report(line int, code, msg string) {
	f := Finding{Line: line, Code: code, Message: msg}
	if !r.seen[f] {
		r.seen[f] = true
		r.found = append(r.found, f)
	}
}

func (r *refRun) invalidate(st *refState, s *stmt) {
	var region, changes []string
	cls, regionDisp := byte(' '), ""
	if s.off == 3 {
		for _, c := range strings.Split(s.cKey, ";") {
			if c != "" {
				changes = append(changes, c)
			}
		}
	} else {
		region = refSteps(s.bKey)
		if s.cKey != "" {
			cls, regionDisp = s.cKey[0], s.cKey[1:]
		}
	}
	for _, p := range sortedKeys(st.src) {
		var best refCause
		bestRank := -1
		for _, source := range sortedKeys(st.src[p]) {
			f := strings.Split(source, "\x1f")
			if len(f) < 4 {
				continue
			}
			steps := refSteps(f[1])
			srcCls := byte('s')
			if f[3] != "" {
				srcCls = f[3][0]
			}
			kind, other, how := -1, "", 0
			within := len(region) <= len(steps) && slices.Equal(steps[:len(region)], region)
			switch s.off {
			case 3:
				if s.off2 == 1 {
					if srcCls == 'g' && slices.Contains(changes, f[2]) {
						kind = 0
					} else if srcCls != 'p' {
						for _, c := range changes {
							if !r.declaredDistinct(f[2], c) {
								kind, how, other = 1, 1, c
								break
							}
						}
					}
				} else if srcCls != 'p' {
					kind, how = 1, 2
				}
			case 2:
				if f[0] == s.aKey && within && (len(steps) == len(region) || steps[len(region)] == "*") {
					kind = 2
				}
			default:
				if f[0] == s.aKey && within {
					kind = s.off
				}
			}
			if kind < 0 && s.off != 3 && f[0] != s.aKey && refMayBeSame(cls, srcCls, region, steps) &&
				!r.declaredDistinct(f[2], regionDisp) {
				kind, how, other = 1, 1, regionDisp
				if other == "" {
					other = s.a
				}
			}
			if kind < 0 {
				continue
			}
			via := ""
			if len(f) > 4 {
				via = f[4]
			}
			rank := 1
			if how == 0 && kind != 1 {
				rank = 3
			} else if how == 0 {
				rank = 2
			}
			if rank > bestRank {
				bestRank = rank
				if via != "" {
					kind = 1
				}
				best = refCause{s.line, kind, s.b, f[2], via, other, how}
			}
		}
		if bestRank >= 0 {
			st.bad[p] = best
		}
	}
}

func (r *refRun) derive(st *refState, s *stmt) {
	now := make(set[string])
	inherited := false
	var cause refCause
	for _, c := range strings.Split(s.cKey, "\x1e") {
		if c == "" {
			continue
		}
		maps.Copy(now, st.src[c])
		if bad, ok := st.bad[c]; ok && c != s.aKey && !inherited {
			inherited, cause = true, bad
		}
	}
	for _, b := range strings.Split(s.bKey, "\x1e") {
		if b != "" {
			now[b] = true
		}
	}
	if s.off == 1 { // one element of an array: the others still point where they did
		maps.Copy(now, st.src[s.aKey])
		if _, ok := st.bad[s.aKey]; inherited && !ok {
			st.bad[s.aKey] = cause
		}
	} else if inherited {
		st.bad[s.aKey] = cause
	} else {
		delete(st.bad, s.aKey)
	}
	if len(now) > 0 {
		st.src[s.aKey] = now
	} else {
		delete(st.src, s.aKey)
	}
}

func (r *refRun) use(st *refState, s *stmt) {
	c, ok := st.bad[s.aKey]
	if !ok {
		return
	}
	delete(st.bad, s.aKey)
	if !r.axisOn {
		return
	}
	loop := "This loop is still going over '" + s.a + "'"
	what := "'" + s.a + "' refers into storage that '" + c.obj + "' manages"
	reached := "'" + s.a + "' refers into storage reached through '" + c.obj + "'"
	again := "Take '" + s.a + "' again after the call."
	if s.off == 1 {
		what, reached = loop, loop
		again = "Leave the loop after changing what it goes over, or loop by index."
	}
	what += ", and "
	callee := "a call"
	if c.callee != "" {
		callee = "'" + c.callee + "'"
	}
	at := callee + " at line " + strconv.Itoa(c.line)
	switch {
	case c.kind == 1 && c.via != "":
		r.report(s.line, "REF_UNPROVEN",
			"'"+s.a+"' was returned by '"+c.via+"', which does not declare what its "+
				"result points into, and "+at+" may reallocate "+
				"or release what '"+c.obj+"' holds. Declare `@returns_into(<parameter>)` on '"+
				c.via+"' — with nothing between the parentheses if the result points into none "+
				"of its arguments. "+again)
	case c.kind == 1 && c.how == 1:
		r.report(s.line, "REF_UNPROVEN",
			reached+", and "+at+" may reallocate or release what '"+
				c.other+"' holds. Nothing shows that '"+c.obj+"' and '"+c.other+
				"' are different objects. If they are, declare it above this function — "+
				"`@distinct("+c.obj+", "+c.other+")` — and each caller is checked. "+again)
	case c.kind == 1 && c.how == 2:
		r.report(s.line, "REF_UNPROVEN",
			what+at+" declares nothing about what it "+
				"reallocates or releases. A function of the program can reach storage it is not "+
				"handed — through a global, or another pointer to the same object. Declare it: "+
				"`@invalidates(...)` naming the parameters and globals it may reallocate or "+
				"release, with nothing between the parentheses if it does neither; its body is "+
				"then checked. "+again)
	case c.kind == 1:
		r.report(s.line, "REF_UNPROVEN",
			what+"nothing shows that "+at+" leaves that "+
				"storage in place. If it reallocates and releases nothing there, declare the "+
				"parameter `@preserves` on "+callee+" — its body is then checked; if it may, "+
				"declare it `@invalidates`. "+again)
	default:
		does := " may reallocate or release it"
		if c.kind == 2 {
			does = " releases or moves it"
		}
		r.report(s.line, "REF_INVALIDATED",
			what+at+does+": this use may reach storage that is gone. "+again)
	}
}

func (r *refRun) notPreserved(s *stmt) {
	callee := "a call"
	if s.cKey != "" {
		callee = "'" + s.cKey + "'"
	}
	if s.off2 == 2 {
		r.report(s.line, "REF_NOT_PRESERVED",
			"this function declares what it may reallocate or release, but calls "+callee+
				", which declares nothing: it may reallocate or release storage this function "+
				"does not name. Declare "+callee+" too (`@invalidates(...)`, empty if it "+
				"does neither).")
		return
	}
	does := "does not declare that it leaves it in place"
	switch s.off {
	case 2:
		does = "releases or moves the storage it holds"
	case 0:
		does = "may reallocate or release what it holds"
	}
	declare := "Declare"
	if s.off == 1 {
		declare = "Declare the parameter `@preserves` on " + callee + " if that holds there too, or declare"
	}
	r.report(s.line, "REF_NOT_PRESERVED",
		"this function declares that it leaves '"+s.b+"' in place, but passes '"+s.a+"' to "+
			callee+", which "+does+
			". Callers keep pointers into it across the call on the strength of the declaration. "+
			declare+" this function `@invalidates("+s.b+")` instead.")
}

func (r *refRun) returned(s *stmt) {
	if !r.axisOn && s.off != 1 {
		return
	}
	if s.cKey != "" {
		r.report(s.line, "REF_RETURN_UNPROVEN",
			"this function returns '"+s.a+"', the result of '"+s.cKey+"', which declares "+
				"nothing about what its result points into, and whose body is not checked here: it "+
				"may point into what the parameter '"+s.b+"' holds. Declare on '"+s.cKey+
				"' what it returns into (`@returns_into()` if into none of its arguments, in a "+
				"contract file if it is not yours), or declare `@returns_into("+s.b+
				")` above this function if it does.")
		return
	}
	how := "without declaring it"
	if s.off == 1 {
		how = "but its `@returns_into` does not name '" + s.b + "'"
	}
	r.report(s.line, "REF_RETURN_UNDECLARED",
		"this function returns '"+s.a+"', which points into what its parameter '"+s.b+
			"' holds, "+how+
			". A caller that keeps the result while that storage is reallocated or released "+
			"is left with a dangling pointer, and can only be checked if it is told. Declare "+
			"`@returns_into("+s.b+")` above the function.")
}

// walk follows stmts from st, which it changes, and collects the states at a break and a continue.
func (r *refRun) walk(stmts []*stmt, st *refState, breaks, conts *[]*refState) {
	for _, s := range stmts {
		switch s.kind {
		case stInstr:
			if st.dead {
				continue
			}
			switch s.ik {
			case ikRefDerive:
				r.derive(st, s)
			case ikRefUse:
				r.use(st, s)
			case ikRefInvalidate:
				r.invalidate(st, s)
			case ikRefNotPreserved:
				r.notPreserved(s)
			case ikRefReturn:
				r.returned(s)
			case ikReturn, ikThrow:
				st.dead = true
			case ikBreak:
				*breaks = append(*breaks, st.clone())
				st.dead = true
			case ikContinue:
				*conts = append(*conts, st.clone())
				st.dead = true
			case ikGoto:
				if in, ok := r.gotoIn[s.a]; ok {
					in.join(st)
				} else {
					r.gotoIn[s.a] = st.clone()
				}
				st.dead = true
			}
		case stIf:
			other := st.clone()
			r.walk(s.thenBody, st, breaks, conts)
			r.walk(s.elseBody, other, breaks, conts)
			st.join(other)
		case stLoop:
			acc, cur := st.clone(), st.clone()
			for range 2 {
				var inner, innerConts []*refState
				body := cur.clone()
				r.walk(s.loopBody, body, &inner, &innerConts)
				for _, c := range innerConts {
					body.join(c)
				}
				for _, b := range inner {
					acc.join(b)
				}
				acc.join(body)
				cur.join(body)
			}
			*st = *acc
		case stSwitch:
			acc := refNewState()
			acc.dead = true
			if !s.hasDefault {
				acc = st.clone()
			}
			var inner []*refState
			for _, c := range s.cases {
				in := st.clone()
				r.walk(c, in, &inner, conts)
				acc.join(in)
			}
			for _, b := range inner {
				acc.join(b)
			}
			*st = *acc
		case stTry:
			entry := st.clone()
			r.walk(s.tryBody, st, breaks, conts)
			entry.join(st)
			for _, h := range s.handlers {
				in := entry.clone()
				r.walk(h, in, breaks, conts)
				st.join(in)
			}
		case stLabel:
			if in, ok := r.gotoIn[s.labelName]; ok {
				st.join(in)
			}
		}
	}
}
