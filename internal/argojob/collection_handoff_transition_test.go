package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type m8StartingUnrecordedPods struct {
	*fake.Pods
	lists int
}

func (p *m8StartingUnrecordedPods) List(ctx context.Context, opts meta.ListOptions) (*core.PodList, error) {
	p.lists++
	current := p.Object.DeepCopy()
	if p.lists == 1 {
		current.ResourceVersion = "1"
		current.Spec.NodeName = ""
		current.Status = core.PodStatus{Phase: core.PodPending}
	}
	return &core.PodList{Items: []core.Pod{*current}}, nil
}
func TestM8UnrecordedPodBecomesReadableAcrossHandoff(t *testing.T) {
	db, native, b, pod := collectionFixture(t)
	native.Object.DeletionTimestamp = nil
	native.Object.Status.Nodes = wf.Nodes{}
	pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	pod.ResourceVersion = "2"
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	pods := &m8StartingUnrecordedPods{Pods: &fake.Pods{Object: pod}}
	e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: pods, Cache: &fake.Cache{WorkflowObject: native.Object}, Now: compositionClock})
	ready, pending, err := argojob.ReviewArchivePasses(e, t.Context(), b)
	if pods.lists < 2 {
		t.Fatal("probe did not cross source inventory and cleanup", pods.lists, err)
	}
	if ready && pending == 0 && pods.Object != nil {
		t.Fatalf("readable unrecorded Pod stranded behind committed handoff: ready=%v pending=%d lists=%d deletes=%d err=%v", ready, pending, pods.lists, pods.Deletes, err)
	}
	if pods.Object != nil || pods.Deletes != 1 {
		t.Fatal("probe did not complete source capture and cleanup", pending, err)
	}
	entries, err := logs.Containers(t.Context(), b.RunID)
	compositionOK(t, err)
	if len(entries) != 2 {
		t.Fatal("probe lost container inventory", entries)
	}
	for _, entry := range entries {
		if entry.State != runlog.Captured || entry.Reason != "" {
			t.Fatal("probe lost readable output", entry)
		}
	}
}

func TestM8UnrecordedPodBecomesReadableAcrossExpiredHandoff(t *testing.T) {
	db, native, b, pod := collectionFixture(t)
	native.Object.DeletionTimestamp = nil
	native.Object.Status.Nodes = wf.Nodes{}
	pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	pod.ResourceVersion = "2"
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	pods := &m8StartingUnrecordedPods{Pods: &fake.Pods{Object: pod}}
	e := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: pods, Cache: &fake.Cache{WorkflowObject: native.Object}, Now: compositionClock})
	ready, pending, err := argojob.ReviewExpiredArchivePasses(e, t.Context(), b)
	if pods.lists < 2 {
		t.Fatal("probe did not cross source inventory and cleanup", pods.lists, err)
	}
	if ready && pending == 0 && pods.Object != nil {
		t.Fatalf("readable unrecorded Pod stranded behind committed handoff: ready=%v pending=%d lists=%d deletes=%d err=%v", ready, pending, pods.lists, pods.Deletes, err)
	}
	if pods.Object != nil || pods.Deletes != 1 {
		t.Fatal("probe did not complete source capture and cleanup", pending, err)
	}
	entries, err := logs.Containers(t.Context(), b.RunID)
	compositionOK(t, err)
	if len(entries) != 2 {
		t.Fatal("probe lost container inventory", entries)
	}
	for _, entry := range entries {
		if entry.State != runlog.Captured || entry.Reason != "" {
			t.Fatal("probe lost readable output", entry)
		}
	}
}
