package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

type reviewSiblingLogPods struct {
	*siblingStatusPods
	opens, execCalls int
	closed           bool
}

func (p *reviewSiblingLogPods) Logs(_ context.Context, name string, options core.PodLogOptions) (io.ReadCloser, error) {
	if name != p.Object.Name || options.Follow {
		return nil, fmt.Errorf("unexpected log source %s", name)
	}
	p.opens++
	return &liveLogSource{Reader: strings.NewReader("held failure tail\n"), closed: &p.closed}, nil
}

func (p *reviewSiblingLogPods) Exec(context.Context, argojob.ExecRequest) error {
	p.execCalls++
	return fmt.Errorf("exec unavailable")
}

func TestReview3HeldWholeRunWithPendingSiblingIsFinite(t *testing.T) {
	for _, pendingFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "held-first", true: "pending-first"}[pendingFirst], func(t *testing.T) {
			f, pods := reviewHeldPendingTail(t, pendingFirst)
			app, out, diagnostic := fixture(t, f.svc.Bindings())
			waits := 0
			app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
			code := app.run(t.Context(), []string{"log", f.run.ID, "--tail"})
			if code != 0 || waits != 0 || pods.execCalls != 0 || pods.opens != 1 || !pods.closed || strings.Count(out.String(), "held failure tail\n") != 1 {
				t.Fatalf("whole-run held snapshot blocked: code=%d waits=%d execs=%d opens=%d closed=%v output=%q diagnostic=%q", code, waits, pods.execCalls, pods.opens, pods.closed, out.String(), diagnostic.String())
			}
			if strings.Count(out.String(), "== other ==\nstep not started\n") != 1 {
				t.Fatalf("pending sibling lost its finite notice: %q", out.String())
			}
			first, second := "== build ==", "== other =="
			if pendingFirst {
				first, second = second, first
			}
			if strings.Index(out.String(), first) >= strings.Index(out.String(), second) {
				t.Fatalf("tail lost plan order: %q", out.String())
			}
		})
	}
}

func reviewHeldPendingTail(t *testing.T, pendingFirst bool) (*heldStatusFixture, *reviewSiblingLogPods) {
	t.Helper()
	document := sourceFreeSiblingWorkflow
	if pendingFirst {
		document = strings.Replace(document, "- {name: build, template: build}\n          - {name: other, template: build}", "- {name: other, template: build}\n          - {name: build, template: build}", 1)
	}
	f, siblings, w := siblingStatusFixture(t, document)
	other := w.Status.Nodes["other"]
	other.Phase = wf.NodePending
	w.Status.Nodes[other.ID] = other
	siblings.other.Status.Phase = core.PodPending
	siblings.Object.Spec.Containers = []core.Container{{Name: "main"}}
	steps, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	// heldStatusFor seeds the first plan entry; this fixture holds build in either order.
	steps[0].Path, steps[0].Name = "build", "build"
	steps = append(steps, stepmodel.RunStep{Path: "other", Name: "other", Status: stepmodel.StepPending})
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	f.observe(t)
	pods := &reviewSiblingLogPods{siblingStatusPods: siblings}
	f.config.Pods = pods
	f.owner.native = argojob.New(f.config)
	p := pods.Object
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: "main", Main: true, State: runlog.Following}
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	assertReviewHeldPendingSteps(t, f, pendingFirst)
	return f, pods
}

func assertReviewHeldPendingSteps(t *testing.T, f *heldStatusFixture, pendingFirst bool) {
	t.Helper()
	call, err := f.svc.PrepareRunGet(t.Context(), f.caller(), apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	record, err := call(t.Context())
	held, pending := 0, 1
	if pendingFirst {
		held, pending = pending, held
	}
	if err != nil || len(record.Steps) != 2 || record.Steps[held].Path != "build" || record.Steps[held].Status != stepmodel.StepHeld || record.Steps[pending].Path != "other" || record.Steps[pending].Status != stepmodel.StepPending {
		t.Fatalf("invalid fixture: steps=%+v err=%v", record.Steps, err)
	}
}
