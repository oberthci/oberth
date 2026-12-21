package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func BenchmarkRunListUncached(b *testing.B) {
	for _, count := range []int{861, 8000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s := benchmarkStore(b)
			seedUncachedRunList(b, s, count)
			for _, tc := range uncachedRunListFilters() {
				b.Run(tc.name, func(b *testing.B) {
					b.ReportAllocs()
					benchmarkUncachedRunList(b, s, tc.filter, tc.name == "after_write")
				})
			}
		})
	}
}

func uncachedListHeld(r stateport.Run) bool { return r.Ref == "refs/heads/held" }

func uncachedRunListFilters() []struct {
	name   string
	filter stateport.RunListFilter
} {
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	base := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 50}, TodaySince: day}
	repo, since, ref, failed, passed, held := base, base, base, base, base, base
	repo.SelectedRepos = []string{"origin/team/repo1"}
	since.Since = day
	ref.Ref = "refs/heads/held"
	failed.View, passed.View, held.View = "failed-today", "passed-today", "held"
	return []struct {
		name   string
		filter stateport.RunListFilter
	}{{"default", base}, {"after_write", base}, {"repository", repo}, {"since", since}, {"ref", ref},
		{"failed_today", failed}, {"passed_today", passed}, {"held", held}}
}

// Invented histories have eight interleaved repositories, a fixed live working set,
// 20% assisted histories with three cycles, patches and their audit records.
func seedUncachedRunList(t testing.TB, s *Store, count int) {
	t.Helper()
	tx, err := s.writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string, args ...any) {
		if _, err := tx.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	for i := 1; i <= 8; i++ {
		exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i, fmt.Sprintf("team/repo%d", i), fmt.Sprintf("origin/team/repo%d", i))
	}
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	admission := `{"workflow":{"metadata":{"annotations":{"payload":"` + strings.Repeat("w", 8192) + `"}}},"plan":{"exact":true,"entries":[{"path":"build","name":"build","hold_eligible":true,"hold_armed":true}]}}`
	for i := 1; i <= count; i++ {
		id, repo := fmt.Sprintf("run-%06d", i), 1+(i-1)%8
		status, ref := uncachedRunState(count - i)
		at := day.Add(time.Duration(i-count+24) * time.Hour)
		summary := map[string]any{"id": id, "repo": fmt.Sprintf("origin/team/repo%d", repo), "ref": ref, "status": status, "created_at": at, "detail": strings.Repeat("d", 256)}
		if status != "running" {
			summary["finished_at"] = at.Add(2 * time.Hour)
		}
		origin := encode(map[string]any{"actor": "worker", "trigger": "branch", "assist_requested": true, "workflow_name": id, "workflow_uid": id})
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_running,steps_passed,steps_failed) VALUES(?,?,?,?,0,?,?,?,1,1,0,?,?,?)`, id, repo, ref, status, origin, encode(summary), admission, status == "running", status == "passed", status == "failed")
		if i%5 != 0 {
			continue
		}
		for cycle := 1; cycle <= 3; cycle++ {
			node, digest := fmt.Sprint("node-", cycle), strings.Repeat(fmt.Sprint(cycle), 64)
			exec(`INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,patch_state,patch_digest) VALUES(?,?,'build','observer','native',?,'pod',1,?,?,'passed','sealed',?)`, id, cycle, node, at.Format(timestampFormat), at.Add(time.Hour).Format(timestampFormat), digest)
			details := encode(map[string]any{"NodeID": node, "PodUID": "pod", "Cycle": map[string]any{"Generation": 1, "NativeUID": "native", "Patch": map[string]any{"Digest": digest}}})
			exec(`INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash) VALUES('patcher','run.assist','run',?,? ,?,'','')`, id, details, at.Format(timestampFormat))
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func benchmarkUncachedRunList(b *testing.B, s *Store, f stateport.RunListFilter, write bool) {
	read := runListRead{filter: f, holdSince: new(time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)), observe: uncachedListHeld}
	for b.Loop() {
		if write {
			b.StopTimer()
			if _, err := s.writer.ExecContext(b.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		if _, err := s.readRunList(b.Context(), read); err != nil {
			b.Fatal(err)
		}
	}
}

func uncachedRunState(age int) (string, string) {
	ref := "refs/heads/main"
	if age < 20 && age%4 == 0 {
		if age%8 == 0 {
			ref = "refs/heads/held"
		}
		return "running", ref
	}
	if age%4 == 1 {
		return "failed", ref
	}
	return "passed", ref
}
