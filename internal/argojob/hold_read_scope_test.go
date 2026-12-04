package argojob_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/runlog"
)

func addRunningReadSiblings(t *testing.T, f *liveResumeFixture) {
	t.Helper()
	nativeHeldSibling(t, f, "second")
	nativeHeldSibling(t, f, "third")
	siblings := f.config.Pods.(heldSiblings)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects = append(cache.PodObjects, siblings.second, siblings.additional[0])
	for _, p := range cache.PodObjects[1:] {
		p.Status.ContainerStatuses[0].Ready = false
	}
}

func TestPatchReadOnlyProbesSelectedPod(t *testing.T) {
	for _, selected := range []bool{false, true} {
		t.Run(map[bool]string{false: "implicit", true: "explicit"}[selected], func(t *testing.T) {
			f, _ := patchNative(t)
			addRunningReadSiblings(t, f)
			transport := f.pods.ExecFunc
			calls := map[string]int{}
			var callsMu sync.Mutex
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				callsMu.Lock()
				calls[q.Pod]++
				callsMu.Unlock()
				if q.Pod != f.request.Hold.PodName {
					return absentHoldSocket()
				}
				return transport(ctx, q)
			}
			e := argojob.New(f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			clear(calls)
			step := ""
			if selected {
				step = f.request.Hold.Step
			}
			patch, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: step})
			if err != nil || !strings.Contains(patch.Patch, "reviewable edit") {
				t.Fatal(patch, err)
			}
			// One selected status check and one selected preview RPC.
			if len(calls) != 1 || calls[f.request.Hold.PodName] != 2 {
				t.Fatal("patch read executed in sibling Pods", calls)
			}
			t.Logf("three armed Pods: patch read execs %v", calls)
		})
	}
}

func TestLogPreviewOnlyProbesSelectedPod(t *testing.T) {
	f := liveResume(t)
	addRunningReadSiblings(t, f)
	transport := f.pods.ExecFunc
	calls := map[string]int{}
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		calls[q.Pod]++
		if q.Pod != f.request.Hold.PodName {
			return absentHoldSocket()
		}
		return transport(ctx, q)
	}
	h := f.request.Hold
	entry := runlog.ContainerLog{Step: h.Step, NodeID: h.NodeID, PodName: h.PodName, PodUID: h.PodUID, Namespace: f.request.Binding.Workflow.Namespace, Container: "main", Main: true, State: runlog.Following}
	source, err := argojob.New(f.config).OpenLogPreview(t.Context(), f.request.Binding, entry)
	compositionOK(t, err)
	compositionOK(t, source.Close())
	if len(calls) != 1 || calls[h.PodName] != 1 {
		t.Fatal("log preview executed in sibling Pods", calls)
	}
	t.Logf("three armed Pods: log preview status execs %v", calls)
}
