package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueImportReleaseScansOncePerRepo(t *testing.T) {
	for _, tc := range []struct {
		released, dry bool
		scans         int
	}{
		{false, false, 0}, {false, true, 0}, {true, false, 1}, {true, true, 0},
	} {
		t.Run(fmt.Sprintf("release=%t/dry=%t", tc.released, tc.dry), func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s)
			if tc.released {
				seedIssuePublication(t, s, model.Publication{ID: "release", Repo: repo.Canonical, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: "result"}})
			}
			q := importReleaseBatch(6)
			q.DryRun = tc.dry
			checkImportReleaseScans(t, s, q, tc.scans)
		})
	}
}

func checkImportReleaseScans(t *testing.T, s *Store, q stateport.IssueImport, want int) {
	t.Helper()
	// Interleave a second repository to catch adjacent-only deduplication.
	for i := range q.Records {
		if i%2 == 1 {
			q.Records[i].Repo = "origin/team/unreleased"
		}
	}
	probe := probeProgressWriter(t, s)
	_, err := s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	scans := 0
	for _, query := range probe.take() {
		if strings.Contains(query, "SELECT id FROM issues WHERE repo=? AND state='open'") {
			scans++
		}
	}
	if scans != want {
		t.Fatalf("release scans=%d want=%d", scans, want)
	}
}

func importReleaseBatch(size int) stateport.IssueImport {
	q := importedBatch()
	record := q.Records[0]
	record.Upstream, record.Repo, record.Branch = "origin", "origin/team/repo", "refs/heads/topic"
	q.Records = make([]model.IssueImportRecord, size)
	for i := range q.Records {
		q.Records[i] = record
		q.Records[i].ID = int64(50 + i)
	}
	return q
}

func TestIssueImportReleaseClosureAfterAllInserts(t *testing.T) {
	t.Run("unchanged result", func(t *testing.T) { checkImportReleaseClosure(t, false) })
	t.Run("after final insert", func(t *testing.T) { checkImportReleaseClosure(t, true) })
}

func checkImportReleaseClosure(t *testing.T, afterLoop bool) {
	s := testStore(t)
	atomicRepository(t, s)
	run := deliveryRun(t, s, issueDeliveryRun{"import-release", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	q := importReleaseBatch(7)
	q.Records[2].Branch = "refs/heads/other"
	q.Records[3].CreatedAt, q.Records[3].UpdatedAt = run.CreatedAt, run.CreatedAt
	q.Records[4].Branch = ""
	q.Records[5].Repo = "origin/team/unreleased"
	q.Records[6].State, q.Records[6].ClosedAt = model.IssueClosed, new(q.Records[6].UpdatedAt)
	// The closure must see the complete batch, in the same transaction.
	if afterLoop {
		_, err := s.writer.Exec(`CREATE TRIGGER require_complete_import BEFORE UPDATE ON issues WHEN NEW.state='closed' AND (SELECT count(*) FROM issues WHERE id BETWEEN 50 AND 56)!=7 BEGIN SELECT RAISE(ABORT,'closure before final insert'); END`)
		requireOK(t, err)
	}
	// A failed closure event must roll back every insert and the import audit.
	_, err := s.writer.Exec(`CREATE TRIGGER refuse_import_closure BEFORE INSERT ON events WHEN json_extract(NEW.value,'$.summary')='Released; issue closed' BEGIN SELECT RAISE(ABORT,'closure event refused'); END`)
	requireOK(t, err)
	before := independentHead(t, s.readers)
	if _, err = s.ImportIssues(t.Context(), importAdmin(), q); err == nil {
		t.Fatal("closure failure accepted")
	}
	var count int
	requireOK(t, s.readers.QueryRow(`SELECT count(*) FROM issues`).Scan(&count))
	if count != 0 || independentHead(t, s.readers) != before {
		t.Fatal("closure failure leaked import")
	}
	_, err = s.writer.Exec(`DROP TRIGGER refuse_import_closure`)
	requireOK(t, err)
	q.DryRun = true
	_, err = s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	q.DryRun = false
	_, err = s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	checkImportReleaseResult(t, s, q)
	before = independentHead(t, s.readers)
	replay, err := s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	if !replay.AlreadyImported || independentHead(t, s.readers) != before {
		t.Fatal("replay changed closure or audit")
	}
	checkImportReleaseResult(t, s, q)
}

func checkImportReleaseResult(t *testing.T, s *Store, q stateport.IssueImport) {
	t.Helper()
	for i, record := range q.Records {
		got, err := s.Issue(t.Context(), record.ID)
		requireOK(t, err)
		want := record.Issue(*got.Imported)
		if i < 2 {
			now := s.options.Clock().UTC()
			want.State, want.ClosedAt, want.UpdatedAt, want.Revision = model.IssueClosed, &now, now, 2
		}
		if encode(got.Content()) != encode(want.Content()) {
			t.Fatalf("record %d changed: got=%+v want=%+v", record.ID, got.Content(), want.Content())
		}
		var count int
		requireOK(t, s.readers.QueryRow(`SELECT count(*) FROM events e,json_each(e.value,'$.data') d WHERE json_extract(e.value,'$.issue_id')=? AND json_extract(d.value,'$.summary')='Released; issue closed' AND json_extract(d.value,'$.actor')='system'`, record.ID).Scan(&count))
		expected := 0
		if i < 2 {
			expected = 1
		}
		if count != expected {
			t.Fatalf("issue %d closure events=%d want=%d", record.ID, count, expected)
		}
	}
}

// Benchmark timings are evidence, not CI deadlines. Query counts guard the cost.
func BenchmarkIssueImportBranchLinked(b *testing.B) {
	for _, size := range []int{1000, 2000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				s, err := Create(b.Context(), b.TempDir()+"/state.sqlite", testOptions())
				if err != nil {
					b.Fatal(err)
				}
				q := importReleaseBatch(size)
				b.StartTimer()
				_, err = s.ImportIssues(b.Context(), importAdmin(), q)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				if err = s.Close(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}
