package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestExplicitAssistGateDoesNotFetch(t *testing.T) {
	for _, replay := range []bool{false, true} {
		f := newFixture(t)
		useNativeAssist(t, f, true)
		f.source.Export = func(_ context.Context, _ string, ref sourcecontract.Ref) (sourcecontract.Export, error) {
			if ref != request().Ref {
				t.Fatal("explicit assist consulted the forge", ref)
			}
			return sourcecontract.Export{Ref: ref, DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main"}}, nil
		}
		s := f.new(t)
		r := receive()
		r.Source = f.source
		r.Updates[0].Request.Assist = new(true)
		if _, err := s.Gate(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if replay {
			s.Forget(r.ID)
		}
		out, err := s.Deliver(t.Context(), r)
		if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].State != "started" {
			t.Fatal(out, err)
		}
	}
}

func TestAssistTTLSelectedByOfferType(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		f := newFixture(t)
		useNativeAssist(t, f, true)
		f.d.AssistDefault = true
		f.d.AssistDefaultTTL = 90 * time.Second
		f.d.Preparation.HoldTTL = 1200 * time.Second
		r := receive()
		r.Source = f.source
		want := "90"
		if explicit {
			r.Updates[0].Request.Assist = new(true)
			want = "1200"
		}
		s := f.new(t)
		if _, err := s.Gate(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Deliver(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		run, err := f.runs.Run(t.Context(), "r1")
		if err != nil || run.Origin.AssistDefault == explicit {
			t.Fatal("offer origin lost", run.Origin, err)
		}
		assertHoldTTL(t, run, want)
	}
}

func TestIneligibleRunsHaveNoAssistNote(t *testing.T) {
	for _, kind := range []string{"default", "tag", "release", "schedule", "rerun-default", "eligible-unarmed"} {
		t.Run(kind, func(t *testing.T) { checkIneligibleRunNoNote(t, kind) })
	}
}

func assertNoAssistNote(t *testing.T, run stateport.Run) {
	t.Helper()
	raw, err := json.Marshal(run.Origin)
	if err != nil || strings.Contains(string(raw), "assist_note") {
		t.Fatal("ordinary run retained fallback note", string(raw), err)
	}
}

func assertHoldTTL(t *testing.T, run stateport.Run, want string) {
	t.Helper()
	found := false
	for _, template := range run.Admission.Workflow.Spec.Templates {
		if template.Container == nil {
			continue
		}
		for _, env := range template.Container.Env {
			if env.Name == "OBERTH_HOLD_TTL" {
				found = true
				if env.Value != want {
					t.Fatal("wrong hold lifetime", env.Value, want)
				}
			}
		}
	}
	if !found {
		t.Fatal("hold TTL not injected")
	}
}

func checkIneligibleRunNoNote(t *testing.T, kind string) {
	t.Helper()

	f := newFixture(t)
	f.d.AssistDefault = true
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.Release = kind == "release"
		if q.Request.ReceiveID == "old-default" {
			r.RunID = "r0"
		}
		return r, err
	}}
	r := request()
	switch kind {
	case "default", "rerun-default":
		r.Ref.Name = "refs/heads/main"
	case "tag":
		r.Ref.Name = "refs/tags/example"
		r.Trigger = model.TriggerTag
	case "release":
		r.Release = true
	case "schedule":
		r.Trigger = model.TriggerSchedule
		r.ScheduleEntry = "nightly"
	}
	q := startRequest("no-note-"+kind, r)
	if kind == "rerun-default" {
		old := r
		old.RunID = "r0"
		if _, err := f.new(t).StartRun(t.Context(), startRequest("old-default", old)); err != nil {
			t.Fatal(err)
		}
		q.RerunOf = old.RunID
	}
	out, err := f.new(t).StartRun(t.Context(), q)
	if err != nil || out.State != "started" {
		t.Fatal(kind, out, err)
	}
	run, err := f.runs.Run(t.Context(), r.RunID)
	if err != nil {
		t.Fatal(err)
	}
	assertNoAssistNote(t, run)
}

func TestNoticeDefaultOfferUsesNativeWindow(t *testing.T) {
	f := newFixture(t)
	useNativeAssist(t, f, true)
	f.d.AssistDefault = true
	f.d.AssistDefaultTTL = 1800 * time.Second
	r := receive()
	r.Source = f.source
	if r.Updates[0].Request.Assist != nil {
		t.Fatal("fixture explicitly opted into assistance")
	}
	s := f.new(t)
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deliver(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	run, err := f.runs.Run(t.Context(), "r1")
	if err != nil || !run.Origin.AssistDefault {
		t.Fatal("default offer not native", run.Origin, err)
	}
	assertHoldTTL(t, run, "1800")
	for _, template := range run.Admission.Workflow.Spec.Templates {
		if template.Container == nil {
			continue
		}
		for _, env := range template.Container.Env {
			if env.Name == "OBERTH_HOLD_NOTICE_TTL" && env.Value == "300" {
				return
			}
		}
	}
	t.Fatal("default-on native hold did not receive short notice window")
}
