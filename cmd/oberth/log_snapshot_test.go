package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewFinishedTailKeepsRetainedPages(t *testing.T) {
	t.Parallel()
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
	body := "marker early\n" + strings.Repeat("ordinary output\n", 350000) + "marker late\n"
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(body))}); err != nil {
		t.Fatal(err)
	}
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: id, Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}}
	reads := 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			if !q.Raw {
				t.Error("unarmed tail left the retained follow path")
			}
			data, meta, err := store.Read(ctx, id, logRequest(q))
			t.Logf("page=%d bytes=%d more=%v next=%d", reads, len(data), meta.HasMore, meta.NextByteOffset)
			return apicontract.LogResult{ID: id, Content: string(data), Meta: meta}, err
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("snapshot waited for future output")
		return context.DeadlineExceeded
	}
	code := app.run(t.Context(), []string{"log", id, "build", "--tail", "--pattern", "marker"})
	t.Logf("code=%d reads=%d output=%q diagnostic=%q", code, reads, out.String(), diagnostic.String())
	if code != 0 || reads != 3 || !strings.Contains(out.String(), "marker early\n") || !strings.Contains(out.String(), "marker late\n") {
		t.Error("finished tail lost retained pages")
	}
}
func TestUnarmedPendingTailWaitsForStep(t *testing.T) {
	for _, path := range []string{"", "planned-root"} {
		for _, named := range []bool{false, true} {
			t.Run(fmt.Sprintf("path=%s/named=%t", path, named), func(t *testing.T) {
				b := fake.Bindings()
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunQueued, Steps: []stepmodel.RunStep{{Path: path, Name: "main", Status: stepmodel.StepPending}}}}}
				logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{}
				b.RunLogs.Handler = logs
				app, out, diagnostic := fixture(t, b)
				waits := 0
				app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
				args := []string{"log", "run"}
				if named {
					args = append(args, "main")
				}
				code := app.run(t.Context(), append(args, "--tail"))
				_, _, reads := logs.Observed()
				wantReads := 0
				if path != "" {
					wantReads = 1
				}
				if waits != 1 || reads != wantReads || code != 1 || strings.Contains(out.String(), "step not started") {
					t.Error("unarmed tail did not wait for the pending step", code, waits, reads, out.String(), diagnostic.String())
				}
			})
		}
	}
}
func TestReviewLiveTailShowsLateOutput(t *testing.T) {
	t.Parallel()
	for _, prefix := range []bool{false, true} {
		t.Run(fmt.Sprintf("prefix=%t", prefix), func(t *testing.T) { testLiveTailEnd(t, prefix) })
	}
}

func testLiveTailEnd(t *testing.T, prefix bool) {
	t.Helper()
	reader, run, pods, entry := liveServerLogReader(t)
	pods.text = "marker early\n" + strings.Repeat("ordinary output\n", 350000) + "marker late\n"
	if prefix {
		// Even a line-bounded native tail can exceed the byte bound.
		pods.text = "marker early\n" + strings.Repeat("x", int(runlog.MaxScanBytes)) + "\nmarker late\n"
	}
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: run.ID, Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: entry.Step, Name: "build", Status: stepmodel.StepHeld, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName}}}}}}}
	reads := 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			if q.Raw || q.ByteOffset != nil || reads > 1 {
				t.Fatal("preview entered cursor loop", q, reads)
			}
			ctx = apicontract.WithNativeLogReservation(ctx, func() (func(), error) { return func() {}, nil })
			return reader.Read(ctx, run, q)
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	code := app.run(t.Context(), []string{"log", run.ID, "build", "--tail", "--pattern", "marker"})
	t.Logf("code=%d output=%q diagnostic=%q", code, out.String(), diagnostic.String())
	assertBoundedNativeTail(t, pods.options)
	if code != 0 || !prefix && !strings.Contains(out.String(), "marker late\n") {
		t.Error("tail did not reach the native end")
	}
	if prefix {
		assertNativePrefixNotice(t, out.String())
	}
}

func assertBoundedNativeTail(t *testing.T, options core.PodLogOptions) {
	t.Helper()
	if options.TailLines == nil || *options.TailLines <= 0 || options.LimitBytes != nil {
		t.Error("native tail was not bounded", options)
	}
}

func assertNativePrefixNotice(t *testing.T, output string) {
	t.Helper()
	for _, notice := range []string{"native snapshot read limit reached\n", "this is a prefix", "4 MiB read limit", "follow the live container stream"} {
		if !strings.Contains(output, notice) {
			t.Error("CLI hid native snapshot truncation", notice, output)
		}
	}
}
