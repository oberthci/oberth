//go:build linux

package main

import (
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestComposedStartupCreationRefusalDoesNotExit(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	var creates atomic.Int32
	f.argo.PrependReactor("create", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		creates.Add(1)
		return true, nil, apierrors.NewServiceUnavailable("fixture webhook unavailable")
	})
	cancel, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	f.git.Git(t, f.git.Work, "push", "-o", "oberth.run=1", "oberth", "HEAD:refs/heads/refused-at-startup")
	pending := f.waitRun(t, func(r stateport.Run) bool { return r.HasAdmission && r.Origin.WorkflowUID == "" })
	cancel()
	wait, stop := testwait.Context(t)
	defer stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-wait.Done():
		t.Fatal("first server did not stop", wait.Err())
	}
	f.restartChannels(t)
	_, restarted := f.run(t)
	f.checkStarting(t, restarted)
	f.waitStarted(t, restarted)
	r, err := f.owners.c.store.Run(t.Context(), pending.ID)
	if err != nil || r.Status != stepmodel.RunFailed || r.DisplayReason != stateport.ReasonCreateRefused || r.Detail == "" || creates.Load() != 2 {
		t.Fatal("startup did not settle refusal once", r.RunSummary, err, creates.Load())
	}
}
