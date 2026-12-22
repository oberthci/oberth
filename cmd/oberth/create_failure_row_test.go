package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRVFailedCreateRow(t *testing.T) {
	r := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "abcdef01000000000000000000000001", Status: stepmodel.RunFailed, Ref: "refs/heads/topic", DisplayReason: stateport.ReasonCreateRefused, Detail: "Internal error occurred: failed calling webhook\nfixture-webhook"}}
	data, err := json.Marshal(apicontract.RunPage{Runs: []apicontract.RunRecord{r}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := application{out: &out}
	if err = a.render(data, false, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Logf("row=%q", out.String())
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], stateport.ReasonCreateRefused) || strings.Contains(out.String(), "webhook") {
		t.Fatal("row split or reason lost")
	}
}
