package contracttest

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"testing"
)

func checkAssistCyclePages(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for i := 1; i <= 205; i++ {
		step := "build"
		if i > 200 {
			step = "test"
		}
		r = writeCycle(t, f, "actor", cycleIntent(r, step, int64(i)))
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
		h.StepCounts["build"] = 0
		h.StepOutcomes["build"] = "changed"
		if len(h.Cycles) == 0 {
			break
		}
		for _, c := range h.Cycles {
			if c.Sequence != after+1 || c.Actor != "actor" {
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
	if err != nil || h.Count != 205 {
		t.Fatal(h.Count, err)
	}
	if h.StepCounts["build"] != 200 || h.StepCounts["test"] != 5 {
		t.Fatal("step counts depend on cycle page", h.StepCounts)
	}
	if h.StepOutcomes["build"] != "open" || h.StepOutcomes["test"] != "open" {
		t.Fatal("step outcomes depend on cycle page or alias another read", h.StepOutcomes)
	}
	if len(h.Cycles) > 50 {
		t.Fatal("unbounded page")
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
