package store

import (
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueEvidenceCacheScopesWritesAndSnapshots(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	r := deliveryRun(t, s, issueDeliveryRun{"source", "fresh", stepmodel.RunPassed})
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "work", Upstream: "origin", Repo: r.Repo, Branch: r.Ref})
	requireOK(t, err)
	// Source code first seen before the issue must remain below its floor.
	deliverIssueRun(t, s, r)
	b := stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref, IssueID: issue.ID}
	assertIssueDelivery(t, s, b, "none")
	original := s.issueEvidence.value.repos[r.Repo]
	same := func() {
		t.Helper()
		if reflect.ValueOf(original).Pointer() != reflect.ValueOf(s.issueEvidence.value.repos[r.Repo]).Pointer() {
			t.Fatal("unrelated write or scope rebuilt repository evidence")
		}
	}
	for _, scope := range []stateport.IssueScope{{Upstreams: []string{"origin"}}, {Upstreams: []string{r.Repo}}, {Global: true}} {
		page, e := s.ScopedIssues(t.Context(), scope, model.IssueFilter{State: "open", Limit: 20})
		requireOK(t, e)
		if len(page.Issues) != 1 || page.Issues[0].Delivery != "none" {
			t.Fatal(page)
		}
		same()
	}
	// An independent writer's audit advances the head but not delivery evidence.
	other, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer other.Close()
	_, err = other.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, Title: new("edited")})
	requireOK(t, err)
	assertIssueDelivery(t, s, b, "none")
	same()
	old, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = old.Rollback() }()
	_, err = s.snapshotEvidence(t.Context(), old, []string{r.Repo})
	requireOK(t, err)
	now = now.Add(time.Hour)
	fresh := deliveryRun(t, other, issueDeliveryRun{"new-source", "new-code", stepmodel.RunPassed})
	deliverIssueRun(t, other, fresh)
	assertIssueDelivery(t, s, b, "released")
	current := s.issueEvidence.value.repos[r.Repo]
	if reflect.ValueOf(original).Pointer() == reflect.ValueOf(current).Pointer() {
		t.Fatal("evidence write did not rebuild")
	}
	evidence, err := s.snapshotEvidence(t.Context(), old, []string{r.Repo})
	requireOK(t, err)
	if evidence[r.Repo][r.Ref].released >= current[r.Ref].released {
		t.Fatal("old snapshot saw new delivery")
	}
	if reflect.ValueOf(s.issueEvidence.value.repos[r.Repo]).Pointer() != reflect.ValueOf(current).Pointer() {
		t.Fatal("old snapshot replaced new cache")
	}
	// Issue edits apply against the same evidence on each read.
	updated, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, Branch: new("elsewhere")})
	requireOK(t, err)
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, updated.ID)
	requireOK(t, err)
	if got.Delivery != "none" {
		t.Fatal(got)
	}
	if reflect.ValueOf(s.issueEvidence.value.repos[r.Repo]).Pointer() != reflect.ValueOf(current).Pointer() {
		t.Fatal("branch edit rebuilt evidence")
	}
}

func TestIssueDeliveryUnknownKeepsScopedBody(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "work", Body: "still readable", Upstream: "origin", Repo: r.Canonical, Branch: "topic"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `DROP TABLE promotions`)
	requireOK(t, err)
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, v.ID)
	requireOK(t, err)
	if got.Body != v.Body || got.Delivery != "unknown" {
		t.Fatal(got)
	}
}
