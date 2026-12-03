package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunWaitDeadlineBoundsRequests(t *testing.T) {
	for _, mode := range []string{"first request", "renewal", "retry"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkRunWaitDeadline(t, mode) })
		})
	}
}

func checkRunWaitDeadline(t *testing.T, mode string) {
	t.Helper()
	b := fake.Bindings()
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{TimedOut: true, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}}
	app, out, diagnostic := fixture(t, b)
	app.config.Now = time.Now //nolint:forbidigo // synctest owns the context and transport clocks.
	start := app.config.Time()
	seconds := 601
	if mode == "first request" {
		seconds = 1
	}
	app.config.Transport = delayedRunWaitTransport(app.config.Transport, mode)
	code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--timeout-s", strconv.Itoa(seconds), "--json"})
	var result apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || !result.TimedOut || app.config.Time().Sub(start) != time.Duration(seconds)*time.Second+30*time.Second {
		t.Fatalf("deadline: elapsed=%s code=%d output=%s diagnostic=%s err=%v", app.config.Time().Sub(start), code, out, diagnostic, err)
	}
	if mode != "first request" && (result.Run == nil || result.Run.ID != "deadbeef") {
		t.Fatalf("lost last response: %+v", result)
	}
}

func delayedRunWaitTransport(base http.RoundTripper, mode string) http.RoundTripper {
	calls := 0
	return testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 && (mode == "renewal" || mode == "retry") {
			<-time.After(600 * time.Second)
			return base.RoundTrip(r)
		}
		if mode == "retry" && calls == 2 {
			return nil, syscall.ECONNRESET
		}
		select {
		case <-time.After(60 * time.Second):
			return base.RoundTrip(r)
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
}

func TestRunWaitPreservesParentInterruption(t *testing.T) {
	for _, wantCode := range []int{1, 130} {
		t.Run(strconv.Itoa(wantCode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app, out, diagnostic := fixture(t, fake.Bindings())
				app.config.Now = time.Now //nolint:forbidigo // synctest owns the context and transport clocks.
				start := app.config.Time()
				ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
				defer cancel()
				if wantCode == 130 {
					go func() { <-time.After(time.Second / 2); cancel() }()
				}
				app.config.Transport = delayedRunWaitTransport(app.config.Transport, "first request")
				code := app.run(ctx, []string{"run", "wait", "deadbeef", "--timeout-s", "1", "--json"})
				if code != wantCode || out.Len() != 0 || app.config.Time().Sub(start) > 1500*time.Millisecond {
					t.Fatalf("parent interruption: code=%d output=%s diagnostic=%s", code, out, diagnostic)
				}
			})
		})
	}
}
