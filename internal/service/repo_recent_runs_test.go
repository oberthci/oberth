package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const hiddenRepository = "hidden/team/secret"

// TestRepoListReadsEveryStripInOneStoreCall: the repository list carries each
// visible repository's last runs from one store read, however many repositories
// it shows, and a caller sees only the runs the run list would show it.
func TestRepoListReadsEveryStripInOneStoreCall(t *testing.T) {
	f := setup(t)
	names, widget := seedStrips(f)
	page := listRepos(t, f, workerCaller(), true)
	if f.store.Calls()["RecentRuns"] != 1 || f.store.Calls()["Runs"] != 1 || len(page.Repositories) != len(names) {
		t.Fatal("repository strips not read in one store call", f.store.Calls(), len(page.Repositories))
	}
	strips := map[string][]stateport.RunMark{}
	for _, r := range page.Repositories {
		strips[r.Repo] = r.RecentRuns
	}
	checkStrip(t, strips[repository], widget[3:])
	if one := strips[names[1]]; len(one) != 0 {
		t.Fatal("single run strip wrong", one)
	}
	if _, listed := strips[hiddenRepository]; listed || strips[names[2]] == nil || len(strips[names[2]]) != 0 {
		t.Fatal("hidden repository listed or a repository without runs lacks its empty strip", strips)
	}
	if wire := repoJSON(t, page, names[2]); !strings.Contains(wire, `"recent_runs":[]`) {
		t.Fatal("empty strip not sent", wire)
	}
}

// repoJSON is one repository of a page as the server sends it.
func repoJSON(t *testing.T, page apicontract.RepoPage, name string) string {
	t.Helper()
	for _, r := range page.Repositories {
		if r.Repo == name {
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
	}
	t.Fatal("repository absent", name)
	return ""
}

// TestRepoListStripOnlyWhenAsked: a plain repository list reads no strip, and
// an unscoped caller sees the strip of a repository the worker cannot see.
func TestRepoListStripOnlyWhenAsked(t *testing.T) {
	f := setup(t)
	seedStrips(f)
	if page := listRepos(t, f, workerCaller(), false); f.store.Calls()["RecentRuns"] != 0 || strings.Contains(repoJSON(t, page, repository), "recent_runs") {
		t.Fatal("strip read or sent although not asked for", f.store.Calls(), page.Repositories[0])
	}
	seen := 0
	for _, r := range listRepos(t, f, apicontract.Caller{Actor: admin()}, true).Repositories {
		if r.Repo == hiddenRepository {
			seen++
			if len(r.RecentRuns) != stateport.RecentRunLimit {
				t.Fatal("unscoped caller lost a repository strip", r.RecentRuns)
			}
		}
	}
	if seen != 1 {
		t.Fatal("unscoped caller did not see the repository hidden from the worker", seen)
	}
}

// seedStrips registers twelve visible repositories and one the worker cannot
// see; the widget repository gets three runs more than a strip holds.
func seedStrips(f *fixture) ([]string, []stateport.RunMark) {
	names := []string{repository}
	for i := range 11 {
		names = append(names, fmt.Sprintf("origin/team/repo%02d", i))
		f.store.native.SeedRepository(stateport.Repository{ID: int64(i + 2), Upstream: "origin", Name: fmt.Sprintf("repo%02d", i), Canonical: names[i+1]})
	}
	f.store.native.SeedRepository(stateport.Repository{ID: 99, Upstream: "hidden", Name: "secret", Canonical: hiddenRepository})
	statuses := []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunRunning, stepmodel.RunQueued, stepmodel.RunCancelled}
	var widget []stateport.RunMark
	for i := range stateport.RecentRunLimit + 3 {
		m := stateport.RunMark{ID: fmt.Sprintf("%032x", i+1), Ref: "refs/heads/main", Status: statuses[i%len(statuses)], CreatedAt: at().Add(time.Duration(i) * time.Minute)}
		widget = append(widget, m)
		f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: m.ID, Repo: repository, Ref: m.Ref, Status: m.Status, CreatedAt: m.CreatedAt}})
		f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", 1000+i), Repo: hiddenRepository, Ref: "refs/heads/main", Status: stepmodel.RunFailed, CreatedAt: at()}})
	}
	f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", 500), Repo: names[1], Ref: "refs/heads/fix", Status: stepmodel.RunFailed, CreatedAt: at()}})
	return names, widget
}

