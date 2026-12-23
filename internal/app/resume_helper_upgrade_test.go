package app_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func helperUpgradeFixture(t *testing.T, source bool) (*fixture, *app.Submitter, *pushResumeNative, stateport.Run) {
	t.Helper()
	f := newFixture(t)
	w := workspaceWorkflow()
	if source {
		addSource(w, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	}
	f.setDocument(w)
	f.d.AssistDefault = true
	account, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	landedOK(t, err)
	executor := newTestExecutor(t, argojob.Config{
		Accounts: nativefake.Accounts{Names: map[string]string{"pipeline": "pipeline-uid", account: "ci-uid"}},
		Pods:     &nativefake.Pods{}, SecretStore: runtimeconfig.SecretDelivery{BrokerAddress: "https://broker.example.test"},
	})
	f.native.HookFunc = executor.Hooks
	f.d.Preparation.HelperImage = "oberth.ci/helper@sha256:" + strings.Repeat("a", 64)
	previous := f.new(t)
	_, err = previous.StartRun(t.Context(), startRequest("old", request()))
	landedOK(t, err)
	old, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	landedOK(t, f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: old.ID, Revision: old.Revision, Status: stepmodel.RunFailed}))
	old, err = f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	landedOK(t, previous.Close(t.Context()))
	f.d.Preparation.HelperImage = "oberth.ci/helper@sha256:" + strings.Repeat("b", 64)
	native := &pushResumeNative{resumeNativeStub: resumeNativeStub{Native: f.native, runs: f.runs}}
	f.d.Native = native
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.RunID = "r2"
		return r, err
	}}
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		if u.Resume {
			d.Resume = &old
		}
		return d, nil
	}
	current, err := app.New(f.d)
	landedOK(t, err)
	t.Cleanup(func() { _ = current.Close(context.Background()) })
	return f, current, native, old
}

func TestServerHelperUpgradeKeepsFailedRunResumable(t *testing.T) {
	for _, source := range []bool{false, true} {
		for _, action := range []string{"resume", "push resume", "held commit"} {
			t.Run(action+map[bool]string{false: "/pod", true: "/source"}[source], func(t *testing.T) {
				checkServerHelperUpgrade(t, source, action)
			})
		}
	}
}

func checkServerHelperUpgrade(t *testing.T, source bool, action string) {
	t.Helper()
	f, current, native, old := helperUpgradeFixture(t, source)
	before, err := json.Marshal(old)
	landedOK(t, err)
	fresh, err := current.Admit(t.Context(), request(), f.source)
	landedOK(t, err)
	for i, c := range old.Admission.Workflow.Spec.Templates[0].InitContainers {
		if c.Image != f.d.Preparation.HelperImage {
			t.Logf("upgrade changes spec.templates[0].initContainers[%d].image (%s)", i, c.Name)
		}
	}
	if reflect.DeepEqual(old.Admission.Workflow.Spec, fresh.View().Workflow.Spec) {
		t.Fatal("upgrade did not exercise a spec difference")
	}
	q := service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: strings.Repeat("f", 40)}
	switch action {
	case "resume":
		_, err = current.ResumeRun(t.Context(), q)
		landedOK(t, err)
	case "held commit":
		_, err = current.PrepareHeldCommit(t.Context(), q)
		landedOK(t, err)
	case "push resume":
		checkPlacementPushResume(t, current, f, old)
	}
	if action != "held commit" {
		checkPlacementSuccessor(t, f, native, old)
		next, err := f.runs.Run(t.Context(), "r2")
		landedOK(t, err)
		if !next.Origin.Resumed() || !next.Origin.HasAssistance() {
			t.Fatal("resumed run became evidence", next.Origin)
		}
	}
	after, err := f.runs.Run(t.Context(), old.ID)
	landedOK(t, err)
	body, err := json.Marshal(after)
	landedOK(t, err)
	if string(before) != string(body) {
		t.Fatal("resume mutated predecessor")
	}
}

func TestPushResumePipelineChangeNamesFieldOnReplay(t *testing.T) {
	f, _, native, _, r := pushResumeFixture(t)
	w := workflow()
	addSource(w, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	w.Spec.Templates[0].Container.Command = []string{"false"}
	f.setDocument(w)
	r.Source, f.d.Source = f.source, f.source
	s, err := app.New(f.d)
	landedOK(t, err)
	defer func() { _ = s.Close(context.Background()) }()
	for range 2 {
		out, err := s.Deliver(t.Context(), r)
		landedOK(t, err)
		text := strings.Join(out.Lines(), "\n")
		if len(out.Outcomes) != 1 || out.Outcomes[0].Reason != "pipeline changed; full run" || !strings.Contains(text, "spec.templates[0].container.command[0]") {
			t.Fatal("fallback lost field", text)
		}
	}
	if native.applies != 0 || native.plans != 0 || f.creates.Load() != 2 {
		t.Fatal("changed pipeline reused native work")
	}
}
