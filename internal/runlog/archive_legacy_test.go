package runlog

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"
)

func TestArchiveLegacyGenerationNeverBecomesImplicitProof(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(t.Context(), directory, 4096)
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("legacy")))
	o := &archiveTestOwner{}
	s.BindArchiveOwner(o)
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("legacy index became affirmative completion")
	}
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte(" new")))
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	if err := restarted.CompleteArchive(t.Context(), "run", "workflow", false); err == nil || o.state.Handoff != nil {
		t.Fatal("new write or restart erased legacy uncertainty", err)
	}
	body, _, err := restarted.Read(t.Context(), "run", ReadRequest{})
	requireArchiveOK(t, err)
	if string(body) != "legacy new" {
		t.Fatal("unknown archive lost bytes", string(body))
	}
	if _, err := restarted.Infrastructure(t.Context(), "run"); err == nil {
		t.Fatal("legacy absence claimed certain delivery history")
	}
}

func TestArchiveInvalidIDsRefuseBeforeOwnershipChange(t *testing.T) {
	s, o := archiveStore(t)
	for _, id := range []string{"../other", "bad/id", ""} {
		calls := []func() error{
			func() error { _, err := s.ArchiveReady(t.Context(), id, "workflow"); return err },
			func() error { _, err := s.PrepareArchive(t.Context(), id); return err },
			func() error { return s.CompleteArchive(t.Context(), id, "workflow", true) },
		}
		for _, call := range calls {
			if err := call(); publicerr.Classify(err).Code() != publicerr.InvalidInput {
				t.Fatal("invalid ID reached archive ownership", id, err)
			}
		}
	}
	if o.state.Generation != 0 || o.state.Handoff != nil {
		t.Fatal("invalid ID changed ownership", o.state)
	}
}

func TestArchiveMissingIndexDoesNotBecomeEmptyProof(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", nil))
	requireArchiveOK(t, s.root.Remove("run.index.json"))
	if err := s.CompleteArchive(t.Context(), "run", "workflow", true); err == nil || o.state.Handoff != nil {
		t.Fatal("lost index became empty-generation proof", err)
	}
}
