package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsResumeTimingScopeAndBudget(t *testing.T) {
	s := testStore(t)
	_, input := resumeAcceptance(t, s)
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	path := r.Admission.Plan.Entries[0].Path
	requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: path, Status: stepmodel.StepRunning, StartedAt: new(r.CreatedAt)}}}))
	timing := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "observed", Sequence: 1,
		Attempts: []stepmodel.NativeAttemptTiming{{Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: new(r.CreatedAt)}}}}}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: timing, Steps: map[string]stepmodel.NativeTiming{path: timing}}))
	// A started terminal resume saves a rerun only after its successful verdict.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.status','passed'),status='passed' WHERE id=?`, r.ID)
	requireOK(t, err)
	// Unselected steps and diagnostic text must not be decoded by statistics.
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_timing VALUES(?,'step','outside','invalid'),(?,'detail','private','invalid')`, r.ID, r.ID)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Repositories: []string{r.Repo}, Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)}
	head := independentHead(t, s.readers)
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if got.Partial || got.Totals.RerunsAvoided != 1 || independentHead(t, s.readers) != head {
		t.Fatal("selected container receipt must count without writes", got)
	}
	// The new evidence read shares the existing payload/coverage boundary.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE native_timing SET value=json_set(value,'$.extra',?) WHERE run_id=? AND kind='step' AND path=?`, strings.Repeat("x", statsRowBytes), r.ID, path)
	requireOK(t, err)
	got, err = s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if !got.Partial || !strings.Contains(got.PartialReason, "row payload") || got.CoveredThrough != nil || got.Totals.RerunsAvoided != 0 {
		t.Fatal("oversized receipt escaped stats evidence budgets", got)
	}
}
