package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunWaitSkipsGivenHoldsAndPrintsNextCommand(t *testing.T) {
	b := fake.Bindings()
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}}
	lists, waits := 0, 0
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
		lists++
		h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "deadbeef", NodeID: "node", PodUID: "pod", Generation: 1, Step: "test"}, PodName: "held-pod", Actionable: true}
		if lists > 1 {
			h.Generation = int64(lists)
		}
		return apicontract.HoldPage{Holds: []model.LiveHold{h}}, nil
	}}
	app, out, diagnostic := fixture(t, b)
	now := app.config.Time()
	app.config.Now = func() time.Time { return now }
	app.config.Wait = func(_ context.Context, d time.Duration) error { waits++; now = now.Add(d); return nil }
	code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--until", "held", "--after-holds", `["node:pod:1"]`, "--timeout-s", "10"})
	want := `oberth run wait deadbeef --until held --after-holds '["node:pod:1","node:pod:2"]'`
	if code != 0 || lists != 2 || waits != 1 || !strings.Contains(out.String(), want) {
		t.Fatal("next hold was lost or returned old hold", code, lists, waits, out.String(), diagnostic.String())
	}
	line := strings.Split(strings.Split(out.String(), "Next hold: oberth ")[1], "\n")[0]
	words := strings.Fields(line)
	words[len(words)-1] = strings.Trim(words[len(words)-1], "'")
	out.Reset()
	if code := app.run(t.Context(), words); code != 0 || lists != 3 {
		t.Fatal("printed wait did not pass the real parsers", code, lists, out.String(), diagnostic.String())
	}
}

func TestRunWaitKnownHoldHonorsDeadline(t *testing.T) {
	b := fake.Bindings()
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}}
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", NodeID: "node", PodUID: "pod", Generation: 1}, PodName: "held-pod", Actionable: true}}}}
	app, out, diagnostic := fixture(t, b)
	start := app.config.Time()
	now := start
	app.config.Now = func() time.Time { return now }
	app.config.Wait = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--until", "held", "--after-holds", `["node:pod:1"]`, "--timeout-s", "2", "--json"})
	if code != 0 || now.Sub(start) != 2*time.Second || !strings.Contains(out.String(), `"timed_out":true`) {
		t.Fatal("known hold bypassed deadline", code, now.Sub(start), out.String(), diagnostic.String())
	}
}

func TestAfterHoldsRequiresHeldWait(t *testing.T) {
	for _, args := range [][]string{{"run", "wait", "deadbeef"}, {"run", "get", "deadbeef"}, {"log", "deadbeef"}, {"whoami"}} {
		app, _, diagnostic := fixture(t, fake.Bindings())
		code := app.run(t.Context(), append(args, "--after-holds", `["node:pod:1"]`))
		if code != 2 || !strings.Contains(diagnostic.String(), "--after-holds requires run wait --until held") {
			t.Fatal(code, diagnostic.String())
		}
	}
}
