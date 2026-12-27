// Package report writes the result of a run as text, JSON or SARIF, and keeps the record of known
// findings (the baseline).
package report

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
)

// Version is the version of koichiro.
const Version = "0.6.2-dev"

func severity(s engine.Severity) string {
	switch s {
	case engine.Error:
		return "error"
	case engine.Warning:
		return "warning"
	}
	return "advisory"
}

func percent(n, of int) int {
	if of == 0 {
		return 0
	}
	return int(float64(n)/float64(of)*100 + 0.5)
}

// displayPath spells a path the same way on every machine: relative to the working directory where
// it is below it, and with slashes.
func displayPath(path string) string {
	path = filepath.Clean(path)
	if filepath.IsAbs(path) {
		if dir, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
				path = rel
			}
		}
	}
	return strings.ReplaceAll(path, `\`, "/")
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// stableMessage takes the line numbers out of a message, so that a finding stays the same when
// lines are added above it.
func stableMessage(message string) string {
	const word = "line "
	var b strings.Builder
	for i := 0; i < len(message); {
		end := i + len(word)
		if !strings.HasPrefix(message[i:], word) || end >= len(message) || !isDigit(message[end]) {
			b.WriteByte(message[i])
			i++
			continue
		}
		b.WriteString("line N")
		for i = end; i < len(message) && isDigit(message[i]); i++ {
		}
	}
	return b.String()
}

// key identifies a finding across changes to the source.
type key struct{ file, code, message string }

func keyOf(f *engine.File, d engine.Finding) key {
	return key{displayPath(f.FileOf(d)), d.Code, stableMessage(d.Message)}
}

func (k key) String() string { return k.file + "\x1f" + k.code + "\x1f" + k.message }
