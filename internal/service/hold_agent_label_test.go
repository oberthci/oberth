package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldAgentLabelRule(t *testing.T) {
	for _, tool := range []string{"claim", "exec", "resume"} {
		for _, mode := range []string{"mismatch", "matching", "omitted", "standalone", "authority"} {
			t.Run(tool+"/"+mode, func(t *testing.T) { checkHoldAgentLabel(t, tool, mode) })
		}
	}
}

func checkHoldAgentLabel(t *testing.T, tool, mode string) {
	t.Helper()
	f := heldFixture(t)
	c := holdWorker()
	c.AgentLease = stateport.AgentLease{ID: "booked"}
	agent := "private-label"
	switch mode {
	case "matching":
		agent = c.Agent
	case "omitted":
		agent = ""
	case "standalone":
		c.AgentLease.ID = ""
	case "authority":
		c.Actor.AuthMethod = ""
	}
	err := f.prepareHoldAgentLabel(t, c, tool, agent)
	if mode != "mismatch" && mode != "authority" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	assertHoldAgentLabelError(t, err, mode)
}

func assertHoldAgentLabelError(t *testing.T, err error, mode string) {
	t.Helper()
	p := publicerr.Classify(err)
	code, reason, remedy := publicerr.InvalidInput, "--agent label must equal the lease label.", "Set OBERTH_AGENT to the --agent label, or drop --agent."
	if mode == "authority" {
		code, reason, remedy = publicerr.Forbidden, "The caller is not authorized for this action.", "Use an authorized key for this repository."
	}
	if err == nil || p.Code() != code || p.Reason() != reason || p.Remedy() != remedy {
		t.Fatalf("got %v; want %s: %s %s", err, code, reason, remedy)
	}
}

func (f *fixture) prepareHoldAgentLabel(t *testing.T, c apicontract.Caller, tool, agent string) error {
	t.Helper()
	var err error
	switch tool {
	case "claim":
		_, err = f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: "build", Agent: agent, HoldGeneration: 1})
	case "exec":
		_, err = f.s.PrepareRunHoldExec(t.Context(), c, apicontract.RunHoldExecArgs{ID: runID, Step: "build", Agent: agent, Argv: []string{"true"}})
	case "resume":
		_, err = f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: "build", Agent: agent})
	default:
		t.Fatal("unknown hold tool", tool)
	}
	return err
}
