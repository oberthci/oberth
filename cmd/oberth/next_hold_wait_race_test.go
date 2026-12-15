package main

import (
	"context"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
)

func TestRunWaitContinuesAfterObservedHoldDisappears(t *testing.T) {
	b := fake.Bindings()
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}}
	lists := 0
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
		lists++
		if lists == 1 {
			return apicontract.HoldPage{}, nil
		}
		return apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", NodeID: "node", PodUID: "pod", Generation: 2}, PodName: "held-pod", Actionable: true}}}, nil
	}}
	a, out, diagnostic := fixture(t, b)
	now := a.config.Time()
	a.config.Now = func() time.Time { return now }
	a.config.Wait = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	code := a.run(t.Context(), []string{"run", "wait", "deadbeef", "--until", "held", "--timeout-s", "2"})
	if code != 0 || lists != 2 || !strings.Contains(out.String(), "node:pod:2") {
		t.Fatal("wait returned without a current hold", code, lists, out.String(), diagnostic.String())
	}
}
