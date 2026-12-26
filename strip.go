package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/report"
	"github.com/puffball1567/koichiro/internal/strip"
)

const stripUsage = "usage: koichiro strip [--dry-run] [--stdout] [--recursive] <file|dir> ..."

func isStrippable(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return report.IsCSource(path) || slices.Contains([]string{".h", ".hpp", ".hh", ".hxx"}, ext)
}

// stripFiles takes the annotations out of C and C++ files, in place unless asked otherwise.
func stripFiles(args []string, out io.Writer) error {
	var given, files []string
	dryRun, toStdout, recursive := false, false, false
	for _, a := range args {
		switch {
		case a == "--dry-run", a == "-n":
			dryRun = true
		case a == "--stdout":
			toStdout = true
		case a == "--recursive", a == "-r":
			recursive = true
		case strings.HasPrefix(a, "-"):
			return errors.New("strip: unknown option '" + a + "'")
		default:
			given = append(given, a)
		}
	}
	if len(given) == 0 {
		return errors.New("no files given\n" + stripUsage)
	}
	for _, path := range given {
		info, err := os.Stat(path)
		switch {
		case err != nil:
			return errors.New("strip: cannot find '" + path + "'")
		case !info.IsDir():
			files = append(files, path)
		case !recursive:
			return errors.New("strip: '" + path + "' is a directory (use --recursive)")
		default:
			err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() && isStrippable(p) {
					files = append(files, p)
				}
				return err
			})
			if err != nil {
				return fmt.Errorf("strip: %w", err)
			}
		}
	}
	slices.Sort(files)
	if toStdout && len(files) != 1 {
		return errors.New("strip: --stdout requires exactly one file")
	}
	total, changed := 0, 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("strip: %w", err)
		}
		text, removed := strip.Annotations(string(src))
		if toStdout {
			_, err := io.WriteString(out, text)
			return err
		}
		if removed == 0 {
			continue
		}
		total += removed
		changed++
		if dryRun {
			fmt.Fprintf(out, "%s: %d annotation(s) would be removed\n", file, removed)
			continue
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			return fmt.Errorf("strip: %w", err)
		}
		fmt.Fprintf(out, "%s: removed %d annotation(s)\n", file, removed)
	}
	verb := "removed"
	if dryRun {
		verb = "would remove"
	}
	fmt.Fprintf(out, "── koichiro strip: %s %d annotation(s) in %d of %d file(s)\n", verb, total, changed, len(files))
	return nil
}
