package koir

import (
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

// check refuses a description whose members are each well formed and do not fit together.
func check(d *ir.Description, p *path) error {
	c := checker{resources: make(map[string]bool), stores: make(map[sourceLine]bool)}
	for i, r := range d.Resources {
		at := p.member("resources").entry(i)
		if c.resources[r.Name] {
			return at.errorf("resource %s is declared twice", quote(r.Name))
		}
		if len(r.Free) == 0 {
			return at.errorf("'free' must name at least one release")
		}
		c.resources[r.Name] = true
	}
	for _, comment := range d.Comments {
		// An annotation can declare resources as well, and is not interpreted here.
		if strings.Contains(comment.Text, "@mem") || strings.Contains(comment.Text, "@allocator") {
			c.annotated = true
		}
	}
	imported := make(map[string]bool)
	for i, m := range d.Imports {
		at := p.member("imports").entry(i)
		if imported[m.Name] {
			return at.errorf("%s is imported twice", quote(m.Name))
		}
		imported[m.Name] = true
		if m.Parameters != nil && m.Params != nil {
			return at.errorf("%s", bothForms)
		}
		given := make(map[int]bool)
		for j, param := range m.Params {
			at := at.member("params").entry(j)
			if param.Contract != ir.Frees && param.Contract != ir.Borrows {
				return at.errorf(`'contract' must be "frees" or "borrows"`)
			}
			if err := position(&param.Index, given, at); err != nil {
				return err
			}
		}
	}
	defined := make(map[string]bool)
	for i := range d.Functions {
		f := &d.Functions[i]
		at := p.member("functions").entry(i)
		at.fn = f.Name
		if defined[f.Name] && !f.Overload {
			return at.errorf("defined twice")
		}
		defined[f.Name] = true
		if err := c.function(f, at); err != nil {
			return err
		}
	}
	for i := range d.Reached {
		at := p.member("reached").entry(i)
		at.fn = d.Reached[i].Name
		if err := c.function(&d.Reached[i], at); err != nil {
			return err
		}
	}
	for i := range d.Headers {
		if err := check(&d.Headers[i], p.member("headers").entry(i)); err != nil {
			return err
		}
	}
	if d.Effects != nil {
		return checkEffects(d.Effects, p.member("effects"))
	}
	return nil
}

const bothForms = "'parameters' with the comments of the source, or 'params' with contracts, not both"

type sourceLine struct {
	file string
	line int
}

type checker struct {
	resources map[string]bool
	annotated bool                // the comments may declare further resources
	stores    map[sourceLine]bool // whether the stores of a line are declared
	file      string              // of the function
	counting  bool                // in a countBody
	labels    map[string]bool     // of the function
}

// position checks the index of a parameter, which may have been given already.
func position(index *int, given map[int]bool, p *path) error {
	switch {
	case index == nil:
		return nil
	case *index < 0:
		return p.errorf("'index' must not be negative")
	case given[*index]:
		return p.errorf("parameter %d is given twice", *index)
	}
	given[*index] = true
	return nil
}

func (c *checker) function(f *ir.Function, p *path) error {
	if f.Parameters != nil && f.Params != nil {
		return p.errorf("%s", bothForms)
	}
	given := make(map[int]bool)
	for i, param := range f.Params {
		at := p.member("params").entry(i)
		if param.Var.IsZero() && param.Contract != ir.NoContract {
			return at.errorf("missing member 'var'")
		}
		if err := position(param.Index, given, at); err != nil {
			return err
		}
	}
	c.file = f.File
	c.counting, c.labels = false, make(map[string]bool)
	if err := c.body(f.Body, p.member("body"), enclosing{}); err != nil {
		return err
	}
	c.counting, c.labels = true, make(map[string]bool)
	return c.body(f.CountBody, p.member("countBody"), enclosing{})
}

// enclosing says what a jump can leave where a statement stands.
type enclosing struct{ canBreak, canContinue bool }

func (c *checker) body(stmts []ir.Stmt, p *path, in enclosing) error {
	for i := range stmts {
		if err := c.statement(&stmts[i], p, i, in); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) statement(s *ir.Stmt, body *path, index int, in enclosing) error {
	at := func() *path {
		p := body.entry(index)
		p.op = s.Do.Op().String()
		return p
	}
	switch do := s.Do.(type) {
	case nil:
		return body.entry(index).errorf("a statement without an operation")
	case ir.Alloc:
		if do.Undeclared == (do.Resource != "") {
			return at().errorf("an allocation names its 'resource', or is marked 'undeclared'")
		}
		if !do.Undeclared && !c.resources[do.Resource] && !c.annotated {
			return at().errorf("resource %s is not declared in 'resources'", quote(do.Resource))
		}
	case ir.Pass:
		if do.Argument < 0 {
			return at().errorf("'argument' must not be negative")
		}
	case ir.Store:
		line := sourceLine{c.file, s.Line}
		if declared, seen := c.stores[line]; seen && declared != do.Declared {
			return at().errorf("line %d holds a 'store' that is 'declared' and one that is not: "+
				"the declaration covers a whole line", s.Line)
		}
		c.stores[line] = do.Declared
	case ir.Call:
		if c.counting {
			return at().errorf("a 'call' belongs into 'body'; 'countBody' holds the events of the counts")
		}
	case ir.Break:
		if !in.canBreak {
			return at().errorf("no loop or switch encloses this 'break'")
		}
	case ir.Continue:
		if !in.canContinue {
			return at().errorf("no loop encloses this 'continue', or one with 'once' and without 'continueExits'")
		}
	case ir.Label:
		if c.labels[do.Name] {
			return at().errorf("the label %s appears twice in the function", quote(do.Name))
		}
		c.labels[do.Name] = true
	case ir.If:
		p := at()
		if err := c.body(do.Then, p.member("then"), in); err != nil {
			return err
		}
		return c.body(do.Else, p.member("else"), in)
	case ir.Try:
		p := at()
		if err := c.body(do.Body, p.member("body"), in); err != nil {
			return err
		}
		for i, h := range do.Handlers {
			if err := c.body(h.Body, p.member("handlers").entry(i).member("body"), in); err != nil {
				return err
			}
		}
	case ir.Loop:
		p := at()
		if do.ContinueExits && !do.AtLeastOnce {
			return p.errorf("'continueExits' needs 'atLeastOnce'")
		}
		if n := do.AfterContinue; n != nil && (*n < 0 || *n > len(do.Step)) {
			return p.errorf("'afterContinue' must count statements of 'step'")
		}
		inner := enclosing{canBreak: true, canContinue: do.ContinueExits || !do.Once}
		if err := c.body(do.Body, p.member("body"), inner); err != nil {
			return err
		}
		return c.body(do.Step, p.member("step"), enclosing{}) // no place to leave the loop from
	case ir.Switch:
		p := at()
		if do.HasDefault && len(do.Cases) == 0 {
			return p.errorf("'hasDefault' without any case: the default is one of 'cases'")
		}
		for _, list := range []struct {
			name  string
			given bool
			len   int
		}{
			{"caseValues", do.Facts.CaseValues != nil, len(do.Facts.CaseValues)},
			{"caseFirst", do.Facts.CaseFirst != nil, len(do.Facts.CaseFirst)},
			{"caseLanding", do.Facts.CaseLanding != nil, len(do.Facts.CaseLanding)},
		} {
			if list.given && list.len != len(do.Cases) {
				return p.errorf("'%s' must have one entry for each of 'cases'", list.name)
			}
		}
		in.canBreak = true
		for i, stmts := range do.Cases {
			if err := c.body(stmts, p.member("cases").entry(i), in); err != nil {
				return err
			}
		}
	}
	return nil
}
