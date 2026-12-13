package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/store"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func serverReadClock() time.Time { return time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC) }
func serverReadEncode(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}

// Seeding 5,000 runs dominates these tests, so one seeded database serves the
// whole process and every caller opens its own copy.
//
//nolint:gochecknoglobals // The seed must outlive each test; the mutex guards it.
var serverReadSeed struct {
	sync.Mutex
	value []byte
	id    string
}

func serverReadFixture(t testing.TB) (*store.Store, *sql.DB, string, *atomic.Int64) {
	t.Helper()
	value, id := serverReadDatabase(t)
	path := filepath.Join(t.TempDir(), "state.sqlite")
	if e := os.WriteFile(path, value, 0600); e != nil {
		t.Fatal(e)
	}
	meter := new(atomic.Int64)
	options := store.DefaultOptions(serverReadClock)
	options.ReadStatement = func() { meter.Add(1) }
	state, e := store.Open(t.Context(), path, options)
	if e != nil {
		t.Fatal(e)
	}
	db := openServerReads(t, path)
	t.Cleanup(func() {
		if e := errors.Join(db.Close(), state.Close()); e != nil {
			t.Error(e)
		}
	})
	return state, db, id, meter
}

func serverReadDatabase(t testing.TB) ([]byte, string) {
	t.Helper()
	serverReadSeed.Lock()
	defer serverReadSeed.Unlock()
	if serverReadSeed.value != nil {
		return serverReadSeed.value, serverReadSeed.id
	}
	path := filepath.Join(t.TempDir(), "seed.sqlite")
	state, e := store.Create(t.Context(), path, store.DefaultOptions(serverReadClock))
	if e != nil {
		t.Fatal(e)
	}
	db := openServerReads(t, path)
	id := seedServerReads(t, db)
	// Closing the last connection moves the write-ahead log into the file.
	if e := errors.Join(db.Close(), state.Close()); e != nil {
		t.Fatal(e)
	}
	if info, e := os.Stat(path + "-wal"); e == nil && info.Size() > 0 {
		t.Fatal("seeded database still has a write-ahead log")
	}
	value, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	serverReadSeed.value, serverReadSeed.id = value, id
	return value, id
}

func openServerReads(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", "file:"+path+"?mode=rw&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	return db
}

func seedServerReads(b testing.TB, db *sql.DB) string {
	b.Helper()
	tx, e := db.BeginTx(b.Context(), nil)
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
	now := serverReadClock()
	for i := 1; i <= 5000; i++ {
		seedServerRun(exec, i, now, admission)
	}
	for i := 1; i <= 600; i++ {
		v := model.Issue{ID: int64(i), Revision: 1, Upstream: "origin", Repo: "origin/team/repo", Kind: model.IssueManual, Title: "task", Body: strings.Repeat("b", 1024), State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), CreatedAt: now, UpdatedAt: now}
		exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,'origin','origin/team/repo','open',?)`, i, serverReadEncode(v))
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
	summary := serverReadEncode(map[string]any{"id": id, "repo": canonical, "ref": "refs/heads/main", "status": status, "created_at": now, "detail": strings.Repeat("d", 256)})
	origin := `{"actor":"worker","trigger":"branch"}`
	if i%5 == 1 {
		origin = `{"actor":"worker","trigger":"branch","assist_requested":true}`
	}
	exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_running,steps_passed) VALUES(?,?,'refs/heads/main',?,0,?,?,?,1,1,0,?,?)`, id, repo, status, origin, string(summary), admission, status == "running", status == "passed")
	exec(`INSERT INTO native_steps VALUES(?,?)`, id, `[{"path":"build","name":"build","status":"running"}]`)
	if i%5 == 1 {
		for cycle := 1; cycle <= 4; cycle++ {
			exec(`INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome) VALUES(?,?,'build','worker','native',?,'pod',1,?,?,'passed')`, id, cycle, fmt.Sprint("node-", cycle), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
		}
	}
	event := model.AgentEvent{Kind: "run.updated", Repo: canonical, RunID: id, At: now}
	exec(`INSERT INTO events(repo,kind,dedupe,at,value) VALUES(?,'run.updated',?,?,?)`, canonical, id, now.Format(time.RFC3339Nano), serverReadEncode(event))
}
