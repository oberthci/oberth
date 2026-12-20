package service_test

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// A helper label has its own lease and claim session. Every helper that the
// booking limit admits must keep the issue it was told it holds.
func TestAgentLeaseEveryBookedHelperKeepsItsClaim(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "root")
	peer := startBookingBridge(t, handler, "openai", false)
	ids := make([]int64, stateport.AgentLeaseUplinkLimit-1)
	for i := range ids {
		ids[i] = createTask(t, p, "origin", fmt.Sprintf("Helper work %02d", i)).ID
		peer.tool(t, "issue_lock", map[string]any{"id": ids[i], "agent": fmt.Sprintf("helper-%02d", i)}, "")
	}
	for i, id := range ids {
		if issueBookingDetail(t, handler, id).Lock == nil {
			t.Fatalf("helper %d got a claim that is not live", i+1)
		}
	}
	peer.close(t)
}
