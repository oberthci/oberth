package runlog

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestRetentionSkipsRefusedCandidateAndStopsUnderBudget(t *testing.T) {
	s := newStore(t, 4096)
	owners := retentionOwners{"bad": {}, "good": {}, "later": {}}
	s.BindArchiveOwner(owners)
	body := []byte(strings.Repeat("x", 1024))
	for _, id := range []string{"bad", "good", "later"} {
		requireArchiveOK(t, s.Append(t.Context(), id, body))
		requireArchiveOK(t, s.CompleteArchive(t.Context(), id, "workflow", false))
	}
	// Same bytes, different inode, as after copying a volume. Keep the old inode live.
	requireArchiveOK(t, s.root.Rename("bad.log", "original"))
	requireArchiveOK(t, os.WriteFile(s.directory+"/bad.log", body, 0600))
	before, err := s.Inventory(t.Context(), usageClock)
	requireArchiveOK(t, err)
	queries := 0
	s.BindRetention(2048, func(context.Context) ([]string, error) {
		queries++
		return []string{"bad", "good", "later"}, nil
	})
	owners["later"].readState = func(state logcontract.ArchiveState) logcontract.ArchiveState {
		t.Error("retention continued after reaching budget")
		return state
	}
	if s.EnforceRetention(t.Context()) == nil {
		t.Fatal("refusal was not reported")
	}
	after, err := s.Inventory(t.Context(), usageClock)
	requireArchiveOK(t, err)
	if after.TrimsRefused != 1 || after.Evictions != 1 || after.RetainedBytes != before.RetainedBytes-1024 {
		t.Fatal("failed candidate blocked good eviction or counter", after)
	}
	for _, id := range []string{"bad", "good", "later"} {
		usage, err := s.Usage(t.Context(), id, usageClock())
		requireArchiveOK(t, err)
		if usage.Trimmed != (id == "good") {
			t.Fatal("wrong body evicted", id, usage)
		}
	}
	if queries != 1 {
		t.Fatal("file refusal refreshed eligibility", queries)
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	if queries != 1 {
		t.Fatal("candidates queried below budget", queries)
	}
}

func TestRetentionWritersNeverSeeRetentionErrors(t *testing.T) {
	s := newStore(t, 4096)
	s.BindArchiveOwner(retentionOwners{"append": {}, "capture": {}, "handoff": {}})
	requireArchiveOK(t, s.Append(t.Context(), "handoff", []byte("output")))
	calls := 0
	s.BindRetention(1, func(context.Context) ([]string, error) {
		calls++
		return nil, errors.New("retention unavailable")
	})
	requireArchiveOK(t, s.Append(t.Context(), "append", []byte("ordinary")))
	reservation, err := s.Reserve(t.Context(), "capture", native("node"))
	requireArchiveOK(t, err)
	requireArchiveOK(t, reservation.Capture(t.Context(), CaptureRequest{Source: io.NopCloser(strings.NewReader("captured"))}))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "handoff", "workflow", false))
	if calls != 0 {
		t.Fatal("writer scanned retention candidates", calls)
	}
	for _, id := range []string{"append", "capture", "handoff"} {
		usage, err := s.Usage(t.Context(), id, usageClock())
		requireArchiveOK(t, err)
		if usage.Trimmed || usage.Body.Logical == 0 {
			t.Fatal("writer lost committed bytes", id, usage)
		}
	}
	if s.EnforceRetention(t.Context()) == nil {
		t.Fatal("maintenance hid query failure")
	}
}

func TestRetentionWritersLeavePreparationSlotForOtherHandoffs(t *testing.T) {
	s := newStore(t, 4096)
	owners := retentionOwners{"old": {}, "other": {}, "running": {}}
	s.BindArchiveOwner(owners)
	for _, id := range []string{"old", "other"} {
		requireArchiveOK(t, s.Append(t.Context(), id, []byte("output")))
	}
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "old", "workflow", false))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"old"}, nil })
	var handoffErr error
	owners["old"].readState = func(state logcontract.ArchiveState) logcontract.ArchiveState {
		// If a writer starts retention, model another native completion at its seal.
		handoffErr = s.CompleteArchive(t.Context(), "other", "workflow", false)
		return state
	}
	requireArchiveOK(t, s.Append(t.Context(), "running", []byte("new output")))
	if handoffErr != nil {
		t.Fatal("retention took another handoff's preparation slot", handoffErr)
	}
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "other", "workflow", false))
	if owners["other"].state.Handoff == nil {
		t.Fatal("other handoff did not commit")
	}
}

