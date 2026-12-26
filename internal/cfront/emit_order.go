package cfront

import (
	"bytes"
	"encoding/json"

	"github.com/puffball1567/koichiro/internal/ir"
	"github.com/puffball1567/koichiro/internal/koir"
)

// emitOrder brings the tree of the operations of a function into the typed form. The tree has the
// spelling of the description format, but for the parameters, which it holds member by member.
func emitOrder(tree *jsonNode) (*ir.Order, error) {
	var t struct {
		Body                                                                  json.RawMessage
		Parameters, ParameterKinds, ParameterPermissions, ParameterAlignments []json.RawMessage
		ParameterBytes                                                        []json.RawMessage
		ReturnsInt, ReturnsPointer                                            bool
	}
	if err := json.Unmarshal([]byte(tree.String()), &t); err != nil {
		return nil, err
	}
	order := map[string]any{"body": t.Body}
	parameters := []any{}
	for i := range t.Parameters {
		parameters = append(parameters, map[string]any{"symbol": t.Parameters[i], "kind": t.ParameterKinds[i],
			"permission": t.ParameterPermissions[i], "alignment": t.ParameterAlignments[i], "bytes": t.ParameterBytes[i]})
	}
	order["parameters"] = parameters
	if t.ReturnsInt {
		order["returnsInt"] = true
	}
	if t.ReturnsPointer {
		order["returnsPointer"] = true
	}
	digest := "0000000000000000000000000000000000000000"
	var text bytes.Buffer
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	err := enc.Encode(map[string]any{"schemaVersion": 0, "functions": []any{}, "effects": map[string]any{
		"inputs": []any{map[string]any{"path": "f", "sha1": digest}},
		"functions": []any{map[string]any{"symbol": "f", "name": "f", "file": "f", "first": 1, "last": 1,
			"nameLine": 1, "order": order}}}})
	if err != nil {
		return nil, err
	}
	d, err := koir.Read(&text)
	if err != nil {
		return nil, err
	}
	return d.Effects.Functions[0].Order, nil
}
