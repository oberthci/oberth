package runlog

import (
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

// Unit fixtures supply the same affirmative handoff and atomic transfer that
// real-store composition tests exercise through the native/store owners.
func authorizeTestPurge(t *testing.T, s *Store, id string) *archiveTestOwner {
	t.Helper()
	saved, err := s.load(id)
	requireArchiveOK(t, err)
	saved.Generation = 1
	requireArchiveOK(t, s.save(id, saved))
	o := &archiveTestOwner{state: logcontract.ArchiveState{Generation: 1}}
	s.BindArchiveOwner(o)
	requireArchiveOK(t, s.CompleteArchive(t.Context(), id, "workflow", true))
	p, err := s.PrepareArchive(t.Context(), id)
	requireArchiveOK(t, err)
	o.state.Receipt, o.state.Snapshot = "receipt", &p.Snapshot
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	return o
}

func completedTestPurge(o *archiveTestOwner) {
	o.state.Completed = true
	o.state.Removal = &logcontract.ArchiveRemoval{DirectorySynced: true}
}
