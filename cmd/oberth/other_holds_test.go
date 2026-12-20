package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestRepairAnswersShowOtherOpenHolds(t *testing.T) {
	for _, transport := range []string{"mcp", "cli"} {
		for _, other := range []bool{false, true} {
			t.Run(fmt.Sprint(transport, "/other=", other), func(t *testing.T) {
				checkOtherHoldAnswers(t, transport, other)
			})
		}
	}
}

func checkOtherHoldAnswers(t *testing.T, transport string, other bool) {
	t.Helper()
	f, h := nativeRefusalStatus(t)
	step := f.run.StepNames().StepSelector(h.Step)
	now := f.owner.c.clock.Now()
	sibling := h
	sibling.Step, sibling.NodeID, sibling.PodUID = "other", "other-node", "other-pod"
	sibling.OpenBy, sibling.RemainingMS = now.Add(42*time.Second), 42000
	rows := []model.LiveHold{h}
	if other {
		rows = append(rows, sibling)
	}
	useNativeHoldPort(t, f, func() []model.LiveHold { return rows }, func() {
		// The same helper held this step again before resume returned.
		rows[0].Generation++
	})
	server := liveLogAPI(t, f.svc.Bindings())
	actions := []struct {
		tool string
		args any
		cli  []string
	}{
		{"run_hold_claim", apicontract.RunHoldClaimArgs{ID: f.run.ID, Step: step, HoldGeneration: h.Generation}, []string{"run", "hold", "claim", f.run.ID, step, "--hold-generation", fmt.Sprint(h.Generation)}},
		{"run_hold_exec", apicontract.RunHoldExecArgs{ID: f.run.ID, Step: step, Argv: []string{"true"}}, []string{"run", "hold", "exec", f.run.ID, "--step", step, "--argv", `["true"]`}},
		{"run_patch", apicontract.RunPatchArgs{ID: f.run.ID, Step: step}, []string{"run", "patch", f.run.ID, "--step", step}},
		{"run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: step, PodUID: h.PodUID, HoldGeneration: h.Generation}, []string{"run", "resume", f.run.ID, "--step", step, "--pod-uid", h.PodUID, "--hold-generation", fmt.Sprint(h.Generation)}},
	}
	for _, action := range actions {
		var line string
		const want = "other (42s left)"
		if transport == "mcp" {
			raw := heldStatusTool(t, server, action.tool, action.args)
			var answer map[string]json.RawMessage
			decodeInlineMCP(t, raw, &answer)
			if value := answer["other_open_holds"]; value != nil {
				decodeInlineMCP(t, value, &line)
			}
		} else {
			out, diagnostic, code := runAgreementCLI(t, f, action.cli)
			if code != 0 {
				t.Fatalf("%s: %s (%s)", action.tool, out, diagnostic)
			}
			for row := range strings.SplitSeq(out, "\n") {
				if value, ok := strings.CutPrefix(row, "Other open holds: "); ok {
					line = value
				}
			}
		}
		if other && line != want || !other && line != "" {
			t.Errorf("%s: got %q; expected presence %v", action.tool, line, other)
		}
	}
}
