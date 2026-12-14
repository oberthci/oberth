package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestDelegatedReleaseAnyFailureClass(t *testing.T) {
	t.Parallel()
	for _, class := range []stepmodel.FailureClass{stepmodel.FailureAuthor, stepmodel.FailureDeadline, stepmodel.FailureUnknown, stepmodel.FailureInvariant, stepmodel.FailureInfrastructure, ""} {
		name := string(class)
		if name == "" {
			name = "missing-failure-record"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := people(t)
			delegate(t, p, "release-rerun")
			r := delegatedRelease(t, p)
			r.Failure = &stepmodel.FailureRecord{Class: class}
			if class == "" {
				r.Failure = nil
			}
			r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: "integration", Name: "integration test"})
			p.f.store.native.SeedRun(r)
			steps := []stepmodel.RunStep{{Path: "build", Name: "VM test", Status: stepmodel.StepFailed, DisplayReason: "step deadline exceeded", Detail: "private native output"}, {Path: "publish", Status: stepmodel.StepSkipped}, {Path: "integration", Name: "integration test", Status: stepmodel.StepFailed, DisplayReason: "exited with code 1"}}
			p.f.store.native.SeedSteps(r.ID, steps)
			call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal("pre-publish failure refused", err)
			}
			assertFailedReleaseAudit(t, p)
			steps[1].Status = stepmodel.StepRunning
			p.f.store.native.SeedSteps(r.ID, steps)
			_, err = p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
			if err == nil {
				t.Fatal("publish-started release allowed")
			}
		})
	}
}

func assertFailedReleaseAudit(t *testing.T, p *peopleFixture) {
	t.Helper()
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "delegation.used", Limit: 200})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	var got struct {
		Run         string              `json:"run"`
		FailedSteps []map[string]string `json:"failed_steps"`
	}
	if err = json.Unmarshal([]byte(rows[0].Details), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{{"path": "build", "name": "VM test", "reason": "step deadline exceeded"}, {"path": "integration", "name": "integration test", "reason": "exited with code 1"}}
	if got.Run != runID || !reflect.DeepEqual(got.FailedSteps, want) || strings.Contains(rows[0].Details, "private native output") {
		t.Fatal("audit lost failed step facts or exposed native output", rows[0].Details)
	}
}

func TestDelegatedReleaseOneRerunPerTag(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 1
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureDeadline}
	p.f.store.native.SeedRun(r)
	latest := r
	starts := 0
	p.f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		starts++
		latest = seedReleaseRerun(t, p, latest, q.Request.Actor.Admin)
		return apicontract.Receipt{ID: latest.ID, State: "started"}, nil
	}
	stale, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if _, err = stale(t.Context()); err == nil {
		t.Fatal("prepared request bypassed recheck")
	}
	p.f.restart(t)
	revokeDelegation(t, p, "release-rerun")
	delegate(t, p, "release-rerun")
	assertRerunCap(t, p, latest.ID)
	call, err = p.f.s.PrepareRunRerun(t.Context(), adminCaller(), apicontract.RunRerunArgs{ID: latest.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal("admin rerun refused after cap", err)
	}
	assertRerunCap(t, p, latest.ID)
	if starts != 2 {
		t.Fatal("unexpected rerun count", starts)
	}
}

func seedReleaseRerun(t *testing.T, p *peopleFixture, old stateport.Run, admin bool) stateport.Run {
	t.Helper()
	r := old.Clone()
	r.Sequence++
	r.ID = fmt.Sprintf("%032x", r.Sequence)
	r.Origin.RerunOf = old.ID
	r.RerunAdmin = new(admin)
	p.f.store.native.SeedRun(r)
	p.f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: stepmodel.StepSkipped}})
	return r
}

func assertRerunCap(t *testing.T, p *peopleFixture, id string) {
	t.Helper()
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: id})
	if _, err = execute(t.Context(), call, err); err == nil || publicerr.Classify(err).Reason() != "Delegated rerun used; ask an admin." {
		t.Fatal("delegated tag cap missing", err)
	}
	if len(publicerr.Classify(err).Reason()) > 40 {
		t.Fatal("reason exceeds budget")
	}
}

func TestDelegatedReleaseAdminRerunsDoNotCount(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 1
	p.f.store.native.SeedRun(r)
	latest := seedReleaseRerun(t, p, r, true)
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: latest.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal("admin rerun consumed delegated cap", err)
	}
	latest.RerunAdmin = nil
	p.f.store.native.SeedRun(latest)
	_, err = p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: latest.ID})
	if err == nil {
		t.Fatal("unknown rerun authority granted a fresh budget")
	}
}

func TestDelegatedReleaseCapScopesTag(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 1
	p.f.store.native.SeedRun(r)
	used := seedReleaseRerun(t, p, r, false)
	fresh := r.Clone()
	fresh.ID, fresh.Sequence, fresh.Ref = strings.Repeat("b", 32), used.Sequence+1, "refs/tags/v1.0.1"
	fresh.Origin.RerunOf, fresh.RerunAdmin = "", nil
	p.f.store.native.SeedRun(fresh)
	p.f.store.native.SeedSteps(fresh.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}, {Path: "publish", Status: stepmodel.StepSkipped}})
	call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: fresh.ID})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal("other tag consumed cap", err)
	}
}

func TestDelegatedReleaseInfrastructureFailuresStayUncapped(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	r := delegatedRelease(t, p)
	r.Sequence = 1
	p.f.store.native.SeedRun(r)
	latest := r
	p.f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		latest = seedReleaseRerun(t, p, latest, q.Request.Actor.Admin)
		return apicontract.Receipt{ID: latest.ID, State: "started"}, nil
	}
	for attempt := range 2 {
		call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: latest.ID})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal("infrastructure failure rerun refused", attempt, err)
		}
	}
}

func TestDelegatedReleaseCapCountsRerunCause(t *testing.T) {
	for _, infrastructure := range []bool{false, true} {
		t.Run(fmt.Sprint(infrastructure), func(t *testing.T) {
			p := people(t)
			delegate(t, p, "release-rerun")
			r := delegatedRelease(t, p)
			r.Sequence = 1
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			if infrastructure {
				r.Failure.Class = stepmodel.FailureInfrastructure
			}
			p.f.store.native.SeedRun(r)
			latest := seedReleaseRerun(t, p, r, false)
			// The rerun's outcome does not classify the rerun it requested.
			latest.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
			if infrastructure {
				latest.Failure.Class = stepmodel.FailureAuthor
			}
			p.f.store.native.SeedRun(latest)
			if !infrastructure {
				// An uncapped infrastructure recovery followed by an author failure
				// must still remember the earlier author rerun allowance was used.
				latest = seedReleaseRerun(t, p, latest, false)
				latest.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
				p.f.store.native.SeedRun(latest)
				assertRerunCap(t, p, latest.ID)
				return
			}
			call, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: latest.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal("infrastructure recovery consumed author rerun allowance", err)
			}
		})
	}
}
