package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestFinishingResumeNamesSiblingWithoutDetail(t *testing.T) {
	seed, pods, _ := newSiblingStatusFixture(t)
	config := seed.config
	config.Pods = agreementPods{siblingStatusPods: pods, malformed: true}
	f := heldStatusFor(t, seed.owner, config, seed.run.ID)
	f.observe(t)
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	h := publicAgreementHold(t, raw, string(pods.Object.UID))
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"})
	t.Logf("default CLI refusal: %s", diagnostic)
	if code != 1 || out != "" {
		t.Fatal("resume did not refuse", code, out, diagnostic)
	}
	for _, text := range []string{"run is still finishing", "Sibling step other", "run_wait", "until=held"} {
		if !strings.Contains(diagnostic, text) {
			t.Errorf("default refusal omitted %q: %s", text, diagnostic)
		}
	}
	raw, refused := heldStatusToolReply(t, server, "run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: 1})
	var problem struct{ Detail string }
	if !refused || json.Unmarshal(raw, &problem) != nil || !strings.Contains(problem.Detail, "Sibling step other") {
		t.Fatal("MCP refusal omitted sibling detail", string(raw))
	}
}
