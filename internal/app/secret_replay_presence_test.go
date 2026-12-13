package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestSecretPresenceReplayCallers(t *testing.T) {
	for _, caller := range []string{"resume", "rerun"} {
		for _, state := range []string{"absent", "unknown"} {
			t.Run(caller+"/"+state, func(t *testing.T) { checkSecretReplay(t, caller, state) })
		}
	}
}

func checkSecretReplay(t *testing.T, caller, state string) {
	t.Helper()
	f := newFixture(t)
	w := workflow()
	w.Spec.Templates[0].Metadata.Annotations = map[string]string{argoworkflow.SecretPathsAnnotation: "ci/token"}
	w.Spec.Templates[0].Container.Command = []string{"oberth", "secretstore", "exec", "--", "true"}
	f.setDocument(w)
	present := true
	var presenceErr error
	load := f.authority.LoadFunc
	f.authority.LoadFunc = func(ctx context.Context, scope app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		q, p, err := load(ctx, scope)
		q.Grants = []admissioncontract.GrantEvidence{{Repository: scope.Repository, File: scope.File, Step: "build", Path: "ci/token", Kind: "secret", State: admissioncontract.StateVerified, Revision: "1"}}
		p.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) { return present, presenceErr }
		return q, p, err
	}
	s := f.new(t)
	if _, err := s.StartRun(t.Context(), startRequest("old", request())); err != nil {
		t.Fatal(err)
	}
	old, err := f.runs.Run(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: old.ID, Revision: old.Revision, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	old, err = f.runs.Run(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	present = false
	if state == "unknown" {
		presenceErr = errors.New("fixture store unavailable")
	}
	n := &resumeNativeStub{Native: f.native, runs: f.runs}
	f.d.Native = n
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, e := resolveStart(ctx, q)
		r.RunID = "r2"
		return r, e
	}}
	s, err = app.New(f.d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	if caller == "resume" {
		_, err = s.ResumeRun(t.Context(), service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: strings.Repeat("f", 40)})
	} else {
		q := startRequest("rerun", request())
		q.RerunOf = old.ID
		_, err = s.StartRun(t.Context(), q)
	}
	checkSecretReplayResult(t, f, state, err)
}

func checkSecretReplayResult(t *testing.T, f *fixture, state string, err error) {
	t.Helper()
	if state == "unknown" {
		if err != nil {
			t.Fatal("unknown presence refused replay", err)
		}
		if _, err := f.runs.Run(t.Context(), "r2"); err != nil {
			t.Fatal("admitted replay not saved", err)
		}
		return
	}
	if err == nil {
		t.Fatal("known absence admitted replay")
	}
	public := publicerr.Classify(err)
	if !strings.Contains(public.Error(), "oberth secret put") || !strings.Contains(public.Error(), "ci/token") {
		t.Fatal("known absence hid its public repair command", public)
	}
	if _, err := f.runs.Run(t.Context(), "r2"); err == nil {
		t.Fatal("refusal saved a successor")
	}
}
