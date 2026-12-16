package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssueImportCleanupAfterWriterTimeout(t *testing.T) {
	for _, point := range []struct {
		name string
		rows int64
	}{{"staging", 128}, {"publication", 2000}} {
		t.Run(point.name, func(t *testing.T) {
			s := testStore(t)
			s.options.BusyTimeout = 60 * time.Millisecond
			other := s.writer
			probe := &importBatchProbe{}
			probeImportBatches(t, s, probe)
			var held *sql.Tx
			var once sync.Once
			probe.afterCommit = func() (err error) {
				if probe.records.Load() >= point.rows {
					once.Do(func() { held, err = other.BeginTx(t.Context(), nil) })
				}
				return err
			}
			// Acquire the real main-database lock after a committed staging batch,
			// and retain it until import (including cleanup) has returned.
			_, failure := s.ImportIssues(t.Context(), importAdmin(), importReleaseBatch(2000))
			if held == nil {
				t.Fatal("competing writer was not acquired")
			}
			requireOK(t, held.Rollback())
			if failure == nil {
				t.Fatal("contended import unexpectedly succeeded")
			}
			n, audits, seq := issueImportRows(t, s)
			if n != 0 || audits != 0 || seq != 0 {
				t.Fatal("failed import changed live state", n, audits, seq)
			}
			stages := importStageCount(t, s)
			assertImportBatchRetry(t, s, importReleaseBatch(2000))
			afterRetry := importStageCount(t, s)
			if stages != 0 || afterRetry != 0 {
				t.Fatalf("failed import retained private staging: before retry=%d after successful retry/replay=%d", stages, afterRetry)
			}
		})
	}
}

func TestIssueImportCleanupWaitsForWriterSlot(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "cancelled"}[cancelled], func(t *testing.T) {
			checkImportCleanupWriterSlot(t, cancelled)
		})
	}
}

func checkImportCleanupWriterSlot(t *testing.T, cancelled bool) {
	t.Helper()
	s := testStore(t)
	s.stopUses()
	<-s.usesDone
	q := importReleaseBatch(1)
	source, err := q.Source()
	requireOK(t, err)
	stage, err := s.stageImportedIssues(t.Context(), q, source)
	requireOK(t, err)
	peer, err := s.stageImportedIssues(t.Context(), q, source)
	requireOK(t, err)
	// The real writer transaction owns the slot. Fake time makes exceeding its
	// acquisition timeout deterministic, without imposing a throughput deadline.
	synctest.Test(t, func(t *testing.T) {
		originalWrites := s.writes
		defer func() { s.writes = originalWrites }()
		s.writes = make(chan struct{}, 1)
		tx, release, err := s.beginWrite(t.Context())
		requireOK(t, err)
		var releaseOnce sync.Once
		defer releaseOnce.Do(release)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if cancelled {
			cancel()
		}
		done := make(chan struct{})
		go func() {
			_ = s.dropImportStage(ctx, stage)
			close(done)
		}()
		synctest.Wait()
		<-time.After(2 * s.options.BusyTimeout)
		synctest.Wait()
		select {
		case <-done:
			t.Error("cleanup abandoned its stage while the writer slot was held")
		default:
		}
		// DROP must not use the connection while this transaction owns it.
		var got int
		requireOK(t, tx.QueryRow(`SELECT count(*) FROM sqlite_temp_master WHERE name LIKE 'import_%'`).Scan(&got))
		if got != 2 {
			t.Error("cleanup changed another writer's connection", got)
		}
		releaseOnce.Do(release)
		<-done
		// All scoped writers are finished. Disassociate lifecycle accounting
		// before this fixture resumes using the same store outside the bubble.
		s.writeState.users.Wait()
	})
	var rows int
	requireOK(t, s.writer.QueryRow(`SELECT count(*) FROM `+peer).Scan(&rows))
	if got := importStageCount(t, s); got != 1 || rows != 1 {
		t.Fatal("cleanup failed to reclaim only its own stage", got, rows)
	}
	_ = s.dropImportStage(t.Context(), peer)
	if got := importStageCount(t, s); got != 0 {
		t.Fatal("peer cleanup retained staging", got)
	}
}

func TestIssueImportCleanupAfterStageCreationFailure(t *testing.T) {
	s := testStore(t)
	failure := errors.New("stage creation commit acknowledgement failed")
	probe := &importBatchProbe{afterCommit: func() error { return failure }}
	probeImportBatches(t, s, probe)
	_, err := s.ImportIssues(t.Context(), importAdmin(), importReleaseBatch(2000))
	if !errors.Is(err, failure) {
		t.Fatal("stage creation failure lost", err)
	}
	if got := importStageCount(t, s); got != 0 {
		t.Fatal("failed stage creation retained its committed table", got)
	}
	n, audits, seq := issueImportRows(t, s)
	if n != 0 || audits != 0 || seq != 0 {
		t.Fatal("failed stage creation changed live state", n, audits, seq)
	}
	probe.afterCommit = nil
	assertImportBatchRetry(t, s, importReleaseBatch(2000))
}

func TestIssueImportReturnsCleanupError(t *testing.T) {
	s := testStore(t)
	failure := errors.New("cleanup acknowledgement failed")
	// The real DROP completes, then its driver reports an error. Verify that
	// cleanup errors reach the caller without claiming the publication rolled back.
	probeImportBatches(t, s, &importBatchProbe{cleanupError: failure})
	_, err := s.ImportIssues(t.Context(), importAdmin(), importReleaseBatch(2000))
	if !errors.Is(err, failure) {
		t.Fatal("cleanup error was discarded", err)
	}
	if strings.Contains(strings.Join(publicerr.Classify(err).Context, " "), "No issues imported.") {
		t.Fatal("cleanup error misreported committed publication", err)
	}
	n, audits, seq := issueImportRows(t, s)
	if n != 2000 || audits != 1 || seq != 2049 || importStageCount(t, s) != 0 {
		t.Fatal("cleanup error changed publication", n, audits, seq)
	}
}

func importStageCount(t *testing.T, s *Store) int {
	t.Helper()
	var stages int
	requireOK(t, s.writer.QueryRow(`SELECT count(*) FROM sqlite_temp_master WHERE name LIKE 'import_%'`).Scan(&stages))
	return stages
}
