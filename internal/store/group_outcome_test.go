package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type groupResult struct {
	index int
	err   error
}

// Each additional goroutine is durably waiting at the actual slot before the
// first member proceeds. No wall-clock window or batching delay is involved.
func startGroup(t *testing.T, p *groupProbe, calls ...func() error) <-chan groupResult {
	t.Helper()
	entered, resume := make(chan struct{}), make(chan struct{})
	first := true
	p.member = func() {
		if first {
			first = false
			close(entered)
			<-resume
		}
	}
	results := make(chan groupResult, len(calls))
	launch := func(i int) { go func() { results <- groupResult{i, calls[i]()} }() }
	launch(0)
	<-entered
	for i := 1; i < len(calls); i++ {
		launch(i)
		synctest.Wait()
	}
	close(resume)
	return results
}
func finishGroup(t *testing.T, results <-chan groupResult, n int) []error {
	t.Helper()
	out := make([]error, n)
	for range n {
		r := <-results
		out[r.index] = r.err
	}
	return out
}
func groupMutation(s *Store, id string) error {
	return s.change(context.Background(), mutation{actor: "operator", action: "cohort." + id, resource: "installation"}, func(tx *sql.Tx) error { return groupInsert(context.Background(), tx, id) })
}

func TestGroupCommitLateFailureKeepsNeighbors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checkGroupLateFailureKeepsNeighbors(t)
	})
}

func TestGroupCommitFailureResults(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit-error", true: "lost-reply"}[lost], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupFailureResults(t, lost)
			})
		})
	}
}

func TestGroupCommitOuterAbortPreservesCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls int
		fail := func() error {
			return s.observe(ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `ROLLBACK`)
				if err != nil {
					return err
				}
				cancel()
				return ctx.Err()
			})
		}
		out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, fail, func() error { calls++; return groupMutation(s, "c") }), 3)
		if out[0] == nil || errors.Is(out[0], context.Canceled) {
			t.Fatal("peer got offending cancellation", out[0])
		}
		if !errors.Is(out[1], context.Canceled) {
			t.Fatal("offending cause lost", out[1])
		}
		requireOK(t, out[2])
		if calls != 1 {
			t.Fatal("body replayed", calls)
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams WHERE name='a'`).Scan(&n))
		if n != 0 || p.commits.Load() != 1 {
			t.Fatal("poisoned group committed or next body ran in it", n, p.commits.Load())
		}
	})
}

func TestGroupCommitAfterFaultAndPanicAreLocal(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(map[bool]string{false: "error", true: "panic"}[panics], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupAfterFaultAndPanicAreLocal(t, panics)
			})
		})
	}
}

func checkGroupLateFailureKeepsNeighbors(t *testing.T) {
	s, p := groupFixture(t)
	atomicRepository(t, s)
	_, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Limit: 20})
	requireOK(t, err)
	head := independentHead(t, s.readers)
	generation := s.eventGeneration.Load()
	p.commits.Store(0)
	execute(t, s.writer, `CREATE TRIGGER reject_group_event BEFORE INSERT ON events WHEN NEW.dedupe='group-reject' BEGIN SELECT RAISE(ABORT,'group injected late event'); END`)
	ids := make([]int64, 3)
	create := func(i int) func() error {
		return func() error {
			a := importAdmin()
			a.Events = []stateport.EventWrite{atomicEvent(s, []string{"group-a", "group-b", "group-c"}[i])}
			if i == 1 {
				a.Events = append(a.Events, atomicEvent(s, "group-reject"))
			}
			issue, e := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: []string{"first", "refused", "last"}[i], Upstream: "origin", Repo: "origin/team/repo"})
			ids[i] = issue.ID
			return e
		}
	}
	results := finishGroup(t, startGroup(t, p, create(0), create(1), create(2)), 3)
	requireOK(t, results[0])
	requireOK(t, results[2])
	if results[1] == nil || !strings.Contains(errors.Unwrap(results[1]).Error(), "group injected") {
		t.Fatal("late failure lost", results)
	}
	if p.commits.Load() != 1 {
		t.Fatal("neighbors did not share commit", p.commits.Load())
	}
	after := independentHead(t, s.readers)
	if after.ID != head.ID+2 {
		t.Fatal("failed audit retained", head, after)
	}
	if s.eventGeneration.Load() != generation+2 {
		t.Fatal("failed member published", generation, s.eventGeneration.Load())
	}
	checkGroupIssueSequence(t, s, ids)
	execute(t, s.writer, `DROP TRIGGER reject_group_event`)
	requireOK(t, s.Close())
	again, e := Open(t.Context(), s.path, s.options)
	requireOK(t, e)
	defer func() { requireOK(t, again.Close()) }()
	_, e = again.Issue(t.Context(), 2)
	requireOK(t, e)
}

func checkGroupFailureResults(t *testing.T, lost bool) {
	s, p := groupFixture(t)
	failure := errors.New("commit acknowledgement unavailable")
	if lost {
		p.after = func() error { return failure }
	} else {
		p.before = func() error { return failure }
	}
	var replay bool
	noop := func() error {
		return s.change(t.Context(), mutation{actor: "operator", action: "cohort.replay", resource: "installation"}, func(tx *sql.Tx) error {
			var n int
			if e := tx.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams WHERE name='a'`).Scan(&n); e != nil {
				return e
			}
			replay = n == 1
			return unchanged{}
		})
	}
	out := finishGroup(t, startGroup(t, p, func() error {
		return s.observe(t.Context(), func(tx *sql.Tx) error { return groupInsert(t.Context(), tx, "a") })
	}, noop, func() error { return groupMutation(s, "c") }), 3)
	if !replay {
		t.Fatal("did not read tentative predecessor")
	}
	checkGroupFailureErrors(t, out, failure)
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
	want := 0
	if lost {
		want = 2
	}
	if n != want {
		t.Fatal("wrong actual commit outcome", n, want)
	}
	if s.issueFacts.facts != nil {
		t.Fatal("uncertain commit retained facts")
	}
	p.before = nil
	p.after = nil
	requireOK(t, groupMutation(s, "next"))
}

