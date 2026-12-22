package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/store"
)

type listCostRead struct {
	name string
	read func() (any, error)
}

// External paired rounds judge timings; this test asserts only complete answers.
func TestListCostTiming(t *testing.T) {
	fixture := newListCostFixture(t)
	count := 1
	if os.Getenv("LIST_COST_TIMING") != "" {
		count = 20
	}
	samples := map[string][]float64{}
	for _, kind := range []string{"repo_list", "run_list", "run_list_failed", "issue_closed"} {
		for _, mode := range []string{"first", "warm", "after_commit"} {
			r := listCostReader(t, &fixture.svc, kind, mode)
			checkListCostAnswer(t, r)
			for range count {
				fixture.prepare(t, mode)
				start := time.Now() //nolint:forbidigo // Diagnostic timing, no wall-time assertion.
				marshalListCostRead(t, r)
				samples[r.name] = append(samples[r.name], float64(time.Since(start))/1e6) //nolint:forbidigo // External paired judge owns the limit.
			}
		}
	}
	encoded, err := json.Marshal(samples)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("LIST_COST_SAMPLES %s", encoded)
}

type listCostFixture struct {
	path  string
	db    *sql.DB
	state *store.Store
	svc   *service.Service
}

func newListCostFixture(t *testing.T) *listCostFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	state, err := store.Create(t.Context(), path, store.DefaultOptions(serverReadClock))
	if err != nil {
		t.Fatal(err)
	}
	db := openServerReads(t, path)
	f := &listCostFixture{path: path, db: db, state: state}
	t.Cleanup(func() { _ = f.state.Close(); _ = db.Close() })
	body, err := os.ReadFile("../../internal/store/testdata/list-cost-group.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), string(body)); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LIST_COST_DISTINCT_PLANS") != "" {
		body, err = os.ReadFile("../../internal/store/testdata/list-cost-distinct-plans.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(t.Context(), string(body)); err != nil {
			t.Fatal(err)
		}
		var plans int
		if err = db.QueryRowContext(t.Context(), `SELECT count(DISTINCT json_extract(admission,'$.plan.entries')) FROM runs`).Scan(&plans); err != nil || plans != 19 {
			t.Fatal("distinct plans", plans, err)
		}
	}
	f.svc = newServerBenchService(t, state, db)
	return f
}

func (f *listCostFixture) prepare(t *testing.T, mode string) {
	t.Helper()
	var err error
	switch mode {
	case "first":
		if err = f.svc.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err = f.state.Close(); err != nil {
			t.Fatal(err)
		}
		f.state, err = store.Open(t.Context(), f.path, store.DefaultOptions(serverReadClock))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.db.ExecContext(t.Context(), `DELETE FROM keys WHERE fingerprint='bench'`); err != nil {
			t.Fatal(err)
		}
		f.svc = newServerBenchService(t, f.state, f.db)
	case "after_commit":
		if _, err = f.db.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`); err != nil {
			t.Fatal(err)
		}
	}
}

func listCostReader(t *testing.T, svc **service.Service, kind, mode string) listCostRead {
	t.Helper()
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	return listCostRead{kind + "_" + mode, func() (any, error) {
		switch kind {
		case "repo_list":
			c, e := (*svc).PrepareRepoList(t.Context(), who, apicontract.RepoListArgs{})
			return serverBenchCall(t.Context(), c, e)
		case "run_list", "run_list_failed":
			args := apicontract.RunListArgs{Limit: 50}
			if kind == "run_list_failed" {
				args.Status = "failed"
			}
			c, e := (*svc).PrepareRunList(t.Context(), who, args)
			return serverBenchCall(t.Context(), c, e)
		default:
			c, e := (*svc).PrepareIssueList(t.Context(), who, apicontract.IssueListArgs{Limit: 50, View: "closed"})
			return serverBenchCall(t.Context(), c, e)
		}
	}}
}

func marshalListCostRead(t *testing.T, r listCostRead) []byte {
	t.Helper()
	value, err := r.read()
	if err != nil {
		t.Fatal(r.name, err)
	}
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func checkListCostAnswer(t *testing.T, r listCostRead) {
	t.Helper()
	var page map[string]json.RawMessage
	if err := json.Unmarshal(marshalListCostRead(t, r), &page); err != nil {
		t.Fatal(err)
	}
	field, want := "runs", 50
	switch {
	case strings.HasPrefix(r.name, "repo_list_"):
		field, want = "repositories", 19
	case strings.HasPrefix(r.name, "issue_closed_"):
		field = "issues"
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(page[field], &rows); err != nil || len(rows) != want {
		t.Fatal(r.name, len(rows), err)
	}
}
