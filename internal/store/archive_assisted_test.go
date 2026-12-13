package store

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistedHandoffRetainsEvidenceFences(t *testing.T) {
	for _, fence := range []string{"active", "uid", "generation", "unknown", "purge", "proof"} {
		t.Run(fence, func(t *testing.T) {
			s, r := assistFixture(t)
			r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
			generation, err := s.ReopenArchive(t.Context(), r.ID)
			requireOK(t, err)
			if fence != "active" {
				requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
			}
			proof := newPurgeStateFixture(t, false).snapshot.Proof
			proof.WorkflowUID, proof.Generation = r.Origin.NativeUID(), generation
			switch fence {
			case "uid":
				proof.WorkflowUID = "another-workflow"
			case "generation":
				_, err = s.ReopenArchive(t.Context(), r.ID)
				requireOK(t, err)
			case "unknown":
				requireOK(t, s.MarkArchiveUnknown(t.Context(), r.ID))
			case "purge":
				execute(t, s.writer, `INSERT INTO purge(run_id,receipt,completed) VALUES('cycles','existing-receipt',0)`)
			case "proof":
				proof.Digest = "invalid"
			}
			before, err := s.ArchiveState(t.Context(), r.ID)
			requireOK(t, err)
			if err = s.CommitArchive(t.Context(), r.ID, proof); err == nil {
				t.Fatal("assisted handoff bypassed evidence fence", fence)
			}
			after, err := s.ArchiveState(t.Context(), r.ID)
			requireOK(t, err)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("refused handoff changed archive authority", before, after)
			}
		})
	}
}

func TestArchiveHandoffKeepsPendingPublicationProtected(t *testing.T) {
	f := newPurgeStateFixture(t, false)
	s, r := f.db, f.run
	generation, err := s.ReopenArchive(t.Context(), r.ID)
	requireOK(t, err)
	requireOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: "operator"}, publicationIntent(r)))
	f.snapshot.Proof.Generation = generation
	requireOK(t, s.CommitArchive(t.Context(), r.ID, f.snapshot.Proof))
	reason, err := s.LogProtection(t.Context(), r.ID)
	requireOK(t, err)
	if reason != "publication protects logs" {
		t.Fatal("handoff removed pending publication protection", reason)
	}
	if err = s.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{r.ID, "purge", f.snapshot}); err == nil {
		t.Fatal("pending publication became purgeable after handoff")
	}
	checkLogSnapshot(t, s, r.ID)
}
