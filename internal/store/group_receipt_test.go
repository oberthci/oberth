package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func primeGroupFacts(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	_, err = s.snapshotFacts(t.Context(), tx)
	if err != nil {
		t.Fatal("could not prime facts")
	}
	requireOK(t, tx.Rollback())
}

func TestGroupCommitFinalFactsUseControlContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checkGroupFinalFactsUseControlContext(t)
	})
}

func TestGroupCommitNestedImportFailureAndPeerTemp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		atomicRepository(t, s)
		primeGroupFacts(t, s)
		q := importReleaseBatch(2)
		source, err := q.Source()
		requireOK(t, err)
		stage, err := s.stageImportedIssues(t.Context(), q, source)
		requireOK(t, err)
		peer, err := s.stageImportedIssues(t.Context(), q, source)
		requireOK(t, err)
		execute(t, s.writer, `CREATE TRIGGER reject_nested_group BEFORE INSERT ON issues WHEN NEW.id=51 BEGIN SELECT RAISE(ABORT,'nested member refused'); END`)
		head := independentHead(t, s.readers)
		p.commits.Store(0)
		failed := func() error {
			return s.change(t.Context(), mutation{actor: "operator", action: "issue.import", resource: "issue"}, func(tx *sql.Tx) error { return s.publishImportedIssues(t.Context(), tx, stage, q) })
		}
		out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, failed, func() error { return groupMutation(s, "c") }), 3)
		requireOK(t, out[0])
		requireOK(t, out[2])
		if out[1] == nil {
			t.Fatal("nested import failure accepted")
		}
		if !strings.Contains(strings.Join(publicerr.Classify(importOutcome(out[1])).Context, " "), "No issues imported.") {
			t.Fatal("known member rollback lost import diagnostic", out[1])
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues`).Scan(&n))
		if n != 0 || len(s.issueFacts.facts) != 0 || independentHead(t, s.readers).ID != head.ID+2 || p.commits.Load() != 1 {
			t.Fatal("nested diagnostic writes/audit/facts escaped rollback", n, p.commits.Load())
		}
		requireOK(t, s.dropImportStage(t.Context(), stage))
		requireOK(t, s.writer.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_temp_master WHERE name=?`, strings.TrimPrefix(peer, "temp.")).Scan(&n))
		if n != 1 {
			t.Fatal("cleanup removed a different import's TEMP table")
		}
		requireOK(t, s.dropImportStage(t.Context(), peer))
	})
}

type groupImportResult struct {
	value stateport.IssueImportResult
	err   error
}

func TestGroupCommitImportReplayWaitsForPredecessor(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "durable", true: "lost-reply"}[lost], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupImportReplayWaitsForPredecessor(t, lost)
			})
		})
	}
}

func TestGroupCommitReceiveReplayWaitsForPredecessor(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "durable", true: "commit-error"}[fail], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupReceiveReplayWaitsForPredecessor(t, fail)
			})
		})
	}
}

func checkGroupFinalFactsUseControlContext(t *testing.T) {
	s, p := groupFixture(t)
	issue := manualIssue(t, s)
	primeGroupFacts(t, s)
	old := s.issueFacts.facts[0].revision
	head := s.issueFacts.audit
	generation := s.eventGeneration.Load()
	p.commits.Store(0)
	first, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	last, cancelLast := context.WithCancel(t.Context())
	defer cancelLast()
	var releases int
	p.sealed = func() {
		releases++
		if releases == 1 {
			cancelFirst()
		} else {
			cancelLast()
		}
	}
	held, release := make(chan struct{}), make(chan struct{})
	p.before = func() error { close(held); <-release; return nil }
	update := func(ctx context.Context, title string, revision int64) func() error {
		return func() error {
			_, err := s.UpdateIssue(ctx, importAdmin(), model.IssuePatch{ID: issue.ID, ExpectedRevision: &revision, Title: &title})
			return err
		}
	}
	results := startGroup(t, p, update(first, "first title", issue.Revision), update(last, "final title", issue.Revision+1))
	<-held
	synctest.Wait()
	// The driver is held inside commitWrite's facts mutex. No writer can
	// modify this cache until release is closed, establishing the read's order.
	if s.issueFacts.facts[0].revision != old || s.issueFacts.audit != head || s.eventGeneration.Load() != generation {
		t.Fatal("cache or wake escaped before durable COMMIT")
	}
	if s.writeState.group.control.Err() != nil {
		t.Fatal("member cancellation owns shared transaction")
	}
	select {
	case <-results:
		t.Fatal("issue result escaped before COMMIT")
	default:
	}
	close(release)
	for _, err := range finishGroup(t, results, 2) {
		requireOK(t, err)
	}
	if s.issueFacts.audit != head+2 {
		t.Fatal("final audit head lost", s.issueFacts.audit)
	}
	checkGroupFinalRevision(t, s, issue)
}

