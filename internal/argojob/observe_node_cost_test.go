//go:build observe_cost && observe_cost_s2

package argojob_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestObserveUnrelatedNodeHeartbeatCost(t *testing.T) {
	f := newNativeCostFixture(t, 100, 10)
	for i := range 1000 {
		_, err := f.kube.CoreV1().Nodes().Create(t.Context(), &core.Node{ObjectMeta: meta.ObjectMeta{Name: fmt.Sprintf("unrelated-%04d", i)}, Status: core.NodeStatus{Conditions: []core.NodeCondition{{Type: core.NodeReady, Status: core.ConditionTrue}}}}, meta.CreateOptions{})
		compositionOK(t, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ready, done, observed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { defer close(done); _ = f.hub.Run(ctx, func() { close(ready) }) }()
	<-ready
	before := f.hub.readCounts()
	go func() { defer close(observed); _ = f.executor.Run(ctx) }()
	defer func() { cancel(); <-observed; <-done }()
	costUntil(t, func() bool { return f.hub.observedTwice(f.names, before) })
	writes, evidence := f.progress.counts()
	ioBefore, cpuBefore := costProcessUsage(t)
	started := costNow()
	for wave := range 10 {
		for i := range 1000 {
			node, err := f.kube.CoreV1().Nodes().Get(ctx, fmt.Sprintf("unrelated-%04d", i), meta.GetOptions{})
			compositionOK(t, err)
			node.Status.Conditions[0].LastHeartbeatTime = meta.NewTime(compositionClock().AddDate(0, 0, wave+1))
			if i == 999 {
				node.Spec.Taints = []core.Taint{{Key: "barrier", Value: fmt.Sprint(wave), Effect: core.TaintEffectNoSchedule}}
			}
			_, err = f.kube.CoreV1().Nodes().Update(ctx, node, meta.UpdateOptions{})
			compositionOK(t, err)
		}
		costUntil(t, func() bool {
			nodes := f.hub.NodesForPods([]*core.Pod{{Spec: core.PodSpec{NodeName: "unrelated-0999"}}})
			return len(nodes) == 1 && len(nodes[0].Spec.Taints) == 1 && nodes[0].Spec.Taints[0].Value == fmt.Sprint(wave)
		})
	}
	ioAfter, cpuAfter := costProcessUsage(t)
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	after, afterEvidence := f.progress.counts()
	if after != writes || afterEvidence != evidence {
		t.Fatal("unrelated heartbeats wrote public progress", after-writes, afterEvidence-evidence)
	}
	t.Logf("observers=100 matching=10 cached_nodes=1001 unrelated_heartbeat_events=10000 wall_ms=%.4f process_cpu_ms=%.4f heap_bytes=%d cumulative_process_write_bytes=%d", float64(costNow().Sub(started))/1e6, cpuAfter-cpuBefore, memory.HeapAlloc, ioAfter-ioBefore)
}
