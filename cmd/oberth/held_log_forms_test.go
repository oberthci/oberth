package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
)

const heldSecondFailure = "--- FAIL: TestSecond\n"

// secondHeldAttempt is a step whose resumed command failed again: its output up
// to the resume is retained, and only the container has the second failure.
func secondHeldAttempt(t *testing.T) (*heldStatusFixture, *heldReadPods, apicontract.Caller) {
	t.Helper()
	f, pods, caller := heldLogReader(t)
	pods.text = "--- FAIL: TestFirst\n" + strings.Repeat("later output\n", 10)
	entry := assistLogEntry(t, serverLogs{f.owner}, f.run.ID)
	if err := f.owner.c.logs.Assist(t.Context(), f.run.ID, entry, runlog.AssistCapture{Source: io.NopCloser(strings.NewReader(pods.text)), Sequence: 1, Banner: "##### Oberth assist cycle 1 (operator operator) #####\n"}); err != nil {
		t.Fatal(err)
	}
	pods.text += heldSecondFailure + strings.Repeat("later output\n", 130)
	return f, pods, caller
}

// Each form runs alone: another form would refresh the retained copy for it.
func TestHeldLogFormsShowCurrentAttempt(t *testing.T) {
	for _, attempt := range []string{"first", "second", "second before readiness"} {
		for _, form := range []string{"", "--pattern FAIL", "--tail", "--tail --limit 20"} {
			t.Run(attempt+"/"+form, func(t *testing.T) {
				f, want, caller := heldAttempt(t, attempt)
				app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
				app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
				code := app.run(t.Context(), append([]string{"log", f.run.ID, "build"}, strings.Fields(form)...))
				if code != 0 || !strings.Contains(out.String(), want) {
					t.Fatal("held step's log lacks its failure", code, out.String(), diagnostic.String())
				}
			})
		}
		for name, args := range map[string]map[string]any{"plain": {"tail": false}, "pattern": {"pattern": "FAIL"}, "tail": {"tail": true, "limit": 20}} {
			t.Run(attempt+"/run_logs "+name, func(t *testing.T) {
				f, want, _ := heldAttempt(t, attempt)
				args["id"], args["step"] = f.run.ID, "build"
				var result apicontract.LogResult
				if err := json.Unmarshal(heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_logs", args), &result); err != nil || !strings.Contains(result.Meta.Detail+"\n"+result.Content, want) {
					t.Fatal("held step's log lacks its failure", result, err)
				}
			})
		}
	}
}

func heldAttempt(t *testing.T, attempt string) (*heldStatusFixture, string, apicontract.Caller) {
	t.Helper()
	if attempt == "first" {
		f, pods, caller := heldLogReader(t)
		pods.text = "--- FAIL: TestFirst\n" + strings.Repeat("later output\n", 400)
		return f, "--- FAIL: TestFirst\n", caller
	}
	f, pods, caller := secondHeldAttempt(t)
	// The kubelet probes readiness every five seconds, after the hold is listed.
	pods.Object.Status.ContainerStatuses[0].Ready = attempt == "second"
	return f, heldSecondFailure, caller
}

// The executor lists a hold up to a second after the command failed.
func TestSecondFailureTailBeforeHoldIsListed(t *testing.T) {
	f, pods, caller := secondHeldAttempt(t)
	rerunningHold(t, f, pods)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	read, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true), Limit: new(1000)})
	if err != nil {
		t.Fatal(err)
	}
	page, err := read(liveLogContext(t))
	if err != nil || !strings.Contains(page.Content, heldSecondFailure) || page.Meta.Detail != "" {
		t.Fatalf("tail waited for the hold or treated a running step as held: detail=%q reason=%q truncated=%t err=%v", page.Meta.Detail, page.Meta.Reason, page.Meta.Truncated, err)
	}
}

