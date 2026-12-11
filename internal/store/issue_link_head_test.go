package store

import (
	"database/sql"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
)

func TestIssueExplicitLinkReceivedHeadWithoutRun(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"old-released", strings.Repeat("a", 40), stepmodel.RunPassed})
	deliverIssueRun(t, s, old)
	now = now.Add(time.Hour)
	_, template := accepted(t, s, "receive-template")
	q := template.Request.Clone()
	q.ReceiveID = "parked-new-head"
	q.Ref = old.Ref
	q.PreviousSHA = *old.CommitSHA
	q.ObjectSHA = strings.Repeat("b", 40)
	q.CommitSHA = new(q.ObjectSHA)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}})
	requireOK(t, err)
	a := stateport.Action{Actor: "operator"}
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "new received head", Upstream: "origin"})
	requireOK(t, err)
	got, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Repo: &old.Repo, Branch: &old.Ref})
	requireOK(t, err)
	if got.State != model.IssueOpen {
		t.Fatalf("recorded receive advanced branch to unshipped %s without a run; state=%s want=open released_in=%q", q.ObjectSHA, got.State, encode(got))
	}
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	again, err := fresh.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &old.Ref})
	requireOK(t, err)
	if again.State != model.IssueOpen {
		t.Fatal("fresh receive index lost latest head", again)
	}

}
func TestIssueExplicitLinkPublicationStates(t *testing.T) {
	for _, status := range []model.PublicationStatus{model.PublicationPending, model.PublicationFailed, model.PublicationAbandoned, model.PublicationDelivered} {
		t.Run(string(status), func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			run := deliveryRun(t, s, issueDeliveryRun{"receipt", "sha", stepmodel.RunPassed})
			deliverIssueRun(t, s, run)
			// Emulate a receipt invalidated before linking, then read the current database state.
			_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET status=?,value=json_set(value,'$.status',?) WHERE id=?`, status, status, "release-"+run.ID)
			requireOK(t, err)
			now = now.Add(time.Hour)
			a := stateport.Action{Actor: "operator"}
			v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "receipt state", Upstream: "origin"})
			requireOK(t, err)
			got, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Repo: &run.Repo, Branch: &run.Ref})
			requireOK(t, err)
			want := model.IssueOpen
			if status == model.PublicationDelivered {
				want = model.IssueClosed
			}
			if got.State != want {
				t.Fatalf("receipt=%s state=%s want=%s", status, got.State, want)
			}
		})
	}
}
func TestIssueExplicitLinkReleaseArrivalOrders(t *testing.T) {
	for _, first := range []bool{false, true} {
		name := "link_first"
		if first {
			name = "release_first"
		}
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			run := deliveryRun(t, s, issueDeliveryRun{"race", "sha", stepmodel.RunPassed})
			deliverIssueRun(t, s, run)
			_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET status='pending',value=json_set(value,'$.status','pending') WHERE id=?`, "release-"+run.ID)
			requireOK(t, err)
			now = now.Add(time.Hour)
			a := stateport.Action{Actor: "operator"}
			v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "arrival order", Upstream: "origin"})
			requireOK(t, err)
			settle := func() {
				requireOK(t, s.change(t.Context(), mutation{"system", "publication.settle", "publication", "release-" + run.ID, nil}, func(tx *sql.Tx) error {
					_, err := tx.ExecContext(t.Context(), `UPDATE publications SET status='delivered',value=json_set(value,'$.status','delivered') WHERE id=?`, "release-"+run.ID)
					return err
				}))
			}
			if first {
				settle()
			}
			_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Repo: &run.Repo, Branch: &run.Ref})
			requireOK(t, err)
			if !first {
				settle()
			}
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			want := model.IssueOpen
			if first {
				want = model.IssueClosed
			}
			if got.State != want {
				t.Fatalf("state=%s want=%s", got.State, want)
			}
			// Explicit acceptance after either ordering must close once; a later release must not close again.
			_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &run.Ref})
			requireOK(t, err)
			seedIssuePublication(t, s, model.Publication{ID: "next-release", Repo: run.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v-next", CommitSHA: "result-" + run.ID}})
			requireOK(t, s.reconcileReleasedIssues(t.Context()))
			var count int
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE json_extract(value,'$.issue_id')=? AND json_extract(value,'$.summary')='Released; issue closed'`, v.ID).Scan(&count))
			if count != 1 {
				t.Fatalf("closure rows=%d want=1", count)
			}
		})
	}
}

func TestIssueExplicitLinkConcurrentSettlement(t *testing.T) {
	for _, status := range []model.PublicationStatus{model.PublicationDelivered, model.PublicationFailed} {
		t.Run(string(status), func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			run := deliveryRun(t, s, issueDeliveryRun{"concurrent", "sha", stepmodel.RunPassed})
			deliverIssueRun(t, s, run)
			_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET status='pending',value=json_set(value,'$.status','pending') WHERE id=?`, "release-"+run.ID)
			requireOK(t, err)
			now = now.Add(time.Hour)
			a := stateport.Action{Actor: "operator"}
			v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "concurrent settle", Upstream: "origin"})
			requireOK(t, err)
			start := make(chan struct{})
			results := make(chan error, 2)
			go func() {
				<-start
				_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Repo: &run.Repo, Branch: &run.Ref})
				results <- err
			}()
			go func() {
				<-start
				results <- s.change(t.Context(), mutation{"system", "publication.settle", "publication", "release-" + run.ID, nil}, func(tx *sql.Tx) error {
					_, err := tx.ExecContext(t.Context(), `UPDATE publications SET status=?,value=json_set(value,'$.status',?) WHERE id=?`, status, status, "release-"+run.ID)
					return err
				})
			}()
			close(start)
			requireOK(t, <-results)
			requireOK(t, <-results)
			// Either serial order is legal. Failed delivery must never close. Explicit
			// acceptance after successful settlement yields one closure in both orders.
			got, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &run.Ref})
			requireOK(t, err)
			want := model.IssueOpen
			countWant := 0
			if status == model.PublicationDelivered {
				want = model.IssueClosed
				countWant = 1
			}
			if got.State != want {
				t.Fatalf("settled=%s state=%s want=%s", status, got.State, want)
			}
			var count int
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE json_extract(value,'$.issue_id')=? AND json_extract(value,'$.summary')='Released; issue closed'`, v.ID).Scan(&count))
			if count != countWant {
				t.Fatalf("closure rows=%d want=%d", count, countWant)
			}
		})
	}
}
