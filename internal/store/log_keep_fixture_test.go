package store

import (
	"crypto/sha1"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/store/storetest"
)

// Invented installation: 19 repositories, a run every 29 minutes
// (about 50 a day) ending at the store clock, one run in four on main, the rest on short branches;
// each run has 40 step records; named subjects keep their full 50 KB legacy bodies;
// receive heads for every ref (a third of the branches still live); `pubs` delivered publications,
// one in ten a promotion delivery to main, the rest branch deliveries of real runs.
// Raw inserts only, so the same file seeds v0.30.75 (schema 33) and the head (schema 35).
func proofReadSHA(parts ...any) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprint(parts...))))
}

type proofReadProof struct{ oldMain, branchHead, promotedSource string }

type proofReadRun struct {
	id, ref, sha, status string
	repo                 int
	at                   time.Time
}

func proofReadProofSeed(t testing.TB, s *Store, runs, pubs int) proofReadProof {
	return proofReadProofShape(t, s, proofReadCounts{runs, pubs, 19})
}

type proofReadCounts struct{ runs, pubs, repositories int }

func proofReadProofShape(t testing.TB, s *Store, counts proofReadCounts) proofReadProof {
	t.Helper()
	runs, pubs, repositories := counts.runs, counts.pubs, counts.repositories
	now := s.options.Clock().UTC()
	tx, err := s.writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	statements := map[string]*sql.Stmt{}
	defer func() {
		for _, stmt := range statements {
			_ = stmt.Close()
		}
	}()
	exec := func(q string, args ...any) {
		stmt := statements[q]
		if stmt == nil {
			var err error
			stmt, err = tx.PrepareContext(t.Context(), q)
			if err != nil {
				t.Fatalf("%v\n%s", err, q)
			}
			statements[q] = stmt
		}
		if _, err := stmt.ExecContext(t.Context(), args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	for i := 1; i <= repositories; i++ {
		exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i, fmt.Sprintf("team/repo%d", i), fmt.Sprintf("origin/team/repo%d", i))
	}
	all, oldMain := proofReadSeedRuns(exec, now, runs, repositories)
	out := proofReadProof{oldMain: oldMain, branchHead: proofReadSeedHeads(exec, all), promotedSource: proofReadSeedDeliveries(exec, all, pubs)}
	// All scalar proof cases and durable 40-step counts are retained. The
	// legacy step bodies do not affect a proof decision; retain their full
	// size on each named ordinary/review/promoted subject. The status timing
	// benchmark restores full bodies to every row.
	exec(`UPDATE runs SET summary=json_set(summary,'$.steps',json(?)) WHERE id IN (?,?,?)`, proofReadSteps(1100), out.oldMain, out.branchHead, out.promotedSource)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if out.oldMain == "" || out.branchHead == "" || out.promotedSource == "" {
		t.Fatalf("fixture lacks a case: %+v", out)
	}
	return out
}

func proofReadSteps(detail int) string {
	steps := make([]map[string]any, 40)
	for k := range steps {
		steps[k] = map[string]any{"name": fmt.Sprintf("step%d", k), "plan_path": fmt.Sprintf("build/step%d", k), "status": "passed", "detail": strings.Repeat("s", detail)}
	}
	return encode(steps)
}

func proofReadSeedRuns(exec func(string, ...any), now time.Time, runs, repositories int) ([]proofReadRun, string) {
	steps := proofReadSteps(1)
	oldMain := ""
	all := make([]proofReadRun, 0, runs)
	for i := 1; i <= runs; i++ {
		id := proofReadSHA("run", i)[:32]
		repo := 1 + (i*7)%repositories
		ref := fmt.Sprintf("refs/heads/fix/%d", i/3)
		if i%4 == 0 {
			ref = "refs/heads/main"
		}
		status := "passed"
		if i%5 == 1 {
			status = "failed"
		}
		finished := now.Add(-time.Duration(runs-i) * 29 * time.Minute)
		sha := proofReadSHA("object", i)
		summary := map[string]any{"id": id, "repo": fmt.Sprintf("origin/team/repo%d", repo), "ref": ref, "status": status, "commit_sha": sha, "object_sha": sha,
			"created_at": finished.Add(-25 * time.Minute), "finished_at": finished}
		origin := encode(map[string]any{"actor": []string{"agent-a", "agent-b", "operator"}[i%3], "trigger": "branch", "workflow_name": id, "workflow_uid": id})
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_passed,archive_handoff) VALUES(?,?,?,?,0,?,?,NULL,40,1,0,40,'handoff')`,
			id, repo, ref, status, origin, strings.TrimSuffix(encode(summary), "}")+`,"steps":`+steps+`}`)
		all = append(all, proofReadRun{id, ref, sha, status, repo, finished})
		if ref == "refs/heads/main" && status == "passed" && oldMain == "" && i > runs/3 {
			oldMain = id
		}
	}
	return all, oldMain
}

func proofReadSeedHeads(exec func(string, ...any), all []proofReadRun) string {
	heads := map[string]proofReadRun{}
	var order []string
	for _, m := range all {
		key := fmt.Sprint(m.repo, " ", m.ref)
		if _, seen := heads[key]; !seen {
			order = append(order, key)
		}
		heads[key] = m
	}
	var newest proofReadRun
	for n, key := range order {
		h := heads[key]
		deleted := 1
		if h.ref == "refs/heads/main" || n%3 == 0 {
			deleted = 0
		}
		exec(`INSERT INTO receive_heads(repo_id,ref,object_sha,heads,deleted) VALUES(?,?,?,x'',?)`, h.repo, h.ref, h.sha, deleted)
		if deleted == 0 && h.ref != "refs/heads/main" && h.status == "passed" && h.at.After(newest.at) {
			newest = h
		}
	}
	return newest.id
}

func proofReadSeedDeliveries(exec func(string, ...any), all []proofReadRun, pubs int) string {
	source := ""
	// Deliveries, oldest first: every tenth is a landing of a branch run on main.
	step := max(1, len(all)/pubs)
	count := 0
	for i := 0; i < len(all) && count < pubs; i += step {
		m := all[i]
		if m.status != "passed" {
			m = all[min(i+1, len(all)-1)]
		}
		count++
		at := m.at.Add(3 * time.Minute)
		pad := strings.Repeat("r", 120)
		repoName := fmt.Sprintf("origin/team/repo%d", m.repo)
		if count%10 == 0 {
			result := proofReadSHA("result", i)
			pid := proofReadSHA("promotion", i)[:32]
			exec(`INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value) VALUES(?,?,NULL,3,'passed','{}',?)`, pid, m.repo, encode(map[string]any{
				"id": pid, "repo": repoName, "source_run_id": m.id, "source_sha": m.sha, "source_ref": m.ref, "target_ref": "refs/heads/main",
				"base_sha": proofReadSHA("base", i), "result_sha": result, "run_id": "", "predecessor_id": "", "actor": "agent-a", "reason": "", "revision": 3, "successors": 0, "status": "passed",
				"requested_at": at, "finished_at": at}))
			exec(`INSERT INTO publications(id,repo_id,run_id,status,value) VALUES(?,?,NULL,'delivered',?)`, "pub-"+pid, m.repo, encode(map[string]any{
				"id": "pub-" + pid, "repo": repoName, "ref": "refs/heads/main", "run_id": "", "promotion_id": pid, "object_sha": result, "commit_sha": result,
				"previous_sha": proofReadSHA("base", i), "actor": "agent-a", "status": "delivered", "attempts": 1, "retry_at": nil, "reason": pad, "created_at": at, "updated_at": at}))
			source = m.id
			continue
		}
		exec(`INSERT OR IGNORE INTO publications(id,repo_id,run_id,status,value) VALUES(?,?,?,'delivered',?)`, "pub-"+m.id, m.repo, m.id, encode(map[string]any{
			"id": "pub-" + m.id, "repo": repoName, "ref": m.ref, "run_id": m.id, "promotion_id": "", "object_sha": m.sha, "commit_sha": m.sha,
			"previous_sha": "", "actor": "agent-a", "status": "delivered", "attempts": 1, "retry_at": nil, "reason": pad, "created_at": at, "updated_at": at}))
	}
	return source
}

// All promotion sources, tested results and target deliveries share one repo.
// Each promotion is a passed fast-forward backed by a real passed branch run.
func proofReadOneRepository(t testing.TB, promotions int) (*Store, proofReadProof) {
	t.Helper()
	s, ids := proofReadStore(t, 1)
	_, err := s.writer.ExecContext(t.Context(), `DELETE FROM publications; DELETE FROM promotions`)
	if err != nil {
		t.Fatal(err)
	}
	proofReadAddPromotions(t, s, promotions)
	if err := s.readers.QueryRowContext(t.Context(), `SELECT json_extract(value,'$.source_run_id') FROM promotions ORDER BY id DESC LIMIT 1`).Scan(&ids.promotedSource); err != nil {
		t.Fatal(err)
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.steps',json(?)) WHERE id=?`, proofReadSteps(1100), ids.promotedSource)
	if err != nil {
		t.Fatal(err)
	}
	return s, ids
}

