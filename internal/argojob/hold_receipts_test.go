package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHeldGoneAttemptNeedsDurableReceipt(t *testing.T) {
	t.Parallel()
	w := &wf.Workflow{Status: wf.WorkflowStatus{Nodes: wf.Nodes{
		"held": {ID: "held", Type: wf.NodeTypePod, Phase: wf.NodeRunning},
		"gone": {ID: "gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded},
	}}}
	holds := []model.LiveHold{{HeldNotice: model.HeldNotice{NodeID: "held"}}}
	if err := inPodNativeReceipts(w, nil, holds, nil); err == nil {
		t.Fatal("gone attempt was carried without a durable receipt")
	}
	rows := []stateport.Node{{NodeID: "gone", PodUID: "collected-pod", Status: stepmodel.StepPassed}}
	if err := inPodNativeReceipts(w, rows, holds, nil); err != nil {
		t.Fatal("durable carried attempt refused", err)
	}
	n := w.Status.Nodes["gone"]
	n.Phase = wf.NodeRunning
	w.Status.Nodes["gone"] = n
	if err := inPodNativeReceipts(w, rows, holds, nil); err == nil {
		t.Fatal("another running native attempt was carried")
	}
}

func TestMissingReceiptNamesOneSiblingEveryTime(t *testing.T) {
	t.Parallel()
	w := &wf.Workflow{Status: wf.WorkflowStatus{Nodes: wf.Nodes{}}}
	w.Name = "flow"
	for _, id := range []string{"a", "b", "c", "d"} {
		w.Status.Nodes[id] = wf.NodeStatus{ID: id, Name: "flow.step-" + id, Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	}
	holds := []model.LiveHold{{HeldNotice: model.HeldNotice{NodeID: "a"}}}
	for range 50 {
		p := publicerr.Classify(inPodNativeReceipts(w, nil, holds, nil))
		if p.Detail != "Sibling step step-b has no durable final receipt" {
			t.Fatal("the named sibling changed between reads", p.Detail)
		}
	}
}

func TestReadyPodNeedsHeldReceipt(t *testing.T) {
	t.Parallel()
	p := &core.Pod{Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", Ready: true, State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	p.UID = "running-sibling"
	if err := inPodReceipts([]*core.Pod{p}, nil, nil, nil); !holdWaiting(err) {
		t.Fatal("Pod readiness alone certified a held sibling", err)
	}
	holds := []model.LiveHold{{HeldNotice: model.HeldNotice{PodUID: string(p.UID)}}}
	if err := inPodReceipts([]*core.Pod{p}, nil, holds, nil); err != nil {
		t.Fatal("current held receipt did not exempt its own Pod", err)
	}
}

func TestDeletingFinishedPodNeedsFinalReceipt(t *testing.T) {
	t.Parallel()
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "finished", UID: "finished-uid", DeletionTimestamp: new(meta.Time{})}, Status: core.PodStatus{Phase: core.PodSucceeded}}
	if err := inPodReceipts([]*core.Pod{p}, nil, nil, nil); err == nil || holdWaiting(err) {
		t.Fatal("deleting Pod bypassed its durable final receipt", err)
	}
	rows := []stateport.Node{{PodUID: string(p.UID), Status: stepmodel.StepPassed}}
	if err := inPodReceipts([]*core.Pod{p}, rows, nil, nil); !holdWaiting(err) {
		t.Fatal("deleting sibling lost its wait", err)
	}
	p.DeletionTimestamp = nil
	if err := inPodReceipts([]*core.Pod{p}, rows, nil, nil); err != nil {
		t.Fatal("finished sibling blocked resume", err)
	}
}
