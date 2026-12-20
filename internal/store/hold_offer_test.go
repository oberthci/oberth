package store

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func offerIntent(r stateport.Run) stateport.HoldAction {
	q := cycleIntent(r, "build", 1)
	q.Kind, q.Cycle.Operation, q.Argv, q.TimeoutS = "offer", "offer", nil, 0
	return q
}

func TestRecordedHoldOfferNeedsNoWriterOrRun(t *testing.T) {
	s, r := assistFixture(t)
	q := offerIntent(r)
	var admission string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT admission FROM runs WHERE id=?`, r.ID).Scan(&admission))
	for _, outcome := range []string{"", "expired"} {
		q.Cycle.Outcome = outcome
		requireOK(t, s.Assist(t.Context(), stateport.Action{}, q))
		// Poison the full-run load, and occupy the writer throughout the replay.
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission='{' WHERE id=?`, r.ID)
		requireOK(t, err)
		requireOK(t, s.Assist(t.Context(), stateport.Action{}, q))
		s.writes <- struct{}{}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		err = s.Assist(ctx, stateport.Action{}, q)
		cancel()
		<-s.writes
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=? WHERE id=?`, admission, r.ID)
		requireOK(t, err)
	}
	assertOfferCount(t, s, r.ID, 2)
}

func TestHoldOfferConcurrentReceipts(t *testing.T) {
	s, r := assistFixture(t)
	q := offerIntent(r)
	for _, outcome := range []string{"", "expired"} {
		q.Cycle.Outcome = outcome
		start := make(chan struct{})
		results := make(chan error, 16)
		var workers sync.WaitGroup
		for range cap(results) {
			workers.Go(func() {
				<-start
				results <- s.Assist(t.Context(), stateport.Action{}, q)
			})
		}
		close(start)
		workers.Wait()
		close(results)
		for err := range results {
			requireOK(t, err)
		}
	}
	assertOfferCount(t, s, r.ID, 2)
}

func TestHoldOfferWriteRechecksAfterRead(t *testing.T) {
	s, r := assistFixture(t)
	q := offerIntent(r)
	for _, outcome := range []string{"", "expired"} {
		q.Cycle.Outcome = outcome
		recorded, err := holdOfferRecorded(t.Context(), s.readers, q)
		requireOK(t, err)
		if recorded {
			t.Fatal("new receipt already recorded")
		}
		requireOK(t, s.Assist(t.Context(), stateport.Action{}, q))
		// Another observer committed between our read and serialized write.
		requireOK(t, s.observe(t.Context(), func(tx *sql.Tx) error {
			if err := s.applyHold(t.Context(), tx, cycleWrite{q: q}); err != nil {
				return err
			}
			return s.appendAudit(t.Context(), tx, mutation{"", "run.assist", "run", q.RunID, q.Audit("")})
		}))
	}
	assertOfferCount(t, s, r.ID, 2)
}

func assertOfferCount(t *testing.T, s *Store, id string, want int) {
	t.Helper()
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE resource_id=? AND action='run.assist' AND json_extract(details,'$.Kind')='offer'`, id).Scan(&count))
	if count != want {
		t.Fatal("receipt replay appended audits", count, want)
	}
}
