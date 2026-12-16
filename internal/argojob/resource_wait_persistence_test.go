package argojob

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type waitWriteCounter struct {
	ProgressStore
	writes int
}

func (p *waitWriteCounter) SaveProgress(context.Context, string, stateport.Progress) error {
	p.writes++
	return nil
}

type waitNodeCapacity struct {
	Cache
	capacity core.ResourceList
}

func (waitNodeCapacity) OnChange(func(string)) {}

func (c waitNodeCapacity) ResourceSnapshot() argowatch.ResourceCapacity {
	return argowatch.ResourceCapacity{Largest: c.capacity.DeepCopy()}
}

func TestResourceWaitCapacityChangesDoNotWriteProgress(t *testing.T) {
	for _, tc := range []struct {
		kind       core.ResourceName
		quantities []string
	}{
		{core.ResourceCPU, []string{"16", "8", "32"}},
		{core.ResourceMemory, []string{"16Gi", "8Gi", "32Gi"}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			progress := &waitWriteCounter{}
			cache := waitNodeCapacity{capacity: core.ResourceList{}}
			now := time.Unix(100, 0)
			e := newTestExecutor(t, Config{Progress: progress, Cache: cache, Now: func() time.Time { return now }})
			t.Cleanup(e.queue.ShutDown)
			tr := &tracking{plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
			w := &wf.Workflow{
				ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "workflow"},
				Spec:       wf.WorkflowSpec{Templates: []wf.Template{{Name: "build", Container: &core.Container{}}}},
				Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{
					"node": {ID: "node", Name: "run.build", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending},
				}},
			}
			pod := &core.Pod{
				ObjectMeta: meta.ObjectMeta{
					Name: "pod", Namespace: "ci", UID: "pod", CreationTimestamp: meta.NewTime(e.config.Now()),
					Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
					Annotations:     map[string]string{"workflows.argoproj.io/node-id": "node", "workflows.argoproj.io/node-name": "run.build"},
					OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}},
				},
				Spec: core.PodSpec{Containers: []core.Container{{Name: "main", Resources: core.ResourceRequirements{Requests: core.ResourceList{
					core.ResourceCPU: resource.MustParse("3900m"), core.ResourceMemory: resource.MustParse("4Gi"),
				}}}}},
				Status: core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{
					Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "Insufficient " + string(tc.kind),
				}}},
			}
			for i, quantity := range tc.quantities {
				now = now.Add(time.Hour)
				cache.capacity[tc.kind] = resource.MustParse(quantity)
				o, err := e.project(t.Context(), tr, w, []*core.Pod{pod})
				if err != nil || o.Diagnostic == nil || o.Diagnostic.ResourceWait == nil {
					t.Fatal("missing current resource wait", o, err)
				}
				if err := e.saveProgress(t.Context(), tr, o); err != nil {
					t.Fatal(err)
				}
				if progress.writes != 1 {
					t.Fatalf("node capacity change %d rewrote waiting run: writes=%d", i, progress.writes)
				}
			}
		})
	}
}
