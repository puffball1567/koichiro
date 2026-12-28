package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pretend makes the test binary a koichiro that does what the variable says.
const pretend = "KOICHIRO_TEST_PRETEND"

func TestMain(m *testing.M) {
	switch what := os.Getenv(pretend); what {
	case "":
		os.Exit(m.Run())
	case "silent":
		fmt.Fprintln(os.Stderr, "  nothing to say ")
		os.Exit(3)
	case "slow":
		time.Sleep(time.Minute)
	case "arguments":
		text, err := json.Marshal(os.Args[1:])
		fmt.Printf(`{"findings": [], "arguments": %s}`, text)
		if err != nil {
			os.Exit(1)
		}
	default:
		fmt.Println(what)
	}
}

// talk gives the server lines and returns its answers.
func talk(t *testing.T, lines ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := Serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errOut, new(Material)); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func request(method, params string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
}

func TestInitialize(t *testing.T) {
	for asked, want := range map[string]string{"2025-11-25": "2025-11-25", "2025-06-18": "2025-06-18", "2025-03-26": "2025-03-26",
		"2024-11-05": "2024-11-05", "2024-10-07": "2024-10-07", "2099-01-01": "2025-11-25", "": "2025-11-25"} {
		got := talk(t, request("initialize", `{"protocolVersion":"`+asked+`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`))
		for _, part := range []string{`"protocolVersion":"` + want + `"`, `"tools":{`, `"resources":{`, `"name":"koichiro-mcp"`} {
			if !strings.Contains(got, part) {
				t.Errorf("%q: no %s in %s", asked, part, got)
			}
		}
	}
}

// Each line and the whole of what the server answers to it.
func TestMessages(t *testing.T) {
	pong := func(id string) string { return `{"jsonrpc":"2.0","id":` + id + `,"result":{}}` }
	failed := func(id string, code int, message string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%q}}`, id, code, message)
	}
	invalid := func(message string) string { return failed("1", invalidParams, message) }
	toolError := func(message string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":%q}],"isError":true}}`, message)
	}
	for _, c := range [][2]string{
		{request("ping", "{}"), pong("1")},
		{`{"jsonrpc":"2.0","id":"a<b","method":"ping"}`, pong(`"a<b"`)},
		{`{"jsonrpc":"2.0","id":-3,"method":"ping"}` + "\r", pong("-3")},
		{`{"jsonrpc":"2.0","id":12345678901234567890,"method":"ping","more":1}`, pong("12345678901234567890")},
		// what has an id that can be answered to is answered
		{`{"jsonrpc":"1.0","id":4,"method":"ping"}`, failed("4", invalidRequest, "not a request of JSON-RPC 2.0")},
		{`{"id":4,"method":"ping"}`, failed("4", invalidRequest, "not a request of JSON-RPC 2.0")},
		{`{"jsonrpc":"2.0","id":4}`, failed("4", invalidRequest, "not a request of JSON-RPC 2.0")},
		{`{"jsonrpc":"2.0","id":4,"method":3}`, failed("4", invalidRequest, "not a request of JSON-RPC 2.0")},
		{request("ping", "[]"), failed("1", invalidRequest, "params is not an object")},
		{request("ping", "null"), pong("1")},
		// what has none is not
		{`{`, ""}, {`not json`, ""}, {``, ""}, {`[]`, ""}, {`null`, ""}, {`3`, ""}, {`{}`, ""},
		{`[{"jsonrpc":"2.0","id":3,"method":"ping"}]`, ""},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, ""},
		{`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`, ""},
		{`{"jsonrpc":"2.0","id":{},"method":"ping"}`, ""},
		{`{"JSONRPC":"2.0","ID":1,"METHOD":"ping"}`, ""},
		// notifications and responses
		{`{"jsonrpc":"2.0","method":"tools/list"}`, ""},
		{`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}}`, ""},
		{`{"jsonrpc":"2.0","id":4,"result":{}}`, ""},
		{`{"jsonrpc":"2.0","id":4,"error":{"code":1,"message":"x"}}`, ""},

		{request("prompts/list", "{}"), failed("1", methodNotFound, "Method not found")},
		{request("resources/templates/list", "{}"), `{"jsonrpc":"2.0","id":1,"result":{"resourceTemplates":[]}}`},
		{request("initialize", "{}"), invalid("initialize needs the protocolVersion of the client")},
		{request("resources/read", "{}"), invalid("resources/read needs a uri")},
		{request("resources/read", `{"uri":"koichiro://nope"}`), invalid("MCP error -32602: Resource koichiro://nope not found")},
		{request("tools/call", "{}"), invalid("tools/call needs the name of a tool")},
		{request("tools/call", `{"name":"explain_finding","arguments":[]}`), invalid("the arguments of a tool are an object")},
		{request("tools/call", `{"name":"nope"}`), toolError("MCP error -32602: Tool nope not found")},
	} {
		if got := strings.TrimSuffix(talk(t, c[0]), "\n"); got != c[1] {
			t.Errorf("%s: answered\n%s, want\n%s", c[0], got, c[1])
		}
		// the server goes on
		if got := talk(t, c[0], `{"jsonrpc":"2.0","id":99,"method":"ping"}`); !strings.HasSuffix(got, pong("99")+"\n") {
			t.Errorf("%s: then answered %s", c[0], got)
		}
	}
	var out bytes.Buffer
	if err := Serve(strings.NewReader(request("ping", "{}")), &out, &out, new(Material)); err != nil || out.Len() > 0 {
		t.Errorf("a line that does not end: %v, %s", err, &out)
	}
	long := strings.Repeat("x", 3<<20)
	if got := talk(t, request(long, "{}"), request("ping", "{}")); !strings.HasSuffix(got, pong("1")+"\n") {
		t.Errorf("after a long line: %s", got)
	}
}

