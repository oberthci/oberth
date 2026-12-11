package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistPickupDurableAndIdempotent(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "pickup", nil, 0
	r = cycleWriteForTest(t, s, "first-agent", q)
	head := independentHead(t, s.readers)
	q.Revision = r.Revision
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "second-agent"}, q))
	got, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if got.Revision != r.Revision || got.Assistance.Count != 1 || got.Assistance.Cycles[0].Actor != "first-agent" || independentHead(t, s.readers) != head {
		t.Fatal("repeat read changed pickup", got.Assistance)
	}
	if !got.Origin.Assisted {
		t.Fatal("pickup lost assistance taint")
	}
	// The same generation's exec and resume remain one cycle.
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(got, "build", 1))
	r = cycleWriteForTest(t, s, "native", cycleResult(cycleIntent(r, "build", 1), "passed"))
	q.Revision = r.Revision
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "late-reader"}, q))
	h, err := s.AssistHistory(t.Context(), r.ID, 1, 1)
	requireOK(t, err)
	if len(h.Cycles) != 0 || h.Count != 1 || h.StepOutcomes["build"] != "passed" {
		t.Fatal("paged history lost complete step outcome", h)
	}
}

func TestAssistUntouchedAbandon(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "abandon", nil, 0
	head := independentHead(t, s.readers)
	got := cycleWriteForTest(t, s, "agent", q)
	if got.Assistance.Count != 0 || got.Origin.Assisted || got.Revision != r.Revision+1 || head == independentHead(t, s.readers) {
		t.Fatal("untouched abandon counted or tainted assistance", got)
	}
}

func TestAssistLatestOutcomeBeyondHistoryPage(t *testing.T) {
	s, r := assistFixture(t)
	for generation := int64(1); generation <= 205; generation++ {
		q := cycleIntent(r, "build", generation)
		cycleWriteForTest(t, s, "agent", q)
		result := "failed"
		if generation == 205 {
			result = "passed"
		}
		r = cycleWriteForTest(t, s, "native", cycleResult(q, result))
	}
	for _, after := range []int64{0, 200, 205} {
		h, err := s.AssistHistory(t.Context(), r.ID, after, 1)
		requireOK(t, err)
		if h.Count != 205 || h.StepCounts["build"] != 205 || h.StepOutcomes["build"] != "passed" {
			t.Fatal("latest outcome was bounded by history page", h)
		}
	}
}

func TestAssistPickupKeepsBannerAudit(t *testing.T) {
	s, r := assistFixture(t)
	pickup := cycleIntent(r, "build", 1)
	pickup.Cycle.Operation, pickup.Argv, pickup.TimeoutS = "pickup", nil, 0
	cycleWriteForTest(t, s, "log-reader", pickup)
	exec := cycleIntent(r, "build", 1)
	exec.Argv = []string{"repair", "fixture-private-value"}
	cycleWriteForTest(t, s, "pusher", exec)
	receipt := cycleIntent(r, "build", 1)
	receipt.Argv, receipt.TimeoutS = nil, 0
	receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: r.Origin.NativeUID(), Generation: 1, Exit: new(0), ExecSHA256: exec.Audit("").ArgvSHA256}
	cycleWriteForTest(t, s, "pusher", receipt)
	resume := cycleIntent(r, "build", 1)
	resume.Cycle.Operation, resume.Argv, resume.TimeoutS = "resume", nil, 0
	resume.FailedExit, resume.Note = new(7), "reviewed live fix"
	cycleWriteForTest(t, s, "resumer", resume)
	cycle, banner, err := s.AssistBanner(t.Context(), resume)
	requireOK(t, err)
	if cycle.Sequence != 1 || cycle.Actor != "log-reader" || cycle.Outcome != "open" {
		t.Fatal("pickup split the live fix cycle", cycle)
	}
	for _, fact := range []string{"assist cycle 1 (operator log-reader)", "- failed: exit 7", fmt.Sprintf("audit %d] -> exit 0", assistExecAuditID(t, s, exec)), "operator note: reviewed live fix", "resuming step\n"} {
		if !strings.Contains(banner, fact) {
			t.Fatal("pickup lost audited banner detail", fact, banner)
		}
	}
	if strings.Count(banner, "- exec: ") != 1 || strings.Contains(banner, "fixture-private-value") {
		t.Fatal("pickup fabricated or exposed an exec", banner)
	}
	var reader, pickedAt string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT actor,created_at FROM audit WHERE resource_id=? AND action='run.assist' AND json_extract(details,'$.Cycle.Operation')='pickup'`, r.ID).Scan(&reader, &pickedAt))
	if reader != "log-reader" || pickedAt == "" {
		t.Fatal("pickup lost its separate reader/time fact", reader, pickedAt)
	}
	history, err := s.AssistHistory(t.Context(), r.ID, 0, 1)
	requireOK(t, err)
	if history.Count != 1 || history.StepCounts["build"] != 1 {
		t.Fatal("banner and wrench cycle counts diverged", history)
	}
}
