package main

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunWaitAvoidsShortPolling(t *testing.T) {
	for _, seconds := range []int{30, 300, 600} {
		t.Run(strconv.Itoa(seconds), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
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
				start := app.config.Time()
				code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--timeout-s", strconv.Itoa(seconds), "--json"})
				var result apicontract.WaitResult
				err := json.Unmarshal(out.Bytes(), &result)
				t.Logf("requested=%ds elapsed=%s server_waits=%v code=%d timed_out=%v err=%v diagnostic=%s", seconds, app.config.Time().Sub(start), waits, code, result.TimedOut, err, diagnostic)
				if code != 0 || err != nil || !result.TimedOut {
					t.Fatalf("unexpected result: %s", out)
				}
				if len(waits) > 2 {
					t.Fatalf("wait within 600-second server cap generated %d requests; expected at most one renewal for rounding", len(waits))
				}
			})
		})
	}
}
