package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testdb"
)

const landingDefault = "refs/heads/main"

func TestRepoListUsesDeliveredLandingForDefaultBranch(t *testing.T) {
	f := setup(t)
	var reads atomic.Int64
	options := testdb.Options(f.c.Now)
	options.ReadStatement = func() { reads.Add(1) }
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "state.sqlite"), options)
	repoLandingOK(t, err)
	t.Cleanup(func() { repoLandingOK(t, db.Close()) })
	landedRepository(t, db)
	action := stateport.Action{Actor: admin().Identity}
	for i := 1; i < 50; i++ {
		_, err := db.RegisterRepository(t.Context(), action, fmt.Sprintf("origin/team/repo-%02d", i))
		repoLandingOK(t, err)
	}
	f.git.Refs = []gitport.Ref{{Name: landingDefault}}
	useNoticeStore(t, f, db)
	server := serviceHTTPServer(t, f, apifake.NewAuth(apicontract.Caller{Actor: admin(), CredentialID: "credential"}))

	topic := repoLandingRun(t, db, repoLandingRunInput{"refs/heads/topic", 1, stepmodel.RunPassed})
	f.offset.Store(int64(time.Second))
	red := repoLandingRun(t, db, repoLandingRunInput{landingDefault, 2, stepmodel.RunFailed})
	f.offset.Store(int64(time.Second + time.Nanosecond))
	pending := repoLandingPublication(t, db, topic, landingDefault)
	wrongRef := repoLandingPublication(t, db, topic, "refs/heads/stable")
	repoLandingOK(t, db.SettlePublication(t.Context(), action, stateport.PublicationResult{ID: wrongRef.ID, Attempt: 1, Delivered: true}))

	rest := func() (int64, apicontract.Repository) {
		t.Helper()
		reads.Store(0)
		w := scopedHTTPRequest(server, "GET", "/api/repos?recent_runs=true&archived=include", "")
		count := reads.Load()
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return count, repoLandingRow(t, w.Body.String())
	}

	before, row := rest()
	checkRepoLanding(t, row, red, "default branch failed")
	repoLandingOK(t, db.SettlePublication(t.Context(), action, stateport.PublicationResult{ID: pending.ID, Attempt: 1, Delivered: true}))
	after, row := rest()
	t.Logf("50 repositories, SQLite reader statements before delivery: %d, after delivery: %d", before, after)
	// A newly selected delivered run validates row inputs and projects its one
	// cache miss. Further reads reuse that projection in the same generation.
	if after > before+1 {
		t.Fatalf("delivery exceeded one projection miss: %d -> %d", before, after)
	}
	if warm, _ := rest(); warm > before {
		t.Fatalf("cached delivery repeated its projection: %d -> %d", before, warm)
	}
	checkRepoLanding(t, row, topic, "")
	mcp := scopedMCPRequest(server, "repo_list", `{}`)
	if mcp.Code != 200 {
		t.Fatal(mcp.Code, mcp.Body.String())
	}
	checkRepoLanding(t, repoLandingRow(t, scopeMCPBody(t, mcp)), topic, "")

	f.offset.Store(int64(2 * time.Second))
	later := repoLandingRun(t, db, repoLandingRunInput{landingDefault, 3, stepmodel.RunFailed})
	_, row = rest()
	checkRepoLanding(t, row, later, "default branch failed")

	f.source.Default = func(context.Context, string) (string, error) { return wrongRef.Ref, nil }
	_, row = rest()
	checkRepoLanding(t, row, topic, "")
}

func repoLandingOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type repoLandingRunInput struct {
	ref    string
	number int
	status stepmodel.RunStatus
}

func repoLandingRun(t *testing.T, db *store.Store, input repoLandingRunInput) stateport.Run {
	t.Helper()
	id := fmt.Sprintf("%032x", input.number)
	b := batch(t)
	b.ReceiveID = "receive-" + id
	item := &b.Runs[0]
	item.Request.ReceiveID, item.Request.Ref = b.ReceiveID, input.ref
	item.Prepared = landedAdmission(t, id, item.Request)
	item.Actions, item.Events = nil, nil
	result, err := db.AcceptBatch(t.Context(), b)
	repoLandingOK(t, err)
	r := result.Runs[0]
	err = db.Finish(t.Context(), stateport.Action{Actor: r.Origin.Actor}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: input.status})
	repoLandingOK(t, err)
	r.Status = input.status
	return r
}

func repoLandingPublication(t *testing.T, db *store.Store, run stateport.Run, target string) model.Publication {
	t.Helper()
	id := "landing:" + target
	a := stateport.Action{Actor: admin().Identity}
	p := model.Promotion{ID: id, Repo: run.Repo, Caller: admin(), Actor: a.Actor, SourceRunID: run.ID, ResultSHA: run.ObjectSHA, TargetRef: target}
	repoLandingOK(t, db.PreparePromotion(t.Context(), a, p))
	d := model.Publication{ID: "publication:" + id, Repo: run.Repo, Ref: target, RunID: run.ID, PromotionID: id, ObjectSHA: run.ObjectSHA, CommitSHA: run.CommitSHA, Actor: a.Actor}
	update := stateport.PromotionUpdate{ID: id, Revision: 1, RunID: run.ID, Status: model.PromotionPassed, Publication: &stateport.PublicationIntent{Publication: d}}
	repoLandingOK(t, db.FinishPromotion(t.Context(), a, update))
	_, err := db.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: d.ID})
	repoLandingOK(t, err)
	return d
}

func repoLandingRow(t *testing.T, wire string) apicontract.Repository {
	t.Helper()
	var page apicontract.RepoPage
	repoLandingOK(t, json.Unmarshal([]byte(wire), &page))
	if len(page.Repositories) != 50 {
		t.Fatalf("want 50 repositories, got %d", len(page.Repositories))
	}
	for _, r := range page.Repositories {
		if r.Repo == repository {
			return r
		}
	}
	t.Fatal("repository missing")
	return apicontract.Repository{}
}

func checkRepoLanding(t *testing.T, row apicontract.Repository, run stateport.Run, reason string) {
	t.Helper()
	if latest := row.LatestRun; latest == nil || latest.ID != run.ID || latest.Status != run.Status ||
		latest.Ref != run.Ref || !latest.CreatedAt.Equal(run.CreatedAt) || row.DisplayReason != reason {
		t.Fatalf("want latest %s (%s) and reason %q, got %+v and %q", run.ID, run.Status, reason, row.LatestRun, row.DisplayReason)
	}
}
