package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// BenchmarkServerReadStore measures the durable reads beneath the server's
// handlers. Setup is outside the timed loops; polls have no sleeping interval.
// SQL/op counts driver queries and transaction control statements.
// Events deliberately uses readEvents: every iteration represents a fresh wake,
// rather than a hit in the existing generation cache. Run state likewise reads
// a fresh projection. The service benchmark covers authority and wire encoding.
func BenchmarkServerReadStore(b *testing.B) {
	s := benchmarkStore(b)
	id := seedServerReads(b, s)
	meter := meterServerReaders(b, s)
	scope := []string{"origin/team/repo"}
	calls := []struct {
		name string
		read func() (any, error)
	}{
		{"run_list_3", func() (any, error) { return s.Runs(b.Context(), stateport.RunFilter{Repositories: scope, Limit: 3}) }},
		{"run_get", func() (any, error) {
			r, e := s.LookupRun(b.Context(), scope, id)
			if e != nil {
				return nil, e
			}
			steps, e := s.Steps(b.Context(), id)
			r.Steps = steps
			return r, e
		}},
		{"run_wait_poll", func() (any, error) { return s.RunState(b.Context(), id) }},
		{"events_wait_poll", func() (any, error) {
			return s.readEvents(b.Context(), stateport.EventFilter{Repositories: scope, After: 5000, Limit: 20})
		}},
		{"hold_list", func() (any, error) { return s.ResolveRun(b.Context(), scope, id) }},
		{"issue_list", func() (any, error) {
			return s.ScopedIssues(b.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{State: "open", Limit: 20})
		}},
	}
	for _, c := range calls {
		b.Run(c.name, func(b *testing.B) {
			if _, e := c.read(); e != nil {
				b.Fatal(e)
			}
			start := meter.queries.Load() + meter.controls.Load()
			b.ReportAllocs()
			for b.Loop() {
				if _, e := c.read(); e != nil {
					b.Fatal(e)
				}
			}
			b.ReportMetric(float64(meter.queries.Load()+meter.controls.Load()-start)/float64(b.N), "SQL/op")
		})
	}
}

func seedServerReads(b testing.TB, s *Store) string {
	b.Helper()
	tx, e := s.writer.BeginTx(b.Context(), nil)
	if e != nil {
		b.Fatal(e)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string, args ...any) {
		if _, e := tx.ExecContext(b.Context(), q, args...); e != nil {
			b.Fatal(e)
		}
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	for i := 1; i <= 32; i++ {
		name := fmt.Sprintf("team/repo%d", i)
		if i == 1 {
			name = "team/repo"
		}
		exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i, name, "origin/"+name)
	}
	admission := `{"workflow":{"metadata":{"annotations":{"payload":"` + strings.Repeat("w", 8192) + `"}}},"plan":{"exact":true,"entries":[{"path":"build","name":"build","hold_eligible":true,"hold_armed":true}]}}`
	now := s.options.Clock()
	for i := 1; i <= 5000; i++ {
		seedServerRun(exec, i, now, admission)
	}
	for i := 1; i <= 600; i++ {
		v := model.Issue{ID: int64(i), Revision: 1, Upstream: "origin", Repo: "origin/team/repo", Kind: model.IssueManual, Title: "task", Body: strings.Repeat("b", 1024), State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), CreatedAt: now, UpdatedAt: now}
		exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,'origin','origin/team/repo','open',?)`, i, encode(v))
	}
	if e := tx.Commit(); e != nil {
		b.Fatal(e)
	}
	return fmt.Sprintf("%032x", 4961)
}

func seedServerRun(exec func(string, ...any), i int, now time.Time, admission string) {
	id := fmt.Sprintf("%032x", i)
	repo := 1 + (i-1)%32
	canonical := fmt.Sprintf("origin/team/repo%d", repo)
	if repo == 1 {
		canonical = "origin/team/repo"
	}
	status := "passed"
	if i%5 == 1 {
		status = "running"
	}
	summary := encode(map[string]any{"id": id, "repo": canonical, "ref": "refs/heads/main", "status": status, "created_at": now, "detail": strings.Repeat("d", 256)})
	origin := `{"actor":"worker","trigger":"branch"}`
	if i%5 == 1 {
		origin = `{"actor":"worker","trigger":"branch","assist_requested":true}`
	}
	exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_running,steps_passed) VALUES(?,?,'refs/heads/main',?,0,?,?,?,1,1,0,?,?)`, id, repo, status, origin, string(summary), admission, status == "running", status == "passed")
	exec(`INSERT INTO native_steps VALUES(?,?)`, id, `[{"path":"build","name":"build","status":"running"}]`)
	if i%5 == 1 {
		for cycle := 1; cycle <= 4; cycle++ {
			exec(`INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome) VALUES(?,?,'build','worker','native',?,'pod',1,?,?,'passed')`, id, cycle, fmt.Sprint("node-", cycle), now.Format(timestampFormat), now.Format(timestampFormat))
		}
	}
	event := model.AgentEvent{Kind: "run.updated", Repo: canonical, RunID: id, At: now}
	exec(`INSERT INTO events(repo,kind,dedupe,at,value) VALUES(?,'run.updated',?,?,?)`, canonical, id, now.Format(timestampFormat), encode(event))
}
