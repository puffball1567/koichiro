// Package mcp is a server of the Model Context Protocol: it gives an agent koichiro as tools it can
// call, and the references of the annotations as resources. The checks run in a koichiro of their own,
// so that one that takes too long can be ended.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strings"

	_ "embed"

	"github.com/puffball1567/koichiro/internal/report"
)

// The versions of the protocol the server speaks, the latest first.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05", "2024-10-07"}

// The error codes of JSON-RPC.
const (
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
	internalError  = -32603
)

// object is a JSON object. The names of its members are compared as they are written, which
// decoding into a struct does not do.
type object = map[string]json.RawMessage

//go:embed tools.json
var toolsJSON []byte

//go:embed resources.json
var resourcesJSON []byte

type failure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (f *failure) Error() string { return f.Message }

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *failure        `json:"error,omitempty"`
}

type server struct {
	*Material
	tools []tool
}

// Serve answers the requests of a client, one JSON message to a line, until in ends. What is not a
// message has no id to answer to and is only named on errOut.
func Serve(in io.Reader, out, errOut io.Writer, material *Material) error {
	s := &server{Material: material}
	var list struct{ Tools []tool }
	if err := json.Unmarshal(toolsJSON, &list); err != nil {
		return err
	}
	s.tools = list.Tools
	lines := bufio.NewReader(in)
	for {
		line, err := lines.ReadBytes('\n')
		if err == io.EOF { // a line that was not finished is not a message
			return nil
		}
		if err != nil {
			return err
		}
		answer, err := s.answer(line)
		if err != nil {
			fmt.Fprintf(errOut, "koichiro mcp: a line was ignored: %v\n", err)
		}
		if answer == nil {
			continue
		}
		text, err := encode(answer, "")
		if err != nil {
			return err
		}
		if _, err := out.Write(text); err != nil {
			return err
		}
	}
}

// encode returns v as JSON with a line break at the end.
func encode(v any, indent string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	err := enc.Encode(v)
	return b.Bytes(), err
}

// answer returns the response to a message, or nil where there is none.
func (s *server) answer(line []byte) (*response, error) {
	var message object
	if err := json.Unmarshal(line, &message); err != nil {
		return nil, err
	}
	id := message["id"]
	method, isCall := text(message["method"])
	if !isCall && (message["result"] != nil || message["error"] != nil) || isCall && id == nil {
		return nil, nil // a response, though the server asks nothing, or a notification it needs not know
	}
	if !isID(id) {
		return nil, errors.New("neither a request nor a notification")
	}
	r := &response{JSONRPC: "2.0", ID: id}
	if version, _ := text(message["jsonrpc"]); version != "2.0" || !isCall {
		r.Error = &failure{invalidRequest, "not a request of JSON-RPC 2.0"}
		return r, nil
	}
	var params object
	if raw := message["params"]; raw != nil {
		if json.Unmarshal(raw, &params) != nil { // null is taken for no params
			r.Error = &failure{invalidRequest, "params is not an object"}
			return r, nil
		}
	}
	result, err := s.call(method, params)
	if err != nil {
		if !errors.As(err, &r.Error) {
			r.Error = &failure{internalError, err.Error()}
		}
		return r, nil
	}
	r.Result = result
	return r, nil
}

func isID(raw json.RawMessage) bool {
	if _, ok := text(raw); ok {
		return true
	}
	if raw == nil {
		return false
	}
	var n *float64
	return json.Unmarshal(raw, &n) == nil && n != nil && *n == math.Trunc(*n)
}

// text returns the string that raw is.
func text(raw json.RawMessage) (string, bool) {
	var s *string
	if raw == nil || json.Unmarshal(raw, &s) != nil || s == nil {
		return "", false
	}
	return *s, true
}

func (s *server) call(method string, params object) (any, error) {
	switch method {
	case "initialize":
		return initialize(params)
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return json.RawMessage(toolsJSON), nil
	case "tools/call":
		return s.callTool(params)
	case "resources/list":
		return json.RawMessage(resourcesJSON), nil
	case "resources/templates/list":
		return json.RawMessage(`{"resourceTemplates":[]}`), nil
	case "resources/read":
		return s.readResource(params)
	}
	return nil, &failure{methodNotFound, "Method not found"}
}

func initialize(params object) (any, error) {
	version, ok := text(params["protocolVersion"])
	if !ok {
		return nil, &failure{invalidParams, "initialize needs the protocolVersion of the client"}
	}
	if !slices.Contains(protocolVersions, version) {
		version = protocolVersions[0]
	}
	type info struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	return struct {
		ProtocolVersion string              `json:"protocolVersion"`
		Capabilities    map[string]struct{} `json:"capabilities"`
		ServerInfo      info                `json:"serverInfo"`
	}{version, map[string]struct{}{"tools": {}, "resources": {}}, info{"koichiro-mcp", report.Version}}, nil
}

func (s *server) readResource(params object) (any, error) {
	uri, ok := text(params["uri"])
	if !ok {
		return nil, &failure{invalidParams, "resources/read needs a uri"}
	}
	if u, err := url.Parse(strings.TrimSpace(uri)); err == nil {
		uri = u.String() // the scheme in small letters
	}
	var content string
	switch uri {
	case "koichiro://annotations":
		content = s.Annotations
	case "koichiro://safety":
		content = s.Safety
	case "koichiro://patterns":
		content = s.patterns()
	default:
		return nil, &failure{invalidParams, "MCP error -32602: Resource " + uri + " not found"}
	}
	type resource struct {
		URI      string `json:"uri"`
		MimeType string `json:"mimeType"`
		Text     string `json:"text"`
	}
	return map[string][]resource{"contents": {{uri, "text/markdown", content}}}, nil
}
