// Package frontend runs koichiro-c, the C/C++ front end, which is a program of its own so that
// koichiro needs no compiler library. A koichiro-c that has been started answers for one file after
// another. All functions can be called from several goroutines.
package frontend

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
	"github.com/puffball1567/koichiro/internal/report"
)

// ErrUnavailable is wrapped by the errors that say that the front end cannot be used at all. Any
// other error is about one file.
var ErrUnavailable = errors.New("the C/C++ front end is not available")

type unavailable struct{ message string }

func (e unavailable) Error() string { return e.message }
func (e unavailable) Unwrap() error { return ErrUnavailable }

const program = "koichiro-c"

// find looks for koichiro-c beside the running program and then on PATH.
func find() (string, error) {
	name := program
	if runtime.GOOS == "windows" {
		name += ".exe"
		// Else a file of that name in the working directory would hide the one on PATH.
		os.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	}
	if self, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(self), name)
		if info, err := os.Stat(beside); err == nil && !info.IsDir() {
			return beside, nil
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", unavailable{"C and C++ files are read by " + program +
			", which was found neither beside koichiro nor on PATH; nothing was analysed"}
	}
	return path, nil
}

// server is a running koichiro-c.
type server struct {
	cmd      *exec.Cmd
	in       io.WriteCloser
	out      *bufio.Reader
	errors   *bytes.Buffer
	greeting Greeting
}

func start() (*server, error) {
	path, err := find()
	if err != nil {
		return nil, err
	}
	s := &server{cmd: exec.Command(path, ServeOption), errors: new(bytes.Buffer)}
	s.cmd.Stderr = s.errors
	failed := func(err error) error { return unavailable{fmt.Sprintf("cannot start %s: %v", path, err)} }
	if s.in, err = s.cmd.StdinPipe(); err != nil {
		return nil, failed(err)
	}
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, failed(err)
	}
	s.out = bufio.NewReaderSize(out, 1<<16)
	if err := s.cmd.Start(); err != nil {
		return nil, failed(err)
	}
	if err := s.read(&s.greeting); err != nil {
		return nil, failed(s.stopped())
	}
	if s.greeting.Version != report.Version {
		s.close()
		return nil, unavailable{fmt.Sprintf("%s is version %s, and this is koichiro %s", path, s.greeting.Version, report.Version)}
	}
	if s.greeting.Err != "" {
		s.close()
		return nil, unavailable{strings.TrimPrefix(s.greeting.Err, "koichiro: ")}
	}
	return s, nil
}

func (s *server) read(v any) error {
	line, err := s.out.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(line, v)
}

func (s *server) close() {
	s.in.Close()
	s.cmd.Wait()
}

// stopped ends a server that no longer answers as agreed, and says what became of it.
func (s *server) stopped() error {
	s.cmd.Process.Kill()
	err := s.cmd.Wait()
	said, _, _ := strings.Cut(strings.TrimSpace(s.errors.String()), "\n")
	return fmt.Errorf("%s stopped (%v): %s", program, err, said)
}

func (s *server) ask(r *Request) (reply Reply, body []byte, err error) {
	line, err := json.Marshal(r)
	if err != nil {
		return reply, nil, err
	}
	if _, err = s.in.Write(append(line, '\n')); err == nil {
		err = s.read(&reply)
	}
	if err == nil {
		body = make([]byte, reply.Size)
		_, err = io.ReadFull(s.out, body)
	}
	return reply, body, err
}

// idle holds the servers that wait for a request.
var idle struct {
	sync.Mutex
	servers []*server
}

func acquire() (*server, error) {
	idle.Lock()
	if n := len(idle.servers); n > 0 {
		s := idle.servers[n-1]
		idle.servers = idle.servers[:n-1]
		idle.Unlock()
		return s, nil
	}
	idle.Unlock()
	return start()
}

func release(s *server) {
	idle.Lock()
	defer idle.Unlock()
	idle.servers = append(idle.servers, s)
}

func ask(r *Request) (Reply, []byte, error) {
	s, err := acquire()
	if err != nil {
		return Reply{}, nil, err
	}
	reply, body, err := s.ask(r)
	if err != nil {
		return reply, nil, fmt.Errorf("%s was not analysed: %w", r.Path, s.stopped())
	}
	release(s)
	if reply.Refused {
		return reply, nil, errors.New(reply.Message)
	}
	return reply, body, nil
}

// ClangVersion returns what clang says its version is.
func ClangVersion() (string, error) {
	s, err := acquire()
	if err != nil {
		return "", err
	}
	defer release(s)
	return s.greeting.Clang, nil
}

// Effects returns the facts of the configured checks for a file, and nothing else about it. args are
// the arguments for the compiler. A compiler warning refuses the file as an error does.
func Effects(source string, args []string) (*ir.Description, error) {
	d, _, err := describe(&Request{Path: source, Args: args, Want: WantEffects})
	return d, err
}

// Dump returns the lowered statements of a file as text.
func Dump(source string, args []string) (string, error) {
	_, text, err := ask(&Request{Path: source, Args: args, Want: WantDump})
	return string(text), err
}

// File is what the front end says about one file.
type File struct {
	Description *ir.Description
	Prototypes  []string // the functions it declares and does not define, by identity
	Err         error    // why it was not read
}

func describe(r *Request) (*ir.Description, []string, error) {
	reply, body, err := ask(r)
	if err != nil {
		return nil, nil, err
	}
	d, err := koir.Read(bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: the description made of it cannot be read: %w", r.Path, err)
	}
	return d, reply.Prototypes, nil
}

// Describe reads files, several at a time, and returns one result for each request. The error says
// that the front end cannot be used.
func Describe(requests []Request) ([]File, error) {
	files := make([]File, len(requests))
	next := make(chan int)
	var working sync.WaitGroup
	for range min(len(requests), runtime.GOMAXPROCS(0)) {
		working.Go(func() {
			for i := range next {
				r := requests[i]
				r.Want = WantDescription
				f := &files[i]
				f.Description, f.Prototypes, f.Err = describe(&r)
			}
		})
	}
	for i := range requests {
		next <- i
	}
	close(next)
	working.Wait()
	for _, f := range files {
		if errors.Is(f.Err, ErrUnavailable) {
			return nil, f.Err
		}
	}
	return files, nil
}
