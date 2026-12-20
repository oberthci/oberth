package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A read is already in flight for 30 s when the server disappears for 52 s.
// This models the upgrade after attachment, rather than only the first dial.
type observationOutage struct {
	base          http.RoundTripper
	now           func() time.Time
	tool          string
	seen, refused int
	since         time.Time
}

func (o *observationOutage) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == apicontract.CommandLeaseEndPath {
		return o.base.RoundTrip(r)
	}
	body, err := r.GetBody()
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var wire struct{ Params struct{ Name string } }
	if err = json.NewDecoder(body).Decode(&wire); err != nil {
		return nil, err
	}
	if wire.Params.Name != o.tool {
		return o.base.RoundTrip(r)
	}
	o.seen++
	if o.seen == 2 {
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
			o.since = o.now()
			return nil, io.EOF
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if !o.since.IsZero() && o.now().Sub(o.since) < 52*time.Second {
		o.refused++
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
	return o.base.RoundTrip(r)
}

func TestReconnectLogFollowSurvivesLateLostReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := terminalLogRace{finishAfterRead: 2}
		bindings := fake.Bindings()
		bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) { return state.status(t) }}
		bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			return func(context.Context) (apicontract.LogResult, error) { return state.page(t, q), nil }, nil
		})
		app, out, diagnostic := fixture(t, bindings)
		app.config.Now = time.Now //nolint:forbidigo // synctest owns context and transport clocks.
		outage := &observationOutage{base: app.config.Transport, now: app.config.Time, tool: "run_logs"}
		app.config.Transport = outage
		code := app.run(t.Context(), []string{"log", "12345678", "build"})
		if code != 0 || outage.refused < 2 || state.reads != 3 {
			t.Fatal("follower stopped or lost its cursor during upgrade", code, outage.refused, state.reads, diagnostic.String())
		}
		for _, line := range []string{"before-rotation\n", "after-rotation\n"} {
			if strings.Count(out.String(), line) != 1 {
				t.Fatal("followed bytes lost or repeated", out.String())
			}
		}
	})
}

func TestReconnectRunWaitSurvivesUpgrade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bindings := fake.Bindings()
		calls := 0
		bindings.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(context.Context) (apicontract.WaitResult, error) {
			calls++
			status := stepmodel.RunPassed
			if calls == 1 {
				status = stepmodel.RunRunning
			}
			return apicontract.WaitResult{TimedOut: calls == 1, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: status}}, nil
		}}
		app, out, diagnostic := fixture(t, bindings)
		app.config.Now = time.Now //nolint:forbidigo // synctest owns context and transport clocks.
		outage := &observationOutage{base: app.config.Transport, now: app.config.Time, tool: "run_wait"}
		app.config.Transport = outage
		code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--timeout-s", "90", "--json"})
		var result apicontract.WaitResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || result.TimedOut || result.Run == nil || result.Run.Status != stepmodel.RunPassed || calls != 2 || outage.refused < 2 {
			t.Fatal("wait stopped during upgrade", code, calls, out.String(), diagnostic.String(), err)
		}
	})
}
