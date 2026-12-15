package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldParticipationHTTPAndMCP(t *testing.T) {
	for _, reason := range []string{"held; no agent waiting; ends 12:20 UTC", "held; agent waiting; ends 12:20 UTC", "told lane@box 1 min ago", "lane@box is on it, last action 1 min ago", "lane@box session ended 12:01", ""} {
		t.Run(reason, func(t *testing.T) {
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Steps: []stepmodel.RunStep{{Path: "build", HoldReason: reason}}}}}
				b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HoldReason: reason}}}}
			})
			for _, w := range []*httptest.ResponseRecorder{request(f, "GET", "/api/runs/12345678", nil), rpc(f, "run_get", map[string]any{"id": "12345678"}), rpc(f, "run_hold_list", map[string]any{"id": "12345678"})} {
				assertSuccess(t, w)
				if reason != "" && !strings.Contains(w.Body.String(), reason) {
					t.Fatal(w.Body.String())
				}
				if reason == "" && strings.Contains(w.Body.String(), "lane@box") {
					t.Fatal(w.Body.String())
				}
			}
		})
	}
}
