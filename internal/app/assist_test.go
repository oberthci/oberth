package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestAssistPushReachesAuthorityAndNativePreparation(t *testing.T) {
	t.Parallel()
	for _, gated := range []bool{true, false} {
		t.Run(map[bool]string{true: "gated", false: "receive_replay"}[gated], func(t *testing.T) { checkAssistPush(t, gated) })
	}
}
func checkAssistPush(t *testing.T, gated bool) {
	t.Helper()
	f := newFixture(t)
	preparations := expectAssist(t, f, true)
	s := f.new(t)
	r := receive()
	r.Source = f.source
	r.Updates[0].Request.Assist = new(true)
	other := r.Updates[0]
	other.Request.RunID, other.Request.Ref.Name = "r2", "refs/heads/other"
	r.Updates = append(r.Updates, other)
	if gated {
		if _, err := s.Gate(t.Context(), r); err != nil {
			t.Fatal("assist option refused the push", err)
		}
	}
	for range 2 {
		result, err := s.Deliver(t.Context(), r)
		assertAssistPushStarted(t, result, err)
	}
	if *preparations != 2 || f.prepares.Load() != 2 || f.creates.Load() != 2 {
		t.Fatal("replay repeated preparation or native creation")
	}
	if r.Updates[0].Request.Assist == nil || !*r.Updates[0].Request.Assist || r.Updates[1].Request.Assist == nil || !*r.Updates[1].Request.Assist {
		t.Fatal("push caller's option was mutated")
	}
}
func assertAssistPushStarted(t *testing.T, result app.PushResult, err error) {
	t.Helper()
	if err != nil || len(result.Outcomes) != 2 {
		t.Fatal("assist option prevented submission", result, err)
	}
	assertAssistWarning(t, result, 0)
	for _, outcome := range result.Outcomes {
		if outcome.State != "started" {
			t.Fatal("run did not start", outcome)
		}
	}
}

func TestPushWithoutAssistHasNoAssistWarning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	preparations := expectAssist(t, f, false)
	s := f.new(t)
	r := f.gate(t, s)
	result, err := s.Deliver(t.Context(), r)
	if err != nil || f.creates.Load() != 1 || *preparations != 1 {
		t.Fatal("ordinary push did not run", result, err)
	}
	assertAssistWarning(t, result, 0)
}

