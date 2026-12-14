package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func identityApproval() apicontract.AccessAllowArgs {
	return apicontract.AccessAllowArgs{Repo: repository, Kind: "identity", Workflow: ".oberth/release.yaml", Step: "publish", Secret: "identity", Audience: "publisher"}
}

func identityFinding(q apicontract.AccessAllowArgs) admissioncontract.Finding {
	return admissioncontract.Finding{Code: "grant", Installation: true, Command: publicerr.AccessAllowCommand("identity", publicerr.Grant{Repo: q.Repo, File: q.Workflow, Step: q.Step, Path: "identity", Audience: q.Audience})}
}

func pendingIdentity(t *testing.T, p *peopleFixture, q apicontract.AccessAllowArgs) {
	t.Helper()
	p.f.c.People.PendingGrants = func(_ context.Context, a actor.Actor, repo stateport.Repository) ([]admissioncontract.Finding, error) {
		if a.Admin || a.Identity != caller().Identity || repo.Canonical != repository {
			t.Fatal("pending inspection changed the caller or repository", a, repo)
		}
		return []admissioncontract.Finding{identityFinding(q)}, nil
	}
	p.f.restart(t)
}

func TestDelegationReviewIdentityRecipe(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"audience", "step", "file", "wildcard", "absent", "advisory", "authored", "wrong-code", "read-error", "missing-port"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkDelegationIdentityRecipe(t, mode)
		})
	}
}

func checkDelegationIdentityRecipe(t *testing.T, mode string) {
	t.Helper()
	p := people(t)
	delegate(t, p, "release-identity")
	q := identityApproval()
	f := identityFinding(q)
	switch mode {
	case "audience":
		q.Audience = "administrator"
	case "step":
		q.Step = "renamed"
	case "file":
		q.Workflow = ".oberth/routed.yaml"
		p.f.c.People.ReleaseRoutes = workflowpolicy.ReleaseRoutes{repository: {{Pattern: "ship-*", File: q.Workflow}}}
	case "wildcard":
		q.Step = "*"
	case "advisory":
		f.Advisory = true
	case "authored":
		f.Installation = false
	case "wrong-code":
		f.Code = "read"
	}
	p.f.c.People.PendingGrants = func(context.Context, actor.Actor, stateport.Repository) ([]admissioncontract.Finding, error) {
		if mode == "read-error" {
			return nil, context.Canceled
		}
		if mode == "absent" {
			return nil, nil
		}
		return []admissioncontract.Finding{f}, nil
	}
	if mode == "missing-port" {
		p.f.c.People.PendingGrants = nil
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err == nil {
		t.Fatal("delegate supplied an unrequested identity tuple")
	}
	assertDelegationAudit(t, p, "access_allow", "refused")
}

func TestDelegationReviewIdentityCannotRegrantRepository(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "revoked"}[revoked], func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-identity")
			q := identityApproval()
			call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			if revoked {
				revoke, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), apicontract.AccessRevokeArgs{Repo: q.Repo, Kind: q.Kind, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, Audience: q.Audience})
				if _, err = execute(t.Context(), revoke, err); err != nil {
					t.Fatal(err)
				}
			}
			q.Step = "renamed"
			pendingIdentity(t, p, q)
			call, err = p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), q)
			if _, err = execute(t.Context(), call, err); err == nil {
				t.Fatal("renaming the step restored identity authority")
			}
		})
	}
}

func TestDelegationReviewPartialPublishBlocksIdentity(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"failed", "cancelled", "retry", "non-tag-trigger", "unmarked"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := people(t)
			delegate(t, p, "release-identity")
			r := delegatedRelease(t, p)
			steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed}, {Path: "publish", Status: stepmodel.StepFailed}}
			if mode == "cancelled" {
				r.Status = stepmodel.RunCancelled
			}
			if mode == "retry" {
				steps[1].Status = stepmodel.StepSkipped
				steps[1].Attempts = []stepmodel.StepAttempt{{Status: stepmodel.StepPassed}}
			}
			if mode == "non-tag-trigger" {
				r.Origin.Trigger = model.TriggerBranch
			}
			if mode == "unmarked" {
				r.Release, r.Ref, r.Origin.Trigger = false, "refs/heads/topic", model.TriggerBranch
				r.Admission.SelectedFile = ".oberth/build.yaml"
			}
			p.f.store.native.SeedRun(r)
			p.f.store.native.SeedSteps(r.ID, steps)
			call, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), identityApproval())
			if _, err = execute(t.Context(), call, err); err == nil {
				t.Fatal("partial release allowed identity provisioning")
			}
		})
	}
}

