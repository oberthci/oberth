package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBusyResumeRefusalDoesNotCountIntervention(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	accepted := trackSiblingHelpers(f)
	e := newTestExecutor(t, f.config)
	transport := f.pods.ExecFunc
	refused := false
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if !refused && f.writes == 1 && q.Pod == first.PodName && len(q.Command) == 4 {
			refused = true
			f.request.Hold = second
			err := e.HoldResume(ctx, f.request)
			f.request.Hold = first
			checkBusyHoldResume(t, err)
		}
		return transport(ctx, q)
	}
	if err := e.HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	r, err := f.config.Runs.Run(t.Context(), first.RunID)
	if err != nil || !refused || r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 || f.dispatches != 1 || accepted[second.PodName] {
		t.Fatal("refused resume recorded an intervention", r.Assistance, f.dispatches, err)
	}
}

func TestAcceptedResumeRefusalDoesNotCountIntervention(t *testing.T) {
	for _, point := range []string{"operation receipt", "final readiness", "patch", "log"} {
		t.Run(point, func(t *testing.T) {
			f := acceptedResumeFixture(t, point)
			refused := point == "log"
			f.pods.ExecFunc = acceptedResumeRefusal(f, point, &refused)
			if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil {
				t.Fatal("post-acceptance failure was acknowledged")
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			if !refused || f.dispatches != 0 || f.writes != 1 || r.Assistance.Count != 0 || len(r.Assistance.Cycles) != 1 {
				t.Fatal("refusal without dispatch counted an intervention", refused, f.dispatches, f.writes, r.Assistance)
			}
		})
	}
}

func TestResumeDeadlinePassesInsideBeforeResume(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	f.pods.Object.Status.StartTime = new(meta.NewTime(now))
	f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(3))
	f.before = func(context.Context) error { now = now.Add(3 * time.Second); return nil }
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("expired native deadline was accepted")
	}
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if f.writes != 1 || f.dispatches != 0 || r.Assistance.Count != 0 {
		t.Fatal("deadline passing during acceptance counted an intervention", r.Assistance, f.writes, f.dispatches)
	}
}

func TestResumeRefusalPreservesEarlierExecIntervention(t *testing.T) {
	f := liveResume(t)
	h := f.request.Hold
	r, err := f.config.Runs.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	compositionOK(t, f.config.Runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Argv: []string{"repair"}, TimeoutS: 10, Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}))
	refused := false
	f.pods.ExecFunc = acceptedResumeRefusal(f, "operation receipt", &refused)
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("status refusal acknowledged")
	}
	r, err = f.config.Runs.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	if !refused || f.dispatches != 0 || r.Assistance.Count != 1 || r.Assistance.Cycles[0].Actor != "fixer" {
		t.Fatal("refused resume lost earlier exec", r.Assistance)
	}
}

func acceptedResumeFixture(t *testing.T, point string) *liveResumeFixture {
	t.Helper()
	if point == "patch" {
		f, _ := patchNative(t)
		return f
	}
	f := liveResume(t)
	if point == "log" {
		logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
		compositionOK(t, err)
		compositionOK(t, logs.Close())
		f.config.Logs = logs
	}
	return f
}

func acceptedResumeRefusal(f *liveResumeFixture, point string, refused *bool) func(context.Context, argojob.ExecRequest) error {
	transport := f.pods.ExecFunc
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if f.writes == 0 {
			return transport(ctx, q)
		}
		switch {
		case point == "operation receipt" && q.Command[1] == "status" && len(q.Command) > 4,
			point == "final readiness" && len(q.Command) == 4:
			*refused = true
			return errors.New("status unavailable after acceptance")
		case point == "patch" && q.Command[1] == "capture":
			*refused = true
			_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"refused","reason":"patch file type unsupported"}`)
			return err
		}
		return transport(ctx, q)
	}
}
