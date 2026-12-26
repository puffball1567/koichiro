// Package ir holds the types of a described program: what a front end says each function does with
// the resources it holds. It is data only. Reading and writing it is the work of package koir, and
// what is a defect is decided by package engine.
//
// The meaning of every type is that of the interchange format, whose member names are the field
// names with a small first letter.
package ir

import "strings"

// Description is what one description file says.
type Description struct {
	Language  string
	File      string // the source file; empty: not named
	Adopted   bool
	Checks    Checks
	Comments  []Comment // the comments of the source, as text
	Resources []Resource
	Imports   []Import
	Facts     FileFacts
	Functions []Function
	Reached   []Function    // called functions that are not functions of the file in their own right
	Headers   []Description // the included files
	Effects   *Effects
}

// Comment is a comment of the source.
type Comment struct {
	Line int
	Text string
}

// Checks says which checks beside ownership a description carries the facts of.
type Checks struct {
	Bounds         Selection
	Locks          Selection
	Initialisation Selection
	Unions         Selection
	References     Selection
}

// Selection is all functions, or those named.
type Selection struct {
	All   bool
	Names []string
}

// Resource is a kind of thing that is allocated and has to be released.
type Resource struct {
	Name        string
	Free        []string // at least one; messages name the first
	Alloc       []string
	Line        int
	Owner       string
	Size        string
	Link        string
	Realloc     []string
	NullingFree []string // the releases that hand back null
}

// Import is a function defined elsewhere, as this file takes it to be.
type Import struct {
	Name       string
	Line       int
	Params     []ImportParam
	Parameters Arguments // where the contracts are in the comments
	OwnsReturn bool
}

// ImportParam is the contract of one parameter of an Import: Frees or Borrows.
type ImportParam struct {
	Index    int
	Contract Contract
}

// Function is a function and what it does.
type Function struct {
	Name       string
	Line       int
	Overload   bool   // another function before it has the same name
	File       string // empty: that of the description
	Adopted    bool
	OwnsReturn bool
	Params     []Param
	Parameters Arguments // all of them, where the contracts are in the comments
	Calls      []CallEdge
	Facts      FunctionFacts
	CountBody  []Stmt
	Body       []Stmt
}

// Param is a parameter that can refer to a resource, with its contract.
type Param struct {
	Var      Var
	Index    *int // nil: not given
	Contract Contract
}

// CallEdge is a call through which a function hands a resource on.
type CallEdge struct {
	Callee    string // empty: not settled
	Symbol    string
	Unsettled bool // which function runs is not known where the call is written
	Line      int
	Kind      CallKind
}

// Var is a variable: the name messages show, and the id that tells it from every other variable of
// the function. The zero value is no variable.
type Var struct {
	Name string
	ID   ID
}

// IsZero reports whether there is no variable.
func (v Var) IsZero() bool { return v == Var{} }

// Arguments are arguments or parameters by position. One that cannot refer to a resource is there
// as the zero Var.
type Arguments []Var

// ID identifies a variable within its function. A stored pointer is identified by the tokens it is
// reached by; those are kept in one string, so that an ID can be compared and be the key of a map.
// Facts give the id of a stored pointer in the same spelling.
type ID string

const (
	storedPointer = "\x03"
	// TokenSeparator stands between the tokens of an ID and is not allowed in one.
	TokenSeparator = "\x1f"
)

// StoredPointer returns the ID of the pointer reached by tokens, none of which may hold a
// TokenSeparator.
func StoredPointer(tokens []string) ID {
	return ID(storedPointer + strings.Join(tokens, TokenSeparator))
}

// Tokens returns the tokens a stored pointer is reached by; ok is false for any other variable.
func (id ID) Tokens() (tokens []string, ok bool) {
	rest, ok := strings.CutPrefix(string(id), storedPointer)
	if !ok {
		return nil, false
	}
	return strings.Split(rest, TokenSeparator), true
}

// Handler is a handler of a Try.
type Handler struct {
	Catches string // the type, or "..." for any; empty: not known
	Body    []Stmt
}

// NullTest says on which branch the tested variable is not null.
type NullTest struct {
	Var       Var
	NonNullIn Branch
}

// NonNullOn holds the variables that are not null on each branch.
type NonNullOn struct {
	Then []Var
	Else []Var
}

// SameValue says on which branch a variable that does not change is not zero.
type SameValue struct {
	Var       Var
	NonZeroIn Branch
}

// SkippedObject is an object whose destructor a jump passes by.
type SkippedObject struct {
	Name string
	Type string
	Line Decimal
}

// Landing is a landing site, and the line up to which locals stay.
type Landing struct {
	ID   Decimal
	Line Decimal
}

// Decimal is a number the format writes as a string.
type Decimal int

// Storage is storage a reference points into.
type Storage struct {
	Root    string
	Steps   string
	Name    string
	Storage string
	Callee  string
}
