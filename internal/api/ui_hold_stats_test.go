package api_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func skewWireStats() model.AssistStats {
	c := model.AssistStatsCounts{HoldsNotOpenedTold: 3, HoldsNotOpenedUntold: 1, HoldsWithExecPatchOrResume: 3, HoldsResumed: 4, HoldsPassed: 3, HoldsFailed: 1, MinutesNotRepeated: new(32.5), HoldClaims: 2, HoldsEndedOverExpected: 1, SupersededWhileHeld: 1, HoldsOpened: 6, HoldsNotOpened: 4, CancelledWhileHeld: 2, ExpiredHolds: 3, NotOpenedReasons: []model.AssistReasonCount{{Reason: "expired", Count: 2}, {Reason: "cancelled", Count: 2}}, WindowRunCount: 4, RunCount: 4, ExecSessions: 12, HoldsOffered: 10, Resumes: 4, MedianExecSessionsPerRun: new(1.0), MedianHoldsOfferedPerRun: new(.5), MedianResumesPerRun: new(.5), SkewNote: "one run exceeds 25% of activity", TopExecRuns: []model.AssistRunContribution{{ID: "exec-run", Repo: "origin/team/a", Count: 10, SharePercent: 83.333}}, TopHoldRuns: []model.AssistRunContribution{{ID: "hold-run", Repo: "origin/team/b", Count: 9, SharePercent: 90}}}
	return model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/a", AssistStatsCounts: c}, {Repo: "origin/team/b", AssistStatsCounts: c}}}
}

func TestHoldStatsSkewHTTPAndMCP(t *testing.T) {
	want := skewWireStats()
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: want}}
	})
	web := request(f, "GET", "/api/runs/hold-stats?since=7d", nil)
	mcp := rpc(f, "run_hold_stats", map[string]any{"since": "7d"})
	assertSuccess(t, web)
	assertSuccess(t, mcp)
	var reply struct {
		Result struct {
			StructuredContent json.RawMessage
			Content           []struct{ Text string }
		}
	}
	if err := json.Unmarshal(mcp.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{web.Body.Bytes(), reply.Result.StructuredContent, []byte(reply.Result.Content[0].Text)} {
		var got model.AssistStats
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("wire lost stats summaries", string(raw))
		}
	}
}
