package apicontract

import (
	"bytes"
	"encoding/json"
)

// RemedyMessages projects wire tool-call remedies to prose for typed CLI
// consumers. MCP forwarding retains the original envelope and its tool calls.
func RemedyMessages(data json.RawMessage) (json.RawMessage, error) {
	body := bytes.TrimSpace(data)
	result, err := remedyValue(body)
	if err == nil && bytes.Equal(result, body) {
		return data, nil
	}
	return result, err
}

func remedyValue(data json.RawMessage) (json.RawMessage, error) {
	if len(data) == 0 {
		return nil, ErrReply
	}
	switch data[0] {
	case '{':
		return remedyObject(data)
	case '[':
		return remedyArray(data)
	default:
		if !json.Valid(data) {
			return nil, ErrReply
		}
		return data, nil
	}
}

func remedyObject(data json.RawMessage) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	changed := restoreRemedyProse(object)
	for key, child := range object {
		if key == "data" {
			continue
		}
		projected, err := remedyField(key, child)
		if err != nil {
			return nil, err
		}
		changed = changed || !bytes.Equal(projected, child)
		object[key] = projected
	}
	if !changed {
		return data, nil
	}
	return RewriteObject(data, object)
}

func remedyField(key string, data json.RawMessage) (json.RawMessage, error) {
	if key == "remedy" && len(data) > 0 && data[0] == '{' {
		var call struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(data, &call); err != nil {
			return nil, err
		}
		return json.Marshal(call.Message)
	}
	return remedyValue(data)
}

func remedyArray(data json.RawMessage) (json.RawMessage, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	changed := false
	for i := range list {
		projected, err := remedyValue(list[i])
		if err != nil {
			return nil, err
		}
		changed = changed || !bytes.Equal(projected, list[i])
		list[i] = projected
	}
	if !changed {
		return data, nil
	}
	return json.Marshal(list)
}

func restoreRemedyProse(object map[string]json.RawMessage) bool {
	if object["code"] == nil || object["reason"] == nil || object["remedy"] != nil {
		return false
	}
	var context []json.RawMessage
	if json.Unmarshal(object["context"], &context) != nil || len(context) == 0 {
		return false
	}
	object["remedy"] = context[0]
	if len(context) == 1 {
		delete(object, "context")
	} else {
		object["context"], _ = json.Marshal(context[1:])
	}
	return true
}
