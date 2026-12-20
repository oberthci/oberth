package store

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAbandonCategoryDurableAuditAndStats(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "abandon", nil, 0
	q.Category = "outside-container"
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "agent", Reason: "change runner image"}, q))
	audits, _, err := s.Audit(t.Context(), 0, 200)
	requireOK(t, err)
	found := false
	for _, row := range audits {
		var a struct{ Category, Reason string }
		requireOK(t, json.Unmarshal([]byte(row.Details), &a))
		if row.Action == "run.assist" {
			found = true
			if a.Category != "outside-container" || a.Reason != "change runner image" {
				t.Fatal("category not durable", row.Details)
			}
		}
	}
	if !found {
		t.Fatal("audit missing")
	}
	// A repeated release intent for an untouched hold retains the first audited category.
	current, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	q.Revision, q.Category = current.Revision, "other"
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "agent"}, q))
	current, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	q.Revision, q.Cycle.Operation, q.Category = current.Revision, "abandon_ack", ""
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "agent"}, q))
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	requireOK(t, err)
	want := []model.AssistReasonCount{{Reason: "outside-container", Count: 1}}
	if got.Totals.ReleasedHolds != 1 || !reflect.DeepEqual(got.Totals.ReleaseReasons, want) || !reflect.DeepEqual(got.Repositories[0].ReleaseReasons, want) {
		t.Fatal("durable category missing from stats", got)
	}
}

func TestAbandonStatsLoadAuditIdentity(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "abandon", nil, 0
	for _, category := range []string{"logs", "infra"} {
		q.Category = category
		cycleWriteForTest(t, s, "agent", q)
	}
	q.Cycle.Operation, q.Category = "abandon_ack", ""
	r = cycleWriteForTest(t, s, "agent", q)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	// A partial child load returns a budget error and a shorter fact slice.
	read := statsRead{tx: tx}
	facts, err := read.children(t.Context(), []stateport.AssistStatsRun{{Run: r}})
	requireOK(t, err)
	if len(facts) != 1 {
		t.Fatal("fixture unexpectedly partial")
	}
	// Aggregation must use durable order even if a reader delivers rows in reverse.
	slices.Reverse(facts[0].Audits)
	var aggregate stateport.AssistStatsAccumulator
	if _, err := aggregate.Add(t.Context(), facts); err != nil {
		t.Fatal(err)
	}
	got, _ := aggregate.Result()
	want := []model.AssistReasonCount{{Reason: "logs", Count: 1}}
	if !reflect.DeepEqual(got.ReleaseReasons, want) {
		t.Fatal("first audit identity was not loaded", got)
	}
}
