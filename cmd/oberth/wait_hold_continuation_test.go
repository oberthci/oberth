package main

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"testing"
)

func TestRunWaitJSONContinuationUsesListedHolds(t *testing.T) {
	b := fake.Bindings()
	old := model.HeldNotice{RunID: "deadbeef", NodeID: "old", PodUID: "pod", Generation: 1}
	fresh := old
	fresh.NodeID, fresh.Actionable = "fresh", true
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{HoldEndCursor: 11, Run: &stepmodel.RunSummary{ID: old.RunID, Status: stepmodel.RunRunning}, HeldNotices: []model.HeldNotice{old}, AfterHolds: []string{"prior:pod:1", old.ContinuationKey()}}}
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: fresh, PodName: "held-pod"}}}}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "wait", old.RunID, "--until", "held", "--after-holds", `["prior:pod:1"]`, "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var got apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"prior:pod:1", fresh.ContinuationKey()}
	if got.HoldEndCursor != 11 || len(got.HeldNotices) != 1 || got.HeldNotices[0].NodeID != fresh.NodeID || !slices.Equal(got.AfterHolds, want) {
		t.Fatalf("delivered=%v after_holds=%v want=%v", got.HeldNotices, got.AfterHolds, want)
	}
}
