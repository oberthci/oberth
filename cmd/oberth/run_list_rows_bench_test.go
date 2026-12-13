package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// The retained set has 1,240 runs across 19 repositories, a 30 KB admission
// with 111 plan entries, shared export evidence, and a 2 KB summary.
func BenchmarkRunListRows(b *testing.B) {
	for _, transport := range []string{"service", "http"} {
		for _, limit := range []int{50, 100} {
			for _, cold := range []bool{true, false} {
				b.Run(fmt.Sprintf("%s/%d/cold=%t", transport, limit, cold), func(b *testing.B) {
					benchmarkRunListRows(b, transport, limit, cold)
				})
			}
		}
	}
}

func benchmarkRunListRows(b *testing.B, transport string, limit int, cold bool) {
	s, db, meter := runRowsFixture(b)
	exec := func(q string, args ...any) {
		if _, err := db.ExecContext(b.Context(), q, args...); err != nil {
			b.Fatal(err)
		}
	}
	svc := newServerBenchService(b, s, db)
	who := apicontract.Caller{CredentialID: "bench", Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	registry, err := api.Builtin(svc.Bindings())
	if err != nil {
		b.Fatal(err)
	}
	server, err := api.New(api.Config{Observations: svc, Auth: apifake.NewAuth(who), Registry: registry, Views: svc.Views(), Runtime: apifake.NewClock().Runtime(), Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(server.BeginDrain)
	read := func() {
		if transport == "http" {
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/runs?limit=%d", limit), nil)
			req.Header.Set("Authorization", "Bearer valid")
			w := httptest.NewRecorder()
			server.Handler().ServeHTTP(w, req)
			if w.Code != 200 {
				b.Fatal(w.Code, w.Body.String())
			}
			return
		}
		call, err := svc.PrepareRunList(b.Context(), who, apicontract.RunListArgs{Limit: limit})
		if err != nil {
			b.Fatal(err)
		}
		page, err := call(b.Context())
		if err != nil || len(page.Runs) != limit {
			b.Fatal(len(page.Runs), err)
		}
		if _, err = json.Marshal(page); err != nil {
			b.Fatal(err)
		}
	}
	read()
	start := meter.Load()
	b.ReportAllocs()
	profile := pprof.WithLabels(b.Context(), pprof.Labels("case", fmt.Sprintf("%s-%d-cold=%t", transport, limit, cold)))
	noise := pprof.WithLabels(profile, pprof.Labels("case", "noise"))
	pprof.SetGoroutineLabels(profile)
	defer pprof.SetGoroutineLabels(b.Context())
	b.ResetTimer()
	for b.Loop() {
		if cold {
			b.StopTimer()
			pprof.SetGoroutineLabels(noise)
			exec(`UPDATE issues SET revision=revision+1,value=json_set(value,'$.body',CAST(revision AS TEXT)) WHERE id=1`)
			pprof.SetGoroutineLabels(profile)
			b.StartTimer()
		}
		read()
	}
	b.ReportMetric(float64(meter.Load()-start)/float64(b.N), "SQL/op")
}

func runRowsFixture(b testing.TB) (*store.Store, *sql.DB, *atomic.Int64) {
	b.Helper()
	s, db, _, meter := serverReadFixture(b)
	exec := func(q string, args ...any) {
		if _, err := db.ExecContext(b.Context(), q, args...); err != nil {
			b.Fatal(err)
		}
	}
	exec(`DELETE FROM assist_cycles; DELETE FROM native_steps; DELETE FROM events; DELETE FROM runs WHERE sequence>1240`)
	admission := runRowsAdmission(b, s, db)
	exec(`DELETE FROM runs WHERE sequence=1`)
	exec(`UPDATE runs SET repo_id=1+(sequence%19),ref='refs/heads/topic',status='passed',origin='{"actor":"worker","trigger":"branch"}',summary=json_set(summary,'$.repo',(SELECT canonical FROM repositories WHERE id=1+(runs.sequence%19)),'$.ref','refs/heads/topic','$.status','passed','$.detail',?,'$.object_sha',?,'$.commit_sha',?)`, strings.Repeat("d", 2048), strings.Repeat("a", 40), strings.Repeat("a", 40))
	exec(`DELETE FROM repositories WHERE id>19`)
	exec(`UPDATE runs SET admission=CAST(? AS BLOB)`, admission)
	b.Logf("admission=%d bytes", len(admission))
	return s, db, meter
}

func BenchmarkRunRowsNeighbours(b *testing.B) {
	s, db, id, meter := serverReadFixture(b)
	svc := newServerBenchService(b, s, db)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	for _, name := range []string{"repository", "issues", "workspace", "run"} {
		b.Run(name, func(b *testing.B) {
			benchmarkServerJSON(b, meter, func() (any, error) {
				switch name {
				case "repository":
					call, err := svc.PrepareRepoList(b.Context(), who, apicontract.RepoListArgs{})
					return serverBenchCall(b.Context(), call, err)
				case "issues", "workspace":
					call, err := svc.PrepareIssueList(b.Context(), who, apicontract.IssueListArgs{Workspace: name == "workspace", Limit: 20})
					return serverBenchCall(b.Context(), call, err)
				default:
					call, err := svc.PrepareRunGet(b.Context(), who, apicontract.RunGetArgs{ID: id})
					return serverBenchCall(b.Context(), call, err)
				}
			})
		})
	}
}

// Use the migration admission and the real acceptance codec: large Workflow
// and export evidence live in payloads, with 41 bindings and 111 plan entries
// in the row. This is the same shape as the store's admission cost fixture.
func runRowsAdmission(b testing.TB, s *store.Store, db *sql.DB) []byte {
	b.Helper()
	raw, err := os.ReadFile("../../internal/store/testdata/migrations/schema17.json")
	if err != nil {
		b.Fatal(err)
	}
	var fixture struct{ Run stateport.Run }
	if err = json.Unmarshal(raw, &fixture); err != nil {
		b.Fatal(err)
	}
	view := fixture.Run.Admission
	view.RunID = "rows-admission"
	view.Workflow.Annotations = map[string]string{"fixture": strings.Repeat("w", 128<<10)}
	binding := view.SourceBindings[0]
	binding.Export.DefaultBranch = sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: view.ObjectSHA, CommitSHA: view.CommitSHA}
	binding.Export.Tags = nil
	for i := range 80 {
		binding.Export.Tags = append(binding.Export.Tags, sourcecontract.Ref{Name: fmt.Sprintf("refs/tags/release-%03d", i), ObjectSHA: view.ObjectSHA, CommitSHA: view.CommitSHA})
	}
	view.SourceBindings = nil
	for i := range 41 {
		binding.Template = fmt.Sprintf("step-%02d", i)
		view.SourceBindings = append(view.SourceBindings, binding)
	}
	view.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", Name: "build", CredentialReason: "credentials withheld"}}
	for i := range 110 {
		view.Plan.Entries = append(view.Plan.Entries, admissioncontract.PlanEntry{Path: fmt.Sprintf("test-%02d", i), Name: fmt.Sprintf("test %02d", i), SourceScope: "main", CredentialIntent: true, HoldEligible: true, HoldArmed: true})
	}
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		b.Fatal(err)
	}
	request := model.CIRequest{Repo: view.Repository, Ref: view.Ref, ObjectSHA: view.ObjectSHA, CommitSHA: &view.CommitSHA, Actor: actor.Actor{Identity: "worker", AuthMethod: "key"}, Trigger: view.Trigger}
	_, err = s.AcceptBatch(b.Context(), stateport.BatchAcceptance{ReceiveID: "rows-admission", Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: prepared}}})
	if err != nil {
		b.Fatal(err)
	}
	var body []byte
	if err = db.QueryRowContext(b.Context(), `SELECT admission FROM runs WHERE id='rows-admission'`).Scan(&body); err != nil {
		b.Fatal(err)
	}

	if len(body) < 29000 || len(body) > 34000 {
		b.Fatalf("admission=%d bytes", len(body))
	}
	return body
}

