package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestLeaseHolderCanDeleteOwnIssue(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			holder := workerCaller()
			create, err := p.f.s.PrepareIssueCreate(t.Context(), holder, apicontract.IssueCreateArgs{Upstream: "origin", Title: "holder deletion", Body: new("body")})
			created, err := execute(t.Context(), create, err)
			if err != nil {
				t.Fatal(err)
			}
			v := *created.Issue
			leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
			args := apicontract.IssueDeleteArgs{ID: v.ID}
			raw, _ := json.Marshal(map[string]any{"id": v.ID, "agent": "lane", "host": "node"})
			if err := json.Unmarshal(raw, &args); err != nil {
				t.Fatal(err)
			}
			call, err := p.f.s.PrepareIssueDelete(t.Context(), holder, args)
			result, err := execute(t.Context(), call, err)
			if err != nil || !result.Deleted {
				t.Fatalf("holder deletion rejected: deleted=%v err=%v", result.Deleted, err)
			}
		})
	}
}

func TestDeleteAfterBridgeEndHasStoreParity(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			holder := workerCaller()
			holder.LeaseSession = "ended-bridge"
			v := createTask(t, p, "origin", "ended bridge deletion")
			leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
			ctx := stateport.WithSessionEnds(t.Context(), fixedLeaseEnd{p.f.c.Now()})
			call, err := p.f.s.PrepareIssueDelete(ctx, adminCaller(), apicontract.IssueDeleteArgs{ID: v.ID, Reason: "remove abandoned task"})
			result, err := execute(ctx, call, err)
			if err != nil || !result.Deleted {
				t.Fatalf("ended bridge deletion rejected: deleted=%v err=%v", result.Deleted, err)
			}
		})
	}
}

// The same delete contract runs through the public service against both ports.
func TestIssueDeleteLeaseContract(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			for _, tc := range []struct {
				name, agent, host, reason string
				allowed                   bool
			}{
				{"same-owner-other-agent", "other", "node", "", false},
				{"same-owner-other-host", "lane", "other", "", false},
				{"administrator-with-reason", "other", "node", "remove task", true},
				{"holder", "lane", "node", "", true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					v := createTask(t, p, "origin", tc.name)
					holder := adminCaller()
					leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
					call, err := p.f.s.PrepareIssueDelete(t.Context(), holder, apicontract.IssueDeleteArgs{ID: v.ID, Agent: tc.agent, Host: tc.host, Reason: tc.reason})
					result, err := execute(t.Context(), call, err)
					if tc.allowed {
						if err != nil || !result.Deleted {
							t.Fatal(result, err)
						}
					} else {
						requireCode(t, err, publicerr.Conflict)
					}
				})
			}
		})
	}
}