func proofReadAddPromotions(t testing.TB, s *Store, count int) {
	t.Helper()
	at := s.options.Clock().UTC().Add(-20 * 24 * time.Hour).Format(time.RFC3339)
	_, err := s.writer.ExecContext(t.Context(), `WITH sources AS (
 SELECT id,ref,summary,row_number() OVER (ORDER BY sequence) AS n FROM runs WHERE status='passed' AND ref<>'refs/heads/main'
 ) INSERT OR IGNORE INTO promotions(id,repo_id,run_id,revision,status,caller,value)
 SELECT printf('one-repo-%04d',n),1,id,3,'passed','{}',json_object('id',printf('one-repo-%04d',n),'repo','origin/team/repo1',
 'source_run_id',id,'source_sha',json_extract(summary,'$.object_sha'),'source_ref',ref,'target_ref','refs/heads/main',
 'result_sha',json_extract(summary,'$.object_sha'),'run_id',id,'status','passed','revision',3,'reason',?,
 'finished_at',strftime('%Y-%m-%dT%H:%M:%SZ',?,printf('+%d minutes',n))) FROM sources WHERE n<=?`, strings.Repeat("p", 1500), at, count)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.writer.ExecContext(t.Context(), `INSERT OR IGNORE INTO publications(id,repo_id,run_id,status,value)
 SELECT 'delivery-'||id,1,run_id,'delivered',json_object('promotion_id',id,'ref','refs/heads/main',
 'object_sha',json_extract(value,'$.result_sha'),'commit_sha',json_extract(value,'$.result_sha'),
 'updated_at',json_extract(value,'$.finished_at')) FROM promotions`)
	if err != nil {
		t.Fatal(err)
	}
	var got, repos int
	if err := s.readers.QueryRowContext(t.Context(), `SELECT count(*),count(DISTINCT repo_id) FROM promotions`).Scan(&got, &repos); err != nil {
		t.Fatal(err)
	}
	if got != count || repos != 1 {
		t.Fatalf("one-repository fixture: promotions=%d repos=%d", got, repos)
	}
}

