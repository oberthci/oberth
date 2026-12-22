package runlog

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// InfrastructureReceipt is a server-observed terminal failure or superseding
// successful delivery or mandatory Pod registration, never step output.
// RunID, workflow, node, path and physical Pod identity are verified by the caller.
type InfrastructureReceipt struct {
	RunID       string    `json:"run_id"`
	WorkflowUID string    `json:"workflow_uid"`
	NodeID      string    `json:"node_id"`
	Step        string    `json:"step"`
	PodUID      string    `json:"pod_uid"`
	PodRestarts int32     `json:"pod_restarts,omitempty"`
	Kind        string    `json:"kind"`
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at"`
	Delivered   bool      `json:"delivered,omitempty"`
	// Main-source success records policy authority independently of Pod files.
	AssistManifestKnown  bool   `json:"assist_manifest_known,omitempty"`
	AssistManifestDigest string `json:"assist_manifest_digest,omitempty"`
	Uncertain            bool   `json:"-"` // A failed write retained only in this process.
	sourceToken          string // Process-only callback identity, never receipt evidence.
}

func (r InfrastructureReceipt) valid() bool {
	return validID(r.RunID) && validID(r.WorkflowUID) && validID(r.NodeID) && validID(r.PodUID) && r.PodRestarts >= 0 && len(r.Step) <= 4096 && (r.Kind == "source" || r.Kind == "secret" || r.Kind == "pod")
}

func (r InfrastructureReceipt) sameDelivery(other InfrastructureReceipt) bool {
	return r.RunID == other.RunID && r.WorkflowUID == other.WorkflowUID && r.NodeID == other.NodeID && r.Step == other.Step && r.PodUID == other.PodUID && r.PodRestarts == other.PodRestarts && r.Kind == other.Kind
}

// RecordInfrastructure atomically retains the latest completion of each kind in
// the synced run index. It needs no database connection and shares the log gate.
func (s *Store) RecordInfrastructure(ctx context.Context, r InfrastructureReceipt) (err error) {
	token := r.sourceToken
	r.sourceToken = ""
	if !r.valid() {
		return checkID("")
	}
	if err := s.lockWrite(ctx, r.RunID); err != nil {
		if !errors.Is(err, archiveSealError{}) && publicerr.Classify(err).Code() != publicerr.Conflict {
			s.infrastructureHealth.remember(r, err)
		}
		return err
	}
	defer s.unlock()
	defer func() {
		s.infrastructureHealth.remember(r, err)
	}()
	saved, err := s.load(r.RunID)
	if err != nil {
		return err
	}
	settled := s.settleSource(&saved, r, token)
	var changed bool
	r, changed = r.mergeInto(&saved)
	if changed || settled {
		return s.save(r.RunID, saved)
	}
	return nil
}

func (r InfrastructureReceipt) mergeInto(saved *index) (InfrastructureReceipt, bool) {
	for i, old := range saved.Infrastructure {
		if old.sameDelivery(r) {
			r = r.retainAssistManifest(old)
			// Persist completion order, including success tombstones. A delayed
			// failure writer cannot resurrect a superseded delivery failure.
			if old == r || old.FinishedAt.After(r.FinishedAt) || old.FinishedAt.Equal(r.FinishedAt) && old.Delivered {
				return r, false
			}
			saved.Infrastructure[i] = r
			return r, true
		}
	}
	saved.Infrastructure = append(saved.Infrastructure, r)
	return r, true
}

func (r InfrastructureReceipt) retainAssistManifest(old InfrastructureReceipt) InfrastructureReceipt {
	// A later pin delivery or failure carries no new main-source policy.
	if r.Kind == "source" && !r.AssistManifestKnown {
		r.AssistManifestKnown, r.AssistManifestDigest = old.AssistManifestKnown, old.AssistManifestDigest
	}
	return r
}

// Infrastructure returns detached server receipts from the run's durable index.
func (s *Store) Infrastructure(ctx context.Context, id string) ([]InfrastructureReceipt, error) {
	receipts, err := s.Deliveries(ctx, id)
	return slices.DeleteFunc(receipts, func(r InfrastructureReceipt) bool { return r.Delivered }), err
}

// Deliveries includes successful source deliveries and Pod registrations to prove
// the physical Pod history without a separate execution record.
func (s *Store) Deliveries(ctx context.Context, id string) ([]InfrastructureReceipt, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	state, err := s.lockRead(ctx, id)
	if err != nil {
		return nil, err
	}
	defer s.unlock()
	if state.Receipt != "" {
		return transferredDeliveries(id, state)
	}
	if state.CompletionUnknown {
		return nil, storage(deliveryEvidenceUnavailableReason, nil)
	}
	saved, err := s.load(id)
	if err != nil {
		return nil, err
	}
	if saved.CompletionUnknown || !s.deliveryKnown(id, saved) {
		return nil, storage(deliveryEvidenceUnavailableReason, nil)
	}
	return s.infrastructureHealth.full(id, saved.Infrastructure)
}
