package contracttest

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkPatchInvalidation(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	r = writeCycle(t, f, "fixer", cycleIntent(r, "build", 1))
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "checkpoint"
	q.Cycle.BeforeDigest, q.Cycle.AfterDigest = strings.Repeat("a", 64), strings.Repeat("b", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("c", 64), Files: []string{"F"}}
	q.Cycle.PassedBeforePatch = []string{"test"}
	writeCycle(t, f, "fixer", q)
	// Repeating a checkpoint or completing the held step cannot clear the fact.
	writeCycle(t, f, "fixer", q)
	r = writeCycle(t, f, "observer", cycleResult(q, "passed"))
	r = writeCycle(t, f, "fixer", cycleIntent(r, "build", 2))
	if !reflect.DeepEqual(r.Origin.PassedBeforePatch, []string{"test"}) {
		t.Fatal("lost or duplicated invalidated pass", r.Origin)
	}
	copy := r.Clone()
	copy.Origin.PassedBeforePatch[0] = "changed"
	if r.Origin.PassedBeforePatch[0] != "test" {
		t.Fatal("clone aliases invalidation")
	}
	q.Revision, q.Cycle.Generation = r.Revision, 2
	q.Cycle.PassedBeforePatch = []string{"outside-plan"}
	if err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err == nil {
		t.Fatal("unplanned invalidation was accepted")
	}
	after, err := f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	if !reflect.DeepEqual(r, after) {
		t.Fatal("refusal changed patch or invalidation")
	}
}
