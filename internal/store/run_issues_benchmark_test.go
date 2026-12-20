package store

import (
	"path/filepath"
	"testing"
)

func BenchmarkStoreRunIssueMentions200(b *testing.B) {
	s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), testOptions())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	const insert = `
INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://example.invalid','source');
INSERT INTO repositories(id,upstream,name,canonical) VALUES(1,'origin','repo','origin/team/repo');
INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
VALUES('fixture',1,'refs/heads/landing','queued',0,'{}','{}',1,1,1);
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<200)
INSERT INTO issues(id,revision,upstream,repo,state,value)
SELECT i,1,'origin','origin/team/repo','open','{}' FROM n;
`
	if _, err := s.writer.ExecContext(b.Context(), insert); err != nil {
		b.Fatal(err)
	}
	ids := make([]int64, 200)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	b.Run("baseline", func(b *testing.B) { benchmarkAcceptIssueMentions(b, s, nil) })
	b.Run("mentions", func(b *testing.B) { benchmarkAcceptIssueMentions(b, s, ids) })
}

func benchmarkAcceptIssueMentions(b *testing.B, s *Store, ids []int64) {
	b.Helper()
	for b.Loop() {
		ctx := b.Context()
		tx, err := s.writer.BeginTx(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		matches, _, err := mentionedIssues(ctx, tx, "origin/team/repo", ids)
		if err == nil {
			err = saveRunIssues(ctx, tx, "fixture", runIssueMentions{ids: matches})
		}
		if err != nil || len(matches) != len(ids) {
			_ = tx.Rollback()
			b.Fatalf("matched %d issues: %v", len(matches), err)
		}
		if err = tx.Rollback(); err != nil {
			b.Fatal(err)
		}
	}
}
