package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNonReleaseTagReceiveMessage(t *testing.T) {
	for _, tag := range []string{"check", "v1.2.3-r0", "v1.2.3-rc", "v1.2.3-rc.01", "v1.2.3-r1-rc.1"} {
		f := setup(t)
		e := update()
		e.Ref = "refs/tags/" + tag
		d, err := f.s.Decide(t.Context(), e)
		if err != nil || d.Release || d.Message != "not a release version; ran CI" || len(d.Message) > 40 || d.Request.Trigger != model.TriggerTag {
			t.Fatal("ordinary tag lost its CI receive message", d, err)
		}
	}
}

func TestAdminCanRerunCISuffixTagIncludingPassedCI(t *testing.T) {
	for _, tag := range []string{"v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2"} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled, stepmodel.RunRunning} {
			t.Run(tag+"/"+string(status), func(t *testing.T) { checkCISuffixRerun(t, tag, status) })
		}
	}
}

func checkCISuffixRerun(t *testing.T, tag string, status stepmodel.RunStatus) {
	t.Helper()
	f := setup(t)
	r := f.seed(status)
	r.Ref, r.Origin.Trigger = "refs/tags/"+tag, model.TriggerTag
	f.store.native.SeedRun(r)
	started := false
	f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		started = true
		if q.RerunOf != r.ID || q.Request.Ref != r.Ref || !q.Request.Actor.Admin {
			t.Fatal("rerun lost tag identity or authority", q)
		}
		return apicontract.Receipt{ID: "release"}, nil
	}
	call, err := f.s.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: admin()}, apicontract.RunRerunArgs{ID: r.ID})
	if status == stepmodel.RunRunning {
		if err == nil {
			t.Fatal("active CI rerun accepted")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err != nil || !started {
		t.Fatal("CI-only tag rerun refused", err)
	}
}

func TestCISuffixTagRerunNeedsAdministrator(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Ref, r.Origin.Trigger = "refs/tags/v1.2.3-r1", model.TriggerTag
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunRerunArgs{ID: r.ID})
	if call != nil || err == nil || !strings.Contains(err.Error(), "Release reruns need an administrator.") {
		t.Fatal("CI-only release tag lost release rerun authority", err)
	}
}
