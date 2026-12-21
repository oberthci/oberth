package store

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryBranchSelectionPreservesReleaseAnswers(t *testing.T) {
	s, repos := listDifferentialFixture(t)
	seedRepositoryBranchDeliveries(t, s)
	scopes := [][]string{nil, {}, repos[:1], repos}
	filters := append(listDifferentialSelectors(s.options.Clock()), stateport.RunFilter{Query: "diff"}, stateport.RunFilter{SkipResumed: true}, stateport.RunFilter{Active: true})
	for _, phase := range []string{"delivered", "direct tie", "unknown direct time", "deleted", "unknown delivery time"} {
		t.Run(phase, func(t *testing.T) {
			setRepositoryBranchPhase(t, s, phase)
			for i, scope := range scopes {
				for j, f := range filters {
					f.Repositories, f.LatestRepository, f.CurrentRefs = scope, true, true
					f.Ref = []string{"refs/heads/main", "refs/heads/stable"}[(i+j)%2]
					for _, before := range []int64{0, 25} {
						f.Before, f.Limit, f.Newer = before, 2, (i+j)%2 == 0
						checkRepositoryBranchAnswer(t, s, f)
					}
				}
			}
		})
	}
}

func setRepositoryBranchPhase(t *testing.T, s *Store, phase string) {
	t.Helper()
	if phase == "unknown direct time" {
		_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET summary=json_set(summary,'$.created_at',NULL) WHERE ref='refs/heads/main'")
		requireOK(t, err)
	}
	if phase == "direct tie" {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET value=json_set(value,'$.updated_at',
 (SELECT json_extract(summary,'$.created_at') FROM runs WHERE repo_id=publications.repo_id
 AND ref='refs/heads/main' ORDER BY sequence DESC LIMIT 1))`)
		requireOK(t, err)
	}
	if phase == "deleted" {
		_, err := s.writer.ExecContext(t.Context(), "UPDATE receive_heads SET deleted=1 WHERE ref='refs/heads/main'")
		requireOK(t, err)
	}
	if phase == "unknown delivery time" {
		_, err := s.writer.ExecContext(t.Context(), "UPDATE receive_heads SET deleted=0")
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), "UPDATE publications SET value=json_set(value,'$.updated_at',NULL)")
		requireOK(t, err)
	}
}

func checkRepositoryBranchAnswer(t *testing.T, s *Store, f stateport.RunFilter) {
	t.Helper()
	q, args := originalRepositoryBranchSelection(f, f.Before)
	want := differentialHistory(t, s, runHistoryQuery(q, false), args)
	got, _, err := s.readRunPage(t.Context(), f)
	requireOK(t, err)
	wantJSON, err := json.Marshal(want)
	requireOK(t, err)
	gotJSON, err := json.Marshal(got)
	requireOK(t, err)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("filter=%+v\nrelease=%s\nhead=%s", f, wantJSON, gotJSON)
	}
}

func seedRepositoryBranchDeliveries(t *testing.T, s *Store) {
	t.Helper()
	// Mix valid deliveries with failed promotions, pending receipts, different
	// targets and mismatched SHA evidence. Several delivery times tie exactly.
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value)
 SELECT 'branch-'||id,repo_id,id,1,CASE WHEN sequence%4=0 THEN 'failed' ELSE 'passed' END,'{}',
 json_object('target_ref',CASE WHEN sequence%7=0 THEN 'refs/heads/stable' ELSE 'refs/heads/main' END,
 'result_sha',json_extract(summary,'$.object_sha')) FROM runs`)
	requireOK(t, err)
	for i, at := range []time.Time{s.options.Clock(), s.options.Clock().Add(time.Nanosecond), s.options.Clock().Add(-51 * time.Minute)} {
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,run_id,status,value)
 SELECT ?||id,repo_id,id,CASE WHEN sequence%5=0 THEN 'pending' ELSE 'delivered' END,
 json_object('promotion_id','branch-'||id,'ref',CASE WHEN sequence%7=0 THEN 'refs/heads/stable' ELSE 'refs/heads/main' END,
 'object_sha',CASE WHEN sequence%11=0 THEN 'wrong' ELSE json_extract(summary,'$.object_sha') END,
 'commit_sha',CASE WHEN sequence%13=0 THEN NULL ELSE json_extract(summary,'$.commit_sha') END,'updated_at',?) FROM runs`, fmt.Sprintf("branch-%d-", i), at.Format(time.RFC3339Nano))
		requireOK(t, err)
	}
}