func checkGroupImportReplayWaitsForPredecessor(t *testing.T, lost bool) {
	s, p := groupFixture(t)
	atomicRepository(t, s)
	p.commits.Store(0)
	entered, release, failure := holdGroupImportCommit(s, p, lost)
	result := make(chan groupImportResult, 2)
	q := importReleaseBatch(1)
	for range 2 {
		go func() { v, e := s.ImportIssues(t.Context(), importAdmin(), q); result <- groupImportResult{v, e} }()
	}
	<-entered
	synctest.Wait()
	g := s.writeState.group
	if len(g.members) != 2 || g.members[0].keep == g.members[1].keep {
		t.Error("replay did not depend on a tentative import in the same scope")
	}
	select {
	case <-result:
		t.Fatal("AlreadyImported/receipt escaped a tentative predecessor")
	default:
	}
	close(release)
	a, b := <-result, <-result
	checkGroupImportResults(t, [2]groupImportResult{a, b}, lost, failure)
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues`).Scan(&n))
	if n != 1 {
		t.Fatal("committed import missing", n)
	}
	if importStageCount(t, s) != 0 {
		t.Fatal("deferred cleanup retained stages")
	}
}

func checkGroupReceiveReplayWaitsForPredecessor(t *testing.T, fail bool) {
	s, p := groupFixture(t)
	input := batchFixture(t, s)
	head := independentHead(t, s.readers)
	p.commits.Store(0)
	entered, release := make(chan struct{}), make(chan struct{})
	failure := errors.New("receive commit failed")
	p.before = func() error {
		close(entered)
		<-release
		if fail {
			return failure
		}
		return nil
	}
	values := make([]stateport.AcceptanceResult, 2)
	accept := func(i int) func() error {
		return func() error { v, e := s.AcceptBatch(t.Context(), input); values[i] = v; return e }
	}
	results := startGroup(t, p, accept(0), accept(1))
	<-entered
	synctest.Wait()
	if len(s.writeState.group.members) != 2 || s.writeState.group.members[1].keep {
		t.Error("duplicate receive did not read a tentative receipt")
	}
	select {
	case <-results:
		t.Fatal("accepted work escaped before receipt COMMIT")
	default:
	}
	close(release)
	out := finishGroup(t, results, 2)
	expected := failure
	if !fail {
		expected = nil
	}
	checkGroupReceiveResults(t, values, out, expected)
	if p.commits.Load() != 1 {
		t.Fatal("replay gained a physical commit", p.commits.Load())
	}
	if !fail {
		if independentHead(t, s.readers).ID != head.ID+3 {
			t.Fatal("receive/audit order changed", values)
		}
	}
}

func checkGroupFinalRevision(t *testing.T, s *Store, issue model.Issue) {
	if len(s.issueFacts.facts) != 1 || s.issueFacts.facts[0].revision != issue.Revision+2 {
		t.Fatal("canceled closer lost final facts or installed intermediate revision", s.issueFacts.facts)
	}
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.Title != "final title" || got.Revision != issue.Revision+2 {
		t.Fatal("same-issue order lost", got)
	}
}

func holdGroupImportCommit(s *Store, p *groupProbe, lost bool) (<-chan struct{}, chan<- struct{}, error) {
	var publishing, held atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	// Each natural staging/publication boundary lets the peer reach the
	// existing slot. This is test-only scheduling, never a production delay.
	p.member = func() {
		if len(s.writeState.group.members) == 1 {
			synctest.Wait()
		}
	}
	p.statement = func(query string) {
		if strings.HasPrefix(query, "INSERT INTO issues(id,revision") {
			publishing.Store(true)
		}
	}
	p.before = func() error {
		if publishing.Load() && held.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return nil
	}
	failure := errors.New("publication commit reply lost")
	var failed atomic.Bool
	if lost {
		p.after = func() error {
			if publishing.Load() && failed.CompareAndSwap(false, true) {
				return failure
			}
			return nil
		}
	}
	return entered, release, failure
}

func checkGroupImportResults(t *testing.T, values [2]groupImportResult, lost bool, failure error) {
	a, b := values[0], values[1]
	if lost {
		for _, r := range []groupImportResult{a, b} {
			if !errors.Is(r.err, failure) {
				t.Fatal("dependent import acknowledged uncertain receipt", r)
			}
			diagnostic := strings.Join(publicerr.Classify(r.err).Context, " ")
			if !strings.Contains(diagnostic, "run the same file again") || strings.Contains(diagnostic, "No issues imported.") {
				t.Fatal("uncertain import claimed definite rollback", diagnostic)
			}
		}
	} else {
		requireOK(t, a.err)
		requireOK(t, b.err)
		if a.value.AlreadyImported == b.value.AlreadyImported {
			t.Fatal("expected exactly one durable replay", a, b)
		}
	}
}

func checkGroupReceiveResults(t *testing.T, values []stateport.AcceptanceResult, out []error, failure error) {
	for i, e := range out {
		if failure != nil {
			if !errors.Is(e, failure) || values[i].Fresh || len(values[i].Runs) != 0 {
				t.Fatal("uncertain acceptance escaped result guard", e, values[i])
			}
		} else {
			requireOK(t, e)
		}
	}
	if failure == nil {
		if !values[0].Fresh || values[1].Fresh || len(values[0].Runs) != 2 || len(values[1].Runs) != 2 {
			t.Fatal("receive result order changed", values)
		}
	}
}
