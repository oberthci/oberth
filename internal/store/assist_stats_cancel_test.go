package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Only the parent's cancellation observation is controlled; SQL uses its own
// live context so this specifically exercises the successful final-page path.
type statsParentContext struct {
	context.Context
	observe func()
}

func (c statsParentContext) Err() error {
	c.observe()
	return c.Context.Err()
}

func TestAssistStatsCollectChecksCallerAfterRead(t *testing.T) {
	for _, after := range []int{1, 2} {
		t.Run(fmt.Sprint(after), func(t *testing.T) {
			s, r := statsFixture(t)
			tx, err := s.readers.BeginTx(t.Context(), nil)
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			read := statsRead{tx: tx}
			q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)}
			page, more, err := read.runs(t.Context(), q, statsCursor{})
			requireOK(t, err)
			_, err = read.children(t.Context(), page.facts)
			requireOK(t, err)
			if more || len(page.facts) != 1 {
				t.Fatal("fixture must finish in the first page")
			}
			completeRows := read.budget.rows
			read.budget = statsBudget{}
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			checks := 0
			observed := statsParentContext{Context: parent, observe: func() {
				if read.budget.rows == completeRows {
					checks++
					if checks == after {
						cancel()
					}
				}
			}}
			_, err = read.collect(observed, t.Context(), q)
			if !errors.Is(err, context.Canceled) || read.budget.rows != completeRows {
				t.Fatal("successful final page ignored caller cancellation after reads", err, read.budget.rows, completeRows)
			}
		})
	}
}

// Pause at an aggregation checkpoint to expire real context timers in virtual
// time. SQL and JSON decoding have already finished before this context is used.
type statsPauseContext struct {
	context.Context
	checks int
}

func (c *statsPauseContext) Err() error {
	c.checks++
	if c.checks == 20 {
		time.Sleep(5 * time.Second) //nolint:forbidigo // Advances synctest virtual time at an aggregation checkpoint.
		synctest.Wait()
	}
	return c.Context.Err()
}

func TestAssistStatsAggregationDeadlineKeepsCompletePrefix(t *testing.T) {
	for _, budget := range []time.Duration{10 * time.Second, time.Second} {
		t.Run(budget.String(), func(t *testing.T) { testStatsAggregationDeadline(t, budget) })
	}
}

func testStatsAggregationDeadline(t *testing.T, callerBudget time.Duration) {
	s, r := statsFixture(t)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	read := statsRead{tx: tx}
	q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)}
	page, _, err := read.runs(t.Context(), q, statsCursor{})
	requireOK(t, err)
	facts, err := read.children(t.Context(), page.facts)
	requireOK(t, err)
	requireOK(t, read.add(t.Context(), facts))
	want := read.out
	want.Totals, want.Repositories = read.aggregate.Result()
	read.aggregate.AddHistory(&want)
	var wantErr error
	if callerBudget < statsTimeout {
		wantErr = context.DeadlineExceeded
	} else {
		want.Partial, want.PartialReason = true, "time budget reached"
	}
	// An interrupted older run must not change counts, repository rows or refusal coverage.
	facts[0].Run.Repo = "origin/team/older"
	facts[0].Run.Sequence--
	for i := range facts[0].Audits {
		facts[0].Audits[i].At = r.CreatedAt.Add(-time.Hour)
	}
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), callerBudget)
		defer cancel()
		readCtx, stop := context.WithTimeout(parent, statsTimeout)
		defer stop()
		ctx := &statsPauseContext{Context: readCtx}
		err := read.add(ctx, facts)
		if !errors.Is(err, context.DeadlineExceeded) || ctx.checks != 20 {
			t.Fatal("aggregation ignored deadline", err, ctx.checks)
		}
		_, err = read.collect(parent, readCtx, q)
		if !errors.Is(err, wantErr) {
			t.Fatal("wrong deadline classification", err, wantErr)
		}
		got := read.out
		got.Totals, got.Repositories = read.aggregate.Result()
		read.aggregate.AddHistory(&got)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("interrupted run changed complete prefix", got, want)
		}
	})
}
