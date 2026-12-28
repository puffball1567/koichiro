// Command koichiro-c is the C/C++ front end: it reads a file and writes its description.
//
//	koichiro-c [--effects] [--compile-commands=PATH] [-o OUT] <file> [clang args] [-- clang args]
//	koichiro-c --emit=publish --public=HEADER... [--names=FILE] -o OUT <file>... [-- clang args]
//
// With --emit=publish the description holds no internal names, paths or texts and can be handed out
// beside a binary; see package publish.
//
// The description goes to standard output, or to the file given with -o. The exit status is 0 when
// it was written and 2 when the file was refused, with the reason on standard error.
//
// The command koichiro starts it with --serve and asks for one file after another; see package
// frontend.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/puffball1567/koichiro/internal/cfront"
	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/compiledb"
	"github.com/puffball1567/koichiro/internal/frontend"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/publish"
)

const usage = "usage: koichiro-c [--effects] [--compile-commands=PATH] [-o OUT] <file> [-- <clang args>]\n" +
	"       koichiro-c --emit=publish --public=HEADER... [--names=FILE] [--compile-commands=PATH] -o OUT <file>... [-- <clang args>]"

func main() {
	if len(os.Args) == 2 && os.Args[1] == frontend.ServeOption {
		if err := serve(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "koichiro-c:", err)
			os.Exit(2)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	var files, extra, public []string
	var database, out, names string
	emit := "full"
	effects, after := false, false
	refuse := func(message string) int {
		fmt.Fprintln(stderr, message)
		return 2
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case after:
			extra = append(extra, a)
		case a == "--":
			after = true
		case a == "--version":
			if err := clang.Load(); err != nil {
				return refuse(err.Error())
			}
			fmt.Fprintln(stdout, "koichiro-c ("+clang.Clang_getClangVersion()+")")
			return 0
		case a == "--effects":
			effects = true
		case strings.HasPrefix(a, "--emit="):
			emit = strings.TrimPrefix(a, "--emit=")
		case strings.HasPrefix(a, "--public="):
			public = append(public, strings.TrimPrefix(a, "--public="))
		case strings.HasPrefix(a, "--names="):
			names = strings.TrimPrefix(a, "--names=")
		case a == "-o" && i+1 < len(args):
			i++
			out = args[i]
		case strings.HasPrefix(a, "--compile-commands="):
			database = strings.TrimPrefix(a, "--compile-commands=")
		case strings.HasPrefix(a, "-"):
			extra = append(extra, a)
		default:
			files = append(files, a)
		}
	}
	argumentsOf := func(file string) []string {
		if effects { // a project of the configured checks gives all arguments itself
			return extra
		}
		path := database
		if path == "" {
			path = compiledb.Find(file)
		}
		return append(compiledb.Read(path).Args(file), extra...)
	}
	switch emit {
	case "full":
		if len(public) > 0 || names != "" {
			return refuse("--public and --names belong to --emit=publish")
		}
	case "publish":
		if len(files) == 0 {
			return refuse(usage)
		}
		p := publishing{public: public, names: names, out: out, effects: effects}
		for _, file := range files {
			p.sources = append(p.sources, publish.Source{Path: file, Args: argumentsOf(file)})
		}
		if err := p.run(stderr); err != nil {
			return refuse("koichiro-c: " + err.Error())
		}
		return 0
	default:
		return refuse("--emit is 'full' or 'publish', not '" + emit + "'")
	}
	if len(files) != 1 {
		return refuse(usage)
	}
	file := files[0]
	d, err := cfront.Describe(file, argumentsOf(file), cfront.Options{Effects: effects})
	if err != nil {
		return refuse(err.Error())
	}
	var text bytes.Buffer
	if err := koir.Write(&text, d.Description); err != nil {
		return refuse("koichiro-c: " + err.Error())
	}
	if out != "" {
		err = os.WriteFile(out, text.Bytes(), 0o644)
	} else {
		w := bufio.NewWriter(stdout)
		text.WriteTo(w)
		err = w.Flush()
	}
	if err != nil {
		return refuse("koichiro-c: " + err.Error())
	}
	return 0
}
