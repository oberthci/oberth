package service_test

import (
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

func TestPodReplacedHeaderNamesStoredEviction(t *testing.T) {
	t.Parallel()
	const cause = "evicted: disk pressure; restarted before main started"
	for _, tc := range []struct {
		name, reason, uid, want string
		attempts                []stepmodel.NativeAttemptTiming
	}{
		{name: "evicted", reason: model.AssistancePodReplaced, uid: "own", attempts: evictedAttempts(), want: cause},
		{name: "evicted-only", reason: model.AssistancePodReplaced, uid: "own", attempts: evictedAttempts()[:1], want: "evicted: disk pressure"},
		{name: "main-started", reason: model.AssistancePodReplaced, uid: "own", attempts: append([]stepmodel.NativeAttemptTiming{{Evicted: true, EvictionResource: "disk_pressure", Containers: evictedAttempts()[1].Containers}}, evictedAttempts()[1]), want: "evicted: disk pressure"},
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
			f.c.Timing = &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own"}, steps: map[string]stepmodel.NativeTiming{"build": {WorkflowUID: tc.uid, Attempts: tc.attempts}}}
			f.restart(t)
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			if err != nil {
				t.Fatal(err)
			}
			want := frozen
			want.Cause = tc.want
			if got.AssistanceHeader != want || got.AssistanceExclusion != frozen || got.Status != stepmodel.RunPassed {
				t.Fatal("run get header differs", got.AssistanceHeader, got.AssistanceExclusion, "want", want)
			}
			page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 10})
			if err != nil || len(page.Runs) != 1 {
				t.Fatal(page, err)
			}
			listed := page.Runs[0]
			if tc.want == "" {
				want = model.AssistanceExclusion{}
			}
			if listed.AssistanceHeader != want || listed.AssistanceExclusion.Reason != "" {
				t.Fatal("run list header differs", listed.AssistanceHeader, "want", want)
			}
		})
	}
}