// One sweep exceeds the entity working set: 13 history pages plus 19 narrow
// first pages. Invalidation keeps the original and new paths equally cold.
func BenchmarkRunRowsPaging(b *testing.B) {
	s, db, meter := runRowsFixture(b)
	repos := make([]string, 0, 19)
	for i := 1; i <= 19; i++ {
		name := fmt.Sprintf("origin/team/repo%d", i)
		if i == 1 {
			name = "origin/team/repo"
		}
		repos = append(repos, name)
	}

	runRowsPagingSweep(b, s, repos)
	start := meter.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		if _, err := db.ExecContext(b.Context(), `UPDATE issues SET revision=revision+1 WHERE id=1`); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if pages := runRowsPagingSweep(b, s, repos); pages != 32 {
			b.Fatal("paging fixture", pages)
		}
	}
	b.ReportMetric(float64(meter.Load()-start)/float64(b.N), "SQL/op")
}

func runRowsPagingSweep(b testing.TB, s *store.Store, repos []string) int {
	pages := 0
	f := stateport.RunFilter{Limit: 100}
	for {
		rows, err := s.Runs(b.Context(), f)
		if err != nil {
			b.Fatal(err)
		}
		pages++
		if len(rows) < 100 {
			break
		}
		f.Before = rows[len(rows)-1].Sequence
	}
	for _, repo := range repos {
		if _, err := s.Runs(b.Context(), stateport.RunFilter{Repositories: []string{repo}, Limit: 100}); err != nil {
			b.Fatal(err)
		}
		pages++
	}
	return pages
}
