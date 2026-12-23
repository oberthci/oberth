package main

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueTerminalLockReleaseDocumentedCommand(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "")
	t.Setenv("OBERTH_AGENT_VENDOR", "")
	s, db, _, _ := serverReadFixture(t)
	who := actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: who.Identity}, model.Issue{Kind: model.IssueManual, Title: "Terminal claim", Upstream: "origin"})
	serverReadOK(t, err)
	session, err := client.LocalIssueSession("")
	serverReadOK(t, err)
	serverReadOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: who.Identity}, stateport.IssueLockRequest{ID: v.ID, Owner: who.Identity, Agent: who.Identity, Display: model.IssueLockDisplay{Host: session.Host}}))
	svc := newServerBenchService(t, s, db)
	_, err = db.ExecContext(t.Context(), `UPDATE keys SET kind='operator',park_on_push=0 WHERE fingerprint='bench'`)
	serverReadOK(t, err)
	a, _, diag := fixtureAgentLeases(t, svc.Bindings(), apicontract.Caller{Actor: who, CredentialID: "bench"}, s)
	// Exactly the operations.md recipe, with its issue ID substituted.
	if code := a.run(t.Context(), []string{"issue", "lock", fmt.Sprint(v.ID), "--release"}); code != 0 {
		t.Fatalf("documented release failed: %s", diag.String())
	}
	got, err := s.Issue(t.Context(), v.ID)
	serverReadOK(t, err)
	if got.Lock != nil || got.LastWorker == nil || got.LastWorker.EndedAt == nil {
		t.Fatalf("documented release did not end claim: %+v", got)
	}
	if code := a.run(t.Context(), []string{"issue", "lock", fmt.Sprint(v.ID)}); code != 0 {
		t.Fatalf("terminal claim failed: %s", diag.String())
	}
	got, err = s.Issue(t.Context(), v.ID)
	serverReadOK(t, err)
	if got.Lock == nil || got.Lock.Vendor != "" {
		t.Fatalf("terminal claim added a display vendor: %+v", got.Lock)
	}
}
