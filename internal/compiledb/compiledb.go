// Package compiledb reads a compilation database (compile_commands.json): which files a project
// compiles, and with which arguments.
package compiledb

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Name is the usual name of a compilation database.
const Name = "compile_commands.json"

// the arguments that decide how a file is parsed; the others are dropped
var wantedPrefixes = []string{"-I", "-D", "-U", "-isystem", "-include", "-std=", "-f", "-iquote",
	"-idirafter", "--sysroot=", "-nostdinc", "-m", "-W"}

func wanted(arg string) bool {
	return slices.ContainsFunc(wantedPrefixes, func(p string) bool { return strings.HasPrefix(arg, p) })
}

type entry struct {
	directory, file, command string
	path                     string // file as an absolute path
	arguments                []string
	structured               bool // the arguments are given one by one
}

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// Database is a compilation database that has been read.
type Database struct {
	entries []entry
	byPath  map[string]int // the first entry for an absolute path
	byName  map[string]int // the first entry for a file as it is written there
}

// Read reads what it can: a database that is missing or no JSON array has no entries, and an entry
// without a file is passed over.
func Read(path string) *Database {
	db := &Database{byPath: map[string]int{}, byName: map[string]int{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return db
	}
	var list []json.RawMessage
	if json.Unmarshal(data, &list) != nil {
		return db
	}
	for _, raw := range list {
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil || members["file"] == nil {
			continue
		}
		e := entry{directory: text(members["directory"]), file: text(members["file"]), command: text(members["command"])}
		if a := bytes.TrimSpace(members["arguments"]); len(a) > 0 && a[0] == '[' {
			var args []json.RawMessage
			e.structured = json.Unmarshal(a, &args) == nil
			for _, x := range args {
				e.arguments = append(e.arguments, text(x))
			}
		}
		e.path = e.file
		if !filepath.IsAbs(e.path) {
			e.path = absolute(filepath.Join(e.directory, e.file))
		}
		if _, listed := db.byPath[e.path]; !listed {
			db.byPath[e.path] = len(db.entries)
		}
		if _, listed := db.byName[e.file]; !listed {
			db.byName[e.file] = len(db.entries)
		}
		db.entries = append(db.entries, e)
	}
	return db
}

// absolute leaves an absolute path as it is written.
func absolute(p string) string {
	if a, err := filepath.Abs(p); err == nil && !filepath.IsAbs(p) {
		return a
	}
	return p
}

// splitCommand splits a command the way a shell does: quotes, and a backslash outside single ones.
func splitCommand(cmd string) []string {
	var out []string
	var cur strings.Builder
	started, single, double := false, false, false
	for i := 0; i < len(cmd); i++ {
		switch c := cmd[i]; {
		case c == '\\' && !single && i+1 < len(cmd):
			i++
			cur.WriteByte(cmd[i])
			started = true
		case c == '\'' && !double:
			single, started = !single, true
		case c == '"' && !single:
			double, started = !double, true
		case (c == ' ' || c == '\t') && !single && !double:
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if started {
		out = append(out, cur.String())
	}
	return out
}

// Args gives the arguments that decide how file is parsed; none where it is not listed.
func (db *Database) Args(file string) []string {
	at, listed := db.byPath[absolute(file)]
	if i, named := db.byName[file]; named && (!listed || i < at) {
		at, listed = i, true
	}
	if !listed {
		return nil
	}
	e := db.entries[at]
	args := e.arguments
	if !e.structured {
		args = splitCommand(e.command)
	}
	var out []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-I", "-isystem", "-include", "-iquote", "-idirafter":
			out = append(out, args[i])
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		default:
			if wanted(args[i]) {
				out = append(out, args[i])
			}
		}
	}
	return out
}

// Files gives every file the database lists, once, as an absolute path and in its order.
func (db *Database) Files() []string {
	var out []string
	for i, e := range db.entries {
		if db.byPath[e.path] == i {
			out = append(out, e.path)
		}
	}
	return out
}

// Find looks for a database beside file and in the directories above; empty where there is none.
func Find(file string) string {
	dir := filepath.Dir(absolute(file))
	for {
		if info, err := os.Stat(filepath.Join(dir, Name)); err == nil && !info.IsDir() {
			return filepath.Join(dir, Name)
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}
