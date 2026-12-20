package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCurrentRefReadsUseIndexedLivenessAtTwentyThousandReceives(t *testing.T) {
	s := testStore(t)
	seed, _ := accepted(t, s, "scale-seed")
	_, err := s.ReceivedHeads(t.Context(), stateport.ReceivedRef{Repo: seed.Repo, Ref: seed.Ref, ObjectSHA: seed.ObjectSHA})
	requireOK(t, err)
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<20000)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT printf('scale-%05d',i),?,printf('refs/heads/%s-%04d',CASE WHEN i%2000<1000 THEN 'b' ELSE 'w' END,i%1000),'failed',0,'{}',
 json_object('id',printf('scale-%05d',i),'repo',?,'ref',printf('refs/heads/%s-%04d',CASE WHEN i%2000<1000 THEN 'b' ELSE 'w' END,i%1000),'status','failed','created_at',?),0,1,0 FROM n`, seed.RepositoryID, seed.Repo, seed.CreatedAt.Format(timestampFormat))
	requireOK(t, err)
	// Current index writers seed this bulk fixture. Receipts
	// total 20,000 including 1,000 deletions and have realistic payload size; later reads must not parse them again.
	insert, err := tx.PrepareContext(t.Context(), `INSERT INTO receives VALUES(?,?,?)`)
	requireOK(t, err)
	defer func() { requireOK(t, insert.Close()) }()
	var receipts [1000][]byte
	padding := strings.Repeat("x", 1500)
	for i := range receipts {
		receipts[i] = fmt.Appendf(nil, `{"Received":[{"ref":"refs/heads/b-%04d","object_sha":"aaaa"}],"pad":%q}`, i, padding)
	}
	for i := 1; i <= 19000; i++ {
		body := receipts[i%1000]
		_, err = insert.ExecContext(t.Context(), fmt.Sprintf("scale-receive-%05d", i), seed.RepositoryID, body)
		requireOK(t, err)
		requireOK(t, indexReceiveReceipt(t.Context(), tx, seed.RepositoryID, body))
		if i%19 == 0 {
			j := i/19 - 1
			body := []byte(fmt.Sprintf(`{"Deletions":[{"Request":{"ref":"refs/heads/w-%04d"}}]}`, j))
			_, err = insert.ExecContext(t.Context(), fmt.Sprintf("scale-delete-%04d", j), seed.RepositoryID, body)
			requireOK(t, err)
			requireOK(t, indexReceiveReceipt(t.Context(), tx, seed.RepositoryID, body))
		}
	}

	requireOK(t, tx.Commit())
	f := stateport.RunFilter{CurrentRefs: true, Status: stepmodel.RunFailed, Latest: true, Limit: 50, Repositories: []string{seed.Repo}, Since: seed.CreatedAt.Add(-time.Hour)}
	for _, repository := range []bool{false, true} {
		f.LatestRepository = repository
		query, args := runListQuery(f, 0)
		requireCurrentRefPlan(t, s, query, args)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		rows, e := s.Runs(ctx, f)
		cancel()
		requireOK(t, e)
		want := 50
		if repository {
			want = 1
		}
		if len(rows) != want {
			t.Fatal("wrong live-ref page", repository, len(rows))
		}
	}
	f.LatestRepository = false
	query, args := runCountGroupsQuery(f)
	requireCurrentRefPlan(t, s, query, args)
	// The plan above proves the cost. Race instrumentation alone makes this
	// count take 4.5s instead of 0.15s, so the deadline only stops a hang.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	groups, err := s.RunCountGroups(ctx, f)
	requireOK(t, err)
	if len(groups) != 1 || groups[0].Count != 1000 {
		t.Fatal("deleted or superseded runs counted", groups)
	}
}

func requireCurrentRefPlan(t *testing.T, s *Store, query string, args []any) {
	t.Helper()
	plan := boundQueryPlan(t, s, query, args)
	t.Log("current ref plan:", plan)
	if strings.Contains(plan, "SCAN receives") || strings.Contains(query, "receives") || !strings.Contains(plan, "SEARCH ref_head USING INDEX") || !strings.Contains(plan, "run_ref") {
		t.Fatal("current refs must use keyed liveness and run seeks", plan)
	}
}

func indexReceiveReceipt(ctx context.Context, tx *sql.Tx, repoID int64, body []byte) error {
	var binding receiveBinding
	if err := json.Unmarshal(body, &binding); err != nil {
		return undecodable(receiveRecord, err)
	}
	for _, r := range binding.Received {
		entry := receivedIndexEntry{repoID: repoID, ref: r.Ref, object: r.ObjectSHA, heads: receiptHeads(binding, r)}
		if err := indexReceivedHeads(ctx, tx, entry); err != nil {
			return err
		}
	}
	for _, deletion := range binding.Deletions {
		if err := indexReceivedDeletion(ctx, tx, repoID, deletion.Request.Ref); err != nil {
			return err
		}
	}
	return nil
}
