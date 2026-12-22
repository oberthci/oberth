package argojob

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"k8s.io/utils/clock"
)

func TestNewHoldVisibleAfterProbeBudgetDeferrals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		pods := &reviewProbePods{exec: slowReadyHoldReply}
		e := reviewProbeExecutor(t, pods, wall)
		started := e.started.Add(time.Millisecond)
		<-time.After(time.Second)
		probes := make([]holdProbe, 17)
		for i := range probes {
			probes[i] = reviewProbe(i, i < 16)
		}
		target := probes[16]
		for round := 0; round < 4; round++ {
			e.probeHolds(t.Context(), make([]model.LiveHold, len(probes)), probes)
			memo := e.holdObservations[target.key]
			if !memo.attempted.IsZero() || !memo.probed.IsZero() {
				t.Fatal("fixture did not exhaust the probe budget before the new hold", memo)
			}
			if e.unprobedStartup(startupProbePod(target.key, started), target.observation.hold) {
				t.Errorf("round %d: budget-deferred real hold remains hidden", round+1)
			}
			if h := e.observedHold(startupProbePod(target.key, started), target.observation.hold); !h.AvailabilityUnknown || h.Actionable {
				t.Fatal("budget-deferred hold was not unknown", h)
			}
		}
	})
}

func slowReadyHoldReply(ctx context.Context, q ExecRequest) error {
	select {
	case <-time.After(900 * time.Millisecond):
	case <-ctx.Done():
		return ctx.Err()
	}
	_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"heldSince\":%[1]q,\"offered_at\":%[1]q,\"ttl\":1200,\"remaining_ms\":60000}\n", (clock.RealClock{}).Now().Format(time.RFC3339))
	return err
}
