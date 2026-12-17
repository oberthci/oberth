package stepmodel_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextCallShapeKeepsValidationAtConsumer(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		call bool
	}{
		{`{"name":"run_list","arguments":{}}`, true},
		{`{"name":null,"arguments":null}`, true},
		{`{"name":42,"arguments":[]}`, true},
		{`{"name":"run_list"}`, false}, {`{"arguments":{}}`, false},
		{`{"next":{"name":"run_list","arguments":{}}}`, false},
		{`null`, false}, {`[]`, false}, {`"text"`, false}, {`{`, false},
	} {
		if got := stepmodel.IsNextCall([]byte(tc.raw)); got != tc.call {
			t.Fatal(tc.raw, got)
		}
	}
}
