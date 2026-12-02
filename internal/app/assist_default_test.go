package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type assistDefaultSource struct {
	Source
	head string
	err  error
	ref  *sourcecontract.Ref
}

func (s assistDefaultSource) Checkout(_ context.Context, _ string, ref sourcecontract.Ref) (sourcecontract.Export, error) {
	if s.ref != nil {
		*s.ref = ref
	}
	return sourcecontract.Export{DefaultBranch: sourcecontract.Ref{Name: s.head}}, s.err
}

func TestAssistDefaultUsesLocalCheckout(t *testing.T) {
	s := Submitter{d: Deps{AssistDefault: true}}
	r := Request{Trigger: model.TriggerBranch, Ref: sourcecontract.Ref{Name: "refs/heads/topic", ObjectSHA: strings.Repeat("a", 40), CommitSHA: strings.Repeat("a", 40)}}
	for _, option := range []*bool{nil, new(true)} {
		r.Assist = option
		var lookup sourcecontract.Ref
		got, err := s.resolveAssist(t.Context(), r, assistDefaultSource{head: "refs/heads/trunk", ref: &lookup}, false)
		if err != nil || !got || lookup != r.Ref {
			t.Fatal("assist must use the exact local ref", got, lookup, err)
		}
	}
}

func TestAssistDefaultResolutionMatrix(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, trigger := range []model.RunTrigger{model.TriggerBranch, model.TriggerTag, model.TriggerSchedule, model.TriggerPromotion} {
			for _, ref := range []string{"refs/heads/main", "refs/heads/topic", "refs/tags/v1.0.0"} {
				for _, release := range []bool{false, true} {
					for _, option := range []struct {
						name  string
						value *bool
					}{{"unset", nil}, {"off", new(false)}, {"on", new(true)}} {
						t.Run(fmt.Sprintf("default=%t/%s/%s/release=%t/%s", enabled, trigger, ref, release, option.name), func(t *testing.T) {
							checkAssistDefaultCase(t, enabled, Request{Trigger: trigger, Ref: sourcecontract.Ref{Name: ref}, Release: release, Assist: option.value})
						})
					}
				}
			}
		}
	}
}

func checkAssistDefaultCase(t *testing.T, enabled bool, r Request) {
	t.Helper()
	s := Submitter{d: Deps{AssistDefault: enabled}}
	got, err := s.resolveAssist(t.Context(), r, assistDefaultSource{head: "refs/heads/main"}, r.Release)
	eligible := r.Trigger == model.TriggerBranch && r.Ref.Name == "refs/heads/topic" && !r.Release
	requested := enabled
	if r.Assist != nil {
		requested = *r.Assist
	}
	refused := r.Assist != nil && *r.Assist && !eligible
	if (err != nil) != refused || got != (eligible && requested) {
		t.Fatalf("assist=%t err=%v; eligible=%t requested=%t", got, err, eligible, requested)
	}
	if refused {
		var e *Refusal
		if !errors.As(err, &e) || e.Code != "assist_boundary" {
			t.Fatal(err)
		}
	}
}

func TestAssistDefaultRequiresKnownDefaultBranch(t *testing.T) {
	s := Submitter{d: Deps{AssistDefault: true}}
	r := Request{Trigger: model.TriggerBranch, Ref: sourcecontract.Ref{Name: "refs/heads/topic"}}
	for _, source := range []assistDefaultSource{{err: errors.New("offline")}, {head: ""}, {head: "refs/tags/v1.0.0"}} {
		for _, explicit := range []*bool{nil, new(true)} {
			r.Assist = explicit
			if got, err := s.resolveAssist(t.Context(), r, source, false); got || (err != nil) != (explicit != nil) {
				t.Fatal("unknown default must only refuse explicit assist", got, err)
			}
			if explicit != nil {
				requireLocalDefaultRemedy(t, &s, r, source)
			}
		}
	}
	r.Assist = new(false)
	if got, err := s.resolveAssist(t.Context(), r, assistDefaultSource{err: errors.New("offline")}, false); err != nil || got {
		t.Fatal("opt out required default lookup", got, err)
	}
}

func requireLocalDefaultRemedy(t *testing.T, s *Submitter, r Request, source assistDefaultSource) {
	t.Helper()
	_, err := s.resolveAssist(t.Context(), r, source, false)
	var e *Refusal
	if !errors.As(err, &e) || e.Code != "assist_default" || len(e.Reason()) > 40 || len(e.Remedy()) > 120 || !strings.Contains(e.Remedy(), "sync") {
		t.Fatal("unknown local default lacks a bounded remedy", err)
	}
}
