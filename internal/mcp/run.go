package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const defaultTimeout = 60_000 // milliseconds

// program is the koichiro that runs the checks: the one KOICHIRO_BIN names, or this one.
func program() (string, error) {
	if path := os.Getenv("KOICHIRO_BIN"); path != "" {
		return path, nil
	}
	return os.Executable()
}

// timeout is the time a check may take, in milliseconds.
func timeout(asked float64) int64 {
	if asked <= 0 {
		asked, _ = strconv.ParseFloat(os.Getenv("KOICHIRO_TIMEOUT_MS"), 64)
	}
	if !(asked >= 1) {
		return defaultTimeout
	}
	return int64(min(asked, 1e12)) // more would not fit into a time.Duration
}

// koichiro runs the checker in the directory the call names, and returns the JSON document it prints.
// The exit status says nothing more: a file that cannot be read is a finding in the document.
func koichiro(a *arguments, subject string, options ...string) ([]byte, error) {
	path, err := program()
	if err != nil {
		return nil, fmt.Errorf("failed to run koichiro: %w", err)
	}
	limit := timeout(a.TimeoutMs)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limit)*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append([]string{"--format=json"}, options...)...)
	cmd.Dir = a.Cwd
	cmd.WaitDelay = time.Second // for output that something it started holds open
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("koichiro timed out after %dms on %s", limit, subject)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, fmt.Errorf("failed to run koichiro (%s): %w", path, err)
	}
	if exit != nil && !exit.Exited() {
		return nil, fmt.Errorf("koichiro was killed (%v)", exit)
	}
	document := bytes.TrimSpace(out.Bytes())
	if len(document) == 0 {
		said := strings.TrimSpace(errOut.String())
		if said != "" {
			said = ": " + said
		}
		return nil, fmt.Errorf("koichiro produced no output (%v)%s", cmd.ProcessState, said)
	}
	return document, nil
}

// parse reads a document of koichiro. One without a list of findings must not pass for one that has
// found nothing.
func parse(document []byte, result any, findings func() bool) error {
	err := json.Unmarshal(document, result)
	if err == nil && !findings() {
		err = errors.New("it has no findings member")
	}
	if err != nil {
		return fmt.Errorf("could not parse koichiro output: %w\n%s", err, document)
	}
	return nil
}

func fenced(document []byte) string {
	return "```json\n" + strings.TrimSpace(string(document)) + "\n```"
}

// base is the last part of a path, with the separators of any system.
func base(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}
