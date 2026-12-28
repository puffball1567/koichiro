package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type rpcAnswer struct {
	ID     int
	Result struct {
		IsError   bool
		Content   []struct{ Text string }
		Contents  []struct{ URI, Text string }
		Tools     []struct{ Name, Description string }
		Resources []struct{ URI string }
	}
	Error *struct{ Message string }
}

// ask gives the server one request, as a client that has just started it.
func ask(t *testing.T, method string, params any) *rpcAnswer {
	t.Helper()
	var in, out, errOut bytes.Buffer
	enc := json.NewEncoder(&in)
	for _, message := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18"}},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 2, "method": method, "params": params},
	} {
		if err := enc.Encode(message); err != nil {
			t.Fatal(err)
		}
	}
	if err := serveMCP(nil, &in, &out, &errOut); err != nil || errOut.Len() > 0 {
		t.Fatalf("%v, %s", err, &errOut)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var a rpcAnswer
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &a); err != nil || len(lines) != 2 || a.ID != 2 || a.Error != nil {
		t.Fatalf("%v: %s", err, &out)
	}
	return &a
}

func callTool(t *testing.T, name string, arguments map[string]any) *rpcAnswer {
	t.Helper()
	return ask(t, "tools/call", map[string]any{"name": name, "arguments": arguments})
}

// matches compares a text with expressions; one that starts with ! must not match.
func matches(t *testing.T, text string, expressions ...string) {
	t.Helper()
	for _, e := range expressions {
		e, not := strings.CutPrefix(e, "!")
		if regexp.MustCompile(e).MatchString(text) == not {
			t.Errorf("%q: matches %v in\n%s", e, not, text)
		}
	}
}

// useSelf makes the test binary the koichiro that the server starts.
func useSelf(t *testing.T) {
	needFrontEnd(t)
	t.Setenv("KOICHIRO_BIN", "")
	t.Setenv(asProgram, "1")
}

// What an agent is told about files. The summary alone must say what the result covers.
func TestMCPCheckMemory(t *testing.T) {
	useSelf(t)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dash := t.TempDir()
	defect, err := os.ReadFile("tests/c/t01_double_free.c")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dash, "-double_free.c"), defect, 0o600); err != nil {
		t.Fatal(err)
	}
	const scope = "Scope — the result covers only this:"
	for _, c := range []struct {
		name, file, cwd string
		want            []string
	}{
		{"discarded result", filepath.Join(here, "tests/c/t38_must_use_discarded.c"), "", []string{"UNUSED_MUST_USE"}},
		{"double free", filepath.Join(here, "tests/c/t01_double_free.c"), "", []string{"DOUBLE_FREE", scope}},
		{"counted references", "tests/c/t328_refcount_over_release.c", "",
			[]string{"COUNT_OVER_RELEASE", "COUNT_USE_AFTER_RELEASE"}},
		{"relative to cwd", "t01_double_free.c", filepath.Join(here, "tests/c"), []string{"DOUBLE_FREE"}},
		{"name like an option", "-double_free.c", dash, []string{"DOUBLE_FREE"}},
		{"no findings", "tests/c/t07_ok.c", "", []string{
			`^koichiro: no findings in 1 file\(s\) from the checks that ran`, `!\bclean\b|\bsafe\b`,
			"ownership, lifetime and null .*: checked in every function",
			"NOT checked anywhere: bounds \\(`@spatial`\\); locks \\(`@threadsafe`\\); initialisation",
			"no function is adopted with `@koichiro`, so nothing here is `verified`"}},
		{"partly adopted", "testdata/mcp/partly_adopted.c", "", []string{"^koichiro: no findings",
			`checked in 1 of 2 functions; NOT checked in partly_adopted\.c: not_adopted`}},
		{"trusted", "testdata/mcp/trusted.c", "", []string{`verified \(nothing taken on trust\): 0 of 2`,
			"bodies were not analysed: release_elsewhere",
			"`@unsafe` \\(asserted by the author, not checked\\): vouched \\(line 17: [A-Z_]+\\)"}},
		{"left unchecked", "tests/c/t340_checks_over_all_functions.c", "",
			[]string{`2 of 4 function\(s\) hold code a check looks at but did not run on: bounds in 1; initialisation in 1`}},
		{"all enabled", "tests/c/t341_checks_all_enabled.c", "",
			[]string{`all 3 function\(s\): every check either ran or had nothing to look at`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := callTool(t, "check_memory_safety", map[string]any{"files": []string{c.file}, "cwd": c.cwd})
			if a.Result.IsError || len(a.Result.Content) != 2 {
				t.Fatalf("%+v", a.Result)
			}
			matches(t, a.Result.Content[0].Text, c.want...)
			document := strings.TrimSuffix(strings.TrimPrefix(a.Result.Content[1].Text, "```json\n"), "\n```")
			var result struct{ Tool string }
			if err := json.Unmarshal([]byte(document), &result); err != nil || result.Tool != "koichiro" {
				t.Errorf("%v: the document is\n%s", err, document)
			}
		})
	}
}

func TestMCPCheckConfigured(t *testing.T) {
	useSelf(t)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, project, cwd string
		want               []string
	}{
		{"violation", filepath.Join(here, "demo/safety/project.json"), "", []string{"NOT ACCEPTED", "FORBIDDEN_EFFECT",
			`irq_entry \[interrupt`, `!- pure_entry \[`, "To resolve:", "Scope — the result covers only this"}},
		{"relative to cwd", "project.json", filepath.Join(here, "demo/safety"), []string{"FORBIDDEN_EFFECT"}},
		{"refused", "demo/safety/board.contracts.json", "", []string{"checked NOTHING"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := callTool(t, "check_configured_safety", map[string]any{"project": c.project, "cwd": c.cwd})
			if a.Result.IsError || len(a.Result.Content) != 2 {
				t.Fatalf("%+v", a.Result)
			}
			matches(t, a.Result.Content[0].Text, c.want...)
		})
	}
}

