package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func delegate(t *testing.T, p *peopleFixture, kind string) {
	t.Helper()
	if kind == "release-identity" {
		pendingIdentity(t, p, identityApproval())
	}
	q := apicontract.AccessAllowArgs{Repo: repository, Kind: kind, Identity: caller().Identity, Reason: "repository coordinator"}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
}

func delegatedRelease(t *testing.T, p *peopleFixture) stateport.Run {
	t.Helper()
	r := p.f.seed(stepmodel.RunFailed)
	r.Release, r.Ref, r.Origin.Trigger = true, "refs/tags/v1.0.0", model.TriggerTag
	r.EvidenceComplete = true
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
	r.Admission.SelectedFile = ".oberth/release.yaml"
	r.Admission.Plan = admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}, {Path: "publish", Name: "publish", CredentialIntent: true}}}
	p.f.store.native.SeedRun(r)
	p.f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed}, {Path: "publish", Name: "publish", Status: stepmodel.StepSkipped}})
	return r
}

func TestDelegatedReleaseRerunAndAudit(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	p.f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		if q.Request.Actor.Admin || q.Request.Actor.Identity != caller().Identity || q.RerunOf != r.ID {
			t.Fatalf("delegation broadened actor: %+v", q)
		}
		return apicontract.Receipt{ID: "next", State: "started"}, nil
	}
	call, err := p.f.s.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunRerunArgs{ID: r.ID, Reason: "node pressure"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Action == "delegation.used" && row.Actor == caller().Identity && strings.Contains(row.Details, "run_rerun") {
			found = true
		}
	}
	if !found {
		t.Fatalf("delegated rerun not audited: %+v", rows)
	}
}

func TestDelegatedReleaseRerunRefusesUnprovenOrPublished(t *testing.T) {
	for _, mode := range []string{"started", "retry", "timestamp", "missing", "dynamic", "author", "other-repo", "revoked", "incomplete", "unknown", "credential", "no-boundary", "extra"} {
		t.Run(mode, func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-rerun")
			r := delegatedRelease(t, p)
			steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: stepmodel.StepSkipped}}
			steps = alterReleaseEvidence(mode, &r, steps)
			switch mode {
			case "dynamic":
				r.Admission.Plan.Exact = false
			case "author":
				r.Failure.Class = stepmodel.FailureAuthor
			case "other-repo":
				r.Repo = "origin/team/other"
				p.f.store.native.SeedRepository(stateport.Repository{ID: 2, Canonical: r.Repo, Upstream: "origin", Name: "other"})
			case "revoked":
				revokeDelegation(t, p, "release-rerun")
			}

			p.f.store.native.SeedRun(r)
			p.f.store.native.SeedSteps(r.ID, steps)
			p.f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
				t.Fatal("unsafe rerun started")
				return apicontract.Receipt{}, nil
			}
			call, err := p.f.s.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunRerunArgs{ID: r.ID})
			if _, err = execute(t.Context(), call, err); err == nil {
				t.Fatal("unsafe rerun allowed")
			}
			assertDelegationAudit(t, p, "run_rerun", "refused")
		})
	}
}

func TestDelegatedFirstReleaseIdentity(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-identity")
	q := apicontract.AccessAllowArgs{Repo: repository, Kind: "identity", Workflow: ".oberth/release.yaml", Step: "publish", Secret: "identity", Audience: "publisher", Reason: "first release"}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), apicontract.Caller{Actor: caller()}, q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Action == "authority.changed" && row.Actor == caller().Identity && strings.Contains(row.Details, "publisher") {
			found = true
		}
	}
	if !found {
		t.Fatal("identity grant not audited", rows)
	}
	list, err := p.f.s.PrepareAccessList(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.AccessListArgs{Repo: repository, Kind: "release-identity"})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Grants) != 1 || page.Grants[0].Path != caller().Identity {
		t.Fatal("delegation missing from access list", page, err)
	}
}

