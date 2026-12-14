package contracttest

import (
	"context"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type holdReleaseReader interface {
	HoldRelease(context.Context, stateport.HoldAction) (string, error)
	HoldReleased(context.Context, string, *string, string) (bool, error)
}

func checkHoldReleaseCompletion(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	p, ok := f.Port.(holdReleaseReader)
	if !ok {
		t.Fatal("fixture lacks release reads")
	}
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS, q.Category = "abandon", nil, 0, "infra"
	r = writeCycle(t, f, "operator", q)
	released, err := p.HoldReleased(t.Context(), r.ID, new("build"), r.Origin.NativeUID())
	mustRun(t, err)
	if released {
		t.Fatal("intent was treated as completion")
	}
	mustRun(t, f.Port.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	q.Revision = r.Revision
	requireCycleRefusal(t, f, r, q)
	q.Cycle.Operation = "abandon_ack"
	q.Revision--
	checkReleaseAckIdentity(t, f, r, q)
	mustRun(t, moving(t, f).Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
	r, err = f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	state, err := p.HoldRelease(t.Context(), q)
	mustRun(t, err)
	if state != "released" || r.Status != stepmodel.RunFailed || r.Assistance.Count != 0 {
		t.Fatal("completion changed native result or lost acknowledgement", r, state)
	}
	before := f.Audit(t)
	again := writeCycle(t, f, "operator", q)
	if !reflect.DeepEqual(r, again) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("duplicate completion wrote again")
	}
	checkReleasedHoldScope(t, p, r)
	checkReleaseReadScope(t, f, r, q)
	q.Revision, q.Cycle.Operation = r.Revision, "abandon"
	err = moving(t, f).Assist(t.Context(), stateport.Action{Actor: "operator"}, q)
	if publicerr.Classify(err).Reason() != "hold already released" {
		t.Fatal("terminal duplicate lost specific refusal", err)
	}
}

func checkReleaseAckIdentity(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	for _, field := range []string{"workflow", "pod", "node", "generation"} {
		other := q
		change := *q.Cycle
		other.Cycle = &change
		switch field {
		case "workflow":
			change.NativeUID += "-other"
		case "pod":
			other.PodUID += "-other"
		case "node":
			other.NodeID = "other"
		case "generation":
			change.Generation++
		}
		requireCycleRefusal(t, f, r, other)
	}
}

func checkReleasedHoldScope(t *testing.T, p holdReleaseReader, r stateport.Run) {
	for name, q := range map[string][3]string{
		"exact":          {r.ID, "build", r.Origin.NativeUID()},
		"implicit step":  {r.ID, "", r.Origin.NativeUID()},
		"other run":      {"other", "build", r.Origin.NativeUID()},
		"other step":     {r.ID, "test", r.Origin.NativeUID()},
		"empty path":     {r.ID, "", r.Origin.NativeUID()},
		"other workflow": {r.ID, "build", "other"},
	} {
		var step *string
		if name != "implicit step" {
			step = new(q[1])
		}
		got, err := p.HoldReleased(t.Context(), q[0], step, q[2])
		mustRun(t, err)
		if got != (name == "exact" || name == "implicit step") {
			t.Fatal("completion diagnostic crossed scope", name, got)
		}
	}
}

func checkReleaseReadScope(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	p := f.Port.(holdReleaseReader)
	for _, field := range []string{"unknown generation", "next generation", "workflow", "pod", "node", "run"} {
		other := q
		change := *q.Cycle
		other.Cycle = &change
		change.Generation = 0
		switch field {
		case "next generation":
			change.Generation = 2
		case "workflow":
			change.NativeUID += "-other"
		case "pod":
			other.PodUID += "-other"
		case "node":
			other.NodeID += "-other"
		case "run":
			other.RunID += "-other"
		}
		got, err := p.HoldRelease(t.Context(), other)
		mustRun(t, err)
		if (got == "released") != (field == "unknown generation") {
			t.Error("release read crossed native scope", field, got)
		}
		if field == "unknown generation" {
			requireCycleRefusal(t, f, r, other)
		}
	}
}

func checkRootHoldReleasePaths(t *testing.T, f RunFixture) {
	r := assistCyclePlanRun(t, f, true)
	p := f.Port.(holdReleaseReader)
	// A root's new public name is not its durable action path.
	named := cycleIntent(r, r.Admission.Plan.Entries[0].Name, 1)
	if err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "operator"}, named); err == nil {
		t.Fatal("hold action accepted a display name as a plan path")
	}
	sibling := cycleIntent(r, "test", 1)
	sibling.Cycle.Operation, sibling.Argv, sibling.TimeoutS, sibling.Category = "abandon", nil, 0, "infra"
	r = writeCycle(t, f, "operator", sibling)
	sibling.Cycle.Operation = "abandon_ack"
	r = writeCycle(t, f, "operator", sibling)
	rootPath := r.Admission.Plan.StepPath(r.Admission.Plan.Entries[0].Name)
	released, err := p.HoldReleased(t.Context(), r.ID, new(rootPath), r.Origin.NativeUID())
	mustRun(t, err)
	if released {
		t.Fatal("named root selected sibling release")
	}
	root := cycleIntent(r, "", 1)
	root.NodeID, root.PodUID = "root", "root-pod"
	r = writeCycle(t, f, "operator", root)
	if r.Assistance.StepCounts[""] != 1 {
		t.Fatal("empty-path record lost its counter", r.Assistance)
	}
	root.Cycle.Operation, root.Argv, root.TimeoutS, root.Category = "abandon", nil, 0, "infra"
	r = writeCycle(t, f, "operator", root)
	root.Cycle.Operation = "abandon_ack"
	r = writeCycle(t, f, "operator", root)
	released, err = p.HoldReleased(t.Context(), r.ID, new(rootPath), r.Origin.NativeUID())
	mustRun(t, err)
	if !released {
		t.Fatal("named root lost its empty-path acknowledgement")
	}
}
