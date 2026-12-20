package main

import (
	"github.com/oberthci/oberth/internal/model"
	"strings"
	"testing"
)

func TestHoldVelocityDefaultReasons(t *testing.T) {
	c := model.AssistStatsCounts{NotOfferedReasons: []model.AssistReasonCount{{Reason: "not armed: reads a secret", Count: 2}}, RefusalCount: 3, Refusals: []model.AssistReasonCount{{Reason: "hold changed", Count: 3}}, ReleaseReasons: []model.AssistReasonCount{{Reason: "other: source change", Count: 1}}}
	text := holdStatsRows(c, false)
	for _, want := range []string{"not armed: reads a secret: 2", "Refusal hold changed: 3", "Release other: source change: 1", "Steps continued after a resume:", "Median run:"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing default row %q: %s", want, text)
		}
	}
}
