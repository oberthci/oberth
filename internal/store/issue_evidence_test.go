package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func seedIssuePromotion(t *testing.T, s *Store, p model.Promotion) {
	t.Helper()
	r, err := s.Repository(t.Context(), p.Repo, nil)
	requireOK(t, err)
	err = s.change(t.Context(), mutation{"operator", "promotion.prepare", "promotion", p.ID, nil}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES(?,?,1,?,'{}',?)`, p.ID, r.ID, p.Status, encode(p))
		return err
	})
	requireOK(t, err)
}

func seedIssuePublication(t *testing.T, s *Store, p model.Publication) {
	t.Helper()
	r, err := s.Repository(t.Context(), p.Repo, nil)
	requireOK(t, err)
	var run any
	if p.RunID != "" {
		run = p.RunID
	}
	err = s.change(t.Context(), mutation{"operator", "publication.settle", "publication", p.ID, nil}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,run_id,status,value) VALUES(?,?,?,?,?)`, p.ID, r.ID, run, p.Status, encode(p))
		return err
	})
	requireOK(t, err)
}

func TestIssueDeliveryDerivation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		promotion   model.PromotionStatus
		publication model.PublicationStatus
		release     bool
		want        string
	}{
		{"pending", model.PromotionPending, model.PublicationPending, false, "none"},
		{"passed but not delivered", model.PromotionPassed, model.PublicationPending, false, "none"},
		{"abandoned", model.PromotionPassed, model.PublicationAbandoned, false, "none"},
		{"failed", model.PromotionFailed, model.PublicationDelivered, false, "none"},
		{"landed", model.PromotionPassed, model.PublicationDelivered, false, "landed"},
		{"released", model.PromotionPassed, model.PublicationDelivered, true, "released"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			r := atomicRepository(t, s)
			p := model.Promotion{ID: "p", Repo: r.Canonical, SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "result", Status: tc.promotion}
			seedIssuePromotion(t, s, p)
			pub := model.Publication{ID: "p-pub", Repo: r.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: tc.publication}
			seedIssuePublication(t, s, pub)
			if tc.release {
				seedIssuePublication(t, s, model.Publication{ID: "release", Repo: r.Canonical, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}})
			}
			branches := []stateport.IssueBranch{{Repo: r.Canonical, Ref: p.SourceRef}, {Repo: r.Canonical, Ref: "refs/heads/unrelated"}, {Repo: "else/team/repo", Ref: p.SourceRef}}
			before := independentHead(t, s.readers)
			got, err := readDeliveryEvidence(t, s, branches)
			requireOK(t, err)
			if got[branches[0]] != tc.want || got[branches[1]] != "none" || got[branches[2]] != "none" {
				t.Fatal(got)
			}
			if independentHead(t, s.readers) != before {
				t.Fatal("delivery read wrote audit")
			}
		})
	}
}