func rerunningHold(t *testing.T, f *heldStatusFixture, pods *heldReadPods) {
	t.Helper()
	since := f.owner.c.clock.Now().Format(time.RFC3339)
	pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"rerunning","generation":1,"heldSince":%[1]q,"offered_at":%[1]q,"ttl":1200,"remaining_ms":60000}`, since)
		return err
	}
	f.observe(t)
	f.owner.native = f.observed
	if holds, err := f.owner.native.LiveHolds(t.Context(), f.run); err != nil || len(holds) != 0 {
		t.Fatal("fixture step must run without a hold", holds, err)
	}
}

// Without a verified hold, and with a byte cursor, a head read stays retained.
func TestRetainedLogReadsStayWithoutNativeAccess(t *testing.T) {
	for mode, prepare := range map[string]func(*testing.T, *heldStatusFixture, *heldReadPods, *apicontract.RunLogsArgs){
		"running": func(t *testing.T, f *heldStatusFixture, pods *heldReadPods, _ *apicontract.RunLogsArgs) {
			rerunningHold(t, f, pods)
		},
		"unknown": func(t *testing.T, f *heldStatusFixture, pods *heldReadPods, _ *apicontract.RunLogsArgs) {
			pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
			f.observe(t)
			f.owner.native = f.observed
		},
		"cursor": func(_ *testing.T, _ *heldStatusFixture, _ *heldReadPods, q *apicontract.RunLogsArgs) {
			q.ByteOffset = new(int64(0))
		},
	} {
		for form, pattern := range map[string]*string{"plain": nil, "pattern": new("FAIL")} {
			t.Run(mode+"/"+form, func(t *testing.T) {
				f, pods, caller := secondHeldAttempt(t)
				q := apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(false), Pattern: pattern}
				prepare(t, f, pods, &q)
				checkRetainedLogRead(t, f, caller, q)
				if pods.Opens != 0 {
					t.Fatal("retained read opened the container log", pods.Opens)
				}
			})
		}
	}
}

func checkRetainedLogRead(t *testing.T, f *heldStatusFixture, caller apicontract.Caller, q apicontract.RunLogsArgs) {
	t.Helper()
	read, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, q)
	if err != nil {
		t.Fatal(err)
	}
	page, err := read(liveLogContext(t))
	if err != nil || !strings.Contains(page.Content, "TestFirst") || strings.Contains(page.Content, "TestSecond") || page.Meta.Reason != "" || !page.Meta.Follow {
		t.Fatal("retained read changed", page, err)
	}
}

func TestHeldLogKeepsRetainedOutputWhenRefreshFails(t *testing.T) {
	for _, form := range []string{"", "--pattern FAIL"} {
		f, pods, caller := secondHeldAttempt(t)
		pods.fault = errors.New("private transport failure")
		app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
		code := app.run(t.Context(), append([]string{"log", f.run.ID, "build"}, strings.Fields(form)...))
		text := out.String() + diagnostic.String()
		if code != 0 || !strings.Contains(text, "TestFirst") || !strings.Contains(text, "Live log is unavailable.\nRead the run status and retry the log;") || strings.Contains(text, "private") {
			t.Fatal("failed refresh hid retained output or its reason", form, code, text)
		}
	}
}

func TestHeldSourceMatchesOnlyItsAttempt(t *testing.T) {
	f, _, _ := heldLogReader(t)
	reader := serverLogs{f.owner}
	entry := assistLogEntry(t, reader, f.run.ID)
	for name, change := range map[string]func(*runlog.ContainerLog){
		"held":            func(*runlog.ContainerLog) {},
		"another step":    func(e *runlog.ContainerLog) { e.Step = "other" },
		"another attempt": func(e *runlog.ContainerLog) { e.NodeID = "other" },
		"another pod":     func(e *runlog.ContainerLog) { e.PodUID = "other" },
		"captured":        func(e *runlog.ContainerLog) { e.State = runlog.Captured },
	} {
		source := entry
		change(&source)
		request := runlog.ReadRequest{Selector: runlog.Selector{NodeID: source.NodeID, Container: source.Container}, Filter: runlog.Filter{Tail: true}}
		if held, unknown := reader.heldSource(t.Context(), f.run, request, []runlog.ContainerLog{source}); held != (name == "held") || unknown {
			t.Fatal("hold crossed its attempt", name, held, unknown)
		}
	}
}
