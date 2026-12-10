package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsMissingHoldHistory(t *testing.T) {
	for _, status := range []string{"cancelled", "running"} {
		t.Run(status, func(t *testing.T) {
			s, r := assistFixture(t)
			q := offerIntent(r)
			for _, generation := range []int64{1, 2} {
				q.Cycle.Generation = generation
				requireOK(t, s.Assist(t.Context(), stateport.Action{}, q))
			}
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status=?,summary=json_set(summary,'$.status',?) WHERE id=?`, status, status, r.ID)
			requireOK(t, err)
			got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
			requireOK(t, err)
			want := []model.AssistReasonCount{{Reason: "outcome unknown", Count: 2}}
			if got.Totals.HoldsOffered != 2 || got.Totals.HoldsNotPickedUp != 2 || got.Totals.CancelledWhileHeld != 0 || !reflect.DeepEqual(got.Totals.NotPickedUpReasons, want) {
				t.Fatalf("missing per-hold outcome inferred from %s run: %+v", status, got.Totals)
			}
		})
	}
}
