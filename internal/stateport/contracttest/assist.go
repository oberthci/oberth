package contracttest

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func assistIntent(r stateport.Run) stateport.HoldAction {
	return stateport.HoldAction{RunID: r.ID, Step: "build", NodeID: "node", PodUID: "pod-uid", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "exec", Generation: 1, NativeUID: r.Origin.NativeUID()}, Revision: r.Revision, Argv: []string{"diagnose", "build"}, TimeoutS: 60}
}
func HoldStore(t *testing.T, p HoldPort, r stateport.Run) {
	t.Helper()
	a := stateport.Action{Actor: r.Origin.Actor, Reason: "inspection audit"}
	q := assistIntent(r)
	checkAssistInputs(t, p, r)
	q.Revision++
	if p.Assist(t.Context(), a, q) == nil {
		t.Fatal("stale inspection audit accepted")
	}
	q.Revision = r.Revision
	mustRun(t, p.Assist(t.Context(), a, q))
	if p.Assist(t.Context(), a, q) == nil {
		t.Fatal("inspection audit revision reused")
	}
}
func checkMovingHolds(t *testing.T, f RunFixture) {
	p := moving(t, f)
	r := assistCycleRun(t, f)
	q := assistIntent(r)
	q.Kind, q.Cycle, q.Argv, q.TimeoutS = "abandon", nil, nil, 0
	mustRun(t, p.Assist(t.Context(), stateport.Action{Actor: r.Origin.Actor}, q))
	r, err := p.Run(t.Context(), r.ID)
	mustRun(t, err)
	if r.Origin.Assisted {
		t.Fatal("release guessed an inspection outcome")
	}
	HoldStore(t, p, r)
	requireMovingAudit(t, f, "run.assist")
	for _, a := range f.Audit(t) {
		if a.Action != "run.assist" {
			continue
		}
		var got stateport.HoldAudit
		if json.Unmarshal([]byte(a.Details), &got) == nil && reflect.DeepEqual(got, assistIntent(r).Audit("inspection audit")) {
			if strings.Contains(a.Details, "diagnose") {
				t.Fatal("raw argv in audit", a)
			}
			return
		}
	}
	t.Fatal("inspection audit omitted attempt, count or digest")
}
func checkAssistRollback(t *testing.T, f RunFixture) {
	p := moving(t, f)
	r := assistCycleRun(t, f)
	movingFails(t, f, func(a stateport.Action) error { return p.Assist(t.Context(), a, assistIntent(r)) })
	got, err := p.Run(t.Context(), r.ID)
	mustRun(t, err)
	if got.Origin.Assisted || got.Revision != r.Revision {
		t.Fatal("refused audit escaped transaction", got)
	}
}

func checkAssistInputs(t *testing.T, p HoldPort, r stateport.Run) {
	t.Helper()
	a := stateport.Action{Actor: r.Origin.Actor}
	for _, change := range []func(*stateport.HoldAction){
		func(q *stateport.HoldAction) { q.Kind = "continue" },
		func(q *stateport.HoldAction) { q.Kind = "patch" },
		func(q *stateport.HoldAction) { q.NodeID = "" },
		func(q *stateport.HoldAction) { q.PodUID = "" },
		func(q *stateport.HoldAction) { q.Step = "unadmitted" },
		func(q *stateport.HoldAction) { q.Argv = nil },
		func(q *stateport.HoldAction) { q.Argv = []string{""} },
		func(q *stateport.HoldAction) { q.Argv = make([]string, 257); q.Argv[0] = "true" },
		func(q *stateport.HoldAction) { q.TimeoutS = 0 },
		func(q *stateport.HoldAction) { q.TimeoutS = 901 },
	} {
		q := assistIntent(r)
		change(&q)
		if err := p.Assist(t.Context(), a, q); err == nil {
			t.Fatal("invalid inspection audit accepted", q)
		}
	}
	if p.Assist(t.Context(), stateport.Action{}, assistIntent(r)) == nil {
		t.Fatal("inspection audit accepted an empty actor")
	}
}
