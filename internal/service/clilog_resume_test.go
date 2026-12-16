package service_test

import (
	"context"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSupersededNextNamesNewerRunAcrossReads(t *testing.T) {
	for _, resumed := range []bool{false, true} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		nextSnapshot(&r)
		r.Sequence = 1
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		f.store.native.SeedRun(r)
		newer := r
		newer.ID, newer.Sequence, newer.Status = resumedID, 2, stepmodel.RunQueued
		if resumed {
			newer.Origin.ResumedFrom = r.ID
		}
		f.store.native.SeedRun(newer)
		// Newer work elsewhere cannot replace this branch's target.
		other := newer
		other.ID, other.Sequence, other.Ref = "unrelated", 3, "refs/heads/other"
		f.store.native.SeedRun(other)
		get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		list, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: r.Repo, Ref: r.Ref, Status: stepmodel.RunFailed})
		if err != nil || len(list.Runs) != 1 {
			t.Fatal(list, err)
		}
		wait := waitRun(t, f, apicontract.WaitArgs{ID: r.ID})
		for _, v := range []stepmodel.RunSummary{get.RunSummary, list.Runs[0].RunSummary, wait} {
			requireNextAdvice(t, v, "oberth run get "+newer.ID+" # newer run")
		}
		checkSupersededWires(t, f, r, newer.ID)
		f.c.Git = resumeGit{f.c.Git, true}
		spy := &resumeStarterSpy{Starter: f.c.Starter}
		f.c.Starter = spy
		f.restart(t)
		call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: head})
		if err == nil {
			_, err = call(t.Context())
		}
		if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition || !strings.Contains(err.Error(), newer.ID) || spy.calls != 0 {
			t.Fatal("stale resume did not name newer run", err, spy.calls)
		}
	}
}

func TestDefaultBranchNextNeverSuggestsResume(t *testing.T) {
	for _, renamed := range []bool{false, true} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		nextSnapshot(&r)
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		if renamed {
			f.source.Default = func(context.Context, string) (string, error) { return r.Ref, nil }
		} else {
			r.Ref = "refs/heads/main"
		}
		f.store.native.SeedRun(r)
		for _, v := range readNextViewsAs(t, f, r, admin()) {
			if strings.Contains(nextTestText(v.Next), "run_resume") {
				t.Fatal(nextTestText(v.Next))
			}
		}
		call, err := f.s.PrepareRunResume(t.Context(), adminCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: head})
		if err == nil {
			_, err = call(t.Context())
		}
		if err == nil || !strings.Contains(err.Error(), "default branch cannot resume") {
			t.Fatal(err)
		}
	}
}

func TestSupersededNextUsesRealStoreLatestBranchRule(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, r)
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}}}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build", Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}}); err != nil {
		t.Fatal(err)
	}
	b := batch(t)
	b.ReceiveID, b.Runs[0].Request.ReceiveID = "successor", "successor"
	b.Runs[0].Prepared = landedAdmission(t, resumedID, b.Runs[0].Request)
	if _, err = db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth run get "+resumedID+" # newer run")
}

func checkSupersededWires(t *testing.T, f *fixture, r stateport.Run, newer string) {
	t.Helper()
	server := serviceHTTPServer(t, f, apifake.NewAuth(apicontract.Caller{Actor: caller(), CredentialID: "credential"}))
	for _, tc := range []struct{ path, tool, args string }{
		{"/api/runs/" + r.ID, "run_get", `{"id":"` + r.ID + `"}`},
		{"/api/runs?status=failed", "run_list", `{"status":"failed"}`},
	} {
		rest := scopedHTTPRequest(server, "GET", tc.path, "")
		mcp := scopedMCPRequest(server, tc.tool, tc.args)
		for _, wire := range []string{rest.Body.String(), mcp.Body.String()} {
			if !strings.Contains(wire, `"name":"run_get"`) || !strings.Contains(wire, `"id":"`+newer+`"`) || !strings.Contains(wire, `"message":"newer run"`) || strings.Contains(wire, "# run_resume "+r.ID) {
				t.Fatal(tc.tool, wire)
			}
		}
	}
}

func TestSupersededResumeRefusalNamesNewerRun(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Sequence = 1
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	f.store.native.SeedRun(r)
	newer := r
	newer.ID, newer.Sequence, newer.Status = resumedID, 2, stepmodel.RunQueued
	newer.Origin.ResumedFrom = r.ID
	f.store.native.SeedRun(newer)
	f.c.Git = resumeGit{f.c.Git, true}
	spy := &resumeStarterSpy{Starter: f.c.Starter}
	f.c.Starter = spy
	f.restart(t)
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: head})
	if err == nil {
		_, err = call(t.Context())
	}
	if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition || !strings.Contains(err.Error(), newer.ID) || spy.calls != 0 {
		t.Fatal("stale resume did not name newer run", err, spy.calls)
	}
	server := serviceHTTPServer(t, f, apifake.NewAuth(apicontract.Caller{Actor: caller(), CredentialID: "credential"}))
	wire := scopedMCPRequest(server, "run_resume", `{"id":"`+r.ID+`","commit":"`+head+`"}`)
	if !strings.Contains(wire.Body.String(), newer.ID) || !strings.Contains(wire.Body.String(), "invalid_transition") {
		t.Fatal(wire.Body.String())
	}
}
