package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/publish"
)

// publishing is what the command line asks for with --emit=publish.
type publishing struct {
	sources []publish.Source
	public  []string
	names   string // where the map from symbols to names goes
	out     string // a file, or for several sources a directory
	effects bool
}

const extension = ".koir.json"

var errNoInputs = errors.New("--effects cannot be published yet: --safety compares each description with the files its " +
	"facts were taken from, the format asks for at least one, and a published description names none. Leave --effects " +
	"out to publish what the ownership checks and the other checks of koichiro read")

// run writes the descriptions, and nothing if anything is refused.
func (p *publishing) run(stderr io.Writer) error {
	switch {
	case p.effects:
		return errNoInputs
	case p.out == "":
		return errors.New("--emit=publish needs -o: the name of the output is part of the symbols")
	case len(p.public) == 0:
		return errors.New("--emit=publish needs at least one --public=HEADER, which says what is public")
	}
	tag := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(filepath.Clean(p.out)), ".json"), ".koir")
	tag = regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(tag, "_")
	if strings.Trim(tag, "_") == "" {
		return errors.New("the name of the output has no letters: " + p.out)
	}
	several := len(p.sources) > 1
	if several && strings.HasSuffix(p.out, ".json") {
		return errors.New("a description is about one source, so for several -o names a directory, and " + p.out + " looks like a file")
	}
	if !several && !strings.HasSuffix(p.out, extension) {
		return errors.New("the name of a description ends in " + extension + ": " + p.out)
	}
	files := []string{p.out}
	if several {
		files = nil
		for i := range p.sources {
			files = append(files, filepath.Join(p.out, strconv.Itoa(i+1)+extension))
		}
		if err := onlyHolds(p.out, files); err != nil {
			return err
		}
	}
	if err := p.apart(files); err != nil {
		return err
	}

	result, err := publish.Describe(p.sources, publish.Options{Public: p.public, Tag: tag})
	if err != nil {
		return err
	}
	texts, err := result.Write()
	if err != nil {
		return err
	}
	for _, note := range result.Notes {
		fmt.Fprintln(stderr, "koichiro-c: note: "+note)
	}
	if p.names == "" {
		fmt.Fprintln(stderr, "koichiro-c: note: the original names of the symbols were not written; --names=FILE does that")
	} else if err := p.writeNames(files, tag, result.Names); err != nil {
		return err
	}
	if several {
		if err := os.MkdirAll(p.out, 0o755); err != nil {
			return err
		}
	}
	for i, file := range files {
		if err := os.WriteFile(file, texts[i], 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (p *publishing) writeNames(files []string, tag string, names map[string]string) error {
	of := map[string]string{}
	for i, file := range files {
		of[filepath.Base(file)] = p.sources[i].Path
	}
	text, err := json.MarshalIndent(map[string]any{"tag": tag, "sources": of, "symbols": names}, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.names, append(text, '\n'), 0o600)
}

// onlyHolds refuses a directory with files this run does not write: they would be handed out as well.
func onlyHolds(dir string, files []string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, e := range entries {
		ours := false
		for _, file := range files {
			ours = ours || filepath.Base(file) == e.Name() && e.Type().IsRegular()
		}
		if !ours {
			return fmt.Errorf("%s holds '%s', which this run does not write. Give a directory of its own", dir, e.Name())
		}
	}
	return nil
}

// apart refuses to write over what is read, and to put the names where they would be handed out.
func (p *publishing) apart(files []string) error {
	reads := append([]string(nil), p.public...)
	for _, s := range p.sources {
		reads = append(reads, s.Path)
	}
	for _, read := range reads {
		for _, file := range append(files[:len(files):len(files)], p.names) {
			if file != "" && sameFile(file, read) {
				return errors.New(file + " would be written over, and it is one of the files to read")
			}
		}
	}
	if p.names == "" {
		return nil
	}
	for _, file := range files {
		if sameFile(p.names, file) {
			return errors.New("--names and -o are the same file: " + file)
		}
	}
	if len(files) > 1 {
		out, names := place(p.out), place(p.names)
		if rel, err := filepath.Rel(out, names); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return errors.New("--names is in the directory that is handed out: " + p.names)
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	if place(a) == place(b) {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// place is where a path leads, also if nothing is there yet.
func place(path string) string {
	path, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	for rest := ""; ; {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(real, rest)
		}
		up := filepath.Dir(path)
		if up == path {
			return filepath.Join(path, rest)
		}
		path, rest = up, filepath.Join(filepath.Base(path), rest)
	}
}