type proofReadTemplate struct {
	database *storetest.Baseline
	ids      proofReadProof
}

func newProofReadTemplate(repositories int) *proofReadTemplate {
	value := &proofReadTemplate{}
	value.database = storetest.New(func(t *testing.T, path string) {
		seed, err := Create(t.Context(), path, testOptions())
		requireOK(t, err)
		value.ids = proofReadProofShape(t, seed, proofReadCounts{1750, 604, repositories})
		requireOK(t, seed.Close())
	})
	return value
}

//nolint:gochecknoglobals // Existing baseline helper gives every test a private copy of immutable seeds.
var proofReadTemplates = map[int]*proofReadTemplate{1: newProofReadTemplate(1), 19: newProofReadTemplate(19)}

func proofReadStore(t testing.TB, repositories int) (*Store, proofReadProof) {
	t.Helper()
	var s *Store
	var ids proofReadProof
	var err error
	if unit, ok := t.(*testing.T); ok {
		template := proofReadTemplates[repositories]
		s, err = Open(t.Context(), template.database.Path(unit), testOptions())
		ids = template.ids
	} else {
		s, err = Create(t.Context(), filepath.Join(t.TempDir(), "proof.db"), testOptions())
		if err == nil {
			ids = proofReadProofShape(t, s, proofReadCounts{1750, 604, repositories})
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, ids
}
