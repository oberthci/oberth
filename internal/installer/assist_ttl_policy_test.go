package installer

import (
	"errors"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestAssistTTLRefusalDoesNotDependOnSchemaMessage(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Render(ch, map[string]any{"assist": map[string]any{"ttl_seconds": 14401}}, "oberth")
	var p *Problem
	if !errors.As(err, &p) || p.Code != "assist-ttl-max" {
		t.Fatal("raw rendering did not return a typed TTL refusal", err)
	}
	// Native diagnostics alone must never select an installer refusal kind.
	cause := errors.New("- at '/assist/ttl_seconds': maximum: got 14401, want 14400")
	if !errors.As(chartError("chart", cause), &p) || p.Code != "chart" {
		t.Fatal("formatted schema text selected a TTL refusal", p)
	}
}
