package service

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMissingObjectRemedyComesFromProducer(t *testing.T) {
	for _, tc := range []struct {
		problem problem
		name    string
	}{{runMissing, "run_list"}, {issueMissing, "issue_list"}} {
		raw, err := json.Marshal(publicerr.Classify(refuse(tc.problem)))
		if err != nil {
			t.Fatal(err)
		}
		var got struct{ Remedy stepmodel.NextStep }
		if err := json.Unmarshal(raw, &got); err != nil || got.Remedy.Name != tc.name || got.Remedy.Arguments == nil || len(got.Remedy.Arguments) != 0 || got.Remedy.Message != refuse(tc.problem).Remedy() {
			t.Fatal(string(raw), err)
		}
	}
}
