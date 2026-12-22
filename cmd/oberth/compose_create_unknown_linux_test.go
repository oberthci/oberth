//go:build linux

package main

import (
	"errors"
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

func TestComposedUnknownCreateDoesNotBlockStartup(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	var posts, gets atomic.Int32
	cause := apierrors.NewInternalError(errors.New("fixture create reply lost"))
	f.argo.PrependReactor("create", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		posts.Add(1)
		return true, nil, cause
	})
	f.argo.PrependReactor("get", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		gets.Add(1)
		return false, nil, nil
	})
	cancel, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	output, err := f.pushResult(t, "refs/heads/unknown-create", "-o", "oberth.run=1")
	checkComposedUnknownAnswer(t, output, err)
	pending := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowCreateResult.Detail != "" })
	if pending.Status != stepmodel.RunQueued || pending.Origin.WorkflowCreateResult.Detail != cause.Error() || posts.Load() != 1 || gets.Load() != 1 {
		t.Fatal("same-process read invented refusal or retried", pending, posts.Load(), gets.Load())
	}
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
	checkComposedUnknownSettlement(t, f, pending)
	if posts.Load() != 1 || gets.Load() != 2 {
		t.Fatal("later startup repeated the POST or GET", posts.Load(), gets.Load())
	}
}

func checkComposedUnknownAnswer(t *testing.T, output string, err error) {
	t.Helper()
	if err != nil || !strings.Contains(output, "Workflow create outcome unknown") || strings.Contains(output, "restart to recover") {
		t.Fatal("push lost the unresolved create answer", output, err)
	}
}

func checkComposedUnknownSettlement(t *testing.T, f *composedFixture, pending stateport.Run) {
	t.Helper()
	r, err := f.owners.c.store.Run(t.Context(), pending.ID)
	if err != nil || r.Status != stepmodel.RunFailed || r.DisplayReason != stateport.ReasonCreateRefused || r.Detail != pending.Origin.WorkflowCreateResult.Detail || r.FinishedAt == nil {
		t.Fatal("later startup did not settle with the original detail", r, err)
	}
	if len(r.Findings) != 1 || !strings.Contains(r.Findings[0].Remedy, "Push a new commit with -o oberth.run=1.") {
		t.Fatal("settlement lost the caller's next move", r.Findings)
	}
}
