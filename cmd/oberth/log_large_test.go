package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const largeLogRunID = "00112233445566778899001122334455"

func TestLogPagesLargeRetainedOutput(t *testing.T) {
	store, err := runlog.Open(t.Context(), t.TempDir(), 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: "pod", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := store.Reserve(t.Context(), largeLogRunID, entry)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for n := 0; n < 6000; n++ {
		fmt.Fprintf(&body, "line %03d %s\n", n, strings.Repeat("x", 900))
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(body.String()))}); err != nil {
		t.Fatal(err)
	}
	for _, tail := range []bool{false, true} {
		t.Run(fmt.Sprintf("tail=%t", tail), func(t *testing.T) {
			checkLargeLogPages(t, store, body.String(), tail)
		})
	}
}

func checkLargeLogPages(t *testing.T, store *runlog.Store, body string, tail bool) {
	t.Helper()
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: largeLogRunID, Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}}
	reads := 0
	var next *int64
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			if reads > 100 {
				t.Fatal("log did not finish bounded pages")
			}
			assertLargeLogCursor(t, q, next, tail && reads == 2)
			data, meta, err := store.Read(ctx, q.ID, logRequest(q))
			next = new(meta.NextByteOffset)
			return apicontract.LogResult{ID: largeLogRunID, Content: string(data), Meta: meta}, err
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { t.Error("finished log waited"); return context.Canceled }
	args := []string{"log", largeLogRunID, "build"}
	if tail {
		args = append(args, "--tail")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatalf("large log refused: %d %s", code, diagnostic.String())
	}
	if reads < 2 {
		t.Fatal("large log was not paged")
	}
	assertLargeLogText(t, out.String(), body)
}

func assertLargeLogCursor(t *testing.T, q apicontract.RunLogsArgs, next *int64, rewind bool) {
	t.Helper()
	if rewind {
		if tailSnapshot(q) || q.ByteOffset == nil || *q.ByteOffset != 0 {
			t.Fatal("retained tail did not restart in forward order", q)
		}
		return
	}
	if next != nil && (q.ByteOffset == nil || *q.ByteOffset != *next) {
		t.Fatal("lost next_byte_offset", q)
	}
}

func assertLargeLogText(t *testing.T, text, body string) {
	t.Helper()
	counts := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		counts[line]++
	}
	for _, line := range strings.Split(body, "\n") {
		if line != "" && counts[line] != 1 {
			t.Fatalf("missing or duplicated log line %.20q", line)
		}
	}
	if !strings.Contains(text, body) {
		t.Fatal("log reordered bytes")
	}
}

func TestLogPageRemedyUsesAvailableFlag(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}}
	logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: publicerr.New(publicerr.Unavailable, "Response exceeds its byte limit.", "Request a smaller page or a narrower log window.", nil)}
	b.RunLogs.Handler = logs
	app, _, diagnostic := fixture(t, b)
	code := app.run(t.Context(), []string{"log", "12345678", "build"})
	if code != 1 || !strings.Contains(diagnostic.String(), "oberth log <run> [step] --limit 1") || strings.Contains(diagnostic.String(), "Request a smaller page") {
		t.Fatal("log remedy names no real command", code, diagnostic.String())
	}
	logs.Error = nil
	logs.Value = apicontract.LogResult{Content: "small page\n"}
	diagnostic.Reset()
	if code := app.run(t.Context(), []string{"log", "12345678", "build", "--limit", "1"}); code != 0 {
		t.Fatal("remedy command refused", code, diagnostic.String())
	}
	inputs, _, calls := logs.Observed()
	if calls != 2 || inputs[0].Limit == nil || *inputs[0].Limit != 120 || inputs[1].Limit == nil || *inputs[1].Limit != 1 {
		t.Fatal("page limit did not reach run_logs", inputs)
	}
}

func TestLogRejectsUnboundedPageLimit(t *testing.T) {
	for _, limit := range []string{"0", "-1"} {
		app, _, diagnostic := fixture(t, fake.Bindings())
		if code := app.run(t.Context(), []string{"log", "12345678", "--limit", limit}); code != 2 || !strings.Contains(diagnostic.String(), "log --limit must be positive") {
			t.Fatal("unbounded page accepted", code, diagnostic.String())
		}
	}
}

func TestReviewTailPreservesRetainedChronology(t *testing.T) {
	checkRetainedTailChronology(t, false)
}

func TestHeldTailPreservesRetainedChronology(t *testing.T) {
	checkRetainedTailChronology(t, true)
}

func checkRetainedTailChronology(t *testing.T, held bool) {
	t.Helper()
	const id = "00112233445566778899001122334455"
	store, err := runlog.Open(t.Context(), t.TempDir(), 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: "pod", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := store.Reserve(t.Context(), id, entry)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for n := 0; n < 121; n++ {
		fmt.Fprintf(&body, "line %03d\n", n)
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(body.String()))}); err != nil {
		t.Fatal(err)
	}
	b := fake.Bindings()
	run := stepmodel.RunSummary{ID: id, Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}
	if held {
		run.Status, run.Steps[0].Status = stepmodel.RunRunning, stepmodel.StepHeld
	}
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: run}}
	reads := 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			if reads > 5 {
				t.Fatal("unexpected repeated page")
			}
			data, meta, err := store.Read(ctx, id, logRequest(q))
			return apicontract.LogResult{ID: id, Content: string(data), Meta: meta}, err
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { t.Error("finished tail waited"); return context.Canceled }
	if code := app.run(t.Context(), []string{"log", id, "build", "--tail"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "line ") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 121 {
		t.Fatalf("unexpected line count %d", len(lines))
	}
	t.Logf("reads=%d lines=%d first=%q last=%q", reads, len(lines), lines[0], lines[len(lines)-1])
	if !strings.Contains(out.String(), body.String()) {
		t.Fatal("retained tail reordered the released chronological output")
	}
}
