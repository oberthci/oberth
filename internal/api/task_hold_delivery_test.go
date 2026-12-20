package api_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestWaitOperationsKeepDeliveryAfterRetention(t *testing.T) {
	for _, name := range []string{"run_wait", "commit_wait", "events_wait"} {
		t.Run(name, func(t *testing.T) {
			checkWaitDelivery(t, name)
		})
	}
}

func checkWaitDelivery(t *testing.T, name string) {
	t.Helper()
	h := model.HeldNotice{RunID: "12345678", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	wait := apicontract.WaitResult{HeldNotices: []model.HeldNotice{h}}
	events := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{
		{RunID: h.RunID, Kind: string(model.EventRunHeld), ID: 12, Data: data},
	}}}
	spy := &holdDeliverySpy{}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: wait}
		b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: wait}
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: events}
		spy.Observations = fake.NewObservations(*b, func() time.Time { return time.Unix(1, 0) }, func() string { return "observation-1" })
		c.Observations = spy
	})
	args := map[string]any{}
	switch name {
	case "run_wait":
		args["id"] = h.RunID
	case "commit_wait":
		args["sha"] = "12345678"
	}
	want := "wait"
	if name == "events_wait" {
		want = "notice"
	}
	for _, retained := range []bool{false, true} {
		spy.notices = nil
		w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": args}, retained)
		assertSuccess(t, w)
		if retained {
			if len(spy.notices) != 0 {
				t.Fatal("creating a task recorded a delivery")
			}
			assertSuccess(t, taskRequest(f, "tasks/get", map[string]any{"taskId": "observation-1"}, true))
		}
		if len(spy.notices) != 1 || spy.notices[0] != h || spy.caller.HoldDelivery != want {
			t.Fatalf("retained=%t: got %d notices with delivery %q, want one %q", retained, len(spy.notices), spy.caller.HoldDelivery, want)
		}
	}
}
