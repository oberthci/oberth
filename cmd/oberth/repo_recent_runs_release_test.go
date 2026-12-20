package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

// TestRepoListKeepsReleaseMarksAndReasons compares the list with the v0.30.72
// answers, including each input to the browser's mark and strip titles.
func TestRepoListKeepsReleaseMarksAndReasons(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := store.Create(t.Context(), path, store.DefaultOptions(serverReadClock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db := openServerReads(t, path)
	t.Cleanup(func() { _ = db.Close() })
	want := seedReleaseRepoList(t, db)
	svc := newServerBenchService(t, s, db)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	for _, recent := range []bool{true, false} {
		t.Run(fmt.Sprint(recent), func(t *testing.T) {
			call, err := svc.PrepareRepoList(t.Context(), caller, apicontract.RepoListArgs{RecentRuns: recent})
			if err != nil {
				t.Fatal(err)
			}
			page, err := call(t.Context())
			if err != nil || len(page.Repositories) != len(want) {
				t.Fatal(len(page.Repositories), err)
			}
			for _, repo := range page.Repositories {
				checkReleaseRepoRunFacts(t, repo, want, recent)
			}
			wire, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("repo list JSON %s", wire)
		})
	}
}

func checkReleaseRepoRunFacts(t *testing.T, repo apicontract.Repository, want map[string]apicontract.Repository, recent bool) {
	t.Helper()
	previous, known := want[repo.Repo]
	if !recent {
		previous.RecentRuns = nil
	}
	if !known || repo.DisplayReason != previous.DisplayReason || !reflect.DeepEqual(repo.RecentRuns, previous.RecentRuns) {
		t.Fatalf("%s: reason %q, marks %+v; release reason %q, marks %+v", repo.Repo,
			repo.DisplayReason, repo.RecentRuns, previous.DisplayReason, previous.RecentRuns)
	}
}

func seedReleaseRepoList(t *testing.T, db *sql.DB) map[string]apicontract.Repository {
	t.Helper()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	for i, name := range []string{"widget", "quiet", "empty"} {
		exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i+1, "team/"+name, "origin/team/"+name)
	}
	old, yesterday := serverReadClock().AddDate(0, 0, -10), serverReadClock().AddDate(0, 0, -1)
	main := stateport.RunMark{ID: "main", Status: stepmodel.RunPassed, Ref: "refs/heads/main", CreatedAt: old}
	quiet := stateport.RunMark{ID: "quiet", Status: stepmodel.RunPassed, Ref: "refs/heads/main", CreatedAt: old}
	branch := stateport.RunMark{ID: "branch", Status: stepmodel.RunFailed, Ref: "refs/heads/fix", CreatedAt: yesterday}
	tag := stateport.RunMark{ID: "tag", Status: stepmodel.RunPassed, Ref: "refs/tags/example", CreatedAt: yesterday.Add(time.Hour), DisplayReason: admissioncontract.CredentialUnverifiedReason}
	tag.Origin.Trigger = model.TriggerTag
	scheduled := stateport.RunMark{ID: "scheduled", Status: stepmodel.RunPassed, Ref: "refs/heads/nightly", CreatedAt: yesterday.Add(2 * time.Hour), DisplayReason: admissioncontract.CredentialWithheldReason}
	scheduled.Origin.Trigger, scheduled.Origin.ScheduleEntry = model.TriggerSchedule, "nightly"
	resumed := stateport.RunMark{ID: "resumed", Status: stepmodel.RunPassed, Ref: branch.Ref, CreatedAt: yesterday.Add(3 * time.Hour)}
	resumed.Origin.ResumedFrom, resumed.Origin.Assisted = branch.ID, true
	for _, row := range []struct {
		repo    int
		name    string
		mark    stateport.RunMark
		storage string
		release bool
	}{
		{1, "widget", main, "?", false},
		{2, "quiet", quiet, "CAST(? AS BLOB)", false},
		{1, "widget", branch, "?", false},
		{1, "widget", tag, "jsonb(?)", true},
		{1, "widget", scheduled, "CAST(? AS BLOB)", false},
		{1, "widget", resumed, "?", false},
	} {
		m := row.mark
		summary := serverReadEncode(stepmodel.RunSummary{ID: m.ID, Repo: "origin/team/" + row.name, Status: m.Status, Ref: m.Ref, CreatedAt: m.CreatedAt})
		admission := serverReadEncode(map[string]any{"plan": admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{CredentialReason: m.DisplayReason}}}})
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
VALUES(?,?,?,?,?,?,?,`+row.storage+`,0,1,0)`, m.ID, row.repo, m.Ref, m.Status, row.release, serverReadEncode(m.Origin), summary, admission)
	}
	resumed.DisplayReason = "resumed; not evidence"
	return map[string]apicontract.Repository{
		"origin/team/widget": {RecentRuns: []stateport.RunMark{main, branch, tag, scheduled, resumed}},
		"origin/team/quiet":  {RecentRuns: []stateport.RunMark{quiet}, DisplayReason: "default branch idle 7d"},
		"origin/team/empty":  {RecentRuns: []stateport.RunMark{}, DisplayReason: "no default branch run"},
	}
}
