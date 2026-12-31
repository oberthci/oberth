package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewRecordAcrossUplinks(t *testing.T) {
	p := people(t)
	useNoticeStore(t, p.f, p.state)
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Review", Repo: repository, Branch: "topic"})
	b := batch(t)
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	if _, err := p.f.s.Accept(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	reviewer := workerCaller()
	reviewer.Actor.Identity, reviewer.Actor.Fingerprint = "reader", "reader-key"
	p.f.store.Actors[reviewer.Actor.Fingerprint] = reviewer.Actor
	checkReviewRefusals(t, p, reviewer)
	args := map[string]any{"repo": repository, "sha": head, "run_id": runID, "verdict": "ok", "text": "Checked the scoped reads", "issue_id": issue.ID}
	raw := leaseMCPFor(t, p, reviewer).call("review_record", args)
	var review map[string]any
	if err := json.Unmarshal(raw, &review); err != nil || review["reviewer"] != "reader" || review["sha"] != head || review["run_id"] != runID {
		t.Fatal(string(raw), err)
	}
	if err := p.state.Close(); err != nil {
		t.Fatal(err)
	}
	p.state = openLandedStore(t, p.f, p.path)
	p.f.c.People.Issues = p.state
	useNoticeStore(t, p.f, p.state)
	checkReviewReads(t, p, issue.ID, args["text"].(string))
}

func checkReviewReads(t *testing.T, p *peopleFixture, id int64, note string) {
	t.Helper()
	var raw json.RawMessage
	m := newLeaseMCP(t, p)
	for tool, params := range map[string]any{"run_get": map[string]string{"id": runID}, "commit_status": map[string]string{"repo": repository, "ref": head}, "issue_get": map[string]int64{"id": id}} {
		var got struct{ Reviews []map[string]any }
		raw = m.call(tool, params)
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Reviews) != 1 || got.Reviews[0]["text"] != note || got.Reviews[0]["reviewer"] != "reader" {
			t.Fatal(tool, string(raw), err)
		}
	}
	events, err := p.state.Events(t.Context(), stateport.EventFilter{Actor: caller().Identity, Limit: 100})
	if err != nil || len(events.Events) == 0 || events.Events[len(events.Events)-1].Kind != "review.recorded" {
		t.Fatal(events, err)
	}
}

func checkReviewRefusals(t *testing.T, p *peopleFixture, reviewer apicontract.Caller) {
	t.Helper()
	q := apicontract.ReviewRecordArgs{Repo: repository, SHA: head, RunID: runID, Verdict: "ok", Text: "Checked"}
	c, err := p.f.s.PrepareReviewRecord(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), c, err)
	requireCode(t, err, publicerr.Forbidden)
	for name, edit := range map[string]func(*apicontract.ReviewRecordArgs){
		"prefix":  func(v *apicontract.ReviewRecordArgs) { v.RunID = v.RunID[:8] },
		"commit":  func(v *apicontract.ReviewRecordArgs) { v.SHA = strings.Repeat("b", 40) },
		"repo":    func(v *apicontract.ReviewRecordArgs) { v.Repo = "hidden/team/widget" },
		"issue":   func(v *apicontract.ReviewRecordArgs) { v.IssueID = new(int64(404)) },
		"verdict": func(v *apicontract.ReviewRecordArgs) { v.Verdict = "pass" },
		"text":    func(v *apicontract.ReviewRecordArgs) { v.Text = strings.Repeat("a", 241) },
	} {
		bad := q
		edit(&bad)
		call, e := p.f.s.PrepareReviewRecord(t.Context(), reviewer, bad)
		if _, e = execute(t.Context(), call, e); e == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestReviewRerunPreservesPushIdentity(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Sequence = 1
	f.store.native.SeedRun(r)
	r.ID, r.Origin.RerunOf, r.Origin.Actor, r.Sequence = "bbbbbbbb000000000000000000000002", runID, admin().Identity, 2
	f.store.native.SeedRun(r)
	q := apicontract.ReviewRecordArgs{Repo: repository, RunID: r.ID, SHA: head, Verdict: "changes", Text: "Check logs"}
	call, err := f.s.PrepareReviewRecord(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	for i := range stepmodel.ReviewLimit + 1 {
		q.Text = strings.Repeat("x", i+1)
		call, err = f.s.PrepareReviewRecord(t.Context(), adminCaller(), q)
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || !got.MoreReviews || len(got.Reviews) != stepmodel.ReviewLimit || got.Reviews[0].Text != q.Text || got.Reviews[0].RunID != r.ID {
		t.Fatal(got.Reviews, err)
	}
	page, err := f.c.Events.Events(t.Context(), stateport.EventFilter{Actor: caller().Identity, Limit: 100})
	if err != nil || len(page.Events) != stepmodel.ReviewLimit+1 || page.Events[0].RunID != runID {
		t.Fatal(page, err)
	}
}
