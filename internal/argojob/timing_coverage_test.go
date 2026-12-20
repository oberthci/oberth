package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func endedTimingWorkflow(w *wf.Workflow, at time.Time) *wf.Workflow {
	w = w.DeepCopy()
	for id, node := range w.Status.Nodes {
		node.StartedAt, node.FinishedAt = meta.NewTime(at), meta.NewTime(at.Add(2*time.Second))
		if node.Type == wf.NodeTypePod {
			node.Phase = wf.NodeSucceeded
		}
		w.Status.Nodes[id] = node
	}
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, meta.NewTime(at.Add(2*time.Second))
	return w
}

func endedTimingPod(w *wf.Workflow, at time.Time) *core.Pod {
	return &core.Pod{ObjectMeta: meta.ObjectMeta{
		Name: "pod", Namespace: w.Namespace, UID: "pod-one", CreationTimestamp: meta.NewTime(at),
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": "workflow.build"},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}},
	}, Status: core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{
		Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(at), FinishedAt: meta.NewTime(at.Add(2 * time.Second))},
	}}}}}
}

type timingCoverageRun struct {
	e   *Executor
	tr  *tracking
	w   *wf.Workflow
	at  time.Time
	seq uint64
}

func (v *timingCoverageRun) send(source string, epoch uint64, object any, healthy bool) {
	v.seq++
	o := argowatch.NativeObservation{Source: source, Epoch: epoch, Sequence: v.seq, At: v.at.Add(time.Duration(v.seq) * time.Second), Healthy: healthy, Synced: healthy}
	switch x := object.(type) {
	case *wf.Workflow:
		o.Object = x
	case *core.Pod:
		o.Object = x
	}
	v.e.timings.receive(o)
}

func TestTimingCoverageMatchesWhatWasWatched(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  bool
		run  func(*timingCoverageRun)
	}{
		{"complete", false, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"snapshot reads the final workflow first", false, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.e.timingSnapshot(v.tr, endedTimingWorkflow(v.w, v.at), []*core.Pod{endedTimingPod(v.w, v.at)})
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"pod never observed", true, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"pod watch broke and stayed broken", true, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.send("pod", 2, nil, false)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"pod watch broke before its first object", true, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 2, nil, false)
			v.send("pod", 2, nil, true)
			v.send("pod", 2, endedTimingPod(v.w, v.at), true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"skipped step", false, func(v *timingCoverageRun) {
			n := v.w.Status.Nodes["n"]
			n.Type, n.Phase = wf.NodeTypeSkipped, wf.NodeSkipped
			v.w.Status.Nodes["n"] = n
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
		}},
		{"offloaded nodes", true, func(v *timingCoverageRun) {
			w := endedTimingWorkflow(v.w, v.at)
			w.Status.Nodes, w.Status.OffloadNodeStatusVersion = nil, "v1"
			v.send("workflow", 1, w, true)
		}},
		{"run ended before the watch synced", true, func(v *timingCoverageRun) {
			v.send("workflow", 1, nil, true)
			v.send("pod", 1, nil, true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
		}},
		{"run ended before the first observation", true, func(v *timingCoverageRun) {
			w := endedTimingWorkflow(v.w, v.at.Add(-time.Hour))
			w.CreationTimestamp = meta.NewTime(v.at.Add(-time.Hour))
			v.send("workflow", 1, w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at.Add(-time.Hour)), true)
		}},
		{"pod deleted after its end", false, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
			v.seq++
			v.e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: v.seq, At: v.at.Add(9 * time.Second), Healthy: true, Synced: true, Deleted: true, Object: endedTimingPod(v.w, v.at)})
		}},
		{"workflow deleted after its end", false, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
			v.seq++
			v.e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: v.seq, At: v.at.Add(9 * time.Second), Healthy: true, Synced: true, Deleted: true, Object: endedTimingWorkflow(v.w, v.at)})
		}},
		{"watch breaks after the end of the run", false, func(v *timingCoverageRun) {
			v.send("workflow", 1, v.w, true)
			v.send("pod", 1, endedTimingPod(v.w, v.at), true)
			v.send("workflow", 1, endedTimingWorkflow(v.w, v.at), true)
			v.send("pod", 2, nil, false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tr, m, w := timingFixture(t)
			v := &timingCoverageRun{e: e, tr: tr, w: w, at: e.config.Now()}
			tc.run(v)
			e.config.Now = func() time.Time { return v.at.Add(time.Minute) }
			if err := e.sealTiming(t.Context(), tr); err != nil {
				t.Fatal(err)
			}
			got := m.writes[len(m.writes)-1]
			if got.Workflow.Incomplete != tc.gap {
				t.Errorf("incomplete=%v want %v; workflow=%+v step=%+v", got.Workflow.Incomplete, tc.gap, got.Workflow, got.Steps["build"])
			}
		})
	}
}
