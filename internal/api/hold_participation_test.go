package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldParticipationHTTPAndMCP(t *testing.T) {
	end := time.Date(2026, 1, 1, 12, 20, 0, 0, time.UTC)
	ended := end.Add(-19 * time.Minute)
	start := end.Add(-20 * time.Minute)
	for _, reason := range []string{"held; no agent waiting", "held; agent waiting", "told lane 1 min ago", "lane is on it, last action 1 min ago", "lane session ended", ""} {
		t.Run(reason, func(t *testing.T) {
			hold := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 2, HeldSince: start}, HoldReason: reason, End: end}
			if reason == "lane session ended" {
				hold.Participants = []model.HoldParticipant{{Label: "lane", EndedAt: &ended}}
			}
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Steps: []stepmodel.RunStep{{Path: "build", HoldReason: reason}}}, Holds: []model.LiveHold{hold}}}
				b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{hold}}}
			})
			for _, w := range []*httptest.ResponseRecorder{request(f, "GET", "/api/runs/12345678", nil), rpc(f, "run_get", map[string]any{"id": "12345678"}), rpc(f, "run_hold_list", map[string]any{"id": "12345678"})} {
				assertSuccess(t, w)
				checkHoldParticipationWire(t, w.Body.String(), hold)
			}
		})
	}
}

func checkHoldParticipationWire(t *testing.T, body string, hold model.LiveHold) {
	t.Helper()
	reason := hold.HoldReason
	if reason != "" && !strings.Contains(body, `"hold_reason":"`+reason+`"`) || reason == "" && strings.Contains(body, `"hold_reason"`) {
		t.Fatal(body)
	}
	if !strings.Contains(body, `"held_since":"`+hold.HeldSince.Format(time.RFC3339)+`"`) || !strings.Contains(body, `"end":"`+hold.End.Format(time.RFC3339)+`"`) {
		t.Fatal(body)
	}
	for _, participant := range hold.Participants {
		if !strings.Contains(body, `"ended_at":"`+participant.EndedAt.Format(time.RFC3339)+`"`) {
			t.Fatal(body)
		}
	}
}
