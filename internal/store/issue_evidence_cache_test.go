package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"runtime"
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
	original := s.issueEvidence.value.dates[r.Repo]
	same := func() {
		t.Helper()
		if reflect.ValueOf(original).Pointer() != reflect.ValueOf(s.issueEvidence.value.dates[r.Repo]).Pointer() {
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
	current := s.issueEvidence.value.dates[r.Repo]
	if reflect.ValueOf(original).Pointer() == reflect.ValueOf(current).Pointer() {
		t.Fatal("evidence write did not rebuild")
	}
	evidence, err := s.snapshotEvidence(t.Context(), old, []string{r.Repo})
	requireOK(t, err)
	if evidence[r.Repo][r.Ref].released >= current[r.Ref].released {
		t.Fatal("old snapshot saw new delivery")
	}
	if reflect.ValueOf(s.issueEvidence.value.dates[r.Repo]).Pointer() != reflect.ValueOf(current).Pointer() {
		t.Fatal("old snapshot replaced new cache")
	}
	// Issue edits apply against the same evidence on each read.
	updated, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, Branch: new("elsewhere")})
	requireOK(t, err)
	got, err := s.IssueDelivery(t.Context(), stateport.IssueScope{Global: true}, []int64{updated.ID})
	requireOK(t, err)
	if got[updated.ID] != "none" {
		t.Fatal(got)
	}
	if reflect.ValueOf(s.issueEvidence.value.dates[r.Repo]).Pointer() != reflect.ValueOf(current).Pointer() {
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
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	got, err := s.ScopedIssue(t.Context(), scope, v.ID)
	requireOK(t, err)
	delivery, err := s.IssueDelivery(t.Context(), scope, []int64{v.ID})
	requireOK(t, err)
	if got.Body != v.Body || delivery[v.ID] != "unknown" {
		t.Fatal(got, delivery)
	}
}

func readBranchDelivery(t *testing.T, s *Store, repo, ref string) string {
	t.Helper()
	got, err := readDeliveryEvidence(t, s, []stateport.IssueBranch{{Repo: repo, Ref: ref}})
	requireOK(t, err)
	return got[stateport.IssueBranch{Repo: repo, Ref: ref}]
}

// A write names the one promotion or publication the next read applies; a
// receipt that precedes its promotion is applied when the promotion is stored.
func TestIssueEvidenceAppliesWritesOneByOne(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s).Canonical
	landed := func(i string) (model.Promotion, model.Publication) {
		p := model.Promotion{ID: "p" + i, Repo: repo, SourceRef: "refs/heads/topic" + i, TargetRef: "refs/heads/main", BaseSHA: "base" + i, ResultSHA: "result" + i, Status: model.PromotionPassed}
		return p, model.Publication{ID: "land" + i, Repo: repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
	}
	first, receipt := landed("1")
	seedIssuePromotion(t, s, first)
	seedIssuePublication(t, s, receipt)
	if got := readBranchDelivery(t, s, repo, first.SourceRef); got != "landed" {
		t.Fatal(got)
	}
	state := &s.issueEvidence.state
	kept := state.promotions[first.ID]
	second, early := landed("2")
	seedIssuePublication(t, s, early)
	if got := readBranchDelivery(t, s, repo, second.SourceRef); got != "none" || len(state.pending[second.ID]) != 1 {
		t.Fatal("receipt without its promotion", got, state.pending)
	}
	seedIssuePromotion(t, s, second)
	if got := readBranchDelivery(t, s, repo, second.SourceRef); got != "landed" || len(state.pending) != 0 {
		t.Fatal("promotion after its receipt", got, state.pending)
	}
	seedIssuePublication(t, s, model.Publication{ID: "release", Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: second.ResultSHA}})
	if got := readBranchDelivery(t, s, repo, second.SourceRef) + "/" + readBranchDelivery(t, s, repo, first.SourceRef); got != "released/landed" {
		t.Fatal(got)
	}
	if state.promotions[first.ID] != kept || len(state.promotions) != 2 || len(state.receipts) != 3 {
		t.Fatal("state was read again instead of advanced", len(state.promotions), len(state.receipts))
	}
}

// Past the audit gap the tables are read again, so the refresh does not
// depend on the rows between.
func TestIssueEvidenceRebuildsAcrossLargeAuditGap(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	p := model.Promotion{ID: "p1", Repo: repo.Canonical, SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	if got := readBranchDelivery(t, s, repo.Canonical, p.SourceRef); got != "none" {
		t.Fatal(got)
	}
	// The receipt has no audit row of its own: only a rebuild can see it.
	receipt := model.Publication{ID: "land", Repo: repo.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,status,value) VALUES(?,?,'delivered',?)`, receipt.ID, repo.ID, encode(receipt))
	requireOK(t, err)
	for _, statement := range []string{
		`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<=` + formatID(evidenceAuditGap) + `) INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash) SELECT 'operator','read','run',cast(i AS TEXT),'{}','','','' FROM n`,
		`UPDATE audit_head SET id=(SELECT max(id) FROM audit) WHERE singleton=1`,
	} {
		_, err = s.writer.ExecContext(t.Context(), statement)
		requireOK(t, err)
	}
	if got := readBranchDelivery(t, s, repo.Canonical, p.SourceRef); got != "landed" {
		t.Fatal(got)
	}
}

// A refresh that outlives its reader's budget still publishes, and readers
// that arrive meanwhile join it instead of starting their own.
func TestIssueEvidenceRefreshOutlivesItsReader(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	p := model.Promotion{ID: "p1", Repo: repo.Canonical, SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land", Repo: repo.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	// The refresh cannot start reading while its pool is taken.
	var held []*sql.Conn
	for range 2 {
		conn, err := s.auditReaders.Conn(t.Context())
		requireOK(t, err)
		held = append(held, conn)
	}
	budget, expire := context.WithCancel(t.Context())
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	read := make(chan error)
	go func() {
		_, err := s.snapshotEvidence(budget, tx, []string{repo.Canonical})
		read <- err
	}()
	running := func() *evidenceRun {
		s.issueEvidence.mu.Lock()
		defer s.issueEvidence.mu.Unlock()
		return s.issueEvidence.run
	}
	for running() == nil {
		runtime.Gosched()
	}
	run := running()
	expire()
	if err = <-read; !errors.Is(err, context.Canceled) {
		t.Fatal("reader outwaited its budget", err)
	}
	if s.refreshEvidence([]string{repo.Canonical}) != run || running() != run {
		t.Fatal("a second refresh started")
	}
	for _, conn := range held {
		requireOK(t, conn.Close())
	}
	<-run.done
	if got := readBranchDelivery(t, s, repo.Canonical, p.SourceRef); run.err != nil || got != "landed" {
		t.Fatal("abandoned refresh did not publish", run.err, got)
	}
}
