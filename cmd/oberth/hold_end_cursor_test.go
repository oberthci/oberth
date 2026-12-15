package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestDirectWaitHoldEndCursorFlag(t *testing.T) {
	for _, mode := range []string{"run", "commit"} {
		t.Run(mode, func(t *testing.T) { checkDirectWaitHoldEndCursorFlag(t, mode) })
	}
}

func checkDirectWaitHoldEndCursorFlag(t *testing.T, mode string) {
	t.Helper()
	b := fake.Bindings()
	value := apicontract.WaitResult{HoldEndCursor: 42, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunPassed}}
	run := &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: value}
	commit := &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: value}
	b.RunWait.Handler, b.CommitWait.Handler = run, commit
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "wait", "deadbeef"}
	if mode == "commit" {
		args = []string{"commit", "wait", "--id", "deadbeef"}
	}
	args = append(args, "--hold-end-cursor", "42", "--json")
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var result apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.HoldEndCursor != 42 {
		t.Fatal(result, err)
	}
	if mode == "run" {
		calls, _, _ := run.Observed()
		if len(calls) != 1 || calls[0].HoldEndCursor != 42 {
			t.Fatal(calls)
		}
	} else {
		calls, _, _ := commit.Observed()
		if len(calls) != 1 || calls[0].HoldEndCursor != 42 {
			t.Fatal(calls)
		}
	}
}

func TestWaitRenewalCarriesHoldEndCursor(t *testing.T) {
	b := fake.Bindings()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	handler := &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(context.Context) (apicontract.WaitResult, error) {
		calls++
		now = now.Add(time.Second)
		return apicontract.WaitResult{HoldEndCursor: 77, TimedOut: calls == 1, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}, nil
	}}
	b.RunWait.Handler = handler
	app, out, diagnostic := fixture(t, b)
	app.config.Now = func() time.Time { return now }
	if code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--hold-end-cursor", "42", "--timeout-s", "5", "--json"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, _ := handler.Observed()
	if len(inputs) != 2 || inputs[0].HoldEndCursor != 42 || inputs[1].HoldEndCursor != 77 {
		t.Fatal(inputs)
	}
}

func TestWaitReturnsEndAtServerDeadline(t *testing.T) {
	b := fake.Bindings()
	calls := 0
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(context.Context) (apicontract.WaitResult, error) {
		calls++
		result := apicontract.WaitResult{HoldEndCursor: 77, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}
		if calls == 1 {
			result.TimedOut = true
			result.HoldEnds = []model.HoldEnd{{HeldNotice: model.HeldNotice{NodeID: "node", PodUID: "pod", Generation: 1}, Outcome: "expired"}}
		}
		return result, nil
	}}
	app, out, diagnostic := fixture(t, b)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	app.config.Now = func() time.Time { return now }
	app.config.Wait = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	if code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--until", "held", "--timeout-s", "5", "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var got apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || calls != 1 || len(got.HoldEnds) != 1 || got.HoldEndCursor != 77 {
		t.Fatal(calls, got, err)
	}
}
