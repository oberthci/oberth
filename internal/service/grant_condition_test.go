package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestAccessConditionRequiresStepGrant(t *testing.T) {
	p := people(t)
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: repository, Kind: "pvc", Claim: "build-cache", Tier: "ci", DefaultBranchOnly: true})
	if call != nil || err == nil || !strings.Contains(err.Error(), "default_branch_only") {
		t.Fatal("condition on repository grant was accepted", err)
	}
}

func TestAccessConditionPersistsAndLists(t *testing.T) {
	p := people(t)
	target := secretTarget()
	q := apicontract.AccessAllowArgs{Repo: target.Repo, Workflow: target.Workflow, Step: target.Step, Secret: target.Secret, DefaultBranchOnly: true}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
	got, err := execute(t.Context(), call, err)
	if err != nil || !got.DefaultBranchOnly {
		t.Fatal("allow lost the condition", got, err)
	}
	list, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Grants) != 1 || !page.Grants[0].DefaultBranchOnly {
		t.Fatal("list lost the condition", page, err)
	}
	snapshot, err := p.state.Grants(t.Context(), []string{q.Repo})
	if err != nil || len(snapshot.Grants) != 1 || !snapshot.Grants[0].DefaultBranchOnly {
		t.Fatal("authority lost the condition", snapshot, err)
	}
	replaceGrantCondition(t, p, q)
}

func replaceGrantCondition(t *testing.T, p *peopleFixture, q apicontract.AccessAllowArgs) {
	t.Helper()
	q.DefaultBranchOnly = false
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
	got, err := execute(t.Context(), call, err)
	if err == nil || !strings.Contains(err.Error(), "condition would change") {
		t.Fatal("allow silently replaced the condition", got, err)
	}
	snapshot, err := p.state.Grants(t.Context(), []string{q.Repo})
	if err != nil || len(snapshot.Grants) != 1 || !snapshot.Grants[0].DefaultBranchOnly {
		t.Fatal("condition became a second grant", snapshot, err)
	}
}
