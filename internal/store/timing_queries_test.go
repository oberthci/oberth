package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingReadsOnlyCurrentBinding(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "binding-query")
	probe := probeProgressWriter(t, s)
	queries, err := prepareTimingStatements(t.Context(), s.writer, s.readers)
	requireOK(t, err)
	original := s.timing
	s.timing = queries
	t.Cleanup(func() { s.timing = original; requireOK(t, queries.close()) })
	probe.takePrepares()
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1}
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: value}
	for sequence := uint64(1); sequence <= 2; sequence++ {
		batch.Workflow.Sequence = sequence
		requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	}
	reads := probe.take()
	if len(reads) != 2 {
		t.Fatal("workflow receipt repeated database reads", reads)
	}
	for _, q := range reads {
		if strings.Contains(q, "FROM runs") && !strings.HasPrefix(q, "SELECT r.origin,t.value") {
			t.Fatal("receipt decoded unrelated run state", q)
		}
	}
	if prepares := probe.takePrepares(); len(prepares) != 0 {
		t.Fatal("receipt reparsed prepared statements", prepares)
	}
	batch.Steps = map[string]stepmodel.NativeTiming{"build": batch.Workflow}
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	if reads := probe.take(); len(reads) != 1 {
		t.Fatal("step receipt repeated its selected snapshot", reads)
	}
	batch.Steps = nil
	// A resume owner cannot inherit the old Workflow UID, even while its new
	// binding is empty. The transaction must reread the committed origin.
	origin := model.RunOrigin{WorkflowUID: value.WorkflowUID, ResumedFrom: "old-run"}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id=?`, encode(origin), r.ID)
	requireOK(t, err)
	batch.Workflow.Sequence = 3
	if err := s.SaveNativeTiming(t.Context(), batch); err == nil {
		t.Fatal("receipt reused the pre-resume binding")
	}
	origin.ResumeUID = "resume-workflow"
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id=?`, encode(origin), r.ID)
	requireOK(t, err)
	batch.Workflow.WorkflowUID = origin.ResumeUID
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	stored, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if stored.WorkflowUID != origin.ResumeUID || stored.Sequence != 3 {
		t.Fatal("receipt lost the current resume binding", stored)
	}
}

func TestNativeTimingDictionaryReusesStatements(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "dictionary-queries")
	probe := probeProgressWriter(t, s)
	queries, err := prepareTimingStatements(t.Context(), s.writer, s.readers)
	requireOK(t, err)
	original := s.timing
	s.timing = queries
	t.Cleanup(func() { s.timing = original; requireOK(t, queries.close()) })
	probe.takePrepares()
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"build": value}, Details: []stateport.NativeDetail{stateport.BoundNativeDetail("native detail")}}
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	if reads := probe.take(); len(reads) != 1 {
		t.Fatal("dictionary and key budgets used separate reads", reads)
	}
	if prepares := probe.takePrepares(); len(prepares) != 0 {
		t.Fatal("dictionary reparsed statements in the writer", prepares)
	}
	page, err := s.RunTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	if page.Workflow.Sequence != 1 || page.Steps["build"].Sequence != 1 {
		t.Fatal("prepared dictionary lost receipts", page)
	}
}
