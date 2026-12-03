package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunWaitAvoidsShortPolling(t *testing.T) {
	for _, seconds := range []int{1, 30, 300, 600, 601} {
		t.Run(strconv.Itoa(seconds), func(t *testing.T) {
			for _, format := range []string{"text", "json"} {
				t.Run(format, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { checkRunWaitPolling(t, seconds, format) })
				})
			}
		})
	}
}

func checkRunWaitPolling(t *testing.T, seconds int, format string) {
	t.Helper()
	var waits []int
	b := fake.Bindings()
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		waits = append(waits, q.TimeoutS)
		return func(ctx context.Context) (apicontract.WaitResult, error) {
			select {
			case <-time.After(time.Duration(q.TimeoutS) * time.Second):
				return apicontract.WaitResult{TimedOut: true, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}, nil
			case <-ctx.Done():
				return apicontract.WaitResult{}, ctx.Err()
			}
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Now = time.Now //nolint:forbidigo // synctest owns the context and transport clocks.
	app.config.Transport = runWaitReplyTransport(app.config.Transport)
	start := app.config.Time()
	args := []string{"run", "wait", "deadbeef", "--timeout-s", strconv.Itoa(seconds)}
	if format == "json" {
		args = append(args, "--json")
	}
	code := app.run(t.Context(), args)
	elapsed := app.config.Time().Sub(start)
	if code != 0 || elapsed < time.Duration(seconds)*time.Second || elapsed > time.Duration(seconds)*time.Second+time.Second {
		t.Fatalf("elapsed=%s code=%d output=%s diagnostic=%s", elapsed, code, out, diagnostic)
	}
	checkRunWaitPollingSummary(t, out.String(), format)
	if len(waits) != (seconds+599)/600 {
		t.Fatalf("unexpected server waits: %v", waits)
	}
}

func checkRunWaitPollingSummary(t *testing.T, output, format string) {
	t.Helper()
	if format == "json" {
		var result apicontract.WaitResult
		if err := json.Unmarshal([]byte(output), &result); err != nil || !result.TimedOut || result.Run == nil || result.Run.ID != "deadbeef" || result.Run.Status != stepmodel.RunRunning {
			t.Fatalf("lost timeout summary: %s (%v)", output, err)
		}
	} else if !strings.Contains(output, "deadbeef") || !strings.Contains(output, "running") || !strings.Contains(output, "Wait timed out") {
		t.Fatalf("lost timeout summary: %s", output)
	}
}

// Model response delivery after the server finishes its full wait.
func runWaitReplyTransport(base http.RoundTripper) http.RoundTripper {
	return testTransport(func(r *http.Request) (*http.Response, error) {
		response, err := base.RoundTrip(r)
		if err != nil {
			return response, err
		}
		select {
		case <-time.After(100 * time.Millisecond):
			return response, nil
		case <-r.Context().Done():
			_ = response.Body.Close()
			return nil, r.Context().Err()
		}
	})
}
