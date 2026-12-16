package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Reproduce the kit run's live PVC and its future completion cleanup policy.
// Exit metadata does not establish authority: the current helper receipt and
// the bound Running native attempt do that, including for older helpers.
func TestLiveHoldCompletionCleanupAndExitMetadata(t *testing.T) {
	for _, exit := range []int{1, 0, -1, 137, 256} {
		t.Run(fmt.Sprint(exit), func(t *testing.T) {
			checkLiveHoldCompletionCleanup(t, exit)
		})
	}
}

type offloadedHoldNodes func(context.Context, string, string) (wf.Nodes, error)

func (read offloadedHoldNodes) Get(ctx context.Context, uid, version string) (wf.Nodes, error) {
	return read(ctx, uid, version)
}

func TestOffloadedLiveHoldReadsVersionedNodes(t *testing.T) {
	f, _ := patchNative(t)
	setHoldCompletionCleanup(t, f)
	w := f.config.Workflows.(*fake.Workflows).Object
	nodes := w.Status.Nodes.DeepCopy()
	w.Status.Nodes, w.Status.OffloadNodeStatusVersion = nil, "snapshot-1"
	reads := 0
	f.config.OffloadedNodes = offloadedHoldNodes(func(_ context.Context, uid, version string) (wf.Nodes, error) {
		if uid != string(w.UID) || version != "snapshot-1" {
			t.Fatal("offload read lost native identity", uid, version)
		}
		reads++
		return nodes, nil
	})
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "exec" {
			_, id := frameIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":0,\"generation\":1,\"operation_id\":%q}\n", id)
			return err
		}
		if q.Command[1] == "capture" {
			q.Command = append([]string(nil), q.Command...)
			q.Command[1] = "preview"
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "")
	execActionableHold(t, f, e)
	patch, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	compositionOK(t, err)
	if !strings.Contains(patch.Patch, "reviewable edit") {
		t.Fatal("offloaded hold lost patch preview", patch)
	}
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if reads == 0 || f.dispatches != 1 || f.pods.Deletes != 0 || w.Status.OffloadNodeStatusVersion != "snapshot-1" || len(w.Status.Nodes) != 0 {
		t.Fatal("offloaded hold bypassed read or modified native status", reads, f.dispatches, w.Status)
	}
}

func TestOffloadedLiveHoldRefusesUnavailableNodes(t *testing.T) {
	for _, mode := range []string{"no reader", "read failed", "empty snapshot", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			checkUnavailableOffloadedHold(t, mode)
		})
	}
}

func setHoldCompletionCleanup(t *testing.T, f *liveResumeFixture) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for _, w := range []*wf.Workflow{f.config.Workflows.(*fake.Workflows).Object, r.Admission.Workflow} {
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}}}
		w.Spec.VolumeClaimGC = &wf.VolumeClaimGC{Strategy: wf.VolumeClaimGCOnCompletion}
	}
	owner.SeedRun(r)
}

func TestHoldWindowRefusalsNameTheCondition(t *testing.T) {
	for _, test := range []struct {
		name, detail string
		change       func(*wf.Workflow)
	}{
		{"phase", "Workflow phase is Pending", func(w *wf.Workflow) { w.Status.Phase = wf.WorkflowPending }},
		{"deletion", "Workflow is being deleted", func(w *wf.Workflow) { w.DeletionTimestamp = new(meta.Now()) }},
		{"shutdown", "Workflow is shutting down: Stop", func(w *wf.Workflow) { w.Spec.Shutdown = wf.ShutdownStrategyStop }},
		{"offload", "node status offloaded by Argo; nodes unavailable", func(w *wf.Workflow) { w.Status.OffloadNodeStatusVersion = "v1" }},
		{"workspace", "workspace volumes were deleted at completion", func(w *wf.Workflow) { w.Status.Phase = wf.WorkflowFailed }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := liveResume(t)
			setHoldCompletionCleanup(t, f)
			test.change(f.config.Workflows.(*fake.Workflows).Object)
			err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
			if err == nil || publicerr.Classify(err).Detail != test.detail || f.writes != 0 || f.dispatches != 0 {
				t.Fatal("refusal lost the precise condition or crossed acceptance", err, f.writes, f.dispatches)
			}
		})
	}
}

func checkLiveHoldCompletionCleanup(t *testing.T, exit int) {
	t.Helper()
	f, _ := patchNative(t)
	setHoldCompletionCleanup(t, f)
	statusTransport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		var reply bytes.Buffer
		destination := q.Err
		q.Err = &reply
		if q.Command[1] == "capture" {
			q.Command = append([]string(nil), q.Command...)
			q.Command[1] = "preview"
		}
		if err := statusTransport(ctx, q); err != nil {
			return err
		}
		body := bytes.ReplaceAll(reply.Bytes(), []byte(`"original_exit":7`), []byte(fmt.Sprintf(`"original_exit":%d`, exit)))
		if exit == 0 { // Older helpers may omit the field entirely.
			body = bytes.ReplaceAll(body, []byte(`"original_exit":0,`), nil)
		}
		_, err := destination.Write(body)
		return err
	}
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "")
	// Use the same live authority for inspection and patch preview.
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "exec" {
			_, id := frameIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":0,\"generation\":1,\"operation_id\":%q}\n", id)
			return err
		}
		return transport(ctx, q)
	}
	execActionableHold(t, f, e)
	patch, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	compositionOK(t, err)
	if !strings.Contains(patch.Patch, "reviewable edit") {
		t.Fatal("live hold lost patch preview", patch)
	}
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("resume lost the live Pod", f.dispatches, f.pods.Deletes)
	}
}

func checkUnavailableOffloadedHold(t *testing.T, mode string) {
	t.Helper()
	f := liveResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	nodes := w.Status.Nodes
	w.Status.Nodes, w.Status.OffloadNodeStatusVersion = nil, "snapshot-1"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if mode != "no reader" {
		f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
			switch mode {
			case "read failed":
				return nil, errors.New("storage unavailable")
			case "canceled":
				cancel()
				return nodes, nil
			}
			return nil, nil
		})
	}
	e := newTestExecutor(t, f.config)
	err := e.HoldResume(ctx, f.request)
	if err == nil || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("unread offloaded nodes authorized a resume", err, f.writes, f.dispatches)
	}
	if mode == "canceled" {
		if !errors.Is(err, context.Canceled) {
			t.Fatal("offload read lost cancellation", err)
		}
	} else if !strings.Contains(publicerr.Classify(err).Detail, "node status offloaded by Argo") {
		t.Fatal("offload failure lost its condition", err)
	}
	if _, err = e.Holds(ctx, f.request.Binding); err == nil {
		t.Fatal("unread offloaded status became an empty successful list")
	}
}
