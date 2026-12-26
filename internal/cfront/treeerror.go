package cfront

// treeError says why a protocol tree does not have the form it must have.
type treeError struct {
	msg string
}

func (e *treeError) Error() string { return e.msg }
