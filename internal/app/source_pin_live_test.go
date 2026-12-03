package app_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/app"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestLiveSourcePinChangesReachAdmissionWithActiveRun(t *testing.T) {
	f := pinFixture(t, "{}", "origin/team/source")
	f.d.SourceGrants = f.runs.Grants
	authority, err := app.NewAuthority(app.AuthorityConfig{
		Namespace: "runs", ServerNamespace: "oberth", ArgoNamespace: "argo", ImagePrefixes: []string{"oberth.ci/"},
		Grants: f.runs.Grants,
		Templates: func(context.Context, string) (*wf.WorkflowTemplate, error) {
			t.Error("source pin requested a workflow template")
			return nil, nil
		},
		EnsureAccount: func(context.Context, string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	f.authority.LoadFunc = authority.Load
	var reads atomic.Int32
	f.source.Reachable = func(context.Context, sourcecontract.Revision) (int64, bool, error) {
		reads.Add(1)
		return 2, true, nil
	}
	s := f.new(t)
	change := func(consumer, producer string, revoke bool) {
		t.Helper()
		_, err := f.runs.ChangeGrant(t.Context(), stateport.Action{Actor: "operator", Reason: "source policy"}, stateport.GrantChange{Kind: stateport.GrantSourcePin, Repository: consumer, Path: producer, Revoke: revoke}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	refused := func() {
		t.Helper()
		_, err := s.Admit(t.Context(), request(), f.source)
		expectRefusal(t, err, "pin")
		_, err = s.Check(t.Context(), request())
		expectRefusal(t, err, "pin")
	}
	refused()
	change(request().Repository, "origin/team/other", false)
	refused()
	if reads.Load() != 0 {
		t.Fatal("unapproved pin contacted the forge")
	}
	change(request().Repository, "origin/team/source", false)
	prepared, err := s.Admit(t.Context(), request(), f.source)
	if err != nil {
		t.Fatal("live allow did not reach admission", err)
	}
	assertLiveSourcePinBinding(t, prepared.View().SourceBindings)
	accepted(t, f, prepared)
	if idle, err := f.runs.Idle(t.Context()); err != nil || idle {
		t.Fatal("fixture has no active run", err)
	}
	change(request().Repository, "origin/team/source", true)
	refused()
	if idle, err := f.runs.Idle(t.Context()); err != nil || idle {
		t.Fatal("revoke drained the active run", err)
	}
	// An installer pin cannot revive a durable revocation after server recreation.
	f.d.SourcePolicy = []byte(`{"origin/team/widget":["origin/team/source"]}`)
	restarted := f.new(t)
	_, err = restarted.Admit(t.Context(), request(), f.source)
	expectRefusal(t, err, "pin")
	change(request().Repository, "origin/team/source", false)
	if _, err := restarted.Check(t.Context(), request()); err != nil {
		t.Fatal("re-allow did not reach check", err)
	}
}

func TestSourcePinPolicyReadFailsClosedWithoutForgeIO(t *testing.T) {
	f := pinFixture(t, `{"origin/team/widget":["origin/team/source"]}`, "origin/team/source")
	f.d.SourceGrants = func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
		return stateport.AuthoritySnapshot{}, errors.New("store unavailable")
	}
	var reads atomic.Int32
	f.source.Reachable = func(context.Context, sourcecontract.Revision) (int64, bool, error) { reads.Add(1); return 2, true, nil }
	_, err := f.new(t).Admit(t.Context(), request(), f.source)
	expectRefusal(t, err, "policy")
	if reads.Load() != 0 {
		t.Fatal("failed policy read contacted the forge")
	}
}

func TestMainSourceDoesNotReadSourcePinPolicy(t *testing.T) {
	f := newFixture(t)
	addSourceDocument := workflow()
	addSource(addSourceDocument, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	f.setDocument(addSourceDocument)
	f.d.SourceGrants = func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
		t.Error("main source read pin policy")
		return stateport.AuthoritySnapshot{}, nil
	}
	mustAdmit(t, f.new(t), f)
}

func assertLiveSourcePinBinding(t *testing.T, bindings []sourcecontract.Binding) {
	t.Helper()
	if len(bindings) != 1 || bindings[0].Revision.Repository != "origin/team/source" || bindings[0].Revision.Commit != strings.Repeat("e", 40) || bindings[0].AuthorizationDigest == "" {
		t.Fatal("allow changed the exact source binding", bindings)
	}
}
