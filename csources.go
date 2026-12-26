package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/puffball1567/koichiro/internal/compiledb"
	"github.com/puffball1567/koichiro/internal/engine"
	"github.com/puffball1567/koichiro/internal/frontend"
	"github.com/puffball1567/koichiro/internal/report"
	"github.com/puffball1567/koichiro/internal/share"
)

// compilation gives the compiler arguments of each file.
type compilation struct {
	database string // empty: the one found beside the file or above it
	extra    []string
	read     map[string]*compiledb.Database
}

func (c *compilation) open(path string) *compiledb.Database {
	db := c.read[path]
	if db == nil {
		db = compiledb.Read(path)
		if c.read == nil {
			c.read = map[string]*compiledb.Database{}
		}
		c.read[path] = db
	}
	return db
}

func (c *compilation) args(file string) []string {
	path := c.database
	if path == "" {
		path = compiledb.Find(file)
	}
	var args []string
	if path != "" {
		args = c.open(path).Args(file)
	}
	return append(args, c.extra...)
}

// projectFiles returns the files of a project, which its compilation database lists.
func projectFiles(o *options, c *compilation) ([]string, error) {
	path := o.projectDatabase
	if path == "" {
		path = c.database
	}
	if path == "" {
		dir, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		from := filepath.Join(dir, compiledb.Name)
		if len(o.files) > 0 {
			from = o.files[0]
		}
		path = compiledb.Find(from)
	}
	if info, err := os.Stat(path); path == "" || err != nil || info.IsDir() {
		return nil, errors.New("--project needs a " + compiledb.Name + " (none found)")
	}
	if c.database == "" {
		c.database = path
	}
	files := c.open(path).Files()
	if len(files) == 0 {
		return nil, errors.New(path + " lists no source files")
	}
	return files, nil
}

// load reads the files of a run. A contract holds for the callers in every file, so a C file is read
// once more where another file declares something it does not about a function it calls. A project
// whose headers say it all is read once.
func load(files []string, c *compilation) ([]engine.Input, error) {
	inputs := make([]engine.Input, len(files))
	var requests []frontend.Request
	var at []int // the input each request is for
	for i, file := range files {
		if report.IsCSource(file) {
			requests = append(requests, frontend.Request{Path: file, Args: c.args(file)})
			at = append(at, i)
		} else {
			inputs[i] = read(file)
		}
	}
	if len(requests) == 0 {
		return inputs, nil
	}
	prototypes := make([][]string, len(files))
	describe := func() error {
		described, err := frontend.Describe(requests)
		for k, f := range described {
			inputs[at[k]] = engine.Input{Path: requests[k].Path, Description: f.Description, Err: f.Err, FromSource: true}
			prototypes[at[k]] = f.Prototypes
		}
		return err
	}
	if err := describe(); err != nil || len(files) == 1 {
		return inputs, err
	}

	var pool share.Pool
	declared := engine.Declarations(inputs)
	for i, d := range declared {
		if d.Err != nil {
			continue
		}
		var functions []share.Function
		if !inputs[i].FromSource {
			for _, f := range d.Functions {
				functions = append(functions, share.Function(f))
			}
		}
		pool.Add(d.Contracts, d.Resources, d.DeepFrees, functions)
	}
	first, firstAt := requests, at
	requests, at = nil, nil
	for k, i := range firstAt {
		d := declared[i]
		if d.Err != nil {
			continue
		}
		if missing := pool.Missing(d.Contracts, d.Resources, prototypes[i]); !missing.Empty() {
			first[k].Shared = missing
			requests, at = append(requests, first[k]), append(at, i)
		}
	}
	return inputs, describe()
}

// dump writes the statements the functions of each file were lowered to.
func dump(files []string, c *compilation, out io.Writer) error {
	for _, file := range files {
		if !report.IsCSource(file) {
			in := read(file)
			if in.Err == nil {
				in.Err = engine.Dump(out, in)
			}
			if in.Err != nil {
				return fmt.Errorf("%s: %w", file, in.Err)
			}
			continue
		}
		text, err := frontend.Dump(file, c.args(file))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, text); err != nil {
			return err
		}
	}
	return nil
}
