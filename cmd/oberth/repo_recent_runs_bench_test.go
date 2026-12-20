package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

const repoCostRepositories = 50

// BenchmarkRepoListRecentRunsAfterCommit measures the complete composed list
// and its JSON encoding following an independent committed write.
func BenchmarkRepoListRecentRunsAfterCommit(b *testing.B) {
	path := filepath.Join(b.TempDir(), "state.sqlite")
	s, err := store.Create(b.Context(), path, store.DefaultOptions(serverReadClock))
	repoListCostOK(b, err)
	b.Cleanup(func() { _ = s.Close() })
	db := openServerReads(b, path)
	b.Cleanup(func() { _ = db.Close() })
	seedRepoListCost(b, db)
	svc := newServerBenchService(b, s, db)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	read := func() {
		call, err := svc.PrepareRepoList(b.Context(), who, apicontract.RepoListArgs{RecentRuns: true})
		repoListCostOK(b, err)
		page, err := call(b.Context())
		repoListCostOK(b, err)
		if len(page.Repositories) != repoCostRepositories || len(page.Repositories[0].RecentRuns) != stateport.RecentRunLimit {
			b.Fatal("dense list incomplete")
		}
		_, err = json.Marshal(page)
		repoListCostOK(b, err)
	}
	read()
	profile := pprof.WithLabels(b.Context(), pprof.Labels("case", "repo-list"))
	pprof.SetGoroutineLabels(profile)
	defer pprof.SetGoroutineLabels(b.Context())
	for b.Loop() {
		b.StopTimer()
		pprof.SetGoroutineLabels(b.Context())
		_, err := db.ExecContext(b.Context(), `UPDATE runs SET revision=revision+1 WHERE id='dense-0000'`)
		repoListCostOK(b, err)
		pprof.SetGoroutineLabels(profile)
		b.StartTimer()
		read()
	}
}

func seedRepoListCost(b *testing.B, db *sql.DB) {
	b.Helper()
	tx, err := db.BeginTx(b.Context(), nil)
	repoListCostOK(b, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(b.Context(), `INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	repoListCostOK(b, err)
	for repo := range repoCostRepositories {
		name := fmt.Sprintf("team/repo-%02d", repo)
		row := stateport.Repository{ID: int64(repo + 1), Name: name, Canonical: "origin/" + name}
		_, err := tx.ExecContext(b.Context(), `INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, row.ID, row.Name, row.Canonical)
		repoListCostOK(b, err)
		for position := range stateport.RecentRunLimit {
			seedRepoListCostRun(b, tx, row, position)
		}
	}
	repoListCostOK(b, tx.Commit())
}

func seedRepoListCostRun(b *testing.B, tx *sql.Tx, repo stateport.Repository, position int) {
	b.Helper()
	i := position*repoCostRepositories + int(repo.ID) - 1
	id := fmt.Sprintf("dense-%04d", i)
	status, ref := "failed", "refs/heads/main"
	if (i*27+i/100*13)%100 < 57 {
		status = "passed"
	}
	if position%3 == 1 {
		ref = "refs/heads/topic"
	}
	at := serverReadClock().Add(time.Duration(position-stateport.RecentRunLimit) * time.Hour)
	summary := serverReadEncode(map[string]any{"id": id, "repo": repo.Canonical, "ref": ref, "status": status, "created_at": at})
	body := repoListCostAdmission(b, i)
	_, err := tx.ExecContext(b.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
VALUES(?,?,?,?,0,'{"actor":"worker","trigger":"branch"}',?,?,0,1,0)`, id, repo.ID, ref, status, summary, body)
	repoListCostOK(b, err)
}

func repoListCostAdmission(b *testing.B, i int) []byte {
	b.Helper()
	// Review F2 measured p50 14755 B, p75 28282 B, p90 36470 B and
	// max 50154 B. Interpolate within each bucket to avoid identical bodies.
	size, count := repoListCostShape((i * 37) % 100)
	entries := make([]admissioncontract.PlanEntry, count)
	for j := range entries {
		entries[j] = admissioncontract.PlanEntry{Path: fmt.Sprintf("task-%02d", j), Name: fmt.Sprintf("task %02d", j), SourceScope: "main", CredentialIntent: true, HoldEligible: true}
	}
	if i%13 == 0 {
		entries[len(entries)/2].CredentialReason = admissioncontract.CredentialWithheldReason
	}
	templates, bindings := repoListCostWorkflow(entries)
	body := serverReadEncode(map[string]any{
		"run_id":          fmt.Sprintf("dense-%04d", i),
		"plan":            admissioncontract.Plan{Entries: entries},
		"workflow":        map[string]any{"spec": map[string]any{"templates": templates}},
		"source_bindings": bindings,
	})
	if len(body)+len(`,"detail":""`) > size {
		b.Fatalf("workflow and plan exceed the target admission size %d", size)
	}
	return []byte(body[:len(body)-1] + `,"detail":"` + strings.Repeat("x", size-len(body)-len(`,"detail":""`)) + `"}`)
}

func repoListCostWorkflow(entries []admissioncontract.PlanEntry) (templates, bindings []map[string]any) {
	templates = make([]map[string]any, len(entries))
	bindings = make([]map[string]any, len(entries))
	for i, entry := range entries {
		templates[i] = map[string]any{"name": entry.Path, "container": map[string]any{
			"image": "example.invalid/build:stable", "args": []string{"test", "./..."}, "workingDir": "/workspace",
		}}
		bindings[i] = map[string]any{
			"template": entry.Path, "artifact": "source", "path": "/workspace",
			"descriptor": map[string]any{"version": 1, "kind": "main"}, "repository_id": 1,
			"revision": map[string]string{"repository": "origin/team/example", "commit": strings.Repeat("a", 40)},
			"export":   map[string]string{"$payload": strings.Repeat("b", 64)},
		}
	}
	return templates, bindings
}

func repoListCostShape(quantile int) (size, count int) {
	marks := []struct{ rank, bytes, entries int }{
		{0, 8000, 12}, {49, 14755, 22}, {50, 14755, 22}, {74, 28282, 39},
		{75, 28282, 39}, {89, 36470, 40}, {90, 36470, 40}, {99, 50154, 59},
	}
	for i, upper := range marks[1:] {
		if quantile <= upper.rank {
			lower := marks[i]
			offset, span := quantile-lower.rank, upper.rank-lower.rank
			return lower.bytes + (upper.bytes-lower.bytes)*offset/span, lower.entries + (upper.entries-lower.entries)*offset/span
		}
	}
	return marks[len(marks)-1].bytes, marks[len(marks)-1].entries
}

func repoListCostOK(b *testing.B, err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}
