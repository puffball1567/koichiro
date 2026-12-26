package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/puffball1567/koichiro/internal/cfront"
	"github.com/puffball1567/koichiro/internal/clang"
	"github.com/puffball1567/koichiro/internal/frontend"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/report"
)

// serve answers requests until there are no more. The protocol is described in package frontend.
func serve(in io.Reader, out io.Writer) error {
	w := bufio.NewWriter(out)
	lines := json.NewEncoder(w)
	say := func(line any, body []byte) error {
		if err := lines.Encode(line); err != nil {
			return err
		}
		w.Write(body)
		return w.Flush()
	}
	hello := frontend.Greeting{Version: report.Version}
	if err := clang.Load(); err != nil {
		hello.Err = err.Error()
	} else {
		hello.Clang = clang.Clang_getClangVersion()
	}
	if err := say(hello, nil); err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	requests := json.NewDecoder(in)
	for {
		var r frontend.Request
		if err := requests.Decode(&r); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		body, prototypes, err := answer(&r)
		reply := frontend.Reply{Prototypes: prototypes, Size: len(body)}
		if err != nil {
			reply.Refused, reply.Message = true, err.Error()
		}
		if err := say(reply, body); err != nil {
			return err
		}
		// clang makes the directory of a -working-directory argument that of the process
		if err := os.Chdir(dir); err != nil {
			return err
		}
	}
}

func answer(r *frontend.Request) (body []byte, prototypes []string, err error) {
	if r.Want == frontend.WantDump {
		text, err := cfront.Dump(r.Path, r.Args)
		return []byte(text), nil, err
	}
	effects := r.Want == frontend.WantEffects
	u, err := cfront.Describe(r.Path, r.Args, cfront.Options{EffectsOnly: effects, AllFacts: !effects, Shared: r.Shared})
	if err != nil {
		return nil, nil, err
	}
	var text bytes.Buffer
	if err := koir.Write(&text, u.Description); err != nil {
		return nil, nil, err
	}
	return text.Bytes(), u.Prototypes, nil
}
