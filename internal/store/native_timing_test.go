package store

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func timingRun(t *testing.T, s *Store, id string) stateport.Run {
	t.Helper()
	r, _ := accepted(t, s, id)
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, runBinding(r)))
	r, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	return r
}

func TestNativeTimingStorageOmissionsSurviveLaterBatches(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := timingRun(t, s, "timing-omissions")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1}
	b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v}
	for i := range 18 {
		b.Details = append(b.Details, stateport.BoundNativeDetail(fmt.Sprint(i)+strings.Repeat("x", 15000)))
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	first, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if first.Omitted.Details == 0 {
		t.Fatal("dictionary cap was not exercised")
	}
	b.Workflow.Sequence++
	b.Details = []stateport.NativeDetail{stateport.BoundNativeDetail("next" + strings.Repeat("x", 15000))}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	second, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	b.Workflow.Sequence++
	b.Details = nil
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	last, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if second.Omitted.Details != first.Omitted.Details+1 || last.Omitted.Details != second.Omitted.Details {
		t.Fatal("later batch erased durable omission counts", first.Omitted, second.Omitted, last.Omitted)
	}
}

func TestNativeTimingIsBoundSilentAndSurvivesBackup(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := timingRun(t, s, "timing")
	watch := s.Subscribe(stateport.ChangeScope{All: true})
	defer watch.Close()
	before, err := s.Events(t.Context(), stateport.EventFilter{Limit: 500})
	requireOK(t, err)
	head := independentHead(t, s.readers)
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1, Incomplete: true, Cutoff: new(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))}
	b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"build": v}, Details: []stateport.NativeDetail{stateport.BoundNativeDetail("private scheduler text")}}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	assertHint(t, watch, false)
	after, err := s.Events(t.Context(), stateport.EventFilter{Limit: 500})
	requireOK(t, err)
	current, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if before.LatestID != after.LatestID || independentHead(t, s.readers) != head || current.Revision != r.Revision {
		t.Fatal("receipt changed public/control state")
	}
	want, err := s.NativeTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	b.Workflow.Sequence = 2
	b.Steps["build"] = stepmodel.NativeTiming{WorkflowUID: "foreign", Process: "process", Sequence: 2}
	if err := s.SaveNativeTiming(t.Context(), b); err == nil {
		t.Fatal("foreign receipt accepted")
	}
	unchanged, err := s.NativeTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	if !reflect.DeepEqual(want, unchanged) {
		t.Fatal("rejected UID changed previous receipt")
	}
	var dictionaryBefore string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM native_timing WHERE run_id=? AND kind='detail'`, r.ID).Scan(&dictionaryBefore))
	var archive bytes.Buffer
	_, err = s.Snapshot(t.Context(), backupOptions(s), &archive)
	requireOK(t, err)
	destination := filepath.Join(t.TempDir(), "restored.sqlite")
	_, err = backupForTest(t, s).Restore(t.Context(), stateport.RestoreRequest{Options: backupOptions(s), Destination: destination}, &archive)
	requireOK(t, err)
	other, err := Open(t.Context(), destination, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, other.Close()) }()
	var dictionaryAfter string
	requireOK(t, other.readers.QueryRowContext(t.Context(), `SELECT value FROM native_timing WHERE run_id=? AND kind='detail'`, r.ID).Scan(&dictionaryAfter))
	if dictionaryBefore != dictionaryAfter {
		t.Fatal("backup changed dictionary bytes")
	}
	got, err := other.NativeTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("backup lost receipt", want, got)
	}
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: current.Revision, Status: stepmodel.RunPassed}))
	requireOK(t, s.BeginPurge(t.Context(), stateport.Action{Actor: "operator"}, r.ID, "timing-purge"))
	requireOK(t, s.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, r.ID, "timing-purge"))
	requireOK(t, s.RetainEvents(t.Context(), time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC).Add(time.Hour), time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC).Add(time.Hour)))
	got, err = s.NativeTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("event pruning removed receipt")
	}
}

func TestNativeTimingBoundsKeysAndDictionaryPerRun(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "timing-limit")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1, Incomplete: true, Cutoff: new(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))}
	b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{}}
	for i := range stateport.NativeTimingKeys + 1 {
		b.Steps[fmt.Sprintf("build(%04d)", i)] = v
	}
	for i := range 40 {
		b.Details = append(b.Details, stateport.BoundNativeDetail(fmt.Sprint(i)+strings.Repeat("diagnostic", 1000)))
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	var count, total, largest, dictionary int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=? AND kind='step'`, r.ID).Scan(&count))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT sum(length(CAST(value AS BLOB))+length(path)),max(length(CAST(value AS BLOB))+length(path)) FROM native_timing WHERE run_id=? AND kind!='detail'`, r.ID).Scan(&total, &largest))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT sum(length(CAST(value AS BLOB))+length(path)) FROM native_timing WHERE run_id=? AND kind='detail'`, r.ID).Scan(&dictionary))
	if count != stateport.NativeTimingKeys || largest > stateport.NativeTimingBytes || dictionary > stateport.NativeDictionaryBytes || total+dictionary > (stateport.NativeTimingKeys+1)*stateport.NativeTimingBytes+stateport.NativeDictionaryBytes {
		t.Fatal("receipt storage escaped per-run limits", count, total, largest, dictionary)
	}
	workflow, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if workflow.Omitted.Keys == 0 || workflow.Omitted.Details == 0 {
		t.Fatal("overflow was silent", workflow)
	}
}
