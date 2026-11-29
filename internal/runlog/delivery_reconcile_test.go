package runlog

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestArchiveCallbackAfterUncertainReconciliation(t *testing.T) {
	s, _ := archiveStore(t)
	done, err := s.BeginDelivery(t.Context(), "run")
	requireArchiveOK(t, err)
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", FinishedAt: time.Unix(100, 0).UTC()}
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	r.Delivered, r.FinishedAt = true, time.Unix(101, 0).UTC()
	s.infrastructureHealth.remember(r, errors.New("write failed"))
	done()
	// Model a published reconciliation whose directory-sync reply was lost:
	// the full index is visible, but process acknowledgement has not happened.
	requireArchiveOK(t, s.lock(t.Context()))
	saved, err := s.load("run")
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.reconcileDelivery("run", &saved))
	err = s.save("run", saved)
	s.deliveries["run"] = &deliveryFlight{closed: 1}
	s.unlock()
	requireArchiveOK(t, err)
	next, err := s.BeginDelivery(t.Context(), "run")
	requireArchiveOK(t, err)
	next()
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	var got []InfrastructureReceipt
	requireArchiveOK(t, json.Unmarshal(p.Snapshot.Infrastructure, &got))
	if len(got) != 1 || !got[0].Delivered {
		t.Fatal("next callback lost the reconciled tombstone", got)
	}
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
}
