package service_test

import (
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// The stored attempts of a disk-pressure eviction that Argo restarted under the
// same Pod name; internal/argojob TestEvictedSiblingReplacementExcludesArmedRun
// asserts that the Executor stores this shape.
func evictedAttempts() []stepmodel.NativeAttemptTiming {
	started := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	return []stepmodel.NativeAttemptTiming{
		{PodUID: "build-pod-one", Evicted: true, EvictionResource: "disk_pressure", Containers: []stepmodel.NativeContainerTiming{{Name: "main"}}},
		{PodUID: "build-pod-two", Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: &started, Finished: &started}}},
	}
}

func restartedAttempts(command bool) []stepmodel.NativeAttemptTiming {
	attempts := evictedAttempts()
	c := stepmodel.NativeContainerTiming{Name: "main", Restart: 1}
	start := attempts[1].Containers[0].Started
	if command {
		c.CommandStarted = start
	} else {
		c.Started = start
	}
	attempts[0].Containers = append(attempts[0].Containers, c)
	return attempts
}

func TestPodReplacedHeaderNamesStoredEviction(t *testing.T) {
	t.Parallel()
	missing := evictedAttempts()
	missing[0].Containers = nil
	const cause = "evicted: disk pressure; restarted before main started"
	for _, tc := range []struct {
		name, reason, uid, want string
		attempts                []stepmodel.NativeAttemptTiming
	}{
		{name: "evicted", reason: model.AssistancePodReplaced, uid: "own", attempts: evictedAttempts(), want: cause},
		{name: "evicted-only", reason: model.AssistancePodReplaced, uid: "own", attempts: evictedAttempts()[:1], want: "evicted: disk pressure"},
		{name: "main-started", reason: model.AssistancePodReplaced, uid: "own", attempts: append([]stepmodel.NativeAttemptTiming{{Evicted: true, EvictionResource: "disk_pressure", Containers: evictedAttempts()[1].Containers}}, evictedAttempts()[1]), want: "evicted: disk pressure"},
		{name: "restart-started", reason: model.AssistancePodReplaced, uid: "own", attempts: restartedAttempts(false), want: "evicted: disk pressure"},
		{name: "restart-command", reason: model.AssistancePodReplaced, uid: "own", attempts: restartedAttempts(true), want: "evicted: disk pressure"},
		{name: "missing-main", reason: model.AssistancePodReplaced, uid: "own", attempts: missing, want: "evicted: disk pressure"},
		{name: "not-evicted", reason: model.AssistancePodReplaced, uid: "own", attempts: evictedAttempts()[1:]},
		{name: "foreign-workflow", reason: model.AssistancePodReplaced, uid: "foreign", attempts: evictedAttempts()},
		{name: "other-exclusion", reason: model.AssistanceHoldUnknown, uid: "own", attempts: evictedAttempts()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			r := f.seed(stepmodel.RunPassed)
			r.Origin.WorkflowUID = "own"
			r.Origin.HoldExcluded = true
			frozen := model.AssistanceExclusion{Reason: tc.reason, Step: "build"}
			r.Origin.AssistanceExclusion = frozen
			f.store.native.SeedRun(r)
			reader := &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own"}, steps: map[string]stepmodel.NativeTiming{"build": {WorkflowUID: tc.uid, Attempts: tc.attempts}}}
			f.c.Timing = reader
			f.restart(t)
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			if err != nil {
				t.Fatal(err)
			}
			if reader.calls != 1 {
				t.Fatalf("detail timing reads = %d, want one", reader.calls)
			}
			want := frozen
			want.Cause = tc.want
			if got.AssistanceHeader != want || got.AssistanceExclusion != frozen || got.Status != stepmodel.RunPassed {
				t.Fatal("run get header differs", got.AssistanceHeader, got.AssistanceExclusion, "want", want)
			}
			checkReplacementList(t, f, reader, want)
		})
	}
}

func checkReplacementList(t *testing.T, f *fixture, reader *timingReadFixture, want model.AssistanceExclusion) {
	t.Helper()
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 10})
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	listed := page.Runs[0]
	wantCalls := 1
	if want.Reason == model.AssistancePodReplaced {
		wantCalls++
	}
	if reader.calls != wantCalls || listed.Timing != nil {
		t.Fatalf("unexpected list timing reads or projection: %d, %v", reader.calls, listed.Timing)
	}
	if want.Cause == "" {
		want = model.AssistanceExclusion{}
	}
	if listed.AssistanceHeader != want || listed.AssistanceExclusion.Reason != "" {
		t.Fatal("run list header differs", listed.AssistanceHeader, "want", want)
	}
}

func TestReplacementCauseSharesPagedTimingRead(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.WorkflowUID = "own"
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistancePodReplaced, Step: "build"}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{
		{Path: "first", Name: "first", Status: stepmodel.StepPassed},
		{Path: "build", Name: "compile", Status: stepmodel.StepPassed},
	})
	reader := &timingReadFixture{steps: map[string]stepmodel.NativeTiming{
		"build": {WorkflowUID: "own", Attempts: evictedAttempts()},
	}}
	f.c.Timing = reader
	f.restart(t)
	for offset, paths := range [][]string{{"first", "build"}, {"build"}} {
		reader.calls = 0
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true, Limit: 1, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		if reader.calls != 1 || !slices.Equal(reader.paths, paths) {
			t.Fatalf("offset %d: timing reads %d, paths %v", offset, reader.calls, reader.paths)
		}
		if got.AssistanceHeader.Cause == "" || got.AssistanceHeader.Step != "compile" || len(got.Steps) != 1 || (got.Steps[0].Timing != nil) != (offset == 1) {
			t.Fatal("wrong replacement header or page", got.AssistanceHeader, got.Steps)
		}
	}
}
