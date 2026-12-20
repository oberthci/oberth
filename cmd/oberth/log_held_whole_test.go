package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWholeRunLogHeldWithoutFollowEnds(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	if code := app.run(t.Context(), []string{"log", f.run.ID}); code != 0 || waits != 0 || diagnostic.Len() != 0 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
	for _, part := range []string{pods.text, "held; not opened yet, 1 min left; inspect with oberth run get " + f.run.ID} {
		if strings.Count(out.String(), part) != 1 {
			t.Fatal("held tail or next command lost", part, out.String())
		}
	}
}

func TestWholeRunLogBecomesHeldWithoutFollowEnds(t *testing.T) {
	f := newRunningTailFixture(t)
	f.app, f.out, f.diagnostic = wholeHeldProjection(t, f, false)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return context.Canceled
		}
		f.pods.text += "failure at hold\n"
		f.setStatus(ctx, t, stepmodel.StepHeld)
		return nil
	}
	if code := f.app.run(t.Context(), []string{"log", f.run.ID}); code != 0 || waits != 1 || f.diagnostic.Len() != 0 {
		t.Fatal(code, waits, f.out.String(), f.diagnostic.String())
	}
	for _, part := range []string{"first live line\n", "failure at hold\n", "held for a fix; inspect with oberth run get " + f.run.ID} {
		if strings.Count(f.out.String(), part) != 1 {
			t.Fatal("held output or next command lost", part, f.out.String())
		}
	}
}

func TestWholeRunLogTwoHeldStepsWithoutFollowEnds(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{
		{Path: "build", Name: "build", Status: stepmodel.StepHeld},
		{Path: "test", Name: "test", Status: stepmodel.StepHeld},
	}}}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			return apicontract.LogResult{Content: q.Step + " failure\n", Meta: logcontract.Meta{LivePreview: true, Reason: "held for a fix"}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	if code := app.run(t.Context(), []string{"log", "run"}); code != 0 || waits != 0 || diagnostic.Len() != 0 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
	for _, part := range []string{"== build ==\n", "build failure\n", "== test ==\n", "test failure\n", "inspect with oberth run get run"} {
		if strings.Count(out.String(), part) != 1 {
			t.Fatal("held snapshots lost or repeated", part, out.String())
		}
	}
	if strings.Index(out.String(), "build failure") > strings.Index(out.String(), "test failure") {
		t.Fatal("lost plan order", out.String())
	}
}

func TestWholeRunLogStaleHeldRowKeepsFollowing(t *testing.T) {
	f := newRunningTailFixture(t)
	app, out, diagnostic := wholeHeldProjection(t, f, true)
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 2 {
			return context.Canceled
		}
		if waits == 1 {
			f.pods.text += "after stale hold\n"
		} else {
			f.finish(ctx, t)
		}
		return nil
	}
	if code := app.run(t.Context(), []string{"log", f.run.ID}); code != 0 || waits != 2 || diagnostic.Len() != 0 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
	if strings.Count(out.String(), "after stale hold\n") != 1 || strings.Contains(out.String(), "inspect with") {
		t.Fatal("stale row stopped the live source", out.String())
	}
}

func wholeHeldProjection(t *testing.T, f *runningTailFixture, stale bool) (application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		step := f.step()
		if stale && f.run.Status == stepmodel.RunRunning {
			step.Status = stepmodel.StepHeld
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: f.run.ID, Status: f.run.Status, Steps: []stepmodel.RunStep{step}}}, nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			q.SourceStopped = f.status == stepmodel.StepHeld || f.run.Status == stepmodel.RunPassed
			page, err := f.reader.Read(ctx, f.run, q)
			// Mirror the service's verified SourceStepStop metadata on the
			// real native/log-store reader used by this running fixture.
			if f.status == stepmodel.StepHeld {
				page.Meta.Reason, page.Meta.Follow = stepmodel.ReasonHeld, false
			}
			return page, err
		}, nil
	})
	return fixture(t, b)
}
