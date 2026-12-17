package apicontract

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
)

// RewriteObject retains the field order of a decoded JSON object. Removed
// fields are omitted; new fields follow the original fields in name order.
func RewriteObject(data json.RawMessage, fields map[string]json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, ErrReply
	}
	remaining := maps.Clone(fields)
	parts := [][]byte{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, ErrReply
		}
		var old json.RawMessage
		if err := decoder.Decode(&old); err != nil {
			return nil, err
		}
		if value, known := remaining[key]; known {
			parts = append(parts, jsonObjectField(key, value))
			delete(remaining, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(remaining)) {
		parts = append(parts, jsonObjectField(key, remaining[key]))
	}
	body := bytes.Join(parts, []byte(","))
	return append(append([]byte{'{'}, body...), '}'), nil
}

func jsonObjectField(key string, value json.RawMessage) []byte {
	name, _ := json.Marshal(key)
	return append(append(name, ':'), value...)
}