func TestIssueDeliveryRequiresRecordedContainment(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	p := model.Promotion{ID: "p", Repo: r.Canonical, SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "first", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	// An unrelated release and an ordinary ref update from first to second are
	// not ancestry evidence: the update could be a force push.
	seedIssuePublication(t, s, model.Publication{ID: "release", Repo: p.Repo, Status: model.PublicationDelivered, PreviousSHA: new("first"), Release: &model.ReleaseReceipt{Tag: "v2", CommitSHA: "second"}})
	b := stateport.IssueBranch{Repo: p.Repo, Ref: p.SourceRef}
	got, err := readDeliveryEvidence(t, s, []stateport.IssueBranch{b})
	requireOK(t, err)
	if got[b] != "landed" {
		t.Fatal(got)
	}
	p.ID, p.SourceRef, p.BaseSHA, p.ResultSHA = "next", "refs/heads/another", "first", "second"
	seedIssuePromotion(t, s, p)
	got, err = readDeliveryEvidence(t, s, []stateport.IssueBranch{b})
	requireOK(t, err)
	if got[b] != "released" {
		t.Fatal(got)
	}
}

func TestIssueActivityWindowOrderingAndCap(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "old-run")
	now := s.options.Clock()
	r.CreatedAt = now.Add(-25 * time.Hour)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=? WHERE id=?`, encode(r.RunSummary), r.ID)
	requireOK(t, err)
	q := stateport.IssueActivityQuery{IssueBranch: stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref}, Since: now.Add(-6 * time.Hour), Until: now}
	for i, age := range []time.Duration{7 * time.Hour, 6 * time.Hour, 3 * time.Hour, time.Hour, -time.Second} {
		e := model.AgentEvent{Kind: "run.held", At: now.Add(-age), Repo: r.Repo, RunID: r.ID, Summary: "private detail"}
		requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{{Event: e, Dedupe: fmt.Sprint("hold", i)}}))
	}
	head, writes := independentHead(t, s.readers), s.metrics.transaction.count
	rows, err := s.IssueActivity(t.Context(), q)
	requireOK(t, err)
	if len(rows) != 3 || rows[0].Time != now.Add(-time.Hour) || rows[2].Time != q.Since {
		t.Fatal(rows)
	}
	if independentHead(t, s.readers) != head || s.metrics.transaction.count != writes {
		t.Fatal("activity read wrote state")
	}
	checkIssueActivityCap(t, s, q)
}

func checkIssueActivityCap(t *testing.T, s *Store, q stateport.IssueActivityQuery) {
	t.Helper()
	now := q.Until
	for i := range 60 {
		e := model.AgentEvent{Kind: "run.held", At: now.Add(-time.Duration(i) * time.Second), Repo: q.Repo, RunID: "old-run"}
		requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{{Event: e, Dedupe: fmt.Sprint("recent", i)}}))
	}
	rows, err := s.IssueActivity(t.Context(), q)
	requireOK(t, err)
	if len(rows) != 50 || rows[49].Time != now.Add(-49*time.Second) {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Kind != "hold" || row.Actor != "" || strings.ContainsAny(row.Summary, "\n\r") || utf8.RuneCountInString(row.Status) > 40 {
			t.Fatal(row)
		}
	}
	q.Ref = "refs/heads/unrelated"
	rows, err = s.IssueActivity(t.Context(), q)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("unrelated branch activity", rows)
	}
}

func TestIssueActivityRunsResumesAndPromotions(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "source-run")
	now := s.options.Clock()
	a := stateport.Action{Actor: "operator"}
	p := model.Promotion{ID: "attempt", Repo: r.Repo, SourceRunID: r.ID, SourceRef: r.Ref, ResultSHA: "result", Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
	requireOK(t, s.PreparePromotion(t.Context(), a, p))
	e := stateport.EventWrite{Event: model.AgentEvent{At: now, Kind: "promotion.finished", Repo: r.Repo, PromotionID: p.ID, RunID: r.ID}, Dedupe: "finished"}
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: a.Actor, Events: []stateport.EventWrite{e}}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionFailed}))
	resume := stateport.HoldAudit{Cycle: &stateport.AssistCycleChange{Operation: "resume"}}
	requireOK(t, s.change(t.Context(), mutation{"fixer", "run.assist", "run", r.ID, resume}, func(*sql.Tx) error { return nil }))
	seedIssuePublication(t, s, model.Publication{ID: "branch-push", Repo: r.Repo, RunID: r.ID, Ref: r.Ref, CreatedAt: now, Actor: "pusher", Status: model.PublicationDelivered})
	rows, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{IssueBranch: stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref}, Since: now.Add(-6 * time.Hour), Until: now})
	requireOK(t, err)
	kinds := map[string]int{}
	for _, row := range rows {
		kinds[row.Kind]++
		if row.Kind == "resume" && row.Actor != "fixer" {
			t.Fatal(row)
		}
	}
	if len(rows) != 5 || kinds["run"] != 1 || kinds["resume"] != 1 || kinds["promote"] != 2 || kinds["push"] != 1 {
		t.Fatal(rows)
	}
}

// Unfloored graph tests inspect repository facts; issue tests use the public
// scoped read so creation/reopen floors exercise the same path as issue_get.
func readDeliveryEvidence(t *testing.T, s *Store, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	t.Helper()
	out := map[stateport.IssueBranch]string{}
	for _, b := range branches {
		if b.IssueID != 0 {
			delivery, err := s.IssueDelivery(t.Context(), stateport.IssueScope{Global: true}, []int64{b.IssueID})
			if err != nil {
				return nil, err
			}
			out[b] = delivery[b.IssueID]
			continue
		}
		tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, err
		}
		evidence, err := s.snapshotEvidence(t.Context(), tx, []string{b.Repo})
		_ = tx.Rollback()
		if err != nil {
			return nil, err
		}
		out[b] = evidence[b.Repo][b.Ref].after(0, true)
	}
	return out, nil
}
