package runlog

import (
	"bytes"
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/logcontract"
	"io"
	"os"
	"strings"
	"testing"
)

func TestRetentionPreservesIndexAndPurgeAfterTrim(t *testing.T) {
	s, o := archiveStore(t)
	entry := native("node")
	reservation, err := s.Reserve(t.Context(), "run", entry)
	requireArchiveOK(t, err)
	requireArchiveOK(t, reservation.Capture(t.Context(), CaptureRequest{Source: io.NopCloser(strings.NewReader("output"))}))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	before, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	after, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("eviction changed index evidence")
	}
	body, meta, err := s.Read(t.Context(), "run", ReadRequest{})
	requireArchiveOK(t, err)
	if len(body) != 0 || meta.Reason != "log trimmed" || !meta.Truncated {
		t.Fatal("trim hidden", string(body), meta)
	}
	usage, err := s.Usage(t.Context(), "run", usageClock())
	requireArchiveOK(t, err)
	if !usage.Trimmed || usage.Body.Logical != 0 || usage.Index.Logical == 0 || !usage.Incomplete {
		t.Fatal(usage)
	}
	if err := s.Append(t.Context(), "run", []byte("late")); err == nil {
		t.Fatal("evicted body regenerated")
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	assertTrimmedInventory(t, s, usage.Index.Logical)
	ready, err := s.Archived(t.Context(), "run", []ContainerLog{entry})
	requireArchiveOK(t, err)
	if !ready {
		t.Fatal("intentional trim blocked native cleanup")
	}
	// An operator can still transfer the unchanged index and original proof.
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	o.state.Receipt, o.state.Snapshot = "purge", &p.Snapshot
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	_, err = s.Purge(t.Context(), "run")
	requireArchiveOK(t, err)
}

func TestRetentionRecoversMarkerBeforeUnlink(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("recover")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	interrupted := errors.New("interrupted")
	s.archiveFault = func(point string) error {
		if point == "trim.before-unlink" {
			return interrupted
		}
		return nil
	}
	if !errors.Is(s.EnforceRetention(t.Context()), interrupted) {
		t.Fatal("fault not reached")
	}
	directory := s.directory
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	// Raising the budget must still complete the durable unlink intent.
	restarted.BindRetention(logcontract.DefaultRetentionBudgetBytes, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, restarted.EnforceRetention(t.Context()))
	if _, err := os.Stat(directory + "/run.log"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("trim intent not replayed", err)
	}
	out, err := restarted.Inventory(t.Context(), usageClock)
	requireArchiveOK(t, err)
	if out.Evictions != 1 || out.Body.Logical != 0 {
		t.Fatal(out)
	}
}

func TestRetentionNeverEvictsUnsettledOrBusyLogs(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("active")))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	assertBody := func() {
		t.Helper()
		body, _, err := s.Read(t.Context(), "run", ReadRequest{})
		requireArchiveOK(t, err)
		if string(body) != "active" {
			t.Fatal("active body evicted", string(body))
		}
	}
	assertBody()
	// Even a stale candidate with affirmative handoff cannot race a live capture.
	s.BindRetention(0, nil)
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	key := copyKey("run", native("node"))
	s.active.Store(key, struct{}{})
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	assertBody()
	s.active.Delete(key)
	o.state.CompletionUnknown = true
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	assertBody()
}

func TestRetentionWaitsForMaintenanceAfterArchiveCompletion(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte(strings.Repeat("x", 1024))))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	usage, err := s.Usage(t.Context(), "run", usageClock())
	requireArchiveOK(t, err)
	if usage.Trimmed {
		t.Fatal("archive completion enforced retention")
	}
	select {
	case <-s.RetentionNeeded():
	default:
		t.Fatal("archive completion did not signal maintenance")
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	usage, err = s.Usage(t.Context(), "run", usageClock())
	requireArchiveOK(t, err)
	if !usage.Trimmed {
		t.Fatal("maintenance did not enforce retention")
	}
}

type retentionOwners map[string]*archiveTestOwner

func (o retentionOwners) ReopenArchive(ctx context.Context, id string) (int64, error) {
	return o[id].ReopenArchive(ctx, id)
}
func (o retentionOwners) ArchiveState(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	return o[id].ArchiveState(ctx, id)
}
func (o retentionOwners) CommitArchive(ctx context.Context, id string, p logcontract.ArchiveProof) error {
	return o[id].CommitArchive(ctx, id, p)
}
func (o retentionOwners) MarkArchiveUnknown(ctx context.Context, id string) error {
	return o[id].MarkArchiveUnknown(ctx, id)
}