func checkGroupAfterFaultAndPanicAreLocal(t *testing.T, panics bool) {
	s, p := groupFixture(t)
	fault := errors.New("after commit fault")
	var recovered any
	s.purgeFault = func(point string) error {
		if point == "logs.purge.begin.after-commit" {
			if panics {
				panic(fault)
			}
			return fault
		}
		return nil
	}
	first := func() (err error) {
		defer func() { recovered = recover() }()
		return s.change(t.Context(), mutation{actor: "operator", action: "logs.purge.begin", resource: "installation"}, func(tx *sql.Tx) error { return groupInsert(t.Context(), tx, "a") })
	}
	out := finishGroup(t, startGroup(t, p, first, func() error { return groupMutation(s, "b") }), 2)
	requireOK(t, out[1])
	if panics {
		if recoveredError, ok := recovered.(error); !ok || !errors.Is(recoveredError, fault) {
			t.Fatal("panic lost or moved to another caller", recovered)
		}
	} else {
		var uncertain commitFailure
		if !errors.As(out[0], &uncertain) || !errors.Is(out[0], fault) {
			t.Fatal("after-commit fault mapping lost", out[0])
		}
	}
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
	if n != 2 {
		t.Fatal("committed neighbor lost", n)
	}
	if p.commits.Load() != 1 {
		t.Fatal("extra commit", p.commits.Load())
	}
	s.purgeFault = nil
	requireOK(t, groupMutation(s, "next"))
}

func checkGroupIssueSequence(t *testing.T, s *Store, ids []int64) {
	// CreateIssue retains its existing object-alongside-error shape;
	// the refused ID is tentative, not an acknowledged receipt.
	if ids[0] != 1 || ids[1] != 2 || ids[2] != 2 {
		t.Fatal("rolled back result/sequence escaped", ids)
	}
	page, e := s.Events(t.Context(), stateport.EventFilter{Limit: 20})
	requireOK(t, e)
	if len(page.Events) != 2 || page.Events[0].ID != 1 || page.Events[1].ID != 2 {
		t.Fatal("failed event sequence retained", page)
	}
	if len(s.issueFacts.facts) != 2 || s.issueFacts.facts[0].id != 1 || s.issueFacts.facts[1].id != 2 {
		t.Fatal("tentative issue facts retained", s.issueFacts.facts)
	}
}

func checkGroupFailureErrors(t *testing.T, out []error, failure error) {
	for i, e := range out {
		if !errors.Is(e, failure) {
			t.Fatalf("member %d lost storage cause: %v", i, e)
		}
	}
	var observeUncertain commitFailure
	if errors.As(out[0], &observeUncertain) {
		t.Fatal("observation gained audit wrapper")
	}
	for _, i := range []int{1, 2} {
		var uncertain commitFailure
		if !errors.As(out[i], &uncertain) {
			t.Fatal("audited result lost uncertainty", out[i])
		}
		diagnostic := strings.Join(publicerr.Classify(importOutcome(out[i])).Context, " ")
		if !strings.Contains(diagnostic, "run the same file again") || strings.Contains(diagnostic, "No issues imported.") {
			t.Fatal("uncertain import claimed rollback", diagnostic)
		}
	}
}
