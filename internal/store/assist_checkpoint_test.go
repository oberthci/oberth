package store

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistCycleBackupRestore(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	sealed := checkpointIntent(r, 1)
	sealed.Cycle.PassedBeforePatch = []string{"test"}
	sealed.Cycle.PrePatchInFlight = []string{"build"}
	r = cycleWriteForTest(t, s, "fixer", sealed)
	r = cycleWriteForTest(t, s, "observer", cycleResult(cycleIntent(r, "build", 1), "failed"))
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 2))
	if r.Assistance.Patch.Version != 1 || r.Assistance.Patch.Digest != strings.Repeat("c", 64) {
		t.Fatal("empty latest cycle hid the last patch checkpoint", r.Assistance)
	}
	q := checkpointIntent(r, 2)
	q.Cycle.Patch.State, q.Cycle.Patch.Digest = "blocked", strings.Repeat("d", 64)
	r = cycleWriteForTest(t, s, "fixer", q)
	if r.Assistance.Patch.Version != 1 || r.Assistance.Patch.State != "sealed" {
		t.Fatal("blocked checkpoint hid the sealed chain head", r.Assistance)
	}
	clone := r.Clone()
	clone.Assistance.Patch.Files[0] = "changed"
	clone.Assistance.Cycles[0].Patch.Files[0] = "changed"
	if r.Assistance.Patch.Files[0] != "source.txt" || r.Assistance.Cycles[0].Patch.Files[0] != "source.txt" {
		t.Fatal("patch metadata clone aliases history")
	}
	var archive bytes.Buffer
	_, err := s.Snapshot(t.Context(), backupOptions(s), &archive)
	requireOK(t, err)
	path := filepath.Join(t.TempDir(), "restored.sqlite")
	_, err = backupForTest(t, s).Restore(t.Context(), restoreRequest(s, path), bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	restored, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, restored.Close()) }()
	got, err := restored.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(r.Assistance, got.Assistance) || !reflect.DeepEqual(r.Origin, got.Origin) || !reflect.DeepEqual(got.Origin.PrePatchInFlight, []string{"build"}) {
		t.Fatal("restore lost cycles, source invalidation or attribution", got.Assistance, got.Origin)
	}
	audit, head, err := s.Audit(t.Context(), 0, 200)
	requireOK(t, err)
	restoredAudit, restoredHead, err := restored.Audit(t.Context(), 0, 200)
	requireOK(t, err)
	if !reflect.DeepEqual(audit, restoredAudit) || head != restoredHead {
		t.Fatal("backup lost cycle attribution or audit linkage")
	}
}

func TestAssistCheckpointRollbackAndFixedCauses(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	q := checkpointIntent(r, 1)
	q.Cycle.PassedBeforePatch = []string{"test"}
	q.Cycle.PrePatchInFlight = []string{"build"}
	execute(t, s.writer, `CREATE TRIGGER reject_checkpoint BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'audit refused'); END`)
	if err := s.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err == nil {
		t.Fatal("failed checkpoint audit committed")
	}
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(r.Assistance, after.Assistance) || after.Revision != r.Revision || len(after.Origin.PassedBeforePatch)+len(after.Origin.PrePatchInFlight) != 0 {
		t.Fatal("checkpoint leaked before its audit committed", after.Assistance)
	}
	execute(t, s.writer, `DROP TRIGGER reject_checkpoint`)
	q.Cycle.Cause, q.Cycle.Exit = "exec_failed", new(9)
	r = cycleWriteForTest(t, s, "fixer", q)
	if r.Assistance.Cycles[0].Cause != "exec_failed" || *r.Assistance.Cycles[0].Exit != 9 || r.Assistance.Cycles[0].Outcome != "open" {
		t.Fatal("failing inspection did not keep its cause and hold", r.Assistance)
	}
	for _, change := range []func(*stateport.HoldAction){
		func(q *stateport.HoldAction) { q.Cycle.Cause = "stderr contains private material" },
		func(q *stateport.HoldAction) { q.Cycle.Patch.Files = []string{"../outside"} },
		func(q *stateport.HoldAction) { q.Cycle.Patch.Size = 4<<20 + 1 },
		func(q *stateport.HoldAction) { q.Cycle.Patch.State = "ready" },
		func(q *stateport.HoldAction) { q.Cycle.Patch.Digest = "not a digest" },
		func(q *stateport.HoldAction) { q.Cycle.NativeUID = "replacement" },
		func(q *stateport.HoldAction) { q.Cycle.BeforeDigest = strings.Repeat("e", 64) },
	} {
		q = checkpointIntent(r, 1)
		change(&q)
		if err := s.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err == nil {
			t.Fatal("invalid checkpoint changed durable state", q.Cycle)
		}
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='arbitrary text' WHERE run_id=?`, r.ID)
	if err == nil {
		t.Fatal("schema accepted a non-code cause")
	}
}
