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

func TestDefaultHoldObserverPausesOnlyForServerWait(t *testing.T) {
	for _, mode := range []string{"default", "explicit", "starting", "secret step", "missing receipt", "changed spec", "expired hold", "native deadline", "pending sibling"} {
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
	changeHoldEligibility(t.Context(), t, f, mode)
	changeQueuedNativeHold(t, f, mode)
	if mode == "starting" {
		w := f.config.Workflows.(*fake.Workflows).Object
		n := w.Status.Nodes["held"]
		n.Phase = wf.NodePending
		w.Status.Nodes[n.ID] = n
	}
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
		if q.Command[1] == "pause" {
			pauses++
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
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "held" {
			cancel()
		}
		return nil
	}
	err := newTestExecutor(t, f.config).Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	want := 0
	switch mode {
	case "missing receipt", "starting":
		want = 1
	}
	if *pauses != want || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("observer changed the wrong hold or resumed on its own", pauses, f.writes, f.dispatches, logs.String())
	}
	if mode == "default" {
		for _, fact := range []string{f.request.Binding.RunID, f.request.Binding.Workflow.Name, f.request.Hold.PodName, "node=held", "generation=1", "reason=\"\""} {
			if !strings.Contains(logs.String(), fact) {
				t.Fatal("server log lost hold diagnostic", fact, logs.String())
			}
		}
	}
}

func TestDefaultHoldObserverEndsPauseAfterReceiptSettles(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	sibling := f.config.Pods.(heldSiblings).second
	sibling.Status.ContainerStatuses = nil
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Origin.AssistDefault = true
	owner.SeedRun(r)
	changeHoldEligibility(t.Context(), t, f, "missing receipt")
	paused := false
	var commands []string
	transport := actionableTransport(f, 1)
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		switch op := q.Command[1]; op {
		case "pause", "unpause":
			commands = append(commands, op)
			paused = op == "pause"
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
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	observations := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID || h.State != "held" {
			return nil
		}
		observations++
		if observations == 1 {
			delete(f.config.Workflows.(*fake.Workflows).Object.Status.Nodes, "gone")
			finishWaitSibling(t, f)
		} else {
			if !h.Actionable || h.TTLPaused || h.Detail != "" {
				t.Error("finished sibling left a paused or blocked hold", h)
			}
			cancel()
		}
		return nil
	}
	err = newTestExecutor(t, f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || strings.Join(commands, ",") != "pause,unpause" || f.dispatches != 0 {
		t.Fatal("observer did not end its pause without resuming", commands, f.dispatches, err)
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
