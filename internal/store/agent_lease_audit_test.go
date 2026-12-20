package store

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAgentLeaseAuditOnAttributedReceive(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	b := claimBatch(v, "push-with-lease", "worker-a")
	attribution := model.AgentLeaseAttribution{ID: "test-lease", Agent: b.ClaimAgent, Issue: v.ID}
	ctx := stateport.WithAgentLease(t.Context(), b.Actor.Identity, attribution)
	_, err := s.AcceptBatch(ctx, b)
	requireOK(t, err)
	rows, head, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Actor != b.Actor.Identity {
			continue
		}
		var details struct {
			Lease     model.AgentLeaseAttribution
			ReceiveID string `json:"receive_id"`
		}
		requireOK(t, json.Unmarshal([]byte(r.Details), &details))
		if details.Lease != attribution || r.Action == "issue.lock" && details.ReceiveID != b.ReceiveID {
			t.Fatalf("%s lost attribution or existing details", r.Action)
		}
		seen[r.Action] = true
	}
	if !seen["receive.accept"] || !seen["issue.lock"] {
		t.Fatal("receive or issue claim audit missing", seen)
	}
	_, err = s.AcceptBatch(ctx, b)
	requireOK(t, err)
	if independentHead(t, s.readers) != head {
		t.Fatal("replay changed history")
	}
}

func TestAgentLeaseReadAuditKeepsRunFactsQuiet(t *testing.T) {
	s, run := assistFixture(t)
	sub := s.Subscribe(stateport.ChangeScope{Runs: []string{run.ID}})
	t.Cleanup(sub.Close)
	ctx := stateport.WithAgentLease(t.Context(), "operator", model.AgentLeaseAttribution{ID: "test-lease", Agent: "worker-a"})
	for _, action := range []string{"run.logs", "run.patch"} {
		before := independentHead(t, s.readers)
		requireOK(t, s.RecordLeaseRunRead(ctx, "operator", action, run.ID))
		if independentHead(t, s.readers).ID != before.ID+1 {
			t.Fatalf("%s left no audit record", action)
		}
		if sub.Generation() != 0 {
			t.Fatalf("%s woke a run observer without a run change", action)
		}
	}
}
