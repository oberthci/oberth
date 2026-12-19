package contracttest

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"testing"
)

func checkPickupWithoutFix(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	reader := f.Port.(interface {
		AssistHistory(context.Context, string, int64, int) (model.AssistHistory, error)
	})
	for i, ending := range []string{"abandoned", "expired", "lost"} {
		q := cycleIntent(r, "build", int64(i+1))
		q.Cycle.Operation, q.Argv, q.TimeoutS = "pickup", nil, 0
		r = writeCycle(t, f, "reader", q)
		if ending == "abandoned" {
			q.Cycle.Operation = "abandon"
		} else {
			q = cycleResult(q, ending)
		}
		r = writeCycle(t, f, "observer", q)
		if r.Assistance.Count != int64(i+1) || !r.Origin.HasAssistance() || len(r.Assistance.Cycles) != i+1 {
			t.Fatal("pickup without a fix lost count or exclusion/history", r.Assistance, r.Origin)
		}
		for _, after := range []int64{0, int64(i + 1)} {
			h, err := reader.AssistHistory(t.Context(), r.ID, after, 1)
			mustRun(t, err)
			if h.Count != int64(i+1) || h.StepCounts["build"] != int64(i+1) || h.StepOutcomes["build"] != ending {
				t.Fatal("pickup-only summary depends on the page", h)
			}
		}
	}
	// An accepted dispatch still counts even when its outcome is unknown.
	q := cycleIntent(r, "build", 4)
	r = writeCycle(t, f, "fixer", q)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "checkpoint", nil, 0
	q.Cycle.Cause = "dispatch_unknown"
	r = writeCycle(t, f, "fixer", q)
	if r.Assistance.Count != 4 || r.Assistance.StepCounts["build"] != 4 {
		t.Fatal("unknown dispatch lost its intervention count", r.Assistance)
	}
}

func checkAssistCyclePages(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for i := 1; i <= 205; i++ {
		step := "build"
		if i > 200 {
			step = "test"
		}
		q := cycleIntent(r, step, int64(i))
		if i > 200 {
			q.Cycle.Operation, q.Argv, q.TimeoutS = "reserve", nil, 0
		}
		r = writeCycle(t, f, "actor", q)
	}
	reader, ok := f.Port.(interface {
		AssistHistory(context.Context, string, int64, int) (model.AssistHistory, error)
	})
	if !ok {
		t.Fatal("missing cycle reader")
	}
	after := int64(0)
	count := 0
	for {
		h, err := reader.AssistHistory(t.Context(), r.ID, after, 50)
		checkAssistPageSummary(t, h, err)
		checkAssistStepIdentities(t, h)
		h.StepCounts["build"] = 0
		h.StepOutcomes["build"] = "changed"
		delete(h.StepCycles, "build")
		if len(h.Cycles) == 0 {
			break
		}
		for _, c := range h.Cycles {
			wantActor := "actor"
			if c.Sequence > 200 {
				wantActor = ""
			}
			if c.Sequence != after+1 || c.Actor != wantActor {
				t.Fatal("cycle cursor", after, c)
			}
			after = c.Sequence
			count++
		}
	}
	if count != 205 {
		t.Fatal("lost cycle tail", count)
	}
	checkAssistPageBounds(t, f, r.ID)
}

func checkAssistPageSummary(t *testing.T, h model.AssistHistory, err error) {
	t.Helper()
	if err != nil || h.Count != 200 || h.LastSequence != 205 {
		t.Fatal(h.Count, err)
	}
	if h.StepCounts["build"] != 200 || h.StepCounts["test"] != 0 {
		t.Fatal("step counts depend on cycle page", h.StepCounts)
	}
	if h.StepOutcomes["build"] != "open" || h.StepOutcomes["test"] != "open" {
		t.Fatal("step outcomes depend on cycle page or alias another read", h.StepOutcomes)
	}
	if len(h.Cycles) > 50 {
		t.Fatal("unbounded page")
	}
}

func checkAssistStepIdentities(t *testing.T, h model.AssistHistory) {
	t.Helper()
	for step, generation := range map[string]int64{"build": 200, "test": 205} {
		c := h.StepCycles[step]
		if c.Step != step || c.NodeID != step || c.PodUID != "pod-"+step || c.NativeUID != "native-cycles" || c.Generation != generation || c.Outcome != "open" {
			t.Fatal("latest step identity depends on cycle page", c)
		}
	}
}

func checkAssistPageBounds(t *testing.T, f RunFixture, id string) {
	t.Helper()
	reader := f.Port.(interface {
		AssistHistory(context.Context, string, int64, int) (model.AssistHistory, error)
	})
	for _, q := range []struct {
		after int64
		limit int
	}{{-1, 50}, {0, 0}, {0, 201}} {
		if _, err := reader.AssistHistory(t.Context(), id, q.after, q.limit); err == nil {
			t.Fatal("invalid page accepted", q)
		}
	}
}
