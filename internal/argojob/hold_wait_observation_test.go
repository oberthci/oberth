package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDefaultHoldObserverPausesOnlyForSiblingWait(t *testing.T) {
	for _, mode := range []string{"default", "explicit", "secret step", "missing receipt", "changed spec", "expired hold", "native deadline", "pending sibling"} {
		t.Run(mode, func(t *testing.T) { checkHoldWaitObservation(t, mode) })
	}
}

func waitObservationFixture(t *testing.T, mode string) (*liveResumeFixture, *int) {
	t.Helper()
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	f.config.Pods.(heldSiblings).second.Status.ContainerStatuses = nil
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Origin.AssistDefault = mode != "explicit"
	owner.SeedRun(r)
	f.pods.ExecFunc = actionableTransport(f, 1)
	changeHoldEligibility(t, f, mode)
	changeQueuedNativeHold(t, f, mode)
	if mode == "pending sibling" {
		f.config.Pods.(heldSiblings).second.Status.Phase = core.PodPending
	}
	if mode == "native deadline" {
		f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(0))
		f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock()))
	}
	pauses := 0
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "wait" {
			pauses++
			if q.Command[len(q.Command)-1] != "5000" {
				t.Fatal("observer sent an unbounded pause", q.Command)
			}
		}
		return transport(ctx, q)
	}
	return f, &pauses
}

func checkHoldWaitObservation(t *testing.T, mode string) {
	t.Helper()
	f, pauses := waitObservationFixture(t, mode)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "held" {
			cancel()
		}
		return nil
	}
	err := argojob.New(f.config).Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	want := 0
	if mode == "default" {
		want = 1
	}
	if *pauses != want || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("observer changed the wrong hold or resumed on its own", pauses, f.writes, f.dispatches, logs.String())
	}
	if mode == "default" {
		for _, fact := range []string{f.request.Binding.RunID, f.request.Binding.Workflow.Name, f.request.Hold.PodName, "node=held", "generation=1", "waiting: another step is still running", "retry resume after the other step finishes"} {
			if !strings.Contains(logs.String(), fact) {
				t.Fatal("server log lost hold diagnostic", fact, logs.String())
			}
		}
	}
}

func TestDefaultHoldObserverEndsPauseAfterSiblingFinishes(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	sibling := f.config.Pods.(heldSiblings).second
	sibling.Status.ContainerStatuses = nil
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Origin.AssistDefault = true
	owner.SeedRun(r)
	paused := false
	var leases []string
	transport := actionableTransport(f, 1)
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "wait" {
			lease := q.Command[len(q.Command)-1]
			leases = append(leases, lease)
			paused = lease != "0"
		}
		var reply bytes.Buffer
		destination := q.Err
		q.Err = &reply
		if err := transport(ctx, q); err != nil {
			return err
		}
		// Simulate the helper's current pause receipt through the real decoder.
		body := bytes.Replace(reply.Bytes(), []byte(`"t":"held"`), []byte(fmt.Sprintf(`"ttl_paused":%t,"t":"held"`, paused)), 1)
		_, err := destination.Write(body)
		return err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	observations := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID || h.State != "held" {
			return nil
		}
		observations++
		if observations == 1 {
			finishWaitSibling(t, f)
		} else {
			if !h.Actionable || h.TTLPaused || h.Detail != "" {
				t.Error("finished sibling left a paused or blocked hold", h)
			}
			cancel()
		}
		return nil
	}
	err = argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || strings.Join(leases, ",") != "5000,0" || f.dispatches != 0 {
		t.Fatal("observer did not end its pause without resuming", leases, f.dispatches, err)
	}
}

func finishWaitSibling(t *testing.T, f *liveResumeFixture) {
	t.Helper()
	sibling := f.config.Pods.(heldSiblings).second
	sibling.Status.Phase = core.PodSucceeded
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes["other"]
	n.Phase = wf.NodeSucceeded
	w.Status.Nodes[n.ID] = n
	f.config.Runs.(*statefake.Runs).SeedNodes(f.request.Binding.RunID, []stateport.Node{{NodeID: n.ID, PodUID: string(sibling.UID), Status: stepmodel.StepPassed}})
}
