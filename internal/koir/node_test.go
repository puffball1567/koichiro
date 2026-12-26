package koir

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// parseByTokens does what parse does with the decoder of encoding/json, which is slower.
func parseByTokens(data []byte) (*node, error) {
	if err := scan(data); err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		var discard json.RawMessage
		return nil, fmt.Errorf("not valid JSON: %w", json.Unmarshal(data, &discard))
	}
	p := parser{json.NewDecoder(bytes.NewReader(data))}
	p.UseNumber()
	n := new(node)
	if err := p.value(n); err != nil {
		return nil, err
	}
	return n, nil
}

type parser struct{ *json.Decoder }

func (p parser) token() (json.Token, error) {
	t, err := p.Token()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	return t, nil
}

func (p parser) value(n *node) error {
	t, err := p.token()
	if err != nil {
		return err
	}
	switch t := t.(type) {
	case nil:
		n.kind = nullNode
	case bool:
		n.kind, n.truth = boolNode, t
	case json.Number:
		n.kind, n.text = numberNode, t.String()
	case string:
		n.kind, n.text = stringNode, t
	case json.Delim:
		if t == '[' {
			n.kind = arrayNode
			for p.More() {
				n.items = append(n.items, node{})
				if err := p.value(&n.items[len(n.items)-1]); err != nil {
					return err
				}
			}
		} else {
			n.kind = objectNode
			if err := p.members(n); err != nil {
				return err
			}
		}
		_, err = p.token() // the closing bracket
	}
	return err
}

func (p parser) members(n *node) error {
	const few = 16
	var seen map[string]bool // only for a large object, where looking through the names is slow
	for p.More() {
		t, err := p.token()
		if err != nil {
			return err
		}
		name := t.(string) // a valid object has nothing else here
		twice := false
		if seen == nil {
			twice = n.member(name) != nil
			if len(n.names) == few {
				seen = make(map[string]bool)
				for _, have := range n.names {
					seen[have] = true
				}
			}
		} else {
			twice = seen[name]
		}
		if twice {
			return fmt.Errorf("the member %s is given twice in one object", quote(name))
		}
		if seen != nil {
			seen[name] = true
		}
		n.names = append(n.names, name)
		n.items = append(n.items, node{})
		if err := p.value(&n.items[len(n.items)-1]); err != nil {
			return err
		}
	}
	return nil
}

// sameParse compares parse with parseByTokens: the nodes, or the words of the refusal.
func sameParse(t *testing.T, data []byte) {
	t.Helper()
	got, err := parse(data)
	if !json.Valid(data) && err == nil {
		t.Fatalf("%.200q is not valid JSON and was accepted", data)
	}
	if err != nil && strings.HasSuffix(err.Error(), "not valid UTF-8") {
		return // refused before either reader sees it
	}
	want, wantErr := parseByTokens(data)
	if fmt.Sprint(err) != fmt.Sprint(wantErr) {
		t.Fatalf("%.200q: error %v, want %v", data, err, wantErr)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%.200q: the nodes differ", data)
	}
}

func many(format string, count int) string {
	var parts []string
	for i := range count {
		parts = append(parts, fmt.Sprintf(format, i))
	}
	return strings.Join(parts, ",")
}

var parseSamples = []string{
	``, ` `, `null`, ` true `, `false`, `0`, `-0`, `-1.5e+10`, `1E-2`, `12345678901234567890123`, `01`,
	`1.`, `+1`, `.5`, `-`, `1e`, `nul`, `truex`, `null null`, `{} {}`, `[] ]`, `[1,]`, `[,1]`, `{,}`,
	`{"a":1,}`, `{"a" 1}`, `{"a"}`, `{a:1}`, `[1 2]`, `[1:2]`, `""`, `"`, `"\`, `"\"`, `"\\"`, `"\\\""`,
	`"\"\\\/\b\f\n\r\t"`, `"\u0041\u00e9\u0000"`, `"\ud83d\ude00"`, `"\ud83d"`, `"\ude00"`,
	`"\ud83d\u0041"`, `"\u12"`, `"\x"`, "\"\n\"", "\"\x7f\u2028é😀\"", "\"\xff\"", "\ufeff{}",
	" [ 1 ,\t2 ,\r\n[ ] , { } ] ", `[[],[[]],{"a":[]}]`, `{"":0}`, `{"a":{"a":{"a":1}},"b":[1,"x"]}`,
	`{"a":1,"a":2}`, `{"a":1,"\u0061":2}`, `{"a":{"b":1,"b":2},"a":3}`, `[{"x":1},{"x":1}]`,
	`{` + many(`"m%d":%[1]d`, 16) + `}`, `{` + many(`"m%d":%[1]d`, 17) + `,"m16":0}`,
	`{` + many(`"m%d":%[1]d`, 16) + `,"m3":0}`, `{` + many(`"m%d":[{"m%[1]d":1}]`, 40) + `}`,
	strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth),
	strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1),
}

func TestParseAsTokens(t *testing.T) {
	for _, s := range parseSamples {
		sameParse(t, []byte(s))
	}
	files, err := filepath.Glob("../../testdata/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no descriptions to read: %v", err)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sameParse(t, data)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range parseSamples {
		if len(s) < 1000 {
			f.Add([]byte(s))
		}
	}
	f.Fuzz(sameParse)
}
