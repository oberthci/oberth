package api_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestSamePodGuidanceRetainsEnablementAndEvidence(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	for _, phrase := range []string{`mode:"retry"`, `mode:"in-pod"`, "revision-4 assist and secret-route guards", "full tracked checkout", "untracked files and processes remain", "keep the current hold live", "R1 is final at handoff", "Native deadlines keep counting", "outputs.result", "symlinked root", "On R2 failure", "No observer, form, retry advice", "never R1 or R2"} {
		if !strings.Contains(text, phrase) {
			t.Fatal("resume guidance omitted guard", phrase)
		}
	}
	if !admissioncontract.AssistEnabled && !strings.Contains(text, "stays dormant while assist is off") {
		t.Fatal("skill enabled dormant assistance")
	}
	if strings.Contains(text, "automatically run_rerun") || strings.Contains(text, "release it before same-Pod resume") {
		t.Fatal("guidance created implicit work or ended the selected hold")
	}
}
