package argojob

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
)

func TestStartupProbeBudgetKeepsAttemptedHoldsVisible(t *testing.T) {
	for _, budget := range []time.Duration{350 * time.Millisecond, 30 * time.Second} {
		t.Run(budget.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkStartupProbeBudget(t, budget) })
		})
	}
}

func checkStartupProbeBudget(t *testing.T, budget time.Duration) {
	t.Helper()
	pods := &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	e := reviewProbeExecutor(t, pods, clock.RealClock{}.Now)
	started := e.started.Add(time.Millisecond)
	<-time.After(time.Second)
	probes := make([]holdProbe, 9)
	for i := range probes {
		probes[i] = reviewProbe(i, false)
	}
	for cycle := 0; cycle < 4; cycle++ {
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		e.probeHolds(ctx, make([]model.LiveHold, len(probes)), probes)
		cancel()
		checked := 0
		for _, probe := range probes {
			if e.holdObservations[probe.key].attempted.IsZero() {
				continue
			}
			checked++
			if e.unprobedStartup(startupProbePod(probe.key, started), probe.observation.hold) {
				t.Errorf("round %d: attempted real hold %s remains hidden", cycle+1, probe.key.uid)
			}
		}
		if cycle == 3 && checked != len(probes) {
			t.Fatalf("only %d of %d holds were attempted", checked, len(probes))
		}
	}
}

func startupProbePod(key holdPodKey, started time.Time) *core.Pod {
	return &core.Pod{
		ObjectMeta: meta.ObjectMeta{UID: types.UID(key.uid)},
		Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{
			Name: "main", RestartCount: key.restart,
			State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(started)}},
		}}},
	}
}
