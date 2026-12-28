package mcp

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// tool is what tools.json says of a tool, as far as the server needs it.
type tool struct {
	Name        string
	InputSchema struct {
		Properties map[string]schema
		Required   []string
	}
}

// schema is the part of JSON Schema that tools.json uses.
type schema struct {
	Type             string
	Items            *schema
	MinItems         int
	ExclusiveMinimum *float64
}

// problem says how a value departs from the schema, or returns "".
func (s *schema) problem(name string, raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return name + " " + err.Error() // a number out of range
	}
	switch v := v.(type) {
	case string:
		if s.Type == "string" {
			return ""
		}
	case float64:
		if s.Type != "integer" || v != math.Trunc(v) {
			break
		}
		if s.ExclusiveMinimum != nil && v <= *s.ExclusiveMinimum {
			return fmt.Sprintf("%s must be greater than %v", name, *s.ExclusiveMinimum)
		}
		return ""
	case []any:
		if s.Type != "array" {
			break
		}
		if len(v) < s.MinItems {
			return fmt.Sprintf("%s must have at least %d item(s)", name, s.MinItems)
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return name + " " + err.Error()
		}
		for i, item := range items {
			if p := s.Items.problem(fmt.Sprintf("%s[%d]", name, i), item); p != "" {
				return p
			}
		}
		return ""
	}
	return fmt.Sprintf("%s must be of type %s", name, s.Type)
}

// check compares the arguments of a call with the schema of the tool. As in the schemas of most
// clients, an argument the tool does not know is not an error.
func (t *tool) check(arguments object) error {
	var problems []string
	for _, name := range t.InputSchema.Required {
		if arguments[name] == nil {
			problems = append(problems, name+" is required")
		}
	}
	for _, name := range sortedKeys(arguments) {
		if s, ok := t.InputSchema.Properties[name]; ok {
			if p := s.problem(name, arguments[name]); p != "" {
				problems = append(problems, p)
			}
		}
	}
	if problems == nil {
		return nil
	}
	return fmt.Errorf("MCP error -32602: Input validation error: Invalid arguments for tool %s: %s",
		t.Name, strings.Join(problems, "; "))
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

// arguments are those of all tools.
type arguments struct {
	Files           []string
	CompileCommands string
	ClangArgs       []string
	Cwd             string
	TimeoutMs       float64
	Project         string
	Code            string
}

// callTool runs a tool. What goes wrong in it is a result that says so, for the agent to read; only
// a request that is not a call of a tool is an error of the protocol.
func (s *server) callTool(params object) (any, error) {
	name, ok := text(params["name"])
	if !ok {
		return nil, &failure{invalidParams, "tools/call needs the name of a tool"}
	}
	given := object{}
	if raw := params["arguments"]; raw != nil {
		if json.Unmarshal(raw, &given) != nil || given == nil {
			return nil, &failure{invalidParams, "the arguments of a tool are an object"}
		}
	}
	texts, err := s.run(name, given)
	if err != nil {
		return toolResult{[]content{{"text", err.Error()}}, true}, nil
	}
	var r toolResult
	for _, t := range texts {
		r.Content = append(r.Content, content{"text", t})
	}
	return r, nil
}

func (s *server) run(name string, given object) ([]string, error) {
	for _, t := range s.tools {
		if t.Name != name {
			continue
		}
		if err := t.check(given); err != nil {
			return nil, err
		}
		a, err := decode(given, &t)
		if err != nil {
			return nil, err
		}
		switch name {
		case "check_memory_safety":
			return checkMemory(a)
		case "check_configured_safety":
			return checkConfigured(a)
		case "explain_finding":
			return []string{s.explain(a.Code)}, nil
		}
	}
	return nil, fmt.Errorf("MCP error -32602: Tool %s not found", name)
}

// decode reads the arguments the tool has, by their exact names.
func decode(given object, t *tool) (*arguments, error) {
	known := object{}
	for name := range t.InputSchema.Properties {
		if raw := given[name]; raw != nil {
			known[name] = raw
		}
	}
	data, err := json.Marshal(known)
	if err != nil {
		return nil, err
	}
	var a arguments
	return &a, json.Unmarshal(data, &a)
}
