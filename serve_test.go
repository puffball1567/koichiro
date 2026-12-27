package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// asServer makes the test binary answer for one run of koichiro after another, which saves the suites
// in tests/ the start of koichiro and koichiro-c for each; see tests/run_suite.py. It reads the
// arguments of a run as a line of JSON and writes what koichiro would have printed.
const asServer = "KOICHIRO_TEST_AS_SERVER"

func serveRuns() error {
	requests, answers := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for requests.More() {
		var args []string
		if err := requests.Decode(&args); err != nil {
			return err
		}
		var out, errOut bytes.Buffer
		status, err := run(args, &out, &errOut)
		if err != nil { // as in main
			fmt.Fprintf(&errOut, "koichiro: %v\n", err)
			status = refused
		}
		if err := answers.Encode(map[string]any{"status": status, "out": out.String(), "err": errOut.String()}); err != nil {
			return err
		}
	}
	return nil
}
