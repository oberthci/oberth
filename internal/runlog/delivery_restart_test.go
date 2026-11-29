package runlog

import (
	"os"
	"testing"
	"time"
)

func TestArchiveRestartDoesNotReviveMissedSuccess(t *testing.T) {
	directory := t.TempDir()
	s, err := Open(t.Context(), directory, 4096)
	requireArchiveOK(t, err)
	o := &archiveTestOwner{}
	s.BindArchiveOwner(o)
	done, err := s.BeginDelivery(t.Context(), "run")
	requireArchiveOK(t, err)
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", FinishedAt: time.Unix(100, 0).UTC()}
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	r.Delivered, r.FinishedAt = true, time.Unix(101, 0).UTC()
	requireArchiveOK(t, os.Chmod(directory, 0500))
	err = s.RecordInfrastructure(t.Context(), r)
	if err == nil {
		t.Fatal("missed success was not injected")
	}
	done()
	requireArchiveOK(t, os.Chmod(directory, 0700))
	got, err := s.Infrastructure(t.Context(), "run")
	requireArchiveOK(t, err)
	if len(got) != 0 {
		t.Fatal("volatile success failed to mask older failure", got)
	}
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	if got, err := restarted.Infrastructure(t.Context(), "run"); err == nil {
		t.Fatal("restart revived stale failure or claimed certain absence", got)
	}
	if err := restarted.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("lost callback became affirmative handoff")
	}
}
