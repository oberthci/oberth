package admissioncontract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// JSONDifference names the first differing field in deterministic order without
// disclosing values. Numbers retain their exact JSON representation.
func JSONDifference(want, got []byte, path string) (string, error) {
	var a, b any
	for _, input := range []struct {
		raw []byte
		out *any
	}{{want, &a}, {got, &b}} {
		decoder := json.NewDecoder(bytes.NewReader(input.raw))
		decoder.UseNumber()
		if err := decoder.Decode(input.out); err != nil {
			return "", err
		}
	}
	return fieldDifference(a, b, path), nil
}

func fieldDifference(want, got any, path string) string {
	switch a := want.(type) {
	case map[string]any:
		b, ok := got.(map[string]any)
		if !ok {
			return path
		}
		return fieldMapDifference(a, b, path)
	case []any:
		b, ok := got.([]any)
		if !ok {
			return path
		}
		return fieldListDifference(a, b, path)
	default:
		if want != got {
			return path
		}
	}
	return ""
}

func fieldMapDifference(want, got map[string]any, path string) string {
	keys := maps.Clone(want)
	maps.Copy(keys, got)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		av, aok := want[key]
		bv, bok := got[key]
		field := path + "." + key
		if aok != bok {
			return field
		}
		if diff := fieldDifference(av, bv, field); diff != "" {
			return diff
		}
	}
	return ""
}

func fieldListDifference(want, got []any, path string) string {
	for i := 0; i < max(len(want), len(got)); i++ {
		field := fmt.Sprintf("%s[%d]", path, i)
		if i >= len(want) || i >= len(got) {
			return field
		}
		if diff := fieldDifference(want[i], got[i], field); diff != "" {
			return diff
		}
	}
	return ""
}
