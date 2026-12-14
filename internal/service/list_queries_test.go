package service_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryFilterReadsNoGitAndDetailReadsOnlySelectedRepository(t *testing.T) {
	f := setup(t)
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "other", Canonical: "origin/team/other"})
	var read []string
	f.c.Git = contracttest.GitFuncs{ListRefsFunc: func(_ context.Context, repo string) ([]gitport.Ref, error) {
		read = append(read, repo)
		return nil, nil
	}}
	f.source.Default = func(_ context.Context, repo string) (string, error) {
		read = append(read, repo)
		return "refs/heads/main", nil
	}
	f.restart(t)
	call, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{NamesOnly: true})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Repositories) != 2 || len(read) != 0 || f.store.Calls()["Runs"] != 0 {
		t.Fatal(page, read, err)
	}
	call, err = f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{Repo: repository})
	page, err = execute(t.Context(), call, err)
	if err != nil || len(page.Repositories) != 1 || len(read) != 2 || read[0] != repository || read[1] != repository {
		t.Fatal(page, read, err)
	}
}

func TestStoreCountsAllStatusesWithinCallerScope(t *testing.T) {
	t.Parallel()
	// Filter reads stay serial: the caller authority changes after the loop.
	p := people(t)
	seedListMeasurement(t, p)
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?),status=CASE sequence%5 WHEN 0 THEN 'queued' WHEN 1 THEN 'running' WHEN 2 THEN 'passed' WHEN 3 THEN 'failed' ELSE 'cancelled' END`, at().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	p.f.c.Runs = p.state
	p.f.c.Catalog = p.state
	p.f.restart(t)
	call, err := p.f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{})
	counts, err := execute(t.Context(), call, err)
	if err != nil || counts != (apicontract.RunCounts{Queued: 4000, Running: 4000, Passed: 4000, Failed: 4000, Cancelled: 4000}) {
		t.Fatal(counts, err)
	}
	for _, selected := range []string{"origin", "*", "origin,hidden", "", "hidden"} {
		call, err := p.f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Upstreams: &selected})
		got, err := execute(t.Context(), call, err)
		want := counts
		if selected == "" || selected == "hidden" {
			want = apicontract.RunCounts{}
		}
		if err != nil || got != want {
			t.Fatal("filtered store counts", selected, got, err)
		}
	}
	c := workerCaller()
	c.Actor.Scope = []string{repository}
	p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
	groupedCall, groupedErr := p.f.s.Views().Counts.Handler.Prepare(t.Context(), c, apicontract.UpstreamViewArgs{Since: at().Add(-time.Hour).Format(time.RFC3339), ByRepo: true, Upstreams: new("origin,hidden")})
	grouped, groupedErr := execute(t.Context(), groupedCall, groupedErr)
	assertRestrictedCounts(t, grouped, groupedErr)
	c.Actor.Scope = []string{"hidden"}
	p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
	call, err = p.f.s.Views().Counts.Handler.Prepare(t.Context(), c, apicontract.UpstreamViewArgs{})
	counts, err = execute(t.Context(), call, err)
	if err != nil || counts != (apicontract.RunCounts{}) {
		t.Fatal("hidden runs counted", counts, err)
	}
}

func TestArchiveFilterPrecedesRepositoryGitReads(t *testing.T) {
	f := setup(t)
	archived := "origin/team/archived"
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "archived", Canonical: archived, Archived: true})
	reads := make(chan string, 8)
	f.c.Git = contracttest.GitFuncs{ListRefsFunc: func(_ context.Context, repo string) ([]gitport.Ref, error) { reads <- repo; return nil, nil }}
	f.source.Default = func(_ context.Context, repo string) (string, error) { reads <- repo; return "refs/heads/main", nil }
	f.restart(t)
	for _, tc := range []struct{ mode, repo string }{{"", repository}, {"only", archived}} {
		call, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{Archived: tc.mode})
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Repositories) != 1 || page.Repositories[0].Repo != tc.repo {
			t.Fatal(page, err)
		}
		if len(reads) != 2 {
			t.Fatal("Git read excluded repositories", tc.mode, len(reads))
		}
		for range 2 {
			if got := <-reads; got != tc.repo {
				t.Fatal("Git read hidden repository", got)
			}
		}
	}
}

func assertRestrictedCounts(t *testing.T, counts apicontract.RunCounts, err error) {
	t.Helper()
	if err != nil || counts.Running != 1000 || counts.Repositories == nil || len(*counts.Repositories) != 1 || (*counts.Repositories)[0].Repo != repository || (*counts.Repositories)[0].Counts["running"] != 1000 {
		t.Fatal("real-store counts counts leaked outside restricted principal", counts, err)
	}
}