func TestDelegatedIdentityCannotBroadenAuthority(t *testing.T) {
	for _, mode := range []string{"other-repo", "ci", "secret", "delegate", "released", "revoked", "prepared-revoked"} {
		t.Run(mode, func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-identity")
			q := apicontract.AccessAllowArgs{Repo: repository, Kind: "identity", Workflow: ".oberth/release.yaml", Step: "publish", Secret: "identity", Audience: "publisher"}
			switch mode {
			case "other-repo":
				q.Repo = "origin/team/other"
				p.f.store.native.SeedRepository(stateport.Repository{ID: 2, Canonical: q.Repo, Upstream: "origin", Name: "other"})
			case "ci":
				q.Workflow = ".oberth/build.yaml"
			case "secret":
				q.Kind = "store_path"
				q.Audience = ""
				q.Secret = "private"
			case "delegate":
				q.Kind = "release-identity"
			case "released":
				r := delegatedRelease(t, p)
				r.Status = stepmodel.RunPassed
				p.f.store.native.SeedRun(r)
			}

			if mode == "revoked" {
				revokeDelegation(t, p, "release-identity")
			}
			call, err := p.f.s.PrepareAccessAllow(t.Context(), apicontract.Caller{Actor: caller()}, q)
			if mode == "prepared-revoked" {
				if err != nil {
					t.Fatal(err)
				}
				revokeDelegation(t, p, "release-identity")
			}
			if _, err = execute(t.Context(), call, err); err == nil {
				t.Fatal("broader authority granted")
			}
			if q.Kind == "identity" {
				assertDelegationAudit(t, p, "access_allow", "refused")
			}
		})
	}
}

func TestDelegatedRerunPreparedCallRechecksAuthority(t *testing.T) {
	for _, mode := range []string{"revoked", "scope", "publish"} {
		t.Run(mode, func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-rerun")
			r := delegatedRelease(t, p)
			call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "revoked":
				revoke, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), apicontract.AccessRevokeArgs{Repo: repository, Kind: "release-rerun", Identity: caller().Identity})
				if _, err = execute(t.Context(), revoke, err); err != nil {
					t.Fatal(err)
				}
			case "scope":
				a := caller()
				a.Scope = []string{"other"}
				p.f.store.Actors[a.Fingerprint] = a
			case "publish":
				p.f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: stepmodel.StepPassed}})
			}
			p.f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
				t.Fatal("stale authorization started release")
				return apicontract.Receipt{}, nil
			}
			if _, err = call(t.Context()); err == nil {
				t.Fatal("prepared rerun retained authority")
			}
		})
	}
}

func TestDelegatedActionsRequireAuditBeforeEffects(t *testing.T) {
	for _, operation := range []string{"rerun", "identity"} {
		t.Run(operation, func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-rerun")
			delegate(t, p, "release-identity")
			p.admin.Fail = context.Canceled
			p.f.c.People.Admin = p.admin
			p.f.restart(t)
			p.f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
				t.Fatal("unaudited release started")
				return apicontract.Receipt{}, nil
			}
			if operation == "rerun" {
				r := delegatedRelease(t, p)
				call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
				if _, err = execute(t.Context(), call, err); err == nil {
					t.Fatal("unaudited rerun accepted")
				}
			} else {
				call, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), apicontract.AccessAllowArgs{Repo: repository, Kind: "identity", Workflow: ".oberth/release.yaml", Step: "publish", Secret: "identity", Audience: "publisher"})
				if _, err = execute(t.Context(), call, err); err == nil {
					t.Fatal("unaudited grant accepted")
				}
				snapshot, err := p.state.Grants(t.Context(), nil)
				if err != nil || len(snapshot.Grants) != 2 {
					t.Fatal("unaudited grant was saved", snapshot, err)
				}
			}
		})
	}
}

func alterReleaseEvidence(mode string, r *stateport.Run, steps []stepmodel.RunStep) []stepmodel.RunStep {
	switch mode {
	case "started":
		steps[1].Status = stepmodel.StepFailed
	case "retry":
		steps[1].Attempts = []stepmodel.StepAttempt{{Status: stepmodel.StepPassed}}
	case "incomplete":
		r.EvidenceComplete = false
	case "unknown":
		steps[1].Status = stepmodel.StepUnknown
	case "credential":
		r.Admission.Plan.Entries[0].CredentialIntent = true
	case "no-boundary":
		r.Admission.Plan.Entries[1] = admissioncontract.PlanEntry{Path: "finish", Name: "finish"}
		steps[1].Path = "finish"
	case "extra":
		steps = append(steps, stepmodel.RunStep{Path: "unplanned", Status: stepmodel.StepPassed})
	case "timestamp":
		steps[1].StartedAt = new(at())
	case "missing":
		steps = steps[:1]
	}
	return steps
}

func revokeDelegation(t *testing.T, p *peopleFixture, kind string) {
	t.Helper()
	call, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), apicontract.AccessRevokeArgs{Repo: repository, Kind: kind, Identity: caller().Identity})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
}

func assertDelegationAudit(t *testing.T, p *peopleFixture, operation, outcome string) {
	t.Helper()
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "delegation.used", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Actor == caller().Identity && strings.Contains(row.Details, operation) && strings.Contains(row.Details, outcome) {
			return
		}
	}
	t.Fatalf("missing delegated %s %s audit: %+v", operation, outcome, rows)
}
