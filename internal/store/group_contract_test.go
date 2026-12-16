package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestGroupCommitFactsReadFailureDropsCacheOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		issue := manualIssue(t, s)
		primeGroupFacts(t, s)
		p.commits.Store(0)
		p.query = func(q string) error {
			if strings.HasPrefix(q, issueFactColumns) {
				return errors.New("facts read refused")
			}
			return nil
		}
		update := func(title string) func() error {
			return func() error {
				_, err := s.UpdateIssue(t.Context(), importAdmin(), model.IssuePatch{ID: issue.ID, Title: &title})
				return err
			}
		}
		out := finishGroup(t, startGroup(t, p, update("first"), update("last")), 2)
		for _, err := range out {
			requireOK(t, err)
		}
		if s.issueFacts.facts != nil || p.commits.Load() != 1 {
			t.Fatal("cache-only read failure changed durable outcome", p.commits.Load())
		}
		p.query = nil
		got, err := s.Issue(t.Context(), issue.ID)
		requireOK(t, err)
		if got.Title != "last" || got.Revision != issue.Revision+2 {
			t.Fatal("durable neighbor lost", got)
		}
	})
}

func TestGroupCommitNoopsRollBackAndStaySilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		generation := s.eventGeneration.Load()
		noop := func(id string) func() error {
			return func() error {
				return s.change(t.Context(), mutation{actor: "operator", action: "cohort.noop", resource: "installation"}, func(tx *sql.Tx) error {
					if err := groupInsert(t.Context(), tx, id); err != nil {
						return err
					}
					s.noteChange(stateport.Change{Upstream: id})
					return unchanged{}
				})
			}
		}
		for _, err := range finishGroup(t, startGroup(t, p, noop("a"), noop("b")), 2) {
			requireOK(t, err)
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
		if n != 0 || p.commits.Load() != 0 || s.eventGeneration.Load() != generation || !strings.Contains(s.Metrics(), "oberth_transaction_seconds_count 1\n") {
			t.Fatal("no-op scope was committed/published/duplicated", n, p.commits.Load(), s.Metrics())
		}
	})
}

func TestGroupCommitNativeTimingAndReplayStaySilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		run := timingRun(t, s, "cohort-timing")
		p.commits.Store(0)
		generation := s.eventGeneration.Load()
		head := independentHead(t, s.readers)
		v := stepmodel.NativeTiming{WorkflowUID: run.Origin.NativeUID(), Process: "observer", Sequence: 1}
		batch := stateport.NativeTimingBatch{RunID: run.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"build": v}}
		call := func() error { return s.SaveNativeTiming(t.Context(), batch) }
		out := finishGroup(t, startGroup(t, p, call, call), 2)
		for _, err := range out {
			requireOK(t, err)
		}
		if p.commits.Load() != 1 || s.eventGeneration.Load() != generation || independentHead(t, s.readers) != head {
			t.Fatal("silent timing/replay changed public state", p.commits.Load())
		}
		got, err := s.NativeTiming(t.Context(), run.ID, []string{"build"})
		requireOK(t, err)
		if got["build"].Sequence != 1 {
			t.Fatal("timing receipt lost", got)
		}
	})
}

func TestGroupCommitCanceledSlotWinnerSettlesPredecessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		m, err := s.beginMember(t.Context())
		requireOK(t, err)
		requireOK(t, m.open())
		requireOK(t, groupInsert(t.Context(), m.group.tx, "a"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		winner, err := s.registerWrite(ctx, false)
		requireOK(t, err)
		m.err = m.retain(nil)
		if m.group.freeze() {
			t.Fatal("missing eligible waiter")
		}
		<-s.writes
		requireOK(t, winner.acquireToken())
		cancel() // Precisely after slot ownership, before inspecting the group.
		result := make(chan error, 1)
		go func() {
			_, again, err := winner.inspectOwner(true)
			if again {
				_, err = winner.take(true)
			}
			winner.finish()
			result <- err
		}()
		m.awaitTurn()
		m.complete()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal("canceled winner lost cause", err)
		}
		if p.commits.Load() != 1 {
			t.Fatal("canceled winner abandoned predecessor")
		}
		requireOK(t, groupMutation(s, "next"))
	})
}

func TestGroupCommitNewSlotWinnerSettlesOldCohort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		m, err := s.beginMember(t.Context())
		requireOK(t, err)
		requireOK(t, m.open())
		requireOK(t, groupInsert(t.Context(), m.group.tx, "a"))
		paused, err := s.registerWrite(t.Context(), false)
		requireOK(t, err)
		m.err = m.retain(nil)
		if m.group.freeze() {
			t.Fatal("missing pre-cutoff registration")
		}
		result := make(chan error, 1)
		go func() { result <- groupMutation(s, "new") }()
		synctest.Wait()
		<-s.writes // Only the post-cutoff caller is actually at the channel.
		m.awaitTurn()
		m.complete()
		paused.finish()
		requireOK(t, <-result)
		if p.commits.Load() != 2 {
			t.Fatal("new caller extended the old cohort", p.commits.Load())
		}
	})
}

func TestGroupCommitNestedImportDryRunIsLocal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		atomicRepository(t, s)
		q := importReleaseBatch(2)
		q.DryRun = true
		source, err := q.Source()
		requireOK(t, err)
		stage, err := s.stageImportedIssues(t.Context(), q, source)
		requireOK(t, err)
		defer func() { requireOK(t, s.dropImportStage(t.Context(), stage)) }()
		head := independentHead(t, s.readers)
		generation := s.eventGeneration.Load()
		p.commits.Store(0)
		dry := func() error {
			return s.change(t.Context(), mutation{actor: "operator", action: "issue.import", resource: "issue"}, func(tx *sql.Tx) error {
				if err := s.publishImportedIssues(t.Context(), tx, stage, q); err != nil {
					return err
				}
				return unchanged{}
			})
		}
		out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, dry, func() error { return groupMutation(s, "c") }), 3)
		for _, err := range out {
			requireOK(t, err)
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues`).Scan(&n))
		if n != 0 || independentHead(t, s.readers).ID != head.ID+2 || s.eventGeneration.Load() != generation+2 || p.commits.Load() != 1 {
			t.Fatal("dry-run metadata/rows/audit escaped its savepoint", n)
		}
	})
}
