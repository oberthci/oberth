//go:build linux

package main

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/nativebinding"
	"strings"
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
	checkComposedStartupCreationRefusal(t, false)
}

func TestComposedRefusedPushThenRestartCreatesOnlyOnce(t *testing.T) {
	t.Parallel()
	checkComposedStartupCreationRefusal(t, true)
}

type unsubmittedNative struct{ app.Native }

func (n unsubmittedNative) Create(context.Context, *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
	return nativebinding.RunBinding{}, errors.New("fixture interrupted before native submission")
}

func checkComposedStartupCreationRefusal(t *testing.T, submitOnPush bool) {
	t.Helper()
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
	pending := leaveStartupRefusalAdmission(t, f, submitOnPush, &creates)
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
	if err != nil || r.Status != stepmodel.RunFailed || r.DisplayReason != stateport.ReasonCreateRefused || !strings.Contains(r.Detail, "fixture webhook unavailable") || creates.Load() != 1 {
		t.Fatal("startup did not settle refusal once", r.RunSummary, err, creates.Load())
	}
}

func leaveStartupRefusalAdmission(t *testing.T, f *composedFixture, submitOnPush bool, creates *atomic.Int32) stateport.Run {
	t.Helper()
	if !submitOnPush {
		deps := f.owners.wiringDeps(t.Context())
		deps.Native = unsubmittedNative{deps.Native}
		wiring, err := app.New(deps)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = wiring.Close(context.Background()) })
		f.owners.wiring = wiring
	}
	f.git.Git(t, f.git.Work, "push", "-o", "oberth.run=1", "oberth", "HEAD:refs/heads/refused-at-startup")
	pending := f.waitRun(t, func(r stateport.Run) bool {
		return r.HasAdmission && r.Origin.WorkflowUID == "" && (!submitOnPush || r.Status == stepmodel.RunFailed)
	})
	if !submitOnPush && (pending.Origin.WorkflowName != "" || creates.Load() != 0) {
		t.Fatal("startup fixture already submitted", pending.Origin, creates.Load())
	}
	return pending
}
