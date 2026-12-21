package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/store"
)

type listCostRead struct {
	name string
	read func() (any, error)
}

// External paired rounds judge timings; this test asserts only complete answers.
func TestListCostTiming(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := store.Create(t.Context(), path, store.DefaultOptions(serverReadClock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db := openServerReads(t, path)
	t.Cleanup(func() { _ = db.Close() })
	body, err := os.ReadFile("../../internal/store/testdata/list-cost.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), string(body)); err != nil {
		t.Fatal(err)
	}
	svc := newServerBenchService(t, s, db)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	reads := []listCostRead{
		{"repo_list_after_commit", func() (any, error) {
			c, e := svc.PrepareRepoList(t.Context(), who, apicontract.RepoListArgs{})
			return serverBenchCall(t.Context(), c, e)
		}},
		{"run_list_after_commit", func() (any, error) {
			c, e := svc.PrepareRunList(t.Context(), who, apicontract.RunListArgs{Limit: 50})
			return serverBenchCall(t.Context(), c, e)
		}},
		{"run_list_failed_cached", func() (any, error) {
			c, e := svc.PrepareRunList(t.Context(), who, apicontract.RunListArgs{Limit: 50, Status: "failed"})
			return serverBenchCall(t.Context(), c, e)
		}},
		{"issue_closed_after_commit", func() (any, error) {
			c, e := svc.PrepareIssueList(t.Context(), who, apicontract.IssueListArgs{Limit: 50, View: "closed"})
			return serverBenchCall(t.Context(), c, e)
		}},
	}
	count := 1
	if os.Getenv("LIST_COST_TIMING") != "" {
		count = 20
	}
	samples := map[string][]float64{}
	for _, r := range reads {
		checkListCostAnswer(t, r)
		for range count {
			if r.name != "run_list_failed_cached" {
				if _, e := db.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`); e != nil {
					t.Fatal(e)
				}
			}
			start := time.Now() //nolint:forbidigo // Diagnostic timing, no wall-time assertion.
			marshalListCostRead(t, r)
			samples[r.name] = append(samples[r.name], float64(time.Since(start))/1e6) //nolint:forbidigo // The external paired judge owns the limit.
		}
	}
	encoded, err := json.Marshal(samples)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("LIST_COST_SAMPLES %s", encoded)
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
	switch r.name {
	case "repo_list_after_commit":
		field, want = "repositories", 1
	case "issue_closed_after_commit":
		field = "issues"
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(page[field], &rows); err != nil || len(rows) != want {
		t.Fatal(r.name, len(rows), err)
	}
}
