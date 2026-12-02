package store

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestAssistanceExclusionDurableCauses(t *testing.T) {
	for _, cause := range []string{"held", "hold expired", "pod replaced", "hold state unknown", "requested", "ordinary armed pass"} {
		t.Run(cause, func(t *testing.T) { checkDurableExclusion(t, cause) })
	}
}

func checkDurableExclusion(t *testing.T, cause string) {
	t.Helper()
	s := testStore(t)
	_, input := accepted(t, s, "seed")
	v := input.Prepared.View()
	v.RunID, v.Plan.Entries[0].HoldArmed = "reason", cause != "requested"
	input.Prepared, input.Request.ReceiveID = sealView(t, v), "reason"
	input.Request.Assist = new(true)
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	path := v.Plan.Entries[0].Path
	n := stateport.Node{NodeID: "node", Path: path, Attempt: 1, Status: stepmodel.StepPassed, PodUID: "pod", PodContinuity: true}
	switch cause {
	case "held", "hold expired":
		since := s.options.Clock()
		if cause == "hold expired" {
			since = since.Add(-2 * time.Hour)
		}
		body, err := json.Marshal(model.HeldNotice{Step: path, HeldSince: since, TTLSeconds: 3600})
		requireOK(t, err)
		_, err = eventForTest(t.Context(), s, stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHeld), RunID: r.ID, Repo: r.Repo, At: since, Data: body}, Dedupe: "notice"})
		requireOK(t, err)
	case "pod replaced":
		n.PodReplaced = true
	case "hold state unknown":
		n.PodContinuity = false
	}
	if cause != "requested" {
		requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{n}}))
	}
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, NativePhase: new(stepmodel.NativeSucceeded)}))
	// Change the underlying receipts after finish. Reads must use the committed decision.
	execute(t, s.writer, `DELETE FROM events WHERE kind='run.held'`)
	execute(t, s.writer, `DELETE FROM nodes WHERE run_id='reason'`)
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	stored, err := reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	want := model.AssistanceExclusion{Reason: cause, Step: path}
	excluded := cause != "requested" && cause != "ordinary armed pass"
	if !excluded {
		want = model.AssistanceExclusion{}
	}
	if stored.Origin.AssistanceExclusion != want || stored.Origin.HasAssistance() != excluded || stored.Assistance.Count != 0 {
		t.Fatal("frozen exclusion cause lost", stored.Origin, want)
	}
}

func TestAssistanceExclusionCycleAndRoot(t *testing.T) {
	for _, step := range []string{"build", ""} {
		t.Run(map[bool]string{true: "root", false: "build"}[step == ""], func(t *testing.T) {
			s := testStore(t)
			_, input := accepted(t, s, "seed")
			v := input.Prepared.View()
			v.RunID, v.Plan.Entries[0].Path = "cycle-reason", step
			input.Prepared, input.Request.ReceiveID = sealView(t, v), "cycle-reason"
			input.Request.Assist = new(true)
			r, err := acceptForTest(t.Context(), s, input)
			requireOK(t, err)
			requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, runBinding(r)))
			r, err = s.Run(t.Context(), r.ID)
			requireOK(t, err)
			q := cycleIntent(r, step, 1)
			q.NodeID = "native"
			r = cycleWriteForTest(t, s, "operator", q)
			want := model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: step}
			if r.Origin.AssistanceExclusion != want {
				t.Fatal("cycle did not freeze held step", r.Origin)
			}
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			requireOK(t, s.Close())
			reopened, err := Open(t.Context(), s.path, testOptions())
			requireOK(t, err)
			defer reopened.Close()
			r, err = reopened.Run(t.Context(), r.ID)
			requireOK(t, err)
			if r.Origin.AssistanceExclusion != want {
				t.Fatal("finish changed cycle cause", r.Origin)
			}
		})
	}
}

func TestAssistanceExclusionResumed(t *testing.T) {
	s := testStore(t)
	old, input := resumeAcceptance(t, s)
	// The predecessor's failed step is the resume point, independent of later nodes.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.failure',json('{"failed_step":"build","failed_step_name":"build","failure_class":"command"}')) WHERE id=?`, old.ID)
	requireOK(t, err)
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	r, err = reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if r.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistanceResumed, Step: "build"}) || !r.Origin.HasAssistance() {
		t.Fatal("resume lost frozen cause and step", r.Origin)
	}
}