func TestDelegationReviewRerunChecksWholeRef(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"newer-published", "newer-unpublished", "older-published", "prepared-newer"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkDelegationRefHistory(t, mode)
		})
	}
}

func checkDelegationRefHistory(t *testing.T, mode string) {
	t.Helper()
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 10
	p.f.store.native.SeedRun(r)
	other := r.Clone()
	other.ID, other.Sequence = "abcdef02000000000000000000000002", 11
	if mode == "older-published" {
		other.Sequence = 9
	}
	seed := func() {
		p.f.store.native.SeedRun(other)
		status := stepmodel.StepPassed
		if mode == "newer-unpublished" || mode == "prepared-newer" {
			status = stepmodel.StepSkipped
		}
		p.f.store.native.SeedSteps(other.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: status}})
	}
	if mode != "prepared-newer" {
		seed()
	}
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if mode == "prepared-newer" {
		if err != nil {
			t.Fatal(err)
		}
		seed()
	}
	p.f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
		t.Error("superseded or published ref reran")
		return apicontract.Receipt{}, nil
	}
	if _, err = execute(t.Context(), call, err); err == nil {
		t.Fatal("unsafe ref rerun accepted")
	}
	assertDelegationAudit(t, p, "run_rerun", "refused")
}

func TestDelegationReviewAuditNamesGrantAndTarget(t *testing.T) {
	for _, operation := range []string{"identity", "rerun"} {
		t.Run(operation, func(t *testing.T) { checkDelegationAuditTarget(t, operation) })
	}
}

func checkDelegationAuditTarget(t *testing.T, operation string) {
	t.Helper()
	p := people(t)
	kind := "release-identity"
	if operation == "rerun" {
		kind = "release-rerun"
	}
	delegate(t, p, kind)
	q := identityApproval()
	if operation == "rerun" {
		r := delegatedRelease(t, p)
		call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	} else {
		call, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), q)
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "delegation.used", Limit: 200})
	if err != nil || len(rows) == 0 {
		t.Fatal(rows, err)
	}
	var details map[string]any
	if err = json.Unmarshal([]byte(rows[0].Details), &details); err != nil {
		t.Fatal(err)
	}
	assertDelegationGrantTarget(t, details, kind)
	if operation == "identity" && (details["step"] != q.Step || details["audience"] != q.Audience) {
		t.Fatal("audit lacks identity target", details)
	}
}

func assertDelegationGrantTarget(t *testing.T, details map[string]any, kind string) {
	t.Helper()
	wantID := kind + ":" + repository + ":::" + caller().Identity + ":"
	if details["grant_id"] != wantID || details["file"] != identityApproval().Workflow {
		t.Fatal("audit lacks granting delegation or target", details)
	}
}

func TestDelegationReviewLatestUnpublishedRerun(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 1
	p.f.store.native.SeedRun(r)
	latest := r.Clone()
	latest.ID, latest.Sequence = "abcdef02000000000000000000000002", 2
	p.f.store.native.SeedRun(latest)
	p.f.store.native.SeedSteps(latest.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: stepmodel.StepSkipped}})
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: latest.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal("unpublished latest rerun refused", err)
	}
}

func TestDelegationReviewPreparedIdentityRechecksRecipe(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-identity")
	q := identityApproval()
	pending := []admissioncontract.Finding{identityFinding(q)}
	p.f.c.People.PendingGrants = func(context.Context, actor.Actor, stateport.Repository) ([]admissioncontract.Finding, error) {
		return pending, nil
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	// The default-head declaration changed after the command was prepared.
	q.Audience = "different"
	pending = []admissioncontract.Finding{identityFinding(q)}
	if _, err = call(t.Context()); err == nil {
		t.Fatal("prepared identity approval retained a stale recipe")
	}
	assertDelegationAudit(t, p, "access_allow", "refused")
}
