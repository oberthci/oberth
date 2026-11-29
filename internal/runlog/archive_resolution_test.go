package runlog

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestArchiveTransferLookupCancellationReleasesSlot(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// The owner must honor the cancelled lookup, rather than return absence.
	s.owner = cancelledArchiveLookup{s.owner}
	if _, err := p.Resolve(ctx); err == nil {
		t.Fatal("cancelled lookup became confirmed absence")
	}
	if len(s.preparing) != 0 || s.seal == nil || s.seal.preparation != p {
		t.Fatal("failed lookup lost bounded recovery state or shared slot")
	}
	requireArchiveOK(t, s.ReconcileArchive(t.Context(), "run"))
	if s.seal != nil || len(s.preparing) != 0 {
		t.Fatal("confirmed absence did not retire coordination")
	}
}

type cancelledArchiveLookup struct{ logcontract.ArchiveOwner }

func (o cancelledArchiveLookup) ArchiveState(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	if err := ctx.Err(); err != nil {
		return logcontract.ArchiveState{}, err
	}
	return o.ArchiveOwner.ArchiveState(ctx, id)
}

func TestArchiveReconciliationPreservesInFlightBeginAndNewSeal(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	if err := s.ReconcileArchive(t.Context(), "run"); err == nil {
		t.Fatal("concurrent command mistook in-flight begin for absence")
	}
	if _, err := s.PrepareArchive(t.Context(), "run"); err == nil {
		t.Fatal("concurrent preparation replaced an in-flight transfer")
	}
	if err := s.Append(t.Context(), "run", []byte("late")); err == nil {
		t.Fatal("in-flight target was reopened")
	}
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	if s.seal == nil || s.seal.id != "run" {
		t.Fatal("stale preparation retired a newer seal")
	}
}

func TestArchivePreparationFailureReleasesSlotAndSeal(t *testing.T) {
	s, owner := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	owner.stateHidden = true
	if _, err := s.PrepareArchive(t.Context(), "run"); err == nil {
		t.Fatal("preparation guessed unavailable handoff")
	}
	if len(s.preparing) != 0 || s.seal != nil {
		t.Fatal("pre-begin error stranded coordination")
	}
	owner.stateHidden = false
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	owner.state.Receipt = "receipt"
	owner.state.Snapshot = &logcontract.ArchiveSnapshot{Proof: p.Snapshot.Proof}
	if _, err := p.Resolve(t.Context()); err == nil {
		t.Fatal("incomplete transfer was confirmed")
	}
	if len(s.preparing) != 0 || s.seal == nil {
		t.Fatal("mismatched snapshot stranded slot or lost target fence")
	}
	owner.state.Snapshot = &p.Snapshot
	requireArchiveOK(t, s.ReconcileArchive(t.Context(), "run"))
	if s.seal != nil || len(s.preparing) != 0 {
		t.Fatal("confirmed receipt did not retire coordination")
	}
}