func TestMCPLists(t *testing.T) {
	names := map[string]string{}
	for _, tool := range ask(t, "tools/list", nil).Result.Tools {
		names[tool.Name] = tool.Description
	}
	if len(names) != 3 || names["check_configured_safety"] == "" || names["explain_finding"] == "" {
		t.Errorf("the tools are %v", names)
	}
	matches(t, names["check_memory_safety"], "Do not repeat in ordinary comments what an annotation already declares")
	want := map[string][]string{
		"koichiro://annotations": {"@must_use", "not `free\\(p\\);  /\\* release the buffer \\*/`"},
		"koichiro://safety":      {`@verify\(interrupt\)`, "acceptedAssumptions"},
		"koichiro://patterns": {"FREE_INTERIOR", "indexed by intent", "Hand ownership to a callee that frees it",
			"LOCK_ORDER_VIOLATION", "UNVALIDATED_SIZE", "real: CVE-2014-0160", "!catalogue}}"},
	}
	resources := ask(t, "resources/list", nil).Result.Resources
	if len(resources) != len(want) {
		t.Errorf("the resources are %v", resources)
	}
	for _, r := range resources {
		contents := ask(t, "resources/read", map[string]any{"uri": r.URI}).Result.Contents
		if len(contents) != 1 || contents[0].URI != r.URI || want[r.URI] == nil {
			t.Fatalf("%s: %v", r.URI, contents)
		}
		matches(t, contents[0].Text, append(want[r.URI], "!\r")...)
	}
}

func TestMCPExplain(t *testing.T) {
	states := []string{`A — what triggers it \(RED\)`, "B — why a half-fix stays RED", `C — the fix \(GREEN\)`}
	for code, want := range map[string][]string{
		"WRONG_DEALLOCATOR":      append(states, "Fixing `WRONG_DEALLOCATOR`", "g_free"),
		"COUNT_SLOT_OVERWRITTEN": {`C — the fix \(GREEN\)`, "@refcounted"},
		"USE_AFTER_FREE":         {"Provenance:", "CVE-2018-16840"},
		"CWE-833":                {"DOUBLE_LOCK", "LOCK_ORDER_VIOLATION"},
		" cwe833\n":              {"DOUBLE_LOCK", "LOCK_ORDER_VIOLATION"},
		"NOPE":                   {"No worked A/B/C example", "LEAK, "},
		"UNSETTLED_EFFECT":       {"Resolving `UNSETTLED_EFFECT`", "To|Write the constant at the call"},
		"UNRESOLVED_EFFECT_CALL": {"function pointer", "koichiro://safety", `A — what triggers it \(not accepted\)`,
			"B — why a half-fix is still not accepted", `C — the fix \(accepted\)`, "`project\\.json`",
			`koichiro: not accepted \(unverified\): UNRESOLVED_EFFECT_CALL`, `koichiro: accepted \(verified\)`},
	} {
		a := callTool(t, "explain_finding", map[string]any{"code": code})
		if a.Result.IsError {
			t.Errorf("%q is an error", code)
		}
		matches(t, a.Result.Content[0].Text, want...)
	}
	for _, code := range []string{"FORBIDDEN_EFFECT", "MISSING_EFFECT_CONTRACT", "INCOMPLETE_EFFECT_CONTRACT",
		"UNSUPPORTED_EFFECT_MODEL", "CONTRACT_EFFECT_MISMATCH", "CONTRACT_BODY_UNVERIFIED", "CONTRACT_STORE_UNKNOWN",
		"UNACCEPTED_ASSUMPTION", "SAFETY_INPUT_ERROR"} {
		matches(t, callTool(t, "explain_finding", map[string]any{"code": code}).Result.Content[0].Text,
			`C — the fix \(accepted\)`, `koichiro: not accepted \([a-z]+\): `+code)
	}
}

// Every example of the corpus can be shown, each of its states has code, and B and C an explanation.
func TestMCPExamples(t *testing.T) {
	text, err := material.ReadFile("demo/juliet/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Entries []struct {
			Class  []string
			Intent string
		}
	}
	if err := json.Unmarshal(text, &manifest); err != nil || len(manifest.Entries) == 0 {
		t.Fatalf("%d entries (%v)", len(manifest.Entries), err)
	}
	for _, e := range manifest.Entries {
		for _, code := range e.Class {
			shown := callTool(t, "explain_finding", map[string]any{"code": code}).Result.Content[0].Text
			if !strings.Contains(shown, "Intent: "+e.Intent+". ") {
				t.Errorf("%s: %q is not shown", code, e.Intent)
			}
			// an original from the test suite has no comment about itself
			matches(t, shown, "!## [BC][^#]*\nWhy: *\n", "!```c\n+```")
		}
	}
}

// A client waits for each answer before it asks again, and ends the server by closing its input.
func TestMCPProgram(t *testing.T) {
	cmd := exec.Command(os.Args[0], "mcp")
	cmd.Env = append(os.Environ(), asProgram+"=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	answers := bufio.NewReader(out)
	for range 2 {
		if _, err := in.Write([]byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}` + "\n")); err != nil {
			t.Fatal(err)
		}
		if line, err := answers.ReadString('\n'); line != `{"jsonrpc":"2.0","id":7,"result":{}}`+"\n" {
			t.Errorf("the answer is %q (%v)", line, err)
		}
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	if err := serveMCP([]string{"--port"}, nil, nil, nil); err == nil {
		t.Error("an unknown argument is accepted")
	}
}
