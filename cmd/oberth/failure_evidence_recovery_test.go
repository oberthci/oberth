package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type factsOnlyEvents struct{ items []core.Event }

func (e *factsOnlyEvents) List(_ context.Context, opts meta.ListOptions) (*core.EventList, error) {
	if opts.Limit != 64 || !strings.HasPrefix(opts.FieldSelector, "involvedObject.uid=") {
		return nil, errors.New("unscoped event read")
	}
	return &core.EventList{Items: e.items}, nil
}

type factsOnlyReporter struct {
	finish func(context.Context, string, argojob.Observation) error
}

func (r factsOnlyReporter) Finished(ctx context.Context, id string, o argojob.Observation) error {
	return r.finish(ctx, id, o)
}
func (factsOnlyReporter) Held(context.Context, model.HeldNotice) error     { return nil }
func (factsOnlyReporter) HoldResult(context.Context, model.LiveHold) error { return nil }

func TestFailureEvidenceFactsOnlyDurableReader(t *testing.T) {
	t.Parallel()
	reader, run, prepared, path := serverLogFixture(t, starterWorkflow(), "21622162216221622162216221622162")
	db := reader.owner.c.store
	svc := logFixtureService(t, reader, factsOnlySource{})
	defer func() {
		if err := svc.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	native := &nativefake.Workflows{}
	config := argojob.Config{Workflows: native, Runs: db, Progress: db, Now: reader.owner.c.clock.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if _, err := newTestExecutor(t, config).Create(t.Context(), prepared); err != nil {
		t.Fatal(err)
	}
	w := native.Object
	w.Status = wf.WorkflowStatus{Phase: wf.WorkflowError}
	config.Cache = &nativefake.Cache{WorkflowObject: w}
	events := &factsOnlyEvents{items: []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: w.Namespace}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: w.Namespace, UID: w.UID}, Reason: "FailedCreate", Count: 3}}}
	config.Events = events
	want := []stepmodel.FailureFact{{Kind: "Workflow", UID: string(w.UID), Reason: "FailedCreate", Count: 3}}
	var initial string
	for pass := 0; pass < 2; pass++ {
		final := svc
		if pass == 0 {
			final = nil
		}
		observeFactsOnly(t, config, final)
		detail := requireFactsOnlyReader(t, svc, run.ID, want)
		saved, err := db.Run(t.Context(), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Diagnostic.Evidence != "" {
			t.Fatal("fixture unexpectedly captured prose", saved.Diagnostic)
		}
		if pass == 0 {
			initial = detail
			events.items = nil
			svc = reopenFactsOnly(t, reader, path, svc)
			db = reader.owner.c.store
			config.Runs, config.Progress = db, db
		} else if detail != initial {
			t.Fatalf("recovery changed scoped facts: before=%q after=%q", initial, detail)
		}
	}
}

func observeFactsOnly(t *testing.T, config argojob.Config, final *service.Service) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reported := false
	config.Reporter = factsOnlyReporter{finish: func(ctx context.Context, id string, o argojob.Observation) error {
		reported = true
		defer cancel()
		if final == nil {
			return nil
		} // Keep the durable progress unfinished for recovery.
		return final.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: new(o.Phase), Failure: o.Failure, Reason: o.Reason, Detail: o.Detail, Diagnostic: o.Diagnostic})
	}}
	err := newTestExecutor(t, config).Run(ctx)
	if !errors.Is(err, context.Canceled) || !reported {
		t.Fatalf("observer: %v reported=%v", err, reported)
	}
}

func requireFactsOnlyReader(t *testing.T, svc *service.Service, id string, want []stepmodel.FailureFact) string {
	t.Helper()
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Scope: []string{"origin"}}}
	got := readCapturedFailure(t, svc, caller, id)
	if got.Diagnostic == nil || !reflect.DeepEqual(got.Diagnostic.FailureFacts, want) || !strings.Contains(got.Detail, "Workflow FailedCreate") {
		t.Fatalf("lost facts-only evidence: %+v detail=%q", got.Diagnostic, got.Detail)
	}
	return got.Detail
}

func reopenFactsOnly(t *testing.T, reader serverLogs, path string, previous *service.Service) *service.Service {
	t.Helper()
	if err := previous.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := reader.owner.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), path, store.DefaultOptions(reader.owner.c.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reader.owner.c.store = db
	return logFixtureService(t, reader, factsOnlySource{})
}

type factsOnlySource struct{ service.Source }

func (factsOnlySource) DefaultBranch(context.Context, string) (string, error) {
	return "refs/heads/another", nil
}
