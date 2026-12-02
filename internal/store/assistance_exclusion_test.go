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
	case "held":
		since := s.options.Clock()
		body, err := json.Marshal(model.HeldNotice{Step: path, HeldSince: since, TTLSeconds: 3600})
		requireOK(t, err)
		_, err = eventForTest(t.Context(), s, stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHeld), RunID: r.ID, Repo: r.Repo, At: since, Data: body}, Dedupe: "notice"})
		requireOK(t, err)
	case "hold expired":
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome) VALUES(?,1,?,'','native','node','pod',1,?,?,'expired')`, r.ID, path, s.options.Clock().Format(timestampFormat), s.options.Clock().Format(timestampFormat))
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
	wantCount := int64(0)
	if cause == "hold expired" {
		wantCount = 1
	}
	if stored.Origin.AssistanceExclusion != want || stored.Origin.HasAssistance() != excluded || stored.Assistance.Count != wantCount {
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
	for _, tc := range []struct {
		name, step string
		failure    *stepmodel.FailureRecord
	}{
		{"missing", model.AssistanceUnknownStep, nil},
		{"named", "build", &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build", Name: "build"}},
		{"root", "", &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Name: "root"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			old, input := resumeAcceptance(t, s)
			body, err := json.Marshal(tc.failure)
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.failure',json(?)) WHERE id=?`, string(body), old.ID)
			requireOK(t, err)
			r, err := acceptForTest(t.Context(), s, input)
			requireOK(t, err)
			want := model.AssistanceExclusion{Reason: model.AssistanceResumed, Step: tc.step}
			if r.Origin.AssistanceExclusion != want || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
				t.Fatal("resume did not freeze predecessor failure identity", r.Origin.AssistanceExclusion, want)
			}
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			requireOK(t, s.Close())
			reopened, err := Open(t.Context(), s.path, testOptions())
			requireOK(t, err)
			defer reopened.Close()
			r, err = reopened.Run(t.Context(), r.ID)
			requireOK(t, err)
			if r.Origin.AssistanceExclusion != want || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
				t.Fatal("finish or reopen changed frozen resume identity", r.Origin.AssistanceExclusion, want)
			}
		})
	}
}

func TestAssistanceExclusionDelayedFinalization(t *testing.T) {
	for _, delay := range []time.Duration{40 * time.Second, 120 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			s, r := assistFixture(t)
			since := s.options.Clock()
			now := since
			s.options.Clock = func() time.Time { return now }
			body, err := json.Marshal(model.HeldNotice{Step: "build", HeldSince: since, TTLSeconds: 60})
			requireOK(t, err)
			_, err = eventForTest(t.Context(), s, stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHeld), RunID: r.ID, Repo: r.Repo, At: since, Data: body}, Dedupe: "held"})
			requireOK(t, err)
			now = since.Add(30 * time.Second)
			q := cycleIntent(r, "build", 1)
			q.Cycle.Operation, q.Argv, q.TimeoutS = "abandon", nil, 0
			r = cycleWriteForTest(t, s, "operator", q)
			ended := since.Add(31 * time.Second)
			requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{{NodeID: "build", Path: "build", Attempt: 1, PodUID: "pod-build", PodContinuity: true, Status: stepmodel.StepFailed, FinishedAt: &ended}}}))
			now = since.Add(delay)
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
			requireOK(t, s.Close())
			reopened, err := Open(t.Context(), s.path, testOptions())
			requireOK(t, err)
			defer reopened.Close()
			stored, err := reopened.Run(t.Context(), r.ID)
			requireOK(t, err)
			if stored.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: "held", Step: "build"}) {
				t.Fatal("finalization delay invented expiry after abandonment", stored.Origin)
			}
		})
	}
}

func TestAssistanceExclusionRepairsMissingCause(t *testing.T) {
	for _, operation := range []string{"intervention", "finish"} {
		t.Run(operation, func(t *testing.T) {
			s, r := assistFixture(t)
			r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
			// An older writer recorded the assistance flag without an explanation.
			execute(t, s.writer, `UPDATE runs SET origin=json_remove(origin,'$.assistance_exclusion') WHERE id='cycles'`)
			if operation == "intervention" {
				r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
			} else {
				requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
				var err error
				r, err = s.Run(t.Context(), r.ID)
				requireOK(t, err)
			}
			if r.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: "held", Step: "build"}) {
				t.Fatal("existing assistance flag suppressed missing explanation", r.Origin)
			}
		})
	}
}
