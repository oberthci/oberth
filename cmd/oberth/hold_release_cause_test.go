package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsGoOnCauseHasOwnLine(t *testing.T) {
	text := holdStatsRows(model.AssistStatsCounts{ReleasedHolds: 2, OutcomeCauses: []model.AssistReasonCount{{Reason: "released: go-on", Count: 1}, {Reason: "released: infra", Count: 1}}}, false)
	for _, line := range []string{"Outcome cause released: go-on: 1", "Outcome cause released: infra: 1"} {
		if !strings.Contains(text, "\n"+line+"\n") {
			t.Fatalf("missing own line %q in %s", line, text)
		}
	}
}
