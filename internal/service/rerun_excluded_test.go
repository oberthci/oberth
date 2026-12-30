package service_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPassedExcludedRunRerunRequiresExplicitExecution(t *testing.T) {
	t.Parallel()
	for _, origin := range []model.RunOrigin{
		{HoldExcluded: true},
		{Assisted: true},
		{AssistanceExclusion: model.AssistanceExclusion{Reason: model.AssistancePodReplaced, Step: "build"}},
	} {
		f := setup(t)
		r := f.seed(stepmodel.RunPassed)
		origin.RunCause = r.Origin.RunCause
		r.Origin = origin
		f.store.native.SeedRun(r)
		starts := 0
		f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
			starts++
			want := model.CIRequest{ReceiveID: q.Request.ReceiveID, Repo: r.Repo, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Trigger: r.Origin.Trigger, Actor: caller()}
			if q.RerunOf != r.ID || !reflect.DeepEqual(q.Request, want) {
				t.Fatal("excluded rerun changed the requested source or actor", q)
			}
			return apicontract.Receipt{ID: "fresh-run"}, nil
		}
		_, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID, ReviewOnly: true})
		requireCode(t, err, publicerr.InvalidTransition)
		call, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
		if err != nil || call == nil || starts != 0 {
			t.Fatal("excluded pass was refused or started before execution", err, starts)
		}
		out, err := call(t.Context())
		if err != nil || out.ID != "fresh-run" || starts != 1 {
			t.Fatal("explicit excluded rerun did not start once", out, err, starts)
		}
	}
}

func TestPassedEvidenceRerunExplainsRefusal(t *testing.T) {
	t.Parallel()
	for _, requested := range []bool{false, true} {
		f := setup(t)
		r := f.seed(stepmodel.RunPassed)
		r.Origin.AssistRequested = requested
		f.store.native.SeedRun(r)
		f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
			t.Fatal("evidence rerun started")
			return apicontract.Receipt{}, nil
		}
		call, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
		requireCode(t, err, publicerr.InvalidTransition)
		problem := publicerr.Classify(err)
		if call != nil || problem.Reason() != "The run is already evidence." || problem.Remedy() != "Select a failed, cancelled or evidence-excluded run." {
			t.Fatal("passed evidence lost its specific refusal", err)
		}
	}
}

func TestPassedExcludedRerunKeepsActionFences(t *testing.T) {
	t.Parallel()
	for _, scene := range []string{"promotion", "release", "moved", "running", "queued"} {
		t.Run(scene, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunPassed)
			r.Origin.HoldExcluded = true
			code := publicerr.InvalidTransition
			switch scene {
			case "promotion":
				r.Origin.Trigger = model.TriggerPromotion
			case "release":
				r.Release, r.Ref, r.Origin.Trigger = true, "refs/tags/v1.0.0", model.TriggerTag
				code = publicerr.Forbidden
			case "moved":
				r.ObjectSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
				code = publicerr.Conflict
			case "running":
				r.Status = stepmodel.RunRunning
			case "queued":
				r.Status = stepmodel.RunQueued
			}
			f.store.native.SeedRun(r)
			call, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
			requireCode(t, err, code)
			if call != nil {
				t.Fatal("excluded run bypassed an action fence")
			}
		})
	}
}
