package argojob_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func TestEvictionObservationSurvivesEventExpiryAndPodGC(t *testing.T) {
	t.Parallel()
	for _, tc := range evictionCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			evictionDurable(t, tc)
		})
	}
}

func evictionDurable(t *testing.T, tc evictionCase) {
	t.Helper()
	p, _, native := fixture(t)
	s, path := compositionStorePath(t)
	registerCompositionRepository(t, s, "forge/org/repo")
	request := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("final", "", wf.NodeFailed, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 137)
	pod.Status.Reason, pod.Status.Message = "Evicted", tc.message
	cache := &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c.Cache = cache
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		c.Reporter = &reportSpy{FinishedFunc: func(_ context.Context, _ string, _ argojob.Observation) error { cancel(); return nil }}
		err = newTestExecutor(t, c).Run(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatal("observer did not stop at its durable report", err)
		}
	})
	before, err := s.Steps(t.Context(), p.View().RunID)
	compositionOK(t, err)
	if len(before) != 1 || before[0].Diagnostic == nil || before[0].Diagnostic.Cause != tc.cause {
		t.Fatal("observation not persisted", before)
	}
	// Kubernetes events are deliberately absent from the observation fixture.
	// Expire the retained application events too, then remove every cached Pod.
	cutoff := compositionClock().Add(2 * time.Hour)
	compositionOK(t, s.RetainEvents(t.Context(), cutoff, cutoff))
	events, err := s.Events(t.Context(), stateport.EventFilter{Repositories: []string{request.Repo}, Limit: 200})
	compositionOK(t, err)
	if len(events.Events) != 0 {
		t.Fatal("event expiry fixture retained events", events)
	}
	cache.PodObjects = nil
	n.Message = tc.message + " SENTINEL"
	w.Status.Nodes[n.ID] = n
	compositionOK(t, s.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	saved, err := reopened.Steps(t.Context(), p.View().RunID)
	compositionOK(t, err)
	if !reflect.DeepEqual(saved[0].Diagnostic, before[0].Diagnostic) {
		t.Fatal("reopen erased eviction", saved)
	}
	after := project(t, argojob.Projection{Workflow: w, Pods: cache.Pods(w.Name), Previous: saved, Plan: p.View().Plan})
	assertEvictionRawAbsent(t, after)
	if after.Steps[0].DisplayReason != tc.reason || !reflect.DeepEqual(withoutCapturedEvidence(after.Steps[0].Diagnostic), withoutCapturedEvidence(before[0].Diagnostic)) {
		t.Fatalf("expiry or GC erased eviction: %+v", after.Steps[0])
	}
}