func TestRetentionSingleFlight(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("output")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s.BindRetention(1, func(context.Context) ([]string, error) {
		entered <- struct{}{}
		<-release
		return []string{"run"}, nil
	})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- s.EnforceRetention(t.Context()) }()
	<-entered
	go func() { second <- s.EnforceRetention(t.Context()) }()
	select {
	case err := <-second:
		requireArchiveOK(t, err)
	case <-entered:
		close(release)
		<-first
		<-second
		t.Fatal("overlapping maintenance scanned twice")
	case <-time.After(time.Second):
		close(release)
		<-first
		<-second
		t.Fatal("overlapping maintenance waited for the flight")
	}
	close(release)
	requireArchiveOK(t, <-first)
}

func TestRetentionSkipsAlreadyTrimmedBodies(t *testing.T) {
	s, owner := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("output")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	s.BindRetention(1, func(context.Context) ([]string, error) { return []string{"run"}, nil })
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	owner.readState = func(state logcontract.ArchiveState) logcontract.ArchiveState {
		t.Error("already trimmed body acquired archive ownership")
		return state
	}
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
}

func TestRetentionPendingTrimClearsWhenProtected(t *testing.T) {
	for _, kind := range []string{"receipt", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, owner := archiveStore(t)
			requireArchiveOK(t, s.Append(t.Context(), "run", []byte("output")))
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
			before, err := s.Inventory(t.Context(), usageClock)
			requireArchiveOK(t, err)
			if before.PendingTrims != 1 {
				t.Fatal("pending intent hidden", before)
			}
			if kind == "receipt" {
				owner.state.Receipt = "purge"
			} else {
				owner.state.CompletionUnknown = true
			}
			s.archiveFault = nil
			s.BindRetention(logcontract.DefaultRetentionBudgetBytes, func(context.Context) ([]string, error) {
				t.Error("protected pending trim queried candidates below budget")
				return nil, nil
			})
			requireArchiveOK(t, s.EnforceRetention(t.Context()))
			after, err := s.Inventory(t.Context(), usageClock)
			requireArchiveOK(t, err)
			if after.PendingTrims != 0 || after.Evictions != 1 || after.Body.Logical != before.Body.Logical {
				t.Fatal("protected trim kept pending or lost evidence", after)
			}
		})
	}
}

func TestReviewBadCandidateDoesNotBlockLaterEviction(t *testing.T) {
	s := newStore(t, 4096)
	s.BindArchiveOwner(retentionOwners{"bad": {}, "good": {}, "later": {}})
	body := []byte(strings.Repeat("x", 1024))
	for _, id := range []string{"bad", "good", "later"} {
		requireArchiveOK(t, s.Append(t.Context(), id, body))
		requireArchiveOK(t, s.CompleteArchive(t.Context(), id, "workflow", false))
	}
	requireArchiveOK(t, s.root.Rename("bad.log", "original"))
	requireArchiveOK(t, os.Mkdir(s.directory+"/bad.log", 0700))
	before, previewErr := s.Inventory(t.Context(), usageClock)
	requireArchiveOK(t, previewErr)
	s.BindRetention(before.RetainedBytes-1024, func(context.Context) ([]string, error) { return []string{"bad", "good", "later"}, nil })
	err := s.EnforceRetention(t.Context())
	if err == nil {
		t.Fatal("bad candidate was not reported")
	}
	good, usageErr := s.Usage(t.Context(), "good", usageClock())
	requireArchiveOK(t, usageErr)
	later, usageErr := s.Usage(t.Context(), "later", usageClock())
	requireArchiveOK(t, usageErr)
	if !good.Trimmed || later.Trimmed {
		t.Fatalf("bad candidate blocked eviction: good trimmed=%v later trimmed=%v err=%v", good.Trimmed, later.Trimmed, err)
	}
}

func TestRetentionProtectionChangeKeepsOtherBodiesEligible(t *testing.T) {
	s := newStore(t, 4096)
	owners := retentionOwners{"old": {}, "new": {}}
	s.BindArchiveOwner(owners)
	for _, id := range []string{"old", "new"} {
		requireArchiveOK(t, s.Append(t.Context(), id, []byte(strings.Repeat("x", 1024))))
		requireArchiveOK(t, s.CompleteArchive(t.Context(), id, "workflow", false))
	}
	unavailable := errors.New("unexpected eligibility refresh")
	queries := 0
	s.BindRetention(1024, func(context.Context) ([]string, error) {
		queries++
		if queries > 1 {
			return nil, unavailable
		}
		// Model a candidate becoming ineligible after the first snapshot.
		owners["old"].state.CompletionUnknown = true
		return []string{"old", "new"}, nil
	})
	requireArchiveOK(t, s.EnforceRetention(t.Context()))
	if queries != 1 {
		t.Fatal("protection change refreshed eligibility", queries)
	}
	for _, id := range []string{"old", "new"} {
		usage, err := s.Usage(t.Context(), id, usageClock())
		requireArchiveOK(t, err)
		want := int64(1024)
		if id == "new" {
			want = 0
		}
		if usage.Trimmed != (id == "new") || usage.Body.Logical != want {
			t.Fatal("changed protection hid pressure or lost protected body", id, usage)
		}
	}
}
