package contracttest

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type assistCycleReader interface {
	AssistCycle(context.Context, stateport.HoldAction) (model.AssistCycle, error)
	OpenAssistCycle(context.Context, string, string) (model.AssistCycle, error)
}

func checkCycleReceipts(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	reader, ok := f.Port.(assistCycleReader)
	if !ok {
		t.Fatal("fixture lacks cycle receipts")
	}
	for generation := int64(1); generation <= 201; generation++ {
		r = writeCycle(t, f, "fixer", cycleIntent(r, "build", generation))
	}
	r = writeCycle(t, f, "tester", cycleIntent(r, "test", 1))
	q := cycleIntent(r, "build", 201)
	cycle, err := reader.AssistCycle(t.Context(), q)
	mustRun(t, err)
	if cycle.Sequence != 201 || cycle.Generation != 201 || cycle.NodeID != "build" {
		t.Fatal("receipt came from the bounded prefix or wrong identity", cycle)
	}
	for _, node := range []string{"test", "build"} {
		open, err := reader.OpenAssistCycle(t.Context(), r.ID, node)
		mustRun(t, err)
		if open.NodeID != node || open.Outcome != "open" {
			t.Fatal("open receipt selected the wrong node or closed generation", open)
		}
	}
	missing, err := reader.OpenAssistCycle(t.Context(), r.ID, "absent")
	mustRun(t, err)
	if missing.Sequence != 0 {
		t.Fatal("missing node acquired a cycle", missing)
	}
	q.PodUID = "different-pod"
	if _, err := reader.AssistCycle(t.Context(), q); err == nil {
		t.Fatal("receipt crossed the Pod binding")
	}
}

func checkPatchReleaseOrder(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	r = writeCycle(t, f, "first", cycleIntent(r, "build", 1))
	r = writeCycle(t, f, "second", cycleIntent(r, "test", 1))
	q := cycleIntent(r, "test", 1)
	q.Argv = nil
	q.TimeoutS = 0
	q.Cycle.Operation = "checkpoint"
	q.Cycle.BeforeDigest = strings.Repeat("a", 64)
	q.Cycle.AfterDigest = strings.Repeat("b", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("c", 64), Files: []string{"b"}}
	r = writeCycle(t, f, "second", q)
	q = cycleIntent(r, "build", 1)
	q.Argv = nil
	q.TimeoutS = 0
	q.Cycle.Operation = "checkpoint"
	q.Cycle.BeforeDigest = strings.Repeat("b", 64)
	q.Cycle.AfterDigest = strings.Repeat("d", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("e", 64), Files: []string{"a", "b"}}
	r = writeCycle(t, f, "first", q)
	if r.Assistance.Patch.Version != 1 || r.Assistance.Patch.Digest != strings.Repeat("e", 64) {
		t.Fatal("max sequence hid last sibling release", r.Assistance.Patch)
	}
	head, err := f.Port.(interface {
		AssistPatchHead(context.Context, string) (model.AssistCycle, error)
	}).AssistPatchHead(t.Context(), r.ID)
	mustRun(t, err)
	if head.AfterDigest != strings.Repeat("d", 64) || head.Sequence != 1 {
		t.Fatal("exact chain head reader lost release order", head)
	}
}