func TestArguments(t *testing.T) {
	t.Setenv("KOICHIRO_BIN", filepath.Join(t.TempDir(), "missing"))
	for _, c := range []struct{ tool, arguments, message string }{
		{"check_memory_safety", `{}`, "files is required"},
		{"check_memory_safety", `{"Files":["a.c"]}`, "files is required"},
		{"check_memory_safety", `{"files":[]}`, "files must have at least 1 item(s)"},
		{"check_memory_safety", `{"files":"a.c"}`, "files must be of type array"},
		{"check_memory_safety", `{"files":null}`, "files must be of type array"},
		{"check_memory_safety", `{"files":["a.c",1]}`, "files[1] must be of type string"},
		{"check_memory_safety", `{"files":["a.c"],"clangArgs":"-I"}`, "clangArgs must be of type array"},
		{"check_memory_safety", `{"files":["a.c"],"cwd":1,"compileCommands":{}}`,
			"compileCommands must be of type string; cwd must be of type string"},
		{"check_memory_safety", `{"files":["a.c"],"timeoutMs":0}`, "timeoutMs must be greater than 0"},
		{"check_memory_safety", `{"files":["a.c"],"timeoutMs":1.5}`, "timeoutMs must be of type integer"},
		{"check_memory_safety", `{"files":["a.c"],"timeoutMs":"5"}`, "timeoutMs must be of type integer"},
		{"check_memory_safety", `{"files":["a.c"],"timeoutMs":1e999}`, "timeoutMs "},
		{"check_memory_safety", `{"files":["a.c"],"timeoutMs":1e300,"other":1}`, "failed to run koichiro ("},
		{"check_configured_safety", `{}`, "project is required"},
		{"check_configured_safety", `{"project":3}`, "project must be of type string"},
		{"check_configured_safety", `{"project":"p.json"}`, "failed to run koichiro ("},
		{"explain_finding", `{}`, "code is required"},
		{"explain_finding", `{"code":null}`, "code must be of type string"},
	} {
		got := talk(t, request("tools/call", `{"name":"`+c.tool+`","arguments":`+c.arguments+`}`))
		if !strings.Contains(got, c.message) || !strings.Contains(got, `"isError":true`) {
			t.Errorf("%s %s: %s", c.tool, c.arguments, got)
		}
	}
}

// What a koichiro that does not do its work is reported as: never as a result without findings.
func TestBrokenProgram(t *testing.T) {
	t.Setenv("KOICHIRO_BIN", os.Args[0])
	for _, c := range [][2]string{
		{"silent", "koichiro produced no output (exit status 3): nothing to say"},
		{"slow", "koichiro timed out after 300ms on "},
		{"not json", "could not parse koichiro output: "},
		{"{}", "could not parse koichiro output: it has no findings member"},
		{`{"findings": 1}`, "could not parse koichiro output: "},
	} {
		t.Setenv(pretend, c[0])
		t.Setenv("KOICHIRO_TIMEOUT_MS", "")
		if c[0] == "slow" {
			t.Setenv("KOICHIRO_TIMEOUT_MS", "300")
		}
		for _, call := range []string{`{"name":"check_memory_safety","arguments":{"files":["a.c"]}}`,
			`{"name":"check_configured_safety","arguments":{"project":"p.json"}}`} {
			if got := talk(t, request("tools/call", call)); !strings.Contains(got, c[1]) || !strings.Contains(got, `"isError":true`) {
				t.Errorf("%s: %s", c[0], got)
			}
		}
	}
	t.Setenv(pretend, "arguments")
	got := talk(t, request("tools/call",
		`{"name":"check_memory_safety","arguments":{"files":["-a.c","b.c"],"clangArgs":["-I","x"],"compileCommands":"db"}}`))
	const want = `[\n    \"--format=json\",\n    \"--compile-commands=db\",\n    \"./-a.c\",\n    \"b.c\",\n    \"--\",\n    \"-I\",\n    \"x\"\n  ]`
	if !strings.Contains(got, want) {
		t.Errorf("koichiro is started with other arguments: %s", got)
	}
}
