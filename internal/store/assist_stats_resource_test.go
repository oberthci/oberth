package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsResourceBounds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		budget  statsBudget
		payload string
		want    string
	}{
		{"rows", statsBudget{rows: statsMaxRows}, "{}", "request rows"},
		{"bytes", statsBudget{bytes: statsMaxBytes - 1}, "{}", "request payload"},
		{"row", statsBudget{}, strings.Repeat("x", statsRowBytes+1), "row payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.budget.take(tc.payload); !errors.Is(err, errStatsBudget) || !strings.Contains(err.Error(), tc.want) {
				t.Fatal("resource bound not enforced", err)
			}
			if tc.budget.rows > statsMaxRows || tc.budget.bytes > statsMaxBytes {
				t.Fatal("budget exceeded", tc.budget)
			}
		})
	}
	b := statsBudget{rows: statsMaxRows - 1, bytes: statsMaxBytes - 2}
	requireOK(t, b.take("{}"))
	if b.rows != statsMaxRows || b.bytes != statsMaxBytes {
		t.Fatal("exact budget boundary rejected", b)
	}
}

func TestAssistStatsSQLPayloadBound(t *testing.T) {
	s, r := statsFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.extra',?) WHERE id=?`, strings.Repeat("界", statsRowBytes), r.ID)
	requireOK(t, err)
	var raw string
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT "+statsPayload("summary")+" FROM runs WHERE id=?", r.ID).Scan(&raw))
	if len(raw) != statsRowBytes+1 {
		t.Fatal("driver payload not bounded in bytes", len(raw))
	}
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	requireOK(t, err)
	if !got.Partial || !strings.Contains(got.PartialReason, "row payload") || got.CoveredThrough != nil || got.Totals.HoldsOffered != 0 {
		t.Fatal("truncated JSON decoded or claimed covered", got)
	}
}

func TestAssistStatsResourceStopKeepsCompletePrefix(t *testing.T) {
	for _, kind := range []string{"rows", "payload"} {
		t.Run(kind, func(t *testing.T) {
			s, r := statsFixture(t)
			tx, err := s.readers.BeginTx(t.Context(), nil)
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			read := statsRead{tx: tx, out: model.AssistStats{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()}}
			// A previous page is complete; the next page cannot be loaded.
			requireOK(t, read.add(t.Context(), []stateport.AssistStatsRun{{Run: r}}))
			if kind == "rows" {
				read.budget.rows = statsMaxRows
			} else {
				read.budget.bytes = statsMaxBytes
			}
			got, err := read.collect(t.Context(), t.Context(), stateport.AssistStatsFilter{Since: read.out.Since, Until: read.out.Until})
			requireOK(t, err)
			if !got.Partial || got.CoveredThrough == nil || !got.CoveredThrough.Equal(*r.StartedAt) || got.CoveredSequence != r.Sequence || got.Totals.HoldsOffered != 0 || len(got.Repositories) != 1 {
				t.Fatal("resource stop changed completed prefix", got)
			}
		})
	}
}

func TestAssistStatsReadDeadline(t *testing.T) {
	s, r := statsFixture(t)
	s.readers.SetMaxOpenConns(1)
	held, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	defer func() { _ = held.Close() }()
	synctest.Test(t, func(t *testing.T) {
		// The held connection makes acquisition wait exactly for the fake deadline.
		start := time.Now() //nolint:forbidigo // synctest measures fake time, never a wall-clock window.
		got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
		requireOK(t, err)
		elapsed := time.Since(start) //nolint:forbidigo // synctest advances the fake clock during connection acquisition.
		if elapsed != 5*time.Second {
			t.Fatal("read deadline changed", elapsed)
		}
		if !got.Partial || got.PartialReason != "time budget reached" || got.CoveredThrough != nil || len(got.Repositories) != 0 {
			t.Fatal("deadline claimed full coverage", got)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.AssistStats(ctx, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)}); err == nil {
		t.Fatal("caller cancellation swallowed")
	}
}

func TestAssistStatsRunCompletionWithoutHelperOutcome(t *testing.T) {
	s, r := assistFixture(t)
	now := testOptions().Clock()
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.started_at',?,'$.created_at',?) WHERE id=?`, now.Add(-2*time.Hour).Format(timestampFormat), now.Add(-2*time.Hour).Format(timestampFormat), r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES(?,1,'build','operator',?,'build','pod-build',1,?,'open')`, r.ID, r.Origin.NativeUID(), now.Add(-time.Hour).Format(timestampFormat))
	requireOK(t, err)
	n := stateport.Node{NodeID: "build", Path: "build", PodUID: "pod-build", Status: stepmodel.StepPassed, StartedAt: new(now.Add(-90 * time.Minute))}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO nodes VALUES(?,?,?,?,?,?)`, r.ID, n.NodeID, n.Path, false, encode(n), 1)
	requireOK(t, err)
	statsAudit(t, s, r, stateport.AssistStatsAudit{HoldAudit: stateport.HoldAudit{NodeID: n.NodeID, PodUID: n.PodUID, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}, At: now.Add(-50 * time.Minute)})
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if after.Assistance.Cycles[0].Outcome != "unknown" {
		t.Fatal("fixture did not exercise closure without receipt", after.Assistance)
	}
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	got, err := reopened.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	requireOK(t, err)
	if got.Totals.TimeSavedSeconds == nil || *got.Totals.TimeSavedSeconds != 1800 || got.Totals.TimeSavedResumes != 1 || got.Totals.TimeSavedUnknown != 0 || !reflect.DeepEqual(got.Totals.TimeSavedMethods, []model.AssistReasonCount{{Reason: "run verdict", Count: 1}}) {
		t.Fatal("completion fallback lost provenance", got)
	}
}

func TestAssistStatsExactPerRunLimitIsComplete(t *testing.T) {
	s, r := assistFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1000)
 INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT ?,i,'build','operator',?,'build','pod-build',i,?,?,'expired' FROM n`, r.ID, r.Origin.NativeUID(), r.CreatedAt.Format(timestampFormat), r.CreatedAt.Format(timestampFormat))
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	requireOK(t, err)
	if got.Partial || got.Totals.HoldsOffered != 1000 {
		t.Fatal("exact evidence limit falsely reported partial", got)
	}
}

func TestAssistStatsKeysetUsesWindowIndex(t *testing.T) {
	s, r := assistFixture(t)
	for _, cursor := range []statsCursor{{}, {at: 2461361, sequence: 99}} {
		for i, q := range statsRunQueries(stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)}, cursor) {
			rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+q.query+" LIMIT ?", append(q.args, statsPageSize)...)
			requireOK(t, err)
			var plan string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
				plan += detail
			}
			requireOK(t, rows.Err())
			requireOK(t, rows.Close())
			if cursor.sequence != 0 && i == 0 && !strings.Contains(plan, "<expr>=? AND sequence<?") {
				t.Fatal("cursor filtered instead of seeking", plan)
			}
			if !strings.Contains(plan, "SEARCH runs USING INDEX assist_stats_window") || strings.Contains(plan, "TEMP B-TREE") {
				t.Fatal("paging lost indexed seek", plan)
			}
		}
	}
}