func TestManualAndInspectPreparationPropagateAssist(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	preparations := expectAssist(t, f, true)
	s := f.new(t)
	r := request()
	r.Assist = new(true)
	if _, err := s.Check(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	q := startRequest("assist-manual", r)
	q.Request.Assist = new(true)
	result, err := s.StartRun(t.Context(), q)
	if err != nil || result.State != "started" || *preparations != 2 {
		t.Fatal(result, err)
	}
}

func expectAssist(t *testing.T, f *fixture, want bool) *int {
	t.Helper()
	f.d.Preparation.Assist = true
	load := f.authority.LoadFunc
	f.authority.LoadFunc = func(ctx context.Context, scope app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		if scope.Assist != want {
			t.Errorf("authority assist = %t, want %t", scope.Assist, want)
		}
		return load(ctx, scope)
	}
	calls := new(int)
	hooks := f.native.Hook
	f.native.HookFunc = func(p nativebinding.Preparation) admissioncontract.PrepareHooks {
		*calls++
		if p.Assist != want {
			t.Errorf("native preparation assist = %t, want %t", p.Assist, want)
		}
		return hooks
	}
	return calls
}

func assertAssistWarning(t *testing.T, result app.PushResult, want int) {
	t.Helper()
	count := 0
	for _, line := range result.Lines() {
		if line == "assist is not available in this version; running without it" {
			count++
		}
	}
	if count != want {
		t.Fatal("incorrect assist warning count", result.Lines(), want)
	}
}

func TestWithoutAssistRetainsOrdinaryEvidence(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	expectAssist(t, f, false)
	s := f.new(t)
	r := receive()
	r.Source = f.source
	r.Updates[0].Request.Assist = new(false)
	result, err := s.Deliver(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	assertAssistWarning(t, result, 0)
	row, err := f.runs.Run(t.Context(), r.Updates[0].Request.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Origin.HasAssistance() {
		t.Error("ordinary execution disqualifies ordinary CI evidence", row.Origin)
	}
	err = f.runs.Finish(t.Context(), stateport.Action{Actor: row.Origin.Actor}, stateport.RunUpdate{ID: row.ID, Revision: row.Revision, Status: stepmodel.RunPassed, ProjectCI: true})
	if err != nil {
		t.Error("passing ordinary run cannot project CI", err)
	}
}

func TestAssistRerunPreservesSubmissionWarning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	expectAssist(t, f, true)
	f.keeper.KeepFunc = func(context.Context, string, []sourcecontract.Binding) error { return errors.New("source unavailable") }
	q := startRequest("assist-unavailable", request())
	q.Request.Assist = new(true)
	result, err := f.new(t).StartRun(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(result.Warning, "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "stays accepted") || strings.Contains(result.Warning, "assist is not available") {
		t.Fatal("warning was replaced or repeated", result.Warning)
	}
}
func TestOrdinaryRerunHasNoAssistNotice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	result, err := f.new(t).StartRun(t.Context(), startRequest("ordinary-rerun", request()))
	if err != nil || result.Warning != "" {
		t.Fatal("ordinary rerun printed assist warning", result, err)
	}
}

func TestDefaultAssistAdmissionAndOptOut(t *testing.T) {
	for _, option := range []string{"unset", "oberth.assist=0", "oberth.assist=1"} {
		t.Run(option, func(t *testing.T) {
			f := newFixture(t)
			f.d.AssistDefault = true
			useNativeAssist(t, f, true)
			want := option != "oberth.assist=0"
			r := receive()
			r.Source = f.source
			if option != "unset" {
				r.Updates[0].Request.Assist = new(want)
			}
			s := f.new(t)
			if _, err := s.Gate(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			result, err := s.Deliver(t.Context(), r)
			if err != nil || len(result.Outcomes) != 1 || f.creates.Load() != 1 {
				t.Fatal(result, err)
			}
			run, err := f.runs.Run(t.Context(), r.Updates[0].Request.RunID)
			if err != nil || run.Origin.AssistRequested != want || run.Origin.HasAssistance() {
				t.Fatal("default not persisted as availability", run.Origin, err)
			}
			if run.Admission.Plan.Entries[0].HoldArmed != want {
				t.Fatal("available offer did not preserve actual arming", run.Admission.Plan, run.Origin)
			}
		})
	}
}

func TestAssistAdmissionRefusesProtectedRunsAndReruns(t *testing.T) {
	for _, kind := range []string{"tag", "schedule", "release", "default"} {
		for _, mode := range []string{"inspect", "submit", "rerun"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				f := newFixture(t)
				f.d.AssistDefault = true
				r := request()
				r.Assist = new(true)
				switch kind {
				case "tag":
					r.Trigger = model.TriggerTag
					r.Ref.Name = "refs/tags/v1.0.0"
				case "schedule":
					r.Trigger = model.TriggerSchedule
				case "release":
					r.Release = true
				case "default":
					r.Ref.Name = "refs/heads/main"
				}
				f.authority.LoadFunc = func(context.Context, app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
					t.Error("protected assist reached authority")
					return admissioncontract.PrepareRequest{}, argoworkflow.Policy{}, nil
				}
				f.d.Resolver = fake.StartResolver{Resolve: func(context.Context, service.StartRequest) (app.Request, error) { return r, nil }}
				s := f.new(t)
				var err error
				switch mode {
				case "inspect":
					_, err = s.Check(t.Context(), r)
				case "submit":
					_, err = s.Admit(t.Context(), r, f.source)
				case "rerun":
					q := startRequest("protected-rerun", r)
					q.Request.Assist = new(true)
					_, err = s.StartRun(t.Context(), q)
				}
				expectRefusal(t, err, "assist_boundary")
				if f.creates.Load() != 0 {
					t.Fatal("protected assist dispatched")
				}
			})
		}
	}
}
