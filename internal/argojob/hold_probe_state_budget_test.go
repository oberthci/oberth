package argojob

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
)

type probeEndBudgetCache struct {
	Cache
	pods []*core.Pod
}

func (c probeEndBudgetCache) Pods(string) []*core.Pod { return c.pods }

func (probeEndBudgetCache) Workflow(string) (*wf.Workflow, bool) { return nil, false }

type slowProbeEndState struct{ Pods }

func (slowProbeEndState) Get(ctx context.Context, _ string, _ meta.GetOptions) (*core.Pod, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestHoldProbeEndLoggingKeepsBatchBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		pods := &reviewProbePods{Pods: slowProbeEndState{}, exec: func(ctx context.Context, q ExecRequest) error {
			if q.Pod == "pod-0" || q.Pod == "pod-1" || q.Pod == "pod-2" || q.Pod == "pod-3" {
				return batchDrainHoldStatus(ctx, q)
			}
			<-ctx.Done()
			return apierrors.NewInternalError(errors.New(probeExecTaskMissing))
		}}
		e := reviewProbeExecutor(t, pods, wall)
		probes := make([]holdProbe, 9)
		cache := probeEndBudgetCache{}
		for i := range probes {
			probes[i] = reviewProbe(i, true)
			cache.pods = append(cache.pods, &core.Pod{
				ObjectMeta: meta.ObjectMeta{Name: probes[i].observation.hold.PodName, UID: types.UID(probes[i].key.uid)},
				Status:     core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}},
			})
		}
		e.config.Cache = cache
		holds := make([]model.LiveHold, len(probes))
		started := wall()
		e.probeHolds(t.Context(), holds, probes)
		limit := min(holdDiscoveryTimeout, e.config.ObservationTimeout)
		bound := min(holdDiscoveryBudget, e.config.ObservationTimeout) + limit
		if elapsed := wall().Sub(started); elapsed > bound {
			t.Fatalf("end-log classification extended discovery to %s; existing batch-plus-exec bound is %s", elapsed, bound)
		}
	})
}

func TestHoldProbeEndedRetainsParentCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAmbiguousProbe(t)
		p := &core.Pod{ObjectMeta: meta.ObjectMeta{UID: types.UID(f.candidate.key.uid)}}
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
		f.e.config.Cache = endedProbeCache{pod: p, workflow: &wf.Workflow{}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f.e.config.Pods = &reviewProbePods{exec: func(probe context.Context, _ ExecRequest) error {
			<-probe.Done()
			cancel()
			return probe.Err()
		}}
		f.e.discoverHold(ctx, t.Context(), f.candidate)
		if !strings.Contains(f.logs.String(), `"level":"DEBUG"`) {
			t.Fatalf("ended main during parent cancellation lost DEBUG: %s", f.logs.String())
		}
	})
}
