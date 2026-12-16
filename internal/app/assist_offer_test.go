package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

func useNativeAssist(t *testing.T, f *fixture, exec bool) {
	t.Helper()
	name, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	if err != nil {
		t.Fatal(err)
	}
	c := argojob.Config{Accounts: nativefake.Accounts{Names: map[string]string{"pipeline": "pipeline-uid", name: "ci-uid"}}}
	if exec {
		c.Pods = &nativefake.Pods{}
	}
	f.native.HookFunc = newTestExecutor(t, c).Hooks
	f.d.Preparation.HelperImage = "oberth.ci/helper:1"
}

func TestDefaultAssistOfferAdmitsOrdinaryRunWhenUnavailable(t *testing.T) {
	for _, missing := range []string{"helper", "exec", "ttl", "command", "secret", "policy"} {
		t.Run(missing, func(t *testing.T) {
			f := unavailableAssistFixture(t, missing)
			s := f.new(t)
			r := f.gate(t, s)
			for range 2 {
				out, err := s.Deliver(t.Context(), r)
				if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].State != "started" || f.creates.Load() != 1 {
					t.Fatal("default offer refused or repeated the ordinary push", out, err)
				}
			}
			if missing == "secret" {
				requirePatchOnlyOfferRun(t, f)
			} else {
				requireOrdinaryOfferRun(t, f)
			}
		})
	}
}

func TestDefaultAssistOfferWithUnknownLocalDefaultDoesNotFetch(t *testing.T) {
	for _, unavailable := range []string{"absent", "read-error"} {
		t.Run(unavailable, func(t *testing.T) {
			f := newFixture(t)
			f.d.AssistDefault = true
			useNativeAssist(t, f, true)
			lookups := 0
			f.source.Export = func(_ context.Context, repo string, ref sourcecontract.Ref) (sourcecontract.Export, error) {
				lookups++
				if repo != request().Repository || ref != request().Ref {
					t.Fatal("default offer tried to refresh the forge", repo, ref)
				}
				if unavailable == "read-error" {
					return sourcecontract.Export{}, errors.New("stored default unavailable")
				}
				return sourcecontract.Export{Ref: ref}, nil
			}
			s := f.new(t)
			r := f.gate(t, s)
			out, err := s.Deliver(t.Context(), r)
			if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].State != "started" || f.creates.Load() != 1 {
				t.Fatal("unknown local default prevented ordinary execution", out, err)
			}
			if lookups != 1 {
				t.Fatal("default offer repeated its lookup", lookups)
			}
			requireOrdinaryOfferRun(t, f)
		})
	}
}

func unavailableAssistFixture(t *testing.T, missing string) *fixture {
	t.Helper()
	f := newFixture(t)
	f.d.AssistDefault = true
	useNativeAssist(t, f, missing != "exec")
	w := workflow()
	switch missing {
	case "helper":
		f.d.Preparation.HelperImage = ""
	case "ttl":
		f.d.AssistDefaultTTL = time.Nanosecond
	case "command":
		w.Spec.Templates[0].Container.Command = nil
	case "policy":
		w.Spec.Templates[0].Container.ReadinessProbe = &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"true"}}}}
	case "secret":
		w.Spec.Templates[0].Container.EnvFrom = []core.EnvFromSource{{SecretRef: &core.SecretEnvSource{LocalObjectReference: core.LocalObjectReference{Name: "private"}}}}
		load := f.authority.LoadFunc
		f.authority.LoadFunc = func(ctx context.Context, s app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
			q, p, err := load(ctx, s)
			q.Grants = []admissioncontract.GrantEvidence{{Repository: s.Repository, File: s.File, Step: "*", Kind: "cluster-secret", Path: "private", Revision: "1", State: admissioncontract.StateVerified}}
			return q, p, err
		}
	}
	f.setDocument(w)
	return f
}

func requireOrdinaryOfferRun(t *testing.T, f *fixture) {
	t.Helper()
	run, err := f.runs.Run(t.Context(), "r1")
	if err != nil || run.Origin.AssistRequested || run.Origin.HasAssistance() {
		t.Fatal("fallback is not a recorded ordinary run", run.Origin, err)
	}
	for _, entry := range run.Admission.Plan.Entries {
		if entry.HoldArmed {
			t.Fatal("unavailable offer armed a hold", entry)
		}
	}
	if raw, _ := json.Marshal(run.Admission.Workflow); strings.Contains(string(raw), "oberth-hold") {
		t.Fatal("ordinary fallback retained a helper")
	}
}

func TestExplicitAssistUnavailableKeepsRefusal(t *testing.T) {
	f := newFixture(t)
	f.d.AssistDefault = true
	useNativeAssist(t, f, true)
	f.d.Preparation.HelperImage = ""
	r := request()
	r.Assist = new(true)
	_, err := f.new(t).Admit(t.Context(), r, f.source)
	if err == nil || !strings.Contains(err.Error(), "Hold operation exceeds its limit") || f.creates.Load() != 0 {
		t.Fatal("explicit unavailable assist lost its refusal", err)
	}
}

func TestDefaultAssistOfferDoesNotHideOrdinaryAdmissionRefusal(t *testing.T) {
	f := newFixture(t)
	f.d.AssistDefault = true
	useNativeAssist(t, f, true)
	f.d.Preparation.HelperImage = ""
	w := workflow()
	w.Spec.Templates[0].Container.Image = "unapproved.invalid/build:1"
	f.setDocument(w)
	_, err := f.new(t).Admit(t.Context(), request(), f.source)
	expectRefusal(t, err, "prepare")
	if f.creates.Load() != 0 {
		t.Fatal("ordinary policy refusal dispatched")
	}
}

func TestDefaultAssistOfferStartRunRecordsFallback(t *testing.T) {
	for _, missing := range []string{"helper", "default-head"} {
		t.Run(missing, func(t *testing.T) {
			f := newFixture(t)
			f.d.AssistDefault = true
			useNativeAssist(t, f, true)
			if missing == "helper" {
				f.d.Preparation.HelperImage = ""
			} else {
				f.source.Export = func(context.Context, string, sourcecontract.Ref) (sourcecontract.Export, error) {
					return sourcecontract.Export{}, errors.New("default head unavailable")
				}
			}
			out, err := f.new(t).StartRun(t.Context(), startRequest("offer-start", request()))
			if err != nil || out.State != "started" || f.creates.Load() != 1 {
				t.Fatal("offer refused ordinary rerun", out, err)
			}
			run, err := f.runs.Run(t.Context(), "r1")
			if err != nil || run.Origin.AssistRequested {
				t.Fatal("rerun lost its resolved fallback", run.Origin, err)
			}
		})
	}
}

func requirePatchOnlyOfferRun(t *testing.T, f *fixture) {
	t.Helper()
	r, err := f.runs.Run(t.Context(), "r1")
	if err != nil || !r.Origin.AssistRequested || r.Origin.HasAssistance() {
		t.Fatal(r.Origin, err)
	}
	if len(r.Admission.Plan.Entries) != 1 {
		t.Fatal(r.Admission.Plan)
	}
	e := r.Admission.Plan.Entries[0]
	if !e.HoldArmed || e.HoldPatchOnly != "reads a secret" {
		t.Fatal(e)
	}
}