func listRepos(t *testing.T, f *fixture, c apicontract.Caller, recent bool) apicontract.RepoPage {
	t.Helper()
	call, err := f.s.PrepareRepoList(t.Context(), c, apicontract.RepoListArgs{RecentRuns: recent})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func checkStrip(t *testing.T, got, want []stateport.RunMark) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatal("strip not bounded", len(got))
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].Status != want[i].Status || got[i].Ref != want[i].Ref || !got[i].CreatedAt.Equal(want[i].CreatedAt) {
			t.Fatal("strip not oldest first or changed", i, got[i], want[i])
		}
	}
}

func TestRepoLatestRunUsesDefaultBranchAndKeepsAllRefBars(t *testing.T) {
	f := setup(t)
	f.git.Refs = []gitport.Ref{{Name: "refs/heads/main"}, {Name: "refs/heads/feature"}}
	for i, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed} {
		ref := "refs/heads/main"
		if i == 1 {
			ref = "refs/heads/feature"
		}
		f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", i+1), Repo: repository, Ref: ref, Status: status, CreatedAt: at().Add(time.Duration(i) * time.Minute)}})
	}
	page := listRepos(t, f, workerCaller(), true)
	repo := page.Repositories[0]
	if repo.BranchCount == nil || *repo.BranchCount != 2 {
		t.Fatal("healthy fixture lost its synced branches", repo.BranchCount)
	}
	if repo.LatestRun == nil || repo.LatestRun.Ref != repo.DefaultBranch || repo.LatestRun.Status != stepmodel.RunPassed {
		t.Fatalf("feature failure changed default-branch health: %+v", repo.LatestRun)
	}
	if len(repo.RecentRuns) != 1 || repo.RecentRuns[0].ID != repo.LatestRun.ID || repo.RecentRuns[0].Status != stepmodel.RunPassed {
		t.Fatal("default-branch bars disagree with latest", repo.RecentRuns)
	}
}

// Summary qualification fixtures use topic as their repository's default.
func repoDefaultTopic(f *fixture) {
	f.source.Default = func(context.Context, string) (string, error) { return "refs/heads/topic", nil }
}

func TestRepoDefaultBranchMissingRunFacts(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprint(unknown), func(t *testing.T) {
			f := setup(t)
			f.git.Refs = []gitport.Ref{{Name: "refs/heads/main"}, {Name: "refs/heads/feature"}}
			ref := "refs/heads/feature"
			if unknown {
				ref = "refs/heads/main"
				f.source.Default = func(context.Context, string) (string, error) { return "", fixtureProblem() }
			}
			f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", 1), Repo: repository, Ref: ref, Status: stepmodel.RunPassed, CreatedAt: at()}})
			repo := listRepos(t, f, workerCaller(), true).Repositories[0]
			if repo.LatestRun != nil || len(repo.RecentRuns) != 0 || (repo.DefaultBranch == "") != unknown {
				t.Fatalf("default selection must distinguish unknown from no default run: %+v", repo)
			}
		})
	}
}

// A run may finish between the latest-cell and strip reads; both displays use
// the same already selected snapshot for that run.
func TestRepoLastBarKeepsLatestSnapshotWhenRunFinishes(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Ref = "refs/heads/main"
	f.store.native.SeedRun(r)
	r, err := f.store.native.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.store.RunStore = finishingRecentStore{RunStore: f.store.native, finish: func() {
		r.Status = stepmodel.RunPassed
		f.store.native.SeedRun(r)
	}}
	repo := listRepos(t, f, workerCaller(), true).Repositories[0]
	if repo.LatestRun == nil || len(repo.RecentRuns) != 1 || repo.RecentRuns[0].ID != repo.LatestRun.ID || repo.RecentRuns[0].Status != repo.LatestRun.Status {
		t.Fatalf("latest cell and final bar use different snapshots: %+v %+v", repo.LatestRun, repo.RecentRuns)
	}
}

type finishingRecentStore struct {
	service.RunStore
	finish func()
}

func (s finishingRecentStore) RecentRuns(ctx context.Context, scope map[string]stateport.RunHistory) (map[string][]stateport.RunMark, error) {
	s.finish()
	return s.RunStore.RecentRuns(ctx, scope)
}
