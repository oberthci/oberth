package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPushBranchIssueReadNeedsOwnClaim(t *testing.T) {
	svc, authority, db := pushOnlyReceiveFixture(t, "agent", false)
	const repo = "origin/team/widget"
	owner := stateport.Action{Actor: "owner"}
	reviewClaimOK(t, db.SetKeyScope(t.Context(), owner, "lane", []string{":push", repo}))
	lane, err := authority.byFingerprint(t.Context(), "lane", "cert")
	reviewClaimOK(t, err)
	issue, err := db.CreateIssue(t.Context(), owner, model.Issue{Kind: model.IssueManual, Repo: repo, Upstream: "origin", Title: "repair fixture"})
	reviewClaimOK(t, err)
	// A parked fix branch belongs to the coordinator. Its lane may know the issue
	// ID from that branch, but this does not give the lane the coordinator's claim.
	request := model.CIRequest{ReceiveID: "coordinator-claim", Repo: repo, Ref: "refs/heads/fix/1-repair", ObjectSHA: strings.Repeat("a", 40), Actor: lane, Trigger: model.TriggerBranch}
	request.Actor.Identity, request.Actor.Scope = "owner", []string{"origin"}
	if issue.ID != 1 {
		t.Fatal("fixture branch must name its issue", issue.ID)
	}
	_, err = db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: repo, Actor: request.Actor, Received: []model.CIRequest{request}})
	reviewClaimOK(t, err)
	server := pushLifecycleServer(t, svc.Bindings(), apicontract.Caller{Actor: lane, CredentialID: "lane"})
	raw, refused := heldStatusToolReply(t, server, "issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	if !refused || !strings.Contains(string(raw), "Issue needs your live claim.") || strings.Contains(string(raw), issue.Title) {
		t.Fatal("branch leaked coordinator-owned issue", string(raw))
	}
	got, err := db.Issue(t.Context(), issue.ID)
	reviewClaimOK(t, err)
	if got.Lock == nil || got.Lock.Owner != "owner" {
		t.Fatal("read changed coordinator claim", got, err)
	}
	reviewClaimOK(t, db.ChangeIssueLock(t.Context(), owner, stateport.IssueLockRequest{ID: issue.ID, Owner: "owner", Release: true}))
	reviewClaimOK(t, db.ChangeIssueLock(t.Context(), stateport.Action{Actor: lane.Identity}, stateport.IssueLockRequest{ID: issue.ID, Owner: lane.Identity}))
	raw = heldStatusTool(t, server, "issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	var read model.Issue
	reviewClaimOK(t, json.Unmarshal(raw, &read))
	if read.ID != issue.ID || read.Title != issue.Title || read.Lock == nil || read.Lock.Owner != lane.Identity {
		t.Fatal("own live claim cannot read", read, err)
	}
}
