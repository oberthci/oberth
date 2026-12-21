package store

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// TestRepositoryListAfterCommitTiming measures the storage reads used by the
// repository list, including default-branch results and recent-run strips.
func TestRepositoryListAfterCommitTiming(t *testing.T) {
	if os.Getenv("REPOSITORY_LIST_TIMING") == "" {
		t.Skip("opt-in first-read measurement")
	}
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, repos := repositoryListCostFixture(t, count)
			f := repositoryListCostFilter(repos)
			q, args := runListSelection(f, 0)
			rows, scans, steps := holdSQLWork(t, s, q, args)
			t.Logf("selection returned=%d fullscan=%d VM steps=%d plan=%s", rows, scans, steps, boundQueryPlan(t, s, q, args))
			var elapsed []time.Duration
			for range 11 {
				commitListNoise(t, s)
				start := time.Now() //nolint:forbidigo // Diagnostic measurement without a wall-time assertion.
				catalog, err := s.Repositories(t.Context(), stateport.CatalogFilter{Limit: 100})
				requireOK(t, err)
				latest, err := s.Runs(t.Context(), f)
				requireOK(t, err)
				recent, err := s.RecentRuns(t.Context(), repos, stateport.RecentRunLimit)
				requireOK(t, err)
				elapsed = append(elapsed, time.Since(start)) //nolint:forbidigo // Record uncached storage read cost.
				if len(catalog) != 20 || len(latest) != 19 || len(recent) != 19 {
					t.Fatal("incomplete repository list", len(catalog), len(latest), len(recent))
				}
			}
			slices.Sort(elapsed)
			t.Logf("runs=%d median=%s min=%s max=%s", count, elapsed[len(elapsed)/2], elapsed[0], elapsed[len(elapsed)-1])
		})
	}
}

func repositoryListCostFilter(repos []string) stateport.RunFilter {
	return stateport.RunFilter{Repositories: repos, Ref: "refs/heads/main", CurrentRefs: true, LatestRepository: true, Limit: stateport.RunPageLimit}
}

func repositoryListCostFixture(t *testing.T, count int) (*Store, []string) {
	t.Helper()
	s, repos := sizedListCostFixture(t, count-1)
	// Historical runs precede their deliveries. The last nineteen runs cover
	// every repository's main branch and follow those deliveries, so release
	// and current trees select the same results.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET
 ref=CASE WHEN sequence>? THEN 'refs/heads/main' ELSE ref END,
 summary=json_set(summary,'$.ref',CASE WHEN sequence>? THEN 'refs/heads/main' ELSE ref END,
 '$.created_at',CASE WHEN sequence>? THEN '2026-11-16T12:00:00Z' ELSE '2026-11-16T10:00:00Z' END)
 WHERE id<>'list-cost-seed'`, count-19, count-19, count-19)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value)
SELECT 'promotion-'||id,repo_id,id,1,'passed','{}',json_object('id','promotion-'||id,'source_run_id',id,'target_ref',
 CASE WHEN sequence%2=0 THEN 'refs/heads/main' ELSE 'refs/heads/stable' END,'result_sha',json_extract(summary,'$.object_sha'),'detail',printf('%01500d',sequence))
FROM runs WHERE id<>'list-cost-seed' AND sequence<=?`, count-19)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,run_id,status,value)
SELECT 'delivery-'||id,repo_id,id,'delivered',json_object('id','delivery-'||id,'promotion_id','promotion-'||id,
 'ref',CASE WHEN sequence%2=0 THEN 'refs/heads/main' ELSE 'refs/heads/stable' END,
 'object_sha',json_extract(summary,'$.object_sha'),'commit_sha',json_extract(summary,'$.commit_sha'),'updated_at','2026-11-16T11:00:00.'||printf('%09d',sequence)||'Z')
FROM runs WHERE id<>'list-cost-seed' AND sequence<=?`, count-19)
	requireOK(t, err)
	var runs, promotions, deliveries int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM runs),
 (SELECT count(*) FROM promotions),(SELECT count(*) FROM publications WHERE status='delivered')`).Scan(&runs, &promotions, &deliveries))
	if runs != count || promotions != count-20 || deliveries != promotions {
		t.Fatal("wrong fixture size", runs, promotions, deliveries)
	}
	t.Logf("fixture runs=%d promotions=%d deliveries=%d", runs, promotions, deliveries)
	return s, repos
}
