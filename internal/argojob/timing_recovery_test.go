package argojob

import (
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeTimingRestartClosesAtCommittedEndpoint(t *testing.T) {
	t.Parallel()
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	old := stepmodel.NativeTiming{WorkflowUID: tr.binding.Workflow.UID, Process: "previous", Sequence: 100, Incomplete: true, Cutoff: new(at), Sources: []stepmodel.NativeCoverage{{Source: "pod", Epoch: 7, Sequence: 100, LastTrusted: new(at), Healthy: true}}, Causes: []stepmodel.NativeCauseInterval{{Cause: "image", Source: "pod", Epoch: 7, First: at, Last: at, Open: true}}}
	owner.restore(old, map[string]stepmodel.NativeTiming{"build": old})
	value := owner.steps["build"]
	if len(value.Gaps) != 1 || value.Gaps[0].From == nil || !value.Gaps[0].From.Equal(at) || value.Causes[0].Open || value.Process == "previous" {
		t.Fatal("restart invented a continuous span", value)
	}
	for i := range 20 {
		source := argowatch.NativeObservation{Source: "pod", Epoch: uint64(i + 1), Sequence: uint64(i*2 + 1), At: at.Add(time.Duration(i+1) * time.Second), Healthy: true, Synced: true}
		value = timingHealth(value, source, true)
		source.Sequence++
		source.Healthy = false
		value = timingHealth(value, source, false)
		value = stateport.BoundNativeTiming(value, "build")
	}
	if len(value.Gaps) > 8 || value.Omitted.Gaps == 0 || !value.Incomplete {
		t.Fatal("gap history escaped its bound", value)
	}
}

func TestNativeTimingBoundedResyncIsSilentAndRejectsOlderInput(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	children := []string{}
	for i := range 5 {
		id := fmt.Sprint("n", i)
		children = append(children, id)
		w.Status.Nodes[id] = wf.NodeStatus{ID: id, Name: fmt.Sprintf("%s.build(%d)", w.Name, i), TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending}
	}
	delete(w.Status.Nodes, "n")
	w.Status.Nodes["retry"] = wf.NodeStatus{ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry, Children: children}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 10, At: at.Add(time.Second), Healthy: true, Synced: true, Object: w.DeepCopy()})
	older := w.DeepCopy()
	older.Status.Message = "an out-of-order message"
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 5, At: at, Healthy: true, Synced: true, Object: older})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != 1 {
		t.Fatal("bounded resync or stale input rewrote a receipt", len(m.writes))
	}
}

func TestNativeTimingRecoveryRetainsTheRunKeyBound(t *testing.T) {
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	old := stepmodel.NativeTiming{WorkflowUID: tr.binding.Workflow.UID, Process: "previous"}
	rows := map[string]stepmodel.NativeTiming{}
	for i := range stateport.NativeTimingKeys {
		rows[fmt.Sprintf("step-%04d", i)] = old
	}
	owner.steps["new-before-load"] = owner.workflow.Clone()
	owner.restore(old, rows)
	if len(owner.steps) != stateport.NativeTimingKeys || owner.workflow.Omitted.Keys != 1 || !owner.workflow.Incomplete {
		t.Fatal("restart exceeded the run bound or hid the omitted key", len(owner.steps), owner.workflow.Omitted)
	}
}

func TestNativeTimingRecoveryJoinsOnlyMatchingAttempts(t *testing.T) {
	at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	old := []stepmodel.NativeAttemptTiming{{NodeID: "n", PodUID: "one", PodCreated: new(at), Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: new(at)}}}}
	current := []stepmodel.NativeAttemptTiming{{NodeID: "n", PodUID: "one", Containers: []stepmodel.NativeContainerTiming{{Name: "main", Finished: new(at)}}}, {NodeID: "n", PodUID: "two", Containers: []stepmodel.NativeContainerTiming{{Name: "main", Restart: 1}}}}
	merged := mergeTimingAttempts(old, current)
	if len(merged) != 2 || merged[0].PodCreated == nil || merged[0].Containers[0].Started == nil || merged[0].Containers[0].Finished == nil {
		t.Fatal("matching receipt lost a native milestone", merged)
	}
	if merged[1].PodCreated != nil || merged[1].Containers[0].Started != nil || merged[1].Containers[0].CommandStarted != nil {
		t.Fatal("replacement borrowed another attempt's milestones", merged[1])
	}
}

func TestNativeTimingRecoveryKeepsAlreadyAcceptedBreak(t *testing.T) {
	e, tr, _, w := timingFixture(t)
	at := e.config.Now()
	newAt := at.Add(time.Second)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: newAt, Healthy: true, Synced: true, Object: w})
	pod := ownedTimingPod(w)
	pod.CreationTimestamp = meta.NewTime(newAt)
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: newAt, Healthy: true, Synced: true, Object: pod})
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 2, Sequence: 3, At: newAt.Add(time.Second)})
	old := stepmodel.NativeTiming{WorkflowUID: tr.binding.Workflow.UID, Process: "previous", Sources: []stepmodel.NativeCoverage{{Source: "pod", Epoch: 7, Sequence: 9, Healthy: true, LastTrusted: new(at)}}}
	owner := e.timings.owners[w.Name]
	owner.restore(old, map[string]stepmodel.NativeTiming{"build": old})
	value := owner.steps["build"]
	kept := false
	for _, gap := range value.Gaps {
		kept = kept || gap.Source == "pod" && gap.From != nil && gap.From.Equal(newAt) && gap.Until == nil
	}
	if !kept || value.Attempts[0].PodCreated == nil || !value.Incomplete {
		t.Fatal("recovery replaced the current accepted prefix", value)
	}
}

func TestRecoveryKeepsEvictionEvidence(t *testing.T) {
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	old := stepmodel.NativeTiming{WorkflowUID: tr.binding.Workflow.UID, Process: "previous", Attempts: []stepmodel.NativeAttemptTiming{{NodeID: "n", PodUID: "p"}}}
	current := old.Clone()
	current.Process = owner.workflow.Process
	a := &current.Attempts[0]
	a.Evicted = true
	a.EvictionResource = "disk_pressure"
	a.AssignedNode = "node"
	owner.steps["build"] = current
	owner.restore(old, map[string]stepmodel.NativeTiming{"build": old})
	got := owner.steps["build"].Attempts[0]
	if !got.Evicted || got.AssignedNode != "node" || got.EvictionResource != "disk_pressure" {
		t.Fatalf("restore dropped accepted fields: evicted=%t node=%q pressure=%q", got.Evicted, got.AssignedNode, got.EvictionResource)
	}
	merged := mergeTimingAttempts([]stepmodel.NativeAttemptTiming{got}, old.Attempts)
	if !merged[0].Evicted || merged[0].AssignedNode != "node" || merged[0].EvictionResource != "disk_pressure" {
		t.Fatal("sparse observation erased eviction evidence", merged)
	}
}
