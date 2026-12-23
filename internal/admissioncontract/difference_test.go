package admissioncontract

import "testing"

func TestJSONDifferenceNamesOnlyDeterministicFields(t *testing.T) {
	for _, row := range []struct{ want, got, path string }{
		{`{"z":"secret old","a":1}`, `{"a":2,"z":"secret new"}`, "spec.a"},
		{`{"a":[1,2]}`, `{"a":[1,3]}`, "spec.a[1]"},
		{`{"a":[]}`, `{"a":[null]}`, "spec.a[0]"},
		{`{}`, `{"a":null}`, "spec.a"},
		{`{"a":{}}`, `{"a":[]}`, "spec.a"},
		{`{"a":9007199254740992}`, `{"a":9007199254740993}`, "spec.a"},
		{`{"b":2,"a":1}`, `{"a":1,"b":2}`, ""},
	} {
		path, err := JSONDifference([]byte(row.want), []byte(row.got), "spec")
		if err != nil || path != row.path {
			t.Fatal("wrong field", path, err)
		}
	}
	if _, err := JSONDifference([]byte(`{`), []byte(`{}`), "spec"); err == nil {
		t.Fatal("malformed JSON compared equal")
	}
}