func TestRetentionEvictsOldestFinishedBodyFirst(t *testing.T) {
	s := newStore(t, 4096)
	owners := retentionOwners{"old": {}, "new": {}, "later": {}, "running": {}}
	s.BindArchiveOwner(owners)
	body := []byte(strings.Repeat("x", 1024))
	for _, id := range []string{"old", "new", "later", "running"} {
		requireArchiveOK(t, s.Append(t.Context(), id, body))
	}
	for _, id := range []string{"old", "new", "later"} {
		requireArchiveOK(t, s.CompleteArchive(t.Context(), id, "workflow", false))
	}
	queries := 0
	candidates := func(context.Context) ([]string, error) {
		queries++
		return []string{"old", "new", "later"}, nil
	}
	s.BindRetention(3072, candidates)
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	for _, id := range []string{"old", "new", "later", "running"} {
		usage, err := s.Usage(t.Context(), id, usageClock())
		requireArchiveOK(t, err)
		if usage.Trimmed != (id == "old") {
			t.Fatal("wrong eviction order", id, usage)
		}
	}
	// Running output contributes pressure; only maintenance trims eligible logs.
	requireArchiveOK(t, s.Append(t.Context(), "running", body))
	usage, err := s.Usage(t.Context(), "new", usageClock())
	requireArchiveOK(t, err)
	if usage.Trimmed {
		t.Fatal("append enforced retention")
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	usage, err = s.Usage(t.Context(), "new", usageClock())
	requireArchiveOK(t, err)
	if !usage.Trimmed {
		t.Fatal("running output did not apply trim pressure", usage)
	}
	s.BindRetention(1024, candidates)
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	usage, err = s.Usage(t.Context(), "later", usageClock())
	requireArchiveOK(t, err)
	if !usage.Trimmed {
		t.Fatal("tick did not enforce retention")
	}
	usage, err = s.Usage(t.Context(), "running", usageClock())
	requireArchiveOK(t, err)
	if usage.Trimmed || usage.Body.Logical != 2048 {
		t.Fatal("running log evicted", usage)
	}
	if queries != 3 {
		t.Fatal("already trimmed body refreshed eligibility", queries)
	}
}

func TestRetentionRefusesReplacedEvidence(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("original")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	requireArchiveOK(t, s.root.Remove("run.log"))
	requireArchiveOK(t, os.WriteFile(s.directory+"/run.log", []byte("replacement"), 0600))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	if s.EnforceRetention(t.Context()) == nil {
		t.Fatal("replaced body authorized eviction")
	}
	body, err := os.ReadFile(s.directory + "/run.log")
	requireArchiveOK(t, err)
	if string(body) != "replacement" {
		t.Fatal("replaced evidence deleted")
	}
}

func TestRetentionWaitsForTickAfterCaptureCommit(t *testing.T) {
	s := newStore(t, 4096)
	s.BindArchiveOwner(retentionOwners{"old": {}, "running": {}})
	requireArchiveOK(t, s.Append(t.Context(), "old", []byte(strings.Repeat("x", 1024))))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "old", "workflow", false))
	reservation, err := s.Reserve(t.Context(), "running", native("node"))
	requireArchiveOK(t, err)
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"old"}, nil })
	requireArchiveOK(t, reservation.Capture(t.Context(), CaptureRequest{Source: io.NopCloser(strings.NewReader(strings.Repeat("x", 1024)))}))
	usage, err := s.Usage(t.Context(), "old", usageClock())
	requireArchiveOK(t, err)
	if usage.Trimmed {
		t.Fatal("capture commit enforced retention")
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	usage, err = s.Usage(t.Context(), "old", usageClock())
	requireArchiveOK(t, err)
	if !usage.Trimmed {
		t.Fatal("tick did not enforce retention")
	}
	usage, err = s.Usage(t.Context(), "running", usageClock())
	requireArchiveOK(t, err)
	if usage.Trimmed || usage.Body.Logical != 1024 {
		t.Fatal("running capture lost", usage)
	}
}

func assertTrimmedInventory(t *testing.T, s *Store, indexBytes int64) {
	t.Helper()
	preview, err := s.Inventory(t.Context(), usageClock)
	requireArchiveOK(t, err)
	if preview.Evictions != 1 || preview.RetainedBytes != indexBytes {
		t.Fatal("eviction counted twice", preview)
	}
}

func (o retentionOwners) BeginArchiveTrim(ctx context.Context, id string) (*logcontract.ArchiveProof, error) {
	return o[id].BeginArchiveTrim(ctx, id)
}
