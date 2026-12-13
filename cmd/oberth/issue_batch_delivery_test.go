package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testdb"
)

// Real store, promotion preparation and finish, publication records, service,
// CLI HTTP client, MCP tools/call and browser collection route share one batch.
func TestIssueBatchDeliveryCLIWebMCP(t *testing.T) {
	now := serverReadClock().Add(-time.Hour)
	path := filepath.Join(t.TempDir(), "batch.sqlite")
	s, err := store.Create(t.Context(), path, testdb.Options(func() time.Time { return now }))
	serverReadOK(t, err)
	db := openServerReads(t, path)
	t.Cleanup(func() { serverReadOK(t, db.Close()); serverReadOK(t, s.Close()) })
	seedServerReads(t, db)
	runID := fmt.Sprintf("%032x", 33)
	_, err = db.ExecContext(t.Context(), `DELETE FROM issues`)
	serverReadOK(t, err)
	who := actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}
	repo := "origin/team/repo"
	issues := []model.Issue{}
	for i := range 3 {
		v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: who.Identity}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("batch item %d", i), Upstream: "origin", Repo: repo})
		serverReadOK(t, err)
		issues = append(issues, v)
	}
	now = serverReadClock()
	head := strings.Repeat("a", 40)
	ref := fmt.Sprintf("refs/heads/fix/%d-work", issues[0].ID)
	q := model.CIRequest{ReceiveID: "claim", Repo: repo, Ref: ref, ObjectSHA: head, Actor: who, Trigger: model.TriggerBranch}
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: repo, Actor: who, Received: []model.CIRequest{q}})
	serverReadOK(t, err)
	source := strings.Repeat("b", 40)
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.commit_sha',?,'$.object_sha',?) WHERE id=?`, source, source, runID)
	serverReadOK(t, err)
	p := model.Promotion{ID: "batch-promotion", Repo: repo, Actor: who.Identity, Caller: who, SourceRunID: runID, SourceSHA: source, SourceRef: "refs/heads/fix/999-landing", TargetRef: "refs/heads/main", ResultSHA: source, Commits: map[string]string{head: "refactor: claimed repair", source: fmt.Sprintf("fix: parser repair (#%d)", issues[1].ID), strings.Repeat("c", 40): fmt.Sprintf("fix: another repair; see #%d", issues[2].ID)}}
	serverReadOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: who.Identity}, p))
	serverReadOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
	svc := newServerBenchService(t, s, db)
	caller := apicontract.Caller{Actor: who, CredentialID: "bench"}
	app, out, diagnostic := fixtureCaller(t, svc.Bindings(), caller)
	registry, err := api.Builtin(svc.Bindings())
	serverReadOK(t, err)
	server, err := api.New(api.Config{Observations: svc, Auth: apifake.NewAuth(caller), Registry: registry, Views: svc.Views(), Runtime: apifake.NewClock().Runtime(), Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	serverReadOK(t, err)
	t.Cleanup(server.BeginDrain)
	check := func(want string) {
		t.Helper()
		out.Reset()
		if app.run(t.Context(), []string{"issue", "list", "--repo", repo, "--json"}) != 0 {
			t.Fatal(diagnostic.String())
		}
		var cli apicontract.IssuePage
		serverReadOK(t, json.Unmarshal(out.Bytes(), &cli))
		assertBatchPage(t, cli, issues, want)
		req := httptest.NewRequest(http.MethodGet, "/api/issues?repo="+repo, nil)
		req.Header.Set("Authorization", "Bearer valid")
		reply := httptest.NewRecorder()
		server.Handler().ServeHTTP(reply, req)
		if reply.Code != 200 {
			t.Fatal(reply.Code, reply.Body.String())
		}
		var web apicontract.IssuePage
		serverReadOK(t, json.Unmarshal(reply.Body.Bytes(), &web))
		assertBatchPage(t, web, issues, want)
		wire := inlinePatchWire(t, "issue_list", apicontract.IssueListArgs{Repo: repo}, json.RawMessage(`1`))
		req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(wire))
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/json")
		var request apicontract.MCPRequest
		serverReadOK(t, json.Unmarshal(wire, &request))
		for name, values := range request.Headers() {
			req.Header[name] = values
		}
		reply = httptest.NewRecorder()
		server.Handler().ServeHTTP(reply, req)
		payload, refused, _, err := apicontract.ToolPayloadForID(reply.Body.Bytes(), json.RawMessage(`1`))
		if err != nil || refused {
			t.Fatal("MCP refused", reply.Code, reply.Body.String(), err)
		}
		var mcp apicontract.IssuePage
		serverReadOK(t, json.Unmarshal(payload, &mcp))
		assertBatchPage(t, mcp, issues, want)
		out.Reset()
		if app.run(t.Context(), []string{"issue", "get", fmt.Sprint(issues[1].ID), "--json"}) != 0 {
			t.Fatal(diagnostic.String())
		}
		var detail model.Issue
		serverReadOK(t, json.Unmarshal(out.Bytes(), &detail))
		if detail.Delivery != want || detail.State != model.IssueOpen {
			t.Fatal("branchless detail differs", detail)
		}
	}
	check("none")
	land := model.Publication{ID: "batch-land", Repo: repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Actor: who.Identity, Status: model.PublicationDelivered}
	// Use the actual publication protocol to invalidate the shared evidence cache.
	land.Status = model.PublicationPending
	serverReadOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationIntent{Publication: land}))
	attempt, err := s.StartPublicationAttempt(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationAttempt{ID: land.ID})
	serverReadOK(t, err)
	serverReadOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationResult{ID: land.ID, Attempt: attempt.Attempts, Delivered: true}))
	check("merged")
	releaseID := fmt.Sprintf("%032x", 5025)
	seedServerRun(func(q string, args ...any) { _, err := db.ExecContext(t.Context(), q, args...); serverReadOK(t, err) }, 5025, now, "{}")
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET release=1,ref='refs/tags/v1.0.0',origin=json_set(origin,'$.trigger','tag'),summary=json_set(summary,'$.ref','refs/tags/v1.0.0','$.commit_sha',?,'$.object_sha',?) WHERE id=?`, source, source, releaseID)
	serverReadOK(t, err)
	release := model.Publication{ID: "batch-release", Repo: repo, Ref: "refs/tags/v1.0.0", RunID: releaseID, ObjectSHA: source, CommitSHA: new(source), Actor: who.Identity}
	serverReadOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationIntent{Publication: release}))
	attempt, err = s.StartPublicationAttempt(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationAttempt{ID: release.ID})
	serverReadOK(t, err)
	serverReadOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: who.Identity}, stateport.PublicationResult{ID: release.ID, Attempt: attempt.Attempts, Delivered: true, Release: &model.ReleaseReceipt{Tag: release.Ref, CommitSHA: source, RunID: releaseID, PublicationID: release.ID}}))
	check("released")
}

func assertBatchPage(t *testing.T, page apicontract.IssuePage, issues []model.Issue, want string) {
	t.Helper()
	if len(page.Issues) != 3 {
		t.Fatalf("batch rows=%d", len(page.Issues))
	}
	for _, v := range page.Issues {
		w := want
		if v.ID == issues[2].ID {
			w = "none"
		}
		if v.Delivery != w || v.State != model.IssueOpen {
			t.Fatalf("issue %d delivery=%q state=%q want=%q/open", v.ID, v.Delivery, v.State, w)
		}
	}
}
