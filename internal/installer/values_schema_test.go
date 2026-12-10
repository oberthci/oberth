package installer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestAllowedOverridesAreDeclaredByChart(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err = json.Unmarshal(ch.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, name := range allowedOverrideNames() {
		if _, declared := schema.Properties[name]; !declared {
			t.Errorf("allowed override is absent from chart schema: %s", name)
		}
	}
}

func TestAssistSchemaUsesSharedHoldTTLLimit(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Properties map[string]struct {
				Maximum int64 `json:"maximum"`
			} `json:"properties"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(ch.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"ttl_seconds", "default_ttl_seconds", "notice_ttl_seconds"} {
		maximum := schema.Properties["assist"].Properties[field].Maximum
		if maximum != int64(admissioncontract.MaxHoldTTL/time.Second) {
			t.Errorf("assist.%s maximum = %d, want shared limit %s", field, maximum, admissioncontract.MaxHoldTTL)
		}
	}
}
