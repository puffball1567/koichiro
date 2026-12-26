package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"a.c", "b.c"}} {
		var out, err bytes.Buffer
		if status := run(args, &out, &err); status != 2 || out.Len() > 0 || !strings.HasPrefix(err.String(), "usage: ") {
			t.Errorf("%q: status %d, %q, %q", args, status, out.String(), err.String())
		}
	}
}
