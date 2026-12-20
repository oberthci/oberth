package main

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestDirectHeldEndCLIMCPContinuation(t *testing.T) {
	for _, mode := range []string{"cli", "mcp"} {
		t.Run(mode, func(t *testing.T) {
			seed, h := nativeRefusalStatus(t)
			h.State, h.Actionable = "expired", false
			if err := seed.svc.ObserveHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
			seed.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
			synctest.Test(t, func(t *testing.T) {
				f := frozenRefusalStatus(t, seed)
				call := directHeldWaitCaller(t, f, mode)
				q := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 1}
				first := call(q)
				if first.TimedOut || len(first.HoldEnds) != 1 || len(first.AfterHolds) != 0 || first.HoldEndCursor <= 0 {
					t.Fatal(first)
				}
				q.AfterHolds, q.HoldEndCursor = first.AfterHolds, first.HoldEndCursor
				requireQuietEndContinuation(t, call, q)
				requireQuietEndContinuation(t, call, q)
			})
		})
	}
}

func TestDirectHeldEndDuringCLIMCPWait(t *testing.T) {
	for _, mode := range []string{"cli", "mcp"} {
		t.Run(mode, func(t *testing.T) {
			seed, h := nativeRefusalStatus(t)
			synctest.Test(t, func(t *testing.T) {
				f := frozenRefusalStatus(t, seed)
				call := directHeldWaitCaller(t, f, mode)
				q := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 3, AfterHolds: []string{h.ContinuationKey()}}
				done := make(chan apicontract.WaitResult, 1)
				go func() { done <- call(q) }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("wait returned before hold ended")
				}
				h.State, h.Actionable = "expired", false
				if err := f.svc.ObserveHold(t.Context(), h); err != nil {
					t.Fatal(err)
				}
				result := <-done
				if result.TimedOut || len(result.HoldEnds) != 1 || len(result.AfterHolds) != 0 || result.HoldEndCursor <= 0 {
					t.Fatal(result)
				}
				q.AfterHolds, q.HoldEndCursor = result.AfterHolds, result.HoldEndCursor
				requireQuietEndContinuation(t, call, q)
			})
		})
	}
}

func directHeldWaitCaller(t *testing.T, f *heldStatusFixture, mode string) func(apicontract.RunWaitArgs) apicontract.WaitResult {
	t.Helper()
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), refusalCaller(f))
	app.config.Now = refusalNow
	server := liveLogAPI(t, f.svc.Bindings())
	return func(q apicontract.RunWaitArgs) apicontract.WaitResult {
		var raw []byte
		if mode == "mcp" {
			raw = heldStatusTool(t, server, "run_wait", q)
		} else {
			out.Reset()
			input, _ := json.Marshal(q)
			app.in = strings.NewReader(string(input))
			if code := app.run(t.Context(), []string{"run", "wait", "-", "--json"}); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			raw = out.Bytes()
		}
		var result apicontract.WaitResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
}

func requireQuietEndContinuation(t *testing.T, call func(apicontract.RunWaitArgs) apicontract.WaitResult, q apicontract.RunWaitArgs) {
	t.Helper()
	start := refusalNow()
	result := call(q)
	if !result.TimedOut || len(result.HeldNotices) != 0 || len(result.HoldEnds) != 0 || refusalNow().Sub(start) != time.Duration(q.TimeoutS)*time.Second {
		t.Fatal("end repeated", result)
	}
}

func TestNextHoldCommandIncludesEnds(t *testing.T) {
	for _, notices := range [][]model.HeldNotice{nil, {{NodeID: "live", PodUID: "pod", Generation: 2}}} {
		app, out, diagnostic := fixture(t, fake.Bindings())
		result := apicontract.WaitResult{HoldEndCursor: 43, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, HeldNotices: notices, HoldEnds: []model.HoldEnd{{HeldNotice: model.HeldNotice{NodeID: "ended", PodUID: "pod", Generation: 1}}}}
		raw, _ := json.Marshal(result)
		if err := app.nextHoldCommand(raw, true, []string{"known:pod:1"}, ""); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "Next hold: oberth run wait deadbeef --until held --after-holds '") || strings.Contains(out.String(), `"ended:pod:1"`) || !strings.Contains(out.String(), "--hold-end-cursor 43") || !strings.Contains(out.String(), `"known:pod:1"`) {
			t.Fatal(out.String(), diagnostic.String())
		}
		line := strings.Split(strings.Split(out.String(), "Next hold: oberth ")[1], "\n")[0]
		words := strings.Fields(line)
		for i, word := range words {
			if word == "--after-holds" {
				words[i+1] = strings.Trim(words[i+1], "'")
			}
		}
		if code := app.run(t.Context(), words); code != 0 {
			t.Fatal("printed continuation failed real parsers", code, diagnostic.String())
		}
	}
}

func TestHeldWaitReturnsOwnResumeResultAndTakesListCursor(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "")
	for _, mode := range []string{"cli", "mcp"} {
		t.Run(mode, func(t *testing.T) {
			seed := newHeldStatusFixture(t)
			seed.observe(t)
			rows, err := seed.observed.LiveHolds(t.Context(), seed.run)
			if err != nil || len(rows) != 1 || !rows[0].Actionable {
				t.Fatal("native observer did not report an actionable hold", rows, err)
			}
			synctest.Test(t, func(t *testing.T) {
				checkHeldWaitAfterResume(t, frozenRefusalStatus(t, seed), rows[0], mode)
			})
		})
	}
}

func checkHeldWaitAfterResume(t *testing.T, f *heldStatusFixture, h model.LiveHold, mode string) {
	t.Helper()
	rows := []model.LiveHold{h}
	useNativeHoldPort(t, f, func() []model.LiveHold { return rows }, func() { rows = nil })
	endNativeHold(t, f, h, "resumed")
	call := directHeldWaitCaller(t, f, mode)
	q := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 1}
	requireQuietEndContinuation(t, call, q)
	if err := reportNativeHoldPass(t.Context(), f, h); err != nil {
		t.Fatal(err)
	}
	pass := call(q)
	if pass.TimedOut || len(pass.HeldNotices) != 0 || len(pass.HoldEnds) != 1 || pass.HoldEnds[0].Outcome != "resumed, passed" {
		t.Fatal("wait missed its own resume result", pass)
	}
	q.HoldEndCursor = listResumeCursor(t, f, mode)
	sibling := h
	sibling.Step, sibling.NodeID, sibling.PodUID = "other", "sibling", "other-pod"
	for _, fresh := range []model.LiveHold{sibling, h} {
		fresh.Generation++
		rows = []model.LiveHold{h, fresh}
		got := call(q)
		if got.TimedOut || len(got.HoldEnds) != 0 || len(got.HeldNotices) != 1 || got.HeldNotices[0].ContinuationKey() != fresh.ContinuationKey() {
			t.Fatal("fresh hold was lost", got)
		}
	}
}

func listResumeCursor(t *testing.T, f *heldStatusFixture, mode string) int64 {
	t.Helper()
	var page apicontract.HoldPage
	if mode == "mcp" {
		server := liveLogAPI(t, f.svc.Bindings())
		decodeInlineMCP(t, heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}), &page)
	} else {
		raw, diag, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID, "--json"})
		if code != 0 {
			t.Fatal(code, diag)
		}
		decodeInlineMCP(t, json.RawMessage(raw), &page)
	}
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != "resumed, passed" || page.HoldEndCursor == 0 {
		t.Fatal(page)
	}
	return page.HoldEndCursor
}
